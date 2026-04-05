package phase

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestPauseMissionCheckpointPersistsWorkspaceRuntimeStateWhenStateRootMirrorFails(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_checkpoint_local_first",
		WorkspaceID:            "ws_checkpoint_local_first",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		Status:                 schema.MissionRunRunning,
		CurrentPhase:           0,
		CreatedAt:              "2026-04-02T00:00:00Z",
		UpdatedAt:              "2026-04-02T00:00:00Z",
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stateRootPath := rundir.MissionRunJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	var warnings []string
	paused, err := pauseMissionCheckpoint(ctx, store, missionRun, 0, ExecutorDeps{
		Warn: func(line string) { warnings = append(warnings, line) },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error {
			if filepath.Clean(path) == filepath.Clean(stateRootPath) {
				return os.ErrPermission
			}
			return fsutil.WriteFileAtomic(path, data, perm)
		},
	}, func() time.Time { return time.Date(2026, 4, 2, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("pauseMissionCheckpoint(): %v", err)
	}
	if paused == nil || paused.Status != schema.MissionRunPausedCheckpoint {
		t.Fatalf("paused = %+v", paused)
	}
	runtimeSnapshot, err := mission.ReadMissionRunSnapshot(mission.WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID))
	if err != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", err)
	}
	if runtimeSnapshot == nil || runtimeSnapshot.Status != schema.MissionRunPausedCheckpoint {
		t.Fatalf("runtime snapshot = %+v", runtimeSnapshot)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "failed to mirror to state root") {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestHandleCheckpointAfterRunSuppressesRepeatedFilePatternCheckpointsWhenFileOnlyRemainsDirty(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_dedupe",
		WorkspaceID:  "ws_checkpoint_dedupe",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run1 := &schema.RunRecord{
		RunID:         "run_checkpoint_1",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskNeedsInput,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		ChangedPaths:  []string{"db/migrate.sql"},
		ModifiedByRun: []string{"db/migrate.sql"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "working",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run1); err != nil {
		t.Fatalf("UpsertRun(run1): %v", err)
	}

	policy := &schema.CheckpointPolicy{
		OnFilePatterns: []string{"db/*.sql"},
		Action:         schema.CheckpointActionNotify,
	}
	nowFn := func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) }
	paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run1, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn)
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(run1): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun(run1) paused, want notify-only continue")
	}

	run2 := &schema.RunRecord{
		RunID:           "run_checkpoint_2",
		WorkspaceID:     missionRun.WorkspaceID,
		WorkspaceRoot:   run1.WorkspaceRoot,
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskNeedsInput,
		MissionRunID:    missionRun.MissionRunID,
		ContinueOfRunID: run1.RunID,
		PhaseIndex:      0,
		PhaseName:       "implement",
		ChangedPaths:    []string{"db/migrate.sql"},
		ModifiedByRun:   []string{},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "still working",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run2); err != nil {
		t.Fatalf("UpsertRun(run2): %v", err)
	}

	paused, err = handleCheckpointAfterRun(ctx, store, missionRun, run2, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn)
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(run2): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun(run2) paused, want repeated file-pattern checkpoint to be suppressed")
	}

	checkpoints, err := mission.ReadCheckpoints(checkpointLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 {
		t.Fatalf("checkpoints len = %d, want 1", len(checkpoints))
	}
}

func TestEvaluateCheckpointMatchesBasenamePatternsAgainstNestedArtifactPaths(t *testing.T) {
	run := &schema.RunRecord{
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		ChangedPaths:  []string{".orxtr/artifacts/app.js"},
		ModifiedByRun: []string{".orxtr/artifacts/app.js"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "finished the app",
			NextAction: "none",
		},
	}
	policy := &schema.CheckpointPolicy{
		OnFilePatterns: []string{"app.js", "*.js"},
		Action:         schema.CheckpointActionReview,
	}

	fires, reason := evaluateCheckpoint(run, policy, 1)
	if !fires {
		t.Fatal("evaluateCheckpoint() did not fire for basename pattern")
	}
	if want := "file_pattern:app.js:.orxtr/artifacts/app.js"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
}

