package phase

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/ids"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestRunPhaseCompletionAssessmentRecoversFromRawResultText(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	cfg := schema.Config{
		DefaultProvider: schema.ProviderClaude,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			Model:           "gpt-5.4-medium",
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}
	run := &schema.RunRecord{
		RunID:               "run_phase_main",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            schema.ProviderClaude,
		Mode:                schema.ModeMutate,
		RuleSet:             "base",
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskDone,
		CreatedAt:           "2026-03-22T00:00:00Z",
		UpdatedAt:           "2026-03-22T00:00:00Z",
		PromptHash:          "hash_main",
		MissionRunID:        "mr_1",
		PhaseIndex:          0,
		PhaseName:           "draft",
		SourceWorkspaceRoot: workspace.WorkspaceRoot,
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "next",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	m := &schema.Mission{
		Goal:         "Review phase completion",
		DoneCriteria: []string{"index.html exists"},
		Phases: []schema.Phase{
			{Name: "draft", Prompt: "Create a page", Outputs: []string{"index.html"}},
			{Name: "finalize", Prompt: "Finalize"},
		},
	}

	deps := ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed: true,
					CriteriaAssessment: []evaluator.CriterionResult{{
						Criterion: "index.html exists",
						Met:       true,
						Evidence:  "verified",
					}},
					OutputVerification: evaluator.OutputVerification{
						Expected: []string{"index.html"},
						Found:    []string{"index.html"},
					},
					ForbiddenCheck: evaluator.ForbiddenCheck{},
					Quality: evaluator.QualityAssessment{
						Rating: "sufficient",
					},
					Confidence: 0.93,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4-medium"},
			}}, nil
		},
	}

	got, warnings, err := runPhaseCompletionAssessment(ctx, store, run, m, m.Phases[0], 0, cfg, workspace, deps)
	if err != nil {
		t.Fatalf("runPhaseCompletionAssessment(): %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %#v, want none", warnings)
	}
	if got == nil || got.Result == nil {
		t.Fatal("assessment result = nil")
	}
	if !got.Result.Proceed || got.Result.Confidence != 0.93 {
		t.Fatalf("assessment = %#v", got.Result)
	}
}

func TestRunPhaseCompletionAssessmentIncludesReportedOutputs(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_outputs",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		PromptHash:    "hash_outputs",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
			Artifacts: map[string]string{
				"plan.md": "# plan",
			},
		},
	}
	phaseDef := schema.Phase{Name: "plan", Prompt: "Write a plan", Outputs: []string{"plan.md"}}
	m := &schema.Mission{
		Goal:         "Review phase completion",
		DoneCriteria: []string{"plan.md exists"},
		Phases:       []schema.Phase{phaseDef, {Name: "next"}},
	}
	var captured evaluator.PhaseCompletionInput
	deps := ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessorFunc(func(_ context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				captured = input
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:    true,
						Confidence: 0.9,
						Quality:    evaluator.QualityAssessment{Rating: "sufficient"},
					},
					Meta: evaluator.EvalMeta{Model: "codex-default"},
				}, nil
			}), nil
		},
	}

	if _, _, err := runPhaseCompletionAssessment(ctx, store, run, m, phaseDef, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps); err != nil {
		t.Fatalf("runPhaseCompletionAssessment(): %v", err)
	}
	if len(captured.ReportedOutputs) != 1 || captured.ReportedOutputs[0] != "plan.md" {
		t.Fatalf("captured.ReportedOutputs = %#v", captured.ReportedOutputs)
	}
	if len(captured.OutputEvidence) != 1 {
		t.Fatalf("captured.OutputEvidence = %#v", captured.OutputEvidence)
	}
	if captured.OutputEvidence[0].Name != "plan.md" || captured.OutputEvidence[0].Content != "# plan" || captured.OutputEvidence[0].Source != "provider_artifact" {
		t.Fatalf("captured.OutputEvidence[0] = %#v", captured.OutputEvidence[0])
	}
}

func TestRunPhaseCompletionAssessmentPrefersMaterializedArtifactContent(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_output_file",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		PromptHash:    "hash_output_file",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "phase complete",
			Artifacts: map[string]string{
				"plan.md": "provider copy",
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "plan.md"), []byte("run artifact copy"), 0o600); err != nil {
		t.Fatalf("WriteFile(run artifact): %v", err)
	}

	phaseDef := schema.Phase{Name: "plan", Prompt: "Write a plan", Outputs: []string{"plan.md"}}
	m := &schema.Mission{
		Goal:   "Review phase completion",
		Phases: []schema.Phase{phaseDef, {Name: "next"}},
	}
	var captured evaluator.PhaseCompletionInput
	deps := ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessorFunc(func(_ context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				captured = input
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:    true,
						Confidence: 0.9,
						Quality:    evaluator.QualityAssessment{Rating: "sufficient"},
					},
					Meta: evaluator.EvalMeta{Model: "codex-default"},
				}, nil
			}), nil
		},
	}

	if _, _, err := runPhaseCompletionAssessment(ctx, store, run, m, phaseDef, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps); err != nil {
		t.Fatalf("runPhaseCompletionAssessment(): %v", err)
	}
	if len(captured.OutputEvidence) != 1 {
		t.Fatalf("captured.OutputEvidence = %#v", captured.OutputEvidence)
	}
	if captured.OutputEvidence[0].Content != "run artifact copy" || captured.OutputEvidence[0].Source != "run_artifact" {
		t.Fatalf("captured.OutputEvidence[0] = %#v", captured.OutputEvidence[0])
	}
}

func TestRunPhaseCompletionAssessmentIncludesRecoveredSummaryDelimiterOutputEvidence(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_summary_delimiter_evidence",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:30Z",
		EndedAt:       "2026-03-22T00:00:30Z",
		MissionRunID:  "mr_phase_summary_delimiter_evidence",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "checked\n\n--- BEGIN check.md ---\n1. partially_done: phase-gate docs still lag runtime.\n--- END check.md ---\n",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	phaseDef := schema.Phase{
		Name:           "check",
		Prompt:         "Audit the implementation",
		Mode:           schema.ModeInspect,
		Outputs:        []string{"check.md"},
		OnInsufficient: schema.PhaseOnInsufficientRework,
		ReworkTarget:   "implement",
	}
	m := &schema.Mission{
		Goal:         "Review phase completion",
		DoneCriteria: []string{"check.md is complete"},
		Phases:       []schema.Phase{{Name: "implement"}, phaseDef, {Name: "review"}},
	}
	var captured evaluator.PhaseCompletionInput
	deps := ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessorFunc(func(_ context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				captured = input
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:    true,
						Confidence: 0.9,
						Quality:    evaluator.QualityAssessment{Rating: "sufficient"},
					},
					Meta: evaluator.EvalMeta{Model: "codex-default"},
				}, nil
			}), nil
		},
	}

	if _, _, err := runPhaseCompletionAssessment(ctx, store, run, m, phaseDef, 1, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps); err != nil {
		t.Fatalf("runPhaseCompletionAssessment(): %v", err)
	}
	if captured.PhaseMode != schema.ModeInspect {
		t.Fatalf("captured.PhaseMode = %q, want %q", captured.PhaseMode, schema.ModeInspect)
	}
	if captured.OnInsufficient != schema.PhaseOnInsufficientRework {
		t.Fatalf("captured.OnInsufficient = %q, want %q", captured.OnInsufficient, schema.PhaseOnInsufficientRework)
	}
	if len(captured.OutputEvidence) != 1 {
		t.Fatalf("captured.OutputEvidence = %#v", captured.OutputEvidence)
	}
	if captured.OutputEvidence[0].Name != "check.md" || captured.OutputEvidence[0].Source != "summary_delimiter" {
		t.Fatalf("captured.OutputEvidence[0] = %#v", captured.OutputEvidence[0])
	}
	if !strings.Contains(captured.OutputEvidence[0].Content, "partially_done") {
		t.Fatalf("captured.OutputEvidence[0].Content = %q", captured.OutputEvidence[0].Content)
	}
}

