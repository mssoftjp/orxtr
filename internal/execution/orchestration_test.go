package execution

import (
	"context"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func persistRunForOrchestrationTest(t *testing.T, store *storepkg.Store, workspace schema.WorkspaceInfo, run *schema.RunRecord) {
	t.Helper()
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
}

func TestPrepareAsk(t *testing.T) {
	now := time.Date(2026, 3, 19, 1, 2, 3, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_ask",
		WorkspaceRoot: "/tmp/ws_ask",
		InvocationCWD: "/tmp/ws_ask/subdir",
		IsGitRepo:     true,
	}
	var gotInput PrepareInput
	var warned []string
	runChainCalls := 0
	run, err := PrepareAsk(context.Background(), AskOptions{
		Prompt:          "ship it",
		Mode:            schema.ModeInspect,
		RuleSet:         "base",
		ContextMode:     "auto",
		MaxAutoContinue: 2,
	}, OrchestrationDeps{
		OsGetwd:              func() (string, error) { return workspace.InvocationCWD, nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return workspace, nil },
		LoadConfig: func(_ string, overrides configx.Overrides) (schema.Config, error) {
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.Providers.Codex.Model = "gpt-test"
			if overrides.DefaultProvider != "" {
				cfg.DefaultProvider = overrides.DefaultProvider
			}
			if overrides.DefaultRuleSet != "" {
				cfg.DefaultRuleSet = overrides.DefaultRuleSet
			}
			if overrides.ContextMode != "" {
				cfg.ContextMode = overrides.ContextMode
			}
			return cfg, nil
		},
		ResolveWorkspace: func(string, bool) (schema.WorkspaceInfo, error) { return workspace, nil },
		ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		OpenStore:             func() (*storepkg.Store, error) { return store, nil },
		PrepareRun: func(_ context.Context, s *storepkg.Store, cfg schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotInput = input
			run := &schema.RunRecord{
				RunID:         "run_ask",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          input.Mode,
				RuleSet:       input.RuleSet,
				Model:         input.Model,
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     schema.NowRFC3339(now),
				UpdatedAt:     schema.NowRFC3339(now),
				PromptHash:    "hash_ask",
			}
			persistRunForOrchestrationTest(t, s, ws, run)
			return run, []string{"warning one"}, nil
		},
		SpawnDetachedSupervisor: func(string) error { t.Fatal("unexpected detach"); return nil },
		ExecuteRunChain: func(_ context.Context, _ *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			runChainCalls++
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = schema.TaskDone
			run.UpdatedAt = schema.NowRFC3339(now.Add(time.Second))
			if err := store.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return run, nil
		},
		Warn: func(line string) { warned = append(warned, line) },
	})
	if err != nil {
		t.Fatalf("PrepareAsk(): %v", err)
	}
	if run.RunID != "run_ask" || run.TaskState != schema.TaskDone {
		t.Fatalf("run = %+v", run)
	}
	if runChainCalls != 1 {
		t.Fatalf("ExecuteRunChain calls = %d, want 1", runChainCalls)
	}
	if gotInput.ProviderName != schema.ProviderCodex || gotInput.Model != "gpt-test" || !gotInput.AutoContinue || gotInput.AutoContinueLimit != 2 {
		t.Fatalf("PrepareInput = %+v", gotInput)
	}
	if len(warned) != 1 || warned[0] != "warning one" {
		t.Fatalf("warned = %v", warned)
	}
}

func TestPrepareAskRequiresMode(t *testing.T) {
	_, err := PrepareAsk(context.Background(), AskOptions{
		Prompt: "ship it",
	}, OrchestrationDeps{
		OsGetwd:              func() (string, error) { return "", nil },
		LoadConfig:           func(string, configx.Overrides) (schema.Config, error) { return configx.Default(), nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		OpenStore:            func() (*storepkg.Store, error) { return nil, nil },
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		SpawnDetachedSupervisor: func(string) error { return nil },
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			return nil, nil
		},
	})
	if errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("PrepareAsk(missing mode) code = %q, want %q", errs.Code(err), errs.CodeConfigInvalid)
	}
}

