package providerapi

import (
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
)

// IsPreflightWarning reports whether a deep preflight error should be surfaced
// as a warning instead of a fatal provider failure.
func IsPreflightWarning(err error) bool {
	if err == nil {
		return false
	}
	switch errs.Code(err) {
	case errs.CodeProviderAuthRequired, errs.CodeProviderNotFound, errs.CodeConfigInvalid, errs.CodeInternal:
		return false
	}
	text := strings.TrimSpace(err.Error())
	return IsPreflightRateLimitText(text) || IsPreflightModelUnavailableText(text)
}

func IsPreflightRateLimitText(text string) bool {
	return preflightTextMatches(text, []string{
		"rate limit",
		"429",
		"too many requests",
		"throttl",
	})
}

func IsPreflightModelUnavailableText(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	switch {
	case preflightTextMatches(lower, []string{
		"unknown model",
		"unsupported model",
		"model unavailable",
		"model not available",
		"model is not available",
		"access denied for model",
		"availablemodels",
		"allowlist",
		"allowed models",
		"cannot switch to",
	}):
		return true
	case strings.Contains(lower, "model") && preflightTextMatches(lower, []string{"not allowed", "not permitted", "restricted"}):
		return true
	default:
		return false
	}
}

func IsPreflightAuthText(text string) bool {
	return preflightTextMatches(text, []string{
		"not logged",
		"logged out",
		"loggedout",
		"login",
		"sign in",
		"authenticate",
		"authentication failed",
		"auth required",
	})
}

func preflightTextMatches(text string, needles []string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, needle := range needles {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
