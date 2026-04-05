package execution

import (
	"context"
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func ResolveContinuationTokenBudget(ctx context.Context, store *storepkg.Store, target *schema.RunRecord) int {
	if target == nil {
		return 0
	}
	budget := target.TokenBudgetTotal
	if store == nil || strings.TrimSpace(target.MissionRunID) == "" || target.PhaseIndex < 0 {
		return budget
	}
	missionRun, err := store.GetMissionRun(ctx, target.MissionRunID)
	if err != nil || missionRun == nil || target.PhaseIndex >= len(missionRun.Phases) {
		return budget
	}
	phase := missionRun.Phases[target.PhaseIndex]
	if phase.TokenBudgetTotal <= 0 {
		return budget
	}
	if phase.TokenBudgetRemaining > 0 {
		return phase.TokenBudgetRemaining
	}
	if phase.TokenBudgetStatus == schema.TokenBudgetStatusPendingUsage {
		return phase.TokenBudgetTotal
	}
	return 0
}
