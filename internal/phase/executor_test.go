package phase

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/ids"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
	"github.com/mssoftjp/orxtr/internal/tokenbudget"
)

func TestExecuteMissionCompletesSequentialPhases(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Providers: schema.Providers{
			Codex:  schema.CodexProviderConfig{Model: "codex-default"},
			Claude: schema.ClaudeProviderConfig{Model: "claude-default"},
		},
	}
	m := &schema.Mission{
		Goal: "Ship phased flow",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Provider: schema.ProviderClaude, Mode: schema.ModeInspect, Effort: "high", Outputs: []string{"plan.md"}},
			{Name: "implement", Prompt: "Implement the provided plan", Inputs: []string{"plan.md"}, Outputs: []string{"notes.md"}, Mode: schema.ModeMutate},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test ./...", FailureAction: schema.GateFailureIgnore},
		},
	}

	var prompts []string
	var prepareInputs []execution.PrepareInput
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, input.Prompt)
			prepareInputs = append(prepareInputs, input)
			run := &schema.RunRecord{
				RunID:                 "run_" + input.PhaseName,
				WorkspaceID:           ws.WorkspaceID,
				WorkspaceRoot:         ws.WorkspaceRoot,
				InvocationCWD:         ws.InvocationCWD,
				Provider:              input.ProviderName,
				Mode:                  input.Mode,
				RuleSet:               input.RuleSet,
				Model:                 input.Model,
				RuntimeState:          schema.RuntimeQueued,
				TaskState:             schema.TaskInProgress,
				CreatedAt:             "2026-03-21T00:00:00Z",
				UpdatedAt:             "2026-03-21T00:00:00Z",
				PromptHash:            "hash_" + input.PhaseName,
				MissionPath:           input.MissionPath,
				SkipVerificationGates: input.SkipVerificationGates,
				MissionRunID:          input.MissionRunID,
				PhaseIndex:            input.PhaseIndex,
				PhaseName:             input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			if err := os.MkdirAll(s.PathsForRun(run).RunDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(run dir): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.UpdatedAt = "2026-03-21T00:01:00Z"
			switch run.PhaseName {
			case "plan":
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "Plan complete",
					NextAction: "implement",
					Questions:  []string{},
					Warnings:   []string{},
					Artifacts: map[string]string{
						"plan.md": "# Plan\n\nImplement the handler.\n",
					},
				}
			case "implement":
				artifactPath := mission.WorkspaceMissionArtifactPath(run.WorkspaceRoot, run.MissionRunID, "notes.md")
				if err := os.MkdirAll(filepath.Dir(artifactPath), 0o700); err != nil {
					t.Fatalf("MkdirAll(): %v", err)
				}
				if err := os.WriteFile(artifactPath, []byte("implementation notes"), 0o600); err != nil {
					t.Fatalf("WriteFile(): %v", err)
				}
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "Implementation complete",
					NextAction: "done",
					Questions:  []string{},
					Warnings:   []string{},
				}
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			return []mission.GateResult{{Name: "test", Passed: true, ExitCode: 0}}, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		ProviderModel: func(cfg schema.Config, provider string) string {
			switch provider {
			case schema.ProviderClaude:
				return cfg.Providers.Claude.Model
			default:
				return cfg.Providers.Codex.Model
			}
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if len(missionRun.VerificationResults) != 2 || !missionRun.VerificationResults[0].Passed || !missionRun.VerificationResults[1].Passed || missionRun.VerificationSummary == "" {
		t.Fatalf("missionRun verification = %+v summary=%q", missionRun.VerificationResults, missionRun.VerificationSummary)
	}
	if len(missionRun.Phases[0].VerificationResults) != 1 || !missionRun.Phases[0].VerificationResults[0].Passed || missionRun.Phases[0].VerificationStatus != "passed" {
		t.Fatalf("phase 0 verification = %+v status=%q", missionRun.Phases[0].VerificationResults, missionRun.Phases[0].VerificationStatus)
	}
	if len(missionRun.Phases[1].VerificationResults) != 1 || !missionRun.Phases[1].VerificationResults[0].Passed || missionRun.Phases[1].VerificationStatus != "passed" {
		t.Fatalf("phase 1 verification = %+v status=%q", missionRun.Phases[1].VerificationResults, missionRun.Phases[1].VerificationStatus)
	}
	if len(missionRun.Phases) != 2 || missionRun.Phases[0].Status != schema.PhaseStatusCompleted || missionRun.Phases[1].Status != schema.PhaseStatusCompleted {
		t.Fatalf("missionRun.Phases = %+v", missionRun.Phases)
	}
	if strings.Join(missionRun.Phases[0].Artifacts, ",") != "plan.md" || strings.Join(missionRun.Phases[1].Artifacts, ",") != "notes.md" {
		t.Fatalf("mission artifacts = %+v", missionRun.Phases)
	}
	if len(prepareInputs) != 2 {
		t.Fatalf("prepareInputs = %d", len(prepareInputs))
	}
	for _, input := range prepareInputs {
		if !input.PromptMissionAware || !input.SkipVerificationGates {
			t.Fatalf("phase prepare input missing phased flags: %+v", input)
		}
	}
	if prepareInputs[0].Effort != "high" {
		t.Fatalf("prepareInputs[0].Effort = %q, want high", prepareInputs[0].Effort)
	}
	if !strings.Contains(prompts[1], "### plan.md") || !strings.Contains(prompts[1], "Implement the handler.") {
		t.Fatalf("implement prompt missing plan artifact:\n%s", prompts[1])
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != schema.MissionRunCompleted {
		t.Fatalf("loaded mission run = %+v", loaded)
	}
	if len(loaded.VerificationResults) != 2 || !loaded.VerificationResults[0].Passed || !loaded.VerificationResults[1].Passed {
		t.Fatalf("loaded verification = %+v", loaded.VerificationResults)
	}
	if len(loaded.Phases[0].VerificationResults) != 1 || len(loaded.Phases[1].VerificationResults) != 1 {
		t.Fatalf("loaded phase verification = %+v", loaded.Phases)
	}
}

func TestExecuteMissionFailsBeforeProviderLaunchWhenMissionRuntimeStateDirCannotBeCreated(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	m := &schema.Mission{
		Goal: "fail fast when runtime state dir cannot be created",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
		},
	}

	prepareRunCalled := false
	_, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		EnsureDir: func(path string, perm os.FileMode) error {
			if filepath.Clean(path) == filepath.Clean(mission.WorkspaceMissionStateDir(workspaceRoot, "mr_runtime_dir_fail")) {
				return fmt.Errorf("state dir blocked")
			}
			return os.MkdirAll(path, perm)
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareRunCalled = true
			return nil, nil, fmt.Errorf("provider launch should not happen")
		},
		ExecuteRunChain: func(_ context.Context, _ *storepkg.Store, _ *schema.RunRecord) (*schema.RunRecord, error) {
			return nil, fmt.Errorf("run execution should not happen")
		},
		NewMissionRunID: func(time.Time) string { return "mr_runtime_dir_fail" },
		Now:             func() time.Time { return time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC) },
	})
	if err == nil {
		t.Fatal("ExecuteMission() error = nil, want runtime state dir failure")
	}
	if !strings.Contains(err.Error(), "state dir blocked") {
		t.Fatalf("ExecuteMission() error = %v", err)
	}
	if prepareRunCalled {
		t.Fatal("PrepareRun was called despite mission runtime setup failure")
	}
}

func TestPrepareMissionRunUsesExecutionWorkspaceRootForIsolatedMission(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	sourceRoot := t.TempDir()
	execRoot := t.TempDir()
	sourceWorkspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(sourceRoot),
		WorkspaceRoot: sourceRoot,
		InvocationCWD: sourceRoot,
		IsGitRepo:     true,
	}
	execWorkspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(execRoot),
		WorkspaceRoot: execRoot,
		InvocationCWD: execRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "prepare isolated mission run",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
		},
	}

	missionRun, err := PrepareMissionRun(ctx, store, ExecuteInput{
		Mission:         m,
		MissionPath:     filepath.Join(sourceRoot, "mission.toml"),
		MissionHash:     "mission-hash",
		Workspace:       execWorkspace,
		SourceWorkspace: sourceWorkspace,
		IsolationMode:   schema.IsolationWorktree,
		TargetBranch:    "main",
		CandidateBranch: "candidate",
		BaseHead:        "abc123",
	}, ExecutorDeps{
		NewMissionRunID: func(time.Time) string { return "mr_isolated_prepare" },
		Now:             func() time.Time { return time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("PrepareMissionRun(): %v", err)
	}
	if missionRun.ExecutionWorkspaceRoot != execRoot {
		t.Fatalf("ExecutionWorkspaceRoot = %q, want %q", missionRun.ExecutionWorkspaceRoot, execRoot)
	}
	if missionRun.WorkspaceRoot != execRoot {
		t.Fatalf("WorkspaceRoot = %q, want %q", missionRun.WorkspaceRoot, execRoot)
	}
	if missionRun.SourceWorkspaceRoot != sourceRoot {
		t.Fatalf("SourceWorkspaceRoot = %q, want %q", missionRun.SourceWorkspaceRoot, sourceRoot)
	}
}

func TestPrepareMissionRunPausesWhenMissionStartQuotaThresholdReached(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	m := &schema.Mission{
		Goal: "Quota guardrail",
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Defaults: schema.QuotaDefaults{
				OnThreshold: schema.QuotaThresholdActionPauseAtBoundary,
			},
			Windows: schema.QuotaWindows{
				Session: schema.QuotaWindow{Enabled: true, ThresholdPercent: 20},
			},
		},
		Phases: []schema.Phase{{
			Name:     "plan",
			Prompt:   "Plan",
			Provider: schema.ProviderCodex,
			Mode:     schema.ModeInspect,
		}},
	}

	missionRun, err := PrepareMissionRun(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      schema.Config{DefaultProvider: schema.ProviderCodex},
		Workspace:   workspace,
	}, ExecutorDeps{
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC) },
		FetchQuotaSnapshots: func(context.Context, string) ([]schema.QuotaSnapshot, error) {
			return []schema.QuotaSnapshot{{
				Provider:         schema.ProviderCodex,
				Window:           schema.QuotaWindowSession,
				RemainingPercent: 15,
				FetchedAt:        "2026-03-31T00:00:00Z",
				Reliable:         true,
			}}, nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareMissionRun(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedQuota {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedQuota)
	}
	if missionRun.CurrentPhase != 0 || missionRun.Phases[0].Status != schema.PhaseStatusPending {
		t.Fatalf("missionRun phase state = %+v", missionRun.Phases[0])
	}
	if missionRun.QuotaStatus != schema.QuotaStatusThresholdReached || missionRun.QuotaWindow != schema.QuotaWindowSession {
		t.Fatalf("missionRun quota = %+v", missionRun)
	}
	if len(missionRun.Warnings) == 0 || !strings.Contains(missionRun.Warnings[0], "mission start paused by quota guardrail") {
		t.Fatalf("missionRun.Warnings = %#v", missionRun.Warnings)
	}
}

func TestExecuteMissionPausesAtQuotaBoundaryBeforeNextPhase(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		Providers:       schema.Providers{Codex: schema.CodexProviderConfig{Model: "gpt-5"}},
	}
	m := &schema.Mission{
		Goal: "Pause on provider quota",
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Defaults: schema.QuotaDefaults{
				OnThreshold: schema.QuotaThresholdActionPauseAfterTurn,
			},
			Windows: schema.QuotaWindows{
				Session: schema.QuotaWindow{Enabled: true, ThresholdPercent: 20},
			},
		},
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Plan", Provider: schema.ProviderCodex, Mode: schema.ModeInspect},
			{Name: "implement", Prompt: "Implement", Provider: schema.ProviderCodex, Mode: schema.ModeMutate},
		},
		VerificationGates: []schema.VerificationGate{{
			Name:    "should-not-run",
			Command: "echo should-not-run",
		}},
	}

	var decisions []schema.SupervisoryDecision
	fetchCalls := 0
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-31T00:00:00Z",
				UpdatedAt:     "2026-03-31T00:00:00Z",
				PromptHash:    "hash_" + input.PhaseName,
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			if err := os.MkdirAll(s.PathsForRun(run).RunDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(run dir): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "done", NextAction: "none"}
			final.UpdatedAt = "2026-03-31T00:01:00Z"
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		RunCommand: func(context.Context, string, string) (string, int, error) {
			t.Fatal("verification command ran despite pause_after_turn quota threshold")
			return "", 0, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC) },
		ProviderModel:   func(schema.Config, string) string { return "gpt-5" },
		FetchQuotaSnapshots: func(context.Context, string) ([]schema.QuotaSnapshot, error) {
			fetchCalls++
			remaining := 80
			if fetchCalls >= 2 {
				remaining = 10
			}
			return []schema.QuotaSnapshot{{
				Provider:         schema.ProviderCodex,
				Window:           schema.QuotaWindowSession,
				RemainingPercent: remaining,
				FetchedAt:        "2026-03-31T00:00:00Z",
				Reliable:         true,
			}}, nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedQuota {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedQuota)
	}
	if missionRun.CurrentPhase != 1 {
		t.Fatalf("missionRun.CurrentPhase = %d, want 1", missionRun.CurrentPhase)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted || missionRun.Phases[1].Status != schema.PhaseStatusPending {
		t.Fatalf("missionRun.Phases = %+v", missionRun.Phases)
	}
	found := false
	for _, decision := range decisions {
		if decision.Type == "quota_threshold_boundary" {
			found = true
			if decision.PolicyRef != "quota" || decision.Response != schema.QuotaThresholdActionPauseAfterTurn {
				t.Fatalf("quota decision = %+v", decision)
			}
		}
	}
	if !found {
		t.Fatalf("decisions = %+v, want quota_threshold_boundary", decisions)
	}
}

func TestRefreshQuotaBoundaryClearsStateForNonCodexPhase(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID:          "mr_quota_stale",
		WorkspaceID:           "ws_quota_stale",
		WorkspaceRoot:         t.TempDir(),
		Status:                schema.MissionRunRunning,
		CreatedAt:             "2026-03-31T00:00:00Z",
		UpdatedAt:             "2026-03-31T00:00:00Z",
		QuotaStatus:           schema.QuotaStatusThresholdReached,
		QuotaReason:           "session quota threshold reached for provider codex: 10% remaining <= 20%",
		QuotaAction:           schema.QuotaThresholdActionPauseAfterTurn,
		QuotaProvider:         schema.ProviderCodex,
		QuotaWindow:           schema.QuotaWindowSession,
		QuotaRemainingPercent: 10,
		QuotaThresholdPercent: 20,
		QuotaSnapshots: []schema.QuotaSnapshot{{
			Provider:         schema.ProviderCodex,
			Window:           schema.QuotaWindowSession,
			RemainingPercent: 10,
			FetchedAt:        "2026-03-31T00:00:00Z",
			Reliable:         true,
		}},
		Phases: []schema.PhaseStatus{
			{Name: "plan", Status: schema.PhaseStatusCompleted},
			{Name: "review", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	m := &schema.Mission{
		Goal: "Mixed providers",
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Defaults: schema.QuotaDefaults{
				OnThreshold: schema.QuotaThresholdActionPauseAtBoundary,
			},
			Windows: schema.QuotaWindows{
				Session: schema.QuotaWindow{Enabled: true, ThresholdPercent: 20},
			},
		},
		Phases: []schema.Phase{
			{Name: "plan", Provider: schema.ProviderCodex, Prompt: "Plan", Mode: schema.ModeInspect},
			{Name: "review", Provider: schema.ProviderClaude, Prompt: "Review", Mode: schema.ModeInspect},
		},
	}

	eval, err := refreshQuotaBoundary(ctx, store, missionRun, m, schema.Config{DefaultProvider: schema.ProviderCodex}, 1, ExecutorDeps{
		FetchQuotaSnapshots: func(context.Context, string) ([]schema.QuotaSnapshot, error) {
			t.Fatal("FetchQuotaSnapshots should not run for non-codex phases")
			return nil, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 31, 0, 2, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("refreshQuotaBoundary(): %v", err)
	}
	if eval.Blocked {
		t.Fatalf("eval = %+v, want non-blocking clear", eval)
	}
	if len(missionRun.QuotaSnapshots) != 0 || missionRun.QuotaStatus != "" || missionRun.QuotaProvider != "" || missionRun.QuotaReason != "" {
		t.Fatalf("missionRun quota state was not cleared: %+v", missionRun)
	}
}

func TestExecuteMissionCompletesWhenRunTokenBudgetBoundaryIsAlreadyDone(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Budget enforcement",
		Phases: []schema.Phase{{
			Name:             "implement",
			Prompt:           "Implement the requested change",
			Mode:             schema.ModeMutate,
			TokenBudgetTotal: 100,
		}},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-budget-hash",
		Config:      configx.Default(),
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:              "run_budget_phase",
				WorkspaceID:        ws.WorkspaceID,
				WorkspaceRoot:      ws.WorkspaceRoot,
				InvocationCWD:      ws.InvocationCWD,
				Provider:           schema.ProviderCodex,
				Mode:               input.Mode,
				RuleSet:            input.RuleSet,
				RuntimeState:       schema.RuntimeQueued,
				TaskState:          schema.TaskInProgress,
				CreatedAt:          "2026-03-24T00:00:00Z",
				UpdatedAt:          "2026-03-24T00:00:00Z",
				PromptHash:         "budget",
				MissionPath:        input.MissionPath,
				MissionRunID:       input.MissionRunID,
				PhaseIndex:         input.PhaseIndex,
				PhaseName:          input.PhaseName,
				TokenBudgetTotal:   input.TokenBudgetTotal,
				TokenUsageReliable: true,
			}
			if err := s.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = schema.TaskDone
			run.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "done", NextAction: "none", Questions: []string{}, Warnings: []string{}}
			run.InputTokens = 70
			run.OutputTokens = 45
			run.TotalTokens = 115
			run.TokenUsageReliable = true
			run.TokenBudgetStatus = schema.TokenBudgetStatusExhausted
			run.TokenBudgetReason = "budget_exhausted_run"
			if err := s.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return run, nil
		},
		Now:             func() time.Time { return time.Date(2026, 3, 24, 0, 0, 0, 0, time.UTC) },
		NewMissionRunID: ids.MissionRunID,
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4" },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("phase status = %q", missionRun.Phases[0].Status)
	}
	if missionRun.CurrentPhase != 0 {
		t.Fatalf("current phase = %d", missionRun.CurrentPhase)
	}
}

func TestExecuteMissionPreservesAccountedTokenUsageAcrossPhaseCompletionPersists(t *testing.T) {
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
	m := &schema.Mission{
		Goal:             "Budget accounting persists",
		TokenBudgetTotal: 100,
		Phases: []schema.Phase{{
			Name:             "implement",
			Prompt:           "Implement the requested change",
			Mode:             schema.ModeMutate,
			TokenBudgetTotal: 90,
		}},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-budget-accounting-hash",
		Config:      configx.Default(),
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:            "run_budget_accounting",
				WorkspaceID:      ws.WorkspaceID,
				WorkspaceRoot:    ws.WorkspaceRoot,
				InvocationCWD:    ws.InvocationCWD,
				Provider:         schema.ProviderCodex,
				Mode:             input.Mode,
				RuleSet:          input.RuleSet,
				RuntimeState:     schema.RuntimeQueued,
				TaskState:        schema.TaskInProgress,
				CreatedAt:        "2026-03-24T00:00:00Z",
				UpdatedAt:        "2026-03-24T00:00:00Z",
				PromptHash:       "budget-accounting",
				MissionPath:      input.MissionPath,
				MissionRunID:     input.MissionRunID,
				PhaseIndex:       input.PhaseIndex,
				PhaseName:        input.PhaseName,
				TokenBudgetTotal: input.TokenBudgetTotal,
			}
			if err := s.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Questions:  []string{},
				Warnings:   []string{},
			}
			final.InputTokens = 70
			final.OutputTokens = 45
			final.TotalTokens = 115
			final.TokenUsageReliable = true
			final.TokenUsageSource = "provider.turn.completed"
			tokenbudget.UpdateRunBudget(&final)
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}

			freshMissionRun, err := s.GetMissionRun(ctx, final.MissionRunID)
			if err != nil {
				t.Fatalf("GetMissionRun(): %v", err)
			}
			tokenbudget.ApplyMissionRunUsage(freshMissionRun, &final)
			if err := mission.PersistMissionRunLocalFirst(ctx, s, freshMissionRun, nil, mission.ArtifactDeps{}); err != nil {
				t.Fatalf("PersistMissionRunLocalFirst(): %v", err)
			}
			return &final, nil
		},
		Now:             func() time.Time { return time.Date(2026, 3, 24, 0, 0, 0, 0, time.UTC) },
		NewMissionRunID: func(time.Time) string { return "mr_phase_budget_accounting" },
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4" },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}

	if missionRun.TotalTokens != 115 {
		t.Fatalf("missionRun.TotalTokens = %d, want 115", missionRun.TotalTokens)
	}
	if !missionRun.TokenUsageReliable {
		t.Fatal("missionRun.TokenUsageReliable = false, want true")
	}
	if missionRun.TokenBudgetStatus != schema.TokenBudgetStatusExhausted {
		t.Fatalf("missionRun.TokenBudgetStatus = %q, want %q", missionRun.TokenBudgetStatus, schema.TokenBudgetStatusExhausted)
	}
	if missionRun.TokenBudgetRemaining != 0 {
		t.Fatalf("missionRun.TokenBudgetRemaining = %d, want 0", missionRun.TokenBudgetRemaining)
	}
	if !reflect.DeepEqual(missionRun.TokenBudgetAccountedRuns, []string{"run_budget_accounting"}) {
		t.Fatalf("missionRun.TokenBudgetAccountedRuns = %+v", missionRun.TokenBudgetAccountedRuns)
	}
	if missionRun.Phases[0].TotalTokens != 115 {
		t.Fatalf("phase.TotalTokens = %d, want 115", missionRun.Phases[0].TotalTokens)
	}
	if !missionRun.Phases[0].TokenUsageReliable {
		t.Fatal("phase.TokenUsageReliable = false, want true")
	}
	if missionRun.Phases[0].TokenBudgetStatus != schema.TokenBudgetStatusExhausted {
		t.Fatalf("phase.TokenBudgetStatus = %q, want %q", missionRun.Phases[0].TokenBudgetStatus, schema.TokenBudgetStatusExhausted)
	}
	if missionRun.Phases[0].TokenBudgetRemaining != 0 {
		t.Fatalf("phase.TokenBudgetRemaining = %d, want 0", missionRun.Phases[0].TokenBudgetRemaining)
	}
	if !reflect.DeepEqual(missionRun.Phases[0].TokenBudgetAccountedRuns, []string{"run_budget_accounting"}) {
		t.Fatalf("phase.TokenBudgetAccountedRuns = %+v", missionRun.Phases[0].TokenBudgetAccountedRuns)
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(loaded): %v", err)
	}
	if loaded.TotalTokens != 115 || loaded.TokenBudgetStatus != schema.TokenBudgetStatusExhausted {
		t.Fatalf("loaded mission budget = %+v", loaded)
	}
	if len(loaded.Phases) != 1 || loaded.Phases[0].TotalTokens != 115 || loaded.Phases[0].TokenBudgetStatus != schema.TokenBudgetStatusExhausted {
		t.Fatalf("loaded phase budget = %+v", loaded.Phases)
	}
}

func TestMaybePauseForTokenBudgetPausesWhenPhaseBudgetIsExhausted(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_phase_budget",
		WorkspaceID:  "ws_phase_budget",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{{
			Name:                 "implement",
			RunID:                "run_phase_budget",
			Status:               schema.PhaseStatusCompleted,
			TokenBudgetTotal:     100,
			TokenBudgetRemaining: 0,
			TokenBudgetStatus:    schema.TokenBudgetStatusExhausted,
			TokenBudgetReason:    "budget_exhausted_phase",
		}},
		CreatedAt: "2026-03-24T00:00:00Z",
		UpdatedAt: "2026-03-24T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_budget",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		InvocationCWD: t.TempDir(),
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed without required artifact",
		},
		CreatedAt:    "2026-03-24T00:00:00Z",
		UpdatedAt:    "2026-03-24T00:00:00Z",
		PromptHash:   "phase-budget",
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	paused, err := maybePauseForTokenBudget(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the feature",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement",
			Mode:    schema.ModeInspect,
			Outputs: []string{"notes.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement",
		Mode:    schema.ModeInspect,
		Outputs: []string{"notes.md"},
	}, 0, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 24, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybePauseForTokenBudget(): %v", err)
	}
	if !paused {
		t.Fatal("maybePauseForTokenBudget() = false, want true")
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != schema.MissionRunPausedFailure {
		t.Fatalf("loaded.Status = %q", loaded.Status)
	}
	if loaded.Phases[0].TokenBudgetReason != "budget_exhausted_phase" {
		t.Fatalf("loaded phase budget reason = %q", loaded.Phases[0].TokenBudgetReason)
	}
}

func TestExecuteMissionKeepsTransitionHeartbeatDuringNextPhaseSetup(t *testing.T) {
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

	var sawHeartbeat bool
	_, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission: &schema.Mission{
			Goal: "Keep handoff heartbeat while starting next phase",
			Phases: []schema.Phase{
				{Name: "plan", Prompt: "Plan", Mode: schema.ModeInspect},
				{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
			},
		},
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-transition-heartbeat",
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			if input.PhaseIndex == 1 {
				current, err := s.GetMissionRun(ctx, input.MissionRunID)
				if err != nil {
					t.Fatalf("GetMissionRun(): %v", err)
				}
				if current.TransitionState != schema.MissionTransitionPhaseHandoffPending {
					t.Fatalf("TransitionState = %q, want %q", current.TransitionState, schema.MissionTransitionPhaseHandoffPending)
				}
				if current.TransitionUpdatedAt == "" {
					t.Fatal("TransitionUpdatedAt = empty, want heartbeat timestamp")
				}
				if current.CurrentPhase != 1 {
					t.Fatalf("CurrentPhase = %d, want 1", current.CurrentPhase)
				}
				if current.Phases[1].Status != schema.PhaseStatusRunning || current.Phases[1].RunID != "" {
					t.Fatalf("phase 1 during setup = %+v", current.Phases[1])
				}
				sawHeartbeat = true
			}

			run := &schema.RunRecord{
				RunID:         fmt.Sprintf("run_%s", input.PhaseName),
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-29T00:00:00Z",
				UpdatedAt:     "2026-03-29T00:00:00Z",
				PromptHash:    "hash_" + input.PhaseName,
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.UpdatedAt = "2026-03-29T00:01:00Z"
			final.EndedAt = "2026-03-29T00:01:00Z"
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Questions:  []string{},
				Warnings:   []string{},
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			return nil, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if !sawHeartbeat {
		t.Fatal("second phase setup did not observe transition heartbeat")
	}
}

func TestMaybePauseForTokenBudgetDiscardPolicyFailsMission(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID:    "mr_phase_budget_discard",
		WorkspaceID:     "ws_phase_budget_discard",
		Status:          schema.MissionRunRunning,
		CurrentPhase:    0,
		IsolationMode:   schema.IsolationWorktree,
		PromotionStatus: schema.PromotionReady,
		Phases: []schema.PhaseStatus{{
			Name:                 "implement",
			RunID:                "run_phase_budget_discard",
			Status:               schema.PhaseStatusCompleted,
			TokenBudgetTotal:     100,
			TokenBudgetRemaining: 0,
			TokenBudgetStatus:    schema.TokenBudgetStatusExhausted,
			TokenBudgetReason:    "budget_exhausted_phase",
		}},
		CreatedAt: "2026-03-24T00:00:00Z",
		UpdatedAt: "2026-03-24T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_budget_discard",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		InvocationCWD: t.TempDir(),
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed without required artifact",
		},
		CreatedAt:    "2026-03-24T00:00:00Z",
		UpdatedAt:    "2026-03-24T00:00:00Z",
		PromptHash:   "phase-budget-discard",
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	paused, err := maybePauseForTokenBudget(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the feature",
		Phases: []schema.Phase{{
			Name:              "implement",
			Prompt:            "Implement",
			Mode:              schema.ModeInspect,
			Outputs:           []string{"notes.md"},
			OnBudgetExhausted: schema.BudgetExhaustedActionDiscard,
		}},
	}, schema.Phase{
		Name:              "implement",
		Prompt:            "Implement",
		Mode:              schema.ModeInspect,
		Outputs:           []string{"notes.md"},
		OnBudgetExhausted: schema.BudgetExhaustedActionDiscard,
	}, 0, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 24, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybePauseForTokenBudget(): %v", err)
	}
	if !paused {
		t.Fatal("maybePauseForTokenBudget() = false, want true")
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != schema.MissionRunFailed {
		t.Fatalf("loaded.Status = %q, want %q", loaded.Status, schema.MissionRunFailed)
	}
	if loaded.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("loaded.Phases[0].Status = %q, want %q", loaded.Phases[0].Status, schema.PhaseStatusFailed)
	}
	if loaded.Phases[0].TokenBudgetReason != "budget_exhausted_phase" {
		t.Fatalf("loaded phase budget reason = %q", loaded.Phases[0].TokenBudgetReason)
	}
	if loaded.PromotionStatus != schema.PromotionDiscarded {
		t.Fatalf("loaded.PromotionStatus = %q, want %q", loaded.PromotionStatus, schema.PromotionDiscarded)
	}
}

