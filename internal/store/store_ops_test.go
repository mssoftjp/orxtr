package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	"github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"

	_ "modernc.org/sqlite"
)

// --------------- test helpers ---------------

func testStoreDeps() Dependencies {
	deps := DefaultDependencies()
	deps.WriteGitSnapshot = func(path string, s *schema.GitSnapshot) error {
		data, err := json.MarshalIndent(s, "", "  ")
		if err != nil {
			return err
		}
		return fsutil.WriteFileAtomic(path, append(data, '\n'), 0o600)
	}
	deps.StructuredResultSchema = func() []byte { return []byte(`{"type":"object"}`) }
	deps.OpenEventWriter = func(path string, perm os.FileMode) eventlog.Writer {
		return eventlog.NewJSONLFileWriter(path, perm)
	}
	return deps
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	root := t.TempDir()
	s, err := Open(root, testStoreDeps())
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func createTestRun(t *testing.T, s *Store, run *schema.RunRecord, promptHash string) {
	t.Helper()
	if promptHash == "" {
		promptHash = "test-prompt-hash"
	}
	if run.PromptHash == "" {
		run.PromptHash = promptHash
	}
	if err := s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(%s): %v", run.RunID, err)
	}
}

// --------------- from store_test.go ---------------

func TestCreatePreparedRunWritesRunCreatedEvent(t *testing.T) {
	s := openTestStore(t)

	run := &schema.RunRecord{
		RunID:         "run_test_created",
		WorkspaceID:   "ws_test_created",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "abc123",
	}
	if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	err := s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  "abc123",
	}, map[string]any{"provider": "codex"}, nil)
	if err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
	data, err := os.ReadFile(rundir.EventsNormPath(s.RunDir(run.WorkspaceID, run.RunID)))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	if !strings.Contains(string(data), `"type":"run.created"`) {
		t.Fatalf("normalized events do not contain run.created: %s", data)
	}
	if !fsutil.FileExists(rundir.RunLockPath(s.RunDir(run.WorkspaceID, run.RunID))) {
		t.Fatalf("run lock file was not created")
	}
}

func TestStoreGCResyncsSnapshotsAndDeletesMissingRunJSON(t *testing.T) {
	s := openTestStore(t)

	ctx := context.Background()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	missingRowRun := &schema.RunRecord{
		RunID:         "run_resync_missing_row",
		WorkspaceID:   "ws_resync",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		EndedAt:       schema.NowRFC3339(time.Now()),
		PromptHash:    "hash-one",
		ResultPath:    rundir.ResultJSONPath(s.RunDir("ws_resync", "run_resync_missing_row")),
	}
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   missingRowRun.WorkspaceID,
		WorkspaceRoot: missingRowRun.WorkspaceRoot,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	if err := os.MkdirAll(s.RunDir(missingRowRun.WorkspaceID, missingRowRun.RunID), 0o700); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}
	if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(s.RunDir(missingRowRun.WorkspaceID, missingRowRun.RunID)), missingRowRun, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(): %v", err)
	}

	missingSnapshotRun := &schema.RunRecord{
		RunID:         "run_resync_missing_snapshot",
		WorkspaceID:   "ws_resync",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		EndedAt:       schema.NowRFC3339(time.Now()),
		PromptHash:    "hash-two",
		ResultPath:    rundir.ResultJSONPath(s.RunDir("ws_resync", "run_resync_missing_snapshot")),
	}
	if err := s.UpsertRun(ctx, missingSnapshotRun); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := os.Remove(rundir.RunJSONPath(s.RunDir(missingSnapshotRun.WorkspaceID, missingSnapshotRun.RunID))); err != nil {
		t.Fatalf("Remove(run.json): %v", err)
	}

	if err := s.GC(ctx, 30); err != nil {
		t.Fatalf("GC(): %v", err)
	}

	resynced, err := s.GetRun(ctx, missingRowRun.RunID)
	if err != nil {
		t.Fatalf("GetRun(resynced): %v", err)
	}
	if resynced.RunID != missingRowRun.RunID {
		t.Fatalf("resynced RunID = %q, want %q", resynced.RunID, missingRowRun.RunID)
	}
	if _, err := s.GetRun(ctx, missingSnapshotRun.RunID); err == nil {
		t.Fatal("GetRun(missing snapshot) returned nil error, want not found")
	}
}

// --------------- from store_gc_test.go ---------------

