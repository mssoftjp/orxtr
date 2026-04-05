package execution

import (
	"context"
	"testing"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestMergeGateFailureActions(t *testing.T) {
	cases := []struct {
		name    string
		static  string
		triaged string
		want    string
	}{
		{"explicit escalate stays escalate", schema.GateFailureEscalate, schema.GateFailureIgnore, schema.GateFailureEscalate},
		{"retry can downgrade to ignore", schema.GateFailureRetry, schema.GateFailureIgnore, schema.GateFailureIgnore},
		{"ignore stays ignore on retry suggestion", schema.GateFailureIgnore, schema.GateFailureRetry, schema.GateFailureIgnore},
		{"ignore can upgrade to escalate", schema.GateFailureIgnore, schema.GateFailureEscalate, schema.GateFailureEscalate},
		{"retry stays retry when triage is retry", schema.GateFailureRetry, schema.GateFailureRetry, schema.GateFailureRetry},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MergeGateFailureActions(tc.static, tc.triaged); got != tc.want {
				t.Fatalf("MergeGateFailureActions(%q,%q) = %q, want %q", tc.static, tc.triaged, got, tc.want)
			}
		})
	}
}

func TestEvaluateGateTriageAllowsFlakyIgnoreForRetryGate(t *testing.T) {
	cfg := schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:    true,
			GateTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}
	current := &schema.RunRecord{
		RunID:             "run_1",
		AutoContinue:      true,
		ProviderSessionID: "session",
		Result: &schema.ProviderResult{
			SummaryMD: "gate failed",
		},
	}
	m := &schema.Mission{Goal: "Ship endpoint"}
	results := []mission.GateResult{{
		Name:          "test",
		Passed:        false,
		ExitCode:      1,
		FailureAction: schema.GateFailureRetry,
	}}

	decision, err := evaluateGateTriage(context.Background(), cfg, current, m, results, func(schema.Config) (gateTriageAssessor, error) {
		return fakeGateTriageAssessor{
			result: &evaluator.GateTriageCallResult{
				Triage: &evaluator.GateTriageResult{
					Gates: []evaluator.GateTriageAssessment{{
						Name:              "test",
						FailureType:       "flaky",
						RecommendedAction: schema.GateFailureIgnore,
						Confidence:        0.9,
					}},
				},
			},
		}, nil
	})
	if err != nil {
		t.Fatalf("evaluateGateTriage(): %v", err)
	}
	if decision.Action != schema.GateFailureIgnore {
		t.Fatalf("decision.Action = %q, want %q", decision.Action, schema.GateFailureIgnore)
	}
}

func TestEvaluateGateTriageFallsBackOnLowConfidence(t *testing.T) {
	cfg := schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:    true,
			GateTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}
	current := &schema.RunRecord{RunID: "run_1"}
	m := &schema.Mission{Goal: "Ship endpoint"}
	results := []mission.GateResult{{
		Name:          "test",
		Passed:        false,
		ExitCode:      1,
		FailureAction: schema.GateFailureRetry,
	}}

	decision, err := evaluateGateTriage(context.Background(), cfg, current, m, results, func(schema.Config) (gateTriageAssessor, error) {
		return fakeGateTriageAssessor{
			result: &evaluator.GateTriageCallResult{
				Triage: &evaluator.GateTriageResult{
					Gates: []evaluator.GateTriageAssessment{{
						Name:              "test",
						FailureType:       "flaky",
						RecommendedAction: schema.GateFailureIgnore,
						Confidence:        0.2,
					}},
				},
			},
		}, nil
	})
	if err != nil {
		t.Fatalf("evaluateGateTriage(): %v", err)
	}
	if decision.Action != schema.GateFailureRetry {
		t.Fatalf("decision.Action = %q, want %q", decision.Action, schema.GateFailureRetry)
	}
	if decision.FallbackReason != "low_confidence_gate_triage:0.20" {
		t.Fatalf("decision.FallbackReason = %q, want %q", decision.FallbackReason, "low_confidence_gate_triage:0.20")
	}
}

type fakeGateTriageAssessor struct {
	result *evaluator.GateTriageCallResult
	err    error
}

func (f fakeGateTriageAssessor) GateFailureTriage(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}
