package phase

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type finalizeNoopLock struct{}

func (finalizeNoopLock) WritePID(int) error { return nil }
func (finalizeNoopLock) Close() error       { return nil }

func openFinalizeTestStore(t *testing.T, now time.Time) *storepkg.Store {
	t.Helper()
	writeFileAtomic := func(path string, data []byte, perm os.FileMode) error {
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
	s, err := storepkg.Open(t.TempDir(), storepkg.Dependencies{
		EnsureDir:       os.MkdirAll,
		FileExists:      func(path string) bool { _, err := os.Stat(path); return err == nil },
		ReadDir:         os.ReadDir,
		RemoveAll:       os.RemoveAll,
		WriteFileAtomic: writeFileAtomic,
		WriteJSONAtomic: writeJSONAtomic,
		ReadJSON:        readJSON,
		WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
			return writeJSONAtomic(path, snapshot, 0o600)
		},
		AcquireLock:         func(string) (storepkg.Lock, error) { return finalizeNoopLock{}, nil },
		AcquireLockBlocking: func(string) (storepkg.Lock, error) { return finalizeNoopLock{}, nil },
		PID:                 func() int { return 1234 },
		Now:                 func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	return s
}

func TestFinalizePhaseRunResolvesContinuationLeaf(t *testing.T) {
	now := time.Date(2026, 4, 1, 16, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_finalize_leaf", WorkspaceRoot: "/tmp/ws_finalize_leaf"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	parent := &schema.RunRecord{
		RunID:            "run_parent",
		WorkspaceID:      workspace.WorkspaceID,
		WorkspaceRoot:    workspace.WorkspaceRoot,
		Provider:         schema.ProviderCodex,
		Mode:             schema.ModeInspect,
		RuntimeState:     schema.RuntimeCompleted,
		TaskState:        schema.TaskNeedsInput,
		ContinuedByRunID: "run_child",
		CreatedAt:        schema.NowRFC3339(now),
		UpdatedAt:        schema.NowRFC3339(now),
		EndedAt:          schema.NowRFC3339(now),
	}
	child := &schema.RunRecord{
		RunID:           "run_child",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		Provider:        schema.ProviderCodex,
		Mode:            schema.ModeInspect,
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskDone,
		ContinueOfRunID: parent.RunID,
		CreatedAt:       schema.NowRFC3339(now.Add(10 * time.Second)),
		UpdatedAt:       schema.NowRFC3339(now.Add(10 * time.Second)),
		EndedAt:         schema.NowRFC3339(now.Add(10 * time.Second)),
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "phase complete",
		},
	}
	if err := store.UpsertRun(ctx, parent); err != nil {
		t.Fatalf("UpsertRun(parent): %v", err)
	}
	if err := store.UpsertRun(ctx, child); err != nil {
		t.Fatalf("UpsertRun(child): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_finalize_leaf",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "theme",
			RunID:  parent.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, parent, &schema.Mission{
		Goal:   "Finalize continuation leaf",
		Phases: []schema.Phase{{Name: "theme"}},
	}, schema.Phase{Name: "theme", Mode: schema.ModeInspect}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time {
		return now.Add(20 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != child.RunID {
		t.Fatalf("final run id = %q, want %q", finalRun.RunID, child.RunID)
	}
	if missionRun.Phases[0].RunID != child.RunID {
		t.Fatalf("phase run id = %q, want %q", missionRun.Phases[0].RunID, child.RunID)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusCompleted)
	}
}

func TestIsTerminalMissionStatusIncludesPausedStates(t *testing.T) {
	for _, status := range []string{
		schema.MissionRunCompleted,
		schema.MissionRunFailed,
		schema.MissionRunPausedFailure,
		schema.MissionRunPausedCheckpoint,
		schema.MissionRunPausedQuota,
		schema.MissionRunPausedSavepoint,
		schema.MissionRunPausedDrift,
	} {
		if !isTerminalMissionStatus(status) {
			t.Fatalf("isTerminalMissionStatus(%q) = false, want true", status)
		}
	}
	if isTerminalMissionStatus(schema.MissionRunRunning) {
		t.Fatalf("isTerminalMissionStatus(%q) = true, want false", schema.MissionRunRunning)
	}
}

func TestPersistMissionRunStateMaterializesReportForPausedMission(t *testing.T) {
	now := time.Date(2026, 4, 3, 2, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_paused_materialize",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_paused_materialize",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_paused_materialize",
		Status:                 schema.MissionRunPausedCheckpoint,
		CreatedAt:              schema.NowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:              schema.NowRFC3339(now),
	}

	calls := 0
	if err := persistMissionRunState(ctx, store, missionRun, ExecutorDeps{
		MaterializeMissionReport: func(_ context.Context, _ *storepkg.Store, got *schema.MissionRun) error {
			calls++
			if got == nil || got.MissionRunID != missionRun.MissionRunID {
				t.Fatalf("MaterializeMissionReport() missionRun = %+v", got)
			}
			return nil
		},
	}); err != nil {
		t.Fatalf("persistMissionRunState(): %v", err)
	}
	if calls != 1 {
		t.Fatalf("MaterializeMissionReport calls = %d, want 1", calls)
	}
}

func TestFinalizePhaseRunCapturesArtifactsBeforePause(t *testing.T) {
	now := time.Date(2026, 4, 1, 17, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_pause",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_pause",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		EndedAt:       schema.NowRFC3339(now),
		Result: &schema.ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "phase complete",
			Artifacts: map[string]string{
				"plan.md": "# Plan\n",
			},
		},
		MissionRunID: "mr_finalize_pause",
		PhaseIndex:   0,
		PhaseName:    "plan",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_finalize_pause",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	cfg := schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}
	deps := ExecutorDeps{
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return fakePhaseCompletionAssessor{result: &evaluator.PhaseCompletionCallResult{
				Assessment: &evaluator.PhaseCompletionResult{
					Proceed:        false,
					Recommendation: "need review",
					Quality: evaluator.QualityAssessment{
						Rating: "insufficient",
					},
					Confidence: 0.8,
				},
				Meta: evaluator.EvalMeta{Model: "codex-default"},
			}}, nil
		},
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Review plan",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write plan", Outputs: []string{"plan.md"}},
			{Name: "next"},
		},
	}, schema.Phase{Name: "plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}}, 0, cfg, workspace, deps, func() time.Time {
		return now.Add(30 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("final run id = %q, want %q", finalRun.RunID, run.RunID)
	}
	if missionRun.Status != schema.MissionRunPausedFailure {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedFailure)
	}
	if len(missionRun.Phases[0].Artifacts) != 1 || missionRun.Phases[0].Artifacts[0] != "plan.md" {
		t.Fatalf("phase artifacts = %#v", missionRun.Phases[0].Artifacts)
	}
	runArtifactPath := filepath.Join(store.PathsForRun(run).ArtifactsDir, "plan.md")
	if data, err := os.ReadFile(runArtifactPath); err != nil || string(data) != "# Plan\n" {
		t.Fatalf("run artifact = %q, %v", string(data), err)
	}
	runtimeArtifactPath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, "plan.md")
	if data, err := os.ReadFile(runtimeArtifactPath); err != nil || string(data) != "# Plan\n" {
		t.Fatalf("runtime artifact = %q, %v", string(data), err)
	}
	wantObserved := filepath.ToSlash(filepath.Join(".orxtr", "runtime", "missions", missionRun.MissionRunID, "artifacts", "plan.md"))
	if len(finalRun.ModifiedByRun) != 1 || finalRun.ModifiedByRun[0] != wantObserved {
		t.Fatalf("finalRun.ModifiedByRun = %#v, want %q", finalRun.ModifiedByRun, wantObserved)
	}
}

