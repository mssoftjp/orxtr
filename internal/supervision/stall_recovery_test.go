package supervision

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/mission"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestAssessStalledRunFallsBackToWaitOnLowConfidence(t *testing.T) {
	now := time.Date(2026, 3, 27, 10, 0, 0, 0, time.UTC)
	store := openSupervisionTestStore(t, now)
	defer func() { _ = store.Close() }()

	run := &schema.RunRecord{
		RunID:             "run_stall_low_confidence_wait",
		WorkspaceID:       "ws_run_stall_low_confidence_wait",
		WorkspaceRoot:     filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD:     filepath.Join(t.TempDir(), "workspace"),
		Provider:          schema.ProviderCodex,
		ProviderSessionID: "stall-session",
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeStalled,
		TaskState:         schema.TaskInProgress,
		LastEventAt:       schema.NowRFC3339(now.Add(-20 * time.Second)),
		LastEventSeq:      7,
		PhaseName:         "stall_probe",
		CreatedAt:         schema.NowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:         schema.NowRFC3339(now.Add(-20 * time.Second)),
		PromptHash:        "hash_stall_low_confidence_wait",
	}
	if err := store.CreatePreparedRun(context.Background(), run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	deps := StallRecoveryDeps{
		NewEvaluator: func(schema.Config) (StallRecoveryAssessor, error) {
			return stallRecoveryAssessorFunc(func(context.Context, evaluator.StallRecoveryInput) (*evaluator.StallRecoveryCallResult, error) {
				return &evaluator.StallRecoveryCallResult{
					Assessment: &evaluator.StallRecoveryResult{
						Action:     "continue",
						Diagnosis:  "possible stall but evidence is weak",
						Confidence: 0.2,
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
		Now: func() time.Time { return now },
	}

	decision, err := AssessStalledRun(context.Background(), store, run, schema.Config{
		Evaluator: schema.EvaluatorConfig{
			Enabled:       true,
			StallRecovery: schema.EvaluatorToggle{Enabled: true},
		},
	}, deps)
	if err != nil {
		t.Fatalf("AssessStalledRun(): %v", err)
	}
	if decision.Action != "wait" {
		t.Fatalf("decision.Action = %q, want %q", decision.Action, "wait")
	}
	if decision.FallbackReason != "low_confidence_stall_recovery:0.20" {
		t.Fatalf("decision.FallbackReason = %q, want %q", decision.FallbackReason, "low_confidence_stall_recovery:0.20")
	}

	current, changed, err := ApplyStallDecision(context.Background(), store, run, decision, deps)
	if err != nil {
		t.Fatalf("ApplyStallDecision(): %v", err)
	}
	if !changed {
		t.Fatal("changed = false, want true")
	}
	if current.RuntimeState != schema.RuntimeStalled || current.TaskState != schema.TaskInProgress {
		t.Fatalf("run state = %s/%s, want stalled/in_progress", current.RuntimeState, current.TaskState)
	}
	if _, err := os.Stat(rundir.CancelRequestedPath(store.RunDir(run.WorkspaceID, run.RunID))); !os.IsNotExist(err) {
		t.Fatalf("cancel requested marker should not exist, got %v", err)
	}

	decisions, err := os.ReadFile(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadFile(decisions): %v", err)
	}
	if !strings.Contains(string(decisions), `"type":"stall_recovery_assessment"`) || !strings.Contains(string(decisions), `"response":"wait"`) {
		t.Fatalf("decisions missing stall recovery wait assessment: %s", decisions)
	}
	if !strings.Contains(string(decisions), `"fallback_reason":"low_confidence_stall_recovery:0.20"`) {
		t.Fatalf("decisions missing low-confidence fallback: %s", decisions)
	}
}
