package phase

import (
	"context"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func persistMissionRunState(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, deps ExecutorDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	if err := store.WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		return persistMissionRunStateUnlocked(ctx, store, missionRun, deps)
	}); err != nil {
		return err
	}
	return nil
}

func persistMissionRunStateUnlocked(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, deps ExecutorDeps) error {
	if err := mergeLatestMissionRunAsyncState(ctx, store, missionRun); err != nil {
		return err
	}
	if err := mission.PersistMissionRunLocalFirstUnlocked(ctx, store, missionRun, deps.Warn, artifactDeps(deps)); err != nil {
		return err
	}
	if deps.MaterializeMissionReport != nil && missionRun != nil && isTerminalMissionStatus(missionRun.Status) {
		if err := deps.MaterializeMissionReport(ctx, store, missionRun); err != nil {
			return err
		}
	}
	return nil
}

func persistMissionSnapshotState(store *storepkg.Store, missionRun *schema.MissionRun, m *schema.Mission, deps ExecutorDeps) error {
	return mission.PersistMissionSnapshotLocalFirst(store, missionRun, m, deps.Warn, artifactDeps(deps))
}

func persistArtifactManifestState(store *storepkg.Store, missionRun *schema.MissionRun, manifest *mission.ArtifactManifest, deps ExecutorDeps) error {
	return mission.PersistArtifactManifestLocalFirst(store, missionRun, manifest, deps.Warn, artifactDeps(deps))
}

func isTerminalMissionStatus(status string) bool {
	switch status {
	case schema.MissionRunCompleted, schema.MissionRunFailed:
		return true
	default:
		return strings.HasPrefix(strings.TrimSpace(status), "paused_")
	}
}

func mergeLatestMissionRunAsyncState(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun) error {
	if store == nil || missionRun == nil || strings.TrimSpace(missionRun.MissionRunID) == "" {
		return nil
	}
	latest, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		if errs.Code(err) == errs.CodeRunNotFound {
			return nil
		}
		return err
	}
	if latest == nil {
		return nil
	}
	mergeMissionRunWarnings(missionRun, latest.Warnings)
	mergeMissionRunUsageState(missionRun, latest)
	return nil
}

func mergeMissionRunWarnings(dst *schema.MissionRun, warnings []string) {
	if dst == nil {
		return
	}
	for _, warning := range warnings {
		warning = strings.TrimSpace(warning)
		if warning == "" {
			continue
		}
		found := false
		for _, existing := range dst.Warnings {
			if strings.TrimSpace(existing) == warning {
				found = true
				break
			}
		}
		if !found {
			dst.Warnings = append(dst.Warnings, warning)
		}
	}
}

func mergeMissionRunUsageState(dst *schema.MissionRun, src *schema.MissionRun) {
	if dst == nil || src == nil {
		return
	}
	if shouldPreserveMissionRunUsageState(dst, src) {
		dst.InputTokens = src.InputTokens
		dst.OutputTokens = src.OutputTokens
		dst.TotalTokens = src.TotalTokens
		dst.TokenUsageReliable = src.TokenUsageReliable
		dst.TokenUsageSource = src.TokenUsageSource
		dst.TokenBudgetRemaining = src.TokenBudgetRemaining
		dst.TokenBudgetStatus = src.TokenBudgetStatus
		dst.TokenBudgetReason = src.TokenBudgetReason
		dst.TokenBudgetAccountedRuns = append([]string(nil), src.TokenBudgetAccountedRuns...)
	}
	if shouldPreserveAutoIterationState(dst.AutoIteration, src.AutoIteration) {
		dst.AutoIteration = cloneAutoIterationState(src.AutoIteration)
	}
	limit := len(dst.Phases)
	if len(src.Phases) < limit {
		limit = len(src.Phases)
	}
	for i := 0; i < limit; i++ {
		if shouldPreservePhaseUsageState(&dst.Phases[i], &src.Phases[i]) {
			dst.Phases[i].InputTokens = src.Phases[i].InputTokens
			dst.Phases[i].OutputTokens = src.Phases[i].OutputTokens
			dst.Phases[i].TotalTokens = src.Phases[i].TotalTokens
			dst.Phases[i].TokenUsageReliable = src.Phases[i].TokenUsageReliable
			dst.Phases[i].TokenUsageSource = src.Phases[i].TokenUsageSource
			dst.Phases[i].TokenBudgetRemaining = src.Phases[i].TokenBudgetRemaining
			dst.Phases[i].TokenBudgetStatus = src.Phases[i].TokenBudgetStatus
			dst.Phases[i].TokenBudgetReason = src.Phases[i].TokenBudgetReason
			dst.Phases[i].TokenBudgetAccountedRuns = append([]string(nil), src.Phases[i].TokenBudgetAccountedRuns...)
		}
	}
}

