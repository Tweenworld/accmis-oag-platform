package workflows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"accmis-oag-platform/core-go/internal/acl"
	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/activity"
)

// Compile-time check that StatutoryActivities satisfies StatutoryActivityContract.
var _ StatutoryActivityContract = (*StatutoryActivities)(nil)

// StatutoryActivities implements all Temporal statutory, CoGS, IHADR, and OAIS activities.
type StatutoryActivities struct {
	Pool    *pgxpool.Pool
	Vault   vaultpb.SovereignVaultServiceClient
	Gateway *acl.ResilientAgencyGateway
}

func NewStatutoryActivities(pool *pgxpool.Pool, vault vaultpb.SovereignVaultServiceClient, gw *acl.ResilientAgencyGateway) *StatutoryActivities {
	return &StatutoryActivities{Pool: pool, Vault: vault, Gateway: gw}
}

func (a *StatutoryActivities) appendMerkleAuditTx(
	ctx context.Context,
	q *sqlcgen.Queries,
	actorSub, actorRole, actionType, resourceTable string,
	resourceID uuid.UUID,
	diff any,
) error {
	if err := q.AcquireMerkleLogLock(ctx); err != nil {
		return fmt.Errorf("acquire merkle lock: %w", err)
	}
	prevHash, err := q.GetLatestAuditMerkleHash(ctx)
	if err != nil {
		return fmt.Errorf("read latest merkle hash: %w", err)
	}
	diffBytes, err := json.Marshal(diff)
	if err != nil {
		return fmt.Errorf("marshal merkle diff: %w", err)
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%s", prevHash, actorSub, actionType, resourceTable, resourceID.String(), diffBytes)))
	entryHash := hex.EncodeToString(sum[:])

	_, err = q.InsertAuditMerkleLog(ctx, sqlcgen.InsertAuditMerkleLogParams{
		ActorSub:      actorSub,
		ActorRole:     actorRole,
		ActionType:    actionType,
		ResourceTable: resourceTable,
		ResourceID:    resourceID,
		DiffPayload:   diffBytes,
		PrevEntryHash: prevHash,
		EntryHash:     entryHash,
	})
	return err
}

func (a *StatutoryActivities) withAuditTx(ctx context.Context, fn func(q *sqlcgen.Queries) error) error {
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(sqlcgen.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *StatutoryActivities) DispatchMultiChannelS53Notice(ctx context.Context, complaintID string) (time.Time, error) {
	cid, err := uuid.Parse(complaintID)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid complaint_id: %w", err)
	}
	activity.RecordHeartbeat(ctx, "dispatching_s53_notices")

	info := activity.GetInfo(ctx)
	channels := []string{"LSK_EMAIL", "ECITIZEN_PORTAL", "GOV_SMS"}
	payload, _ := json.Marshal(map[string]string{
		"complaint_id": complaintID,
		"notice_type":  "SECTION_53_INQUIRY",
	})

	var wg sync.WaitGroup
	errs := make(chan error, len(channels))
	var firstSuccessTime time.Time
	var successMu sync.Mutex

	for _, ch := range channels {
		wg.Add(1)
		go func(channel string) {
			defer wg.Done()
			idempKey := fmt.Sprintf("%s-%s", info.WorkflowExecution.ID, channel)

			// N4: Route through DispatchToExternalAgency for JSON validation
			dispatchErr := errors.New("agency gateway unavailable")
			if a.Gateway != nil {
				dispatchErr = acl.DispatchToExternalAgency(ctx, a.Gateway, acl.AgencyDispatchEnvelope{
					TargetAgency:   channel,
					Mode:           acl.ModeRealtimeREST,
					IdempotencyKey: idempKey,
					CanonicalJSON:  payload,
				}, func(ctx context.Context, payload []byte) error {
					return errors.New("agency transport unavailable")
				})
			}

			// Log the dispatch attempt
			status := "DISPATCHED"
			if dispatchErr != nil {
				if errors.Is(dispatchErr, acl.ErrQueuedToDLQ) {
					status = "QUEUED"
				} else {
					status = "FAILED"
				}
			}
			logged, logErr := sqlcgen.New(a.Pool).InsertNotificationServiceLog(ctx, sqlcgen.InsertNotificationServiceLogParams{
				ComplaintID:            cid,
				RecipientType:          "RESPONDENT_ADVOCATE",
				Channel:                channel,
				RecipientAddressMasked: "***@law-ke.example",
				ProviderMessageID:      pgtype.Text{String: idempKey, Valid: true},
				DeliveryStatus:         status,
			})
			if logErr != nil {
				errs <- logErr
				return
			}
			if dispatchErr == nil && logged.DispatchedAt != nil {
				successMu.Lock()
				if firstSuccessTime.IsZero() || logged.DispatchedAt.Before(firstSuccessTime) {
					firstSuccessTime = *logged.DispatchedAt
				}
				successMu.Unlock()
			}
		}(ch)
	}
	wg.Wait()
	close(errs)

	for e := range errs {
		if e != nil {
			return time.Time{}, e
		}
	}

	if firstSuccessTime.IsZero() {
		return time.Time{}, errors.New("no channel delivered the notice")
	}

	// Persist the first confirmed service so the database deadline (trigger in
	// 006_e2e_wiring.sql) and this workflow's timer use the same instant. On an
	// activity retry the stored value wins, so the deadline never moves.
	q := sqlcgen.New(a.Pool)
	served, err := q.RecordSection53Service(ctx, sqlcgen.RecordSection53ServiceParams{
		ServedAt:    firstSuccessTime,
		ComplaintID: cid,
	})
	switch {
	case err == nil && served.S53NoticeServedAt != nil:
		return served.S53NoticeServedAt.UTC(), nil
	case errors.Is(err, pgx.ErrNoRows):
		existing, getErr := q.GetComplaintByID(ctx, cid)
		if getErr != nil {
			return time.Time{}, fmt.Errorf("read recorded s53 service: %w", getErr)
		}
		if existing.S53NoticeServedAt == nil {
			return time.Time{}, errors.New("s53 service could not be recorded")
		}
		return existing.S53NoticeServedAt.UTC(), nil
	case err != nil:
		return time.Time{}, fmt.Errorf("record s53 service: %w", err)
	default:
		return time.Time{}, errors.New("s53 service could not be recorded")
	}
}

func (a *StatutoryActivities) AppendSection53Contempt(ctx context.Context, complaintID string) error {
	cid, err := uuid.Parse(complaintID)
	if err != nil {
		return fmt.Errorf("invalid complaint_id: %w", err)
	}
	return a.withAuditTx(ctx, func(q *sqlcgen.Queries) error {
		_, err := q.AppendSection53ContemptCount(ctx, cid)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return a.appendMerkleAuditTx(ctx, q, "temporal-worker", "SUPERVISOR", "APPEND_S53_CONTEMPT", "complaint_allegations", cid, map[string]string{"soppec": "NO_ACC_RESPONSE"})
	})
}

func (a *StatutoryActivities) TransitionToAwaitingSupervisor(ctx context.Context, complaintID string) error {
	cid, err := uuid.Parse(complaintID)
	if err != nil {
		return fmt.Errorf("invalid complaint_id: %w", err)
	}
	return a.withAuditTx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.TransitionComplaintState(ctx, sqlcgen.TransitionComplaintStateParams{
			ComplaintID: cid,
			Column2:     "AWAITING_SUPERVISOR",
		}); err != nil {
			return err
		}
		return a.appendMerkleAuditTx(ctx, q, "temporal-worker", "COUNSEL", "TRANSITION_AWAITING_SUPERVISOR", "complaints", cid, map[string]string{"state": "AWAITING_SUPERVISOR"})
	})
}

