package mission

import (
	"strings"

	"github.com/mssoftjp/orxtr/internal/schema"
)

// ResolvePhaseAutoContinueLimit returns the effective auto-continue limit for a
// phase, preferring the phase-level override when it is set.
func ResolvePhaseAutoContinueLimit(m *schema.Mission, phase schema.Phase) int {
	return ResolvePhaseAutoContinueLimitWithDefaults(m, phase, nil)
}

// PhaseAutoContinueSource explains which mission setting produced the effective
// phase auto-continue limit.
func PhaseAutoContinueSource(m *schema.Mission, phase schema.Phase) string {
	return PhaseAutoContinueSourceWithDefaults(m, phase, nil)
}

func PhaseUsesMissionAutoContinueDefault(m *schema.Mission, phase schema.Phase) bool {
	return m != nil && m.MaxAutoContinue > 0 && strings.TrimSpace(PhaseAutoContinueSource(m, phase)) == "mission default"
}
