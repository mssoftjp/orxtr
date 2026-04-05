package orxtr

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppHelperCoverageBranches(t *testing.T) {
	t.Run("prepareAndRunContinue rejects missing session", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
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
			RunID:         "run_continue_missing_session",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeCompleted,
			TaskState:     TaskRetryable,
			CreatedAt:     nowRFC3339(time.Now()),
			UpdatedAt:     nowRFC3339(time.Now()),
			EndedAt:       nowRFC3339(time.Now()),
			PromptHash:    "missingsessionhash",
		}
		createPreparedRunForTest(t, store, run, "")
		app := NewApp(io.Discard, io.Discard)
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{RunID: run.RunID, Prompt: "resume"}); ErrorCode(err) != CodeRunNotResumable {
			t.Fatalf("prepareAndRunContinue(missing session) code = %q, want %q", ErrorCode(err), CodeRunNotResumable)
		}
	})

	t.Run("runThreads error branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		if code := app.runThreads(context.Background(), []string{"positional"}); code != 40 {
			t.Fatalf("runThreads(positional) code = %d, want 40", code)
		}
		if !strings.Contains(stderr.String(), "threads does not accept positional arguments") {
			t.Fatalf("stderr = %q", stderr.String())
		}

		stderr.Reset()
		app.appServerFactory = func(Config, string) (AppServerClient, error) {
			return nil, Wrap(CodeProviderUnsupported, "app-server client is not configured", nil)
		}
		if code := app.runThreads(context.Background(), []string{"--provider", "codex"}); code != 40 {
			t.Fatalf("runThreads(no app-server) code = %d, want 40, stderr = %q", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "app-server client is not configured") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("runInit parse error and continue lookup miss", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		if code := app.runInit(context.Background(), []string{"--unknown"}); code != 40 {
			t.Fatalf("runInit(--unknown) code = %d, want 40", code)
		}
		if stderr.String() == "" {
			t.Fatal("runInit(--unknown) did not write parse output")
		}

		stderr.Reset()
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{RunID: "missing-run", Prompt: "prompt"}); ErrorCode(err) != CodeRunNotFound {
			t.Fatalf("prepareAndRunContinue(missing) code = %q, want %q", ErrorCode(err), CodeRunNotFound)
		}
	})

	t.Run("getwd error branches", func(t *testing.T) {
		t.Setenv("PWD", "")
		orig := osGetwd
		osGetwd = func() (string, error) {
			return "", os.ErrPermission
		}
		defer func() { osGetwd = orig }()

		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		if code := app.runInit(context.Background(), nil); code != 1 {
			t.Fatalf("runInit(getwd error) code = %d, want 1", code)
		}
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt", Mode: ModeInspect}); ErrorCode(err) != CodeInternal {
			t.Fatalf("prepareAndRun(getwd error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{Prompt: "prompt"}); ErrorCode(err) != CodeInternal {
			t.Fatalf("prepareAndRunContinue(getwd error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if code := app.runSyncNative(context.Background(), nil); code != 1 {
			t.Fatalf("runSyncNative(getwd error) code = %d, want 1", code)
		}
	})

}
