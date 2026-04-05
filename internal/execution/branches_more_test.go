package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestContinueWorkspaceInfoFallbackBranches(t *testing.T) {
	target := &schema.RunRecord{
		WorkspaceRoot: "/tmp/workspace",
		WorkspaceID:   "ws_fallback",
	}

	t.Run("cwd outside root falls back to workspace root", func(t *testing.T) {
		ws := ContinueWorkspaceInfo(target, RuntimeDeps{
			OsGetwd:    func() (string, error) { return "/tmp/other", nil },
			RealPath:   func(path string) (string, error) { return path, nil },
			FileExists: func(string) bool { return false },
			GitRoot:    func(string) (string, error) { return "", errors.New("no git root") },
		})
		if ws.InvocationCWD != target.WorkspaceRoot || ws.RelativeCWD != "" || ws.IsGitRepo {
			t.Fatalf("workspace = %+v", ws)
		}
	})

	t.Run("cwd lookup error still resolves git via git root", func(t *testing.T) {
		ws := ContinueWorkspaceInfo(target, RuntimeDeps{
			OsGetwd:    func() (string, error) { return "", errors.New("cwd failed") },
			RealPath:   func(path string) (string, error) { return path, nil },
			FileExists: func(string) bool { return false },
			GitRoot:    func(path string) (string, error) { return path, nil },
		})
		if ws.InvocationCWD != target.WorkspaceRoot || !ws.IsGitRepo {
			t.Fatalf("workspace = %+v", ws)
		}
	})

	t.Run("real path failure keeps workspace root", func(t *testing.T) {
		ws := ContinueWorkspaceInfo(target, RuntimeDeps{
			OsGetwd:    func() (string, error) { return "/tmp/workspace/sub", nil },
			RealPath:   func(string) (string, error) { return "", errors.New("realpath failed") },
			FileExists: func(string) bool { return true },
			GitRoot:    func(string) (string, error) { return "", nil },
		})
		if ws.InvocationCWD != target.WorkspaceRoot || ws.RelativeCWD != "" || !ws.IsGitRepo {
			t.Fatalf("workspace = %+v", ws)
		}
	})
}

func TestPrepareRunDependencyAndErrorBranches(t *testing.T) {
	store := openTestStore(t, time.Unix(0, 0).UTC())
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace",
		WorkspaceID:   "ws_prepare_branches",
	}
	baseDeps := PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{"workspace_root": workspace.WorkspaceRoot}, []string{"AGENTS.md"}, nil, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			_ = input
			return schema.CompileResult{
				Prompt:      []byte("compiled"),
				ContextJSON: []byte(`{}`),
				PromptHash:  "hash_prepare_branches",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_prepare_branches" },
	}

	t.Run("missing specific dependencies", func(t *testing.T) {
		cases := []struct {
			name string
			edit func(*PrepareDeps)
		}{
			{"policy", func(d *PrepareDeps) { d.ApplyNativeInstructionPolicy = nil }},
			{"compiler", func(d *PrepareDeps) { d.CompilePrompt = nil }},
			{"runID", func(d *PrepareDeps) { d.NewRunID = nil }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				deps := baseDeps
				tc.edit(&deps)
				if _, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{Prompt: "hi"}); errs.Code(err) != errs.CodeInternal {
					t.Fatalf("PrepareRun(%s) code = %q, want %q", tc.name, errs.Code(err), errs.CodeInternal)
				}
			})
		}
	})

	t.Run("collect context failure", func(t *testing.T) {
		deps := baseDeps
		deps.CollectContext = func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return nil, nil, nil, errors.New("collect failed")
		}
		if _, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{Prompt: "hi"}); err == nil {
			t.Fatal("PrepareRun(collect fail) error = nil, want failure")
		}
	})

	t.Run("native instruction policy failure", func(t *testing.T) {
		deps := baseDeps
		deps.ApplyNativeInstructionPolicy = func(schema.Config, []string) ([]string, error) {
			return nil, errors.New("policy failed")
		}
		if _, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{Prompt: "hi"}); err == nil {
			t.Fatal("PrepareRun(policy fail) error = nil, want failure")
		}
	})
}

func TestExecuteRunChainAdditionalBranches(t *testing.T) {
	store := openTestStore(t, time.Unix(0, 0).UTC())
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{RunID: "run_chain_missing", WorkspaceID: "ws"}

	t.Run("load config failure", func(t *testing.T) {
		_, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, errors.New("config failed") },
			ExecutePreparedRun: func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error {
				return nil
			},
			PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
				return nil, nil, nil
			},
		})
		if err == nil {
			t.Fatal("ExecuteRunChain(config fail) error = nil, want failure")
		}
	})

	t.Run("execute prepared run failure", func(t *testing.T) {
		_, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			ExecutePreparedRun: func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error {
				return errors.New("execute failed")
			},
			PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
				return nil, nil, nil
			},
		})
		if err == nil {
			t.Fatal("ExecuteRunChain(execute fail) error = nil, want failure")
		}
	})

	t.Run("store lookup after execution failure", func(t *testing.T) {
		_, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
			LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
			ExecutePreparedRun: func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error {
				return nil
			},
			PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
				return nil, nil, nil
			},
		})
		if err == nil {
			t.Fatal("ExecuteRunChain(get run fail) error = nil, want failure")
		}
	})
}