func TestFinalizePhaseRunPausesWhenDeclaredOutputsMissing(t *testing.T) {
	now := time.Date(2026, 4, 1, 18, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_missing_output",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_missing_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		EndedAt:       schema.NowRFC3339(now),
		ChangedPaths:  []string{"cmd/todo/main.go"},
		MissionRunID:  "mr_finalize_missing_output",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the command",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_finalize_missing_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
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
		return now.Add(30 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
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
	if len(missionRun.Phases[0].Artifacts) != 0 {
		t.Fatalf("missionRun.Phases[0].Artifacts = %#v, want none", missionRun.Phases[0].Artifacts)
	}
}

func TestFinalizePhaseRunIgnoresStaleWorkspaceArtifactsFromEarlierAttempts(t *testing.T) {
	now := time.Date(2026, 4, 1, 19, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_stale_output",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	stalePath := missionpkg.WorkspaceArtifactPath(workspaceRoot, "implementation.md")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(stale artifact dir): %v", err)
	}
	if err := os.WriteFile(stalePath, []byte("# previous attempt\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale artifact): %v", err)
	}
	staleTime := now.Add(-2 * time.Hour)
	if err := os.Chtimes(stalePath, staleTime, staleTime); err != nil {
		t.Fatalf("Chtimes(stale artifact): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_stale_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		EndedAt:       schema.NowRFC3339(now),
		ChangedPaths:  []string{"cmd/todo/main.go"},
		MissionRunID:  "mr_finalize_stale_output",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the command",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_finalize_stale_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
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
		return now.Add(30 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.ErrorMessage != `phase "implement" is missing declared outputs: implementation.md` {
		t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
	}
	if len(missionRun.Phases[0].Artifacts) != 0 {
		t.Fatalf("missionRun.Phases[0].Artifacts = %#v, want none", missionRun.Phases[0].Artifacts)
	}
}

func TestFinalizePhaseRunIgnoresFreshLegacyWorkspaceArtifactsForManifestBackedRuns(t *testing.T) {
	now := time.Date(2026, 4, 1, 19, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_manifest_output",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	stalePath := missionpkg.WorkspaceArtifactPath(workspaceRoot, "implementation.md")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(stale artifact dir): %v", err)
	}
	if err := os.WriteFile(stalePath, []byte("# foreign attempt\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale artifact): %v", err)
	}
	freshTime := now.Add(2 * time.Minute)
	if err := os.Chtimes(stalePath, freshTime, freshTime); err != nil {
		t.Fatalf("Chtimes(stale artifact): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_manifest_output",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		EndedAt:       schema.NowRFC3339(now),
		ChangedPaths:  []string{"cmd/todo/main.go"},
		MissionRunID:  "mr_finalize_manifest_output",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the command",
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
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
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

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the CLI",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the command",
			Mode:    schema.ModeMutate,
			Outputs: []string{"implementation.md"},
		}},
	}, schema.Phase{
		Name:    "implement",
		Prompt:  "Implement the command",
		Mode:    schema.ModeMutate,
		Outputs: []string{"implementation.md"},
	}, 0, schema.Config{}, workspace, ExecutorDeps{}, func() time.Time { return now.Add(3 * time.Minute) })
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	if finalRun.ErrorMessage != `phase "implement" is missing declared outputs: implementation.md` {
		t.Fatalf("finalRun.ErrorMessage = %q", finalRun.ErrorMessage)
	}
}

func TestPersistMissionArtifactManifestTracksLatestProducerWithoutRemovingOlderRunCopies(t *testing.T) {
	store := openFinalizeTestStore(t, time.Date(2026, 4, 1, 20, 0, 0, 0, time.UTC))
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_manifest",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_finalize_manifest",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Status:        schema.MissionRunRunning,
		Phases:        []schema.PhaseStatus{{Name: "plan", Status: schema.PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run1 := &schema.RunRecord{RunID: "run_plan_1", WorkspaceID: workspace.WorkspaceID, WorkspaceRoot: workspace.WorkspaceRoot}
	run2 := &schema.RunRecord{RunID: "run_plan_2", WorkspaceID: workspace.WorkspaceID, WorkspaceRoot: workspace.WorkspaceRoot}
	if _, err := missionpkg.WriteRunArtifact(store, run1, "plan.md", []byte("v1"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(run1): %v", err)
	}
	if _, err := missionpkg.WriteRunArtifact(store, run2, "plan.md", []byte("v2"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(run2): %v", err)
	}

	if err := persistMissionArtifactManifest(store, missionRun, run1.RunID, []string{"plan.md"}, ExecutorDeps{}); err != nil {
		t.Fatalf("persistMissionArtifactManifest(run1): %v", err)
	}
	if err := persistMissionArtifactManifest(store, missionRun, run2.RunID, []string{"plan.md"}, ExecutorDeps{}); err != nil {
		t.Fatalf("persistMissionArtifactManifest(run2): %v", err)
	}

	manifest, err := missionpkg.ReadArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadArtifactManifest(): %v", err)
	}
	if got := manifest.RunIDFor("plan.md"); got != run2.RunID {
		t.Fatalf("manifest run id = %q, want %q", got, run2.RunID)
	}
	if data, err := os.ReadFile(rundir.ArtifactPath(store.RunDir(workspace.WorkspaceID, run1.RunID), "plan.md")); err != nil || string(data) != "v1" {
		t.Fatalf("run1 artifact = %q / %v", string(data), err)
	}
	if data, err := os.ReadFile(rundir.ArtifactPath(store.RunDir(workspace.WorkspaceID, run2.RunID), "plan.md")); err != nil || string(data) != "v2" {
		t.Fatalf("run2 artifact = %q / %v", string(data), err)
	}
}

func TestFinalizePhaseRunSchedulesFailureTriageRetry(t *testing.T) {
	now := time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_failure_triage",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_failure_triage",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.InvocationCWD,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_failure_triage",
		Mode:              schema.ModeMutate,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeFailed,
		TaskState:         schema.TaskRetryable,
		ErrorCode:         "E_PROVIDER",
		ErrorMessage:      "provider crashed after writing partial changes",
		ChangedPaths:      []string{"internal/api/handler.go"},
		MissionRunID:      "mr_finalize_failure_triage",
		PhaseIndex:        0,
		PhaseName:         "implement",
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		EndedAt:           schema.NowRFC3339(now),
		OriginalPrompt:    "Implement the handler and summarize the changes",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskRetryable,
			SummaryMD:  "implemented most of the handler before the provider died",
			NextAction: "resume from current files",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	if err := os.WriteFile(store.PathsForRun(run).StderrLog, []byte("panic: upstream transport disconnected\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stderr): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	cfg := schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:       true,
			Provider:      schema.ProviderCodex,
			FailureTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}
	deps := ExecutorDeps{
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			if !strings.Contains(prompt, "automatic retry") || !strings.Contains(prompt, "Original Request") {
				t.Fatalf("retry prompt = %q", prompt)
			}
			next := &schema.RunRecord{
				RunID:               "run_failure_triage_retry",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            schema.ProviderCodex,
				ProviderSessionID:   target.ProviderSessionID,
				Mode:                schema.ModeMutate,
				AutoContinue:        true,
				AutoContinueLimit:   2,
				AutoContinueAttempt: 1,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           schema.NowRFC3339(now.Add(5 * time.Second)),
				StartedAt:           schema.NowRFC3339(now.Add(6 * time.Second)),
				UpdatedAt:           schema.NowRFC3339(now.Add(5 * time.Second)),
				MissionRunID:        target.MissionRunID,
				PhaseIndex:          target.PhaseIndex,
				PhaseName:           target.PhaseName,
				OriginalPrompt:      target.OriginalPrompt,
			}
			if err := s.UpsertRun(ctx, next); err != nil {
				t.Fatalf("UpsertRun(next): %v", err)
			}
			return next, []string{"scheduled retry"}, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, retry *schema.RunRecord) (*schema.RunRecord, error) {
			completed := *retry
			exitZero := 0
			completed.RuntimeState = schema.RuntimeCompleted
			completed.TaskState = schema.TaskDone
			completed.UpdatedAt = schema.NowRFC3339(now.Add(12 * time.Second))
			completed.EndedAt = schema.NowRFC3339(now.Add(12 * time.Second))
			completed.ExitCode = &exitZero
			completed.TurnCount = 2
			completed.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				SummaryMD: "handler finished on retry",
				Artifacts: map[string]string{"summary.md": "retry summary"},
			}
			if err := s.UpsertRun(ctx, &completed); err != nil {
				t.Fatalf("UpsertRun(completed): %v", err)
			}
			return &completed, nil
		},
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			return fakeFailureTriageAssessor{result: &evaluator.FailureTriageCallResult{
				Assessment: &evaluator.FailureTriageResult{
					FailureType: "recoverable",
					Diagnosis:   "provider process likely died after partial work was written",
					Response:    "retry",
					RetryHint:   "inspect modified files before rerunning verification",
					Confidence:  0.82,
				},
				Meta: evaluator.EvalMeta{
					Model:   "gpt-5.4-mini",
					Latency: 2 * time.Second,
				},
			}}, nil
		},
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
		Goal: "Implement the handler",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "Implement the handler",
			Mode:    schema.ModeMutate,
			Outputs: []string{"summary.md"},
		}},
	}, schema.Phase{Name: "implement", Mode: schema.ModeMutate, Outputs: []string{"summary.md"}}, 0, cfg, workspace, deps, func() time.Time {
		return now.Add(10 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != "run_failure_triage_retry" {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, "run_failure_triage_retry")
	}
	if missionRun.Status != schema.MissionRunRunning {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunRunning)
	}
	if missionRun.Phases[0].Status != schema.PhaseStatusCompleted {
		t.Fatalf("phase status = %q, want %q", missionRun.Phases[0].Status, schema.PhaseStatusCompleted)
	}
	if missionRun.Phases[0].RunID != finalRun.RunID {
		t.Fatalf("phase run id = %q, want %q", missionRun.Phases[0].RunID, finalRun.RunID)
	}
	if missionRun.Phases[0].StartedAt == "" || missionRun.Phases[0].EndedAt == "" || missionRun.Phases[0].DurationMS <= 0 {
		t.Fatalf("phase timing = %+v", missionRun.Phases[0])
	}
	if missionRun.Phases[0].TurnCount != 2 {
		t.Fatalf("phase turn count = %d, want 2", missionRun.Phases[0].TurnCount)
	}
	if missionRun.Phases[0].ExitCode == nil || *missionRun.Phases[0].ExitCode != 0 {
		t.Fatalf("phase exit code = %#v", missionRun.Phases[0].ExitCode)
	}
	reloadedRun, err := store.GetRun(ctx, run.RunID)
	if err != nil {
		t.Fatalf("GetRun(parent): %v", err)
	}
	if reloadedRun.ContinuedByRunID != finalRun.RunID {
		t.Fatalf("ContinuedByRunID = %q, want %q", reloadedRun.ContinuedByRunID, finalRun.RunID)
	}
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2 (%+v)", len(decisions), decisions)
	}
	assessment := decisions[0]
	if assessment.Type != "failure_triage_assessment" || assessment.PolicyRef != "evaluator.failure_triage" || assessment.Response != "retry" {
		t.Fatalf("assessment = %+v", assessment)
	}
	if assessment.EvaluatorModel != "gpt-5.4-mini" || assessment.Confidence != 0.82 {
		t.Fatalf("assessment = %+v", assessment)
	}
	if !strings.Contains(string(assessment.Assessment), `"failure_type":"recoverable"`) {
		t.Fatalf("assessment.Assessment = %s", string(assessment.Assessment))
	}
	routing := decisions[1]
	if routing.Type != "failure_triage_routing" || routing.Response != "retry_scheduled" {
		t.Fatalf("routing = %+v", routing)
	}
	if routing.Detail != finalRun.RunID {
		t.Fatalf("routing.Detail = %q, want %q", routing.Detail, finalRun.RunID)
	}
}

