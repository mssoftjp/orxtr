package mission

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestTrackEvaluatorHealthFromDecisionDegradesAndRecovers(t *testing.T) {
	store := openEvaluatorHealthTestStore(t)
	ctx := context.Background()
	missionRun := seedEvaluatorHealthMissionRun(t, store, "mr_health")
	run := &schema.RunRecord{
		RunID:         "run_health",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: missionRun.WorkspaceRoot,
		InvocationCWD: missionRun.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     missionRun.CreatedAt,
		UpdatedAt:     missionRun.UpdatedAt,
		PromptHash:    "health-run",
		MissionRunID:  missionRun.MissionRunID,
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	for i := 1; i <= 3; i++ {
		ts := schema.NowRFC3339(time.Date(2026, time.March, 27, 10, i, 0, 0, time.UTC))
		err := TrackEvaluatorHealthFromDecision(store, run, schema.SupervisoryDecision{
			TS:             ts,
			Type:           "gate_failure_triage",
			Response:       "retry",
			FallbackUsed:   true,
			FallbackReason: "low_confidence_gate_triage:0.20",
		})
		if err != nil {
			t.Fatalf("TrackEvaluatorHealthFromDecision(fallback %d): %v", i, err)
		}
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(after fallbacks): %v", err)
	}
	if loaded.EvaluatorHealth == nil {
		t.Fatal("EvaluatorHealth = nil, want populated status")
	}
	if loaded.EvaluatorHealth.Status != schema.EvaluatorHealthDegraded {
		t.Fatalf("status = %q, want %q", loaded.EvaluatorHealth.Status, schema.EvaluatorHealthDegraded)
	}
	if loaded.EvaluatorHealth.ConsecutiveFallbacks != 3 {
		t.Fatalf("consecutive fallbacks = %d, want 3", loaded.EvaluatorHealth.ConsecutiveFallbacks)
	}
	if loaded.EvaluatorHealth.LastFallbackType != "gate_failure_triage" {
		t.Fatalf("last fallback type = %q, want %q", loaded.EvaluatorHealth.LastFallbackType, "gate_failure_triage")
	}
	if loaded.EvaluatorHealth.DegradedAt == "" {
		t.Fatal("degraded_at = empty, want timestamp")
	}

	successTS := schema.NowRFC3339(time.Date(2026, time.March, 27, 10, 10, 0, 0, time.UTC))
	err = TrackEvaluatorHealthFromDecision(store, run, schema.SupervisoryDecision{
		TS:             successTS,
		Type:           "phase_quality_gate",
		Response:       "auto_approve",
		EvaluatorModel: "gpt-5.4",
		Assessment:     []byte(`{"proceed":true}`),
	})
	if err != nil {
		t.Fatalf("TrackEvaluatorHealthFromDecision(success): %v", err)
	}

	loaded, err = store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(after recovery): %v", err)
	}
	if loaded.EvaluatorHealth.Status != schema.EvaluatorHealthHealthy {
		t.Fatalf("status after recovery = %q, want %q", loaded.EvaluatorHealth.Status, schema.EvaluatorHealthHealthy)
	}
	if loaded.EvaluatorHealth.ConsecutiveFallbacks != 0 {
		t.Fatalf("consecutive fallbacks after recovery = %d, want 0", loaded.EvaluatorHealth.ConsecutiveFallbacks)
	}
	if loaded.EvaluatorHealth.DegradedAt != "" {
		t.Fatalf("degraded_at after recovery = %q, want empty", loaded.EvaluatorHealth.DegradedAt)
	}
	if loaded.EvaluatorHealth.LastSuccessType != "phase_quality_gate" {
		t.Fatalf("last success type = %q, want %q", loaded.EvaluatorHealth.LastSuccessType, "phase_quality_gate")
	}
	if loaded.EvaluatorHealth.LastEvaluatorModel != "gpt-5.4" {
		t.Fatalf("last evaluator model = %q, want %q", loaded.EvaluatorHealth.LastEvaluatorModel, "gpt-5.4")
	}

	decisions, err := ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("len(decisions) = %d, want 2", len(decisions))
	}
	if decisions[0].Type != "evaluator_health" || decisions[0].Response != "degraded" {
		t.Fatalf("degraded decision = %+v", decisions[0])
	}
	if decisions[1].Type != "evaluator_health" || decisions[1].Response != "recovered" {
		t.Fatalf("recovered decision = %+v", decisions[1])
	}
}