func TestMaybeReviewPhaseCompletionPausesWhenAutomaticContinuationIsUnavailable(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:               "run_phase_main",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            schema.ProviderCodex,
		ProviderSessionID:   "session-1",
		Mode:                schema.ModeMutate,
		RuleSet:             "base",
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskDone,
		AutoContinue:        true,
		AutoContinueLimit:   1,
		AutoContinueAttempt: 1,
		CreatedAt:           "2026-03-22T00:00:00Z",
		UpdatedAt:           "2026-03-22T00:00:00Z",
		PromptHash:          "hash_main",
		MissionRunID:        "mr_1",
		PhaseIndex:          0,
		PhaseName:           "draft",
		SourceWorkspaceRoot: workspace.WorkspaceRoot,
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "next",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_1",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "draft",
			Status: schema.PhaseStatusRunning,
			RunID:  run.RunID,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	m := &schema.Mission{
		Goal: "Review phase completion",
		Phases: []schema.Phase{
			{Name: "draft", Prompt: "Create a page", Outputs: []string{"index.html"}},
			{Name: "finalize", Prompt: "Finalize"},
		},
	}
	deps := ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "missing final polish",
					Quality: evaluator.QualityAssessment{
						Rating: "needs_revision",
					},
					Confidence: 0.9,
				},
				Meta: evaluator.EvalMeta{Model: "codex-default"},
			}}, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not be called when automatic continuation is unavailable")
			return nil, nil, nil
		},
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps, func() time.Time { return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusFailed)
	}
}

func TestMaybeReviewPhaseCompletionPausesWhenPhaseBudgetBlocksRetry(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:               "run_phase_budget_blocked",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            schema.ProviderCodex,
		ProviderSessionID:   "session-budget-blocked",
		Mode:                schema.ModeMutate,
		RuleSet:             "base",
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskDone,
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 0,
		CreatedAt:           "2026-03-22T00:00:00Z",
		UpdatedAt:           "2026-03-22T00:00:00Z",
		PromptHash:          "hash_budget_blocked",
		MissionRunID:        "mr_phase_budget_blocked",
		PhaseIndex:          0,
		PhaseName:           "draft",
		OriginalPrompt:      "Create the page and artifacts",
		SourceWorkspaceRoot: workspace.WorkspaceRoot,
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete but needs revision",
			NextAction: "refine",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:              "draft",
			Status:            schema.PhaseStatusRunning,
			RunID:             run.RunID,
			TokenBudgetTotal:  75,
			TokenBudgetStatus: schema.TokenBudgetStatusExhausted,
			TokenBudgetReason: "budget_exhausted_phase",
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	m := &schema.Mission{
		Goal: "Review phase completion",
		Phases: []schema.Phase{
			{Name: "draft", Prompt: "Create a page", Outputs: []string{"index.html"}},
			{Name: "finalize", Prompt: "Finalize"},
		},
	}
	deps := ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "missing final polish",
					Quality: evaluator.QualityAssessment{
						Rating: "needs_revision",
					},
					Confidence: 0.9,
				},
				Meta: evaluator.EvalMeta{Model: "codex-default"},
			}}, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not be called when the phase budget blocks retry")
			return nil, nil, nil
		},
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps, func() time.Time { return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusFailed)
	}
}

func TestMaybeReviewPhaseCompletionPausesWhenDeclaredOutputsMissing(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_missing_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		ChangedPaths:  []string{"cmd/todo/main.go"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the list command",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_phase_missing_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the CLI",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the list command",
			Mode:    schema.ModeMutate,
			Outputs: []string{"implementation.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement the list command",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.TaskState != schema.TaskPartial {
		t.Fatalf("finalRun.TaskState = %q, want %q", finalRun.TaskState, schema.TaskPartial)
	}
	if finalRun.ErrorCode != errs.CodeResultInvalid {
		t.Fatalf("finalRun.ErrorCode = %q, want %q", finalRun.ErrorCode, errs.CodeResultInvalid)
	}
	if finalRun.ErrorMessage != `phase "implement" is missing declared outputs: implementation.md` {
		t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("missionRun.Phases[0].Status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusFailed)
	}
}

func TestMaybeReviewPhaseCompletionRequiresMaterializedMutateOutputs(t *testing.T) {
	testCases := []struct {
		name   string
		result *schema.ProviderResult
	}{
		{
			name: "provider artifacts",
			result: &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implemented the list command",
				NextAction: "none",
				Artifacts: map[string]string{
					"implementation.md": "# Implementation\n",
				},
			},
		},
		{
			name: "summary delimiters",
			result: &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implemented\n\n--- BEGIN implementation.md ---\n# Implementation\n--- END implementation.md ---\n",
				NextAction: "none",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			store := openPhaseTestStore(t)
			defer func() { _ = store.Close() }()

			ctx := context.Background()
			workspaceRoot := t.TempDir()
			workspace := schema.WorkspaceInfo{
				WorkspaceID:   ids.WorkspaceID(workspaceRoot),
				WorkspaceRoot: workspaceRoot,
				InvocationCWD: workspaceRoot,
				IsGitRepo:     true,
			}
			if err := store.EnsureWorkspace(ctx, workspace); err != nil {
				t.Fatalf("EnsureWorkspace(): %v", err)
			}

			run := &schema.RunRecord{
				RunID:         "run_mutate_nonmaterialized",
				WorkspaceID:   workspace.WorkspaceID,
				WorkspaceRoot: workspace.WorkspaceRoot,
				InvocationCWD: workspace.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeMutate,
				RuntimeState:  schema.RuntimeCompleted,
				TaskState:     schema.TaskDone,
				CreatedAt:     "2026-03-22T00:00:00Z",
				UpdatedAt:     "2026-03-22T00:00:00Z",
				EndedAt:       "2026-03-22T00:00:00Z",
				ChangedPaths:  []string{"cmd/todo/main.go"},
				Result:        tc.result,
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(run): %v", err)
			}

			missionRun := &schema.MissionRun{
				MissionRunID:  "mr_mutate_nonmaterialized",
				WorkspaceID:   workspace.WorkspaceID,
				WorkspaceRoot: workspace.WorkspaceRoot,
				CurrentPhase:  0,
				Status:        schema.MissionRunRunning,
				CreatedAt:     "2026-03-22T00:00:00Z",
				UpdatedAt:     "2026-03-22T00:00:00Z",
				Phases: []schema.PhaseStatus{{
					Name:   "implement",
					RunID:  run.RunID,
					Status: schema.PhaseStatusRunning,
				}},
			}
			if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
				t.Fatalf("UpsertMissionRun(): %v", err)
			}

			finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
				Goal: "Implement the CLI",
				Phases: []schema.Phase{{
					Name:    "implement",
					Prompt:  "Implement the list command",
					Mode:    schema.ModeMutate,
					Outputs: []string{"implementation.md"},
				}},
			}, schema.Phase{
				Name:    "implement",
				Prompt:  "Implement the list command",
				Mode:    schema.ModeMutate,
				Outputs: []string{"implementation.md"},
			}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
				return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
			})
			if err != nil {
				t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
			}
			if !paused {
				t.Fatal("paused = false, want true")
			}
			if finalRun.ErrorMessage != `phase "implement" is missing declared outputs: implementation.md` {
				t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
			}
		})
	}
}

