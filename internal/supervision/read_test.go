package supervision

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRecoverRunForRead(t *testing.T) {
	t.Run("recovers active run when config load falls back", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 9, 55, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_read_fallback",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_read_fallback",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now.Add(-time.Hour)),
			UpdatedAt:     schema.NowRFC3339(now.Add(-time.Hour)),
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		recovered, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
				return schema.Config{}, os.ErrInvalid
			},
			DefaultConfig: func() schema.Config {
				return schema.Config{HeartbeatIntervalSeconds: 3}
			},
			Now: func() time.Time { return now },
			RecoverActiveRun: func(run *schema.RunRecord, at time.Time, heartbeatInterval time.Duration) bool {
				if heartbeatInterval != 3*time.Second {
					t.Fatalf("heartbeatInterval = %v, want 3s", heartbeatInterval)
				}
				run.RuntimeState = schema.RuntimeInterrupted
				run.TaskState = schema.TaskRetryable
				run.UpdatedAt = schema.NowRFC3339(at)
				run.EndedAt = run.UpdatedAt
				return true
			},
			MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {
				t.Fatal("MarkStalled should not run when recovery succeeds")
			},
		})
		if err != nil {
			t.Fatalf("RecoverRunForRead(): %v", err)
		}
		if recovered.RuntimeState != schema.RuntimeInterrupted || recovered.TaskState != schema.TaskRetryable {
			t.Fatalf("recovered state = %s/%s, want interrupted/retryable", recovered.RuntimeState, recovered.TaskState)
		}
	})

	t.Run("recovers active run and persists recovery events", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 10, 0, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_read_recover",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_read_recover",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		recovered, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
				return schema.Config{HeartbeatIntervalSeconds: 7, StallTimeoutSeconds: 11}, nil
			},
			DefaultConfig: func() schema.Config { return schema.Config{} },
			Now:           func() time.Time { return now },
			RecoverActiveRun: func(run *schema.RunRecord, at time.Time, heartbeatInterval time.Duration) bool {
				if heartbeatInterval != 7*time.Second {
					t.Fatalf("heartbeatInterval = %v, want 7s", heartbeatInterval)
				}
				run.RuntimeState = schema.RuntimeInterrupted
				run.TaskState = schema.TaskRetryable
				run.UpdatedAt = schema.NowRFC3339(at)
				run.EndedAt = run.UpdatedAt
				return true
			},
			MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {
				t.Fatal("MarkStalled should not be called when recovery succeeds")
			},
		})
		if err != nil {
			t.Fatalf("RecoverRunForRead(): %v", err)
		}
		if recovered.RuntimeState != schema.RuntimeInterrupted || recovered.TaskState != schema.TaskRetryable {
			t.Fatalf("recovered state = %s/%s, want interrupted/retryable", recovered.RuntimeState, recovered.TaskState)
		}

		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			t.Fatalf("GetRun(): %v", err)
		}
		if current.RuntimeState != schema.RuntimeInterrupted || current.TaskState != schema.TaskRetryable {
			t.Fatalf("stored state = %s/%s, want interrupted/retryable", current.RuntimeState, current.TaskState)
		}
		events, err := os.ReadFile(store.PathsForRun(current).NormalizedEvent)
		if err != nil {
			t.Fatalf("ReadFile(events): %v", err)
		}
		for _, needle := range []string{`"type":"runtime.state.changed"`, `"type":"task.state.changed"`, `"type":"run.completed"`} {
			if !strings.Contains(string(events), needle) {
				t.Fatalf("events missing %s: %s", needle, string(events))
			}
		}
	})

	t.Run("marks stale run and persists transition", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 10, 5, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_read_stalled",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_read_stalled",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			LastEventAt:   schema.NowRFC3339(now.Add(-30 * time.Second)),
			CreatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		stalled, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
				return schema.Config{StallTimeoutSeconds: 13}, nil
			},
			DefaultConfig: func() schema.Config { return schema.Config{} },
			Now:           func() time.Time { return now },
			RecoverActiveRun: func(*schema.RunRecord, time.Time, time.Duration) bool {
				return false
			},
			MarkStalled: func(run *schema.RunRecord, at time.Time, stallTimeout time.Duration) {
				if stallTimeout != 13*time.Second {
					t.Fatalf("stallTimeout = %v, want 13s", stallTimeout)
				}
				run.RuntimeState = schema.RuntimeStalled
				run.UpdatedAt = schema.NowRFC3339(at)
			},
		})
		if err != nil {
			t.Fatalf("RecoverRunForRead(): %v", err)
		}
		if stalled.RuntimeState != schema.RuntimeStalled {
			t.Fatalf("RuntimeState = %s, want %s", stalled.RuntimeState, schema.RuntimeStalled)
		}

		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			t.Fatalf("GetRun(): %v", err)
		}
		if current.RuntimeState != schema.RuntimeStalled {
			t.Fatalf("stored RuntimeState = %s, want %s", current.RuntimeState, schema.RuntimeStalled)
		}
	})

	t.Run("leaves active run unchanged when nothing transitions", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 10, 7, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_read_unchanged",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_read_unchanged",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			SupervisorPID: os.Getpid(),
			UpdatedAt:     schema.NowRFC3339(now),
			CreatedAt:     schema.NowRFC3339(now),
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		before := run.UpdatedAt
		current, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{
			LoadConfig:       func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			DefaultConfig:    func() schema.Config { return schema.Config{} },
			Now:              func() time.Time { return now },
			RecoverActiveRun: func(*schema.RunRecord, time.Time, time.Duration) bool { return false },
			MarkStalled:      func(*schema.RunRecord, time.Time, time.Duration) {},
		})
		if err != nil {
			t.Fatalf("RecoverRunForRead(): %v", err)
		}
		if current.RuntimeState != schema.RuntimeRunning || current.UpdatedAt != before {
			t.Fatalf("current run = %+v", current)
		}
	})

	t.Run("returns append and upsert failures for recovered and stalled runs", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 10, 10, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_read_errors",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		newActiveRun := func(runID string) *schema.RunRecord {
			return &schema.RunRecord{
				RunID:         runID,
				WorkspaceID:   workspace.WorkspaceID,
				WorkspaceRoot: workspace.WorkspaceRoot,
				Provider:      schema.ProviderCodex,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeRunning,
				TaskState:     schema.TaskInProgress,
				LastEventAt:   schema.NowRFC3339(now.Add(-10 * time.Minute)),
				CreatedAt:     schema.NowRFC3339(now.Add(-20 * time.Minute)),
				UpdatedAt:     schema.NowRFC3339(now.Add(-10 * time.Minute)),
				PromptHash:    runID,
			}
		}

		assertRecoverError := func(name string, run *schema.RunRecord, wantCode string) {
			t.Helper()
			_, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{
				LoadConfig:    func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
				DefaultConfig: func() schema.Config { return schema.Config{} },
				Now:           func() time.Time { return now },
				RecoverActiveRun: func(*schema.RunRecord, time.Time, time.Duration) bool {
					return run.SupervisorPID == 0 && run.ProviderPID == 0
				},
				MarkStalled: func(run *schema.RunRecord, at time.Time, _ time.Duration) {
					run.RuntimeState = schema.RuntimeStalled
					run.UpdatedAt = schema.NowRFC3339(at)
				},
			})
			if wantCode == "" {
				if err == nil {
					t.Fatalf("%s error = nil, want failure", name)
				}
				return
			}
			if errs.Code(err) != wantCode {
				t.Fatalf("%s code = %q, want %q", name, errs.Code(err), wantCode)
			}
		}

		runCompletedEventFail := newActiveRun("run_recover_completed_event_fail")
		if err := store.CreatePreparedRun(context.Background(), runCompletedEventFail, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  runCompletedEventFail.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(event fail): %v", err)
		}
		if err := os.Remove(store.PathsForRun(runCompletedEventFail).NormalizedEvent); err != nil {
			t.Fatalf("Remove(events): %v", err)
		}
		if err := os.MkdirAll(store.PathsForRun(runCompletedEventFail).NormalizedEvent, 0o700); err != nil {
			t.Fatalf("MkdirAll(events blocker): %v", err)
		}
		assertRecoverError("recover completed event fail", runCompletedEventFail, errs.CodeInternal)

		runCompletedUpsertFail := newActiveRun("run_recover_completed_upsert_fail")
		if err := store.CreatePreparedRun(context.Background(), runCompletedUpsertFail, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  runCompletedUpsertFail.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(upsert fail): %v", err)
		}
		if err := os.Remove(rundir.RunJSONPath(store.RunDir(runCompletedUpsertFail.WorkspaceID, runCompletedUpsertFail.RunID))); err != nil {
			t.Fatalf("Remove(run.json): %v", err)
		}
		if err := os.MkdirAll(rundir.RunJSONPath(store.RunDir(runCompletedUpsertFail.WorkspaceID, runCompletedUpsertFail.RunID)), 0o700); err != nil {
			t.Fatalf("MkdirAll(run.json blocker): %v", err)
		}
		assertRecoverError("recover completed upsert fail", runCompletedUpsertFail, "")

		runStalledEventFail := newActiveRun("run_recover_stalled_event_fail")
		runStalledEventFail.SupervisorPID = os.Getpid()
		runStalledEventFail.ProviderPID = os.Getpid()
		if err := store.CreatePreparedRun(context.Background(), runStalledEventFail, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  runStalledEventFail.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(stalled event fail): %v", err)
		}
		if err := os.Remove(store.PathsForRun(runStalledEventFail).NormalizedEvent); err != nil {
			t.Fatalf("Remove(events second): %v", err)
		}
		if err := os.MkdirAll(store.PathsForRun(runStalledEventFail).NormalizedEvent, 0o700); err != nil {
			t.Fatalf("MkdirAll(events blocker second): %v", err)
		}
		assertRecoverError("recover stalled event fail", runStalledEventFail, errs.CodeInternal)

		runStalledUpsertFail := newActiveRun("run_recover_stalled_upsert_fail")
		runStalledUpsertFail.SupervisorPID = os.Getpid()
		runStalledUpsertFail.ProviderPID = os.Getpid()
		if err := store.CreatePreparedRun(context.Background(), runStalledUpsertFail, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  runStalledUpsertFail.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(stalled upsert fail): %v", err)
		}
		if err := os.Remove(rundir.RunJSONPath(store.RunDir(runStalledUpsertFail.WorkspaceID, runStalledUpsertFail.RunID))); err != nil {
			t.Fatalf("Remove(run.json second): %v", err)
		}
		if err := os.MkdirAll(rundir.RunJSONPath(store.RunDir(runStalledUpsertFail.WorkspaceID, runStalledUpsertFail.RunID)), 0o700); err != nil {
			t.Fatalf("MkdirAll(run.json blocker second): %v", err)
		}
		assertRecoverError("recover stalled upsert fail", runStalledUpsertFail, "")
	})
}