func TestMaybePauseForTokenBudgetAllowsAdvanceWhenPhaseBudgetBoundaryIsAlreadyComplete(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_phase_budget_complete",
		WorkspaceID:  "ws_phase_budget_complete",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{{
			Name:                 "implement",
			RunID:                "run_phase_budget_complete",
			Status:               schema.PhaseStatusCompleted,
			TokenBudgetTotal:     100,
			TokenBudgetRemaining: 0,
			TokenBudgetStatus:    schema.TokenBudgetStatusExhausted,
			TokenBudgetReason:    "budget_exhausted_phase",
		}},
		CreatedAt: "2026-03-24T00:00:00Z",
		UpdatedAt: "2026-03-24T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_budget_complete",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed",
			Artifacts: map[string]string{
				"notes.md": "done",
			},
		},
		CreatedAt:    "2026-03-24T00:00:00Z",
		UpdatedAt:    "2026-03-24T00:00:00Z",
		PromptHash:   "phase-budget-complete",
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	paused, err := maybePauseForTokenBudget(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the feature",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement",
			Mode:    schema.ModeInspect,
			Outputs: []string{"notes.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement",
		Mode:    schema.ModeInspect,
		Outputs: []string{"notes.md"},
	}, 0, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 24, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybePauseForTokenBudget(): %v", err)
	}
	if paused {
		t.Fatal("maybePauseForTokenBudget() = true, want false")
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != schema.MissionRunRunning {
		t.Fatalf("loaded.Status = %q, want %q", loaded.Status, schema.MissionRunRunning)
	}
}

func TestMaybePauseForTokenBudgetAllowsAdvanceForFinalPhaseMissionBudgetBoundary(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:      "mr_final_mission_budget",
		WorkspaceID:       "ws_final_mission_budget",
		Status:            schema.MissionRunRunning,
		CurrentPhase:      0,
		TokenBudgetTotal:  100,
		TokenBudgetStatus: schema.TokenBudgetStatusExhausted,
		TokenBudgetReason: "budget_exhausted_mission",
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  "run_final_mission_budget",
			Status: schema.PhaseStatusCompleted,
		}},
		CreatedAt: "2026-03-24T00:00:00Z",
		UpdatedAt: "2026-03-24T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_final_mission_budget",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed",
			Artifacts: map[string]string{
				"notes.md": "done",
			},
		},
		CreatedAt:    "2026-03-24T00:00:00Z",
		UpdatedAt:    "2026-03-24T00:00:00Z",
		PromptHash:   "final-mission-budget",
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	paused, err := maybePauseForTokenBudget(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the feature",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement",
			Mode:    schema.ModeInspect,
			Outputs: []string{"notes.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement",
		Mode:    schema.ModeInspect,
		Outputs: []string{"notes.md"},
	}, 0, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 24, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybePauseForTokenBudget(): %v", err)
	}
	if paused {
		t.Fatal("maybePauseForTokenBudget() = true, want false")
	}
}

func TestMaybePauseForTokenBudgetStillPausesForMidMissionBudgetBoundary(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:      "mr_mid_mission_budget",
		WorkspaceID:       "ws_mid_mission_budget",
		Status:            schema.MissionRunRunning,
		CurrentPhase:      0,
		TokenBudgetTotal:  100,
		TokenBudgetStatus: schema.TokenBudgetStatusExhausted,
		TokenBudgetReason: "budget_exhausted_mission",
		Phases: []schema.PhaseStatus{
			{
				Name:   "implement",
				RunID:  "run_mid_mission_budget",
				Status: schema.PhaseStatusCompleted,
			},
			{
				Name:   "review",
				Status: schema.PhaseStatusPending,
			},
		},
		CreatedAt: "2026-03-24T00:00:00Z",
		UpdatedAt: "2026-03-24T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_mid_mission_budget",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed",
			Artifacts: map[string]string{
				"notes.md": "done",
			},
		},
		CreatedAt:    "2026-03-24T00:00:00Z",
		UpdatedAt:    "2026-03-24T00:00:00Z",
		PromptHash:   "mid-mission-budget",
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	paused, err := maybePauseForTokenBudget(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the feature",
		Phases: []schema.Phase{
			{
				Name:    "implement",
				Prompt:  "Implement",
				Mode:    schema.ModeInspect,
				Outputs: []string{"notes.md"},
			},
			{
				Name:   "review",
				Prompt: "Review",
				Mode:   schema.ModeInspect,
			},
		},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement",
		Mode:    schema.ModeInspect,
		Outputs: []string{"notes.md"},
	}, 0, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, func() time.Time {
		return time.Date(2026, 3, 24, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybePauseForTokenBudget(): %v", err)
	}
	if !paused {
		t.Fatal("maybePauseForTokenBudget() = false, want true")
	}
}

func TestMaybePauseForTokenBudgetPausesWhenEvaluatorHealthIsDegraded(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_phase_budget_degraded",
		WorkspaceID:  "ws_phase_budget_degraded",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:               schema.EvaluatorHealthDegraded,
			ConsecutiveFallbacks: 3,
			LastFallbackType:     "phase_completion_assessment",
			LastFallbackReason:   "phase_completion_unavailable",
		},
		Phases: []schema.PhaseStatus{{
			Name:                 "implement",
			RunID:                "run_phase_budget_degraded",
			Status:               schema.PhaseStatusCompleted,
			TokenBudgetTotal:     100,
			TokenBudgetRemaining: 0,
			TokenBudgetStatus:    schema.TokenBudgetStatusExhausted,
			TokenBudgetReason:    "budget_exhausted_phase",
		}},
		CreatedAt: "2026-03-24T00:00:00Z",
		UpdatedAt: "2026-03-24T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_budget_degraded",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed without required artifact",
		},
		CreatedAt:    "2026-03-24T00:00:00Z",
		UpdatedAt:    "2026-03-24T00:00:00Z",
		PromptHash:   "phase-budget-degraded",
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	var decisions []schema.SupervisoryDecision

	paused, err := maybePauseForTokenBudget(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the feature",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement",
			Mode:    schema.ModeInspect,
			Outputs: []string{"notes.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement",
		Mode:    schema.ModeInspect,
		Outputs: []string{"notes.md"},
	}, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, schema.WorkspaceInfo{WorkspaceRoot: workspaceRoot}, ExecutorDeps{
		AppendDecision: func(s *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return mission.AppendDecision(s.PathsForRun(run).DecisionsJSONL, d)
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			t.Fatal("phase completion evaluator should not run when evaluator health is degraded")
			return nil, nil
		},
	}, func() time.Time {
		return time.Date(2026, 3, 24, 0, 1, 0, 0, time.UTC)
	})
	if err != nil {
		t.Fatalf("maybePauseForTokenBudget(): %v", err)
	}
	if !paused {
		t.Fatal("maybePauseForTokenBudget() = false, want true")
	}
	if len(decisions) != 1 || decisions[0].Type != "token_budget_boundary" || decisions[0].PolicyRef != "evaluator.health" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteMissionCreatesAutoGateSavepoint(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_test",
		IsGitRepo:     true,
	}
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "codex-default"},
		},
	}
	m := &schema.Mission{
		Goal: "Savepoint mission",
		Phases: []schema.Phase{{
			Name:             "implement",
			Prompt:           "Implement the change",
			Mode:             schema.ModeMutate,
			Savepoint:        true,
			SavepointMessage: "accepted boundary",
		}},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:         m,
		MissionPath:     filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:     "mission-hash",
		Config:          cfg,
		Workspace:       workspace,
		SourceWorkspace: workspace,
		MissionRunID:    "mr_savepoint",
		IsolationMode:   schema.IsolationWorktree,
		CandidateBranch: currentBranch(t, workspaceRoot),
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_impl",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash",
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(main.go): %v", err)
			}
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Questions:  []string{},
				Warnings:   []string{},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.SavepointSeq != 1 {
		t.Fatalf("SavepointSeq = %d", missionRun.SavepointSeq)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || !records[0].CreatedCommit || records[0].RunID != "run_impl" {
		t.Fatalf("records = %+v", records)
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(&schema.RunRecord{WorkspaceID: missionRun.WorkspaceID, RunID: "run_impl"}).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) == 0 || decisions[len(decisions)-1].Type != "savepoint_boundary" || decisions[len(decisions)-1].Response != "auto_accept" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteMissionPausesWhenSavepointAutoAcceptIsExplicitlyDisabled(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_test_manual",
		IsGitRepo:     true,
	}
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "codex-default"},
		},
	}
	disabled := false
	m := &schema.Mission{
		Goal: "Savepoint mission manual accept",
		Phases: []schema.Phase{{
			Name:                "implement",
			Prompt:              "Implement the change",
			Mode:                schema.ModeMutate,
			Savepoint:           true,
			SavepointAutoAccept: &disabled,
			SavepointMessage:    "accepted boundary",
		}, {
			Name:   "review",
			Prompt: "Review it",
			Mode:   schema.ModeInspect,
		}},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:         m,
		MissionPath:     filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:     "mission-hash",
		Config:          cfg,
		Workspace:       workspace,
		SourceWorkspace: workspace,
		MissionRunID:    "mr_savepoint_manual",
		IsolationMode:   schema.IsolationWorktree,
		CandidateBranch: currentBranch(t, workspaceRoot),
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_impl_manual",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash-manual",
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(main.go): %v", err)
			}
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedSavepoint {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedSavepoint)
	}
	if missionRun.PendingSavepoint != nil {
		t.Fatalf("missionRun.PendingSavepoint = %+v, want nil", missionRun.PendingSavepoint)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || !records[0].CreatedCommit || records[0].RunID != "run_impl_manual" {
		t.Fatalf("records = %+v", records)
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(&schema.RunRecord{WorkspaceID: missionRun.WorkspaceID, RunID: "run_impl_manual"}).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) == 0 || decisions[len(decisions)-1].Type != "savepoint_boundary" || decisions[len(decisions)-1].Response != "manual_accept" {
		t.Fatalf("decisions = %+v", decisions)
	}

	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Config:     cfg,
		Workspace:  workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_review_manual",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash-review-manual",
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(review): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "reviewed", NextAction: "none"}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final review): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 1, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q, want %q", resumed.Status, schema.MissionRunCompleted)
	}
	if resumed.CurrentPhase != 1 {
		t.Fatalf("resumed.CurrentPhase = %d, want 1", resumed.CurrentPhase)
	}
}

func TestExecuteMissionSuppressesSavepointForReviewFindingsAutoAdvance(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_test",
		IsGitRepo:     true,
	}
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Evaluator: schema.EvaluatorConfig{
			Enabled: true,
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
		},
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "codex-default"},
		},
	}
	m := &schema.Mission{
		Goal: "Review routing mission",
		Phases: []schema.Phase{
			{Name: "review_api", Prompt: "Review the change", Mode: schema.ModeInspect, Outputs: []string{"review.md"}, Savepoint: true},
			{Name: "fix_api", Prompt: "Apply review findings", Mode: schema.ModeMutate, Inputs: []string{"review.md"}},
		},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:         m,
		MissionPath:     filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:     "mission-hash",
		Config:          cfg,
		Workspace:       workspace,
		SourceWorkspace: workspace,
		MissionRunID:    "mr_review_route",
		IsolationMode:   schema.IsolationWorktree,
		CandidateBranch: currentBranch(t, workspaceRoot),
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_" + input.PhaseName,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Artifacts:  map[string]string{},
			}
			switch run.PhaseName {
			case "review_api":
				final.Result.Artifacts["review.md"] = "Fix the handler"
			case "fix_api":
				if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
					t.Fatalf("WriteFile(main.go): %v", err)
				}
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		AppendDecision: func(_ *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(_ context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				result := &evaluator.PhaseCompletionResult{
					Proceed:    true,
					Confidence: 0.95,
				}
				if input.PhaseName == "review_api" {
					result.Proceed = false
					result.Recommendation = "Route the findings into fix"
					result.OutputVerification = evaluator.OutputVerification{
						Expected: []string{"review.md"},
						Found:    []string{"review.md"},
					}
				}
				return &evaluator.PhaseCompletionCallResult{Assessment: result}, nil
			}), nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.SavepointSeq != 0 {
		t.Fatalf("SavepointSeq = %d, want 0", missionRun.SavepointSeq)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %+v, want none", records)
	}
}

func TestResumeMissionCreatesSavepointForApprovedReviewBoundary(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_test",
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Approve review boundary",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Create plan", Mode: schema.ModeInspect, Gate: schema.PhaseGateQualityGate, Savepoint: true, SavepointMessage: "approved"},
			{Name: "implement", Prompt: "Implement it", Mode: schema.ModeMutate},
		},
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_approved_review",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		RepoID:                 workspace.RepoID,
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        currentBranch(t, workspaceRoot),
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "mission-hash",
		CurrentPhase:           0,
		Status:                 schema.MissionRunPausedApproval,
		CreatedAt:              "2026-03-21T00:00:00Z",
		UpdatedAt:              "2026-03-21T00:00:00Z",
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		Phases: []schema.PhaseStatus{
			{Name: "plan", Status: schema.PhaseStatusCompleted, RunID: "run_plan"},
			{Name: "implement", Status: schema.PhaseStatusPending},
		},
	}
	if err := os.WriteFile(missionRun.MissionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := store.UpsertRun(ctx, &schema.RunRecord{
		RunID:         "run_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PhaseIndex:    0,
		PhaseName:     "plan",
		MissionRunID:  missionRun.MissionRunID,
	}); err != nil {
		t.Fatalf("UpsertRun(runPlan): %v", err)
	}

	prepareCount := 0
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareCount++
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_" + input.PhaseName,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "done", NextAction: "none"}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if prepareCount != 1 {
		t.Fatalf("prepareCount = %d, want 1", prepareCount)
	}
	if resumed.Phases[0].RunID != "run_plan" {
		t.Fatalf("phase 0 run = %q, want preserved run_plan", resumed.Phases[0].RunID)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(resumed.WorkspaceID, resumed.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].RunID != "run_plan" {
		t.Fatalf("records = %+v", records)
	}
}

func TestResumeMissionContinuesPausedSavepointWithoutRerunningAcceptedPhase(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_test",
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Resume savepoint",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Create plan", Mode: schema.ModeInspect, Savepoint: true, SavepointMessage: "accepted"},
			{Name: "implement", Prompt: "Implement it", Mode: schema.ModeMutate},
		},
	}
	candidateBranch := currentBranch(t, workspaceRoot)
	pending := &schema.PendingSavepointRecord{
		Seq:             1,
		AttemptID:       "sp-001",
		TS:              "2026-03-21T00:00:00Z",
		MissionRunID:    "mr_paused_savepoint",
		PhaseIndex:      0,
		PhaseName:       "plan",
		RunID:           "run_plan",
		Reason:          mission.SavepointReasonAcceptedPhase,
		Message:         "accepted",
		CandidateBranch: candidateBranch,
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_paused_savepoint",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		RepoID:                 workspace.RepoID,
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        candidateBranch,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "mission-hash",
		CurrentPhase:           0,
		Status:                 schema.MissionRunPausedSavepoint,
		CreatedAt:              "2026-03-21T00:00:00Z",
		UpdatedAt:              "2026-03-21T00:00:00Z",
		SavepointSeq:           1,
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		PendingSavepoint:       pending,
		Phases: []schema.PhaseStatus{
			{Name: "plan", Status: schema.PhaseStatusCompleted, RunID: "run_plan"},
			{Name: "implement", Status: schema.PhaseStatusPending},
		},
	}
	if err := os.WriteFile(missionRun.MissionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := mission.WritePendingSavepoint(rundir.PendingSavepointPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), pending); err != nil {
		t.Fatalf("WritePendingSavepoint(): %v", err)
	}
	if err := store.UpsertRun(ctx, &schema.RunRecord{
		RunID:         "run_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PhaseIndex:    0,
		PhaseName:     "plan",
		MissionRunID:  missionRun.MissionRunID,
	}); err != nil {
		t.Fatalf("UpsertRun(runPlan): %v", err)
	}

	prepareCount := 0
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareCount++
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_" + input.PhaseName,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "done", NextAction: "none"}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if prepareCount != 1 {
		t.Fatalf("prepareCount = %d, want 1", prepareCount)
	}
	if resumed.Phases[0].RunID != "run_plan" {
		t.Fatalf("phase 0 run = %q, want preserved run_plan", resumed.Phases[0].RunID)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(resumed.WorkspaceID, resumed.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].AttemptID != "sp-001" {
		t.Fatalf("records = %+v", records)
	}
}

func TestExecuteMissionCreatesFinalSavepointAfterVerificationPasses(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_final_savepoint",
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Final verification savepoint",
		Phases: []schema.Phase{{
			Name:             "implement",
			Prompt:           "Implement the change",
			Mode:             schema.ModeMutate,
			Savepoint:        true,
			SavepointMessage: "verified boundary",
		}},
		VerificationGates: []schema.VerificationGate{{
			Name:          "tests",
			Command:       "go test ./...",
			FailureAction: schema.GateFailureEscalate,
		}},
	}

	gateSawNoSavepoint := false
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace:       workspace,
		SourceWorkspace: workspace,
		MissionRunID:    "mr_final_savepoint",
		IsolationMode:   schema.IsolationWorktree,
		CandidateBranch: currentBranch(t, workspaceRoot),
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_final",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_final",
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(main.go): %v", err)
			}
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "done", NextAction: "none"}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(workspace.WorkspaceID, "mr_final_savepoint")))
			if err != nil {
				t.Fatalf("ReadSavepoints() during verification: %v", err)
			}
			gateSawNoSavepoint = len(records) == 0
			return []mission.GateResult{{Name: "tests", Passed: true, ExitCode: 0, FailureAction: schema.GateFailureEscalate}}, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if !gateSawNoSavepoint {
		t.Fatal("verification observed a final savepoint before verification passed")
	}
	if missionRun.Status != schema.MissionRunCompleted || missionRun.PromotionStatus != schema.PromotionReady {
		t.Fatalf("missionRun = %+v", missionRun)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].RunID != "run_final" || !records[0].CreatedCommit {
		t.Fatalf("records = %+v", records)
	}
}

func TestExecuteMissionDoesNotCreateFinalSavepointWhenVerificationFails(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_final_fail",
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Verification failure",
		Phases: []schema.Phase{{
			Name:      "implement",
			Prompt:    "Implement the change",
			Mode:      schema.ModeMutate,
			Savepoint: true,
		}},
		VerificationGates: []schema.VerificationGate{{
			Name:          "tests",
			Command:       "go test ./...",
			FailureAction: schema.GateFailureEscalate,
		}},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace:       workspace,
		SourceWorkspace: workspace,
		MissionRunID:    "mr_final_fail",
		IsolationMode:   schema.IsolationWorktree,
		CandidateBranch: currentBranch(t, workspaceRoot),
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_final_fail",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_final_fail",
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(main.go): %v", err)
			}
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "done", NextAction: "none"}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			return []mission.GateResult{{Name: "tests", Passed: false, ExitCode: 1, FailureAction: schema.GateFailureEscalate}}, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %+v, want none", records)
	}
}

func TestResumeMissionFinalReviewDefersSavepointUntilVerificationPasses(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_final_review",
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Approve final review",
		Phases: []schema.Phase{{
			Name:             "review",
			Prompt:           "Review it",
			Mode:             schema.ModeInspect,
			Gate:             schema.PhaseGateQualityGate,
			Savepoint:        true,
			SavepointMessage: "approved final boundary",
		}},
		VerificationGates: []schema.VerificationGate{{
			Name:          "tests",
			Command:       "go test ./...",
			FailureAction: schema.GateFailureEscalate,
		}},
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_final_review",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		RepoID:                 workspace.RepoID,
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        currentBranch(t, workspaceRoot),
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "mission-hash",
		CurrentPhase:           0,
		Status:                 schema.MissionRunPausedApproval,
		CreatedAt:              "2026-03-21T00:00:00Z",
		UpdatedAt:              "2026-03-21T00:00:00Z",
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		Phases: []schema.PhaseStatus{{
			Name:   "review",
			Status: schema.PhaseStatusCompleted,
			RunID:  "run_final_review",
		}},
	}
	if err := os.WriteFile(missionRun.MissionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := store.UpsertRun(ctx, &schema.RunRecord{
		RunID:         "run_final_review",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PhaseIndex:    0,
		PhaseName:     "review",
		MissionRunID:  missionRun.MissionRunID,
	}); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	gateSawNoSavepoint := false
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun() should not be called for final review acceptance")
			return nil, nil, nil
		},
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			t.Fatal("ExecuteRunChain() should not be called for final review acceptance")
			return nil, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(workspace.WorkspaceID, missionRun.MissionRunID)))
			if err != nil {
				t.Fatalf("ReadSavepoints() during verification: %v", err)
			}
			gateSawNoSavepoint = len(records) == 0
			return []mission.GateResult{{Name: "tests", Passed: true, ExitCode: 0, FailureAction: schema.GateFailureEscalate}}, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if !gateSawNoSavepoint {
		t.Fatal("verification observed a final review savepoint before acceptance completed")
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q", resumed.Status)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(resumed.WorkspaceID, resumed.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].RunID != "run_final_review" {
		t.Fatalf("records = %+v", records)
	}
}

func TestResumeMissionFinalPausedSavepointCompletesWithoutRerunningVerification(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGit(t, workspaceRoot, "add", "main.go")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "baseline")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		RepoID:        "repo_final_pause",
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Resume final savepoint",
		Phases: []schema.Phase{{
			Name:      "implement",
			Prompt:    "Implement it",
			Mode:      schema.ModeMutate,
			Savepoint: true,
		}},
		VerificationGates: []schema.VerificationGate{{
			Name:          "tests",
			Command:       "go test ./...",
			FailureAction: schema.GateFailureEscalate,
		}},
	}
	pending := &schema.PendingSavepointRecord{
		Seq:             1,
		AttemptID:       "sp-001",
		TS:              "2026-03-21T00:00:00Z",
		MissionRunID:    "mr_final_pause",
		PhaseIndex:      0,
		PhaseName:       "implement",
		RunID:           "run_final_pause",
		Reason:          mission.SavepointReasonAcceptedPhase,
		CandidateBranch: currentBranch(t, workspaceRoot),
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_final_pause",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		RepoID:                 workspace.RepoID,
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        pending.CandidateBranch,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "mission-hash",
		CurrentPhase:           0,
		Status:                 schema.MissionRunPausedSavepoint,
		CreatedAt:              "2026-03-21T00:00:00Z",
		UpdatedAt:              "2026-03-21T00:00:00Z",
		SavepointSeq:           1,
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		PendingSavepoint:       pending,
		VerificationSummary:    "1/1 verification gates passed",
		VerificationResults: []schema.VerificationGateResult{{
			Name:          "tests",
			Command:       "go test ./...",
			Passed:        true,
			ExitCode:      0,
			FailureAction: schema.GateFailureEscalate,
		}},
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			Status: schema.PhaseStatusCompleted,
			RunID:  "run_final_pause",
		}},
	}
	if err := os.WriteFile(missionRun.MissionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := mission.WritePendingSavepoint(rundir.PendingSavepointPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), pending); err != nil {
		t.Fatalf("WritePendingSavepoint(): %v", err)
	}
	if err := store.UpsertRun(ctx, &schema.RunRecord{
		RunID:         "run_final_pause",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PhaseIndex:    0,
		PhaseName:     "implement",
		MissionRunID:  missionRun.MissionRunID,
	}); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	verificationCalls := 0
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun() should not be called for final paused savepoint resume")
			return nil, nil, nil
		},
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			t.Fatal("ExecuteRunChain() should not be called for final paused savepoint resume")
			return nil, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			verificationCalls++
			return nil, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if verificationCalls != 0 {
		t.Fatalf("verificationCalls = %d, want 0", verificationCalls)
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q", resumed.Status)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(resumed.WorkspaceID, resumed.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].AttemptID != "sp-001" {
		t.Fatalf("records = %+v", records)
	}
}

func TestShouldCreateAcceptedBoundarySavepointForConditionalGate(t *testing.T) {
	if !shouldCreateAcceptedBoundarySavepoint(context.Background(), nil, nil, schema.Phase{Savepoint: true}, schema.PhaseGateConditional) {
		t.Fatal("shouldCreateAcceptedBoundarySavepoint() = false, want true for conditional gate pass")
	}
}

func TestResolveMissionArtifactsProjectsInputsAndIgnoresOlderMissionRuntime(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	oldRuntimePath := mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_old", "plan.md")
	if err := os.MkdirAll(filepath.Dir(oldRuntimePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(old runtime): %v", err)
	}
	if err := os.WriteFile(oldRuntimePath, []byte("stale runtime"), 0o600); err != nil {
		t.Fatalf("WriteFile(old runtime): %v", err)
	}

	if _, err := resolveMissionArtifacts(ctx, store, workspace, workspaceRoot, "mr_new", nil, []string{"plan.md"}, mission.ArtifactDeps{}); err == nil {
		t.Fatal("resolveMissionArtifacts() should reject stale runtime files as implicit seeds")
	}

	inputPath, err := mission.WriteInputArtifact(workspaceRoot, "plan.md", []byte("seed plan"), mission.ArtifactDeps{})
	if err != nil {
		t.Fatalf("WriteInputArtifact(): %v", err)
	}
	if inputPath == "" {
		t.Fatal("inputPath is empty")
	}

	resolved, err := resolveMissionArtifacts(ctx, store, workspace, workspaceRoot, "mr_new", nil, []string{"plan.md"}, mission.ArtifactDeps{})
	if err != nil {
		t.Fatalf("resolveMissionArtifacts(): %v", err)
	}
	if len(resolved) != 1 {
		t.Fatalf("len(resolved) = %d, want 1", len(resolved))
	}
	if !resolved[0].Seed || string(resolved[0].Content) != "seed plan" {
		t.Fatalf("resolved[0] = %+v", resolved[0])
	}
	if want := mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_new", "plan.md"); resolved[0].Path != want {
		t.Fatalf("resolved[0].Path = %q, want %q", resolved[0].Path, want)
	}
	projected, err := os.ReadFile(resolved[0].Path)
	if err != nil {
		t.Fatalf("ReadFile(projected): %v", err)
	}
	if string(projected) != "seed plan" {
		t.Fatalf("projected = %q", string(projected))
	}
}

