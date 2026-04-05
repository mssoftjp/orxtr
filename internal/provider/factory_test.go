package provider

import (
	"os"
	"testing"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestNewRuntime(t *testing.T) {
	for _, providerName := range []string{schema.ProviderCodex, schema.ProviderClaude} {
		runtime, err := NewRuntime(schema.Config{}, providerName, providerapi.ProcessDeps{})
		if err != nil {
			t.Fatalf("NewRuntime(%q): %v", providerName, err)
		}
		if runtime == nil {
			t.Fatalf("NewRuntime(%q) returned nil runtime", providerName)
		}
	}
	if _, err := NewRuntime(schema.Config{}, "unknown", providerapi.ProcessDeps{}); errs.Code(err) != errs.CodeProviderNotFound {
		t.Fatalf("NewRuntime(unknown) code = %q", errs.Code(err))
	}
}

func TestNewRuntimeCopilotOptIn(t *testing.T) {
	if os.Getenv("ORXTR_TEST_COPILOT") != "1" {
		t.Skip("set ORXTR_TEST_COPILOT=1 to exercise Copilot-specific runtime tests")
	}
	runtime, err := NewRuntime(schema.Config{}, schema.ProviderCopilot, providerapi.ProcessDeps{})
	if err != nil {
		t.Fatalf("NewRuntime(%q): %v", schema.ProviderCopilot, err)
	}
	if runtime == nil {
		t.Fatalf("NewRuntime(%q) returned nil runtime", schema.ProviderCopilot)
	}
}

func TestRegistryConfigHelpers(t *testing.T) {
	cfg := schema.Config{
		ExecutionPolicy: schema.ExecutionPolicy{AllowOutsideGit: true},
		Providers: schema.Providers{
			Codex:   schema.CodexProviderConfig{Command: "codex-bin", Model: "codex-model", Effort: "xhigh"},
			Claude:  schema.ClaudeProviderConfig{Command: "claude-bin", Model: "claude-model", Effort: "max"},
			Copilot: schema.CopilotProviderConfig{Command: "copilot-bin", Model: "copilot-model", Effort: "high"},
		},
	}
	if got := Command(cfg, schema.ProviderCopilot); got != "copilot-bin" {
		t.Fatalf("Command(copilot) = %q", got)
	}
	if got := DefaultModel(cfg, schema.ProviderClaude); got != "claude-model" {
		t.Fatalf("DefaultModel(claude) = %q", got)
	}
	if got := DefaultEffort(cfg, schema.ProviderClaude); got != "max" {
		t.Fatalf("DefaultEffort(claude) = %q", got)
	}
	if got := AllowOutsideGit(cfg); !got {
		t.Fatal("AllowOutsideGit() = false")
	}
	if SupportsSessions(schema.ProviderClaude) {
		t.Fatal("SupportsSessions(claude) = true")
	}
	if !SupportsSessions(schema.ProviderCodex) {
		t.Fatal("SupportsSessions(codex) = false")
	}
}

func TestTransientProviderHelpers(t *testing.T) {
	if got := ExtractProviderErrorCode(schema.ProviderClaude, map[string]any{
		"error": map[string]any{
			"error_type": "overloaded_error",
		},
	}); got != "overloaded_error" {
		t.Fatalf("ExtractProviderErrorCode(claude) = %q", got)
	}
	if !IsTransientProviderError(schema.ProviderClaude, "overloaded_error", "provider overloaded") {
		t.Fatal("IsTransientProviderError(claude overloaded_error) = false")
	}
	if !IsTransientProviderError(schema.ProviderCodex, "server_error", "request failed") {
		t.Fatal("IsTransientProviderError(codex server_error) = false")
	}
	if IsTransientProviderError(schema.ProviderCodex, "invalid_request_error", "network timeout while parsing request") {
		t.Fatal("specific non-transient provider code should not fall back to generic text retry")
	}
	if IsTransientProviderError(schema.ProviderCodex, "", errs.CodeConfigInvalid+" provider command unavailable") {
		t.Fatal("known non-transient orxtr error code should not be classified as transient")
	}
	if IsTransientProviderError(schema.ProviderCodex, "", "permission denied") {
		t.Fatal("non-transient generic message was classified as transient")
	}
}