func TestFollowRunChain(t *testing.T) {
	t.Run("returns leaf run after recovering descendants", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 11, 0, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_follow_chain",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		parent := &schema.RunRecord{
			RunID:            "run_parent",
			WorkspaceID:      workspace.WorkspaceID,
			WorkspaceRoot:    workspace.WorkspaceRoot,
			Provider:         schema.ProviderCodex,
			Mode:             schema.ModeInspect,
			RuleSet:          "base",
			RuntimeState:     schema.RuntimeCompleted,
			TaskState:        schema.TaskRetryable,
			ContinuedByRunID: "run_child",
			CreatedAt:        schema.NowRFC3339(now),
			UpdatedAt:        schema.NowRFC3339(now),
		}
		child := &schema.RunRecord{
			RunID:         "run_child",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
		}
		for _, run := range []*schema.RunRecord{parent, child} {
			if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
				Prompt:      []byte("prompt"),
				ContextJSON: []byte(`{"provider":"codex"}`),
				PromptHash:  run.RunID,
			}, map[string]any{"provider": "codex"}, nil); err != nil {
				t.Fatalf("CreatePreparedRun(%s): %v", run.RunID, err)
			}
		}

		leaf, err := FollowRunChain(context.Background(), store, parent, true, ReadDeps{
			LoadConfig:    func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			DefaultConfig: func() schema.Config { return schema.Config{} },
			Now:           func() time.Time { return now },
			RecoverActiveRun: func(run *schema.RunRecord, at time.Time, _ time.Duration) bool {
				if run.RunID == "run_child" {
					run.RuntimeState = schema.RuntimeInterrupted
					run.TaskState = schema.TaskRetryable
					run.UpdatedAt = schema.NowRFC3339(at)
					run.EndedAt = run.UpdatedAt
					return true
				}
				return false
			},
			MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {},
		})
		if err != nil {
			t.Fatalf("FollowRunChain(): %v", err)
		}
		if leaf.RunID != child.RunID {
			t.Fatalf("leaf.RunID = %s, want %s", leaf.RunID, child.RunID)
		}
		if leaf.RuntimeState != schema.RuntimeInterrupted {
			t.Fatalf("leaf.RuntimeState = %s, want %s", leaf.RuntimeState, schema.RuntimeInterrupted)
		}
	})

	t.Run("rejects continuation cycles", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 11, 5, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_follow_cycle",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		runA := &schema.RunRecord{
			RunID:            "run_cycle_a",
			WorkspaceID:      workspace.WorkspaceID,
			WorkspaceRoot:    workspace.WorkspaceRoot,
			Provider:         schema.ProviderCodex,
			Mode:             schema.ModeInspect,
			RuleSet:          "base",
			RuntimeState:     schema.RuntimeCompleted,
			TaskState:        schema.TaskRetryable,
			ContinuedByRunID: "run_cycle_b",
			CreatedAt:        schema.NowRFC3339(now),
			UpdatedAt:        schema.NowRFC3339(now),
		}
		runB := &schema.RunRecord{
			RunID:            "run_cycle_b",
			WorkspaceID:      workspace.WorkspaceID,
			WorkspaceRoot:    workspace.WorkspaceRoot,
			Provider:         schema.ProviderCodex,
			Mode:             schema.ModeInspect,
			RuleSet:          "base",
			RuntimeState:     schema.RuntimeCompleted,
			TaskState:        schema.TaskRetryable,
			ContinuedByRunID: "run_cycle_a",
			CreatedAt:        schema.NowRFC3339(now),
			UpdatedAt:        schema.NowRFC3339(now),
		}
		for _, run := range []*schema.RunRecord{runA, runB} {
			if err := store.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(%s): %v", run.RunID, err)
			}
		}

		_, err := FollowRunChain(context.Background(), store, runA, true, ReadDeps{
			LoadConfig:       func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			DefaultConfig:    func() schema.Config { return schema.Config{} },
			Now:              func() time.Time { return now },
			RecoverActiveRun: func(*schema.RunRecord, time.Time, time.Duration) bool { return false },
			MarkStalled:      func(*schema.RunRecord, time.Time, time.Duration) {},
		})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("FollowRunChain(cycle) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("returns missing child error", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 11, 10, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_follow_missing",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:            "run_follow_missing",
			WorkspaceID:      workspace.WorkspaceID,
			WorkspaceRoot:    workspace.WorkspaceRoot,
			Provider:         schema.ProviderCodex,
			Mode:             schema.ModeInspect,
			RuleSet:          "base",
			RuntimeState:     schema.RuntimeCompleted,
			TaskState:        schema.TaskRetryable,
			ContinuedByRunID: "missing-child",
			CreatedAt:        schema.NowRFC3339(now),
			UpdatedAt:        schema.NowRFC3339(now),
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		_, err := FollowRunChain(context.Background(), store, run, true, ReadDeps{
			LoadConfig:       func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			DefaultConfig:    func() schema.Config { return schema.Config{} },
			Now:              func() time.Time { return now },
			RecoverActiveRun: func(*schema.RunRecord, time.Time, time.Duration) bool { return false },
			MarkStalled:      func(*schema.RunRecord, time.Time, time.Duration) {},
		})
		if errs.Code(err) != errs.CodeRunNotFound {
			t.Fatalf("FollowRunChain(missing child) code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
		}
	})

	t.Run("returns recovery error from descendant run", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 11, 15, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_follow_recover_error",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		parent := &schema.RunRecord{
			RunID:            "run_parent_recover_error",
			WorkspaceID:      workspace.WorkspaceID,
			WorkspaceRoot:    workspace.WorkspaceRoot,
			Provider:         schema.ProviderCodex,
			Mode:             schema.ModeInspect,
			RuleSet:          "base",
			RuntimeState:     schema.RuntimeCompleted,
			TaskState:        schema.TaskRetryable,
			ContinuedByRunID: "run_child_recover_error",
			CreatedAt:        schema.NowRFC3339(now),
			UpdatedAt:        schema.NowRFC3339(now),
		}
		child := &schema.RunRecord{
			RunID:         "run_child_recover_error",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "child",
		}
		for _, run := range []*schema.RunRecord{parent, child} {
			if err := store.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(%s): %v", run.RunID, err)
			}
		}
		if err := os.Remove(store.PathsForRun(child).NormalizedEvent); err != nil && !os.IsNotExist(err) {
			t.Fatalf("Remove(events): %v", err)
		}
		if err := os.MkdirAll(store.PathsForRun(child).NormalizedEvent, 0o700); err != nil {
			t.Fatalf("MkdirAll(events blocker): %v", err)
		}

		_, err := FollowRunChain(context.Background(), store, parent, true, ReadDeps{
			LoadConfig:       func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			DefaultConfig:    func() schema.Config { return schema.Config{} },
			Now:              func() time.Time { return now },
			RecoverActiveRun: func(*schema.RunRecord, time.Time, time.Duration) bool { return true },
			MarkStalled:      func(*schema.RunRecord, time.Time, time.Duration) {},
		})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("FollowRunChain(recover error) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})
}
