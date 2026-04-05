package evaluator

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mssoftjp/orxtr/internal/schema"
)

const (
	evaluatorStateStarting  = "starting"
	evaluatorStateRunning   = "running"
	evaluatorStateWaiting   = "waiting"
	evaluatorStateStalled   = "stalled"
	evaluatorStateCompleted = "completed"
	evaluatorStateFailed    = "failed"
)

type runtimeStatusPaths struct {
	Root      string `json:"root"`
	Prompt    string `json:"prompt"`
	Schema    string `json:"schema"`
	Result    string `json:"result"`
	RawEvents string `json:"raw_events"`
	Stderr    string `json:"stderr"`
	Status    string `json:"status"`
}

type runtimeStatusSnapshot struct {
	Purpose             string             `json:"purpose"`
	Provider            string             `json:"provider"`
	Model               string             `json:"model"`
	RunID               string             `json:"run_id"`
	State               string             `json:"state"`
	StartedAt           string             `json:"started_at"`
	UpdatedAt           string             `json:"updated_at"`
	SessionID           string             `json:"session_id,omitempty"`
	SupervisorPID       int                `json:"supervisor_pid,omitempty"`
	ProviderPID         int                `json:"provider_pid,omitempty"`
	LastEventType       string             `json:"last_event_type,omitempty"`
	LastEventAt         string             `json:"last_event_at,omitempty"`
	LastProviderMessage string             `json:"last_provider_message,omitempty"`
	EventCount          int                `json:"event_count,omitempty"`
	QuietForSeconds     int                `json:"quiet_for_seconds,omitempty"`
	QuietTimeoutSeconds int                `json:"quiet_timeout_seconds,omitempty"`
	ExitCode            *int               `json:"exit_code,omitempty"`
	Signal              string             `json:"signal,omitempty"`
	Error               string             `json:"error,omitempty"`
	ResultReady         bool               `json:"result_ready,omitempty"`
	Paths               runtimeStatusPaths `json:"paths"`
}

type runtimeStatusTracker struct {
	now            func() time.Time
	writeFile      func(string, []byte, os.FileMode) error
	heartbeat      time.Duration
	quietThreshold time.Duration
	statusPath     string
	lastActivityAt time.Time
	mu             sync.Mutex
	snapshot       runtimeStatusSnapshot
}

func newRuntimeStatusTracker(nowFn func() time.Time, writeFile func(string, []byte, os.FileMode) error, purpose, provider, model, runID, statusPath string, paths runtimeStatusPaths, heartbeat, quietThreshold time.Duration) *runtimeStatusTracker {
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	return &runtimeStatusTracker{
		now:            nowFn,
		writeFile:      writeFile,
		heartbeat:      heartbeat,
		quietThreshold: quietThreshold,
		statusPath:     statusPath,
		lastActivityAt: now,
		snapshot: runtimeStatusSnapshot{
			Purpose:             strings.TrimSpace(purpose),
			Provider:            strings.TrimSpace(provider),
			Model:               strings.TrimSpace(model),
			RunID:               strings.TrimSpace(runID),
			State:               evaluatorStateStarting,
			StartedAt:           schema.NowRFC3339(now),
			UpdatedAt:           schema.NowRFC3339(now),
			QuietTimeoutSeconds: durationSeconds(quietThreshold),
			Paths:               paths,
		},
	}
}

func (t *runtimeStatusTracker) noteHandle(supervisorPID, providerPID int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.snapshot.SupervisorPID = supervisorPID
	t.snapshot.ProviderPID = providerPID
	t.snapshot.UpdatedAt = schema.NowRFC3339(t.now())
	t.persistLocked()
}

func (t *runtimeStatusTracker) noteEvent(event schema.ProviderEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.lastActivityAt = now
	t.snapshot.UpdatedAt = schema.NowRFC3339(now)
	t.snapshot.LastEventType = event.Type
	t.snapshot.LastEventAt = event.TS
	t.snapshot.EventCount++
	t.snapshot.QuietForSeconds = 0
	if event.SessionID != "" {
		t.snapshot.SessionID = event.SessionID
	}
	if message := eventMessage(event); message != "" {
		t.snapshot.LastProviderMessage = message
	}
	switch event.Type {
	case "provider.turn.failed", "provider.error":
		t.snapshot.State = evaluatorStateFailed
	default:
		t.snapshot.State = evaluatorStateRunning
	}
	t.persistLocked()
}

