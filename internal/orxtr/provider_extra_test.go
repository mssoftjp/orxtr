package orxtr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProviderWrapperAndDetectFailureBranches(t *testing.T) {
	t.Run("codex missing required flags", func(t *testing.T) {
		script := writeExecutableScript(t, t.TempDir(), "codex-missing-flags.sh", `#!/bin/sh
if [ "${1:-}" = "login" ] && [ "${2:-}" = "status" ]; then
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "--help" ]; then
  printf '%s\n' '--json'
  exit 0
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = script
		provider := NewCodexProvider(cfg)
		if _, err := provider.Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect() code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
		spec, _ := prepareProviderSpec(t, ModeInspect)
		if _, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Start() code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
		if _, err := provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Resume() code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})

	t.Run("codex missing resume capability", func(t *testing.T) {
		script := writeExecutableScript(t, t.TempDir(), "codex-no-resume.sh", `#!/bin/sh
if [ "${1:-}" = "login" ] && [ "${2:-}" = "status" ]; then
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "--help" ]; then
  printf '%s\n' '--json --output-schema --output-last-message --sandbox --skip-git-repo-check'
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "resume" ] && [ "${3:-}" = "--help" ]; then
  exit 1
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = script
		provider := NewCodexProvider(cfg)
		if _, err := provider.Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect() code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})

	t.Run("claude auth parse and auth required failures", func(t *testing.T) {
		invalidAuth := writeExecutableScript(t, t.TempDir(), "claude-invalid-auth.sh", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' 'not-json'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = invalidAuth
		provider := NewClaudeProvider(cfg)
		if _, err := provider.Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(invalid auth) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}

		loggedOut := writeExecutableScript(t, t.TempDir(), "claude-logged-out.sh", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":false}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
exit 1
`)
		cfg = DefaultConfig()
		cfg.Providers.Claude.Command = loggedOut
		provider = NewClaudeProvider(cfg)
		if _, err := provider.Detect(context.Background()); ErrorCode(err) != CodeProviderAuthRequired {
			t.Fatalf("Detect(logged out) code = %q, want %q", ErrorCode(err), CodeProviderAuthRequired)
		}
	})

	t.Run("claude missing help flags and wrapper failures", func(t *testing.T) {
		script := writeExecutableScript(t, t.TempDir(), "claude-bad-help.sh", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print'
  exit 0
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = script
		provider := NewClaudeProvider(cfg)
		if _, err := provider.Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect() code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
		spec, _ := prepareProviderSpec(t, ModeInspect)
		if _, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Start() code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
		if _, err := provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Resume() code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})

	t.Run("claude wrappers surface schema read errors", func(t *testing.T) {
		script := writeExecutableScript(t, t.TempDir(), "claude-ok.sh", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = script
		provider := NewClaudeProvider(cfg)
		spec, _ := prepareProviderSpec(t, ModeInspect)
		spec.SchemaPath = filepath.Join(t.TempDir(), "missing-schema.json")
		if _, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("Start(missing schema) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if _, err := provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("Resume(missing schema) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestProviderHandleWaitFallbackExitCode(t *testing.T) {
	t.Run("codex wait without start", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.jsonl"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()

		handle := &codexHandle{
			Cmd:        exec.Command("sh", "-c", "exit 0"),
			RawFile:    rawFile,
			StderrFile: stderrFile,
			Done:       make(chan struct{}),
		}
		if status := handle.Wait(); status.ExitCode != 1 {
			t.Fatalf("Wait() = %+v, want fallback exit code 1", status)
		}
	})

	t.Run("claude wait without start", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.jsonl"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()

		handle := &claudeHandle{
			Cmd:        exec.Command("sh", "-c", "exit 0"),
			RawFile:    rawFile,
			StderrFile: stderrFile,
			Done:       make(chan struct{}),
		}
		if status := handle.Wait(); status.ExitCode != 1 {
			t.Fatalf("Wait() = %+v, want fallback exit code 1", status)
		}
	})
}

func TestProviderSmallHelperBranches(t *testing.T) {
	provider := NewCodexProvider(DefaultConfig())
	if got := provider.SandboxForMode(ModeMutate); got != DefaultConfig().Providers.Codex.SandboxMutate {
		t.Fatalf("sandboxForMode(mutate) = %q", got)
	}
	if got := provider.SandboxForMode(ModeInspect); got != DefaultConfig().Providers.Codex.SandboxInspect {
		t.Fatalf("sandboxForMode(inspect) = %q", got)
	}
}
