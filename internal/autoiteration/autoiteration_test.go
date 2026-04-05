package autoiteration

import (
	"testing"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRecordEventAndApplyRunUsage(t *testing.T) {
	missionRun := &schema.MissionRun{}
	event := Event{
		Mechanism:        schema.AutoIterationMechanismPhaseReroute,
		SourcePhase:      "integrate",
		SourcePhaseIndex: 3,
		TargetPhase:      "fix",
		TargetPhaseIndex: 2,
		BlockedCode:      schema.PromotionBlockedCodeVerificationFailure,
		TriggeredAt:      "2026-03-29T20:00:00Z",
	}

	RecordEvent(missionRun, event)
	if missionRun.AutoIteration == nil || missionRun.AutoIteration.EventCount != 1 {
		t.Fatalf("AutoIteration.EventCount = %#v, want 1", missionRun.AutoIteration)
	}
	if len(missionRun.AutoIteration.Breakdown) != 1 {
		t.Fatalf("breakdown = %#v, want 1 entry", missionRun.AutoIteration.Breakdown)
	}

	run := &schema.RunRecord{
		RunID:                    "run_fix_retry",
		AutoIterationSourceIndex: 3,
		AutoIterationTargetIndex: 2,
		InputTokens:              120,
		OutputTokens:             30,
		TotalTokens:              150,
		TokenUsageReliable:       true,
	}
	TagRun(run, event)
	ApplyRunUsage(missionRun, run)

	if missionRun.AutoIteration.TotalTokens != 150 {
		t.Fatalf("AutoIteration.TotalTokens = %d, want 150", missionRun.AutoIteration.TotalTokens)
	}
	if got := missionRun.AutoIteration.Breakdown[0].TotalTokens; got != 150 {
		t.Fatalf("Breakdown.TotalTokens = %d, want 150", got)
	}
	if got := missionRun.AutoIteration.Breakdown[0].Count; got != 1 {
		t.Fatalf("Breakdown.Count = %d, want 1", got)
	}
}

func TestApplyRunUsageDeduplicatesRunIDs(t *testing.T) {
	missionRun := &schema.MissionRun{}
	run := &schema.RunRecord{
		RunID:                    "run_continue",
		AutoIterationMechanism:   schema.AutoIterationMechanismProviderContinuation,
		AutoIterationSourcePhase: "implement",
		AutoIterationTargetPhase: "implement",
		InputTokens:              20,
		OutputTokens:             10,
		TotalTokens:              30,
		TokenUsageReliable:       true,
	}

	ApplyRunUsage(missionRun, run)
	ApplyRunUsage(missionRun, run)
	if missionRun.AutoIteration == nil || missionRun.AutoIteration.TotalTokens != 30 {
		t.Fatalf("AutoIteration.TotalTokens = %#v, want 30", missionRun.AutoIteration)
	}
	if len(missionRun.AutoIteration.AccountedRuns) != 1 {
		t.Fatalf("AccountedRuns = %#v, want 1", missionRun.AutoIteration.AccountedRuns)
	}
}

func TestInitializeAndBudgetBeforeEvent(t *testing.T) {
	missionRun := &schema.MissionRun{}
	Initialize(missionRun, &schema.Mission{
		MaxAutoContinue:  2,
		TokenBudgetTotal: 400,
		Phases: []schema.Phase{
			{Name: "implement"},
			{Name: "review"},
		},
	})
	if missionRun.AutoIteration == nil {
		t.Fatal("AutoIteration = nil")
	}
	if missionRun.AutoIteration.EventLimit != 8 {
		t.Fatalf("EventLimit = %d, want 8", missionRun.AutoIteration.EventLimit)
	}
	if missionRun.AutoIteration.TokenCeiling != 400 {
		t.Fatalf("TokenCeiling = %d, want 400", missionRun.AutoIteration.TokenCeiling)
	}

	missionRun.AutoIteration.EventCount = 8
	decision := BudgetBeforeEvent(missionRun)
	if !decision.Blocked || decision.Reason != schema.AutoIterationStopReasonIterationBudgetExhausted {
		t.Fatalf("BudgetBeforeEvent() = %#v", decision)
	}

	missionRun.AutoIteration.EventCount = 0
	missionRun.AutoIteration.TokenUsageReliable = true
	missionRun.AutoIteration.TotalTokens = 400
	decision = BudgetBeforeEvent(missionRun)
	if !decision.Blocked || decision.Reason != schema.AutoIterationStopReasonTokenCeilingExhausted {
		t.Fatalf("BudgetBeforeEvent() = %#v", decision)
	}
}

func TestBudgetBlockedErrorError(t *testing.T) {
	var nilErr *BudgetBlockedError
	if got := nilErr.Error(); got != "" {
		t.Fatalf("(*BudgetBlockedError)(nil).Error() = %q, want empty", got)
	}

	err := &BudgetBlockedError{Reason: "iteration_budget", Detail: "  detailed message  "}
	if got := err.Error(); got != "detailed message" {
		t.Fatalf("Error(detail) = %q, want %q", got, "detailed message")
	}

	err = &BudgetBlockedError{Reason: "  token_ceiling  "}
	if got := err.Error(); got != "token_ceiling" {
		t.Fatalf("Error(reason) = %q, want %q", got, "token_ceiling")
	}
}

func TestRecordStopAndReliableTokenBudget(t *testing.T) {
	missionRun := &schema.MissionRun{}
	RecordStop(missionRun, "  token_ceiling  ", "  blocked by budget  ", " 2026-03-29T21:00:00Z ")
	if missionRun.AutoIteration == nil {
		t.Fatal("AutoIteration = nil")
	}
	if missionRun.AutoIteration.LastStopReason != "token_ceiling" ||
		missionRun.AutoIteration.LastStopDetail != "blocked by budget" ||
		missionRun.AutoIteration.LastStopAt != "2026-03-29T21:00:00Z" {
		t.Fatalf("RecordStop() stored %+v", missionRun.AutoIteration)
	}

	missionRun.AutoIteration.EventCount = 0
	missionRun.AutoIteration.TokenCeiling = 100
	missionRun.AutoIteration.TotalTokens = 100
	missionRun.AutoIteration.TokenUsageReliable = false
	decision := BudgetBeforeEvent(missionRun)
	if decision.Blocked {
		t.Fatalf("BudgetBeforeEvent(unreliable tokens) = %#v, want unblocked", decision)
	}
}
