package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestStoreFacadeHelpers(t *testing.T) {
	s := openTestStore(t)
	if s.Root() == "" {
		t.Fatal("Root() returned empty path")
	}
	if got := s.GlobalRulesRoot(); got != filepath.Join(s.Root(), "rules") {
		t.Fatalf("GlobalRulesRoot() = %q", got)
	}
	run := &schema.RunRecord{WorkspaceID: "ws_paths", RunID: "run_paths"}
	paths := s.PathsForRun(run)
	if paths.RunDir == "" || paths.ResultJSON == "" || paths.NormalizedEvent == "" {
		t.Fatalf("PathsForRun() = %+v", paths)
	}
	if err := (*Store)(nil).Close(); err != nil {
		t.Fatalf("nil Close() = %v", err)
	}
	if err := (&Store{}).Close(); err != nil {
		t.Fatalf("empty Close() = %v", err)
	}
}

func TestStoreAppendEventAndHelpers(t *testing.T) {
	s := openTestStore(t)
	run := &schema.RunRecord{
		RunID:         "run_append_event",
		WorkspaceID:   "ws_append_event",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "hash_append",
	}
	if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	createTestRun(t, s, run, "")

	if err := s.AppendEvent(run, schema.ProviderEvent{Source: "provider", Type: "provider.turn.started"}); err != nil {
		t.Fatalf("AppendEvent(): %v", err)
	}
	if run.LastEventSeq == 0 {
		t.Fatal("AppendEvent() did not increment LastEventSeq")
	}
	events, err := os.ReadFile(rundir.EventsNormPath(s.RunDir(run.WorkspaceID, run.RunID)))
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	if string(events) == "" {
		t.Fatal("events file is empty")
	}

	custom := &Store{
		stateRoot: t.TempDir(),
		deps: Dependencies{
			Now: func() time.Time { return time.Unix(123, 0).UTC() },
			ReadDir: func(string) ([]os.DirEntry, error) {
				return []os.DirEntry{}, nil
			},
			RemoveAll: func(string) error { return nil },
			PIDAlive:  func(pid int) bool { return pid == 99 },
		},
	}
	if got := custom.now(); !got.Equal(time.Unix(123, 0).UTC()) {
		t.Fatalf("now() = %v", got)
	}
	if entries, err := custom.readDir(custom.stateRoot); err != nil || len(entries) != 0 {
		t.Fatalf("readDir() = %v/%v", entries, err)
	}
	if err := custom.removeAll(filepath.Join(custom.stateRoot, "x")); err != nil {
		t.Fatalf("removeAll() = %v", err)
	}
	pid := 99
	if !custom.pidAliveNullable(&pid) {
		t.Fatal("pidAliveNullable() = false, want true")
	}
	if custom.pidAliveNullable(nil) {
		t.Fatal("pidAliveNullable(invalid) = true, want false")
	}
}

func TestStoreMissionRuns(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_store",
		WorkspaceID:   "ws_store_mr",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		RepoID:        "repo_store",
		MissionPath:   filepath.Join(t.TempDir(), "workspace", "mission.toml"),
		MissionHash:   "hash_store",
		CurrentPhase:  1,
		Status:        "running",
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
	}
	if err := os.MkdirAll(missionRun.WorkspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := s.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(insert): %v", err)
	}

	loaded, err := s.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.MissionRunID != missionRun.MissionRunID || loaded.WorkspaceID != missionRun.WorkspaceID {
		t.Fatalf("loaded mission run = %+v", loaded)
	}

	runs, err := s.ListMissionRuns(ctx, missionRun.WorkspaceID, 10)
	if err != nil {
		t.Fatalf("ListMissionRuns(): %v", err)
	}
	if len(runs) != 1 || runs[0].MissionRunID != missionRun.MissionRunID {
		t.Fatalf("ListMissionRuns() = %+v", runs)
	}

	runs, err = s.ListMissionRunsByRepo(ctx, missionRun.RepoID, 10)
	if err != nil {
		t.Fatalf("ListMissionRunsByRepo(): %v", err)
	}
	if len(runs) != 1 || runs[0].MissionRunID != missionRun.MissionRunID {
		t.Fatalf("ListMissionRunsByRepo() = %+v", runs)
	}

	missionRun.Status = "completed"
	missionRun.CompletedAt = schema.NowRFC3339(time.Now())
	missionRun.UpdatedAt = missionRun.CompletedAt
	if err := s.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(update): %v", err)
	}
	loaded, err = s.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(updated): %v", err)
	}
	if loaded.Status != "completed" || loaded.CompletedAt == "" {
		t.Fatalf("updated mission run = %+v", loaded)
	}
}

