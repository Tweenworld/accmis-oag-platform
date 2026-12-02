package workflows

import (
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type CoGSWorkflowInput struct {
	CoGSID          string `json:"cogs_id"`
	AdvocateID      string `json:"advocate_id"`
	RequiresReview  bool   `json:"requires_review"`
}

const SignalCoGSManualReview = "COGS_MANUAL_REVIEW_SIGNAL"

// CoGSIssuanceWorkflow handles instant automated CoGS issuance or pauses
// for Senior State Counsel edge-case clearance under Art. 47 (R08, R09).
func CoGSIssuanceWorkflow(ctx workflow.Context, in CoGSWorkflowInput) (string, error) {
	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5},
	})

	if in.RequiresReview {
		reviewChan := workflow.GetSignalChannel(ctx, SignalCoGSManualReview)
		var decision string
		reviewChan.Receive(ctx, &decision)
		if decision != "APPROVED" {
			return "DENIED", nil
		}
	}

	var activities *StatutoryActivities
	if err := workflow.ExecuteActivity(actCtx, activities.IssueAndSignCoGSActivity, in.CoGSID, in.AdvocateID).Get(ctx, nil); err != nil {
		return "", err
	}
	return "APPROVED", nil
}
