package tokenbudget

import (
	"testing"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestObserveExtractsNestedUsage(t *testing.T) {
	usage, ok := Observe(map[string]any{
		"type": "turn.completed",
		"usage": map[string]any{
			"input_tokens":  120,
			"output_tokens": 45,
			"total_tokens":  165,
		},
	}, "provider.turn.completed")
	if !ok {
		t.Fatal("Observe() = false, want true")
	}
	if usage.InputTokens != 120 || usage.OutputTokens != 45 || usage.TotalTokens != 165 || usage.Source != "provider.turn.completed" {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestObservePrefersExplicitUsageBlockDeterministically(t *testing.T) {
	usage, ok := Observe(map[string]any{
		"prompt_tokens": 999,
		"usage": map[string]any{
			"input_tokens":  120,
			"output_tokens": 45,
			"total_tokens":  165,
		},
		"item": map[string]any{
			"usage": map[string]any{
				"input_tokens": 1,
				"total_tokens": 2,
			},
		},
	}, "provider.turn.completed")
	if !ok {
		t.Fatal("Observe() = false, want true")
	}
	if usage.InputTokens != 120 || usage.OutputTokens != 45 || usage.TotalTokens != 165 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestObserveReturnsFalseWithoutRecognizedUsage(t *testing.T) {
	if usage, ok := Observe(map[string]any{
		"metrics": map[string]any{
			"prompt_tokens": 10,
		},
	}, "provider.turn.completed"); ok {
		t.Fatalf("Observe() = true, want false; usage=%+v", usage)
	}
}

func TestApplyRunUsageAndBudget(t *testing.T) {
	run := &schema.RunRecord{TokenBudgetTotal: 200}
	ApplyRunUsage(run, Usage{InputTokens: 80, OutputTokens: 30, TotalTokens: 110, Reliable: true, Source: "provider.turn.completed"})
	UpdateRunBudget(run)
	if run.TotalTokens != 110 || !run.TokenUsageReliable || run.TokenBudgetRemaining != 90 {
		t.Fatalf("run = %+v", run)
	}
	if run.TokenBudgetStatus != schema.TokenBudgetStatusWithin || run.TokenBudgetReason != "" {
		t.Fatalf("budget status = %q reason=%q", run.TokenBudgetStatus, run.TokenBudgetReason)
	}
}

func TestApplyMissionRunUsageTracksMissingUsageSafely(t *testing.T) {
	missionRun := &schema.MissionRun{MissionRunID: "mr_1", TokenBudgetTotal: 500}
	ApplyMissionRunUsage(missionRun, &schema.RunRecord{
		RunID:              "run_1",
		InputTokens:        150,
		OutputTokens:       50,
		TotalTokens:        200,
		TokenUsageReliable: true,
	})
	if missionRun.TotalTokens != 200 || missionRun.TokenBudgetRemaining != 300 || missionRun.TokenBudgetStatus != schema.TokenBudgetStatusWithin {
		t.Fatalf("missionRun reliable = %+v", missionRun)
	}

	ApplyMissionRunUsage(missionRun, &schema.RunRecord{
		RunID:              "run_2",
		TokenUsageReliable: false,
	})
	if missionRun.TokenBudgetStatus != schema.TokenBudgetStatusUsageUnavailable || missionRun.TokenBudgetReason != "budget_usage_unavailable_mission" {
		t.Fatalf("missionRun missing usage = %+v", missionRun)
	}
}

func TestApplyMissionRunUsageTracksPhaseBudgetAcrossContinuations(t *testing.T) {
	missionRun := &schema.MissionRun{
		MissionRunID:     "mr_1",
		TokenBudgetTotal: 500,
		Phases: []schema.PhaseStatus{{
			Name:             "implement",
			TokenBudgetTotal: 100,
		}},
	}
	InitializeMissionBudget(missionRun)
	InitializePhaseBudget(&missionRun.Phases[0])

	ApplyMissionRunUsage(missionRun, &schema.RunRecord{
		RunID:              "run_1",
		PhaseIndex:         0,
		InputTokens:        50,
		OutputTokens:       20,
		TotalTokens:        70,
		TokenUsageReliable: true,
	})
	ApplyMissionRunUsage(missionRun, &schema.RunRecord{
		RunID:              "run_2",
		PhaseIndex:         0,
		InputTokens:        25,
		OutputTokens:       15,
		TotalTokens:        40,
		TokenUsageReliable: true,
	})

	phase := missionRun.Phases[0]
	if phase.TotalTokens != 110 || phase.TokenBudgetRemaining != 0 {
		t.Fatalf("phase totals = %+v", phase)
	}
	if phase.TokenBudgetStatus != schema.TokenBudgetStatusExhausted || phase.TokenBudgetReason != "budget_exhausted_phase" {
		t.Fatalf("phase budget state = %+v", phase)
	}
	if len(phase.TokenBudgetAccountedRuns) != 2 {
		t.Fatalf("phase accounted runs = %+v", phase.TokenBudgetAccountedRuns)
	}
}

func TestInitializeRunBudget(t *testing.T) {
	t.Run("pending when usage not observed yet", func(t *testing.T) {
		run := &schema.RunRecord{TokenBudgetTotal: 200}
		InitializeRunBudget(run)
		if run.TokenBudgetStatus != schema.TokenBudgetStatusPendingUsage || run.TokenBudgetRemaining != 200 {
			t.Fatalf("InitializeRunBudget(pending) = %+v", run)
		}
	})

	t.Run("within when reliable usage below limit", func(t *testing.T) {
		run := &schema.RunRecord{
			TokenBudgetTotal:   200,
			TotalTokens:        110,
			TokenUsageReliable: true,
		}
		InitializeRunBudget(run)
		if run.TokenBudgetStatus != schema.TokenBudgetStatusWithin || run.TokenBudgetRemaining != 90 {
			t.Fatalf("InitializeRunBudget(within) = %+v", run)
		}
	})

	t.Run("exhausted when reliable usage reaches limit", func(t *testing.T) {
		run := &schema.RunRecord{
			TokenBudgetTotal:   200,
			TotalTokens:        200,
			TokenUsageReliable: true,
		}
		InitializeRunBudget(run)
		if run.TokenBudgetStatus != schema.TokenBudgetStatusExhausted || run.TokenBudgetRemaining != 0 {
			t.Fatalf("InitializeRunBudget(exhausted) = %+v", run)
		}
	})
}

func TestBlocksAutomation(t *testing.T) {
	tests := []struct {
		status string
		want   bool
	}{
		{status: schema.TokenBudgetStatusWithin, want: false},
		{status: schema.TokenBudgetStatusPendingUsage, want: false},
		{status: schema.TokenBudgetStatusUsageUnavailable, want: true},
		{status: schema.TokenBudgetStatusExhausted, want: true},
	}

	for _, tc := range tests {
		if got := BlocksAutomation(tc.status); got != tc.want {
			t.Fatalf("BlocksAutomation(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}
