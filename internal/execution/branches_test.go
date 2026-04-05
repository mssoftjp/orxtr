package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestPrepareRunBranches(t *testing.T) {
	now := time.Date(2026, 3, 20, 1, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_prepare_branch",
		WorkspaceRoot: "/tmp/ws_prepare_branch",
		InvocationCWD: "/tmp/ws_prepare_branch/sub",
	}
	base := PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{"ok": true}, []string{"AGENTS.md"}, &schema.GitSnapshot{Head: "abc"}, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(rulepkg.CompileInput) (schema.CompileResult, error) {
			return schema.CompileResult{
				Prompt:      []byte("compiled"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_prepare_branch",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_prepare_branch" },
	}

	t.Run("requires each dependency", func(t *testing.T) {
		cases := []struct {
			name string
			edit func(*PrepareDeps)
		}{
			{"collect", func(d *PrepareDeps) { d.CollectContext = nil }},
			{"native", func(d *PrepareDeps) { d.ApplyNativeInstructionPolicy = nil }},
			{"compile", func(d *PrepareDeps) { d.CompilePrompt = nil }},
			{"runid", func(d *PrepareDeps) { d.NewRunID = nil }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				deps := base
				tc.edit(&deps)
				_, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{
					Prompt:       "ship it",
					ProviderName: schema.ProviderCodex,
					Mode:         schema.ModeInspect,
				})
				if errs.Code(err) != errs.CodeInternal {
					t.Fatalf("PrepareRun(%s) code = %q, want %q", tc.name, errs.Code(err), errs.CodeInternal)
				}
			})
		}
	})

	t.Run("collector and compiler errors", func(t *testing.T) {
		collectorErr := errors.New("collect failed")
		deps := base
		deps.CollectContext = func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return nil, nil, nil, collectorErr
		}
		if _, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{
			Prompt:       "ship it",
			ProviderName: schema.ProviderCodex,
			Mode:         schema.ModeInspect,
		}); !errors.Is(err, collectorErr) {
			t.Fatalf("PrepareRun(collect error) = %v, want %v", err, collectorErr)
		}

		nativeErr := errors.New("native failed")
		deps = base
		deps.ApplyNativeInstructionPolicy = func(schema.Config, []string) ([]string, error) { return nil, nativeErr }
		if _, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{
			Prompt:       "ship it",
			ProviderName: schema.ProviderCodex,
			Mode:         schema.ModeInspect,
		}); !errors.Is(err, nativeErr) {
			t.Fatalf("PrepareRun(native error) = %v, want %v", err, nativeErr)
		}

		compileErr := errors.New("compile failed")
		deps = base
		deps.CompilePrompt = func(rulepkg.CompileInput) (schema.CompileResult, error) { return schema.CompileResult{}, compileErr }
		if _, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{
			Prompt:       "ship it",
			ProviderName: schema.ProviderCodex,
			Mode:         schema.ModeInspect,
		}); !errors.Is(err, compileErr) {
			t.Fatalf("PrepareRun(compile error) = %v, want %v", err, compileErr)
		}
	})

	t.Run("uses default clock when omitted", func(t *testing.T) {
		deps := base
		run, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{
			Prompt:       "ship it",
			ProviderName: schema.ProviderCodex,
			Mode:         schema.ModeInspect,
		})
		if err != nil {
			t.Fatalf("PrepareRun(default now): %v", err)
		}
		if run.CreatedAt == "" || run.UpdatedAt == "" {
			t.Fatalf("timestamps were not populated: %+v", run)
		}
	})
}

