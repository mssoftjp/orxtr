package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	live "github.com/mssoftjp/orxtr/internal/live"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type noopLock struct{}

func (noopLock) WritePID(int) error { return nil }
func (noopLock) Close() error       { return nil }

func openSupervisionTestStore(t *testing.T, now time.Time) *storepkg.Store {
	t.Helper()
	return openSupervisionTestStoreWithDepsAtRoot(t, t.TempDir(), now, func(*storepkg.Dependencies) {})
}

func openSupervisionTestStoreWithDepsAtRoot(t *testing.T, root string, now time.Time, mutate func(*storepkg.Dependencies)) *storepkg.Store {
	t.Helper()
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
	deps := storepkg.Dependencies{
		EnsureDir:       os.MkdirAll,
		FileExists:      func(path string) bool { _, err := os.Stat(path); return err == nil },
		ReadDir:         os.ReadDir,
		RemoveAll:       os.RemoveAll,
		WriteFileAtomic: writeFileAtomic,
		WriteJSONAtomic: writeJSONAtomic,
		ReadJSON:        readJSON,
		WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
			return writeJSONAtomic(path, snapshot, 0o600)
		},
		AcquireLock:         func(string) (storepkg.Lock, error) { return noopLock{}, nil },
		AcquireLockBlocking: func(string) (storepkg.Lock, error) { return noopLock{}, nil },
		PID:                 func() int { return 2345 },
		Now:                 func() time.Time { return now },
	}
	if mutate != nil {
		mutate(&deps)
	}
	s, err := storepkg.Open(root, deps)
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	return s
}

type mockProvider struct {
	preflightFn func(context.Context) error
	startFn     func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error)
	resumeFn    func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error)
}

func (m *mockProvider) Name() string { return schema.ProviderCodex }
func (m *mockProvider) Detect(context.Context) (schema.Capabilities, error) {
	return schema.Capabilities{SupportsResume: true}, nil
}
func (m *mockProvider) Preflight(ctx context.Context) error {
	if m.preflightFn != nil {
		return m.preflightFn(ctx)
	}
	return nil
}
func (m *mockProvider) Start(_ context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	return m.startFn(spec, sink)
}
func (m *mockProvider) Resume(_ context.Context, spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
	return m.resumeFn(spec, sessionID, sink)
}

type mockHandle struct {
	interruptFn func(time.Duration) error
	waitFn      func() schema.ExitStatus
}

func (m mockHandle) PIDs() (int, int) { return 111, 222 }
func (m mockHandle) Interrupt(grace time.Duration) error {
	if m.interruptFn != nil {
		return m.interruptFn(grace)
	}
	return nil
}
func (m mockHandle) Wait() schema.ExitStatus { return m.waitFn() }

type startupTimeoutProvider struct{}