func TestMaybeReviewPhaseCompletionIgnoresStaleWorkspaceArtifactsFromEarlierAttempts(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runStart := time.Date(2026, 3, 22, 0, 0, 0, 0, time.UTC)
	stalePath := missionpkg.WorkspaceArtifactPath(workspaceRoot, "implementation.md")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace artifacts): %v", err)
	}
	if err := os.WriteFile(stalePath, []byte("# stale implementation\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale artifact): %v", err)
	}
	staleTime := runStart.Add(-2 * time.Minute)
	if err := os.Chtimes(stalePath, staleTime, staleTime); err != nil {
		t.Fatalf("Chtimes(stale artifact): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_stale_workspace_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		EndedAt:       schema.NowRFC3339(runStart.Add(30 * time.Second)),
		ChangedPaths:  []string{"cmd/todo/main.go"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the list command",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_stale_workspace_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the CLI",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the list command",
			Mode:    schema.ModeMutate,
			Outputs: []string{"implementation.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement the list command",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
		return runStart.Add(1 * time.Minute)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.ErrorMessage != `phase "implement" is missing declared outputs: implementation.md` {
		t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
	}
}

func TestMaybeReviewPhaseCompletionIgnoresLegacyWorkspaceArtifactsForManifestBackedRuns(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runStart := time.Date(2026, 3, 22, 0, 0, 0, 0, time.UTC)
	stalePath := missionpkg.WorkspaceArtifactPath(workspaceRoot, "implementation.md")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace artifacts): %v", err)
	}
	if err := os.WriteFile(stalePath, []byte("# newer foreign implementation\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale artifact): %v", err)
	}
	freshTime := runStart.Add(2 * time.Minute)
	if err := os.Chtimes(stalePath, freshTime, freshTime); err != nil {
		t.Fatalf("Chtimes(stale artifact): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_manifest_workspace_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		EndedAt:       schema.NowRFC3339(runStart.Add(30 * time.Second)),
		ChangedPaths:  []string{"cmd/todo/main.go"},
		MissionRunID:  "mr_manifest_workspace_output",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the list command",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(workspace.WorkspaceID, missionRun.MissionRunID)), missionpkg.NewArtifactManifest(missionRun.MissionRunID)); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the CLI",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the list command",
			Mode:    schema.ModeMutate,
			Outputs: []string{"implementation.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement the list command",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
		return runStart.Add(3 * time.Minute)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.ErrorMessage != `phase "implement" is missing declared outputs: implementation.md` {
		t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
	}
}

func TestMaybeReviewPhaseCompletionUsesPersistedResultArtifacts(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_persisted_result",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(filepath.Dir(paths.ResultJSON), 0o700); err != nil {
		t.Fatalf("MkdirAll(result dir): %v", err)
	}
	if err := os.WriteFile(paths.ResultJSON, []byte(`{"task_state":"done","summary_md":"persisted result","next_action":"none","questions":[],"warnings":[],"artifacts":{"plan.md":"# Plan\n"}}`), 0o600); err != nil {
		t.Fatalf("WriteFile(result): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, &schema.MissionRun{
		MissionRunID:  "mr_phase_persisted_result",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}, run, &schema.Mission{
		Goal: "Plan the CLI work",
		Phases: []schema.Phase{{
			Name:    "plan",
			Prompt:  "Write the plan",
			Mode:    schema.ModeInspect,
			Outputs: []string{"plan.md"},
		}},
	}, schema.Phase{
		Name:    "plan",
		Prompt:  "Write the plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 0, 30, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.TaskState != schema.TaskDone {
		t.Fatalf("finalRun.TaskState = %q, want %q", finalRun.TaskState, schema.TaskDone)
	}
}

func TestMaybeReviewPhaseCompletionCapturesArtifactsAfterDeterministicRetry(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runStart := time.Date(2026, 3, 22, 0, 0, 0, 0, time.UTC)
	initialRun := &schema.RunRecord{
		RunID:               "run_phase_retry_initial",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            schema.ProviderCodex,
		ProviderSessionID:   "session-phase-retry",
		Mode:                schema.ModeMutate,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskDone,
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 0,
		CreatedAt:           schema.NowRFC3339(runStart),
		UpdatedAt:           schema.NowRFC3339(runStart),
		EndedAt:             schema.NowRFC3339(runStart.Add(15 * time.Second)),
		ChangedPaths:        []string{"docs/multi_ai_cli_adapter_integration.md"},
		MissionRunID:        "mr_phase_retry_runtime_output",
		PhaseIndex:          0,
		PhaseName:           "implement",
		OriginalPrompt:      "Refine the spec and write implementation.md",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the spec changes",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, initialRun); err != nil {
		t.Fatalf("UpsertRun(initialRun): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  initialRun.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  initialRun.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	phaseDef := schema.Phase{
		Name:    "implement",
		Prompt:  "Implement the planned spec refinements",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}

	var retryPrompt string
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, initialRun, &schema.Mission{
		Goal:   "Implement the CLI adapter spec",
		Phases: []schema.Phase{phaseDef},
	}, phaseDef, 0, schema.Config{}, workspace, ExecutorDeps{
		PrepareContinueRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, currentRun *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			retryPrompt = prompt
			return &schema.RunRecord{
				RunID:               "run_phase_retry_materialized",
				WorkspaceID:         currentRun.WorkspaceID,
				WorkspaceRoot:       currentRun.WorkspaceRoot,
				InvocationCWD:       currentRun.InvocationCWD,
				Provider:            currentRun.Provider,
				ProviderSessionID:   currentRun.ProviderSessionID,
				Mode:                currentRun.Mode,
				RuntimeState:        schema.RuntimeRunning,
				TaskState:           schema.TaskRetryable,
				AutoContinue:        true,
				AutoContinueLimit:   currentRun.AutoContinueLimit,
				AutoContinueAttempt: currentRun.AutoContinueAttempt,
				CreatedAt:           schema.NowRFC3339(runStart.Add(20 * time.Second)),
				UpdatedAt:           schema.NowRFC3339(runStart.Add(20 * time.Second)),
				MissionRunID:        currentRun.MissionRunID,
				PhaseIndex:          currentRun.PhaseIndex,
				PhaseName:           currentRun.PhaseName,
			}, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, store *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			runtimePath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "implementation.md")
			if err := os.MkdirAll(filepath.Dir(runtimePath), 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(runtimePath, []byte("# Implementation\n\nRetry succeeded.\n"), 0o600); err != nil {
				return nil, err
			}
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = schema.TaskDone
			run.UpdatedAt = schema.NowRFC3339(runStart.Add(40 * time.Second))
			run.EndedAt = schema.NowRFC3339(runStart.Add(40 * time.Second))
			run.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implementation.md written",
				NextAction: "none",
				Artifacts: map[string]string{
					"implementation.md": runtimePath,
				},
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				return nil, err
			}
			return run, nil
		},
	}, func() time.Time {
		return runStart.Add(1 * time.Minute)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != "run_phase_retry_materialized" {
		t.Fatalf("finalRun.RunID = %q", finalRun.RunID)
	}
	if strings.Contains(retryPrompt, "<mission_run_id>") {
		t.Fatalf("retryPrompt = %q, should use concrete mission path", retryPrompt)
	}
	wantRuntimePath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, "implementation.md")
	if !strings.Contains(retryPrompt, wantRuntimePath) {
		t.Fatalf("retryPrompt = %q, want %q", retryPrompt, wantRuntimePath)
	}
	if len(missionRun.Phases[0].Artifacts) != 1 || missionRun.Phases[0].Artifacts[0] != "implementation.md" {
		t.Fatalf("missionRun.Phases[0].Artifacts = %#v", missionRun.Phases[0].Artifacts)
	}
	wantObserved := filepath.ToSlash(filepath.Join(".orxtr", "runtime", "missions", missionRun.MissionRunID, "artifacts", "implementation.md"))
	if len(finalRun.ModifiedByRun) != 1 || finalRun.ModifiedByRun[0] != wantObserved {
		t.Fatalf("finalRun.ModifiedByRun = %#v, want %q", finalRun.ModifiedByRun, wantObserved)
	}
	data, err := os.ReadFile(filepath.Join(store.PathsForRun(finalRun).ArtifactsDir, "implementation.md"))
	if err != nil {
		t.Fatalf("ReadFile(run artifact): %v", err)
	}
	if string(data) != "# Implementation\n\nRetry succeeded.\n" {
		t.Fatalf("run artifact = %q", string(data))
	}
}

func TestMaybeReviewPhaseCompletionCapturesArtifactsAfterEvaluatorRetry(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runStart := time.Date(2026, 3, 22, 1, 0, 0, 0, time.UTC)
	initialRun := &schema.RunRecord{
		RunID:               "run_phase_eval_retry_initial",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            schema.ProviderCodex,
		ProviderSessionID:   "session-phase-eval-retry",
		Mode:                schema.ModeMutate,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskDone,
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 0,
		CreatedAt:           schema.NowRFC3339(runStart),
		UpdatedAt:           schema.NowRFC3339(runStart),
		EndedAt:             schema.NowRFC3339(runStart.Add(20 * time.Second)),
		MissionRunID:        "mr_phase_eval_retry",
		PhaseIndex:          0,
		PhaseName:           "implement",
		OriginalPrompt:      "Refine the spec and write implementation.md",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "initial implementation complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, initialRun); err != nil {
		t.Fatalf("UpsertRun(initialRun): %v", err)
	}

	initialArtifactPath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, initialRun.MissionRunID, "implementation.md")
	if err := os.MkdirAll(filepath.Dir(initialArtifactPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(initialArtifactPath): %v", err)
	}
	if err := os.WriteFile(initialArtifactPath, []byte("# Implementation\n\nInitial content.\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(initialArtifactPath): %v", err)
	}
	if err := persistRunArtifactObservations(ctx, store, initialRun, []string{"implementation.md"}, func() time.Time { return runStart.Add(25 * time.Second) }); err != nil {
		t.Fatalf("persistRunArtifactObservations(initialRun): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  initialRun.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		Phases: []schema.PhaseStatus{{
			Name:      "implement",
			RunID:     initialRun.RunID,
			Status:    schema.PhaseStatusRunning,
			Artifacts: []string{"implementation.md"},
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	phaseDef := schema.Phase{
		Name:    "implement",
		Prompt:  "Implement the planned spec refinements",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}

	evaluatorCalls := 0
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, initialRun, &schema.Mission{
		Goal:   "Implement the CLI adapter spec",
		Phases: []schema.Phase{phaseDef, {Name: "review", Prompt: "Review", Mode: schema.ModeInspect}},
	}, phaseDef, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessorFunc(func(_ context.Context, _ evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				evaluatorCalls++
				proceed := evaluatorCalls > 1
				rating := "needs_revision"
				if proceed {
					rating = "sufficient"
				}
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:        proceed,
						Recommendation: "tighten the implementation summary",
						Quality: evaluator.QualityAssessment{
							Rating: rating,
						},
						Confidence: 0.9,
					},
					Meta: evaluator.EvalMeta{Model: "codex-default"},
				}, nil
			}), nil
		},
		PrepareContinueRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, currentRun *schema.RunRecord, _ string) (*schema.RunRecord, []string, error) {
			return &schema.RunRecord{
				RunID:               "run_phase_eval_retry_materialized",
				WorkspaceID:         currentRun.WorkspaceID,
				WorkspaceRoot:       currentRun.WorkspaceRoot,
				InvocationCWD:       currentRun.InvocationCWD,
				Provider:            currentRun.Provider,
				ProviderSessionID:   currentRun.ProviderSessionID,
				Mode:                currentRun.Mode,
				RuntimeState:        schema.RuntimeRunning,
				TaskState:           schema.TaskRetryable,
				AutoContinue:        true,
				AutoContinueLimit:   currentRun.AutoContinueLimit,
				AutoContinueAttempt: currentRun.AutoContinueAttempt,
				CreatedAt:           schema.NowRFC3339(runStart.Add(30 * time.Second)),
				UpdatedAt:           schema.NowRFC3339(runStart.Add(30 * time.Second)),
				MissionRunID:        currentRun.MissionRunID,
				PhaseIndex:          currentRun.PhaseIndex,
				PhaseName:           currentRun.PhaseName,
			}, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, store *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			runtimePath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "implementation.md")
			if err := os.WriteFile(runtimePath, []byte("# Implementation\n\nEvaluator retry content.\n"), 0o600); err != nil {
				return nil, err
			}
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = schema.TaskDone
			run.UpdatedAt = schema.NowRFC3339(runStart.Add(50 * time.Second))
			run.EndedAt = schema.NowRFC3339(runStart.Add(50 * time.Second))
			run.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implementation.md refreshed after evaluator retry",
				NextAction: "none",
				Artifacts: map[string]string{
					"implementation.md": runtimePath,
				},
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				return nil, err
			}
			return run, nil
		},
	}, func() time.Time {
		return runStart.Add(1 * time.Minute)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if evaluatorCalls != 2 {
		t.Fatalf("evaluatorCalls = %d, want 2", evaluatorCalls)
	}
	if finalRun.RunID != "run_phase_eval_retry_materialized" {
		t.Fatalf("finalRun.RunID = %q", finalRun.RunID)
	}
	wantObserved := filepath.ToSlash(filepath.Join(".orxtr", "runtime", "missions", missionRun.MissionRunID, "artifacts", "implementation.md"))
	if len(finalRun.ModifiedByRun) != 1 || finalRun.ModifiedByRun[0] != wantObserved {
		t.Fatalf("finalRun.ModifiedByRun = %#v, want %q", finalRun.ModifiedByRun, wantObserved)
	}
	data, err := os.ReadFile(filepath.Join(store.PathsForRun(finalRun).ArtifactsDir, "implementation.md"))
	if err != nil {
		t.Fatalf("ReadFile(run artifact): %v", err)
	}
	if string(data) != "# Implementation\n\nEvaluator retry content.\n" {
		t.Fatalf("run artifact = %q", string(data))
	}
}