func TestPrepareAskAndContinueBranchErrors(t *testing.T) {
	now := time.Date(2026, 3, 20, 2, 0, 0, 0, time.UTC)

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_orchestration_branch",
		WorkspaceRoot: "/tmp/ws_orchestration_branch",
		InvocationCWD: "/tmp/ws_orchestration_branch",
		IsGitRepo:     true,
	}
	baseLoadConfig := func(_ string, overrides configx.Overrides) (schema.Config, error) {
		cfg := configx.Default()
		cfg.DefaultProvider = schema.ProviderCodex
		cfg.DefaultRuleSet = "base"
		if overrides.DefaultProvider != "" {
			cfg.DefaultProvider = overrides.DefaultProvider
		}
		if overrides.DefaultRuleSet != "" {
			cfg.DefaultRuleSet = overrides.DefaultRuleSet
		}
		return cfg, nil
	}

	t.Run("prepare ask surfaces setup and finish errors", func(t *testing.T) {
		openStore := func() *storepkg.Store {
			return openTestStore(t, now)
		}
		base := OrchestrationDeps{
			OsGetwd:              func() (string, error) { return workspace.InvocationCWD, nil },
			LoadConfig:           baseLoadConfig,
			ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return workspace, nil },
			ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return workspace, nil },
			OpenStore:            func() (*storepkg.Store, error) { return openStore(), nil },
			PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
				return &schema.RunRecord{RunID: "run_unpersisted"}, nil, nil
			},
			SpawnDetachedSupervisor: func(string) error { return errors.New("detach failed") },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return &schema.RunRecord{RunID: "run_missing"}, nil
			},
		}

		if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "x", Mode: schema.ModeInspect, MaxAutoContinue: -1}, base); errs.Code(err) != errs.CodeConfigInvalid {
			t.Fatalf("PrepareAsk(invalid auto-continue) code = %q", errs.Code(err))
		}

		deps := base
		deps.OsGetwd = func() (string, error) { return "", errors.New("cwd failed") }
		if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "x", Mode: schema.ModeInspect}, deps); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("PrepareAsk(cwd error) code = %q", errs.Code(err))
		}

		deps = base
		deps.ResolveWorkspace = func(string, bool) (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{}, errors.New("workspace failed")
		}
		if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "x", Mode: schema.ModeInspect}, deps); err == nil {
			t.Fatal("PrepareAsk(workspace error) error = nil")
		}

		deps = base
		deps.OpenStore = func() (*storepkg.Store, error) { return nil, errors.New("open store failed") }
		if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "x", Mode: schema.ModeInspect}, deps); err == nil {
			t.Fatal("PrepareAsk(open store error) error = nil")
		}

		deps = base
		if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "x", Mode: schema.ModeInspect, Detach: true}, deps); err == nil {
			t.Fatal("PrepareAsk(detach error) error = nil")
		}

		store := openStore()
		defer func() { _ = store.Close() }()
		persistRunForOrchestrationTest(t, store, workspace, &schema.RunRecord{
			RunID:         "run_existing",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			InvocationCWD: workspace.InvocationCWD,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "hash_existing",
		})
		deps = base
		deps.OpenStore = func() (*storepkg.Store, error) { return store, nil }
		deps.PrepareRun = func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return &schema.RunRecord{RunID: "run_existing"}, nil, nil
		}
		deps.SpawnDetachedSupervisor = func(string) error { return nil }
		if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "x", Mode: schema.ModeInspect, Detach: true}, deps); err != nil {
			t.Fatalf("PrepareAsk(detach existing run): %v", err)
		}
		deps = base
		deps.PrepareRun = func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return &schema.RunRecord{RunID: "run_existing"}, nil, nil
		}
		deps.ExecuteRunChain = func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			return &schema.RunRecord{RunID: "run_missing"}, nil
		}
		if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "x", Mode: schema.ModeInspect}, deps); err == nil {
			t.Fatal("PrepareAsk(final GetRun error) error = nil")
		}
	})

	t.Run("prepare continue exercises lookup and planner failures", func(t *testing.T) {
		store := openTestStore(t, now)
		defer func() { _ = store.Close() }()
		target := &schema.RunRecord{
			RunID:               "run_continue_branch",
			WorkspaceID:         workspace.WorkspaceID,
			WorkspaceRoot:       workspace.WorkspaceRoot,
			InvocationCWD:       workspace.InvocationCWD,
			Provider:            schema.ProviderCodex,
			ProviderSessionID:   "session-branch",
			Mode:                schema.ModeInspect,
			RuleSet:             "base",
			RuntimeState:        schema.RuntimeCompleted,
			TaskState:           schema.TaskRetryable,
			AutoContinue:        true,
			AutoContinueLimit:   2,
			AutoContinueAttempt: 0,
			CreatedAt:           schema.NowRFC3339(now),
			UpdatedAt:           schema.NowRFC3339(now),
			PromptHash:          "hash_continue_branch",
		}
		persistRunForOrchestrationTest(t, store, workspace, target)

		base := OrchestrationDeps{
			LoadConfig:                       baseLoadConfig,
			ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) { return workspace, nil },
			ContinueWorkspaceInfo:            func(*schema.RunRecord) schema.WorkspaceInfo { return workspace },
			OpenStore:                        func() (*storepkg.Store, error) { return openTestStore(t, now), nil },
			PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
				return &schema.RunRecord{RunID: "run_continue_branch_next"}, nil, nil
			},
			SpawnDetachedSupervisor: func(string) error { return nil },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return &schema.RunRecord{RunID: "run_continue_branch_next"}, nil
			},
		}

		deps := base
		deps.ResolveCurrentWorkspaceForLookup = func() (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, errors.New("lookup failed") }
		if _, err := PrepareContinue(context.Background(), ContinueOptions{Prompt: "x"}, deps); err == nil {
			t.Fatal("PrepareContinue(lookup error) error = nil")
		}

		deps = base
		deps.OpenStore = func() (*storepkg.Store, error) { return store, nil }
		if _, err := PrepareContinue(context.Background(), ContinueOptions{Prompt: "x", MaxAutoContinue: -1, RunID: target.RunID}, deps); errs.Code(err) != errs.CodeConfigInvalid {
			t.Fatalf("PrepareContinue(invalid auto-continue) code = %q", errs.Code(err))
		}

		deps = base
		deps.OpenStore = func() (*storepkg.Store, error) { return store, nil }
		deps.LoadConfig = func(string, configx.Overrides) (schema.Config, error) {
			return schema.Config{}, errors.New("config failed")
		}
		if _, err := PrepareContinue(context.Background(), ContinueOptions{Prompt: "x", RunID: target.RunID}, deps); err == nil {
			t.Fatal("PrepareContinue(config error) error = nil")
		}

		deps = base
		deps.PrepareRun = func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return nil, nil, errors.New("prepare failed")
		}
		if _, err := PrepareContinue(context.Background(), ContinueOptions{Prompt: "x", RunID: target.RunID}, deps); err == nil {
			t.Fatal("PrepareContinue(prepare error) error = nil")
		}

		deps = base
		deps.ResolveCurrentWorkspaceForLookup = func() (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{WorkspaceID: "ws_missing", WorkspaceRoot: "/tmp/missing"}, nil
		}
		if _, err := PrepareContinue(context.Background(), ContinueOptions{Prompt: "x"}, deps); err == nil {
			t.Fatal("PrepareContinue(latest run missing) error = nil")
		}
	})
}

