package codex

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
	script := writeRuntimeExecutable(t, "fake-codex.sh", `#!/bin/sh
set -eu

if [ "${1:-}" = "login" ] && [ "${2:-}" = "status" ]; then
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "--help" ]; then
  printf '%s\n' '--json --output-schema --output-last-message --sandbox --skip-git-repo-check --ask-for-approval --config resume'
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "resume" ] && [ "${3:-}" = "--help" ]; then
  printf '%s\n' '--cd --output-schema'
  exit 0
fi
if [ "${1:-}" = "exec" ]; then
  mode=start
  shift
  if [ "${1:-}" = "resume" ]; then
    mode=resume
    shift
  fi
  result_path=
  prompt_log="${FAKE_CODEX_PROMPT_LOG:-}"
  args_log="${FAKE_CODEX_ARGS_LOG:-}"
  sandbox=
  model=
  approval=
  session=
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --json|--skip-git-repo-check)
        shift
        ;;
      --output-schema|--output-last-message|--sandbox|--cd|--ask-for-approval|--config|--model)
        if [ "$1" = "--output-last-message" ]; then result_path="$2"; fi
        if [ "$1" = "--sandbox" ]; then sandbox="$2"; fi
        if [ "$1" = "--ask-for-approval" ]; then approval="$2"; fi
        if [ "$1" = "--model" ]; then model="$2"; fi
        shift 2
        ;;
      -)
        shift
        break
        ;;
      *)
        session="$1"
        shift
        ;;
    esac
  done
  prompt=$(cat)
  if [ -n "$prompt_log" ]; then printf '%s' "$prompt" >"$prompt_log"; fi
  if [ -n "$args_log" ]; then printf '%s|%s|%s|%s|%s' "$mode" "$sandbox" "$model" "$approval" "$session" >"$args_log"; fi
  if [ "${FAKE_CODEX_MODE:-}" = "sleep" ]; then
    trap 'exit 130' INT TERM
    while :; do sleep 1; done
  fi
  printf 'stderr:%s:%s\n' "$sandbox" "$approval" >&2
  thread_id=start-session
  if [ "$mode" = "resume" ]; then thread_id=resume-session; fi
  printf '{"type":"thread.started","thread_id":"%s","timestamp":"2026-03-17T00:00:00Z"}\n' "$thread_id"
  printf '{"type":"turn.started","timestamp":"2026-03-17T00:00:01Z"}\n'
  printf '{"type":"turn.completed","timestamp":"2026-03-17T00:00:02Z"}\n'
  printf '{"task_state":"done","summary_md":"codex %s %s","next_action":"none","questions":[],"warnings":[]}\n' "$sandbox" "$model" >"$result_path"
  exit 0
fi
exit 1
`)

	cfg := configx.Default()
	cfg.Providers.Codex.Command = script

	runtime := NewRuntime(cfg, providerapi.ProcessDeps{
		ExecLookPath:       exec.LookPath,
		ExecCommandContext: exec.CommandContext,
		ExecCmdWait:        func(cmd *exec.Cmd) error { return cmd.Wait() },
	})
	if runtime.Name() != schema.ProviderCodex {
		t.Fatalf("Name() = %q", runtime.Name())
	}
	caps, err := runtime.Detect(context.Background())
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if !caps.SupportsResume || !caps.SupportsApprovalFlag || !caps.SupportsResumeCD || !caps.SupportsResumeSchema || !caps.SupportsConfigOverride {
		t.Fatalf("caps = %+v", caps)
	}
	if runtime.SandboxForMode(schema.ModeMutate) != cfg.Providers.Codex.SandboxMutate {
		t.Fatalf("SandboxForMode(mutate) mismatch")
	}
	if len(runtime.BaseConfigArgs(caps)) == 0 {
		t.Fatal("BaseConfigArgs(caps) returned empty")
	}

	startSpec := newRuntimeRunSpec(t, "run_codex_start", schema.ModeInspect)
	startPromptLog := filepath.Join(t.TempDir(), "codex-start.prompt")
	startArgsLog := filepath.Join(t.TempDir(), "codex-start.args")
	t.Setenv("FAKE_CODEX_PROMPT_LOG", startPromptLog)
	t.Setenv("FAKE_CODEX_ARGS_LOG", startArgsLog)
	t.Setenv("FAKE_CODEX_MODE", "")
	events := make([]schema.ProviderEvent, 0, 4)
	handle, err := runtime.Start(context.Background(), startSpec, func(event schema.ProviderEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if parent, child := handle.PIDs(); parent != os.Getpid() || child <= 0 {
		t.Fatalf("PIDs() = %d/%d", parent, child)
	}
	if status := handle.Wait(); status.ExitCode != 0 || status.Signal != "" {
		t.Fatalf("Wait() = %+v", status)
	}
	assertResultSummary(t, startSpec.ResultPath, "codex read-only ")
	assertFileContainsRuntime(t, startPromptLog, "prompt for run_codex_start")
	assertFileContainsRuntime(t, startArgsLog, "start|read-only||never|")
	assertFileContainsRuntime(t, startSpec.RawEventsPath, `"type":"thread.started"`)
	assertFileContainsRuntime(t, startSpec.StderrPath, "stderr:read-only:never")
	if len(events) < 3 || events[0].Type != "provider.thread.started" || events[2].Type != "provider.turn.completed" {
		t.Fatalf("events = %#v", events)
	}

	resumeSpec := newRuntimeRunSpec(t, "run_codex_resume", schema.ModeMutate)
	resumePromptLog := filepath.Join(t.TempDir(), "codex-resume.prompt")
	resumeArgsLog := filepath.Join(t.TempDir(), "codex-resume.args")
	t.Setenv("FAKE_CODEX_PROMPT_LOG", resumePromptLog)
	t.Setenv("FAKE_CODEX_ARGS_LOG", resumeArgsLog)
	resumeSpec.Model = "gpt-5-codex"
	handle, err = runtime.Resume(context.Background(), resumeSpec, "resume-session", func(schema.ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Resume(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Resume().Wait() = %+v", status)
	}
	assertResultSummary(t, resumeSpec.ResultPath, "codex  gpt-5-codex")
	assertFileContainsRuntime(t, resumePromptLog, "prompt for run_codex_resume")
	assertFileContainsRuntime(t, resumeArgsLog, "resume||gpt-5-codex|never|resume-session")

	interruptSpec := newRuntimeRunSpec(t, "run_codex_interrupt", schema.ModeInspect)
	t.Setenv("FAKE_CODEX_MODE", "sleep")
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

func writeRuntimeExecutable(t *testing.T, name, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	return path
}

func newRuntimeRunSpec(t *testing.T, runID, mode string) providerapi.RunSpec {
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

func assertResultSummary(t *testing.T, path, want string) {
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

func assertFileContainsRuntime(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s = %q, want substring %q", path, string(data), want)
	}
}