func TestMaybeReviewPhaseCompletionFallsBackWhenEvaluatorFailsButOutputsExist(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_eval_fallback",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "# Plan\n",
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_phase_eval_fallback",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}, {
			Name:   "review",
			Status: schema.PhaseStatusPending,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Plan the CLI work",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write the plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
			{Name: "review", Prompt: "Review the plan", Mode: schema.ModeInspect},
		},
	}, schema.Phase{
		Name:    "plan",
		Prompt:  "Write the plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return nil, fmt.Errorf("evaluator unavailable")
		},
	}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 0, 30, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.TaskState != schema.TaskDone {
		t.Fatalf("finalRun.TaskState = %q, want %q", finalRun.TaskState, schema.TaskDone)
	}
}

func TestMaybeReviewPhaseCompletionBlocksBeforeEvaluatorWhenOutputsMissing(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_eval_blocked",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_phase_eval_blocked",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}, {
			Name:   "review",
			Status: schema.PhaseStatusPending,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	evaluatorCalls := 0
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Plan the CLI work",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write the plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
			{Name: "review", Prompt: "Review the plan", Mode: schema.ModeInspect},
		},
	}, schema.Phase{
		Name:    "plan",
		Prompt:  "Write the plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderClaude,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			evaluatorCalls++
			return nil, fmt.Errorf("evaluator unavailable")
		},
	}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if evaluatorCalls != 0 {
		t.Fatalf("evaluatorCalls = %d, want 0", evaluatorCalls)
	}
	if finalRun.ErrorMessage != `phase "plan" is missing declared outputs: plan.md` {
		t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
	}
}

