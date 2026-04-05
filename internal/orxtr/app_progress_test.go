package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	supervision "github.com/mssoftjp/orxtr/internal/supervision"
)

func TestFormatProgressLine(t *testing.T) {
	runLine := formatProgressLine(supervision.ProgressUpdate{
		Kind:                supervision.ProgressRunStarted,
		RunID:               "run_123",
		Provider:            ProviderCodex,
		Model:               "gpt-5.4",
		Mode:                ModeInspect,
		ContinueOfRunID:     "run_parent",
		AutoContinueAttempt: 1,
		AutoContinueLimit:   3,
	})
	if !strings.Contains(runLine, "starting run_123") || !strings.Contains(runLine, "provider=codex") || !strings.Contains(runLine, "auto_continue=1/3") {
		t.Fatalf("formatProgressLine(run started) = %q", runLine)
	}

	commandLine := formatProgressLine(supervision.ProgressUpdate{
		Kind:      supervision.ProgressProviderEvent,
		EventType: "provider.item.started",
		Payload: map[string]any{
			"item": map[string]any{
				"command": "go test ./...",
				"type":    "command",
			},
		},
	})
	if commandLine != "command started: go test ./..." {
		t.Fatalf("formatProgressLine(command) = %q", commandLine)
	}

	structuredResultLine := formatProgressLine(supervision.ProgressUpdate{
		Kind:      supervision.ProgressProviderEvent,
		EventType: "provider.item.completed",
		Payload: map[string]any{
			"item": map[string]any{
				"text": "{\"task_state\":\"done\",\"summary_md\":\"Done after a slightly longer provider result payload.\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[],\"artifacts\":{}}",
				"type": "message",
			},
		},
	})
	if structuredResultLine != "step finished: Done after a slightly longer provider result payload." {
		t.Fatalf("formatProgressLine(structured result) = %q", structuredResultLine)
	}

	waitingLine := formatProgressLine(supervision.ProgressUpdate{
		Kind:     supervision.ProgressWaiting,
		Provider: ProviderClaude,
		QuietFor: 3 * time.Second,
	})
	if waitingLine != "waiting for claude response... (3s quiet)" {
		t.Fatalf("formatProgressLine(waiting) = %q", waitingLine)
	}

	stalledWaitingLine := formatProgressLine(supervision.ProgressUpdate{
		Kind:         supervision.ProgressWaiting,
		Provider:     ProviderCodex,
		RuntimeState: RuntimeStalled,
		QuietFor:     91 * time.Second,
	})
	if stalledWaitingLine != "still waiting for codex response... (1m31s quiet; marked stalled)" {
		t.Fatalf("formatProgressLine(stalled waiting) = %q", stalledWaitingLine)
	}

	stalledLine := formatProgressLine(supervision.ProgressUpdate{
		Kind:         supervision.ProgressStateChanged,
		RuntimeState: RuntimeStalled,
		QuietFor:     90 * time.Second,
	})
	if !strings.Contains(stalledLine, "process still active, continuing to wait") {
		t.Fatalf("formatProgressLine(stalled) = %q", stalledLine)
	}
}

func TestRunAskShowsForegroundProgressButJSONStaysQuiet(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(workspace): %v", err)
	}

	newProvider := func() Provider {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.thread.started", SessionID: "session-1"})
				_ = sink(ProviderEvent{
					TS:   nowRFC3339(time.Now()),
					Type: "provider.item.started",
					Payload: map[string]any{
						"item": map[string]any{
							"command": "go test ./...",
							"type":    "command",
						},
					},
				})
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.turn.completed"})
				if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
					TaskState:  TaskDone,
					SummaryMD:  "done",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				}, 0o600); err != nil {
					t.Fatalf("WriteJSONAtomic(result): %v", err)
				}
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) {
				t.Fatal("unexpected Resume() call")
				return nil, nil
			},
		}
	}

	t.Run("plain output prints progress to stderr", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		app.providerFactory = func(cfg Config, name string) (Provider, error) {
			return newProvider(), nil
		}

		if code := app.runAsk(context.Background(), []string{"--mode", "inspect", "--allow-outside-git", "--model", "progress-model", "test prompt"}); code != 0 {
			t.Fatalf("runAsk(plain) code = %d, want 0", code)
		}
		text := stderr.String()
		if !strings.Contains(text, "starting ") || !strings.Contains(text, "provider=codex") || !strings.Contains(text, "session ready: session-1") || !strings.Contains(text, "command started: go test ./...") || !strings.Contains(text, "turn completed") {
			t.Fatalf("stderr progress = %q", text)
		}
	})

	t.Run("json output suppresses progress", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		app.providerFactory = func(cfg Config, name string) (Provider, error) {
			return newProvider(), nil
		}

		if code := app.runAsk(context.Background(), []string{"--json", "--mode", "inspect", "--allow-outside-git", "json prompt"}); code != 0 {
			t.Fatalf("runAsk(json) code = %d, want 0", code)
		}
		if stderr.Len() != 0 {
			t.Fatalf("stderr = %q, want empty for json foreground runs", stderr.String())
		}
		var envelope RunEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatalf("json.Unmarshal(): %v", err)
		}
		if envelope.Provider != ProviderCodex || envelope.Result == nil || envelope.Result.SummaryMD != "done" {
			t.Fatalf("json envelope = %#v", envelope)
		}
	})
}

func TestProgressReporterDoesNotAnimateOnNonTTYEvenWithForcedColor(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.applyColorMode("always")
	reporter := app.progressReporter(true)
	reporter(supervision.ProgressUpdate{
		Kind:     supervision.ProgressWaiting,
		Provider: ProviderCodex,
		QuietFor: 2 * time.Second,
	})
	if strings.Contains(stderr.String(), "\r") {
		t.Fatalf("stderr contains carriage return on non-TTY: %q", stderr.String())
	}
}
