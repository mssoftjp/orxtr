package supervision

import (
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const (
	ProgressRunStarted    = "run.started"
	ProgressProviderEvent = "provider.event"
	ProgressWaiting       = "waiting"
	ProgressStateChanged  = "runtime.state"
)

type ProgressUpdate struct {
	Kind                string
	RunID               string
	Provider            string
	Model               string
	Effort              string
	Mode                string
	ContinueOfRunID     string
	AutoContinueAttempt int
	AutoContinueLimit   int
	RuntimeState        string
	TaskState           string
	EventType           string
	SessionID           string
	Payload             map[string]any
	QuietFor            time.Duration
}

func progressUpdateFromRun(run *schema.RunRecord, kind string) ProgressUpdate {
	if run == nil {
		return ProgressUpdate{Kind: kind}
	}
	return ProgressUpdate{
		Kind:                kind,
		RunID:               run.RunID,
		Provider:            run.Provider,
		Model:               run.Model,
		Effort:              run.Effort,
		Mode:                run.Mode,
		ContinueOfRunID:     run.ContinueOfRunID,
		AutoContinueAttempt: run.AutoContinueAttempt,
		AutoContinueLimit:   run.AutoContinueLimit,
		RuntimeState:        run.RuntimeState,
		TaskState:           run.TaskState,
	}
}