func TestMaybeReviewPhaseCompletionAcceptsInspectRuntimeArtifactWrittenDuringRun(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runStart := time.Date(2026, 3, 22, 0, 0, 0, 0, time.UTC)
	run := &schema.RunRecord{
		RunID:         "run_phase_runtime_written_during_run",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		EndedAt:       schema.NowRFC3339(runStart.Add(30 * time.Second)),
		MissionRunID:  "mr_phase_runtime_written_during_run",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	runtimePath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "plan.md")
	if err := os.MkdirAll(filepath.Dir(runtimePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtimePath): %v", err)
	}
	if err := os.WriteFile(runtimePath, []byte("# Plan\n\nRecovered from current runtime artifact.\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtimePath): %v", err)
	}
	freshTime := runStart.Add(5 * time.Second)
	if err := os.Chtimes(runtimePath, freshTime, freshTime); err != nil {
		t.Fatalf("Chtimes(runtimePath): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Plan the CLI work",
		Phases: []schema.Phase{{
			Name:    "plan",
			Prompt:  "Write the plan",
			Mode:    schema.ModeInspect,
			Outputs: []string{"plan.md"},
		}},
	}, schema.Phase{
		Name:    "plan",
		Prompt:  "Write the plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
		return runStart.Add(1 * time.Minute)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.ErrorMessage != "" {
		t.Fatalf("finalRun.ErrorMessage = %q, want empty", finalRun.ErrorMessage)
	}
}

func TestMaybeReviewPhaseCompletionFailsWhenInspectResultUsesOnlyProseSummary(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_prose_only_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:30Z",
		MissionRunID:  "mr_phase_prose_only_output",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskRetryable,
			SummaryMD: "Inspected the greeter package. Plan: 1. Keep the tests as the contract. 2. Update greeting formatting. 3. Run go test ./... before moving on.",
			Warnings: []string{
				"Workspace is read-only in this phase, so `plan.md` could not be written to disk; the plan is included here instead.",
			},
			NextAction: "return plan.md as an artifact",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Plan the CLI work",
		Phases: []schema.Phase{{
			Name:    "plan",
			Prompt:  "Write the plan",
			Mode:    schema.ModeInspect,
			Outputs: []string{"plan.md"},
		}},
	}, schema.Phase{
		Name:    "plan",
		Prompt:  "Write the plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.ErrorMessage != `phase "plan" is missing declared outputs: plan.md` {
		t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
	}
}

func TestMaybeReviewPhaseCompletionAcceptsInspectSummaryDelimiterOutput(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_summary_delimiter_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:30Z",
		MissionRunID:  "mr_phase_summary_delimiter_output",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "checked\n\n--- BEGIN plan.md ---\n# Plan\n\nRecovered from summary delimiters.\n--- END plan.md ---\n",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Plan the CLI work",
		Phases: []schema.Phase{{
			Name:    "plan",
			Prompt:  "Write the plan",
			Mode:    schema.ModeInspect,
			Outputs: []string{"plan.md"},
		}},
	}, schema.Phase{
		Name:    "plan",
		Prompt:  "Write the plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.ErrorMessage != "" {
		t.Fatalf("finalRun.ErrorMessage = %q, want empty", finalRun.ErrorMessage)
	}
}

func TestMaybeReviewPhaseCompletionUsesMissionDefaultEvaluator(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_phase_default_eval",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
			Artifacts: map[string]string{
				"plan.md": "# Plan\n",
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_phase_default_eval",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}, {
			Name:   "next",
			Status: schema.PhaseStatusPending,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	cfg := configx.Default()
	cfg.Evaluator.PhaseCompletion.Enabled = true
	var captured schema.Config
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Review plan",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write plan", Outputs: []string{"plan.md"}},
			{Name: "next", Prompt: "Continue"},
		},
	}, schema.Phase{Name: "plan", Prompt: "Write plan", Outputs: []string{"plan.md"}}, 0, cfg, workspace, ExecutorDeps{
		NewPhaseCompletionEvaluator: func(got schema.Config) (phaseCompletionAssessor, error) {
			captured = got
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:    true,
					Confidence: 0.9,
					Quality:    evaluator.QualityAssessment{Rating: "sufficient"},
				},
				Meta: evaluator.EvalMeta{Model: "claude-default"},
			}}, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 22, 0, 0, 30, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if !captured.Evaluator.Enabled || captured.Evaluator.Provider != schema.ProviderClaude {
		t.Fatalf("captured.Evaluator = %#v", captured.Evaluator)
	}
}

