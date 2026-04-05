package phase

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/missionrun"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func finalizePhaseRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (*schema.RunRecord, bool, error) {
	if missionRun == nil || run == nil {
		return run, false, nil
	}
	leafRun, err := missionrun.ResolveLeafRun(ctx, store, run)
	if err != nil {
		return nil, false, err
	}
	run = leafRun
	missionRun.Phases[phaseIndex].RunID = run.RunID
	applyPhaseRunSnapshot(missionRun, phaseIndex, run)
	if missionRun.Status == schema.MissionRunPausedCheckpoint || missionRun.Status == schema.MissionRunPausedDrift {
		return run, true, nil
	}
	if !live.IsDone(run) {
		finalRun, handled, paused, err := maybeAutoRetryFailedPhaseRun(ctx, store, missionRun, run, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn)
		if err != nil {
			return nil, false, err
		}
		if handled {
			return finalRun, paused, nil
		}
		if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusFailed, schema.MissionRunPausedFailure, summarizeRunFailure(run), deps, nowFn); err != nil {
			return nil, false, err
		}
		return run, true, nil
	}
	if _, err := captureAndPersistPhaseArtifacts(ctx, store, missionRun, run, phaseIndex, phaseDef, deps, nowFn); err != nil {
		return nil, false, err
	}
	finalRun, phasePaused, err := maybeReviewPhaseCompletion(ctx, store, missionRun, run, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn)
	if err != nil {
		return nil, false, err
	}
	finalRun, err = missionrun.ResolveLeafRun(ctx, store, finalRun)
	if err != nil {
		return nil, false, err
	}
	missionRun.Phases[phaseIndex].RunID = finalRun.RunID
	applyPhaseRunSnapshot(missionRun, phaseIndex, finalRun)
	if phasePaused || missionRun.Status == schema.MissionRunPausedFailure || missionRun.Status == schema.MissionRunPausedCheckpoint || missionRun.Status == schema.MissionRunPausedDrift {
		return finalRun, true, nil
	}
	if !live.IsDone(finalRun) {
		retriedRun, handled, paused, err := maybeAutoRetryFailedPhaseRun(ctx, store, missionRun, finalRun, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn)
		if err != nil {
			return nil, false, err
		}
		if handled {
			return retriedRun, paused, nil
		}
		if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusFailed, schema.MissionRunPausedFailure, summarizeRunFailure(finalRun), deps, nowFn); err != nil {
			return nil, false, err
		}
		return finalRun, true, nil
	}
	if _, err := captureAndPersistPhaseArtifacts(ctx, store, missionRun, finalRun, phaseIndex, phaseDef, deps, nowFn); err != nil {
		return nil, false, err
	}
	missionRun.Phases[phaseIndex].Status = schema.PhaseStatusCompleted
	applyPhaseRunSnapshot(missionRun, phaseIndex, finalRun)
	missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
		return nil, false, err
	}
	return finalRun, false, nil
}

func captureAndPersistPhaseArtifacts(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, phaseIndex int, phaseDef schema.Phase, deps ExecutorDeps, nowFn func() time.Time) ([]string, error) {
	if run == nil {
		return nil, nil
	}
	foundArtifacts, err := capturePhaseArtifacts(store, run, phaseDef, deps)
	if err != nil {
		return nil, err
	}
	if err := persistRunArtifactObservations(ctx, store, run, foundArtifacts, nowFn); err != nil {
		return nil, err
	}
	if missionRun != nil && phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		missionRun.Phases[phaseIndex].Artifacts = foundArtifacts
		missionRun.Phases[phaseIndex].ProviderVerdicts = projectProviderVerdicts(run)
		if err := persistMissionArtifactManifest(store, missionRun, run.RunID, foundArtifacts, deps); err != nil {
			return nil, err
		}
	}
	return foundArtifacts, nil
}

