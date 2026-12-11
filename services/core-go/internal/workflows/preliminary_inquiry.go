package workflows

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

const (
	TaskQueueStatutoryHighPriority = "ACCMIS_STATUTORY_HIGH_PRIORITY"

	SignalAdvocateResponse    = "ADVOCATE_RESPONSE_SIGNAL"
	SignalServiceRecorded     = "S53_SERVICE_RECORDED"
	SignalMakerRecommendation = "MAKER_RECOMMENDATION_SIGNAL"
	SignalSupervisorApproval  = "SUPERVISOR_APPROVAL_SIGNAL"
	QueryInquiryStatus        = "QUERY_INQUIRY_STATUS"
)

type ServiceRecordedSignal struct {
	ServedAt     time.Time `json:"served_at"`
	ResponseDays int       `json:"response_days"`
}

type PreliminaryInquiryInput struct {
	ComplaintID       string `json:"complaint_id"`
	AccRefNumber      string `json:"acc_ref_number"`
	AssignedCounselID string `json:"assigned_counsel_id"`
	NoticeWindowDays  int    `json:"notice_window_days"`
}

type AdvocateResponseSignal struct {
	SubmittedBySub string    `json:"submitted_by_sub"`
	SubmittedAt    time.Time `json:"submitted_at"`
}

type MakerRecommendationSignal struct {
	RecommendationID  string `json:"recommendation_id"`
	CounselID         string `json:"counsel_id"`
	TargetDisposition string `json:"target_disposition"`
	LegalOpinionNotes string `json:"legal_opinion_notes"`
}

type SupervisorApprovalSignal struct {
	SupervisorID     string `json:"supervisor_id"`
	SupervisorRole   string `json:"supervisor_role"`
	ACR              string `json:"acr"`
	Approved         bool   `json:"approved"`
	ReviewNotes      string `json:"review_notes"`
	RecommendationID string `json:"recommendation_id"`
}

type InquiryWorkflowSnapshot struct {
	Phase              string    `json:"phase"`
	DeadlineUTC        time.Time `json:"deadline_utc"`
	AdvocateResponded  bool      `json:"advocate_responded"`
	ContemptAppended   bool      `json:"contempt_appended"`
	PendingDisposition string    `json:"pending_disposition,omitempty"`
}

// StatutoryActivityContract enforces compile-time type safety between Workflow and Worker.
type StatutoryActivityContract interface {
	DispatchMultiChannelS53Notice(ctx context.Context, complaintID string) (time.Time, error)
	AppendSection53Contempt(ctx context.Context, complaintID string) error
	TransitionToAwaitingSupervisor(ctx context.Context, complaintID string) error
	ApplyApprovedDisposition(ctx context.Context, complaintID, disposition, approverID string) error
}

