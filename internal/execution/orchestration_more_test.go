package execution

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestPrepareAskRequiresDeps(t *testing.T) {
	base := OrchestrationDeps{
		OsGetwd:    func() (string, error) { return "/tmp/ws", nil },
		LoadConfig: func(string, configx.Overrides) (schema.Config, error) { return configx.Default(), nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{WorkspaceID: "ws", WorkspaceRoot: "/tmp/ws", InvocationCWD: "/tmp/ws", IsGitRepo: true}, nil
		},
		ResolveWorkspace: func(string, bool) (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{WorkspaceID: "ws", WorkspaceRoot: "/tmp/ws", InvocationCWD: "/tmp/ws", IsGitRepo: true}, nil
		},
		ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		ContinueWorkspaceInfo:            func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		OpenStore:                        func() (*storepkg.Store, error) { return nil, nil },
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		SpawnDetachedSupervisor: func(string) error { return nil },
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			return nil, nil
		},
	}
	cases := []struct {
		name string
		edit func(*OrchestrationDeps)
	}{
		{"cwd", func(d *OrchestrationDeps) { d.OsGetwd = nil }},
		{"config", func(d *OrchestrationDeps) { d.LoadConfig = nil }},
		{"initWorkspace", func(d *OrchestrationDeps) { d.ResolveInitWorkspace = nil }},
		{"workspace", func(d *OrchestrationDeps) { d.ResolveWorkspace = nil }},
		{"store", func(d *OrchestrationDeps) { d.OpenStore = nil }},
		{"prepareRun", func(d *OrchestrationDeps) { d.PrepareRun = nil }},
		{"detach", func(d *OrchestrationDeps) { d.SpawnDetachedSupervisor = nil }},
		{"runChain", func(d *OrchestrationDeps) { d.ExecuteRunChain = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := base
			tc.edit(&deps)
			if _, err := PrepareAsk(context.Background(), AskOptions{Prompt: "hi"}, deps); errs.Code(err) != errs.CodeInternal {
				t.Fatalf("PrepareAsk(%s) code = %q, want %q", tc.name, errs.Code(err), errs.CodeInternal)
			}
		})
	}
}

func TestPreviewAskRequiresDeps(t *testing.T) {
	base := OrchestrationDeps{
		OsGetwd:    func() (string, error) { return "/tmp/ws", nil },
		LoadConfig: func(string, configx.Overrides) (schema.Config, error) { return configx.Default(), nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{WorkspaceID: "ws", WorkspaceRoot: "/tmp/ws", InvocationCWD: "/tmp/ws", IsGitRepo: true}, nil
		},
		ResolveWorkspace: func(string, bool) (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{WorkspaceID: "ws", WorkspaceRoot: "/tmp/ws", InvocationCWD: "/tmp/ws", IsGitRepo: true}, nil
		},
		OpenStore: func() (*storepkg.Store, error) { return nil, nil },
		PreviewRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*PreparePreview, error) {
			return &PreparePreview{}, nil
		},
	}
	cases := []struct {
		name string
		edit func(*OrchestrationDeps)
	}{
		{"cwd", func(d *OrchestrationDeps) { d.OsGetwd = nil }},
		{"config", func(d *OrchestrationDeps) { d.LoadConfig = nil }},
		{"initWorkspace", func(d *OrchestrationDeps) { d.ResolveInitWorkspace = nil }},
		{"workspace", func(d *OrchestrationDeps) { d.ResolveWorkspace = nil }},
		{"store", func(d *OrchestrationDeps) { d.OpenStore = nil }},
		{"previewRun", func(d *OrchestrationDeps) { d.PreviewRun = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := base
			tc.edit(&deps)
			if _, err := PreviewAsk(context.Background(), AskOptions{Prompt: "hi"}, deps); errs.Code(err) != errs.CodeInternal {
				t.Fatalf("PreviewAsk(%s) code = %q, want %q", tc.name, errs.Code(err), errs.CodeInternal)
			}
		})
	}
}

