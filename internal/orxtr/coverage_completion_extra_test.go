package orxtr

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type failExecConnector struct {
	failAt int32
	count  atomic.Int32
}

func (c *failExecConnector) Connect(context.Context) (driver.Conn, error) {
	return &failExecConn{connector: c}, nil
}

func (c *failExecConnector) Driver() driver.Driver { return failExecDriver{connector: c} }

type failExecDriver struct {
	connector *failExecConnector
}

func (d failExecDriver) Open(string) (driver.Conn, error) {
	return &failExecConn{connector: d.connector}, nil
}

type failExecConn struct {
	connector *failExecConnector
}

func (c *failExecConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (c *failExecConn) Close() error              { return nil }
func (c *failExecConn) Begin() (driver.Tx, error) { return nil, errors.New("begin not supported") }

func (c *failExecConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	if c.connector.count.Add(1) == c.connector.failAt {
		return nil, errors.New("forced exec failure")
	}
	return driver.RowsAffected(0), nil
}

func (c *failExecConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return nil, errors.New("query not supported")
}

func TestOpenStoreAndWorkspaceLockMoreBranches(t *testing.T) {
	t.Run("open store configure and schema failures", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		origOpenDB := sqlOpenDB
		defer func() { sqlOpenDB = origOpenDB }()

		sqlOpenDB = func(driverName, dataSourceName string) (*sql.DB, error) {
			return sql.OpenDB(&failExecConnector{failAt: 1}), nil
		}
		if _, err := openStore(); ErrorCode(err) != CodeInternal {
			t.Fatalf("OpenStore(configure fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		sqlOpenDB = func(driverName, dataSourceName string) (*sql.DB, error) {
			return sql.OpenDB(&failExecConnector{failAt: 4}), nil
		}
		if _, err := openStore(); ErrorCode(err) != CodeInternal {
			t.Fatalf("OpenStore(init schema fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("workspace lock write pid failure", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()

		origOpenFile := osOpenFile
		defer func() { osOpenFile = origOpenFile }()
		lockPath := rundir.WorkspaceActiveLock(store.WorkspaceDir("ws_lock_write_fail"))
		readonly := filepath.Join(t.TempDir(), "readonly.lock")
		if err := os.WriteFile(readonly, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(readonly): %v", err)
		}
		osOpenFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
			if name == lockPath {
				return os.Open(readonly)
			}
			return os.OpenFile(name, flag, perm)
		}

		if _, err := store.WorkspaceLock("ws_lock_write_fail"); err == nil {
			t.Fatal("WorkspaceLock(write pid fail) expected error")
		}
	})
}

func TestAttachContextAndShellMoreBranches(t *testing.T) {
	t.Run("context, native instruction, and shell error branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace rules): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.md"), []byte("agents"), 0o600); err != nil {
			t.Fatalf("WriteFile(AGENTS.md): %v", err)
		}
		if err := os.Symlink(filepath.Join(workspaceRoot, "AGENTS.md"), filepath.Join(workspaceRoot, "AGENTS.override.md")); err != nil {
			t.Fatalf("Symlink(AGENTS.override.md): %v", err)
		}
		paths, err := contextCollector().DetectNativeInstructionPaths(workspaceRoot, ProviderCodex)
		if err != nil {
			t.Fatalf("contextCollector().DetectNativeInstructionPaths(): %v", err)
		}
		if len(paths) != 1 {
			t.Fatalf("contextCollector().DetectNativeInstructionPaths() = %v, want deduped single path", paths)
		}

		if got := renderRules([]ruleFragment{{Content: "first"}, {Content: "   "}, {Content: "second"}}); got != "first\n\nsecond" {
			t.Fatalf("renderRules() = %q, want trimmed fragments only", got)
		}

		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		result, err := hookManager().BuildNativeInstruction(store.GlobalRulesRoot(), workspaceRoot, ProviderCodex, "missing", nil)
		if err != nil {
			t.Fatalf("BuildNativeInstruction(empty rules): %v", err)
		}
		if !strings.Contains(string(result.Content), "_No orxtr rules were resolved") {
			t.Fatalf("BuildNativeInstruction() content = %q", string(result.Content))
		}

		cfg := DefaultConfig()
		cfg.Context.IncludeGit = false
		cfg.Context.IncludeShell = true
		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		if _, _, _, err := contextCollector().Collect(cfg, workspace, ProviderCodex, ModeInspect, "minimal"); err != nil {
			t.Fatalf("contextCollector().Collect(minimal): %v", err)
		}

		loop := filepath.Join(t.TempDir(), "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Fatalf("Symlink(loop): %v", err)
		}
		if err := hookManager().RecordShellPreexec(loop, "pwd", "2026-03-17T00:00:00Z", 1, "/dev/null"); err == nil {
			t.Fatal("hookManager().RecordShellPreexec(loop cwd) error = nil, want failure")
		}
		if err := hookManager().RecordShellPrecmd(loop, "", "", "2026-03-17T00:00:01Z", 0, 0, ""); err == nil {
			t.Fatal("hookManager().RecordShellPrecmd(loop cwd) error = nil, want failure")
		}

		app := NewApp(io.Discard, io.Discard)
		if code := app.runInternalShellRecord([]string{"--exit-code", "nope"}); code != 1 {
			t.Fatalf("runInternalShellRecord(parse error) code = %d, want 1", code)
		}
	})
}