func TestMaybeReviewPhaseCompletionAutoAdvancesReviewFindingsIntoFix(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_review_route_auto",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "review complete",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "review.md"), []byte("Found two issues."), 0o600); err != nil {
		t.Fatalf("WriteFile(review artifact): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_review_route_auto",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "review", RunID: run.RunID, Status: schema.PhaseStatusRunning},
			{Name: "fix", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	m := &schema.Mission{
		Goal: "Route review findings into fix",
		Phases: []schema.Phase{
			{
				Name:    "review",
				Prompt:  "Review the implementation and write findings.",
				Mode:    schema.ModeInspect,
				Outputs: []string{"review.md"},
			},
			{
				Name:   "fix",
				Prompt: "Address the review findings.",
				Mode:   schema.ModeMutate,
				Inputs: []string{"review.md"},
			},
		},
	}
	var decisions []schema.SupervisoryDecision
	deps := ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "address the two blockers",
					Quality: evaluator.QualityAssessment{
						Rating: "insufficient",
					},
					Confidence: 0.92,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4", InputTokens: 120, OutputTokens: 45},
			}}, nil
		},
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if missionRun.Status != schema.MissionRunRunning {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunRunning)
	}
	if len(decisions) != 2 {
		t.Fatalf("decisions = %+v, want phase completion + routing", decisions)
	}
	if decisions[0].Type != "phase_completion_assessment" || decisions[0].Response != "pause" {
		t.Fatalf("phase completion decision = %+v", decisions[0])
	}
	if decisions[0].InputTokens != 120 || decisions[0].OutputTokens != 45 {
		t.Fatalf("phase completion decision tokens = in=%d out=%d", decisions[0].InputTokens, decisions[0].OutputTokens)
	}
	if decisions[1].Type != "review_findings_routing" || decisions[1].Response != "auto_advance" {
		t.Fatalf("routing decision = %+v", decisions[1])
	}
	if !strings.Contains(decisions[1].Detail, `phase "fix"`) || !strings.Contains(decisions[1].Detail, "review.md") {
		t.Fatalf("routing detail = %q", decisions[1].Detail)
	}
}

func TestMaybeReviewPhaseCompletionAutoAdvancesWhenFixUsesDefaultMutateMode(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_review_route_default_mode",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "review complete",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "review.md"), []byte("Found two issues."), 0o600); err != nil {
		t.Fatalf("WriteFile(review artifact): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_review_route_default_mode",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "review", RunID: run.RunID, Status: schema.PhaseStatusRunning},
			{Name: "fix", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	m := &schema.Mission{
		Goal: "Route review findings into fix",
		Phases: []schema.Phase{
			{
				Name:    "review",
				Prompt:  "Review the implementation and write findings.",
				Mode:    schema.ModeInspect,
				Outputs: []string{"review.md"},
			},
			{
				Name:   "fix",
				Prompt: "Address the review findings.",
				Mode:   schema.ModeMutate,
				Inputs: []string{"review.md"},
			},
		},
	}
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "address the two blockers",
					Quality: evaluator.QualityAssessment{
						Rating: "insufficient",
					},
					Confidence: 0.92,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
			}}, nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
}

func TestMaybeReviewPhaseCompletionRoutesCheckPhaseBackToImplement(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_check_rework",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "check complete",
			NextAction: "none",
			Artifacts:  map[string]string{"check.md": "missing one regression test"},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "check.md"), []byte("Missing the resumed checkpoint regression."), 0o600); err != nil {
		t.Fatalf("WriteFile(check artifact): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_check_rework",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  1,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusCompleted, RunID: "run_impl"},
			{Name: "check", Status: schema.PhaseStatusRunning, RunID: run.RunID},
			{Name: "review", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	m := &schema.Mission{
		Goal: "Route check insufficiency back to implement",
		Phases: []schema.Phase{
			{
				Name:    "implement",
				Prompt:  "Implement the plan",
				Mode:    schema.ModeMutate,
				Outputs: []string{"impl.md"},
			},
			{
				Name:           "check",
				Prompt:         "Verify the implementation against the plan",
				Mode:           schema.ModeInspect,
				Outputs:        []string{"check.md"},
				OnInsufficient: schema.PhaseOnInsufficientRework,
				ReworkTarget:   "implement",
			},
			{
				Name:    "review",
				Prompt:  "Review for regressions",
				Mode:    schema.ModeInspect,
				Outputs: []string{"review.md"},
			},
		},
	}

	var decisions []schema.SupervisoryDecision
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[1], 1, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "Add the resumed checkpoint regression before review.",
					Quality: evaluator.QualityAssessment{
						Rating:   "insufficient",
						Concerns: []string{"the resumed checkpoint regression is still missing"},
					},
					Confidence: 0.91,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
			}}, nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 28, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if missionRun.Status != schema.MissionRunRunning {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunRunning)
	}
	if len(decisions) != 2 {
		t.Fatalf("decisions = %+v, want phase completion + rework routing", decisions)
	}
	if decisions[1].Type != "phase_completion_routing" || decisions[1].Response != "auto_rework" {
		t.Fatalf("routing decision = %+v", decisions[1])
	}
	if !strings.Contains(decisions[1].Detail, `phase "check"`) || !strings.Contains(decisions[1].Detail, `phase "implement"`) {
		t.Fatalf("routing detail = %q", decisions[1].Detail)
	}
	if !strings.Contains(string(decisions[1].Assessment), `"target_phase":"implement"`) {
		t.Fatalf("routing assessment = %s", string(decisions[1].Assessment))
	}
}

func TestMaybeReviewPhaseCompletionRoutesCheckPhaseBackToImplementWhenArtifactDeclaresInsufficientVerdict(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_check_rework_verdict",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "check complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"check.md": "overall verdict: insufficient\n\nbeta.txt is missing.",
			},
			ArtifactVerdicts: map[string]schema.ArtifactVerdict{
				"check.md": {
					Status:  schema.ArtifactVerdictInsufficient,
					Summary: "beta.txt is missing.",
				},
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "check.md"), []byte("overall verdict: insufficient\n\nbeta.txt is missing."), 0o600); err != nil {
		t.Fatalf("WriteFile(check artifact): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_check_rework_verdict",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  1,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusCompleted, RunID: "run_impl"},
			{Name: "check", Status: schema.PhaseStatusRunning, RunID: run.RunID},
			{Name: "review", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	m := &schema.Mission{
		Goal: "Route explicit insufficient verdicts back to implement",
		Phases: []schema.Phase{
			{
				Name:    "implement",
				Prompt:  "Implement the plan",
				Mode:    schema.ModeMutate,
				Outputs: []string{"impl.md"},
			},
			{
				Name:           "check",
				Prompt:         "Verify the implementation against the plan",
				Mode:           schema.ModeInspect,
				Outputs:        []string{"check.md"},
				OnInsufficient: schema.PhaseOnInsufficientRework,
				ReworkTarget:   "implement",
			},
			{
				Name:    "review",
				Prompt:  "Review for regressions",
				Mode:    schema.ModeInspect,
				Outputs: []string{"review.md"},
			},
		},
	}

	var decisions []schema.SupervisoryDecision
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[1], 1, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        true,
					Recommendation: "Return to implement and add beta.txt before review.",
					Quality: evaluator.QualityAssessment{
						Rating: "sufficient",
					},
					Confidence: 0.95,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4-mini"},
			}}, nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 28, 0, 2, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if len(decisions) != 2 {
		t.Fatalf("decisions = %+v, want phase completion + rework routing", decisions)
	}
	if decisions[0].Response != "advance" {
		t.Fatalf("phase completion decision = %+v", decisions[0])
	}
	if decisions[1].Type != "phase_completion_routing" || decisions[1].Response != "auto_rework" {
		t.Fatalf("routing decision = %+v", decisions[1])
	}
	if !strings.Contains(string(decisions[1].Assessment), `"target_phase":"implement"`) {
		t.Fatalf("routing assessment = %s", string(decisions[1].Assessment))
	}
}

