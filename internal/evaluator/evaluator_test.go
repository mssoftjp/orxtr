package evaluator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestParsePostRunAssessment(t *testing.T) {
	assessment, err := ParsePostRunAssessment(`{
		"should_continue": true,
		"continue_reason": "routine question",
		"escalation": {"needed": false, "trigger": "", "reason": ""},
		"questions": [{"question":"Which pattern should I use?","auto_answerable":true,"suggested_answer":"Use the existing service layer.","reason":"Mission policy prefers existing patterns."}],
		"constraints": {"forbidden_violations": [{"constraint":"do not modify auth","evidence":"auth.go changed","severity":"possible"}], "missing_outputs": ["handler_test.go"]},
		"confidence": 0.82
	}`)
	if err != nil {
		t.Fatalf("ParsePostRunAssessment(): %v", err)
	}
	if !assessment.ShouldContinue || assessment.Confidence != 0.82 {
		t.Fatalf("assessment = %#v", assessment)
	}
	if len(assessment.Questions) != 1 || !assessment.Questions[0].AutoAnswerable {
		t.Fatalf("questions = %#v", assessment.Questions)
	}
	if len(assessment.Constraints.ForbiddenViolations) != 1 || assessment.Constraints.ForbiddenViolations[0].Severity != ViolationSeverityPossible {
		t.Fatalf("violations = %#v", assessment.Constraints.ForbiddenViolations)
	}
}

