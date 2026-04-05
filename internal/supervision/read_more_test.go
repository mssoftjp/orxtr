package supervision

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRecoverRunForReadDefaultDepsAndShortCircuitBranches(t *testing.T) {
	t.Run("uses default recovery and now when deps are nil", func(t *testing.T) {
		now := time.Now()
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := &schema.RunRecord{
			RunID:         "run_read_default_recover",
			WorkspaceID:   "ws_read_default_recover",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
			PromptHash:    "hash_read_default_recover",
		}
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		recovered, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{})
		if err != nil {
			t.Fatalf("RecoverRunForRead(): %v", err)
		}
		if recovered.RuntimeState != schema.RuntimeInterrupted || recovered.TaskState != schema.TaskRetryable {
			t.Fatalf("recovered state = %s/%s, want interrupted/retryable", recovered.RuntimeState, recovered.TaskState)
		}
		if recovered.EndedAt == "" || recovered.ErrorCode == "" || recovered.ErrorMessage == "" {
			t.Fatalf("recovered run missing defaults: %+v", recovered)
		}
	})

	t.Run("uses default stall marker when deps are nil", func(t *testing.T) {
		now := time.Now()
		store := openSupervisionTestStore(t, now)
		defer func() { _ = store.Close() }()

		run := &schema.RunRecord{
			RunID:         "run_read_default_stall",
			WorkspaceID:   "ws_read_default_stall",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			SupervisorPID: os.Getpid(),
			ProviderPID:   os.Getpid(),
			LastEventAt:   schema.NowRFC3339(now.Add(-2 * time.Second)),
			CreatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
			PromptHash:    "hash_read_default_stall",
		}
		if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); err != nil {
			t.Fatalf("CreatePreparedRun(): %v", err)
		}

		stalled, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{})
		if err != nil {
			t.Fatalf("RecoverRunForRead(): %v", err)
		}
		if stalled.RuntimeState != schema.RuntimeStalled {
			t.Fatalf("RuntimeState = %s, want %s", stalled.RuntimeState, schema.RuntimeStalled)
		}
	})

	t.Run("follow short circuits for nil run and disabled follow", func(t *testing.T) {
		if run, err := FollowRunChain(context.Background(), nil, nil, true, ReadDeps{}); err != nil || run != nil {
			t.Fatalf("FollowRunChain(nil) = %+v/%v, want nil/nil", run, err)
		}
		run := &schema.RunRecord{RunID: "run_no_follow"}
		if current, err := FollowRunChain(context.Background(), nil, run, false, ReadDeps{}); err != nil || current != run {
			t.Fatalf("FollowRunChain(no follow) = %+v/%v, want original run", current, err)
		}
	})
}

func TestRecoverRunForReadRecoveryTransitionFailure(t *testing.T) {
	now := time.Date(2026, 3, 19, 14, 45, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{
		RunID:         "run_read_recovery_transition_fail",
		WorkspaceID:   "ws_read_recovery_transition_fail",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:     schema.NowRFC3339(now.Add(-time.Minute)),
		PromptHash:    "hash_read_recovery_transition_fail",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
	if err := os.Remove(store.PathsForRun(run).NormalizedEvent); err != nil {
		t.Fatalf("Remove(events): %v", err)
	}
	if err := os.MkdirAll(store.PathsForRun(run).NormalizedEvent, 0o700); err != nil {
		t.Fatalf("MkdirAll(events blocker): %v", err)
	}

	_, err := RecoverRunForRead(context.Background(), store, run, ReadDeps{
		LoadConfig:    func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		DefaultConfig: func() schema.Config { return schema.Config{} },
		Now:           func() time.Time { return now },
		RecoverActiveRun: func(run *schema.RunRecord, at time.Time, _ time.Duration) bool {
			run.RuntimeState = schema.RuntimeInterrupted
			run.TaskState = schema.TaskRetryable
			run.UpdatedAt = schema.NowRFC3339(at)
			run.EndedAt = run.UpdatedAt
			return true
		},
		MarkStalled: func(*schema.RunRecord, time.Time, time.Duration) {
			t.Fatal("MarkStalled should not run when recovery succeeds")
		},
	})
	if errs.Code(err) != errs.CodeInternal {
		t.Fatalf("RecoverRunForRead(recovery transition fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}

	if _, statErr := os.Stat(rundir.EventsNormPath(store.RunDir(run.WorkspaceID, run.RunID))); statErr != nil {
		t.Fatalf("expected blocked events path to remain in place: %v", statErr)
	}
}
