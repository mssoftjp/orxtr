package orxtr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestLoadMissionSnapshotForMissionRunPrefersWorkspaceRuntimeSnapshot(t *testing.T) {
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_orxtr_runtime_snapshot",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_orxtr_runtime_snapshot",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_orxtr_runtime_snapshot",
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-04-01T00:00:00Z",
		UpdatedAt:              "2026-04-01T00:00:00Z",
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	snapshot := &schema.Mission{
		Goal: "load mission snapshot from workspace runtime state",
		Phases: []schema.Phase{
			{Name: "plan", Mode: schema.ModeInspect},
		},
	}
	if err := missionpkg.WriteMissionSnapshotWithDeps(missionpkg.WorkspaceMissionSnapshotPath(workspaceRoot, missionRun.MissionRunID), snapshot, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteMissionSnapshotWithDeps(): %v", err)
	}
	stateRootSnapshotPath := rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	if err := missionpkg.WriteMissionSnapshotWithDeps(stateRootSnapshotPath, &schema.Mission{Goal: "stale state-root copy"}, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteMissionSnapshotWithDeps(state-root): %v", err)
	}

	loaded, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		t.Fatalf("loadMissionSnapshotForMissionRun(): %v", err)
	}
	if loaded == nil || loaded.Goal != snapshot.Goal {
		t.Fatalf("loaded = %+v, want %+v", loaded, snapshot)
	}
}

func TestMissionStatusFallsBackToWorkspaceRuntimeStateAndRendersWarnings(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Local fallback status"

[[phases]]
name = "plan"
prompt = "Write a plan"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := WorkspaceInfo{
		WorkspaceID:   "ws_status_runtime_fallback",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_status_runtime_fallback",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_status_runtime_fallback",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Warnings: []string{
			"mission state persisted locally but failed to mirror to state root: permission denied",
		},
		CreatedAt: "2026-04-02T00:00:00Z",
		UpdatedAt: "2026-04-02T00:00:00Z",
		Phases: []PhaseStatus{{
			Name:   "plan",
			Status: PhaseStatusRunning,
		}},
	}
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionRunLocalFirst(): %v", err)
	}

	snapshot := &Mission{
		Goal: "Local fallback status",
		Phases: []Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: ModeInspect, Outputs: []string{"plan.md"}},
		},
	}
	if err := missionpkg.PersistMissionSnapshotLocalFirst(store, missionRun, snapshot, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionSnapshotLocalFirst(): %v", err)
	}

	if err := os.Remove(rundir.MissionRunJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root mission-run.json): %v", err)
	}
	if err := os.Remove(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root mission.json): %v", err)
	}

	if code := app.Run(ctx, []string{"mission", "status", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "mission state persisted locally but failed to mirror to state root") {
		t.Fatalf("mission status text missing local-only warning:\n%s", text)
	}
	if !strings.Contains(text, "plan") {
		t.Fatalf("mission status text missing phase context:\n%s", text)
	}
}
