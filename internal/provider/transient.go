package provider

import (
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
)

func knownNonTransientErrorCode(text string) bool {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case errs.CodeProviderAuthRequired,
		errs.CodeProviderNotFound,
		errs.CodeProviderUnsupported,
		errs.CodeConfigInvalid,
		errs.CodePromptEmpty,
		errs.CodeRunNotResumable,
		errs.CodeResultInvalid,
		errs.CodeContinuationCycle:
		return true
	default:
		return false
	}
}

func transientRetryableMessage(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	for _, token := range []string{
		"network",
		"timeout",
		"timed out",
		"tempor",
		"connection reset",
		"connection refused",
		"rate limit",
		"429",
		"too many requests",
		"unavailable",
	} {
		if strings.Contains(text, token) {
			return true
		}
	}
	return false
}
