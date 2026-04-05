package copilot

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func ParseJSONL(runID, line string) (*schema.ProviderEvent, *schema.ProviderResult, error) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(line), &payload); err != nil {
		return nil, nil, err
	}
	eventType := mapEventType(payload)
	sessionID := extractSessionID(payload)
	ts := providerapi.ExtractString(payload, "timestamp", "ts", "time")
	if strings.TrimSpace(ts) == "" {
		ts = schema.NowRFC3339(time.Now())
	}
	var event *schema.ProviderEvent
	if eventType != "" {
		event = &schema.ProviderEvent{
			TS:        ts,
			RunID:     runID,
			Source:    "provider.copilot",
			Type:      eventType,
			SessionID: sessionID,
			Payload:   payload,
		}
	}
	result := extractResult(payload)
	return event, result, nil
}

func mapEventType(payload map[string]any) string {
	rawType := strings.ToLower(strings.TrimSpace(providerapi.ExtractString(payload, "type", "event", "kind")))
	switch rawType {
	case "thread.started", "session.started", "conversation.started":
		return "provider.thread.started"
	case "turn.started", "message.started", "assistant.started":
		return "provider.turn.started"
	case "turn.completed", "message.completed", "assistant.completed", "result":
		if isFailedPayload(payload) {
			return "provider.turn.failed"
		}
		return "provider.turn.completed"
	case "turn.failed", "message.failed", "assistant.failed":
		return "provider.turn.failed"
	case "error":
		return "provider.error"
	default:
		if extractSessionID(payload) != "" && resultishPayload(payload) {
			if isFailedPayload(payload) {
				return "provider.turn.failed"
			}
			return "provider.turn.completed"
		}
		return ""
	}
}

func extractSessionID(payload map[string]any) string {
	if id := providerapi.ExtractString(payload, "session_id", "sessionId", "thread_id", "threadId", "conversation_id", "conversationId"); id != "" {
		return id
	}
	for _, key := range []string{"session", "thread", "conversation", "result"} {
		if nested, ok := payload[key].(map[string]any); ok {
			if id := providerapi.ExtractString(nested, "id", "session_id", "thread_id"); id != "" {
				return id
			}
		}
	}
	return ""
}

func extractResult(payload map[string]any) *schema.ProviderResult {
	return providerapi.ParseProviderResultHandoff(
		providerapi.ValueResultHandoff(payload, "structured_output", "result", "content", "message", "data"),
		providerapi.ResultParseOptions{},
	)
}

func ParseResultText(text string) (*schema.ProviderResult, bool) {
	result := providerapi.ParseProviderResultHandoff(
		providerapi.TextResultHandoff(text),
		providerapi.ResultParseOptions{},
	)
	return result, result != nil
}

func isFailedPayload(payload map[string]any) bool {
	if ok, _ := payload["is_error"].(bool); ok {
		return true
	}
	if strings.EqualFold(providerapi.ExtractString(payload, "status"), "failed") {
		return true
	}
	_, ok := payload["error"]
	return ok
}

func resultishPayload(payload map[string]any) bool {
	return extractResult(payload) != nil
}