func projectProviderVerdicts(run *schema.RunRecord) []schema.PhaseArtifactVerdictStatus {
	if run == nil || run.Result == nil || len(run.Result.ArtifactVerdicts) == 0 {
		return nil
	}
	names := make([]string, 0, len(run.Result.ArtifactVerdicts))
	for name := range run.Result.ArtifactVerdicts {
		names = append(names, name)
	}
	sort.Strings(names)
	projected := make([]schema.PhaseArtifactVerdictStatus, 0, len(names))
	for _, name := range names {
		verdict := run.Result.ArtifactVerdicts[name]
		projected = append(projected, schema.PhaseArtifactVerdictStatus{
			Artifact: name,
			Status:   verdict.Status,
			Summary:  verdict.Summary,
			Reasons:  append([]string(nil), verdict.Reasons...),
		})
	}
	if len(projected) == 0 {
		return nil
	}
	return projected
}

func maybeAutoRetryFailedPhaseRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (*schema.RunRecord, bool, bool, error) {
	decision := maybeAssessFailurePause(ctx, store, run, m, phaseDef, cfg, deps)
	applyFailureTriageSummary(missionRun, phaseIndex, decision)
	appendFailureTriageDecision(store, run, deps, nowFn, decision)
	route := failureTriageRouteForRun(run, decision)
	if route.Action != "retry" {
		return run, false, false, nil
	}
	prepared, err := preparePhaseContinuationRetry(ctx, store, missionRun, run, phaseIndex, cfg, workspace, deps, nowFn, "phase failure", schema.AutoIterationMechanismProviderContinuation, route.Prompt)
	if err != nil {
		return nil, false, false, err
	}
	if prepared.NextRun == nil {
		appendFailureTriageRoutingDecision(store, run, deps, nowFn, "retry_unavailable", route, prepared.PauseMessage)
		return run, false, false, nil
	}
	appendFailureTriageRoutingDecision(store, run, deps, nowFn, "retry_scheduled", route, prepared.NextRun.RunID)
	warnLines(prepared.WarningLines, deps.Warn)
	retriedRun, err := executePhaseRunChain(ctx, store, prepared.NextRun, missionRun, m, phaseDef, phaseIndex, cfg, workspace, deps)
	if err != nil {
		return nil, false, false, err
	}
	if missionRun.Status == schema.MissionRunPausedCheckpoint || missionRun.Status == schema.MissionRunPausedDrift {
		return retriedRun, true, true, nil
	}
	finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, retriedRun, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn)
	if err != nil {
		return nil, false, false, err
	}
	return finalRun, true, paused, nil
}

func persistMissionArtifactManifest(store *storepkg.Store, missionRun *schema.MissionRun, runID string, artifacts []string, deps ExecutorDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	manifest, err := mission.LoadArtifactManifestLocalFirst(store, missionRun)
	if err != nil {
		return err
	}
	if manifest == nil {
		manifest = mission.NewArtifactManifest(missionRun.MissionRunID)
	}
	for _, name := range artifacts {
		manifest.Set(name, runID)
	}
	return persistArtifactManifestState(store, missionRun, manifest, deps)
}

func persistRunArtifactObservations(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, artifacts []string, nowFn func() time.Time) error {
	if store == nil || run == nil || strings.TrimSpace(run.MissionRunID) == "" || len(artifacts) == 0 {
		return nil
	}
	updated := *run
	changed := append([]string(nil), updated.ChangedPaths...)
	modified := append([]string(nil), updated.ModifiedByRun...)
	for _, name := range artifacts {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		relPath := filepath.ToSlash(filepath.Join(".orxtr", "runtime", "missions", strings.TrimSpace(run.MissionRunID), "artifacts", name))
		changed = appendObservedPath(changed, relPath)
		modified = appendObservedPath(modified, relPath)
	}
	updated.ChangedPaths = changed
	updated.ModifiedByRun = modified
	if nowFn != nil {
		updated.UpdatedAt = schema.NowRFC3339(nowFn())
	}
	if err := store.UpsertRun(ctx, &updated); err != nil {
		return err
	}
	*run = updated
	return nil
}

func appendObservedPath(paths []string, path string) []string {
	path = filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	if path == "." || path == "" {
		return paths
	}
	for _, existing := range paths {
		if filepath.ToSlash(filepath.Clean(strings.TrimSpace(existing))) == path {
			return paths
		}
	}
	return append(paths, path)
}
