package claude

import (
	"context"
	"path/filepath"
	"testing"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRuntimeStartAndResumeDetectFailures(t *testing.T) {
	cfg := configx.Default()
	cfg.Providers.Claude.Command = filepath.Join(t.TempDir(), "missing-claude")
	runtime := NewRuntime(cfg, providerapi.ProcessDeps{})
	spec := newClaudeRuntimeRunSpec(t, "run_claude_detect_fail", schema.ModeInspect)

	if _, err := runtime.Start(context.Background(), spec, func(schema.ProviderEvent) error { return nil }); err == nil {
		t.Fatal("Start(detect fail) error = nil, want failure")
	}
	if _, err := runtime.Resume(context.Background(), spec, "resume-session", func(schema.ProviderEvent) error { return nil }); err == nil {
		t.Fatal("Resume(detect fail) error = nil, want failure")
	}
}
