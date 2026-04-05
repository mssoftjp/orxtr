package copilot

import (
	"strings"

	"github.com/mssoftjp/orxtr/internal/providerapi"
)

func ExtractErrorCode(payload map[string]any) string {
	if code := providerapi.ExtractString(payload, "code", "error_code", "errorCode"); code != "" {
		return strings.TrimSpace(code)
	}
	return deepPayloadString(payload, "code", "errorCode")
}

func IsTransientErrorCode(code string) bool {
	switch normalizeErrorCode(code) {
	case "rate_limit",
		"rate_limit_error",
		"server_error",
		"timeout",
		"timeout_error",
		"temporarily_unavailable",
		"service_unavailable",
		"unavailable",
		"overloaded",
		"overloaded_error":
		return true
	default:
		return false
	}
}

func normalizeErrorCode(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "-", "_")
	code = strings.ReplaceAll(code, " ", "_")
	return code
}

func deepPayloadString(value any, keys ...string) string {
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range keys {
			if direct, ok := typed[key]; ok {
				if text, ok := direct.(string); ok && strings.TrimSpace(text) != "" {
					return strings.TrimSpace(text)
				}
			}
		}
		for _, nested := range typed {
			if text := deepPayloadString(nested, keys...); text != "" {
				return text
			}
		}
	case []any:
		for _, nested := range typed {
			if text := deepPayloadString(nested, keys...); text != "" {
				return text
			}
		}
	}
	return ""
}
