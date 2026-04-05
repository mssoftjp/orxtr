package missionrun

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

// ResolveLeafRun follows continuation links and returns the latest reachable run.
func ResolveLeafRun(ctx context.Context, store *storepkg.Store, run *schema.RunRecord) (*schema.RunRecord, error) {
	if store == nil || run == nil {
		return run, nil
	}
	current, err := store.GetRun(ctx, run.RunID)
	if err == nil && current != nil {
		run = current
	}
	seen := map[string]struct{}{}
	current = run
	for current != nil {
		runID := strings.TrimSpace(current.RunID)
		if runID != "" {
			if _, ok := seen[runID]; ok {
				return current, errs.Wrap(errs.CodeContinuationCycle, "continuation cycle detected at run "+strconv.Quote(runID), nil)
			}
			seen[runID] = struct{}{}
		}
		nextID := strings.TrimSpace(current.ContinuedByRunID)
		if nextID == "" {
			return current, nil
		}
		next, err := store.GetRun(ctx, nextID)
		if err != nil {
			if errs.Code(err) == errs.CodeRunNotFound {
				return current, nil
			}
			return current, err
		}
		current = next
	}
	return run, nil
}

// AdvancePhaseRun updates a running mission to point at the latest scheduled phase run.
func AdvancePhaseRun(ctx context.Context, store *storepkg.Store, target *schema.RunRecord, next *schema.RunRecord, at time.Time) error {
	if store == nil || target == nil || next == nil {
		return nil
	}
	missionRunID := strings.TrimSpace(target.MissionRunID)
	if missionRunID == "" || target.PhaseIndex < 0 {
		return nil
	}
	missionRun, err := store.GetMissionRun(ctx, missionRunID)
	if err != nil || missionRun == nil {
		return err
	}
	if target.PhaseIndex >= len(missionRun.Phases) {
		return nil
	}
	phase := &missionRun.Phases[target.PhaseIndex]
	currentRunID := strings.TrimSpace(phase.RunID)
	targetRunID := strings.TrimSpace(target.RunID)
	nextRunID := strings.TrimSpace(next.RunID)
	if nextRunID == "" {
		return nil
	}
	switch {
	case currentRunID == "", currentRunID == targetRunID, currentRunID == nextRunID:
	default:
		return nil
	}
	phase.RunID = nextRunID
	if phase.Status == "" || phase.Status == schema.PhaseStatusFailed {
		phase.Status = schema.PhaseStatusRunning
	}
	if missionRun.CurrentPhase == target.PhaseIndex {
		missionRun.Status = schema.MissionRunRunning
		missionRun.CompletedAt = ""
	}
	missionRun.UpdatedAt = schema.NowRFC3339(at)
	return missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{})
}
