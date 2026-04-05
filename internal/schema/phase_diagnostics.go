package schema

import "strings"

type FailureTriageSummary struct {
	Response              string  `json:"response,omitempty"`
	Detail                string  `json:"detail,omitempty"`
	Confidence            float64 `json:"confidence,omitempty"`
	FallbackReason        string  `json:"fallback_reason,omitempty"`
	BlockedClassification string  `json:"blocked_classification,omitempty"`
}

type StallRecoverySummary struct {
	Response       string  `json:"response,omitempty"`
	Detail         string  `json:"detail,omitempty"`
	Confidence     float64 `json:"confidence,omitempty"`
	FallbackReason string  `json:"fallback_reason,omitempty"`
	AppliedAction  string  `json:"applied_action,omitempty"`
}

type InlineInterventionSummary struct {
	Trigger     string   `json:"trigger,omitempty"`
	DeniedTools []string `json:"denied_tools,omitempty"`
	ActionTaken string   `json:"action_taken,omitempty"`
	Detail      string   `json:"detail,omitempty"`
}

func (phase *PhaseStatus) ClearDiagnostics() {
	if phase == nil {
		return
	}
	phase.TaskState = ""
	phase.FailureSummary = ""
	phase.FailureTriage = nil
	phase.StallRecovery = nil
	phase.InlineIntervention = nil
}

func (phase PhaseStatus) HasDiagnosticSummary() bool {
	return strings.TrimSpace(phase.TaskState) != "" ||
		strings.TrimSpace(phase.FailureSummary) != "" ||
		phase.FailureTriage != nil ||
		phase.StallRecovery != nil ||
		phase.InlineIntervention != nil
}
