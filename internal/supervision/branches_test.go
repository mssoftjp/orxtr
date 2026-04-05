package supervision

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type failingWriter struct{}

func (failingWriter) Write(context.Context, any) error { return errors.New("event failed") }
func (failingWriter) Flush() error                     { return nil }
func (failingWriter) Close() error                     { return nil }

var _ eventlog.Writer = failingWriter{}

func TestSpawnDetachedSupervisorBranches(t *testing.T) {
	t.Run("executable failure", func(t *testing.T) {
		err := SpawnDetachedSupervisor("run_spawn_fail", SpawnDeps{
			Executable: func() (string, error) { return "", errors.New("missing binary") },
			LoadRun: func(context.Context, string) (*schema.RunRecord, error) {
				return nil, nil
			},
		})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("SpawnDetachedSupervisor(executable) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("child exits before startup is reported", func(t *testing.T) {
		err := SpawnDetachedSupervisor("run_spawn_timeout", SpawnDeps{
			Executable: func() (string, error) { return "/bin/sh", nil },
			OpenFile:   os.OpenFile,
			Command: func(string, ...string) *exec.Cmd {
				return exec.Command("/bin/sh", "-c", "true")
			},
			LoadRun: func(context.Context, string) (*schema.RunRecord, error) {
				return &schema.RunRecord{RuntimeState: schema.RuntimeQueued}, nil
			},
			Sleep: func(time.Duration) {},
		})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("SpawnDetachedSupervisor(child exit) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("open dev null failure", func(t *testing.T) {
		err := SpawnDetachedSupervisor("run_spawn_devnull", SpawnDeps{
			Executable: func() (string, error) { return "/bin/sh", nil },
			OpenFile: func(string, int, os.FileMode) (*os.File, error) {
				return nil, errors.New("open failed")
			},
			LoadRun: func(context.Context, string) (*schema.RunRecord, error) {
				return nil, nil
			},
		})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("SpawnDetachedSupervisor(open devnull) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("start failure", func(t *testing.T) {
		err := SpawnDetachedSupervisor("run_spawn_start", SpawnDeps{
			Executable: func() (string, error) { return "/definitely/missing/orxtr", nil },
			OpenFile:   os.OpenFile,
			Command: func(string, ...string) *exec.Cmd {
				return exec.Command("/definitely/missing/orxtr")
			},
			LoadRun: func(context.Context, string) (*schema.RunRecord, error) {
				return nil, nil
			},
		})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("SpawnDetachedSupervisor(start fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})
}

func TestExecutePreparedRunDependencyBranches(t *testing.T) {
	base := ExecuteDeps{
		ProviderFor:     func(schema.Config, string) (providerapi.Provider, error) { return nil, nil },
		WriteFileAtomic: func(string, []byte, os.FileMode) error { return nil },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return nil, nil
		},
		ApplyProviderEvent: func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
		MarkStalled:        func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun:        func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
		ChangedPaths:       func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		ReadJSON:           func(string, any) error { return nil },
		FileExists:         func(string) bool { return false },
	}
	cases := []struct {
		name string
		edit func(*ExecuteDeps)
	}{
		{"writer", func(d *ExecuteDeps) { d.WriteFileAtomic = nil }},
		{"result", func(d *ExecuteDeps) { d.LoadAndValidateResult = nil }},
		{"apply", func(d *ExecuteDeps) { d.ApplyProviderEvent = nil }},
		{"stall", func(d *ExecuteDeps) { d.MarkStalled = nil }},
		{"finalize", func(d *ExecuteDeps) { d.FinalizeRun = nil }},
		{"changed", func(d *ExecuteDeps) { d.ChangedPaths = nil }},
		{"readjson", func(d *ExecuteDeps) { d.ReadJSON = nil }},
		{"exists", func(d *ExecuteDeps) { d.FileExists = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := base
			tc.edit(&deps)
			err := ExecutePreparedRun(context.Background(), nil, schema.Config{}, &schema.RunRecord{}, deps)
			if errs.Code(err) != errs.CodeInternal {
				t.Fatalf("ExecutePreparedRun(%s) code = %q, want %q", tc.name, errs.Code(err), errs.CodeInternal)
			}
		})
	}
}

func TestExecutePreparedRunContinuationAndFlags(t *testing.T) {
	now := time.Date(2026, 3, 19, 9, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_supervision_resume",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_supervision_resume",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "resume-session",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		ContinueOfRunID:   "run_previous",
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		PromptHash:        "hash_resume",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	resumeCalled := false
	preflightCalled := false
	var finalizeTurnCompleted bool
	var finalizeTurnFailed bool
	var finalizeInterrupted bool
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		StallTimeoutSeconds:      1,
		HeartbeatIntervalSeconds: 1,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				preflightFn: func(context.Context) error {
					preflightCalled = true
					return nil
				},
				startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected start for continuation")
					return nil, nil
				},
				resumeFn: func(spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
					resumeCalled = sessionID == "resume-session"
					_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.turn.failed"})
					return mockHandle{waitFn: func() schema.ExitStatus {
						return schema.ExitStatus{ExitCode: 130, Signal: "interrupt"}
					}}, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return nil, errors.New("missing result")
		},
		ApplyProviderEvent: func(run *schema.RunRecord, event schema.ProviderEvent, _ time.Duration) {
			run.LastEventAt = event.TS
			run.RuntimeState = schema.RuntimeRunning
			run.TaskState = schema.TaskRetryable
		},
		MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, err error, turnCompleted, turnFailed, interrupted bool) {
			finalizeTurnCompleted = turnCompleted
			finalizeTurnFailed = turnFailed
			finalizeInterrupted = interrupted
			run.RuntimeState = schema.RuntimeInterrupted
			run.TaskState = schema.TaskRetryable
			run.ExitCode = &exit.ExitCode
			run.Signal = exit.Signal
			run.ErrorCode = errs.CodeResultInvalid
			run.EndedAt = schema.NowRFC3339(now.Add(time.Second))
			run.UpdatedAt = run.EndedAt
		},
		ChangedPaths:       func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
		WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:           func(string, any) error { return nil },
		FileExists:         func(string) bool { return false },
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(): %v", err)
	}
	if !resumeCalled {
		t.Fatal("provider resume path was not used")
	}
	if preflightCalled {
		t.Fatal("preflight should be skipped for resumed sessions")
	}
	if finalizeTurnCompleted || !finalizeTurnFailed || finalizeInterrupted {
		t.Fatalf("finalize flags = completed:%v failed:%v interrupted:%v", finalizeTurnCompleted, finalizeTurnFailed, finalizeInterrupted)
	}
}

func TestExecutePreparedRunEarlyFailureBranches(t *testing.T) {
	now := time.Date(2026, 3, 19, 9, 15, 0, 0, time.UTC)

	newRun := func(id string) *schema.RunRecord {
		return &schema.RunRecord{
			RunID:         id,
			WorkspaceID:   "ws_supervision_fail",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_supervision_fail",
		}
	}

	t.Run("provider factory failure", func(t *testing.T) {
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := newRun("run_provider_fail")
		run.WorkspaceRoot = filepath.Join(t.TempDir(), "workspace-provider")
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return nil, errors.New("provider failed")
			},
			WriteFileAtomic:       func(string, []byte, os.FileMode) error { return nil },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
			ApplyProviderEvent:    func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
			MarkStalled:           func(*schema.RunRecord, time.Time, time.Duration) {},
			FinalizeRun:           func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
			ChangedPaths:          func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
			ReadJSON:              func(string, any) error { return nil },
			FileExists:            func(string) bool { return false },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(provider fail) error = nil, want failure")
		}
	})

	t.Run("write supervisor pid failure", func(t *testing.T) {
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := newRun("run_supervisor_pid_fail")
		run.WorkspaceRoot = filepath.Join(t.TempDir(), "workspace-write")
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider should not start when pid write fails")
						return nil, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) { return nil, nil },
				}, nil
			},
			WriteFileAtomic:       func(string, []byte, os.FileMode) error { return errors.New("write failed") },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
			ApplyProviderEvent:    func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
			MarkStalled:           func(*schema.RunRecord, time.Time, time.Duration) {},
			FinalizeRun:           func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
			ChangedPaths:          func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
			ReadJSON:              func(string, any) error { return nil },
			FileExists:            func(string) bool { return false },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(write fail) error = nil, want failure")
		}
	})

	t.Run("provider start failure finalizes run", func(t *testing.T) {
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := newRun("run_provider_start_fail")
		run.WorkspaceRoot = filepath.Join(t.TempDir(), "workspace-start")
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		startErr := errs.Wrap(errs.CodeProviderUnsupported, "start failed", nil)
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, startErr
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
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
			FinalizeRun:        func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {},
			ChangedPaths:       func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(string) bool { return false },
		})
		if !errors.Is(err, startErr) {
			t.Fatalf("ExecutePreparedRun(start fail) = %v, want %v", err, startErr)
		}
		current, getErr := store.GetRun(context.Background(), run.RunID)
		if getErr != nil {
			t.Fatalf("GetRun(): %v", getErr)
		}
		if current.RuntimeState != schema.RuntimeFailed || current.TaskState != schema.TaskRetryable {
			t.Fatalf("current = %+v", current)
		}
		if current.ErrorCode != errs.CodeProviderUnsupported {
			t.Fatalf("ErrorCode = %q", current.ErrorCode)
		}
	})
}

