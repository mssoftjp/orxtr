package attach

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/appserver"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type attachNoopLock struct{}

func (attachNoopLock) WritePID(int) error { return nil }
func (attachNoopLock) Close() error       { return nil }

func openAttachTestStore(t *testing.T, now time.Time) *storepkg.Store {
	t.Helper()
	return openAttachTestStoreWithDepsAtRoot(t, t.TempDir(), now, func(deps *storepkg.Dependencies) {})
}

func openAttachTestStoreWithDepsAtRoot(t *testing.T, root string, now time.Time, mutate func(*storepkg.Dependencies)) *storepkg.Store {
	t.Helper()
	deps := attachTestDeps(now)
	if mutate != nil {
		mutate(&deps)
	}
	s, err := storepkg.Open(root, deps)
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	return s
}

func attachTestDeps(now time.Time) storepkg.Dependencies {
	writeFileAtomic := func(path string, data []byte, perm os.FileMode) error {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, perm); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
	writeJSONAtomic := func(path string, value any, perm os.FileMode) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return writeFileAtomic(path, data, perm)
	}
	readJSON := func(path string, value any) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, value)
	}
	return storepkg.Dependencies{
		EnsureDir:       os.MkdirAll,
		FileExists:      fsutil.FileExists,
		ReadDir:         os.ReadDir,
		RemoveAll:       os.RemoveAll,
		WriteFileAtomic: writeFileAtomic,
		WriteJSONAtomic: writeJSONAtomic,
		ReadJSON:        readJSON,
		WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
			return writeJSONAtomic(path, snapshot, 0o600)
		},
		AcquireLock:         func(string) (storepkg.Lock, error) { return attachNoopLock{}, nil },
		AcquireLockBlocking: func(string) (storepkg.Lock, error) { return attachNoopLock{}, nil },
		PID:                 func() int { return 5678 },
		Now:                 func() time.Time { return now },
	}
}

type failingEventWriter struct {
	writes *int
	failAt int
}

func (w *failingEventWriter) Write(context.Context, any) error {
	*w.writes++
	if *w.writes >= w.failAt {
		return errors.New("event write failed")
	}
	return nil
}

func (w *failingEventWriter) Flush() error { return nil }
func (w *failingEventWriter) Close() error { return nil }

var _ eventlog.Writer = (*failingEventWriter)(nil)

func createAttachedPreparedRun(t *testing.T, s *storepkg.Store, run *schema.RunRecord) {
	t.Helper()
	if err := s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
}

