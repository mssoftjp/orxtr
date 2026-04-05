package supervision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type failAfterWriter struct {
	failAt int
	writes int
}

func (w *failAfterWriter) Write(context.Context, any) error {
	w.writes++
	if w.writes >= w.failAt {
		return errors.New("event failed")
	}
	return nil
}

func (w *failAfterWriter) Flush() error { return nil }
func (w *failAfterWriter) Close() error { return nil }

var _ eventlog.Writer = (*failAfterWriter)(nil)

func TestEmitStateTransitionEventsErrors(t *testing.T) {
	newStore := func(t *testing.T) (*storepkg.Store, *schema.RunRecord, *failAfterWriter, func()) {
		t.Helper()
		now := time.Date(2026, 3, 19, 13, 0, 0, 0, time.UTC)
		writer := &failAfterWriter{failAt: 1}
		store := openSupervisionTestStoreWithDepsAtRoot(t, t.TempDir(), now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer { return writer }
		})
		run := &schema.RunRecord{
			RunID:         "run_emit_error",
			WorkspaceID:   "ws_emit_error",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_emit_error",
		}
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return store, run, writer, func() { _ = store.Close() }
	}

	t.Run("runtime transition append fails", func(t *testing.T) {
		store, run, _, cleanup := newStore(t)
		defer cleanup()
		run.RuntimeState = schema.RuntimeRunning
		if err := emitStateTransitionEvents(store, run, schema.RuntimeQueued, run.TaskState); err == nil {
			t.Fatal("emitStateTransitionEvents(runtime error) = nil, want failure")
		}
	})

	t.Run("task transition append fails", func(t *testing.T) {
		store, run, _, cleanup := newStore(t)
		defer cleanup()
		run.TaskState = schema.TaskDone
		if err := emitStateTransitionEvents(store, run, run.RuntimeState, schema.TaskInProgress); err == nil {
			t.Fatal("emitStateTransitionEvents(task error) = nil, want failure")
		}
	})
}

func TestExecutePreparedRunAppendEventFailures(t *testing.T) {
	now := time.Date(2026, 3, 19, 13, 30, 0, 0, time.UTC)

	t.Run("run supervisor started append fails", func(t *testing.T) {
		writer := &failAfterWriter{failAt: 1}
		store := openSupervisionTestStoreWithDepsAtRoot(t, t.TempDir(), now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer { return writer }
		})
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_supervisor_event_fail", WorkspaceRoot: filepath.Join(t.TempDir(), "workspace")}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_supervisor_event_fail",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			InvocationCWD: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_supervisor_event_fail",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider should not start when lifecycle append fails")
						return nil, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider resume should not start when lifecycle append fails")
						return nil, nil
					},
				}, nil
			},
			WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
			ApplyProviderEvent:    func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
			MarkStalled:           func(*schema.RunRecord, time.Time, time.Duration) {},
			FinalizeRun:           func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
			ChangedPaths:          func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
			ReadJSON:              func(string, any) error { return nil },
			FileExists:            func(string) bool { return false },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(supervisor event fail) error = nil, want failure")
		}
	})

	t.Run("provider event append failure surfaces from start", func(t *testing.T) {
		writer := &failAfterWriter{failAt: 3}
		store := openSupervisionTestStoreWithDepsAtRoot(t, t.TempDir(), now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer { return writer }
		})
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_provider_event_fail", WorkspaceRoot: filepath.Join(t.TempDir(), "workspace")}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_provider_event_fail",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			InvocationCWD: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_provider_event_fail",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(_ providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						err := sink(schema.ProviderEvent{
							TS:        schema.NowRFC3339(now),
							Type:      "provider.thread.started",
							SessionID: "session-1",
						})
						if err != nil {
							return nil, err
						}
						return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:             func() time.Time { return now },
			PID:             func() int { return 77 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
				return nil, nil
			},
			ApplyProviderEvent: func(run *schema.RunRecord, event schema.ProviderEvent, _ time.Duration) {
				run.ProviderSessionID = event.SessionID
				run.RuntimeState = schema.RuntimeRunning
			},
			MarkStalled:  func(*schema.RunRecord, time.Time, time.Duration) {},
			FinalizeRun:  func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
			ChangedPaths: func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
			ReadJSON:     func(string, any) error { return nil },
			FileExists:   func(string) bool { return false },
			CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) {
				return nil, nil
			},
			WriteGitSnapshot: func(string, *schema.GitSnapshot) error { return nil },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(provider event append fail) error = nil, want failure")
		}
	})
}