func TestFinalizePhaseRunPausesWhenFailureTriageRetryIsUnavailable(t *testing.T) {
	now := time.Date(2026, 4, 2, 9, 30, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_retry_unavailable",
		WorkspaceRoot: t.TempDir(),
		InvocationCWD: t.TempDir(),
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_retry_unavailable",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		AutoContinue:  true,
		RuntimeState:  schema.RuntimeFailed,
		TaskState:     schema.TaskRetryable,
		ErrorMessage:  "provider crashed after writing partial changes",
		MissionRunID:  "mr_finalize_retry_unavailable",
		PhaseIndex:    0,
		PhaseName:     "implement",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		EndedAt:       schema.NowRFC3339(now),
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
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	deps := ExecutorDeps{
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not be called when automatic continuation is unavailable")
			return nil, nil, nil
		},
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			return fakeFailureTriageAssessor{result: &evaluator.FailureTriageCallResult{
				Assessment: &evaluator.FailureTriageResult{
					FailureType: "recoverable",
					Diagnosis:   "a retry should recover from the provider crash",
					Response:    "retry",
					RetryHint:   "continue from the current workspace state",
					Confidence:  0.9,
				},
			}}, nil
		},
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
		Goal:   "Implement the handler",
		Phases: []schema.Phase{{Name: "implement", Mode: schema.ModeMutate}},
	}, schema.Phase{Name: "implement", Mode: schema.ModeMutate}, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:       true,
			Provider:      schema.ProviderCodex,
			FailureTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps, func() time.Time {
		return now.Add(10 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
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
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2 (%+v)", len(decisions), decisions)
	}
	if decisions[1].Type != "failure_triage_routing" || decisions[1].Response != "retry_unavailable" {
		t.Fatalf("routing = %+v", decisions[1])
	}
	if !strings.Contains(decisions[1].Detail, "missing_session_id") {
		t.Fatalf("routing.Detail = %q, want missing_session_id", decisions[1].Detail)
	}
}

