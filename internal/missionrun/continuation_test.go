package missionrun

import (
	"context"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestResolveLeafRunDetectsContinuationCycle(t *testing.T) {
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := schema.NowRFC3339(time.Now())
	baseWorkspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_cycle",
		WorkspaceRoot: t.TempDir(),
	}
	if err := store.EnsureWorkspace(context.Background(), baseWorkspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runA := &schema.RunRecord{
		RunID:            "run_cycle_a",
		WorkspaceID:      baseWorkspace.WorkspaceID,
		WorkspaceRoot:    baseWorkspace.WorkspaceRoot,
		InvocationCWD:    baseWorkspace.WorkspaceRoot,
		Provider:         schema.ProviderCodex,
		Mode:             schema.ModeInspect,
		RuleSet:          "base",
		RuntimeState:     schema.RuntimeCompleted,
		TaskState:        schema.TaskRetryable,
		PromptHash:       "hash_a",
		CreatedAt:        now,
		UpdatedAt:        now,
		ContinuedByRunID: "run_cycle_b",
	}
	runB := &schema.RunRecord{
		RunID:            "run_cycle_b",
		WorkspaceID:      baseWorkspace.WorkspaceID,
		WorkspaceRoot:    baseWorkspace.WorkspaceRoot,
		InvocationCWD:    baseWorkspace.WorkspaceRoot,
		Provider:         schema.ProviderCodex,
		Mode:             schema.ModeInspect,
		RuleSet:          "base",
		RuntimeState:     schema.RuntimeCompleted,
		TaskState:        schema.TaskRetryable,
		PromptHash:       "hash_b",
		CreatedAt:        now,
		UpdatedAt:        now,
		ContinuedByRunID: "run_cycle_a",
	}
	if err := store.UpsertRun(context.Background(), runA); err != nil {
		t.Fatalf("UpsertRun(runA): %v", err)
	}
	if err := store.UpsertRun(context.Background(), runB); err != nil {
		t.Fatalf("UpsertRun(runB): %v", err)
	}

	if _, err := ResolveLeafRun(context.Background(), store, runA); errs.Code(err) != errs.CodeContinuationCycle {
		t.Fatalf("ResolveLeafRun(cycle) code = %q, want %q", errs.Code(err), errs.CodeContinuationCycle)
	}
}

func TestResolveLeafRunReturnsLatestReachableRun(t *testing.T) {
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := schema.NowRFC3339(time.Now())
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_leaf",
		WorkspaceRoot: t.TempDir(),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runA := &schema.RunRecord{
		RunID:            "run_leaf_a",
		WorkspaceID:      workspace.WorkspaceID,
		WorkspaceRoot:    workspace.WorkspaceRoot,
		InvocationCWD:    workspace.WorkspaceRoot,
		Provider:         schema.ProviderCodex,
		Mode:             schema.ModeInspect,
		RuleSet:          "base",
		RuntimeState:     schema.RuntimeCompleted,
		TaskState:        schema.TaskRetryable,
		PromptHash:       "hash_a",
		CreatedAt:        now,
		UpdatedAt:        now,
		ContinuedByRunID: "run_leaf_b",
	}
	runB := &schema.RunRecord{
		RunID:            "run_leaf_b",
		WorkspaceID:      workspace.WorkspaceID,
		WorkspaceRoot:    workspace.WorkspaceRoot,
		InvocationCWD:    workspace.WorkspaceRoot,
		Provider:         schema.ProviderCodex,
		Mode:             schema.ModeInspect,
		RuleSet:          "base",
		RuntimeState:     schema.RuntimeCompleted,
		TaskState:        schema.TaskRetryable,
		PromptHash:       "hash_b",
		CreatedAt:        now,
		UpdatedAt:        now,
		ContinuedByRunID: "run_leaf_c",
	}
	runC := &schema.RunRecord{
		RunID:          "run_leaf_c",
		WorkspaceID:    workspace.WorkspaceID,
		WorkspaceRoot:  workspace.WorkspaceRoot,
		InvocationCWD:  workspace.WorkspaceRoot,
		Provider:       schema.ProviderCodex,
		Mode:           schema.ModeInspect,
		RuleSet:        "base",
		RuntimeState:   schema.RuntimeCompleted,
		TaskState:      schema.TaskDone,
		PromptHash:     "hash_c",
		CreatedAt:      now,
		UpdatedAt:      now,
		OriginalPrompt: "latest prompt",
	}
	for _, run := range []*schema.RunRecord{runA, runB, runC} {
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(%s): %v", run.RunID, err)
		}
	}

	leaf, err := ResolveLeafRun(context.Background(), store, runA)
	if err != nil {
		t.Fatalf("ResolveLeafRun(): %v", err)
	}
	if leaf == nil || leaf.RunID != runC.RunID {
		t.Fatalf("leaf = %+v, want %q", leaf, runC.RunID)
	}
	if leaf.OriginalPrompt != "latest prompt" {
		t.Fatalf("leaf.OriginalPrompt = %q, want latest prompt", leaf.OriginalPrompt)
	}
}