func TestExecuteMissionAutoRetriesVerificationGateWithEvaluatorTriage(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Evaluator: schema.EvaluatorConfig{
			Enabled:    true,
			Provider:   schema.ProviderCodex,
			Model:      "gpt-5.4-mini",
			GateTriage: schema.EvaluatorToggle{Enabled: true},
		},
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "codex-default"},
		},
	}
	m := &schema.Mission{
		Goal: "Ship a small endpoint",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the endpoint", Mode: schema.ModeInspect},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test ./...", FailureAction: schema.GateFailureRetry},
		},
	}

	var gateCalls int
	var continuePrompts []string
	var decisions []schema.SupervisoryDecision

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:                 "run_initial",
				WorkspaceID:           ws.WorkspaceID,
				WorkspaceRoot:         ws.WorkspaceRoot,
				InvocationCWD:         ws.InvocationCWD,
				Provider:              input.ProviderName,
				ProviderSessionID:     "session-initial",
				Mode:                  input.Mode,
				RuleSet:               input.RuleSet,
				Model:                 input.Model,
				AutoContinue:          true,
				AutoContinueLimit:     2,
				AutoContinueAttempt:   0,
				RuntimeState:          schema.RuntimeQueued,
				TaskState:             schema.TaskInProgress,
				CreatedAt:             "2026-03-21T00:00:00Z",
				UpdatedAt:             "2026-03-21T00:00:00Z",
				PromptHash:            "hash_initial",
				MissionPath:           input.MissionPath,
				SkipVerificationGates: input.SkipVerificationGates,
				MissionRunID:          input.MissionRunID,
				PhaseIndex:            input.PhaseIndex,
				PhaseName:             input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(initial): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.UpdatedAt = "2026-03-21T00:01:00Z"
			final.EndedAt = "2026-03-21T00:01:00Z"
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "Implementation finished",
				NextAction: "done",
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			continuePrompts = append(continuePrompts, prompt)
			next := &schema.RunRecord{
				RunID:               "run_retry",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            schema.ProviderCodex,
				ProviderSessionID:   "session-retry",
				Mode:                target.Mode,
				RuleSet:             target.RuleSet,
				Model:               target.Model,
				AutoContinue:        target.AutoContinue,
				AutoContinueLimit:   target.AutoContinueLimit,
				AutoContinueAttempt: target.AutoContinueAttempt + 1,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           "2026-03-21T00:02:00Z",
				UpdatedAt:           "2026-03-21T00:02:00Z",
				PromptHash:          "hash_retry",
				ContinueOfRunID:     target.RunID,
				MissionPath:         target.MissionPath,
				MissionRunID:        target.MissionRunID,
				PhaseIndex:          target.PhaseIndex,
				PhaseName:           target.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), next); err != nil {
				t.Fatalf("UpsertRun(retry): %v", err)
			}
			return next, nil, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			gateCalls++
			if gateCalls == 1 {
				return []mission.GateResult{
					{Name: "test", Command: "go test ./...", Passed: false, ExitCode: 1, FailureAction: schema.GateFailureRetry, Output: "FAIL: TestEndpoint"},
				}, nil
			}
			return []mission.GateResult{
				{Name: "test", Command: "go test ./...", Passed: true, ExitCode: 0, FailureAction: schema.GateFailureRetry},
			}, nil
		},
		NewGateTriageEvaluator: func(schema.Config) (gateTriageAssessor, error) {
			return fakePhaseGateTriageAssessor{
				gateFn: func(_ context.Context, input evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
					if len(input.Gates) != 1 || input.Gates[0].Name != "test" {
						t.Fatalf("gate triage input = %+v", input)
					}
					return &evaluator.GateTriageCallResult{
						Triage: &evaluator.GateTriageResult{
							Gates: []evaluator.GateTriageAssessment{{
								Name:              "test",
								FailureType:       "fixable",
								Diagnosis:         "The test failure looks bounded.",
								RecommendedAction: schema.GateFailureRetry,
								RetryHint:         "Update the endpoint assertion and rerun the tests.",
								Confidence:        0.91,
							}},
						},
						Meta: evaluator.EvalMeta{
							Model:        "gpt-5.4-mini",
							Latency:      250 * time.Millisecond,
							InputTokens:  120,
							OutputTokens: 40,
						},
					}, nil
				},
			}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			path := store.PathsForRun(&schema.RunRecord{
				WorkspaceID: workspace.WorkspaceID,
				RunID:       d.RunID,
			}).DecisionsJSONL
			if err := mission.AppendDecision(path, d); err != nil {
				t.Fatalf("AppendDecision(%s): %v", d.Type, err)
			}
			if rows, err := mission.ReadDecisions(path); err != nil {
				t.Fatalf("ReadDecisions(%s): %v", d.Type, err)
			} else if len(rows) == 0 {
				t.Fatalf("ReadDecisions(%s): wrote %s but found no rows at %s", d.Type, d.RunID, path)
			}
			return nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		ProviderModel: func(cfg schema.Config, provider string) string {
			return cfg.Providers.Codex.Model
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if gateCalls != 2 {
		t.Fatalf("gateCalls = %d, want 2", gateCalls)
	}
	if missionRun.Phases[0].RunID != "run_retry" {
		t.Fatalf("phase run id = %q, want run_retry", missionRun.Phases[0].RunID)
	}
	if len(continuePrompts) != 1 || !strings.Contains(continuePrompts[0], "Gate Failure Analysis") || !strings.Contains(continuePrompts[0], "Update the endpoint assertion and rerun the tests.") {
		t.Fatalf("continue prompt = %+v", continuePrompts)
	}

	var sawTriage, sawRetry, sawPass bool
	for _, decision := range decisions {
		if decision.Type == "gate_failure_triage" && decision.PolicyRef == "evaluator.gate_triage" && decision.EvaluatorModel == "gpt-5.4-mini" {
			sawTriage = true
		}
		if decision.Response == "gate_retry" && decision.PolicyRef == "verification_gates" {
			sawRetry = true
		}
		if decision.Response == "all_gates_passed" && decision.PolicyRef == "verification_gates" {
			sawPass = true
		}
	}
	if !sawTriage || !sawRetry || !sawPass {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteMissionVerificationGateRetryHonorsMaxRuns(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Evaluator: schema.EvaluatorConfig{
			Enabled:    true,
			Provider:   schema.ProviderCodex,
			Model:      "gpt-5.4-mini",
			GateTriage: schema.EvaluatorToggle{Enabled: true},
		},
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "codex-default"},
		},
	}
	m := &schema.Mission{
		Goal: "Ship a small endpoint",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the endpoint", Mode: schema.ModeInspect, MaxRuns: 1, MaxRunsSet: true},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test ./...", FailureAction: schema.GateFailureRetry},
		},
	}

	var continueCalls int
	var decisions []schema.SupervisoryDecision

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:             "run_initial_budgeted_verification",
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          input.ProviderName,
				ProviderSessionID: "session-initial",
				Mode:              input.Mode,
				RuleSet:           input.RuleSet,
				Model:             input.Model,
				AutoContinue:      true,
				AutoContinueLimit: 2,
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:00:00Z",
				UpdatedAt:         "2026-03-21T00:00:00Z",
				PromptHash:        "hash_initial",
				MissionPath:       input.MissionPath,
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(initial): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.UpdatedAt = "2026-03-21T00:01:00Z"
			final.EndedAt = "2026-03-21T00:01:00Z"
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "Implementation finished",
				NextAction: "done",
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			continueCalls++
			t.Fatal("PrepareContinueRun should not be called once max_runs is exhausted")
			return nil, nil, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			return []mission.GateResult{
				{Name: "test", Command: "go test ./...", Passed: false, ExitCode: 1, FailureAction: schema.GateFailureRetry, Output: "FAIL: TestEndpoint"},
			}, nil
		},
		NewGateTriageEvaluator: func(schema.Config) (gateTriageAssessor, error) {
			return fakePhaseGateTriageAssessor{
				gateFn: func(_ context.Context, input evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
					return &evaluator.GateTriageCallResult{
						Triage: &evaluator.GateTriageResult{
							Gates: []evaluator.GateTriageAssessment{{
								Name:              "test",
								RecommendedAction: schema.GateFailureRetry,
								Confidence:        0.91,
							}},
						},
					}, nil
				},
			}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4-mini" },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if continueCalls != 0 {
		t.Fatalf("continueCalls = %d, want 0", continueCalls)
	}
	if missionRun.Phases[0].RunCount != 1 || missionRun.Phases[0].MaxRuns != 1 {
		t.Fatalf("phase budget state = %+v", missionRun.Phases[0])
	}
	found := false
	for _, decision := range decisions {
		if decision.Response == "verification_gate_retry_budget_exhausted" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteMissionUsesMissionAutoContinueDefaultWithPhaseOverride(t *testing.T) {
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

	m := &schema.Mission{
		Goal:            "Exercise mission auto-continue defaults",
		MaxAutoContinue: 4,
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Plan", Mode: schema.ModeInspect},
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeInspect, MaxAutoContinue: 2},
		},
	}
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
	}

	var gotLimits []int
	var gotEnabled []bool
	var preparedRunIDs []string
	_, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "hash",
		Config:      cfg,
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			gotEnabled = append(gotEnabled, input.AutoContinue)
			gotLimits = append(gotLimits, input.AutoContinueLimit)
			runID := fmt.Sprintf("run_phase_%d", len(gotLimits))
			preparedRunIDs = append(preparedRunIDs, runID)
			run := &schema.RunRecord{
				RunID:             runID,
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				Mode:              schema.ModeInspect,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:00:00Z",
				UpdatedAt:         "2026-03-21T00:00:00Z",
				PromptHash:        runID,
				AutoContinue:      input.AutoContinue,
				AutoContinueLimit: input.AutoContinueLimit,
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(%s): %v", runID, err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final %s): %v", run.RunID, err)
			}
			return &final, nil
		},
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		NewMissionRunID: func(time.Time) string { return "mr_phase_auto_continue" },
		ProviderModel:   func(schema.Config, string) string { return "gpt-test" },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if got := fmt.Sprintf("%v", gotEnabled); got != "[true true]" {
		t.Fatalf("AutoContinue enabled = %s, want [true true]", got)
	}
	if got := fmt.Sprintf("%v", gotLimits); got != "[4 2]" {
		t.Fatalf("AutoContinue limits = %s, want [4 2]", got)
	}
	if got := fmt.Sprintf("%v", preparedRunIDs); got != "[run_phase_1 run_phase_2]" {
		t.Fatalf("preparedRunIDs = %s", got)
	}
}

func TestExecuteMissionPausesForReviewGate(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Review pause",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}, Gate: schema.PhaseGateQualityGate},
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
		},
	}

	prepareCalls := 0
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission: m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Evaluator: schema.EvaluatorConfig{
				Enabled:    true,
				Provider:   schema.ProviderCodex,
				Model:      "gpt-5.4",
				GateTriage: schema.EvaluatorToggle{Enabled: true},
			},
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareCalls++
			run := &schema.RunRecord{
				RunID:                 "run_" + input.PhaseName,
				WorkspaceID:           ws.WorkspaceID,
				WorkspaceRoot:         ws.WorkspaceRoot,
				InvocationCWD:         ws.InvocationCWD,
				Provider:              schema.ProviderCodex,
				Mode:                  schema.ModeInspect,
				RuleSet:               "base",
				RuntimeState:          schema.RuntimeQueued,
				TaskState:             schema.TaskInProgress,
				CreatedAt:             "2026-03-21T00:00:00Z",
				UpdatedAt:             "2026-03-21T00:00:00Z",
				PromptHash:            "hash",
				SkipVerificationGates: input.SkipVerificationGates,
				MissionRunID:          input.MissionRunID,
				PhaseName:             input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "wait",
				Questions:  []string{},
				Warnings:   []string{},
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if prepareCalls != 1 {
		t.Fatalf("prepareCalls = %d, want 1", prepareCalls)
	}
	if missionRun.Status != schema.MissionRunPausedApproval {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted || missionRun.Phases[1].Status != schema.PhaseStatusPending {
		t.Fatalf("missionRun.Phases = %+v", missionRun.Phases)
	}
}

func TestExecuteMissionPausesAtCheckpoint(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Checkpoint mission",
		Phases: []schema.Phase{
			{
				Name:   "implement",
				Prompt: "Implement the feature",
				Mode:   schema.ModeInspect,
				Checkpoint: &schema.CheckpointPolicy{
					EveryNTurns: 1,
					Action:      schema.CheckpointActionReview,
				},
			},
		},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "checkpoint-hash",
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_checkpoint",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_checkpoint",
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChainWithHook: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, hook RunCompletedHook) (*schema.RunRecord, error) {
			final := *run
			final.ProviderSessionID = "session-checkpoint"
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskNeedsInput
			final.TurnCount = 1
			final.UpdatedAt = "2026-03-21T00:01:00Z"
			final.EndedAt = "2026-03-21T00:01:00Z"
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskNeedsInput,
				SummaryMD:  "checkpoint summary",
				NextAction: "continue",
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			paused, err := hook(ctx, s, &final)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("checkpoint hook did not pause the mission")
			}
			return &final, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not be called during initial checkpoint pause")
			return nil, nil, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedCheckpoint {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusRunning || missionRun.Phases[0].RunID == "" {
		t.Fatalf("missionRun.Phases = %+v", missionRun.Phases)
	}
	checkpoint, err := latestCheckpointRecord(store, missionRun)
	if err != nil {
		t.Fatalf("latestCheckpointRecord(): %v", err)
	}
	if checkpoint == nil || checkpoint.Reason != "turn_interval:1" || checkpoint.TurnCount != 1 {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
}

func TestExecuteMissionPausesAtDriftBeforeCheckpoint(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Drift mission",
		Phases: []schema.Phase{
			{
				Name:   "implement",
				Prompt: "Implement the feature",
				Mode:   schema.ModeInspect,
				Checkpoint: &schema.CheckpointPolicy{
					EveryNTurns: 1,
					Action:      schema.CheckpointActionReview,
				},
				Drift: &schema.DriftPolicy{
					Enabled:             true,
					EvaluateEveryNTurns: 1,
					Mode:                schema.DriftModeGate,
					Action:              schema.DriftActionPause,
					MaxDriftScore:       4,
					Gates: []schema.DriftGate{{
						Name:     "scope_check",
						Command:  "printf 21",
						MaxValue: 20,
						Message:  "Too many files changed",
					}},
				},
			},
		},
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "drift-hash",
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_drift",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_drift",
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChainWithHook: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, hook RunCompletedHook) (*schema.RunRecord, error) {
			final := *run
			final.ProviderSessionID = "session-drift"
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskNeedsInput
			final.TurnCount = 1
			final.UpdatedAt = "2026-03-21T00:01:00Z"
			final.EndedAt = "2026-03-21T00:01:00Z"
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskNeedsInput,
				SummaryMD:  "working",
				NextAction: "continue",
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			paused, err := hook(ctx, s, &final)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("drift hook did not pause the mission")
			}
			return &final, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not be called during initial drift pause")
			return nil, nil, nil
		},
		RunCommand: func(_ context.Context, _ string, command string) (string, int, error) {
			if command != "printf 21" {
				t.Fatalf("command = %q", command)
			}
			return "21", 0, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedDrift {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	drift, err := latestDriftRecord(store, missionRun)
	if err != nil {
		t.Fatalf("latestDriftRecord(): %v", err)
	}
	if drift == nil || drift.ActionTaken != schema.DriftActionPause || drift.Result == nil || drift.Result.Classification != schema.DriftClassificationMajor {
		t.Fatalf("drift = %+v", drift)
	}
	checkpoint, err := latestCheckpointRecord(store, missionRun)
	if err != nil {
		t.Fatalf("latestCheckpointRecord(): %v", err)
	}
	if checkpoint != nil {
		t.Fatalf("checkpoint = %+v, want nil", checkpoint)
	}
}

func TestExecuteMissionPausesAtEvaluatorDrift(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "minimal",
		Providers: schema.Providers{
			Codex:  schema.CodexProviderConfig{Model: "codex-default"},
			Claude: schema.ClaudeProviderConfig{Model: "claude-default"},
		},
	}
	m := &schema.Mission{
		Goal: "Keep the implementation on scope",
		Phases: []schema.Phase{{
			Name:   "implement",
			Prompt: "Implement the requested handler",
			Mode:   schema.ModeMutate,
			Drift: &schema.DriftPolicy{
				Enabled:             true,
				EvaluateEveryNTurns: 1,
				Mode:                schema.DriftModeCross,
				Action:              schema.DriftActionPause,
				MaxDriftScore:       4,
			},
		}},
	}

	var prepareInputs []execution.PrepareInput
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "drift-eval-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareInputs = append(prepareInputs, input)
			runID := "run_phase"
			if input.IsDriftEvaluation {
				runID = "run_drift_eval"
			}
			run := &schema.RunRecord{
				RunID:             runID,
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          input.ProviderName,
				Mode:              input.Mode,
				RuleSet:           input.RuleSet,
				Model:             input.Model,
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:00:00Z",
				UpdatedAt:         "2026-03-21T00:00:00Z",
				PromptHash:        "hash_" + runID,
				MissionPath:       input.MissionPath,
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
				IsDriftEvaluation: input.IsDriftEvaluation,
				DriftForRunID:     input.DriftForRunID,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChainWithHook: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, hook RunCompletedHook) (*schema.RunRecord, error) {
			final := *run
			final.ProviderSessionID = "session-main"
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskNeedsInput
			final.TurnCount = 1
			final.UpdatedAt = "2026-03-21T00:01:00Z"
			final.EndedAt = "2026-03-21T00:01:00Z"
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskNeedsInput,
				SummaryMD:  "Starting to refactor shared auth code before the endpoint work",
				NextAction: "continue",
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(main): %v", err)
			}
			paused, err := hook(ctx, s, &final)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("drift hook did not pause evaluator-backed mission")
			}
			return &final, nil
		},
		ExecuteRunChain: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			if !run.IsDriftEvaluation {
				t.Fatalf("ExecuteRunChain(non evaluator) run = %+v", run)
			}
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.ObservedModel = "claude-opus-4.1"
			final.StartedAt = "2026-03-21T00:01:00Z"
			final.UpdatedAt = "2026-03-21T00:01:30Z"
			final.EndedAt = "2026-03-21T00:01:30Z"
			final.InputTokens = 410
			final.OutputTokens = 95
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  `{"drift_score":4,"classification":"major_drift","explanation":"The run is refactoring auth instead of implementing the requested endpoint.","specific_concerns":["Touches unrelated auth code"],"recommended_action":"steer","steering_suggestion":"Focus only on the requested endpoint implementation.","confidence":0.94}`,
				NextAction: "none",
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(evaluator): %v", err)
			}
			return &final, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not be called during initial evaluator drift pause")
			return nil, nil, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		ProviderModel: func(cfg schema.Config, provider string) string {
			switch provider {
			case schema.ProviderClaude:
				return cfg.Providers.Claude.Model
			default:
				return cfg.Providers.Codex.Model
			}
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedDrift {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if len(prepareInputs) != 2 {
		t.Fatalf("prepareInputs len = %d, want 2", len(prepareInputs))
	}
	if !prepareInputs[1].IsDriftEvaluation || prepareInputs[1].ProviderName != schema.ProviderClaude || prepareInputs[1].DriftForRunID != "run_phase" {
		t.Fatalf("evaluator prepare input = %+v", prepareInputs[1])
	}
	drift, err := latestDriftRecord(store, missionRun)
	if err != nil {
		t.Fatalf("latestDriftRecord(): %v", err)
	}
	if drift == nil || drift.EvaluatorProvider != schema.ProviderClaude || drift.EvaluatorRunID != "run_drift_eval" {
		t.Fatalf("drift evaluator linkage = %+v", drift)
	}
	if drift.EvaluatorModel != "claude-opus-4.1" || drift.LatencyMS != 30000 || drift.InputTokens != 410 || drift.OutputTokens != 95 {
		t.Fatalf("drift evaluator metadata = %+v", drift)
	}
	if drift.Result == nil || drift.Result.Classification != schema.DriftClassificationMajor || !strings.Contains(drift.Result.SteeringSuggestion, "requested endpoint") {
		t.Fatalf("drift result = %+v", drift.Result)
	}
}

func TestExecuteMissionSkipsArtifactWarningsWhenPhaseRunFails(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Failure propagation",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Provider: schema.ProviderClaude, Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
		},
	}

	var warnings []string
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission: m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Evaluator: schema.EvaluatorConfig{
				Enabled:    true,
				Provider:   schema.ProviderCodex,
				Model:      "gpt-5.4",
				GateTriage: schema.EvaluatorToggle{Enabled: true},
			},
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:                 "run_" + input.PhaseName,
				WorkspaceID:           ws.WorkspaceID,
				WorkspaceRoot:         ws.WorkspaceRoot,
				InvocationCWD:         ws.InvocationCWD,
				Provider:              schema.ProviderClaude,
				Mode:                  schema.ModeInspect,
				RuleSet:               "base",
				RuntimeState:          schema.RuntimeQueued,
				TaskState:             schema.TaskInProgress,
				CreatedAt:             "2026-03-21T00:00:00Z",
				UpdatedAt:             "2026-03-21T00:00:00Z",
				PromptHash:            "hash",
				SkipVerificationGates: input.SkipVerificationGates,
				MissionRunID:          input.MissionRunID,
				PhaseName:             input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeFailed
			final.TaskState = schema.TaskRetryable
			final.ErrorMessage = "API Error: Unable to connect to API (FailedToOpenSocket)"
			final.UpdatedAt = "2026-03-21T00:01:00Z"
			final.EndedAt = final.UpdatedAt
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	for _, warning := range warnings {
		if strings.Contains(warning, `did not return inspect artifact "plan.md"`) {
			t.Fatalf("warnings = %#v, unexpected artifact warning", warnings)
		}
	}
}

func TestExecuteMissionPausesForConditionalGateReview(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Conditional review pause",
		Phases: []schema.Phase{
			{
				Name:        "plan",
				Prompt:      "Write a plan",
				Mode:        schema.ModeInspect,
				Outputs:     []string{"plan.md"},
				Gate:        schema.PhaseGateConditional,
				GateCommand: "test -s '{{artifact_path:plan.md}}'",
			},
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
		},
	}

	prepareCalls := 0
	runCommands := 0
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission: m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Evaluator: schema.EvaluatorConfig{
				Enabled:    true,
				Provider:   schema.ProviderCodex,
				Model:      "gpt-5.4",
				GateTriage: schema.EvaluatorToggle{Enabled: true},
			},
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareCalls++
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "gate",
				Questions:  []string{},
				Warnings:   []string{},
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunCommand: func(_ context.Context, cwd, command string) (string, int, error) {
			runCommands++
			if cwd != workspaceRoot || command != "test -s '"+mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRunIDForTest(command, workspaceRoot, t), "plan.md")+"'" {
				t.Fatalf("RunCommand() = %q, %q", cwd, command)
			}
			return "", 1, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if prepareCalls != 1 || runCommands != 1 {
		t.Fatalf("prepareCalls/runCommands = %d/%d, want 1/1", prepareCalls, runCommands)
	}
	if missionRun.Status != schema.MissionRunPausedApproval {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted || missionRun.Phases[1].Status != schema.PhaseStatusPending {
		t.Fatalf("missionRun.Phases = %+v", missionRun.Phases)
	}
}

func missionRunIDForTest(command string, workspaceRoot string, t *testing.T) string {
	t.Helper()
	prefix := "test -s '"
	suffix := "'"
	if !strings.HasPrefix(command, prefix) || !strings.HasSuffix(command, suffix) {
		t.Fatalf("unexpected command format %q", command)
	}
	path := strings.TrimSuffix(strings.TrimPrefix(command, prefix), suffix)
	dir := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions")
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		t.Fatalf("filepath.Rel(): %v", err)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 3 {
		t.Fatalf("unexpected artifact path %q", path)
	}
	return parts[0]
}

func TestExecuteMissionPausesForConditionalGateEscalate(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Conditional escalation pause",
		Phases: []schema.Phase{
			{
				Name:              "plan",
				Prompt:            "Write a plan",
				Mode:              schema.ModeInspect,
				Outputs:           []string{"plan.md"},
				Gate:              schema.PhaseGateConditional,
				GateCommand:       "test -s '{{artifact_path:plan.md}}'",
				GateFailureAction: schema.GateFailureEscalate,
			},
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
		},
	}

	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission: m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Evaluator: schema.EvaluatorConfig{
				Enabled:    true,
				Provider:   schema.ProviderCodex,
				Model:      "gpt-5.4",
				GateTriage: schema.EvaluatorToggle{Enabled: true},
			},
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "gate",
				Questions:  []string{},
				Warnings:   []string{},
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunCommand: func(context.Context, string, string) (string, int, error) {
			return "", 1, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted || missionRun.Phases[1].Status != schema.PhaseStatusPending {
		t.Fatalf("missionRun.Phases = %+v", missionRun.Phases)
	}
}

func TestExecuteMissionIgnoresFlakyConditionalGateFailure(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Conditional ignore",
		Phases: []schema.Phase{{
			Name:        "plan",
			Prompt:      "Write a plan",
			Mode:        schema.ModeInspect,
			Outputs:     []string{"plan.md"},
			Gate:        schema.PhaseGateConditional,
			GateCommand: "test -s '{{artifact_path:plan.md}}'",
		}},
	}

	var decisions []schema.SupervisoryDecision
	var triageInput evaluator.GateTriageInput
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission: m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Evaluator: schema.EvaluatorConfig{
				Enabled:    true,
				Provider:   schema.ProviderCodex,
				Model:      "gpt-5.4",
				GateTriage: schema.EvaluatorToggle{Enabled: true},
			},
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:              "run_" + input.PhaseName,
				WorkspaceID:        ws.WorkspaceID,
				WorkspaceRoot:      ws.WorkspaceRoot,
				InvocationCWD:      ws.InvocationCWD,
				Provider:           schema.ProviderCodex,
				ProviderSessionID:  "session-conditional-ignore",
				Mode:               schema.ModeInspect,
				RuleSet:            "base",
				RuntimeState:       schema.RuntimeQueued,
				TaskState:          schema.TaskInProgress,
				AutoContinue:       true,
				AutoContinueLimit:  2,
				TokenUsageReliable: true,
				CreatedAt:          "2026-03-21T00:00:00Z",
				UpdatedAt:          "2026-03-21T00:00:00Z",
				PromptHash:         "hash",
				MissionRunID:       input.MissionRunID,
				PhaseIndex:         input.PhaseIndex,
				PhaseName:          input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunCommand: func(context.Context, string, string) (string, int, error) {
			return "flaky infra failure", 1, nil
		},
		NewGateTriageEvaluator: func(schema.Config) (gateTriageAssessor, error) {
			return fakePhaseGateTriageAssessor{
				gateFn: func(_ context.Context, input evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
					triageInput = input
					return &evaluator.GateTriageCallResult{
						Triage: &evaluator.GateTriageResult{
							Gates: []evaluator.GateTriageAssessment{{
								Name:              "plan",
								FailureType:       "flaky",
								Diagnosis:         "Transient shell failure",
								RecommendedAction: schema.GateFailureIgnore,
								Confidence:        0.93,
							}},
						},
						Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
					}, nil
				},
			}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return mission.AppendDecision(store.PathsForRun(&schema.RunRecord{
				WorkspaceID: workspace.WorkspaceID,
				RunID:       d.RunID,
			}).DecisionsJSONL, d)
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if triageInput.GateContext != "conditional" || triageInput.PhaseName != "plan" || triageInput.PhaseIndex != 0 {
		t.Fatalf("triageInput = %+v", triageInput)
	}
	if len(triageInput.Gates) != 1 || triageInput.Gates[0].Output != "flaky infra failure" {
		t.Fatalf("triageInput.Gates = %+v", triageInput.Gates)
	}
	if len(decisions) < 2 || decisions[0].Type != "conditional_gate_triage" || decisions[1].Type != "conditional_gate_routing" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteMissionRetriesFixableConditionalGateFailure(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Conditional retry",
		Phases: []schema.Phase{{
			Name:        "plan",
			Prompt:      "Write a plan",
			Mode:        schema.ModeInspect,
			Outputs:     []string{"plan.md"},
			Gate:        schema.PhaseGateConditional,
			GateCommand: "test -s '{{artifact_path:plan.md}}'",
		}},
	}

	runCommands := 0
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission: m,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			ContextMode:     "full",
			Evaluator: schema.EvaluatorConfig{
				Enabled:    true,
				Provider:   schema.ProviderCodex,
				Model:      "gpt-5.4",
				GateTriage: schema.EvaluatorToggle{Enabled: true},
			},
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "codex-default"},
			},
		},
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:              "run_" + input.PhaseName,
				WorkspaceID:        ws.WorkspaceID,
				WorkspaceRoot:      ws.WorkspaceRoot,
				InvocationCWD:      ws.InvocationCWD,
				Provider:           schema.ProviderCodex,
				ProviderSessionID:  "session-conditional-retry",
				Mode:               schema.ModeInspect,
				RuleSet:            "base",
				RuntimeState:       schema.RuntimeQueued,
				TaskState:          schema.TaskInProgress,
				AutoContinue:       true,
				AutoContinueLimit:  3,
				TokenUsageReliable: true,
				CreatedAt:          "2026-03-21T00:00:00Z",
				UpdatedAt:          "2026-03-21T00:00:00Z",
				PromptHash:         "hash",
				MissionRunID:       input.MissionRunID,
				PhaseIndex:         input.PhaseIndex,
				PhaseName:          input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, _ string) (*schema.RunRecord, []string, error) {
			next := &schema.RunRecord{
				RunID:               target.RunID + "_retry",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            target.Provider,
				ProviderSessionID:   target.ProviderSessionID,
				Mode:                target.Mode,
				RuleSet:             target.RuleSet,
				Model:               target.Model,
				AutoContinue:        target.AutoContinue,
				AutoContinueLimit:   target.AutoContinueLimit,
				AutoContinueAttempt: target.AutoContinueAttempt + 1,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           "2026-03-21T00:02:00Z",
				UpdatedAt:           "2026-03-21T00:02:00Z",
				PromptHash:          "hash_retry",
				ContinueOfRunID:     target.RunID,
				MissionRunID:        target.MissionRunID,
				PhaseIndex:          target.PhaseIndex,
				PhaseName:           target.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), next); err != nil {
				t.Fatalf("UpsertRun(retry): %v", err)
			}
			return next, nil, nil
		},
		RunCommand: func(context.Context, string, string) (string, int, error) {
			runCommands++
			if runCommands == 1 {
				return "fixable gate failure", 1, nil
			}
			return "", 0, nil
		},
		NewGateTriageEvaluator: func(schema.Config) (gateTriageAssessor, error) {
			return fakePhaseGateTriageAssessor{
				gateFn: func(_ context.Context, input evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
					return &evaluator.GateTriageCallResult{
						Triage: &evaluator.GateTriageResult{
							Gates: []evaluator.GateTriageAssessment{{
								Name:              input.Gates[0].Name,
								FailureType:       "fixable",
								Diagnosis:         "A bounded repair should fix this gate",
								RecommendedAction: schema.GateFailureRetry,
								RetryHint:         "repair the generated plan output and rerun the gate",
								Confidence:        0.92,
							}},
						},
						Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
					}, nil
				},
			}, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if runCommands != 2 {
		t.Fatalf("runCommands = %d, want 2", runCommands)
	}
	if missionRun.Phases[0].RunID == "run_plan" {
		t.Fatalf("phase run id = %q, want retried run", missionRun.Phases[0].RunID)
	}
}

