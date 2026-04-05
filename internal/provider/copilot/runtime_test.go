package copilot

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
	"github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRuntimeStartResumeInterruptAndRecovery(t *testing.T) {
	script := writeExecutable(t, "fake-copilot-runtime.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '-p --output-format --resume --allow-all-tools --no-ask-user --no-custom-instructions --available-tools --excluded-tools --add-dir'
  exit 0
fi
prompt=
resume=
model=
effort=
args_log="${FAKE_COPILOT_ARGS_LOG:-}"
while [ "$#" -gt 0 ]; do
  case "$1" in
    -p) prompt="$2"; shift 2 ;;
    --output-format|--add-dir|--excluded-tools|--model|--reasoning-effort) if [ "$1" = "--model" ]; then model="$2"; fi; if [ "$1" = "--reasoning-effort" ]; then effort="$2"; fi; shift 2 ;;
    --resume=*) resume="${1#--resume=}"; shift ;;
    --allow-all-tools|--no-ask-user|--no-custom-instructions) shift ;;
    *) shift ;;
  esac
done
if [ "$prompt" = "Reply with READY." ]; then
  exit 0
fi
if [ -n "$args_log" ]; then printf '%s|%s|%s' "$resume" "$model" "$effort" >"$args_log"; fi
if [ "${FAKE_COPILOT_MODE:-}" = "sleep" ]; then
  trap 'exit 130' INT TERM
  while :; do sleep 1; done
fi
printf '%s\n' '{"type":"thread.started","session_id":"cp-thread"}'
printf '%s\n' '{"type":"turn.started","session_id":"cp-thread"}'
printf '%s\n' '{"type":"result","session_id":"cp-thread","structured_output":{"task_state":"done","summary_md":"copilot ok","next_action":"none","questions":[],"warnings":[]}}'
printf 'stderr\n' >&2
exit 0
`)
	cfg := configx.Default()
	cfg.Providers.Copilot.Command = script
	runtime := NewRuntime(cfg, providerapi.ProcessDeps{
		ExecLookPath:       exec.LookPath,
		ExecCommandContext: exec.CommandContext,
		ExecCmdWait:        func(cmd *exec.Cmd) error { return cmd.Wait() },
		WriteJSONAtomic:    providerapi.DefaultWriteJSONAtomic,
	})
	if _, err := runtime.Detect(context.Background()); err != nil {
		t.Fatalf("Detect(): %v", err)
	}

	spec := newRunSpec(t, "run_copilot_start", schema.ModeInspect)
	argsLog := filepath.Join(t.TempDir(), "start.args")
	t.Setenv("FAKE_COPILOT_MODE", "")
	t.Setenv("FAKE_COPILOT_ARGS_LOG", argsLog)
	var events []schema.ProviderEvent
	handle, err := runtime.Start(context.Background(), spec, func(event schema.ProviderEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Wait() = %+v", status)
	}
	assertSummary(t, spec.ResultPath, "copilot ok")
	assertContains(t, spec.StderrPath, "stderr")
	assertContains(t, spec.RawEventsPath, `"type":"result"`)
	if len(events) < 3 || events[0].SessionID != "cp-thread" || events[2].Type != "provider.turn.completed" {
		t.Fatalf("events = %#v", events)
	}

	resumeSpec := newRunSpec(t, "run_copilot_resume", schema.ModeMutate)
	resumeSpec.Model = "gpt-5"
	resumeSpec.Effort = "high"
	t.Setenv("FAKE_COPILOT_ARGS_LOG", argsLog)
	handle, err = runtime.Resume(context.Background(), resumeSpec, "resume-1", func(schema.ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Resume(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Resume().Wait() = %+v", status)
	}
	assertContains(t, argsLog, "resume-1|gpt-5|high")

	interruptSpec := newRunSpec(t, "run_copilot_interrupt", schema.ModeInspect)
	t.Setenv("FAKE_COPILOT_MODE", "sleep")
	handle, err = runtime.Start(context.Background(), interruptSpec, func(schema.ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Start(interrupt): %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := handle.Interrupt(200 * time.Millisecond); err != nil {
		t.Fatalf("Interrupt(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode == 0 {
		t.Fatalf("interrupt Wait() = %+v", status)
	}
}

func TestRuntimeRecoversResultFromRawEvents(t *testing.T) {
	root := t.TempDir()
	rawPath := filepath.Join(root, "events.jsonl")
	if err := os.WriteFile(rawPath, []byte(`{"type":"result","structured_output":{"task_state":"done","summary_md":"recovered","next_action":"none","questions":[],"warnings":[]}}`+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(raw): %v", err)
	}
	rawFile, err := os.OpenFile(rawPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(raw): %v", err)
	}
	handle := &Handle{
		RawFile:         rawFile,
		ResultPath:      filepath.Join(root, "result.json"),
		WriteJSONAtomic: providerapi.DefaultWriteJSONAtomic,
	}
	handle.ensureResultPersisted()
	_ = rawFile.Close()
	assertSummary(t, handle.ResultPath, "recovered")
	assertContains(t, handle.ResultPath, "Recovered Copilot structured result")
}

func TestRuntimePreflightUsesInternalCheapModel(t *testing.T) {
	argsLog := filepath.Join(t.TempDir(), "args.log")
	script := writeExecutable(t, "fake-copilot-preflight.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '-p --output-format --resume --allow-all-tools --no-ask-user --no-custom-instructions --available-tools --excluded-tools --add-dir --model'
  exit 0
fi
printf '%s\n' "$*" > "`+argsLog+`"
exit 0
`)
	cfg := configx.Default()
	cfg.Providers.Copilot.Command = script
	cfg.Providers.Copilot.Model = "gpt-5.4"
	runtime := NewRuntime(cfg, providerapi.ProcessDeps{
		ExecLookPath:       exec.LookPath,
		ExecCommandContext: exec.CommandContext,
	})
	if err := runtime.Preflight(context.Background()); err != nil {
		t.Fatalf("Preflight(): %v", err)
	}
	argsData, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("ReadFile(args.log): %v", err)
	}
	if !strings.Contains(string(argsData), "--model gpt-5-mini") {
		t.Fatalf("preflight args = %q, want internal cheap model", string(argsData))
	}
	if strings.Contains(string(argsData), "--model gpt-5.4") {
		t.Fatalf("preflight args = %q, should not use configured runtime model", string(argsData))
	}
}

func newRunSpec(t *testing.T, runID, mode string) providerapi.RunSpec {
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

func assertSummary(t *testing.T, path, want string) {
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

func assertContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s = %q, want substring %q", path, string(data), want)
	}
}
