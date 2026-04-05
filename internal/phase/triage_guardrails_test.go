package phase

import (
	"context"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestMaybeAssessFailurePauseFallsBackOnLowConfidence(t *testing.T) {
	run := &schema.RunRecord{
		RunID:             "run_failure_low_confidence",
		Provider:          schema.ProviderCodex,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskPartial,
		ErrorCode:         "partial_output_validation_failed",
		ErrorMessage:      "phase output is incomplete and needs review",
		ChangedPaths:      []string{"internal/feature.go"},
		ProviderErrorCode: "",
	}
	m := &schema.Mission{Goal: "Harden evaluator routing"}
	phaseDef := schema.Phase{Name: "implement"}
	cfg := schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:       true,
			FailureTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}

	decision := maybeAssessFailurePause(context.Background(), nil, run, m, phaseDef, cfg, ExecutorDeps{
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			return fakeFailureTriageAssessor{result: &evaluator.FailureTriageCallResult{
				Assessment: &evaluator.FailureTriageResult{
					FailureType:       "recoverable",
					Diagnosis:         "retry might work",
					RecommendedAction: "retry",
					Confidence:        0.2,
				},
			}}, nil
		},
	})
	if decision.Assessment != nil {
		t.Fatalf("decision.Assessment = %#v, want nil", decision.Assessment)
	}
	if decision.FallbackReason != "low_confidence_failure_triage:0.20" {
		t.Fatalf("decision.FallbackReason = %q, want %q", decision.FallbackReason, "low_confidence_failure_triage:0.20")
	}

	route := failureTriageRouteForRun(run, decision)
	if route.Action != "pause" {
		t.Fatalf("route.Action = %q, want %q", route.Action, "pause")
	}
	if route.Detail != "low_confidence_failure_triage:0.20" {
		t.Fatalf("route.Detail = %q, want %q", route.Detail, "low_confidence_failure_triage:0.20")
	}
}

func TestApplyPhaseCompletionAssessmentPausesOnLowConfidenceNegativeResult(t *testing.T) {
	action, reason := applyPhaseCompletionAssessment(&evaluator.PhaseCompletionResult{
		Proceed:    false,
		Confidence: 0.2,
		Quality: evaluator.QualityAssessment{
			Rating: "needs_revision",
		},
	})
	if action != "pause" {
		t.Fatalf("action = %q, want %q", action, "pause")
	}
	if reason != "low_confidence_assessment" {
		t.Fatalf("reason = %q, want %q", reason, "low_confidence_assessment")
	}
}

func TestAppendFailureTriageDecisionPreservesEvaluatorMetadataOnFallback(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{RunID: "run_failure_fallback_meta"}
	var decisions []schema.SupervisoryDecision
	appendFailureTriageDecision(store, run, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC)
	}, failureTriageDecision{
		FallbackReason: "low_confidence_failure_triage:0.20",
		AssessmentMeta: evaluator.EvalMeta{
			Model:        "gpt-5.4",
			Latency:      220 * time.Millisecond,
			InputTokens:  140,
			OutputTokens: 33,
		},
	})
	if len(decisions) != 1 {
		t.Fatalf("decisions = %+v", decisions)
	}
	if decisions[0].EvaluatorModel != "gpt-5.4" || decisions[0].LatencyMS != 220 {
		t.Fatalf("decision evaluator metadata = %+v", decisions[0])
	}
	if decisions[0].InputTokens != 140 || decisions[0].OutputTokens != 33 {
		t.Fatalf("decision token metadata = %+v", decisions[0])
	}
	if !decisions[0].FallbackUsed || decisions[0].FallbackReason != "low_confidence_failure_triage:0.20" {
		t.Fatalf("decision fallback metadata = %+v", decisions[0])
	}
}