func (a *StatutoryActivities) ApplyApprovedDisposition(ctx context.Context, complaintID, disposition, approverID string) error {
	cid, err := uuid.Parse(complaintID)
	if err != nil {
		return fmt.Errorf("invalid complaint_id: %w", err)
	}
	return a.withAuditTx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.TransitionComplaintState(ctx, sqlcgen.TransitionComplaintStateParams{
			ComplaintID: cid,
			Column2:     disposition,
		}); err != nil {
			return err
		}
		return a.appendMerkleAuditTx(ctx, q, approverID, "SUPERVISOR", "APPLY_APPROVED_DISPOSITION", "complaints", cid, map[string]string{"disposition": disposition})
	})
}

func (a *StatutoryActivities) EscalateDefaultedSettlementActivity(ctx context.Context, complaintID string) error {
	return a.ApplyApprovedDisposition(ctx, complaintID, "TRIBUNAL_PROSECUTION", "temporal-ihadr-watchdog")
}

func (a *StatutoryActivities) CloseReconciledComplaintActivity(ctx context.Context, complaintID string) error {
	return a.ApplyApprovedDisposition(ctx, complaintID, "CLOSED_RECONCILED", "temporal-ihadr-watchdog")
}

// PrepareManuallyApprovedCoGSActivity commits the approval before the signing activity.
func (a *StatutoryActivities) PrepareManuallyApprovedCoGSActivity(ctx context.Context, cogsID, advocateID string) error {
	cogUUID, err := uuid.Parse(cogsID)
	if err != nil {
		return fmt.Errorf("invalid cogs_id: %w", err)
	}
	advUUID, err := uuid.Parse(advocateID)
	if err != nil {
		return fmt.Errorf("invalid advocate_id: %w", err)
	}
	q := sqlcgen.New(a.Pool)
	n, err := q.PrepareManuallyApprovedCoGS(ctx, sqlcgen.PrepareManuallyApprovedCoGSParams{
		CogsID: cogUUID, AdvocateID: advUUID,
	})
	if err != nil || n == 1 {
		return err
	}

	// A retry after commit (or an already approved request) must keep its original metadata.
	req, err := q.GetCoGSRequestByID(ctx, cogUUID)
	if err != nil {
		return err
	}
	if req.AdvocateID != advUUID || req.Status != "APPROVED" {
		return errors.New("CoGS request is not eligible for manual approval")
	}
	return nil
}

