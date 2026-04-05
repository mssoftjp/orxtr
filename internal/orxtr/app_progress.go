package orxtr

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	"github.com/mssoftjp/orxtr/internal/termstyle"
)

func (a *App) progressReporter(enabled bool) func(supervision.ProgressUpdate) {
	if !enabled {
		return nil
	}
	style := a.errStyle
	isTTY := termstyle.IsTTY(a.stderr)
	var mu sync.Mutex
	var lastLine string
	var spinnerIdx int
	frames := termstyle.SpinnerFrames()
	return func(update supervision.ProgressUpdate) {
		line := formatProgressLine(update)
		if line == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()

		isWaiting := update.Kind == supervision.ProgressWaiting
		if isWaiting && stripSpinner(line) == stripSpinner(lastLine) && !isTTY {
			return
		}

		if isTTY && isWaiting {
			frame := frames[spinnerIdx%len(frames)]
			spinnerIdx++
			coloredLine := style.Warning(frame+" ") + line
			_, _ = fmt.Fprintf(a.stderr, "\r\033[K%s", coloredLine)
			lastLine = line
			return
		}

		if isTTY && lastLine != "" {
			_, _ = fmt.Fprintf(a.stderr, "\r\033[K")
		}

		colored := colorizeProgressLine(style, update, line)
		lastLine = line
		_, _ = fmt.Fprintln(a.stderr, colored)
	}
}

func (a *App) commandProgressReporter(jsonOut, detached bool) func(supervision.ProgressUpdate) {
	if detached {
		return nil
	}
	if jsonOut && !termstyle.IsTTY(a.stderr) {
		return nil
	}
	return a.progressReporter(true)
}

func colorizeProgressLine(s termstyle.Styler, update supervision.ProgressUpdate, line string) string {
	switch update.Kind {
	case supervision.ProgressRunStarted:
		return s.Info("▶ ") + line
	case supervision.ProgressProviderEvent:
		switch {
		case strings.Contains(update.EventType, "completed"):
			return s.Success("✔ ") + line
		case strings.Contains(update.EventType, "failed"), strings.Contains(update.EventType, "error"):
			return s.Error("✖ ") + line
		default:
			return s.Dim("· ") + line
		}
	case supervision.ProgressStateChanged:
		if update.RuntimeState == RuntimeStalled {
			return s.Warning("⚠ ") + line
		}
		return s.Dim("↻ ") + line
	default:
		return line
	}
}

func stripSpinner(line string) string {
	for _, prefix := range termstyle.SpinnerFrames() {
		line = strings.TrimPrefix(line, prefix+" ")
	}
	return line
}

func formatProgressLine(update supervision.ProgressUpdate) string {
	switch update.Kind {
	case supervision.ProgressRunStarted:
		parts := []string{
			fmt.Sprintf("starting %s", update.RunID),
			fmt.Sprintf("provider=%s", update.Provider),
		}
		if update.Model != "" {
			parts = append(parts, fmt.Sprintf("model=%s", update.Model))
		}
		if update.Effort != "" {
			parts = append(parts, fmt.Sprintf("effort=%s", update.Effort))
		}
		if update.Mode != "" {
			parts = append(parts, fmt.Sprintf("mode=%s", update.Mode))
		}
		if update.ContinueOfRunID != "" {
			parts = append(parts, fmt.Sprintf("continue_of=%s", update.ContinueOfRunID))
		}
		if update.AutoContinueLimit > 0 {
			parts = append(parts, fmt.Sprintf("auto_continue=%d/%d", update.AutoContinueAttempt, update.AutoContinueLimit))
		}
		return strings.Join(parts, " ")
	case supervision.ProgressProviderEvent:
		return formatProviderProgressEvent(update)
	case supervision.ProgressWaiting:
		if update.RuntimeState == RuntimeStalled {
			return fmt.Sprintf("still waiting for %s response... (%s quiet; marked stalled)", update.Provider, formatProgressDuration(update.QuietFor))
		}
		return fmt.Sprintf("waiting for %s response... (%s quiet)", update.Provider, formatProgressDuration(update.QuietFor))
	case supervision.ProgressStateChanged:
		if update.RuntimeState == RuntimeStalled {
			return fmt.Sprintf("stalled: no provider events for %s; process still active, continuing to wait", formatProgressDuration(update.QuietFor))
		}
		if update.RuntimeState != "" || update.TaskState != "" {
			return fmt.Sprintf("state changed: runtime=%s task=%s", update.RuntimeState, update.TaskState)
		}
	}
	return ""
}

