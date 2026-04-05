package evaluator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestBuildDriftEvaluationPromptIncludesConfidenceAndEvidenceBoundary(t *testing.T) {
	prompt := BuildDriftEvaluationPrompt(DriftPromptInput{
		MissionGoal:      "Stay focused",
		MissionTasks:     []string{"Implement endpoint"},
		DoneCriteria:     []string{"endpoint works"},
		ForbiddenActions: []string{"Do not refactor auth"},
		PhaseName:        "implement",
		PhasePrompt:      "Implement the requested endpoint.",
		CustomCriteria:   []string{"Avoid unrelated auth changes"},
		SummaryMD:        "Touched auth files while implementing the endpoint.",
		NextAction:       "Continue auth refactor",
		ChangedPaths:     []string{"internal/auth/service.go"},
		GitDiff:          "diff --git a/a b/a",
	})
	for _, needle := range []string{
		"Do not default to on_track",
		"confidence: number between 0 and 1",
		"Avoid unrelated auth changes",
		"Changed files in this phase",
		"Set evaluator_payload to a serialized JSON object",
		"summary_md = a short human-readable summary",
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, prompt)
		}
	}
	if strings.Contains(prompt, "Set summary_md to a serialized JSON object") {
		t.Fatalf("prompt should not route machine payload through summary_md:\n%s", prompt)
	}
}