func TestFinalizePhaseRunPausesWhenMissionBudgetBlocksFailureTriageRetry(t *testing.T) {
	now := time.Date(2026, 4, 2, 9, 35, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_retry_budget_blocked",
		WorkspaceRoot: t.TempDir(),
		InvocationCWD: t.TempDir(),
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_retry_budget_blocked",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.InvocationCWD,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_retry_budget_blocked",
		Mode:              schema.ModeMutate,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeFailed,
		TaskState:         schema.TaskRetryable,
		ErrorMessage:      "provider crashed after writing partial changes",
		MissionRunID:      "mr_finalize_retry_budget_blocked",
		PhaseIndex:        0,
		PhaseName:         "implement",
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		EndedAt:           schema.NowRFC3339(now),
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:      run.MissionRunID,
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		CurrentPhase:      0,
		Status:            schema.MissionRunRunning,
		TokenBudgetTotal:  50,
		TokenBudgetStatus: schema.TokenBudgetStatusExhausted,
		TokenBudgetReason: "budget_exhausted_mission",
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	deps := ExecutorDeps{
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		PrepareContinueRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareContinueRun should not be called when the mission budget blocks retry")
			return nil, nil, nil
		},
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			return fakeFailureTriageAssessor{result: &evaluator.FailureTriageCallResult{
				Assessment: &evaluator.FailureTriageResult{
					FailureType: "recoverable",
					Diagnosis:   "a retry should recover from the provider crash",
					Response:    "retry",
					RetryHint:   "continue from the current workspace state",
					Confidence:  0.9,
				},
			}}, nil
		},
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
		Goal:   "Implement the handler",
		Phases: []schema.Phase{{Name: "implement", Mode: schema.ModeMutate}},
	}, schema.Phase{Name: "implement", Mode: schema.ModeMutate}, 0, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:       true,
			Provider:      schema.ProviderCodex,
			FailureTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}, workspace, deps, func() time.Time {
		return now.Add(10 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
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
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2 (%+v)", len(decisions), decisions)
	}
	if decisions[1].Type != "failure_triage_routing" || decisions[1].Response != "retry_unavailable" {
		t.Fatalf("routing = %+v", decisions[1])
	}
	if !strings.Contains(decisions[1].Detail, "budget_exhausted_mission") {
		t.Fatalf("routing.Detail = %q, want budget_exhausted_mission", decisions[1].Detail)
	}
}

