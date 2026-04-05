package orxtr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
)

func TestRenderZshHookIncludesInternalRecorder(t *testing.T) {
	script := hookpkg.RenderZshHook("/tmp/orxtr")
	if !strings.Contains(script, `internal shell-record`) {
		t.Fatalf("hook script does not call internal shell recorder")
	}
	if !strings.Contains(script, `add-zsh-hook preexec orxtr_hook_preexec`) {
		t.Fatalf("hook script does not register preexec hook")
	}
	if !strings.Contains(script, "'/tmp/orxtr'") {
		t.Fatalf("hook script does not embed orxtr binary path")
	}
}

func TestRecordShellLifecycleWritesShellSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := hookManager().RecordShellPreexec(cwd, "go test ./...", "2026-03-16T00:00:00Z", 1234, "/dev/ttys001"); err != nil {
		t.Fatalf("hookManager().RecordShellPreexec(): %v", err)
	}
	if err := hookManager().RecordShellPrecmd(cwd, "", "", "2026-03-16T00:00:10Z", 0, 0, ""); err != nil {
		t.Fatalf("hookManager().RecordShellPrecmd(): %v", err)
	}
	workspace, err := ResolveWorkspace(cwd, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	shell, err := contextCollector().LoadShellSnapshot(workspace.WorkspaceID)
	if err != nil {
		t.Fatalf("contextCollector().LoadShellSnapshot(): %v", err)
	}
	if shell == nil {
		t.Fatal("contextCollector().LoadShellSnapshot() returned nil")
	}
	if shell.Command != "go test ./..." {
		t.Fatalf("Command = %q, want go test ./...", shell.Command)
	}
	if shell.StartedAt != "2026-03-16T00:00:00Z" || shell.EndedAt != "2026-03-16T00:00:10Z" {
		t.Fatalf("shell timestamps = %q .. %q", shell.StartedAt, shell.EndedAt)
	}
	if shell.ShellPID != 1234 {
		t.Fatalf("ShellPID = %d, want 1234", shell.ShellPID)
	}
	if shell.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", shell.ExitCode)
	}
}

func TestHookAdditionalFailureBranches(t *testing.T) {
	t.Run("install zsh hook script write failure", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		origCreateTemp := osCreateTemp
		defer func() { osCreateTemp = origCreateTemp }()
		osCreateTemp = func(string, string) (tempFile, error) { return nil, os.ErrPermission }
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(script write fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("record shell precmd snapshot write failure", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		cwd := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(cwd, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		if err := hookManager().RecordShellPreexec(cwd, "pwd", "2026-03-17T00:00:00Z", 1234, "/dev/ttys001"); err != nil {
			t.Fatalf("hookManager().RecordShellPreexec(): %v", err)
		}
		origCreateTemp := osCreateTemp
		defer func() { osCreateTemp = origCreateTemp }()
		osCreateTemp = func(string, string) (tempFile, error) { return nil, os.ErrPermission }
		if err := hookManager().RecordShellPrecmd(cwd, "", "", "2026-03-17T00:00:01Z", 0, 0, ""); ErrorCode(err) != CodeInternal {
			t.Fatalf("hookManager().RecordShellPrecmd(write fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}
