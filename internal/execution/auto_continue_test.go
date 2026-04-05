package execution

import (
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestResolveAskAutoContinue(t *testing.T) {
	trueVal := true
	falseVal := false

	enabled, limit, err := ResolveAskAutoContinue(nil, 0)
	if err != nil || enabled || limit != 0 {
		t.Fatalf("ResolveAskAutoContinue(nil,0) = %v/%d/%v", enabled, limit, err)
	}

	enabled, limit, err = ResolveAskAutoContinue(&trueVal, 0)
	if err != nil || !enabled || limit != DefaultAutoContinueLimit {
		t.Fatalf("ResolveAskAutoContinue(true,0) = %v/%d/%v", enabled, limit, err)
	}

	enabled, limit, err = ResolveAskAutoContinue(nil, 5)
	if err != nil || !enabled || limit != 5 {
		t.Fatalf("ResolveAskAutoContinue(nil,5) = %v/%d/%v", enabled, limit, err)
	}

	enabled, limit, err = ResolveAskAutoContinue(&falseVal, 5)
	if err != nil || enabled || limit != 0 {
		t.Fatalf("ResolveAskAutoContinue(false,5) = %v/%d/%v", enabled, limit, err)
	}

	if _, _, err := ResolveAskAutoContinue(nil, -1); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("ResolveAskAutoContinue(nil,-1) error code = %q", errs.Code(err))
	}
}

func TestResolveContinueAutoContinue(t *testing.T) {
	target := &schema.RunRecord{
		AutoContinue:      true,
		AutoContinueLimit: 5,
	}
	enabled, limit, err := ResolveContinueAutoContinue(target, nil, 0)
	if err != nil || !enabled || limit != 5 {
		t.Fatalf("inherit = %v/%d/%v", enabled, limit, err)
	}

	falseVal := false
	enabled, limit, err = ResolveContinueAutoContinue(target, &falseVal, 0)
	if err != nil || enabled || limit != 0 {
		t.Fatalf("disable = %v/%d/%v", enabled, limit, err)
	}

	enabled, limit, err = ResolveContinueAutoContinue(nil, nil, 7)
	if err != nil || !enabled || limit != 7 {
		t.Fatalf("explicit limit = %v/%d/%v", enabled, limit, err)
	}

	trueVal := true
	enabled, limit, err = ResolveContinueAutoContinue(nil, &trueVal, 0)
	if err != nil || !enabled || limit != DefaultAutoContinueLimit {
		t.Fatalf("default limit = %v/%d/%v", enabled, limit, err)
	}

	if _, _, err := ResolveContinueAutoContinue(nil, nil, -1); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("negative limit error code = %q", errs.Code(err))
	}
}

func TestShouldAutoContinue(t *testing.T) {
	cases := []struct {
		name       string
		run        *schema.RunRecord
		wantOK     bool
		wantReason string
	}{
		{"nil run", nil, false, "missing_run"},
		{"disabled", &schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskRetryable, ProviderSessionID: "s"}, false, "disabled"},
		{"not terminal", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeRunning, TaskState: schema.TaskRetryable, ProviderSessionID: "s"}, false, "not_terminal"},
		{"failed runtime", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeFailed, TaskState: schema.TaskRetryable, ProviderSessionID: "s"}, false, "runtime_state_failed"},
		{"interrupted retryable runtime", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeInterrupted, TaskState: schema.TaskRetryable, ProviderSessionID: "s"}, true, ""},
		{"interrupted non-retryable runtime", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeInterrupted, TaskState: schema.TaskBlocked, ProviderSessionID: "s"}, false, "runtime_state_interrupted"},
		{"already scheduled", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskRetryable, ProviderSessionID: "s", ContinuedByRunID: "next"}, false, "already_scheduled"},
		{"task done", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskDone, ProviderSessionID: "s"}, false, "task_state_done"},
		{"missing session", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskRetryable}, false, "missing_session_id"},
		{"limit reached", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskRetryable, ProviderSessionID: "s", AutoContinueLimit: 3, AutoContinueAttempt: 3}, false, "limit_reached"},
		{"needs input", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskNeedsInput, ProviderSessionID: "s", AutoContinueLimit: 3, AutoContinueAttempt: 1}, true, ""},
		{"partial output", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskPartial, ProviderSessionID: "s", AutoContinueLimit: 3, AutoContinueAttempt: 1}, true, ""},
		{"should continue", &schema.RunRecord{AutoContinue: true, RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskRetryable, ProviderSessionID: "s", AutoContinueLimit: 3, AutoContinueAttempt: 1}, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := ShouldAutoContinue(tc.run)
			if ok != tc.wantOK || reason != tc.wantReason {
				t.Fatalf("ShouldAutoContinue() = %v/%q, want %v/%q", ok, reason, tc.wantOK, tc.wantReason)
			}
		})
	}
}