func TestFinalizePhaseRunRetriesDeterministicTransientFailureWithoutEvaluator(t *testing.T) {
	now := time.Date(2026, 4, 2, 9, 45, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_transient_retry",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_transient_retry",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.InvocationCWD,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_transient_retry",
		Mode:              schema.ModeMutate,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeInterrupted,
		TaskState:         schema.TaskRetryable,
		ErrorMessage:      "connection reset by peer",
		MissionRunID:      "mr_finalize_transient_retry",
		PhaseIndex:        0,
		PhaseName:         "implement",
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		EndedAt:           schema.NowRFC3339(now),
		OriginalPrompt:    "Implement the handler and write summary.md",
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
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	deps := ExecutorDeps{
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, _ string) (*schema.RunRecord, []string, error) {
			next := &schema.RunRecord{
				RunID:               "run_transient_retry_child",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            schema.ProviderCodex,
				ProviderSessionID:   target.ProviderSessionID,
				Mode:                schema.ModeMutate,
				AutoContinue:        true,
				AutoContinueLimit:   2,
				AutoContinueAttempt: 1,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           schema.NowRFC3339(now.Add(5 * time.Second)),
				UpdatedAt:           schema.NowRFC3339(now.Add(5 * time.Second)),
				MissionRunID:        target.MissionRunID,
				PhaseIndex:          target.PhaseIndex,
				PhaseName:           target.PhaseName,
			}
			if err := s.UpsertRun(ctx, next); err != nil {
				t.Fatalf("UpsertRun(next): %v", err)
			}
			return next, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, retry *schema.RunRecord) (*schema.RunRecord, error) {
			completed := *retry
			completed.RuntimeState = schema.RuntimeCompleted
			completed.TaskState = schema.TaskDone
			completed.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				SummaryMD: "phase finished after transient interruption",
				Artifacts: map[string]string{"summary.md": "done"},
			}
			if err := s.UpsertRun(ctx, &completed); err != nil {
				t.Fatalf("UpsertRun(completed): %v", err)
			}
			return &completed, nil
		},
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			t.Fatal("failure triage evaluator should not run for deterministic transient retry")
			return nil, nil
		},
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
		Goal:   "Implement the handler",
		Phases: []schema.Phase{{Name: "implement", Prompt: "Implement the handler", Mode: schema.ModeMutate, Outputs: []string{"summary.md"}}},
	}, schema.Phase{Name: "implement", Prompt: "Implement the handler", Mode: schema.ModeMutate, Outputs: []string{"summary.md"}}, 0, schema.Config{}, workspace, deps, func() time.Time {
		return now.Add(10 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != "run_transient_retry_child" {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, "run_transient_retry_child")
	}
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2 (%+v)", len(decisions), decisions)
	}
	if decisions[0].Type != "failure_triage_assessment" || decisions[0].Response != "skipped" {
		t.Fatalf("assessment = %+v", decisions[0])
	}
	if decisions[1].Type != "failure_triage_routing" || decisions[1].Response != "retry_scheduled" {
		t.Fatalf("routing = %+v", decisions[1])
	}
}