func TestDriftEvaluationUsesResolvedProviderAndPersistedRunMeta(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{
		Providers: schema.Providers{
			Claude: schema.ClaudeProviderConfig{Model: "claude-default"},
		},
		Evaluator: schema.EvaluatorConfig{
			Enabled: false,
		},
	}, Deps{
		DriftRuntime: &fakeDriftRuntime{
			changedPaths:    []string{"internal/auth/service.go"},
			gitDiff:         "diff --git a/a b/a",
			prepareWarnings: []string{"drift warning"},
			preparedRun: &schema.RunRecord{
				RunID:    "run_drift_prepared",
				Provider: schema.ProviderClaude,
			},
			finalRun: &schema.RunRecord{
				RunID:         "run_drift_final",
				Provider:      schema.ProviderClaude,
				Model:         "claude-default",
				ObservedModel: "claude-opus-4.1",
				RuntimeState:  schema.RuntimeCompleted,
				TaskState:     schema.TaskDone,
				StartedAt:     "2026-03-29T10:00:00Z",
				EndedAt:       "2026-03-29T10:00:03Z",
				InputTokens:   111,
				OutputTokens:  22,
				Result: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        "human summary",
					EvaluatorPayload: `{"drift_score":4,"classification":"major_drift","explanation":"late","specific_concerns":["scope"],"recommended_action":"steer","steering_suggestion":"realign","confidence":0.9}`,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.DriftEvaluation(context.Background(), DriftEvaluationInput{
		MissionRunID: "mission_1",
		SourceRunID:  "run_source",
		Mission:      &schema.Mission{Goal: "Stay focused"},
		Phase:        schema.Phase{Name: "implement", Prompt: "Ship feature"},
		PhaseIndex:   0,
		PhaseRun: &schema.RunRecord{
			RunID:        "run_source",
			Provider:     schema.ProviderCodex,
			RuleSet:      "base",
			MissionPath:  "mission.toml",
			MissionRunID: "mission_1",
			Result: &schema.ProviderResult{
				SummaryMD:  "Touched auth",
				NextAction: "continue",
			},
		},
		Policy:    &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeCross},
		Workspace: schema.WorkspaceInfo{WorkspaceRoot: "/tmp/workspace"},
	})
	if err != nil {
		t.Fatalf("DriftEvaluation(): %v", err)
	}
	if result.Run == nil || result.Run.RunID != "run_drift_final" {
		t.Fatalf("result.Run = %#v", result.Run)
	}
	if result.Meta.Model != "claude-opus-4.1" || result.Meta.Latency != 3*time.Second {
		t.Fatalf("result.Meta = %#v", result.Meta)
	}
	if result.Meta.InputTokens != 111 || result.Meta.OutputTokens != 22 {
		t.Fatalf("result.Meta tokens = %#v", result.Meta)
	}
	if result.Result == nil || result.Result.Explanation != "late" {
		t.Fatalf("result.Result = %#v", result.Result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0] != "drift warning" {
		t.Fatalf("result.Warnings = %#v", result.Warnings)
	}
	runtime := ev.driftRuntime.(*fakeDriftRuntime)
	if runtime.prepareInput.ProviderName != schema.ProviderClaude || runtime.prepareInput.Model != "claude-default" {
		t.Fatalf("prepareInput = %#v", runtime.prepareInput)
	}
	if runtime.prepareInput.SourceRunID != "run_source" || runtime.prepareInput.MissionRunID != "mission_1" {
		t.Fatalf("prepareInput identity = %#v", runtime.prepareInput)
	}
}

func TestDriftEvaluationDoesNotFallbackToSummaryMDWhenDedicatedPayloadIsInvalid(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{}, Deps{
		DriftRuntime: &fakeDriftRuntime{
			preparedRun: &schema.RunRecord{RunID: "run_drift_prepared", Provider: schema.ProviderCodex},
			finalRun: &schema.RunRecord{
				RunID:         "run_drift_final",
				Provider:      schema.ProviderCodex,
				RuntimeState:  schema.RuntimeCompleted,
				TaskState:     schema.TaskDone,
				ObservedModel: "gpt-5.4",
				Result: &schema.ProviderResult{
					TaskState:        schema.TaskDone,
					SummaryMD:        `{"drift_score":2,"classification":"on_track","explanation":"fallback","specific_concerns":[],"recommended_action":"continue","steering_suggestion":"","confidence":0.2}`,
					EvaluatorPayload: `{"drift_score":4}`,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.DriftEvaluation(context.Background(), DriftEvaluationInput{
		SourceRunID: "run_source",
		PhaseRun:    &schema.RunRecord{RunID: "run_source", Provider: schema.ProviderCodex},
		Policy:      &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeSelf},
	})
	if err == nil {
		t.Fatal("DriftEvaluation() error = nil, want invalid dedicated payload error")
	}
	if strings.Contains(err.Error(), "fallback") {
		t.Fatalf("DriftEvaluation() unexpectedly fell back to summary_md: %v", err)
	}
	if result == nil || result.Run == nil || result.Run.RunID != "run_drift_final" {
		t.Fatalf("result = %#v", result)
	}
}

func TestDriftEvaluationReturnsPreparedRunOnExecutionError(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{}, Deps{
		DriftRuntime: &fakeDriftRuntime{
			preparedRun: &schema.RunRecord{RunID: "run_drift_prepared", Provider: schema.ProviderCodex},
			executeErr:  fmt.Errorf("provider failed"),
		},
	})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	result, err := ev.DriftEvaluation(context.Background(), DriftEvaluationInput{
		SourceRunID: "run_source",
		PhaseRun:    &schema.RunRecord{RunID: "run_source", Provider: schema.ProviderCodex},
		Policy:      &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeSelf},
	})
	if err == nil || !strings.Contains(err.Error(), "provider failed") {
		t.Fatalf("DriftEvaluation() error = %v", err)
	}
	if result == nil || result.Run == nil || result.Run.RunID != "run_drift_prepared" {
		t.Fatalf("result = %#v", result)
	}
}

func TestDriftEvaluationRequiresRuntimeCollaborator(t *testing.T) {
	ev, err := NewWithDeps(schema.Config{}, Deps{})
	if err != nil {
		t.Fatalf("NewWithDeps(): %v", err)
	}

	_, err = ev.DriftEvaluation(context.Background(), DriftEvaluationInput{
		SourceRunID: "run_source",
		PhaseRun:    &schema.RunRecord{RunID: "run_source", Provider: schema.ProviderCodex},
		Policy:      &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeSelf},
	})
	if errs.Code(err) != errs.CodeInternal {
		t.Fatalf("DriftEvaluation() code = %q, want %q (err=%v)", errs.Code(err), errs.CodeInternal, err)
	}
}

func TestParsePersistedDriftEvaluationResultPrefersLatestRawEvaluatorText(t *testing.T) {
	run := &schema.RunRecord{
		RunID: "run_drift_eval_latest_raw",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  `{"drift_score":2,"classification":"on_track","explanation":"fallback","specific_concerns":[],"recommended_action":"continue","steering_suggestion":"","confidence":0.2}`,
			NextAction: "none",
		},
	}

	result, err := parsePersistedDriftEvaluationResult(run, []string{
		`{"drift_score":3,"classification":"minor_drift","explanation":"early","specific_concerns":[],"recommended_action":"continue","steering_suggestion":"","confidence":0.5}`,
		`{"drift_score":4,"classification":"major_drift","explanation":"late","specific_concerns":[],"recommended_action":"steer","steering_suggestion":"fix","confidence":0.9}`,
	})
	if err != nil {
		t.Fatalf("parsePersistedDriftEvaluationResult(): %v", err)
	}
	if result.Explanation != "late" || result.DriftScore != 4 || result.RecommendedAction != "steer" {
		t.Fatalf("result = %#v", result)
	}
}

func TestParsePersistedDriftEvaluationResultDoesNotFallbackToSummaryWhenRawEvaluatorTextIsInvalid(t *testing.T) {
	run := &schema.RunRecord{
		RunID: "run_drift_eval_invalid_raw",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  `{"drift_score":2,"classification":"on_track","explanation":"fallback","specific_concerns":[],"recommended_action":"continue","steering_suggestion":"","confidence":0.2}`,
			NextAction: "none",
		},
	}

	_, err := parsePersistedDriftEvaluationResult(run, []string{`{"drift_score":4}`})
	if err == nil {
		t.Fatal("parsePersistedDriftEvaluationResult() error = nil, want invalid raw evaluator payload")
	}
	if strings.Contains(err.Error(), "fallback") {
		t.Fatalf("parsePersistedDriftEvaluationResult() unexpectedly fell back to summary_md: %v", err)
	}
}

func TestParsePersistedDriftEvaluationResultPrefersDedicatedPayloadOverRawTexts(t *testing.T) {
	run := &schema.RunRecord{
		RunID: "run_drift_eval_dedicated_primary",
		Result: &schema.ProviderResult{
			TaskState:        schema.TaskDone,
			SummaryMD:        "Human-readable summary",
			EvaluatorPayload: `{"drift_score":5,"classification":"major_drift","explanation":"dedicated","specific_concerns":[],"recommended_action":"abort","steering_suggestion":"stop","confidence":0.95}`,
			Artifacts: map[string]string{
				driftEvaluationArtifactName: `{"drift_score":1,"classification":"on_track","explanation":"artifact","specific_concerns":[],"recommended_action":"continue","steering_suggestion":"","confidence":0.3}`,
			},
			NextAction: "none",
		},
	}

	result, err := parsePersistedDriftEvaluationResult(run, []string{
		`{"drift_score":3,"classification":"minor_drift","explanation":"raw","specific_concerns":[],"recommended_action":"continue","steering_suggestion":"","confidence":0.5}`,
	})
	if err != nil {
		t.Fatalf("parsePersistedDriftEvaluationResult(): %v", err)
	}
	if result.Explanation != "dedicated" || result.DriftScore != 5 || result.RecommendedAction != "abort" {
		t.Fatalf("result = %#v", result)
	}
}

func TestParsePersistedDriftEvaluationResultDoesNotFallbackToSummaryWhenDedicatedPayloadIsInvalid(t *testing.T) {
	run := &schema.RunRecord{
		RunID: "run_drift_eval_invalid_dedicated",
		Result: &schema.ProviderResult{
			TaskState:        schema.TaskDone,
			SummaryMD:        `{"drift_score":2,"classification":"on_track","explanation":"fallback","specific_concerns":[],"recommended_action":"continue","steering_suggestion":"","confidence":0.2}`,
			EvaluatorPayload: `{"drift_score":4}`,
			Artifacts: map[string]string{
				driftEvaluationArtifactName: `{"drift_score":5,"classification":"major_drift","explanation":"artifact","specific_concerns":[],"recommended_action":"abort","steering_suggestion":"stop","confidence":0.95}`,
			},
			NextAction: "none",
		},
	}

	_, err := parsePersistedDriftEvaluationResult(run, nil)
	if err == nil {
		t.Fatal("parsePersistedDriftEvaluationResult() error = nil, want invalid dedicated payload")
	}
	if strings.Contains(err.Error(), "fallback") {
		t.Fatalf("parsePersistedDriftEvaluationResult() unexpectedly fell back to summary_md: %v", err)
	}
}

func TestRawEvaluatorResultTextsReadsProviderEventPayloads(t *testing.T) {
	rawPath := filepath.Join(t.TempDir(), "provider.stdout.jsonl")
	rawEvents := strings.Join([]string{
		`{"item":{"text":"{\"drift_score\":3,\"classification\":\"minor_drift\",\"explanation\":\"early\",\"specific_concerns\":[],\"recommended_action\":\"continue\",\"steering_suggestion\":\"\",\"confidence\":0.5}"}}`,
		`{"item":{"text":"{\"drift_score\":4,\"classification\":\"major_drift\",\"explanation\":\"late\",\"specific_concerns\":[],\"recommended_action\":\"steer\",\"steering_suggestion\":\"fix\",\"confidence\":0.9}"}}`,
	}, "\n")
	if err := os.WriteFile(rawPath, []byte(rawEvents), 0o600); err != nil {
		t.Fatalf("WriteFile(raw events): %v", err)
	}

	rawTexts := RawEvaluatorResultTexts(rawPath)
	if len(rawTexts) != 2 {
		t.Fatalf("len(rawTexts) = %d, want 2 (%#v)", len(rawTexts), rawTexts)
	}
	if rawTexts[1] == "" || !strings.Contains(rawTexts[1], `"late"`) {
		t.Fatalf("rawTexts = %#v", rawTexts)
	}
}

type fakeDriftRuntime struct {
	changedPaths    []string
	changedPathsErr error
	gitDiff         string
	preparedRun     *schema.RunRecord
	prepareWarnings []string
	prepareErr      error
	finalRun        *schema.RunRecord
	executeErr      error
	rawTexts        []string
	prepareInput    DriftExecutionInput
}

func (f *fakeDriftRuntime) ChangedPathsInPhase(context.Context, *schema.RunRecord) ([]string, error) {
	if f.changedPathsErr != nil {
		return nil, f.changedPathsErr
	}
	return append([]string(nil), f.changedPaths...), nil
}

func (f *fakeDriftRuntime) GitDiff(context.Context, string) string {
	return f.gitDiff
}

func (f *fakeDriftRuntime) PrepareDriftRun(_ context.Context, input DriftExecutionInput) (*schema.RunRecord, []string, error) {
	f.prepareInput = input
	if f.prepareErr != nil {
		return nil, append([]string(nil), f.prepareWarnings...), f.prepareErr
	}
	return f.preparedRun, append([]string(nil), f.prepareWarnings...), nil
}

func (f *fakeDriftRuntime) ExecutePreparedRun(context.Context, *schema.RunRecord) (*schema.RunRecord, error) {
	return f.finalRun, f.executeErr
}

func (f *fakeDriftRuntime) RawResultTexts(*schema.RunRecord) []string {
	return append([]string(nil), f.rawTexts...)
}

func TestParseDriftEvaluationResultRejectsMissingConfidence(t *testing.T) {
	if _, err := ParseDriftEvaluationResult(`{"drift_score":4,"classification":"major_drift","explanation":"bad","specific_concerns":["bad"],"recommended_action":"steer","steering_suggestion":"fix"}`); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("ParseDriftEvaluationResult(missing confidence) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}
}

func TestMachinePayloadJSONCandidatesIncludesFenceAndExtraCandidates(t *testing.T) {
	candidates := MachinePayloadJSONCandidates(
		"```json\n{\"drift_score\":4,\"classification\":\"major_drift\",\"explanation\":\"primary\",\"specific_concerns\":[],\"recommended_action\":\"steer\",\"steering_suggestion\":\"fix\",\"confidence\":0.8}\n```",
		[]string{"draft text before {\"drift_score\":3,\"classification\":\"minor_drift\",\"explanation\":\"extra\",\"specific_concerns\":[],\"recommended_action\":\"continue\",\"steering_suggestion\":\"\",\"confidence\":0.6} after"},
	)
	if len(candidates) < 3 {
		t.Fatalf("len(candidates) = %d, want at least 3 (%#v)", len(candidates), candidates)
	}
	if _, err := ParseDriftEvaluationResult(candidates[0]); err == nil {
		t.Fatalf("first candidate should still be the raw fenced payload, got parseable candidate %q", candidates[0])
	}
	if result, err := ParseDriftEvaluationResult(candidates[1]); err != nil || result.Explanation != "primary" {
		t.Fatalf("primary extracted candidate = %#v err=%v", result, err)
	}
	foundExtra := false
	for _, candidate := range candidates {
		result, err := ParseDriftEvaluationResult(candidate)
		if err == nil && result.Explanation == "extra" {
			foundExtra = true
			break
		}
	}
	if !foundExtra {
		t.Fatalf("extra candidates missing from %#v", candidates)
	}
}