func TestPrepareAutoContinueAndExecuteRunChainBranches(t *testing.T) {
	now := time.Date(2026, 3, 20, 3, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	target := &schema.RunRecord{
		RunID:               "run_auto_branch",
		WorkspaceID:         "ws_auto_branch",
		WorkspaceRoot:       "/tmp/ws_auto_branch",
		Provider:            schema.ProviderCodex,
		ProviderSessionID:   "session-auto",
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskRetryable,
		AutoContinue:        true,
		AutoContinueLimit:   3,
		AutoContinueAttempt: 1,
		Model:               "explicit-model",
	}

	t.Run("prepare auto continue dependency and persistence failures", func(t *testing.T) {
		newTarget := func() *schema.RunRecord {
			copied := *target
			copied.ContinuedByRunID = ""
			return &copied
		}
		base := PrepareAutoContinueDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{ContextMode: "full"}, nil },
			ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
				return schema.WorkspaceInfo{WorkspaceID: target.WorkspaceID, WorkspaceRoot: target.WorkspaceRoot}
			},
			PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
				return &schema.RunRecord{RunID: "run_auto_branch_next", AutoContinueAttempt: 2, AutoContinueLimit: 3}, nil, nil
			},
			AppendLifecycleEvent: func(*storepkg.Store, *schema.RunRecord, string, map[string]any) error { return nil },
			UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		}
		cases := []struct {
			name string
			edit func(*PrepareAutoContinueDeps)
		}{
			{"workspace", func(d *PrepareAutoContinueDeps) { d.ContinueWorkspaceInfo = nil }},
			{"prepare", func(d *PrepareAutoContinueDeps) { d.PrepareRun = nil }},
			{"event", func(d *PrepareAutoContinueDeps) { d.AppendLifecycleEvent = nil }},
			{"upsert", func(d *PrepareAutoContinueDeps) { d.UpsertRun = nil }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				deps := base
				tc.edit(&deps)
				if _, _, err := PrepareAutoContinue(context.Background(), store, newTarget(), deps); errs.Code(err) != errs.CodeInternal {
					t.Fatalf("PrepareAutoContinue(%s) code = %q", tc.name, errs.Code(err))
				}
			})
		}

		loadErr := errors.New("load config failed")
		deps := base
		deps.LoadConfig = func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, loadErr }
		if _, _, err := PrepareAutoContinue(context.Background(), store, newTarget(), deps); !errors.Is(err, loadErr) {
			t.Fatalf("PrepareAutoContinue(load config) = %v, want %v", err, loadErr)
		}

		deps = base
		deps.AppendLifecycleEvent = func(*storepkg.Store, *schema.RunRecord, string, map[string]any) error {
			return errors.New("append failed")
		}
		if _, _, err := PrepareAutoContinue(context.Background(), store, newTarget(), deps); err == nil {
			t.Fatal("PrepareAutoContinue(append error) error = nil")
		}

		deps = base
		deps.UpsertRun = func(context.Context, *storepkg.Store, *schema.RunRecord) error { return errors.New("upsert failed") }
		if _, _, err := PrepareAutoContinue(context.Background(), store, newTarget(), deps); err == nil {
			t.Fatal("PrepareAutoContinue(upsert error) error = nil")
		}
	})

	t.Run("execute run chain error paths", func(t *testing.T) {
		workspace := schema.WorkspaceInfo{WorkspaceID: "ws_chain_branch", WorkspaceRoot: "/tmp/ws_chain_branch"}
		run := &schema.RunRecord{
			RunID:         "run_chain_branch",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			PromptHash:    "hash_chain_branch",
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
		}
		if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		loadErr := errors.New("config failed")
		if _, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, loadErr },
			ExecutePreparedRun: func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error {
				return nil
			},
			PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
				return nil, nil, nil
			},
		}); !errors.Is(err, loadErr) {
			t.Fatalf("ExecuteRunChain(load config) = %v, want %v", err, loadErr)
		}

		execErr := errors.New("execute failed")
		if _, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			ExecutePreparedRun: func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error {
				return execErr
			},
			PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
				return nil, nil, nil
			},
		}); !errors.Is(err, execErr) {
			t.Fatalf("ExecuteRunChain(execute error) = %v, want %v", err, execErr)
		}

		prepareErr := errors.New("prepare failed")
		if _, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			ExecutePreparedRun: func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error {
				return nil
			},
			PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
				return nil, nil, prepareErr
			},
		}); !errors.Is(err, prepareErr) {
			t.Fatalf("ExecuteRunChain(prepare error) = %v, want %v", err, prepareErr)
		}

		if _, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			ExecutePreparedRun: func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error {
				run.RunID = "run_chain_branch_missing"
				return nil
			},
			PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
				return nil, nil, nil
			},
		}); err == nil {
			t.Fatal("ExecuteRunChain(GetRun error) error = nil")
		}
	})
}