func (startupTimeoutProvider) Name() string { return schema.ProviderCodex }
func (startupTimeoutProvider) Detect(context.Context) (schema.Capabilities, error) {
	return schema.Capabilities{SupportsResume: true}, nil
}
func (startupTimeoutProvider) Start(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (startupTimeoutProvider) Resume(ctx context.Context, spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

type codedStartupTimeoutProvider struct{}

func (codedStartupTimeoutProvider) Name() string { return schema.ProviderCodex }
func (codedStartupTimeoutProvider) Detect(context.Context) (schema.Capabilities, error) {
	return schema.Capabilities{SupportsResume: true}, nil
}
func (codedStartupTimeoutProvider) Start(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	<-ctx.Done()
	return nil, errs.Wrap(errs.CodeProviderRuntime, "provider start timed out", context.DeadlineExceeded)
}
func (codedStartupTimeoutProvider) Resume(ctx context.Context, spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
	<-ctx.Done()
	return nil, errs.Wrap(errs.CodeProviderRuntime, "provider resume timed out", context.DeadlineExceeded)
}

func TestExecutePreparedRun(t *testing.T) {
	now := time.Date(2026, 3, 19, 4, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_supervision",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_supervision",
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
		PromptHash:    "hash_supervision",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	result := &schema.ProviderResult{
		TaskState:  schema.TaskDone,
		SummaryMD:  "done",
		NextAction: "none",
		Questions:  []string{},
		Warnings:   []string{},
	}
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      1,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.thread.started", SessionID: "session-1"})
					_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now.Add(time.Second)), Type: "provider.turn.completed"})
					return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected resume")
					return nil, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return result, nil
		},
		ApplyProviderEvent: func(run *schema.RunRecord, event schema.ProviderEvent, _ time.Duration) {
			if event.SessionID != "" {
				run.ProviderSessionID = event.SessionID
			}
			run.LastEventAt = event.TS
			run.RuntimeState = schema.RuntimeRunning
			run.TaskState = schema.TaskInProgress
		},
		MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, _ error, _, _, _ bool) {
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = result.TaskState
			run.Result = result
			run.UpdatedAt = schema.NowRFC3339(now.Add(2 * time.Second))
			run.EndedAt = run.UpdatedAt
			run.ExitCode = &exit.ExitCode
		},
		ChangedPaths:         func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return []string{"a.go"} },
		ActuallyChangedPaths: func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return []string{"a.go"} },
		CaptureGitSnapshot:   func(string, int) (*schema.GitSnapshot, error) { return &schema.GitSnapshot{Head: "abc"}, nil },
		WriteGitSnapshot:     func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:             func(string, any) error { return nil },
		FileExists:           func(string) bool { return true },
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(): %v", err)
	}
	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if current.RuntimeState != schema.RuntimeCompleted || current.TaskState != schema.TaskDone {
		t.Fatalf("run = %+v", current)
	}
	if current.ProviderSessionID != "session-1" {
		t.Fatalf("ProviderSessionID = %q", current.ProviderSessionID)
	}
	if len(current.ModifiedByRun) != 1 || current.ModifiedByRun[0] != "a.go" {
		t.Fatalf("ModifiedByRun = %#v", current.ModifiedByRun)
	}
	events, err := os.ReadFile(store.PathsForRun(current).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	for _, needle := range []string{`"type":"run.supervisor.started"`, `"type":"runtime.state.changed"`, `"type":"process.exited"`, `"type":"run.completed"`} {
		if !strings.Contains(string(events), needle) {
			t.Fatalf("events missing %s: %s", needle, string(events))
		}
	}
}

func TestExecutePreparedRunPreflightFailure(t *testing.T) {
	now := time.Date(2026, 3, 19, 4, 5, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_supervision_preflight",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_supervision_preflight",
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
		PromptHash:    "hash_supervision_preflight",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	preflightErr := errs.Wrap(errs.CodeProviderAuthRequired, "codex preflight failed", errors.New("sign in again"))
	startCalled := false
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      1,
		HeartbeatIntervalSeconds: 1,
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				preflightFn: func(context.Context) error { return preflightErr },
				startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
					startCalled = true
					return nil, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected resume")
					return nil, nil
				},
			}, nil
		},
		Now:                   func() time.Time { return now },
		PID:                   func() int { return 999 },
		WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
		ApplyProviderEvent:    func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
		MarkStalled:           func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun:           func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
		ChangedPaths:          func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		ReadJSON:              func(string, any) error { return nil },
		FileExists:            func(string) bool { return false },
	})
	if !errors.Is(err, preflightErr) && errs.Code(err) != errs.CodeProviderAuthRequired {
		t.Fatalf("ExecutePreparedRun(preflight) = %v", err)
	}
	if startCalled {
		t.Fatal("provider start should not run after preflight failure")
	}
	current, getErr := store.GetRun(context.Background(), run.RunID)
	if getErr != nil {
		t.Fatalf("GetRun(): %v", getErr)
	}
	if current.ErrorCode != errs.CodeProviderAuthRequired || current.RuntimeState != schema.RuntimeFailed {
		t.Fatalf("run after preflight = %+v", current)
	}
}

