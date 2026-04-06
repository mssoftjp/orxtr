package mission

import (
	"strings"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func ResolvePhaseMaxRuns(phase schema.Phase) int {
	if phase.MaxRunsSet && phase.MaxRuns > 0 {
		return phase.MaxRuns
	}
	switch strings.TrimSpace(phase.Name) {
	case schema.PhaseBuiltinIntegrate:
		return 2
	}
	if strings.TrimSpace(phase.Mode) == schema.ModeInspect {
		return 2
	}
	// Keep mutate phases at 3 by default in orxtr. This intentionally differs
	// from orxtr2's tighter fix/check defaults because existing reroute and
	// integrate recovery flows depend on one additional mutate retry unless the
	// mission opts into a stricter max_runs explicitly.
	return 3
}
