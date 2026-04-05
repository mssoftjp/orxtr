package configx

import (
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type EvaluatorResolutionSource string

const (
	EvaluatorResolutionSourceConfig          EvaluatorResolutionSource = "config"
	EvaluatorResolutionSourceMissionOverride EvaluatorResolutionSource = "mission_override"
	EvaluatorResolutionSourceMissionDefault  EvaluatorResolutionSource = "mission_default"
	EvaluatorResolutionSourcePhaseProvider   EvaluatorResolutionSource = "phase_provider"
	EvaluatorResolutionSourceRunProvider     EvaluatorResolutionSource = "run_provider"
)

const EvaluatorInactiveReasonSinglePhase = "single_phase_mission"

type EvaluatorProviderHint struct {
	Provider string
	Source   EvaluatorResolutionSource
}

type MissionEvaluatorResolution struct {
	Config                schema.EvaluatorConfig
	EnabledSource         EvaluatorResolutionSource
	ProviderSource        EvaluatorResolutionSource
	PostRunSource         EvaluatorResolutionSource
	PhaseCompletionSource EvaluatorResolutionSource
	GateTriageSource      EvaluatorResolutionSource
	ConflictTriageSource  EvaluatorResolutionSource
	FailureTriageSource   EvaluatorResolutionSource
	StallRecoverySource   EvaluatorResolutionSource
}

func ResolveEvaluator(cfg schema.Config) MissionEvaluatorResolution {
	return MissionEvaluatorResolution{
		Config:                cfg.Evaluator,
		EnabledSource:         EvaluatorResolutionSourceConfig,
		ProviderSource:        EvaluatorResolutionSourceConfig,
		PostRunSource:         EvaluatorResolutionSourceConfig,
		PhaseCompletionSource: EvaluatorResolutionSourceConfig,
		GateTriageSource:      EvaluatorResolutionSourceConfig,
		ConflictTriageSource:  EvaluatorResolutionSourceConfig,
		FailureTriageSource:   EvaluatorResolutionSourceConfig,
		StallRecoverySource:   EvaluatorResolutionSourceConfig,
	}
}

func ResolveMissionEvaluator(cfg schema.Config, override *schema.EvaluatorConfigOverride, providerHint EvaluatorProviderHint) MissionEvaluatorResolution {
	resolution := ResolveEvaluator(cfg)
	resolution.Config.Enabled = true
	if !cfg.Evaluator.EnabledExplicit {
		resolution.EnabledSource = EvaluatorResolutionSourceMissionDefault
		resolution.PostRunSource = EvaluatorResolutionSourceMissionDefault
		resolution.PhaseCompletionSource = EvaluatorResolutionSourceMissionDefault
		resolution.GateTriageSource = EvaluatorResolutionSourceMissionDefault
		resolution.ConflictTriageSource = EvaluatorResolutionSourceMissionDefault
		resolution.FailureTriageSource = EvaluatorResolutionSourceMissionDefault
		resolution.StallRecoverySource = EvaluatorResolutionSourceMissionDefault
	}
	if !cfg.Evaluator.ProviderExplicit {
		if hint := strings.TrimSpace(providerHint.Provider); hint != "" {
			resolution.Config.Provider = hint
			if providerHint.Source != "" {
				resolution.ProviderSource = providerHint.Source
			} else {
				resolution.ProviderSource = EvaluatorResolutionSourceMissionDefault
			}
		}
	}
	if override == nil {
		return resolution
	}
	if override.Provider != nil {
		resolution.Config.Provider = *override.Provider
		resolution.ProviderSource = EvaluatorResolutionSourceMissionOverride
	}
	if override.Model != nil {
		resolution.Config.Model = *override.Model
	}
	if override.Effort != nil {
		resolution.Config.Effort = *override.Effort
	}
	if override.TimeoutSeconds != nil {
		resolution.Config.TimeoutSeconds = *override.TimeoutSeconds
	}
	if override.PostRun != nil && override.PostRun.Enabled != nil {
		resolution.Config.PostRun.Enabled = *override.PostRun.Enabled
		resolution.PostRunSource = EvaluatorResolutionSourceMissionOverride
	}
	if override.PhaseCompletion != nil && override.PhaseCompletion.Enabled != nil {
		resolution.Config.PhaseCompletion.Enabled = *override.PhaseCompletion.Enabled
		resolution.PhaseCompletionSource = EvaluatorResolutionSourceMissionOverride
	}
	if override.GateTriage != nil && override.GateTriage.Enabled != nil {
		resolution.Config.GateTriage.Enabled = *override.GateTriage.Enabled
		resolution.GateTriageSource = EvaluatorResolutionSourceMissionOverride
	}
	if override.ConflictTriage != nil && override.ConflictTriage.Enabled != nil {
		resolution.Config.ConflictTriage.Enabled = *override.ConflictTriage.Enabled
		resolution.ConflictTriageSource = EvaluatorResolutionSourceMissionOverride
	}
	if override.FailureTriage != nil && override.FailureTriage.Enabled != nil {
		resolution.Config.FailureTriage.Enabled = *override.FailureTriage.Enabled
		resolution.FailureTriageSource = EvaluatorResolutionSourceMissionOverride
	}
	if override.StallRecovery != nil && override.StallRecovery.Enabled != nil {
		resolution.Config.StallRecovery.Enabled = *override.StallRecovery.Enabled
		resolution.StallRecoverySource = EvaluatorResolutionSourceMissionOverride
	}
	return resolution
}

func SnapshotMissionEvaluatorResolution(resolution MissionEvaluatorResolution, phaseCount int) schema.EvaluatorResolutionSnapshot {
	snapshot := schema.EvaluatorResolutionSnapshot{
		Enabled:                resolution.Config.Enabled,
		EnabledSource:          string(resolution.EnabledSource),
		Provider:               strings.TrimSpace(resolution.Config.Provider),
		ProviderSource:         string(resolution.ProviderSource),
		PostRunEnabled:         resolution.Config.PostRun.Enabled,
		PostRunSource:          string(resolution.PostRunSource),
		PhaseCompletionEnabled: resolution.Config.PhaseCompletion.Enabled,
		PhaseCompletionSource:  string(resolution.PhaseCompletionSource),
		GateTriageEnabled:      resolution.Config.GateTriage.Enabled,
		GateTriageSource:       string(resolution.GateTriageSource),
		ConflictTriageEnabled:  resolution.Config.ConflictTriage.Enabled,
		ConflictTriageSource:   string(resolution.ConflictTriageSource),
		FailureTriageEnabled:   resolution.Config.FailureTriage.Enabled,
		FailureTriageSource:    string(resolution.FailureTriageSource),
		StallRecoveryEnabled:   resolution.Config.StallRecovery.Enabled,
		StallRecoverySource:    string(resolution.StallRecoverySource),
	}
	if phaseCount >= 0 && phaseCount <= 1 && snapshot.PhaseCompletionEnabled {
		snapshot.PhaseCompletionEnabled = false
		snapshot.PhaseCompletionInactiveReason = EvaluatorInactiveReasonSinglePhase
	}
	return snapshot
}

func ResolveMissionEvaluatorSnapshot(cfg schema.Config, override *schema.EvaluatorConfigOverride, providerHint EvaluatorProviderHint, phaseCount int) schema.EvaluatorResolutionSnapshot {
	return SnapshotMissionEvaluatorResolution(ResolveMissionEvaluator(cfg, override, providerHint), phaseCount)
}

func PhaseProviderHint(provider string) EvaluatorProviderHint {
	return EvaluatorProviderHint{
		Provider: strings.TrimSpace(provider),
		Source:   EvaluatorResolutionSourcePhaseProvider,
	}
}

func RunProviderHint(provider string) EvaluatorProviderHint {
	return EvaluatorProviderHint{
		Provider: strings.TrimSpace(provider),
		Source:   EvaluatorResolutionSourceRunProvider,
	}
}