func TestExecutePreparedRunInterruptsOnCancelRequest(t *testing.T) {
	now := time.Date(2026, 3, 19, 4, 30, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_cancel_request",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_cancel_request",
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
		PromptHash:    "hash_cancel_request",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var cancelRequested atomic.Bool
	interruptCalled := make(chan time.Duration, 1)
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancelRequested.Store(true)
	}()

	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      1,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
					return mockHandle{
						interruptFn: func(grace time.Duration) error {
							interruptCalled <- grace
							return nil
						},
						waitFn: func() schema.ExitStatus {
							select {
							case <-interruptCalled:
								return schema.ExitStatus{}
							case <-time.After(3 * time.Second):
								t.Fatal("Wait() did not observe cancel-triggered interrupt")
								return schema.ExitStatus{ExitCode: 1}
							}
						},
					}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected resume")
					return nil, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return nil, nil
		},
		ApplyProviderEvent: func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
		MarkStalled:        func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, _ schema.ExitStatus, _ *schema.ProviderResult, _ error, _, _, interrupted bool) {
			if !interrupted {
				t.Fatal("FinalizeRun(interrupted) = false, want true")
			}
			run.RuntimeState = schema.RuntimeInterrupted
			run.TaskState = schema.TaskRetryable
			run.UpdatedAt = schema.NowRFC3339(now.Add(2 * time.Second))
			run.EndedAt = run.UpdatedAt
		},
		ChangedPaths:       func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
		WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:           func(string, any) error { return nil },
		FileExists: func(path string) bool {
			return cancelRequested.Load() && path == rundir.CancelRequestedPath(store.RunDir(run.WorkspaceID, run.RunID))
		},
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(cancel request): %v", err)
	}
	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if current.RuntimeState != schema.RuntimeInterrupted || current.TaskState != schema.TaskRetryable {
		t.Fatalf("run = %+v", current)
	}
}

func TestExecutePreparedRunMarksAbsoluteTimeout(t *testing.T) {
	now := time.Date(2026, 3, 19, 5, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_run_timeout",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_timeout",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		PromptHash:        "hash_timeout",
		RunTimeoutSeconds: 1,
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	interruptCalled := make(chan struct{}, 1)
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      5,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.thread.started", SessionID: "session-timeout"})
					return mockHandle{
						interruptFn: func(time.Duration) error {
							select {
							case interruptCalled <- struct{}{}:
							default:
							}
							return nil
						},
						waitFn: func() schema.ExitStatus {
							<-interruptCalled
							return schema.ExitStatus{ExitCode: 124}
						},
					}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected resume")
					return nil, nil
				},
			}, nil
		},
		Now:             time.Now,
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return nil, errs.Wrap(errs.CodeResultInvalid, "result.json is missing", os.ErrNotExist)
		},
		ApplyProviderEvent: func(run *schema.RunRecord, event schema.ProviderEvent, _ time.Duration) {
			if event.SessionID != "" {
				run.ProviderSessionID = event.SessionID
			}
			run.LastEventAt = event.TS
			run.RuntimeState = schema.RuntimeRunning
			run.TaskState = schema.TaskInProgress
		},
		MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, errs.CodeResultInvalid, errs.Code)
		},
		ChangedPaths:         func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		ActuallyChangedPaths: func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		CaptureGitSnapshot:   func(string, int) (*schema.GitSnapshot, error) { return &schema.GitSnapshot{Head: "abc"}, nil },
		WriteGitSnapshot:     func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:             func(string, any) error { return nil },
		FileExists:           func(string) bool { return false },
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(): %v", err)
	}

	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if current.RuntimeState != schema.RuntimeFailed || current.TaskState != schema.TaskRetryable {
		t.Fatalf("run state = %s/%s, want failed/retryable_error", current.RuntimeState, current.TaskState)
	}
	if current.ErrorCode != errs.CodeRunTimeout {
		t.Fatalf("ErrorCode = %q, want %q", current.ErrorCode, errs.CodeRunTimeout)
	}
	if current.DeadlineAt == "" {
		t.Fatal("DeadlineAt = empty, want persisted deadline")
	}
	events, err := os.ReadFile(store.PathsForRun(current).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	if !strings.Contains(string(events), `"type":"run.timeout"`) {
		t.Fatalf("events missing run.timeout: %s", string(events))
	}
}