func TestExecuteMissionPhaseReviewAdvancesHighConfidencePhase(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "quality gate",
		Phases: []schema.Phase{{
			Name:    "plan",
			Prompt:  "Write a plan",
			Mode:    schema.ModeInspect,
			Outputs: []string{"plan.md"},
			Gate:    schema.PhaseGateQualityGate,
		}},
	}

	var decisions []schema.SupervisoryDecision
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:             "run_" + input.PhaseName,
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: "session-ai-review",
				Mode:              schema.ModeInspect,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:00:00Z",
				UpdatedAt:         "2026-03-21T00:00:00Z",
				PromptHash:        "hash",
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:        true,
						Recommendation: "phase output is sufficient",
						Quality:        evaluator.QualityAssessment{Rating: "sufficient"},
						Confidence:     0.94,
					},
					Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
				}, nil
			}), nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if len(decisions) == 0 || decisions[0].Type != "phase_quality_gate" || decisions[0].Response != "auto_approve" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteMissionPhaseReviewPausesLowConfidencePhase(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "quality gate pause",
		Phases: []schema.Phase{{
			Name:    "plan",
			Prompt:  "Write a plan",
			Mode:    schema.ModeInspect,
			Outputs: []string{"plan.md"},
			Gate:    schema.PhaseGateQualityGate,
		}},
	}

	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:             "run_" + input.PhaseName,
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: "session-ai-review-pause",
				Mode:              schema.ModeInspect,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:00:00Z",
				UpdatedAt:         "2026-03-21T00:00:00Z",
				PromptHash:        "hash",
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:        true,
						Recommendation: "looks okay but confidence is low",
						Quality:        evaluator.QualityAssessment{Rating: "sufficient"},
						Confidence:     0.2,
					},
					Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
				}, nil
			}), nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedApproval {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
}

func TestExecuteMissionPhaseReviewAutoRecoversIntoFixPhase(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "quality gate auto recover",
		Phases: []schema.Phase{
			{
				Name:    "implement",
				Prompt:  "Implement the change",
				Mode:    schema.ModeMutate,
				Outputs: []string{"implementation.md"},
				Gate:    schema.PhaseGateQualityGate,
			},
			{
				Name:    "fix",
				Prompt:  "Apply the required fixes",
				Mode:    schema.ModeMutate,
				Outputs: []string{"final.md"},
			},
		},
	}

	prompts := map[string]string{}
	var decisions []schema.SupervisoryDecision
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prompts[input.PhaseName] = input.Prompt
			run := &schema.RunRecord{
				RunID:             "run_" + input.PhaseName,
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: "session-" + input.PhaseName,
				Mode:              input.Mode,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-27T00:00:00Z",
				UpdatedAt:         "2026-03-27T00:00:00Z",
				PromptHash:        "hash-" + input.PhaseName,
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			switch run.PhaseName {
			case "implement":
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "implementation finished",
					NextAction: "none",
					Artifacts:  map[string]string{"implementation.md": "implemented but one edge case is still broken"},
				}
			case "fix":
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "fix completed",
					NextAction: "none",
					Artifacts:  map[string]string{"final.md": "fixed the remaining edge case"},
				}
			default:
				t.Fatalf("unexpected phase %q", run.PhaseName)
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(_ context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				switch input.PhaseName {
				case "implement":
					return &evaluator.PhaseCompletionCallResult{
						Assessment: &evaluator.PhaseCompletionResult{
							Proceed:        false,
							Recommendation: "Fix the broken edge case before considering the implementation complete.",
							CriteriaAssessment: []evaluator.CriterionResult{{
								Criterion: "edge-case behavior is covered",
								Met:       false,
								Evidence:  "the implementation summary does not describe the failing edge case as fixed",
							}},
							Quality: evaluator.QualityAssessment{
								Rating:   "needs_revision",
								Concerns: []string{"edge-case handling is incomplete"},
							},
							ForbiddenCheck: evaluator.ForbiddenCheck{
								Violations: []evaluator.ConstraintViolation{{
									Constraint: "Implementation must not be considered complete while the edge case is still broken.",
									Evidence:   "the implementation summary does not describe the failing edge case as fixed",
									Severity:   evaluator.ViolationSeverityDefinite,
								}},
							},
							Confidence: 0.91,
						},
						Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
					}, nil
				case "fix":
					return &evaluator.PhaseCompletionCallResult{
						Assessment: &evaluator.PhaseCompletionResult{
							Proceed:        true,
							Recommendation: "The fix phase resolved the remaining issue.",
							Quality:        evaluator.QualityAssessment{Rating: "sufficient"},
							Confidence:     0.93,
						},
						Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
					}, nil
				default:
					t.Fatalf("unexpected evaluator phase %q", input.PhaseName)
					return nil, nil
				}
			}), nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 27, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	foundAutoRecover := false
	for _, decision := range decisions {
		if decision.Type == "phase_quality_gate" && decision.Response == "auto_recover" {
			foundAutoRecover = true
			if !strings.Contains(decision.Detail, `phase "fix"`) {
				t.Fatalf("auto_recover detail = %q", decision.Detail)
			}
		}
	}
	if !foundAutoRecover {
		t.Fatalf("decisions = %+v", decisions)
	}
	if missionRun.AutoIteration == nil || missionRun.AutoIteration.EventCount != 1 {
		t.Fatalf("missionRun.AutoIteration = %+v", missionRun.AutoIteration)
	}
	if len(missionRun.AutoIteration.Breakdown) != 1 {
		t.Fatalf("missionRun.AutoIteration.Breakdown = %+v", missionRun.AutoIteration.Breakdown)
	}
	if breakdown := missionRun.AutoIteration.Breakdown[0]; breakdown.Mechanism != schema.AutoIterationMechanismGateRetry || breakdown.SourcePhase != "implement" || breakdown.TargetPhase != "fix" {
		t.Fatalf("auto-iteration breakdown = %+v", breakdown)
	}
	if !strings.Contains(prompts["fix"], "## Resume Guidance") || !strings.Contains(prompts["fix"], "Fix the broken edge case before considering the implementation complete.") {
		t.Fatalf("fix prompt missing recovery guidance:\n%s", prompts["fix"])
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("savepoints = %+v, want none for auto-recovering quality gate", records)
	}
}

func TestShouldCreateAcceptedBoundarySavepointSkipsAIAutoRecover(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_ai_auto_recover",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_ai_auto_recover",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Status:        schema.MissionRunRunning,
		CurrentPhase:  0,
		CreatedAt:     "2026-03-27T00:00:00Z",
		UpdatedAt:     "2026-03-27T00:00:00Z",
		Phases:        []schema.PhaseStatus{{Name: "implement", Status: schema.PhaseStatusCompleted, RunID: "run_ai_auto_recover"}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_ai_auto_recover",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		MissionRunID:  "mr_ai_auto_recover",
		PhaseIndex:    0,
		PhaseName:     "implement",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-27T00:00:00Z",
		UpdatedAt:     "2026-03-27T00:00:00Z",
		PromptHash:    "hash",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, schema.SupervisoryDecision{
		RunID:          run.RunID,
		Type:           "phase_quality_gate",
		Response:       "auto_recover",
		PolicyRef:      "evaluator.phase_completion",
		EvaluatorModel: "gpt-5.4",
		Assessment:     json.RawMessage(`{"recovery_prompt":"fix it"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}
	if shouldCreateAcceptedBoundarySavepoint(ctx, store, run, schema.Phase{Savepoint: true}, schema.PhaseGateQualityGate) {
		t.Fatal("shouldCreateAcceptedBoundarySavepoint() = true, want false for auto_recover")
	}
}

func TestMaybeAutoReworkCompletedPhaseRerunsTargetPhase(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "check auto rework",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the plan", Mode: schema.ModeMutate, Outputs: []string{"impl.md"}},
			{Name: "check", Prompt: "Confirm the plan is fully implemented", Mode: schema.ModeInspect, Outputs: []string{"check.md"}, OnInsufficient: schema.PhaseOnInsufficientRework, ReworkTarget: "implement"},
			{Name: "review", Prompt: "Review for regressions", Mode: schema.ModeInspect, Outputs: []string{"review.md"}},
		},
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
			{Name: "implement", Status: schema.PhaseStatusCompleted, RunID: "run_impl_done"},
			{Name: "check", Status: schema.PhaseStatusCompleted, RunID: "run_check_seed"},
			{Name: "review", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if _, err := mission.EnsureMissionRuntimeDir(workspace.WorkspaceRoot, missionRun.MissionRunID, artifactDeps(ExecutorDeps{})); err != nil {
		t.Fatalf("EnsureMissionRuntimeDir(): %v", err)
	}
	if err := mission.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), mission.NewArtifactManifest(missionRun.MissionRunID)); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}

	checkRun := &schema.RunRecord{
		RunID:         "run_check_seed",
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
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    1,
		PhaseName:     "check",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "check found a gap",
			NextAction: "none",
			Artifacts:  map[string]string{"check.md": "Missing resumed checkpoint regression coverage."},
		},
	}
	if err := store.UpsertRun(ctx, checkRun); err != nil {
		t.Fatalf("UpsertRun(check): %v", err)
	}
	if err := os.MkdirAll(store.PathsForRun(checkRun).RunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(check run dir): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(checkRun).DecisionsJSONL, schema.SupervisoryDecision{
		TS:            "2026-03-28T00:00:00Z",
		RunID:         checkRun.RunID,
		Type:          "phase_completion_routing",
		Response:      "auto_rework",
		Justification: "Add the resumed checkpoint regression before review.",
		PolicyRef:     "phase.on_insufficient",
		Detail:        `auto-routed phase "check" back to phase "implement"`,
		Assessment:    json.RawMessage(`{"target_phase":"implement","target_phase_index":0,"rework_prompt":"## Check Rework Guidance\n\nAdd the resumed checkpoint regression before review.\n"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	phasePrepareCount := map[string]int{}
	phaseEvalCount := map[string]int{}
	var prepareOrder []string
	var implementPrompts []string
	deps := ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			phasePrepareCount[input.PhaseName]++
			ordinal := phasePrepareCount[input.PhaseName]
			prepareOrder = append(prepareOrder, fmt.Sprintf("%s#%d", input.PhaseName, ordinal))
			if input.PhaseName == "implement" {
				implementPrompts = append(implementPrompts, input.Prompt)
			}
			run := &schema.RunRecord{
				RunID:             fmt.Sprintf("run_%s_%d", input.PhaseName, ordinal),
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: fmt.Sprintf("session-%s-%d", input.PhaseName, ordinal),
				Mode:              input.Mode,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-28T00:00:00Z",
				UpdatedAt:         "2026-03-28T00:00:00Z",
				PromptHash:        fmt.Sprintf("hash-%s-%d", input.PhaseName, ordinal),
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			switch run.PhaseName {
			case "implement":
				final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "reworked implementation", NextAction: "none", Artifacts: map[string]string{"impl.md": "implemented the missing regression coverage"}}
			case "check":
				final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "check passed", NextAction: "none", Artifacts: map[string]string{"check.md": "All planned work is present."}}
			case "review":
				final.Result = &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "review passed", NextAction: "none", Artifacts: map[string]string{"review.md": "No further findings."}}
			default:
				t.Fatalf("unexpected phase %q", run.PhaseName)
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(_ context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				phaseEvalCount[input.PhaseName]++
				switch input.PhaseName {
				case "implement":
					return &evaluator.PhaseCompletionCallResult{Assessment: &evaluator.PhaseCompletionResult{Proceed: true, Recommendation: "implementation is ready for check", Quality: evaluator.QualityAssessment{Rating: "sufficient"}, Confidence: 0.95}, Meta: evaluator.EvalMeta{Model: "gpt-5.4"}}, nil
				case "check":
					return &evaluator.PhaseCompletionCallResult{Assessment: &evaluator.PhaseCompletionResult{Proceed: true, Recommendation: "check confirms the planned work is complete", Quality: evaluator.QualityAssessment{Rating: "sufficient"}, Confidence: 0.94}, Meta: evaluator.EvalMeta{Model: "gpt-5.4"}}, nil
				case "review":
					return &evaluator.PhaseCompletionCallResult{Assessment: &evaluator.PhaseCompletionResult{Proceed: true, Recommendation: "review found no additional issues", Quality: evaluator.QualityAssessment{Rating: "sufficient"}, Confidence: 0.93}, Meta: evaluator.EvalMeta{Model: "gpt-5.4"}}, nil
				default:
					t.Fatalf("unexpected evaluator phase %q", input.PhaseName)
					return nil, nil
				}
			}), nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC) },
	}

	advance, handled, err := planAutoReworkCompletedPhase(ctx, store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{}, missionRun, checkRun, 1, func() time.Time { return time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("planAutoReworkCompletedPhase(): %v", err)
	}
	if !handled || advance == nil || advance.Stop {
		t.Fatalf("advance = %#v, handled=%v", advance, handled)
	}
	resumed, err := executeMissionPhases(ctx, store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, deps, missionRun, advance.NextPhaseIndex, advance.ArtifactSources, advance.PhaseFeedback, advance.PendingAutoIteration)
	if err != nil {
		t.Fatalf("executeMissionPhases(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", resumed.Status)
	}
	wantOrder := []string{"implement#1", "check#1", "review#1"}
	if !reflect.DeepEqual(prepareOrder, wantOrder) {
		t.Fatalf("prepareOrder = %#v, want %#v", prepareOrder, wantOrder)
	}
	if len(implementPrompts) != 1 {
		t.Fatalf("implementPrompts = %#v, want 1 prompt", implementPrompts)
	}
	if !strings.Contains(implementPrompts[0], "## Check Rework Guidance") || !strings.Contains(implementPrompts[0], "Add the resumed checkpoint regression before review.") {
		t.Fatalf("implement prompt missing rework guidance:\n%s", implementPrompts[0])
	}
}

func TestExecuteMissionRunsBuiltInIntegratePhaseAndReworksToFix(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "gpt-5.4-mini"},
		},
	}
	m := &schema.Mission{
		Goal: "Integrate candidate automatically",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the change", Mode: schema.ModeMutate, Outputs: []string{"implementation.md"}},
			{Name: "fix", Prompt: "Address the findings", Mode: schema.ModeMutate, Inputs: []string{"implementation.md"}, Outputs: []string{"final.md"}},
			{Name: schema.PhaseBuiltinIntegrate, Prompt: "Finalize integration", Mode: schema.ModeMutate, Inputs: []string{"final.md"}, Outputs: []string{"integrate.md"}, OnInsufficient: schema.PhaseOnInsufficientRework, ReworkTarget: "fix"},
		},
	}

	var fixPrompts []string
	var integrateCalls int
	phasePrepareCount := map[string]int{}
	deps := ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			phasePrepareCount[input.PhaseName]++
			if input.PhaseName == "fix" {
				fixPrompts = append(fixPrompts, input.Prompt)
			}
			run := &schema.RunRecord{
				RunID:         fmt.Sprintf("run_%s_%d", input.PhaseName, phasePrepareCount[input.PhaseName]),
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				Model:         input.Model,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-28T00:00:00Z",
				UpdatedAt:     "2026-03-28T00:00:00Z",
				PromptHash:    fmt.Sprintf("hash_%s_%d", input.PhaseName, phasePrepareCount[input.PhaseName]),
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			if err := os.MkdirAll(s.PathsForRun(run).RunDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(run dir): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			switch run.PhaseName {
			case "implement":
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "implemented",
					NextAction: "none",
					Artifacts:  map[string]string{"implementation.md": "implementation v1"},
				}
			case "fix":
				content := "fix applied"
				if phasePrepareCount["fix"] > 1 {
					content = "fix applied after integrate feedback"
				}
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  content,
					NextAction: "none",
					Artifacts:  map[string]string{"final.md": content},
				}
			default:
				t.Fatalf("unexpected provider phase %q", run.PhaseName)
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		ExecuteIntegratePhase: func(_ context.Context, _ *storepkg.Store, _ ExecuteInput, _ *schema.MissionRun, phaseDef schema.Phase, _ int, _ *schema.RunRecord) (*IntegratePhaseResult, error) {
			integrateCalls++
			if integrateCalls == 1 {
				return &IntegratePhaseResult{
					Result: &schema.ProviderResult{
						TaskState:  schema.TaskDone,
						SummaryMD:  "# Integrate Result\n\nOverall verdict: insufficient\n\nConflict remains.\n",
						NextAction: "none",
						Artifacts:  map[string]string{"integrate.md": "# Integrate Result\n\nOverall verdict: insufficient\n\nConflict remains.\n"},
					},
					Decision: &schema.SupervisoryDecision{
						Type:          "phase_completion_routing",
						Response:      "auto_rework",
						Justification: "Return to fix and resolve the integrate blocker.",
						PolicyRef:     "phase.on_insufficient",
						Detail:        `auto-routed phase "integrate" back to phase "fix"`,
						Assessment:    json.RawMessage(`{"target_phase":"fix","target_phase_index":1,"rework_prompt":"## Integrate Rework Guidance\n\nResolve the integrate blocker before retrying.\n"}`),
					},
				}, nil
			}
			return &IntegratePhaseResult{
				Result: &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "# Integrate Result\n\nOverall verdict: sufficient\n\nIntegrated successfully.\n",
					NextAction: "none",
					Artifacts:  map[string]string{"integrate.md": "# Integrate Result\n\nOverall verdict: sufficient\n\nIntegrated successfully.\n"},
				},
			}, nil
		},
		AppendDecision: func(s *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			return mission.AppendDecision(s.PathsForRun(run).DecisionsJSONL, d)
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC) },
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4-mini" },
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, deps)
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunCompleted)
	}
	if integrateCalls != 2 {
		t.Fatalf("integrateCalls = %d, want 2", integrateCalls)
	}
	if phasePrepareCount["fix"] != 2 {
		t.Fatalf("fix prepare count = %d, want 2", phasePrepareCount["fix"])
	}
	if len(fixPrompts) < 2 || !strings.Contains(fixPrompts[1], "Integrate Rework Guidance") {
		t.Fatalf("fix prompts = %#v", fixPrompts)
	}
	if got := missionRun.Phases[2].Artifacts; len(got) != 1 || got[0] != "integrate.md" {
		t.Fatalf("integrate artifacts = %#v", got)
	}
}

func TestExecuteMissionBuiltInIntegratePauseResumesByRerunningPhase(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "gpt-5.4-mini"},
		},
	}
	m := &schema.Mission{
		Goal: "Retry integrate after operator action",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the change", Mode: schema.ModeMutate, Outputs: []string{"implementation.md"}},
			{Name: schema.PhaseBuiltinIntegrate, Prompt: "Finalize integration", Mode: schema.ModeMutate, Inputs: []string{"implementation.md"}, Outputs: []string{"integrate.md"}},
		},
	}

	phasePrepareCount := map[string]int{}
	integrateCalls := 0
	deps := ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			phasePrepareCount[input.PhaseName]++
			run := &schema.RunRecord{
				RunID:         fmt.Sprintf("run_%s_%d", input.PhaseName, phasePrepareCount[input.PhaseName]),
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				Model:         input.Model,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-29T00:00:00Z",
				UpdatedAt:     "2026-03-29T00:00:00Z",
				PromptHash:    fmt.Sprintf("hash_%s_%d", input.PhaseName, phasePrepareCount[input.PhaseName]),
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			if err := os.MkdirAll(s.PathsForRun(run).RunDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(run dir): %v", err)
			}
			return run, nil, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun() should not be used for built-in integrate resume")
			return nil, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			switch run.PhaseName {
			case "implement":
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "implemented",
					NextAction: "none",
					Artifacts:  map[string]string{"implementation.md": "implementation v1"},
				}
			default:
				t.Fatalf("unexpected provider phase %q", run.PhaseName)
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		ExecuteIntegratePhase: func(_ context.Context, _ *storepkg.Store, _ ExecuteInput, missionRun *schema.MissionRun, phaseDef schema.Phase, _ int, _ *schema.RunRecord) (*IntegratePhaseResult, error) {
			integrateCalls++
			if integrateCalls == 1 {
				missionRun.PromotionBlockedCode = schema.PromotionBlockedCodeSourceWorkspaceDirty
				missionRun.PromotionBlockedReason = "source workspace must be clean before promotion finalization"
				return &IntegratePhaseResult{
					Result: &schema.ProviderResult{
						TaskState:  schema.TaskDone,
						SummaryMD:  "integration blocked",
						NextAction: "none",
						Artifacts:  map[string]string{"integrate.md": "integration blocked"},
					},
					Decision: &schema.SupervisoryDecision{
						Type:          "phase_completion_routing",
						Response:      schema.PhaseRoutingActionPause,
						Justification: "source workspace must be cleaned before retrying integration",
						PolicyRef:     "phase.on_insufficient",
						Detail:        "paused integrate because source workspace is dirty",
						Assessment:    json.RawMessage(`{"action":"pause","source":"provider_verdict","blocked_code":"source_workspace_dirty","blocked_reason":"source workspace must be clean before promotion finalization","resume_guidance":"clean the source workspace before retrying integration","provider_verdict_artifact":"integrate.md","provider_verdict_status":"blocked"}`),
					},
				}, nil
			}
			missionRun.PromotionBlockedCode = ""
			missionRun.PromotionBlockedReason = ""
			return &IntegratePhaseResult{
				Result: &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "integrated successfully",
					NextAction: "none",
					Artifacts:  map[string]string{"integrate.md": "integrated successfully"},
				},
			}, nil
		},
		AppendDecision: func(s *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			return mission.AppendDecision(s.PathsForRun(run).DecisionsJSONL, d)
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC) },
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4-mini" },
	}

	started, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, deps)
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if started.Status != schema.MissionRunPausedFailure {
		t.Fatalf("started.Status = %q, want %q", started.Status, schema.MissionRunPausedFailure)
	}
	if phasePrepareCount[schema.PhaseBuiltinIntegrate] != 1 {
		t.Fatalf("integrate prepare count = %d, want 1", phasePrepareCount[schema.PhaseBuiltinIntegrate])
	}

	resumed, err := ResumeMission(ctx, store, ResumeInput{
		Mission:           m,
		MissionRun:        started,
		Config:            cfg,
		Workspace:         workspace,
		RetryCurrentPhase: true,
	}, deps)
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q, want %q", resumed.Status, schema.MissionRunCompleted)
	}
	if integrateCalls != 2 {
		t.Fatalf("integrateCalls = %d, want 2", integrateCalls)
	}
	if phasePrepareCount[schema.PhaseBuiltinIntegrate] != 2 {
		t.Fatalf("integrate prepare count = %d, want 2", phasePrepareCount[schema.PhaseBuiltinIntegrate])
	}
	integrateRunID := resumed.Phases[len(resumed.Phases)-1].RunID
	integrateRun, err := store.GetRun(ctx, integrateRunID)
	if err != nil {
		t.Fatalf("GetRun(integrate): %v", err)
	}
	data, err := os.ReadFile(filepath.Join(store.PathsForRun(integrateRun).ArtifactsDir, "integrate.md"))
	if err != nil {
		t.Fatalf("ReadFile(integrate artifact): %v", err)
	}
	if string(data) != "integrated successfully" {
		t.Fatalf("integrate artifact = %q, want %q", string(data), "integrated successfully")
	}
}