func TestIsTransientRetryableFailurePrefersErrorCode(t *testing.T) {
	if !isTransientRetryableFailure(&schema.RunRecord{
		TaskState:    schema.TaskRetryable,
		ErrorCode:    errs.CodeRunTimeout,
		ErrorMessage: "supervision marked the run retryable",
	}) {
		t.Fatal("CodeRunTimeout should be treated as transient")
	}

	if isTransientRetryableFailure(&schema.RunRecord{
		TaskState:    schema.TaskRetryable,
		ErrorCode:    errs.CodeContinuationCycle,
		ErrorMessage: "temporary network hiccup",
	}) {
		t.Fatal("continuation cycle should not be treated as transient even if the message looks retryable")
	}

	if !isTransientRetryableFailure(&schema.RunRecord{
		TaskState:    schema.TaskRetryable,
		ErrorCode:    errs.CodeProviderRuntime,
		ErrorMessage: "connection reset by peer",
	}) {
		t.Fatal("provider runtime network failures should still be treated as transient")
	}

	if !isTransientRetryableFailure(&schema.RunRecord{
		Provider:          schema.ProviderClaude,
		TaskState:         schema.TaskRetryable,
		ErrorCode:         errs.CodeProviderRuntime,
		ProviderErrorCode: "overloaded_error",
		ErrorMessage:      "provider returned a structured overload error",
	}) {
		t.Fatal("structured provider error codes should be treated as transient")
	}
}

func TestCanScheduleAutomaticContinuation(t *testing.T) {
	cases := []struct {
		name       string
		run        *schema.RunRecord
		wantOK     bool
		wantReason string
	}{
		{"nil run", nil, false, "missing_run"},
		{"disabled", &schema.RunRecord{}, false, "disabled"},
		{"already scheduled", &schema.RunRecord{AutoContinue: true, ContinuedByRunID: "run_next", ProviderSessionID: "session"}, false, "already_scheduled"},
		{"missing session", &schema.RunRecord{AutoContinue: true}, false, "missing_session_id"},
		{"limit reached", &schema.RunRecord{AutoContinue: true, ProviderSessionID: "session", AutoContinueLimit: 2, AutoContinueAttempt: 2}, false, "limit_reached"},
		{"ok", &schema.RunRecord{AutoContinue: true, ProviderSessionID: "session", AutoContinueLimit: 2, AutoContinueAttempt: 1}, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := CanScheduleAutomaticContinuation(tc.run)
			if ok != tc.wantOK || reason != tc.wantReason {
				t.Fatalf("CanScheduleAutomaticContinuation() = %v/%q, want %v/%q", ok, reason, tc.wantOK, tc.wantReason)
			}
		})
	}
}

