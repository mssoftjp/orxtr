package mission

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mssoftjp/orxtr/internal/rundir"
	"github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func AppendCheckpointLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, checkpoint schema.CheckpointRecord, warn func(string), deps ArtifactDeps) error {
	runtimePath, stateRootPath := missionHistoryPaths(store, missionRun, WorkspaceMissionCheckpointLogPath, rundir.CheckpointsJSONLPath)
	return appendHistoryLocalFirst(runtimePath, stateRootPath, func(path string) error {
		return AppendCheckpoint(path, checkpoint)
	}, "checkpoint history persisted locally but failed to mirror to state root", warn, deps)
}

func ReadWorkspaceLocalCheckpoints(missionRun *schema.MissionRun) ([]schema.CheckpointRecord, error) {
	return readWorkspaceLocalHistory(missionRun, WorkspaceMissionCheckpointLogPath, ReadCheckpoints)
}

func LatestCheckpointLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun) (*schema.CheckpointRecord, error) {
	checkpoints, err := ReadWorkspaceLocalCheckpoints(missionRun)
	if err != nil {
		return nil, err
	}
	if len(checkpoints) > 0 {
		latest := checkpoints[len(checkpoints)-1]
		return &latest, nil
	}
	if store == nil || missionRun == nil {
		return nil, nil
	}
	return LatestCheckpoint(rundir.CheckpointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
}

func UpdateLatestCheckpointResponseLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, response string, feedback string, warn func(string), deps ArtifactDeps) (*schema.CheckpointRecord, error) {
	runtimePath, stateRootPath := missionHistoryPaths(store, missionRun, WorkspaceMissionCheckpointLogPath, rundir.CheckpointsJSONLPath)
	var updated *schema.CheckpointRecord
	if runtimePath != "" {
		if err := ensureHistoryParentDir(runtimePath, deps); err != nil {
			return nil, err
		}
		record, err := UpdateLatestCheckpointResponse(runtimePath, response, feedback)
		if err != nil {
			return nil, err
		}
		updated = record
	}
	if updated == nil && stateRootPath != "" {
		record, err := UpdateLatestCheckpointResponse(stateRootPath, response, feedback)
		if err != nil {
			return nil, err
		}
		updated = record
		return updated, nil
	}
	if stateRootPath != "" && stateRootPath != runtimePath {
		if err := ensureHistoryParentDir(stateRootPath, deps); err != nil {
			warnMirrorFailure(warn, fmt.Sprintf("checkpoint history persisted locally but failed to prepare state-root mirror: %v", err))
			return updated, nil
		}
		if _, err := UpdateLatestCheckpointResponse(stateRootPath, response, feedback); err != nil {
			warnMirrorFailure(warn, fmt.Sprintf("checkpoint history persisted locally but failed to mirror response to state root: %v", err))
		}
	}
	return updated, nil
}

func AppendDriftLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, drift schema.DriftRecord, warn func(string), deps ArtifactDeps) error {
	runtimePath, stateRootPath := missionHistoryPaths(store, missionRun, WorkspaceMissionDriftLogPath, rundir.DriftJSONLPath)
	return appendHistoryLocalFirst(runtimePath, stateRootPath, func(path string) error {
		return AppendDrift(path, drift)
	}, "drift history persisted locally but failed to mirror to state root", warn, deps)
}

func ReadWorkspaceLocalDriftRecords(missionRun *schema.MissionRun) ([]schema.DriftRecord, error) {
	return readWorkspaceLocalHistory(missionRun, WorkspaceMissionDriftLogPath, ReadDriftRecords)
}

func LatestDriftRecordLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun) (*schema.DriftRecord, error) {
	drifts, err := ReadWorkspaceLocalDriftRecords(missionRun)
	if err != nil {
		return nil, err
	}
	if len(drifts) > 0 {
		latest := drifts[len(drifts)-1]
		return &latest, nil
	}
	if store == nil || missionRun == nil {
		return nil, nil
	}
	return LatestDriftRecord(rundir.DriftJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
}

func AppendSavepointLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, record schema.SavepointRecord, warn func(string), deps ArtifactDeps) error {
	runtimePath, stateRootPath := missionHistoryPaths(store, missionRun, WorkspaceMissionSavepointsPath, rundir.SavepointsJSONLPath)
	return appendHistoryLocalFirst(runtimePath, stateRootPath, func(path string) error {
		return AppendSavepoint(path, record)
	}, "savepoint history persisted locally but failed to mirror to state root", warn, deps)
}