func TestMaybeAutoReworkCompletedPhasePausesWhenAutoRerouteLimitReached(t *testing.T) {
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

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_integrate_reroute_cap",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  2,
		Status:        schema.MissionRunRunning,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusCompleted},
			{Name: "fix", RunID: "run_fix_latest", Status: schema.PhaseStatusCompleted},
			{
				Name:   schema.PhaseBuiltinIntegrate,
				RunID:  "run_integrate_cap",
				Status: schema.PhaseStatusCompleted,
			},
		},
		AutoRerouteCounters: []schema.AutoRerouteCounter{{
			SourcePhase:      schema.PhaseBuiltinIntegrate,
			SourcePhaseIndex: 2,
			TargetPhase:      "fix",
			TargetPhaseIndex: 1,
			BlockedCode:      schema.PromotionBlockedCodeVerificationFailure,
			Count:            2,
			LastTriggeredAt:  "2026-03-29T00:00:00Z",
		}},
		CreatedAt: "2026-03-29T00:00:00Z",
		UpdatedAt: "2026-03-29T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_integrate_cap",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    2,
		PhaseName:     schema.PhaseBuiltinIntegrate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:00Z",
		EndedAt:       "2026-03-29T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := os.MkdirAll(store.PathsForRun(run).RunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run dir): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, schema.SupervisoryDecision{
		TS:            "2026-03-29T00:00:00Z",
		RunID:         run.RunID,
		Type:          "phase_completion_routing",
		Response:      "auto_rework",
		Justification: "return to fix",
		PolicyRef:     "phase.on_insufficient",
		Detail:        `auto-routed phase "integrate" back to phase "fix"`,
		Assessment:    json.RawMessage(`{"action":"rework","source":"provider_verdict","target_phase":"fix","target_phase_index":1,"blocked_code":"verification_failure","blocked_reason":"integrated verification failed","resume_guidance":"fix the integrated verification failure before retrying integration","auto_reroute_limit":2,"provider_verdict_artifact":"integrate.md","provider_verdict_status":"blocked"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	rerouted, err := maybeAutoReworkCompletedPhase(ctx, store, ExecuteInput{
		Mission: &schema.Mission{Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
			{Name: "fix", Prompt: "Fix", Mode: schema.ModeMutate},
			{Name: schema.PhaseBuiltinIntegrate, Prompt: "Integrate", Mode: schema.ModeMutate},
		}},
		Workspace: workspace,
	}, ExecutorDeps{}, missionRun, run, 2, func() time.Time { return time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeAutoReworkCompletedPhase(): %v", err)
	}
	if !rerouted {
		t.Fatal("rerouted = false, want true")
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if missionRun.Phases[2].RoutingOutcome == nil {
		t.Fatal("RoutingOutcome = nil")
	}
	if missionRun.Phases[2].RoutingOutcome.AutoRerouteCount != 3 || missionRun.Phases[2].RoutingOutcome.AutoRerouteLimit != 2 {
		t.Fatalf("RoutingOutcome reroute state = %#v", missionRun.Phases[2].RoutingOutcome)
	}
	if missionRun.Phases[2].RoutingOutcome.AutomationBlockedReason == "" {
		t.Fatalf("RoutingOutcome.AutomationBlockedReason = %#v", missionRun.Phases[2].RoutingOutcome)
	}
	if missionRun.Phases[1].Status != schema.PhaseStatusCompleted {
		t.Fatalf("fix phase status = %q, want preserved completed", missionRun.Phases[1].Status)
	}
}

func TestMaybeAutoReworkCompletedPhaseClearsCountersWhenBlockedCodeChanges(t *testing.T) {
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

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_integrate_blocker_change",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  2,
		Status:        schema.MissionRunRunning,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusCompleted},
			{Name: "fix", Status: schema.PhaseStatusCompleted},
			{
				Name:   schema.PhaseBuiltinIntegrate,
				RunID:  "run_integrate_blocker_change",
				Status: schema.PhaseStatusCompleted,
			},
		},
		AutoRerouteCounters: []schema.AutoRerouteCounter{{
			SourcePhase:      schema.PhaseBuiltinIntegrate,
			SourcePhaseIndex: 2,
			TargetPhase:      "fix",
			TargetPhaseIndex: 1,
			BlockedCode:      schema.PromotionBlockedCodeVerificationFailure,
			Count:            2,
			LastTriggeredAt:  "2026-03-29T00:00:00Z",
		}},
		CreatedAt: "2026-03-29T00:00:00Z",
		UpdatedAt: "2026-03-29T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_integrate_blocker_change",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    2,
		PhaseName:     schema.PhaseBuiltinIntegrate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:00Z",
		EndedAt:       "2026-03-29T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := os.MkdirAll(store.PathsForRun(run).RunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run dir): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, schema.SupervisoryDecision{
		TS:            "2026-03-29T00:00:00Z",
		RunID:         run.RunID,
		Type:          "phase_completion_routing",
		Response:      schema.PhaseRoutingActionPause,
		Justification: "source workspace must be cleaned before retrying integration",
		PolicyRef:     "phase.on_insufficient",
		Detail:        `paused phase "integrate" because blocked promotion code "source_workspace_dirty" requires operator recovery`,
		Assessment:    json.RawMessage(`{"action":"pause","source":"provider_verdict","blocked_code":"source_workspace_dirty","blocked_reason":"source workspace must be clean before promotion finalization","resume_guidance":"clean the source workspace before retrying integration","provider_verdict_artifact":"integrate.md","provider_verdict_status":"blocked"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	rerouted, err := maybeAutoReworkCompletedPhase(ctx, store, ExecuteInput{
		Mission: &schema.Mission{Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
			{Name: "fix", Prompt: "Fix", Mode: schema.ModeMutate},
			{Name: schema.PhaseBuiltinIntegrate, Prompt: "Integrate", Mode: schema.ModeMutate},
		}},
		Workspace: workspace,
	}, ExecutorDeps{}, missionRun, run, 2, func() time.Time { return time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeAutoReworkCompletedPhase(): %v", err)
	}
	if !rerouted {
		t.Fatal("rerouted = false, want true")
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if len(missionRun.AutoRerouteCounters) != 0 {
		t.Fatalf("AutoRerouteCounters = %#v, want cleared after blocker change", missionRun.AutoRerouteCounters)
	}
}

func TestMaybeAutoReworkCompletedPhasePausesWhenAutoIterationBudgetIsExhausted(t *testing.T) {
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

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_integrate_auto_iteration_budget",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  2,
		Status:        schema.MissionRunRunning,
		AutoIteration: &schema.AutoIterationState{
			EventCount: 1,
			EventLimit: 1,
		},
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusCompleted},
			{Name: "fix", Status: schema.PhaseStatusCompleted},
			{Name: schema.PhaseBuiltinIntegrate, Status: schema.PhaseStatusCompleted},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_integrate_auto_iteration_budget",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    2,
		PhaseName:     schema.PhaseBuiltinIntegrate,
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, schema.SupervisoryDecision{
		TS:            schema.NowRFC3339(time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)),
		RunID:         run.RunID,
		Type:          "phase_completion_routing",
		Response:      "auto_rework",
		Justification: "return to fix",
		PolicyRef:     "phase.on_insufficient",
		Detail:        `auto-routed phase "integrate" back to phase "fix"`,
		Assessment:    json.RawMessage(`{"action":"rework","source":"provider_verdict","target_phase":"fix","target_phase_index":1,"blocked_code":"verification_failure","blocked_reason":"integrated verification failed","resume_guidance":"fix the integrated verification failure before retrying integration","auto_reroute_limit":2,"provider_verdict_artifact":"integrate.md","provider_verdict_status":"blocked"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	rerouted, err := maybeAutoReworkCompletedPhase(ctx, store, ExecuteInput{
		Mission: &schema.Mission{Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
			{Name: "fix", Prompt: "Fix", Mode: schema.ModeMutate},
			{Name: schema.PhaseBuiltinIntegrate, Prompt: "Integrate", Mode: schema.ModeMutate},
		}},
		Workspace: workspace,
	}, ExecutorDeps{}, missionRun, run, 2, func() time.Time { return time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeAutoReworkCompletedPhase(): %v", err)
	}
	if !rerouted {
		t.Fatal("rerouted = false, want true")
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if missionRun.AutoIteration == nil || missionRun.AutoIteration.LastStopReason != schema.AutoIterationStopReasonIterationBudgetExhausted {
		t.Fatalf("AutoIteration = %#v", missionRun.AutoIteration)
	}
}

func TestExecuteMissionBuiltInIntegrateReworkCapPersistsAcrossBlockedRuns(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "gpt-5.4-mini"},
		},
	}
	m := &schema.Mission{
		Goal: "Stop repeated integrate reroutes after the cap",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the change", Mode: schema.ModeMutate, Outputs: []string{"implementation.md"}},
			{Name: "fix", Prompt: "Fix the verification failure", Mode: schema.ModeMutate, Outputs: []string{"final.md"}},
			{Name: schema.PhaseBuiltinIntegrate, Prompt: "Finalize integration", Mode: schema.ModeMutate, Inputs: []string{"final.md"}, Outputs: []string{"integrate.md"}},
		},
	}

	phasePrepareCount := map[string]int{}
	integrateCalls := 0
	deps := ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			phasePrepareCount[input.PhaseName]++
			run := &schema.RunRecord{
				RunID:         fmt.Sprintf("run_%s_%d", input.PhaseName, phasePrepareCount[input.PhaseName]),
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				Model:         input.Model,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-29T00:00:00Z",
				UpdatedAt:     "2026-03-29T00:00:00Z",
				PromptHash:    fmt.Sprintf("hash_%s_%d", input.PhaseName, phasePrepareCount[input.PhaseName]),
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			if err := os.MkdirAll(s.PathsForRun(run).RunDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(run dir): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			switch run.PhaseName {
			case "implement":
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "implemented",
					NextAction: "none",
					Artifacts:  map[string]string{"implementation.md": "implementation v1"},
				}
			case "fix":
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "attempted fix",
					NextAction: "none",
					Artifacts:  map[string]string{"final.md": fmt.Sprintf("fix iteration %d", phasePrepareCount["fix"])},
				}
			default:
				t.Fatalf("unexpected provider phase %q", run.PhaseName)
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		ExecuteIntegratePhase: func(_ context.Context, _ *storepkg.Store, _ ExecuteInput, missionRun *schema.MissionRun, _ schema.Phase, _ int, _ *schema.RunRecord) (*IntegratePhaseResult, error) {
			integrateCalls++
			if integrateCalls > 3 {
				return nil, fmt.Errorf("unexpected integrate call %d after reroute cap should have paused", integrateCalls)
			}
			missionRun.PromotionBlockedCode = schema.PromotionBlockedCodeVerificationFailure
			missionRun.PromotionBlockedReason = "integrated verification failed"
			return &IntegratePhaseResult{
				Result: &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "integrated verification failed",
					NextAction: "none",
					Artifacts:  map[string]string{"integrate.md": "integrated verification failed"},
				},
				Decision: &schema.SupervisoryDecision{
					Type:          "phase_completion_routing",
					Response:      "auto_rework",
					Justification: "Return to fix and resolve the integrate blocker.",
					PolicyRef:     "phase.on_insufficient",
					Detail:        `auto-routed phase "integrate" back to phase "fix"`,
					Assessment:    json.RawMessage(`{"action":"rework","source":"provider_verdict","target_phase":"fix","target_phase_index":1,"blocked_code":"verification_failure","blocked_reason":"integrated verification failed","resume_guidance":"fix the integrated verification failure before retrying integration","auto_reroute_limit":2,"rework_prompt":"## Integrate Rework Guidance\n\nFix the integrated verification failure before retrying integration.\n","provider_verdict_artifact":"integrate.md","provider_verdict_status":"blocked"}`),
				},
			}, nil
		},
		AppendDecision: func(s *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			return mission.AppendDecision(s.PathsForRun(run).DecisionsJSONL, d)
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC) },
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4-mini" },
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, deps)
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if integrateCalls != 3 {
		t.Fatalf("integrateCalls = %d, want 3", integrateCalls)
	}
	if phasePrepareCount["fix"] != 3 {
		t.Fatalf("fix prepare count = %d, want 3", phasePrepareCount["fix"])
	}
	if missionRun.Phases[2].RoutingOutcome == nil {
		t.Fatal("RoutingOutcome = nil")
	}
	if missionRun.Phases[2].RoutingOutcome.AutoRerouteCount != 3 || missionRun.Phases[2].RoutingOutcome.AutoRerouteLimit != 2 {
		t.Fatalf("RoutingOutcome reroute state = %#v", missionRun.Phases[2].RoutingOutcome)
	}
	if missionRun.Phases[2].RoutingOutcome.AutomationBlockedReason == "" {
		t.Fatalf("RoutingOutcome.AutomationBlockedReason = %#v", missionRun.Phases[2].RoutingOutcome)
	}
}

func TestExecuteMissionBuiltInIntegrateSuccessClearsAutoRerouteCounters(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		DefaultRuleSet:  "base",
		ContextMode:     "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "gpt-5.4-mini"},
		},
	}
	m := &schema.Mission{
		Goal: "Clear integrate reroute counters after a successful integrate run",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the change", Mode: schema.ModeMutate, Outputs: []string{"implementation.md"}},
			{Name: schema.PhaseBuiltinIntegrate, Prompt: "Finalize integration", Mode: schema.ModeMutate, Inputs: []string{"implementation.md"}, Outputs: []string{"integrate.md"}},
		},
	}

	deps := ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         fmt.Sprintf("run_%s", input.PhaseName),
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				Model:         input.Model,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-29T00:00:00Z",
				UpdatedAt:     "2026-03-29T00:00:00Z",
				PromptHash:    fmt.Sprintf("hash_%s", input.PhaseName),
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			if err := os.MkdirAll(s.PathsForRun(run).RunDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(run dir): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implemented",
				NextAction: "none",
				Artifacts:  map[string]string{"implementation.md": "implementation v1"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		ExecuteIntegratePhase: func(_ context.Context, _ *storepkg.Store, _ ExecuteInput, missionRun *schema.MissionRun, _ schema.Phase, _ int, _ *schema.RunRecord) (*IntegratePhaseResult, error) {
			missionRun.AutoRerouteCounters = []schema.AutoRerouteCounter{{
				SourcePhase:      schema.PhaseBuiltinIntegrate,
				SourcePhaseIndex: 1,
				TargetPhase:      "fix",
				TargetPhaseIndex: 0,
				BlockedCode:      schema.PromotionBlockedCodeVerificationFailure,
				Count:            2,
				LastTriggeredAt:  "2026-03-29T00:00:00Z",
			}}
			missionRun.PromotionBlockedCode = ""
			missionRun.PromotionBlockedReason = ""
			return &IntegratePhaseResult{
				Result: &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "integrated successfully",
					NextAction: "none",
					Artifacts:  map[string]string{"integrate.md": "integrated successfully"},
				},
			}, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC) },
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4-mini" },
	}

	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "mission-hash",
		Config:      cfg,
		Workspace:   workspace,
	}, deps)
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunCompleted)
	}
	if len(missionRun.AutoRerouteCounters) != 0 {
		t.Fatalf("AutoRerouteCounters = %#v, want cleared after successful integrate", missionRun.AutoRerouteCounters)
	}
}

func TestMaybeAutoReworkCompletedPhaseAcceptWithWarningPreservesRoutingOutcome(t *testing.T) {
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

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_accept_warning",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "check",
			RunID:  "run_accept_warning",
			Status: schema.PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_accept_warning",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "check",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := os.MkdirAll(store.PathsForRun(run).RunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run dir): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, schema.SupervisoryDecision{
		TS:            "2026-03-28T00:00:00Z",
		RunID:         run.RunID,
		Type:          "phase_completion_routing",
		Response:      schema.PhaseOnInsufficientAcceptWithWarning,
		Justification: "Known gap accepted for now.",
		PolicyRef:     "phase.on_insufficient",
		Detail:        `accepted insufficient outcome for phase "check" and continued with warning`,
		Assessment:    json.RawMessage(`{"action":"accept_with_warning","source":"provider_verdict","provider_verdict_artifact":"check.md","provider_verdict_status":"insufficient"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	rerouted, err := maybeAutoReworkCompletedPhase(ctx, store, ExecuteInput{
		Mission:   &schema.Mission{Phases: []schema.Phase{{Name: "check", Prompt: "Check", Mode: schema.ModeInspect}}},
		Workspace: workspace,
	}, ExecutorDeps{}, missionRun, run, 0, func() time.Time { return time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeAutoReworkCompletedPhase(): %v", err)
	}
	if rerouted {
		t.Fatal("rerouted = true, want false")
	}
	if missionRun.Status != schema.MissionRunRunning {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunRunning)
	}
	if missionRun.Phases[0].RoutingOutcome == nil || missionRun.Phases[0].RoutingOutcome.Action != schema.PhaseOnInsufficientAcceptWithWarning {
		t.Fatalf("RoutingOutcome = %#v", missionRun.Phases[0].RoutingOutcome)
	}
}

func TestMaybeAutoReworkCompletedPhaseStopFailsMission(t *testing.T) {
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

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_stop",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "check",
			RunID:  "run_stop",
			Status: schema.PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_stop",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "check",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := os.MkdirAll(store.PathsForRun(run).RunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run dir): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, schema.SupervisoryDecision{
		TS:            "2026-03-28T00:00:00Z",
		RunID:         run.RunID,
		Type:          "phase_completion_routing",
		Response:      schema.PhaseOnInsufficientStop,
		Justification: "Release policy blocks this change.",
		PolicyRef:     "phase.on_insufficient",
		Detail:        `stopped mission because phase "check" reported an insufficient outcome`,
		Assessment:    json.RawMessage(`{"action":"stop","source":"provider_verdict","provider_verdict_artifact":"check.md","provider_verdict_status":"blocked"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	rerouted, err := maybeAutoReworkCompletedPhase(ctx, store, ExecuteInput{
		Mission:   &schema.Mission{Phases: []schema.Phase{{Name: "check", Prompt: "Check", Mode: schema.ModeInspect}}},
		Workspace: workspace,
	}, ExecutorDeps{}, missionRun, run, 0, func() time.Time { return time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeAutoReworkCompletedPhase(): %v", err)
	}
	if !rerouted {
		t.Fatal("rerouted = false, want true")
	}
	if missionRun.Status != schema.MissionRunFailed {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunFailed)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusFailed)
	}
	if missionRun.Phases[0].RoutingOutcome == nil || missionRun.Phases[0].RoutingOutcome.Action != schema.PhaseOnInsufficientStop {
		t.Fatalf("RoutingOutcome = %#v", missionRun.Phases[0].RoutingOutcome)
	}
}

func TestMaybeAutoReworkCompletedPhaseDiscardFailsMission(t *testing.T) {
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

	missionRun := &schema.MissionRun{
		MissionRunID:    "mr_discard_action",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		CurrentPhase:    0,
		Status:          schema.MissionRunRunning,
		IsolationMode:   schema.IsolationWorktree,
		PromotionStatus: schema.PromotionReady,
		CreatedAt:       "2026-03-28T00:00:00Z",
		UpdatedAt:       "2026-03-28T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "check",
			RunID:  "run_discard_action",
			Status: schema.PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_discard_action",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "check",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := os.MkdirAll(store.PathsForRun(run).RunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run dir): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, schema.SupervisoryDecision{
		TS:            "2026-03-28T00:00:00Z",
		RunID:         run.RunID,
		Type:          "phase_completion_routing",
		Response:      schema.PhaseOnInsufficientDiscard,
		Justification: "Candidate should be discarded.",
		PolicyRef:     "phase.on_insufficient",
		Detail:        `discarded mission continuation because phase "check" reported an insufficient outcome`,
		Assessment:    json.RawMessage(`{"action":"discard","source":"provider_verdict","provider_verdict_artifact":"check.md","provider_verdict_status":"blocked"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	rerouted, err := maybeAutoReworkCompletedPhase(ctx, store, ExecuteInput{
		Mission:   &schema.Mission{Phases: []schema.Phase{{Name: "check", Prompt: "Check", Mode: schema.ModeInspect}}},
		Workspace: workspace,
	}, ExecutorDeps{}, missionRun, run, 0, func() time.Time { return time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("maybeAutoReworkCompletedPhase(): %v", err)
	}
	if !rerouted {
		t.Fatal("rerouted = false, want true")
	}
	if missionRun.Status != schema.MissionRunFailed {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunFailed)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusFailed)
	}
	if missionRun.Phases[0].RoutingOutcome == nil || missionRun.Phases[0].RoutingOutcome.Action != schema.PhaseOnInsufficientDiscard {
		t.Fatalf("RoutingOutcome = %#v", missionRun.Phases[0].RoutingOutcome)
	}
	if missionRun.PromotionStatus != schema.PromotionDiscarded {
		t.Fatalf("missionRun.PromotionStatus = %q, want %q", missionRun.PromotionStatus, schema.PromotionDiscarded)
	}
}

func TestReviewPhaseAIBoundaryPausesWhenEvaluatorHealthIsDegraded(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_phase_quality_gate_degraded",
		WorkspaceID:  "ws_phase_quality_gate_degraded",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:               schema.EvaluatorHealthDegraded,
			ConsecutiveFallbacks: 3,
			LastFallbackType:     "phase_quality_gate",
			LastFallbackReason:   "low_confidence:0.20",
		},
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  "run_phase_quality_gate_degraded",
			Status: schema.PhaseStatusCompleted,
		}},
		CreatedAt: "2026-03-27T00:00:00Z",
		UpdatedAt: "2026-03-27T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_quality_gate_degraded",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "done",
		},
		CreatedAt:  "2026-03-27T00:00:00Z",
		UpdatedAt:  "2026-03-27T00:00:00Z",
		PromptHash: "ai-review-degraded",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	m := &schema.Mission{Goal: "quality gate pause", Phases: []schema.Phase{{
		Name:    "plan",
		Prompt:  "Write a plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
		Gate:    schema.PhaseGateQualityGate,
	}}}
	var decisions []schema.SupervisoryDecision
	finalRun, autoEvent, paused, err := qualityGateBoundary(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, schema.WorkspaceInfo{WorkspaceRoot: workspaceRoot}, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			t.Fatal("phase completion evaluator should not run when evaluator health is degraded")
			return nil, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 27, 0, 4, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("qualityGateBoundary(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun != run {
		t.Fatalf("finalRun = %#v, want original run", finalRun)
	}
	if autoEvent != nil {
		t.Fatalf("autoEvent = %+v, want nil", autoEvent)
	}
	if missionRun.Status != schema.MissionRunPausedApproval {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedApproval)
	}
	if len(decisions) != 1 || decisions[0].PolicyRef != "evaluator.health" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestQualityGateBoundaryPausesWhenAutoIterationBudgetIsExhausted(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_phase_quality_gate_budget",
		WorkspaceID:  "ws_phase_quality_gate_budget",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", RunID: "run_phase_quality_gate_budget", Status: schema.PhaseStatusCompleted},
			{Name: "fix", Status: schema.PhaseStatusPending},
		},
		AutoIteration: &schema.AutoIterationState{
			EventCount: 2,
			EventLimit: 2,
		},
		CreatedAt: "2026-03-27T00:00:00Z",
		UpdatedAt: "2026-03-27T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_phase_quality_gate_budget",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "implemented but still broken",
		},
		CreatedAt:  "2026-03-27T00:00:00Z",
		UpdatedAt:  "2026-03-27T00:00:00Z",
		PromptHash: "quality-gate-budget",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	m := &schema.Mission{Goal: "quality gate auto recover budget", Phases: []schema.Phase{
		{
			Name:    "implement",
			Prompt:  "Implement the change",
			Mode:    schema.ModeMutate,
			Outputs: []string{"implementation.md"},
			Gate:    schema.PhaseGateQualityGate,
		},
		{
			Name:    "fix",
			Prompt:  "Apply the required fixes",
			Mode:    schema.ModeMutate,
			Outputs: []string{"final.md"},
		},
	}}

	var decisions []schema.SupervisoryDecision
	finalRun, autoEvent, paused, err := qualityGateBoundary(ctx, store, missionRun, run, m, m.Phases[0], 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, schema.WorkspaceInfo{WorkspaceRoot: workspaceRoot}, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:        false,
						Recommendation: "Fix the broken edge case before considering the implementation complete.",
						Quality:        evaluator.QualityAssessment{Rating: "needs_revision"},
						Confidence:     0.91,
					},
					Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
				}, nil
			}), nil
		},
	}, func() time.Time { return time.Date(2026, 3, 27, 0, 4, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("qualityGateBoundary(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun != run {
		t.Fatalf("finalRun = %#v, want original run", finalRun)
	}
	if autoEvent != nil {
		t.Fatalf("autoEvent = %+v, want nil", autoEvent)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if missionRun.PendingFeedback != "" {
		t.Fatalf("missionRun.PendingFeedback = %q, want empty", missionRun.PendingFeedback)
	}
	if missionRun.AutoIteration == nil || missionRun.AutoIteration.LastStopReason != schema.AutoIterationStopReasonIterationBudgetExhausted {
		t.Fatalf("missionRun.AutoIteration = %+v", missionRun.AutoIteration)
	}
	if len(decisions) != 1 || decisions[0].Response != schema.AutoIterationStopReasonIterationBudgetExhausted || decisions[0].PolicyRef != "auto_iteration" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteMissionConditionalGateUsesRuntimeProjectionWithoutSyncingLegacyMirror(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	stalePath := mission.WorkspaceArtifactPath(workspaceRoot, "stale.md")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(stale artifact dir): %v", err)
	}
	if err := os.WriteFile(stalePath, []byte("stale\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale artifact): %v", err)
	}

	m := &schema.Mission{
		Goal: "Conditional gate runtime projection",
		Phases: []schema.Phase{
			{
				Name:        "plan",
				Prompt:      "Write a plan",
				Mode:        schema.ModeInspect,
				Outputs:     []string{"plan.md"},
				Gate:        schema.PhaseGateConditional,
				GateCommand: "test -s '{{artifact_path:plan.md}}'",
			},
		},
	}

	runCommands := 0
	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "gate",
				Artifacts:  map[string]string{"plan.md": "content"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunCommand: func(_ context.Context, cwd, command string) (string, int, error) {
			runCommands++
			missionRunID := missionRunIDForTest(strings.Split(command, " && ")[0], workspaceRoot, t)
			want := "test -s '" + mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRunID, "plan.md") + "'"
			if cwd != workspaceRoot || command != want {
				t.Fatalf("RunCommand() = %q, %q", cwd, command)
			}
			if _, err := os.Stat(stalePath); err != nil {
				t.Fatalf("legacy stale artifact should be untouched, err=%v", err)
			}
			return "", 0, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if runCommands != 1 {
		t.Fatalf("runCommands = %d, want 1", runCommands)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
}

func TestMissionArtifactSourcesUsesLatestProducerWithinResumeWindow(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID: "mr_sources_manifest",
		WorkspaceID:  workspace.WorkspaceID,
		Phases: []schema.PhaseStatus{
			{Name: "plan", RunID: "run_plan_1", Artifacts: []string{"plan.md"}},
			{Name: "revise", RunID: "run_plan_2", Artifacts: []string{"plan.md"}},
			{Name: "review", RunID: "run_review", Artifacts: []string{"review.md"}},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	manifest := mission.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", "run_plan_2")
	manifest.Set("review.md", "run_review")
	if err := mission.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}

	sources, err := missionArtifactSources(ctx, store, missionRun, 2)
	if err != nil {
		t.Fatalf("missionArtifactSources(): %v", err)
	}
	if got := sources["plan.md"]; got != "run_plan_2" {
		t.Fatalf("sources[plan.md] = %q, want run_plan_2", got)
	}
	if _, ok := sources["review.md"]; ok {
		t.Fatalf("sources unexpectedly contains review.md: %+v", sources)
	}
}

func TestMissionArtifactSourcesLegacyRunUsesLatestPhaseProducer(t *testing.T) {
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_sources_legacy",
		Phases: []schema.PhaseStatus{
			{Name: "plan", RunID: "run_plan_1", Artifacts: []string{"plan.md"}},
			{Name: "revise", RunID: "run_plan_2", Artifacts: []string{"plan.md"}},
		},
	}

	sources, err := missionArtifactSources(context.Background(), nil, missionRun, 2)
	if err != nil {
		t.Fatalf("missionArtifactSources(): %v", err)
	}
	if got := sources["plan.md"]; got != "run_plan_2" {
		t.Fatalf("sources[plan.md] = %q, want run_plan_2", got)
	}
}

func TestMissionArtifactSourcesPrefersWorkspaceLocalManifest(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_sources_local_manifest",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		Phases: []schema.PhaseStatus{
			{Name: "plan", RunID: "run_plan_1", Artifacts: []string{"plan.md"}},
			{Name: "revise", RunID: "run_plan_2", Artifacts: []string{"plan.md"}},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stateRootManifest := mission.NewArtifactManifest(missionRun.MissionRunID)
	stateRootManifest.Set("plan.md", "run_plan_1")
	if err := mission.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), stateRootManifest); err != nil {
		t.Fatalf("WriteArtifactManifest(state-root): %v", err)
	}

	localManifest := mission.NewArtifactManifest(missionRun.MissionRunID)
	localManifest.Set("plan.md", "run_plan_2")
	if err := mission.WriteArtifactManifest(mission.WorkspaceMissionArtifactManifestPath(workspaceRoot, missionRun.MissionRunID), localManifest); err != nil {
		t.Fatalf("WriteArtifactManifest(local): %v", err)
	}

	sources, err := missionArtifactSources(ctx, store, missionRun, 2)
	if err != nil {
		t.Fatalf("missionArtifactSources(): %v", err)
	}
	if got := sources["plan.md"]; got != "run_plan_2" {
		t.Fatalf("sources[plan.md] = %q, want run_plan_2", got)
	}
}

func TestExecuteMissionCapturesInspectArtifactsFromProviderResultArtifacts(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Delimiter fallback",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
		},
	}

	var warnings []string
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "Plan summary",
				NextAction: "done",
				Questions:  []string{},
				Warnings:   []string{},
				Artifacts: map[string]string{
					"plan.md": "# Plan\n\nRecovered from provider artifacts.",
				},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted || len(missionRun.Phases[0].Artifacts) != 1 || missionRun.Phases[0].Artifacts[0] != "plan.md" {
		t.Fatalf("missionRun = %+v", missionRun)
	}

	artifactPath := filepath.Join(store.PathsForRun(&schema.RunRecord{
		WorkspaceID: workspace.WorkspaceID,
		RunID:       missionRun.Phases[0].RunID,
	}).ArtifactsDir, "plan.md")
	data, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatalf("ReadFile(artifact): %v", err)
	}
	if string(data) != "# Plan\n\nRecovered from provider artifacts." {
		t.Fatalf("artifact = %q", string(data))
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "recovered inspect artifact") {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestCapturePhaseArtifactsRecoversFromPersistedResultFile(t *testing.T) {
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
		RunID:         "run_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_plan",
		MissionRunID:  "mr_capture_persisted_result",
		PhaseName:     "plan",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	paths := store.PathsForRun(run)
	if err := os.MkdirAll(paths.RunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run dir): %v", err)
	}
	resultData, err := json.Marshal(schema.ProviderResult{
		TaskState:  schema.TaskDone,
		SummaryMD:  "Plan summary",
		NextAction: "none",
		Questions:  []string{},
		Warnings:   []string{},
		Artifacts: map[string]string{
			"plan.md": "# Plan\n\nRecovered from result file.",
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal(result): %v", err)
	}
	if err := os.WriteFile(paths.ResultJSON, resultData, 0o600); err != nil {
		t.Fatalf("WriteFile(result): %v", err)
	}

	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, ExecutorDeps{})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 1 || found[0] != "plan.md" {
		t.Fatalf("found = %+v", found)
	}

	data, err := os.ReadFile(filepath.Join(paths.ArtifactsDir, "plan.md"))
	if err != nil {
		t.Fatalf("ReadFile(artifact): %v", err)
	}
	if string(data) != "# Plan\n\nRecovered from result file." {
		t.Fatalf("artifact = %q", string(data))
	}
}

func TestExecuteMissionRecoversInspectArtifactFromSummaryFallback(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Summary fallback",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
		},
	}

	var warnings []string
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "Inspected the greeter package. Plan: 1. Keep the tests as the contract. 2. Update greeting formatting. 3. Run go test ./... before moving on.",
				NextAction: "none",
				Questions:  []string{},
				Warnings:   []string{},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted || len(missionRun.Phases[0].Artifacts) != 1 || missionRun.Phases[0].Artifacts[0] != "plan.md" {
		t.Fatalf("missionRun = %+v", missionRun)
	}

	artifactPath := filepath.Join(store.PathsForRun(&schema.RunRecord{
		WorkspaceID: workspace.WorkspaceID,
		RunID:       missionRun.Phases[0].RunID,
	}).ArtifactsDir, "plan.md")
	data, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatalf("ReadFile(artifact): %v", err)
	}
	want := "Inspected the greeter package. Plan: 1. Keep the tests as the contract. 2. Update greeting formatting. 3. Run go test ./... before moving on."
	if string(data) != want {
		t.Fatalf("artifact = %q, want %q", string(data), want)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], `recovered inspect artifact "plan.md" from summary_md fallback`) {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestCapturePhaseArtifactsRecoversMutateArtifactsFromProviderResult(t *testing.T) {
	testCases := []struct {
		name        string
		result      *schema.ProviderResult
		wantContent string
		wantWarning string
	}{
		{
			name: "provider artifacts",
			result: &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implemented",
				NextAction: "none",
				Artifacts: map[string]string{
					"implementation.md": "# Implementation\n\nRecovered from provider artifacts.\n",
				},
			},
			wantContent: "# Implementation\n\nRecovered from provider artifacts.\n",
			wantWarning: "recovered mutate artifact \"implementation.md\" from provider result artifacts",
		},
		{
			name: "summary delimiters",
			result: &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implemented\n\n--- BEGIN implementation.md ---\n# Implementation\n\nRecovered from summary delimiters.\n--- END implementation.md ---\n",
				NextAction: "none",
			},
			wantContent: "# Implementation\n\nRecovered from summary delimiters.",
			wantWarning: "recovered mutate artifact \"implementation.md\" from summary_md delimiters",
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
				RunID:         "run_mutate_recovery",
				WorkspaceID:   workspace.WorkspaceID,
				WorkspaceRoot: workspace.WorkspaceRoot,
				InvocationCWD: workspace.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeMutate,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeCompleted,
				TaskState:     schema.TaskDone,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_mutate_recovery",
				MissionRunID:  "mr_mutate_recovery",
				PhaseName:     "implement",
				Result:        tc.result,
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}

			var warnings []string
			found, err := capturePhaseArtifacts(store, run, schema.Phase{
				Name:    "implement",
				Mode:    schema.ModeMutate,
				Outputs: []string{"implementation.md"},
			}, ExecutorDeps{
				Warn: func(line string) {
					warnings = append(warnings, line)
				},
			})
			if err != nil {
				t.Fatalf("capturePhaseArtifacts(): %v", err)
			}
			if len(found) != 1 || found[0] != "implementation.md" {
				t.Fatalf("found = %+v", found)
			}

			paths := store.PathsForRun(run)
			for _, path := range []string{
				filepath.Join(paths.ArtifactsDir, "implementation.md"),
				mission.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "implementation.md"),
			} {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("ReadFile(%s): %v", path, err)
				}
				if string(data) != tc.wantContent {
					t.Fatalf("%s = %q, want %q", path, string(data), tc.wantContent)
				}
			}
			if len(warnings) == 0 || !strings.Contains(warnings[0], tc.wantWarning) {
				t.Fatalf("warnings = %+v, want %q", warnings, tc.wantWarning)
			}
		})
	}
}

