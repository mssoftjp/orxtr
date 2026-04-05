package execution

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
	supervisionpkg "github.com/mssoftjp/orxtr/internal/supervision"
)

func TestExecuteRunChainAutoContinuesRetryableRun(t *testing.T) {
	now := time.Date(2026, 3, 19, 16, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_auto_continue",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_auto_continue",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.InvocationCWD,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		PromptHash:        "autocontinuehash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("initial prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	cfg := schema.Config{
		ContextMode: "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "codex-model"},
		},
	}

	executeCalls := 0
	finalRun, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return cfg, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, current *schema.RunRecord) error {
			executeCalls++
			current.RuntimeState = schema.RuntimeCompleted
			current.UpdatedAt = schema.NowRFC3339(now.Add(time.Duration(executeCalls) * time.Minute))
			current.EndedAt = current.UpdatedAt
			if current.RunID == run.RunID {
				current.TaskState = schema.TaskRetryable
				current.ProviderSessionID = "session-auto"
				current.Result = &schema.ProviderResult{
					TaskState:  schema.TaskRetryable,
					SummaryMD:  "first turn finished but should resume",
					NextAction: "continue implementation from the existing thread",
					Questions:  []string{},
					Warnings:   []string{"transient issue"},
				}
			} else {
				current.TaskState = schema.TaskDone
				current.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "second turn completed",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				}
			}
			return s.UpsertRun(ctx, current)
		},
		PrepareAutoContinue: func(ctx context.Context, s *storepkg.Store, target *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return PrepareAutoContinue(ctx, s, target, PrepareAutoContinueDeps{
				LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
					return cfg, nil
				},
				ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
					return workspace
				},
				ProviderModel: providerModel,
				PrepareRun: func(ctx context.Context, s *storepkg.Store, cfg schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
					return PrepareRun(ctx, s, PrepareDeps{
						CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
							return map[string]any{"provider": input.ProviderName}, nil, nil, nil
						},
						ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) {
							return nil, nil
						},
						CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
							return schema.CompileResult{
								Prompt:      []byte(input.UserPrompt),
								ContextJSON: []byte(`{"provider":"codex"}`),
								PromptHash:  "hash_" + input.UserPrompt[:min(8, len(input.UserPrompt))],
							}, nil
						},
						NewRunID: func(time.Time) string { return "run_auto_continue_next" },
						Now:      func() time.Time { return now.Add(2 * time.Minute) },
					}, cfg, ws, input)
				},
				AppendLifecycleEvent: func(s *storepkg.Store, run *schema.RunRecord, eventType string, payload map[string]any) error {
					return supervisionpkg.AppendLifecycleEvent(s, run, eventType, payload)
				},
				UpsertRun: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord) error {
					return s.UpsertRun(ctx, run)
				},
				Now: func() time.Time { return now.Add(2 * time.Minute) },
			})
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if executeCalls != 2 {
		t.Fatalf("executeCalls = %d, want 2", executeCalls)
	}
	if finalRun.RunID != "run_auto_continue_next" {
		t.Fatalf("finalRun.RunID = %q, want run_auto_continue_next", finalRun.RunID)
	}

	initialRun, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(initial): %v", err)
	}
	if initialRun.RuntimeState != schema.RuntimeCompleted || initialRun.TaskState != schema.TaskRetryable {
		t.Fatalf("initial run state = %s/%s, want completed/retryable_error", initialRun.RuntimeState, initialRun.TaskState)
	}
	if initialRun.ContinuedByRunID != "run_auto_continue_next" {
		t.Fatalf("ContinuedByRunID = %q", initialRun.ContinuedByRunID)
	}

	continuedRun, err := store.GetRun(context.Background(), initialRun.ContinuedByRunID)
	if err != nil {
		t.Fatalf("GetRun(continued): %v", err)
	}
	if continuedRun.RuntimeState != schema.RuntimeCompleted || continuedRun.TaskState != schema.TaskDone {
		t.Fatalf("continued run state = %s/%s, want completed/done", continuedRun.RuntimeState, continuedRun.TaskState)
	}
	if continuedRun.AutoContinueAttempt != 1 {
		t.Fatalf("AutoContinueAttempt = %d, want 1", continuedRun.AutoContinueAttempt)
	}
	if continuedRun.ContinueOfRunID != initialRun.RunID {
		t.Fatalf("ContinueOfRunID = %q, want %q", continuedRun.ContinueOfRunID, initialRun.RunID)
	}
	if continuedRun.ProviderSessionID != "session-auto" {
		t.Fatalf("ProviderSessionID = %q, want session-auto", continuedRun.ProviderSessionID)
	}
	if continuedRun.Model != "codex-model" {
		t.Fatalf("Model = %q, want codex-model", continuedRun.Model)
	}

	prompt, err := os.ReadFile(rundir.PromptCompiledPath(store.RunDir(continuedRun.WorkspaceID, continuedRun.RunID)))
	if err != nil {
		t.Fatalf("ReadFile(compiled prompt): %v", err)
	}
	text := string(prompt)
	if !strings.Contains(text, "Previous run id: run_auto_continue") {
		t.Fatalf("compiled prompt missing previous run id: %s", text)
	}
	if !strings.Contains(text, "first turn finished but should resume") {
		t.Fatalf("compiled prompt missing prior summary: %s", text)
	}

	events, err := os.ReadFile(rundir.EventsNormPath(store.RunDir(initialRun.WorkspaceID, initialRun.RunID)))
	if err != nil {
		t.Fatalf("ReadFile(initial events): %v", err)
	}
	if !strings.Contains(string(events), `"type":"run.auto_continue.scheduled"`) {
		t.Fatalf("initial events missing auto-continue scheduling: %s", string(events))
	}
}