func TestStoreGCDeletesExpiredTerminalRunsAndKeepsRecentRuns(t *testing.T) {
	s := openTestStore(t)

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	expired := &schema.RunRecord{
		RunID:         "run_expired_terminal",
		WorkspaceID:   "ws_gc",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-01-01T00:00:00Z",
		UpdatedAt:     "2026-01-01T00:00:00Z",
		EndedAt:       "2026-01-01T00:00:00Z",
		PromptHash:    "expiredhash",
	}
	recent := &schema.RunRecord{
		RunID:         "run_recent_active",
		WorkspaceID:   "ws_gc",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "recenthash",
	}
	createTestRun(t, s, expired, "expired prompt")
	createTestRun(t, s, recent, "recent prompt")
	if err := s.UpsertRun(context.Background(), expired); err != nil {
		t.Fatalf("UpsertRun(expired): %v", err)
	}
	if err := s.UpsertRun(context.Background(), recent); err != nil {
		t.Fatalf("UpsertRun(recent): %v", err)
	}

	if err := s.GC(context.Background(), 30); err != nil {
		t.Fatalf("GC(): %v", err)
	}
	if _, err := s.GetRun(context.Background(), expired.RunID); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("GetRun(expired) error code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}
	if _, err := s.GetRun(context.Background(), recent.RunID); err != nil {
		t.Fatalf("GetRun(recent): %v", err)
	}
	if fsutil.FileExists(s.RunDir(expired.WorkspaceID, expired.RunID)) {
		t.Fatalf("expired run dir %s still exists", s.RunDir(expired.WorkspaceID, expired.RunID))
	}
}

func TestStoreGCRetentionDeletionLeavesReadableTombstone(t *testing.T) {
	s := openTestStore(t)

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	expired := &schema.RunRecord{
		RunID:         "run_gc_tombstone",
		WorkspaceID:   "ws_gc_tombstone",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-01-01T00:00:00Z",
		UpdatedAt:     "2026-01-01T00:00:00Z",
		EndedAt:       "2026-01-01T00:00:00Z",
		PromptHash:    "gc-tombstone",
	}
	createTestRun(t, s, expired, expired.PromptHash)
	if err := s.UpsertRun(context.Background(), expired); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	if err := s.GC(context.Background(), 30); err != nil {
		t.Fatalf("GC(): %v", err)
	}

	_, err := s.GetRun(context.Background(), expired.RunID)
	if errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("GetRun() code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}
	if err == nil || !strings.Contains(err.Error(), "retention GC") {
		t.Fatalf("GetRun() err = %v, want retention GC tombstone message", err)
	}
}

// --------------- from store_gc_expiry_test.go ---------------

func TestStoreGCDeletesExpiredRunsAndRecoversOrphans(t *testing.T) {
	s := openTestStore(t)

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	expired := &schema.RunRecord{
		RunID:         "run_expired_gc",
		WorkspaceID:   "ws_gc_expired",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2020-01-01T00:00:00Z",
		UpdatedAt:     "2020-01-01T00:00:00Z",
		EndedAt:       "2020-01-01T00:00:00Z",
		PromptHash:    "expiredhash",
	}
	createTestRun(t, s, expired, expired.RunID)

	orphaned := &schema.RunRecord{
		RunID:         "run_orphaned_gc",
		WorkspaceID:   "ws_gc_orphaned",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     schema.NowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "orphanhash",
	}
	createTestRun(t, s, orphaned, orphaned.RunID)

	if err := s.GC(context.Background(), 1); err != nil {
		t.Fatalf("GC(): %v", err)
	}

	if _, err := s.GetRun(context.Background(), expired.RunID); err == nil {
		t.Fatal("expired run still exists after GC")
	}
	recovered, err := s.GetRun(context.Background(), orphaned.RunID)
	if err != nil {
		t.Fatalf("GetRun(orphaned): %v", err)
	}
	if recovered.RuntimeState != schema.RuntimeInterrupted || recovered.TaskState != schema.TaskRetryable {
		t.Fatalf("recovered state = %s/%s, want interrupted/retryable_error", recovered.RuntimeState, recovered.TaskState)
	}
	if recovered.ErrorCode != errs.CodeCancelFailed {
		t.Fatalf("ErrorCode = %q, want %q", recovered.ErrorCode, errs.CodeCancelFailed)
	}
}

// --------------- from store_misc_test.go ---------------

func TestStoreLatestRunFiltersAndPidAliveNullable(t *testing.T) {
	s := openTestStore(t)

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	workspaceID := "ws_latest_filters"

	runs := []*schema.RunRecord{
		{
			RunID:         "run_latest_completed",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			CreatedAt:     "2026-03-17T00:00:00Z",
			UpdatedAt:     "2026-03-17T00:00:00Z",
		},
		{
			RunID:         "run_latest_running",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     "2026-03-17T00:00:01Z",
			UpdatedAt:     "2026-03-17T00:00:01Z",
		},
		{
			RunID:         "run_latest_failed",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeFailed,
			TaskState:     schema.TaskRetryable,
			CreatedAt:     "2026-03-17T00:00:02Z",
			UpdatedAt:     "2026-03-17T00:00:02Z",
		},
	}
	for _, run := range runs {
		createTestRun(t, s, run, run.RunID)
		if err := s.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(%s): %v", run.RunID, err)
		}
	}

	latestAny, err := s.LatestRun(context.Background(), workspaceID, false, false)
	if err != nil {
		t.Fatalf("LatestRun(any): %v", err)
	}
	if latestAny.RunID != "run_latest_failed" {
		t.Fatalf("LatestRun(any) = %q, want run_latest_failed", latestAny.RunID)
	}

	latestTerminal, err := s.LatestRun(context.Background(), workspaceID, true, false)
	if err != nil {
		t.Fatalf("LatestRun(terminal): %v", err)
	}
	if latestTerminal.RunID != "run_latest_failed" {
		t.Fatalf("LatestRun(terminal) = %q, want run_latest_failed", latestTerminal.RunID)
	}

	latestActive, err := s.LatestRun(context.Background(), workspaceID, false, true)
	if err != nil {
		t.Fatalf("LatestRun(active): %v", err)
	}
	if latestActive.RunID != "run_latest_running" {
		t.Fatalf("LatestRun(active) = %q, want run_latest_running", latestActive.RunID)
	}

	if PIDAliveNullable(sql.NullInt64{}, fsutil.PIDAlive) {
		t.Fatal("PIDAliveNullable(invalid) = true, want false")
	}
	if !PIDAliveNullable(sql.NullInt64{Int64: int64(os.Getpid()), Valid: true}, fsutil.PIDAlive) {
		t.Fatal("PIDAliveNullable(current pid) = false, want true")
	}
}

func TestStoreGCExpiresOldRunsAndRecoversStaleActiveRun(t *testing.T) {
	s := openTestStore(t)

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	workspaceID := "ws_gc_expire_recover"

	expired := &schema.RunRecord{
		RunID:         "run_gc_expired",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-01-01T00:00:00Z",
		UpdatedAt:     "2026-01-01T00:00:00Z",
		EndedAt:       "2026-01-01T00:00:00Z",
		PromptHash:    "expiredhash",
	}
	createTestRun(t, s, expired, expired.PromptHash)
	if err := s.UpsertRun(context.Background(), expired); err != nil {
		t.Fatalf("UpsertRun(expired): %v", err)
	}

	stale := &schema.RunRecord{
		RunID:         "run_gc_stale",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskInProgress,
		SupervisorPID: 999999,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "stalehash",
	}
	createTestRun(t, s, stale, stale.PromptHash)
	if err := s.UpsertRun(context.Background(), stale); err != nil {
		t.Fatalf("UpsertRun(stale): %v", err)
	}

	if err := s.GC(context.Background(), 30); err != nil {
		t.Fatalf("GC(): %v", err)
	}
	if _, err := s.GetRun(context.Background(), expired.RunID); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("GetRun(expired) error code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}
	recovered, err := s.GetRun(context.Background(), stale.RunID)
	if err != nil {
		t.Fatalf("GetRun(stale): %v", err)
	}
	if recovered.RuntimeState != schema.RuntimeInterrupted || recovered.TaskState != schema.TaskRetryable {
		t.Fatalf("recovered state = %s/%s, want interrupted/retryable_error", recovered.RuntimeState, recovered.TaskState)
	}
	if recovered.ErrorCode != errs.CodeCancelFailed {
		t.Fatalf("recovered ErrorCode = %q, want %q", recovered.ErrorCode, errs.CodeCancelFailed)
	}
}

func TestCreatePreparedRunWritesCompiledArtifacts(t *testing.T) {
	s := openTestStore(t)

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	workspaceID := "ws_compiled_artifacts"

	run := &schema.RunRecord{
		RunID:         "run_prepared_artifacts",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "preparedhash",
	}
	compiled := schema.CompileResult{
		Prompt:      []byte("compiled prompt"),
		ContextJSON: []byte(`{"provider":"codex","mode":"inspect"}`),
		PromptHash:  run.PromptHash,
	}
	gitBefore := &schema.GitSnapshot{Branch: "main", Head: "abc123", Dirty: true, Modified: []string{"README.md"}}
	if err := s.CreatePreparedRun(context.Background(), run, compiled, map[string]any{"provider": "codex"}, gitBefore); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
	runDir := s.RunDir(run.WorkspaceID, run.RunID)
	for _, path := range []string{
		rundir.PromptCompiledPath(runDir),
		rundir.ContextJSONPath(runDir),
		rundir.PromptHashPath(runDir),
		rundir.SchemaJSONPath(runDir),
		rundir.GitBeforePath(runDir),
		rundir.RawEventsPath(runDir),
		rundir.StderrLogPath(runDir),
		rundir.EventsNormPath(runDir),
		rundir.RunJSONPath(runDir),
	} {
		if !fsutil.FileExists(path) {
			t.Fatalf("expected %s to exist", path)
		}
	}
	promptData, err := os.ReadFile(rundir.PromptCompiledPath(runDir))
	if err != nil {
		t.Fatalf("ReadFile(prompt): %v", err)
	}
	if string(promptData) != "compiled prompt" {
		t.Fatalf("prompt = %q, want compiled prompt", string(promptData))
	}
	gitData, err := os.ReadFile(rundir.GitBeforePath(runDir))
	if err != nil {
		t.Fatalf("ReadFile(gitBefore): %v", err)
	}
	if !strings.Contains(string(gitData), `"branch": "main"`) {
		t.Fatalf("git.before = %q", string(gitData))
	}
}

// --------------- from store_more_test.go ---------------

func TestStoreOpenConfigAndWorkspaceLockLifecycle(t *testing.T) {
	s := openTestStore(t)

	for _, path := range []string{
		s.Root(),
		filepath.Join(s.Root(), "rules"),
		filepath.Join(s.Root(), "state", "workspaces"),
		filepath.Join(s.Root(), "state", "index.sqlite"),
	} {
		if !fsutil.FileExists(path) {
			t.Fatalf("expected %s to exist", path)
		}
	}

	var busyTimeout int
	if err := s.DB().QueryRow(`pragma busy_timeout;`).Scan(&busyTimeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", busyTimeout)
	}
	var foreignKeys int
	if err := s.DB().QueryRow(`pragma foreign_keys;`).Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}

	lock, err := s.WorkspaceLock("ws_more_lock")
	if err != nil {
		t.Fatalf("WorkspaceLock(): %v", err)
	}
	lockPath := rundir.WorkspaceActiveLock(s.WorkspaceDir("ws_more_lock"))
	pidData, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("ReadFile(lock): %v", err)
	}
	if string(pidData) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("lock pid = %q, want %d", string(pidData), os.Getpid())
	}
	if _, err := s.WorkspaceLock("ws_more_lock"); err == nil {
		t.Fatal("WorkspaceLock(contention) should return error")
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("WorkspaceLock.Close(): %v", err)
	}
	secondLock, err := s.WorkspaceLock("ws_more_lock")
	if err != nil {
		t.Fatalf("WorkspaceLock(reacquire): %v", err)
	}
	if err := secondLock.Close(); err != nil {
		t.Fatalf("WorkspaceLock(reacquire).Close(): %v", err)
	}
}

