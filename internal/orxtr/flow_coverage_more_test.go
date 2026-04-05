package orxtr

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	attachpkg "github.com/mssoftjp/orxtr/internal/attach"
)

func TestFlowCoverageMoreBranches(t *testing.T) {
	t.Run("prepare and continue flows hit config branches", func(t *testing.T) {
		workspaceRoot := withIsolatedWorkspace(t)

		stateRoot, err := StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(): %v", err)
		}
		if err := os.MkdirAll(stateRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(stateRoot): %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(global config): %v", err)
		}
		app := NewApp(io.Discard, io.Discard)
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt"}); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("prepareAndRun(global invalid config) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}
		if err := os.Remove(filepath.Join(stateRoot, "config.toml")); err != nil {
			t.Fatalf("Remove(global config): %v", err)
		}

		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		target := &RunRecord{
			RunID:             "run_continue_latest_success",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session-latest",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskRetryable,
			CreatedAt:         nowRFC3339(time.Now()),
			UpdatedAt:         nowRFC3339(time.Now()),
			EndedAt:           nowRFC3339(time.Now()),
			PromptHash:        "continue-latest-success",
		}
		createPreparedRunForTest(t, store, target, "")
		app.providerFactory = func(cfg Config, name string) (Provider, error) {
			return &mockProvider{
				startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
					t.Fatalf("unexpected Start()")
					return nil, nil
				},
				resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
					if sessionID != target.ProviderSessionID {
						t.Fatalf("Resume() sessionID = %q, want %q", sessionID, target.ProviderSessionID)
					}
					_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed"})
					if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
						TaskState:  TaskDone,
						SummaryMD:  "continued latest",
						NextAction: "none",
						Questions:  []string{},
						Warnings:   []string{},
					}, 0o600); err != nil {
						t.Fatalf("WriteJSONAtomic(result): %v", err)
					}
					return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
				},
			}, nil
		}
		run, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{Prompt: "continue latest"})
		if err != nil {
			t.Fatalf("prepareAndRunContinue(latest success): %v", err)
		}
		if run.ContinueOfRunID != target.RunID {
			t.Fatalf("ContinueOfRunID = %q, want %q", run.ContinueOfRunID, target.RunID)
		}

		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(workspace config): %v", err)
		}
	})

	t.Run("attach finalization, show errors, and context modes", func(t *testing.T) {
		workspaceRoot := withIsolatedWorkspace(t)
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		run := &RunRecord{
			RunID:             "run_attach_finalize_success",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeQueued,
			TaskState:         TaskInProgress,
			CreatedAt:         nowRFC3339(time.Now()),
			UpdatedAt:         nowRFC3339(time.Now()),
			PromptHash:        "attach-finalize-success",
		}
		createPreparedRunForTest(t, store, run, "")
		if err := attachpkg.Finalize(context.Background(), attachpkg.FinalizeDeps{
			ValidateResult:  func(r ProviderResult) error { return validateResult(r) },
			WriteJSONAtomic: func(p string, v any, m os.FileMode) error { return WriteJSONAtomic(p, v, m) },
			NowRFC3339:      func(t time.Time) string { return nowRFC3339(t) },
			Now:             func() time.Time { return timeNow() },
		}, store, run, nil); err != nil {
			t.Fatalf("attach.Finalize(success): %v", err)
		}
		if run.RuntimeState != RuntimeCompleted || run.TaskState != TaskRetryable || run.Result == nil {
			t.Fatalf("finalized run = %+v", run)
		}

		cfg := DefaultConfig()
		cfg.Context.IncludeGit = false
		cfg.Context.IncludeShell = false
		contextData, nativePaths, gitBefore, err := contextCollector().Collect(cfg, workspace, ProviderCodex, ModeInspect, "none")
		if err != nil {
			t.Fatalf("contextCollector().Collect(none): %v", err)
		}
		if len(nativePaths) != 0 || gitBefore != nil || contextData["provider"] != ProviderCodex {
			t.Fatalf("contextCollector().Collect(none) = %#v / %v / %#v", contextData, nativePaths, gitBefore)
		}
		paths := store.PathsForRun(run)
		if err := os.Remove(paths.NormalizedEvent); err != nil {
			t.Fatalf("Remove(events): %v", err)
		}
		if err := os.Remove(paths.StderrLog); err != nil {
			t.Fatalf("Remove(stderr): %v", err)
		}
		showApp := NewApp(io.Discard, io.Discard)
		if code := showApp.runShow(context.Background(), []string{"--events", run.RunID}); code != 1 {
			t.Fatalf("runShow(--events missing) code = %d, want 1", code)
		}
		if code := showApp.runShow(context.Background(), []string{"--stderr", run.RunID}); code != 1 {
			t.Fatalf("runShow(--stderr missing) code = %d, want 1", code)
		}
	})
}
