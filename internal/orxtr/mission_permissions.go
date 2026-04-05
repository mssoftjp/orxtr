package orxtr

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/permx"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func missionPhasePermissionCheck(cfg Config, phase Phase) (schema.PermissionEvaluation, schema.PermissionRequirementCheck, error) {
	if err := schema.ValidatePermissionCapabilities(phase.Requires); err != nil {
		return schema.PermissionEvaluation{}, schema.PermissionRequirementCheck{}, Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q %v", phase.Name, err), nil)
	}
	providerName := execution.PickString(phase.Provider, cfg.DefaultProvider)
	if providerName == "" {
		providerName = schema.ProviderCodex
	}
	mode := strings.TrimSpace(phase.Mode)
	eval := permx.EvaluateProviderPermissions(providerName, cfg, mode)
	eval.Provider = providerName
	eval.Mode = mode
	required := schema.ResolvePhasePermissionRequirements(phase)
	return eval, eval.Check(required), nil
}

func missionPermissionWarnings(cfg Config, m *Mission) ([]string, error) {
	if m == nil {
		return nil, nil
	}
	warnings := make([]string, 0)
	for _, phase := range m.Phases {
		eval, check, err := missionPhasePermissionCheck(cfg, phase)
		if err != nil {
			return nil, err
		}
		switch check.Status {
		case schema.PermissionCheckInsufficient:
			return nil, missionPhasePermissionError(phase, eval, check)
		case schema.PermissionCheckUnknown, schema.PermissionCheckUnsupported:
			warnings = append(warnings, missionPhasePermissionWarning(phase, eval, check))
		}
	}
	return dedupeMissionValidationWarnings(warnings), nil
}

func missionPhasePermissionWarning(phase Phase, eval schema.PermissionEvaluation, check schema.PermissionRequirementCheck) string {
	required := formatPermissionCaps(check.Required)
	effective := formatPermissionCaps(check.EffectiveCapabilities)
	switch check.Status {
	case schema.PermissionCheckUnknown:
		return fmt.Sprintf("phase %q requires [%s] but provider %q effective capabilities are unverifiable in non-interactive mode; mutate phases may fail at runtime", phase.Name, required, eval.Provider)
	case schema.PermissionCheckUnsupported:
		unsupported := formatPermissionCaps(check.UnsupportedCapabilities)
		return fmt.Sprintf("phase %q requires [%s] but provider %q does not support capability %s; phase may not function as intended", phase.Name, required, eval.Provider, unsupported)
	default:
		return fmt.Sprintf("phase %q requires [%s] but provider %q effective capabilities are [%s]", phase.Name, required, eval.Provider, effective)
	}
}

func missionPhasePermissionError(phase Phase, eval schema.PermissionEvaluation, check schema.PermissionRequirementCheck) error {
	return Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q requires [%s] but provider %q effective capabilities are [%s]", phase.Name, formatPermissionCaps(check.Required), eval.Provider, formatPermissionCaps(check.EffectiveCapabilities)), nil)
}

func formatPermissionCaps(values []schema.PermissionCapability) string {
	if len(values) == 0 {
		return ""
	}
	text := make([]string, 0, len(values))
	for _, value := range schema.NormalizePermissionCapabilities(values) {
		text = append(text, string(value))
	}
	return strings.Join(text, ", ")
}
