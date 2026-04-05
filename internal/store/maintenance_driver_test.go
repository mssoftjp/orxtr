package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestStoreMaintenanceDriverBranches(t *testing.T) {
	t.Run("append normalized event marshal failure", func(t *testing.T) {
		s := openTestStore(t)
		run := &schema.RunRecord{
			RunID:         "run_store_marshal_failure",
			WorkspaceID:   "ws_store_marshal_failure",
			WorkspaceRoot: t.TempDir(),
			InvocationCWD: t.TempDir(),
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			EndedAt:       schema.NowRFC3339(time.Now()),
			PromptHash:    "marshal-failure",
		}
		if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		createTestRun(t, s, run, "")
		if err := s.AppendNormalizedEvent(run, schema.ProviderEvent{
			Type:    "runtime.state.changed",
			Payload: map[string]any{"bad": func() {}},
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("AppendNormalizedEvent(marshal) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("closed store read write helpers", func(t *testing.T) {
		s := openTestStore(t)
		run := &schema.RunRecord{
			RunID:         "run_closed_db_helpers",
			WorkspaceID:   "ws_closed_db_helpers",
			WorkspaceRoot: t.TempDir(),
			InvocationCWD: t.TempDir(),
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			EndedAt:       schema.NowRFC3339(time.Now()),
			PromptHash:    "closed-db-helpers",
		}
		if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		createTestRun(t, s, run, "")
		if err := s.Close(); err != nil {
			t.Fatalf("Close(): %v", err)
		}
		if _, err := s.GetRun(context.Background(), run.RunID); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GetRun(closed db) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
		if err := s.GC(context.Background(), 1); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GC(closed db) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
		if err := s.UpsertRun(context.Background(), run); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("UpsertRun(closed db) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("upsert run unlocked on closed store", func(t *testing.T) {
		s := openTestStore(t)
		run := &schema.RunRecord{
			RunID:         "run_upsert_closed_db",
			WorkspaceID:   "ws_upsert_closed_db",
			WorkspaceRoot: t.TempDir(),
			InvocationCWD: t.TempDir(),
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			PromptHash:    "upserthash",
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close(): %v", err)
		}
		if err := s.UpsertRunUnlocked(context.Background(), run); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("UpsertRunUnlocked(closed store) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("append normalized event filesystem failure", func(t *testing.T) {
		s := openTestStore(t)
		run := &schema.RunRecord{RunID: "run_event_open_fail", WorkspaceID: "ws_event_open_fail"}
		runDir := s.RunDir(run.WorkspaceID, run.RunID)
		if err := os.MkdirAll(filepath.Dir(runDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(parent): %v", err)
		}
		if err := os.WriteFile(runDir, []byte("not a dir"), 0o600); err != nil {
			t.Fatalf("WriteFile(runDir blocker): %v", err)
		}
		if err := s.AppendNormalizedEvent(run, schema.ProviderEvent{Type: "runtime.state.changed"}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("AppendNormalizedEvent(open fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("create prepared run fails when run.created event append fails", func(t *testing.T) {
		now := time.Now().UTC()
		deps := testStoreDeps()
		deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer {
			return &fakeWriter{err: errors.New("event write failed")}
		}
		s, err := Open(t.TempDir(), deps)
		if err != nil {
			t.Fatalf("Open(): %v", err)
		}
		defer func() { _ = s.Close() }()

		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_created_event_fail",
			WorkspaceID:   "ws_created_event_fail",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "created-event-fail",
		}
		if err := s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("CreatePreparedRun(run.created fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("create prepared run fails on closed store", func(t *testing.T) {
		s := openTestStore(t)
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_closed_store",
			WorkspaceID:   "ws_closed_store",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			PromptHash:    "closedhash",
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close(): %v", err)
		}
		if err := s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("CreatePreparedRun(closed store) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("create prepared run preserves early artifacts when run json path is blocked", func(t *testing.T) {
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		root := t.TempDir()
		run := &schema.RunRecord{
			RunID:         "run_blocked_run_json",
			WorkspaceID:   "ws_blocked_run_json",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			PromptHash:    "blocked-run-json-hash",
		}
		var runJSONPath string
		deps := testStoreDeps()
		origWriteJSONAtomic := deps.WriteJSONAtomic
		deps.WriteJSONAtomic = func(path string, value any, perm os.FileMode) error {
			if runJSONPath != "" && path == runJSONPath {
				return errors.New("run json blocked")
			}
			return origWriteJSONAtomic(path, value, perm)
		}
		s, err := Open(root, deps)
		if err != nil {
			t.Fatalf("Open(): %v", err)
		}
		defer func() { _ = s.Close() }()
		runDir := s.RunDir(run.WorkspaceID, run.RunID)
		runJSONPath = rundir.RunJSONPath(runDir)

		err = s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, &schema.GitSnapshot{
			Branch:   "main",
			Head:     "abcdef0",
			Modified: []string{"README.md"},
		})
		if err == nil {
			t.Fatal("CreatePreparedRun(blocked run.json) error = nil, want failure")
		}

		for _, path := range []string{
			rundir.PromptCompiledPath(runDir),
			rundir.ContextJSONPath(runDir),
			rundir.PromptHashPath(runDir),
			rundir.SchemaJSONPath(runDir),
			rundir.GitBeforePath(runDir),
			rundir.RawEventsPath(runDir),
			rundir.StderrLogPath(runDir),
			rundir.EventsNormPath(runDir),
		} {
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("expected %s to exist before blocked run.json failure: %v", path, statErr)
			}
		}
	})

	t.Run("gc early error branches", func(t *testing.T) {
		newStore := func(connector *scriptedConnector, deps Dependencies) *Store {
			t.Helper()
			return OpenWithDB(t.TempDir(), sql.OpenDB(connector), deps)
		}

		scanStore := newStore(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id", "runtime_state", "ended_at", "supervisor_pid", "provider_pid"},
				values:  [][]driver.Value{{nil, "ws1", schema.RuntimeCompleted, "2000-01-01T00:00:00Z", nil, nil}},
			},
		}}}, testStoreDeps())
		defer func() { _ = scanStore.DB().Close() }()
		if err := scanStore.GC(context.Background(), 1); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GC(scan error) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}

		nextStore := newStore(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id", "runtime_state", "ended_at", "supervisor_pid", "provider_pid"},
				nextErr: errors.New("gc next failed"),
			},
		}}}, testStoreDeps())
		defer func() { _ = nextStore.DB().Close() }()
		if err := nextStore.GC(context.Background(), 1); err == nil || !strings.Contains(err.Error(), "gc next failed") {
			t.Fatalf("GC(rows.Err) err = %v, want next failure", err)
		}

		closeDeps := testStoreDeps()
		closeDeps.RowsClose = func(*sql.Rows) error { return errors.New("gc close failed") }
		closeStore := newStore(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id", "runtime_state", "ended_at", "supervisor_pid", "provider_pid"},
			},
		}}}, closeDeps)
		defer func() { _ = closeStore.DB().Close() }()
		if err := closeStore.GC(context.Background(), 1); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GC(close error) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("resync early error branches", func(t *testing.T) {
		queryStore := OpenWithDB(t.TempDir(), sql.OpenDB(&scriptedConnector{
			queries: []scriptedQuery{{err: errors.New("query failed")}},
		}), testStoreDeps())
		defer func() { _ = queryStore.DB().Close() }()
		if err := queryStore.ResyncRuns(context.Background(), time.Now()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(query error) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}

		scanStore := OpenWithDB(t.TempDir(), sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id"},
				values:  [][]driver.Value{{"run1", nil}},
			},
		}}}), testStoreDeps())
		defer func() { _ = scanStore.DB().Close() }()
		if err := scanStore.ResyncRuns(context.Background(), time.Now()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(scan error) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}

		nextStore := OpenWithDB(t.TempDir(), sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id"},
				nextErr: errors.New("resync next failed"),
			},
		}}}), testStoreDeps())
		defer func() { _ = nextStore.DB().Close() }()
		if err := nextStore.ResyncRuns(context.Background(), time.Now()); err == nil || !strings.Contains(err.Error(), "resync next failed") {
			t.Fatalf("ResyncRuns(rows.Err) err = %v, want next failure", err)
		}

		closeDeps := testStoreDeps()
		closeDeps.RowsClose = func(*sql.Rows) error { return errors.New("resync close failed") }
		closeStore := OpenWithDB(t.TempDir(), sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{columns: []string{"run_id", "workspace_id"}},
		}}}), closeDeps)
		defer func() { _ = closeStore.DB().Close() }()
		if err := closeStore.ResyncRuns(context.Background(), time.Now()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(close error) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("real sqlite exec failure branches", func(t *testing.T) {
		makeStore := func(t *testing.T) *Store {
			t.Helper()
			return openTestStore(t)
		}

		expiredStore := makeStore(t)
		expiredRoot := filepath.Join(t.TempDir(), "expired-workspace")
		if err := os.MkdirAll(expiredRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(expiredRoot): %v", err)
		}
		expiredRun := &schema.RunRecord{
			RunID:         "run_gc_delete_exec_fail",
			WorkspaceID:   "ws_gc_delete_exec_fail",
			WorkspaceRoot: expiredRoot,
			InvocationCWD: expiredRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			CreatedAt:     schema.NowRFC3339(time.Now().AddDate(0, 0, -10)),
			UpdatedAt:     schema.NowRFC3339(time.Now().AddDate(0, 0, -10)),
			EndedAt:       schema.NowRFC3339(time.Now().AddDate(0, 0, -10)),
			PromptHash:    "gc-delete-exec-fail",
		}
		createTestRun(t, expiredStore, expiredRun, "")
		expiredStore.deps.ExecContext = func(db *sql.DB, ctx context.Context, query string, args ...any) (sql.Result, error) {
			if strings.Contains(query, "delete from runs") {
				return nil, errors.New("delete expired failed")
			}
			return db.ExecContext(ctx, query, args...)
		}
		if err := expiredStore.GC(context.Background(), 1); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GC(delete expired exec fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}

		missingStore := makeStore(t)
		missingRoot := filepath.Join(t.TempDir(), "missing-workspace")
		if err := os.MkdirAll(missingRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(missingRoot): %v", err)
		}
		missingRun := &schema.RunRecord{
			RunID:         "run_resync_delete_exec_fail",
			WorkspaceID:   "ws_resync_delete_exec_fail",
			WorkspaceRoot: missingRoot,
			InvocationCWD: missingRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			PromptHash:    "resync-delete-exec-fail",
		}
		createTestRun(t, missingStore, missingRun, "")
		if err := os.Remove(rundir.RunJSONPath(missingStore.RunDir(missingRun.WorkspaceID, missingRun.RunID))); err != nil {
			t.Fatalf("Remove(run.json): %v", err)
		}
		missingStore.deps.ExecContext = func(db *sql.DB, ctx context.Context, query string, args ...any) (sql.Result, error) {
			if strings.Contains(query, "delete from runs") {
				return nil, errors.New("delete missing snapshot failed")
			}
			return db.ExecContext(ctx, query, args...)
		}
		if err := missingStore.ResyncRuns(context.Background(), time.Now()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(delete missing snapshot exec fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}

		makeOrphanSQLiteStore := func(t *testing.T, runID string) *Store {
			t.Helper()
			s := makeStore(t)
			workspaceRoot := filepath.Join(t.TempDir(), runID+"-root")
			runDir := filepath.Join(s.Root(), "state", "workspaces", "ws_orphan_exec", "runs", runID)
			if err := os.MkdirAll(runDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(runDir): %v", err)
			}
			run := schema.RunRecord{
				RunID:         runID,
				WorkspaceID:   "ws_orphan_exec",
				WorkspaceRoot: workspaceRoot,
				InvocationCWD: workspaceRoot,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeRunning,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     schema.NowRFC3339(time.Now()),
				UpdatedAt:     schema.NowRFC3339(time.Now()),
				PromptHash:    runID,
			}
			if err := fsutil.WriteJSONAtomic(filepath.Join(runDir, "run.json"), run, 0o600); err != nil {
				t.Fatalf("WriteJSONAtomic(run.json): %v", err)
			}
			return s
		}

		ensureStore := makeOrphanSQLiteStore(t, "run_resync_ensure_exec_fail")
		ensureStore.deps.ExecContext = func(db *sql.DB, ctx context.Context, query string, args ...any) (sql.Result, error) {
			if strings.Contains(query, "insert into workspaces") {
				return nil, errors.New("ensure workspace failed")
			}
			return db.ExecContext(ctx, query, args...)
		}
		if err := ensureStore.ResyncRuns(context.Background(), time.Now()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(ensure workspace exec fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}

		upsertStore := makeOrphanSQLiteStore(t, "run_resync_upsert_exec_fail")
		upsertStore.deps.ExecContext = func(db *sql.DB, ctx context.Context, query string, args ...any) (sql.Result, error) {
			switch {
			case strings.Contains(query, "insert into workspaces"):
				return db.ExecContext(ctx, query, args...)
			case strings.Contains(query, "insert into runs"):
				return nil, errors.New("upsert run failed")
			default:
				return db.ExecContext(ctx, query, args...)
			}
		}
		if err := upsertStore.ResyncRuns(context.Background(), time.Now()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(upsert exec fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("resync tolerates sentinels and skips invalid snapshots", func(t *testing.T) {
		s := openTestStore(t)
		ctx := context.Background()
		workspacesRoot := filepath.Join(s.Root(), "state", "workspaces")

		if err := os.RemoveAll(workspacesRoot); err != nil {
			t.Fatalf("RemoveAll(workspacesRoot): %v", err)
		}
		if err := s.ResyncRuns(ctx, time.Now()); err != nil {
			t.Fatalf("ResyncRuns(no workspaces root): %v", err)
		}

		if err := os.MkdirAll(workspacesRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspacesRoot): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspacesRoot, "README.txt"), []byte("sentinel\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(workspace sentinel): %v", err)
		}
		if err := os.MkdirAll(filepath.Join(workspacesRoot, "ws_missing_runs"), 0o700); err != nil {
			t.Fatalf("MkdirAll(ws_missing_runs): %v", err)
		}
		fileOnlyRunsDir := filepath.Join(workspacesRoot, "ws_file_only", "runs")
		if err := os.MkdirAll(fileOnlyRunsDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(ws_file_only/runs): %v", err)
		}
		if err := os.WriteFile(filepath.Join(fileOnlyRunsDir, "note.txt"), []byte("not a run directory\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(run sentinel): %v", err)
		}
		if err := s.ResyncRuns(ctx, time.Now()); err != nil {
			t.Fatalf("ResyncRuns(sentinels): %v", err)
		}

		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		workspaceID := "ws_resync_more"
		runsDir := filepath.Join(s.WorkspaceDir(workspaceID), "runs")
		if err := os.MkdirAll(runsDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(runs): %v", err)
		}

		invalidDir := filepath.Join(runsDir, "run_invalid_json")
		if err := os.MkdirAll(invalidDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(invalidDir): %v", err)
		}
		if err := os.WriteFile(rundir.RunJSONPath(invalidDir), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile(invalid run.json): %v", err)
		}

		missingRootDir := filepath.Join(runsDir, "run_missing_root")
		if err := os.MkdirAll(missingRootDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(missingRootDir): %v", err)
		}
		if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(missingRootDir), schema.RunRecord{
			RunID:        "run_missing_root",
			WorkspaceID:  workspaceID,
			Provider:     schema.ProviderCodex,
			Mode:         schema.ModeInspect,
			RuleSet:      "base",
			RuntimeState: schema.RuntimeCompleted,
			TaskState:    schema.TaskDone,
			EndedAt:      schema.NowRFC3339(time.Now()),
			PromptHash:   "missingroot",
		}, 0o600); err != nil {
			t.Fatalf("WriteJSONAtomic(missing root): %v", err)
		}

		expiredDir := filepath.Join(runsDir, "run_expired_orphan")
		if err := os.MkdirAll(expiredDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(expiredDir): %v", err)
		}
		if err := fsutil.WriteJSONAtomic(rundir.RunJSONPath(expiredDir), schema.RunRecord{
			RunID:         "run_expired_orphan",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			EndedAt:       "2026-01-01T00:00:00Z",
			PromptHash:    "expiredorphan",
			ResultPath:    rundir.ResultJSONPath(expiredDir),
		}, 0o600); err != nil {
			t.Fatalf("WriteJSONAtomic(expired orphan): %v", err)
		}

		cutoff := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
		if err := s.ResyncRuns(ctx, cutoff); err != nil {
			t.Fatalf("ResyncRuns(): %v", err)
		}
		if fsutil.FileExists(expiredDir) {
			t.Fatalf("expired orphan dir %q still exists", expiredDir)
		}
		if _, err := s.GetRun(ctx, "run_missing_root"); errs.Code(err) != errs.CodeRunNotFound {
			t.Fatalf("GetRun(run_missing_root) code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
		}
		if _, err := s.GetRun(ctx, "run_invalid_json"); errs.Code(err) != errs.CodeRunNotFound {
			t.Fatalf("GetRun(run_invalid_json) code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
		}
	})
}
