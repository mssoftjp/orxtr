package claude

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRuntimeStartResumeAndInterrupt(t *testing.T) {
	script := writeRuntimeExecutable(t, "fake-claude.sh", `#!/bin/sh
set -eu

if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
prompt_log="${FAKE_CLAUDE_PROMPT_LOG:-}"
args_log="${FAKE_CLAUDE_ARGS_LOG:-}"
mode=
tools=
allowed=
model=
resume=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -p|--verbose)
      shift
      ;;
    --output-format|--json-schema|--permission-mode|--tools|--allowedTools|--model|-r)
      if [ "$1" = "--permission-mode" ]; then mode="$2"; fi
      if [ "$1" = "--tools" ]; then tools="$2"; fi
      if [ "$1" = "--allowedTools" ]; then allowed="$2"; fi
      if [ "$1" = "--model" ]; then model="$2"; fi
      if [ "$1" = "-r" ]; then resume="$2"; fi
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
prompt=$(cat)
if [ -n "$prompt_log" ]; then printf '%s' "$prompt" >"$prompt_log"; fi
if [ -n "$args_log" ]; then printf '%s|%s|%s|%s' "$mode" "$tools" "$allowed" "$resume" >"$args_log"; fi
if [ "${FAKE_CLAUDE_MODE:-}" = "sleep" ]; then
  trap 'exit 130' INT TERM
  while :; do sleep 1; done
fi
printf 'stderr:%s:%s:%s\n' "$mode" "$tools" "$allowed" >&2
printf '%s\n' '{"type":"system","subtype":"init","session_id":"claude-session"}'
printf '%s\n' '{"type":"assistant","session_id":"claude-session"}'
printf '{"type":"result","session_id":"claude-session","structured_output":{"task_state":"done","summary_md":"claude %s %s","next_action":"none","questions":[],"warnings":[]}}\n' "$mode" "$model"
exit 0
`)

	cfg := configx.Default()
	cfg.Providers.Claude.Command = script

	runtime := NewRuntime(cfg, providerapi.ProcessDeps{
		ExecLookPath:       exec.LookPath,
		ExecCommandContext: exec.CommandContext,
		ExecCmdWait:        func(cmd *exec.Cmd) error { return cmd.Wait() },
		WriteJSONAtomic:    providerapi.DefaultWriteJSONAtomic,
	})
	if runtime.Name() != schema.ProviderClaude {
		t.Fatalf("Name() = %q", runtime.Name())
	}
	if _, err := runtime.Detect(context.Background()); err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if args, err := runtime.BuildArgs(newClaudeRuntimeRunSpec(t, "build", schema.ModeInspect), ""); err != nil || len(args) == 0 {
		t.Fatalf("BuildArgs() = %v %v", args, err)
	}
	if got := runtime.ModeArgs(schema.ModeInspect); len(got) == 0 {
		t.Fatalf("ModeArgs(inspect) = %v", got)
	}

	startSpec := newClaudeRuntimeRunSpec(t, "run_claude_start", schema.ModeInspect)
	startPromptLog := filepath.Join(t.TempDir(), "claude-start.prompt")
	startArgsLog := filepath.Join(t.TempDir(), "claude-start.args")
	t.Setenv("FAKE_CLAUDE_PROMPT_LOG", startPromptLog)
	t.Setenv("FAKE_CLAUDE_ARGS_LOG", startArgsLog)
	t.Setenv("FAKE_CLAUDE_MODE", "")
	events := make([]schema.ProviderEvent, 0, 4)
	handle, err := runtime.Start(context.Background(), startSpec, func(event schema.ProviderEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if _, providerPID := handle.PIDs(); providerPID <= 0 {
		t.Fatalf("PIDs() provider pid = %d", providerPID)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Wait() = %+v", status)
	}
	assertClaudeResultSummary(t, startSpec.ResultPath, "claude dontAsk ")
	assertClaudeFileContains(t, startPromptLog, "prompt for run_claude_start")
	assertClaudeFileContains(t, startArgsLog, "dontAsk|Read,Grep,Glob|Read,Grep,Glob|")
	assertClaudeFileContains(t, startSpec.RawEventsPath, `"type":"assistant"`)
	assertClaudeFileContains(t, startSpec.StderrPath, "stderr:dontAsk:Read,Grep,Glob:Read,Grep,Glob")
	if len(events) < 3 || events[0].Type != "provider.thread.started" || events[2].Type != "provider.turn.completed" {
		t.Fatalf("events = %#v", events)
	}

	resumeSpec := newClaudeRuntimeRunSpec(t, "run_claude_resume", schema.ModeMutate)
	resumePromptLog := filepath.Join(t.TempDir(), "claude-resume.prompt")
	resumeArgsLog := filepath.Join(t.TempDir(), "claude-resume.args")
	t.Setenv("FAKE_CLAUDE_PROMPT_LOG", resumePromptLog)
	t.Setenv("FAKE_CLAUDE_ARGS_LOG", resumeArgsLog)
	resumeSpec.Model = "claude-opus"
	handle, err = runtime.Resume(context.Background(), resumeSpec, "claude-resume-session", func(schema.ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Resume(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Resume().Wait() = %+v", status)
	}
	assertClaudeResultSummary(t, resumeSpec.ResultPath, "claude dontAsk claude-opus")
	assertClaudeFileContains(t, resumePromptLog, "prompt for run_claude_resume")
	assertClaudeFileContains(t, resumeArgsLog, "dontAsk|Read,Grep,Glob,Edit,Write,Bash|Read,Grep,Glob,Edit,Write,Bash|claude-resume-session")

	interruptSpec := newClaudeRuntimeRunSpec(t, "run_claude_interrupt", schema.ModeInspect)
	t.Setenv("FAKE_CLAUDE_MODE", "sleep")
	handle, err = runtime.Start(context.Background(), interruptSpec, func(schema.ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Start(interrupt): %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := handle.Interrupt(200 * time.Millisecond); err != nil {
		t.Fatalf("Interrupt(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode == 0 {
		t.Fatalf("interrupt Wait() = %+v, want non-zero", status)
	}
}

func TestRuntimePreflight(t *testing.T) {
	t.Run("success uses haiku", func(t *testing.T) {
		argsLog := filepath.Join(t.TempDir(), "claude-preflight.args")
		script := writeRuntimeExecutable(t, "fake-claude-preflight.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
args_log="${FAKE_CLAUDE_PREFLIGHT_ARGS_LOG:-}"
while [ "$#" -gt 0 ]; do
  case "$1" in
    --model)
      printf '%s\n' "$1 $2" >"$args_log"
      shift 2
      ;;
    --output-format|--json-schema|--permission-mode|--tools|--allowedTools|-r|--effort)
      shift 2
      ;;
    -p|--verbose)
      shift
      ;;
    *)
      shift
      ;;
  esac
done
cat >/dev/null
printf '%s\n' '{"type":"assistant","session_id":"claude-session"}'
printf '%s\n' '{"type":"result","session_id":"claude-session","structured_output":{"task_state":"done","summary_md":"claude preflight ok","next_action":"none","questions":[],"warnings":[]}}'
`)
		cfg := configx.Default()
		cfg.Providers.Claude.Command = script
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})
		t.Setenv("FAKE_CLAUDE_PREFLIGHT_ARGS_LOG", argsLog)
		if err := runtime.Preflight(context.Background()); err != nil {
			t.Fatalf("Preflight() = %v, want nil", err)
		}
		assertClaudeFileContains(t, argsLog, "--model "+deepPreflightModel)
	})

	t.Run("model unavailable", func(t *testing.T) {
		script := writeRuntimeExecutable(t, "fake-claude-preflight-model.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
cat >/dev/null
printf '%s\n' 'model "haiku" is not allowed by availableModels' >&2
exit 1
`)
		cfg := configx.Default()
		cfg.Providers.Claude.Command = script
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})
		err := runtime.Preflight(context.Background())
		if err == nil || !strings.Contains(err.Error(), "haiku") {
			t.Fatalf("Preflight() error = %v, want model hint", err)
		}
	})

	t.Run("rate limit", func(t *testing.T) {
		script := writeRuntimeExecutable(t, "fake-claude-preflight-rate-limit.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
cat >/dev/null
printf '%s\n' 'HTTP 429 too many requests' >&2
exit 1
`)
		cfg := configx.Default()
		cfg.Providers.Claude.Command = script
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})
		err := runtime.Preflight(context.Background())
		if err == nil || !strings.Contains(err.Error(), "rate limit") {
			t.Fatalf("Preflight() error = %v, want rate-limit detail", err)
		}
	})

	t.Run("auth failure", func(t *testing.T) {
		script := writeRuntimeExecutable(t, "fake-claude-preflight-auth.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
cat >/dev/null
printf '%s\n' 'please sign in again' >&2
exit 1
`)
		cfg := configx.Default()
		cfg.Providers.Claude.Command = script
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})
		err := runtime.Preflight(context.Background())
		if err == nil || !strings.Contains(err.Error(), "claude login") {
			t.Fatalf("Preflight() error = %v, want auth hint", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		script := writeRuntimeExecutable(t, "fake-claude-preflight-timeout.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
cat >/dev/null
trap 'exit 130' INT TERM
while :; do sleep 1; done
`)
		cfg := configx.Default()
		cfg.Providers.Claude.Command = script
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		started := time.Now()
		err := runtime.Preflight(ctx)
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("Preflight() error = %v, want timeout detail", err)
		}
		if elapsed := time.Since(started); elapsed > 5*time.Second {
			t.Fatalf("Preflight() elapsed = %v, want prompt shutdown after timeout", elapsed)
		}
	})

	t.Run("ready event exits early even if process hangs", func(t *testing.T) {
		script := writeRuntimeExecutable(t, "fake-claude-preflight-ready-hang.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'
  exit 0
fi
cat >/dev/null
printf '%s\n' '{"type":"assistant","session_id":"claude-session"}'
trap 'exit 130' INT TERM
while :; do sleep 1; done
`)
		cfg := configx.Default()
		cfg.Providers.Claude.Command = script
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})
		started := time.Now()
		if err := runtime.Preflight(context.Background()); err != nil {
			t.Fatalf("Preflight() = %v, want nil", err)
		}
		if elapsed := time.Since(started); elapsed > 5*time.Second {
			t.Fatalf("Preflight() elapsed = %v, want early ready exit", elapsed)
		}
	})
}

