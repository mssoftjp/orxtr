package orxtr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppCoverageFinishBranches(t *testing.T) {
	t.Run("run ask plain output from file prompt", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		promptFile := filepath.Join(t.TempDir(), "prompt.md")
		if err := os.WriteFile(promptFile, []byte("prompt from file"), 0o600); err != nil {
			t.Fatalf("WriteFile(prompt): %v", err)
		}

		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
		}

		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		app.providerFactory = func(cfg Config, name string) (Provider, error) {
			return &mockProvider{
				startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
					_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed"})
					if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
						TaskState:  TaskDone,
						SummaryMD:  "plain ask done",
						NextAction: "none",
						Questions:  []string{},
						Warnings:   []string{},
					}, 0o600); err != nil {
						t.Fatalf("WriteJSONAtomic(result): %v", err)
					}
					return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
				},
				resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
					t.Fatalf("unexpected Resume() call")
					return nil, nil
				},
			}, nil
		}
		if code := app.runAsk(context.Background(), []string{"--mode", "inspect", "--allow-outside-git", "--model", "plain-model", "--file", promptFile}); code != 0 {
			t.Fatalf("runAsk(plain) code = %d, want 0", code)
		}
		text := stdout.String()
		if !strings.Contains(text, "provider:  codex") || !strings.Contains(text, "model:  plain-model") || !strings.Contains(text, "plain ask done") {
			t.Fatalf("runAsk(plain) output = %q", text)
		}
	})

	t.Run("run show latest plain output", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}

		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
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
		run := &RunRecord{
			RunID:         "run_show_latest_plain",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			Model:         "show-model",
			RuntimeState:  RuntimeCompleted,
			TaskState:     TaskDone,
			CreatedAt:     nowRFC3339(time.Now()),
			UpdatedAt:     nowRFC3339(time.Now()),
			EndedAt:       nowRFC3339(time.Now()),
			PromptHash:    "show-latest-plain",
			Result: &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  "show summary",
				NextAction: "none",
				Questions:  []string{},
				Warnings:   []string{"warn-1"},
			},
		}
		createPreparedRunForTest(t, store, run, "")
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		if code := app.runShow(context.Background(), nil); code != 0 {
			t.Fatalf("runShow(latest plain) code = %d, want 0", code)
		}
		text := stdout.String()
		if !strings.Contains(text, "run_dir:") || !strings.Contains(text, "model:  show-model") || !strings.Contains(text, "⚠ warn-1") {
			t.Fatalf("runShow(latest plain) output = %q", text)
		}
	})

	t.Run("run cancel follows child run", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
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
		sleeper := exec.Command("sleep", "30")
		if err := sleeper.Start(); err != nil {
			t.Fatalf("sleep start: %v", err)
		}
		defer func() {
			if sleeper.Process != nil {
				_ = sleeper.Process.Kill()
				_ = sleeper.Wait()
			}
		}()

		parent := &RunRecord{
			RunID:             "run_cancel_parent",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session-parent",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskRetryable,
			CreatedAt:         nowRFC3339(time.Now().Add(-2 * time.Minute)),
			UpdatedAt:         nowRFC3339(time.Now().Add(-2 * time.Minute)),
			EndedAt:           nowRFC3339(time.Now().Add(-2 * time.Minute)),
			PromptHash:        "cancel-parent",
			ContinuedByRunID:  "run_cancel_child",
		}
		child := &RunRecord{
			RunID:             "run_cancel_child",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session-child",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeRunning,
			TaskState:         TaskInProgress,
			ProviderPID:       sleeper.Process.Pid,
			CreatedAt:         nowRFC3339(time.Now().Add(-1 * time.Minute)),
			UpdatedAt:         nowRFC3339(time.Now().Add(-1 * time.Minute)),
			PromptHash:        "cancel-child",
			ContinueOfRunID:   parent.RunID,
		}
		createPreparedRunForTest(t, store, parent, "")
		createPreparedRunForTest(t, store, child, "")
		if err := store.UpsertRun(context.Background(), parent); err != nil {
			t.Fatalf("UpsertRun(parent): %v", err)
		}
		if err := store.UpsertRun(context.Background(), child); err != nil {
			t.Fatalf("UpsertRun(child): %v", err)
		}

		go func() {
			time.Sleep(100 * time.Millisecond)
			refreshed, err := store.GetRun(context.Background(), child.RunID)
			if err != nil {
				return
			}
			refreshed.RuntimeState = RuntimeInterrupted
			refreshed.TaskState = TaskRetryable
			refreshed.UpdatedAt = nowRFC3339(time.Now())
			refreshed.EndedAt = refreshed.UpdatedAt
			_ = store.UpsertRun(context.Background(), refreshed)
		}()

		app := NewApp(io.Discard, io.Discard)
		if code := app.runCancel(context.Background(), []string{"--follow", parent.RunID}); code != 0 {
			t.Fatalf("runCancel(--follow) code = %d, want 0", code)
		}
	})

	t.Run("attach helper branches and config loading errors", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.toml")
		if _, err := loadPartialConfig(missing); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("loadPartialConfig(missing) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}
		invalid := filepath.Join(t.TempDir(), "invalid.toml")
		if err := os.WriteFile(invalid, []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(invalid.toml): %v", err)
		}
		if _, err := loadPartialConfig(invalid); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("loadPartialConfig(invalid) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}
	})

	t.Run("remaining line-hit branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace rules): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("rule"), 0o600); err != nil {
			t.Fatalf("WriteFile(rule): %v", err)
		}

		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
		}

		allowOutside := true
		app := NewApp(io.Discard, io.Discard)
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{
			Prompt:          "prompt",
			AllowOutsideGit: &allowOutside,
			MaxAutoContinue: -1,
		}); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("prepareAndRun(negative auto continue) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}

		if code := app.runCancel(context.Background(), []string{"run_missing"}); code != 1 {
			t.Fatalf("runCancel(missing) code = %d, want 1", code)
		}
		if code := app.runSyncNative(context.Background(), []string{"--provider", "bogus", "--stdout"}); code != 40 {
			t.Fatalf("runSyncNative(bogus provider) code = %d, want 40", code)
		}
		if code := app.runInternal(context.Background(), []string{"supervise", "run_missing"}); code != 1 {
			t.Fatalf("runInternal(supervise missing) code = %d, want 1", code)
		}

		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		run := &RunRecord{
			RunID:            "run_missing_child_parent",
			WorkspaceID:      "ws_missing_child_parent",
			WorkspaceRoot:    workspaceRoot,
			InvocationCWD:    workspaceRoot,
			Provider:         ProviderCodex,
			Mode:             ModeInspect,
			RuleSet:          "base",
			RuntimeState:     RuntimeCompleted,
			TaskState:        TaskRetryable,
			CreatedAt:        nowRFC3339(time.Now()),
			UpdatedAt:        nowRFC3339(time.Now()),
			EndedAt:          nowRFC3339(time.Now()),
			PromptHash:       "missing-child-parent",
			ContinuedByRunID: "run_missing_child",
		}
		createPreparedRunForTest(t, store, run, "")

		origLookPath := execLookPath
		defer func() { execLookPath = origLookPath }()
		execLookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }
		app.providerFactory = func(Config, string) (Provider, error) {
			return nil, Wrap(CodeInternal, "provider init failed", errors.New("boom"))
		}
		checks := app.providerDoctorChecks(context.Background(), DefaultConfig(), ProviderCodex, false)
		if len(checks) != 2 || checks[1].OK || checks[1].Code != CodeInternal {
			t.Fatalf("providerDoctorChecks(factory fail) = %+v", checks)
		}
	})
}