func TestExecuteRunChainWaitsForAsyncRunFinalization(t *testing.T) {
	now := time.Date(2026, 3, 19, 18, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_async_wait",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_async_wait",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "asyncwaithash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("async wait prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	cfg := schema.Config{}
	finalRun, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return cfg, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, current *schema.RunRecord) error {
			current.RuntimeState = schema.RuntimeRunning
			current.TaskState = schema.TaskInProgress
			current.ProviderSessionID = "session-async"
			current.UpdatedAt = schema.NowRFC3339(now.Add(10 * time.Second))
			current.LastEventAt = current.UpdatedAt
			if err := s.UpsertRun(ctx, current); err != nil {
				return err
			}
			go func() {
				time.Sleep(50 * time.Millisecond)
				updated, err := s.GetRun(context.Background(), current.RunID)
				if err != nil {
					return
				}
				updated.RuntimeState = schema.RuntimeCompleted
				updated.TaskState = schema.TaskDone
				updated.UpdatedAt = schema.NowRFC3339(now.Add(20 * time.Second))
				updated.EndedAt = updated.UpdatedAt
				updated.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "completed asynchronously",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				}
				_ = s.UpsertRun(context.Background(), updated)
			}()
			return nil
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.RuntimeState != schema.RuntimeCompleted || finalRun.TaskState != schema.TaskDone {
		t.Fatalf("finalRun state = %s/%s, want completed/done", finalRun.RuntimeState, finalRun.TaskState)
	}
	if finalRun.Result == nil || finalRun.Result.SummaryMD != "completed asynchronously" {
		t.Fatalf("finalRun.Result = %#v", finalRun.Result)
	}
}

func TestExecuteRunChainUsesFreshSessionForStallRestart(t *testing.T) {
	now := time.Date(2026, 3, 19, 18, 30, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_stall_restart",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_stall_restart",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.InvocationCWD,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session-stalled",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		PromptHash:        "stallrestarthash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("stall restart prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	cfg := schema.Config{
		ContextMode: "full",
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{Model: "codex-model"},
		},
	}

	executeCalls := 0
	finalRun, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return cfg, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, current *schema.RunRecord) error {
			executeCalls++
			current.UpdatedAt = schema.NowRFC3339(now.Add(time.Duration(executeCalls) * time.Minute))
			current.EndedAt = current.UpdatedAt
			if current.RunID == run.RunID {
				current.RuntimeState = schema.RuntimeInterrupted
				current.TaskState = schema.TaskRetryable
				current.RecoveryClass = "stall_restart"
				current.Result = &schema.ProviderResult{
					TaskState:  schema.TaskRetryable,
					SummaryMD:  "provider thread stalled and should restart cleanly",
					NextAction: "restart",
				}
			} else {
				if current.ProviderSessionID != "" {
					t.Fatalf("continued run unexpectedly reused provider session %q", current.ProviderSessionID)
				}
				current.RuntimeState = schema.RuntimeCompleted
				current.TaskState = schema.TaskDone
				current.Result = &schema.ProviderResult{
					TaskState:  schema.TaskDone,
					SummaryMD:  "completed after fresh restart",
					NextAction: "none",
				}
			}
			return s.UpsertRun(ctx, current)
		},
		PrepareAutoContinue: func(ctx context.Context, s *storepkg.Store, target *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return PrepareAutoContinue(ctx, s, target, PrepareAutoContinueDeps{
				LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
					return cfg, nil
				},
				ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
					return workspace
				},
				ProviderModel: providerModel,
				PrepareRun: func(ctx context.Context, s *storepkg.Store, cfg schema.Config, ws schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
					return PrepareRun(ctx, s, PrepareDeps{
						CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
							return map[string]any{"provider": input.ProviderName}, nil, nil, nil
						},
						ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) {
							return nil, nil
						},
						CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
							return schema.CompileResult{
								Prompt:      []byte(input.UserPrompt),
								ContextJSON: []byte(`{"provider":"codex"}`),
								PromptHash:  "hash_restart_" + input.UserPrompt[:min(8, len(input.UserPrompt))],
							}, nil
						},
						NewRunID: func(time.Time) string { return "run_stall_restart_next" },
						Now:      func() time.Time { return now.Add(2 * time.Minute) },
					}, cfg, ws, input)
				},
				AppendLifecycleEvent: func(s *storepkg.Store, run *schema.RunRecord, eventType string, payload map[string]any) error {
					return supervisionpkg.AppendLifecycleEvent(s, run, eventType, payload)
				},
				UpsertRun: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord) error {
					return s.UpsertRun(ctx, run)
				},
				Now: func() time.Time { return now.Add(2 * time.Minute) },
			})
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if executeCalls != 2 {
		t.Fatalf("executeCalls = %d, want 2", executeCalls)
	}
	if finalRun.RunID != "run_stall_restart_next" {
		t.Fatalf("finalRun.RunID = %q, want run_stall_restart_next", finalRun.RunID)
	}
	if finalRun.RuntimeState != schema.RuntimeCompleted || finalRun.TaskState != schema.TaskDone {
		t.Fatalf("finalRun state = %s/%s, want completed/done", finalRun.RuntimeState, finalRun.TaskState)
	}
}