func TestMaybeReviewPhaseCompletionAcceptsInsufficientVerdictWithWarning(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_check_accept_warning",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "check complete",
			NextAction: "none",
			Artifacts:  map[string]string{"check.md": "known gap remains"},
			ArtifactVerdicts: map[string]schema.ArtifactVerdict{
				"check.md": {Status: schema.ArtifactVerdictInsufficient, Summary: "known gap remains"},
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_check_accept_warning",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "check",
			Status: schema.PhaseStatusRunning,
			RunID:  run.RunID,
		}},
	}

	m := &schema.Mission{
		Goal: "Allow known gaps to proceed with warning",
		Phases: []schema.Phase{{
			Name:           "check",
			Prompt:         "Verify the implementation",
			Mode:           schema.ModeInspect,
			Outputs:        []string{"check.md"},
			OnInsufficient: schema.PhaseOnInsufficientAcceptWithWarning,
		}},
	}

	var decisions []schema.SupervisoryDecision
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        true,
					Recommendation: "Known gap is acceptable for now.",
					Quality: evaluator.QualityAssessment{
						Rating: "sufficient",
					},
					Confidence: 0.92,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4-mini"},
			}}, nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 28, 0, 3, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if len(decisions) != 1 {
		t.Fatalf("decisions = %+v, want one accept_with_warning routing decision", decisions)
	}
	if decisions[0].Type != "phase_completion_routing" || decisions[0].Response != schema.PhaseOnInsufficientAcceptWithWarning {
		t.Fatalf("routing decision = %+v", decisions[0])
	}
}

func TestMaybeReviewPhaseCompletionEmitsStopRoutingForStructuredBlockedVerdict(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_check_stop",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "blocked",
			NextAction: "none",
			Artifacts:  map[string]string{"check.md": "blocked"},
			ArtifactVerdicts: map[string]schema.ArtifactVerdict{
				"check.md": {Status: schema.ArtifactVerdictBlocked, Summary: "release policy blocks this change"},
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_check_stop",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "check",
			Status: schema.PhaseStatusRunning,
			RunID:  run.RunID,
		}},
	}

	m := &schema.Mission{
		Goal: "Stop on blocked verdict",
		Phases: []schema.Phase{{
			Name:           "check",
			Prompt:         "Verify the implementation",
			Mode:           schema.ModeInspect,
			Outputs:        []string{"check.md"},
			OnInsufficient: schema.PhaseOnInsufficientStop,
		}},
	}

	var decisions []schema.SupervisoryDecision
	_, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         false,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: false},
		},
	}, workspace, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 28, 0, 4, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if len(decisions) != 1 {
		t.Fatalf("decisions = %+v, want one stop routing decision", decisions)
	}
	if decisions[0].Type != "phase_completion_routing" || decisions[0].Response != schema.PhaseOnInsufficientStop {
		t.Fatalf("routing decision = %+v", decisions[0])
	}
}

func TestMaybeReviewPhaseCompletionEmitsDiscardRoutingForStructuredBlockedVerdict(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_check_discard",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "blocked",
			NextAction: "none",
			Artifacts:  map[string]string{"check.md": "blocked"},
			ArtifactVerdicts: map[string]schema.ArtifactVerdict{
				"check.md": {Status: schema.ArtifactVerdictBlocked, Summary: "candidate should be discarded"},
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_check_discard",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "check",
			Status: schema.PhaseStatusRunning,
			RunID:  run.RunID,
		}},
	}

	m := &schema.Mission{
		Goal: "Discard on blocked verdict",
		Phases: []schema.Phase{{
			Name:           "check",
			Prompt:         "Verify the implementation",
			Mode:           schema.ModeInspect,
			Outputs:        []string{"check.md"},
			OnInsufficient: schema.PhaseOnInsufficientDiscard,
		}},
	}

	var decisions []schema.SupervisoryDecision
	_, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         false,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: false},
		},
	}, workspace, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 28, 0, 5, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if len(decisions) != 1 {
		t.Fatalf("decisions = %+v, want one discard routing decision", decisions)
	}
	if decisions[0].Type != "phase_completion_routing" || decisions[0].Response != schema.PhaseOnInsufficientDiscard {
		t.Fatalf("routing decision = %+v", decisions[0])
	}
}

func TestPhaseCompletionRoutingDispositionIgnoresLowConfidenceAndRetryEvaluatorResults(t *testing.T) {
	policy := phaseCompletionRoutingPolicy{
		Enabled:      true,
		Action:       schema.PhaseOnInsufficientStop,
		CurrentPhase: "check",
	}

	lowConfidence := phaseCompletionRoutingDispositionForPhase(&evaluator.PhaseCompletionResult{
		Proceed:    false,
		Confidence: 0.2,
		Quality: evaluator.QualityAssessment{
			Rating: "insufficient",
		},
	}, policy, phaseCompletionVerdictSignal{})
	if lowConfidence.Active {
		t.Fatalf("lowConfidence.Active = true, want false")
	}

	retryRecommended := phaseCompletionRoutingDispositionForPhase(&evaluator.PhaseCompletionResult{
		Proceed:    false,
		Confidence: 0.9,
		Quality: evaluator.QualityAssessment{
			Rating: "needs_revision",
		},
	}, policy, phaseCompletionVerdictSignal{})
	if retryRecommended.Active {
		t.Fatalf("retryRecommended.Active = true, want false")
	}
}

func TestPhaseCompletionRoutingDispositionRespectsProviderSufficientOverEvaluatorInsufficient(t *testing.T) {
	policy := phaseCompletionRoutingPolicy{
		Enabled:          true,
		Action:           schema.PhaseOnInsufficientRework,
		CurrentPhase:     "check",
		HasTarget:        true,
		TargetPhase:      "implement",
		TargetPhaseIndex: 1,
	}
	// Provider explicitly said sufficient; evaluator disagrees.
	verdict := phaseCompletionVerdictSignal{
		Observed: true,
		Active:   false,
		Source:   "check.md",
		Status:   schema.ArtifactVerdictSufficient,
	}
	disposition := phaseCompletionRoutingDispositionForPhase(&evaluator.PhaseCompletionResult{
		Proceed:    false,
		Confidence: 0.92,
		Quality: evaluator.QualityAssessment{
			Rating: "insufficient",
		},
	}, policy, verdict)
	if disposition.Active {
		t.Fatalf("disposition.Active = true: evaluator should not override an explicit provider sufficient verdict")
	}

	// Same evaluator result but provider did NOT observe a verdict → evaluator triggers rework.
	noVerdict := phaseCompletionVerdictSignal{}
	disposition2 := phaseCompletionRoutingDispositionForPhase(&evaluator.PhaseCompletionResult{
		Proceed:    false,
		Confidence: 0.92,
		Quality: evaluator.QualityAssessment{
			Rating: "insufficient",
		},
	}, policy, noVerdict)
	if !disposition2.Active {
		t.Fatalf("disposition2.Active = false: evaluator should trigger rework when provider has no verdict")
	}
}