func TestEmitStateTransitionEventsAndSuperviseErrors(t *testing.T) {
	t.Run("emit transitions and terminal helper", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 9, 30, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := &schema.RunRecord{
			RunID:         "run_emit_events",
			WorkspaceID:   "ws_emit_events",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_emit",
		}
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		run.RuntimeState = schema.RuntimeCompleted
		run.TaskState = schema.TaskDone
		if err := emitStateTransitionEvents(store, run, schema.RuntimeRunning, schema.TaskInProgress); err != nil {
			t.Fatalf("emitStateTransitionEvents(): %v", err)
		}
		events, err := os.ReadFile(store.PathsForRun(run).NormalizedEvent)
		if err != nil {
			t.Fatalf("ReadFile(events): %v", err)
		}
		text := string(events)
		if !strings.Contains(text, `"from":"running","to":"completed"`) || !strings.Contains(text, `"from":"in_progress","to":"done"`) {
			t.Fatalf("events = %s", text)
		}
		if !isTerminal(schema.RuntimeCompleted) || !isTerminal(schema.RuntimeFailed) || !isTerminal(schema.RuntimeInterrupted) || isTerminal(schema.RuntimeRunning) {
			t.Fatal("isTerminal() returned unexpected values")
		}
	})

	t.Run("emit transitions no-op", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 9, 40, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := &schema.RunRecord{
			RunID:         "run_emit_noop",
			WorkspaceID:   "ws_emit_noop",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_emit_noop",
		}
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		if err := emitStateTransitionEvents(store, run, schema.RuntimeRunning, schema.TaskInProgress); err != nil {
			t.Fatalf("emitStateTransitionEvents(no-op): %v", err)
		}
		if _, err := os.Stat(store.PathsForRun(run).NormalizedEvent); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("events file err = %v, want not-exist", err)
		}
	})

	t.Run("emit transitions append failure", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 9, 45, 0, 0, time.UTC)
		store := openSupervisionTestStoreWithDepsAtRoot(t, t.TempDir(), now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer { return failingWriter{} }
		})
		defer func() { _ = store.Close() }()

		run := &schema.RunRecord{
			RunID:         "run_emit_fail",
			WorkspaceID:   "ws_emit_fail",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_emit_fail",
		}
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		if err := emitStateTransitionEvents(store, run, schema.RuntimeRunning, schema.TaskInProgress); err == nil {
			t.Fatal("emitStateTransitionEvents(fail) error = nil, want failure")
		}
	})

	t.Run("supervise run store failure", func(t *testing.T) {
		if err := SuperviseRun(context.Background(), "run_missing", SuperviseDeps{
			OpenStore: func() (*storepkg.Store, error) { return nil, errors.New("open failed") },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return nil, nil
			},
		}); err == nil {
			t.Fatal("SuperviseRun(open store fail) error = nil, want failure")
		}
	})

	t.Run("supervise run missing run", func(t *testing.T) {
		store := openSupervisionTestStore(t, time.Date(2026, 3, 19, 9, 50, 0, 0, time.UTC))
		defer func() { _ = store.Close() }()
		if err := SuperviseRun(context.Background(), "run_missing", SuperviseDeps{
			OpenStore: func() (*storepkg.Store, error) { return store, nil },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return nil, nil
			},
		}); err == nil {
			t.Fatal("SuperviseRun(missing run) error = nil, want failure")
		}
	})

	t.Run("supervise run chain failure", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 10, 0, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := &schema.RunRecord{
			RunID:         "run_supervise_fail",
			WorkspaceID:   "ws_supervise_fail",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_supervise_fail",
		}
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		if err := SuperviseRun(context.Background(), run.RunID, SuperviseDeps{
			OpenStore: func() (*storepkg.Store, error) { return store, nil },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return nil, errors.New("chain failed")
			},
		}); err == nil {
			t.Fatal("SuperviseRun(chain fail) error = nil, want failure")
		}
	})
}