func TestContinueWorkspaceInfoFallbacks(t *testing.T) {
	target := &schema.RunRecord{
		WorkspaceRoot: "/tmp/workspace",
		WorkspaceID:   "ws_continue_fallback",
	}
	t.Run("cwd and realpath failures fall back to root", func(t *testing.T) {
		ws := ContinueWorkspaceInfo(target, RuntimeDeps{
			OsGetwd:    func() (string, error) { return "", errors.New("cwd failed") },
			RealPath:   func(string) (string, error) { return "", errors.New("realpath failed") },
			FileExists: func(string) bool { return false },
			GitRoot:    func(string) (string, error) { return "", errors.New("git missing") },
		})
		if ws.InvocationCWD != target.WorkspaceRoot || ws.RelativeCWD != "" || ws.IsGitRepo {
			t.Fatalf("workspace = %+v", ws)
		}
	})

	t.Run("git root fallback marks workspace as git repo", func(t *testing.T) {
		ws := ContinueWorkspaceInfo(target, RuntimeDeps{
			OsGetwd:    func() (string, error) { return "/tmp/outside", nil },
			RealPath:   func(p string) (string, error) { return p, nil },
			FileExists: func(string) bool { return false },
			GitRoot:    func(string) (string, error) { return target.WorkspaceRoot, nil },
		})
		if !ws.IsGitRepo || ws.InvocationCWD != target.WorkspaceRoot {
			t.Fatalf("workspace = %+v", ws)
		}
	})
}
