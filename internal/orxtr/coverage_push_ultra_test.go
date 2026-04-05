package orxtr

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/rundir"
)

type stubLockFile struct {
	fd          uintptr
	truncateErr error
	seekErr     error
	writeErr    error
	closeErr    error
}

func (s *stubLockFile) Fd() uintptr { return s.fd }

func (s *stubLockFile) Truncate(int64) error { return s.truncateErr }

func (s *stubLockFile) Seek(int64, int) (int64, error) {
	if s.seekErr != nil {
		return 0, s.seekErr
	}
	return 0, nil
}

func (s *stubLockFile) WriteString(string) (int, error) {
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	return 1, nil
}

func (s *stubLockFile) Close() error { return s.closeErr }

func TestFSAndHookMoreCoverage(t *testing.T) {
	t.Run("realpath and file lock failure branches", func(t *testing.T) {
		origAbs := filepathAbs
		defer func() { filepathAbs = origAbs }()
		filepathAbs = func(string) (string, error) { return "", errors.New("abs failed") }
		if _, err := RealPath("relative-path"); ErrorCode(err) != CodeInternal {
			t.Fatalf("RealPath(abs fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		origOpenFile := osOpenFile
		defer func() { osOpenFile = origOpenFile }()
		lockPath := filepath.Join(t.TempDir(), "lock")
		osOpenFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
			if name == lockPath {
				return nil, errors.New("open lock failed")
			}
			return os.OpenFile(name, flag, perm)
		}
		if _, err := AcquireLock(lockPath); ErrorCode(err) != CodeInternal {
			t.Fatalf("AcquireLock(open fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		seekLock, _ := fsutil.NewFileLock(&stubLockFile{seekErr: errors.New("seek failed")})
		if err := seekLock.WritePID(1); err == nil {
			t.Fatal("WritePID(seek fail) expected error")
		}
		writeLock, _ := fsutil.NewFileLock(&stubLockFile{writeErr: errors.New("write failed")})
		if err := writeLock.WritePID(1); err == nil {
			t.Fatal("WritePID(write fail) expected error")
		}
		unlockLock, _ := fsutil.NewFileLock(&stubLockFile{fd: ^uintptr(0)})
		if err := unlockLock.Close(); err == nil {
			t.Fatal("Close(unlock fail) expected error")
		}

		file, err := os.CreateTemp(t.TempDir(), "lock-close-*")
		if err != nil {
			t.Fatalf("CreateTemp(lock): %v", err)
		}
		defer func() { _ = file.Close() }()
		closeLock, _ := fsutil.NewFileLock(&stubLockFile{fd: file.Fd(), closeErr: errors.New("close failed")})
		if err := closeLock.Close(); err == nil {
			t.Fatal("Close(close fail) expected error")
		}
	})

	t.Run("hook install and shell record failure branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())

		app := NewApp(io.Discard, io.Discard)
		origHomeDir := osUserHomeDir
		defer func() { osUserHomeDir = origHomeDir }()
		osUserHomeDir = func() (string, error) { return "", errors.New("home dir failed") }
		if code := app.runHook(context.Background(), []string{"install", "zsh"}); code != 1 {
			t.Fatalf("runHook(install zsh state root fail) code = %d, want 1", code)
		}
		osUserHomeDir = origHomeDir

		stateRoot, err := StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(): %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(stateRoot), 0o700); err != nil {
			t.Fatalf("MkdirAll(state root parent): %v", err)
		}
		_ = os.RemoveAll(stateRoot)
		if err := os.WriteFile(stateRoot, []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(state root blocker): %v", err)
		}
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(ensure dir fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if err := os.Remove(stateRoot); err != nil {
			t.Fatalf("Remove(state root blocker): %v", err)
		}

		origExecutable := osExecutable
		defer func() { osExecutable = origExecutable }()
		loop := filepath.Join(t.TempDir(), "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Fatalf("Symlink(loop): %v", err)
		}
		osExecutable = func() (string, error) { return loop, nil }
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(realpath fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		osExecutable = origExecutable

		home := t.TempDir()
		t.Setenv("HOME", home)
		zshrc := filepath.Join(home, ".zshrc")
		if err := os.WriteFile(zshrc, []byte("export PATH=/tmp/bin"), 0o600); err != nil {
			t.Fatalf("WriteFile(.zshrc): %v", err)
		}
		origOpenFile := osOpenFile
		defer func() { osOpenFile = origOpenFile }()
		osOpenFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
			if name == zshrc {
				return os.Open(zshrc)
			}
			return os.OpenFile(name, flag, perm)
		}
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(newline write fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		if err := os.WriteFile(zshrc, []byte("export PATH=/tmp/bin\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(.zshrc newline): %v", err)
		}
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(source write fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		osOpenFile = origOpenFile

		if code := app.runInternalShellRecord([]string{"--phase", "preexec", "--cwd", loop, "--command", "pwd", "--started-at", "2026-03-17T00:00:00Z", "--shell-pid", "1"}); code != 1 {
			t.Fatalf("runInternalShellRecord(preexec error) code = %d, want 1", code)
		}
		if code := app.runInternalShellRecord([]string{"--phase", "precmd", "--cwd", loop, "--ended-at", "2026-03-17T00:00:01Z", "--shell-pid", "1"}); code != 1 {
			t.Fatalf("runInternalShellRecord(precmd error) code = %d, want 1", code)
		}

		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		t.Setenv("HOME", t.TempDir())
		stateRoot, err = StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(second): %v", err)
		}
		if err := os.MkdirAll(stateRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(stateRoot): %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateRoot, "state"), []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(state blocker): %v", err)
		}
		if err := hookManager().RecordShellPreexec(workspaceRoot, "pwd", "2026-03-17T00:00:00Z", 1, "/dev/null"); err == nil {
			t.Fatal("hookManager().RecordShellPreexec(blocked state) error = nil, want failure")
		}
		if err := hookManager().RecordShellPrecmd(workspaceRoot, "pwd", "2026-03-17T00:00:00Z", "2026-03-17T00:00:01Z", 0, 1, "/dev/null"); err == nil {
			t.Fatal("hookManager().RecordShellPrecmd(blocked state) error = nil, want failure")
		}
	})
}

func TestProviderMoreCoverage(t *testing.T) {
	t.Run("codex and claude stdout parsers handle invalid and fallback branches", func(t *testing.T) {
		newFile := func(name string) *os.File {
			t.Helper()
			file, err := os.OpenFile(filepath.Join(t.TempDir(), name), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				t.Fatalf("OpenFile(%s): %v", name, err)
			}
			return file
		}

		codexEvents := make([]ProviderEvent, 0)
		codex := &codexHandle{
			RawFile:    newFile("codex.raw"),
			StderrFile: newFile("codex.stderr"),
		}
		codex.Wg.Add(1)
		codex.ReadStdout(strings.NewReader("not-json\n{\"type\":\"item.updated\"}\n{\"type\":\"thread.started\",\"thread\":{\"id\":\"nested-session\"}}\n"), "run_codex", func(event ProviderEvent) error {
			codexEvents = append(codexEvents, event)
			return nil
		})
		if len(codexEvents) != 2 || codexEvents[0].Type != "provider.error" || codexEvents[1].SessionID != "nested-session" {
			t.Fatalf("codex events = %#v", codexEvents)
		}

		resultDir := filepath.Join(t.TempDir(), "result-dir")
		if err := os.MkdirAll(resultDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(result-dir): %v", err)
		}
		claudeEvents := make([]ProviderEvent, 0)
		claude := &claudeHandle{
			RawFile:    newFile("claude.raw"),
			StderrFile: newFile("claude.stderr"),
			ResultPath: resultDir,
		}
		claude.Wg.Add(1)
		claude.ReadStdout(strings.NewReader("not-json\n{\"type\":\"result\",\"session_id\":\"sid\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}}\n{\"type\":\"mystery\"}\n"), "run_claude", func(event ProviderEvent) error {
			claudeEvents = append(claudeEvents, event)
			return nil
		})
		if len(claudeEvents) != 3 || claudeEvents[0].Type != "provider.error" || claudeEvents[1].Type != "provider.error" || claudeEvents[2].Type != "provider.turn.completed" {
			t.Fatalf("claude events = %#v", claudeEvents)
		}
	})

	t.Run("interrupt returns when handle is already done", func(t *testing.T) {
		startProcess := func() *exec.Cmd {
			t.Helper()
			cmd := exec.Command("sh", "-c", "sleep 30")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatalf("Start(sleep): %v", err)
			}
			return cmd
		}

		codexCmd := startProcess()
		codexDone := make(chan struct{})
		close(codexDone)
		codex := &codexHandle{Cmd: codexCmd, Done: codexDone}
		if err := codex.Interrupt(10 * time.Millisecond); err != nil {
			t.Fatalf("codex Interrupt(): %v", err)
		}
		_ = syscall.Kill(-codexCmd.Process.Pid, syscall.SIGKILL)
		_, _ = codexCmd.Process.Wait()

		claudeCmd := startProcess()
		claudeDone := make(chan struct{})
		close(claudeDone)
		claude := &claudeHandle{Cmd: claudeCmd, Done: claudeDone}
		if err := claude.Interrupt(10 * time.Millisecond); err != nil {
			t.Fatalf("claude Interrupt(): %v", err)
		}
		_ = syscall.Kill(-claudeCmd.Process.Pid, syscall.SIGKILL)
		_, _ = claudeCmd.Process.Wait()
	})
}

func TestAppAttachAndExecutionMoreCoverage(t *testing.T) {
	t.Run("run threads, show, status, cancel, and sync-native extra branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		app := NewApp(io.Discard, io.Discard)

		stateRoot, err := StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(): %v", err)
		}
		if err := os.MkdirAll(stateRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(stateRoot): %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(config.toml): %v", err)
		}
		if code := app.runThreads(context.Background(), []string{"--provider", "codex"}); code != 40 {
			t.Fatalf("runThreads(invalid config) code = %d, want 40", code)
		}
		if err := os.Remove(filepath.Join(stateRoot, "config.toml")); err != nil {
			t.Fatalf("Remove(config.toml): %v", err)
		}

		app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
			return &mockAppServerClient{
				listThreadsFn: func(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error) {
					return nil, "", errors.New("list failed")
				},
			}, nil
		}
		if code := app.runThreads(context.Background(), []string{"--provider", "codex"}); code != 1 {
			t.Fatalf("runThreads(list error) code = %d, want 1", code)
		}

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
			RunID:         "run_show_missing_logs",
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
			PromptHash:    "show-missing-logs",
		}
		createPreparedRunForTest(t, store, run, "")
		runDir := store.RunDir(run.WorkspaceID, run.RunID)
		if err := os.Remove(rundir.EventsNormPath(runDir)); err != nil {
			t.Fatalf("Remove(events): %v", err)
		}
		if err := os.MkdirAll(rundir.EventsNormPath(runDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(events blocker): %v", err)
		}
		if code := app.runShow(context.Background(), []string{"--events", run.RunID}); code != 1 {
			t.Fatalf("runShow(--events blocked) code = %d, want 1", code)
		}
		if err := os.RemoveAll(rundir.EventsNormPath(runDir)); err != nil {
			t.Fatalf("RemoveAll(events blocker): %v", err)
		}
		if err := os.Remove(rundir.StderrLogPath(runDir)); err != nil {
			t.Fatalf("Remove(stderr): %v", err)
		}
		if err := os.MkdirAll(rundir.StderrLogPath(runDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(stderr blocker): %v", err)
		}
		if code := app.runShow(context.Background(), []string{"--stderr", run.RunID}); code != 1 {
			t.Fatalf("runShow(--stderr blocked) code = %d, want 1", code)
		}

		deleted := filepath.Join(t.TempDir(), "deleted")
		if err := os.MkdirAll(deleted, 0o700); err != nil {
			t.Fatalf("MkdirAll(deleted): %v", err)
		}
		if err := os.Chdir(deleted); err != nil {
			t.Fatalf("Chdir(deleted): %v", err)
		}
		if err := os.RemoveAll(deleted); err != nil {
			t.Fatalf("RemoveAll(deleted): %v", err)
		}
		if code := app.runStatus(context.Background(), nil); code != 1 {
			t.Fatalf("runStatus(deleted cwd) code = %d, want 1", code)
		}
		if code := app.runShow(context.Background(), nil); code != 1 {
			t.Fatalf("runShow(deleted cwd) code = %d, want 1", code)
		}
		if code := app.runCancel(context.Background(), nil); code != 1 {
			t.Fatalf("runCancel(deleted cwd) code = %d, want 1", code)
		}
		if err := os.Chdir(prevWD); err != nil {
			t.Fatalf("Chdir(prevWD after deleted cwd): %v", err)
		}

		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace again): %v", err)
		}
		if code := app.runSyncNative(context.Background(), []string{"--provider", "bogus"}); code != 40 {
			t.Fatalf("runSyncNative(bogus provider) code = %d, want 40", code)
		}
	})

	t.Run("prepare and attach high-level error paths", func(t *testing.T) {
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
		app.appServerFactory = nil
		t.Setenv("PWD", "")
		origGetwd := osGetwd
		defer func() { osGetwd = origGetwd }()
		osGetwd = func() (string, error) { return "", errors.New("getwd failed") }
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt", Mode: ModeInspect, AllowOutsideGit: boolPtr(true)}); ErrorCode(err) != CodeInternal {
			t.Fatalf("prepareAndRun(getwd fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		osGetwd = origGetwd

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
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt", Mode: ModeInspect, AllowOutsideGit: boolPtr(true)}); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("prepareAndRun(global config fail) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}
		if err := os.Remove(filepath.Join(stateRoot, "config.toml")); err != nil {
			t.Fatalf("Remove(global config): %v", err)
		}

		_ = os.RemoveAll(stateRoot)
		if err := os.WriteFile(stateRoot, []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(stateRoot blocker): %v", err)
		}
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt", Mode: ModeInspect, AllowOutsideGit: boolPtr(true)}); ErrorCode(err) != CodeInternal {
			t.Fatalf("prepareAndRun(open store fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if err := os.Remove(stateRoot); err != nil {
			t.Fatalf("Remove(stateRoot blocker): %v", err)
		}

		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{Prompt: "prompt", ProviderName: "bogus", AllowOutsideGit: boolPtr(true)}); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("prepareAndRun(provider fail) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}

		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		run := &RunRecord{
			RunID:         "run_continue_no_session",
			WorkspaceID:   "ws_continue_no_session",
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
			PromptHash:    "continue-no-session",
		}
		createPreparedRunForTest(t, store, run, "")
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{RunID: run.RunID, Prompt: "resume"}); ErrorCode(err) != CodeRunNotResumable {
			t.Fatalf("prepareAndRunContinue(no session) code = %q, want %q", ErrorCode(err), CodeRunNotResumable)
		}
		if err := store.Close(); err != nil {
			t.Fatalf("store.Close(): %v", err)
		}

		_ = os.RemoveAll(stateRoot)
		if err := os.WriteFile(stateRoot, []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(stateRoot blocked again): %v", err)
		}
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{RunID: "missing", Prompt: "resume"}); ErrorCode(err) != CodeInternal {
			t.Fatalf("prepareAndRunContinue(open store fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if err := os.Remove(stateRoot); err != nil {
			t.Fatalf("Remove(stateRoot blocked again): %v", err)
		}

		osGetwd = origGetwd
	})

}
