package orxtr

import (
	"context"
	"strings"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	phasepkg "github.com/mssoftjp/orxtr/internal/phase"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func (a *App) adoptCompletedRecoveryMission(ctx context.Context, store *Store, missionRun *MissionRun, mission *Mission) (*MissionRun, error) {
	if a == nil || store == nil || missionRun == nil || mission == nil || mission.Recovery == nil {
		return missionRun, nil
	}
	if missionRun.Status != MissionRunCompleted {
		return missionRun, nil
	}
	parentMissionRunID := strings.TrimSpace(mission.Recovery.ParentMissionRunID)
	artifactName := strings.TrimSpace(mission.Recovery.Artifact)
	if parentMissionRunID == "" || artifactName == "" {
		return missionRun, nil
	}
	artifactRunID, err := missionRecoveryArtifactRunID(store, missionRun, artifactName)
	if err != nil || strings.TrimSpace(artifactRunID) == "" {
		return missionRun, err
	}
	parent, err := store.GetMissionRun(ctx, parentMissionRunID)
	if err != nil {
		return missionRun, err
	}
	parentPhaseIndex := mission.Recovery.ParentPhaseIndex
	if parentPhaseIndex < 0 || parentPhaseIndex >= len(parent.Phases) {
		return missionRun, nil
	}
	parentSnapshot, err := loadMissionSnapshotForMissionRun(store, parent)
	if err != nil {
		return missionRun, err
	}
	parent, err = adoptRecoveryArtifactIntoParent(ctx, store, parent, parentPhaseIndex, artifactName, artifactRunID)
	if err != nil || parent == nil {
		return missionRun, err
	}
	if parent.Detached {
		parent.SupervisorPID = 0
		parent.UpdatedAt = nowRFC3339(timeNow())
		if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, parent, nil, missionpkg.ArtifactDeps{}); err != nil {
			return missionRun, err
		}
		if a.missionDetachRunner != nil {
			if err := a.missionDetachRunner(parent.MissionRunID); err != nil {
				return missionRun, err
			}
		} else if err := spawnDetachedMissionSupervisor(parent.MissionRunID, missionDetachSpawnDeps()); err != nil {
			return missionRun, err
		}
		return missionRun, nil
	}
	cfg, workspace, err := loadMissionRuntimeConfigAndWorkspace(parent)
	if err != nil {
		return missionRun, err
	}
	if _, err := phasepkg.ContinueMissionRun(ctx, store, phasepkg.ResumeInput{
		MissionRun: parent,
		Mission:    parentSnapshot,
		Config:     cfg,
		Workspace:  workspace,
	}, phaseExecutorDeps(a, nil)); err != nil {
		return missionRun, err
	}
	return missionRun, nil
}

func missionRecoveryArtifactRunID(store *Store, missionRun *MissionRun, artifactName string) (string, error) {
	if store == nil || missionRun == nil {
		return "", nil
	}
	manifest, err := missionpkg.LoadArtifactManifestLocalFirst(store, missionRun)
	if err != nil || manifest == nil {
		return "", err
	}
	return strings.TrimSpace(manifest.RunIDFor(artifactName)), nil
}

func adoptRecoveryArtifactIntoParent(ctx context.Context, store *Store, parent *MissionRun, phaseIndex int, artifactName, artifactRunID string) (*MissionRun, error) {
	if store == nil || parent == nil || phaseIndex < 0 || phaseIndex >= len(parent.Phases) {
		return parent, nil
	}
	err := store.WithMissionRunLock(parent.WorkspaceID, parent.MissionRunID, func() error {
		current, err := store.GetMissionRun(ctx, parent.MissionRunID)
		if err != nil {
			return err
		}
		if phaseIndex < 0 || phaseIndex >= len(current.Phases) {
			parent = current
			return nil
		}
		current.CurrentPhase = phaseIndex
		current.Status = MissionRunRunning
		current.CompletedAt = ""
		current.PendingAction = ""
		current.PendingFeedback = ""
		current.RecoveryReason = schema.MissionRecoveryReasonRecoveryMissionAdopted
		current.TransitionState = schema.MissionTransitionPhaseHandoffPending
		current.TransitionUpdatedAt = nowRFC3339(timeNow())
		current.Phases[phaseIndex].Status = PhaseStatusCompleted
		current.Phases[phaseIndex].RunID = strings.TrimSpace(artifactRunID)
		if !containsString(current.Phases[phaseIndex].Artifacts, artifactName) {
			current.Phases[phaseIndex].Artifacts = append(current.Phases[phaseIndex].Artifacts, artifactName)
		}
		manifest, err := missionpkg.LoadArtifactManifestLocalFirst(store, current)
		if err != nil {
			return err
		}
		if manifest == nil {
			manifest = missionpkg.NewArtifactManifest(current.MissionRunID)
		}
		manifest.Set(artifactName, artifactRunID)
		if err := missionpkg.PersistArtifactManifestLocalFirst(store, current, manifest, nil, missionpkg.ArtifactDeps{}); err != nil {
			return err
		}
		current.UpdatedAt = nowRFC3339(timeNow())
		if err := missionpkg.PersistMissionRunLocalFirstUnlocked(ctx, store, current, nil, missionpkg.ArtifactDeps{}); err != nil {
			return err
		}
		parent = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return parent, nil
}

func containsString(items []string, target string) bool {
	target = strings.TrimSpace(target)
	for _, item := range items {
		if strings.TrimSpace(item) == target {
			return true
		}
	}
	return false
}
