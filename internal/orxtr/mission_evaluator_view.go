package orxtr

import (
	"fmt"
	"strings"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type missionEvaluatorView struct {
	Summary                       string `json:"summary,omitempty"`
	Enabled                       bool   `json:"enabled"`
	EnabledSource                 string `json:"enabled_source,omitempty"`
	Provider                      string `json:"provider,omitempty"`
	ProviderSource                string `json:"provider_source,omitempty"`
	PostRunEnabled                bool   `json:"post_run_enabled"`
	PostRunSource                 string `json:"post_run_source,omitempty"`
	PhaseCompletionEnabled        bool   `json:"phase_completion_enabled"`
	PhaseCompletionSource         string `json:"phase_completion_source,omitempty"`
	PhaseCompletionInactiveReason string `json:"phase_completion_inactive_reason,omitempty"`
	GateTriageEnabled             bool   `json:"gate_triage_enabled"`
	GateTriageSource              string `json:"gate_triage_source,omitempty"`
	ConflictTriageEnabled         bool   `json:"conflict_triage_enabled"`
	ConflictTriageSource          string `json:"conflict_triage_source,omitempty"`
	FailureTriageEnabled          bool   `json:"failure_triage_enabled"`
	FailureTriageSource           string `json:"failure_triage_source,omitempty"`
	StallRecoveryEnabled          bool   `json:"stall_recovery_enabled"`
	StallRecoverySource           string `json:"stall_recovery_source,omitempty"`
}

func missionEvaluatorViewForPhase(cfg Config, mission *Mission, phase Phase, run *RunRecord) missionEvaluatorView {
	snapshot := missionEvaluatorSnapshotForPhase(cfg, mission, phase, run)
	if snapshot == nil {
		return missionEvaluatorView{}
	}
	return missionEvaluatorViewFromSnapshot(snapshot)
}

func missionEvaluatorSnapshotForPhase(cfg Config, mission *Mission, phase Phase, run *RunRecord) *schema.EvaluatorResolutionSnapshot {
	phaseCount := -1
	if mission != nil {
		phaseCount = len(mission.Phases)
	}
	snapshot := configx.SnapshotMissionEvaluatorResolution(missionPhaseEvaluatorResolution(cfg, mission, phase, run), phaseCount)
	return &snapshot
}

func missionEvaluatorViewForStoredPhase(phase PhaseStatus) *missionEvaluatorView {
	if phase.ConfiguredEvaluator == nil {
		return nil
	}
	view := missionEvaluatorViewFromSnapshot(phase.ConfiguredEvaluator)
	return &view
}

func missionEvaluatorViewForResolution(resolution configx.MissionEvaluatorResolution, phaseCount int) missionEvaluatorView {
	snapshot := configx.SnapshotMissionEvaluatorResolution(resolution, phaseCount)
	return missionEvaluatorViewFromSnapshot(&snapshot)
}

func missionEvaluatorViewFromSnapshot(snapshot *schema.EvaluatorResolutionSnapshot) missionEvaluatorView {
	if snapshot == nil {
		return missionEvaluatorView{}
	}
	view := missionEvaluatorView{
		Enabled:                       snapshot.Enabled,
		EnabledSource:                 snapshot.EnabledSource,
		Provider:                      strings.TrimSpace(snapshot.Provider),
		ProviderSource:                snapshot.ProviderSource,
		PostRunEnabled:                snapshot.PostRunEnabled,
		PostRunSource:                 snapshot.PostRunSource,
		PhaseCompletionEnabled:        snapshot.PhaseCompletionEnabled,
		PhaseCompletionSource:         snapshot.PhaseCompletionSource,
		PhaseCompletionInactiveReason: snapshot.PhaseCompletionInactiveReason,
		GateTriageEnabled:             snapshot.GateTriageEnabled,
		GateTriageSource:              snapshot.GateTriageSource,
		ConflictTriageEnabled:         snapshot.ConflictTriageEnabled,
		ConflictTriageSource:          snapshot.ConflictTriageSource,
		FailureTriageEnabled:          snapshot.FailureTriageEnabled,
		FailureTriageSource:           snapshot.FailureTriageSource,
		StallRecoveryEnabled:          snapshot.StallRecoveryEnabled,
		StallRecoverySource:           snapshot.StallRecoverySource,
	}
	view.Summary = missionEvaluatorViewSummary(view)
	return view
}

func missionEvaluatorViewSummary(view missionEvaluatorView) string {
	enablement := missionEvaluatorSourceLabel(view.EnabledSource)
	if !view.Enabled {
		if enablement == "" {
			return "Disabled"
		}
		return fmt.Sprintf("Disabled (%s)", enablement)
	}

	provider := strings.TrimSpace(view.Provider)
	if provider == "" {
		provider = "Unknown"
	} else {
		provider = displayProviderName(provider)
	}
	parts := make([]string, 0, 4)
	if enablement != "" {
		parts = append(parts, enablement)
	}
	if providerNote := missionEvaluatorProviderNote(view.ProviderSource, view.EnabledSource); providerNote != "" {
		parts = append(parts, providerNote)
	}
	contextNote := missionEvaluatorContextNote(view)
	if contextNote != "" {
		parts = append(parts, contextNote)
	}
	if len(parts) == 0 {
		return "Enabled via " + provider
	}
	return fmt.Sprintf("Enabled via %s (%s)", provider, strings.Join(parts, "; "))
}

func missionEvaluatorSourceLabel(source string) string {
	switch source {
	case string(configx.EvaluatorResolutionSourceConfig):
		return "explicit config"
	case string(configx.EvaluatorResolutionSourceMissionOverride):
		return "explicit mission override"
	case string(configx.EvaluatorResolutionSourceMissionDefault):
		return "implicit mission default"
	case string(configx.EvaluatorResolutionSourcePhaseProvider):
		return "phase provider"
	case string(configx.EvaluatorResolutionSourceRunProvider):
		return "run provider"
	default:
		return ""
	}
}

func missionEvaluatorProviderNote(providerSource, enabledSource string) string {
	switch providerSource {
	case string(configx.EvaluatorResolutionSourceMissionOverride):
		return "provider from explicit mission override"
	case string(configx.EvaluatorResolutionSourceConfig):
		if enabledSource != string(configx.EvaluatorResolutionSourceConfig) {
			return "provider from explicit config"
		}
	case string(configx.EvaluatorResolutionSourcePhaseProvider):
		return "provider follows phase provider"
	case string(configx.EvaluatorResolutionSourceRunProvider):
		return "provider follows run provider"
	}
	return ""
}

func missionEvaluatorContextNote(view missionEvaluatorView) string {
	defaultSource := view.EnabledSource
	contexts := []struct {
		name           string
		enabled        bool
		source         string
		inactiveReason string
	}{
		{name: "Post-run check", enabled: view.PostRunEnabled, source: view.PostRunSource},
		{name: "Phase completion check", enabled: view.PhaseCompletionEnabled, source: view.PhaseCompletionSource, inactiveReason: view.PhaseCompletionInactiveReason},
		{name: "Gate resolution", enabled: view.GateTriageEnabled, source: view.GateTriageSource},
		{name: "Conflict resolution", enabled: view.ConflictTriageEnabled, source: view.ConflictTriageSource},
		{name: "Failure recovery", enabled: view.FailureTriageEnabled, source: view.FailureTriageSource},
		{name: "Stall recovery", enabled: view.StallRecoveryEnabled, source: view.StallRecoverySource},
	}
	allOn := true
	allDefault := true
	for _, context := range contexts {
		if !context.enabled || context.inactiveReason != "" {
			allOn = false
		}
		if context.source != defaultSource || context.inactiveReason != "" {
			allDefault = false
		}
	}
	if allOn && allDefault {
		return "all checks active"
	}
	parts := make([]string, 0, len(contexts))
	for _, context := range contexts {
		state := "on"
		if !context.enabled {
			state = "off"
		}
		part := context.name + ": " + state
		annotations := make([]string, 0, 2)
		if label := missionEvaluatorInactiveReasonLabel(context.inactiveReason); label != "" {
			annotations = append(annotations, label)
		}
		if label := missionEvaluatorSourceLabel(context.source); label != "" && context.source != defaultSource {
			annotations = append(annotations, label)
		}
		if len(annotations) > 0 {
			part += " [" + strings.Join(annotations, "; ") + "]"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " · ")
}

func missionEvaluatorInactiveReasonLabel(reason string) string {
	switch reason {
	case configx.EvaluatorInactiveReasonSinglePhase:
		return "single-phase mission"
	default:
		return ""
	}
}