func TestStoreEnsureWorkspaceUpsertRunUnlockedAndCreatePreparedRunError(t *testing.T) {
	s := openTestStore(t)

	ctx := context.Background()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace-one")
	workspaceRootUpdated := filepath.Join(t.TempDir(), "workspace-two")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspaceRoot): %v", err)
	}
	if err := os.MkdirAll(workspaceRootUpdated, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspaceRootUpdated): %v", err)
	}
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   "ws_more_upsert",
		WorkspaceRoot: workspaceRoot,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(first): %v", err)
	}
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   "ws_more_upsert",
		WorkspaceRoot: workspaceRootUpdated,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(update): %v", err)
	}

	var storedRoot string
	if err := s.DB().QueryRowContext(ctx, `select workspace_root from workspaces where workspace_id = ?`, "ws_more_upsert").Scan(&storedRoot); err != nil {
		t.Fatalf("query workspace root: %v", err)
	}
	if storedRoot != workspaceRootUpdated {
		t.Fatalf("workspace_root = %q, want %q", storedRoot, workspaceRootUpdated)
	}

	run := &schema.RunRecord{
		RunID:             "run_more_upsert",
		WorkspaceID:       "ws_more_upsert",
		WorkspaceRoot:     workspaceRootUpdated,
		InvocationCWD:     workspaceRootUpdated,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session-one",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeRunning,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         "2026-03-17T00:00:00Z",
		StartedAt:         "2026-03-17T00:00:01Z",
		UpdatedAt:         "2026-03-17T00:00:02Z",
		PromptHash:        "hash-more-upsert",
		ResultPath:        filepath.Join(s.RunDir("ws_more_upsert", "run_more_upsert"), "result.json"),
	}
	if err := s.UpsertRunUnlocked(ctx, run); err != nil {
		t.Fatalf("UpsertRunUnlocked(insert): %v", err)
	}

	run.ProviderSessionID = "session-two"
	run.RuntimeState = schema.RuntimeCompleted
	run.TaskState = schema.TaskDone
	run.UpdatedAt = "2026-03-17T00:00:03Z"
	run.EndedAt = "2026-03-17T00:00:03Z"
	run.ErrorCode = errs.CodeInternal
	run.ErrorMessage = "done"
	if err := s.UpsertRunUnlocked(ctx, run); err != nil {
		t.Fatalf("UpsertRunUnlocked(update): %v", err)
	}

	var sessionID sql.NullString
	var runtimeState, taskState string
	var resultPath sql.NullString
	if err := s.DB().QueryRowContext(
		ctx,
		`select provider_session_id, runtime_state, task_state, result_path from runs where run_id = ?`,
		run.RunID,
	).Scan(&sessionID, &runtimeState, &taskState, &resultPath); err != nil {
		t.Fatalf("query run row: %v", err)
	}
	if !sessionID.Valid || sessionID.String != "session-two" {
		t.Fatalf("provider_session_id = %#v, want session-two", sessionID)
	}
	if runtimeState != schema.RuntimeCompleted || taskState != schema.TaskDone {
		t.Fatalf("run state = %s/%s, want completed/done", runtimeState, taskState)
	}
	if !resultPath.Valid || resultPath.String != run.ResultPath {
		t.Fatalf("result_path = %#v, want %q", resultPath, run.ResultPath)
	}

	var snapshot schema.RunRecord
	if err := fsutil.ReadJSON(rundir.RunJSONPath(s.RunDir(run.WorkspaceID, run.RunID)), &snapshot); err != nil {
		t.Fatalf("ReadJSON(run snapshot): %v", err)
	}
	if snapshot.ProviderSessionID != "session-two" || snapshot.RuntimeState != schema.RuntimeCompleted {
		t.Fatalf("snapshot = %+v, want updated provider session and runtime state", snapshot)
	}

	badRun := &schema.RunRecord{
		RunID:         "run_more_bad_prepared",
		WorkspaceID:   "ws_more_bad_prepared",
		WorkspaceRoot: workspaceRootUpdated,
		InvocationCWD: workspaceRootUpdated,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "hash-bad-prepared",
	}
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   badRun.WorkspaceID,
		WorkspaceRoot: badRun.WorkspaceRoot,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(bad run): %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.RunDir(badRun.WorkspaceID, badRun.RunID)), 0o700); err != nil {
		t.Fatalf("MkdirAll(run parent): %v", err)
	}
	if err := os.WriteFile(s.RunDir(badRun.WorkspaceID, badRun.RunID), []byte("not-a-directory"), 0o600); err != nil {
		t.Fatalf("WriteFile(run dir as file): %v", err)
	}
	if err := s.CreatePreparedRun(ctx, badRun, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  badRun.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err == nil {
		t.Fatal("CreatePreparedRun(bad run dir) should return error")
	}
	if _, err := s.GetRun(ctx, badRun.RunID); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("GetRun(bad run) error code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}
}

func TestStoreConfigureDBClosedDB(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "closed.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open(): %v", err)
	}
	s := OpenWithDB(t.TempDir(), db, testStoreDeps())
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close(): %v", err)
	}
	if err := s.ConfigureDB(); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ConfigureDB(closed) error code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
}

