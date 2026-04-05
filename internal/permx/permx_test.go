package permx_test

import (
	"reflect"
	"testing"

	"github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/permx"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestDefaultCapabilitiesForMode(t *testing.T) {
	if got := permx.DefaultCapabilitiesForMode(schema.ModeInspect); !reflect.DeepEqual(got, []schema.PermissionCapability{schema.PermCapRead}) {
		t.Fatalf("inspect capabilities = %#v", got)
	}
	if got := permx.DefaultCapabilitiesForMode(schema.ModeMutate); !reflect.DeepEqual(got, []schema.PermissionCapability{schema.PermCapRead, schema.PermCapFileEdit, schema.PermCapShell}) {
		t.Fatalf("mutate capabilities = %#v", got)
	}
}

func TestClaudeAllowedToolsForCapabilities(t *testing.T) {
	got := permx.ClaudeAllowedToolsForCapabilities([]schema.PermissionCapability{
		schema.PermCapRead,
		schema.PermCapFileEdit,
		schema.PermCapShell,
	})
	want := []string{"Read", "Grep", "Glob", "Edit", "Write", "Bash"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ClaudeAllowedToolsForCapabilities() = %#v, want %#v", got, want)
	}
}

func TestClaudePermissionEvaluationUsesExplicitEmptyTools(t *testing.T) {
	cfg := configx.Default()
	cfg.Providers.Claude.PermissionMutate = "dontAsk"
	cfg.Providers.Claude.AllowedToolsMutateConfigured = true
	cfg.Providers.Claude.AllowedToolsMutate = nil

	got := permx.ClaudePermissionEvaluation(cfg, schema.ModeMutate)
	if got.Status != schema.PermissionEvaluationKnown {
		t.Fatalf("Status = %q, want known", got.Status)
	}
	if got.AllowedToolsSource != schema.AllowedToolsSourceEmptyExplicit {
		t.Fatalf("AllowedToolsSource = %q, want %q", got.AllowedToolsSource, schema.AllowedToolsSourceEmptyExplicit)
	}
	if len(got.EffectiveAllowedTools) != 0 {
		t.Fatalf("EffectiveAllowedTools = %#v, want empty", got.EffectiveAllowedTools)
	}
	if len(got.EffectiveCapabilities) != 0 {
		t.Fatalf("EffectiveCapabilities = %#v, want empty", got.EffectiveCapabilities)
	}
}

func TestClaudePermissionEvaluationUsesConfiguredOverride(t *testing.T) {
	cfg := configx.Default()
	cfg.Providers.Claude.PermissionMutate = "dontAsk"
	cfg.Providers.Claude.AllowedToolsMutateConfigured = true
	cfg.Providers.Claude.AllowedToolsMutate = []string{"Read", "Edit"}

	got := permx.ClaudePermissionEvaluation(cfg, schema.ModeMutate)
	if got.AllowedToolsSource != schema.AllowedToolsSourceConfig {
		t.Fatalf("AllowedToolsSource = %q, want %q", got.AllowedToolsSource, schema.AllowedToolsSourceConfig)
	}
	if !reflect.DeepEqual(got.EffectiveAllowedTools, []string{"Read", "Edit"}) {
		t.Fatalf("EffectiveAllowedTools = %#v", got.EffectiveAllowedTools)
	}
	if !reflect.DeepEqual(got.EffectiveCapabilities, []schema.PermissionCapability{schema.PermCapRead, schema.PermCapFileEdit}) {
		t.Fatalf("EffectiveCapabilities = %#v", got.EffectiveCapabilities)
	}
}

func TestClaudePermissionEvaluationMarksNonDontAskAsUnknown(t *testing.T) {
	cfg := configx.Default()
	cfg.Providers.Claude.PermissionMutate = "plan"

	got := permx.ClaudePermissionEvaluation(cfg, schema.ModeMutate)
	if got.Status != schema.PermissionEvaluationUnknown {
		t.Fatalf("Status = %q, want unknown", got.Status)
	}
	if got.PermissionMode != "plan" {
		t.Fatalf("PermissionMode = %q, want plan", got.PermissionMode)
	}
}
