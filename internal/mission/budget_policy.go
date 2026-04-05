package mission

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func ResolveBudgetExhaustedPolicy(m *schema.Mission, phase schema.Phase) string {
	if action := strings.TrimSpace(phase.OnBudgetExhausted); action != "" {
		return action
	}
	if m != nil {
		if action := strings.TrimSpace(m.OnBudgetExhausted); action != "" {
			return action
		}
	}
	return schema.BudgetExhaustedActionPause
}

func ConfiguredBudgetExhaustedPolicy(m *schema.Mission, phase schema.Phase) string {
	if action := strings.TrimSpace(phase.OnBudgetExhausted); action != "" {
		return action
	}
	if m != nil {
		if action := strings.TrimSpace(m.OnBudgetExhausted); action != "" {
			return action
		}
	}
	return ""
}

func validateBudgetExhaustedPolicy(action, field string) error {
	switch strings.TrimSpace(action) {
	case "", schema.BudgetExhaustedActionPause, schema.BudgetExhaustedActionStop, schema.BudgetExhaustedActionDiscard:
		return nil
	default:
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s must be pause, stop, discard, or empty", field), nil)
	}
}
