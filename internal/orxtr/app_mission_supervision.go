package orxtr

import (
	"context"
	"os"
	"strings"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	phasepkg "github.com/mssoftjp/orxtr/internal/phase"
)

func (a *App) superviseMissionRun(ctx context.Context, missionRunID string) error {
	store, err := openStore()
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	missionRun, err := store.GetMissionRun(ctx, missionRunID)
	if err != nil {
		return err
	}
	action := missionRun.PendingAction
	feedback := missionRun.PendingFeedback
	supervisorPID := os.Getpid()
	missionRun.SupervisorPID = supervisorPID
	missionRun.PendingAction = ""
	missionRun.PendingFeedback = ""
	missionRun.UpdatedAt = nowRFC3339(timeNow())
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		return err
	}
	defer func() {
		if err == nil {
			return
		}
		recovered, recoverErr := recoverMissionRunForSupervisorError(ctx, store, missionRunID, supervisorPID)
		if recoverErr != nil || recovered == nil {
			recovered, recoverErr = forcePauseMissionRunAfterSupervisorError(ctx, store, missionRunID)
		}
		if recoverErr != nil || recovered == nil || !recovered.Detached {
			return
		}
		if recovered.Status != MissionRunRunning || recovered.PendingAction == "" {
			_ = notifyDetachedMissionRun(ctx, recovered)
		}
	}()
	if err = writeMissionDetachStartupAck(); err != nil {
		return err
	}
	missionSnapshot, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		return err
	}
	cfg, workspace, err := loadMissionRuntimeConfigAndWorkspace(missionRun)
	if err != nil {
		return err
	}

	final, err := detachedMissionAction(ctx, store, missionRun, action, feedback, missionSnapshot, cfg, workspace, a)
	if err != nil {
		return err
	}
	if final != nil {
		final.SupervisorPID = 0
		final.PendingAction = ""
		final.PendingFeedback = ""
		final.UpdatedAt = nowRFC3339(timeNow())
		if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, final, nil, missionpkg.ArtifactDeps{}); err != nil {
			return err
		}
		if _, err := a.adoptCompletedRecoveryMission(ctx, store, final, missionSnapshot); err != nil {
			return err
		}
		if final.Detached {
			_ = notifyDetachedMissionRun(ctx, final)
		}
	}
	return nil
}

func recoverMissionRunForSupervisorError(ctx context.Context, store *Store, missionRunID string, supervisorPID int) (*MissionRun, error) {
	if store == nil || strings.TrimSpace(missionRunID) == "" {
		return nil, nil
	}
	missionRun, err := store.GetMissionRun(ctx, missionRunID)
	if err != nil {
		return nil, err
	}
	return recoverMissionRunForReadWithStaleSupervisor(ctx, store, missionRun, missionRun.SupervisorPID > 0 && missionRun.SupervisorPID == supervisorPID)
}

func forcePauseMissionRunAfterSupervisorError(ctx context.Context, store *Store, missionRunID string) (*MissionRun, error) {
	if store == nil || strings.TrimSpace(missionRunID) == "" {
		return nil, nil
	}
	missionRun, err := store.GetMissionRun(ctx, missionRunID)
	if err != nil {
		return nil, err
	}
	if missionRun.Status != MissionRunRunning {
		return missionRun, nil
	}
	return pauseMissionRunForReadRecovery(ctx, store, missionRun, missionRunRecoveryReasonForSupervisorError(missionRun))
}

func detachedMissionAction(ctx context.Context, store *Store, missionRun *MissionRun, action string, feedback string, missionSnapshot *Mission, cfg Config, workspace WorkspaceInfo, a *App) (*MissionRun, error) {
	input := phasepkg.ResumeInput{
		MissionRun: missionRun,
		Mission:    missionSnapshot,
		Config:     cfg,
		Workspace:  workspace,
	}
	switch action {
	case "":
		return phasepkg.ContinueMissionRun(ctx, store, input, phaseExecutorDeps(a, nil))
	case "approve":
		return phasepkg.ResumeMission(ctx, store, input, phaseExecutorDeps(a, nil))
	case "continue":
		input.Feedback = feedback
		input.RetryCurrentPhase = missionRun.Status == MissionRunPausedFailure
		return phasepkg.ResumeMission(ctx, store, input, phaseExecutorDeps(a, nil))
	case "accept_suggestion":
		input.Feedback = feedback
		input.UseDriftSuggestion = true
		return phasepkg.ResumeMission(ctx, store, input, phaseExecutorDeps(a, nil))
	case "ignore_drift":
		input.IgnoreDrift = true
		return phasepkg.ResumeMission(ctx, store, input, phaseExecutorDeps(a, nil))
	case "reject":
		input.Feedback = feedback
		input.RetryCurrentPhase = true
		return phasepkg.ResumeMission(ctx, store, input, phaseExecutorDeps(a, nil))
	case "skip":
		return phasepkg.SkipMission(ctx, store, input, phaseExecutorDeps(a, nil))
	default:
		return nil, Wrap(CodeConfigInvalid, "unknown pending mission action", nil)
	}
}
