package codex

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type ObservedSettings struct {
	Model  string
	Effort string
}

type observedTurnContext struct {
	ts      time.Time
	model   string
	effort  string
	hasTime bool
}

func ReadObservedSettingsForRun(sessionPath string, run *schema.RunRecord) (ObservedSettings, error) {
	file, err := os.Open(sessionPath)
	if err != nil {
		return ObservedSettings{}, err
	}
	defer func() { _ = file.Close() }()

	targetStart, hasStart := parseObservedSettingTime(run.StartedAt)
	if !hasStart {
		targetStart, hasStart = parseObservedSettingTime(run.CreatedAt)
	}
	targetEnd, hasEnd := parseObservedSettingTime(run.EndedAt)
	if !hasEnd {
		targetEnd, hasEnd = parseObservedSettingTime(run.UpdatedAt)
	}

	var contexts []observedTurnContext
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		if ctx, ok := parseObservedTurnContext(scanner.Bytes()); ok {
			contexts = append(contexts, ctx)
		}
	}
	if err := scanner.Err(); err != nil {
		return ObservedSettings{}, err
	}
	if len(contexts) == 0 {
		return ObservedSettings{}, nil
	}

	selected := selectObservedTurnContext(contexts, targetStart, hasStart, targetEnd, hasEnd)
	return ObservedSettings{
		Model:  selected.model,
		Effort: selected.effort,
	}, nil
}

func parseObservedTurnContext(line []byte) (observedTurnContext, bool) {
	var entry struct {
		Timestamp string         `json:"timestamp"`
		Type      string         `json:"type"`
		Payload   map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(line, &entry); err != nil {
		return observedTurnContext{}, false
	}
	if entry.Type != "turn_context" {
		return observedTurnContext{}, false
	}
	model := nestedObservedString(entry.Payload, "model")
	effort := nestedObservedString(entry.Payload, "effort")
	if model == "" {
		model = nestedObservedString(entry.Payload, "collaboration_mode", "settings", "model")
	}
	if effort == "" {
		effort = nestedObservedString(entry.Payload, "collaboration_mode", "settings", "reasoning_effort")
	}
	if model == "" && effort == "" {
		return observedTurnContext{}, false
	}
	ts, hasTime := parseObservedSettingTime(entry.Timestamp)
	return observedTurnContext{
		ts:      ts,
		model:   model,
		effort:  effort,
		hasTime: hasTime,
	}, true
}

func selectObservedTurnContext(contexts []observedTurnContext, start time.Time, hasStart bool, end time.Time, hasEnd bool) observedTurnContext {
	if hasEnd {
		var (
			best     observedTurnContext
			bestSet  bool
			lowerBnd time.Time
		)
		if hasStart {
			lowerBnd = start.Add(-30 * time.Second)
		}
		for _, candidate := range contexts {
			if !candidate.hasTime {
				continue
			}
			if candidate.ts.After(end) {
				continue
			}
			if hasStart && candidate.ts.Before(lowerBnd) {
				continue
			}
			if !bestSet || candidate.ts.After(best.ts) {
				best = candidate
				bestSet = true
			}
		}
		if bestSet {
			return best
		}
	}
	if hasStart {
		var (
			best        observedTurnContext
			bestSet     bool
			bestForward bool
			bestDelta   time.Duration
		)
		for _, candidate := range contexts {
			if !candidate.hasTime {
				continue
			}
			delta := candidate.ts.Sub(start)
			forward := delta >= 0
			if delta < 0 {
				delta = -delta
			}
			if !bestSet ||
				(forward && !bestForward) ||
				(forward == bestForward && delta < bestDelta) {
				best = candidate
				bestSet = true
				bestForward = forward
				bestDelta = delta
			}
		}
		if bestSet {
			return best
		}
	}
	return contexts[len(contexts)-1]
}

func parseObservedSettingTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}

func nestedObservedString(payload map[string]any, keys ...string) string {
	var current any = payload
	for _, key := range keys {
		typed, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current, ok = typed[key]
		if !ok {
			return ""
		}
	}
	if text, ok := current.(string); ok {
		return strings.TrimSpace(text)
	}
	return ""
}