func TestHandleCheckpointAfterRunRefiresFilePatternCheckpointWhenFileChangesAgain(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_refire",
		WorkspaceID:  "ws_checkpoint_refire",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	policy := &schema.CheckpointPolicy{
		OnFilePatterns: []string{"db/*.sql"},
		Action:         schema.CheckpointActionNotify,
	}
	nowFn := func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) }

	run1 := &schema.RunRecord{
		RunID:         "run_checkpoint_refire_1",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskNeedsInput,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		ChangedPaths:  []string{"db/migrate.sql"},
		ModifiedByRun: []string{"db/migrate.sql"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "working",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run1); err != nil {
		t.Fatalf("UpsertRun(run1): %v", err)
	}
	if paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run1, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn); err != nil || paused {
		t.Fatalf("handleCheckpointAfterRun(run1) = %v/%v", paused, err)
	}

	run2 := &schema.RunRecord{
		RunID:           "run_checkpoint_refire_2",
		WorkspaceID:     missionRun.WorkspaceID,
		WorkspaceRoot:   run1.WorkspaceRoot,
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskNeedsInput,
		MissionRunID:    missionRun.MissionRunID,
		ContinueOfRunID: run1.RunID,
		PhaseIndex:      0,
		PhaseName:       "implement",
		ChangedPaths:    []string{"db/migrate.sql"},
		ModifiedByRun:   []string{},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "still working",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run2); err != nil {
		t.Fatalf("UpsertRun(run2): %v", err)
	}
	if paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run2, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn); err != nil || paused {
		t.Fatalf("handleCheckpointAfterRun(run2) = %v/%v", paused, err)
	}

	run3 := &schema.RunRecord{
		RunID:           "run_checkpoint_refire_3",
		WorkspaceID:     missionRun.WorkspaceID,
		WorkspaceRoot:   run1.WorkspaceRoot,
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskNeedsInput,
		MissionRunID:    missionRun.MissionRunID,
		ContinueOfRunID: run2.RunID,
		PhaseIndex:      0,
		PhaseName:       "implement",
		ChangedPaths:    []string{"db/migrate.sql"},
		ModifiedByRun:   []string{"db/migrate.sql"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "edited the migration again",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run3); err != nil {
		t.Fatalf("UpsertRun(run3): %v", err)
	}
	paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run3, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn)
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(run3): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun(run3) paused, want notify-only continue")
	}

	checkpoints, err := mission.ReadCheckpoints(checkpointLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 2 {
		t.Fatalf("checkpoints len = %d, want 2", len(checkpoints))
	}
}

func TestHandleCheckpointAfterRunSuppressesRepeatedTaskBoundaryCheckpoints(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_task_boundary_dedupe",
		WorkspaceID:  "ws_task_boundary_dedupe",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run1 := &schema.RunRecord{
		RunID:         "run_task_boundary_1",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskNeedsInput,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "TASK_COMPLETE: Implement endpoint",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run1); err != nil {
		t.Fatalf("UpsertRun(run1): %v", err)
	}

	policy := &schema.CheckpointPolicy{
		OnTaskBoundary: true,
		Action:         schema.CheckpointActionNotify,
	}
	nowFn := func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) }
	paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run1, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn)
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(run1): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun(run1) paused, want notify-only continue")
	}

	run2 := &schema.RunRecord{
		RunID:           "run_task_boundary_2",
		WorkspaceID:     missionRun.WorkspaceID,
		WorkspaceRoot:   run1.WorkspaceRoot,
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskNeedsInput,
		MissionRunID:    missionRun.MissionRunID,
		ContinueOfRunID: run1.RunID,
		PhaseIndex:      0,
		PhaseName:       "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "TASK_COMPLETE: Implement endpoint",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run2); err != nil {
		t.Fatalf("UpsertRun(run2): %v", err)
	}

	paused, err = handleCheckpointAfterRun(ctx, store, missionRun, run2, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn)
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(run2): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun(run2) paused, want repeated task-boundary checkpoint to be suppressed")
	}

	checkpoints, err := mission.ReadCheckpoints(checkpointLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 {
		t.Fatalf("checkpoints len = %d, want 1", len(checkpoints))
	}
}