func formatProviderProgressEvent(update supervision.ProgressUpdate) string {
	switch update.EventType {
	case "provider.thread.started":
		if update.SessionID != "" {
			return fmt.Sprintf("session ready: %s", update.SessionID)
		}
		return "session ready"
	case "provider.turn.started":
		return "turn started"
	case "provider.turn.completed":
		return "turn completed"
	case "provider.turn.failed":
		return "turn failed"
	case "provider.error":
		if detail := formatProviderErrorDetail(update.Payload); detail != "" {
			return "provider error: " + detail
		}
		return "provider error"
	case "provider.item.started":
		return formatProviderItemProgress("started", update.Payload)
	case "provider.item.completed":
		return formatProviderItemProgress("finished", update.Payload)
	default:
		return ""
	}
}

func formatProviderErrorDetail(payload map[string]any) string {
	message := nestedStringValue(payload, "message")
	errText := nestedStringValue(payload, "error")
	switch {
	case message != "" && errText != "" && message != errText:
		return message + ": " + errText
	case message != "":
		return message
	default:
		return errText
	}
}

func formatProviderItemProgress(state string, payload map[string]any) string {
	if command := trimProgressText(nestedStringValue(payload, "command", "cmd"), 120); command != "" {
		return fmt.Sprintf("command %s: %s", state, command)
	}
	kind := strings.ToLower(nestedStringValue(payload, "kind", "tool_name", "tool", "name", "item_type", "subtype", "type"))
	title := progressItemTitle(payload)
	switch {
	case strings.Contains(kind, "todo"):
		if title != "" {
			return fmt.Sprintf("todo %s: %s", state, title)
		}
		return fmt.Sprintf("todo %s", state)
	case strings.Contains(kind, "agent"):
		if title != "" {
			return fmt.Sprintf("agent %s: %s", state, title)
		}
		return fmt.Sprintf("agent step %s", state)
	case title != "":
		return fmt.Sprintf("step %s: %s", state, title)
	default:
		return fmt.Sprintf("step %s", state)
	}
}

func progressItemTitle(payload map[string]any) string {
	title := nestedStringValue(payload, "title", "summary", "text", "label")
	if strings.TrimSpace(title) == "" {
		return ""
	}
	if summary := summarizeProgressStructuredResult(title); summary != "" {
		return trimProgressText(summary, 120)
	}
	return trimProgressText(title, 120)
}

func summarizeProgressStructuredResult(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var raw struct {
		TaskState string `json:"task_state"`
		SummaryMD string `json:"summary_md"`
		Summary   string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return ""
	}
	if summary := strings.TrimSpace(raw.SummaryMD); summary != "" {
		return summary
	}
	if summary := strings.TrimSpace(raw.Summary); summary != "" {
		return summary
	}
	if state := strings.TrimSpace(raw.TaskState); state != "" {
		return "structured result (" + state + ")"
	}
	return ""
}

func nestedStringValue(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := deepFindKey(payload, key); ok {
			switch typed := value.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					return strings.TrimSpace(typed)
				}
			case []string:
				if len(typed) > 0 {
					return strings.Join(typed, " ")
				}
			case []any:
				parts := make([]string, 0, len(typed))
				for _, item := range typed {
					if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
						parts = append(parts, strings.TrimSpace(text))
					}
				}
				if len(parts) > 0 {
					return strings.Join(parts, " ")
				}
			}
		}
	}
	return ""
}

func deepFindKey(value any, key string) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		if direct, ok := typed[key]; ok {
			return direct, true
		}
		for _, nested := range typed {
			if found, ok := deepFindKey(nested, key); ok {
				return found, true
			}
		}
	case []any:
		for _, nested := range typed {
			if found, ok := deepFindKey(nested, key); ok {
				return found, true
			}
		}
	}
	return nil, false
}

func trimProgressText(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= limit {
		return text
	}
	if limit <= 1 {
		return text[:limit]
	}
	return text[:limit-3] + "..."
}

func formatProgressDuration(value time.Duration) string {
	if value < time.Second {
		return value.Round(100 * time.Millisecond).String()
	}
	return value.Truncate(time.Second).String()
}
