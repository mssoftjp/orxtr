package orxtr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderTopLevelStartResumeAndDetectErrors(t *testing.T) {
	t.Run("codex start and resume fail detection when command is missing", func(t *testing.T) {
		spec, _ := prepareProviderSpec(t, ModeInspect)
		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = filepath.Join(t.TempDir(), "missing-codex")
		provider := NewCodexProvider(cfg)

		if _, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("Start(missing codex) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
		if _, err := provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("Resume(missing codex) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
	})

	t.Run("claude start and resume fail when schema is missing", func(t *testing.T) {
		tmp := t.TempDir()
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = writeFakeClaudeScript(t, tmp)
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

	t.Run("codex detect rejects missing required flags", func(t *testing.T) {
		script := writeExecutableScript(t, t.TempDir(), "codex", `#!/bin/sh
set -eu
if [ "${1:-}" = "login" ] && [ "${2:-}" = "status" ]; then
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "--help" ]; then
  printf '%s\n' '--json --output-last-message --sandbox'
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "resume" ] && [ "${3:-}" = "--help" ]; then
  printf '%s\n' '--cd --output-schema'
  exit 0
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = script
		if _, err := NewCodexProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(missing flags) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})

	t.Run("claude detect rejects malformed and logged-out auth status", func(t *testing.T) {
		malformed := writeExecutableScript(t, t.TempDir(), "claude", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{bad-json}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = malformed
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(malformed auth) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}

		loggedOut := writeExecutableScript(t, t.TempDir(), "claude", `#!/bin/sh
set -eu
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
		cfg.Providers.Claude.Command = loggedOut
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderAuthRequired {
			t.Fatalf("Detect(logged out) code = %q, want %q", ErrorCode(err), CodeProviderAuthRequired)
		}
	})
}

func TestProviderReadStdoutBranches(t *testing.T) {
	t.Run("codex readStdout keeps draining after sink returns error", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "codex.raw"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "codex.stderr"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()
		handle := &codexHandle{RawFile: rawFile, StderrFile: stderrFile}
		handle.Wg.Add(1)
		events := 0
		handle.ReadStdout(strings.NewReader(
			`{"type":"thread.started","thread_id":"thread-1"}`+"\n"+
				`{"type":"turn.completed"}`+"\n",
		), "run-codex", func(event ProviderEvent) error {
			events++
			return os.ErrClosed
		})
		if events != 2 {
			t.Fatalf("events = %d, want 2", events)
		}
	})

	t.Run("claude readStdout emits provider.error when structured output cannot be persisted", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "claude.raw"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "claude.stderr"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("not-a-directory"), 0o600); err != nil {
			t.Fatalf("WriteFile(blocker): %v", err)
		}
		handle := &claudeHandle{
			RawFile:    rawFile,
			StderrFile: stderrFile,
			ResultPath: filepath.Join(blocker, "result.json"),
		}
		handle.Wg.Add(1)
		var events []ProviderEvent
		handle.ReadStdout(strings.NewReader(
			`{"type":"result","session_id":"session-1","structured_output":{"task_state":"done","summary_md":"ok","next_action":"none","questions":[],"warnings":[]}}`+"\n"+
				`{"type":"assistant","session_id":"session-1"}`+"\n",
		), "run-claude", func(event ProviderEvent) error {
			events = append(events, event)
			if event.Type == "provider.turn.started" {
				return os.ErrClosed
			}
			return nil
		})
		if len(events) == 0 {
			t.Fatal("events = 0, want provider.error before sink failure")
		}
		if events[0].Type != "provider.error" {
			t.Fatalf("first event = %q, want provider.error", events[0].Type)
		}
	})
}