func TestResolveLeafRunStopsAtMissingContinuation(t *testing.T) {
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := schema.NowRFC3339(time.Now())
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_leaf_missing",
		WorkspaceRoot: t.TempDir(),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:            "run_leaf_missing",
		WorkspaceID:      workspace.WorkspaceID,
		WorkspaceRoot:    workspace.WorkspaceRoot,
		InvocationCWD:    workspace.WorkspaceRoot,
		Provider:         schema.ProviderCodex,
		Mode:             schema.ModeInspect,
		RuleSet:          "base",
		RuntimeState:     schema.RuntimeCompleted,
		TaskState:        schema.TaskRetryable,
		PromptHash:       "hash_missing",
		CreatedAt:        now,
		UpdatedAt:        now,
		ContinuedByRunID: "run_missing_target",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	leaf, err := ResolveLeafRun(context.Background(), store, run)
	if err != nil {
		t.Fatalf("ResolveLeafRun(): %v", err)
	}
	if leaf == nil || leaf.RunID != run.RunID {
		t.Fatalf("leaf = %+v, want current run", leaf)
	}
}

func TestAdvancePhaseRunUpdatesCurrentPhaseState(t *testing.T) {
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	at := time.Date(2026, 3, 28, 1, 2, 3, 0, time.UTC)
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_advance",
		WorkspaceRoot: t.TempDir(),
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_advance",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Status:        schema.MissionRunCompleted,
		CurrentPhase:  0,
		CompletedAt:   schema.NowRFC3339(at.Add(-time.Hour)),
		UpdatedAt:     schema.NowRFC3339(at.Add(-time.Hour)),
		Phases: []schema.PhaseStatus{
			{
				Name:   "implement",
				RunID:  "run_current",
				Status: schema.PhaseStatusFailed,
			},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:        "run_current",
		WorkspaceID:  workspace.WorkspaceID,
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
	}
	next := &schema.RunRecord{RunID: "run_next"}
	if err := AdvancePhaseRun(ctx, store, target, next, at); err != nil {
		t.Fatalf("AdvancePhaseRun(): %v", err)
	}

	updated, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if updated.Phases[0].RunID != next.RunID {
		t.Fatalf("phase run id = %q, want %q", updated.Phases[0].RunID, next.RunID)
	}
	if updated.Phases[0].Status != schema.PhaseStatusRunning {
		t.Fatalf("phase status = %q, want %q", updated.Phases[0].Status, schema.PhaseStatusRunning)
	}
	if updated.Status != schema.MissionRunRunning {
		t.Fatalf("mission status = %q, want %q", updated.Status, schema.MissionRunRunning)
	}
	if updated.CompletedAt != "" {
		t.Fatalf("CompletedAt = %q, want empty", updated.CompletedAt)
	}
	if updated.UpdatedAt != schema.NowRFC3339(at) {
		t.Fatalf("UpdatedAt = %q, want %q", updated.UpdatedAt, schema.NowRFC3339(at))
	}
}

func TestAdvancePhaseRunIgnoresStalePhasePointer(t *testing.T) {
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	at := time.Date(2026, 3, 28, 1, 2, 3, 0, time.UTC)
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_advance_stale",
		WorkspaceRoot: t.TempDir(),
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_advance_stale",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Status:        schema.MissionRunRunning,
		CurrentPhase:  0,
		UpdatedAt:     schema.NowRFC3339(at.Add(-time.Hour)),
		Phases: []schema.PhaseStatus{
			{
				Name:   "implement",
				RunID:  "run_other",
				Status: schema.PhaseStatusRunning,
			},
		},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:        "run_current",
		WorkspaceID:  workspace.WorkspaceID,
		MissionRunID: missionRun.MissionRunID,
		PhaseIndex:   0,
	}
	next := &schema.RunRecord{RunID: "run_next"}
	if err := AdvancePhaseRun(ctx, store, target, next, at); err != nil {
		t.Fatalf("AdvancePhaseRun(): %v", err)
	}

	updated, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if updated.Phases[0].RunID != "run_other" {
		t.Fatalf("phase run id = %q, want run_other", updated.Phases[0].RunID)
	}
	if updated.UpdatedAt != missionRun.UpdatedAt {
		t.Fatalf("UpdatedAt = %q, want unchanged %q", updated.UpdatedAt, missionRun.UpdatedAt)
	}
}
