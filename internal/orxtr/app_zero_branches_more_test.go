package orxtr

import (
	"context"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppZeroBranchesMoreParseAndLookupErrors(t *testing.T) {
	t.Run("parse and prompt errors", func(t *testing.T) {
		app := NewApp(io.Discard, io.Discard)
		if code := app.runAsk(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runAsk(--bad) code = %d, want 40", code)
		}
		if code := app.runAttach(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runAttach(--bad) code = %d, want 40", code)
		}
		if code := app.runContinue(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runContinue(--bad) code = %d, want 40", code)
		}
		if code := app.runShow(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runShow(--bad) code = %d, want 40", code)
		}
		if code := app.runCancel(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runCancel(--bad) code = %d, want 40", code)
		}
		if code := app.runDoctor(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runDoctor(--bad) code = %d, want 40", code)
		}
		if code := app.runSyncNative(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runSyncNative(--bad) code = %d, want 40", code)
		}
	})

	t.Run("ask continue and attach render direct errors", func(t *testing.T) {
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

		app := NewApp(io.Discard, io.Discard)
		if code := app.runAsk(context.Background(), []string{"--file", filepath.Join(t.TempDir(), "missing.md")}); code != 1 {
			t.Fatalf("runAsk(missing file) code = %d, want 1", code)
		}
		if code := app.runAsk(context.Background(), []string{"--allow-outside-git", "--max-auto-continue", "-1", "prompt"}); code != 40 {
			t.Fatalf("runAsk(negative max-auto-continue) code = %d, want 40", code)
		}
		if code := app.runAttach(context.Background(), []string{"--session-id", "session", "extra"}); code != 40 {
			t.Fatalf("runAttach(positional) code = %d, want 40", code)
		}
		if code := app.runContinue(context.Background(), []string{"--file", filepath.Join(t.TempDir(), "missing.md")}); code != 1 {
			t.Fatalf("runContinue(missing file) code = %d, want 1", code)
		}
		if code := app.runContinue(context.Background(), []string{"run_missing", "resume"}); code != 1 {
			t.Fatalf("runContinue(missing run) code = %d, want 1", code)
		}
	})

	t.Run("threads status show cancel direct lookup errors", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		loop := filepath.Join(t.TempDir(), "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Fatalf("Symlink(loop): %v", err)
		}

		app := NewApp(io.Discard, io.Discard)
		if code := app.runThreads(context.Background(), []string{"--provider", "codex", "--cwd", loop}); code != 1 {
			t.Fatalf("runThreads(loop cwd) code = %d, want 1", code)
		}
		if code := app.runStatus(context.Background(), []string{"run_missing"}); code != 1 {
			t.Fatalf("runStatus(missing run) code = %d, want 1", code)
		}
		if code := app.runShow(context.Background(), []string{"run_missing"}); code != 1 {
			t.Fatalf("runShow(missing run) code = %d, want 1", code)
		}
		if code := app.runCancel(context.Background(), []string{"run_missing"}); code != 1 {
			t.Fatalf("runCancel(missing run) code = %d, want 1", code)
		}
	})
}