func TestExecutePreparedRunMarksAbsoluteTimeoutDuringStartup(t *testing.T) {
	now := time.Date(2026, 3, 19, 5, 30, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_run_timeout_start",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_timeout_start",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		PromptHash:        "hash_timeout_start",
		RunTimeoutSeconds: 1,
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      5,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return startupTimeoutProvider{}, nil
		},
		Now:             time.Now,
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return nil, errs.Wrap(errs.CodeResultInvalid, "result.json is missing", os.ErrNotExist)
		},
		ApplyProviderEvent: func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
		MarkStalled:        func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, errs.CodeResultInvalid, errs.Code)
		},
		ChangedPaths:         func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		ActuallyChangedPaths: func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		CaptureGitSnapshot:   func(string, int) (*schema.GitSnapshot, error) { return &schema.GitSnapshot{Head: "abc"}, nil },
		WriteGitSnapshot:     func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:             func(string, any) error { return nil },
		FileExists:           func(string) bool { return false },
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ExecutePreparedRun() error = %v, want deadline exceeded", err)
	}
	if errs.Code(err) != errs.CodeRunTimeout {
		t.Fatalf("ExecutePreparedRun() code = %q, want %q", errs.Code(err), errs.CodeRunTimeout)
	}

	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if current.ErrorCode != errs.CodeRunTimeout {
		t.Fatalf("ErrorCode = %q, want %q", current.ErrorCode, errs.CodeRunTimeout)
	}
	if current.RuntimeState != schema.RuntimeFailed || current.TaskState != schema.TaskRetryable {
		t.Fatalf("run state = %s/%s, want failed/retryable_error", current.RuntimeState, current.TaskState)
	}
	events, err := os.ReadFile(store.PathsForRun(current).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	eventsText := string(events)
	if !strings.Contains(eventsText, `"type":"run.timeout"`) {
		t.Fatalf("events missing run.timeout: %s", eventsText)
	}
	if !strings.Contains(eventsText, `"error_code":"E_RUN_TIMEOUT"`) {
		t.Fatalf("events missing timeout error code: %s", eventsText)
	}
}