func TestTrackEvaluatorHealthFromDecisionIgnoresNonEvaluatorDecisions(t *testing.T) {
	store := openEvaluatorHealthTestStore(t)
	ctx := context.Background()
	missionRun := seedEvaluatorHealthMissionRun(t, store, "mr_non_evaluator")
	run := &schema.RunRecord{
		RunID:         "run_non_evaluator",
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: missionRun.WorkspaceRoot,
		InvocationCWD: missionRun.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     missionRun.CreatedAt,
		UpdatedAt:     missionRun.UpdatedAt,
		PromptHash:    "health-run-non-evaluator",
		MissionRunID:  missionRun.MissionRunID,
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	err := TrackEvaluatorHealthFromDecision(store, run, schema.SupervisoryDecision{
		TS:        schema.NowRFC3339(time.Date(2026, time.March, 27, 11, 0, 0, 0, time.UTC)),
		Type:      "token_budget_boundary",
		Response:  "advance",
		PolicyRef: "token_budget",
	})
	if err != nil {
		t.Fatalf("TrackEvaluatorHealthFromDecision(non evaluator): %v", err)
	}

	loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.EvaluatorHealth != nil {
		t.Fatalf("EvaluatorHealth = %#v, want nil", loaded.EvaluatorHealth)
	}
}

func TestEvaluatorHealthHelpers(t *testing.T) {
	if EvaluatorHealthDegraded(nil) {
		t.Fatal("EvaluatorHealthDegraded(nil) = true, want false")
	}
	if got := EvaluatorHealthDetail(nil); got != "" {
		t.Fatalf("EvaluatorHealthDetail(nil) = %q, want empty", got)
	}

	missionRun := &schema.MissionRun{
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:             schema.EvaluatorHealthDegraded,
			LastFallbackReason: "low_confidence_gate_triage:0.20",
		},
	}
	if !EvaluatorHealthDegraded(missionRun) {
		t.Fatal("EvaluatorHealthDegraded() = false, want true")
	}
	if got := EvaluatorHealthDetail(missionRun); got != "low_confidence_gate_triage:0.20" {
		t.Fatalf("EvaluatorHealthDetail(reason) = %q", got)
	}

	missionRun.EvaluatorHealth.LastFallbackReason = ""
	missionRun.EvaluatorHealth.LastFallbackType = "phase_quality_gate"
	if got := EvaluatorHealthDetail(missionRun); got != "phase_quality_gate" {
		t.Fatalf("EvaluatorHealthDetail(type) = %q", got)
	}
}

func openEvaluatorHealthTestStore(t *testing.T) *storepkg.Store {
	t.Helper()
	root := t.TempDir()
	store, err := storepkg.Open(root, storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Fatalf("Close(): %v", err)
		}
	})
	return store
}

func seedEvaluatorHealthMissionRun(t *testing.T, store *storepkg.Store, missionRunID string) *schema.MissionRun {
	t.Helper()
	ctx := context.Background()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  missionRunID,
		WorkspaceID:   "ws_" + missionRunID,
		WorkspaceRoot: workspaceRoot,
		RepoID:        "repo_" + missionRunID,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:   "hash_" + missionRunID,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(time.Date(2026, time.March, 27, 9, 0, 0, 0, time.UTC)),
		UpdatedAt:     schema.NowRFC3339(time.Date(2026, time.March, 27, 9, 0, 0, 0, time.UTC)),
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	return missionRun
}
