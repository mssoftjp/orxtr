package orxtr

import (
	"bytes"
	"context"
	executionpkg "github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExecuteRunChainMoreCoverage(t *testing.T) {
	t.Run("auto continue error and warning branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		cfgText := "default_provider = \"codex\"\ncontext_mode = \"auto\"\nallow_native_project_instructions = \"warn\"\n[context]\ninclude_shell = true\ninclude_git = false\nmax_git_paths = 10\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(cfgText), 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.md"), []byte("native"), 0o600); err != nil {
			t.Fatalf("WriteFile(AGENTS.md): %v", err)
		}
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		run := &RunRecord{
			RunID:             "run_execute_chain_more",
			WorkspaceID:       "ws_execute_chain_more",
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			Mode:              ModeInspect,
			RuleSet:           "base",
			AutoContinue:      true,
			AutoContinueLimit: 1,
			RuntimeState:      RuntimeQueued,
			TaskState:         TaskInProgress,
			CreatedAt:         nowRFC3339(time.Now()),
			UpdatedAt:         nowRFC3339(time.Now()),
			PromptHash:        "execute-chain-more",
		}
		createPreparedRunForTest(t, store, run, "")

		app := NewApp(io.Discard, io.Discard)
		app.providerFactory = func(cfg Config, name string) (Provider, error) {
			return &mockProvider{
				startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
					_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.thread.started", SessionID: "session-chain", Payload: map[string]any{}})
					_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed", Payload: map[string]any{}})
					if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
						TaskState:  TaskRetryable,
						SummaryMD:  "retry",
						NextAction: "continue",
						Questions:  []string{},
						Warnings:   []string{},
					}, 0o600); err != nil {
						t.Fatalf("WriteJSONAtomic(retry result): %v", err)
					}
					return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
				},
				resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
					_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed", Payload: map[string]any{}})
					if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
						TaskState:  TaskDone,
						SummaryMD:  "done",
						NextAction: "none",
						Questions:  []string{},
						Warnings:   []string{},
					}, 0o600); err != nil {
						t.Fatalf("WriteJSONAtomic(done result): %v", err)
					}
					return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
				},
			}, nil
		}
		var stderr bytes.Buffer
		app.stderr = &stderr
		finalRun, err := executionpkg.ExecuteRunChain(context.Background(), store, run, executionChainDeps(app, nil))
		if err != nil {
			t.Fatalf("executeRunChain(warnings): %v", err)
		}
		if finalRun == nil || finalRun.RuntimeState != RuntimeCompleted {
			t.Fatalf("executeRunChain() final = %#v", finalRun)
		}
		if stderr.Len() == 0 {
			t.Fatal("executeRunChain() did not emit warning lines")
		}

		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		workspaceDir, _, err := contextCollector().EnsureWorkspaceRuntimeDirs(workspace.WorkspaceID)
		if err != nil {
			t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(): %v", err)
		}
		if err := os.WriteFile(rundir.WorkspaceShellPath(workspaceDir), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile(invalid shell): %v", err)
		}
		runErr := &RunRecord{
			RunID:             "run_execute_chain_error",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			Mode:              ModeInspect,
			RuleSet:           "base",
			AutoContinue:      true,
			AutoContinueLimit: 1,
			RuntimeState:      RuntimeQueued,
			TaskState:         TaskInProgress,
			CreatedAt:         nowRFC3339(time.Now()),
			UpdatedAt:         nowRFC3339(time.Now()),
			PromptHash:        "execute-chain-error",
		}
		createPreparedRunForTest(t, store, runErr, "")
		_, err = executionpkg.ExecuteRunChain(context.Background(), store, runErr, executionChainDeps(app, nil))
		if ErrorCode(err) != CodeInternal {
			t.Fatalf("executeRunChain(auto continue error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}