func TestAutoContinuePrompt(t *testing.T) {
	run := &schema.RunRecord{
		RunID:          "run_test",
		RuntimeState:   schema.RuntimeCompleted,
		TaskState:      schema.TaskRetryable,
		OriginalPrompt: "Implement the dashboard refresh flow",
		ErrorMessage:   "network error",
		Result: &schema.ProviderResult{
			SummaryMD:  "did part 1",
			NextAction: "resume",
			Questions:  []string{"question?"},
			Warnings:   []string{"warning!"},
		},
	}
	text := AutoContinuePrompt(run)
	for _, needle := range []string{
		"## Original Request",
		"Implement the dashboard refresh flow",
		"run_test",
		"did part 1",
		"resume",
		"question?",
		"warning!",
		"network error",
		"Recovery mode: transient execution retry.",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %q in prompt", needle)
		}
	}

	needsInputRun := &schema.RunRecord{
		RunID:        "run_needs_input",
		RuntimeState: schema.RuntimeCompleted,
		TaskState:    schema.TaskNeedsInput,
		Result: &schema.ProviderResult{
			SummaryMD:  "waiting on a routine choice",
			NextAction: "continue",
			Questions:  []string{"Should I follow the existing pattern?"},
			Warnings:   []string{},
		},
	}
	text = AutoContinuePrompt(needsInputRun)
	if !strings.Contains(text, "paused for routine input") {
		t.Fatalf("needs_input prompt missing routine-input guidance: %s", text)
	}
	if !strings.Contains(text, "Recovery mode: routine input continuation.") {
		t.Fatalf("needs_input prompt missing recovery mode guidance: %s", text)
	}

	resultRecoveryRun := &schema.RunRecord{
		RunID:         "run_result_recovery",
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeMutate,
		WorkspaceRoot: "/tmp/workspace",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		ErrorCode:     errs.CodeResultInvalid,
		ErrorMessage:  "E_RESULT_INVALID: result.json is missing: file does not exist",
		Result: &schema.ProviderResult{
			SummaryMD:  "artifacts are already done",
			NextAction: "resume",
		},
	}
	text = AutoContinuePrompt(resultRecoveryRun)
	for _, needle := range []string{
		"Result recovery:",
		"The previous run appears complete but failed to persist structured output.",
		providerapi.ResultRecoveryPathToken,
		"Create parent directories if needed. Do not reuse another run's recovery file.",
		"Use exactly these fields: task_state, summary_md, next_action, questions, warnings.",
		"Do not use `summary`; use `summary_md`.",
		"orxtr will rerun deterministic verification gates after you return task_state=done.",
		"Do not rerun the mission gate command just to recover structured output",
		"Recovery mode: structured output recovery.",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("result recovery prompt missing %q:\n%s", needle, text)
		}
	}

	codexRun := &schema.RunRecord{
		RunID:         "run_result_recovery_codex",
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		WorkspaceRoot: "/tmp/workspace",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		ErrorCode:     errs.CodeResultInvalid,
		ErrorMessage:  "result.json is missing",
	}
	if text = AutoContinuePrompt(codexRun); strings.Contains(text, "Result recovery:") {
		t.Fatalf("codex mutate should not get workspace result recovery guidance:\n%s", text)
	}

	codexInspectRun := &schema.RunRecord{
		RunID:         "run_result_recovery_codex_inspect",
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		WorkspaceRoot: "/tmp/workspace",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		ErrorCode:     errs.CodeResultInvalid,
		ErrorMessage:  "result.json is missing",
	}
	if text = AutoContinuePrompt(codexInspectRun); !strings.Contains(text, "Result recovery:") {
		t.Fatalf("codex inspect should get workspace result recovery guidance:\n%s", text)
	}

	text = AutoContinuePromptWithMission(&schema.RunRecord{
		RunID:         "run_result_recovery_inspect",
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		WorkspaceRoot: "/tmp/workspace",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		ErrorCode:     errs.CodeResultInvalid,
		ErrorMessage:  "E_RESULT_INVALID: result.json is missing: file does not exist",
		PhaseIndex:    0,
		Result: &schema.ProviderResult{
			SummaryMD:  "audit is already written",
			NextAction: "resume",
		},
	}, &schema.Mission{
		Phases: []schema.Phase{{
			Name:           "check",
			Mode:           schema.ModeInspect,
			Outputs:        []string{"check.md"},
			OnInsufficient: schema.PhaseOnInsufficientRework,
			ReworkTarget:   "implement",
		}},
	})
	for _, needle := range []string{
		"Use these fields: task_state, summary_md, next_action, questions, warnings, artifacts, artifact_verdicts.",
		"Restore each declared inspect output in `artifacts`.",
		"Return `artifact_verdicts` for each declared output using `sufficient|insufficient|blocked`.",
		"`artifact_verdicts` are required for every declared output.",
		"partially_done or not_done, mark the relevant output verdict insufficient",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("mission inspect result recovery prompt missing %q:\n%s", needle, text)
		}
	}

	codexPartialRun := &schema.RunRecord{
		RunID:         "run_partial_outputs",
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		ErrorCode:     errs.CodeResultInvalid,
		ErrorMessage:  "E_RESULT_INVALID: result.json is missing: file does not exist",
		ModifiedByRun: []string{".orxtr/artifacts/index.html", ".orxtr/artifacts/app.js"},
		Result: &schema.ProviderResult{
			SummaryMD:  "implemented most of the app",
			NextAction: "resume",
		},
	}
	text = AutoContinuePrompt(codexPartialRun)
	for _, needle := range []string{
		"Observed file changes from the previous run:",
		"- .orxtr/artifacts/index.html",
		"- .orxtr/artifacts/app.js",
		"Do not treat existing files as proof of completion.",
		"## Self-Review Required",
		"Recovery mode: retryable task failure.",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("partial output prompt missing %q:\n%s", needle, text)
		}
	}

	text = AutoContinuePromptWithMission(&schema.RunRecord{
		RunID:         "run_partial_outputs_mission",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskPartial,
		ModifiedByRun: []string{".orxtr/artifacts/index.html"},
		PhaseIndex:    0,
	}, &schema.Mission{Phases: []schema.Phase{{Outputs: []string{"index.html", "styles.css"}}}})
	for _, needle := range []string{
		"Required outputs to confirm:",
		"- index.html",
		"- styles.css",
		"Verify that each required output exists and is complete before finishing.",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("mission self-review prompt missing %q:\n%s", needle, text)
		}
	}
}

