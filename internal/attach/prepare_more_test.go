package attach

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/appserver"
	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/execution"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func basePrepareDepsForAttachTest(store *storepkg.Store, bootstrap, workspace schema.WorkspaceInfo) PrepareDeps {
	return PrepareDeps{
		OsGetwd: func() (string, error) { return bootstrap.WorkspaceRoot, nil },
		LoadConfig: func(string, configx.Overrides) (schema.Config, error) {
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.DefaultRuleSet = "base"
			cfg.ContextMode = "full"
			cfg.ExecutionPolicy.AllowOutsideGit = true
			return cfg, nil
		},
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return bootstrap, nil },
		ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return workspace, nil },
		OpenStore:            func() (*storepkg.Store, error) { return store, nil },
		ProviderModel:        func(schema.Config, string) string { return "" },
		ProviderEffort:       func(schema.Config, string) string { return "" },
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
			return nil, nil, errors.New("prepare failed")
		},
		Finalize: func(context.Context, *storepkg.Store, *schema.RunRecord, *appserver.Thread) error { return nil },
	}
}

func TestPrepareAdditionalErrorBranches(t *testing.T) {
	now := time.Date(2026, 3, 19, 10, 0, 0, 0, time.UTC)
	store := openAttachTestStore(t, now)
	defer func() { _ = store.Close() }()

	bootstrap := schema.WorkspaceInfo{
		WorkspaceRoot: filepath.Join(t.TempDir(), "bootstrap"),
		InvocationCWD: filepath.Join(t.TempDir(), "bootstrap"),
		WorkspaceID:   "ws_bootstrap_more",
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
		WorkspaceID:   "ws_attach_more",
		IsGitRepo:     true,
	}

	t.Run("global config load failure", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		deps.LoadConfig = func(string, configx.Overrides) (schema.Config, error) {
			return schema.Config{}, errors.New("config failed")
		}
		if _, _, err := Prepare(context.Background(), Options{SessionID: "session-1", Mode: schema.ModeInspect}, deps, nil); err == nil {
			t.Fatal("Prepare(config fail) error = nil, want failure")
		}
	})

	t.Run("resolve workspace fallback failure", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		deps.ResolveWorkspace = func(string, bool) (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{}, errors.New("workspace failed")
		}
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-2",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, deps, nil); err == nil {
			t.Fatal("Prepare(resolve workspace fail) error = nil, want failure")
		}
	})

	t.Run("mutate requires git", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		deps.LoadConfig = func(string, configx.Overrides) (schema.Config, error) {
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.DefaultRuleSet = "base"
			cfg.ContextMode = "full"
			cfg.ExecutionPolicy.AllowOutsideGit = true
			return cfg, nil
		}
		deps.ResolveWorkspace = func(string, bool) (schema.WorkspaceInfo, error) {
			ws := workspace
			ws.IsGitRepo = false
			return ws, nil
		}
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-3",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeMutate,
			AllowOutsideGit: boolPtrAttach(true),
		}, deps, nil); errs.Code(err) != errs.CodeGitRequired {
			t.Fatalf("Prepare(mutate non-git) code = %q, want %q", errs.Code(err), errs.CodeGitRequired)
		}
	})

	t.Run("store open failure", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		deps.OpenStore = func() (*storepkg.Store, error) { return nil, errors.New("open store failed") }
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-4",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, deps, nil); err == nil {
			t.Fatal("Prepare(open store fail) error = nil, want failure")
		}
	})

	t.Run("invalid auto continue option", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-5",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
			MaxAutoContinue: -1,
		}, deps, nil); errs.Code(err) != errs.CodeConfigInvalid {
			t.Fatalf("Prepare(invalid auto continue) code = %q, want %q", errs.Code(err), errs.CodeConfigInvalid)
		}
	})

	t.Run("prepare run failure", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-6",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, deps, nil); err == nil {
			t.Fatal("Prepare(prepare run fail) error = nil, want failure")
		}
	})

	t.Run("bootstrap workspace resolution failure", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		deps.ResolveInitWorkspace = func(string) (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{}, errors.New("bootstrap failed")
		}
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-7",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, deps, nil); err == nil {
			t.Fatal("Prepare(resolve init fail) error = nil, want failure")
		}
	})
}