func TestGetMissionRunFallsBackToWorkspaceRuntimeSnapshotWhenStateRootJSONMissing(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_store_runtime_fallback",
		WorkspaceID:            "ws_store_runtime_fallback",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		RepoID:                 "repo_store_runtime_fallback",
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_store_runtime_fallback",
		Status:                 "running",
		CreatedAt:              "2026-04-01T00:00:00Z",
		UpdatedAt:              "2026-04-01T00:00:00Z",
	}
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := s.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	runtimeSnapshot := *missionRun
	runtimeSnapshot.Status = "completed"
	runtimeSnapshot.CompletedAt = "2026-04-01T00:05:00Z"
	runtimeSnapshot.UpdatedAt = runtimeSnapshot.CompletedAt
	runtimeStatePath := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "state", "mission-run.json")
	if err := fsutil.WriteJSONAtomic(runtimeStatePath, &runtimeSnapshot, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(runtime snapshot): %v", err)
	}
	if err := os.Remove(rundir.MissionRunJSONPath(s.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root mission-run.json): %v", err)
	}

	loaded, err := s.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != "completed" || loaded.CompletedAt != runtimeSnapshot.CompletedAt {
		t.Fatalf("loaded = %+v, want runtime snapshot", loaded)
	}
}

func TestGetMissionRunFallsBackToWorkspaceRuntimeSnapshotWhenStateRootJSONIsStale(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_store_runtime_stale",
		WorkspaceID:            "ws_store_runtime_stale",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		RepoID:                 "repo_store_runtime_stale",
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_store_runtime_stale",
		Status:                 "running",
		CreatedAt:              "2026-04-01T00:00:00Z",
		UpdatedAt:              "2026-04-01T00:00:00Z",
	}
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := s.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(insert): %v", err)
	}

	runtimeSnapshot := *missionRun
	runtimeSnapshot.Status = "completed"
	runtimeSnapshot.CompletedAt = "2026-04-01T00:10:00Z"
	runtimeSnapshot.UpdatedAt = runtimeSnapshot.CompletedAt
	if err := s.UpsertMissionRunIndex(ctx, &runtimeSnapshot); err != nil {
		t.Fatalf("UpsertMissionRunIndex(): %v", err)
	}
	runtimeStatePath := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "state", "mission-run.json")
	if err := fsutil.WriteJSONAtomic(runtimeStatePath, &runtimeSnapshot, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(runtime snapshot): %v", err)
	}

	loaded, err := s.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != "completed" || loaded.CompletedAt != runtimeSnapshot.CompletedAt {
		t.Fatalf("loaded = %+v, want runtime snapshot", loaded)
	}
}

func TestListMissionRunsFallsBackToWorkspaceRuntimeSnapshotWhenStateRootJSONMissing(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_store_list_runtime_fallback",
		WorkspaceID:            "ws_store_list_runtime_fallback",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		RepoID:                 "repo_store_list_runtime_fallback",
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_store_list_runtime_fallback",
		Status:                 "running",
		CreatedAt:              "2026-04-01T00:00:00Z",
		UpdatedAt:              "2026-04-01T00:00:00Z",
	}
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := s.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	runtimeSnapshot := *missionRun
	runtimeSnapshot.Status = "completed"
	runtimeSnapshot.CompletedAt = "2026-04-01T00:05:00Z"
	runtimeSnapshot.UpdatedAt = runtimeSnapshot.CompletedAt
	if err := s.UpsertMissionRunIndex(ctx, &runtimeSnapshot); err != nil {
		t.Fatalf("UpsertMissionRunIndex(): %v", err)
	}
	runtimeStatePath := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "state", "mission-run.json")
	if err := fsutil.WriteJSONAtomic(runtimeStatePath, &runtimeSnapshot, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(runtime snapshot): %v", err)
	}
	if err := os.Remove(rundir.MissionRunJSONPath(s.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root mission-run.json): %v", err)
	}

	runs, err := s.ListMissionRuns(ctx, missionRun.WorkspaceID, 10)
	if err != nil {
		t.Fatalf("ListMissionRuns(): %v", err)
	}
	if len(runs) != 1 || runs[0].Status != "completed" || runs[0].CompletedAt != runtimeSnapshot.CompletedAt {
		t.Fatalf("ListMissionRuns() = %+v, want runtime snapshot", runs)
	}

	repoRuns, err := s.ListMissionRunsByRepo(ctx, missionRun.RepoID, 10)
	if err != nil {
		t.Fatalf("ListMissionRunsByRepo(): %v", err)
	}
	if len(repoRuns) != 1 || repoRuns[0].Status != "completed" || repoRuns[0].CompletedAt != runtimeSnapshot.CompletedAt {
		t.Fatalf("ListMissionRunsByRepo() = %+v, want runtime snapshot", repoRuns)
	}
}

