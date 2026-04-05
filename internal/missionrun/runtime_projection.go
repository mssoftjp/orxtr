package missionrun

import (
	"context"
	"fmt"
	"os"
	"strings"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

// MaterializeTrialRuntimeProjection rebuilds the mission runtime projection for
// a trial worktree from workspace-local mission runtime artifacts first, then
// falls back to canonical per-run artifact mirrors referenced by the mission
// artifact manifest.
func MaterializeTrialRuntimeProjection(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, workspaceRoot string) error {
	if store == nil {
		return fmt.Errorf("missing store for trial runtime projection")
	}
	if missionRun == nil {
		return fmt.Errorf("missing mission run for trial runtime projection")
	}
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	if workspaceRoot == "" {
		return fmt.Errorf("missing destination workspace root for trial runtime projection")
	}
	missionRunID := strings.TrimSpace(missionRun.MissionRunID)
	if missionRunID == "" {
		return fmt.Errorf("missing mission run id for trial runtime projection")
	}

	runtimeDir := missionpkg.WorkspaceRuntimeDir(workspaceRoot)
	if err := os.RemoveAll(runtimeDir); err != nil {
		return fmt.Errorf("reset trial runtime projection: %w", err)
	}

	manifest, err := missionpkg.LoadArtifactManifestLocalFirst(store, missionRun)
	if err != nil {
		return fmt.Errorf("read artifact manifest: %w", err)
	}
	if manifest == nil {
		return nil
	}

	for _, name := range manifest.Names() {
		runID := strings.TrimSpace(manifest.RunIDFor(name))
		if runID == "" {
			return fmt.Errorf("artifact manifest entry %q is missing producing run id", name)
		}
		data, err := readProjectedArtifactData(ctx, store, missionRun, name, runID)
		if err != nil {
			return err
		}
		if _, err := missionpkg.WriteMissionRuntimeArtifact(workspaceRoot, missionRunID, name, data, missionpkg.ArtifactDeps{}); err != nil {
			return fmt.Errorf("project trial runtime artifact %q: %w", name, err)
		}
	}
	return nil
}

func readProjectedArtifactData(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, name, runID string) ([]byte, error) {
	if sourceRoot := missionRunExecutionRoot(missionRun); sourceRoot != "" {
		runtimePath := missionpkg.WorkspaceMissionArtifactPath(sourceRoot, strings.TrimSpace(missionRun.MissionRunID), name)
		data, err := os.ReadFile(runtimePath)
		if err == nil {
			return data, nil
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read workspace runtime artifact %q: %w", name, err)
		}
	}

	run, err := store.GetRun(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("load producing run %q for artifact %q: %w", runID, name, err)
	}
	canonicalPath := rundir.ArtifactPath(store.RunDir(run.WorkspaceID, run.RunID), name)
	data, err := os.ReadFile(canonicalPath)
	if err != nil {
		return nil, fmt.Errorf("read canonical artifact %q from run %q: %w", name, runID, err)
	}
	return data, nil
}

func missionRunExecutionRoot(missionRun *schema.MissionRun) string {
	if missionRun == nil {
		return ""
	}
	if root := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot); root != "" {
		return root
	}
	return strings.TrimSpace(missionRun.WorkspaceRoot)
}
