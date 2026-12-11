package httptransport

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/domain"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"accmis-oag-platform/core-go/internal/workflows"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/client"
)

var (
	eatZone = time.FixedZone("EAT", 3*3600)
	bufPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}
)

const evidenceChunkSize = 1 << 20 // 1 MiB gRPC stream chunks

func RegisterVaultRoutes(
	api huma.API,
	pool *pgxpool.Pool,
	vault vaultpb.SovereignVaultServiceClient,
	temporalClient client.Client,
	auth ActorAuth,
) {
	// 1. Evidence Act Cap 80 s.106B Sealing & Zero-Custody Policy (R07, R14)
	huma.Register(api, huma.Operation{
		OperationID:   "seal-evidence",
		Security:      actorSecurity(),
		Middlewares:   huma.Middlewares{auth.requireActor(api, false)},
		Method:        http.MethodPost,
		Path:          "/api/v1/evidence/seal",
		DefaultStatus: http.StatusCreated,
		Summary:       "CDR sanitize and seal evidence in SeaweedFS WORM",
	}, func(ctx context.Context, in *struct {
		Body struct {
			ComplaintOrHelpformRef     string `json:"complaint_or_helpform_ref" required:"true"`
			OriginalFilename           string `json:"original_filename" required:"true"`
			MimeType                   string `json:"mime_type" required:"true"`
			PayloadBase64              string `json:"payload_base64" required:"true"`
			IntakeChannel              string `json:"intake_channel" required:"true"`
			IsPhysicalOriginalReturned bool   `json:"is_physical_original_returned"`
			PhysicalExhibitBagBarcode  string `json:"physical_exhibit_bag_barcode"`
		}
	}) (*struct {
		Body struct {
			EvidenceID              string `json:"evidence_id"`
			SeaweedWormKey          string `json:"seaweed_worm_key"`
			Sha256Digest            string `json:"sha256_digest"`
			S106BCertificateWormKey string `json:"s106b_certificate_worm_key"`
			SanitizedByteSize       int64  `json:"sanitized_byte_size"`
			SealedAtUtc             string `json:"sealed_at_utc"`
		}
	}, error) {
		actor := actorFromContext(ctx)
		if !in.Body.IsPhysicalOriginalReturned && strings.TrimSpace(in.Body.PhysicalExhibitBagBarcode) == "" {
			return nil, huma.Error422UnprocessableEntity("ERR_MISSING_EXHIBIT_BAG_BARCODE: physical original retained without serialized barcode bag")
		}

		rawBytes, err := base64.StdEncoding.DecodeString(in.Body.PayloadBase64)
		if err != nil || len(rawBytes) == 0 {
			return nil, huma.Error400BadRequest("invalid or empty payload_base64")
		}

		if vault == nil {
			return nil, huma.Error503ServiceUnavailable("crypto-vault-rust gRPC client unavailable")
		}

		sealCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()

		stream, err := vault.SealEvidence(sealCtx)
		if err != nil {
			return nil, huma.Error502BadGateway("failed to open vault SealEvidence stream", err)
		}

		evID := uuid.New().String()
		if err := stream.Send(&vaultpb.SealEvidenceRequest{
			Payload: &vaultpb.SealEvidenceRequest_Metadata{
				Metadata: &vaultpb.SealEvidenceMetadata{
					EvidenceId:                 evID,
					ComplaintOrHelpformRef:     in.Body.ComplaintOrHelpformRef,
					OriginalFilename:           in.Body.OriginalFilename,
					MimeType:                   in.Body.MimeType,
					UploaderSub:                actor.Subject,
					IntakeChannel:              in.Body.IntakeChannel,
					IsPhysicalOriginalReturned: in.Body.IsPhysicalOriginalReturned,
					PhysicalExhibitBagBarcode:  in.Body.PhysicalExhibitBagBarcode,
					DeclaredByteSize:           int64(len(rawBytes)),
				},
			},
		}); err != nil {
			return nil, huma.Error502BadGateway("failed to send SealEvidence metadata", err)
		}

		for offset := 0; offset < len(rawBytes); offset += evidenceChunkSize {
			end := min(offset+evidenceChunkSize, len(rawBytes))
			if err := stream.Send(&vaultpb.SealEvidenceRequest{
				Payload: &vaultpb.SealEvidenceRequest_Chunk{Chunk: rawBytes[offset:end]},
			}); err != nil {
				return nil, huma.Error502BadGateway("failed to stream evidence chunk", err)
			}
		}

		resp, err := stream.CloseAndRecv()
		if err != nil {
			return nil, huma.Error502BadGateway("vault SealEvidence failed", err)
		}

		out := &struct {
			Body struct {
				EvidenceID              string `json:"evidence_id"`
				SeaweedWormKey          string `json:"seaweed_worm_key"`
				Sha256Digest            string `json:"sha256_digest"`
				S106BCertificateWormKey string `json:"s106b_certificate_worm_key"`
				SanitizedByteSize       int64  `json:"sanitized_byte_size"`
				SealedAtUtc             string `json:"sealed_at_utc"`
			}
		}{}
		out.Body.EvidenceID = evID
		out.Body.SeaweedWormKey = resp.SeaweedWormKey
		out.Body.Sha256Digest = resp.Sha256Digest
		out.Body.S106BCertificateWormKey = resp.S106BCertificateWormKey
		out.Body.SanitizedByteSize = resp.SanitizedByteSize
		out.Body.SealedAtUtc = resp.SealedAtUtc
		return out, nil
	})

	// 2. Zero-Download Watermarked Canvas Tile Stream (R29, R31)
	resolver := clientIPResolverFromEnv()
	huma.Register(api, huma.Operation{
		OperationID: "render-dlp-tile",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{auth.requireActor(api, true), resolver.Middleware},
		Method:      http.MethodGet,
		Path:        "/api/v1/workbench/complaints/{complaintId}/tiles",
		Summary:     "Render 512x512 PNG canvas tile with Staff-ID/IP/EAT canary watermark",
	}, func(ctx context.Context, in *struct {
		ComplaintID string `path:"complaintId" format:"uuid"`
		WormKey     string `query:"worm_key" required:"true"`
		Page        int32  `query:"page" default:"1" minimum:"1"`
		TileX       int32  `query:"tile_x" default:"0" minimum:"0"`
		TileY       int32  `query:"tile_y" default:"0" minimum:"0"`
	}) (*struct {
		CacheControl string `header:"Cache-Control"`
		Body         struct {
			TilePngBase64 string `json:"tile_png_base64"`
			TotalPages    int32  `json:"total_pages"`
			GridCols      int32  `json:"grid_cols"`
			GridRows      int32  `json:"grid_rows"`
		}
	}, error) {
		actor := actorFromContext(ctx)
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid complaintId")
		}
		c, err := sqlcgen.New(pool).GetComplaintByID(ctx, cid)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, huma.Error404NotFound("complaint not found")
			}
			return nil, huma.Error500InternalServerError("failed to load complaint", err)
		}

		if err := domain.RequireCoIAttestationSigned(c.CoiAttestationSignedAt); err != nil {
			return nil, huma.Error403Forbidden("COI_ATTESTATION_REQUIRED: digital non-conflict attestation must be signed before viewing evidence")
		}
		if c.SecurityTier == "RESTRICTED_ETHICAL_WALL" {
			if actor.ACR != "mfa" {
				return nil, huma.Error403Forbidden("STEP_UP_MFA_REQUIRED")
			}
			if !slices.Contains(c.EthicalWallPanelSubs, actor.Subject) {
				return nil, huma.Error403Forbidden("ERR_ETHICAL_WALL_DENIED: actor not assigned to restricted VIP panel")
			}
		}

		if vault == nil {
			return nil, huma.Error503ServiceUnavailable("crypto-vault-rust gRPC client unavailable")
		}

		resp, err := vault.RenderWatermarkedTile(ctx, &vaultpb.RenderWatermarkedTileRequest{
			SeaweedWormKey: in.WormKey,
			PageNumber:     in.Page,
			TileX:          in.TileX,
			TileY:          in.TileY,
			TileSizePx:     512,
			ViewerStaffId:  actor.Subject,
			ViewerFullName: actor.Role,
			ViewerIpAddr:   clientKey(ctx),
			RenderedAtEat:  time.Now().In(eatZone).Format(time.RFC3339),
		})
		if err != nil {
			return nil, huma.Error502BadGateway("vault RenderWatermarkedTile failed", err)
		}

		buf := bufPool.Get().(*bytes.Buffer)
		buf.Reset()
		defer bufPool.Put(buf)

		enc := base64.NewEncoder(base64.StdEncoding, buf)
		_, _ = enc.Write(resp.WatermarkedPngBytes)
		_ = enc.Close()

		out := &struct {
			CacheControl string `header:"Cache-Control"`
			Body         struct {
				TilePngBase64 string `json:"tile_png_base64"`
				TotalPages    int32  `json:"total_pages"`
				GridCols      int32  `json:"grid_cols"`
				GridRows      int32  `json:"grid_rows"`
			}
		}{CacheControl: "no-store"}
		out.Body.TilePngBase64 = buf.String()
		out.Body.TotalPages = resp.TotalPages
		out.Body.GridCols = resp.GridCols
		out.Body.GridRows = resp.GridRows
		return out, nil
	})

	// 3. Maker-Checker Supervisory Batch Approval (R39)
	huma.Register(api, huma.Operation{
		OperationID: "supervisor-batch-approve",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{auth.requireActor(api, true)},
		Method:      http.MethodPost,
		Path:        "/api/v1/workbench/supervisor/batch-approve",
		Summary:     "Signal pending Temporal inquiry workflows with MFA supervisor approval",
	}, func(ctx context.Context, in *struct {
		Body struct {
			Items []struct {
				ComplaintID      string `json:"complaint_id" format:"uuid" required:"true"`
				AccRefNumber     string `json:"acc_ref_number"`
				RecommendationID string `json:"recommendation_id" required:"true"`
				Approved         bool   `json:"approved"`
				ReviewNotes      string `json:"review_notes"`
			} `json:"items" required:"true"`
		}
	}) (*struct {
		Body struct {
			Items []struct {
				ComplaintID string `json:"complaint_id"`
				Accepted    bool   `json:"accepted"`
				Error       string `json:"error,omitempty"`
			} `json:"items"`
			Dispatched int `json:"dispatched"`
			Failed     int `json:"failed"`
		}
	}, error) {
		actor := actorFromContext(ctx)
		if actor.Role != "SUPERVISOR" && actor.Role != "COMMISSIONER" {
			return nil, huma.Error403Forbidden("ERR_MAKER_CHECKER_VIOLATION: SUPERVISOR or COMMISSIONER role required")
		}
		if actor.ACR != "mfa" {
			return nil, huma.Error403Forbidden("STEP_UP_MFA_REQUIRED")
		}
		if temporalClient == nil {
			return nil, huma.Error503ServiceUnavailable("temporal client unavailable")
		}

		var results []struct {
			ComplaintID string `json:"complaint_id"`
			Accepted    bool   `json:"accepted"`
			Error       string `json:"error,omitempty"`
		}
		dispatched, failed := 0, 0
		for _, item := range in.Body.Items {
			sig := workflows.SupervisorApprovalSignal{
				SupervisorID:     actor.Subject,
				SupervisorRole:   actor.Role,
				ACR:              actor.ACR,
				Approved:         item.Approved,
				ReviewNotes:      item.ReviewNotes,
				RecommendationID: item.RecommendationID,
			}
			err := temporalClient.SignalWorkflow(ctx, "inquiry-"+item.ComplaintID, "", workflows.SignalSupervisorApproval, sig)
			accepted := err == nil
			if accepted {
				dispatched++
				results = append(results, struct {
					ComplaintID string `json:"complaint_id"`
					Accepted    bool   `json:"accepted"`
					Error       string `json:"error,omitempty"`
				}{ComplaintID: item.ComplaintID, Accepted: true})
			} else {
				failed++
				results = append(results, struct {
					ComplaintID string `json:"complaint_id"`
					Accepted    bool   `json:"accepted"`
					Error       string `json:"error,omitempty"`
				}{ComplaintID: item.ComplaintID, Accepted: false, Error: err.Error()})
			}
		}

		out := &struct {
			Body struct {
				Items []struct {
					ComplaintID string `json:"complaint_id"`
					Accepted    bool   `json:"accepted"`
					Error       string `json:"error,omitempty"`
				} `json:"items"`
				Dispatched int `json:"dispatched"`
				Failed     int `json:"failed"`
			}
		}{}
		out.Body.Items = results
		out.Body.Dispatched = dispatched
		out.Body.Failed = failed
		return out, nil
	})

	// 4. Dual-Custody E-Discovery Subpoena Bundle Export (R34)
	huma.Register(api, huma.Operation{
		OperationID:   "export-ediscovery-subpoena",
		Security:      actorSecurity(),
		Middlewares:   huma.Middlewares{auth.requireActor(api, false)},
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/ediscovery/export",
		DefaultStatus: http.StatusCreated,
		Summary:       "Generate dual-custody Bates-stamped PDF/A-1b subpoena bundle",
	}, func(ctx context.Context, in *struct {
		ApprovalToken string `header:"X-Subpoena-Approval" required:"true"`
		// Already verified by requireActor; forwarded so the vault can verify it independently.
		Authorization string `header:"Authorization"`
		Body          struct {
			SubpoenaReference   string   `json:"subpoena_reference" required:"true"`
			RequestingAuthority string   `json:"requesting_authority" required:"true"`
			BatesPrefix         string   `json:"bates_prefix" required:"true"`
			ComplaintRefs       []string `json:"complaint_refs" required:"true"`
		}
	}) (*struct {
		Body struct {
			BundleWormKey   string `json:"bundle_worm_key"`
			BundleSha256    string `json:"bundle_sha256_digest"`
			TotalBatesPages int32  `json:"total_bates_pages"`
			FirstBatesStamp string `json:"first_bates_stamp"`
			LastBatesStamp  string `json:"last_bates_stamp"`
		}
	}, error) {
		actor := actorFromContext(ctx)
		proof, err := auth.verifier.Verify(ctx, in.ApprovalToken)
		var approval struct {
			Type  string `json:"typ"`
			ACR   string `json:"acr"`
			Grant struct {
				Reference  string   `json:"subpoena_reference"`
				Complaints []string `json:"complaint_refs"`
				Requester  string   `json:"requester_sub"`
			} `json:"subpoena_export_approval"`
		}
		if err != nil || proof.Claims(&approval) != nil || approval.Type != "Bearer" ||
			approval.Grant.Requester != actor.Subject || approval.Grant.Reference != in.Body.SubpoenaReference ||
			len(approval.Grant.Complaints) == 0 {
			return nil, huma.Error403Forbidden("invalid subpoena approval")
		}
		approved := slices.Clone(approval.Grant.Complaints)
		requested := slices.Clone(in.Body.ComplaintRefs)
		slices.Sort(approved)
		slices.Sort(requested)
		if !slices.Equal(approved, requested) {
			return nil, huma.Error403Forbidden("approval does not cover requested complaints")
		}
		if err := domain.ValidateSubpoenaDualCustody(actor.Subject, proof.Subject, approval.ACR, in.Body.SubpoenaReference); err != nil {
			return nil, huma.Error403Forbidden(err.Error())
		}
		requesterToken, ok := bearerToken(in.Authorization)
		if !ok {
			return nil, huma.Error401Unauthorized("valid Keycloak access token required")
		}
		if vault == nil {
			return nil, huma.Error503ServiceUnavailable("crypto-vault-rust gRPC client unavailable")
		}

		expCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		// The vault re-verifies both tokens against Keycloak itself (defense in depth): it does
		// not trust these subjects merely because core-go asserts them.
		resp, err := vault.ExportSubpoenaBundle(expCtx, &vaultpb.ExportSubpoenaBundleRequest{
			SubpoenaReference:        in.Body.SubpoenaReference,
			RequestingAuthority:      in.Body.RequestingAuthority,
			RequesterSub:             actor.Subject,
			BreakGlassApproverSub:    proof.Subject,
			BatesPrefix:              in.Body.BatesPrefix,
			ComplaintRefs:            in.Body.ComplaintRefs,
			RequesterAccessToken:     requesterToken,
			DualCustodyApprovalToken: in.ApprovalToken,
		})
		if err != nil {
			return nil, huma.Error502BadGateway("vault ExportSubpoenaBundle failed", err)
		}

		out := &struct {
			Body struct {
				BundleWormKey   string `json:"bundle_worm_key"`
				BundleSha256    string `json:"bundle_sha256_digest"`
				TotalBatesPages int32  `json:"total_bates_pages"`
				FirstBatesStamp string `json:"first_bates_stamp"`
				LastBatesStamp  string `json:"last_bates_stamp"`
			}
		}{}
		out.Body.BundleWormKey = resp.BundleWormKey
		out.Body.BundleSha256 = resp.BundleSha256Digest
		out.Body.TotalBatesPages = resp.TotalBatesPages
		out.Body.FirstBatesStamp = resp.FirstBatesStamp
		out.Body.LastBatesStamp = resp.LastBatesStamp
		return out, nil
	})
}