func ReadWorkspaceLocalSavepoints(missionRun *schema.MissionRun) ([]schema.SavepointRecord, error) {
	return readWorkspaceLocalHistory(missionRun, WorkspaceMissionSavepointsPath, ReadSavepoints)
}

func WritePendingSavepointLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, pending *schema.PendingSavepointRecord, warn func(string), deps ArtifactDeps) error {
	runtimePath, stateRootPath := missionHistoryPaths(store, missionRun, WorkspaceMissionPendingSavepointPath, rundir.PendingSavepointPath)
	if runtimePath != "" {
		if pending != nil {
			if err := ensureHistoryParentDir(runtimePath, deps); err != nil {
				return err
			}
		}
		if err := WritePendingSavepoint(runtimePath, pending); err != nil {
			return err
		}
	}
	if stateRootPath != "" && stateRootPath != runtimePath {
		if pending != nil {
			if err := ensureHistoryParentDir(stateRootPath, deps); err != nil {
				warnMirrorFailure(warn, fmt.Sprintf("pending savepoint persisted locally but failed to prepare state-root mirror: %v", err))
				return nil
			}
		}
		if err := WritePendingSavepoint(stateRootPath, pending); err != nil {
			warnMirrorFailure(warn, fmt.Sprintf("pending savepoint persisted locally but failed to mirror to state root: %v", err))
		}
	}
	return nil
}

func ReadPendingSavepointLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun) (*schema.PendingSavepointRecord, error) {
	if pending, err := readWorkspaceLocalPendingSavepoint(missionRun); err != nil || pending != nil {
		return pending, err
	}
	if store == nil || missionRun == nil {
		return nil, nil
	}
	return ReadPendingSavepoint(rundir.PendingSavepointPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
}

func readWorkspaceLocalPendingSavepoint(missionRun *schema.MissionRun) (*schema.PendingSavepointRecord, error) {
	path := runtimeStatePath(missionRun, WorkspaceMissionPendingSavepointPath)
	if path == "" {
		return nil, nil
	}
	return ReadPendingSavepoint(path)
}

func appendHistoryLocalFirst(runtimePath, stateRootPath string, appendFn func(string) error, mirrorFailureMessage string, warn func(string), deps ArtifactDeps) error {
	if runtimePath != "" {
		if err := ensureHistoryParentDir(runtimePath, deps); err != nil {
			return err
		}
		if err := appendFn(runtimePath); err != nil {
			return err
		}
	}
	if stateRootPath != "" && stateRootPath != runtimePath {
		if err := ensureHistoryParentDir(stateRootPath, deps); err != nil {
			warnMirrorFailure(warn, fmt.Sprintf("%s: %v", mirrorFailureMessage, err))
			return nil
		}
		if err := appendFn(stateRootPath); err != nil {
			warnMirrorFailure(warn, fmt.Sprintf("%s: %v", mirrorFailureMessage, err))
		}
	}
	return nil
}

func missionHistoryPaths(store *storepkg.Store, missionRun *schema.MissionRun, runtimeBuilder func(string, string) string, stateRootBuilder func(string) string) (string, string) {
	runtimePath := runtimeStatePath(missionRun, runtimeBuilder)
	if store == nil || missionRun == nil || stateRootBuilder == nil {
		return runtimePath, ""
	}
	return runtimePath, stateRootBuilder(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
}

func ensureHistoryParentDir(path string, deps ArtifactDeps) error {
	if path == "" {
		return nil
	}
	ensureDir := deps.EnsureDir
	if ensureDir == nil {
		ensureDir = os.MkdirAll
	}
	return ensureDir(filepath.Dir(path), 0o700)
}

func readWorkspaceLocalHistory[T any](missionRun *schema.MissionRun, build func(string, string) string, read func(string) ([]T, error)) ([]T, error) {
	path := runtimeStatePath(missionRun, build)
	if path == "" {
		return nil, nil
	}
	return read(path)
}
