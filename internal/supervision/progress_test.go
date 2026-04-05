package supervision

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	live "github.com/mssoftjp/orxtr/internal/live"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestExecutePreparedRunReportsProgressUpdates(t *testing.T) {
	now := time.Date(2026, 3, 20, 1, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_progress",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_progress",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		Model:         "test-model",
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "progress-hash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	var updates []ProgressUpdate
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		HeartbeatIntervalSeconds: 1,
		StallTimeoutSeconds:      30,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					_ = sink(schema.ProviderEvent{
						TS:        schema.NowRFC3339(now),
						Type:      "provider.thread.started",
						SessionID: "session-progress",
					})
					_ = sink(schema.ProviderEvent{
						TS:   schema.NowRFC3339(now.Add(500 * time.Millisecond)),
						Type: "provider.item.started",
						Payload: map[string]any{
							"item": map[string]any{
								"command": "go test ./...",
								"type":    "command",
							},
						},
					})
					_ = sink(schema.ProviderEvent{
						TS:   schema.NowRFC3339(now.Add(time.Second)),
						Type: "provider.turn.completed",
					})
					return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected resume")
					return nil, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 1234 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return &schema.ProviderResult{TaskState: schema.TaskDone, SummaryMD: "ok", NextAction: "none"}, nil
		},
		ApplyProviderEvent: live.ApplyProviderEvent,
		MarkStalled:        live.MarkStalled,
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, "E_RESULT_INVALID", func(error) string { return "E_RESULT_INVALID" })
		},
		ChangedPaths:       live.ChangedPaths,
		CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
		WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:           func(string, any) error { return nil },
		FileExists:         func(string) bool { return false },
		Progress: func(update ProgressUpdate) {
			updates = append(updates, update)
		},
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(): %v", err)
	}
	if len(updates) < 4 {
		t.Fatalf("Progress updates = %#v, want at least run start + provider events", updates)
	}
	if updates[0].Kind != ProgressRunStarted || updates[0].Provider != schema.ProviderCodex || updates[0].Model != "test-model" {
		t.Fatalf("first progress update = %#v", updates[0])
	}
	var sawSession bool
	var sawCommand bool
	var sawTurnCompleted bool
	for _, update := range updates {
		if update.Kind == ProgressProviderEvent && update.EventType == "provider.thread.started" && update.SessionID == "session-progress" {
			sawSession = true
		}
		if update.Kind == ProgressProviderEvent && update.EventType == "provider.item.started" {
			if item, ok := update.Payload["item"].(map[string]any); ok && item["command"] == "go test ./..." {
				sawCommand = true
			}
		}
		if update.Kind == ProgressProviderEvent && update.EventType == "provider.turn.completed" {
			sawTurnCompleted = true
		}
	}
	if !sawSession || !sawCommand || !sawTurnCompleted {
		t.Fatalf("progress updates missing expected events: %#v", updates)
	}
}

func TestExecutePreparedRunReportsWaitingWhenQuiet(t *testing.T) {
	start := time.Now().UTC()
	store := openSupervisionTestStore(t, start)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_progress_wait",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:         "run_progress_wait",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(start),
		UpdatedAt:     schema.NowRFC3339(start),
		PromptHash:    "progress-wait-hash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	var updates []ProgressUpdate
	err := ExecutePreparedRun(context.Background(), store, schema.Config{
		HeartbeatIntervalSeconds: 1,
		StallTimeoutSeconds:      60,
		Context:                  schema.ContextConfig{MaxGitPaths: 10},
	}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
					return mockHandle{waitFn: func() schema.ExitStatus {
						time.Sleep(2300 * time.Millisecond)
						return schema.ExitStatus{}
					}}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					t.Fatal("unexpected resume")
					return nil, nil
				},
			}, nil
		},
		Now:                   time.Now,
		PID:                   func() int { return 1234 },
		WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
		ApplyProviderEvent:    live.ApplyProviderEvent,
		MarkStalled:           live.MarkStalled,
		FinalizeRun: func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, "E_RESULT_INVALID", func(error) string { return "E_RESULT_INVALID" })
		},
		ChangedPaths:       live.ChangedPaths,
		CaptureGitSnapshot: func(string, int) (*schema.GitSnapshot, error) { return nil, nil },
		WriteGitSnapshot:   func(string, *schema.GitSnapshot) error { return nil },
		ReadJSON:           func(string, any) error { return nil },
		FileExists:         func(string) bool { return false },
		Progress: func(update ProgressUpdate) {
			updates = append(updates, update)
		},
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(): %v", err)
	}
	waitingUpdates := make([]ProgressUpdate, 0)
	for _, update := range updates {
		if update.Kind == ProgressWaiting {
			waitingUpdates = append(waitingUpdates, update)
		}
	}
	if len(waitingUpdates) < 2 {
		t.Fatalf("Progress updates missing waiting notice: %#v", updates)
	}
	if waitingUpdates[1].QuietFor <= waitingUpdates[0].QuietFor {
		t.Fatalf("waiting quiet durations did not advance: %#v", waitingUpdates)
	}
}