func TestManualContinuePromptPreservesOriginalRequest(t *testing.T) {
	target := &schema.RunRecord{OriginalPrompt: "Ship the handler update with tests"}
	text := ManualContinuePrompt(target, "Address the review feedback and retry")
	for _, needle := range []string{
		"Continue the existing orxtr-managed thread.",
		"## Original Request",
		"Ship the handler update with tests",
		"## New User Instruction",
		"Address the review feedback and retry",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %q in prompt:\n%s", needle, text)
		}
	}
}

func TestAutoContinuePromptWithMissionRendersStructuredDriftCorrection(t *testing.T) {
	run := &schema.RunRecord{
		RunID:        "run_drift",
		RuntimeState: schema.RuntimeCompleted,
		TaskState:    schema.TaskRetryable,
		Result: &schema.ProviderResult{
			SummaryMD:  "scope drifted",
			NextAction: "resume",
			Warnings:   []string{"ordinary warning"},
		},
		DriftCorrection: &schema.DriftCorrection{
			DriftScore:        4,
			Classification:    schema.DriftClassificationMajor,
			Explanation:       "The run started touching unrelated auth code.",
			Concerns:          []string{"Touches auth files", "Broadens the original scope"},
			RecommendedAction: "steer",
			Suggestion:        "Focus only on the requested endpoint changes.",
		},
	}

	text := AutoContinuePromptWithMission(run, nil)
	for _, needle := range []string{
		"## Drift Correction",
		"Classification: major_drift (4/5)",
		"Explanation:\nThe run started touching unrelated auth code.",
		"Concerns:\n- Touches auth files\n- Broadens the original scope",
		"Recommended action:\nsteer",
		"Suggested correction:\nFocus only on the requested endpoint changes.",
		"Warnings:\n- ordinary warning",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %q in prompt:\n%s", needle, text)
		}
	}
}

func TestAutoContinuePromptWithMissionPreservesLiteralDriftCorrectionWarnings(t *testing.T) {
	run := &schema.RunRecord{
		RunID:        "run_legacy_drift",
		RuntimeState: schema.RuntimeCompleted,
		TaskState:    schema.TaskRetryable,
		Result: &schema.ProviderResult{
			SummaryMD:  "scope drifted",
			NextAction: "resume",
			Warnings: []string{
				"DRIFT_CORRECTION: Refocus on the requested endpoint. Concerns: Touches auth files; Expands the task Suggested correction: Limit edits to handlers/api.go",
				"ordinary warning",
			},
		},
	}

	text := AutoContinuePromptWithMission(run, nil)
	for _, needle := range []string{
		"Warnings:",
		"- DRIFT_CORRECTION: Refocus on the requested endpoint. Concerns: Touches auth files; Expands the task Suggested correction: Limit edits to handlers/api.go",
		"- ordinary warning",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %q in prompt:\n%s", needle, text)
		}
	}
}