func TestExecutePreparedRunFiltersMissionControlPaths(t *testing.T) {
	now := time.Date(2026, 3, 22, 8, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspaceRoot): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_supervision_filter",
		WorkspaceRoot: workspaceRoot,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`goal = "Filter mission control paths"`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_supervision_filter",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_supervision_filter",
		MissionPath:   missionPath,
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("compiled prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, &schema.GitSnapshot{
		Branch:    "main",
		Head:      "abc123",
		Dirty:     true,
		Modified:  []string{"mission.toml"},
		Untracked: []string{".orxtr/local.toml", ".orxtr/artifacts/plan.md"},
		FileHashes: map[string]string{
			"mission.toml":             "hash-mission-before",
			".orxtr/local.toml":        "hash-local-before",
			".orxtr/artifacts/plan.md": "hash-artifact-before",
		},
	}); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	result := &schema.ProviderResult{TaskState: schema.TaskDone}
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      1,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.thread.started", SessionID: "session-filter"})
					_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now.Add(time.Second)), Type: "provider.turn.completed"})
					return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{ExitCode: 0} }}, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 1001 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return result, nil
		},
		ApplyProviderEvent: live.ApplyProviderEvent,
		MarkStalled:        live.MarkStalled,
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, "E_RESULT_INVALID", func(error) string { return "E_RESULT" })
		},
		ChangedPaths: func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string {
			return []string{"mission.toml", ".orxtr/local.toml", ".orxtr/runtime/missions/mr_1/artifacts/plan.md", ".orxtr/result.json", ".orxtr/provider-results/run_1.json", ".orxtr/artifacts/plan.md", "main.go"}
		},
		ActuallyChangedPaths: func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string {
			return []string{"mission.toml", ".orxtr/local.toml", ".orxtr/runtime/missions/mr_1/artifacts/plan.md", ".orxtr/provider-results/run_1.json", ".orxtr/artifacts/plan.md", "main.go"}
		},
		CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) {
			return &schema.GitSnapshot{
				Branch:    "main",
				Head:      "def456",
				Dirty:     true,
				Modified:  []string{"mission.toml", "main.go"},
				Untracked: []string{".orxtr/local.toml", ".orxtr/runtime/missions/mr_1/artifacts/plan.md", ".orxtr/provider-results/run_1.json", ".orxtr/artifacts/plan.md"},
				FileHashes: map[string]string{
					"mission.toml":      "hash-mission-after",
					"main.go":           "hash-main-after",
					".orxtr/local.toml": "hash-local-after",
					".orxtr/runtime/missions/mr_1/artifacts/plan.md": "hash-runtime-after",
					".orxtr/provider-results/run_1.json":             "hash-recovery-after",
					".orxtr/artifacts/plan.md":                       "hash-artifact-after",
				},
			}, nil
		},
		WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
			data, err := json.Marshal(snapshot)
			if err != nil {
				return err
			}
			return os.WriteFile(path, data, 0o600)
		},
		ReadJSON: func(path string, value any) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return json.Unmarshal(data, value)
		},
		FileExists: func(string) bool { return true },
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(): %v", err)
	}

	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if got := current.ChangedPaths; !reflect.DeepEqual(got, []string{".orxtr/result.json", "main.go"}) {
		t.Fatalf("ChangedPaths = %#v", got)
	}
	if got := current.ModifiedByRun; !reflect.DeepEqual(got, []string{"main.go"}) {
		t.Fatalf("ModifiedByRun = %#v", got)
	}

	var gitAfter schema.GitSnapshot
	gitAfterData, err := os.ReadFile(rundir.GitAfterPath(store.RunDir(run.WorkspaceID, run.RunID)))
	if err != nil {
		t.Fatalf("ReadFile(git-after): %v", err)
	}
	if err := json.Unmarshal(gitAfterData, &gitAfter); err != nil {
		t.Fatalf("Unmarshal(git-after): %v", err)
	}
	if !reflect.DeepEqual(gitAfter.Modified, []string{"main.go"}) {
		t.Fatalf("gitAfter.Modified = %#v", gitAfter.Modified)
	}
	if !reflect.DeepEqual(gitAfter.Untracked, []string{}) {
		t.Fatalf("gitAfter.Untracked = %#v", gitAfter.Untracked)
	}
}

func TestExecutePreparedRunRecodesCodedStartupTimeoutAsRunTimeout(t *testing.T) {
	now := time.Date(2026, 3, 23, 0, 30, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_coded_timeout",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_timeout_coded_start",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		PromptHash:        "hash_timeout_coded_start",
		RunTimeoutSeconds: 1,
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      5,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return codedStartupTimeoutProvider{}, nil
		},
		Now:             time.Now,
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return nil, errs.Wrap(errs.CodeResultInvalid, "result.json is missing", os.ErrNotExist)
		},
		ApplyProviderEvent: func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
		MarkStalled:        func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, errs.CodeResultInvalid, errs.Code)
		},
		ChangedPaths:         func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		ActuallyChangedPaths: func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		CaptureGitSnapshot:   func(string, int) (*schema.GitSnapshot, error) { return &schema.GitSnapshot{Head: "abc"}, nil },
		WriteGitSnapshot:     func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:             func(string, any) error { return nil },
		FileExists:           func(string) bool { return false },
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ExecutePreparedRun() error = %v, want deadline exceeded", err)
	}
	if errs.Code(err) != errs.CodeRunTimeout {
		t.Fatalf("ExecutePreparedRun() code = %q, want %q", errs.Code(err), errs.CodeRunTimeout)
	}
}

