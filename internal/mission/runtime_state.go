package mission

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func WriteMissionSnapshotWithDeps(path string, m *schema.Mission, deps ArtifactDeps) error {
	if err := writeJSONAtomicWithDeps(path, m, deps); err != nil {
		return errs.Wrap(errs.CodeInternal, "write mission snapshot", err)
	}
	return nil
}

func WriteMissionRunSnapshot(path string, run *schema.MissionRun, deps ArtifactDeps) error {
	if err := writeJSONAtomicWithDeps(path, run, deps); err != nil {
		return errs.Wrap(errs.CodeInternal, "write mission run snapshot", err)
	}
	return nil
}

func ReadMissionRunSnapshot(path string) (*schema.MissionRun, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read mission run snapshot", err)
	}
	var run schema.MissionRun
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "parse mission run snapshot", err)
	}
	return &run, nil
}

func WriteArtifactManifestWithDeps(path string, manifest *ArtifactManifest, deps ArtifactDeps) error {
	if manifest == nil {
		manifest = &ArtifactManifest{}
	}
	if err := writeJSONAtomicWithDeps(path, manifest, deps); err != nil {
		return errs.Wrap(errs.CodeInternal, "write artifact manifest", err)
	}
	return nil
}

func PersistMissionRunLocalFirst(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, warn func(string), deps ArtifactDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	return store.WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		return PersistMissionRunLocalFirstUnlocked(ctx, store, missionRun, warn, deps)
	})
}

func PersistMissionRunLocalFirstUnlocked(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, warn func(string), deps ArtifactDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	runtimePath := runtimeStatePath(missionRun, WorkspaceMissionRunStatePath)
	stateRootPath := rundir.MissionRunJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	if runtimePath != "" {
		if err := WriteMissionRunSnapshot(runtimePath, missionRun, deps); err != nil {
			return err
		}
	}
	if err := store.UpsertMissionRunIndexUnlocked(ctx, missionRun); err != nil {
		// Index availability remains a hard prerequisite in this slice. The
		// workspace-local snapshot and best-effort state-root mirror preserve the
		// newest state for diagnostics and manual recovery, but phase progression
		// still stops when the global mission index cannot be updated.
		recordMissionRunPersistenceWarning(runtimePath, missionRun, fmt.Sprintf("mission state persisted locally but failed to update the global mission index: %v", err), warn, deps)
		if mirrorErr := WriteMissionRunSnapshot(stateRootPath, missionRun, deps); mirrorErr != nil {
			warnMirrorFailure(warn, fmt.Sprintf("mission state persisted locally but failed to mirror to state root after global mission index update failed: %v", mirrorErr))
		}
		return err
	}
	if err := WriteMissionRunSnapshot(stateRootPath, missionRun, deps); err != nil {
		recordMissionRunPersistenceWarning(runtimePath, missionRun, fmt.Sprintf("mission state persisted locally but failed to mirror to state root: %v", err), warn, deps)
	}
	return nil
}

func PersistMissionSnapshotLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, m *schema.Mission, warn func(string), deps ArtifactDeps) error {
	if store == nil || missionRun == nil || m == nil {
		return nil
	}
	if runtimePath := runtimeStatePath(missionRun, WorkspaceMissionSnapshotPath); runtimePath != "" {
		if err := WriteMissionSnapshotWithDeps(runtimePath, m, deps); err != nil {
			return err
		}
	}
	if err := WriteMissionSnapshotWithDeps(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), m, deps); err != nil {
		warnMirrorFailure(warn, fmt.Sprintf("mission definition persisted locally but failed to mirror to state root: %v", err))
	}
	return nil
}

func PersistArtifactManifestLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, manifest *ArtifactManifest, warn func(string), deps ArtifactDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	if manifest == nil {
		manifest = NewArtifactManifest(missionRun.MissionRunID)
	}
	if runtimePath := runtimeStatePath(missionRun, WorkspaceMissionArtifactManifestPath); runtimePath != "" {
		if err := WriteArtifactManifestWithDeps(runtimePath, manifest, deps); err != nil {
			return err
		}
	}
	if err := WriteArtifactManifestWithDeps(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), manifest, deps); err != nil {
		warnMirrorFailure(warn, fmt.Sprintf("artifact manifest persisted locally but failed to mirror to state root: %v", err))
	}
	return nil
}

func LoadArtifactManifestLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun) (*ArtifactManifest, error) {
	if missionRun == nil {
		return nil, nil
	}
	if path := runtimeStatePath(missionRun, WorkspaceMissionArtifactManifestPath); path != "" {
		manifest, err := ReadArtifactManifest(path)
		if err != nil {
			return nil, err
		}
		if manifest != nil {
			return manifest, nil
		}
	}
	if store == nil {
		return nil, nil
	}
	return ReadArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
}

func runtimeStatePath(missionRun *schema.MissionRun, build func(string, string) string) string {
	if missionRun == nil || build == nil {
		return ""
	}
	missionRunID := strings.TrimSpace(missionRun.MissionRunID)
	if missionRunID == "" {
		return ""
	}
	workspaceRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if workspaceRoot == "" {
		workspaceRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	if workspaceRoot == "" {
		return ""
	}
	if info, err := os.Stat(workspaceRoot); err != nil || !info.IsDir() {
		return ""
	}
	return build(workspaceRoot, missionRunID)
}

func writeJSONAtomicWithDeps(path string, value any, deps ArtifactDeps) error {
	ensureDir := deps.EnsureDir
	if ensureDir == nil {
		ensureDir = os.MkdirAll
	}
	writeFileAtomic := deps.WriteFileAtomic
	if writeFileAtomic == nil {
		writeFileAtomic = fsutil.WriteFileAtomic
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := ensureDir(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0o600)
}

func appendMissionRunWarning(missionRun *schema.MissionRun, warning string) {
	if missionRun == nil {
		return
	}
	warning = strings.TrimSpace(warning)
	if warning == "" {
		return
	}
	for _, existing := range missionRun.Warnings {
		if strings.TrimSpace(existing) == warning {
			return
		}
	}
	missionRun.Warnings = append(missionRun.Warnings, warning)
}

func recordMissionRunPersistenceWarning(runtimePath string, missionRun *schema.MissionRun, message string, warn func(string), deps ArtifactDeps) {
	appendMissionRunWarning(missionRun, message)
	if runtimePath != "" {
		if err := WriteMissionRunSnapshot(runtimePath, missionRun, deps); err != nil {
			warnMirrorFailure(warn, fmt.Sprintf("mission state warning was not persisted to workspace runtime state: %v", err))
		}
	}
	warnMirrorFailure(warn, message)
}

func warnMirrorFailure(warn func(string), message string) {
	if warn == nil {
		return
	}
	warn(strings.TrimSpace(message))
}
