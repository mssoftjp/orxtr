package orxtr

import (
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
)

func loadRunConfig(run *RunRecord) (Config, error) {
	cfg, err := LoadConfig(runConfigRoot(run), ConfigOverrides{
		DefaultProvider: run.Provider,
		DefaultRuleSet:  run.RuleSet,
		Model:           run.Model,
	})
	if err != nil {
		return Config{}, err
	}
	mission, err := loadMissionForRunConfig(run)
	if err != nil {
		return Config{}, err
	}
	if mission != nil {
		cfg = resolveMissionEvaluatorConfig(cfg, mission, configx.RunProviderHint(run.Provider))
	}
	return cfg, nil
}

func readDeps() supervision.ReadDeps {
	return supervision.ReadDeps{
		LoadConfig:       loadRunConfig,
		DefaultConfig:    DefaultConfig,
		Now:              time.Now,
		RecoverActiveRun: RecoverActiveRun,
		MarkStalled:      MarkStalled,
	}
}
