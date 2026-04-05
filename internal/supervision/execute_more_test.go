package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	live "github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type stallRecoveryAssessorFunc func(context.Context, evaluator.StallRecoveryInput) (*evaluator.StallRecoveryCallResult, error)

func (f stallRecoveryAssessorFunc) StallRecovery(ctx context.Context, input evaluator.StallRecoveryInput) (*evaluator.StallRecoveryCallResult, error) {
	return f(ctx, input)
}

type failOnEventTypeWriter struct {
	failType  string
	failAfter int
	seen      int
}

func (w *failOnEventTypeWriter) Write(_ context.Context, event any) error {
	providerEvent, ok := event.(schema.ProviderEvent)
	if !ok {
		return nil
	}
	if providerEvent.Type != w.failType {
		return nil
	}
	w.seen++
	if w.seen >= w.failAfter {
		return errors.New("event failed")
	}
	return nil
}

func (w *failOnEventTypeWriter) Flush() error { return nil }
func (w *failOnEventTypeWriter) Close() error { return nil }

var _ eventlog.Writer = (*failOnEventTypeWriter)(nil)

func TestExecutePreparedRunAdditionalLifecycleBranches(t *testing.T) {
	newRun := func(runID string, root string, now time.Time) *schema.RunRecord {
		return &schema.RunRecord{
			RunID:         runID,
			WorkspaceID:   "ws_" + runID,
			WorkspaceRoot: root,
			InvocationCWD: root,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    runID,
		}
	}

	newStoreWithWriter := func(t *testing.T, now time.Time, writer eventlog.Writer) *storepkg.Store {
		t.Helper()
		return openSupervisionTestStoreWithDepsAtRoot(t, t.TempDir(), now, func(deps *storepkg.Dependencies) {
			deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer { return writer }
		})
	}

	baseFinalize := func(now time.Time) func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {
		return func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, "E_RESULT_INVALID", func(error) string { return "E_RESULT_INVALID" })
			run.UpdatedAt = schema.NowRFC3339(now)
			run.EndedAt = run.UpdatedAt
		}
	}

	t.Run("provider start receives run effort", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 13, 55, 0, 0, time.UTC)
		store := newStoreWithWriter(t, now, &failOnEventTypeWriter{})
		defer func() { _ = store.Close() }()

		run := newRun("run_effort_forwarding", filepath.Join(t.TempDir(), "workspace"), now)
		run.Effort = "medium"
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		gotEffort := ""
		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						gotEffort = spec.Effort
						_ = os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[]}`), 0o600)
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.turn.completed"})
						return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:             func() time.Time { return now },
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(path string) (*schema.ProviderResult, error) {
				var result schema.ProviderResult
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(data, &result); err != nil {
					return nil, err
				}
				return &result, nil
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun:        baseFinalize(now),
			ChangedPaths:       live.ChangedPaths,
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(path string) bool { _, err := os.Stat(path); return err == nil },
		})
		if err != nil {
			t.Fatalf("ExecutePreparedRun(): %v", err)
		}
		if gotEffort != "medium" {
			t.Fatalf("provider spec effort = %q, want medium", gotEffort)
		}
	})

	t.Run("starting transition append failure stops before provider start", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 14, 0, 0, 0, time.UTC)
		store := newStoreWithWriter(t, now, &failOnEventTypeWriter{failType: "runtime.state.changed", failAfter: 1})
		defer func() { _ = store.Close() }()

		run := newRun("run_start_transition_fail", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider should not start when initial transition append fails")
						return nil, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider resume should not start when initial transition append fails")
						return nil, nil
					},
				}, nil
			},
			Now:                   func() time.Time { return now },
			PID:                   func() int { return 999 },
			WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
			ApplyProviderEvent:    live.ApplyProviderEvent,
			MarkStalled:           live.MarkStalled,
			FinalizeRun:           baseFinalize(now),
			ChangedPaths:          live.ChangedPaths,
			ReadJSON:              func(string, any) error { return nil },
			FileExists:            func(string) bool { return false },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(initial transition fail) error = nil, want failure")
		}
	})

	t.Run("upsert failure before provider start surfaces", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 14, 5, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := newRun("run_start_upsert_fail", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}
		runJSONPath := rundir.RunJSONPath(store.RunDir(run.WorkspaceID, run.RunID))
		if err := os.Remove(runJSONPath); err != nil {
			t.Fatalf("Remove(run.json): %v", err)
		}
		if err := os.MkdirAll(runJSONPath, 0o700); err != nil {
			t.Fatalf("MkdirAll(run.json blocker): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider should not start when initial upsert fails")
						return nil, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						t.Fatal("provider resume should not start when initial upsert fails")
						return nil, nil
					},
				}, nil
			},
			Now:                   func() time.Time { return now },
			PID:                   func() int { return 999 },
			WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
			ApplyProviderEvent:    live.ApplyProviderEvent,
			MarkStalled:           live.MarkStalled,
			FinalizeRun:           baseFinalize(now),
			ChangedPaths:          live.ChangedPaths,
			ReadJSON:              func(string, any) error { return nil },
			FileExists:            func(string) bool { return false },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(initial upsert fail) error = nil, want failure")
		}
	})

	t.Run("provider transition append failure surfaces from event sink", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 14, 10, 0, 0, time.UTC)
		store := newStoreWithWriter(t, now, &failOnEventTypeWriter{failType: "runtime.state.changed", failAfter: 2})
		defer func() { _ = store.Close() }()

		run := newRun("run_provider_transition_fail", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(_ providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						err := sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.turn.started"})
						if err == nil {
							t.Fatal("sink should fail when provider transition event append fails")
							return nil, errors.New("expected sink failure")
						}
						return nil, err
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:                   func() time.Time { return now },
			PID:                   func() int { return 999 },
			WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
			ApplyProviderEvent:    live.ApplyProviderEvent,
			MarkStalled:           live.MarkStalled,
			FinalizeRun:           baseFinalize(now),
			ChangedPaths:          live.ChangedPaths,
			ReadJSON:              func(string, any) error { return nil },
			FileExists:            func(string) bool { return false },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(provider transition append fail) error = nil, want failure")
		}
	})

	t.Run("upsert after provider start failure surfaces", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 14, 15, 0, 0, time.UTC)
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := newRun("run_post_start_upsert_fail", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}
		runJSONPath := rundir.RunJSONPath(store.RunDir(run.WorkspaceID, run.RunID))

		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
						if err := os.Remove(runJSONPath); err != nil {
							t.Fatalf("Remove(run.json): %v", err)
						}
						if err := os.MkdirAll(runJSONPath, 0o700); err != nil {
							t.Fatalf("MkdirAll(run.json blocker): %v", err)
						}
						return mockHandle{waitFn: func() schema.ExitStatus {
							t.Fatal("Wait should not be called when post-start upsert fails")
							return schema.ExitStatus{}
						}}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:                   func() time.Time { return now },
			PID:                   func() int { return 999 },
			WriteFileAtomic:       func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) { return nil, nil },
			ApplyProviderEvent:    live.ApplyProviderEvent,
			MarkStalled:           live.MarkStalled,
			FinalizeRun:           baseFinalize(now),
			ChangedPaths:          live.ChangedPaths,
			ReadJSON:              func(string, any) error { return nil },
			FileExists:            func(string) bool { return false },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(post-start upsert fail) error = nil, want failure")
		}
	})

	t.Run("heartbeat can mark run stalled and recover before completion", func(t *testing.T) {
		now := time.Now()
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := newRun("run_heartbeat_transitions", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{
			HeartbeatIntervalSeconds: 1,
			StallTimeoutSeconds:      1,
		}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(time.Now()), Type: "provider.turn.started"})
						go func() {
							time.Sleep(2200 * time.Millisecond)
							_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(time.Now()), Type: "provider.item.completed"})
							time.Sleep(100 * time.Millisecond)
							_ = os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"recovered","next_action":"none","questions":[],"warnings":[]}`), 0o600)
							_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(time.Now()), Type: "provider.turn.completed"})
						}()
						return mockHandle{waitFn: func() schema.ExitStatus {
							time.Sleep(2600 * time.Millisecond)
							return schema.ExitStatus{}
						}}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:             time.Now,
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(path string) (*schema.ProviderResult, error) {
				var result schema.ProviderResult
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(data, &result); err != nil {
					return nil, err
				}
				return &result, nil
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun:        baseFinalize(time.Now()),
			ChangedPaths:       live.ChangedPaths,
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(path string) bool { _, err := os.Stat(path); return err == nil },
		})
		if err != nil {
			t.Fatalf("ExecutePreparedRun(): %v", err)
		}

		events, err := os.ReadFile(store.PathsForRun(run).NormalizedEvent)
		if err != nil {
			t.Fatalf("ReadFile(events): %v", err)
		}
		text := string(events)
		if !strings.Contains(text, `"from":"running","to":"stalled"`) {
			t.Fatalf("events missing running->stalled transition: %s", text)
		}
		if !strings.Contains(text, `"from":"stalled","to":"running"`) {
			t.Fatalf("events missing stalled->running transition: %s", text)
		}
	})

	t.Run("heartbeat triggers stall recovery assessment and interrupt", func(t *testing.T) {
		now := time.Now()
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := newRun("run_stall_recovery_live", filepath.Join(t.TempDir(), "workspace"), now)
		run.ProviderSessionID = "stall-session"
		run.PhaseName = "stall_probe"
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		interruptRequested := make(chan struct{}, 1)
		waitReleased := make(chan struct{})
		err := ExecutePreparedRun(context.Background(), store, schema.Config{
			HeartbeatIntervalSeconds:  1,
			StallTimeoutSeconds:       1,
			StallRecoveryGraceSeconds: 0,
			Evaluator: schema.EvaluatorConfig{
				Enabled:       true,
				StallRecovery: schema.EvaluatorToggle{Enabled: true},
			},
		}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(time.Now()), Type: "provider.turn.started", SessionID: "stall-session"})
						return mockHandle{
							interruptFn: func(time.Duration) error {
								select {
								case interruptRequested <- struct{}{}:
								default:
								}
								close(waitReleased)
								return nil
							},
							waitFn: func() schema.ExitStatus {
								<-waitReleased
								return schema.ExitStatus{ExitCode: 130}
							},
						}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:             time.Now,
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
				return nil, os.ErrNotExist
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun:        baseFinalize(time.Now()),
			ChangedPaths:       live.ChangedPaths,
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(path string) bool { _, err := os.Stat(path); return err == nil },
			NewStallRecoveryAssessor: func(schema.Config) (StallRecoveryAssessor, error) {
				return stallRecoveryAssessorFunc(func(context.Context, evaluator.StallRecoveryInput) (*evaluator.StallRecoveryCallResult, error) {
					return &evaluator.StallRecoveryCallResult{
						Assessment: &evaluator.StallRecoveryResult{
							Action:     "continue",
							Diagnosis:  "provider went quiet and should be interrupted",
							Confidence: 0.93,
						},
					}, nil
				}), nil
			},
			LoadMissionSnapshot: func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error) {
				return &schema.Mission{Goal: "recover stalled runs autonomously"}, nil
			},
			AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
				return mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, d)
			},
		})
		if err != nil {
			t.Fatalf("ExecutePreparedRun(): %v", err)
		}

		select {
		case <-interruptRequested:
		default:
			t.Fatal("stall recovery did not request interrupt")
		}

		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			t.Fatalf("GetRun(): %v", err)
		}
		if current.RuntimeState != schema.RuntimeInterrupted || current.TaskState != schema.TaskRetryable {
			t.Fatalf("run state = %s/%s, want interrupted/retryable_error", current.RuntimeState, current.TaskState)
		}
		if current.RecoveryClass != "stall_continue" {
			t.Fatalf("RecoveryClass = %q, want stall_continue", current.RecoveryClass)
		}
		decisions, err := os.ReadFile(store.PathsForRun(current).DecisionsJSONL)
		if err != nil {
			t.Fatalf("ReadFile(decisions): %v", err)
		}
		if !strings.Contains(string(decisions), `"type":"stall_recovery_assessment"`) || !strings.Contains(string(decisions), `"response":"continue"`) {
			t.Fatalf("decisions missing stall recovery assessment: %s", decisions)
		}
	})

	t.Run("heartbeat leaves quiet run alone when stall recovery evaluator is disabled", func(t *testing.T) {
		now := time.Now()
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := newRun("run_stall_disabled_wait", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		interruptRequested := make(chan struct{}, 1)
		done := make(chan struct{})
		err := ExecutePreparedRun(context.Background(), store, schema.Config{
			HeartbeatIntervalSeconds:  1,
			StallTimeoutSeconds:       1,
			StallRecoveryGraceSeconds: 0,
			Evaluator: schema.EvaluatorConfig{
				Enabled:       false,
				StallRecovery: schema.EvaluatorToggle{Enabled: false},
			},
		}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(time.Now()), Type: "provider.turn.started", SessionID: "stall-disabled-session"})
						go func() {
							time.Sleep(2500 * time.Millisecond)
							_ = os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"finished after a quiet long-running step","next_action":"none","questions":[],"warnings":[]}`), 0o600)
							_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(time.Now()), Type: "provider.turn.completed", SessionID: "stall-disabled-session"})
							close(done)
						}()
						return mockHandle{
							interruptFn: func(time.Duration) error {
								select {
								case interruptRequested <- struct{}{}:
								default:
								}
								return nil
							},
							waitFn: func() schema.ExitStatus {
								<-done
								return schema.ExitStatus{}
							},
						}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:             time.Now,
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(path string) (*schema.ProviderResult, error) {
				var result schema.ProviderResult
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(data, &result); err != nil {
					return nil, err
				}
				return &result, nil
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun:        baseFinalize(time.Now()),
			ChangedPaths:       live.ChangedPaths,
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(path string) bool { _, err := os.Stat(path); return err == nil },
		})
		if err != nil {
			t.Fatalf("ExecutePreparedRun(): %v", err)
		}

		select {
		case <-interruptRequested:
			t.Fatal("quiet run was interrupted even though stall recovery evaluator is disabled")
		default:
		}

		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			t.Fatalf("GetRun(): %v", err)
		}
		if current.RuntimeState != schema.RuntimeCompleted || current.TaskState != schema.TaskDone {
			t.Fatalf("run state = %s/%s, want completed/done", current.RuntimeState, current.TaskState)
		}
	})

	t.Run("final task transition append failure surfaces", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 14, 25, 0, 0, time.UTC)
		store := newStoreWithWriter(t, now, &failOnEventTypeWriter{failType: "task.state.changed", failAfter: 1})
		defer func() { _ = store.Close() }()

		run := newRun("run_finalize_transition_fail", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"ok","next_action":"none","questions":[],"warnings":[]}`), 0o600)
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.turn.completed"})
						return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:             func() time.Time { return now },
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(path string) (*schema.ProviderResult, error) {
				var result schema.ProviderResult
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(data, &result); err != nil {
					return nil, err
				}
				return &result, nil
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun:        baseFinalize(now),
			ChangedPaths:       live.ChangedPaths,
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(path string) bool { _, err := os.Stat(path); return err == nil },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(final task transition fail) error = nil, want failure")
		}
	})

	t.Run("run completed append failure surfaces", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 14, 30, 0, 0, time.UTC)
		store := newStoreWithWriter(t, now, &failOnEventTypeWriter{failType: "run.completed", failAfter: 1})
		defer func() { _ = store.Close() }()

		run := newRun("run_completed_append_fail", filepath.Join(t.TempDir(), "workspace"), now)
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		err := ExecutePreparedRun(context.Background(), store, schema.Config{}, run, ExecuteDeps{
			ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
				return &mockProvider{
					startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
						_ = os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"ok","next_action":"none","questions":[],"warnings":[]}`), 0o600)
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.turn.completed"})
						return mockHandle{waitFn: func() schema.ExitStatus { return schema.ExitStatus{} }}, nil
					},
					resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
						return nil, nil
					},
				}, nil
			},
			Now:             func() time.Time { return now },
			PID:             func() int { return 999 },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
			LoadAndValidateResult: func(path string) (*schema.ProviderResult, error) {
				var result schema.ProviderResult
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(data, &result); err != nil {
					return nil, err
				}
				return &result, nil
			},
			ApplyProviderEvent: live.ApplyProviderEvent,
			MarkStalled:        live.MarkStalled,
			FinalizeRun:        baseFinalize(now),
			ChangedPaths:       live.ChangedPaths,
			ReadJSON:           func(string, any) error { return nil },
			FileExists:         func(path string) bool { _, err := os.Stat(path); return err == nil },
		})
		if err == nil {
			t.Fatal("ExecutePreparedRun(run.completed append fail) error = nil, want failure")
		}
	})
}

func TestExecutePreparedRunInlineInterventionAccumulatesDeniedEventsAcrossFallback(t *testing.T) {
	now := time.Date(2026, 3, 20, 9, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	baseFinalize := func(now time.Time) func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool) {
		return func(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
			live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, "E_RESULT_INVALID", func(error) string { return "E_RESULT_INVALID" })
			run.UpdatedAt = schema.NowRFC3339(now)
			run.EndedAt = run.UpdatedAt
		}
	}

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	run := &schema.RunRecord{
		RunID:         "run_inline_denial_accumulates",
		WorkspaceID:   "ws_inline_denial_accumulates",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionRunID:  "mr_inline_denial_accumulates",
		PhaseIndex:    0,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "inline-denial-accumulates",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
	if err := store.UpsertMissionRun(context.Background(), &schema.MissionRun{
		MissionRunID: run.MissionRunID,
		WorkspaceID:  run.WorkspaceID,
		Status:       schema.MissionRunRunning,
		Phases: []schema.PhaseStatus{
			{Name: "implement"},
		},
	}); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	interruptRequested := make(chan struct{}, 1)
	waitReleased := make(chan struct{})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := ExecutePreparedRun(ctx, store, schema.Config{}, run, ExecuteDeps{
		ProviderFor: func(schema.Config, string) (providerapi.Provider, error) {
			return &mockProvider{
				startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					go func() {
						time.Sleep(20 * time.Millisecond)
						_ = sink(schema.ProviderEvent{TS: schema.NowRFC3339(now), Type: "provider.turn.started", SessionID: "inline-denials"})
						_ = sink(schema.ProviderEvent{
							TS:        schema.NowRFC3339(now.Add(100 * time.Millisecond)),
							Type:      "provider.item.completed",
							SessionID: "inline-denials",
							Payload: map[string]any{
								"tool_name": "Edit",
								"is_error":  true,
								"error":     "tool use denied by policy",
							},
						})
						_ = sink(schema.ProviderEvent{
							TS:        schema.NowRFC3339(now.Add(200 * time.Millisecond)),
							Type:      "provider.message.delta",
							SessionID: "inline-denials",
							Payload: map[string]any{
								"text": "thinking through a fallback path",
							},
						})
						_ = sink(schema.ProviderEvent{
							TS:        schema.NowRFC3339(now.Add(300 * time.Millisecond)),
							Type:      "provider.turn.started",
							SessionID: "inline-denials",
							Payload: map[string]any{
								"tool_name": "Write",
								"is_error":  true,
								"error":     "tool use denied by policy",
							},
						})
					}()
					return mockHandle{
						interruptFn: func(time.Duration) error {
							select {
							case interruptRequested <- struct{}{}:
							default:
							}
							close(waitReleased)
							return nil
						},
						waitFn: func() schema.ExitStatus {
							<-waitReleased
							return schema.ExitStatus{ExitCode: 130}
						},
					}, nil
				},
				resumeFn: func(providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
					return nil, nil
				},
			}, nil
		},
		Now:             func() time.Time { return now },
		PID:             func() int { return 999 },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error { return os.WriteFile(path, data, perm) },
		LoadAndValidateResult: func(string) (*schema.ProviderResult, error) {
			return nil, os.ErrNotExist
		},
		ApplyProviderEvent: live.ApplyProviderEvent,
		MarkStalled:        live.MarkStalled,
		FinalizeRun:        baseFinalize(now),
		ChangedPaths:       live.ChangedPaths,
		ReadJSON:           func(string, any) error { return nil },
		FileExists:         func(path string) bool { _, err := os.Stat(path); return err == nil },
		LoadMissionSnapshot: func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{
				Phases: []schema.Phase{
					{
						Name:     "implement",
						Mode:     schema.ModeMutate,
						Requires: []schema.PermissionCapability{schema.PermCapFileEdit},
					},
				},
			}, nil
		},
		AppendDecision: func(store *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			return mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, d)
		},
	})
	if err != nil {
		t.Fatalf("ExecutePreparedRun(): %v", err)
	}

	select {
	case <-interruptRequested:
	default:
		t.Fatal("inline intervention did not request interrupt")
	}

	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if current.RuntimeState != schema.RuntimeInterrupted || current.TaskState != schema.TaskBlocked {
		t.Fatalf("run state = %s/%s, want interrupted/blocked", current.RuntimeState, current.TaskState)
	}
	if !strings.Contains(current.ErrorMessage, "provider repeatedly denied required tools") {
		t.Fatalf("ErrorMessage = %q", current.ErrorMessage)
	}

	missionRun, err := store.GetMissionRun(context.Background(), run.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if missionRun.Phases[0].InlineIntervention == nil {
		t.Fatal("InlineIntervention summary was not persisted")
	}
	if got := missionRun.Phases[0].InlineIntervention.DeniedTools; !reflect.DeepEqual(got, []string{"Edit", "Write"}) {
		t.Fatalf("DeniedTools = %#v, want Edit+Write", got)
	}

	decisions, err := os.ReadFile(store.PathsForRun(current).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadFile(decisions): %v", err)
	}
	if !strings.Contains(string(decisions), `"type":"inline_intervention"`) {
		t.Fatalf("decisions missing inline intervention entry: %s", decisions)
	}
}
