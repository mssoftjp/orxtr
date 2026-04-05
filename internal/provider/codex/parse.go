package codex

import (
	"encoding/json"
	"strings"
	"time"

	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type ParseStatus int

const (
	ParseInvalid ParseStatus = iota
	ParseIgnored
	ParseOK
)

func ParseJSONL(runID, line string) (schema.ProviderEvent, ParseStatus) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(line), &payload); err != nil {
		return schema.ProviderEvent{}, ParseInvalid
	}
	rawType, _ := payload["type"].(string)
	mappedType := MapEventType(rawType)
	if mappedType == "" {
		return schema.ProviderEvent{}, ParseIgnored
	}
	ts := schema.NowRFC3339(time.Now())
	if value, ok := payload["timestamp"].(string); ok && value != "" {
		ts = value
	}
	event := schema.ProviderEvent{
		TS:      ts,
		RunID:   runID,
		Source:  "provider.codex",
		Type:    mappedType,
		Payload: payload,
	}
	event.SessionID = providerapi.ExtractString(payload, "thread_id", "threadId")
	if event.SessionID == "" {
		if thread, ok := payload["thread"].(map[string]any); ok {
			event.SessionID = providerapi.ExtractString(thread, "id")
		}
	}
	return event, ParseOK
}

func MapEventType(raw string) string {
	switch raw {
	case "thread.started":
		return "provider.thread.started"
	case "turn.started":
		return "provider.turn.started"
	case "item.started":
		return "provider.item.started"
	case "item.completed":
		return "provider.item.completed"
	case "turn.completed":
		return "provider.turn.completed"
	case "turn.failed":
		return "provider.turn.failed"
	case "error":
		return "provider.error"
	default:
		return ""
	}
}

func ExtractAgentMessageResult(payload map[string]any) (*schema.ProviderResult, bool) {
	item, ok := payload["item"].(map[string]any)
	if !ok {
		return nil, false
	}
	if providerapi.ExtractString(item, "type") != "agent_message" {
		return nil, false
	}
	text := providerapi.ExtractString(item, "text")
	if strings.TrimSpace(text) == "" {
		return nil, false
	}
	return ParseResultText(text)
}

func ParseResultText(text string) (*schema.ProviderResult, bool) {
	result := providerapi.ParseProviderResultHandoff(
		providerapi.TextResultHandoff(text),
		providerapi.ResultParseOptions{},
	)
	return result, result != nil
}

func validateProviderResult(result *schema.ProviderResult) bool {
	return schema.ValidateProviderResult(result) == nil
}
