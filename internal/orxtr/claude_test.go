package orxtr

import (
	"context"
	"testing"

	claudecore "github.com/mssoftjp/orxtr/internal/provider/claude"
)

func TestClaudeModeArgsInspect(t *testing.T) {
	provider := NewClaudeProvider(DefaultConfig())
	got := provider.ModeArgs(ModeInspect)
	want := []string{"--permission-mode", "dontAsk", "--tools", "Read,Grep,Glob", "--allowedTools", "Read,Grep,Glob"}
	if len(got) != len(want) {
		t.Fatalf("modeArgs() len = %d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("modeArgs()[%d] = %q, want %q (%v)", i, got[i], want[i], got)
		}
	}
}

func TestClaudeDetectRejectsMissingBinary(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers.Claude.Command = "definitely-not-a-real-claude-binary"
	_, err := NewClaudeProvider(cfg).Detect(context.Background())
	if err == nil {
		t.Fatal("Detect() returned nil error for missing binary")
	}
}

func TestProviderFactorySupportsClaude(t *testing.T) {
	provider, err := defaultProviderFactory(DefaultConfig(), ProviderClaude)
	if err != nil {
		t.Fatalf("defaultProviderFactory() error = %v", err)
	}
	if provider.Name() != ProviderClaude {
		t.Fatalf("provider.Name() = %q, want %q", provider.Name(), ProviderClaude)
	}
}

func TestExtractClaudeStructuredOutput(t *testing.T) {
	result, ok := claudecore.ExtractStructuredOutput(map[string]any{
		"structured_output": map[string]any{
			"task_state":  TaskDone,
			"summary_md":  "ok",
			"next_action": "none",
			"questions":   []any{},
			"warnings":    []any{},
		},
	})
	if !ok {
		t.Fatal("claudecore.ExtractStructuredOutput() = not ok, want ok")
	}
	if result.TaskState != TaskDone || result.SummaryMD != "ok" || result.NextAction != "none" {
		t.Fatalf("claudecore.ExtractStructuredOutput() = %+v", result)
	}
}