func TestListMissionRunsFallsBackToWorkspaceRuntimeSnapshotWhenStateRootJSONIsStale(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_store_list_runtime_stale",
		WorkspaceID:            "ws_store_list_runtime_stale",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		RepoID:                 "repo_store_list_runtime_stale",
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash_store_list_runtime_stale",
		Status:                 "running",
		CreatedAt:              "2026-04-01T00:00:00Z",
		UpdatedAt:              "2026-04-01T00:00:00Z",
	}
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := s.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(insert): %v", err)
	}

	runtimeSnapshot := *missionRun
	runtimeSnapshot.Status = "completed"
	runtimeSnapshot.CompletedAt = "2026-04-01T00:10:00Z"
	runtimeSnapshot.UpdatedAt = runtimeSnapshot.CompletedAt
	if err := s.UpsertMissionRunIndex(ctx, &runtimeSnapshot); err != nil {
		t.Fatalf("UpsertMissionRunIndex(): %v", err)
	}
	runtimeStatePath := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "state", "mission-run.json")
	if err := fsutil.WriteJSONAtomic(runtimeStatePath, &runtimeSnapshot, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(runtime snapshot): %v", err)
	}

	runs, err := s.ListMissionRuns(ctx, missionRun.WorkspaceID, 10)
	if err != nil {
		t.Fatalf("ListMissionRuns(): %v", err)
	}
	if len(runs) != 1 || runs[0].Status != "completed" || runs[0].CompletedAt != runtimeSnapshot.CompletedAt {
		t.Fatalf("ListMissionRuns() = %+v, want runtime snapshot", runs)
	}

	repoRuns, err := s.ListMissionRunsByRepo(ctx, missionRun.RepoID, 10)
	if err != nil {
		t.Fatalf("ListMissionRunsByRepo(): %v", err)
	}
	if len(repoRuns) != 1 || repoRuns[0].Status != "completed" || repoRuns[0].CompletedAt != runtimeSnapshot.CompletedAt {
		t.Fatalf("ListMissionRunsByRepo() = %+v, want runtime snapshot", repoRuns)
	}
}

func TestStoreOpenErrorPaths(t *testing.T) {
	sentinel := errors.New("boom")
	if _, err := Open(t.TempDir(), Dependencies{
		EnsureDir: func(string, os.FileMode) error { return sentinel },
	}); !errors.Is(err, sentinel) {
		t.Fatalf("Open(ensure dir fail) = %v", err)
	}

	root := t.TempDir()
	if _, err := Open(root, Dependencies{
		EnsureDir:       func(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) },
		WriteJSONAtomic: func(string, any, os.FileMode) error { return sentinel },
		ReadJSON:        fsutil.ReadJSON,
		ReadDir:         os.ReadDir,
		FileExists:      fsutil.FileExists,
	}); err != nil {
		t.Fatalf("Open(simple filesystem store): %v", err)
	}
}

func TestDefaultDependenciesAndAppendNormalizedEventError(t *testing.T) {
	deps := DefaultDependencies()
	if deps.EnsureDir == nil || deps.WriteFileAtomic == nil || deps.WriteJSONAtomic == nil || deps.ReadJSON == nil || deps.AcquireLock == nil || deps.AcquireLockBlocking == nil {
		t.Fatalf("DefaultDependencies() = %#v", deps)
	}

	run := &schema.RunRecord{WorkspaceID: "ws", RunID: "run"}
	s := &Store{
		stateRoot: t.TempDir(),
		deps: Dependencies{
			OpenEventWriter: func(path string, perm os.FileMode) eventlog.Writer {
				return &fakeWriter{err: errors.New("write failed")}
			},
		},
	}
	if err := s.AppendNormalizedEvent(run, schema.ProviderEvent{Type: "provider.turn.started"}); err == nil {
		t.Fatal("AppendNormalizedEvent(write fail) error = nil, want failure")
	}

	temp := filepath.Join(t.TempDir(), "pid.json")
	if err := fsutil.WriteJSONAtomic(temp, map[string]int{"pid": 1}, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(): %v", err)
	}
}