func TestAutoContinuePromptRecoveryClassUsesPersistedClassification(t *testing.T) {
	run := &schema.RunRecord{
		RunID:          "run_recovery_class",
		RuntimeState:   schema.RuntimeCompleted,
		TaskState:      schema.TaskRetryable,
		RecoveryClass:  "drift_correction",
		OriginalPrompt: "Finish the endpoint implementation",
		Result: &schema.ProviderResult{
			SummaryMD:  "drifted slightly",
			NextAction: "resume",
		},
	}

	text := AutoContinuePrompt(run)
	if strings.Count(text, "## Original Request") != 1 {
		t.Fatalf("expected original request section once:\n%s", text)
	}
	if !strings.Contains(text, "Recovery mode: drift correction.") {
		t.Fatalf("expected drift correction guidance:\n%s", text)
	}
}

func TestAutoContinuePromptResolvedQuestionsShowBasisAndPolicy(t *testing.T) {
	run := &schema.RunRecord{
		RunID:          "run_resolved_questions",
		RuntimeState:   schema.RuntimeCompleted,
		TaskState:      schema.TaskNeedsInput,
		OriginalPrompt: "Ship the API update",
		Result: &schema.ProviderResult{
			SummaryMD:  "need one routine choice",
			NextAction: "continue",
			Questions:  []string{"Should I use the existing API?"},
		},
	}

	text := autoContinuePromptWithMissionResolved(run, nil, []resolvedQuestion{{
		Question:        "Should I use the existing API?",
		SuggestedAnswer: "Yes. Follow the existing API pattern.",
		Reason:          "Prefer existing patterns.",
		PolicyRef:       "auto_response_answers[0]",
	}})
	for _, needle := range []string{
		"## Auto-Resolved Questions",
		"Q: Should I use the existing API?",
		"A: Yes. Follow the existing API pattern.",
		"Basis: Prefer existing patterns.",
		"Policy: auto_response_answers[0]",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %q in prompt:\n%s", needle, text)
		}
	}
}

func TestAutoContinuePromptUsesDeltaProfileForRoutineSameThreadResume(t *testing.T) {
	run := &schema.RunRecord{
		RunID:             "run_delta",
		ProviderSessionID: "session_1",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		OriginalPrompt:    "Ship the API update",
		ErrorMessage:      "retry after routine clarification",
		PhaseIndex:        0,
		Result: &schema.ProviderResult{
			SummaryMD:  "need one routine choice",
			NextAction: "continue",
			Questions:  []string{"Should I use the existing API?"},
		},
	}
	text := AutoContinuePromptWithMission(run, &schema.Mission{
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the endpoint",
			Mode:    schema.ModeMutate,
			Outputs: []string{"notes.md"},
		}},
	})
	for _, needle := range []string{
		"## Current Phase",
		"## Continuation Delta",
		"Should I use the existing API?",
		"Recovery mode: routine input continuation.",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("delta prompt missing %q:\n%s", needle, text)
		}
	}
	for _, needle := range []string{"## Original Request", "Previous summary:", "Previous next_action:"} {
		if strings.Contains(text, needle) {
			t.Fatalf("delta prompt should omit %q:\n%s", needle, text)
		}
	}
}

func TestAutoContinuePromptDeltaProfileKeepsCompletenessReviewGuardrails(t *testing.T) {
	run := &schema.RunRecord{
		RunID:             "run_delta_partial",
		ProviderSessionID: "session_1",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskPartial,
		PhaseIndex:        0,
		ModifiedByRun:     []string{".orxtr/artifacts/index.html"},
		Result: &schema.ProviderResult{
			SummaryMD:  "implemented most of the app",
			NextAction: "resume",
		},
	}
	text := AutoContinuePromptWithMission(run, &schema.Mission{
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the endpoint",
			Mode:    schema.ModeMutate,
			Outputs: []string{"index.html", "styles.css"},
		}},
	})
	for _, needle := range []string{
		"## Continuation Delta",
		"Do not treat existing files as proof of completion.",
		"## Self-Review Required",
		"Required outputs to confirm:",
		"- index.html",
		"- styles.css",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("delta prompt missing %q:\n%s", needle, text)
		}
	}
}