func TestAppZeroBranchesMoreRecoverAndFollowErrors(t *testing.T) {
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

	stale := &RunRecord{
		RunID:         "run_stale_recover_error",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		LastEventAt:   nowRFC3339(time.Now().Add(-10 * time.Minute)),
		CreatedAt:     nowRFC3339(time.Now().Add(-20 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-10 * time.Minute)),
		PromptHash:    "stale-recover-error",
	}
	createPreparedRunForTest(t, store, stale, "")
	runDir := store.RunDir(stale.WorkspaceID, stale.RunID)
	if err := os.Remove(rundir.EventsNormPath(runDir)); err != nil {
		t.Fatalf("Remove(events): %v", err)
	}
	if err := os.MkdirAll(rundir.EventsNormPath(runDir), 0o700); err != nil {
		t.Fatalf("MkdirAll(events blocker): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	if code := app.runStatus(context.Background(), []string{stale.RunID}); code != 1 {
		t.Fatalf("runStatus(recover error) code = %d, want 1", code)
	}
	if code := app.runShow(context.Background(), []string{stale.RunID}); code != 1 {
		t.Fatalf("runShow(recover error) code = %d, want 1", code)
	}
	if code := app.runCancel(context.Background(), []string{stale.RunID}); code != 1 {
		t.Fatalf("runCancel(recover error) code = %d, want 1", code)
	}

	follow := &RunRecord{
		RunID:            "run_follow_missing_child",
		WorkspaceID:      workspace.WorkspaceID,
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
		PromptHash:       "follow-missing-child",
		ContinuedByRunID: "run_missing_child",
	}
	createPreparedRunForTest(t, store, follow, "")
	if code := app.runStatus(context.Background(), []string{"--follow", follow.RunID}); code != 1 {
		t.Fatalf("runStatus(--follow missing child) code = %d, want 1", code)
	}
	if code := app.runShow(context.Background(), []string{"--follow", follow.RunID}); code != 1 {
		t.Fatalf("runShow(--follow missing child) code = %d, want 1", code)
	}
	if code := app.runCancel(context.Background(), []string{"--follow", follow.RunID}); code != 1 {
		t.Fatalf("runCancel(--follow missing child) code = %d, want 1", code)
	}
}

func TestAppZeroBranchesMoreWatchAndRenderPaths(t *testing.T) {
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
		RunID:         "run_watch_render_path",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "watch-render-path",
	}
	createPreparedRunForTest(t, store, run, "")
	go func() {
		time.Sleep(50 * time.Millisecond)
		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			return
		}
		current.UpdatedAt = nowRFC3339(time.Now())
		current.EndedAt = current.UpdatedAt
		_ = store.UpsertRun(context.Background(), current)
	}()

	var writes int
	writer := writerFunc(func(p []byte) (int, error) {
		writes++
		if writes > 1 {
			return 0, io.ErrClosedPipe
		}
		return len(p), nil
	})
	app := NewApp(writer, io.Discard)
	if code := app.runStatus(context.Background(), []string{"--watch", "--json", run.RunID}); code != 1 {
		t.Fatalf("runStatus(--watch --json second render fails) code = %d, want 1", code)
	}
}

func TestAppZeroBranchesMoreCommandWriteFailures(t *testing.T) {
	t.Run("doctor json write failure", func(t *testing.T) {
		app := NewApp(writerFunc(func([]byte) (int, error) {
			return 0, io.ErrClosedPipe
		}), io.Discard)
		if code := app.runDoctor(context.Background(), []string{"--json"}); code != 1 {
			t.Fatalf("runDoctor(--json write fail) code = %d, want 1", code)
		}
	})

	t.Run("ask and continue detach json write failure", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		cfgText := "default_provider = \"codex\"\ndefault_rule_set = \"base\"\ncontext_mode = \"none\"\n[context]\ninclude_git = false\ninclude_shell = false\nmax_git_paths = 10\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(cfgText), 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}

		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
		}

		failWriter := writerFunc(func([]byte) (int, error) {
			return 0, io.ErrClosedPipe
		})
		app := NewApp(failWriter, io.Discard)
		app.detachRunner = func(string) error { return nil }
		if code := app.runAsk(context.Background(), []string{"--detach", "--json", "--mode", "inspect", "--allow-outside-git", "prompt"}); code != 1 {
			t.Fatalf("runAsk(detach json write fail) code = %d, want 1", code)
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
			RunID:             "run_continue_detach_json_write_fail",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskRetryable,
			CreatedAt:         nowRFC3339(time.Now()),
			UpdatedAt:         nowRFC3339(time.Now()),
			EndedAt:           nowRFC3339(time.Now()),
			PromptHash:        "continue-detach-json-write-fail",
		}
		createPreparedRunForTest(t, store, target, "")

		app = NewApp(failWriter, io.Discard)
		app.detachRunner = func(string) error { return nil }
		if code := app.runContinue(context.Background(), []string{"--detach", "--json", target.RunID, "resume"}); code != 1 {
			t.Fatalf("runContinue(detach json write fail) code = %d, want 1", code)
		}
	})

	t.Run("threads json write failure", func(t *testing.T) {
		app := NewApp(writerFunc(func([]byte) (int, error) {
			return 0, io.ErrClosedPipe
		}), io.Discard)
		app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
			return &mockAppServerClient{
				listThreadsFn: func(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error) {
					return []AppServerThread{{
						ID:         "thread-write-fail",
						CWD:        "/tmp/work",
						Name:       "Write Fail",
						StatusType: "idle",
					}}, "", nil
				},
			}, nil
		}
		if code := app.runThreads(context.Background(), []string{"--provider", "codex", "--json"}); code != 1 {
			t.Fatalf("runThreads(--json write fail) code = %d, want 1", code)
		}
	})
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }
