package mission

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestPersistMissionRunLocalFirstUnlockedWritesWorkspaceSnapshotBeforeIndexFailure(t *testing.T) {
	root := t.TempDir()
	deps := storepkg.DefaultDependencies()
	origWriteJSONAtomic := deps.WriteJSONAtomic
	deps.WriteJSONAtomic = func(path string, value any, perm os.FileMode) error {
		if strings.HasSuffix(path, filepath.Join("mission-run-index", "mr_runtime_index_failure.json")) {
			return os.ErrPermission
		}
		return origWriteJSONAtomic(path, value, perm)
	}
	store, err := storepkg.Open(root, deps)
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspaceRoot): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_runtime_index_failure",
		WorkspaceID:            "ws_runtime_index_failure",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_runtime_index_failure",
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-04-02T00:00:00Z",
		UpdatedAt:              "2026-04-02T00:00:00Z",
	}

	var warnings []string
	err = PersistMissionRunLocalFirstUnlocked(context.Background(), store, missionRun, func(line string) {
		warnings = append(warnings, line)
	}, ArtifactDeps{})
	if err == nil {
		t.Fatal("PersistMissionRunLocalFirstUnlocked() error = nil, want index failure")
	}
	if !strings.Contains(err.Error(), "write mission run metadata") {
		t.Fatalf("PersistMissionRunLocalFirstUnlocked() error = %v", err)
	}

	runtimePath := WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID)
	loaded, readErr := ReadMissionRunSnapshot(runtimePath)
	if readErr != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", readErr)
	}
	if loaded == nil || loaded.MissionRunID != missionRun.MissionRunID {
		t.Fatalf("runtime snapshot = %+v, want mission run snapshot", loaded)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), "failed to update the global mission index") {
		t.Fatalf("warnings = %+v", warnings)
	}
	stateRootPath := rundir.MissionRunJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	stateRootSnapshot, readErr := ReadMissionRunSnapshot(stateRootPath)
	if readErr != nil {
		t.Fatalf("ReadMissionRunSnapshot(state-root): %v", readErr)
	}
	if stateRootSnapshot == nil || stateRootSnapshot.MissionRunID != missionRun.MissionRunID {
		t.Fatalf("state-root snapshot = %+v, want mission run snapshot", stateRootSnapshot)
	}
	if !containsWarning(stateRootSnapshot.Warnings, "failed to update the global mission index") {
		t.Fatalf("state-root warnings = %+v", stateRootSnapshot.Warnings)
	}
}

func TestPersistMissionRunLocalFirstUnlockedIgnoresWarningRewriteFailure(t *testing.T) {
	store := openMissionTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspaceRoot): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_runtime_warning_rewrite",
		WorkspaceID:            "ws_runtime_warning_rewrite",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_runtime_warning_rewrite",
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-04-02T00:00:00Z",
		UpdatedAt:              "2026-04-02T00:00:00Z",
	}

	runtimePath := WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID)
	stateRootPath := rundir.MissionRunJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	runtimeWrites := 0

	var warnings []string
	err := PersistMissionRunLocalFirstUnlocked(context.Background(), store, missionRun, func(line string) {
		warnings = append(warnings, line)
	}, ArtifactDeps{
		EnsureDir: os.MkdirAll,
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error {
			switch filepath.Clean(path) {
			case filepath.Clean(runtimePath):
				runtimeWrites++
				if runtimeWrites == 2 {
					return fmt.Errorf("rewrite blocked")
				}
			case filepath.Clean(stateRootPath):
				return fmt.Errorf("state root blocked")
			}
			return fsutil.WriteFileAtomic(path, data, perm)
		},
	})
	if err != nil {
		t.Fatalf("PersistMissionRunLocalFirstUnlocked(): %v", err)
	}

	loaded, readErr := ReadMissionRunSnapshot(runtimePath)
	if readErr != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", readErr)
	}
	if loaded == nil || loaded.MissionRunID != missionRun.MissionRunID {
		t.Fatalf("runtime snapshot = %+v, want mission run snapshot", loaded)
	}
	warningText := strings.Join(warnings, "\n")
	if !strings.Contains(warningText, "failed to mirror to state root") {
		t.Fatalf("warnings missing state-root mirror failure: %+v", warnings)
	}
	if !strings.Contains(warningText, "mission state warning was not persisted to workspace runtime state") {
		t.Fatalf("warnings missing warning rewrite failure: %+v", warnings)
	}
}

func containsWarning(warnings []string, want string) bool {
	want = strings.TrimSpace(want)
	for _, warning := range warnings {
		if strings.Contains(strings.TrimSpace(warning), want) {
			return true
		}
	}
	return false
}

