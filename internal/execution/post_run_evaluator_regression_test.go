package execution

import (
	"context"
	"testing"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestEvaluatePostRunDecisionStopsOnEscalationTriggerBeforeEvaluator(t *testing.T) {
	cfg := configx.Default()
	cfg.Evaluator.Enabled = true
	cfg.Evaluator.PostRun.Enabled = true

	run := &schema.RunRecord{
		TaskState: schema.TaskDone,
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "Security approval is still required before proceeding.",
			Questions: []string{"Do you want me to continue without security approval?"},
		},
	}
	mission := &schema.Mission{
		EscalationTriggers: []string{"security approval"},
	}

	decision, err := evaluatePostRunDecision(context.Background(), cfg, run, mission, func(schema.Config) (postRunAssessor, error) {
		t.Fatal("evaluator should not be built when an escalation trigger already matched")
		return nil, nil
	})
	if err != nil {
		t.Fatalf("evaluatePostRunDecision(): %v", err)
	}
	if decision.ShouldContinue {
		t.Fatalf("decision.ShouldContinue = true, want false (%+v)", decision)
	}
	if decision.Reason != "escalation_trigger:security approval" {
		t.Fatalf("decision.Reason = %q", decision.Reason)
	}
}
