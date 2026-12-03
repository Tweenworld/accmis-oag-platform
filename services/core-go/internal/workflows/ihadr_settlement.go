package workflows

import (
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type SafeHarborPlanInput struct {
	ComplaintID        string      `json:"complaint_id"`
	InstallmentDates   []time.Time `json:"installment_dates"`
	GracePeriodHours   int         `json:"grace_period_hours"` // Default 72h
}

// InstallmentVerifiedSignal identifies which installment was verified by its due date.
type InstallmentVerifiedSignal struct {
	InstallmentDueDate time.Time `json:"installment_due_date"`
}

const SignalInstallmentVerified = "INSTALLMENT_VERIFIED_SIGNAL"

// SafeHarborSettlementWorkflow monitors agreed monthly restitution installments
// and auto-escalates to Tribunal prosecution upon confirmed default (R19).
func SafeHarborSettlementWorkflow(ctx workflow.Context, in SafeHarborPlanInput) (string, error) {
	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5},
	})

	grace := time.Duration(in.GracePeriodHours) * time.Hour
	if grace <= 0 {
		grace = 72 * time.Hour
	}

	paidChan := workflow.GetSignalChannel(ctx, SignalInstallmentVerified)

	for _, dueDate := range in.InstallmentDates {
		deadline := dueDate.Add(grace)
		waitDur := deadline.Sub(workflow.Now(ctx))
		if waitDur < 0 {
			waitDur = time.Second
		}

		timerCtx, cancel := workflow.WithCancel(ctx)
		timer := workflow.NewTimer(timerCtx, waitDur)

		paid := false
		sel := workflow.NewSelector(ctx)
		sel.AddReceive(paidChan, func(c workflow.ReceiveChannel, _ bool) {
			var sig InstallmentVerifiedSignal
			c.Receive(ctx, &sig)
			// Only mark paid if the signal matches the current installment's due date
			if !sig.InstallmentDueDate.IsZero() && sig.InstallmentDueDate.Equal(dueDate) {
				paid = true
				cancel()
			}
			// Mismatched signals are ignored (discarded)
		})
		sel.AddFuture(timer, func(_ workflow.Future) {
			var sig InstallmentVerifiedSignal
			if paidChan.ReceiveAsync(&sig) {
				if !sig.InstallmentDueDate.IsZero() && sig.InstallmentDueDate.Equal(dueDate) {
					paid = true
				}
			}
		})
		sel.Select(ctx)

		var activities *StatutoryActivities
		if !paid {
			if err := workflow.ExecuteActivity(actCtx, activities.EscalateDefaultedSettlementActivity, in.ComplaintID).Get(ctx, nil); err != nil {
				return "", fmt.Errorf("escalate defaulted settlement: %w", err)
			}
			return "DEFAULTED_ESCALATED_TO_DT", nil
		}
	}

	var activities *StatutoryActivities
	if err := workflow.ExecuteActivity(actCtx, activities.CloseReconciledComplaintActivity, in.ComplaintID).Get(ctx, nil); err != nil {
		return "", fmt.Errorf("close reconciled complaint: %w", err)
	}
	return "CLOSED_RECONCILED", nil
}
