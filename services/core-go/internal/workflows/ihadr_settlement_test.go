package workflows

import (
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/testsuite"
	"testing"
	"time"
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