func shouldPreserveMissionRunUsageState(dst *schema.MissionRun, src *schema.MissionRun) bool {
	if dst == nil || src == nil || !hasMissionRunObservedUsage(src) {
		return false
	}
	return len(src.TokenBudgetAccountedRuns) > len(dst.TokenBudgetAccountedRuns) ||
		src.TotalTokens > dst.TotalTokens ||
		src.InputTokens > dst.InputTokens ||
		src.OutputTokens > dst.OutputTokens ||
		(src.TokenUsageReliable && !dst.TokenUsageReliable) ||
		(strings.TrimSpace(src.TokenBudgetStatus) != "" && strings.TrimSpace(src.TokenBudgetStatus) != strings.TrimSpace(dst.TokenBudgetStatus)) ||
		(strings.TrimSpace(src.TokenBudgetReason) != "" && strings.TrimSpace(src.TokenBudgetReason) != strings.TrimSpace(dst.TokenBudgetReason)) ||
		(strings.TrimSpace(src.TokenUsageSource) != "" && strings.TrimSpace(src.TokenUsageSource) != strings.TrimSpace(dst.TokenUsageSource))
}

func shouldPreservePhaseUsageState(dst *schema.PhaseStatus, src *schema.PhaseStatus) bool {
	if dst == nil || src == nil || !hasPhaseObservedUsage(src) {
		return false
	}
	return len(src.TokenBudgetAccountedRuns) > len(dst.TokenBudgetAccountedRuns) ||
		src.TotalTokens > dst.TotalTokens ||
		src.InputTokens > dst.InputTokens ||
		src.OutputTokens > dst.OutputTokens ||
		(src.TokenUsageReliable && !dst.TokenUsageReliable) ||
		(strings.TrimSpace(src.TokenBudgetStatus) != "" && strings.TrimSpace(src.TokenBudgetStatus) != strings.TrimSpace(dst.TokenBudgetStatus)) ||
		(strings.TrimSpace(src.TokenBudgetReason) != "" && strings.TrimSpace(src.TokenBudgetReason) != strings.TrimSpace(dst.TokenBudgetReason)) ||
		(strings.TrimSpace(src.TokenUsageSource) != "" && strings.TrimSpace(src.TokenUsageSource) != strings.TrimSpace(dst.TokenUsageSource))
}

func hasMissionRunObservedUsage(run *schema.MissionRun) bool {
	if run == nil {
		return false
	}
	return len(run.TokenBudgetAccountedRuns) > 0 ||
		run.TotalTokens > 0 ||
		run.InputTokens > 0 ||
		run.OutputTokens > 0 ||
		run.TokenUsageReliable ||
		strings.TrimSpace(run.TokenUsageSource) != "" ||
		hasObservedBudgetStatus(run.TokenBudgetStatus)
}

func hasPhaseObservedUsage(phase *schema.PhaseStatus) bool {
	if phase == nil {
		return false
	}
	return len(phase.TokenBudgetAccountedRuns) > 0 ||
		phase.TotalTokens > 0 ||
		phase.InputTokens > 0 ||
		phase.OutputTokens > 0 ||
		phase.TokenUsageReliable ||
		strings.TrimSpace(phase.TokenUsageSource) != "" ||
		hasObservedBudgetStatus(phase.TokenBudgetStatus)
}

func hasObservedBudgetStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case schema.TokenBudgetStatusWithin, schema.TokenBudgetStatusExhausted, schema.TokenBudgetStatusUsageUnavailable:
		return true
	default:
		return false
	}
}

func shouldPreserveAutoIterationState(dst *schema.AutoIterationState, src *schema.AutoIterationState) bool {
	if src == nil {
		return false
	}
	if dst == nil {
		return true
	}
	return len(src.AccountedRuns) > len(dst.AccountedRuns) ||
		src.TotalTokens > dst.TotalTokens ||
		src.InputTokens > dst.InputTokens ||
		src.OutputTokens > dst.OutputTokens ||
		src.EventCount > dst.EventCount ||
		(src.TokenUsageReliable && !dst.TokenUsageReliable) ||
		(strings.TrimSpace(src.LastStopAt) != "" && strings.TrimSpace(src.LastStopAt) != strings.TrimSpace(dst.LastStopAt)) ||
		(strings.TrimSpace(src.LastStopReason) != "" && strings.TrimSpace(src.LastStopReason) != strings.TrimSpace(dst.LastStopReason)) ||
		(strings.TrimSpace(src.LastStopDetail) != "" && strings.TrimSpace(src.LastStopDetail) != strings.TrimSpace(dst.LastStopDetail))
}

func cloneAutoIterationState(src *schema.AutoIterationState) *schema.AutoIterationState {
	if src == nil {
		return nil
	}
	cloned := *src
	cloned.AccountedRuns = append([]string(nil), src.AccountedRuns...)
	cloned.Breakdown = append([]schema.AutoIterationBreakdown(nil), src.Breakdown...)
	return &cloned
}
