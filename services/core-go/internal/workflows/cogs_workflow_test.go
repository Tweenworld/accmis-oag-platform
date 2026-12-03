package workflows

import (
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/testsuite"
)

func TestCoGSManualReviewPreparesApprovalBeforeSigning(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	var activities *StatutoryActivities
	prepare := env.OnActivity(activities.PrepareManuallyApprovedCoGSActivity, mock.Anything, "request", "advocate").Return(nil).Once()
	sign := env.OnActivity(activities.IssueAndSignCoGSActivity, mock.Anything, "request", "advocate").Return(nil).Once()
	env.InOrderMockCalls(prepare, sign)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalCoGSManualReview, "APPROVED")
	}, time.Minute)

	env.ExecuteWorkflow(CoGSIssuanceWorkflow, CoGSWorkflowInput{"request", "advocate", true})
	var status string
	if err := env.GetWorkflowResult(&status); err != nil || status != "APPROVED" {
		t.Fatalf("expected approved workflow, got %q, %v", status, err)
	}
	env.AssertExpectations(t)
}