func TestExecutePreparedRunPromotesProviderFailureDetail(t *testing.T) {
	t.Run("claude turn failed replaces missing result error", func(t *testing.T) {
		now := time.Date(2026, 3, 21, 9, 0, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_claude_failure_detail",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_claude_failure_detail",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			InvocationCWD: workspace.WorkspaceRoot,
			Provider:      schema.ProviderClaude,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_claude_failure_detail",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{
			StallTimeoutSeconds:      1,
			HeartbeatIntervalSeconds: 1,
			Context:                  schema.ContextConfig{MaxGitPaths: 10},
		}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.thread.started", SessionID: "claude-session"})
						_ = sink(schema.ProviderEvent{
							TS:   schema.NowRFC3339(now.Add(time.Second)),
							Type: "provider.turn.failed",
							Payload: map[string]any{
								"type":   "result",
								"result": "API Error: Unable to connect to API (FailedToOpenSocket)",
							},
						})
						return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{ExitCode: 1} }}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("unexpected resume")
						return nil, nil
					},
				}, nil
			},
			Now:             func() time.Time { return now },
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
				return nil, errs.Wrap(errs.CodeResultInvalid, "result.json is missing", os.ErrNotExist)
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
				live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, errs.CodeResultInvalid, errs.Code)
			},
			ChangedPaths:       live.ChangedPaths,
			CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
			WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(string) bool { return false },
		})
		if err != nil {
			t.Fatalf("ExecutePreparedRun(): %v", err)
		}
		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			t.Fatalf("GetRun(): %v", err)
		}
		if got := current.ErrorCode; got != errs.CodeProviderRuntime {
			t.Fatalf("ErrorCode = %q, want %q", got, errs.CodeProviderRuntime)
		}
		if got := current.ErrorMessage; got != "API Error: Unable to connect to API (FailedToOpenSocket)" {
			t.Fatalf("ErrorMessage = %q", got)
		}
	})

	t.Run("codex final turn failure beats reconnect noise and parse error", func(t *testing.T) {
		now := time.Date(2026, 3, 21, 9, 5, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_codex_failure_detail",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_codex_failure_detail",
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
			PromptHash:    "hash_codex_failure_detail",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{
			StallTimeoutSeconds:      1,
			HeartbeatIntervalSeconds: 1,
			Context:                  schema.ContextConfig{MaxGitPaths: 10},
		}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.thread.started", SessionID: "codex-session"})
						_ = sink(schema.ProviderEvent{
							TS:   schema.NowRFC3339(now.Add(time.Second)),
							Type: "provider.error",
							Payload: map[string]any{
								"type":    "error",
								"message": "Reconnecting... 5/5 (stream disconnected before completion: failed to lookup address information: nodename nor servname provided, or not known)",
							},
						})
						_ = sink(schema.ProviderEvent{
							TS:   schema.NowRFC3339(now.Add(2 * time.Second)),
							Type: "provider.turn.failed",
							Payload: map[string]any{
								"type": "turn.failed",
								"error": map[string]any{
									"message": "stream disconnected before completion: error sending request for url (https://chatgpt.com/backend-api/codex/responses)",
								},
							},
						})
						return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{ExitCode: 1} }}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("unexpected resume")
						return nil, nil
					},
				}, nil
			},
			Now:             func() time.Time { return now },
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
				return nil, errs.Wrap(errs.CodeResultInvalid, "parse result.json", io.EOF)
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
				live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, errs.CodeResultInvalid, errs.Code)
			},
			ChangedPaths:       live.ChangedPaths,
			CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
			WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(string) bool { return false },
		})
		if err != nil {
			t.Fatalf("ExecutePreparedRun(): %v", err)
		}
		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			t.Fatalf("GetRun(): %v", err)
		}
		if got := current.ErrorCode; got != errs.CodeProviderRuntime {
			t.Fatalf("ErrorCode = %q, want %q", got, errs.CodeProviderRuntime)
		}
		want := "stream disconnected before completion: error sending request for url (https://chatgpt.com/backend-api/codex/responses)"
		if got := current.ErrorMessage; got != want {
			t.Fatalf("ErrorMessage = %q, want %q", got, want)
		}
	})

	t.Run("codex auth failure becomes provider auth required", func(t *testing.T) {
		now := time.Date(2026, 3, 21, 9, 10, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_codex_auth_failure",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_codex_auth_failure",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			InvocationCWD: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeMutate,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_codex_auth_failure",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		const want = "Codex authentication failed during execution: sign in again with `codex auth`, then retry the run."
		err := ExecutePreparedRun(context.Background(), store, schema.Config{
			StallTimeoutSeconds:      1,
			HeartbeatIntervalSeconds: 1,
			Context:                  schema.ContextConfig{MaxGitPaths: 10},
		}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.thread.started", SessionID: "codex-session"})
						_ = sink(schema.ProviderEvent{
							TS:   schema.NowRFC3339(now.Add(time.Second)),
							Type: "provider.error",
							Payload: map[string]any{
								"message": want,
							},
						})
						return mockHandle{waitFn: func() schema.ExitStatus {
							return schema.ExitStatus{ExitCode: 1, Signal: "terminated"}
						}}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("unexpected resume")
						return nil, nil
					},
				}, nil
			},
			Now:             func() time.Time { return now },
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
				return nil, errs.Wrap(errs.CodeResultInvalid, "result.json is missing", os.ErrNotExist)
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
				live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, errs.CodeResultInvalid, errs.Code)
			},
			ChangedPaths:       live.ChangedPaths,
			CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
			WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(string) bool { return false },
		})
		if err != nil {
			t.Fatalf("ExecutePreparedRun(): %v", err)
		}
		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			t.Fatalf("GetRun(): %v", err)
		}
		if got := current.RuntimeState; got != schema.RuntimeFailed {
			t.Fatalf("RuntimeState = %q, want %q", got, schema.RuntimeFailed)
		}
		if got := current.ErrorCode; got != errs.CodeProviderAuthRequired {
			t.Fatalf("ErrorCode = %q, want %q", got, errs.CodeProviderAuthRequired)
		}
		if got := current.ErrorMessage; got != want {
			t.Fatalf("ErrorMessage = %q, want %q", got, want)
		}
	})
}

