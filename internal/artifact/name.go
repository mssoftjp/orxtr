package artifact

import (
	"fmt"
	"path/filepath"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
)

// NormalizeName trims artifact identifiers into their canonical comparison form.
func NormalizeName(name string) string {
	return strings.TrimSpace(name)
}

// IsValidName reports whether name fits the shared orxtr artifact contract.
func IsValidName(name string) bool {
	name = NormalizeName(name)
	if name == "" {
		return false
	}
	if filepath.IsAbs(name) || name == "." || name == ".." {
		return false
	}
	if filepath.Base(name) != name {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// ValidateName returns a config error when name violates the shared contract.
func ValidateName(name, field string) error {
	name = NormalizeName(name)
	if name == "" {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s is required", field), nil)
	}
	if !IsValidName(name) {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s must be a simple file name", field), nil)
	}
	return nil
}

// FilterMap keeps only entries whose keys are valid artifact names.
func FilterMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	filtered := make(map[string]string, len(values))
	for name, content := range values {
		name = NormalizeName(name)
		if !IsValidName(name) {
			continue
		}
		filtered[name] = content
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}
