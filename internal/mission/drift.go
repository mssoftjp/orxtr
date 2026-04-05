package mission

import (
	"fmt"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func validateDriftPolicy(dp *schema.DriftPolicy, field string) error {
	if dp == nil {
		return nil
	}
	if dp.EvaluateEveryNTurns < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.evaluate_every_n_turns must be >= 0", field), nil)
	}
	if dp.MaxDriftScore < 0 || dp.MaxDriftScore > 5 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.max_drift_score must be between 0 and 5", field), nil)
	}
	if dp.MaxAutoCorrections < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.max_auto_corrections must be >= 0", field), nil)
	}
	switch mode := strings.TrimSpace(dp.Mode); mode {
	case "", schema.DriftModeSelf, schema.DriftModeCross, schema.DriftModeGate:
	default:
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.mode must be self, cross, or gate", field), nil)
	}
	switch provider := strings.TrimSpace(dp.EvaluatorProvider); provider {
	case "", schema.ProviderCodex, schema.ProviderClaude:
	default:
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.evaluator_provider must be codex, claude, or empty", field), nil)
	}
	switch threshold := strings.TrimSpace(dp.Threshold); threshold {
	case "", schema.DriftThresholdMinor, schema.DriftThresholdMajor:
	default:
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.threshold must be minor or major", field), nil)
	}
	switch action := strings.TrimSpace(dp.Action); action {
	case "", schema.DriftActionPause, schema.DriftActionNotify, schema.DriftActionAutoCorrect:
	default:
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.action must be pause, notify, or auto_correct", field), nil)
	}
	for i, gate := range dp.Gates {
		if strings.TrimSpace(gate.Name) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.gates[%d].name is required", field, i), nil)
		}
		if strings.TrimSpace(gate.Command) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.gates[%d].command is required", field, i), nil)
		}
		if gate.MaxValue < 0 {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.gates[%d].max_value must be >= 0", field, i), nil)
		}
	}
	if strings.TrimSpace(dp.Mode) == schema.DriftModeGate && dp.Enabled && len(dp.Gates) == 0 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.gates must define at least one gate when mode=gate", field), nil)
	}
	return nil
}

func DriftUsesEvaluator(dp *schema.DriftPolicy) bool {
	if dp == nil || !dp.Enabled {
		return false
	}
	return strings.TrimSpace(dp.Mode) != schema.DriftModeGate
}

func ResolveDriftEvaluatorProvider(dp *schema.DriftPolicy, currentProvider string) string {
	if dp == nil || !dp.Enabled {
		return ""
	}
	if provider := strings.TrimSpace(dp.EvaluatorProvider); provider != "" {
		return provider
	}
	switch strings.TrimSpace(dp.Mode) {
	case schema.DriftModeCross:
		if strings.TrimSpace(currentProvider) == schema.ProviderClaude {
			return schema.ProviderCodex
		}
		if strings.TrimSpace(currentProvider) == schema.ProviderCodex {
			return schema.ProviderClaude
		}
		return ""
	case "", schema.DriftModeSelf:
		return strings.TrimSpace(currentProvider)
	default:
		return ""
	}
}
