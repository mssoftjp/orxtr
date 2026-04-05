package phase

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/execution"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestPauseMissionDriftPersistsWorkspaceRuntimeStateWhenStateRootMirrorFails(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_drift_local_first",
		WorkspaceID:            "ws_drift_local_first",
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
	paused, err := pauseMissionDrift(ctx, store, missionRun, 0, ExecutorDeps{
		Warn: func(line string) { warnings = append(warnings, line) },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error {
			if filepath.Clean(path) == filepath.Clean(stateRootPath) {
				return os.ErrPermission
			}
			return fsutil.WriteFileAtomic(path, data, perm)
		},
	}, func() time.Time { return time.Date(2026, 4, 2, 0, 1, 0, 0, time.UTC) })
	if err != nil {
		t.Fatalf("pauseMissionDrift(): %v", err)
	}
	if paused == nil || paused.Status != schema.MissionRunPausedDrift {
		t.Fatalf("paused = %+v", paused)
	}
	runtimeSnapshot, err := mission.ReadMissionRunSnapshot(mission.WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID))
	if err != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", err)
	}
	if runtimeSnapshot == nil || runtimeSnapshot.Status != schema.MissionRunPausedDrift {
		t.Fatalf("runtime snapshot = %+v", runtimeSnapshot)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "failed to mirror to state root") {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestHandleDriftAfterRunStoresStructuredAutoCorrection(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	now := time.Date(2026, 3, 21, 12, 0, 0, 0, time.UTC)

	missionRun := &schema.MissionRun{
		MissionRunID:  "mission_auto_correct",
		WorkspaceID:   "ws_auto_correct",
		WorkspaceRoot: workspaceRoot,
		Status:        schema.MissionRunRunning,
		Phases:        []schema.PhaseStatus{{Name: "implement", Status: schema.PhaseStatusRunning}},
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_auto_correct",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "prompt-hash",
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		TurnCount:     1,
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskRetryable,
			SummaryMD:  "scope drifted",
			NextAction: "resume",
			Warnings:   []string{"ordinary warning"},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	policy := &schema.DriftPolicy{
		Enabled:             true,
		EvaluateEveryNTurns: 1,
		Mode:                schema.DriftModeGate,
		Action:              schema.DriftActionAutoCorrect,
		MaxDriftScore:       4,
		Gates: []schema.DriftGate{{
			Name:     "scope_check",
			Command:  "scope-check",
			MaxValue: 20,
			Message:  "Too many files changed",
		}},
	}

	paused, err := handleDriftAfterRun(
		ctx,
		store,
		missionRun,
		run,
		&schema.Mission{Goal: "Keep scope tight"},
		schema.Phase{Name: "implement"},
		0,
		policy,
		schema.Config{},
		schema.WorkspaceInfo{WorkspaceRoot: workspaceRoot},
		ExecutorDeps{
			RunCommand: func(context.Context, string, string) (string, int, error) {
				return "21", 0, nil
			},
		},
		func() time.Time { return now.Add(time.Minute) },
	)
	if err != nil {
		t.Fatalf("handleDriftAfterRun(): %v", err)
	}
	if paused {
		t.Fatal("handleDriftAfterRun() unexpectedly paused")
	}

	loadedRun, err := store.GetRun(ctx, run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if loadedRun.DriftCorrection == nil {
		t.Fatal("loaded run missing drift correction")
	}
	if loadedRun.DriftCorrection.Explanation != "Too many files changed" {
		t.Fatalf("drift correction explanation = %q", loadedRun.DriftCorrection.Explanation)
	}
	if loadedRun.DriftCorrection.RecommendedAction != "steer" {
		t.Fatalf("drift correction action = %q", loadedRun.DriftCorrection.RecommendedAction)
	}
	if loadedRun.DriftCorrection.Suggestion == "" {
		t.Fatalf("drift correction suggestion = %#v", loadedRun.DriftCorrection)
	}
	if len(loadedRun.Result.Warnings) != 1 || loadedRun.Result.Warnings[0] != "ordinary warning" {
		t.Fatalf("result warnings = %#v", loadedRun.Result.Warnings)
	}

	drifts, err := mission.ReadDriftRecords(driftLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadDriftRecords(): %v", err)
	}
	if len(drifts) != 1 || drifts[0].ActionTaken != schema.DriftActionAutoCorrect {
		t.Fatalf("drifts = %+v", drifts)
	}
}

func TestHandleDriftAfterRunIgnoresFailedEvaluatorRun(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	now := time.Date(2026, 3, 21, 13, 0, 0, 0, time.UTC)

	missionRun := &schema.MissionRun{
		MissionRunID:  "mission_drift_eval_failed",
		WorkspaceID:   "ws_drift_eval_failed",
		WorkspaceRoot: workspaceRoot,
		Status:        schema.MissionRunRunning,
		Phases:        []schema.PhaseStatus{{Name: "implement", Status: schema.PhaseStatusRunning}},
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_drift_eval_failed",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "prompt-hash",
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		TurnCount:     1,
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskRetryable,
			SummaryMD:  "scope drifted",
			NextAction: "resume",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	policy := &schema.DriftPolicy{
		Enabled:             true,
		EvaluateEveryNTurns: 1,
		Mode:                schema.DriftModeSelf,
		Action:              schema.DriftActionPause,
	}

	paused, err := handleDriftAfterRun(
		ctx,
		store,
		missionRun,
		run,
		&schema.Mission{Goal: "Keep scope tight"},
		schema.Phase{Name: "implement"},
		0,
		policy,
		schema.Config{},
		schema.WorkspaceInfo{
			WorkspaceID:   missionRun.WorkspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
		},
		ExecutorDeps{
			PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
				evalRun := &schema.RunRecord{
					RunID:             "run_drift_eval",
					WorkspaceID:       ws.WorkspaceID,
					WorkspaceRoot:     ws.WorkspaceRoot,
					InvocationCWD:     ws.InvocationCWD,
					Provider:          input.ProviderName,
					Mode:              input.Mode,
					RuleSet:           input.RuleSet,
					RuntimeState:      schema.RuntimeQueued,
					TaskState:         schema.TaskInProgress,
					CreatedAt:         schema.NowRFC3339(now),
					UpdatedAt:         schema.NowRFC3339(now),
					PromptHash:        "prompt-hash-eval",
					MissionRunID:      input.MissionRunID,
					PhaseIndex:        input.PhaseIndex,
					PhaseName:         input.PhaseName,
					IsDriftEvaluation: true,
					DriftForRunID:     run.RunID,
					Result: &schema.ProviderResult{
						TaskState:  schema.TaskDone,
						SummaryMD:  `{"drift_score":4,"classification":"major_drift","explanation":"bad","specific_concerns":["bad"],"recommended_action":"steer","steering_suggestion":"fix","confidence":0.92}`,
						NextAction: "none",
					},
				}
				if err := s.UpsertRun(ctx, evalRun); err != nil {
					t.Fatalf("UpsertRun(eval): %v", err)
				}
				return evalRun, nil, nil
			},
			ExecuteRunChain: func(ctx context.Context, s *storepkg.Store, evalRun *schema.RunRecord) (*schema.RunRecord, error) {
				final := *evalRun
				final.Model = "gpt-5.4"
				final.ObservedModel = "gpt-5.4"
				final.StartedAt = schema.NowRFC3339(now.Add(10 * time.Second))
				final.RuntimeState = schema.RuntimeFailed
				final.TaskState = schema.TaskDone
				final.EndedAt = schema.NowRFC3339(now.Add(time.Minute))
				final.UpdatedAt = final.EndedAt
				final.InputTokens = 130
				final.OutputTokens = 41
				if err := s.UpsertRun(ctx, &final); err != nil {
					t.Fatalf("UpsertRun(final eval): %v", err)
				}
				return &final, nil
			},
			AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
				return mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, d)
			},
		},
		func() time.Time { return now.Add(2 * time.Minute) },
	)
	if err != nil {
		t.Fatalf("handleDriftAfterRun(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false when evaluator run fails")
	}
	if missionRun.DriftSeq != 0 {
		t.Fatalf("missionRun.DriftSeq = %d, want 0", missionRun.DriftSeq)
	}
	drifts, err := mission.ReadDriftRecords(driftLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadDriftRecords(): %v", err)
	}
	if len(drifts) != 0 {
		t.Fatalf("drifts = %+v, want none", drifts)
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 1 || decisions[0].Type != "drift_evaluation" || !decisions[0].FallbackUsed {
		t.Fatalf("decisions = %+v", decisions)
	}
	if decisions[0].FallbackReason == "" || decisions[0].Response != "drift_continue" {
		t.Fatalf("decision = %+v", decisions[0])
	}
	if decisions[0].PolicyRef != "evaluator.drift" || decisions[0].EvaluatorRunID != "run_drift_eval" || decisions[0].EvaluatorModel != "gpt-5.4" {
		t.Fatalf("decision evaluator metadata = %+v", decisions[0])
	}
	if decisions[0].LatencyMS != 50000 || decisions[0].InputTokens != 130 || decisions[0].OutputTokens != 41 {
		t.Fatalf("decision token metadata = %+v", decisions[0])
	}
}

func TestHandleDriftAfterRunFallsBackOnInvalidEvaluatorJSON(t *testing.T) {
	store := openPhaseTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	now := time.Date(2026, 3, 21, 14, 0, 0, 0, time.UTC)

	missionRun := &schema.MissionRun{
		MissionRunID:  "mission_drift_eval_invalid",
		WorkspaceID:   "ws_drift_eval_invalid",
		WorkspaceRoot: workspaceRoot,
		Status:        schema.MissionRunRunning,
		Phases:        []schema.PhaseStatus{{Name: "implement", Status: schema.PhaseStatusRunning}},
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_drift_eval_invalid",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "prompt-hash",
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		TurnCount:     1,
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskRetryable,
			SummaryMD:  "scope drifted",
			NextAction: "resume",
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	policy := &schema.DriftPolicy{
		Enabled:             true,
		EvaluateEveryNTurns: 1,
		Mode:                schema.DriftModeSelf,
		Action:              schema.DriftActionPause,
	}

	paused, err := handleDriftAfterRun(
		ctx,
		store,
		missionRun,
		run,
		&schema.Mission{Goal: "Keep scope tight"},
		schema.Phase{Name: "implement"},
		0,
		policy,
		schema.Config{},
		schema.WorkspaceInfo{
			WorkspaceID:   missionRun.WorkspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
		},
		ExecutorDeps{
			PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
				evalRun := &schema.RunRecord{
					RunID:             "run_drift_eval_invalid_inner",
					WorkspaceID:       ws.WorkspaceID,
					WorkspaceRoot:     ws.WorkspaceRoot,
					InvocationCWD:     ws.InvocationCWD,
					Provider:          input.ProviderName,
					Mode:              input.Mode,
					RuleSet:           input.RuleSet,
					RuntimeState:      schema.RuntimeQueued,
					TaskState:         schema.TaskInProgress,
					CreatedAt:         schema.NowRFC3339(now),
					UpdatedAt:         schema.NowRFC3339(now),
					PromptHash:        "prompt-hash-eval",
					MissionRunID:      input.MissionRunID,
					PhaseIndex:        input.PhaseIndex,
					PhaseName:         input.PhaseName,
					IsDriftEvaluation: true,
					DriftForRunID:     run.RunID,
					Result: &schema.ProviderResult{
						TaskState:  schema.TaskDone,
						SummaryMD:  `{"drift_score":4,"classification":"major_drift","explanation":"bad","specific_concerns":["bad"],"steering_suggestion":"fix","confidence":0.82}`,
						NextAction: "none",
					},
				}
				if err := s.UpsertRun(ctx, evalRun); err != nil {
					t.Fatalf("UpsertRun(eval): %v", err)
				}
				return evalRun, nil, nil
			},
			ExecuteRunChain: func(ctx context.Context, s *storepkg.Store, evalRun *schema.RunRecord) (*schema.RunRecord, error) {
				final := *evalRun
				final.Model = "gpt-5.4"
				final.ObservedModel = "gpt-5.4"
				final.StartedAt = schema.NowRFC3339(now.Add(15 * time.Second))
				final.RuntimeState = schema.RuntimeCompleted
				final.TaskState = schema.TaskDone
				final.EndedAt = schema.NowRFC3339(now.Add(time.Minute))
				final.UpdatedAt = final.EndedAt
				final.InputTokens = 144
				final.OutputTokens = 52
				if err := s.UpsertRun(ctx, &final); err != nil {
					t.Fatalf("UpsertRun(final eval): %v", err)
				}
				return &final, nil
			},
			AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
				return mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, d)
			},
		},
		func() time.Time { return now.Add(2 * time.Minute) },
	)
	if err != nil {
		t.Fatalf("handleDriftAfterRun(): %v", err)
	}
	if paused {
		t.Fatal("paused = true, want false when evaluator JSON is invalid")
	}
	if missionRun.DriftSeq != 0 {
		t.Fatalf("missionRun.DriftSeq = %d, want 0", missionRun.DriftSeq)
	}
	drifts, err := mission.ReadDriftRecords(driftLogPath(store, missionRun))
	if err != nil {
		t.Fatalf("ReadDriftRecords(): %v", err)
	}
	if len(drifts) != 0 {
		t.Fatalf("drifts = %+v, want none", drifts)
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 1 || decisions[0].Type != "drift_evaluation" || !decisions[0].FallbackUsed {
		t.Fatalf("decisions = %+v", decisions)
	}
	if decisions[0].FallbackReason == "" || !strings.Contains(decisions[0].FallbackReason, "recommended_action") {
		t.Fatalf("decision = %+v", decisions[0])
	}
	if decisions[0].EvaluatorRunID != "run_drift_eval_invalid_inner" || decisions[0].EvaluatorModel != "gpt-5.4" {
		t.Fatalf("decision evaluator metadata = %+v", decisions[0])
	}
	if decisions[0].LatencyMS != 45000 || decisions[0].InputTokens != 144 || decisions[0].OutputTokens != 52 {
		t.Fatalf("decision token metadata = %+v", decisions[0])
	}
}

func TestDriftScore(t *testing.T) {
	cases := []struct {
		name   string
		policy *schema.DriftPolicy
		want   int
	}{
		{name: "nil policy", policy: nil, want: 4},
		{name: "minor threshold", policy: &schema.DriftPolicy{Threshold: schema.DriftThresholdMinor}, want: 3},
		{name: "max drift score wins", policy: &schema.DriftPolicy{Threshold: schema.DriftThresholdMinor, MaxDriftScore: 7}, want: 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := driftScore(tc.policy); got != tc.want {
				t.Fatalf("driftScore() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDriftResultTriggers(t *testing.T) {
	cases := []struct {
		name   string
		policy *schema.DriftPolicy
		result *schema.DriftResult
		want   bool
	}{
		{name: "nil result", policy: nil, result: nil, want: false},
		{name: "score at threshold", policy: nil, result: &schema.DriftResult{DriftScore: 4}, want: true},
		{name: "major classification triggers default threshold", policy: nil, result: &schema.DriftResult{DriftScore: 1, Classification: schema.DriftClassificationMajor}, want: true},
		{name: "minor classification does not trigger default threshold", policy: nil, result: &schema.DriftResult{DriftScore: 1, Classification: schema.DriftClassificationMinor}, want: false},
		{name: "minor threshold accepts minor classification", policy: &schema.DriftPolicy{Threshold: schema.DriftThresholdMinor}, result: &schema.DriftResult{DriftScore: 1, Classification: schema.DriftClassificationMinor}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := driftResultTriggers(tc.policy, tc.result); got != tc.want {
				t.Fatalf("driftResultTriggers() = %v, want %v", got, tc.want)
			}
		})
	}
}
