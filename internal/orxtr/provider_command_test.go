package orxtr

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	claudecore "github.com/mssoftjp/orxtr/internal/provider/claude"
	codexcore "github.com/mssoftjp/orxtr/internal/provider/codex"
)

func TestCodexProviderStartResumeAndInterrupt(t *testing.T) {
	script := writeProviderExecutable(t, "fake-codex.sh", `#!/bin/sh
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
  env_log="${FAKE_CODEX_ENV_LOG:-}"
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
  if [ -n "$env_log" ]; then printf '%s|%s|%s|%s|%s' "${TMPDIR:-}" "${TMP:-}" "${TEMP:-}" "${GOCACHE:-}" "${GOTMPDIR:-}" >"$env_log"; fi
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

	cfg := DefaultConfig()
	cfg.Providers.Codex.Command = script

	provider := NewCodexProvider(cfg)
	if provider.Name() != ProviderCodex {
		t.Fatalf("Name() = %q, want %q", provider.Name(), ProviderCodex)
	}
	caps, err := provider.Detect(context.Background())
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if !caps.SupportsResume || !caps.SupportsApprovalFlag || !caps.SupportsResumeCD || !caps.SupportsResumeSchema || !caps.SupportsConfigOverride {
		t.Fatalf("Detect() = %+v, want all major capabilities", caps)
	}

	workspaceRoot := t.TempDir()
	startSpec := newProviderRunSpec(t, workspaceRoot, "run_codex_start", ModeInspect)
	startPromptLog := filepath.Join(t.TempDir(), "codex-start.prompt")
	startArgsLog := filepath.Join(t.TempDir(), "codex-start.args")
	startEnvLog := filepath.Join(t.TempDir(), "codex-start.env")
	t.Setenv("FAKE_CODEX_PROMPT_LOG", startPromptLog)
	t.Setenv("FAKE_CODEX_ARGS_LOG", startArgsLog)
	t.Setenv("FAKE_CODEX_ENV_LOG", startEnvLog)
	t.Setenv("FAKE_CODEX_MODE", "")
	events := make([]ProviderEvent, 0, 4)
	handle, err := provider.Start(context.Background(), startSpec, func(event ProviderEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if supervisorPID, providerPID := handle.PIDs(); supervisorPID != os.Getpid() || providerPID <= 0 {
		t.Fatalf("PIDs() = %d/%d, want current pid and child pid", supervisorPID, providerPID)
	}
	if status := handle.Wait(); status.ExitCode != 0 || status.Signal != "" {
		t.Fatalf("Wait() = %+v, want clean exit", status)
	}
	assertProviderResultSummary(t, startSpec.ResultPath, "codex read-only ")
	assertFileContains(t, startPromptLog, "prompt for run_codex_start")
	assertFileContains(t, startArgsLog, "start|read-only||never|")
	assertFileContains(t, startSpec.RawEventsPath, `"type":"thread.started"`)
	assertFileContains(t, startSpec.StderrPath, "stderr:read-only:never")
	assertFileContains(t, startEnvLog, filepath.Join(filepath.Dir(startSpec.ResultPath), "tool-env"))
	if len(events) < 3 || events[0].Type != "provider.thread.started" || events[1].Type != "provider.turn.started" || events[2].Type != "provider.turn.completed" {
		t.Fatalf("events = %#v", events)
	}

	resumeSpec := newProviderRunSpec(t, workspaceRoot, "run_codex_resume", ModeMutate)
	resumePromptLog := filepath.Join(t.TempDir(), "codex-resume.prompt")
	resumeArgsLog := filepath.Join(t.TempDir(), "codex-resume.args")
	t.Setenv("FAKE_CODEX_PROMPT_LOG", resumePromptLog)
	t.Setenv("FAKE_CODEX_ARGS_LOG", resumeArgsLog)
	resumeSpec.Model = "gpt-5-codex"
	handle, err = provider.Resume(context.Background(), resumeSpec, "resume-session", func(event ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Resume(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Resume().Wait() = %+v", status)
	}
	assertProviderResultSummary(t, resumeSpec.ResultPath, "codex  gpt-5-codex")
	assertFileContains(t, resumePromptLog, "prompt for run_codex_resume")
	assertFileContains(t, resumeArgsLog, "resume||gpt-5-codex|never|resume-session")

	interruptSpec := newProviderRunSpec(t, workspaceRoot, "run_codex_interrupt", ModeInspect)
	t.Setenv("FAKE_CODEX_MODE", "sleep")
	handle, err = provider.Start(context.Background(), interruptSpec, func(event ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Start(interrupt): %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := handle.Interrupt(200 * time.Millisecond); err != nil {
		t.Fatalf("Interrupt(): %v", err)
	}
	status := handle.Wait()
	if status.ExitCode == 0 {
		t.Fatalf("interrupt Wait() = %+v, want non-zero exit", status)
	}
}

func TestClaudeProviderStartResumeInterruptAndParsers(t *testing.T) {
	script := writeProviderExecutable(t, "fake-claude.sh", `#!/bin/sh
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

	cfg := DefaultConfig()
	cfg.Providers.Claude.Command = script

	provider := NewClaudeProvider(cfg)
	if provider.Name() != ProviderClaude {
		t.Fatalf("Name() = %q, want %q", provider.Name(), ProviderClaude)
	}
	if _, err := provider.Detect(context.Background()); err != nil {
		t.Fatalf("Detect(): %v", err)
	}

	workspaceRoot := t.TempDir()
	startSpec := newProviderRunSpec(t, workspaceRoot, "run_claude_start", ModeInspect)
	startPromptLog := filepath.Join(t.TempDir(), "claude-start.prompt")
	startArgsLog := filepath.Join(t.TempDir(), "claude-start.args")
	t.Setenv("FAKE_CLAUDE_PROMPT_LOG", startPromptLog)
	t.Setenv("FAKE_CLAUDE_ARGS_LOG", startArgsLog)
	t.Setenv("FAKE_CLAUDE_MODE", "")
	events := make([]ProviderEvent, 0, 4)
	handle, err := provider.Start(context.Background(), startSpec, func(event ProviderEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if _, providerPID := handle.PIDs(); providerPID <= 0 {
		t.Fatalf("PIDs() provider pid = %d, want > 0", providerPID)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Wait() = %+v, want clean exit", status)
	}
	assertProviderResultSummary(t, startSpec.ResultPath, "claude dontAsk ")
	assertFileContains(t, startPromptLog, "prompt for run_claude_start")
	assertFileContains(t, startArgsLog, "dontAsk|Read,Grep,Glob|Read,Grep,Glob|")
	assertFileContains(t, startSpec.RawEventsPath, `"type":"assistant"`)
	assertFileContains(t, startSpec.StderrPath, "stderr:dontAsk:Read,Grep,Glob:Read,Grep,Glob")
	if len(events) < 3 || events[0].Type != "provider.thread.started" || events[2].Type != "provider.turn.completed" {
		t.Fatalf("events = %#v", events)
	}

	resumeSpec := newProviderRunSpec(t, workspaceRoot, "run_claude_resume", ModeMutate)
	resumePromptLog := filepath.Join(t.TempDir(), "claude-resume.prompt")
	resumeArgsLog := filepath.Join(t.TempDir(), "claude-resume.args")
	t.Setenv("FAKE_CLAUDE_PROMPT_LOG", resumePromptLog)
	t.Setenv("FAKE_CLAUDE_ARGS_LOG", resumeArgsLog)
	resumeSpec.Model = "claude-opus"
	handle, err = provider.Resume(context.Background(), resumeSpec, "claude-resume-session", func(event ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Resume(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Resume().Wait() = %+v", status)
	}
	assertProviderResultSummary(t, resumeSpec.ResultPath, "claude dontAsk claude-opus")
	assertFileContains(t, resumePromptLog, "prompt for run_claude_resume")
	assertFileContains(t, resumeArgsLog, "dontAsk|Read,Grep,Glob,Edit,Write,Bash|Read,Grep,Glob,Edit,Write,Bash|claude-resume-session")

	interruptSpec := newProviderRunSpec(t, workspaceRoot, "run_claude_interrupt", ModeInspect)
	t.Setenv("FAKE_CLAUDE_MODE", "sleep")
	handle, err = provider.Start(context.Background(), interruptSpec, func(event ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Start(interrupt): %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := handle.Interrupt(200 * time.Millisecond); err != nil {
		t.Fatalf("Interrupt(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode == 0 {
		t.Fatalf("interrupt Wait() = %+v, want non-zero exit", status)
	}

	if _, err := provider.BuildArgs(RunSpec{}, ""); err == nil {
		t.Fatal("buildArgs() returned nil error for missing schema")
	}

	textResult, ok := claudecore.ParseResultText("```json\n{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}\n```")
	if !ok || textResult.TaskState != TaskDone {
		t.Fatalf("claudecore.ParseResultText() = %#v, %v", textResult, ok)
	}
	event, result, err := claudecore.ParseJSONL("run_test", `{"type":"result","session_id":"session-1","structured_output":{"task_state":"retryable_error","summary_md":"retry","next_action":"resume","questions":[],"warnings":[]}}`)
	if err != nil || event == nil || result == nil || event.Type != "provider.turn.completed" || result.TaskState != TaskRetryable {
		t.Fatalf("claudecore.ParseJSONL(result) = %#v %#v %v", event, result, err)
	}
	event, result, err = claudecore.ParseJSONL("run_test", `{"type":"result","subtype":"error","session_id":"session-2","is_error":true}`)
	if err != nil || event == nil || event.Type != "provider.turn.failed" || result != nil {
		t.Fatalf("claudecore.ParseJSONL(error result) = %#v %#v %v", event, result, err)
	}
	event, result, err = claudecore.ParseJSONL("run_test", `{"type":"error","session_id":"session-3"}`)
	if err != nil || event == nil || event.Type != "provider.error" || result != nil {
		t.Fatalf("claudecore.ParseJSONL(error) = %#v %#v %v", event, result, err)
	}
	if _, _, err := claudecore.ParseJSONL("run_test", `not-json`); err == nil {
		t.Fatal("claudecore.ParseJSONL() returned nil error for invalid json")
	}
}

func TestClaudeProviderHelperPersistsArtifacts(t *testing.T) {
	path := writeFakeClaudeScript(t, t.TempDir())

	cfg := DefaultConfig()
	cfg.Providers.Claude.Command = path

	provider := NewClaudeProvider(cfg)
	spec := newProviderRunSpec(t, t.TempDir(), "run_claude_artifacts", ModeInspect)
	t.Setenv("FAKE_CLAUDE_ARTIFACTS_JSON", `{"plan.md":"# Plan\n"}`)

	handle, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Wait() = %+v", status)
	}

	result, err := LoadAndValidateResult(spec.ResultPath)
	if err != nil {
		t.Fatalf("LoadAndValidateResult(): %v", err)
	}
	if result.Artifacts["plan.md"] != "# Plan\n" {
		t.Fatalf("result.Artifacts = %+v", result.Artifacts)
	}
}

func TestClaudeProviderHelperPersistsSummaryFallback(t *testing.T) {
	path := writeFakeClaudeScript(t, t.TempDir())

	cfg := DefaultConfig()
	cfg.Providers.Claude.Command = path

	provider := NewClaudeProvider(cfg)
	spec := newProviderRunSpec(t, t.TempDir(), "run_claude_summary", ModeInspect)
	t.Setenv("FAKE_CLAUDE_SUMMARY_MD", "Plan summary\n\n--- BEGIN plan.md ---\n# Plan\n\nUse summary fallback.\n--- END plan.md ---\n")

	handle, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil })
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if status := handle.Wait(); status.ExitCode != 0 {
		t.Fatalf("Wait() = %+v", status)
	}

	result, err := LoadAndValidateResult(spec.ResultPath)
	if err != nil {
		t.Fatalf("LoadAndValidateResult(): %v", err)
	}
	if !strings.Contains(result.SummaryMD, "--- BEGIN plan.md ---") {
		t.Fatalf("result.SummaryMD = %q", result.SummaryMD)
	}
}

func TestCodexMapEventTypes(t *testing.T) {
	tests := map[string]string{
		"thread.started": "provider.thread.started",
		"turn.started":   "provider.turn.started",
		"item.started":   "provider.item.started",
		"item.completed": "provider.item.completed",
		"turn.completed": "provider.turn.completed",
		"turn.failed":    "provider.turn.failed",
		"error":          "provider.error",
		"unknown":        "",
	}
	for raw, want := range tests {
		if got := codexcore.MapEventType(raw); got != want {
			t.Fatalf("codexcore.MapEventType(%q) = %q, want %q", raw, got, want)
		}
	}
}

func writeProviderExecutable(t *testing.T, name, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	return path
}

func newProviderRunSpec(t *testing.T, workspaceRoot, runID, mode string) RunSpec {
	t.Helper()
	runDir := filepath.Join(t.TempDir(), runID)
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(runDir): %v", err)
	}
	spec := RunSpec{
		RunID:              runID,
		WorkspaceRoot:      workspaceRoot,
		InvocationCWD:      workspaceRoot,
		CompiledPromptPath: filepath.Join(runDir, "prompt.md"),
		SchemaPath:         filepath.Join(runDir, "schema.json"),
		ResultPath:         filepath.Join(runDir, "result.json"),
		RawEventsPath:      filepath.Join(runDir, "events.jsonl"),
		StderrPath:         filepath.Join(runDir, "stderr.log"),
		Mode:               mode,
	}
	if err := os.WriteFile(spec.CompiledPromptPath, []byte("prompt for "+runID), 0o600); err != nil {
		t.Fatalf("WriteFile(prompt): %v", err)
	}
	schema := ProviderResult{TaskState: TaskDone, SummaryMD: "schema", NextAction: "none", Questions: []string{}, Warnings: []string{}}
	data, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("json.Marshal(schema): %v", err)
	}
	if err := os.WriteFile(spec.SchemaPath, data, 0o600); err != nil {
		t.Fatalf("WriteFile(schema): %v", err)
	}
	return spec
}

func assertProviderResultSummary(t *testing.T, path, want string) {
	t.Helper()
	result, err := LoadAndValidateResult(path)
	if err != nil {
		t.Fatalf("LoadAndValidateResult(%s): %v", path, err)
	}
	if result.SummaryMD != want {
		t.Fatalf("result.SummaryMD = %q, want %q", result.SummaryMD, want)
	}
}

func assertFileContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s = %q, want substring %q", path, string(data), want)
	}
}