func TestStoreResyncRunsImportsDeletesAndExpires(t *testing.T) {
	s := openTestStore(t)

	ctx := context.Background()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspaceRoot): %v", err)
	}

	rowOnly := &schema.RunRecord{
		RunID:         "run_more_row_only",
		WorkspaceID:   "ws_more_resync",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-17T00:00:00Z",
		UpdatedAt:     "2026-03-17T00:00:00Z",
		EndedAt:       "2026-03-17T00:00:00Z",
		PromptHash:    "row-only-hash",
	}
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   rowOnly.WorkspaceID,
		WorkspaceRoot: rowOnly.WorkspaceRoot,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(row only): %v", err)
	}
	if err := s.UpsertRunUnlocked(ctx, rowOnly); err != nil {
		t.Fatalf("UpsertRunUnlocked(row only): %v", err)
	}
	if err := os.Remove(rundir.RunJSONPath(s.RunDir(rowOnly.WorkspaceID, rowOnly.RunID))); err != nil {
		t.Fatalf("Remove(rowOnly run.json): %v", err)
	}

	orphanDir := s.RunDir("ws_more_resync", "run_more_orphan")
	if err := os.MkdirAll(orphanDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(orphanDir): %v", err)
	}
	if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(orphanDir), &schema.RunRecord{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-17T00:00:01Z",
		UpdatedAt:     "2026-03-17T00:00:01Z",
		EndedAt:       "2026-03-17T00:00:01Z",
		PromptHash:    "orphan-hash",
	}, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(orphan): %v", err)
	}

	skippedDir := s.RunDir("ws_more_resync", "run_more_skipped")
	if err := os.MkdirAll(skippedDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(skippedDir): %v", err)
	}
	if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(skippedDir), &schema.RunRecord{
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-17T00:00:02Z",
		UpdatedAt:     "2026-03-17T00:00:02Z",
		EndedAt:       "2026-03-17T00:00:02Z",
		PromptHash:    "skipped-hash",
	}, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(skipped): %v", err)
	}

	expiredDir := s.RunDir("ws_more_resync", "run_more_expired")
	if err := os.MkdirAll(expiredDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(expiredDir): %v", err)
	}
	if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(expiredDir), &schema.RunRecord{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-01-01T00:00:00Z",
		UpdatedAt:     "2026-01-01T00:00:00Z",
		EndedAt:       "2026-01-01T00:00:00Z",
		PromptHash:    "expired-hash",
	}, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(expired): %v", err)
	}

	cutoff := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	if err := s.ResyncRuns(ctx, cutoff); err != nil {
		t.Fatalf("ResyncRuns(): %v", err)
	}

	if _, err := s.GetRun(ctx, rowOnly.RunID); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("GetRun(row only) error code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}

	orphan, err := s.GetRun(ctx, "run_more_orphan")
	if err != nil {
		t.Fatalf("GetRun(orphan): %v", err)
	}
	if orphan.RunID != "run_more_orphan" || orphan.WorkspaceID != "ws_more_resync" {
		t.Fatalf("orphan identity = %s/%s, want run_more_orphan/ws_more_resync", orphan.RunID, orphan.WorkspaceID)
	}
	if orphan.ResultPath != rundir.ResultJSONPath(s.RunDir(orphan.WorkspaceID, orphan.RunID)) {
		t.Fatalf("orphan ResultPath = %q, want default result path", orphan.ResultPath)
	}

	if _, err := s.GetRun(ctx, "run_more_skipped"); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("GetRun(skipped) error code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}
	if fsutil.FileExists(expiredDir) {
		t.Fatalf("expired run dir %s still exists", expiredDir)
	}

	if !IsExpiredTerminalRun(&schema.RunRecord{
		RuntimeState: schema.RuntimeCompleted,
		EndedAt:      "2026-01-01T00:00:00Z",
	}, cutoff) {
		t.Fatal("IsExpiredTerminalRun(old terminal) = false, want true")
	}
	if IsExpiredTerminalRun(&schema.RunRecord{
		RuntimeState: schema.RuntimeRunning,
		EndedAt:      "2026-01-01T00:00:00Z",
	}, cutoff) {
		t.Fatal("IsExpiredTerminalRun(non-terminal) = true, want false")
	}
	if IsExpiredTerminalRun(&schema.RunRecord{
		RuntimeState: schema.RuntimeCompleted,
		EndedAt:      "not-a-time",
	}, cutoff) {
		t.Fatal("IsExpiredTerminalRun(invalid time) = true, want false")
	}
}

func TestStoreGCEdgeCases(t *testing.T) {
	s := openTestStore(t)

	ctx := context.Background()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspaceRoot): %v", err)
	}

	liveRun := &schema.RunRecord{
		RunID:         "run_more_gc_live",
		WorkspaceID:   "ws_more_gc",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskInProgress,
		SupervisorPID: os.Getpid(),
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "gc-live-hash",
	}
	createTestRun(t, s, liveRun, liveRun.PromptHash)
	if err := s.UpsertRun(ctx, liveRun); err != nil {
		t.Fatalf("UpsertRun(live): %v", err)
	}

	invalidEnded := &schema.RunRecord{
		RunID:         "run_more_gc_invalid_ended",
		WorkspaceID:   "ws_more_gc",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		EndedAt:       "bad-time",
		PromptHash:    "gc-invalid-ended-hash",
	}
	createTestRun(t, s, invalidEnded, invalidEnded.PromptHash)
	if err := s.UpsertRun(ctx, invalidEnded); err != nil {
		t.Fatalf("UpsertRun(invalidEnded): %v", err)
	}

	orphanDir := s.RunDir("ws_more_gc", "run_more_gc_orphan")
	if err := os.MkdirAll(orphanDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(orphanDir): %v", err)
	}
	if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(orphanDir), &schema.RunRecord{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		EndedAt:       schema.NowRFC3339(time.Now()),
		PromptHash:    "gc-orphan-hash",
	}, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(gc orphan): %v", err)
	}

	if err := s.GC(ctx, 30); err != nil {
		t.Fatalf("GC(): %v", err)
	}

	liveAfter, err := s.GetRun(ctx, liveRun.RunID)
	if err != nil {
		t.Fatalf("GetRun(live): %v", err)
	}
	if liveAfter.RuntimeState != schema.RuntimeRunning || liveAfter.TaskState != schema.TaskInProgress {
		t.Fatalf("live run state = %s/%s, want running/in_progress", liveAfter.RuntimeState, liveAfter.TaskState)
	}

	invalidAfter, err := s.GetRun(ctx, invalidEnded.RunID)
	if err != nil {
		t.Fatalf("GetRun(invalidEnded): %v", err)
	}
	if invalidAfter.RuntimeState != schema.RuntimeCompleted {
		t.Fatalf("invalid-ended run state = %s, want completed", invalidAfter.RuntimeState)
	}

	orphanAfter, err := s.GetRun(ctx, "run_more_gc_orphan")
	if err != nil {
		t.Fatalf("GetRun(gc orphan): %v", err)
	}
	if orphanAfter.WorkspaceID != "ws_more_gc" {
		t.Fatalf("gc orphan WorkspaceID = %q, want ws_more_gc", orphanAfter.WorkspaceID)
	}
}

