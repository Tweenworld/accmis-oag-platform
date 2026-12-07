package outbox

import (
	"context"

	"accmis-oag-platform/core-go/internal/workflows"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
)

// TemporalStarter starts workflows through a Temporal client.
type TemporalStarter struct {
	Client client.Client
}

// StartSection53 starts PreliminaryInquiryWorkflow with a deterministic id. Reuse is
// rejected so a duplicate start surfaces as WorkflowExecutionAlreadyStarted.
func (s TemporalStarter) StartSection53(ctx context.Context, workflowID string, in workflows.PreliminaryInquiryInput) error {
	_, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       workflowID,
		TaskQueue:                workflows.TaskQueueStatutoryHighPriority,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
	}, workflows.PreliminaryInquiryWorkflow, in)
	return err
}
