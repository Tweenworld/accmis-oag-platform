package workflows

import (
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type SafeHarborPlanInput struct {
	ComplaintID      string      `json:"complaint_id"`
	InstallmentDates []time.Time `json:"installment_dates"`
	GracePeriodHours int         `json:"grace_period_hours"` // Default 72h
}

// InstallmentVerifiedSignal identifies which installment was verified by its due date.
type InstallmentVerifiedSignal struct {
	InstallmentDueDate time.Time `json:"installment_due_date"`
}

const SignalInstallmentVerified = "INSTALLMENT_VERIFIED_SIGNAL"

// SafeHarborSettlementWorkflow monitors agreed monthly restitution installments
// and auto-escalates to Tribunal prosecution upon confirmed default (R19).
func SafeHarborSettlementWorkflow(ctx workflow.Context, in SafeHarborPlanInput) (string, error) {
	duplicateDateErr := func() error {
		return temporal.NewNonRetryableApplicationError(
			"settlement installments must have distinct due dates", "DuplicateInstallmentDate", nil)
	}
	hasDuplicateDate := false
	seen := make(map[time.Time]bool, len(in.InstallmentDates))
	for _, dueDate := range in.InstallmentDates {
		key := dueDate.UTC()
		if seen[key] {
			hasDuplicateDate = true
			// An execution with existing timer history must still replay that history.
			if workflow.GetVersion(ctx, "reject-duplicate-installment-dates", workflow.DefaultVersion, 1) == 1 {
				return "", duplicateDateErr()
			}
			break
		}
		seen[key] = true
	}

	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5},
	})

	grace := time.Duration(in.GracePeriodHours) * time.Hour
	if grace <= 0 {
		grace = 72 * time.Hour
	}

	paidChan := workflow.GetSignalChannel(ctx, SignalInstallmentVerified)

	verified := make(map[time.Time]bool)
	record := func(sig InstallmentVerifiedSignal) {
		if !sig.InstallmentDueDate.IsZero() {
			verified[sig.InstallmentDueDate.UTC()] = true
		}
	}
	for _, dueDate := range in.InstallmentDates {
		if verified[dueDate.UTC()] {
			continue
		}
		deadline := dueDate.Add(grace)
		waitDur := deadline.Sub(workflow.Now(ctx))
		if waitDur < 0 {
			waitDur = time.Second
		}

		timerCtx, cancel := workflow.WithCancel(ctx)
		timer := workflow.NewTimer(timerCtx, waitDur)

		expired := false
		sel := workflow.NewSelector(ctx)
		sel.AddReceive(paidChan, func(c workflow.ReceiveChannel, _ bool) {
			var sig InstallmentVerifiedSignal
			c.Receive(ctx, &sig)
			record(sig)
		})
		sel.AddFuture(timer, func(_ workflow.Future) {
			var sig InstallmentVerifiedSignal
			for paidChan.ReceiveAsync(&sig) {
				record(sig)
			}
			expired = true
		})
		for !verified[dueDate.UTC()] && !expired {
			sel.Select(ctx)
		}
		cancel()
		paid := verified[dueDate.UTC()]
		var activities *StatutoryActivities
		if !paid {
			if err := workflow.ExecuteActivity(actCtx, activities.EscalateDefaultedSettlementActivity, in.ComplaintID).Get(ctx, nil); err != nil {
				return "", fmt.Errorf("escalate defaulted settlement: %w", err)
			}
			return "DEFAULTED_ESCALATED_TO_DT", nil
		}
	}

	// Existing executions can replay their timers but must fail before scheduling a new closure.
	if hasDuplicateDate && workflow.GetVersion(ctx, "block-duplicate-installment-closure", workflow.DefaultVersion, 1) == 1 {
		return "", duplicateDateErr()
	}

	var activities *StatutoryActivities
	if err := workflow.ExecuteActivity(actCtx, activities.CloseReconciledComplaintActivity, in.ComplaintID).Get(ctx, nil); err != nil {
		return "", fmt.Errorf("close reconciled complaint: %w", err)
	}
	return "CLOSED_RECONCILED", nil
}