func TestRunWrapperErrorAndWatchBranches(t *testing.T) {
	t.Run("run dispatch covers remaining commands", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		codexPath := writeFakeCodexScript(t, t.TempDir())
		claudePath := writeFakeClaudeScript(t, t.TempDir())
		config := []byte("default_provider = \"codex\"\ndefault_rule_set = \"base\"\n\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"" + codexPath + "\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n\n[providers.claude]\ncommand = \"" + claudePath + "\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n")
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("base rule"), 0o600); err != nil {
			t.Fatalf("WriteFile(rule): %v", err)
		}

		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(): %v", err)
		}

		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		if code := app.runAsk(context.Background(), []string{"--mode", "inspect", "--allow-outside-git", "dispatch ask"}); code != 0 {
			t.Fatalf("runAsk() = %d", code)
		}
		stdout.Reset()
		if code := app.Run(context.Background(), []string{"sync-native", "--provider", "codex", "--stdout"}); code != 0 {
			t.Fatalf("Run(sync-native) = %d", code)
		}
		stdout.Reset()
		if code := app.Run(context.Background(), []string{"hook", "install", "zsh"}); code != 0 {
			t.Fatalf("Run(hook) = %d", code)
		}
	})

	t.Run("status show cancel init sync-native wrapper errors", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		origOpenDB := sqlOpenDB
		origGetwd := osGetwd
		defer func() {
			sqlOpenDB = origOpenDB
			osGetwd = origGetwd
		}()

		sqlOpenDB = func(driverName, dataSourceName string) (*sql.DB, error) {
			return nil, errors.New("open store failed")
		}
		app := NewApp(io.Discard, io.Discard)
		if code := app.runStatus(context.Background(), []string{"run_missing"}); code != 40 && code != 1 {
			t.Fatalf("runStatus(open store fail) = %d, want rendered error", code)
		}
		if code := app.runShow(context.Background(), []string{"run_missing"}); code != 40 && code != 1 {
			t.Fatalf("runShow(open store fail) = %d, want rendered error", code)
		}
		if code := app.runCancel(context.Background(), []string{"run_missing"}); code != 40 && code != 1 {
			t.Fatalf("runCancel(open store fail) = %d, want rendered error", code)
		}
		if code := app.runSyncNative(context.Background(), nil); code != 40 && code != 1 {
			t.Fatalf("runSyncNative(open store fail) = %d, want rendered error", code)
		}

		sqlOpenDB = origOpenDB
		t.Setenv("PWD", "")
		osGetwd = func() (string, error) { return "", errors.New("getwd failed") }
		if code := app.runInit(context.Background(), nil); code != 40 && code != 1 {
			t.Fatalf("runInit(getwd fail) = %d, want rendered error", code)
		}
	})

	t.Run("status watch and cancel latest branches", func(t *testing.T) {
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
			t.Fatalf("Chdir(): %v", err)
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
		run := &RunRecord{
			RunID:         "run_watch_status",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspace.WorkspaceRoot,
			InvocationCWD: workspace.WorkspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeRunning,
			TaskState:     TaskInProgress,
			ProviderPID:   sleeper.Process.Pid,
			CreatedAt:     nowRFC3339(time.Now()),
			UpdatedAt:     nowRFC3339(time.Now()),
			PromptHash:    "watch-status",
		}
		createPreparedRunForTest(t, store, run, "")
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		go func() {
			time.Sleep(100 * time.Millisecond)
			refreshed, err := store.GetRun(context.Background(), run.RunID)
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
		if code := app.runCancel(context.Background(), nil); code != 0 {
			t.Fatalf("runCancel(latest) code = %d, want 0", code)
		}

		failing := NewApp(failingWriteCloser{}, io.Discard)
		if code := failing.runStatus(context.Background(), []string{"--watch", "--json", run.RunID}); code != 1 {
			t.Fatalf("runStatus(--watch --json failing writer) code = %d, want 1", code)
		}
	})

	t.Run("capture git snapshot command failures", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		if out, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, string(out))
		}

		origExec := execCommand
		defer func() { execCommand = origExec }()
		execCommand = func(name string, args ...string) *exec.Cmd {
			switch strings.Join(args, " ") {
			case "rev-parse --show-toplevel":
				return exec.Command("git", append([]string{"-C", repo}, args...)...)
			case "symbolic-ref --short HEAD", "rev-parse --abbrev-ref HEAD":
				return exec.Command("/definitely/missing-binary")
			default:
				return exec.Command("git", append([]string{"-C", repo}, args...)...)
			}
		}
		if _, err := contextCollector().CaptureGitSnapshot(repo, 5); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().CaptureGitSnapshot(branch fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}