func TestCapturePhaseArtifactsPrefersProviderResultBeforeInspectRuntimeArtifact(t *testing.T) {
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
		RunID:         "run_inspect_runtime_recovery",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_inspect_runtime_recovery",
		MissionRunID:  "mr_inspect_runtime_recovery",
		PhaseName:     "plan",
		ModifiedByRun: []string{filepath.Join(".orxtr", "runtime", "missions", "mr_inspect_runtime_recovery", "artifacts", "plan.md")},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "plan complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "# Plan\n\nInline fallback.\n",
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	runtimePath := mission.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "plan.md")
	if err := os.MkdirAll(filepath.Dir(runtimePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtimePath): %v", err)
	}
	if err := os.WriteFile(runtimePath, []byte("# Plan\n\nRecovered from runtime artifact.\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtimePath): %v", err)
	}

	var warnings []string
	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, ExecutorDeps{
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 1 || found[0] != "plan.md" {
		t.Fatalf("found = %+v", found)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], `recovered inspect artifact "plan.md" from provider result artifacts`) {
		t.Fatalf("warnings = %+v", warnings)
	}

	data, err := os.ReadFile(filepath.Join(store.PathsForRun(run).ArtifactsDir, "plan.md"))
	if err != nil {
		t.Fatalf("ReadFile(run artifact): %v", err)
	}
	if string(data) != "# Plan\n\nInline fallback.\n" {
		t.Fatalf("run artifact = %q", string(data))
	}
}

func TestCapturePhaseArtifactsAcceptsInspectRuntimeArtifactWrittenDuringRunWithoutObservedPaths(t *testing.T) {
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

	runStart := time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC)
	run := &schema.RunRecord{
		RunID:         "run_inspect_runtime_unobserved",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(runStart),
		UpdatedAt:     schema.NowRFC3339(runStart),
		PromptHash:    "hash_inspect_runtime_unobserved",
		MissionRunID:  "mr_inspect_runtime_unobserved",
		PhaseName:     "plan",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "plan complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	runtimePath := mission.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "plan.md")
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

	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, ExecutorDeps{})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 1 || found[0] != "plan.md" {
		t.Fatalf("found = %+v", found)
	}

	data, err := os.ReadFile(filepath.Join(store.PathsForRun(run).ArtifactsDir, "plan.md"))
	if err != nil {
		t.Fatalf("ReadFile(artifact): %v", err)
	}
	if string(data) != "# Plan\n\nRecovered from current runtime artifact.\n" {
		t.Fatalf("artifact = %q", string(data))
	}
}

func TestCapturePhaseArtifactsRecoversInspectArtifactsFromSummaryDelimiters(t *testing.T) {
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
		RunID:         "run_inspect_delimiter_recovery",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_inspect_delimiter_recovery",
		MissionRunID:  "mr_inspect_delimiter_recovery",
		PhaseName:     "check",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "checked\n\n--- BEGIN check.md ---\n# Check\n\nRecovered from summary delimiters.\n--- END check.md ---\n",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var warnings []string
	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "check",
		Mode:    schema.ModeInspect,
		Outputs: []string{"check.md"},
	}, ExecutorDeps{
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 1 || found[0] != "check.md" {
		t.Fatalf("found = %+v", found)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "recovered inspect artifact \"check.md\" from summary_md delimiters") {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestCapturePhaseArtifactsRecoversMutateArtifactsFromProviderArtifactPath(t *testing.T) {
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

	sourcePath := filepath.Join(workspaceRoot, "tmp", "implementation.md")
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(sourcePath): %v", err)
	}
	if err := os.WriteFile(sourcePath, []byte("# Implementation\n\nRecovered from provider artifact path.\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(sourcePath): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_mutate_path_recovery",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_mutate_path_recovery",
		MissionRunID:  "mr_mutate_path_recovery",
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented",
			NextAction: "none",
			Artifacts: map[string]string{
				"implementation.md": sourcePath,
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var warnings []string
	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "implement",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}, ExecutorDeps{
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 1 || found[0] != "implementation.md" {
		t.Fatalf("found = %+v", found)
	}

	for _, path := range []string{
		filepath.Join(store.PathsForRun(run).ArtifactsDir, "implementation.md"),
		mission.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "implementation.md"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		if string(data) != "# Implementation\n\nRecovered from provider artifact path.\n" {
			t.Fatalf("%s = %q", path, string(data))
		}
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], `recovered mutate artifact "implementation.md" from provider artifact path`) {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestCapturePhaseArtifactsContinuesWhenStateRootMirrorFails(t *testing.T) {
	writeFileAtomic := func(path string, data []byte, perm os.FileMode) error {
		if strings.Contains(filepath.ToSlash(path), "/state/workspaces/") && strings.Contains(filepath.ToSlash(path), "/runs/run_capture_local_first/artifacts/plan.md") {
			return fmt.Errorf("state-root artifact mirror blocked")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, perm); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
	writeJSONAtomic := func(path string, value any, perm os.FileMode) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return writeFileAtomic(path, data, perm)
	}
	readJSON := func(path string, value any) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, value)
	}
	store, err := storepkg.Open(t.TempDir(), storepkg.Dependencies{
		EnsureDir:           os.MkdirAll,
		FileExists:          func(path string) bool { _, err := os.Stat(path); return err == nil },
		ReadDir:             os.ReadDir,
		RemoveAll:           os.RemoveAll,
		WriteFileAtomic:     writeFileAtomic,
		WriteJSONAtomic:     writeJSONAtomic,
		ReadJSON:            readJSON,
		WriteGitSnapshot:    func(path string, snapshot *schema.GitSnapshot) error { return writeJSONAtomic(path, snapshot, 0o600) },
		AcquireLock:         func(string) (storepkg.Lock, error) { return finalizeNoopLock{}, nil },
		AcquireLockBlocking: func(string) (storepkg.Lock, error) { return finalizeNoopLock{}, nil },
		PID:                 func() int { return 1234 },
		Now:                 func() time.Time { return time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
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
		RunID:         "run_capture_local_first",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-04-01T00:00:00Z",
		UpdatedAt:     "2026-04-01T00:00:00Z",
		PromptHash:    "hash_capture_local_first",
		MissionRunID:  "mr_capture_local_first",
		PhaseName:     "plan",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "done",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "# Plan\n\nRecovered locally first.\n",
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var warnings []string
	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "plan",
		Mode:    schema.ModeInspect,
		Outputs: []string{"plan.md"},
	}, ExecutorDeps{
		WriteFileAtomic: writeFileAtomic,
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 1 || found[0] != "plan.md" {
		t.Fatalf("found = %+v", found)
	}
	if len(warnings) < 2 || !strings.Contains(strings.Join(warnings, "\n"), `persisted artifact "plan.md" locally but failed to mirror to state root`) {
		t.Fatalf("warnings = %+v", warnings)
	}

	localPath := mission.WorkspaceMissionArtifactPath(workspaceRoot, run.MissionRunID, "plan.md")
	data, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("ReadFile(local runtime artifact): %v", err)
	}
	if string(data) != "# Plan\n\nRecovered locally first.\n" {
		t.Fatalf("local runtime artifact = %q", string(data))
	}
	if _, err := os.Stat(filepath.Join(store.PathsForRun(run).ArtifactsDir, "plan.md")); !os.IsNotExist(err) {
		t.Fatalf("state-root artifact mirror unexpectedly exists, err=%v", err)
	}
}

func TestResolveMissionArtifactsPrefersCurrentWorkspaceRuntimeArtifact(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runtimePath := mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_current_runtime", "plan.md")
	if err := os.MkdirAll(filepath.Dir(runtimePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtimePath): %v", err)
	}
	if err := os.WriteFile(runtimePath, []byte("runtime handoff"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtimePath): %v", err)
	}

	resolved, err := resolveMissionArtifacts(ctx, store, workspace, workspaceRoot, "mr_current_runtime", nil, []string{"plan.md"}, mission.ArtifactDeps{})
	if err != nil {
		t.Fatalf("resolveMissionArtifacts(): %v", err)
	}
	if len(resolved) != 1 {
		t.Fatalf("len(resolved) = %d, want 1", len(resolved))
	}
	if resolved[0].Path != runtimePath || string(resolved[0].Content) != "runtime handoff" {
		t.Fatalf("resolved[0] = %+v", resolved[0])
	}
}

func TestCapturePhaseArtifactsRejectsMutateArtifactPathOutsideWorkspace(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	outsideRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	outsidePath := filepath.Join(outsideRoot, "implementation.md")
	if err := os.WriteFile(outsidePath, []byte("# Implementation\n\nOutside workspace.\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(outsidePath): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_mutate_outside_path_recovery",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_mutate_outside_path_recovery",
		MissionRunID:  "mr_mutate_outside_path_recovery",
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented",
			NextAction: "none",
			Artifacts: map[string]string{
				"implementation.md": outsidePath,
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var warnings []string
	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "implement",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}, ExecutorDeps{
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 0 {
		t.Fatalf("found = %+v", found)
	}
	if _, err := os.Stat(filepath.Join(store.PathsForRun(run).ArtifactsDir, "implementation.md")); !os.IsNotExist(err) {
		t.Fatalf("run artifact stat err = %v, want not-exist", err)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "outside the workspace root") {
		t.Fatalf("warnings = %+v, want outside-workspace warning", warnings)
	}
}

func TestCapturePhaseArtifactsRejectsMutateArtifactPathSymlinkEscape(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	outsideRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	outsidePath := filepath.Join(outsideRoot, "implementation.md")
	if err := os.WriteFile(outsidePath, []byte("# Implementation\n\nSymlink escape.\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(outsidePath): %v", err)
	}
	linkPath := filepath.Join(workspaceRoot, "linked-implementation.md")
	if err := os.Symlink(outsidePath, linkPath); err != nil {
		t.Fatalf("Symlink(linkPath): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_mutate_symlink_escape_recovery",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_mutate_symlink_escape_recovery",
		MissionRunID:  "mr_mutate_symlink_escape_recovery",
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented",
			NextAction: "none",
			Artifacts: map[string]string{
				"implementation.md": linkPath,
			},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var warnings []string
	found, err := capturePhaseArtifacts(store, run, schema.Phase{
		Name:    "implement",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}, ExecutorDeps{
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("capturePhaseArtifacts(): %v", err)
	}
	if len(found) != 0 {
		t.Fatalf("found = %+v", found)
	}
	if _, err := os.Stat(filepath.Join(store.PathsForRun(run).ArtifactsDir, "implementation.md")); !os.IsNotExist(err) {
		t.Fatalf("run artifact stat err = %v, want not-exist", err)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "outside the workspace root") {
		t.Fatalf("warnings = %+v, want outside-workspace warning", warnings)
	}
}

func TestExecuteMissionWorktreeIsolationMarksPromotionReady(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	sourceRoot := t.TempDir()
	execRoot := t.TempDir()
	inputWorkspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(execRoot),
		WorkspaceRoot: execRoot,
		InvocationCWD: execRoot,
		RepoID:        ids.RepoID(sourceRoot),
		IsGitRepo:     true,
	}
	sourceWorkspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(sourceRoot),
		WorkspaceRoot: sourceRoot,
		InvocationCWD: sourceRoot,
		RepoID:        inputWorkspace.RepoID,
		IsGitRepo:     true,
	}

	missionDef := &schema.Mission{
		Goal: "Ship isolated mission",
		Phases: []schema.Phase{
			{Name: "inspect", Prompt: "Inspect", Mode: schema.ModeInspect, Outputs: []string{"note.md"}},
		},
	}

	var prepared execution.PrepareInput
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:           missionDef,
		MissionPath:       filepath.Join(sourceRoot, "mission.toml"),
		MissionHash:       "mission-hash",
		Workspace:         inputWorkspace,
		SourceWorkspace:   sourceWorkspace,
		MissionRunID:      "mr_worktree_ready",
		IsolationMode:     schema.IsolationWorktree,
		TargetBranch:      "main",
		CandidateBranch:   "github.com/mssoftjp/orxtr/repo-test/mr_worktree_ready",
		BaseHead:          "abc123",
		PromotionStrategy: schema.PromotionStrategyMerge,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepared = input
			run := &schema.RunRecord{
				RunID:                  "run_worktree",
				WorkspaceID:            ws.WorkspaceID,
				WorkspaceRoot:          ws.WorkspaceRoot,
				InvocationCWD:          ws.InvocationCWD,
				Provider:               schema.ProviderCodex,
				Mode:                   schema.ModeInspect,
				RuleSet:                "base",
				RuntimeState:           schema.RuntimeQueued,
				TaskState:              schema.TaskInProgress,
				CreatedAt:              "2026-03-21T00:00:00Z",
				UpdatedAt:              "2026-03-21T00:00:00Z",
				PromptHash:             "hash_worktree",
				MissionPath:            input.MissionPath,
				MissionRunID:           input.MissionRunID,
				PhaseIndex:             input.PhaseIndex,
				PhaseName:              input.PhaseName,
				SourceWorkspaceRoot:    input.SourceWorkspaceRoot,
				CandidateBranch:        input.CandidateBranch,
				TargetBranch:           input.TargetBranch,
				ExecutionWorkspaceRoot: ws.WorkspaceRoot,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "done",
				NextAction: "none",
				Artifacts: map[string]string{
					"note.md": "worktree artifact\n",
				},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.WorkspaceRoot != execRoot || missionRun.ExecutionWorkspaceRoot != execRoot {
		t.Fatalf("missionRun execution roots = %+v", missionRun)
	}
	if missionRun.SourceWorkspaceRoot != sourceRoot {
		t.Fatalf("missionRun.SourceWorkspaceRoot = %q, want %q", missionRun.SourceWorkspaceRoot, sourceRoot)
	}
	if missionRun.IsolationMode != schema.IsolationWorktree {
		t.Fatalf("missionRun.IsolationMode = %q", missionRun.IsolationMode)
	}
	if missionRun.TargetBranch != "main" || missionRun.CandidateBranch != "github.com/mssoftjp/orxtr/repo-test/mr_worktree_ready" {
		t.Fatalf("missionRun branches = %+v", missionRun)
	}
	if missionRun.PromotionStatus != schema.PromotionReady || missionRun.PromotionStrategy != schema.PromotionStrategyMerge {
		t.Fatalf("missionRun promotion = status %q strategy %q", missionRun.PromotionStatus, missionRun.PromotionStrategy)
	}
	if prepared.SourceWorkspaceRoot != sourceRoot || prepared.TargetBranch != "main" || prepared.CandidateBranch == "" {
		t.Fatalf("prepared input = %+v", prepared)
	}
}

func TestContinueMissionRunAdvancesPastCompletedCurrentPhase(t *testing.T) {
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

	m := &schema.Mission{
		Goal: "Advance after completed phase",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
			{Name: "implement", Prompt: "Implement {{artifact:plan.md}}", Mode: schema.ModeInspect, Inputs: []string{"plan.md"}, Outputs: []string{"notes.md"}},
		},
	}

	runPlan := &schema.RunRecord{
		RunID:         "run_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_plan",
		MissionRunID:  ids.MissionRunID(time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC)),
		PhaseName:     "plan",
	}
	if err := store.UpsertRun(ctx, runPlan); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	if _, err := mission.WriteRunArtifact(store, runPlan, "plan.md", []byte("saved plan"), mission.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(plan): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  ids.MissionRunID(time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC)),
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "plan", RunID: runPlan.RunID, Status: schema.PhaseStatusCompleted, Artifacts: []string{"plan.md"}},
			{Name: "implement", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var prompts []string
	resumed, err := ContinueMissionRun(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, input.Prompt)
			if input.PhaseName != "implement" {
				t.Fatalf("PrepareRun() phase = %q, want implement", input.PhaseName)
			}
			run := &schema.RunRecord{
				RunID:         "run_implement",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:02:00Z",
				UpdatedAt:     "2026-03-21T00:02:00Z",
				PromptHash:    "hash_implement",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(implement): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "implemented",
				NextAction: "done",
				Questions:  []string{},
				Warnings:   []string{},
				Artifacts:  map[string]string{"notes.md": "done"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ContinueMissionRun(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q", resumed.Status)
	}
	if resumed.Phases[0].RunID != runPlan.RunID || resumed.Phases[1].RunID == "" {
		t.Fatalf("resumed.Phases = %+v", resumed.Phases)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "saved plan") {
		t.Fatalf("prompts = %+v", prompts)
	}
}

func TestResumeMissionAdvancesAfterReviewGateWithFeedback(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Resume after review",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}, Gate: schema.PhaseGateQualityGate},
			{Name: "implement", Prompt: "Implement {{artifact:plan.md}}", Mode: schema.ModeInspect, Inputs: []string{"plan.md"}},
		},
	}
	runPlan := &schema.RunRecord{
		RunID:         "run_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_plan",
		MissionRunID:  ids.MissionRunID(time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC)),
		PhaseName:     "plan",
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	if err := store.UpsertRun(ctx, runPlan); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	if _, err := mission.WriteRunArtifact(store, runPlan, "plan.md", []byte("saved plan"), mission.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  ids.MissionRunID(time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC)),
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunPausedApproval,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "plan", RunID: runPlan.RunID, Status: schema.PhaseStatusCompleted, Artifacts: []string{"plan.md"}},
			{Name: "implement", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var prompts []string
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
		Feedback:   "Use the existing auth pattern.",
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, input.Prompt)
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:02:00Z",
				UpdatedAt:     "2026-03-21T00:02:00Z",
				PromptHash:    "hash_impl",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(resume): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q", resumed.Status)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "saved plan") || !strings.Contains(prompts[0], "Use the existing auth pattern.") {
		t.Fatalf("resume prompt = %v", prompts)
	}
}

func TestResumeMissionRetriesCurrentPhase(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Retry failed phase",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeInspect, Outputs: []string{"notes.md"}},
		},
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  ids.MissionRunID(time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC)),
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunPausedFailure,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", RunID: "run_fail", Status: schema.PhaseStatusFailed, Artifacts: []string{"notes.md"}},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	target := &schema.RunRecord{
		RunID:               "run_fail",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            schema.ProviderCodex,
		ProviderSessionID:   "session_retry",
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskRetryable,
		CreatedAt:           "2026-03-21T00:00:30Z",
		UpdatedAt:           "2026-03-21T00:01:00Z",
		PromptHash:          "hash_fail",
		OriginalPrompt:      "Implement the phase and write notes",
		RunTimeoutSeconds:   90,
		MissionPath:         missionRun.MissionPath,
		MissionHash:         missionRun.MissionHash,
		MissionRunID:        missionRun.MissionRunID,
		PhaseIndex:          0,
		PhaseName:           "implement",
		SourceWorkspaceRoot: workspace.WorkspaceRoot,
	}
	if err := store.UpsertRun(ctx, target); err != nil {
		t.Fatalf("UpsertRun(target): %v", err)
	}

	var prompts []string
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun:        missionRun,
		Mission:           m,
		Workspace:         workspace,
		Feedback:          "Please finish the missing notes.",
		RetryCurrentPhase: true,
	}, ExecutorDeps{
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be used for paused-failure retry")
			return nil, nil, nil
		},
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, prompt)
			if target.RunID != "run_fail" {
				t.Fatalf("target.RunID = %q, want run_fail", target.RunID)
			}
			if target.RunTimeoutSeconds != 90 {
				t.Fatalf("target.RunTimeoutSeconds = %d, want 90", target.RunTimeoutSeconds)
			}
			run := &schema.RunRecord{
				RunID:             "run_retry",
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: "session_retry",
				Mode:              schema.ModeInspect,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:02:00Z",
				UpdatedAt:         "2026-03-21T00:02:00Z",
				PromptHash:        "hash_retry",
				OriginalPrompt:    target.OriginalPrompt,
				RunTimeoutSeconds: target.RunTimeoutSeconds,
				MissionRunID:      missionRun.MissionRunID,
				PhaseIndex:        0,
				PhaseName:         target.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(retry): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			currentMissionRun, err := s.GetMissionRun(context.Background(), missionRun.MissionRunID)
			if err != nil {
				t.Fatalf("GetMissionRun(during retry): %v", err)
			}
			if currentMissionRun.Phases[0].Status != schema.PhaseStatusRunning {
				t.Fatalf("phase status during retry = %q, want %q", currentMissionRun.Phases[0].Status, schema.PhaseStatusRunning)
			}
			if got := strings.Join(currentMissionRun.Phases[0].Artifacts, ","); got != "notes.md" {
				t.Fatalf("artifacts during retry = %q, want notes.md", got)
			}
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				Artifacts: map[string]string{"notes.md": "retried notes"},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final retry): %v", err)
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q", resumed.Status)
	}
	if resumed.Phases[0].RunID != "run_retry" || strings.Join(resumed.Phases[0].Artifacts, ",") != "notes.md" {
		t.Fatalf("resumed.Phases = %+v", resumed.Phases)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "Please finish the missing notes.") || !strings.Contains(prompts[0], "Original Request") {
		t.Fatalf("retry prompt = %v", prompts)
	}
}

func TestResumeMissionRetriesCurrentPhaseHonorsMaxRuns(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Retry failed phase",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeInspect, MaxRuns: 2, MaxRunsSet: true},
		},
	}
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_retry_budget",
		WorkspaceID:  workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:  filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:  "hash",
		CurrentPhase: 0,
		Status:       schema.MissionRunPausedFailure,
		Phases: []schema.PhaseStatus{{
			Name:     "implement",
			RunID:    "run_fail_budget",
			Status:   schema.PhaseStatusFailed,
			RunCount: 2,
			MaxRuns:  2,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	target := &schema.RunRecord{
		RunID:           "run_fail_budget",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		InvocationCWD:   workspace.InvocationCWD,
		Provider:        schema.ProviderCodex,
		Mode:            schema.ModeInspect,
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskRetryable,
		MissionPath:     missionRun.MissionPath,
		MissionHash:     missionRun.MissionHash,
		MissionRunID:    missionRun.MissionRunID,
		PhaseIndex:      0,
		PhaseName:       "implement",
	}
	if err := store.UpsertRun(ctx, target); err != nil {
		t.Fatalf("UpsertRun(target): %v", err)
	}

	_, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun:        missionRun,
		Mission:           m,
		Workspace:         workspace,
		RetryCurrentPhase: true,
	}, ExecutorDeps{
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be used once max_runs is exhausted")
			return nil, nil, nil
		},
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			t.Fatal("ExecuteRunChain should not be used once max_runs is exhausted")
			return nil, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not run once max_runs is exhausted")
			return nil, nil, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), `phase "implement" retry budget exhausted (2/2)`) {
		t.Fatalf("ResumeMission() error = %v", err)
	}
}

