package orxtr

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
)

func TestProviderStartPipeFailureBranchesWithShims(t *testing.T) {
	origExecCommandContext := execCommandContext
	t.Cleanup(func() {
		execCommandContext = origExecCommandContext
	})

	t.Run("codex stdout/stderr/stdin pipe failures", func(t *testing.T) {
		spec, _ := prepareProviderSpec(t, ModeInspect)
		provider := NewCodexProvider(DefaultConfig())

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdout = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("codex start(stdout pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stderr = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("codex start(stderr pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdin = strings.NewReader("")
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("codex start(stdin pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("claude stdout/stderr/stdin pipe failures", func(t *testing.T) {
		spec, _ := prepareProviderSpec(t, ModeInspect)
		provider := NewClaudeProvider(DefaultConfig())

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdout = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("claude start(stdout pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stderr = io.Discard
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("claude start(stderr pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdin = strings.NewReader("")
			return cmd
		}
		if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("claude start(stdin pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestNewCodexAppServerClientPipeFailureBranchesWithShims(t *testing.T) {
	origExecCommandContext := execCommandContext
	t.Cleanup(func() {
		execCommandContext = origExecCommandContext
	})
	cfg := DefaultConfig()

	t.Run("stdin pipe failure", func(t *testing.T) {
		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdin = strings.NewReader("")
			return cmd
		}
		if _, err := newCodexAppServerClient(context.Background(), cfg); ErrorCode(err) != CodeInternal {
			t.Fatalf("newCodexAppServerClient(stdin pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("stdout pipe failure", func(t *testing.T) {
		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdout = io.Discard
			return cmd
		}
		if _, err := newCodexAppServerClient(context.Background(), cfg); ErrorCode(err) != CodeInternal {
			t.Fatalf("newCodexAppServerClient(stdout pipe) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("start failure", func(t *testing.T) {
		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command("definitely-missing-orxtr-helper")
		}
		if _, err := newCodexAppServerClient(context.Background(), cfg); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("newCodexAppServerClient(start fail) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})
}
