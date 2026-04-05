package codex

import (
	"os"
	"path/filepath"
	"testing"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestReadObservedSettingsForRunSelectsMatchingTurnContext(t *testing.T) {
	sessionPath := filepath.Join(t.TempDir(), "session.jsonl")
	data := "" +
		"{\"timestamp\":\"2026-03-22T12:00:00Z\",\"type\":\"turn_context\",\"payload\":{\"model\":\"gpt-5.4\",\"effort\":\"medium\"}}\n" +
		"{\"timestamp\":\"2026-03-22T12:10:00Z\",\"type\":\"turn_context\",\"payload\":{\"model\":\"gpt-5.4-mini\",\"effort\":\"xhigh\"}}\n"
	if err := os.WriteFile(sessionPath, []byte(data), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	settings, err := ReadObservedSettingsForRun(sessionPath, &schema.RunRecord{
		StartedAt: "2026-03-22T12:09:55Z",
		EndedAt:   "2026-03-22T12:10:05Z",
	})
	if err != nil {
		t.Fatalf("ReadObservedSettingsForRun(): %v", err)
	}
	if settings.Model != "gpt-5.4-mini" || settings.Effort != "xhigh" {
		t.Fatalf("settings = %+v, want gpt-5.4-mini/xhigh", settings)
	}
}

func TestReadObservedSettingsForRunUsesCollaborationModeFallback(t *testing.T) {
	sessionPath := filepath.Join(t.TempDir(), "session.jsonl")
	data := "" +
		"{\"timestamp\":\"2026-03-22T12:45:05.759Z\",\"type\":\"turn_context\",\"payload\":{\"collaboration_mode\":{\"settings\":{\"model\":\"gpt-5.4-mini\",\"reasoning_effort\":\"xhigh\"}}}}\n"
	if err := os.WriteFile(sessionPath, []byte(data), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	settings, err := ReadObservedSettingsForRun(sessionPath, &schema.RunRecord{
		CreatedAt: "2026-03-22T12:45:04Z",
	})
	if err != nil {
		t.Fatalf("ReadObservedSettingsForRun(): %v", err)
	}
	if settings.Model != "gpt-5.4-mini" || settings.Effort != "xhigh" {
		t.Fatalf("settings = %+v, want gpt-5.4-mini/xhigh", settings)
	}
}