func TestFinalizeWithoutStateTransitions(t *testing.T) {
	now := time.Date(2026, 3, 19, 10, 30, 0, 0, time.UTC)
	store := openAttachTestStore(t, now)
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{
		RunID:             "run_attach_finalize_same_state",
		WorkspaceID:       "ws_attach_finalize_same_state",
		WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session-same",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		CreatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
		PromptHash:        "hash_attach_same",
	}
	createAttachedPreparedRun(t, store, run)

	if err := Finalize(context.Background(), FinalizeDeps{
		ValidateResult:  func(schema.ProviderResult) error { return nil },
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		NowRFC3339:      schema.NowRFC3339,
		Now:             func() time.Time { return now },
	}, store, run, nil); err != nil {
		t.Fatalf("Finalize(): %v", err)
	}
	events, err := os.ReadFile(store.PathsForRun(run).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	text := string(events)
	if strings.Contains(text, `"type":"runtime.state.changed"`) || strings.Contains(text, `"type":"task.state.changed"`) {
		t.Fatalf("unexpected state transition events: %s", text)
	}
}

func TestPrepareConfigAndWarningBranches(t *testing.T) {
	now := time.Date(2026, 3, 19, 11, 0, 0, 0, time.UTC)
	store := openAttachTestStore(t, now)
	defer func() { _ = store.Close() }()

	bootstrap := schema.WorkspaceInfo{
		WorkspaceRoot: filepath.Join(t.TempDir(), "bootstrap"),
		InvocationCWD: filepath.Join(t.TempDir(), "bootstrap"),
		WorkspaceID:   "ws_bootstrap_warning",
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
		WorkspaceID:   "ws_attach_warning",
	}

	t.Run("second config load failure", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		loads := 0
		deps.LoadConfig = func(string, configx.Overrides) (schema.Config, error) {
			loads++
			if loads == 2 {
				return schema.Config{}, errors.New("bootstrap config failed")
			}
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.DefaultRuleSet = "base"
			cfg.ContextMode = "full"
			cfg.ExecutionPolicy.AllowOutsideGit = true
			return cfg, nil
		}
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-8",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, deps, nil); err == nil {
			t.Fatal("Prepare(second config fail) error = nil, want failure")
		}
	})

	t.Run("workspace config load failure", func(t *testing.T) {
		deps := basePrepareDepsForAttachTest(store, bootstrap, workspace)
		loads := 0
		deps.LoadConfig = func(string, configx.Overrides) (schema.Config, error) {
			loads++
			if loads == 3 {
				return schema.Config{}, errors.New("workspace config failed")
			}
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.DefaultRuleSet = "base"
			cfg.ContextMode = "full"
			cfg.ExecutionPolicy.AllowOutsideGit = true
			return cfg, nil
		}
		if _, _, err := Prepare(context.Background(), Options{
			SessionID:       "session-9",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, deps, nil); err == nil {
			t.Fatal("Prepare(third config fail) error = nil, want failure")
		}
	})

	t.Run("session warning is appended", func(t *testing.T) {
		loadCfg := func(string, configx.Overrides) (schema.Config, error) {
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.DefaultRuleSet = "base"
			cfg.ContextMode = "full"
			cfg.ExecutionPolicy.AllowOutsideGit = true
			return cfg, nil
		}
		runID := "run_attach_warning_branches"
		run, warnings, err := Prepare(context.Background(), Options{
			SessionID:       "session-10",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, PrepareDeps{
			OsGetwd:              func() (string, error) { return bootstrap.WorkspaceRoot, nil },
			LoadConfig:           loadCfg,
			ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return bootstrap, nil },
			ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return workspace, nil },
			OpenStore:            func() (*storepkg.Store, error) { return store, nil },
			ProviderModel:        func(schema.Config, string) string { return "" },
			ProviderEffort:       func(schema.Config, string) string { return "" },
			PrepareRun: func(ctx context.Context, s *storepkg.Store, cfg schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
				run := &schema.RunRecord{
					RunID:             runID,
					WorkspaceID:       ws.WorkspaceID,
					WorkspaceRoot:     ws.WorkspaceRoot,
					InvocationCWD:     ws.InvocationCWD,
					Provider:          input.ProviderName,
					ProviderSessionID: input.ContinueSessionID,
					Mode:              input.Mode,
					RuleSet:           input.RuleSet,
					RuntimeState:      schema.RuntimeQueued,
					TaskState:         schema.TaskInProgress,
					CreatedAt:         schema.NowRFC3339(now),
					UpdatedAt:         schema.NowRFC3339(now),
					PromptHash:        "hash_attach_warning_branches",
				}
				createAttachedPreparedRun(t, s, run)
				return run, []string{"prepare warning"}, nil
			},
			Finalize: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, thread *appserver.Thread) error {
				run.RuntimeState = schema.RuntimeCompleted
				run.TaskState = schema.TaskRetryable
				run.UpdatedAt = schema.NowRFC3339(now)
				run.EndedAt = run.UpdatedAt
				return s.UpsertRun(ctx, run)
			},
		}, func(schema.Config, string) (appserver.Client, error) {
			return unsupportedClient{}, nil
		})
		if err != nil {
			t.Fatalf("Prepare(session warning): %v", err)
		}
		if run == nil || run.RunID != runID {
			t.Fatalf("run = %+v", run)
		}
		if len(warnings) != 2 || warnings[0] != "prepare warning" {
			t.Fatalf("warnings = %v", warnings)
		}
		if !strings.Contains(warnings[1], "session lookup unavailable") {
			t.Fatalf("warnings = %v", warnings)
		}
	})

	t.Run("get run failure after finalize", func(t *testing.T) {
		localStore := openAttachTestStore(t, now)
		defer func() { _ = localStore.Close() }()
		runID := "run_attach_getrun_failure"
		run, warnings, err := Prepare(context.Background(), Options{
			SessionID:       "session-11",
			ProviderName:    schema.ProviderCodex,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, PrepareDeps{
			OsGetwd: func() (string, error) { return bootstrap.WorkspaceRoot, nil },
			LoadConfig: func(string, configx.Overrides) (schema.Config, error) {
				cfg := configx.Default()
				cfg.DefaultProvider = schema.ProviderCodex
				cfg.DefaultRuleSet = "base"
				cfg.ContextMode = "full"
				cfg.ExecutionPolicy.AllowOutsideGit = true
				return cfg, nil
			},
			ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return bootstrap, nil },
			ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return workspace, nil },
			OpenStore:            func() (*storepkg.Store, error) { return localStore, nil },
			ProviderModel:        func(schema.Config, string) string { return "" },
			ProviderEffort:       func(schema.Config, string) string { return "" },
			PrepareRun: func(ctx context.Context, s *storepkg.Store, cfg schema.Config, ws schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
				run := &schema.RunRecord{
					RunID:             runID,
					WorkspaceID:       ws.WorkspaceID,
					WorkspaceRoot:     ws.WorkspaceRoot,
					InvocationCWD:     ws.InvocationCWD,
					Provider:          input.ProviderName,
					ProviderSessionID: input.ContinueSessionID,
					Mode:              input.Mode,
					RuleSet:           input.RuleSet,
					RuntimeState:      schema.RuntimeQueued,
					TaskState:         schema.TaskInProgress,
					CreatedAt:         schema.NowRFC3339(now),
					UpdatedAt:         schema.NowRFC3339(now),
					PromptHash:        "hash_attach_getrun_failure",
				}
				createAttachedPreparedRun(t, s, run)
				return run, []string{"prepare warning"}, nil
			},
			Finalize: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, thread *appserver.Thread) error {
				run.RuntimeState = schema.RuntimeCompleted
				run.TaskState = schema.TaskRetryable
				run.UpdatedAt = schema.NowRFC3339(now)
				run.EndedAt = run.UpdatedAt
				if err := s.UpsertRun(ctx, run); err != nil {
					return err
				}
				return os.Remove(rundir.RunJSONPath(s.PathsForRun(run).RunDir))
			},
		}, nil)
		if err == nil {
			t.Fatal("Prepare(get run fail) error = nil, want failure")
		}
		if run != nil {
			t.Fatalf("run = %+v, want nil", run)
		}
		if len(warnings) != 1 || warnings[0] != "prepare warning" {
			t.Fatalf("warnings = %v", warnings)
		}
	})
}
