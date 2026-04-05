package codex

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestProviderDetectAndArgs(t *testing.T) {
	cfg := schema.Config{}
	cfg.Providers.Codex.Command = "codex"
	cfg.Providers.Codex.Approval = "never"
	cfg.Providers.Codex.SandboxInspect = "read-only"
	cfg.Providers.Codex.SandboxMutate = "workspace-write"

	provider := New(cfg, func(string) (string, error) { return "/bin/codex", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "login status":
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		case "exec --help":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "--json --output-schema --output-last-message --sandbox --skip-git-repo-check --ask-for-approval --config resume")
		case "exec resume --help":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "--cd --output-schema")
		default:
			t.Fatalf("unexpected command args: %q", key)
			return nil
		}
	})

	if provider.Name() != schema.ProviderCodex {
		t.Fatalf("Name() = %q", provider.Name())
	}
	caps, err := provider.Detect(context.Background())
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if !caps.SupportsResume || !caps.SupportsApprovalFlag || !caps.SupportsConfigOverride || !caps.SupportsResumeCD || !caps.SupportsResumeSchema || !caps.SupportsDirectResultFile || !caps.SupportsStructuredOutputSchema || !caps.SupportsJSONLStreamOutput {
		t.Fatalf("caps = %+v", caps)
	}
	if got := provider.SandboxForMode(schema.ModeMutate); got != "workspace-write" {
		t.Fatalf("SandboxForMode(mutate) = %q", got)
	}
	if got := provider.SandboxForMode(schema.ModeInspect); got != "read-only" {
		t.Fatalf("SandboxForMode(inspect) = %q", got)
	}
	if got := provider.BaseConfigArgs(schema.Capabilities{}); got != nil {
		t.Fatalf("BaseConfigArgs(no config) = %v", got)
	}

	spec := providerapi.RunSpec{
		WorkspaceRoot:   "/tmp/work",
		SchemaPath:      "/tmp/schema.json",
		ResultPath:      "/tmp/result.json",
		Mode:            schema.ModeMutate,
		AllowOutsideGit: true,
		Model:           "gpt-test",
		Effort:          "xhigh",
	}
	startArgs := provider.BuildStartArgs(spec, caps)
	wantStart := []string{"exec", "--json", "--output-schema", "/tmp/schema.json", "--output-last-message", "/tmp/result.json", "--sandbox", "workspace-write", "--cd", "/tmp/work", "--config", "suppress_unstable_features_warning=true", "--ask-for-approval", "never", "--model", "gpt-test", "--config", `model_reasoning_effort="xhigh"`, "--skip-git-repo-check", "-"}
	if !reflect.DeepEqual(startArgs, wantStart) {
		t.Fatalf("BuildStartArgs() = %v", startArgs)
	}
	resumeArgs := provider.BuildResumeArgs(spec, caps, "session-1")
	wantResume := []string{"exec", "resume", "--json", "--output-last-message", "/tmp/result.json", "--config", "suppress_unstable_features_warning=true", "--output-schema", "/tmp/schema.json", "--ask-for-approval", "never", "--cd", "/tmp/work", "--model", "gpt-test", "--config", `model_reasoning_effort="xhigh"`, "--skip-git-repo-check", "session-1", "-"}
	if !reflect.DeepEqual(resumeArgs, wantResume) {
		t.Fatalf("BuildResumeArgs() = %v", resumeArgs)
	}
}

func TestProviderDetectReportsContextEndedCommandFailuresAsRuntimeErrors(t *testing.T) {
	cfg := schema.Config{}
	cfg.Providers.Codex.Command = "codex"

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	provider := New(cfg, func(string) (string, error) { return "/bin/codex", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		switch strings.Join(args, " ") {
		case "login status":
			return exec.CommandContext(ctx, "sh", "-c", "sleep 1")
		default:
			t.Fatalf("unexpected command args: %q", strings.Join(args, " "))
			return nil
		}
	})
	_, err := provider.Detect(ctx)
	if err == nil {
		t.Fatal("Detect() returned nil error for canceled context")
	}
	if errs.Code(err) != errs.CodeProviderRuntime {
		t.Fatalf("Detect() code = %q, want %q", errs.Code(err), errs.CodeProviderRuntime)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Detect() error = %v, want context canceled", err)
	}
}

