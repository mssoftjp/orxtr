package execution

import (
	"context"
	"testing"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestResolveContinuationTokenBudgetUsesPhaseRemaining(t *testing.T) {
	now := time.Date(2026, 3, 24, 0, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	missionRun := &schema.MissionRun{
		MissionRunID: "mr_phase_budget_remaining",
		WorkspaceID:  "ws_phase_budget_remaining",
		CurrentPhase: 0,
		Status:       schema.MissionRunRunning,
		Phases: []schema.PhaseStatus{{
			Name:                 "implement",
			Status:               schema.PhaseStatusRunning,
			TokenBudgetTotal:     100,
			TokenBudgetRemaining: 30,
			TokenBudgetStatus:    schema.TokenBudgetStatusWithin,
		}},
		CreatedAt: schema.NowRFC3339(now),
		UpdatedAt: schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:            "run_continue_budget",
		TokenBudgetTotal: 100,
		MissionRunID:     missionRun.MissionRunID,
		PhaseIndex:       0,
	}
	if got := ResolveContinuationTokenBudget(context.Background(), store, target); got != 30 {
		t.Fatalf("ResolveContinuationTokenBudget() = %d, want 30", got)
	}
}
