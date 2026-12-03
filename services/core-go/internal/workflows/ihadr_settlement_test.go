package workflows

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

func TestSettlementRetainsFutureVerification(t *testing.T) {
	for _, payCurrent := range []bool{true, false} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		first := env.Now().Add(time.Hour)
		second := first.Add(time.Hour)
		env.RegisterDelayedCallback(func() {
			env.SignalWorkflow(SignalInstallmentVerified, InstallmentVerifiedSignal{})
			env.SignalWorkflow(SignalInstallmentVerified, InstallmentVerifiedSignal{second})
		}, time.Minute)
		var acts *StatutoryActivities
		want := "DEFAULTED_ESCALATED_TO_DT"
		if payCurrent {
			env.RegisterDelayedCallback(func() { env.SignalWorkflow(SignalInstallmentVerified, InstallmentVerifiedSignal{first}) }, 2*time.Minute)
			env.OnActivity(acts.CloseReconciledComplaintActivity, mock.Anything, "case").Return(nil).Once()
			want = "CLOSED_RECONCILED"
		} else {
			env.OnActivity(acts.EscalateDefaultedSettlementActivity, mock.Anything, "case").Return(nil).Once()
		}
		env.ExecuteWorkflow(SafeHarborSettlementWorkflow, SafeHarborPlanInput{"case", []time.Time{first, second}, 1})
		var got string
		if err := env.GetWorkflowResult(&got); err != nil || got != want {
			t.Fatalf("got %s, %v; want %s", got, err, want)
		}
		if !payCurrent && env.Now().Before(first.Add(time.Hour)) {
			t.Fatal("escalated before grace expired")
		}
		env.AssertExpectations(t)
	}
}

func TestSettlementRejectsDuplicateDueDates(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	due := env.Now().Add(time.Hour).UTC()
	sameInstant := due.In(time.FixedZone("EAT", 3*60*60))
	env.ExecuteWorkflow(SafeHarborSettlementWorkflow, SafeHarborPlanInput{"case", []time.Time{due, sameInstant}, 1})
	var workflowErr *temporal.ApplicationError
	if err := env.GetWorkflowError(); !errors.As(err, &workflowErr) ||
		workflowErr.Type() != "DuplicateInstallmentDate" || !workflowErr.NonRetryable() {
		t.Fatalf("expected duplicate installment date error, got %v", err)
	}
}

func TestSettlementWithExistingTimerHistoryRejectsDuplicateBeforeClosure(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.OnGetVersion("reject-duplicate-installment-dates", workflow.DefaultVersion, 1).
		Return(workflow.DefaultVersion).Once()
	due := env.Now().Add(time.Hour)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalInstallmentVerified, InstallmentVerifiedSignal{due})
	}, time.Minute)
	env.ExecuteWorkflow(SafeHarborSettlementWorkflow, SafeHarborPlanInput{"case", []time.Time{due, due}, 1})
	var workflowErr *temporal.ApplicationError
	if err := env.GetWorkflowError(); !errors.As(err, &workflowErr) || workflowErr.Type() != "DuplicateInstallmentDate" {
		t.Fatalf("expected duplicate installment date error before closing, got %v", err)
	}
	env.AssertExpectations(t)
}
