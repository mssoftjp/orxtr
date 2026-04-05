package orxtr

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProviderDetectAndBuildArgBranches(t *testing.T) {
	t.Run("claude detect invalid auth json", func(t *testing.T) {
		dir := t.TempDir()
		script := writeExecutableScript(t, dir, "claude", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' 'not-json'
  exit 0
fi
printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
`)
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = script
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(invalid auth json) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})

	t.Run("claude detect logged out and help failure", func(t *testing.T) {
		dir := t.TempDir()
		loggedOut := writeExecutableScript(t, dir, "claude-logged-out", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":false}'
  exit 0
fi
printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
`)
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = loggedOut
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderAuthRequired {
			t.Fatalf("Detect(logged out) code = %q, want %q", ErrorCode(err), CodeProviderAuthRequired)
		}

		helpFail := writeExecutableScript(t, dir, "claude-help-fail", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
exit 1
`)
		cfg.Providers.Claude.Command = helpFail
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(help fail) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})

	t.Run("claude detect missing flag and buildArgs failure", func(t *testing.T) {
		dir := t.TempDir()
		script := writeExecutableScript(t, dir, "claude-missing-flag", `#!/bin/sh
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
printf '%s\n' '--print --output-format --json-schema --permission-mode --resume'
`)
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = script
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(missing flag) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}

		valid := writeFakeClaudeScript(t, t.TempDir())
		cfg.Providers.Claude.Command = valid
		provider := NewClaudeProvider(cfg)
		spec := RunSpec{SchemaPath: filepath.Join(t.TempDir(), "missing-schema.json")}
		if _, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("Start(missing schema) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if _, err := provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
			t.Fatalf("Resume(missing schema) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("codex detect missing flag and resume unavailable", func(t *testing.T) {
		dir := t.TempDir()
		script := writeExecutableScript(t, dir, "codex-missing-flag", `#!/bin/sh
if [ "${1:-}" = "login" ] && [ "${2:-}" = "status" ]; then
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "--help" ]; then
  printf '%s\n' '--json --output-schema --output-last-message --sandbox'
  exit 0
fi
exit 1
`)
		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = script
		if _, err := NewCodexProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(missing required flag) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}

		noResume := writeExecutableScript(t, dir, "codex-no-resume", `#!/bin/sh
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
		cfg.Providers.Codex.Command = noResume
		if _, err := NewCodexProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(no resume) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
	})

	t.Run("codex start and resume without optional flags", func(t *testing.T) {
		script := writeProviderExecutable(t, "fake-codex-minimal.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "login" ] && [ "${2:-}" = "status" ]; then
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "--help" ]; then
  printf '%s\n' '--json --output-schema --output-last-message --sandbox --skip-git-repo-check'
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "resume" ] && [ "${3:-}" = "--help" ]; then
  printf '%s\n' ''
  exit 0
fi
printf '%s\n' '{"type":"thread.started","thread_id":"session","timestamp":"2026-03-17T00:00:00Z"}'
printf '%s\n' '{"type":"turn.completed","timestamp":"2026-03-17T00:00:01Z"}'
result_path=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --output-last-message)
      result_path="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
printf '%s\n' '{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[]}' >"$result_path"
`)
		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = script
		provider := NewCodexProvider(cfg)
		spec, _ := prepareProviderSpec(t, ModeInspect)
		spec.Model = ""
		spec.AllowOutsideGit = false
		handle, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil })
		if err != nil {
			t.Fatalf("Start(): %v", err)
		}
		if status := handle.Wait(); status.ExitCode != 0 {
			t.Fatalf("Start().Wait() = %+v", status)
		}
		handle, err = provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil })
		if err != nil {
			t.Fatalf("Resume(): %v", err)
		}
		if status := handle.Wait(); status.ExitCode != 0 {
			t.Fatalf("Resume().Wait() = %+v", status)
		}
	})
}

func TestProviderHandleBranchCoverage(t *testing.T) {
	t.Run("wait handles not-started command", func(t *testing.T) {
		rawFile, err := os.CreateTemp(t.TempDir(), "raw-*")
		if err != nil {
			t.Fatalf("CreateTemp(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.CreateTemp(t.TempDir(), "stderr-*")
		if err != nil {
			t.Fatalf("CreateTemp(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()

		codex := &codexHandle{
			Cmd:        exec.Command("sh", "-c", "exit 0"),
			RawFile:    rawFile,
			StderrFile: stderrFile,
			Done:       make(chan struct{}),
		}
		if status := codex.Wait(); status.ExitCode != 1 {
			t.Fatalf("codex Wait(not started) = %+v, want exit 1", status)
		}

		rawFile2, err := os.CreateTemp(t.TempDir(), "raw-*")
		if err != nil {
			t.Fatalf("CreateTemp(raw2): %v", err)
		}
		defer func() { _ = rawFile2.Close() }()
		stderrFile2, err := os.CreateTemp(t.TempDir(), "stderr-*")
		if err != nil {
			t.Fatalf("CreateTemp(stderr2): %v", err)
		}
		defer func() { _ = stderrFile2.Close() }()

		claude := &claudeHandle{
			Cmd:        exec.Command("sh", "-c", "exit 0"),
			RawFile:    rawFile2,
			StderrFile: stderrFile2,
			Done:       make(chan struct{}),
		}
		if status := claude.Wait(); status.ExitCode != 1 {
			t.Fatalf("claude Wait(not started) = %+v, want exit 1", status)
		}
	})

	t.Run("interrupt returns immediately for pid zero", func(t *testing.T) {
		codex := &codexHandle{Cmd: &exec.Cmd{Process: &os.Process{Pid: 0}}, Done: make(chan struct{})}
		if err := codex.Interrupt(10 * time.Millisecond); err != nil {
			t.Fatalf("codex Interrupt(pid=0): %v", err)
		}
		claude := &claudeHandle{Cmd: &exec.Cmd{Process: &os.Process{Pid: 0}}, Done: make(chan struct{})}
		if err := claude.Interrupt(10 * time.Millisecond); err != nil {
			t.Fatalf("claude Interrupt(pid=0): %v", err)
		}
	})

	t.Run("stdout readers handle ignored output and sink stop", func(t *testing.T) {
		codexRaw, err := os.CreateTemp(t.TempDir(), "codex-raw-*")
		if err != nil {
			t.Fatalf("CreateTemp(codex raw): %v", err)
		}
		defer func() { _ = codexRaw.Close() }()
		codexStderr, err := os.CreateTemp(t.TempDir(), "codex-stderr-*")
		if err != nil {
			t.Fatalf("CreateTemp(codex stderr): %v", err)
		}
		defer func() { _ = codexStderr.Close() }()

		codex := &codexHandle{RawFile: codexRaw, StderrFile: codexStderr}
		codex.Wg.Add(1)
		lines := strings.NewReader("{\"type\":\"item.updated\"}\n{\"type\":\"thread.started\",\"thread_id\":\"s\"}\n")
		count := 0
		codex.ReadStdout(lines, "run-codex", func(event ProviderEvent) error {
			count++
			return errors.New("stop")
		})
		if count != 1 {
			t.Fatalf("codex sink count = %d, want 1", count)
		}

		claudeRaw, err := os.CreateTemp(t.TempDir(), "claude-raw-*")
		if err != nil {
			t.Fatalf("CreateTemp(claude raw): %v", err)
		}
		defer func() { _ = claudeRaw.Close() }()
		claudeStderr, err := os.CreateTemp(t.TempDir(), "claude-stderr-*")
		if err != nil {
			t.Fatalf("CreateTemp(claude stderr): %v", err)
		}
		defer func() { _ = claudeStderr.Close() }()
		blocker := filepath.Join(t.TempDir(), "result-blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(blocker): %v", err)
		}
		claude := &claudeHandle{RawFile: claudeRaw, StderrFile: claudeStderr, ResultPath: filepath.Join(blocker, "result.json")}
		claude.Wg.Add(1)
		var events []ProviderEvent
		claude.ReadStdout(strings.NewReader("{\"type\":\"system\",\"subtype\":\"note\"}\n{\"type\":\"result\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}}\n"), "run-claude", func(event ProviderEvent) error {
			events = append(events, event)
			return nil
		})
		if len(events) != 2 || events[0].Type != "provider.error" || events[1].Type != "provider.turn.completed" {
			t.Fatalf("claude events = %+v, want provider.error then provider.turn.completed", events)
		}
	})
}