func TestFinalizeSuccess(t *testing.T) {
	now := time.Date(2026, 3, 19, 6, 0, 0, 0, time.UTC)
	store := openAttachTestStore(t, now)
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{
		RunID:             "run_attach_finalize",
		WorkspaceID:       "ws_attach_finalize",
		WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session-1",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
		PromptHash:        "hash_attach_finalize",
	}
	createAttachedPreparedRun(t, store, run)

	err := Finalize(context.Background(), FinalizeDeps{
		ValidateResult: func(result schema.ProviderResult) error {
			if result.TaskState != schema.TaskRetryable {
				t.Fatalf("result.TaskState = %q", result.TaskState)
			}
			return nil
		},
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		NowRFC3339:      schema.NowRFC3339,
		Now:             func() time.Time { return now },
	}, store, run, &appserver.Thread{
		ID:      "thread-1",
		CWD:     run.WorkspaceRoot,
		Name:    "attached-thread",
		Preview: "preview",
	})
	if err != nil {
		t.Fatalf("Finalize(): %v", err)
	}

	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if current.RuntimeState != schema.RuntimeCompleted || current.TaskState != schema.TaskRetryable {
		t.Fatalf("current = %+v", current)
	}
	if current.Result == nil || !strings.Contains(current.Result.SummaryMD, "attached-thread") {
		t.Fatalf("result = %#v", current.Result)
	}
	resultData, err := os.ReadFile(store.PathsForRun(current).ResultJSON)
	if err != nil {
		t.Fatalf("ReadFile(result): %v", err)
	}
	if !strings.Contains(string(resultData), "attached-thread") {
		t.Fatalf("result.json = %q", string(resultData))
	}
	events, err := os.ReadFile(store.PathsForRun(current).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	for _, needle := range []string{`"type":"run.attached"`, `"type":"runtime.state.changed"`, `"type":"task.state.changed"`, `"type":"result.written"`, `"type":"run.completed"`} {
		if !strings.Contains(string(events), needle) {
			t.Fatalf("events missing %s: %s", needle, string(events))
		}
	}
}

func TestFinalizeFailures(t *testing.T) {
	now := time.Date(2026, 3, 19, 6, 30, 0, 0, time.UTC)
	store := openAttachTestStore(t, now)
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{
		RunID:             "run_attach_finalize_fail",
		WorkspaceID:       "ws_attach_finalize_fail",
		WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session-2",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		PromptHash:        "hash_attach_finalize_fail",
	}
	createAttachedPreparedRun(t, store, run)

	if err := Finalize(context.Background(), FinalizeDeps{
		ValidateResult:  func(schema.ProviderResult) error { return errs.Wrap(errs.CodeResultInvalid, "invalid", nil) },
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		NowRFC3339:      schema.NowRFC3339,
		Now:             func() time.Time { return now },
	}, store, run, nil); errs.Code(err) != errs.CodeResultInvalid {
		t.Fatalf("Finalize(validate fail) code = %q, want %q", errs.Code(err), errs.CodeResultInvalid)
	}

	if err := Finalize(context.Background(), FinalizeDeps{
		ValidateResult: func(schema.ProviderResult) error { return nil },
		WriteJSONAtomic: func(string, any, os.FileMode) error {
			return errors.New("write failed")
		},
		NowRFC3339: schema.NowRFC3339,
		Now:        func() time.Time { return now },
	}, store, run, nil); err == nil {
		t.Fatal("Finalize(write fail) error = nil, want failure")
	}
}

func TestFinalizeEventAndUpsertFailures(t *testing.T) {
	now := time.Date(2026, 3, 19, 6, 45, 0, 0, time.UTC)

	t.Run("run attached event failure", func(t *testing.T) {
		root := t.TempDir()
		baseStore := openAttachTestStoreWithDepsAtRoot(t, root, now, nil)
		defer func() { _ = baseStore.Close() }()

		run := &schema.RunRecord{
			RunID:             "run_attach_finalize_event_fail",
			WorkspaceID:       "ws_attach_finalize_event_fail",
			WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
			Provider:          schema.ProviderCodex,
			ProviderSessionID: "session-event",
			Mode:              schema.ModeInspect,
			RuleSet:           "base",
			RuntimeState:      schema.RuntimeQueued,
			TaskState:         schema.TaskInProgress,
			CreatedAt:         schema.NowRFC3339(now),
			UpdatedAt:         schema.NowRFC3339(now),
			PromptHash:        "hash_attach_finalize_event_fail",
		}
		createAttachedPreparedRun(t, baseStore, run)

		writes := 0
		store := openAttachTestStoreWithDepsAtRoot(t, root, now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer {
				return &failingEventWriter{writes: &writes, failAt: 1}
			}
		})
		defer func() { _ = store.Close() }()

		err := Finalize(context.Background(), FinalizeDeps{
			ValidateResult:  func(schema.ProviderResult) error { return nil },
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			NowRFC3339:      schema.NowRFC3339,
		}, store, run, nil)
		if err == nil || !strings.Contains(err.Error(), "append normalized event") {
			t.Fatalf("Finalize(event fail) = %v, want append event error", err)
		}
	})

	t.Run("state transition event failure", func(t *testing.T) {
		root := t.TempDir()
		baseStore := openAttachTestStoreWithDepsAtRoot(t, root, now, nil)
		defer func() { _ = baseStore.Close() }()

		run := &schema.RunRecord{
			RunID:             "run_attach_finalize_transition_fail",
			WorkspaceID:       "ws_attach_finalize_transition_fail",
			WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
			Provider:          schema.ProviderCodex,
			ProviderSessionID: "session-transition",
			Mode:              schema.ModeInspect,
			RuleSet:           "base",
			RuntimeState:      schema.RuntimeQueued,
			TaskState:         schema.TaskInProgress,
			CreatedAt:         schema.NowRFC3339(now),
			UpdatedAt:         schema.NowRFC3339(now),
			PromptHash:        "hash_attach_finalize_transition_fail",
		}
		createAttachedPreparedRun(t, baseStore, run)

		writes := 0
		store := openAttachTestStoreWithDepsAtRoot(t, root, now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer {
				return &failingEventWriter{writes: &writes, failAt: 2}
			}
		})
		defer func() { _ = store.Close() }()

		err := Finalize(context.Background(), FinalizeDeps{
			ValidateResult:  func(schema.ProviderResult) error { return nil },
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			NowRFC3339:      schema.NowRFC3339,
		}, store, run, nil)
		if err == nil || !strings.Contains(err.Error(), "append normalized event") {
			t.Fatalf("Finalize(transition fail) = %v, want append event error", err)
		}
	})

	t.Run("result written event failure", func(t *testing.T) {
		root := t.TempDir()
		baseStore := openAttachTestStoreWithDepsAtRoot(t, root, now, nil)
		defer func() { _ = baseStore.Close() }()

		run := &schema.RunRecord{
			RunID:             "run_attach_finalize_result_written_fail",
			WorkspaceID:       "ws_attach_finalize_result_written_fail",
			WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
			Provider:          schema.ProviderCodex,
			ProviderSessionID: "session-result-written",
			Mode:              schema.ModeInspect,
			RuleSet:           "base",
			RuntimeState:      schema.RuntimeQueued,
			TaskState:         schema.TaskInProgress,
			CreatedAt:         schema.NowRFC3339(now),
			UpdatedAt:         schema.NowRFC3339(now),
			PromptHash:        "hash_attach_finalize_result_written_fail",
		}
		createAttachedPreparedRun(t, baseStore, run)

		writes := 0
		store := openAttachTestStoreWithDepsAtRoot(t, root, now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer {
				return &failingEventWriter{writes: &writes, failAt: 4}
			}
		})
		defer func() { _ = store.Close() }()

		err := Finalize(context.Background(), FinalizeDeps{
			ValidateResult:  func(schema.ProviderResult) error { return nil },
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			NowRFC3339:      schema.NowRFC3339,
		}, store, run, nil)
		if err == nil || !strings.Contains(err.Error(), "append normalized event") {
			t.Fatalf("Finalize(result written fail) = %v, want append event error", err)
		}
	})

	t.Run("run completed event failure", func(t *testing.T) {
		root := t.TempDir()
		baseStore := openAttachTestStoreWithDepsAtRoot(t, root, now, nil)
		defer func() { _ = baseStore.Close() }()

		run := &schema.RunRecord{
			RunID:             "run_attach_finalize_completed_fail",
			WorkspaceID:       "ws_attach_finalize_completed_fail",
			WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
			Provider:          schema.ProviderCodex,
			ProviderSessionID: "session-completed",
			Mode:              schema.ModeInspect,
			RuleSet:           "base",
			RuntimeState:      schema.RuntimeQueued,
			TaskState:         schema.TaskInProgress,
			CreatedAt:         schema.NowRFC3339(now),
			UpdatedAt:         schema.NowRFC3339(now),
			PromptHash:        "hash_attach_finalize_completed_fail",
		}
		createAttachedPreparedRun(t, baseStore, run)

		writes := 0
		store := openAttachTestStoreWithDepsAtRoot(t, root, now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer {
				return &failingEventWriter{writes: &writes, failAt: 5}
			}
		})
		defer func() { _ = store.Close() }()

		err := Finalize(context.Background(), FinalizeDeps{
			ValidateResult:  func(schema.ProviderResult) error { return nil },
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			NowRFC3339:      schema.NowRFC3339,
		}, store, run, nil)
		if err == nil || !strings.Contains(err.Error(), "append normalized event") {
			t.Fatalf("Finalize(run completed fail) = %v, want append event error", err)
		}
	})

	t.Run("upsert failure after events", func(t *testing.T) {
		root := t.TempDir()
		store := openAttachTestStoreWithDepsAtRoot(t, root, now, nil)
		defer func() { _ = store.Close() }()

		run := &schema.RunRecord{
			RunID:             "run_attach_finalize_upsert_fail",
			WorkspaceID:       "ws_attach_finalize_upsert_fail",
			WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
			Provider:          schema.ProviderCodex,
			ProviderSessionID: "session-upsert",
			Mode:              schema.ModeInspect,
			RuleSet:           "base",
			RuntimeState:      schema.RuntimeCompleted,
			TaskState:         schema.TaskRetryable,
			CreatedAt:         schema.NowRFC3339(now),
			UpdatedAt:         schema.NowRFC3339(now),
			PromptHash:        "hash_attach_finalize_upsert_fail",
		}
		createAttachedPreparedRun(t, store, run)
		failingStore := openAttachTestStoreWithDepsAtRoot(t, root, now, func(deps *storepkg.Dependencies) {
			origWriteJSONAtomic := deps.WriteJSONAtomic
			deps.WriteJSONAtomic = func(path string, value any, perm os.FileMode) error {
				if path == rundir.RunJSONPath(filepath.Join(root, "state", "workspaces", run.WorkspaceID, "runs", run.RunID)) {
					return errors.New("write run json failed")
				}
				return origWriteJSONAtomic(path, value, perm)
			}
		})
		defer func() { _ = failingStore.Close() }()

		err := Finalize(context.Background(), FinalizeDeps{
			ValidateResult:  func(schema.ProviderResult) error { return nil },
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			NowRFC3339:      schema.NowRFC3339,
		}, failingStore, run, nil)
		if err == nil {
			t.Fatal("Finalize(upsert fail) error = nil, want failure")
		}
	})
}
