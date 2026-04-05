package mission

import (
	"strings"

	"github.com/mssoftjp/orxtr/internal/schema"
)

const (
	MissionSettingSourcePhaseOverride = "phase override"
	MissionSettingSourceMission       = "mission default"
	MissionSettingSourceMissionTOML   = "mission TOML"
	MissionSettingSourceConfig        = "config mission default"
)

func ResolveMissionMaxAutoContinue(m *schema.Mission, defaults *schema.MissionDefaults) int {
	if missionMaxAutoContinueConfigured(m) {
		return m.MaxAutoContinue
	}
	if defaults != nil && defaults.MaxAutoContinue > 0 {
		return defaults.MaxAutoContinue
	}
	return 0
}

func MissionMaxAutoContinueSource(m *schema.Mission, defaults *schema.MissionDefaults) string {
	if source := storedMissionSettingSource(m, "max_auto_continue"); source != "" {
		return source
	}
	if missionMaxAutoContinueConfigured(m) {
		return MissionSettingSourceMissionTOML
	}
	if defaults != nil && defaults.MaxAutoContinue > 0 {
		return MissionSettingSourceConfig
	}
	return ""
}

func ResolvePhaseAutoContinueLimitWithDefaults(m *schema.Mission, phase schema.Phase, defaults *schema.MissionDefaults) int {
	if phaseMaxAutoContinueConfigured(phase) {
		return phase.MaxAutoContinue
	}
	return ResolveMissionMaxAutoContinue(m, defaults)
}

func PhaseAutoContinueSourceWithDefaults(m *schema.Mission, phase schema.Phase, defaults *schema.MissionDefaults) string {
	if phaseMaxAutoContinueConfigured(phase) {
		return MissionSettingSourcePhaseOverride
	}
	source := MissionMaxAutoContinueSource(m, defaults)
	switch source {
	case MissionSettingSourceMissionTOML:
		return MissionSettingSourceMission
	case MissionSettingSourceConfig:
		return MissionSettingSourceConfig
	default:
		return source
	}
}

func ResolveMissionTokenBudgetTotal(m *schema.Mission, defaults *schema.MissionDefaults) int {
	if missionTokenBudgetConfigured(m) {
		return m.TokenBudgetTotal
	}
	if defaults != nil && defaults.TokenBudgetTotal > 0 {
		return defaults.TokenBudgetTotal
	}
	return 0
}

func MissionTokenBudgetSource(m *schema.Mission, defaults *schema.MissionDefaults) string {
	if source := storedMissionSettingSource(m, "token_budget_total"); source != "" {
		return source
	}
	if missionTokenBudgetConfigured(m) {
		return MissionSettingSourceMissionTOML
	}
	if defaults != nil && defaults.TokenBudgetTotal > 0 {
		return MissionSettingSourceConfig
	}
	return ""
}

func ResolvePhaseTokenBudgetTotalWithDefaults(m *schema.Mission, phase schema.Phase, defaults *schema.MissionDefaults) int {
	if phaseTokenBudgetConfigured(phase) {
		return phase.TokenBudgetTotal
	}
	return ResolveMissionTokenBudgetTotal(m, defaults)
}

func MissionWithConfigDefaults(m *schema.Mission, defaults *schema.MissionDefaults) *schema.Mission {
	if m == nil {
		return nil
	}
	// Shallow clone only. Nested reference fields such as Phases share backing
	// storage with the original mission until a future change needs deep-copy
	// semantics for phase-level default injection.
	clone := *m
	sources := &schema.MissionEffectiveSources{}
	if missionMaxAutoContinueConfigured(&clone) {
		sources.MaxAutoContinue = MissionSettingSourceMissionTOML
	} else if defaults != nil && defaults.MaxAutoContinue > 0 {
		clone.MaxAutoContinue = defaults.MaxAutoContinue
		sources.MaxAutoContinue = MissionSettingSourceConfig
	}
	if missionTokenBudgetConfigured(&clone) {
		sources.TokenBudgetTotal = MissionSettingSourceMissionTOML
	} else if defaults != nil && defaults.TokenBudgetTotal > 0 {
		clone.TokenBudgetTotal = defaults.TokenBudgetTotal
		sources.TokenBudgetTotal = MissionSettingSourceConfig
	}
	if strings.TrimSpace(sources.MaxAutoContinue) != "" || strings.TrimSpace(sources.TokenBudgetTotal) != "" {
		clone.EffectiveSources = sources
	} else {
		clone.EffectiveSources = nil
	}
	return &clone
}

func storedMissionSettingSource(m *schema.Mission, key string) string {
	if m == nil || m.EffectiveSources == nil {
		return ""
	}
	switch key {
	case "max_auto_continue":
		return strings.TrimSpace(m.EffectiveSources.MaxAutoContinue)
	case "token_budget_total":
		return strings.TrimSpace(m.EffectiveSources.TokenBudgetTotal)
	default:
		return ""
	}
}

func missionMaxAutoContinueConfigured(m *schema.Mission) bool {
	return m != nil && (m.MaxAutoContinueSet || m.MaxAutoContinue > 0)
}

func missionTokenBudgetConfigured(m *schema.Mission) bool {
	return m != nil && (m.TokenBudgetTotalSet || m.TokenBudgetTotal > 0)
}

func phaseMaxAutoContinueConfigured(phase schema.Phase) bool {
	return phase.MaxAutoContinueSet || phase.MaxAutoContinue > 0
}

func phaseTokenBudgetConfigured(phase schema.Phase) bool {
	return phase.TokenBudgetTotalSet || phase.TokenBudgetTotal > 0
}
