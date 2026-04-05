package orxtr

import (
	"strings"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/execution"
)

func missionEvaluatorResolution(cfg Config, mission *Mission, providerHint configx.EvaluatorProviderHint) configx.MissionEvaluatorResolution {
	if mission == nil {
		return configx.ResolveEvaluator(cfg)
	}
	return configx.ResolveMissionEvaluator(cfg, mission.Evaluator, providerHint)
}

func resolveMissionEvaluatorConfig(cfg Config, mission *Mission, providerHint configx.EvaluatorProviderHint) Config {
	cfg.Evaluator = missionEvaluatorResolution(cfg, mission, providerHint).Config
	return cfg
}

func missionPhaseProvider(cfg Config, phase Phase) string {
	return strings.TrimSpace(execution.PickString(phase.Provider, cfg.DefaultProvider))
}

func missionPhaseEvaluatorResolution(cfg Config, mission *Mission, phase Phase, run *RunRecord) configx.MissionEvaluatorResolution {
	if run != nil && strings.TrimSpace(run.Provider) != "" {
		return missionEvaluatorResolution(cfg, mission, configx.RunProviderHint(run.Provider))
	}
	return missionEvaluatorResolution(cfg, mission, configx.PhaseProviderHint(missionPhaseProvider(cfg, phase)))
}

func loadMissionForRunConfig(run *RunRecord) (*Mission, error) {
	if run == nil || strings.TrimSpace(run.MissionPath) == "" {
		return nil, nil
	}
	store, err := openStore()
	if err == nil {
		defer store.Close()
		if snapshot, readErr := loadMissionSnapshot(store, run); readErr == nil && snapshot != nil {
			return snapshot, nil
		}
	}
	return nil, nil
}

func loadMissionForMissionRunConfig(missionRun *MissionRun) (*Mission, error) {
	if missionRun == nil || strings.TrimSpace(missionRun.MissionPath) == "" {
		return nil, nil
	}
	store, err := openStore()
	if err == nil {
		defer store.Close()
		if snapshot, readErr := loadMissionSnapshotForMissionRun(store, missionRun); readErr == nil && snapshot != nil {
			return snapshot, nil
		}
	}
	return nil, nil
}