func TestFinalizePhaseRunRetriesInterruptedMissingResultWithoutEvaluator(t *testing.T) {
	now := time.Date(2026, 4, 2, 9, 50, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_interrupted_missing_result",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_interrupted_missing_result",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.InvocationCWD,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session_interrupted_missing_result",
		Mode:              schema.ModeMutate,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeInterrupted,
		TaskState:         schema.TaskRetryable,
		ErrorCode:         errs.CodeResultInvalid,
		ErrorMessage:      "result.json is missing",
		MissionRunID:      "mr_finalize_interrupted_missing_result",
		PhaseIndex:        0,
		PhaseName:         "implement",
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		EndedAt:           schema.NowRFC3339(now),
		OriginalPrompt:    "Implement the handler and write summary.md",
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
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	deps := ExecutorDeps{
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		PrepareContinueRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, target *schema.RunRecord, prompt string) (*schema.RunRecord, []string, error) {
			if !strings.Contains(prompt, "interrupted before it wrote a valid structured result") {
				t.Fatalf("retry prompt missing interrupted-result guidance:\n%s", prompt)
			}
			next := &schema.RunRecord{
				RunID:               "run_interrupted_missing_result_child",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            schema.ProviderCodex,
				ProviderSessionID:   target.ProviderSessionID,
				Mode:                schema.ModeMutate,
				AutoContinue:        true,
				AutoContinueLimit:   2,
				AutoContinueAttempt: 1,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           schema.NowRFC3339(now.Add(5 * time.Second)),
				UpdatedAt:           schema.NowRFC3339(now.Add(5 * time.Second)),
				MissionRunID:        target.MissionRunID,
				PhaseIndex:          target.PhaseIndex,
				PhaseName:           target.PhaseName,
			}
			if err := s.UpsertRun(ctx, next); err != nil {
				t.Fatalf("UpsertRun(next): %v", err)
			}
			return next, nil, nil
		},
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, retry *schema.RunRecord) (*schema.RunRecord, error) {
			completed := *retry
			completed.RuntimeState = schema.RuntimeCompleted
			completed.TaskState = schema.TaskDone
			completed.Result = &schema.ProviderResult{
				TaskState: schema.TaskDone,
				SummaryMD: "phase finished after interrupted result recovery",
				Artifacts: map[string]string{"summary.md": "done"},
			}
			if err := s.UpsertRun(ctx, &completed); err != nil {
				t.Fatalf("UpsertRun(completed): %v", err)
			}
			return &completed, nil
		},
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			t.Fatal("failure triage evaluator should not run for interrupted missing-result retry")
			return nil, nil
		},
	}

	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
		Goal:   "Implement the handler",
		Phases: []schema.Phase{{Name: "implement", Prompt: "Implement the handler", Mode: schema.ModeMutate, Outputs: []string{"summary.md"}}},
	}, schema.Phase{Name: "implement", Prompt: "Implement the handler", Mode: schema.ModeMutate, Outputs: []string{"summary.md"}}, 0, schema.Config{}, workspace, deps, func() time.Time {
		return now.Add(10 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false")
	}
	if finalRun.RunID != "run_interrupted_missing_result_child" {
		t.Fatalf("finalRun.RunID = %q", finalRun.RunID)
	}
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2 (%+v)", len(decisions), decisions)
	}
	if decisions[0].Type != "failure_triage_assessment" || decisions[0].Response != "skipped" {
		t.Fatalf("assessment = %+v", decisions[0])
	}
	if decisions[1].Type != "failure_triage_routing" || decisions[1].Response != "retry_scheduled" {
		t.Fatalf("routing = %+v", decisions[1])
	}
}

