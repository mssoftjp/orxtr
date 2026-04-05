package supervision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/mission"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestExecutePreparedRunRequiresSpecificDeps(t *testing.T) {
	now := time.Date(2026, 3, 19, 11, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_supervision_deps", WorkspaceRoot: filepath.Join(t.TempDir(), "workspace")}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_supervision_deps",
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
		PromptHash:    "hash_supervision_deps",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	base := ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
					return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 42 },
		WriteFileAtomic: func(string, []byte, os.FileMode) error { return nil },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return &schema.ProviderResult{TaskState: schema.TaskDone}, nil
		},
		ApplyProviderEvent: func(*schema.RunRecord, schema.ProviderEvent, time.Duration) {},
		MarkStalled:        func(*schema.RunRecord, time.Time, time.Duration) {},
		FinalizeRun: func(run *schema.RunRecord, _ schema.ExitStatus, result *schema.ProviderResult, _ error, _, _, _ bool) {
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = result.TaskState
			run.UpdatedAt = schema.NowRFC3339(now)
			run.EndedAt = run.UpdatedAt
		},
		ChangedPaths:       func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string { return nil },
		ReadJSON:           func(string, any) error { return nil },
		FileExists:         func(string) bool { return false },
		CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
		WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
	}

	cases := []struct {
		name string
		edit func(*ExecuteDeps)
	}{
		{"writer", func(d *ExecuteDeps) { d.WriteFileAtomic = nil }},
		{"resultLoader", func(d *ExecuteDeps) { d.LoadAndValidateResult = nil }},
		{"applyEvent", func(d *ExecuteDeps) { d.ApplyProviderEvent = nil }},
		{"markStalled", func(d *ExecuteDeps) { d.MarkStalled = nil }},
		{"finalize", func(d *ExecuteDeps) { d.FinalizeRun = nil }},
		{"changedPaths", func(d *ExecuteDeps) { d.ChangedPaths = nil }},
		{"readJSON", func(d *ExecuteDeps) { d.ReadJSON = nil }},
		{"fileExists", func(d *ExecuteDeps) { d.FileExists = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := base
			tc.edit(&deps)
			if err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, deps); errs.Code(err) != errs.CodeInternal {
				t.Fatalf("ExecutePreparedRun(%s) code = %q, want %q", tc.name, errs.Code(err), errs.CodeInternal)
			}
		})
	}
}

func TestAccountMissionTokenUsagePersistsWorkspaceRuntimeStateWhenStateRootMirrorFails(t *testing.T) {
	now := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_supervision_local",
		WorkspaceID:            "ws_supervision_local",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		Status:                 schema.MissionRunRunning,
		CurrentPhase:           0,
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			Status: schema.PhaseStatusRunning,
		}},
		CreatedAt: schema.NowRFC3339(now),
		UpdatedAt: schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	missionRunDir := store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)
	if err := os.Chmod(missionRunDir, 0o500); err != nil {
		t.Fatalf("Chmod(missionRunDir): %v", err)
	}
	defer func() { _ = os.Chmod(missionRunDir, 0o700) }()

	run := &schema.RunRecord{
		RunID:                    "run_supervision_local",
		MissionRunID:             missionRun.MissionRunID,
		InputTokens:              80,
		OutputTokens:             20,
		TotalTokens:              100,
		TokenUsageReliable:       true,
		AutoIterationMechanism:   schema.AutoIterationMechanismProviderContinuation,
		AutoIterationSourcePhase: "implement",
		AutoIterationSourceIndex: 0,
		AutoIterationTargetPhase: "implement",
		AutoIterationTargetIndex: 0,
	}
	if err := accountMissionTokenUsage(ctx, store, run); err != nil {
		t.Fatalf("accountMissionTokenUsage(): %v", err)
	}

	snapshot, err := mission.ReadMissionRunSnapshot(mission.WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID))
	if err != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", err)
	}
	if snapshot == nil {
		t.Fatal("runtime snapshot = nil")
	}
	if snapshot.TotalTokens != 100 {
		t.Fatalf("runtime TotalTokens = %d, want 100", snapshot.TotalTokens)
	}
	if snapshot.AutoIteration == nil || snapshot.AutoIteration.TotalTokens != 100 {
		t.Fatalf("runtime AutoIteration = %+v", snapshot.AutoIteration)
	}
	if !supervisionWarningsContain(snapshot.Warnings, "failed to mirror to state root") {
		t.Fatalf("runtime warnings = %+v", snapshot.Warnings)
	}
}

func supervisionWarningsContain(warnings []string, want string) bool {
	want = strings.TrimSpace(want)
	for _, warning := range warnings {
		if strings.Contains(strings.TrimSpace(warning), want) {
			return true
		}
	}
	return false
}