func TestMissionHistoryLocalFirstWritesWorkspaceStateBeforeMirrorFailure(t *testing.T) {
	store := openMissionTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_runtime_history_local",
		WorkspaceID:            "ws_runtime_history_local",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_runtime_history_local",
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-04-02T00:00:00Z",
		UpdatedAt:              "2026-04-02T00:00:00Z",
	}

	missionRunDir := store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)
	if err := os.MkdirAll(filepath.Dir(missionRunDir), 0o700); err != nil {
		t.Fatalf("MkdirAll(mission-run parent): %v", err)
	}
	if err := os.WriteFile(missionRunDir, []byte("blocked\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(missionRunDir blocker): %v", err)
	}

	var warnings []string
	warn := func(line string) {
		warnings = append(warnings, line)
	}
	checkpoint := schema.CheckpointRecord{Seq: 1, PhaseName: "review", Reason: "turn_interval:2"}
	if err := AppendCheckpointLocalFirst(store, missionRun, checkpoint, warn, ArtifactDeps{}); err != nil {
		t.Fatalf("AppendCheckpointLocalFirst(): %v", err)
	}
	drift := schema.DriftRecord{Seq: 1, PhaseName: "review"}
	if err := AppendDriftLocalFirst(store, missionRun, drift, warn, ArtifactDeps{}); err != nil {
		t.Fatalf("AppendDriftLocalFirst(): %v", err)
	}
	savepoint := schema.SavepointRecord{Seq: 1, PhaseName: "review", AttemptID: "sp_001"}
	if err := AppendSavepointLocalFirst(store, missionRun, savepoint, warn, ArtifactDeps{}); err != nil {
		t.Fatalf("AppendSavepointLocalFirst(): %v", err)
	}
	pending := &schema.PendingSavepointRecord{Seq: 2, PhaseName: "review", AttemptID: "sp_002"}
	if err := WritePendingSavepointLocalFirst(store, missionRun, pending, warn, ArtifactDeps{}); err != nil {
		t.Fatalf("WritePendingSavepointLocalFirst(): %v", err)
	}

	checkpoints, err := ReadWorkspaceLocalCheckpoints(missionRun)
	if err != nil {
		t.Fatalf("ReadWorkspaceLocalCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 || checkpoints[0].PhaseName != "review" {
		t.Fatalf("workspace checkpoints = %+v", checkpoints)
	}
	drifts, err := ReadWorkspaceLocalDriftRecords(missionRun)
	if err != nil {
		t.Fatalf("ReadWorkspaceLocalDriftRecords(): %v", err)
	}
	if len(drifts) != 1 || drifts[0].Seq != 1 {
		t.Fatalf("workspace drifts = %+v", drifts)
	}
	savepoints, err := ReadWorkspaceLocalSavepoints(missionRun)
	if err != nil {
		t.Fatalf("ReadWorkspaceLocalSavepoints(): %v", err)
	}
	if len(savepoints) != 1 || savepoints[0].AttemptID != "sp_001" {
		t.Fatalf("workspace savepoints = %+v", savepoints)
	}
	loadedPending, err := ReadPendingSavepointLocalFirst(nil, missionRun)
	if err != nil {
		t.Fatalf("ReadPendingSavepointLocalFirst(): %v", err)
	}
	if loadedPending == nil || loadedPending.AttemptID != "sp_002" {
		t.Fatalf("workspace pending savepoint = %+v", loadedPending)
	}
	if len(warnings) == 0 || !containsWarning(warnings, "failed to mirror to state root") {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestMissionHistoryLocalFirstFallsBackToStateRootWhenWorkspaceHistoryIsMissing(t *testing.T) {
	store := openMissionTestStore(t)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_runtime_history_fallback",
		WorkspaceID:            "ws_runtime_history_fallback",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_runtime_history_fallback",
		Status:                 schema.MissionRunPausedCheckpoint,
		CreatedAt:              "2026-04-02T00:00:00Z",
		UpdatedAt:              "2026-04-02T00:00:00Z",
	}

	missionRunDir := store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)
	if err := os.MkdirAll(missionRunDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(missionRunDir): %v", err)
	}
	checkpoint := schema.CheckpointRecord{Seq: 1, PhaseName: "review", Reason: "turn_interval:2"}
	if err := AppendCheckpoint(rundir.CheckpointsJSONLPath(missionRunDir), checkpoint); err != nil {
		t.Fatalf("AppendCheckpoint(state-root): %v", err)
	}
	drift := schema.DriftRecord{Seq: 1, PhaseName: "review"}
	if err := AppendDrift(rundir.DriftJSONLPath(missionRunDir), drift); err != nil {
		t.Fatalf("AppendDrift(state-root): %v", err)
	}
	pending := &schema.PendingSavepointRecord{Seq: 2, PhaseName: "review", AttemptID: "sp_002"}
	if err := WritePendingSavepoint(rundir.PendingSavepointPath(missionRunDir), pending); err != nil {
		t.Fatalf("WritePendingSavepoint(state-root): %v", err)
	}

	latestCheckpoint, err := LatestCheckpointLocalFirst(store, missionRun)
	if err != nil {
		t.Fatalf("LatestCheckpointLocalFirst(): %v", err)
	}
	if latestCheckpoint == nil || latestCheckpoint.Reason != "turn_interval:2" {
		t.Fatalf("latest checkpoint = %+v", latestCheckpoint)
	}
	latestDrift, err := LatestDriftRecordLocalFirst(store, missionRun)
	if err != nil {
		t.Fatalf("LatestDriftRecordLocalFirst(): %v", err)
	}
	if latestDrift == nil || latestDrift.Seq != 1 {
		t.Fatalf("latest drift = %+v", latestDrift)
	}
	loadedPending, err := ReadPendingSavepointLocalFirst(store, missionRun)
	if err != nil {
		t.Fatalf("ReadPendingSavepointLocalFirst(): %v", err)
	}
	if loadedPending == nil || loadedPending.AttemptID != "sp_002" {
		t.Fatalf("pending savepoint = %+v", loadedPending)
	}
}