// PreliminaryInquiryWorkflow orchestrates the statutory s.53 response clock (R02)
// and enforces non-bypassable Maker-Checker Segregation of Duties (R39).
func PreliminaryInquiryWorkflow(ctx workflow.Context, in PreliminaryInquiryInput) (string, error) {
	logger := workflow.GetLogger(ctx)

	windowDays := in.NoticeWindowDays
	if windowDays <= 0 {
		windowDays = 14
	}

	state := InquiryWorkflowSnapshot{
		Phase: "DISPATCHING_S53_NOTICE",
	}

	if err := workflow.SetQueryHandler(ctx, QueryInquiryStatus, func() (InquiryWorkflowSnapshot, error) {
		return state, nil
	}); err != nil {
		return "", fmt.Errorf("register query handler: %w", err)
	}

	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		HeartbeatTimeout:    10 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    500 * time.Millisecond,
			BackoffCoefficient: 2.0,
			MaximumInterval:    30 * time.Second,
			MaximumAttempts:    5,
		},
	})

	var activities *StatutoryActivities
	var serviceTime time.Time
	serviceChan := workflow.GetSignalChannel(ctx, SignalServiceRecorded)
	if err := workflow.ExecuteActivity(actCtx, activities.DispatchMultiChannelS53Notice, in.ComplaintID).Get(ctx, &serviceTime); err != nil {
		logger.Warn("s53 notice dispatch did not confirm service; awaiting recorded service signal", "err", err)
		serviceTime = time.Time{}
	}

	// M5: Set deadline from confirmed service time (dispatch or record-service), never workflow init.
	if serviceTime.IsZero() {
		var sig ServiceRecordedSignal
		serviceChan.Receive(ctx, &sig)
		serviceTime = sig.ServedAt
		if sig.ResponseDays > 0 {
			windowDays = sig.ResponseDays
		}
	}
	if serviceTime.IsZero() {
		return "", fmt.Errorf("notice has no confirmed service time")
	}
	state.DeadlineUTC = serviceTime.Add(time.Duration(windowDays) * 24 * time.Hour)

	state.Phase = "AWAITING_ADVOCATE_S53_REPLY"
	replyChan := workflow.GetSignalChannel(ctx, SignalAdvocateResponse)
	for !state.AdvocateResponded {
		timerCtx, cancelTimer := workflow.WithCancel(ctx)
		waitDur := state.DeadlineUTC.Sub(workflow.Now(ctx))
		if waitDur < 0 {
			waitDur = 0
		}
		deadlineTimer := workflow.NewTimer(timerCtx, waitDur)
		timerFired := false
		serviceUpdated := false

		selector := workflow.NewSelector(ctx)
		selector.AddReceive(replyChan, func(c workflow.ReceiveChannel, _ bool) {
			var sig AdvocateResponseSignal
			c.Receive(ctx, &sig)
			state.AdvocateResponded = true
			cancelTimer()
		})
		selector.AddReceive(serviceChan, func(c workflow.ReceiveChannel, _ bool) {
			var sig ServiceRecordedSignal
			c.Receive(ctx, &sig)
			if !sig.ServedAt.IsZero() {
				days := windowDays
				if sig.ResponseDays > 0 {
					days = sig.ResponseDays
				}
				state.DeadlineUTC = sig.ServedAt.Add(time.Duration(days) * 24 * time.Hour)
			}
			serviceUpdated = true
			cancelTimer()
		})
		selector.AddFuture(deadlineTimer, func(_ workflow.Future) {
			var sig AdvocateResponseSignal
			if replyChan.ReceiveAsync(&sig) {
				state.AdvocateResponded = true
			}
			timerFired = true
		})
		selector.Select(ctx)
		if serviceUpdated {
			continue
		}
		if timerFired {
			break
		}
	}

	if !state.AdvocateResponded {
		logger.Info("14-day s.53 window expired; appending NO_ACC_RESPONSE contempt count", "acc_ref", in.AccRefNumber)
		if err := workflow.ExecuteActivity(actCtx, activities.AppendSection53Contempt, in.ComplaintID).Get(ctx, nil); err != nil {
			return "", fmt.Errorf("append s53 contempt: %w", err)
		}
		state.ContemptAppended = true
	}

	// Safe workflow versioning gate for zero-downtime deployments (R45)
	_ = workflow.GetVersion(ctx, "maker-checker-gate", workflow.DefaultVersion, 1)

	makerChan := workflow.GetSignalChannel(ctx, SignalMakerRecommendation)
	checkerChan := workflow.GetSignalChannel(ctx, SignalSupervisorApproval)

	for {
		state.Phase = "COUNSEL_INVESTIGATION"
		var rec MakerRecommendationSignal
		makerChan.Receive(ctx, &rec)

		if rec.CounselID == "" || rec.TargetDisposition == "" || rec.RecommendationID == "" {
			continue
		}

		state.Phase = "AWAITING_SUPERVISOR_CHECKER"
		state.PendingDisposition = rec.TargetDisposition
		if err := workflow.ExecuteActivity(actCtx, activities.TransitionToAwaitingSupervisor, in.ComplaintID).Get(ctx, nil); err != nil {
			return "", fmt.Errorf("transition awaiting supervisor: %w", err)
		}

		for {
			var approval SupervisorApprovalSignal
			checkerChan.Receive(ctx, &approval)

			// M6: Bind approval to the recommendation it reviewed
			if approval.RecommendationID != rec.RecommendationID {
				logger.Warn("Rejected approval for mismatched recommendation", "expected", rec.RecommendationID, "got", approval.RecommendationID)
				continue
			}

			// Strict Segregation of Duties & FIDO2 Step-Up Enforcement (R29, R39)
			if approval.SupervisorID == rec.CounselID || approval.SupervisorID == in.AssignedCounselID {
				logger.Warn("Rejected self-approval attempt", "actor", approval.SupervisorID)
				continue
			}
			if approval.ACR != "mfa" {
				logger.Warn("Rejected non-FIDO2/MFA supervisor decision", "actor", approval.SupervisorID)
				continue
			}

			if approval.Approved {
				if err := workflow.ExecuteActivity(actCtx, activities.ApplyApprovedDisposition, in.ComplaintID, rec.TargetDisposition, approval.SupervisorID).Get(ctx, nil); err != nil {
					return "", fmt.Errorf("apply disposition: %w", err)
				}
				state.Phase = "COMPLETED"
				return rec.TargetDisposition, nil
			}

			// Returned by Supervisor: break inner loop to await revised Maker recommendation
			state.PendingDisposition = ""
			break
		}
	}
}
