package claude

import (
	"encoding/json"
	"strings"
	"time"

	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func ParseJSONL(runID, line string) (*schema.ProviderEvent, *schema.ProviderResult, error) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(line), &payload); err != nil {
		return nil, nil, err
	}
	rawType := providerapi.ExtractString(payload, "type")
	subtype := providerapi.ExtractString(payload, "subtype")
	ts := schema.NowRFC3339(time.Now())
	sessionID := providerapi.ExtractString(payload, "session_id", "sessionId")
	switch rawType {
	case "system":
		if subtype != "init" {
			return nil, nil, nil
		}
		return &schema.ProviderEvent{
			TS:        ts,
			RunID:     runID,
			Source:    "provider.claude",
			Type:      "provider.thread.started",
			SessionID: sessionID,
			Payload:   payload,
		}, nil, nil
	case "assistant":
		return &schema.ProviderEvent{
			TS:        ts,
			RunID:     runID,
			Source:    "provider.claude",
			Type:      "provider.turn.started",
			SessionID: sessionID,
			Payload:   payload,
		}, nil, nil
	case "result":
		eventType := "provider.turn.completed"
		if isError, _ := payload["is_error"].(bool); isError || subtype == "error" {
			eventType = "provider.turn.failed"
		}
		result, _ := ExtractStructuredOutput(payload)
		return &schema.ProviderEvent{
			TS:        ts,
			RunID:     runID,
			Source:    "provider.claude",
			Type:      eventType,
			SessionID: sessionID,
			Payload:   payload,
		}, result, nil
	case "error":
		return &schema.ProviderEvent{
			TS:        ts,
			RunID:     runID,
			Source:    "provider.claude",
			Type:      "provider.error",
			SessionID: sessionID,
			Payload:   payload,
		}, nil, nil
	default:
		return nil, nil, nil
	}
}

func ExtractStructuredOutput(payload map[string]any) (*schema.ProviderResult, bool) {
	value, ok := payload["structured_output"]
	if ok {
		if result := providerapi.ParseProviderResultHandoff(
			providerapi.ValueResultHandoff(value),
			providerapi.ResultParseOptions{},
		); result != nil {
			return result, true
		}
	}
	text, ok := payload["result"].(string)
	if !ok {
		return nil, false
	}
	if result, ok := ParseResultText(text); ok {
		return result, true
	}
	return nil, false
}

func ParseResultText(text string) (*schema.ProviderResult, bool) {
	result := providerapi.ParseProviderResultHandoff(providerapi.TextResultHandoff(text), providerapi.ResultParseOptions{})
	return result, result != nil
}

func ParseWorkspaceResultText(text string) (*schema.ProviderResult, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, false
	}
	return providerapi.ParseProviderResultCandidate(trimmed)
}

func validateProviderResult(result *schema.ProviderResult) bool {
	return schema.ValidateProviderResult(result) == nil
}