func TestPhaseCompletionExplicitInsufficientVerdictPrefersActiveStructuredVerdict(t *testing.T) {
	run := &schema.RunRecord{
		Result: &schema.ProviderResult{
			ArtifactVerdicts: map[string]schema.ArtifactVerdict{
				"a.md": {Status: schema.ArtifactVerdictSufficient, Summary: "looks good"},
				"b.md": {Status: schema.ArtifactVerdictInsufficient, Summary: "missing evidence"},
			},
		},
	}
	phaseDef := schema.Phase{
		Name:    "check",
		Outputs: []string{"a.md", "b.md"},
	}

	verdict := phaseCompletionExplicitInsufficientVerdict(nil, run, phaseDef, ExecutorDeps{})
	if !verdict.Active {
		t.Fatalf("verdict.Active = false, want true")
	}
	if verdict.Source != "b.md" {
		t.Fatalf("verdict.Source = %q, want b.md", verdict.Source)
	}
	if verdict.Status != schema.ArtifactVerdictInsufficient {
		t.Fatalf("verdict.Status = %q, want %q", verdict.Status, schema.ArtifactVerdictInsufficient)
	}
}

func TestMaybeReviewPhaseCompletionPausesReviewFindingsWhenNoObviousFixRoute(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_review_route_pause",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "review complete",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "review.md"), []byte("Found two issues."), 0o600); err != nil {
		t.Fatalf("WriteFile(review artifact): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_review_route_pause",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "review", RunID: run.RunID, Status: schema.PhaseStatusRunning},
			{Name: "handoff", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	m := &schema.Mission{
		Goal: "Pause ambiguous review findings",
		Phases: []schema.Phase{
			{
				Name:    "review",
				Prompt:  "Review the implementation and write findings.",
				Mode:    schema.ModeInspect,
				Outputs: []string{"review.md"},
			},
			{
				Name:   "handoff",
				Prompt: "Implement broader refactor work.",
				Mode:   schema.ModeMutate,
				Inputs: []string{"review.md"},
			},
		},
	}
	var decisions []schema.SupervisoryDecision
	deps := ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "the findings need explicit routing",
					Quality: evaluator.QualityAssessment{
						Rating: "insufficient",
					},
					Confidence: 0.9,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
			}}, nil
		},
	}

	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if missionRun.Status != schema.MissionRunPausedFindingsRouting {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFindingsRouting)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusCompleted)
	}
	if len(decisions) != 2 {
		t.Fatalf("decisions = %+v, want phase completion + routing", decisions)
	}
	if decisions[1].Type != "review_findings_routing" || decisions[1].Response != "manual_routing_required" {
		t.Fatalf("routing decision = %+v", decisions[1])
	}
}

func TestMaybeReviewPhaseCompletionFallsBackToFailureWhenReviewHasNoNextPhase(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_review_route_terminal",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		EndedAt:       "2026-03-22T00:00:00Z",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "review complete",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "review.md"), []byte("Found two issues."), 0o600); err != nil {
		t.Fatalf("WriteFile(review artifact): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_review_route_terminal",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  1,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusCompleted},
			{Name: "review", RunID: run.RunID, Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var decisions []schema.SupervisoryDecision
	finalRun, paused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Terminal review",
		Phases: []schema.Phase{{
			Name:   "implement",
			Prompt: "Implement the feature.",
			Mode:   schema.ModeMutate,
		}, {
			Name:    "review",
			Prompt:  "Review the implementation and write findings.",
			Mode:    schema.ModeInspect,
			Outputs: []string{"review.md"},
		}},
	}, schema.Phase{
		Name:    "review",
		Prompt:  "Review the implementation and write findings.",
		Mode:    schema.ModeInspect,
		Outputs: []string{"review.md"},
	}, 1, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "findings remain",
					Quality: evaluator.QualityAssessment{
						Rating: "insufficient",
					},
					Confidence: 0.9,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4", InputTokens: 75, OutputTokens: 21},
			}}, nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybeReviewPhaseCompletion(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if missionRun.Phases[1].Status != schema.PhaseStatusFailed {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[1].Status, schema.PhaseStatusFailed)
	}
	if len(decisions) != 1 || decisions[0].Type != "phase_completion_assessment" {
		t.Fatalf("decisions = %+v, want only phase completion assessment", decisions)
	}
	if decisions[0].InputTokens != 75 || decisions[0].OutputTokens != 21 {
		t.Fatalf("phase completion decision tokens = in=%d out=%d", decisions[0].InputTokens, decisions[0].OutputTokens)
	}
}

func TestQualityGateHasBlockingViolation(t *testing.T) {
	cases := []struct {
		name               string
		violations         []evaluator.ConstraintViolation
		hasForbiddenPolicy bool
		want               bool
	}{
		{name: "policy disabled", violations: []evaluator.ConstraintViolation{{Severity: evaluator.ViolationSeverityDefinite}}, hasForbiddenPolicy: false, want: false},
		{name: "possible violation not blocking", violations: []evaluator.ConstraintViolation{{Severity: evaluator.ViolationSeverityPossible}}, hasForbiddenPolicy: true, want: false},
		{name: "definite violation blocks", violations: []evaluator.ConstraintViolation{{Severity: evaluator.ViolationSeverityDefinite}}, hasForbiddenPolicy: true, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := qualityGateHasBlockingViolation(tc.violations, tc.hasForbiddenPolicy); got != tc.want {
				t.Fatalf("qualityGateHasBlockingViolation() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPhaseCompletionRetryPrompt(t *testing.T) {
	result := &evaluator.PhaseCompletionResult{
		Recommendation: " Tighten the phase output before advancing. ",
		OutputVerification: evaluator.OutputVerification{
			Missing: []evaluator.MissingOutputDetail{
				{Output: " review.md ", Reason: " missing artifact "},
				{Output: "final.md"},
			},
		},
		Quality: evaluator.QualityAssessment{
			Concerns: []string{" concern one ", "concern two"},
		},
	}
	prompt := phaseCompletionRetryPrompt(result)
	for _, needle := range []string{
		"## Phase Completion Review",
		"### Assessment",
		"Tighten the phase output before advancing.",
		"### Missing Outputs",
		"- review.md: missing artifact",
		"- final.md",
		"### Quality Concerns",
		"- concern one",
		"- concern two",
		"Address these issues to complete the phase.",
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("phaseCompletionRetryPrompt() missing %q:\n%s", needle, prompt)
		}
	}

	minimal := phaseCompletionRetryPrompt(nil)
	if strings.Contains(minimal, "### Assessment") || strings.Contains(minimal, "### Missing Outputs") || strings.Contains(minimal, "### Quality Concerns") {
		t.Fatalf("phaseCompletionRetryPrompt(nil) rendered optional sections:\n%s", minimal)
	}
}

type fakePhaseCompletionAssessor struct {
	result *evaluator.PhaseCompletionCallResult
	err    error
}

func (f fakePhaseCompletionAssessor) PhaseCompletionAssessment(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}

type fakePhaseCompletionAssessorFunc func(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error)

func (f fakePhaseCompletionAssessorFunc) PhaseCompletionAssessment(ctx context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
	if f == nil {
		return nil, fmt.Errorf("missing fake phase completion assessor")
	}
	return f(ctx, input)
}