func TestHandleCheckpointAfterRunRefiresTaskBoundaryCheckpointAfterMeaningfulChange(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_task_boundary_refire",
		WorkspaceID:  "ws_task_boundary_refire",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	policy := &schema.CheckpointPolicy{OnTaskBoundary: true, Action: schema.CheckpointActionNotify}
	nowFn := func() time.Time { return time.Date(2026, 3, 21, 0, 0, 0, 0, time.UTC) }

	run1 := &schema.RunRecord{
		RunID:         "run_task_boundary_refire_1",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskNeedsInput,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "TASK_COMPLETE: Implement endpoint",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run1); err != nil {
		t.Fatalf("UpsertRun(run1): %v", err)
	}
	if paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run1, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn); err != nil || paused {
		t.Fatalf("handleCheckpointAfterRun(run1) = %v/%v", paused, err)
	}

	run2 := &schema.RunRecord{
		RunID:           "run_task_boundary_refire_2",
		WorkspaceID:     missionRun.WorkspaceID,
		WorkspaceRoot:   run1.WorkspaceRoot,
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskNeedsInput,
		MissionRunID:    missionRun.MissionRunID,
		ContinueOfRunID: run1.RunID,
		PhaseIndex:      0,
		PhaseName:       "implement",
		ChangedPaths:    []string{"handler.go"},
		ModifiedByRun:   []string{"handler.go"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskNeedsInput,
			SummaryMD:  "TASK_COMPLETE: Implement endpoint",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(ctx, run2); err != nil {
		t.Fatalf("UpsertRun(run2): %v", err)
	}
	if paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run2, nil, schema.Phase{Name: "implement"}, 0, policy, schema.Config{}, schema.WorkspaceInfo{}, ExecutorDeps{}, nowFn); err != nil || paused {
		t.Fatalf("handleCheckpointAfterRun(run2) = %v/%v", paused, err)
	}

	checkpoints, err := mission.ReadCheckpoints(checkpointLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 2 {
		t.Fatalf("checkpoints len = %d, want 2", len(checkpoints))
	}
}

func TestHandleCheckpointAfterRunAutoContinuesWithoutPersistingCheckpoint(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_auto_continue",
		WorkspaceID:  "ws_checkpoint_auto_continue",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_checkpoint_auto_continue",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		ChangedPaths:  []string{"notes.md"},
		ModifiedByRun: []string{"notes.md"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "completed the implementation cleanly",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	m := &schema.Mission{
		Goal:   "adaptive checkpoint",
		Phases: []schema.Phase{{Name: "implement", Prompt: "implement the change"}},
	}
	policy := &schema.CheckpointPolicy{
		OnFilePatterns: []string{"*.md"},
		Action:         schema.CheckpointActionAuto,
	}
	var decisions []schema.SupervisoryDecision
	paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run, m, m.Phases[0], 0, policy, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, schema.WorkspaceInfo{WorkspaceRoot: run.WorkspaceRoot}, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, decision schema.SupervisoryDecision) error {
			decisions = append(decisions, decision)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:        true,
						Recommendation: "progress is healthy; no checkpoint interruption needed",
						Quality:        evaluator.QualityAssessment{Rating: "sufficient"},
						Confidence:     0.93,
					},
					Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
				}, nil
			}), nil
		},
	}, func() time.Time { return time.Date(2026, 3, 24, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun() paused, want continue")
	}
	if len(decisions) != 1 || decisions[0].Type != "checkpoint_auto_assessment" || decisions[0].Response != "continue" {
		t.Fatalf("decisions = %+v", decisions)
	}
	checkpoints, err := mission.ReadCheckpoints(checkpointLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 0 {
		t.Fatalf("checkpoints len = %d, want 0", len(checkpoints))
	}
}

func TestHandleCheckpointAfterRunAutoNotifiesOnMinorConcerns(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_auto_notify",
		WorkspaceID:  "ws_checkpoint_auto_notify",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_checkpoint_auto_notify",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		ChangedPaths:  []string{"notes.md"},
		ModifiedByRun: []string{"notes.md"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "completed but there may be a small follow-up",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	m := &schema.Mission{
		Goal:   "adaptive checkpoint",
		Phases: []schema.Phase{{Name: "implement", Prompt: "implement the change"}},
	}
	policy := &schema.CheckpointPolicy{
		OnFilePatterns: []string{"*.md"},
		Action:         schema.CheckpointActionAuto,
	}
	var decisions []schema.SupervisoryDecision
	notifyCalls := 0
	paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run, m, m.Phases[0], 0, policy, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, schema.WorkspaceInfo{WorkspaceRoot: run.WorkspaceRoot}, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, decision schema.SupervisoryDecision) error {
			decisions = append(decisions, decision)
			return nil
		},
		NotifyCheckpoint: func(context.Context, *schema.MissionRun, schema.CheckpointRecord) error {
			notifyCalls++
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			return phaseCompletionAssessorFunc(func(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error) {
				return &evaluator.PhaseCompletionCallResult{
					Assessment: &evaluator.PhaseCompletionResult{
						Proceed:        true,
						Recommendation: "looks good overall but keep a human-visible breadcrumb",
						Quality: evaluator.QualityAssessment{
							Rating:   "sufficient",
							Concerns: []string{"follow-up cleanup may still be useful"},
						},
						Confidence: 0.88,
					},
					Meta: evaluator.EvalMeta{Model: "gpt-5.4"},
				}, nil
			}), nil
		},
	}, func() time.Time { return time.Date(2026, 3, 24, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun() paused, want notify")
	}
	if len(decisions) != 1 || decisions[0].Response != schema.CheckpointActionNotify {
		t.Fatalf("decisions = %+v", decisions)
	}
	if notifyCalls != 1 {
		t.Fatalf("notifyCalls = %d, want 1", notifyCalls)
	}
	checkpoints, err := mission.ReadCheckpoints(checkpointLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 || checkpoints[0].Action != schema.CheckpointActionNotify {
		t.Fatalf("checkpoints = %+v", checkpoints)
	}
}

func TestHandleCheckpointAfterRunAutoPausesOnDeterministicCompletionBlocker(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_auto_pause",
		WorkspaceID:  "ws_checkpoint_auto_pause",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_checkpoint_auto_pause",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		ChangedPaths:  []string{"notes.md"},
		ModifiedByRun: []string{"notes.md"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "completed but forgot the declared artifact",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	m := &schema.Mission{
		Goal: "adaptive checkpoint",
		Phases: []schema.Phase{{
			Name:    "implement",
			Prompt:  "implement the change",
			Outputs: []string{"plan.md"},
		}},
	}
	policy := &schema.CheckpointPolicy{
		OnFilePatterns: []string{"*.md"},
		Action:         schema.CheckpointActionAuto,
	}
	var decisions []schema.SupervisoryDecision
	paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run, m, m.Phases[0], 0, policy, schema.Config{}, schema.WorkspaceInfo{WorkspaceRoot: run.WorkspaceRoot}, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, decision schema.SupervisoryDecision) error {
			decisions = append(decisions, decision)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			t.Fatal("phase completion evaluator should not run when a deterministic blocker exists")
			return nil, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 24, 0, 2, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(): %v", err)
	}
	if !paused {
		t.Fatal("handleCheckpointAfterRun() = false, want true")
	}
	if missionRun.Status != schema.MissionRunPausedCheckpoint {
		t.Fatalf("missionRun.Status = %q, want %q", missionRun.Status, schema.MissionRunPausedCheckpoint)
	}
	if len(decisions) != 1 || decisions[0].Response != schema.CheckpointActionReview {
		t.Fatalf("decisions = %+v", decisions)
	}
	checkpoints, err := mission.ReadCheckpoints(checkpointLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 || checkpoints[0].Action != schema.CheckpointActionReview {
		t.Fatalf("checkpoints = %+v", checkpoints)
	}
}

func TestHandleCheckpointAfterRunAutoNotifiesWhenEvaluatorHealthIsDegraded(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_auto_degraded",
		WorkspaceID:  "ws_checkpoint_auto_degraded",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:               schema.EvaluatorHealthDegraded,
			ConsecutiveFallbacks: 3,
			LastFallbackType:     "phase_completion_assessment",
			LastFallbackReason:   "low_confidence:0.20",
		},
		Phases: []schema.PhaseStatus{
			{Name: "implement", Status: schema.PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_checkpoint_auto_degraded",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: t.TempDir(),
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		ChangedPaths:  []string{"notes.md"},
		ModifiedByRun: []string{"notes.md"},
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "completed the implementation cleanly",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	m := &schema.Mission{
		Goal:   "adaptive checkpoint",
		Phases: []schema.Phase{{Name: "implement", Prompt: "implement the change"}},
	}
	policy := &schema.CheckpointPolicy{
		OnFilePatterns: []string{"*.md"},
		Action:         schema.CheckpointActionAuto,
	}
	var decisions []schema.SupervisoryDecision
	paused, err := handleCheckpointAfterRun(ctx, store, missionRun, run, m, m.Phases[0], 0, policy, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:         true,
			Provider:        schema.ProviderCodex,
			PhaseCompletion: schema.EvaluatorToggle{Enabled: true},
		},
	}, schema.WorkspaceInfo{WorkspaceRoot: run.WorkspaceRoot}, ExecutorDeps{
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, decision schema.SupervisoryDecision) error {
			decisions = append(decisions, decision)
			return nil
		},
		NewPhaseCompletionEvaluator: func(schema.Config) (phaseCompletionAssessor, error) {
			t.Fatal("phase completion evaluator should not run when evaluator health is degraded")
			return nil, nil
		},
	}, func() time.Time { return time.Date(2026, 3, 27, 0, 3, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("handleCheckpointAfterRun(): %v", err)
	}
	if paused {
		t.Fatal("handleCheckpointAfterRun() paused, want notify")
	}
	if len(decisions) != 1 || decisions[0].Response != schema.CheckpointActionNotify {
		t.Fatalf("decisions = %+v", decisions)
	}
	if decisions[0].FallbackReason == "" || decisions[0].PolicyRef != "evaluator.health" {
		t.Fatalf("decision = %+v", decisions[0])
	}
}

func TestFilePatternPathModifiedSinceCheckpoint(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_base",
		WorkspaceID:  "ws_checkpoint_base",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 0,
		Phases:       []schema.PhaseStatus{{Name: "implement", Status: schema.PhaseStatusRunning}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run1 := &schema.RunRecord{
		RunID:         "run_checkpoint_base",
		WorkspaceID:   missionRun.WorkspaceID,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		ChangedPaths:  []string{"alpha.txt"},
		ModifiedByRun: []string{"alpha.txt"},
	}
	run2 := &schema.RunRecord{
		RunID:           "run_checkpoint_mid",
		WorkspaceID:     run1.WorkspaceID,
		MissionRunID:    run1.MissionRunID,
		PhaseIndex:      run1.PhaseIndex,
		ContinueOfRunID: run1.RunID,
		ChangedPaths:    []string{"beta.txt"},
		ModifiedByRun:   []string{"beta.txt"},
	}
	run3 := &schema.RunRecord{
		RunID:           "run_checkpoint_tip",
		WorkspaceID:     run1.WorkspaceID,
		MissionRunID:    run1.MissionRunID,
		PhaseIndex:      run1.PhaseIndex,
		ContinueOfRunID: run2.RunID,
	}
	for _, run := range []*schema.RunRecord{run1, run2, run3} {
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(%s): %v", run.RunID, err)
		}
	}

	if got, err := filePatternPathModifiedSinceCheckpoint(ctx, store, run3, run1.RunID, "beta.txt"); err != nil || !got {
		t.Fatalf("filePatternPathModifiedSinceCheckpoint(beta) = %v, %v; want true, nil", got, err)
	}
	if got, err := filePatternPathModifiedSinceCheckpoint(ctx, store, run3, run1.RunID, "gamma.txt"); err != nil || got {
		t.Fatalf("filePatternPathModifiedSinceCheckpoint(gamma) = %v, %v; want false, nil", got, err)
	}
	if got, err := filePatternPathModifiedSinceCheckpoint(ctx, store, run1, run1.RunID, "alpha.txt"); err != nil || got {
		t.Fatalf("filePatternPathModifiedSinceCheckpoint(at checkpoint) = %v, %v; want false, nil", got, err)
	}
}

func TestFilePatternPathModifiedSinceCheckpointStopsOrErrorsOnBrokenChain(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID: "mr_checkpoint_parent",
		WorkspaceID:  "ws_checkpoint_parent",
		Status:       schema.MissionRunRunning,
		CurrentPhase: 1,
		Phases:       []schema.PhaseStatus{{Name: "plan", Status: schema.PhaseStatusCompleted}, {Name: "implement", Status: schema.PhaseStatusRunning}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	parent := &schema.RunRecord{
		RunID:         "run_checkpoint_parent",
		WorkspaceID:   missionRun.WorkspaceID,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    1,
		ChangedPaths:  []string{"phase-one.txt"},
		ModifiedByRun: []string{"phase-one.txt"},
	}
	childDifferentPhase := &schema.RunRecord{
		RunID:           "run_checkpoint_child_phase",
		WorkspaceID:     parent.WorkspaceID,
		MissionRunID:    parent.MissionRunID,
		PhaseIndex:      2,
		ContinueOfRunID: parent.RunID,
	}
	if err := store.UpsertRun(ctx, parent); err != nil {
		t.Fatalf("UpsertRun(parent): %v", err)
	}
	if err := store.UpsertRun(ctx, childDifferentPhase); err != nil {
		t.Fatalf("UpsertRun(childDifferentPhase): %v", err)
	}
	if got, err := filePatternPathModifiedSinceCheckpoint(ctx, store, childDifferentPhase, "checkpoint", "phase-one.txt"); err != nil || got {
		t.Fatalf("filePatternPathModifiedSinceCheckpoint(different phase) = %v, %v; want false, nil", got, err)
	}

	childMissingParent := &schema.RunRecord{
		RunID:           "run_checkpoint_missing_parent",
		WorkspaceID:     parent.WorkspaceID,
		MissionRunID:    parent.MissionRunID,
		PhaseIndex:      parent.PhaseIndex,
		ContinueOfRunID: "missing-run",
	}
	if got, err := filePatternPathModifiedSinceCheckpoint(ctx, store, childMissingParent, "checkpoint", "phase-one.txt"); err == nil || got {
		t.Fatalf("filePatternPathModifiedSinceCheckpoint(missing parent) = %v, %v; want false, error", got, err)
	}
}