func TestParsePostRunAssessmentRejectsMissingRequiredFields(t *testing.T) {
	if _, err := ParsePostRunAssessment(`{"confidence":0.5}`); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("ParsePostRunAssessment(missing fields) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}
}

func TestParsePostRunAssessmentDefaultsMissingSeverityToPossible(t *testing.T) {
	assessment, err := ParsePostRunAssessment(`{
		"should_continue": false,
		"continue_reason": "needs review",
		"escalation": {"needed": false, "trigger": "", "reason": ""},
		"questions": [],
		"constraints": {"forbidden_violations": [{"constraint":"do not modify auth","evidence":"auth.go changed"}], "missing_outputs": []},
		"confidence": 0.7
	}`)
	if err != nil {
		t.Fatalf("ParsePostRunAssessment(): %v", err)
	}
	if got := assessment.Constraints.ForbiddenViolations[0].Severity; got != ViolationSeverityPossible {
		t.Fatalf("severity = %q, want %q", got, ViolationSeverityPossible)
	}
}

func TestEvaluatorAssessmentErrorsUseCodes(t *testing.T) {
	if _, err := ParseGateTriageResult(`{"gates":[{"name":"test","failure_type":"unknown","recommended_action":"retry","confidence":0.5}]}`); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("ParseGateTriageResult(invalid) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}
	if _, err := ParsePhaseCompletionResult(`{"proceed":true}`); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("ParsePhaseCompletionResult(invalid) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}
	if _, err := ParseConflictTriageResult(`{"classification":"bad","summary":"x"}`); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("ParseConflictTriageResult(invalid) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}
	if _, err := ParseFailureTriageResult(`{"failure_type":"bad","recommended_action":"retry","confidence":0.5}`); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("ParseFailureTriageResult(invalid) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}
	if _, err := ParseStallRecoveryResult(`{"action":"bad","diagnosis":"x","confidence":0.5}`); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("ParseStallRecoveryResult(invalid) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}
}

func TestEvaluatorPostRunAssessment(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			Model:          "gpt-5.4-medium",
			TimeoutSeconds: 15,
			PostRun:        schema.EvaluatorToggle{Enabled: true},
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
			GateTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Evaluator recommends continuing after a routine question.",
					EvaluatorPayload: `{"should_continue":true,"continue_reason":"routine question","escalation":{"needed":false,"trigger":"","reason":""},"questions":[],"constraints":{"forbidden_violations":[],"missing_outputs":[]},"confidence":0.91}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				Meta: EvalMeta{
					Model:   "gpt-5.4-medium",
					Latency: 2 * time.Second,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.PostRunAssessment(context.Background(), PostRunInput{
		MissionGoal: "Ship endpoint",
		SummaryMD:   "Need a routine clarification.",
	})
	if err != nil {
		t.Fatalf("PostRunAssessment(): %v", err)
	}
	if !result.Assessment.ShouldContinue {
		t.Fatalf("assessment = %#v", result.Assessment)
	}
	if result.Meta.Model != "gpt-5.4-medium" || result.Meta.Latency != 2*time.Second {
		t.Fatalf("meta = %#v", result.Meta)
	}
}

func TestEvaluatorPhaseCompletionAssessment(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:    true,
			Provider:   schema.ProviderCodex,
			Model:      "gpt-5.4-medium",
			PostRun:    schema.EvaluatorToggle{Enabled: true},
			GateTriage: schema.EvaluatorToggle{Enabled: true},
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
			TimeoutSeconds: 15,
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Evaluator recommends advancing to the next phase.",
					EvaluatorPayload: `{"proceed":true,"recommendation":"advance","criteria_assessment":[{"criterion":"done","met":true,"evidence":"verified"}],"output_verification":{"expected":["index.html"],"found":["index.html"],"missing":[]},"forbidden_check":{"violations":[]},"quality":{"rating":"sufficient","concerns":[]},"confidence":0.87}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				Meta: EvalMeta{
					Model:   "gpt-5.4-medium",
					Latency: time.Second,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.PhaseCompletionAssessment(context.Background(), PhaseCompletionInput{
		MissionGoal:  "Ship page",
		DoneCriteria: []string{"done"},
		PhaseName:    "implement",
	})
	if err != nil {
		t.Fatalf("PhaseCompletionAssessment(): %v", err)
	}
	if !result.Assessment.Proceed || result.Assessment.Confidence != 0.87 {
		t.Fatalf("assessment = %#v", result.Assessment)
	}
	if result.Meta.Model != "gpt-5.4-medium" || result.Meta.Latency != time.Second {
		t.Fatalf("meta = %#v", result.Meta)
	}
}

func TestEvaluatorGateFailureTriage(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderClaude,
			Model:          "claude-opus",
			TimeoutSeconds: 15,
			PostRun:        schema.EvaluatorToggle{Enabled: true},
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
			GateTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Evaluator recommends retrying the failing gate.",
					EvaluatorPayload: `{"gates":[{"name":"test","failure_type":"fixable","diagnosis":"one assertion failed","recommended_action":"retry","retry_hint":"update snapshot","confidence":0.73}]}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				Meta: EvalMeta{
					Model: "claude-opus",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.GateFailureTriage(context.Background(), GateTriageInput{
		MissionGoal: "Ship page",
		Gates: []GateTriageEntry{{
			Name:          "test",
			Passed:        false,
			FailureAction: schema.GateFailureRetry,
		}},
	})
	if err != nil {
		t.Fatalf("GateFailureTriage(): %v", err)
	}
	if len(result.Triage.Gates) != 1 || result.Triage.Gates[0].RecommendedAction != schema.GateFailureRetry {
		t.Fatalf("triage = %#v", result.Triage)
	}
}

func TestParseFailureTriageResult(t *testing.T) {
	result, err := ParseFailureTriageResult(`{
		"response":"retry",
		"failure_type":"recoverable",
		"diagnosis":"provider produced partial work before failing",
		"blocked_classification":"code_or_repo",
		"retry_hint":"inspect changed files before retrying",
		"confidence":0.84
	}`)
	if err != nil {
		t.Fatalf("ParseFailureTriageResult(): %v", err)
	}
	if result.FailureType != "recoverable" || result.Response != "retry" || result.Confidence != 0.84 {
		t.Fatalf("result = %#v", result)
	}
}

func TestEvaluatorFailureTriage(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			Model:          "gpt-5.4-medium",
			TimeoutSeconds: 15,
			FailureTriage:  schema.EvaluatorToggle{Enabled: true},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Evaluator classified the failure as a platform issue.",
					EvaluatorPayload: `{"response":"pause","failure_type":"platform","diagnosis":"provider process crashed after emitting stderr","blocked_classification":"environment","retry_hint":"","confidence":0.79}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				Meta: EvalMeta{
					Model:   "gpt-5.4-medium",
					Latency: 1500 * time.Millisecond,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.FailureTriage(context.Background(), FailureTriageInput{
		MissionGoal:     "Ship endpoint",
		PhaseName:       "implement",
		RuntimeState:    schema.RuntimeFailed,
		TaskState:       schema.TaskRetryable,
		ErrorMessage:    "provider crashed",
		FailureSummary:  "provider crashed before result persisted",
		ChangedPaths:    []string{"internal/api/handler.go"},
		ReportedOutputs: []string{"plan.md"},
		StderrExcerpt:   "panic: connection reset",
		SummaryMD:       "implemented most of the endpoint",
		NextAction:      "rerun tests",
	})
	if err != nil {
		t.Fatalf("FailureTriage(): %v", err)
	}
	if result.Assessment.FailureType != "platform" || result.Assessment.Response != "pause" {
		t.Fatalf("assessment = %#v", result.Assessment)
	}
	if result.Meta.Model != "gpt-5.4-medium" || result.Meta.Latency != 1500*time.Millisecond {
		t.Fatalf("meta = %#v", result.Meta)
	}
}

func TestEvaluatorConflictTriage(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			Model:          "gpt-5.4-medium",
			TimeoutSeconds: 15,
			GateTriage:     schema.EvaluatorToggle{Enabled: false},
			ConflictTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Evaluator classified the conflict as mechanical.",
					EvaluatorPayload: `{"classification":"mechanical","summary":"generated file conflict","files":[{"path":"app.txt","classification":"mechanical","resolution":"take_candidate","reason":"candidate fully owns file","confidence":0.84}]}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				Meta: EvalMeta{
					Model: "gpt-5.4-medium",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.ConflictTriage(context.Background(), ConflictTriageInput{
		MissionGoal:     "Ship page",
		TargetBranch:    "main",
		CandidateBranch: "github.com/mssoftjp/orxtr/test",
		Operation:       "rebase",
		Files:           []ConflictTriageFile{{Path: "app.txt"}},
	})
	if err != nil {
		t.Fatalf("ConflictTriage(): %v", err)
	}
	if result.Triage.Classification != "mechanical" || len(result.Triage.Files) != 1 || result.Triage.Files[0].Resolution != "take_candidate" {
		t.Fatalf("triage = %#v", result.Triage)
	}
}

func TestEvaluatorUnavailableWithUnsupportedProvider(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       "bad",
			TimeoutSeconds: 15,
			PostRun:        schema.EvaluatorToggle{Enabled: true},
		},
	}, Deps{})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}
	if ev.Available() {
		t.Fatal("expected unavailable evaluator")
	}
	if _, err := ev.PostRunAssessment(context.Background(), PostRunInput{}); err == nil || !strings.Contains(err.Error(), "unsupported_provider") {
		t.Fatalf("PostRunAssessment() error = %v", err)
	}
}

func TestEvaluatorUsesRawPayloadBeforeSummaryMDFallback(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			TimeoutSeconds: 15,
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Low-confidence evaluator result.",
					EvaluatorPayload: `{"proceed":false,"recommendation":"fallback only","criteria_assessment":[],"output_verification":{"expected":[],"found":[],"missing":[]},"forbidden_check":{"violations":[]},"quality":{"rating":"needs_revision","concerns":["fallback used"]},"confidence":0.21}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				RawPayload:    "```json\n{\"proceed\":true,\"recommendation\":\"primary payload\",\"criteria_assessment\":[],\"output_verification\":{\"expected\":[],\"found\":[],\"missing\":[]},\"forbidden_check\":{\"violations\":[]},\"quality\":{\"rating\":\"sufficient\",\"concerns\":[]},\"confidence\":0.88}\n```",
				PayloadSource: "test.raw_payload",
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.PhaseCompletionAssessment(context.Background(), PhaseCompletionInput{
		MissionGoal: "Ship page",
		PhaseName:   "implement",
	})
	if err != nil {
		t.Fatalf("PhaseCompletionAssessment(): %v", err)
	}
	if !result.Assessment.Proceed || result.Assessment.Recommendation != "primary payload" || result.Assessment.Confidence != 0.88 {
		t.Fatalf("assessment = %#v", result.Assessment)
	}
}

func TestEvaluatorFallsBackToSummaryMDWhenEvaluatorPayloadMissing(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			TimeoutSeconds: 15,
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "```json\n{\"proceed\":true,\"recommendation\":\"summary fallback\",\"criteria_assessment\":[],\"output_verification\":{\"expected\":[],\"found\":[],\"missing\":[]},\"forbidden_check\":{\"violations\":[]},\"quality\":{\"rating\":\"sufficient\",\"concerns\":[]},\"confidence\":0.82}\n```",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.PhaseCompletionAssessment(context.Background(), PhaseCompletionInput{
		MissionGoal: "Ship page",
		PhaseName:   "implement",
	})
	if err != nil {
		t.Fatalf("PhaseCompletionAssessment(): %v", err)
	}
	if !result.Assessment.Proceed || result.Assessment.Recommendation != "summary fallback" || result.Assessment.Confidence != 0.82 {
		t.Fatalf("assessment = %#v", result.Assessment)
	}
}

func TestEvaluatorDoesNotFallbackToSummaryMDWhenDedicatedRawPayloadIsInvalid(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			TimeoutSeconds: 15,
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Low-confidence evaluator result.",
					EvaluatorPayload: `{"proceed":false,"recommendation":"fallback only","criteria_assessment":[],"output_verification":{"expected":[],"found":[],"missing":[]},"forbidden_check":{"violations":[]},"quality":{"rating":"needs_revision","concerns":["fallback used"]},"confidence":0.21}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				RawPayload:    `{"proceed":true}`,
				PayloadSource: "provider_result.evaluator_payload",
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	_, err = ev.PhaseCompletionAssessment(context.Background(), PhaseCompletionInput{
		MissionGoal: "Ship page",
		PhaseName:   "implement",
	})
	if err == nil {
		t.Fatal("PhaseCompletionAssessment() error = nil, want invalid dedicated payload error")
	}
	if strings.Contains(err.Error(), "fallback only") {
		t.Fatalf("PhaseCompletionAssessment() error unexpectedly fell back to summary_md: %v", err)
	}
}

func TestEvaluatorUsesDedicatedProviderPayloadSource(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			TimeoutSeconds: 15,
			PostRun:        schema.EvaluatorToggle{Enabled: true},
		},
	}, Deps{
		Runner: fakeRunner{
			output: &RunOutput{
				ProviderResult: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "Evaluator recommends continuing after a routine clarification.",
					EvaluatorPayload: `{"should_continue":true,"continue_reason":"routine question","escalation":{"needed":false,"trigger":"","reason":""},"questions":[],"constraints":{"forbidden_violations":[],"missing_outputs":[]},"confidence":0.91}`,
					NextAction:       "none",
					Questions:        []string{},
					Warnings:         []string{},
				},
				RawPayload:    `{"should_continue":true,"continue_reason":"routine question","escalation":{"needed":false,"trigger":"","reason":""},"questions":[],"constraints":{"forbidden_violations":[],"missing_outputs":[]},"confidence":0.91}`,
				PayloadSource: payloadSourceProviderEvaluator,
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.PostRunAssessment(context.Background(), PostRunInput{
		MissionGoal: "Ship endpoint",
		SummaryMD:   "Need a routine clarification.",
	})
	if err != nil {
		t.Fatalf("PostRunAssessment(): %v", err)
	}
	if !result.Assessment.ShouldContinue || result.Assessment.Confidence != 0.91 {
		t.Fatalf("assessment = %#v", result.Assessment)
	}
}

type fakeRunner struct {
	output *RunOutput
	err    error
}

func (f fakeRunner) Run(context.Context, RunInput) (*RunOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.output != nil && f.output.ProviderResult != nil {
		if strings.TrimSpace(f.output.RawPayload) == "" {
			f.output.RawPayload = strings.TrimSpace(f.output.ProviderResult.EvaluatorPayload)
		}
		if strings.TrimSpace(f.output.PayloadSource) == "" {
			f.output.PayloadSource = payloadSourceProviderEvaluator
		}
	}
	return f.output, nil
}
