package orxtr

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewCodexAppServerClientInjectedFailures(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers.Codex.Command = "codex"

	origCmd := execCommandContext
	defer func() { execCommandContext = origCmd }()

	t.Run("stdin pipe failure", func(t *testing.T) {
		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stdin = strings.NewReader("")
			return cmd
		}
		if _, err := newCodexAppServerClient(context.Background(), cfg); ErrorCode(err) != CodeInternal {
			t.Fatalf("newCodexAppServerClient(stdin) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("stdout pipe failure", func(t *testing.T) {
		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stdout = io.Discard
			return cmd
		}
		if _, err := newCodexAppServerClient(context.Background(), cfg); ErrorCode(err) != CodeInternal {
			t.Fatalf("newCodexAppServerClient(stdout) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("start failure", func(t *testing.T) {
		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command(filepath.Join(t.TempDir(), "missing-binary"))
		}
		if _, err := newCodexAppServerClient(context.Background(), cfg); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("newCodexAppServerClient(start) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})
}

func TestProviderStartInjectedPipeFailures(t *testing.T) {
	t.Run("codex start pipe failures", func(t *testing.T) {
		spec, _ := prepareProviderSpec(t, ModeInspect)
		provider := NewCodexProvider(DefaultConfig())
		origCmd := execCommandContext
		defer func() { execCommandContext = origCmd }()

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stdout = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("codex start(stdout) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stderr = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("codex start(stderr) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stdin = strings.NewReader("")
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("codex start(stdin) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("claude start pipe failures", func(t *testing.T) {
		spec, _ := prepareProviderSpec(t, ModeInspect)
		provider := NewClaudeProvider(DefaultConfig())
		origCmd := execCommandContext
		defer func() { execCommandContext = origCmd }()

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stdout = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("claude start(stdout) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stderr = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("claude start(stderr) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("cat")
			cmd.Stdin = strings.NewReader("")
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("claude start(stdin) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestProviderWaitInjectedFallbackBranch(t *testing.T) {
	origWait := execCmdWait
	defer func() { execCmdWait = origWait }()
	execCmdWait = func(*exec.Cmd) error {
		return errors.New("boom")
	}

	newFile := func(t *testing.T, name string) *os.File {
		t.Helper()
		file, err := os.OpenFile(filepath.Join(t.TempDir(), name), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(%s): %v", name, err)
		}
		return file
	}

	t.Run("codex wait fallback", func(t *testing.T) {
		handle := &codexHandle{
			Cmd:        &exec.Cmd{},
			RawFile:    newFile(t, "codex.raw"),
			StderrFile: newFile(t, "codex.stderr"),
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != 1 {
			t.Fatalf("Wait() = %+v, want exit code 1", status)
		}
	})

	t.Run("claude wait fallback", func(t *testing.T) {
		handle := &claudeHandle{
			Cmd:        &exec.Cmd{},
			RawFile:    newFile(t, "claude.raw"),
			StderrFile: newFile(t, "claude.stderr"),
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != 1 {
			t.Fatalf("Wait() = %+v, want exit code 1", status)
		}
	})
}

func TestProviderWaitExitErrorBranch(t *testing.T) {
	origWait := execCmdWait
	defer func() { execCmdWait = origWait }()
	execCmdWait = func(*exec.Cmd) error {
		return &exec.ExitError{}
	}

	newFile := func(t *testing.T, name string) *os.File {
		t.Helper()
		file, err := os.OpenFile(filepath.Join(t.TempDir(), name), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(%s): %v", name, err)
		}
		return file
	}

	t.Run("codex wait exit error", func(t *testing.T) {
		handle := &codexHandle{
			Cmd:        &exec.Cmd{},
			RawFile:    newFile(t, "codex.raw"),
			StderrFile: newFile(t, "codex.stderr"),
			CmdWait:    func(*exec.Cmd) error { return execCmdWait(nil) },
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != -1 {
			t.Fatalf("Wait() = %+v, want exit code -1 from ExitError", status)
		}
	})

	t.Run("claude wait exit error", func(t *testing.T) {
		handle := &claudeHandle{
			Cmd:        &exec.Cmd{},
			RawFile:    newFile(t, "claude.raw"),
			StderrFile: newFile(t, "claude.stderr"),
			CmdWait:    func(*exec.Cmd) error { return execCmdWait(nil) },
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != -1 {
			t.Fatalf("Wait() = %+v, want exit code -1 from ExitError", status)
		}
	})
}
