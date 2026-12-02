package workflows

import (
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type ArchivalLifecycleInput struct {
	ComplaintID      string `json:"complaint_id"`
	RetentionDays    int    `json:"retention_days"` // Default 90 days post-closure
}

// ArchivalLifecycleWorkflow waits out the post-closure retention window and
// packages the closed docket into an ISO 14721 OAIS 2050 SIP if no Legal Hold exists (R35).
func ArchivalLifecycleWorkflow(ctx workflow.Context, in ArchivalLifecycleInput) (string, error) {
	days := in.RetentionDays
	if days <= 0 {
		days = 90
	}
	if err := workflow.Sleep(ctx, time.Duration(days)*24*time.Hour); err != nil {
		return "", err
	}

	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})

	var activities *StatutoryActivities
	var status string
	if err := workflow.ExecuteActivity(actCtx, activities.ExecuteOAISArchivalIfNoLegalHoldActivity, in.ComplaintID).Get(ctx, &status); err != nil {
		return "", err
	}
	return status, nil
}