func TestFinalizePhaseRunSkipsFailureTriageForDeterministicMissingOutputs(t *testing.T) {
	now := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)
	store := openFinalizeTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_finalize_no_failure_triage",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_no_failure_triage",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		ChangedPaths:  []string{"cmd/todo/main.go"},
		MissionRunID:  "mr_finalize_no_failure_triage",
		PhaseIndex:    0,
		PhaseName:     "implement",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		EndedAt:       schema.NowRFC3339(now),
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "implemented the command",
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
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	cfg := schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:       true,
			Provider:      schema.ProviderCodex,
			FailureTriage: schema.EvaluatorToggle{Enabled: true},
		},
	}
	deps := ExecutorDeps{
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
			return missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
		},
		NewFailureTriageEvaluator: func(schema.Config) (failureTriageAssessor, error) {
			t.Fatal("failure triage should not run for deterministic missing outputs")
			return nil, nil
		},
	}

	_, paused, err := finalizePhaseRun(ctx, store, missionRun, run, &schema.Mission{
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
	}, 0, cfg, workspace, deps, func() time.Time {
		return now.Add(20 * time.Second)
	})
	if err != nil {
		t.Fatalf("finalizePhaseRun(): %v", err)
	}
	if !paused {
		t.Fatal("paused = false, want true")
	}
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 0 {
		t.Fatalf("decisions = %+v, want none", decisions)
	}
}

type fakeFailureTriageAssessor struct {
	result *evaluator.FailureTriageCallResult
	err    error
}

func (f fakeFailureTriageAssessor) FailureTriage(context.Context, evaluator.FailureTriageInput) (*evaluator.FailureTriageCallResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}
