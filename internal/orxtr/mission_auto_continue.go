package orxtr

import (
	"fmt"
	"strings"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
)

type missionPhaseAutoContinueSummary struct {
	PhaseName string `json:"phase_name"`
	Enabled   bool   `json:"enabled"`
	Limit     int    `json:"limit,omitempty"`
	Attempt   int    `json:"attempt,omitempty"`
	Source    string `json:"source,omitempty"`
}

func buildMissionPhaseAutoContinueSummary(m *Mission, phaseDef Phase, run *RunRecord) missionPhaseAutoContinueSummary {
	summary := missionPhaseAutoContinueSummary{
		Enabled: run != nil && run.AutoContinue,
	}
	if run != nil {
		summary.PhaseName = strings.TrimSpace(run.PhaseName)
		if run.AutoContinue {
			summary.Limit = run.AutoContinueLimit
			summary.Attempt = run.AutoContinueAttempt
		}
	}
	if summary.PhaseName == "" {
		summary.PhaseName = strings.TrimSpace(phaseDef.Name)
	}
	if summary.Enabled {
		summary.Source = missionpkg.PhaseAutoContinueSource(m, phaseDef)
		return summary
	}
	summary.Limit = missionpkg.ResolvePhaseAutoContinueLimit(m, phaseDef)
	if summary.Limit > 0 {
		summary.Enabled = true
		summary.Source = missionpkg.PhaseAutoContinueSource(m, phaseDef)
	}
	return summary
}

func missionPhaseAutoContinueText(summary missionPhaseAutoContinueSummary) string {
	if !summary.Enabled {
		return "provider continuation disabled"
	}
	text := "provider continuation enabled"
	switch {
	case summary.Limit > 0 && summary.Attempt > 0:
		text = fmt.Sprintf("provider continuation %d/%d", summary.Attempt, summary.Limit)
	case summary.Limit > 0:
		text = fmt.Sprintf("provider continuation limit=%d", summary.Limit)
	}
	if strings.TrimSpace(summary.Source) != "" {
		text += " (" + strings.TrimSpace(summary.Source) + ")"
	}
	return text
}