func TestAutoContinuePromptUsesDeltaProfileForStallContinue(t *testing.T) {
	run := &schema.RunRecord{
		RunID:             "run_stall_continue",
		ProviderSessionID: "session_1",
		RuntimeState:      schema.RuntimeInterrupted,
		TaskState:         schema.TaskRetryable,
		RecoveryClass:     "stall_continue",
		PhaseIndex:        0,
		Result: &schema.ProviderResult{
			SummaryMD:  "provider stalled during verification",
			NextAction: "continue",
		},
	}
	text := AutoContinuePromptWithMission(run, &schema.Mission{
		Phases: []schema.Phase{{
			Name:   "implement",
			Prompt: "Finish the implementation",
			Mode:   schema.ModeMutate,
		}},
	})
	for _, needle := range []string{
		"## Continuation Delta",
		"Recovery mode: stalled-run continuation.",
		"Class: stall_continue",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("stall continue prompt missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "## Original Request") {
		t.Fatalf("stall continue delta prompt should omit original request:\n%s", text)
	}
}

func TestAutoContinuePromptUsesFullProfileForStallRestart(t *testing.T) {
	run := &schema.RunRecord{
		RunID:             "run_stall_restart",
		ProviderSessionID: "session_1",
		RuntimeState:      schema.RuntimeInterrupted,
		TaskState:         schema.TaskRetryable,
		RecoveryClass:     "stall_restart",
		OriginalPrompt:    "Recover the implementation safely",
		Result: &schema.ProviderResult{
			SummaryMD:  "provider stalled during verification",
			NextAction: "restart",
		},
	}
	text := AutoContinuePrompt(run)
	for _, needle := range []string{
		"## Original Request",
		"Recover the implementation safely",
		"Recovery mode: stalled-run restart.",
		"Class: stall_restart",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("stall restart prompt missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "## Continuation Delta") {
		t.Fatalf("stall restart prompt should use full profile:\n%s", text)
	}
}

func TestValidateModeForWorkspace(t *testing.T) {
	git := schema.WorkspaceInfo{IsGitRepo: true}
	noGit := schema.WorkspaceInfo{IsGitRepo: false}

	if err := ValidateModeForWorkspace(schema.ModeMutate, git); err != nil {
		t.Fatalf("mutate+git: %v", err)
	}
	if err := ValidateModeForWorkspace(schema.ModeInspect, noGit); err != nil {
		t.Fatalf("inspect+no-git: %v", err)
	}
	if err := ValidateModeForWorkspace(schema.ModeMutate, noGit); errs.Code(err) != errs.CodeGitRequired {
		t.Fatalf("mutate+no-git error code = %q", errs.Code(err))
	}
}

func TestPickString(t *testing.T) {
	if got := PickString("a", "b"); got != "a" {
		t.Fatalf("PickString(a,b) = %q", got)
	}
	if got := PickString("", "b"); got != "b" {
		t.Fatalf("PickString('',b) = %q", got)
	}
}

func TestPathWithinRoot(t *testing.T) {
	if !PathWithinRoot("/a", "/a") {
		t.Fatal("same path should be within root")
	}
	if !PathWithinRoot("/a", "/a/b/c") {
		t.Fatal("child should be within root")
	}
	if PathWithinRoot("/a", "/b") {
		t.Fatal("sibling should not be within root")
	}
	if PathWithinRoot("/a/b", "/a") {
		t.Fatal("parent should not be within root")
	}
}

func TestContinueWorkspaceInfo(t *testing.T) {
	target := &schema.RunRecord{
		WorkspaceRoot: "/tmp/workspace",
		WorkspaceID:   "ws1",
	}
	deps := RuntimeDeps{
		OsGetwd:    func() (string, error) { return "/tmp/workspace/sub", nil },
		RealPath:   func(p string) (string, error) { return p, nil },
		FileExists: func(p string) bool { return strings.HasSuffix(p, ".git") },
		GitRoot:    func(p string) (string, error) { return p, nil },
	}
	ws := ContinueWorkspaceInfo(target, deps)
	if ws.WorkspaceRoot != "/tmp/workspace" {
		t.Fatalf("WorkspaceRoot = %q", ws.WorkspaceRoot)
	}
	if ws.InvocationCWD != "/tmp/workspace/sub" {
		t.Fatalf("InvocationCWD = %q", ws.InvocationCWD)
	}
	if ws.RelativeCWD != "sub" {
		t.Fatalf("RelativeCWD = %q", ws.RelativeCWD)
	}
	if !ws.IsGitRepo {
		t.Fatal("IsGitRepo should be true")
	}
}
