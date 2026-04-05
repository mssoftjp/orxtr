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
	"sync/atomic"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/rundir"
)

func TestCLIAndContextAdditionalCoverage(t *testing.T) {
	t.Run("lookup and direct command error branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		app := NewApp(io.Discard, io.Discard)

		origGetwd := osGetwd
		defer func() { osGetwd = origGetwd }()
		loop := filepath.Join(t.TempDir(), "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Fatalf("Symlink(loop): %v", err)
		}
		osGetwd = func() (string, error) { return loop, nil }

		if code := app.runStatus(context.Background(), nil); code != 1 {
			t.Fatalf("runStatus(no args lookup error) code = %d, want 1", code)
		}
		if code := app.runShow(context.Background(), nil); code != 1 {
			t.Fatalf("runShow(no args lookup error) code = %d, want 1", code)
		}
		if code := app.runCancel(context.Background(), nil); code != 1 {
			t.Fatalf("runCancel(no args lookup error) code = %d, want 1", code)
		}
		if code := app.runInit(context.Background(), nil); code != 1 {
			t.Fatalf("runInit(resolve init workspace error) code = %d, want 1", code)
		}
		if code := app.runSyncNative(context.Background(), nil); code != 1 {
			t.Fatalf("runSyncNative(resolve init workspace error) code = %d, want 1", code)
		}
	})

	t.Run("runDoctor and buildDoctorReport additional branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.md"), []byte("agents"), 0o600); err != nil {
			t.Fatalf("WriteFile(AGENTS.md): %v", err)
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
		origAbs := filepathAbs
		defer func() { filepathAbs = origAbs }()
		filepathAbs = func(string) (string, error) { return "", errors.New("abs failed") }
		if code := app.runDoctor(context.Background(), nil); code != 1 {
			t.Fatalf("runDoctor(native detect error) code = %d, want 1", code)
		}
		filepathAbs = origAbs

		report, err := app.buildDoctorReport(context.Background(), false)
		if err != nil {
			t.Fatalf("buildDoctorReport(config fallback): %v", err)
		}
		if len(report.Checks) == 0 {
			t.Fatal("buildDoctorReport() returned no checks")
		}
	})

	t.Run("runAttach writes warning lines", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr/rules): %v", err)
		}
		cfgText := "default_provider = \"codex\"\ndefault_rule_set = \"base\"\n[context]\ninclude_git = false\ninclude_shell = false\nmax_git_paths = 10\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"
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

		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
			return nil, errors.New("app-server unavailable")
		}
		if code := app.runAttach(context.Background(), []string{"--session-id", "session", "--mode", "inspect", "--allow-outside-git"}); code != 0 {
			t.Fatalf("runAttach(warnings) code = %d, want 0", code)
		}
		if !strings.Contains(stderr.String(), "session lookup unavailable") {
			t.Fatalf("stderr = %q, want warning line", stderr.String())
		}
	})

	t.Run("ask and continue detach plain output branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		cfgText := "default_provider = \"codex\"\ndefault_rule_set = \"base\"\n[context]\ninclude_git = false\ninclude_shell = false\nmax_git_paths = 10\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"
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

		var askStdout bytes.Buffer
		var askStderr bytes.Buffer
		app := NewApp(&askStdout, &askStderr)
		app.detachRunner = func(string) error { return nil }
		if code := app.runAsk(context.Background(), []string{"--detach", "--mode", "inspect", "--allow-outside-git", "prompt"}); code != 0 {
			t.Fatalf("runAsk(detach plain output) code = %d, want 0", code)
		}
		if !strings.HasPrefix(strings.TrimSpace(askStdout.String()), "run_") {
			t.Fatalf("runAsk(detach plain output) stdout = %q", askStdout.String())
		}
		if !strings.Contains(askStderr.String(), "detached legacy run started") || !strings.Contains(askStderr.String(), "retired") {
			t.Fatalf("runAsk(detach plain output) stderr = %q", askStderr.String())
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
			RunID:             "run_continue_detach_plain",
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
			PromptHash:        "continue-detach-plain",
		}
		createPreparedRunForTest(t, store, target, "")

		var continueStdout bytes.Buffer
		var continueStderr bytes.Buffer
		app = NewApp(&continueStdout, &continueStderr)
		app.detachRunner = func(string) error { return nil }
		if code := app.runContinue(context.Background(), []string{"--detach", target.RunID, "resume"}); code != 0 {
			t.Fatalf("runContinue(detach plain output) code = %d, want 0", code)
		}
		if !strings.HasPrefix(strings.TrimSpace(continueStdout.String()), "run_") {
			t.Fatalf("runContinue(detach plain output) stdout = %q", continueStdout.String())
		}
		if !strings.Contains(continueStderr.String(), "detached legacy run started") || !strings.Contains(continueStderr.String(), "retired") {
			t.Fatalf("runContinue(detach plain output) stderr = %q", continueStderr.String())
		}

		continueStdout.Reset()
		app = NewApp(&continueStdout, io.Discard)
		app.detachRunner = func(string) error { return nil }
		if code := app.runContinue(context.Background(), []string{"--detach", "--json", target.RunID, "resume"}); code != 0 {
			t.Fatalf("runContinue(detach json output) code = %d, want 0", code)
		}
		if !strings.Contains(continueStdout.String(), `"run_id":"run_`) {
			t.Fatalf("runContinue(detach json output) stdout = %q", continueStdout.String())
		}
	})

	t.Run("context and prompt helper branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		cfg := DefaultConfig()
		cfg.Context.IncludeGit = false
		cfg.Context.IncludeShell = true
		workspace := WorkspaceInfo{WorkspaceRoot: t.TempDir(), InvocationCWD: t.TempDir(), WorkspaceID: "ws_shell_fail"}

		origHomeDir := osUserHomeDir
		defer func() { osUserHomeDir = origHomeDir }()
		osUserHomeDir = func() (string, error) { return "", errors.New("home dir failed") }
		if _, _, _, err := contextCollector().Collect(cfg, workspace, ProviderCodex, ModeInspect, "auto"); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().Collect(shell error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		osUserHomeDir = origHomeDir

		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		for _, cmd := range [][]string{
			{"git", "init", repo},
			{"git", "-C", repo, "config", "user.name", "orxtr Test"},
			{"git", "-C", repo, "config", "user.email", "orxtr@example.com"},
		} {
			if out, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %v\n%s", cmd, err, string(out))
			}
		}
		if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("tracked\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(tracked.txt): %v", err)
		}
		if out, err := exec.Command("git", "-C", repo, "add", ".").CombinedOutput(); err != nil {
			t.Fatalf("git add: %v\n%s", err, string(out))
		}
		if out, err := exec.Command("git", "-C", repo, "commit", "-m", "init").CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v\n%s", err, string(out))
		}
		origExec := execCommand
		defer func() { execCommand = origExec }()
		execCommand = func(name string, args ...string) *exec.Cmd {
			if strings.Join(args, " ") == "rev-parse --short HEAD" {
				return exec.Command("sh", "-c", "exit 1")
			}
			return exec.Command("git", append([]string{"-C", repo}, args...)...)
		}
		cfg.Context.IncludeGit = true
		if _, _, _, err := contextCollector().Collect(cfg, WorkspaceInfo{
			WorkspaceRoot: repo,
			InvocationCWD: repo,
			WorkspaceID:   "ws_git_fail",
			IsGitRepo:     true,
		}, ProviderCodex, ModeInspect, "auto"); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().Collect(git snapshot error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestWorkspaceAndGitAdditionalCoverage(t *testing.T) {
	t.Run("capture git snapshot head error and truncation", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		for _, cmd := range [][]string{
			{"git", "init", repo},
			{"git", "-C", repo, "config", "user.name", "orxtr Test"},
			{"git", "-C", repo, "config", "user.email", "orxtr@example.com"},
		} {
			if out, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %v\n%s", cmd, err, string(out))
			}
		}
		for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
			if err := os.WriteFile(filepath.Join(repo, name), []byte(name+"\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(%s): %v", name, err)
			}
		}
		if out, err := exec.Command("git", "-C", repo, "add", ".").CombinedOutput(); err != nil {
			t.Fatalf("git add: %v\n%s", err, string(out))
		}
		if out, err := exec.Command("git", "-C", repo, "commit", "-m", "init").CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v\n%s", err, string(out))
		}
		for _, name := range []string{"a.txt", "b.txt"} {
			if err := os.WriteFile(filepath.Join(repo, name), []byte("changed\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(%s changed): %v", name, err)
			}
		}
		for _, name := range []string{"d.txt", "e.txt"} {
			if err := os.WriteFile(filepath.Join(repo, name), []byte(name+"\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(%s): %v", name, err)
			}
		}
		if out, err := exec.Command("git", "-C", repo, "add", "d.txt", "e.txt").CombinedOutput(); err != nil {
			t.Fatalf("git add new files: %v\n%s", err, string(out))
		}

		snapshot, err := contextCollector().CaptureGitSnapshot(repo, 1)
		if err != nil {
			t.Fatalf("contextCollector().CaptureGitSnapshot(truncate): %v", err)
		}
		if snapshot == nil || len(snapshot.Modified) != 1 || len(snapshot.Staged) != 1 {
			t.Fatalf("contextCollector().CaptureGitSnapshot(truncate) = %#v", snapshot)
		}

		origExec := execCommand
		defer func() { execCommand = origExec }()
		execCommand = func(name string, args ...string) *exec.Cmd {
			if strings.Join(args, " ") == "rev-parse --short HEAD" {
				return exec.Command("sh", "-c", "exit 1")
			}
			return exec.Command("git", append([]string{"-C", repo}, args...)...)
		}
		if _, err := contextCollector().CaptureGitSnapshot(repo, 5); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().CaptureGitSnapshot(head error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestAttachAndRenderAdditionalCoverage(t *testing.T) {
	t.Run("follow chain recover error and render envelope branches", func(t *testing.T) {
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

		parent := &RunRecord{
			RunID:            "run_follow_parent",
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
			PromptHash:       "parent",
			ContinuedByRunID: "run_follow_child",
		}
		child := &RunRecord{
			RunID:         "run_follow_child",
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
			PromptHash:    "child",
		}
		createPreparedRunForTest(t, store, parent, "")
		createPreparedRunForTest(t, store, child, "")
		childRunDir := store.RunDir(child.WorkspaceID, child.RunID)
		if err := os.Remove(rundir.EventsNormPath(childRunDir)); err != nil {
			t.Fatalf("Remove(events): %v", err)
		}
		if err := os.MkdirAll(rundir.EventsNormPath(childRunDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(events blocker): %v", err)
		}
		var stdout bytes.Buffer
		app := NewApp(io.Discard, io.Discard)
		app.stdout = &stdout
		app.renderEnvelope(RunEnvelope{
			RunID:             "run_render",
			Provider:          ProviderCodex,
			Model:             "gpt-5-codex",
			Mode:              ModeInspect,
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskDone,
			AutoContinue:      false,
			ContinueOfRunID:   "run_prev",
			MissionPath:       "/tmp/mission.toml",
			ContinuedByRunID:  "run_next",
			ErrorCode:         "E_RESULT_INVALID",
			ErrorMessage:      "provider returned invalid json",
			Result:            &ProviderResult{SummaryMD: "done", NextAction: "none", Warnings: []string{"warn"}},
			AutoContinueLimit: 0,
		}, false)
		rendered := stdout.String()
		if !strings.Contains(rendered, "continued by:  run_next") {
			t.Fatalf("renderEnvelope() output missing continued_by: %q", rendered)
		}
		if !strings.Contains(rendered, "mission:  /tmp/mission.toml") {
			t.Fatalf("renderEnvelope() output missing mission path: %q", rendered)
		}
		if !strings.Contains(rendered, "code:  E_RESULT_INVALID") || !strings.Contains(rendered, "provider returned invalid json") {
			t.Fatalf("renderEnvelope() output missing error context: %q", rendered)
		}
	})
}

func TestStoreAndPrepareAdditionalCoverage(t *testing.T) {
	t.Run("prepare and execute refresh failure branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		cfgText := "default_provider = \"codex\"\ndefault_rule_set = \"base\"\n[context]\ninclude_git = false\ninclude_shell = false\nmax_git_paths = 10\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"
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

		deleteRun := func(runID string) {
			t.Helper()
			store, err := openStore()
			if err != nil {
				t.Fatalf("OpenStore(delete %s): %v", runID, err)
			}
			defer func() { _ = store.Close() }()
			run, err := store.GetRun(context.Background(), runID)
			if err == nil {
				_ = os.RemoveAll(store.RunDir(run.WorkspaceID, run.RunID))
				_, _ = store.DB().ExecContext(context.Background(), `delete from runs where run_id = ?`, runID)
			}
		}

		app := NewApp(io.Discard, io.Discard)
		app.detachRunner = func(runID string) error {
			deleteRun(runID)
			return nil
		}
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt", Mode: ModeInspect, Detach: true, AllowOutsideGit: boolPtr(true)}); ErrorCode(err) != CodeRunNotFound {
			t.Fatalf("prepareAndRun(detach refresh fail) code = %q, want %q", ErrorCode(err), CodeRunNotFound)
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
			RunID:             "run_continue_refresh_target",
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
			PromptHash:        "continue-refresh-target",
		}
		createPreparedRunForTest(t, store, target, "")

		app = NewApp(io.Discard, io.Discard)
		app.detachRunner = func(runID string) error {
			deleteRun(runID)
			return nil
		}
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{RunID: target.RunID, Prompt: "resume", Detach: true}); ErrorCode(err) != CodeRunNotFound {
			t.Fatalf("prepareAndRunContinue(detach refresh fail) code = %q, want %q", ErrorCode(err), CodeRunNotFound)
		}

		app = NewApp(io.Discard, io.Discard)
		app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
			deleteRun(run.RunID)
			return run, nil
		}
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt", Mode: ModeInspect, AllowOutsideGit: boolPtr(true)}); ErrorCode(err) != CodeRunNotFound {
			t.Fatalf("prepareAndRun(refresh after execute fail) code = %q, want %q", ErrorCode(err), CodeRunNotFound)
		}

		app = NewApp(io.Discard, io.Discard)
		app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
			deleteRun(run.RunID)
			return run, nil
		}
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{RunID: target.RunID, Prompt: "resume"}); ErrorCode(err) != CodeRunNotFound {
			t.Fatalf("prepareAndRunContinue(refresh after execute fail) code = %q, want %q", ErrorCode(err), CodeRunNotFound)
		}
	})

	t.Run("run init/sync-native extra failure branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		initRoot := filepath.Join(t.TempDir(), "init-root")
		if err := os.MkdirAll(initRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(init-root): %v", err)
		}
		if err := os.Chdir(initRoot); err != nil {
			t.Fatalf("Chdir(init-root): %v", err)
		}
		app := NewApp(io.Discard, io.Discard)
		origCreateTemp := osCreateTemp
		defer func() { osCreateTemp = origCreateTemp }()
		osCreateTemp = func(dir, pattern string) (tempFile, error) { return nil, errors.New("tmp failed") }
		if code := app.runInit(context.Background(), nil); code != 1 {
			t.Fatalf("runInit(write failure) code = %d, want 1", code)
		}
		osCreateTemp = origCreateTemp

		if err := os.MkdirAll(filepath.Join(initRoot, ".orxtr", "rules", "base.md"), 0o700); err != nil {
			t.Fatalf("MkdirAll(blocked native rule): %v", err)
		}
		if err := os.WriteFile(filepath.Join(initRoot, ".orxtr", "config.toml"), []byte("default_provider = \"codex\"\ndefault_rule_set = \"base\"\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(sync-native config): %v", err)
		}
		if code := app.runSyncNative(context.Background(), []string{"--provider", "codex"}); code != 1 {
			t.Fatalf("runSyncNative(build instruction fail) code = %d, want 1", code)
		}
	})

	t.Run("status cancel auto continue and execution edge branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		cfgText := "default_provider = \"codex\"\ndefault_rule_set = \"base\"\n[context]\ninclude_git = false\ninclude_shell = false\nmax_git_paths = 10\nheartbeat_interval_seconds = 1\nstall_timeout_seconds = 60\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"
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
			RunID:         "run_status_latest_recover_error",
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
			PromptHash:    "status-latest-recover-error",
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
		if code := app.runStatus(context.Background(), nil); code != 1 {
			t.Fatalf("runStatus(no args recover error) code = %d, want 1", code)
		}

		active := &RunRecord{
			RunID:         "run_cancel_upsert_fail",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeRunning,
			TaskState:     TaskInProgress,
			LastEventAt:   nowRFC3339(time.Now()),
			CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
			UpdatedAt:     nowRFC3339(time.Now()),
			PromptHash:    "cancel-upsert-fail",
		}
		sleepCmd := exec.Command("sh", "-c", "sleep 30")
		if err := sleepCmd.Start(); err != nil {
			t.Fatalf("Start(sleep): %v", err)
		}
		defer func() {
			_ = sleepCmd.Process.Kill()
			_, _ = sleepCmd.Process.Wait()
		}()
		active.SupervisorPID = sleepCmd.Process.Pid
		createPreparedRunForTest(t, store, active, "")
		origCreateTemp := osCreateTemp
		defer func() { osCreateTemp = origCreateTemp }()
		origTimeNow := timeNow
		origTimeSleep := timeSleep
		defer func() {
			timeNow = origTimeNow
			timeSleep = origTimeSleep
		}()
		now := time.Now()
		nowCalls := atomic.Int32{}
		timeNow = func() time.Time {
			if nowCalls.Add(1) == 1 {
				return now
			}
			return now.Add(6 * time.Second)
		}
		timeSleep = func(time.Duration) {}
		osCreateTemp = func(string, string) (tempFile, error) { return nil, errors.New("tmp failed") }
		if code := app.runCancel(context.Background(), []string{active.RunID}); code != 1 {
			t.Fatalf("runCancel(timeout upsert fail) code = %d, want 1", code)
		}
		osCreateTemp = origCreateTemp

	})
}