func TestPrepareAutoContinueErrorBranches(t *testing.T) {
	newTarget := func() *schema.RunRecord {
		return &schema.RunRecord{
			RunID:               "run_auto_target_more",
			Provider:            schema.ProviderCodex,
			ProviderSessionID:   "session-auto",
			Mode:                schema.ModeInspect,
			RuleSet:             "base",
			Model:               "fixed-model",
			RuntimeState:        schema.RuntimeCompleted,
			TaskState:           schema.TaskRetryable,
			AutoContinue:        true,
			AutoContinueLimit:   2,
			AutoContinueAttempt: 0,
		}
	}
	store := openTestStore(t, time.Unix(0, 0).UTC())
	defer func() { _ = store.Close() }()

	baseDeps := PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{ContextMode: "full"}, nil },
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_auto", WorkspaceRoot: "/tmp/ws_auto"}
		},
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return &schema.RunRecord{RunID: "run_auto_next", AutoContinueAttempt: 1, AutoContinueLimit: 2}, nil, nil
		},
		AppendLifecycleEvent: func(*storepkg.Store, *schema.RunRecord, string, map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
	}

	t.Run("load config failure", func(t *testing.T) {
		deps := baseDeps
		deps.LoadConfig = func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, errors.New("config failed") }
		if _, _, err := PrepareAutoContinue(context.Background(), store, newTarget(), deps); err == nil {
			t.Fatal("PrepareAutoContinue(config fail) error = nil, want failure")
		}
	})

	t.Run("append event failure", func(t *testing.T) {
		deps := baseDeps
		deps.AppendLifecycleEvent = func(*storepkg.Store, *schema.RunRecord, string, map[string]any) error {
			return errors.New("event failed")
		}
		if _, _, err := PrepareAutoContinue(context.Background(), store, newTarget(), deps); err == nil {
			t.Fatal("PrepareAutoContinue(event fail) error = nil, want failure")
		}
	})

	t.Run("upsert failure", func(t *testing.T) {
		deps := baseDeps
		deps.UpsertRun = func(context.Context, *storepkg.Store, *schema.RunRecord) error {
			return errors.New("upsert failed")
		}
		if _, _, err := PrepareAutoContinue(context.Background(), store, newTarget(), deps); err == nil {
			t.Fatal("PrepareAutoContinue(upsert fail) error = nil, want failure")
		}
	})
}

func TestFinishPreparedRunBranches(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(0, 0).UTC()

	t.Run("detach supervisor failure", func(t *testing.T) {
		store := openTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := &schema.RunRecord{RunID: "run_finish_detach", WorkspaceID: "ws"}
		_, err := finishPreparedRun(ctx, store, run, true, OrchestrationDeps{
			SpawnDetachedSupervisor: func(string) error { return errors.New("detach failed") },
		})
		if err == nil {
			t.Fatal("finishPreparedRun(detach fail) error = nil, want failure")
		}
	})

	t.Run("detach refresh failure", func(t *testing.T) {
		store := openTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := &schema.RunRecord{RunID: "run_finish_missing", WorkspaceID: "ws"}
		_, err := finishPreparedRun(ctx, store, run, true, OrchestrationDeps{
			SpawnDetachedSupervisor: func(string) error { return nil },
		})
		if err == nil {
			t.Fatal("finishPreparedRun(detach refresh fail) error = nil, want failure")
		}
	})

	t.Run("execute run chain failure", func(t *testing.T) {
		store := openTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := &schema.RunRecord{RunID: "run_finish_chain", WorkspaceID: "ws"}
		_, err := finishPreparedRun(ctx, store, run, false, OrchestrationDeps{
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return nil, errors.New("chain failed")
			},
		})
		if err == nil {
			t.Fatal("finishPreparedRun(chain fail) error = nil, want failure")
		}
	})

	t.Run("final refresh failure", func(t *testing.T) {
		store := openTestStore(t, now)
		defer func() { _ = store.Close() }()
		run := &schema.RunRecord{RunID: "run_finish_final", WorkspaceID: "ws"}
		_, err := finishPreparedRun(ctx, store, run, false, OrchestrationDeps{
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return run, nil
			},
		})
		if err == nil {
			t.Fatal("finishPreparedRun(final refresh fail) error = nil, want failure")
		}
	})
}