func TestExecutePreparedRunDelayedResult(t *testing.T) {
	now := time.Date(2026, 3, 19, 4, 30, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_supervision_delayed",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_supervision_delayed",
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
		PromptHash:    "hash_supervision_delayed",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      1,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.turn.completed"})
					return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected resume")
					return nil, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			time.Sleep(25 * time.Millisecond)
			return &schema.ProviderResult{
				TaskState:  schema.TaskDone,
				SummaryMD:  "delayed",
				NextAction: "none",
				Questions:  []string{},
				Warnings:   []string{},
			}, nil
		},
		ApplyProviderEvent: func(run *schema.RunRecord, event schema.ProviderEvent, _ time.Duration) {
			run.LastEventAt = event.TS
			run.RuntimeState = schema.RuntimeRunning
			run.TaskState = schema.TaskInProgress
		},
		MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, _ error, _, _, _ bool) {
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = result.TaskState
			run.Result = result
			run.UpdatedAt = schema.NowRFC3339(now.Add(time.Second))
			run.EndedAt = run.UpdatedAt
			run.ExitCode = &exit.ExitCode
		},
		ChangedPaths:       func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
		WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:           func(string, any) error { return nil },
		FileExists:         func(string) bool { return false },
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(delayed result): %v", err)
	}

	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if current.RuntimeState != schema.RuntimeCompleted || current.TaskState != schema.TaskDone {
		t.Fatalf("run = %+v", current)
	}
	if current.Result == nil || current.Result.SummaryMD != "delayed" {
		t.Fatalf("Result = %#v, want delayed result", current.Result)
	}
}