func TestPreviewAskRequiresMode(t *testing.T) {
	_, err := PreviewAsk(context.Background(), AskOptions{
		Prompt: "ship it",
	}, OrchestrationDeps{
		OsGetwd:              func() (string, error) { return "", nil },
		LoadConfig:           func(string, configx.Overrides) (schema.Config, error) { return configx.Default(), nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		OpenStore:            func() (*storepkg.Store, error) { return nil, nil },
		PreviewRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*PreparePreview, error) {
			return nil, nil
		},
	})
	if errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("PreviewAsk(missing mode) code = %q, want %q", errs.Code(err), errs.CodeConfigInvalid)
	}
}

func TestPrepareAskDetach(t *testing.T) {
	now := time.Date(2026, 3, 19, 2, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_detach",
		WorkspaceRoot: "/tmp/ws_detach",
		InvocationCWD: "/tmp/ws_detach",
		IsGitRepo:     true,
	}
	detachedRunID := ""
	run, err := PrepareAsk(context.Background(), AskOptions{
		Prompt: "detach me",
		Mode:   schema.ModeInspect,
		Detach: true,
	}, OrchestrationDeps{
		OsGetwd:              func() (string, error) { return workspace.InvocationCWD, nil },
		LoadConfig:           func(string, configx.Overrides) (schema.Config, error) { return configx.Default(), nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return workspace, nil },
		ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return workspace, nil },
		ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		OpenStore:             func() (*storepkg.Store, error) { return store, nil },
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{
				RunID:         "run_detach",
				WorkspaceID:   ws.WorkspaceID,
				WorkspaceRoot: ws.WorkspaceRoot,
				InvocationCWD: ws.InvocationCWD,
				Provider:      input.ProviderName,
				Mode:          schema.ModeInspect,
				RuleSet:       "base",
				RuntimeState:  schema.RuntimeQueued,
				TaskState:     schema.TaskInProgress,
				CreatedAt:     schema.NowRFC3339(now),
				UpdatedAt:     schema.NowRFC3339(now),
				PromptHash:    "hash_detach",
			}
			persistRunForOrchestrationTest(t, s, ws, run)
			return run, nil, nil
		},
		SpawnDetachedSupervisor: func(runID string) error {
			detachedRunID = runID
			return nil
		},
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			t.Fatal("unexpected ExecuteRunChain in detach mode")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAsk(detach): %v", err)
	}
	if detachedRunID != "run_detach" {
		t.Fatalf("detachedRunID = %q, want run_detach", detachedRunID)
	}
	if run.RunID != "run_detach" {
		t.Fatalf("run.RunID = %q", run.RunID)
	}
}

func TestPrepareContinueRunNotResumable(t *testing.T) {
	now := time.Date(2026, 3, 19, 3, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_continue",
		WorkspaceRoot: "/tmp/ws_continue",
	}
	run := &schema.RunRecord{
		RunID:         "run_missing_session",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_continue",
	}
	persistRunForOrchestrationTest(t, store, workspace, run)

	_, err := PrepareContinue(context.Background(), ContinueOptions{
		RunID:  run.RunID,
		Prompt: "continue",
	}, OrchestrationDeps{
		LoadConfig: func(string, configx.Overrides) (schema.Config, error) { return configx.Default(), nil },
		ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) {
			return workspace, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return workspace },
		OpenStore:             func() (*storepkg.Store, error) { return store, nil },
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("unexpected PrepareRun")
			return nil, nil, nil
		},
		SpawnDetachedSupervisor: func(string) error { t.Fatal("unexpected detach"); return nil },
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			t.Fatal("unexpected run chain")
			return nil, nil
		},
	})
	if errs.Code(err) != errs.CodeRunNotResumable {
		t.Fatalf("PrepareContinue(non-resumable) code = %q, want %q", errs.Code(err), errs.CodeRunNotResumable)
	}
}
