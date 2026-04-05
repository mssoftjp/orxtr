package orxtr

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestPrepareGateRetryContinuePreservesRunTimeout(t *testing.T) {
	current := &RunRecord{
		RunID:               "run_current",
		Provider:            ProviderCodex,
		Mode:                ModeInspect,
		RuleSet:             "base",
		Model:               "gpt-5.4",
		ProviderSessionID:   "session_1",
		AllowOutsideGit:     true,
		AutoContinue:        true,
		AutoContinueLimit:   3,
		AutoContinueAttempt: 1,
		RunTimeoutSeconds:   90,
		TokenBudgetTotal:    200,
	}
	var gotInput execution.PrepareInput
	next, warnings, err := prepareGateRetryContinueWithDeps(context.Background(), nil, current, []mission.GateResult{{
		Name:          "full-test-suite",
		Command:       "go test ./...",
		Passed:        false,
		ExitCode:      1,
		FailureAction: "retry",
	}}, nil, execution.PrepareAutoContinueDeps{
		LoadConfig: func(*RunRecord) (Config, error) {
			return Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*RunRecord) WorkspaceInfo {
			return WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		ProviderModel: func(Config, string) string {
			return "default-model"
		},
		PrepareRun: func(_ context.Context, _ *Store, _ Config, _ WorkspaceInfo, input execution.PrepareInput) (*RunRecord, []string, error) {
			gotInput = input
			return &RunRecord{RunID: "run_next", AutoContinueAttempt: 2}, []string{"scheduled warning"}, nil
		},
		AppendLifecycleEvent: func(_ *Store, _ *RunRecord, eventType string, payload map[string]any) error {
			if eventType != "run.gate_retry.scheduled" {
				t.Fatalf("eventType = %q, want run.gate_retry.scheduled", eventType)
			}
			if payload["next_run_id"] != "run_next" {
				t.Fatalf("payload next_run_id = %#v", payload["next_run_id"])
			}
			return nil
		},
		UpsertRun: func(context.Context, *Store, *RunRecord) error {
			return nil
		},
		LoadMissionSnapshot: func(*Store, *RunRecord) (*Mission, error) {
			return nil, nil
		},
		Now: func() time.Time {
			return time.Date(2026, 3, 23, 12, 0, 0, 0, time.UTC)
		},
	})
	if err != nil {
		t.Fatalf("prepareGateRetryContinueWithDeps(): %v", err)
	}
	if next == nil || next.RunID != "run_next" {
		t.Fatalf("next = %+v", next)
	}
	if len(warnings) != 1 || warnings[0] != "scheduled warning" {
		t.Fatalf("warnings = %v", warnings)
	}
	if gotInput.RunTimeoutSeconds != 90 {
		t.Fatalf("RunTimeoutSeconds = %d, want 90", gotInput.RunTimeoutSeconds)
	}
	if gotInput.TokenBudgetTotal != 200 {
		t.Fatalf("TokenBudgetTotal = %d, want 200", gotInput.TokenBudgetTotal)
	}
	if gotInput.ContinueOfRunID != current.RunID {
		t.Fatalf("ContinueOfRunID = %q, want %q", gotInput.ContinueOfRunID, current.RunID)
	}
	if current.RecoveryClass != "verification_retry" {
		t.Fatalf("RecoveryClass = %q, want verification_retry", current.RecoveryClass)
	}
}

func TestLoadMissionSnapshotPrefersWorkspaceRuntimeSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte("goal = \"from file\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run := &RunRecord{
		RunID:         "run_local_snapshot",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   missionPath,
		MissionRunID:  "mr_local_snapshot",
	}
	if err := mission.WriteMissionSnapshot(store.PathsForRun(run).MissionJSON, &schema.Mission{Goal: "stale state-root"}); err != nil {
		t.Fatalf("WriteMissionSnapshot(state-root): %v", err)
	}
	if err := mission.WriteMissionSnapshotWithDeps(mission.WorkspaceMissionSnapshotPath(workspaceRoot, run.MissionRunID), &schema.Mission{Goal: "runtime current"}, mission.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteMissionSnapshotWithDeps(runtime): %v", err)
	}

	loaded, err := loadMissionSnapshot(store, run)
	if err != nil {
		t.Fatalf("loadMissionSnapshot(): %v", err)
	}
	if loaded == nil || loaded.Goal != "runtime current" {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestPrepareMissionCheckpointContinueRunConsumesAutoContinueAttempt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	cfg := DefaultConfig()
	cfg.ExecutionPolicy.AllowOutsideGit = true

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	target := &RunRecord{
		RunID:               "run_failed_phase",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		InvocationCWD:       workspace.InvocationCWD,
		Provider:            ProviderCodex,
		ProviderSessionID:   "session-phase",
		Mode:                ModeInspect,
		RuleSet:             "base",
		Model:               "gpt-5.4",
		AllowOutsideGit:     true,
		AutoContinue:        true,
		AutoContinueLimit:   8,
		AutoContinueAttempt: 8,
		RunTimeoutSeconds:   90,
		OriginalPrompt:      "Implement the requested changes",
		MissionRunID:        "mr_test",
		PhaseIndex:          2,
		PhaseName:           "implement_visibility",
		SourceWorkspaceRoot: workspace.WorkspaceRoot,
	}

	run, _, err := prepareMissionCheckpointContinueRun(context.Background(), app, store, cfg, workspace, target, "Resume the failed phase.")
	if err != nil {
		t.Fatalf("prepareMissionCheckpointContinueRun(): %v", err)
	}
	if run.ContinueOfRunID != target.RunID {
		t.Fatalf("ContinueOfRunID = %q, want %q", run.ContinueOfRunID, target.RunID)
	}
	if run.AutoContinueLimit != target.AutoContinueLimit {
		t.Fatalf("AutoContinueLimit = %d, want %d", run.AutoContinueLimit, target.AutoContinueLimit)
	}
	if run.AutoContinueAttempt != target.AutoContinueAttempt+1 {
		t.Fatalf("AutoContinueAttempt = %d, want %d", run.AutoContinueAttempt, target.AutoContinueAttempt+1)
	}
}
