package claude

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestProviderDetectBuildArgsAndParse(t *testing.T) {
	cfg := schema.Config{}
	cfg.Providers.Claude.Command = "claude"
	cfg.Providers.Claude.PermissionInspect = "dontAsk"
	cfg.Providers.Claude.PermissionMutate = "acceptEdits"
	cfg.Providers.Claude.AllowedToolsInspect = []string{"Read", "Grep"}
	cfg.Providers.Claude.AllowedToolsMutate = []string{"Read", "Edit", "Write"}

	provider := New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "auth status":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", `{"loggedIn":true}`)
		case "--help":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "--print --output-format --json-schema --permission-mode --resume --verbose --tools")
		default:
			t.Fatalf("unexpected command args: %q", key)
			return nil
		}
	})

	if provider.Name() != schema.ProviderClaude {
		t.Fatalf("Name() = %q", provider.Name())
	}
	caps, err := provider.Detect(context.Background())
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if !caps.SupportsResume || !caps.SupportsStructuredOutputSchema || !caps.SupportsJSONLStreamOutput || caps.SupportsDirectResultFile {
		t.Fatalf("caps = %+v", caps)
	}
	if got := provider.ModeArgs(schema.ModeMutate); !reflect.DeepEqual(got, []string{"--permission-mode", "acceptEdits"}) {
		t.Fatalf("ModeArgs(mutate) = %v", got)
	}
	if got := provider.ModeArgs(schema.ModeInspect); !reflect.DeepEqual(got, []string{"--permission-mode", "dontAsk", "--tools", "Read,Grep", "--allowedTools", "Read,Grep"}) {
		t.Fatalf("ModeArgs(inspect) = %v", got)
	}

	root := t.TempDir()
	schemaPath := filepath.Join(root, "schema.json")
	if err := os.WriteFile(schemaPath, []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatalf("WriteFile(schema): %v", err)
	}
	args, err := provider.BuildArgs(providerapi.RunSpec{SchemaPath: schemaPath, Mode: schema.ModeInspect, Model: "sonnet", Effort: "high"}, "session-1")
	if err != nil {
		t.Fatalf("BuildArgs(): %v", err)
	}
	wantArgs := []string{"-p", "--output-format", "stream-json", "--verbose", "--json-schema", `{"type":"object"}`, "--permission-mode", "dontAsk", "--tools", "Read,Grep", "--allowedTools", "Read,Grep", "-r", "session-1", "--model", "sonnet", "--effort", "high"}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("BuildArgs() = %v", args)
	}
	args, err = provider.BuildArgs(providerapi.RunSpec{SchemaPath: schemaPath, Mode: schema.ModeMutate}, "")
	if err != nil {
		t.Fatalf("BuildArgs(mutate): %v", err)
	}
	wantArgs = []string{"-p", "--output-format", "stream-json", "--verbose", "--json-schema", `{"type":"object"}`, "--permission-mode", "acceptEdits"}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("BuildArgs(mutate) = %v", args)
	}
	cfg.Providers.Claude.PermissionMutate = "dontAsk"
	provider = New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "auth status":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", `{"loggedIn":true}`)
		case "--help":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "--print --output-format --json-schema --permission-mode --resume --verbose --tools")
		default:
			t.Fatalf("unexpected command args: %q", key)
			return nil
		}
	})
	if got := provider.ModeArgs(schema.ModeMutate); !reflect.DeepEqual(got, []string{"--permission-mode", "dontAsk", "--tools", "Read,Edit,Write", "--allowedTools", "Read,Edit,Write"}) {
		t.Fatalf("ModeArgs(mutate dontAsk) = %v", got)
	}

	event, result, err := ParseJSONL("run", `{"type":"system","subtype":"init","session_id":"s1"}`)
	if err != nil || event == nil || event.Type != "provider.thread.started" || result != nil {
		t.Fatalf("ParseJSONL(system init) = %#v %#v %v", event, result, err)
	}
	event, result, err = ParseJSONL("run", `{"type":"assistant","session_id":"s2"}`)
	if err != nil || event == nil || event.Type != "provider.turn.started" || result != nil {
		t.Fatalf("ParseJSONL(assistant) = %#v %#v %v", event, result, err)
	}
	event, result, err = ParseJSONL("run", `{"type":"result","session_id":"s3","structured_output":{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[]}}`)
	if err != nil || event == nil || event.Type != "provider.turn.completed" || result == nil || result.TaskState != schema.TaskDone {
		t.Fatalf("ParseJSONL(result) = %#v %#v %v", event, result, err)
	}
	event, result, err = ParseJSONL("run", `{"type":"result","session_id":"s3b","structured_output":{"task_state":"done","summary_md":"human summary","evaluator_payload":"{\"decision\":\"continue\"}","next_action":"none","questions":[],"warnings":[]}}`)
	if err != nil || event == nil || event.Type != "provider.turn.completed" || result == nil || result.EvaluatorPayload != `{"decision":"continue"}` {
		t.Fatalf("ParseJSONL(result evaluator_payload) = %#v %#v %v", event, result, err)
	}
	event, result, err = ParseJSONL("run", `{"type":"result","subtype":"error","is_error":true}`)
	if err != nil || event == nil || event.Type != "provider.turn.failed" {
		t.Fatalf("ParseJSONL(result error) = %#v %#v %v", event, result, err)
	}
	event, result, err = ParseJSONL("run", `{"type":"error","session_id":"s4"}`)
	if err != nil || event == nil || event.Type != "provider.error" {
		t.Fatalf("ParseJSONL(error) = %#v %#v %v", event, result, err)
	}
	if event, result, err = ParseJSONL("run", `{"type":"system","subtype":"noop"}`); err != nil || event != nil || result != nil {
		t.Fatalf("ParseJSONL(system noop) = %#v %#v %v", event, result, err)
	}
	if result, ok := ExtractStructuredOutput(map[string]any{"result": "```json\n{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}\n```"}); !ok || result.TaskState != schema.TaskDone {
		t.Fatalf("ExtractStructuredOutput(text) = %#v %v", result, ok)
	}
	if result, ok := ExtractStructuredOutput(map[string]any{"structured_output": map[string]any{
		"task_state":        "done",
		"summary_md":        "human summary",
		"evaluator_payload": `{"decision":"continue"}`,
		"next_action":       "none",
		"questions":         []any{},
		"warnings":          []any{},
	}}); !ok || result == nil || result.EvaluatorPayload != `{"decision":"continue"}` {
		t.Fatalf("ExtractStructuredOutput(evaluator_payload) = %#v %v", result, ok)
	}
	if result, ok := ParseResultText("```json\n{\"task_state\":\"done\",\"summary_md\":\"ok\",\"artifacts\":{\"plan.md\":\"# Plan\\n\"}}\n```"); !ok || result == nil {
		t.Fatalf("ParseResultText(fallback json) = %#v %v", result, ok)
	} else {
		if result.NextAction != "none" {
			t.Fatalf("NextAction = %q, want none", result.NextAction)
		}
		if result.Questions == nil || len(result.Questions) != 0 {
			t.Fatalf("Questions = %#v, want empty slice", result.Questions)
		}
		if result.Warnings == nil || len(result.Warnings) != 0 {
			t.Fatalf("Warnings = %#v, want empty slice", result.Warnings)
		}
		if result.Artifacts["plan.md"] == "" {
			t.Fatalf("Artifacts = %#v, want plan.md", result.Artifacts)
		}
	}
	if result, ok := ParseResultText("Artifact plumbing uses `{{artifact:plan.md}}`.\n\n```json\n{\"task_state\":\"done\",\"summary_md\":\"ok\",\"artifacts\":{\"plan.md\":\"# Plan\\n\"}}\n```"); !ok || result == nil {
		t.Fatalf("ParseResultText(prose before fenced json) = %#v %v", result, ok)
	} else if result.Artifacts["plan.md"] == "" || result.NextAction != "none" {
		t.Fatalf("ParseResultText(prose before fenced json) = %#v", result)
	}
	if result, ok := ParseResultText("Plan summary\n\n--- BEGIN plan.md ---\n# Plan\n\nUse summary fallback.\n--- END plan.md ---\n"); ok || result != nil {
		t.Fatalf("ParseResultText(summary fallback) = %#v %v", result, ok)
	}
	if result, ok := ExtractStructuredOutput(map[string]any{
		"subtype": "success",
		"result":  "Plain text answer without structured output.",
	}); ok || result != nil {
		t.Fatalf("ExtractStructuredOutput(plain success) = %#v %v", result, ok)
	}
	if result, ok := ParseWorkspaceResultText("{\"task_state\":\"done\",\"summary\":\"workspace summary\",\"artifacts\":[\".orxtr/artifacts/index.html\"]}"); ok || result != nil {
		t.Fatalf("ParseWorkspaceResultText(summary alias) = %#v %v", result, ok)
	}
	if result, ok := ParseResultText("{\"task_state\":\"done\",\"summary\":\"text summary alias\",\"questions\":[],\"warnings\":[]}"); ok || result != nil {
		t.Fatalf("ParseResultText(summary alias) = %#v %v", result, ok)
	}
	if result, ok := ParseWorkspaceResultText("{\"task_state\":\"done\",\"summary_md\":\"workspace ok\",\"artifacts\":{\"plan.md\":\"# Plan\\n\"}}"); !ok || result == nil {
		t.Fatalf("ParseWorkspaceResultText(artifact map) = %#v %v", result, ok)
	} else if result.Artifacts["plan.md"] == "" {
		t.Fatalf("Artifacts = %#v, want plan.md", result.Artifacts)
	}
	if result, ok := ParseResultText("not-json"); ok || result != nil {
		t.Fatalf("ParseResultText(not-json) = %#v %v", result, ok)
	}
	if result, ok := ParseWorkspaceResultText("{\"summary\":\"missing task state\"}"); ok || result != nil {
		t.Fatalf("ParseWorkspaceResultText(invalid) = %#v %v", result, ok)
	}
}