func writeRuntimeExecutable(t *testing.T, name, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	return path
}

func newClaudeRuntimeRunSpec(t *testing.T, runID, mode string) providerapi.RunSpec {
	t.Helper()
	root := filepath.Join(t.TempDir(), runID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("MkdirAll(%s): %v", root, err)
	}
	spec := providerapi.RunSpec{
		RunID:              runID,
		WorkspaceRoot:      root,
		InvocationCWD:      root,
		CompiledPromptPath: filepath.Join(root, "prompt.md"),
		SchemaPath:         filepath.Join(root, "schema.json"),
		ResultPath:         filepath.Join(root, "result.json"),
		RawEventsPath:      filepath.Join(root, "events.jsonl"),
		StderrPath:         filepath.Join(root, "stderr.log"),
		Mode:               mode,
	}
	if err := os.WriteFile(spec.CompiledPromptPath, []byte("prompt for "+runID), 0o600); err != nil {
		t.Fatalf("WriteFile(prompt): %v", err)
	}
	if err := os.WriteFile(spec.SchemaPath, []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatalf("WriteFile(schema): %v", err)
	}
	return spec
}

func assertClaudeResultSummary(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	var result schema.ProviderResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if result.SummaryMD != want {
		t.Fatalf("SummaryMD = %q, want %q", result.SummaryMD, want)
	}
}

func assertClaudeFileContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s = %q, want substring %q", path, string(data), want)
	}
}
