package phase

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/autoiteration"
	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/missionrun"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type phaseContinuationRetryPreparation struct {
	NextRun      *schema.RunRecord
	WarningLines []string
	PauseMessage string
}

func phaseRetryBudgetExhaustedReason(missionRun *schema.MissionRun, phaseIndex int) string {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return "phase retry budget exhausted"
	}
	phase := missionRun.Phases[phaseIndex]
	return fmt.Sprintf("phase %q retry budget exhausted (%d/%d)", strings.TrimSpace(phase.Name), phase.RunCount, phaseRetryBudget(phase))
}

func preparePhaseContinueRunWithBudget(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, currentRun *schema.RunRecord, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, prompt string) (*schema.RunRecord, []string, error) {
	if deps.PrepareContinueRun == nil {
		return nil, nil, phaseInternalError("missing phase continuation preparer", nil)
	}
	if missionRun != nil && phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) && !phaseRunBudgetAvailable(missionRun, phaseIndex) {
		return nil, nil, phaseStateError(phaseRetryBudgetExhaustedReason(missionRun, phaseIndex), nil)
	}
	nextRun, warningLines, err := deps.PrepareContinueRun(ctx, store, cfg, workspace, currentRun, prompt)
	if err != nil {
		return nil, nil, err
	}
	if missionRun != nil && phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		incrementPhaseRunCount(missionRun, phaseIndex)
	}
	return nextRun, warningLines, nil
}

func preparePhaseContinuationRetry(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, currentRun *schema.RunRecord, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time, reasonLabel string, mechanism string, prompt string) (phaseContinuationRetryPreparation, error) {
	if currentRun == nil {
		return phaseContinuationRetryPreparation{}, nil
	}
	if store != nil && missionRun != nil && strings.TrimSpace(missionRun.MissionRunID) != "" {
		latest, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
		if err != nil {
			return phaseContinuationRetryPreparation{}, err
		}
		if latest != nil {
			*missionRun = *latest
		}
	}
	if decision := autoiteration.BudgetBeforeEvent(missionRun); decision.Blocked {
		at := schema.NowRFC3339(nowFn())
		autoiteration.RecordStop(missionRun, decision.Reason, decision.Detail, at)
		if missionRun != nil && store != nil {
			missionRun.UpdatedAt = at
			if err := mission.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, mission.ArtifactDeps{}); err != nil {
				return phaseContinuationRetryPreparation{}, err
			}
		}
		return phaseContinuationRetryPreparation{
			PauseMessage: decision.Detail,
		}, nil
	}
	if deps.PrepareContinueRun == nil {
		return phaseContinuationRetryPreparation{
			PauseMessage: reasonLabel + " retry required but no continuation preparer is configured",
		}, nil
	}
	if ok, reason := execution.CanScheduleAutomaticContinuation(currentRun); !ok {
		return phaseContinuationRetryPreparation{
			PauseMessage: reasonLabel + " retry required but automatic continuation is unavailable: " + reason,
		}, nil
	}
	if blocked, decision := execution.AutomaticContinuationBudgetDecision(ctx, store, currentRun, nowFn); blocked {
		return phaseContinuationRetryPreparation{
			PauseMessage: reasonLabel + " retry required but automatic continuation is unavailable: " + pickNonEmpty(decision.Response, decision.Justification),
		}, nil
	}
	nextRun, warningLines, err := deps.PrepareContinueRun(ctx, store, cfg, workspace, currentRun, prompt)
	if err != nil {
		return phaseContinuationRetryPreparation{
			PauseMessage: fmt.Sprintf("%s retry preparation failed: %v", reasonLabel, err),
		}, nil
	}
	at := nowFn()
	if nextRun != nil && nextRun.AutoContinueAttempt <= currentRun.AutoContinueAttempt {
		nextRun.AutoContinueAttempt = currentRun.AutoContinueAttempt + 1
	}
	if nextRun != nil {
		nextRun.TokenBudgetTotal = execution.ResolveContinuationTokenBudget(ctx, store, currentRun)
	}
	if nextRun != nil {
		if missionRun != nil && phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) && !phaseRunBudgetAvailable(missionRun, phaseIndex) {
			return phaseContinuationRetryPreparation{
				PauseMessage: phaseRetryBudgetExhaustedReason(missionRun, phaseIndex),
			}, nil
		}
		autoEvent := autoiteration.Event{
			Mechanism:        stringsOrDefault(mechanism, schema.AutoIterationMechanismProviderContinuation),
			SourcePhase:      currentRun.PhaseName,
			SourcePhaseIndex: phaseIndex,
			TargetPhase:      currentRun.PhaseName,
			TargetPhaseIndex: phaseIndex,
			TriggeredAt:      schema.NowRFC3339(at),
		}
		autoiteration.TagRun(nextRun, autoEvent)
		if missionRun != nil {
			incrementPhaseRunCount(missionRun, phaseIndex)
			autoiteration.RecordEvent(missionRun, autoEvent)
		}
		if err := store.UpsertRun(ctx, nextRun); err != nil {
			return phaseContinuationRetryPreparation{}, err
		}
		if missionRun != nil {
			missionRun.UpdatedAt = schema.NowRFC3339(at)
			if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
				return phaseContinuationRetryPreparation{}, err
			}
		}
	}
	currentRun.ContinuedByRunID = nextRun.RunID
	currentRun.UpdatedAt = schema.NowRFC3339(at)
	if err := store.UpsertRun(ctx, currentRun); err != nil {
		return phaseContinuationRetryPreparation{}, err
	}
	if err := missionrun.AdvancePhaseRun(ctx, store, currentRun, nextRun, at); err != nil {
		return phaseContinuationRetryPreparation{}, err
	}
	if missionRun != nil && phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		missionRun.Status = schema.MissionRunRunning
		missionRun.CompletedAt = ""
		missionRun.Phases[phaseIndex].Status = schema.PhaseStatusRunning
		missionRun.Phases[phaseIndex].RunID = nextRun.RunID
		clearPhaseRunSnapshot(missionRun, phaseIndex, false)
		applyPhaseRunSnapshot(missionRun, phaseIndex, nextRun)
		missionRun.UpdatedAt = schema.NowRFC3339(at)
	}
	return phaseContinuationRetryPreparation{
		NextRun:      nextRun,
		WarningLines: warningLines,
	}, nil
}

func stringsOrDefault(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return strings.TrimSpace(fallback)
}