func TestResumeMissionContinuesPausedCheckpoint(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Continue checkpointed phase",
		Phases: []schema.Phase{
			{
				Name:    "implement",
				Prompt:  "Implement",
				Mode:    schema.ModeInspect,
				Outputs: []string{"notes.md"},
				Checkpoint: &schema.CheckpointPolicy{
					EveryNTurns: 1,
					Action:      schema.CheckpointActionReview,
				},
			},
		},
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_checkpoint_phase",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_checkpoint",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		TurnCount:         1,
		CreatedAt:         "2026-03-21T00:00:00Z",
		UpdatedAt:         "2026-03-21T00:01:00Z",
		EndedAt:           "2026-03-21T00:01:00Z",
		PromptHash:        "hash_checkpoint_phase",
		MissionPath:       filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:      "mr_checkpoint_resume",
		PhaseIndex:        0,
		PhaseName:         "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "checkpoint summary",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_checkpoint_resume",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunPausedCheckpoint,
		CheckpointSeq: 1,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", RunID: run.RunID, Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := appendCheckpointRecord(store, missionRun, schema.CheckpointRecord{
		Seq:        1,
		TS:         "2026-03-21T00:01:00Z",
		RunID:      run.RunID,
		PhaseIndex: 0,
		PhaseName:  "implement",
		TurnCount:  1,
		Reason:     "turn_interval:1",
		Action:     schema.CheckpointActionReview,
	}); err != nil {
		t.Fatalf("appendCheckpointRecord(): %v", err)
	}

	var prompts []string
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
		Feedback:   "Use the shared validator.",
	}, ExecutorDeps{
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, prompt)
			if target.RunID != run.RunID {
				t.Fatalf("target.RunID = %q, want %q", target.RunID, run.RunID)
			}
			next := &schema.RunRecord{
				RunID:             "run_checkpoint_resume_next",
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: target.ProviderSessionID,
				Mode:              schema.ModeInspect,
				RuleSet:           target.RuleSet,
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:02:00Z",
				UpdatedAt:         "2026-03-21T00:02:00Z",
				PromptHash:        "hash_checkpoint_resume_next",
				ContinueOfRunID:   target.RunID,
				MissionPath:       target.MissionPath,
				MissionRunID:      target.MissionRunID,
				PhaseIndex:        target.PhaseIndex,
				PhaseName:         target.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), next); err != nil {
				t.Fatalf("UpsertRun(next): %v", err)
			}
			return next, nil, nil
		},
		ExecuteRunChainWithHook: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, hook RunCompletedHook) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.TurnCount = 1
			final.UpdatedAt = "2026-03-21T00:03:00Z"
			final.EndedAt = "2026-03-21T00:03:00Z"
			final.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				Artifacts: map[string]string{
					"notes.md": "completed notes",
				},
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			if hook != nil {
				paused, err := hook(ctx, s, &final)
				if err != nil {
					return nil, err
				}
				if paused {
					t.Fatal("final checkpoint continuation should not pause again")
				}
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted || resumed.Phases[0].RunID != "run_checkpoint_resume_next" {
		t.Fatalf("resumed = %+v", resumed)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "Checkpoint Steering") || !strings.Contains(prompts[0], "Use the shared validator.") {
		t.Fatalf("checkpoint resume prompt = %+v", prompts)
	}
	checkpoint, err := latestCheckpointRecord(store, resumed)
	if err != nil {
		t.Fatalf("latestCheckpointRecord(): %v", err)
	}
	if checkpoint == nil || checkpoint.UserResponse != "continue" || checkpoint.UserFeedback != "Use the shared validator." {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
}

func TestResumeMissionContinuesPausedCheckpointHonorsMaxRuns(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Continue checkpointed phase",
		Phases: []schema.Phase{{
			Name:       "implement",
			Prompt:     "Implement",
			Mode:       schema.ModeInspect,
			MaxRuns:    2,
			MaxRunsSet: true,
			Checkpoint: &schema.CheckpointPolicy{EveryNTurns: 1, Action: schema.CheckpointActionReview},
		}},
	}
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_budget",
		WorkspaceID:  workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:  filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:  "hash",
		CurrentPhase: 0,
		Status:       schema.MissionRunPausedCheckpoint,
		CheckpointSeq: 1,
		Phases: []schema.PhaseStatus{{
			Name:     "implement",
			RunID:    "run_checkpoint_budget",
			Status:   schema.PhaseStatusRunning,
			RunCount: 2,
			MaxRuns:  2,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_checkpoint_budget",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskNeedsInput,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{TaskState: schema.TaskNeedsInput, SummaryMD: "checkpoint", NextAction: "continue"},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := appendCheckpointRecord(store, missionRun, schema.CheckpointRecord{Seq: 1, RunID: run.RunID, PhaseIndex: 0, PhaseName: "implement"}); err != nil {
		t.Fatalf("appendCheckpointRecord(): %v", err)
	}

	_, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
	}, ExecutorDeps{
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be used once max_runs is exhausted")
			return nil, nil, nil
		},
		ExecuteRunChainWithHook: func(context.Context, *storepkg.Store, *schema.RunRecord, RunCompletedHook) (*schema.RunRecord, error) {
			t.Fatal("ExecuteRunChainWithHook should not be used once max_runs is exhausted")
			return nil, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not run once max_runs is exhausted")
			return nil, nil, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), `phase "implement" retry budget exhausted (2/2)`) {
		t.Fatalf("ResumeMission() error = %v", err)
	}
}

func TestResumeMissionAdvancesCompletedCheckpointWithoutFeedback(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Continue after completed checkpoint",
		Phases: []schema.Phase{
			{
				Name:    "implement",
				Prompt:  "Implement",
				Mode:    schema.ModeMutate,
				Outputs: []string{"notes.md"},
				Checkpoint: &schema.CheckpointPolicy{
					OnFilePatterns: []string{"notes.md"},
					Action:         schema.CheckpointActionReview,
				},
			},
			{
				Name:    "review",
				Prompt:  "Summarize the implementation",
				Mode:    schema.ModeInspect,
				Outputs: []string{"review.md"},
			},
		},
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_checkpoint_completed",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_checkpoint_done",
		Mode:              schema.ModeMutate,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskDone,
		TurnCount:         1,
		CreatedAt:         "2026-03-21T00:00:00Z",
		UpdatedAt:         "2026-03-21T00:01:00Z",
		EndedAt:           "2026-03-21T00:01:00Z",
		PromptHash:        "hash_checkpoint_completed",
		MissionPath:       filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:      "mr_checkpoint_completed",
		PhaseIndex:        0,
		PhaseName:         "implement",
		ChangedPaths:      []string{".orxtr/runtime/missions/mr_checkpoint_completed/artifacts/notes.md"},
		ModifiedByRun:     []string{".orxtr/runtime/missions/mr_checkpoint_completed/artifacts/notes.md"},
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed implementation",
			Artifacts: map[string]string{
				"notes.md": "completed notes",
			},
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_checkpoint_completed", "notes.md")), 0o700); err != nil {
		t.Fatalf("MkdirAll(notes artifact): %v", err)
	}
	if err := os.WriteFile(mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_checkpoint_completed", "notes.md"), []byte("completed notes"), 0o600); err != nil {
		t.Fatalf("WriteFile(notes artifact): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_checkpoint_completed",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunPausedCheckpoint,
		CheckpointSeq: 1,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", RunID: run.RunID, Status: schema.PhaseStatusRunning},
			{Name: "review", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := appendCheckpointRecord(store, missionRun, schema.CheckpointRecord{
		Seq:          1,
		TS:           "2026-03-21T00:01:00Z",
		RunID:        run.RunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
		TurnCount:    1,
		Reason:       "file_pattern:notes.md:.orxtr/runtime/missions/mr_checkpoint_completed/artifacts/notes.md",
		Action:       schema.CheckpointActionReview,
		ChangedPaths: []string{".orxtr/runtime/missions/mr_checkpoint_completed/artifacts/notes.md"},
	}); err != nil {
		t.Fatalf("appendCheckpointRecord(): %v", err)
	}

	var prepareCalled bool
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
	}, ExecutorDeps{
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			prepareCalled = true
			return nil, nil, nil
		},
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			next := &schema.RunRecord{
				RunID:             "run_review_after_completed_checkpoint",
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: "session_review_after_completed_checkpoint",
				Mode:              schema.ModeInspect,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:02:00Z",
				UpdatedAt:         "2026-03-21T00:02:00Z",
				PromptHash:        "hash_review_after_completed_checkpoint",
				MissionPath:       input.MissionPath,
				MissionRunID:      input.MissionRunID,
				PhaseIndex:        input.PhaseIndex,
				PhaseName:         input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), next); err != nil {
				t.Fatalf("UpsertRun(next): %v", err)
			}
			return next, nil, nil
		},
		ExecuteRunChain: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.TurnCount = 1
			final.UpdatedAt = "2026-03-21T00:03:00Z"
			final.EndedAt = "2026-03-21T00:03:00Z"
			final.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				SummaryMD: "reviewed implementation",
				Artifacts: map[string]string{
					"review.md": "Implementation accepted.",
				},
				NextAction: "none",
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if prepareCalled {
		t.Fatal("PrepareContinueRun was called for a completed checkpoint without feedback")
	}
	if resumed.Status != schema.MissionRunCompleted {
		t.Fatalf("resumed.Status = %q, want completed", resumed.Status)
	}
	if resumed.Phases[0].RunID != run.RunID || resumed.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("phase 0 = %+v", resumed.Phases[0])
	}
	if len(resumed.Phases[0].Artifacts) != 1 || resumed.Phases[0].Artifacts[0] != "notes.md" {
		t.Fatalf("phase 0 artifacts = %+v", resumed.Phases[0].Artifacts)
	}
	if resumed.Phases[1].RunID != "run_review_after_completed_checkpoint" || resumed.Phases[1].Status != schema.PhaseStatusCompleted {
		t.Fatalf("phase 1 = %+v", resumed.Phases[1])
	}
	checkpoint, err := latestCheckpointRecord(store, resumed)
	if err != nil {
		t.Fatalf("latestCheckpointRecord(): %v", err)
	}
	if checkpoint == nil || checkpoint.UserResponse != "continue" || checkpoint.UserFeedback != "" {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
}

func TestResumeMissionCompletedCheckpointProcessesAcceptedBoundaryBeforeAdvance(t *testing.T) {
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
	manualAccept := false
	m := &schema.Mission{
		Goal: "Resume completed checkpoint through boundary",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
			{
				Name:                "implement",
				Prompt:              "Implement",
				Mode:                schema.ModeMutate,
				Inputs:              []string{"plan.md"},
				Outputs:             []string{"notes.md"},
				Gate:                schema.PhaseGateConditional,
				GateCommand:         "gate {{artifact_path:plan.md}} {{artifact_path:notes.md}}",
				Savepoint:           true,
				SavepointAutoAccept: &manualAccept,
			},
			{Name: "review", Prompt: "Review", Mode: schema.ModeInspect, Outputs: []string{"review.md"}},
		},
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	runGit(t, workspaceRoot, "init")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "mission.toml"), []byte("goal = \"resume\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission.toml): %v", err)
	}
	runGit(t, workspaceRoot, "add", "mission.toml")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "init")

	planRun := &schema.RunRecord{
		RunID:         "run_checkpoint_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-25T00:00:00Z",
		UpdatedAt:     "2026-03-25T00:00:00Z",
		EndedAt:       "2026-03-25T00:00:00Z",
		PromptHash:    "hash_checkpoint_plan",
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:  "mr_checkpoint_boundary",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			Artifacts: map[string]string{"plan.md": "phase plan"},
		},
	}
	if err := store.UpsertRun(ctx, planRun); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	planRunArtifactPath := rundir.ArtifactPath(store.RunDir(planRun.WorkspaceID, planRun.RunID), "plan.md")
	if err := os.MkdirAll(filepath.Dir(planRunArtifactPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(plan run artifact): %v", err)
	}
	if err := os.WriteFile(planRunArtifactPath, []byte("phase plan"), 0o600); err != nil {
		t.Fatalf("WriteFile(plan run artifact): %v", err)
	}
	planPath := mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_checkpoint_boundary", "plan.md")
	if err := os.MkdirAll(filepath.Dir(planPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(plan): %v", err)
	}
	if err := os.WriteFile(planPath, []byte("phase plan"), 0o600); err != nil {
		t.Fatalf("WriteFile(plan): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_checkpoint_boundary",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_checkpoint_boundary",
		Mode:              schema.ModeMutate,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskDone,
		TurnCount:         1,
		CreatedAt:         "2026-03-25T00:01:00Z",
		UpdatedAt:         "2026-03-25T00:01:00Z",
		EndedAt:           "2026-03-25T00:01:00Z",
		PromptHash:        "hash_checkpoint_boundary",
		MissionPath:       filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:      "mr_checkpoint_boundary",
		PhaseIndex:        1,
		PhaseName:         "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			Artifacts:  map[string]string{"notes.md": "completed notes"},
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	notesPath := mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_checkpoint_boundary", "notes.md")
	if err := os.MkdirAll(filepath.Dir(notesPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(notes): %v", err)
	}
	if err := os.WriteFile(notesPath, []byte("completed notes"), 0o600); err != nil {
		t.Fatalf("WriteFile(notes): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_checkpoint_boundary",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash",
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        currentBranch(t, workspaceRoot),
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		CurrentPhase:           1,
		Status:                 schema.MissionRunPausedCheckpoint,
		CheckpointSeq:          1,
		CreatedAt:              "2026-03-25T00:00:00Z",
		UpdatedAt:              "2026-03-25T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "plan", RunID: planRun.RunID, Status: schema.PhaseStatusCompleted, Artifacts: []string{"plan.md"}},
			{Name: "implement", RunID: run.RunID, Status: schema.PhaseStatusRunning},
			{Name: "review", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	manifest := mission.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", planRun.RunID)
	if err := mission.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}
	if err := appendCheckpointRecord(store, missionRun, schema.CheckpointRecord{
		Seq:        1,
		TS:         "2026-03-25T00:01:00Z",
		RunID:      run.RunID,
		PhaseIndex: 1,
		PhaseName:  "implement",
		TurnCount:  1,
		Reason:     "turn_interval:1",
		Action:     schema.CheckpointActionReview,
	}); err != nil {
		t.Fatalf("appendCheckpointRecord(): %v", err)
	}

	var gateCommands []string
	var prepareRunCalled bool
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
	}, ExecutorDeps{
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun() should not be called for completed checkpoint fast path")
			return nil, nil, nil
		},
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareRunCalled = true
			return nil, nil, nil
		},
		RunCommand: func(_ context.Context, _ string, command string) (string, int, error) {
			gateCommands = append(gateCommands, command)
			return "", 0, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 25, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if prepareRunCalled {
		t.Fatal("PrepareRun() should not be called before accepted-boundary savepoint resolves")
	}
	if resumed.Status != schema.MissionRunPausedSavepoint {
		t.Fatalf("resumed.Status = %q, want %q", resumed.Status, schema.MissionRunPausedSavepoint)
	}
	if resumed.CurrentPhase != 1 || resumed.Phases[2].Status != schema.PhaseStatusPending {
		t.Fatalf("resumed phases = %+v", resumed.Phases)
	}
	if len(gateCommands) != 1 {
		t.Fatalf("gateCommands = %v", gateCommands)
	}
	if !strings.Contains(gateCommands[0], planPath) || !strings.Contains(gateCommands[0], notesPath) {
		t.Fatalf("gate command = %q, want paths %q and %q", gateCommands[0], planPath, notesPath)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(resumed.WorkspaceID, resumed.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].PhaseIndex != 1 {
		t.Fatalf("savepoints = %+v", records)
	}
}

func TestResumeMissionLeavesCheckpointUnansweredWhenResumeFails(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Fail checkpoint resume",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement",
			Mode:    schema.ModeInspect,
			Outputs: []string{"notes.md"},
			Checkpoint: &schema.CheckpointPolicy{
				EveryNTurns: 1,
				Action:      schema.CheckpointActionReview,
			},
		}},
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_checkpoint_failure",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_checkpoint_failure",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		TurnCount:         1,
		CreatedAt:         "2026-03-21T00:00:00Z",
		UpdatedAt:         "2026-03-21T00:01:00Z",
		EndedAt:           "2026-03-21T00:01:00Z",
		PromptHash:        "hash_checkpoint_failure",
		MissionPath:       filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:      "mr_checkpoint_failure",
		PhaseIndex:        0,
		PhaseName:         "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "checkpoint summary",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_checkpoint_failure",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunPausedCheckpoint,
		CheckpointSeq: 1,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", RunID: run.RunID, Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := appendCheckpointRecord(store, missionRun, schema.CheckpointRecord{
		Seq:        1,
		TS:         "2026-03-21T00:01:00Z",
		RunID:      run.RunID,
		PhaseIndex: 0,
		PhaseName:  "implement",
		TurnCount:  1,
		Reason:     "turn_interval:1",
		Action:     schema.CheckpointActionReview,
	}); err != nil {
		t.Fatalf("appendCheckpointRecord(): %v", err)
	}

	_, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
		Feedback:   "Use the shared validator.",
	}, ExecutorDeps{
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			return nil, nil, fmt.Errorf("prepare failed")
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err == nil || !strings.Contains(err.Error(), "prepare failed") {
		t.Fatalf("ResumeMission() error = %v", err)
	}
	checkpoint, err := latestCheckpointRecord(store, missionRun)
	if err != nil {
		t.Fatalf("latestCheckpointRecord(): %v", err)
	}
	if checkpoint == nil || checkpoint.UserResponse != "" || checkpoint.UserFeedback != "" {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
}

func TestResumeMissionContinuesPausedDrift(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Continue drifted phase",
		Phases: []schema.Phase{
			{
				Name:    "implement",
				Prompt:  "Implement",
				Mode:    schema.ModeInspect,
				Outputs: []string{"notes.md"},
				Drift: &schema.DriftPolicy{
					Enabled:             true,
					EvaluateEveryNTurns: 1,
					Mode:                schema.DriftModeGate,
					Action:              schema.DriftActionPause,
					Gates: []schema.DriftGate{{
						Name:     "scope_check",
						Command:  "printf 21",
						MaxValue: 20,
						Message:  "Too many files changed",
					}},
				},
			},
		},
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_drift_phase",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_drift",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		TurnCount:         1,
		CreatedAt:         "2026-03-21T00:00:00Z",
		UpdatedAt:         "2026-03-21T00:01:00Z",
		EndedAt:           "2026-03-21T00:01:00Z",
		PromptHash:        "hash_drift_phase",
		MissionPath:       filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:      "mr_drift_resume",
		PhaseIndex:        0,
		PhaseName:         "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "working on too much scope",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_drift_resume",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunPausedDrift,
		DriftSeq:      1,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", RunID: run.RunID, Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := appendDriftRecord(store, missionRun, schema.DriftRecord{
		Seq:        1,
		TS:         "2026-03-21T00:01:00Z",
		RunID:      run.RunID,
		PhaseIndex: 0,
		PhaseName:  "implement",
		TurnCount:  1,
		Result: &schema.DriftResult{
			DriftScore:         4,
			Classification:     schema.DriftClassificationMajor,
			Explanation:        "Too many files changed",
			SteeringSuggestion: "Narrow the implementation to the requested scope.",
		},
		ActionTaken: schema.DriftActionPause,
	}); err != nil {
		t.Fatalf("appendDriftRecord(): %v", err)
	}

	var prompts []string
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
		Feedback:   "Focus on the requested endpoint only.",
	}, ExecutorDeps{
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, prompt)
			next := &schema.RunRecord{
				RunID:             "run_drift_resume_next",
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: target.ProviderSessionID,
				Mode:              schema.ModeInspect,
				RuleSet:           target.RuleSet,
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-21T00:02:00Z",
				UpdatedAt:         "2026-03-21T00:02:00Z",
				PromptHash:        "hash_drift_resume_next",
				ContinueOfRunID:   target.RunID,
				MissionPath:       target.MissionPath,
				MissionRunID:      target.MissionRunID,
				PhaseIndex:        target.PhaseIndex,
				PhaseName:         target.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), next); err != nil {
				t.Fatalf("UpsertRun(next): %v", err)
			}
			return next, nil, nil
		},
		ExecuteRunChainWithHook: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, hook RunCompletedHook) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.TurnCount = 1
			final.UpdatedAt = "2026-03-21T00:03:00Z"
			final.EndedAt = "2026-03-21T00:03:00Z"
			final.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				Artifacts: map[string]string{
					"notes.md": "completed notes",
				},
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			if hook != nil {
				paused, err := hook(ctx, s, &final)
				if err != nil {
					return nil, err
				}
				if paused {
					t.Fatal("final drift continuation should not pause again")
				}
			}
			return &final, nil
		},
		RunCommand: func(_ context.Context, _ string, _ string) (string, int, error) {
			return "0", 0, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if resumed.Status != schema.MissionRunCompleted || resumed.Phases[0].RunID != "run_drift_resume_next" {
		t.Fatalf("resumed = %+v", resumed)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "Drift Correction") || !strings.Contains(prompts[0], "Too many files changed") || !strings.Contains(prompts[0], "Focus on the requested endpoint only.") {
		t.Fatalf("drift resume prompt = %+v", prompts)
	}
}

func TestResumeMissionContinuesPausedDriftHonorsMaxRuns(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Continue drifted phase",
		Phases: []schema.Phase{{
			Name:       "implement",
			Prompt:     "Implement",
			Mode:       schema.ModeInspect,
			MaxRuns:    2,
			MaxRunsSet: true,
			Drift:      &schema.DriftPolicy{Enabled: true, EvaluateEveryNTurns: 1, Mode: schema.DriftModeGate, Action: schema.DriftActionPause},
		}},
	}
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_drift_budget",
		WorkspaceID:  workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:  filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:  "hash",
		CurrentPhase: 0,
		Status:       schema.MissionRunPausedDrift,
		DriftSeq:     1,
		Phases: []schema.PhaseStatus{{
			Name:     "implement",
			RunID:    "run_drift_budget",
			Status:   schema.PhaseStatusRunning,
			RunCount: 2,
			MaxRuns:  2,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_drift_budget",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskNeedsInput,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{TaskState: schema.TaskNeedsInput, SummaryMD: "drift", NextAction: "continue"},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := appendDriftRecord(store, missionRun, schema.DriftRecord{Seq: 1, RunID: run.RunID, PhaseIndex: 0, PhaseName: "implement", Result: &schema.DriftResult{Explanation: "scope drift"}}); err != nil {
		t.Fatalf("appendDriftRecord(): %v", err)
	}

	_, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
	}, ExecutorDeps{
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be used once max_runs is exhausted")
			return nil, nil, nil
		},
		ExecuteRunChainWithHook: func(context.Context, *storepkg.Store, *schema.RunRecord, RunCompletedHook) (*schema.RunRecord, error) {
			t.Fatal("ExecuteRunChainWithHook should not be used once max_runs is exhausted")
			return nil, nil
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not run once max_runs is exhausted")
			return nil, nil, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), `phase "implement" retry budget exhausted (2/2)`) {
		t.Fatalf("ResumeMission() error = %v", err)
	}
}

func TestResumeMissionDriftProcessesAcceptedBoundaryBeforeAdvance(t *testing.T) {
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
	manualAccept := false
	m := &schema.Mission{
		Goal: "Resume drift through boundary",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
			{
				Name:                "implement",
				Prompt:              "Implement",
				Mode:                schema.ModeMutate,
				Inputs:              []string{"plan.md"},
				Outputs:             []string{"notes.md"},
				Gate:                schema.PhaseGateConditional,
				GateCommand:         "gate {{artifact_path:plan.md}} {{artifact_path:notes.md}}",
				Savepoint:           true,
				SavepointAutoAccept: &manualAccept,
				Drift: &schema.DriftPolicy{
					Enabled:             true,
					EvaluateEveryNTurns: 1,
					Mode:                schema.DriftModeGate,
					Action:              schema.DriftActionPause,
				},
			},
			{Name: "review", Prompt: "Review", Mode: schema.ModeInspect, Outputs: []string{"review.md"}},
		},
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	runGit(t, workspaceRoot, "init")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	runGit(t, workspaceRoot, "config", "user.email", "orxtr@example.com")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "mission.toml"), []byte("goal = \"resume\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission.toml): %v", err)
	}
	runGit(t, workspaceRoot, "add", "mission.toml")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "init")

	planRun := &schema.RunRecord{
		RunID:         "run_drift_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-25T00:00:00Z",
		UpdatedAt:     "2026-03-25T00:00:00Z",
		EndedAt:       "2026-03-25T00:00:00Z",
		PromptHash:    "hash_drift_plan",
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:  "mr_drift_boundary",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			Artifacts: map[string]string{"plan.md": "phase plan"},
		},
	}
	if err := store.UpsertRun(ctx, planRun); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	planRunArtifactPath := rundir.ArtifactPath(store.RunDir(planRun.WorkspaceID, planRun.RunID), "plan.md")
	if err := os.MkdirAll(filepath.Dir(planRunArtifactPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(plan run artifact): %v", err)
	}
	if err := os.WriteFile(planRunArtifactPath, []byte("phase plan"), 0o600); err != nil {
		t.Fatalf("WriteFile(plan run artifact): %v", err)
	}
	planPath := mission.WorkspaceMissionArtifactPath(workspaceRoot, "mr_drift_boundary", "plan.md")
	if err := os.MkdirAll(filepath.Dir(planPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(plan): %v", err)
	}
	if err := os.WriteFile(planPath, []byte("phase plan"), 0o600); err != nil {
		t.Fatalf("WriteFile(plan): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_drift_boundary",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_drift_boundary",
		Mode:              schema.ModeMutate,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		TurnCount:         1,
		CreatedAt:         "2026-03-25T00:01:00Z",
		UpdatedAt:         "2026-03-25T00:01:00Z",
		EndedAt:           "2026-03-25T00:01:00Z",
		PromptHash:        "hash_drift_boundary",
		MissionPath:       filepath.Join(workspaceRoot, "mission.toml"),
		MissionRunID:      "mr_drift_boundary",
		PhaseIndex:        1,
		PhaseName:         "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "scope drifted",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_drift_boundary",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash",
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        currentBranch(t, workspaceRoot),
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		CurrentPhase:           1,
		Status:                 schema.MissionRunPausedDrift,
		DriftSeq:               1,
		CreatedAt:              "2026-03-25T00:00:00Z",
		UpdatedAt:              "2026-03-25T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "plan", RunID: planRun.RunID, Status: schema.PhaseStatusCompleted, Artifacts: []string{"plan.md"}},
			{Name: "implement", RunID: run.RunID, Status: schema.PhaseStatusRunning},
			{Name: "review", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	manifest := mission.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", planRun.RunID)
	if err := mission.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}
	if err := appendDriftRecord(store, missionRun, schema.DriftRecord{
		Seq:        1,
		TS:         "2026-03-25T00:01:00Z",
		RunID:      run.RunID,
		PhaseIndex: 1,
		PhaseName:  "implement",
		TurnCount:  1,
		Result: &schema.DriftResult{
			DriftScore:         4,
			Classification:     schema.DriftClassificationMajor,
			Explanation:        "Too many files changed",
			SteeringSuggestion: "Narrow the scope.",
		},
		ActionTaken: schema.DriftActionPause,
	}); err != nil {
		t.Fatalf("appendDriftRecord(): %v", err)
	}

	var gateCommands []string
	var prepareRunCalled bool
	resumed, err := ResumeMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
		Feedback:   "Finish only the requested change.",
	}, ExecutorDeps{
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			next := &schema.RunRecord{
				RunID:             "run_drift_boundary_next",
				WorkspaceID:       ws.WorkspaceID,
				WorkspaceRoot:     ws.WorkspaceRoot,
				InvocationCWD:     ws.InvocationCWD,
				Provider:          schema.ProviderCodex,
				ProviderSessionID: target.ProviderSessionID,
				Mode:              schema.ModeMutate,
				RuleSet:           "base",
				RuntimeState:      schema.RuntimeQueued,
				TaskState:         schema.TaskInProgress,
				CreatedAt:         "2026-03-25T00:02:00Z",
				UpdatedAt:         "2026-03-25T00:02:00Z",
				PromptHash:        "hash_drift_boundary_next",
				ContinueOfRunID:   target.RunID,
				MissionPath:       target.MissionPath,
				MissionRunID:      target.MissionRunID,
				PhaseIndex:        target.PhaseIndex,
				PhaseName:         target.PhaseName,
			}
			if err := s.UpsertRun(ctx, next); err != nil {
				t.Fatalf("UpsertRun(next): %v", err)
			}
			return next, nil, nil
		},
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepareRunCalled = true
			return nil, nil, nil
		},
		ExecuteRunChainWithHook: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, hook RunCompletedHook) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.TurnCount = 1
			final.UpdatedAt = "2026-03-25T00:03:00Z"
			final.EndedAt = "2026-03-25T00:03:00Z"
			final.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				Artifacts: map[string]string{"notes.md": "completed notes"},
			}
			notesPath := mission.WorkspaceMissionArtifactPath(run.WorkspaceRoot, run.MissionRunID, "notes.md")
			if err := os.MkdirAll(filepath.Dir(notesPath), 0o700); err != nil {
				t.Fatalf("MkdirAll(notes): %v", err)
			}
			if err := os.WriteFile(notesPath, []byte("completed notes"), 0o600); err != nil {
				t.Fatalf("WriteFile(notes): %v", err)
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			if hook != nil {
				paused, err := hook(ctx, s, &final)
				if err != nil {
					return nil, err
				}
				if paused {
					t.Fatal("completed drift continuation should not pause at drift hook")
				}
			}
			return &final, nil
		},
		RunCommand: func(_ context.Context, _ string, command string) (string, int, error) {
			gateCommands = append(gateCommands, command)
			return "", 0, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 25, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ResumeMission(): %v", err)
	}
	if prepareRunCalled {
		t.Fatal("PrepareRun() should not be called before accepted-boundary savepoint resolves")
	}
	if resumed.Status != schema.MissionRunPausedSavepoint {
		t.Fatalf("resumed.Status = %q, want %q", resumed.Status, schema.MissionRunPausedSavepoint)
	}
	if resumed.CurrentPhase != 1 || resumed.Phases[2].Status != schema.PhaseStatusPending {
		t.Fatalf("resumed phases = %+v", resumed.Phases)
	}
	if len(gateCommands) != 1 {
		t.Fatalf("gateCommands = %v", gateCommands)
	}
	notesPath := mission.WorkspaceMissionArtifactPath(workspaceRoot, resumed.MissionRunID, "notes.md")
	if !strings.Contains(gateCommands[0], planPath) || !strings.Contains(gateCommands[0], notesPath) {
		t.Fatalf("gate command = %q, want paths %q and %q", gateCommands[0], planPath, notesPath)
	}
	records, err := mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(resumed.WorkspaceID, resumed.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].PhaseIndex != 1 {
		t.Fatalf("savepoints = %+v", records)
	}
}