func TestPreviewAskSuccess(t *testing.T) {
	now := time.Date(2026, 3, 19, 3, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_preview",
		WorkspaceRoot: "/tmp/ws_preview",
		InvocationCWD: "/tmp/ws_preview/subdir",
		IsGitRepo:     true,
	}
	var gotInput PrepareInput
	preview, err := PreviewAsk(context.Background(), AskOptions{
		Prompt:          "preview this prompt",
		Mode:            schema.ModeInspect,
		RuleSet:         "base",
		ContextMode:     "minimal",
		MaxAutoContinue: 2,
		MissionPath:     "mission.toml",
	}, OrchestrationDeps{
		OsGetwd:              func() (string, error) { return workspace.InvocationCWD, nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return workspace, nil },
		LoadConfig: func(_ string, overrides configx.Overrides) (schema.Config, error) {
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.Providers.Codex.Model = "gpt-preview"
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
		OpenStore:        func() (*storepkg.Store, error) { return store, nil },
		PreviewRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*PreparePreview, error) {
			gotInput = input
			return &PreparePreview{
				Run: &schema.RunRecord{
					RunID:         "run_preview",
					WorkspaceID:   ws.WorkspaceID,
					WorkspaceRoot: ws.WorkspaceRoot,
					InvocationCWD: ws.InvocationCWD,
				},
				Prompt:                "compiled preview",
				ContextJSON:           `{"ok":true}`,
				RulesText:             "rules",
				PromptBytes:           len(input.Prompt),
				ContextBytes:          11,
				RulesBytes:            5,
				CompiledBytes:         16,
				NativeInstructionPath: []string{"AGENTS.md"},
				Warnings:              []string{"preview warning"},
				TrimWarnings:          []string{"trim warning"},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("PreviewAsk(): %v", err)
	}
	if preview.WorkspaceRoot != workspace.WorkspaceRoot || preview.Provider != schema.ProviderCodex || preview.Model != "gpt-preview" {
		t.Fatalf("preview = %+v", preview)
	}
	if preview.AutoContinueLimit != 2 || !preview.AutoContinue {
		t.Fatalf("preview auto-continue = %+v", preview)
	}
	if preview.CompiledPrompt != "compiled preview" || len(preview.NativeInstructions) != 1 || preview.NativeInstructions[0] != "AGENTS.md" {
		t.Fatalf("preview payload = %+v", preview)
	}
	if len(preview.Warnings) != 1 || preview.Warnings[0] != "preview warning" || len(preview.TrimWarnings) != 1 || preview.TrimWarnings[0] != "trim warning" {
		t.Fatalf("preview warnings = %+v", preview)
	}
	if gotInput.ProviderName != schema.ProviderCodex || gotInput.Model != "gpt-preview" || gotInput.MissionPath != "mission.toml" {
		t.Fatalf("PrepareInput = %+v", gotInput)
	}
}

func TestPrepareAskLoadsBootstrapExecutionPolicyBeforeWorkspaceResolution(t *testing.T) {
	store := openTestStore(t, time.Date(2026, 3, 19, 12, 0, 0, 0, time.UTC))
	defer func() { _ = store.Close() }()

	bootstrap := schema.WorkspaceInfo{
		WorkspaceID:   "ws_bootstrap",
		WorkspaceRoot: "/tmp/non-git",
		InvocationCWD: "/tmp/non-git",
		IsGitRepo:     false,
	}
	workspace := bootstrap
	workspace.InvocationCWD = "/tmp/non-git/subdir"

	var resolveAllowOutside bool
	_, err := PrepareAsk(context.Background(), AskOptions{
		Prompt: "ship it",
		Mode:   schema.ModeInspect,
	}, OrchestrationDeps{
		OsGetwd:              func() (string, error) { return workspace.InvocationCWD, nil },
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return bootstrap, nil },
		LoadConfig: func(root string, _ configx.Overrides) (schema.Config, error) {
			cfg := configx.Default()
			if root == bootstrap.WorkspaceRoot {
				cfg.ExecutionPolicy.AllowOutsideGit = true
			}
			return cfg, nil
		},
		ResolveWorkspace: func(_ string, allowOutside bool) (schema.WorkspaceInfo, error) {
			resolveAllowOutside = allowOutside
			return workspace, nil
		},
		ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) { return workspace, nil },
		ContinueWorkspaceInfo:            func(*schema.RunRecord) schema.WorkspaceInfo { return workspace },
		OpenStore:                        func() (*storepkg.Store, error) { return store, nil },
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			run := &schema.RunRecord{RunID: "run_bootstrap", WorkspaceID: ws.WorkspaceID, WorkspaceRoot: ws.WorkspaceRoot, InvocationCWD: ws.InvocationCWD}
			persistRunForOrchestrationTest(t, s, ws, run)
			return run, nil, nil
		},
		SpawnDetachedSupervisor: func(string) error { return nil },
		ExecuteRunChain: func(_ context.Context, s *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			persistRunForOrchestrationTest(t, s, workspace, run)
			return run, nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAsk(): %v", err)
	}
	if !resolveAllowOutside {
		t.Fatal("ResolveWorkspace() allowOutsideGit = false, want true from bootstrap config")
	}
}

func TestPrepareContinueRequiresDeps(t *testing.T) {
	base := OrchestrationDeps{
		LoadConfig: func(string, configx.Overrides) (schema.Config, error) { return configx.Default(), nil },
		ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) {
			return schema.WorkspaceInfo{WorkspaceID: "ws", WorkspaceRoot: "/tmp/ws"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws", WorkspaceRoot: "/tmp/ws"}
		},
		OpenStore: func() (*storepkg.Store, error) { return nil, nil },
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		SpawnDetachedSupervisor: func(string) error { return nil },
		ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
			return nil, nil
		},
	}
	cases := []struct {
		name string
		edit func(*OrchestrationDeps)
	}{
		{"config", func(d *OrchestrationDeps) { d.LoadConfig = nil }},
		{"lookup", func(d *OrchestrationDeps) { d.ResolveCurrentWorkspaceForLookup = nil }},
		{"continueWorkspace", func(d *OrchestrationDeps) { d.ContinueWorkspaceInfo = nil }},
		{"store", func(d *OrchestrationDeps) { d.OpenStore = nil }},
		{"prepareRun", func(d *OrchestrationDeps) { d.PrepareRun = nil }},
		{"detach", func(d *OrchestrationDeps) { d.SpawnDetachedSupervisor = nil }},
		{"runChain", func(d *OrchestrationDeps) { d.ExecuteRunChain = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := base
			tc.edit(&deps)
			if _, err := PrepareContinue(context.Background(), ContinueOptions{Prompt: "hi"}, deps); errs.Code(err) != errs.CodeInternal {
				t.Fatalf("PrepareContinue(%s) code = %q, want %q", tc.name, errs.Code(err), errs.CodeInternal)
			}
		})
	}
}

func TestPrepareContinueSuccess(t *testing.T) {
	now := time.Date(2026, 3, 19, 8, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_continue_ok",
		WorkspaceRoot: "/tmp/ws_continue_ok",
		InvocationCWD: "/tmp/ws_continue_ok/sub",
		IsGitRepo:     true,
	}
	target := &schema.RunRecord{
		RunID:               "run_continue_target",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            schema.ProviderClaude,
		ProviderSessionID:   "session-continue",
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		Model:               "",
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskRetryable,
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 1,
		AllowOutsideGit:     true,
		MissionPath:         "mission.toml",
		CreatedAt:           schema.NowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:           schema.NowRFC3339(now.Add(-time.Minute)),
		PromptHash:          "hash_target",
		OriginalPrompt:      "Implement the feature with minimal diff",
	}
	persistRunForOrchestrationTest(t, store, workspace, target)

	var gotInput PrepareInput
	warnings := []string{}
	run, err := PrepareContinue(context.Background(), ContinueOptions{
		Prompt: "continue the thread",
	}, OrchestrationDeps{
		LoadConfig: func(_ string, overrides configx.Overrides) (schema.Config, error) {
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderClaude
			cfg.ContextMode = "full"
			cfg.Providers.Claude.Model = "claude-test"
			if overrides.DefaultRuleSet != "" {
				cfg.DefaultRuleSet = overrides.DefaultRuleSet
			}
			return cfg, nil
		},
		ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) { return workspace, nil },
		ContinueWorkspaceInfo:            func(*schema.RunRecord) schema.WorkspaceInfo { return workspace },
		OpenStore:                        func() (*storepkg.Store, error) { return store, nil },
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotInput = input
			run := &schema.RunRecord{
				RunID:               "run_continue_next",
				WorkspaceID:         ws.WorkspaceID,
				WorkspaceRoot:       ws.WorkspaceRoot,
				InvocationCWD:       ws.InvocationCWD,
				Provider:            input.ProviderName,
				ProviderSessionID:   input.ContinueSessionID,
				Mode:                input.Mode,
				RuleSet:             input.RuleSet,
				Model:               input.Model,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				AutoContinue:        input.AutoContinue,
				AutoContinueLimit:   input.AutoContinueLimit,
				AutoContinueAttempt: input.AutoContinueAttempt,
				ContinueOfRunID:     input.ContinueOfRunID,
				CreatedAt:           schema.NowRFC3339(now),
				UpdatedAt:           schema.NowRFC3339(now),
				PromptHash:          "hash_continue_next",
			}
			persistRunForOrchestrationTest(t, s, ws, run)
			return run, []string{"continue warning"}, nil
		},
		SpawnDetachedSupervisor: func(string) error { t.Fatal("unexpected detach"); return nil },
		ExecuteRunChain: func(_ context.Context, _ *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = schema.TaskDone
			run.UpdatedAt = schema.NowRFC3339(now.Add(time.Second))
			if err := store.UpsertRun(context.Background(), run); err != nil {
				t.Fatalf("UpsertRun(final): %v", err)
			}
			return run, nil
		},
		Warn: func(line string) { warnings = append(warnings, line) },
	})
	if err != nil {
		t.Fatalf("PrepareContinue(): %v", err)
	}
	if run.RunID != "run_continue_next" || run.TaskState != schema.TaskDone {
		t.Fatalf("run = %+v", run)
	}
	if gotInput.ContinueSessionID != "session-continue" || gotInput.ContinueOfRunID != target.RunID {
		t.Fatalf("gotInput = %+v", gotInput)
	}
	if gotInput.OriginalPrompt != target.OriginalPrompt {
		t.Fatalf("OriginalPrompt = %q, want %q", gotInput.OriginalPrompt, target.OriginalPrompt)
	}
	for _, needle := range []string{
		"## Original Request",
		target.OriginalPrompt,
		"## New User Instruction",
		"continue the thread",
	} {
		if !strings.Contains(gotInput.Prompt, needle) {
			t.Fatalf("prepared continuation prompt missing %q:\n%s", needle, gotInput.Prompt)
		}
	}
	if gotInput.MissionPath != filepath.Join(target.InvocationCWD, target.MissionPath) {
		t.Fatalf("MissionPath = %q, want %q", gotInput.MissionPath, filepath.Join(target.InvocationCWD, target.MissionPath))
	}
	if gotInput.Model != "claude-test" || !gotInput.AutoContinue || gotInput.AutoContinueLimit != 2 || gotInput.AutoContinueAttempt != 1 {
		t.Fatalf("gotInput = %+v", gotInput)
	}
	if len(warnings) != 1 || warnings[0] != "continue warning" {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestPrepareContinueLatestLookupWarningsAndChainFailure(t *testing.T) {
	now := time.Date(2026, 3, 19, 8, 30, 0, 0, time.UTC)

	t.Run("latest run lookup emits warnings", func(t *testing.T) {
		store := openTestStore(t, now)
		defer func() { _ = store.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_continue_latest",
			WorkspaceRoot: "/tmp/ws_continue_latest",
			InvocationCWD: "/tmp/ws_continue_latest",
			IsGitRepo:     true,
		}
		target := &schema.RunRecord{
			RunID:             "run_continue_latest_target",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspace.WorkspaceRoot,
			InvocationCWD:     workspace.InvocationCWD,
			Provider:          schema.ProviderCodex,
			ProviderSessionID: "session-latest",
			Mode:              schema.ModeInspect,
			RuleSet:           "base",
			RuntimeState:      schema.RuntimeCompleted,
			TaskState:         schema.TaskRetryable,
			AllowOutsideGit:   true,
			CreatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
			EndedAt:           schema.NowRFC3339(now.Add(-time.Minute)),
			PromptHash:        "hash_continue_latest",
		}
		persistRunForOrchestrationTest(t, store, workspace, target)

		var warnings []string
		run, err := PrepareContinue(context.Background(), ContinueOptions{
			Prompt: "continue latest",
		}, OrchestrationDeps{
			LoadConfig: func(_ string, overrides configx.Overrides) (schema.Config, error) {
				cfg := configx.Default()
				cfg.DefaultProvider = schema.ProviderCodex
				if overrides.DefaultRuleSet != "" {
					cfg.DefaultRuleSet = overrides.DefaultRuleSet
				}
				return cfg, nil
			},
			ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) { return workspace, nil },
			ContinueWorkspaceInfo:            func(*schema.RunRecord) schema.WorkspaceInfo { return workspace },
			OpenStore:                        func() (*storepkg.Store, error) { return store, nil },
			PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
				run := &schema.RunRecord{
					RunID:             "run_continue_latest_next",
					WorkspaceID:       ws.WorkspaceID,
					WorkspaceRoot:     ws.WorkspaceRoot,
					InvocationCWD:     ws.InvocationCWD,
					Provider:          input.ProviderName,
					ProviderSessionID: input.ContinueSessionID,
					Mode:              input.Mode,
					RuleSet:           input.RuleSet,
					RuntimeState:      schema.RuntimeQueued,
					TaskState:         schema.TaskInProgress,
					ContinueOfRunID:   input.ContinueOfRunID,
					CreatedAt:         schema.NowRFC3339(now),
					UpdatedAt:         schema.NowRFC3339(now),
					PromptHash:        "hash_continue_latest_next",
				}
				persistRunForOrchestrationTest(t, s, ws, run)
				return run, []string{"native project instruction detected: AGENTS.md"}, nil
			},
			SpawnDetachedSupervisor: func(string) error { t.Fatal("unexpected detach"); return nil },
			ExecuteRunChain: func(_ context.Context, _ *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
				run.RuntimeState = schema.RuntimeCompleted
				run.TaskState = schema.TaskDone
				run.UpdatedAt = schema.NowRFC3339(now.Add(time.Second))
				if err := store.UpsertRun(context.Background(), run); err != nil {
					t.Fatalf("UpsertRun(final): %v", err)
				}
				return run, nil
			},
			Warn: func(line string) { warnings = append(warnings, line) },
		})
		if err != nil {
			t.Fatalf("PrepareContinue(latest warning): %v", err)
		}
		if run.ContinueOfRunID != target.RunID {
			t.Fatalf("ContinueOfRunID = %q, want %q", run.ContinueOfRunID, target.RunID)
		}
		if len(warnings) != 1 || warnings[0] != "native project instruction detected: AGENTS.md" {
			t.Fatalf("warnings = %v", warnings)
		}
	})

	t.Run("run chain failure after creating continuation keeps new run persisted", func(t *testing.T) {
		root := t.TempDir()
		openStoreAtRoot := func() *storepkg.Store {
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
			s, err := storepkg.Open(root, storepkg.Dependencies{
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
				PID:                 func() int { return 1234 },
				Now:                 func() time.Time { return now },
			})
			if err != nil {
				t.Fatalf("store.Open(): %v", err)
			}
			return s
		}
		seedStore := openStoreAtRoot()
		defer func() { _ = seedStore.Close() }()

		workspace := schema.WorkspaceInfo{
			WorkspaceID:   "ws_continue_chain_fail",
			WorkspaceRoot: "/tmp/ws_continue_chain_fail",
			InvocationCWD: "/tmp/ws_continue_chain_fail",
			IsGitRepo:     true,
		}
		target := &schema.RunRecord{
			RunID:             "run_continue_chain_fail_target",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspace.WorkspaceRoot,
			InvocationCWD:     workspace.InvocationCWD,
			Provider:          schema.ProviderCodex,
			ProviderSessionID: "session-chain-fail",
			Mode:              schema.ModeInspect,
			RuleSet:           "base",
			RuntimeState:      schema.RuntimeCompleted,
			TaskState:         schema.TaskRetryable,
			AllowOutsideGit:   true,
			CreatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
			EndedAt:           schema.NowRFC3339(now.Add(-time.Minute)),
			PromptHash:        "hash_continue_chain_fail_target",
		}
		persistRunForOrchestrationTest(t, seedStore, workspace, target)

		const nextRunID = "run_continue_chain_fail_next"
		_, err := PrepareContinue(context.Background(), ContinueOptions{
			RunID:  target.RunID,
			Prompt: "resume after failure",
		}, OrchestrationDeps{
			LoadConfig: func(_ string, overrides configx.Overrides) (schema.Config, error) {
				cfg := configx.Default()
				cfg.DefaultProvider = schema.ProviderCodex
				if overrides.DefaultRuleSet != "" {
					cfg.DefaultRuleSet = overrides.DefaultRuleSet
				}
				return cfg, nil
			},
			ResolveCurrentWorkspaceForLookup: func() (schema.WorkspaceInfo, error) { return workspace, nil },
			ContinueWorkspaceInfo:            func(*schema.RunRecord) schema.WorkspaceInfo { return workspace },
			OpenStore:                        func() (*storepkg.Store, error) { return openStoreAtRoot(), nil },
			PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
				run := &schema.RunRecord{
					RunID:             nextRunID,
					WorkspaceID:       ws.WorkspaceID,
					WorkspaceRoot:     ws.WorkspaceRoot,
					InvocationCWD:     ws.InvocationCWD,
					Provider:          input.ProviderName,
					ProviderSessionID: input.ContinueSessionID,
					Mode:              input.Mode,
					RuleSet:           input.RuleSet,
					RuntimeState:      schema.RuntimeQueued,
					TaskState:         schema.TaskInProgress,
					ContinueOfRunID:   input.ContinueOfRunID,
					CreatedAt:         schema.NowRFC3339(now),
					UpdatedAt:         schema.NowRFC3339(now),
					PromptHash:        "hash_continue_chain_fail_next",
				}
				persistRunForOrchestrationTest(t, s, ws, run)
				return run, nil, nil
			},
			SpawnDetachedSupervisor: func(string) error { t.Fatal("unexpected detach"); return nil },
			ExecuteRunChain: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error) {
				return nil, errors.New("resume exploded")
			},
		})
		if err == nil {
			t.Fatal("PrepareContinue(chain fail) error = nil, want failure")
		}

		verifyStore := openStoreAtRoot()
		defer func() { _ = verifyStore.Close() }()
		continued, getErr := verifyStore.GetRun(context.Background(), nextRunID)
		if getErr != nil {
			t.Fatalf("GetRun(continuation): %v", getErr)
		}
		if continued.ContinueOfRunID != target.RunID {
			t.Fatalf("ContinueOfRunID = %q, want %q", continued.ContinueOfRunID, target.RunID)
		}
	})
}

