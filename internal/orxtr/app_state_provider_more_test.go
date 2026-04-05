package orxtr

import (
	"github.com/mssoftjp/orxtr/internal/rundir"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAppStateAndProviderWaitMoreCoverage(t *testing.T) {
	t.Run("collect context shell branch and supervisor error", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		workspaceDir, _, err := contextCollector().EnsureWorkspaceRuntimeDirs(workspace.WorkspaceID)
		if err != nil {
			t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(): %v", err)
		}
		if err := WriteJSONAtomic(rundir.WorkspaceShellPath(workspaceDir), ShellSnapshot{Command: "pwd"}, 0o600); err != nil {
			t.Fatalf("WriteJSONAtomic(shell): %v", err)
		}
		cfg := DefaultConfig()
		cfg.Context.IncludeGit = false
		cfg.Context.IncludeShell = true
		contextData, _, _, err := contextCollector().Collect(cfg, workspace, ProviderCodex, ModeInspect, "auto")
		if err != nil || contextData["shell_context"] == nil {
			t.Fatalf("contextCollector().Collect(shell) = %#v/%v", contextData, err)
		}

	})

	t.Run("provider wait complementary branches and native sync provider error", func(t *testing.T) {
		exitCmd := exec.Command("sh", "-c", "exit 3")
		if err := exitCmd.Start(); err != nil {
			t.Fatalf("Start(exit 3): %v", err)
		}
		claudeHandle := &claudeHandle{Cmd: exitCmd, RawFile: mustOpenTempFile(t, "claude.exit.raw"), StderrFile: mustOpenTempFile(t, "claude.exit.stderr"), Done: make(chan struct{})}
		if got := claudeHandle.Wait(); got.ExitCode != 3 {
			t.Fatalf("claude Wait(exit 3) = %+v", got)
		}

		signalCmd := exec.Command("sh", "-c", "kill -TERM $$")
		if err := signalCmd.Start(); err != nil {
			t.Fatalf("Start(signal cmd): %v", err)
		}
		codexHandle := &codexHandle{Cmd: signalCmd, RawFile: mustOpenTempFile(t, "codex.signal.raw"), StderrFile: mustOpenTempFile(t, "codex.signal.stderr"), Done: make(chan struct{})}
		got := codexHandle.Wait()
		if got.Signal != syscall.SIGTERM.String() {
			t.Fatalf("codex Wait(signal) = %+v, want signal %q", got, syscall.SIGTERM.String())
		}

		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		if _, err := hookManager().BuildNativeInstruction(store.GlobalRulesRoot(), t.TempDir(), "bogus", "base", nil); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("BuildNativeInstruction(bogus provider) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
	})
}