func TestExecuteRunChainRequestsCancelForStalledRun(t *testing.T) {
	now := time.Date(2026, 3, 19, 19, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_stall_recovery",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:             "run_stall_recovery",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.InvocationCWD,
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "session-stalled",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeQueued,
		TaskState:         schema.TaskInProgress,
		CreatedAt:         schema.NowRFC3339(now),
		UpdatedAt:         schema.NowRFC3339(now),
		LastEventAt:       schema.NowRFC3339(now.Add(-5 * time.Second)),
		PromptHash:        "stallrecoveryhash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("stall recovery prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	cfg := schema.Config{
		StallTimeoutSeconds:       1,
		StallRecoveryGraceSeconds: 0,
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			TimeoutSeconds: 15,
			StallRecovery:  schema.EvaluatorToggle{Enabled: true},
		},
	}

	decisions := make([]schema.SupervisoryDecision, 0, 1)
	finalRun, err := ExecuteRunChain(context.Background(), store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return cfg, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, current *schema.RunRecord) error {
			current.RuntimeState = schema.RuntimeRunning
			current.TaskState = schema.TaskInProgress
			current.UpdatedAt = schema.NowRFC3339(time.Now())
			current.LastEventAt = schema.NowRFC3339(time.Now().Add(-5 * time.Second))
			if err := s.UpsertRun(ctx, current); err != nil {
				return err
			}
			go func() {
				ticker := time.NewTicker(100 * time.Millisecond)
				defer ticker.Stop()
				for range ticker.C {
					updated, err := s.GetRun(context.Background(), current.RunID)
					if err != nil {
						return
					}
					cancelPath := rundir.CancelRequestedPath(s.RunDir(updated.WorkspaceID, updated.RunID))
					if _, err := os.Stat(cancelPath); err == nil {
						updated.RuntimeState = schema.RuntimeInterrupted
						updated.TaskState = schema.TaskRetryable
						updated.UpdatedAt = schema.NowRFC3339(time.Now())
						updated.EndedAt = updated.UpdatedAt
						updated.ErrorCode = "E_PROVIDER_RUNTIME"
						updated.ErrorMessage = "stall recovery interrupted the prior run"
						_ = s.UpsertRun(context.Background(), updated)
						return
					}
					updated.UpdatedAt = schema.NowRFC3339(time.Now())
					_ = s.UpsertRun(context.Background(), updated)
				}
			}()
			return nil
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		NewEvaluator: func(schema.Config) (gateTriageAssessor, error) {
			return fakeChainStallAssessor{}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.RuntimeState != schema.RuntimeInterrupted || finalRun.TaskState != schema.TaskRetryable {
		t.Fatalf("finalRun state = %s/%s, want interrupted/retryable_error", finalRun.RuntimeState, finalRun.TaskState)
	}
	if finalRun.RecoveryClass != "stall_continue" {
		t.Fatalf("RecoveryClass = %q, want stall_continue", finalRun.RecoveryClass)
	}
	if len(decisions) != 1 || decisions[0].Type != "stall_recovery_assessment" || decisions[0].Response != "continue" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type fakeChainStallAssessor struct{}

func (fakeChainStallAssessor) GateFailureTriage(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
	return nil, nil
}

func (fakeChainStallAssessor) StallRecovery(context.Context, evaluator.StallRecoveryInput) (*evaluator.StallRecoveryCallResult, error) {
	return &evaluator.StallRecoveryCallResult{
		Assessment: &evaluator.StallRecoveryResult{
			Action:     "continue",
			Diagnosis:  "provider appears wedged and should be interrupted for bounded continuation",
			Confidence: 0.88,
		},
	}, nil
}
