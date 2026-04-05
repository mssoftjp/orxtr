package errs

import "strings"

// DiagnosticHint returns a deterministic hint sourced from concrete runtime diagnostics.
func DiagnosticHint(code, message string) string {
	lower := strings.ToLower(strings.TrimSpace(message))
	if lower == "" {
		return ""
	}
	switch {
	case code == CodeProviderAuthRequired || containsAny(lower,
		"refresh_token_reused",
		"access token could not be refreshed",
		"please try signing in again",
		"please log out and sign in again",
		"authentication failed",
		"unauthorized",
		"invalid api key",
		"expired token",
	):
		switch {
		case strings.Contains(lower, "codex"):
			return "Provider auth failed. Re-login with `codex auth`, then retry. Use `orxtr doctor --deep` if it keeps failing."
		case strings.Contains(lower, "claude"):
			return "Provider auth failed. Re-login with `claude login`, then retry. Use `orxtr doctor --deep` if it keeps failing."
		default:
			return "Provider auth failed. Re-authenticate the provider CLI, then retry."
		}
	case containsAny(lower,
		"rate limit",
		"too many requests",
		"http 429",
		"status code 429",
		"quota exceeded",
	):
		return "The provider rejected the request due to rate limits. Wait, reduce concurrency if applicable, then retry through the mission workflow."
	case containsAny(lower,
		"executable file not found",
		"command not found",
	):
		return "The provider binary or subprocess dependency is missing. Verify the configured command and run `orxtr doctor`."
	case containsAny(lower,
		"sandbox",
		"permission denied",
		"operation not permitted",
		"approval policy",
		"not allowed by policy",
		"rejected by sandbox",
	):
		return "The run was blocked by sandbox or approval policy. Inspect stderr/events, then retry with looser settings only if the workspace policy allows it."
	case containsAny(lower,
		"network is unreachable",
		"connection refused",
		"connection reset",
		"connection timed out",
		"tls handshake timeout",
		"temporary failure in name resolution",
		"no such host",
		"i/o timeout",
	):
		return "The provider hit a network failure. Check connectivity or VPN/proxy settings, then retry through the mission workflow."
	default:
		return ""
	}
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}