func (t *runtimeStatusTracker) heartbeatTick() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.snapshot.UpdatedAt = schema.NowRFC3339(now)
	quietFor := now.Sub(t.lastActivityAt)
	t.snapshot.QuietForSeconds = durationSeconds(quietFor)
	switch {
	case t.snapshot.State == evaluatorStateCompleted || t.snapshot.State == evaluatorStateFailed:
	case t.quietThreshold > 0 && quietFor >= t.quietThreshold:
		t.snapshot.State = evaluatorStateStalled
	case quietFor >= t.heartbeat:
		t.snapshot.State = evaluatorStateWaiting
	default:
		t.snapshot.State = evaluatorStateRunning
	}
	t.persistLocked()
}

func (t *runtimeStatusTracker) noteExit(exit schema.ExitStatus) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.snapshot.UpdatedAt = schema.NowRFC3339(now)
	t.snapshot.ExitCode = &exit.ExitCode
	t.snapshot.Signal = exit.Signal
	if exit.ExitCode == 0 && exit.Signal == "" {
		t.snapshot.State = evaluatorStateCompleted
	} else {
		t.snapshot.State = evaluatorStateFailed
	}
	t.persistLocked()
}

func (t *runtimeStatusTracker) noteResultReady() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.snapshot.ResultReady = true
	t.snapshot.UpdatedAt = schema.NowRFC3339(t.now())
	t.persistLocked()
}

func (t *runtimeStatusTracker) noteError(err error) {
	if err == nil {
		return
	}
	t.noteErrorText(err.Error())
}

func (t *runtimeStatusTracker) noteErrorText(message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.snapshot.State = evaluatorStateFailed
	t.snapshot.Error = strings.TrimSpace(message)
	t.snapshot.UpdatedAt = schema.NowRFC3339(t.now())
	t.persistLocked()
}

func (t *runtimeStatusTracker) persist() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.persistLocked()
}

func (t *runtimeStatusTracker) persistLocked() {
	if t == nil || t.writeFile == nil || strings.TrimSpace(t.statusPath) == "" {
		return
	}
	data, err := json.MarshalIndent(t.snapshot, "", "  ")
	if err != nil {
		return
	}
	_ = t.writeFile(t.statusPath, data, 0o600)
}

func (t *runtimeStatusTracker) summary() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	parts := []string{fmt.Sprintf("state=%s", t.snapshot.State)}
	if t.snapshot.LastEventType != "" {
		parts = append(parts, "last_event="+t.snapshot.LastEventType)
	}
	if t.snapshot.QuietForSeconds > 0 {
		parts = append(parts, fmt.Sprintf("quiet_for=%ds", t.snapshot.QuietForSeconds))
	}
	if t.snapshot.LastProviderMessage != "" {
		parts = append(parts, "provider_message="+summarizeProgressText(t.snapshot.LastProviderMessage))
	}
	if t.statusPath != "" {
		parts = append(parts, "status="+t.statusPath)
	}
	return strings.Join(parts, " ")
}

func durationSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int(d / time.Second)
}

func eventMessage(event schema.ProviderEvent) string {
	if event.Payload == nil {
		return ""
	}
	for _, key := range []string{"message", "error"} {
		if text, ok := event.Payload[key].(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	if item, ok := event.Payload["item"].(map[string]any); ok {
		for _, key := range []string{"command", "aggregated_output", "text"} {
			if text, ok := item[key].(string); ok && strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return ""
}

func summarizeProgressText(text string) string {
	text = strings.TrimSpace(text)
	text = strings.ReplaceAll(text, "\n", " ")
	text = strings.ReplaceAll(text, "\r", " ")
	for strings.Contains(text, "  ") {
		text = strings.ReplaceAll(text, "  ", " ")
	}
	if len(text) > 120 {
		return text[:120] + "..."
	}
	return text
}
