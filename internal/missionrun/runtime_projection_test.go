package missionrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestMaterializeTrialRuntimeProjectionPrefersWorkspaceLocalArtifactsBeforeCanonicalMirror(t *testing.T) {
	storeRoot := t.TempDir()
	store, err := storepkg.Open(storeRoot, storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace := &schema.WorkspaceInfo{
		WorkspaceID:   "ws_projection",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(context.Background(), *workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	run := &schema.RunRecord{
		RunID:         "run_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     now,
		UpdatedAt:     now,
		EndedAt:       now,
		MissionRunID:  "mr_current",
		PhaseName:     "implement",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if _, err := missionpkg.WriteRunArtifact(store, run, "plan.md", []byte("stale canonical plan\n"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_current",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
	}
	manifest := missionpkg.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", run.RunID)
	if err := missionpkg.WriteArtifactManifest(missionpkg.WorkspaceMissionArtifactManifestPath(workspaceRoot, missionRun.MissionRunID), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(local): %v", err)
	}
	if _, err := missionpkg.WriteMissionRuntimeArtifact(workspaceRoot, missionRun.MissionRunID, "plan.md", []byte("fresh local plan\n"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteMissionRuntimeArtifact(): %v", err)
	}

	trialRoot := filepath.Join(t.TempDir(), "trial")
	if err := os.MkdirAll(filepath.Join(trialRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(trial runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "artifacts", "plan.md"), []byte("stale runtime\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale current runtime): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(trialRoot, ".orxtr", "runtime", "missions", "mr_old", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(stale old runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialRoot, ".orxtr", "runtime", "missions", "mr_old", "artifacts", "stale.md"), []byte("stale old\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale old runtime): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(trialRoot, ".orxtr", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(legacy artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialRoot, ".orxtr", "artifacts", "legacy.md"), []byte("legacy\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(legacy artifact): %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialRoot, ".orxtr", "local.toml"), []byte("local\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(local.toml): %v", err)
	}

	if err := MaterializeTrialRuntimeProjection(context.Background(), store, missionRun, trialRoot); err != nil {
		t.Fatalf("MaterializeTrialRuntimeProjection(): %v", err)
	}

	data, err := os.ReadFile(missionpkg.WorkspaceMissionArtifactPath(trialRoot, missionRun.MissionRunID, "plan.md"))
	if err != nil {
		t.Fatalf("ReadFile(projected artifact): %v", err)
	}
	if string(data) != "fresh local plan\n" {
		t.Fatalf("projected artifact = %q, want workspace-local content", string(data))
	}
	if _, err := os.Stat(filepath.Join(trialRoot, ".orxtr", "runtime", "missions", "mr_old")); !os.IsNotExist(err) {
		t.Fatalf("stale mission runtime should be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(trialRoot, ".orxtr", "artifacts", "legacy.md")); err != nil {
		t.Fatalf("legacy artifacts should remain untouched, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(trialRoot, ".orxtr", "local.toml")); err != nil {
		t.Fatalf("local.toml should remain untouched, err=%v", err)
	}
}

func TestMaterializeTrialRuntimeProjectionFallsBackToCanonicalMirror(t *testing.T) {
	store := openRuntimeProjectionTestStore(t)
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_projection_canonical",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	run := &schema.RunRecord{
		RunID:         "run_plan_canonical",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     now,
		UpdatedAt:     now,
		EndedAt:       now,
		MissionRunID:  "mr_projection_canonical",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if _, err := missionpkg.WriteRunArtifact(store, run, "plan.md", []byte("canonical plan\n"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_projection_canonical",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
	}
	manifest := missionpkg.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", run.RunID)
	if err := missionpkg.WriteArtifactManifest(missionpkg.WorkspaceMissionArtifactManifestPath(workspaceRoot, missionRun.MissionRunID), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(local): %v", err)
	}

	trialRoot := t.TempDir()
	if err := MaterializeTrialRuntimeProjection(context.Background(), store, missionRun, trialRoot); err != nil {
		t.Fatalf("MaterializeTrialRuntimeProjection(): %v", err)
	}

	data, err := os.ReadFile(missionpkg.WorkspaceMissionArtifactPath(trialRoot, missionRun.MissionRunID, "plan.md"))
	if err != nil {
		t.Fatalf("ReadFile(projected artifact): %v", err)
	}
	if string(data) != "canonical plan\n" {
		t.Fatalf("projected artifact = %q, want canonical content", string(data))
	}
}

func TestMaterializeTrialRuntimeProjectionErrorsOnInvalidInput(t *testing.T) {
	if err := MaterializeTrialRuntimeProjection(context.Background(), nil, &schema.MissionRun{}, "/tmp/trial"); err == nil {
		t.Fatal("MaterializeTrialRuntimeProjection(nil store) error = nil")
	}
	if err := MaterializeTrialRuntimeProjection(context.Background(), openRuntimeProjectionTestStore(t), nil, "/tmp/trial"); err == nil {
		t.Fatal("MaterializeTrialRuntimeProjection(nil mission run) error = nil")
	}
	if err := MaterializeTrialRuntimeProjection(context.Background(), openRuntimeProjectionTestStore(t), &schema.MissionRun{MissionRunID: "mr_1"}, "   "); err == nil {
		t.Fatal("MaterializeTrialRuntimeProjection(blank root) error = nil")
	}
	if err := MaterializeTrialRuntimeProjection(context.Background(), openRuntimeProjectionTestStore(t), &schema.MissionRun{}, "/tmp/trial"); err == nil {
		t.Fatal("MaterializeTrialRuntimeProjection(blank mission id) error = nil")
	}
}

func TestMaterializeTrialRuntimeProjectionErrorsOnManifestWithoutRunID(t *testing.T) {
	store := openRuntimeProjectionTestStore(t)
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_projection_bad",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID: "mr_bad",
		WorkspaceID:  workspace.WorkspaceID,
	}
	manifest := missionpkg.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Artifacts["plan.md"] = missionpkg.ArtifactManifestEntry{Name: "plan.md"}
	if err := missionpkg.WriteArtifactManifest(filepath.Join(store.MissionRunDir(workspace.WorkspaceID, missionRun.MissionRunID), "artifact-manifest.json"), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}

	err := MaterializeTrialRuntimeProjection(context.Background(), store, missionRun, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "missing producing run id") {
		t.Fatalf("MaterializeTrialRuntimeProjection() error = %v", err)
	}
}

func openRuntimeProjectionTestStore(t *testing.T) *storepkg.Store {
	t.Helper()
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}