func TestSkipMissionAdvancesAfterFailure(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Skip failed phase",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeInspect},
			{Name: "finalize", Prompt: "Finalize", Mode: schema.ModeInspect},
		},
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  ids.MissionRunID(time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC)),
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash",
		CurrentPhase:  0,
		Status:        schema.MissionRunPausedFailure,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", RunID: "run_fail", Status: schema.PhaseStatusFailed},
			{Name: "finalize", Status: schema.PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	skipped, err := SkipMission(ctx, store, ResumeInput{
		MissionRun: missionRun,
		Mission:    m,
		Workspace:  workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_finalize",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:02:00Z",
				UpdatedAt:     "2026-03-21T00:02:00Z",
				PromptHash:    "hash_finalize",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(finalize): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("SkipMission(): %v", err)
	}
	if skipped.Status != schema.MissionRunCompleted {
		t.Fatalf("skipped.Status = %q", skipped.Status)
	}
	if skipped.Phases[0].Status != schema.PhaseStatusSkipped || skipped.Phases[1].Status != schema.PhaseStatusCompleted {
		t.Fatalf("skipped.Phases = %+v", skipped.Phases)
	}
}

func TestAbortMissionMarksMissionFailed(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_abort",
		WorkspaceID:  "ws_abort",
		Status:       schema.MissionRunPausedApproval,
		CurrentPhase: 0,
		UpdatedAt:    "2026-03-21T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "plan", Status: schema.PhaseStatusCompleted},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	aborted, err := AbortMission(ctx, store, missionRun, ExecutorDeps{
		Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("AbortMission(): %v", err)
	}
	if aborted.Status != schema.MissionRunFailed {
		t.Fatalf("aborted.Status = %q", aborted.Status)
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != schema.MissionRunFailed {
		t.Fatalf("loaded.Status = %q", loaded.Status)
	}
}

func TestAbortMissionAllowsCheckpointAndDriftPauses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status string
	}{
		{name: "checkpoint", status: schema.MissionRunPausedCheckpoint},
		{name: "drift", status: schema.MissionRunPausedDrift},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openPhaseTestStore(t)
			defer func() { _ = store.Close() }()

			ctx := context.Background()
			missionRun := &schema.MissionRun{
				MissionRunID: "mr_abort_" + tc.name,
				WorkspaceID:  "ws_abort_" + tc.name,
				Status:       tc.status,
				CurrentPhase: 0,
				UpdatedAt:    "2026-03-21T00:01:00Z",
				Phases: []schema.PhaseStatus{
					{Name: "implement", Status: schema.PhaseStatusRunning},
				},
			}
			if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
				t.Fatalf("UpsertMissionRun(): %v", err)
			}

			aborted, err := AbortMission(ctx, store, missionRun, ExecutorDeps{
				Now: func() time.Time { return time.Date(2026, 3, 21, 0, 2, 0, 0, time.UTC) },
			})
			if err != nil {
				t.Fatalf("AbortMission(): %v", err)
			}
			if aborted.Status != schema.MissionRunFailed {
				t.Fatalf("aborted.Status = %q", aborted.Status)
			}
			if aborted.Phases[0].Status != schema.PhaseStatusFailed {
				t.Fatalf("aborted.Phases = %+v", aborted.Phases)
			}
		})
	}
}

func TestAbortMissionClearsTransientStateAndPendingSavepoint(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:        "mr_abort_cleanup",
		WorkspaceID:         ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot:       workspaceRoot,
		Status:              schema.MissionRunPausedSavepoint,
		CurrentPhase:        0,
		PendingAction:       "review",
		PendingFeedback:     "follow up",
		TransitionState:     schema.MissionTransitionPhaseHandoffPending,
		TransitionUpdatedAt: "2026-03-25T00:01:00Z",
		UpdatedAt:           "2026-03-25T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
		PendingSavepoint: &schema.PendingSavepointRecord{
			Seq:          1,
			AttemptID:    "sp_mr_abort_cleanup_001",
			MissionRunID: "mr_abort_cleanup",
			PhaseIndex:   0,
			PhaseName:    "implement",
			RunID:        "run_abort_cleanup",
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	pendingPath := rundir.PendingSavepointPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	if err := mission.WritePendingSavepoint(pendingPath, missionRun.PendingSavepoint); err != nil {
		t.Fatalf("WritePendingSavepoint(): %v", err)
	}

	aborted, err := AbortMission(ctx, store, missionRun, ExecutorDeps{
		Now: func() time.Time { return time.Date(2026, 3, 25, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("AbortMission(): %v", err)
	}
	if aborted.Status != schema.MissionRunFailed {
		t.Fatalf("aborted.Status = %q", aborted.Status)
	}
	if aborted.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("aborted.Phases = %+v", aborted.Phases)
	}
	if aborted.PendingAction != "" || aborted.PendingFeedback != "" {
		t.Fatalf("aborted pending state = action:%q feedback:%q", aborted.PendingAction, aborted.PendingFeedback)
	}
	if aborted.TransitionState != "" || aborted.TransitionUpdatedAt != "" {
		t.Fatalf("aborted transition state = %q / %q", aborted.TransitionState, aborted.TransitionUpdatedAt)
	}
	if aborted.PendingSavepoint != nil {
		t.Fatalf("aborted.PendingSavepoint = %+v, want nil", aborted.PendingSavepoint)
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.PendingSavepoint != nil || loaded.PendingAction != "" || loaded.PendingFeedback != "" {
		t.Fatalf("loaded transient state = %+v", loaded)
	}
	if loaded.TransitionState != "" || loaded.TransitionUpdatedAt != "" {
		t.Fatalf("loaded transition state = %q / %q", loaded.TransitionState, loaded.TransitionUpdatedAt)
	}
	pending, err := mission.ReadPendingSavepoint(pendingPath)
	if err != nil {
		t.Fatalf("ReadPendingSavepoint(): %v", err)
	}
	if pending != nil {
		t.Fatalf("pending savepoint file = %+v, want nil", pending)
	}
}

func TestAbortMissionClearsPersistedPendingSavepointWithoutInMemoryState(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:        "mr_abort_cleanup_persisted_only",
		WorkspaceID:         ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot:       workspaceRoot,
		Status:              schema.MissionRunPausedSavepoint,
		CurrentPhase:        0,
		TransitionState:     schema.MissionTransitionPhaseHandoffPending,
		TransitionUpdatedAt: "2026-03-25T00:01:00Z",
		UpdatedAt:           "2026-03-25T00:01:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusCompleted, RunID: "run_abort_cleanup"},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	pendingPath := rundir.PendingSavepointPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	persisted := &schema.PendingSavepointRecord{
		Seq:          1,
		AttemptID:    "sp_mr_abort_cleanup_persisted_only_001",
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
		PhaseName:    "implement",
		RunID:        "run_abort_cleanup",
	}
	if err := mission.WritePendingSavepoint(pendingPath, persisted); err != nil {
		t.Fatalf("WritePendingSavepoint(): %v", err)
	}

	aborted, err := AbortMission(ctx, store, missionRun, ExecutorDeps{
		Now: func() time.Time { return time.Date(2026, 3, 25, 0, 2, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("AbortMission(): %v", err)
	}
	if aborted.Status != schema.MissionRunFailed {
		t.Fatalf("aborted.Status = %q", aborted.Status)
	}
	if aborted.PendingSavepoint != nil {
		t.Fatalf("aborted.PendingSavepoint = %+v, want nil", aborted.PendingSavepoint)
	}
	if aborted.TransitionState != "" || aborted.TransitionUpdatedAt != "" {
		t.Fatalf("aborted transition state = %q / %q", aborted.TransitionState, aborted.TransitionUpdatedAt)
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.PendingSavepoint != nil {
		t.Fatalf("loaded.PendingSavepoint = %+v, want nil", loaded.PendingSavepoint)
	}
	pending, err := mission.ReadPendingSavepoint(pendingPath)
	if err != nil {
		t.Fatalf("ReadPendingSavepoint(): %v", err)
	}
	if pending != nil {
		t.Fatalf("pending savepoint file = %+v, want nil", pending)
	}
}

func TestCompleteMissionRunWithFinalPhasePersistsCompletedSnapshot(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_complete_final_phase",
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		Status:        schema.MissionRunRunning,
		CurrentPhase:  0,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		Phases: []schema.PhaseStatus{{
			Name:   "integrate",
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	completedAt := time.Date(2026, 3, 29, 0, 1, 0, 0, time.UTC)
	completed, err := completeMissionRunWithFinalPhase(ctx, store, missionRun, 0, "run_integrate_final", completedAt, ExecutorDeps{})
	if err != nil {
		t.Fatalf("completeMissionRunWithFinalPhase(): %v", err)
	}
	if completed.Status != schema.MissionRunCompleted {
		t.Fatalf("completed.Status = %q", completed.Status)
	}
	if completed.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("completed.Phases[0].Status = %q", completed.Phases[0].Status)
	}
	if completed.Phases[0].RunID != "run_integrate_final" {
		t.Fatalf("completed.Phases[0].RunID = %q", completed.Phases[0].RunID)
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != schema.MissionRunCompleted {
		t.Fatalf("loaded.Status = %q", loaded.Status)
	}
	if loaded.CompletedAt != schema.NowRFC3339(completedAt) {
		t.Fatalf("loaded.CompletedAt = %q", loaded.CompletedAt)
	}
	if loaded.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("loaded.Phases[0].Status = %q", loaded.Phases[0].Status)
	}
	if loaded.Phases[0].RunID != "run_integrate_final" {
		t.Fatalf("loaded.Phases[0].RunID = %q", loaded.Phases[0].RunID)
	}
}

func TestExecuteMissionResolvesArtifactsAcrossEarlierPhases(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Carry artifacts across multiple phases",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
			{Name: "implement", Prompt: "Implement from {{artifact:plan.md}}", Mode: schema.ModeInspect, Inputs: []string{"plan.md"}, Outputs: []string{"notes.md"}},
			{Name: "review", Prompt: "Review {{artifact:plan.md}}\n\n{{artifact:notes.md}}", Mode: schema.ModeInspect, Inputs: []string{"plan.md", "notes.md"}},
		},
	}

	var prompts []string
	_, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, input.Prompt)
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash_" + input.PhaseName,
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				Artifacts: map[string]string{},
			}
			switch run.PhaseName {
			case "plan":
				final.Result.Artifacts["plan.md"] = "plan artifact"
			case "implement":
				final.Result.Artifacts["notes.md"] = "notes artifact"
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if len(prompts) != 3 {
		t.Fatalf("prompts = %d", len(prompts))
	}
	if !strings.Contains(prompts[2], "plan artifact") || !strings.Contains(prompts[2], "notes artifact") {
		t.Fatalf("review prompt missing earlier artifacts:\n%s", prompts[2])
	}
}

func TestExecuteMissionConditionalGateResolvesInputAndOutputArtifacts(t *testing.T) {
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
	m := &schema.Mission{
		Goal: "Resolve gate artifacts",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
			{
				Name:        "implement",
				Prompt:      "Implement",
				Mode:        schema.ModeMutate,
				Inputs:      []string{"plan.md"},
				Outputs:     []string{"notes.md"},
				Gate:        schema.PhaseGateConditional,
				GateCommand: "gate {{artifact_path:plan.md}} {{artifact_path:notes.md}}",
			},
		},
	}

	var gateCommands []string
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:     m,
		MissionPath: filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash: "hash",
		Workspace:   workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_" + input.PhaseName,
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          input.Mode,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-25T00:00:00Z",
				UpdatedAt:     "2026-03-25T00:00:00Z",
				PromptHash:    "hash_" + input.PhaseName,
				MissionPath:   input.MissionPath,
				MissionRunID:  input.MissionRunID,
				PhaseIndex:    input.PhaseIndex,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskDone
			final.EndedAt = "2026-03-25T00:01:00Z"
			final.UpdatedAt = final.EndedAt
			final.Result = &schema.ProviderResult{TaskState: schema.TaskDone}
			switch run.PhaseName {
			case "plan":
				final.Result.Artifacts = map[string]string{"plan.md": "phase plan"}
			case "implement":
				notesPath := mission.WorkspaceMissionArtifactPath(run.WorkspaceRoot, run.MissionRunID, "notes.md")
				if err := os.MkdirAll(filepath.Dir(notesPath), 0o700); err != nil {
					t.Fatalf("MkdirAll(notes): %v", err)
				}
				if err := os.WriteFile(notesPath, []byte("implementation notes"), 0o600); err != nil {
					t.Fatalf("WriteFile(notes): %v", err)
				}
				final.Result.Artifacts = map[string]string{"notes.md": "implementation notes"}
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		RunCommand: func(_ context.Context, _ string, command string) (string, int, error) {
			gateCommands = append(gateCommands, command)
			return "", 0, nil
		},
		Now:             func() time.Time { return time.Date(2026, 3, 25, 0, 0, 0, 0, time.UTC) },
		NewMissionRunID: ids.MissionRunID,
		ProviderModel:   func(schema.Config, string) string { return "gpt-5.4" },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if len(gateCommands) != 1 {
		t.Fatalf("gateCommands = %v", gateCommands)
	}
	planPath := mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, "plan.md")
	notesPath := mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, "notes.md")
	if !strings.Contains(gateCommands[0], planPath) || !strings.Contains(gateCommands[0], notesPath) {
		t.Fatalf("gate command = %q, want paths %q and %q", gateCommands[0], planPath, notesPath)
	}
}

func TestExecuteMissionPausesForPhaseFailure(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal: "Failure pause",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement", Mode: schema.ModeMutate},
		},
	}

	missionRun, err := ExecuteMission(context.Background(), store, ExecuteInput{
		Mission:   m,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_fail",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeMutate,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     "2026-03-21T00:00:00Z",
				UpdatedAt:     "2026-03-21T00:00:00Z",
				PromptHash:    "hash",
				MissionRunID:  input.MissionRunID,
				PhaseName:     input.PhaseName,
			}
			if err := s.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(): %v", err)
			}
			return run, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			final.RuntimeState = schema.RuntimeCompleted
			final.TaskState = schema.TaskNeedsInput
			final.Result = &schema.ProviderResult{
				TaskState:  schema.TaskNeedsInput,
				SummaryMD:  "Need a decision",
				NextAction: "ask user",
				Questions:  []string{"Which path?"},
				Warnings:   []string{},
			}
			if err := s.UpsertRun(context.Background(), &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q", missionRun.Status)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusFailed {
		t.Fatalf("missionRun.Phases = %+v", missionRun.Phases)
	}
}

func TestExecuteMissionAutoRetriesPhaseFailureFromFailureTriage(t *testing.T) {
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
	cfg := schema.Config{
		DefaultProvider: schema.ProviderCodex,
		Evaluator: schema.EvaluatorConfig{
			Enabled:       true,
			Provider:      schema.ProviderCodex,
			FailureTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}
	m := &schema.Mission{
		Goal: "Auto retry recoverable phase failure",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the feature",
			Mode:    schema.ModeMutate,
			Outputs: []string{"summary.md"},
		}},
	}

	var prompts []string
	missionRun, err := ExecuteMission(ctx, store, ExecuteInput{
		Mission:   m,
		Config:    cfg,
		Workspace: workspace,
	}, ExecutorDeps{
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:               "run_phase_fail",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            schema.ProviderCodex,
				ProviderSessionID:   "session_phase_fail",
				Mode:                schema.ModeMutate,
				RuleSet:             "base",
				AutoContinue:        true,
				AutoContinueLimit:   2,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           "2026-03-21T00:00:00Z",
				UpdatedAt:           "2026-03-21T00:00:00Z",
				PromptHash:          "hash_phase_fail",
				OriginalPrompt:      "Implement the feature and write summary.md",
				MissionRunID:        input.MissionRunID,
				PhaseIndex:          input.PhaseIndex,
				PhaseName:           input.PhaseName,
				RunTimeoutSeconds:   90,
				SourceWorkspaceRoot: ws.WorkspaceRoot,
			}
			if err := s.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(initial): %v", err)
			}
			return run, nil, nil
		},
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			prompts = append(prompts, prompt)
			retry := &schema.RunRecord{
				RunID:               "run_phase_retry",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            schema.ProviderCodex,
				ProviderSessionID:   target.ProviderSessionID,
				Mode:                schema.ModeMutate,
				RuleSet:             "base",
				AutoContinue:        true,
				AutoContinueLimit:   2,
				AutoContinueAttempt: 1,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           "2026-03-21T00:01:00Z",
				UpdatedAt:           "2026-03-21T00:01:00Z",
				PromptHash:          "hash_phase_retry",
				OriginalPrompt:      target.OriginalPrompt,
				MissionRunID:        target.MissionRunID,
				PhaseIndex:          target.PhaseIndex,
				PhaseName:           target.PhaseName,
			}
			if err := s.UpsertRun(ctx, retry); err != nil {
				t.Fatalf("UpsertRun(retry): %v", err)
			}
			return retry, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			final := *run
			switch run.RunID {
			case "run_phase_fail":
				final.RuntimeState = schema.RuntimeFailed
				final.TaskState = schema.TaskRetryable
				final.ErrorMessage = "provider crashed after partial progress"
				final.ChangedPaths = []string{"internal/feature/handler.go"}
				final.Result = &schema.ProviderResult{
					TaskState:  schema.TaskRetryable,
					SummaryMD:  "partial work was written before the provider crashed",
					NextAction: "resume",
				}
			case "run_phase_retry":
				final.RuntimeState = schema.RuntimeCompleted
				final.TaskState = schema.TaskDone
				final.Result = &schema.ProviderResult{
					TaskState: schema.TaskDone,
					SummaryMD: "feature finished after automatic retry",
					Artifacts: map[string]string{"summary.md": "done"},
				}
			default:
				t.Fatalf("unexpected run id %q", run.RunID)
			}
			if err := s.UpsertRun(ctx, &final); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return &final, nil
		},
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			return fakeFailureTriageAssessor{result: &evaluator.FailureTriageCallResult{
				Assessment: &evaluator.FailureTriageResult{
					FailureType: "recoverable",
					Diagnosis:   "the provider crash looks transient and should be retried",
					Response:    "retry",
					RetryHint:   "continue from the current workspace state",
					Confidence:  0.88,
				},
			}}, nil
		},
		NewMissionRunID: ids.MissionRunID,
		Now:             func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExecuteMission(): %v", err)
	}
	if missionRun.Status != schema.MissionRunCompleted {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunCompleted)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusCompleted)
	}
	if missionRun.Phases[0].RunID != "run_phase_retry" {
		t.Fatalf("phase run id = %q, want run_phase_retry", missionRun.Phases[0].RunID)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "automatic retry") {
		t.Fatalf("retry prompts = %v", prompts)
	}

	parent, err := store.GetRun(ctx, "run_phase_fail")
	if err != nil {
		t.Fatalf("GetRun(parent): %v", err)
	}
	if parent.ContinuedByRunID != "run_phase_retry" {
		t.Fatalf("ContinuedByRunID = %q, want run_phase_retry", parent.ContinuedByRunID)
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(parent).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2 (%+v)", len(decisions), decisions)
	}
	if decisions[0].Type != "failure_triage_assessment" || decisions[0].Response != "retry" {
		t.Fatalf("assessment = %+v", decisions[0])
	}
	if decisions[1].Type != "failure_triage_routing" || decisions[1].Response != "retry_scheduled" {
		t.Fatalf("routing = %+v", decisions[1])
	}
}

func TestReviewMissionVerificationUsesMissionDefaultEvaluator(t *testing.T) {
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

	currentRun := &schema.RunRecord{
		RunID:         "run_verify_default_eval",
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
		MissionRunID:  "mr_verify_default_eval",
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implementation complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, currentRun); err != nil {
		t.Fatalf("UpsertRun(currentRun): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_verify_default_eval",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  currentRun.RunID,
			Status: schema.PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	cfg := configx.Default()
	m := &schema.Mission{
		Goal: "Ship a small endpoint",
		Phases: []schema.Phase{
			{Name: "implement", Prompt: "Implement the endpoint", Provider: schema.ProviderClaude, Mode: schema.ModeInspect},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test ./...", FailureAction: schema.GateFailureRetry},
		},
	}

	var captured schema.Config
	finalRun, paused, err := reviewMissionVerification(ctx, store, missionRun, currentRun, m, cfg, workspace, ExecutorDeps{
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			return []mission.GateResult{
				{Name: "test", Command: "go test ./...", Passed: false, ExitCode: 1, FailureAction: schema.GateFailureRetry, Output: "flaky failure"},
			}, nil
		},
		NewGateTriageEvaluator: func(got schema.Config) (gateTriageAssessor, error) {
			captured = got
			return fakePhaseGateTriageAssessor{
				gateFn: func(_ context.Context, input evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
					if input.PhaseName != "implement" {
						t.Fatalf("gate triage input = %+v", input)
					}
					return &evaluator.GateTriageCallResult{
						Triage: &evaluator.GateTriageResult{
							Gates: []evaluator.GateTriageAssessment{{
								Name:              "test",
								FailureType:       "flaky",
								Diagnosis:         "Transient test instability",
								RecommendedAction: schema.GateFailureIgnore,
								Confidence:        0.9,
							}},
						},
						Meta: evaluator.EvalMeta{Model: "claude-default"},
					}, nil
				},
			}, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("reviewMissionVerification(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != currentRun.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, currentRun.RunID)
	}
	if !captured.Evaluator.Enabled || captured.Evaluator.Provider != schema.ProviderClaude {
		t.Fatalf("captured.Evaluator = %#v", captured.Evaluator)
	}
}

func TestReviewMissionVerificationResolvesArtifactPathAtGateExecution(t *testing.T) {
	ctx := context.Background()
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_gate_templates",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	currentRun := &schema.RunRecord{
		RunID:         "run_gate_templates",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, currentRun); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_gate_templates",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:      "review",
			RunID:     currentRun.RunID,
			Status:    schema.PhaseStatusCompleted,
			Artifacts: []string{"review.md"},
		}},
	}

	runtimeArtifact := mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, "review.md")
	if err := os.MkdirAll(filepath.Dir(runtimeArtifact), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime artifact): %v", err)
	}
	if err := os.WriteFile(runtimeArtifact, []byte("review\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtime artifact): %v", err)
	}

	m := &schema.Mission{
		Goal: "Verify review output",
		Phases: []schema.Phase{
			{Name: "review", Prompt: "Review", Outputs: []string{"review.md"}, Mode: schema.ModeInspect},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "artifact-check", Command: "test -s '{{artifact_path:review.md}}'"},
		},
	}

	expectedCommand := "test -s '" + runtimeArtifact + "'"
	finalRun, paused, err := reviewMissionVerification(ctx, store, missionRun, currentRun, m, configx.Default(), workspace, ExecutorDeps{
		RunCommand: func(_ context.Context, dir, command string) (string, int, error) {
			if dir != workspaceRoot {
				t.Fatalf("dir = %q, want %q", dir, workspaceRoot)
			}
			if command != expectedCommand {
				t.Fatalf("command = %q, want %q", command, expectedCommand)
			}
			return "", 0, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("reviewMissionVerification(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != currentRun.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, currentRun.RunID)
	}
}

func TestReviewMissionVerificationResolvesArtifactPathForSparseHistoricalPhaseArtifacts(t *testing.T) {
	ctx := context.Background()
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_gate_templates_sparse",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	currentRun := &schema.RunRecord{
		RunID:         "run_gate_templates_sparse",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, currentRun); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_gate_templates_sparse",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{{
			Name:   "review",
			RunID:  currentRun.RunID,
			Status: schema.PhaseStatusCompleted,
		}},
	}

	runtimeArtifact := mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, "review.md")
	if err := os.MkdirAll(filepath.Dir(runtimeArtifact), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime artifact): %v", err)
	}
	if err := os.WriteFile(runtimeArtifact, []byte("review\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtime artifact): %v", err)
	}

	m := &schema.Mission{
		Goal: "Verify sparse review output",
		Phases: []schema.Phase{
			{Name: "review", Prompt: "Review", Outputs: []string{"review.md"}, Mode: schema.ModeInspect},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "artifact-check", Command: "test -s '{{artifact_path:review.md}}'"},
		},
	}

	expectedCommand := "test -s '" + runtimeArtifact + "'"
	finalRun, paused, err := reviewMissionVerification(ctx, store, missionRun, currentRun, m, configx.Default(), workspace, ExecutorDeps{
		RunCommand: func(_ context.Context, dir, command string) (string, int, error) {
			if dir != workspaceRoot {
				t.Fatalf("dir = %q, want %q", dir, workspaceRoot)
			}
			if command != expectedCommand {
				t.Fatalf("command = %q, want %q", command, expectedCommand)
			}
			return "", 0, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("reviewMissionVerification(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != currentRun.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, currentRun.RunID)
	}
}

func TestReviewMissionVerificationUsesCurrentPhaseBoundaryArtifacts(t *testing.T) {
	ctx := context.Background()
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_gate_templates_boundary",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	currentRun := &schema.RunRecord{
		RunID:         "run_gate_templates_boundary",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
	}
	if err := store.UpsertRun(ctx, currentRun); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_gate_templates_boundary",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "review", RunID: currentRun.RunID, Status: schema.PhaseStatusCompleted},
			{Name: "future", Status: schema.PhaseStatusPending},
		},
	}

	runtimeArtifact := mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, "review.md")
	if err := os.MkdirAll(filepath.Dir(runtimeArtifact), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime artifact): %v", err)
	}
	if err := os.WriteFile(runtimeArtifact, []byte("review\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtime artifact): %v", err)
	}

	m := &schema.Mission{
		Goal: "Verify current phase output",
		Phases: []schema.Phase{
			{Name: "review", Prompt: "Review", Outputs: []string{"review.md"}, Mode: schema.ModeInspect},
			{Name: "future", Prompt: "Future", Outputs: []string{"future.md"}, Mode: schema.ModeInspect},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "artifact-check", Command: "test -s '{{artifact_path:review.md}}'"},
		},
	}

	finalRun, paused, err := reviewPhaseVerification(ctx, store, missionRun, currentRun, m, 0, configx.Default(), workspace, ExecutorDeps{
		RunCommand: func(_ context.Context, dir, command string) (string, int, error) {
			if strings.Contains(command, "future.md") {
				t.Fatalf("command unexpectedly referenced future artifact: %q", command)
			}
			if !strings.Contains(command, runtimeArtifact) {
				t.Fatalf("command = %q, want runtime artifact %q", command, runtimeArtifact)
			}
			return "", 0, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 22, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("reviewPhaseVerification(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != currentRun.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, currentRun.RunID)
	}
	if missionRun.Phases[0].VerificationStatus != "passed" || len(missionRun.Phases[0].VerificationResults) != 1 {
		t.Fatalf("phase verification = %+v", missionRun.Phases[0])
	}
	if len(missionRun.Phases[1].VerificationResults) != 0 {
		t.Fatalf("future phase verification should be empty: %+v", missionRun.Phases[1])
	}
}

func openPhaseTestStore(t *testing.T) *storepkg.Store {
	t.Helper()
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	return store
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func currentBranch(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "symbolic-ref", "--quiet", "--short", "HEAD")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git current branch failed: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

type phaseCompletionAssessorFunc func(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error)

func (fn phaseCompletionAssessorFunc) PhaseCompletionAssessment(ctx context.Context, input evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
	return fn(ctx, input)
}

type fakePhaseGateTriageAssessor struct {
	gateFn func(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error)
}

func (f fakePhaseGateTriageAssessor) GateFailureTriage(ctx context.Context, input evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
	return f.gateFn(ctx, input)
}
