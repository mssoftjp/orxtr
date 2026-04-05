package mission

import (
	"fmt"
	"path/filepath"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func validateCheckpointPolicy(m *schema.Mission, cp *schema.CheckpointPolicy, field string) error {
	if cp == nil {
		return nil
	}
	if cp.EveryNTurns < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.every_n_turns must be >= 0", field), nil)
	}
	if cp.OnMaxTurns < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.on_max_turns must be >= 0", field), nil)
	}
	switch action := strings.TrimSpace(cp.Action); action {
	case "", schema.CheckpointActionReview, schema.CheckpointActionNotify, schema.CheckpointActionAuto:
	default:
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.action must be review, notify, or auto", field), nil)
	}
	for i, pattern := range cp.OnFilePatterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.on_file_patterns[%d] must not be empty", field, i), nil)
		}
		if _, err := filepath.Match(pattern, "checkpoint.validation"); err != nil {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.on_file_patterns[%d] is not a valid glob", field, i), err)
		}
	}
	if cp.OnTaskBoundary && len(m.Tasks) == 0 {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s.on_task_boundary requires mission.tasks", field), nil)
	}
	return nil
}
