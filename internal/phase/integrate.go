package phase

import (
	"context"
	"strings"
	"time"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

const integratePhaseFailureCode = "E_INTEGRATE_PHASE"

func missionHasIntegratePhase(m *schema.Mission) bool {
	if m == nil {
		return false
	}
	for _, phase := range m.Phases {
		if strings.TrimSpace(phase.Name) == schema.PhaseBuiltinIntegrate {
			return true
		}
	}
	return false
}

func executeBuiltInIntegratePhase(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps, missionRun *schema.MissionRun, run *schema.RunRecord, phaseDef schema.Phase, phaseIndex int, nowFn func() time.Time) (*missionExecutionAdvance, error) {
	if deps.ExecuteIntegratePhase == nil {
		return nil, phaseInternalError("missing integrate phase executor", nil)
	}
	outcome, err := deps.ExecuteIntegratePhase(ctx, store, input, missionRun, phaseDef, phaseIndex, run)
	if err != nil {
		return nil, err
	}
	if outcome == nil || outcome.Result == nil {
		return nil, phaseInternalError("integrate phase did not return a provider result", nil)
	}
	schema.NormalizeProviderResult(outcome.Result)
	if err := schema.ValidateProviderResult(outcome.Result); err != nil {
		return nil, phaseInternalError("integrate phase returned an invalid provider result", err)
	}
	paths := store.PathsForRun(run)
	if err := fsutil.WriteJSONAtomic(paths.ResultJSON, outcome.Result, 0o600); err != nil {
		return nil, phaseInternalError("write integrate phase result", err)
	}

	now := schema.NowRFC3339(nowFn())
	run.StartedAt = run.CreatedAt
	if strings.TrimSpace(run.StartedAt) == "" {
		run.StartedAt = now
	}
	run.UpdatedAt = now
	run.EndedAt = now
	run.LastEventAt = now
	run.ResultPath = paths.ResultJSON
	run.Result = outcome.Result
	run.TaskState = outcome.Result.TaskState
	if outcome.Result.TaskState == schema.TaskDone {
		run.RuntimeState = schema.RuntimeCompleted
		run.ErrorCode = ""
		run.ErrorMessage = ""
	} else {
		run.RuntimeState = schema.RuntimeFailed
		run.ErrorCode = integratePhaseFailureCode
		run.ErrorMessage = integratePhaseSummary(strings.TrimSpace(outcome.Result.SummaryMD))
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		return nil, err
	}

	if outcome.Decision != nil && deps.AppendDecision != nil {
		decision := *outcome.Decision
		if strings.TrimSpace(decision.RunID) == "" {
			decision.RunID = run.RunID
		}
		if strings.TrimSpace(decision.TS) == "" {
			decision.TS = now
		}
		if err := deps.AppendDecision(store, run, decision); err != nil {
			return nil, err
		}
	}

	if outcome.Result.TaskState != schema.TaskDone {
		if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusFailed, schema.MissionRunPausedFailure, integratePhaseSummary(strings.TrimSpace(outcome.Result.SummaryMD)), deps, nowFn); err != nil {
			return nil, err
		}
		return &missionExecutionAdvance{Stop: true}, nil
	}
	if _, err := captureAndPersistPhaseArtifacts(ctx, store, missionRun, run, phaseIndex, phaseDef, deps, nowFn); err != nil {
		return nil, err
	}
	missionRun.Phases[phaseIndex].Status = schema.PhaseStatusCompleted
	missionRun.Phases[phaseIndex].RunID = run.RunID
	applyPhaseRunSnapshot(missionRun, phaseIndex, run)
	missionRun.UpdatedAt = now

	if advance, handled, err := planAutoReworkCompletedPhase(ctx, store, input, deps, missionRun, run, phaseIndex, nowFn); err != nil {
		return nil, err
	} else if handled {
		return advance, nil
	}
	clearPhaseAutoRerouteCounters(missionRun, phaseIndex)

	if phaseIndex == len(input.Mission.Phases)-1 {
		if _, err := completeMissionRunWithFinalPhase(ctx, store, missionRun, phaseIndex, run.RunID, nowFn(), deps); err != nil {
			return nil, err
		}
		return &missionExecutionAdvance{Stop: true}, nil
	}
	if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
		return nil, err
	}
	return &missionExecutionAdvance{Stop: false, NextPhaseIndex: phaseIndex + 1}, nil
}

func integratePhaseSummary(text string) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if text == "" {
		return "integrate phase failed"
	}
	if len(text) <= 200 {
		return text
	}
	return text[:197] + "..."
}