func TestProviderDetectErrorsAndParse(t *testing.T) {
	cfg := schema.Config{}
	cfg.Providers.Codex.Command = "codex"

	if _, err := New(cfg, func(string) (string, error) { return "", errors.New("missing") }, nil).Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for missing binary")
	}

	provider := New(cfg, func(string) (string, error) { return "/bin/codex", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "login status":
			return exec.CommandContext(ctx, "sh", "-c", "exit 1")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for login failure")
	}

	provider = New(cfg, func(string) (string, error) { return "/bin/codex", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "login status":
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		case "exec --help":
			return exec.CommandContext(ctx, "sh", "-c", "exit 1")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for help failure")
	}

	provider = New(cfg, func(string) (string, error) { return "/bin/codex", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "login status":
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		case "exec --help":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "--json --output-schema")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for missing flag")
	}

	provider = New(cfg, func(string) (string, error) { return "/bin/codex", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "login status":
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		case "exec --help":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "--json --output-schema --output-last-message --sandbox --skip-git-repo-check")
		case "exec resume --help":
			return exec.CommandContext(ctx, "sh", "-c", "exit 1")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for missing resume support")
	}

	event, status := ParseJSONL("run", `{"type":"thread.started","thread":{"id":"thread-nested"}}`)
	if status != ParseOK || event.SessionID != "thread-nested" {
		t.Fatalf("ParseJSONL(thread nested) = %#v %v", event, status)
	}
	if _, status := ParseJSONL("run", `{"type":"item.updated"}`); status != ParseIgnored {
		t.Fatalf("ParseJSONL(ignored) status = %v", status)
	}
	if _, status := ParseJSONL("run", `not-json`); status != ParseInvalid {
		t.Fatalf("ParseJSONL(invalid) status = %v", status)
	}
	if result, ok := ParseResultText("```json\n{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}\n```"); !ok || result == nil || result.TaskState != schema.TaskDone {
		t.Fatalf("ParseResultText(code fence) = %#v %v", result, ok)
	}
	if result, ok := ParseResultText("```json\n{\"task_state\":\"done\",\"summary_md\":\"human summary\",\"evaluator_payload\":\"{\\\"decision\\\":\\\"continue\\\"}\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}\n```"); !ok || result == nil {
		t.Fatalf("ParseResultText(evaluator_payload) = %#v %v", result, ok)
	} else if result.EvaluatorPayload != `{"decision":"continue"}` {
		t.Fatalf("ParseResultText(evaluator_payload) = %#v", result)
	}
	if result, ok := ParseResultText("{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[],\"artifacts\":{\"plan.md\":\"# Plan\\n\",\"files_created_or_updated:[\":\"invalid\"}}"); !ok || result == nil {
		t.Fatalf("ParseResultText(artifacts) = %#v %v", result, ok)
	} else if len(result.Artifacts) != 1 || result.Artifacts["plan.md"] == "" {
		t.Fatalf("ParseResultText(artifacts) = %#v", result)
	}
	if result, ok := ParseResultText("{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[],\"artifacts\":{\"parallel_worktree_operations_visibility.md\":\"/tmp/parallel_worktree_operations_visibility.md\",\"focused_verification\":[\"go test ./internal/orxtr\"]}}"); !ok || result == nil {
		t.Fatalf("ParseResultText(mixed artifact values) = %#v %v", result, ok)
	} else if len(result.Artifacts) != 1 || result.Artifacts["parallel_worktree_operations_visibility.md"] == "" {
		t.Fatalf("ParseResultText(mixed artifact values) = %#v", result)
	}
	if result, ok := ExtractAgentMessageResult(map[string]any{
		"item": map[string]any{
			"type": "agent_message",
			"text": "{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}",
		},
	}); !ok || result == nil || result.SummaryMD != "ok" {
		t.Fatalf("ExtractAgentMessageResult() = %#v %v", result, ok)
	}
	if result, ok := ExtractAgentMessageResult(map[string]any{
		"item": map[string]any{
			"type": "agent_message",
			"text": "{\"task_state\":\"done\",\"summary_md\":\"human summary\",\"evaluator_payload\":\"{\\\"decision\\\":\\\"continue\\\"}\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}",
		},
	}); !ok || result == nil || result.EvaluatorPayload != `{"decision":"continue"}` {
		t.Fatalf("ExtractAgentMessageResult(evaluator_payload) = %#v %v", result, ok)
	}
	if got := MapEventType("turn.failed"); got != "provider.turn.failed" {
		t.Fatalf("MapEventType(turn.failed) = %q", got)
	}
	if got := MapEventType("unknown"); got != "" {
		t.Fatalf("MapEventType(unknown) = %q", got)
	}
}

func TestNewDefaultsAndParseCoverage(t *testing.T) {
	provider := New(schema.Config{}, nil, nil)
	if provider.lookPath == nil || provider.commandContext == nil {
		t.Fatalf("New(nil, nil) did not install defaults: %#v", provider)
	}

	event, status := ParseJSONL("run", `{"type":"thread.started","thread_id":"thread-direct","timestamp":"2026-03-18T00:00:00Z"}`)
	if status != ParseOK || event.SessionID != "thread-direct" || event.TS != "2026-03-18T00:00:00Z" {
		t.Fatalf("ParseJSONL(thread direct) = %#v %v", event, status)
	}

	cases := map[string]string{
		"thread.started":  "provider.thread.started",
		"turn.started":    "provider.turn.started",
		"item.started":    "provider.item.started",
		"item.completed":  "provider.item.completed",
		"turn.completed":  "provider.turn.completed",
		"turn.failed":     "provider.turn.failed",
		"error":           "provider.error",
		"unexpected.type": "",
	}
	for raw, want := range cases {
		if got := MapEventType(raw); got != want {
			t.Fatalf("MapEventType(%q) = %q, want %q", raw, got, want)
		}
	}
}