func TestSpawnDetachedSupervisorSuccess(t *testing.T) {
	runLoaded := false
	err := SpawnDetachedSupervisor("run_spawn", SpawnDeps{
		Executable: func() (string, error) { return "/bin/sh", nil },
		OpenFile:   os.OpenFile,
		Pipe:       os.Pipe,
		Command: func(string, ...string) *exec.Cmd {
			return exec.Command("/bin/sh", "-c", "printf x >&3")
		},
		LoadRun: func(context.Context, string) (*schema.RunRecord, error) {
			runLoaded = true
			return &schema.RunRecord{SupervisorPID: 10, RuntimeState: schema.RuntimeRunning}, nil
		},
	})
	if err != nil {
		t.Fatalf("SpawnDetachedSupervisor(): %v", err)
	}
	if runLoaded {
		t.Fatal("LoadRun was called despite startup ack")
	}
}

func TestWriteDetachedStartupAckWritesSingleByte(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe(): %v", err)
	}
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()
	t.Setenv(detachedStartupAckFDEnv, strconv.Itoa(int(writer.Fd())))

	done := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 1)
		_, _ = io.ReadFull(reader, buf)
		done <- buf
	}()

	if err := writeDetachedStartupAck(); err != nil {
		t.Fatalf("writeDetachedStartupAck(): %v", err)
	}
	select {
	case buf := <-done:
		if len(buf) != 1 || buf[0] != 1 {
			t.Fatalf("ack payload = %v, want [1]", buf)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for startup ack")
	}
}

func TestSuperviseRun(t *testing.T) {
	now := time.Date(2026, 3, 19, 5, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_run", WorkspaceRoot: "/tmp/ws_run"}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_supervise",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_run",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	called := false
	notified := false
	err := SuperviseRun(context.Background(), run.RunID, SuperviseDeps{
		OpenStore: func() (*storepkg.Store, error) { return store, nil },
		ExecuteRunChain: func(_ context.Context, _ *storepkg.Store, current *schema.RunRecord) (*schema.RunRecord, error) {
			called = true
			if current.RunID != run.RunID {
				t.Fatalf("current.RunID = %q", current.RunID)
			}
			if current.SupervisorPID == 0 {
				t.Fatal("current.SupervisorPID = 0, want detached supervisor claim")
			}
			return current, nil
		},
		NotifyDetachedRun: func(_ context.Context, _ *storepkg.Store, current *schema.RunRecord) error {
			notified = true
			if current.RunID != run.RunID {
				t.Fatalf("notify current.RunID = %q", current.RunID)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("SuperviseRun(): %v", err)
	}
	if !called {
		t.Fatal("ExecuteRunChain was not called")
	}
	if !notified {
		t.Fatal("NotifyDetachedRun was not called")
	}
}

func TestExecutePreparedRunProviderError(t *testing.T) {
	now := time.Date(2026, 3, 19, 6, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_fail", WorkspaceRoot: "/tmp/ws_fail"}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_fail",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_fail",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	startErr := errs.Wrap(errs.CodeProviderNotFound, "provider missing", nil)
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      1,
		HeartbeatIntervalSeconds: 1,
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
					return nil, startErr
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					return nil, startErr
				},
			}, nil
		},
		Now:                   func() time.Time { return now },
		PID:                   func() int { return 999 },
		WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
		ApplyProviderEvent:    func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
		MarkStalled:           func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun:           func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
		ChangedPaths:          func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		ReadJSON:              func(string, any) error { return nil },
		FileExists:            func(string) bool { return false },
	})
	if errs.Code(err) != errs.CodeProviderNotFound {
		t.Fatalf("ExecutePreparedRun(provider error) code = %q, want %q", errs.Code(err), errs.CodeProviderNotFound)
	}
}