func TestProviderDetectReportsContextEndedCommandFailuresAsRuntimeErrors(t *testing.T) {
	cfg := schema.Config{}
	cfg.Providers.Claude.Command = "claude"

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	provider := New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		switch strings.Join(args, " ") {
		case "auth status":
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

func TestProviderDetectAndBuildErrors(t *testing.T) {
	cfg := schema.Config{}
	cfg.Providers.Claude.Command = "claude"

	if _, err := New(cfg, func(string) (string, error) { return "", errors.New("missing") }, nil).Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for missing binary")
	}

	provider := New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "auth status":
			return exec.CommandContext(ctx, "sh", "-c", "exit 1")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for auth failure")
	}

	provider = New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "auth status":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "not-json")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for auth parse failure")
	}

	provider = New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "auth status":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", `{"loggedIn":false}`)
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for logged out auth")
	}

	provider = New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "auth status":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", `{"loggedIn":true}`)
		case "--help":
			return exec.CommandContext(ctx, "sh", "-c", "exit 1")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for help failure")
	}

	provider = New(cfg, func(string) (string, error) { return "/bin/claude", nil }, func(ctx context.Context, name string, args ...string) *exec.Cmd {
		key := strings.Join(args, " ")
		switch key {
		case "auth status":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", `{"loggedIn":true}`)
		case "--help":
			return exec.CommandContext(ctx, "sh", "-c", "printf '%s' \"$1\"", "sh", "--print --output-format")
		default:
			return exec.CommandContext(ctx, "sh", "-c", "exit 0")
		}
	})
	if _, err := provider.Detect(context.Background()); err == nil {
		t.Fatal("Detect() returned nil error for missing flag")
	}

	if _, err := provider.BuildArgs(providerapi.RunSpec{SchemaPath: filepath.Join(t.TempDir(), "missing.json")}, ""); err == nil {
		t.Fatal("BuildArgs() returned nil error for missing schema")
	}
	if _, _, err := ParseJSONL("run", `not-json`); err == nil {
		t.Fatal("ParseJSONL() returned nil error for invalid json")
	}
	if result, ok := ExtractStructuredOutput(map[string]any{"structured_output": "bad"}); ok || result != nil {
		t.Fatalf("ExtractStructuredOutput(bad structured_output) = %#v %v", result, ok)
	}
	if result, ok := ExtractStructuredOutput(map[string]any{"structured_output": map[string]any{
		"task_state":  "",
		"summary_md":  "",
		"next_action": "none",
	}}); ok || result != nil {
		t.Fatalf("ExtractStructuredOutput(invalid structured_output) = %#v %v", result, ok)
	}
}

func TestNewDefaultsAndParseUnknown(t *testing.T) {
	provider := New(schema.Config{}, nil, nil)
	if provider.lookPath == nil || provider.commandContext == nil {
		t.Fatalf("New(nil, nil) did not install defaults: %#v", provider)
	}

	event, result, err := ParseJSONL("run", `{"type":"unknown","session_id":"s5"}`)
	if err != nil || event != nil || result != nil {
		t.Fatalf("ParseJSONL(unknown) = %#v %#v %v", event, result, err)
	}
}
