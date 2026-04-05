package orxtr

import (
	"context"
	"testing"

	codexcore "github.com/mssoftjp/orxtr/internal/provider/codex"
)

func TestCodexBaseConfigArgs(t *testing.T) {
	provider := NewCodexProvider(DefaultConfig())
	got := provider.BaseConfigArgs(Capabilities{SupportsConfigOverride: true})
	if len(got) != 2 || got[0] != "--config" || got[1] != "suppress_unstable_features_warning=true" {
		t.Fatalf("baseConfigArgs() = %v", got)
	}
	if got := provider.BaseConfigArgs(Capabilities{}); len(got) != 0 {
		t.Fatalf("baseConfigArgs() without support = %v, want empty", got)
	}
}

func TestProviderFactoryRejectsUnknownProvider(t *testing.T) {
	_, err := defaultProviderFactory(DefaultConfig(), "unknown")
	if err == nil {
		t.Fatal("defaultProviderFactory() returned nil error for unknown provider")
	}
}

func TestCodexDetectRejectsMissingBinary(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers.Codex.Command = "definitely-not-a-real-codex-binary"
	_, err := NewCodexProvider(cfg).Detect(context.Background())
	if err == nil {
		t.Fatal("Detect() returned nil error for missing binary")
	}
}

func TestParseCodexJSONLIgnoresUnknownEventTypes(t *testing.T) {
	event, status := codexcore.ParseJSONL("run_test", `{"type":"item.updated","item":{"id":"item_0"}}`)
	if status != codexcore.ParseIgnored {
		t.Fatalf("codexcore.ParseJSONL() status = %v, want ignored", status)
	}
	if event.Type != "" {
		t.Fatalf("codexcore.ParseJSONL() event.Type = %q, want empty", event.Type)
	}
}

func TestParseCodexJSONLReturnsStructuredEvent(t *testing.T) {
	event, status := codexcore.ParseJSONL("run_test", `{"type":"thread.started","thread_id":"thread-123","timestamp":"2026-03-17T00:00:00Z"}`)
	if status != codexcore.ParseOK {
		t.Fatalf("codexcore.ParseJSONL() status = %v, want ok", status)
	}
	if event.Type != "provider.thread.started" {
		t.Fatalf("event.Type = %q, want provider.thread.started", event.Type)
	}
	if event.SessionID != "thread-123" {
		t.Fatalf("event.SessionID = %q, want thread-123", event.SessionID)
	}
}

func TestParseCodexJSONLMarksInvalidJSON(t *testing.T) {
	if _, status := codexcore.ParseJSONL("run_test", `not-json`); status != codexcore.ParseInvalid {
		t.Fatalf("codexcore.ParseJSONL() status = %v, want invalid", status)
	}
}