func (a *StatutoryActivities) IssueAndSignCoGSActivity(ctx context.Context, cogsID, advocateID string) error {
	cogUUID, err := uuid.Parse(cogsID)
	if err != nil {
		return fmt.Errorf("invalid cogs_id: %w", err)
	}
	advUUID, err := uuid.Parse(advocateID)
	if err != nil {
		return fmt.Errorf("invalid advocate_id: %w", err)
	}
	activity.RecordHeartbeat(ctx, "signing_pqc_cogs")

	return a.withAuditTx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.LockCoGSClearanceInputs(ctx, advUUID); err != nil {
			return err
		}
		req, err := q.ClaimUnsignedCoGS(ctx, sqlcgen.ClaimUnsignedCoGSParams{CogsID: cogUUID, AdvocateID: advUUID})
		if errors.Is(err, pgx.ErrNoRows) {
			stored, err := q.GetCoGSRequestByID(ctx, cogUUID)
			if err != nil {
				return err
			}
			if stored.AdvocateID == advUUID && stored.Status == "APPROVED" && stored.SignedPdfWormKey.String != "" && stored.QrCborSignatureHex.String != "" {
				return nil
			}
			return errors.New("CoGS request is not issuable")
		}
		if err != nil {
			return err
		}
		if !req.CertificateSerial.Valid || req.CertificateSerial.String == "" {
			return fmt.Errorf("certificate serial not set")
		}
		if req.IssuedAt == nil || req.ExpiresAt == nil {
			return fmt.Errorf("issued_at or expires_at not set")
		}

		// M4: Re-check clearance before signing (excluding pending tribunal prosecution)
		facts, err := q.GetAdvocateCoGSClearanceFacts(ctx, advUUID)
		if err != nil {
			return fmt.Errorf("fetch advocate cogs facts: %w", err)
		}
		if facts.HasEnforcedSanction {
			return fmt.Errorf("issuance blocked: active DT sanction")
		}
		if facts.LskPractisingStatus != "ACTIVE" {
			return fmt.Errorf("issuance blocked: LSK practising status inactive")
		}
		if facts.HasUnansweredS53Contempt {
			return fmt.Errorf("issuance blocked: unanswered s.53 contempt")
		}

		// H1: Use stored serial and dates from database
		resp, err := a.Vault.SignCoGSCertificate(ctx, &vaultpb.SignCoGSCertificateRequest{
			CogsId:                cogsID,
			CertificateSerial:     req.CertificateSerial.String,
			AdvocateFullName:      facts.FullName,
			P105RollNumber:        facts.P105RollNumber,
			IssuedAtUtc:           req.IssuedAt.Format(time.RFC3339),
			ExpiresAtUtc:          req.ExpiresAt.Format(time.RFC3339),
			ApprovedByCounselName: "Automated Art. 47 Clearance",
		})
		if err != nil {
			return fmt.Errorf("vault sign cogs: %w", err)
		}

		if resp.GetSignedPdfWormKey() == "" || resp.GetQrCborSignatureHex() == "" {
			return errors.New("vault returned incomplete certificate")
		}
		if _, err := q.ApproveCoGSRequest(ctx, sqlcgen.ApproveCoGSRequestParams{
			CogsID:             cogUUID,
			SignedPdfWormKey:   pgtype.Text{String: resp.SignedPdfWormKey, Valid: true},
			QrCborSignatureHex: pgtype.Text{String: resp.QrCborSignatureHex, Valid: true},
		}); err != nil {
			return err
		}
		return a.appendMerkleAuditTx(ctx, q, "temporal-cogs", "COUNSEL", "COGS_PQC_ISSUED", "cogs_requests", cogUUID, map[string]string{"worm_key": resp.SignedPdfWormKey})
	})
}

func (a *StatutoryActivities) ExecuteOAISArchivalIfNoLegalHoldActivity(ctx context.Context, complaintID string) (string, error) {
	cid, err := uuid.Parse(complaintID)
	if err != nil {
		return "", fmt.Errorf("invalid complaint_id: %w", err)
	}
	activity.RecordHeartbeat(ctx, "checking_legal_hold_and_oais")

	c, err := sqlcgen.New(a.Pool).GetComplaintByID(ctx, cid)
	if err != nil {
		return "", fmt.Errorf("get complaint: %w", err)
	}
	if c.LegalHoldActive {
		return "SKIPPED_LEGAL_HOLD_ACTIVE", nil
	}

	resp, err := a.Vault.PackageOAISArchive(ctx, &vaultpb.PackageOAISArchiveRequest{
		ComplaintId:  complaintID,
		AccRefNumber: c.AccRefNumber,
	})
	if err != nil {
		return "", fmt.Errorf("vault package oais: %w", err)
	}

	if err := a.withAuditTx(ctx, func(q *sqlcgen.Queries) error {
		return a.appendMerkleAuditTx(ctx, q, "temporal-archival", "AUDITOR", "OAIS_SIP_ARCHIVED", "complaints", cid, map[string]string{"sip_key": resp.SipArchiveWormKey})
	}); err != nil {
		return "", err
	}
	return "ARCHIVED_OAIS_SIP", nil
}