// --------------- from store_rules_more_test.go (store portion) ---------------

func TestStoreCoverageRealBranches(t *testing.T) {
	newRun := func(runID, workspaceID, workspaceRoot string) *schema.RunRecord {
		return &schema.RunRecord{
			RunID:         runID,
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			PromptHash:    runID,
		}
	}

	t.Run("create prepared run blocked leaf paths", func(t *testing.T) {
		s := openTestStore(t)
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		compiled := schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  "hash",
		}

		cases := []struct {
			name      string
			blocker   func(runDir string) string
			gitBefore *schema.GitSnapshot
		}{
			{
				name:    "prompt hash",
				blocker: func(runDir string) string { return rundir.PromptHashPath(runDir) },
			},
			{
				name:    "schema",
				blocker: func(runDir string) string { return rundir.SchemaJSONPath(runDir) },
			},
			{
				name:      "git before",
				blocker:   func(runDir string) string { return rundir.GitBeforePath(runDir) },
				gitBefore: &schema.GitSnapshot{Branch: "main", Head: "abc123"},
			},
			{
				name:    "raw events",
				blocker: func(runDir string) string { return rundir.RawEventsPath(runDir) },
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				run := newRun("run_block_"+strings.ReplaceAll(tc.name, " ", "_"), "ws_block_"+strings.ReplaceAll(tc.name, " ", "_"), workspaceRoot)
				runDir := s.RunDir(run.WorkspaceID, run.RunID)
				if err := os.MkdirAll(runDir, 0o700); err != nil {
					t.Fatalf("MkdirAll(runDir): %v", err)
				}
				blocker := tc.blocker(runDir)
				if err := os.MkdirAll(blocker, 0o700); err != nil {
					t.Fatalf("MkdirAll(blocker): %v", err)
				}
				if err := s.CreatePreparedRun(context.Background(), run, compiled, map[string]any{"provider": "codex"}, tc.gitBefore); err == nil {
					t.Fatalf("CreatePreparedRun(%s) should return error", tc.name)
				}
			})
		}
	})

	t.Run("get run invalid snapshot and latest run closed db", func(t *testing.T) {
		s := openTestStore(t)
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		run := newRun("run_invalid_snapshot", "ws_invalid_snapshot", workspaceRoot)
		createTestRun(t, s, run, "")
		if err := os.WriteFile(rundir.RunJSONPath(s.RunDir(run.WorkspaceID, run.RunID)), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile(run.json invalid): %v", err)
		}
		if _, err := s.GetRun(context.Background(), run.RunID); err == nil {
			t.Fatal("GetRun(invalid snapshot) should return error")
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close(): %v", err)
		}
		if _, err := s.LatestRun(context.Background(), run.WorkspaceID, false, false); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("LatestRun(closed db) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("gc and resync recovery branches", func(t *testing.T) {
		s := openTestStore(t)
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}

		terminal := newRun("run_terminal_no_end", "ws_gc_real", workspaceRoot)
		terminal.RuntimeState = schema.RuntimeCompleted
		terminal.TaskState = schema.TaskDone
		createTestRun(t, s, terminal, "")
		if err := s.GC(context.Background(), 1); err != nil {
			t.Fatalf("GC(skip missing endedAt): %v", err)
		}
		if _, err := s.GetRun(context.Background(), terminal.RunID); err != nil {
			t.Fatalf("GetRun(terminal after gc): %v", err)
		}

		staleMissing := newRun("run_stale_missing_snapshot", "ws_gc_missing", workspaceRoot)
		staleMissing.RuntimeState = schema.RuntimeRunning
		staleMissing.TaskState = schema.TaskInProgress
		staleMissing.LastEventAt = schema.NowRFC3339(time.Now().Add(-10 * time.Minute))
		createTestRun(t, s, staleMissing, "")
		if err := os.Remove(rundir.RunJSONPath(s.RunDir(staleMissing.WorkspaceID, staleMissing.RunID))); err != nil {
			t.Fatalf("Remove(run.json): %v", err)
		}
		if err := s.GC(context.Background(), 1); err != nil {
			t.Fatalf("GC(stale missing snapshot): %v", err)
		}
		if _, err := s.GetRun(context.Background(), staleMissing.RunID); errs.Code(err) != errs.CodeRunNotFound {
			t.Fatalf("GetRun(stale missing snapshot) code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
		}

		staleBlocked := newRun("run_stale_upsert_blocked", "ws_gc_blocked", workspaceRoot)
		staleBlocked.RuntimeState = schema.RuntimeRunning
		staleBlocked.TaskState = schema.TaskInProgress
		staleBlocked.LastEventAt = schema.NowRFC3339(time.Now().Add(-10 * time.Minute))
		createTestRun(t, s, staleBlocked, "")
		lockPath := rundir.RunLockPath(s.RunDir(staleBlocked.WorkspaceID, staleBlocked.RunID))
		if err := os.Remove(lockPath); err != nil {
			t.Fatalf("Remove(lock): %v", err)
		}
		if err := os.MkdirAll(lockPath, 0o700); err != nil {
			t.Fatalf("MkdirAll(lock blocker): %v", err)
		}
		if err := s.GC(context.Background(), 1); err == nil {
			t.Fatal("GC(stale upsert blocked) should return error")
		}

		workspacesRoot := filepath.Join(s.Root(), "state", "workspaces")
		if err := os.MkdirAll(filepath.Join(workspacesRoot, "ws_bad_runs"), 0o700); err != nil {
			t.Fatalf("MkdirAll(ws_bad_runs): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspacesRoot, "ws_bad_runs", "runs"), []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(runs blocker): %v", err)
		}
		if err := s.ResyncRuns(context.Background(), time.Now()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(read run dirs) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("resync orphan ensure workspace and upsert failures", func(t *testing.T) {
		s := openTestStore(t)
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}

		alphaRunDir := filepath.Join(s.WorkspaceDir("aaa_source"), "runs", "run_orphan_ensure_workspace")
		if err := os.MkdirAll(alphaRunDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(alphaRunDir): %v", err)
		}
		if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(alphaRunDir), schema.RunRecord{
			RunID:         "run_orphan_ensure_workspace",
			WorkspaceID:   "aaa_source",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			EndedAt:       schema.NowRFC3339(time.Now()),
			PromptHash:    "orphan-ensure-workspace",
		}, 0o600); err != nil {
			t.Fatalf("WriteJSONAtomic(orphan ensure workspace): %v", err)
		}
		if _, err := s.DB().Exec(`pragma foreign_keys = off`); err != nil {
			t.Fatalf("pragma foreign_keys off: %v", err)
		}
		if _, err := s.DB().Exec(`drop table workspaces`); err != nil {
			t.Fatalf("drop table workspaces: %v", err)
		}
		if err := s.ResyncRuns(context.Background(), time.Now().Add(-24*time.Hour)); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(ensure workspace fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
		_ = s.Close()

		s = openTestStore(t)
		workspaceRoot = filepath.Join(t.TempDir(), "workspace2")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace2): %v", err)
		}
		alphaRunDir = filepath.Join(s.WorkspaceDir("aaa_source"), "runs", "run_orphan_upsert")
		if err := os.MkdirAll(alphaRunDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(alphaRunDir second): %v", err)
		}
		if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(alphaRunDir), schema.RunRecord{
			RunID:         "run_orphan_upsert",
			WorkspaceID:   "zzz_blocked",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			EndedAt:       schema.NowRFC3339(time.Now()),
			PromptHash:    "orphan-upsert",
		}, 0o600); err != nil {
			t.Fatalf("WriteJSONAtomic(orphan upsert): %v", err)
		}
		blockedRunsDir := filepath.Join(s.WorkspaceDir("zzz_blocked"), "runs")
		if err := os.MkdirAll(filepath.Dir(blockedRunsDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(blocked runs parent): %v", err)
		}
		if err := os.WriteFile(blockedRunsDir, []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(blocked runs dir): %v", err)
		}
		if err := s.ResyncRuns(context.Background(), time.Now().Add(-24*time.Hour)); err == nil {
			t.Fatal("ResyncRuns(orphan upsert fail) expected error")
		}
	})
}