func TestPrepareRunAndAutoContinueBranches(t *testing.T) {
	t.Run("prepare run requires deps", func(t *testing.T) {
		store := openTestStore(t, time.Unix(0, 0).UTC())
		defer func() { _ = store.Close() }()
		workspace := schema.WorkspaceInfo{WorkspaceRoot: "/tmp/ws", WorkspaceID: "ws"}
		deps := PrepareDeps{
			CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
				return nil, nil, nil, nil
			},
			ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
			CompilePrompt:                func(rulepkg.CompileInput) (schema.CompileResult, error) { return schema.CompileResult{}, nil },
			NewRunID:                     func(time.Time) string { return "run" },
		}
		if _, _, err := PrepareRun(context.Background(), store, PrepareDeps{}, schema.Config{}, workspace, PrepareInput{Prompt: "x"}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("PrepareRun(missing deps) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
		if _, _, err := PrepareRun(context.Background(), store, deps, schema.Config{}, workspace, PrepareInput{}); errs.Code(err) != errs.CodePromptEmpty {
			t.Fatalf("PrepareRun(empty prompt) code = %q, want %q", errs.Code(err), errs.CodePromptEmpty)
		}
	})

	t.Run("prepare auto continue branches", func(t *testing.T) {
		target := &schema.RunRecord{
			RunID:               "run_auto_target",
			Provider:            schema.ProviderCodex,
			Mode:                schema.ModeInspect,
			RuleSet:             "base",
			RuntimeState:        schema.RuntimeCompleted,
			TaskState:           schema.TaskRetryable,
			ProviderSessionID:   "session-auto",
			AutoContinue:        true,
			AutoContinueLimit:   2,
			AutoContinueAttempt: 0,
		}
		if next, warnings, err := PrepareAutoContinue(context.Background(), nil, &schema.RunRecord{TaskState: schema.TaskDone}, PrepareAutoContinueDeps{}); err != nil || next != nil || warnings != nil {
			t.Fatalf("PrepareAutoContinue(not eligible) = %#v/%v/%v", next, warnings, err)
		}
		if _, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("PrepareAutoContinue(missing deps) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("provider model helper", func(t *testing.T) {
		cfg := configx.Default()
		cfg.Providers.Codex.Model = "codex-model"
		cfg.Providers.Claude.Model = "claude-model"
		if got := providerModel(cfg, schema.ProviderCodex); got != "codex-model" {
			t.Fatalf("providerModel(codex) = %q", got)
		}
		if got := providerModel(cfg, schema.ProviderClaude); got != "claude-model" {
			t.Fatalf("providerModel(claude) = %q", got)
		}
	})
	t.Run("provider effort helper", func(t *testing.T) {
		cfg := configx.Default()
		cfg.Providers.Codex.Effort = "max"
		cfg.Providers.Claude.Effort = "xhigh"
		if got := providerEffort(cfg, schema.ProviderCodex); got != "xhigh" {
			t.Fatalf("providerEffort(codex) = %q", got)
		}
		if got := providerEffort(cfg, schema.ProviderClaude); got != "max" {
			t.Fatalf("providerEffort(claude) = %q", got)
		}
	})
}

func TestExecuteRunChainRequiresDeps(t *testing.T) {
	store := openTestStore(t, time.Unix(0, 0).UTC())
	defer func() { _ = store.Close() }()
	run := &schema.RunRecord{RunID: "run"}
	if _, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{}); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ExecuteRunChain(missing deps) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
	if _, _, err := PrepareAutoContinue(context.Background(), store, &schema.RunRecord{
		RunID:             "run_auto",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		ProviderSessionID: "session",
		AutoContinue:      true,
	}, PrepareAutoContinueDeps{
		LoadConfig:            func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error) {
			return nil, nil, errors.New("prepare failed")
		},
		AppendLifecycleEvent: func(*storepkg.Store, *schema.RunRecord, string, map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
	}); err == nil {
		t.Fatal("PrepareAutoContinue(prepare fail) error = nil, want failure")
	}
}