func TestExecutePreparedRunAdditionalFailures(t *testing.T) {
	now := time.Date(2026, 3, 19, 11, 30, 0, 0, time.UTC)

	t.Run("workspace lock contention", func(t *testing.T) {
		root := t.TempDir()
		store, err := storepkg.Open(root, storepkg.Dependencies{
			EnsureDir:       os.MkdirAll,
			FileExists:      func(path string) bool { _, err := os.Stat(path); return err == nil },
			ReadDir:         os.ReadDir,
			RemoveAll:       os.RemoveAll,
			WriteFileAtomic: fsutil.WriteFileAtomic,
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			ReadJSON:        fsutil.ReadJSON,
			WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
				return fsutil.WriteJSONAtomic(path, snapshot, 0o600)
			},
			AcquireLock: func(string) (storepkg.Lock, error) {
				return nil, errs.Wrap(errs.CodeWorkspaceLocked, "workspace is already running an active orxtr task", errors.New("locked"))
			},
			AcquireLockBlocking: func(path string) (storepkg.Lock, error) { return fsutil.AcquireLockBlocking(path) },
			PID:                 func() int { return 2345 },
			Now:                 func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("store.Open(): %v", err)
		}
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_lock_fail", WorkspaceRoot: filepath.Join(t.TempDir(), "workspace")}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_lock_fail",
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
			PromptHash:    "hash_lock_fail",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		err = ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				t.Fatal("provider should not be constructed when workspace is locked")
				return nil, nil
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
		if errs.Code(err) != errs.CodeWorkspaceLocked {
			t.Fatalf("ExecutePreparedRun(lock contention) code = %q, want %q", errs.Code(err), errs.CodeWorkspaceLocked)
		}
	})

	t.Run("provider factory failure", func(t *testing.T) {
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_provider_fail", WorkspaceRoot: filepath.Join(t.TempDir(), "workspace")}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_provider_fail",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_provider_fail",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor:           func(schema.Config, string) (providerapi.Provider, error) { return nil, errors.New("provider failed") },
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

	t.Run("supervisor pid write failure", func(t *testing.T) {
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_writer_fail", WorkspaceRoot: filepath.Join(t.TempDir(), "workspace")}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_writer_fail",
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
			PromptHash:    "hash_writer_fail",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider should not start when pid file write fails")
						return nil, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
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
}

func TestEmitStateTransitionEventsBranches(t *testing.T) {
	now := time.Date(2026, 3, 19, 12, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{
		RunID:         "run_emit_branches",
		WorkspaceID:   "ws_emit_branches",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_emit_branches",
	}
	if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	t.Run("no changes emits nothing", func(t *testing.T) {
		if err := emitStateTransitionEvents(store, run, run.RuntimeState, run.TaskState); err != nil {
			t.Fatalf("emitStateTransitionEvents(no changes): %v", err)
		}
	})

	t.Run("runtime only emits one event", func(t *testing.T) {
		run.RuntimeState = schema.RuntimeRunning
		if err := emitStateTransitionEvents(store, run, schema.RuntimeQueued, run.TaskState); err != nil {
			t.Fatalf("emitStateTransitionEvents(runtime only): %v", err)
		}
	})

	t.Run("task only emits one event", func(t *testing.T) {
		run.TaskState = schema.TaskDone
		if err := emitStateTransitionEvents(store, run, run.RuntimeState, schema.TaskInProgress); err != nil {
			t.Fatalf("emitStateTransitionEvents(task only): %v", err)
		}
	})
}

func TestSuperviseRunAdditionalBranches(t *testing.T) {
	t.Run("load run failure", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 12, 30, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		if err := SuperviseRun(context.Background(), "run_missing", SuperviseDeps{
			OpenStore: func() (*storepkg.Store, error) { return store, nil },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return nil, nil
			},
		}); err == nil {
			t.Fatal("SuperviseRun(load run fail) error = nil, want failure")
		}
	})

	t.Run("execute run chain failure", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 12, 45, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_supervise_fail", WorkspaceRoot: "/tmp/ws_supervise_fail"}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_supervise_fail",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_supervise_fail",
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

	t.Run("notification failure is non-fatal", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 12, 50, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()
		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_supervise_notify", WorkspaceRoot: "/tmp/ws_supervise_notify"}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_supervise_notify",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_supervise_notify",
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		if err := SuperviseRun(context.Background(), run.RunID, SuperviseDeps{
			OpenStore: func() (*storepkg.Store, error) { return store, nil },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return run, nil
			},
			NotifyDetachedRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error {
				return errors.New("notify failed")
			},
		}); err != nil {
			t.Fatalf("SuperviseRun(notification fail) = %v, want nil", err)
		}
	})
}
