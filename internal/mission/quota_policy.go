package mission

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func ResolveQuotaThresholdAction(m *schema.Mission) string {
	if m != nil && m.Quota != nil {
		if action := strings.TrimSpace(m.Quota.Defaults.OnThreshold); action != "" {
			return action
		}
	}
	return schema.QuotaThresholdActionPauseAtBoundary
}

func validateQuotaPolicy(policy *schema.QuotaPolicy, field string) error {
	if policy == nil {
		return nil
	}
	if err := validateQuotaThresholdAction(policy.Defaults.OnThreshold, field+".defaults.on_threshold"); err != nil {
		return err
	}
	if err := validateQuotaWindow(policy.Windows.Session, field+".windows.session"); err != nil {
		return err
	}
	if err := validateQuotaWindow(policy.Windows.Weekly, field+".windows.weekly"); err != nil {
		return err
	}
	return nil
}

func validateQuotaThresholdAction(action, field string) error {
	switch strings.TrimSpace(action) {
	case "", schema.QuotaThresholdActionPauseAfterTurn, schema.QuotaThresholdActionPauseAtBoundary:
		return nil
	default:
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s must be pause_after_turn, pause_at_boundary, or empty", field), nil)
	}
}

func validateQuotaWindow(window schema.QuotaWindow, field string) error {
	if window.ThresholdPercent < 0 || window.ThresholdPercent > 100 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.threshold_percent must be between 0 and 100", field), nil)
	}
	return nil
}
