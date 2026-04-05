package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type StallRecoveryInput struct {
	MissionGoal         string
	PhaseName           string
	Provider            string
	ProviderSessionID   string
	RuntimeState        string
	TurnCount           int
	LastEventAt         string
	LastEventType       string
	LastEventPayload    string
	ElapsedStallSeconds int
	SummaryMD           string
	NextAction          string
	Warnings            []string
	ChangedPaths        []string
	StallTimeoutSeconds int
	GraceSeconds        int
}

type StallRecoveryResult struct {
	Action     string  `json:"action"`
	Diagnosis  string  `json:"diagnosis"`
	Confidence float64 `json:"confidence"`
}

type StallRecoveryCallResult struct {
	Assessment *StallRecoveryResult
	Meta       EvalMeta
}

func BuildStallRecoveryPrompt(input StallRecoveryInput) string {
	var b strings.Builder
	b.WriteString("You are a stall recovery analyst for an orxtr run.\n\n")
	b.WriteString("## Context\n")
	if goal := strings.TrimSpace(input.MissionGoal); goal != "" {
		b.WriteString("Mission goal: ")
		b.WriteString(goal)
		b.WriteString("\n")
	}
	if phase := strings.TrimSpace(input.PhaseName); phase != "" {
		b.WriteString("Phase: ")
		b.WriteString(phase)
		b.WriteString("\n")
	}
	if provider := strings.TrimSpace(input.Provider); provider != "" {
		b.WriteString("Provider: ")
		b.WriteString(provider)
		b.WriteString("\n")
	}
	if sessionID := strings.TrimSpace(input.ProviderSessionID); sessionID != "" {
		b.WriteString("Provider session id: ")
		b.WriteString(sessionID)
		b.WriteString("\n")
	}
	if runtimeState := strings.TrimSpace(input.RuntimeState); runtimeState != "" {
		b.WriteString("Runtime state: ")
		b.WriteString(runtimeState)
		b.WriteString("\n")
	}
	if input.TurnCount > 0 {
		b.WriteString(fmt.Sprintf("Turn count: %d\n", input.TurnCount))
	}
	if input.ElapsedStallSeconds > 0 {
		b.WriteString(fmt.Sprintf("Elapsed stall seconds: %d\n", input.ElapsedStallSeconds))
	}
	if input.StallTimeoutSeconds > 0 || input.GraceSeconds > 0 {
		b.WriteString(fmt.Sprintf("Configured stall threshold: %ds + grace %ds\n", input.StallTimeoutSeconds, input.GraceSeconds))
	}
	if lastEventAt := strings.TrimSpace(input.LastEventAt); lastEventAt != "" {
		b.WriteString("Last event at: ")
		b.WriteString(lastEventAt)
		b.WriteString("\n")
	}
	if lastEventType := strings.TrimSpace(input.LastEventType); lastEventType != "" {
		b.WriteString("Last event type: ")
		b.WriteString(lastEventType)
		b.WriteString("\n")
	}
	if payload := strings.TrimSpace(input.LastEventPayload); payload != "" {
		b.WriteString("\n## Last Event Payload\n```\n")
		b.WriteString(truncatePromptText(payload, 2048))
		if !strings.HasSuffix(payload, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}
	if summary := strings.TrimSpace(input.SummaryMD); summary != "" {
		b.WriteString("\n## Latest Agent Summary\n")
		b.WriteString(truncatePromptText(summary, 1024))
		b.WriteString("\n")
	}
	if next := strings.TrimSpace(input.NextAction); next != "" {
		b.WriteString("\n## Latest Agent Next Action\n")
		b.WriteString(truncatePromptText(next, 512))
		b.WriteString("\n")
	}
	appendList(&b, "Agent Warnings", input.Warnings)
	appendList(&b, "Recently Changed Files", input.ChangedPaths)
	b.WriteString("\n## Instructions\n")
	appendEvidenceBoundary(&b, "Judge only from the supplied runtime metadata, latest event details, agent summary, warnings, and changed files. Do not assume access to live provider internals beyond that evidence.")
	b.WriteString("Choose the best recovery action for an orxtr run that appears stalled.\n")
	b.WriteString("Valid action values:\n")
	b.WriteString(`- "wait"` + "\n")
	b.WriteString(`- "restart"` + "\n")
	b.WriteString(`- "continue"` + "\n")
	b.WriteString(`- "escalate"` + "\n\n")
	b.WriteString("Use wait when the stall likely reflects a long-running but healthy operation.\n")
	b.WriteString("Use restart when the run should be interrupted and retried from the existing checkpoint or thread.\n")
	b.WriteString("Use continue when the run should be interrupted and resumed with recovery context rather than a clean retry.\n")
	b.WriteString("Use escalate only when orxtr should stop autonomous recovery and require human approval.\n\n")
	b.WriteString("Treat restart and continue as consequential recovery actions and choose them only when the supplied evidence shows the run is unhealthy or wedged.\n\n")
	b.WriteString("## Response Requirements\n")
	b.WriteString("Return an orxtr structured result with:\n")
	b.WriteString(`- task_state = "done"` + "\n")
	b.WriteString(`- next_action = "none"` + "\n")
	b.WriteString("- questions = []\n")
	b.WriteString("- warnings = []\n")
	b.WriteString("- summary_md = a short human-readable summary of the stall analysis in 1-3 sentences\n")
	b.WriteString("Set evaluator_payload to serialized JSON with this shape:\n")
	b.WriteString(`{"action":"wait","diagnosis":"...","confidence":0.0}`)
	b.WriteString("\n")
	b.WriteString("Do not put JSON in summary_md.\n")
	b.WriteString("Do not wrap the JSON in markdown fences inside evaluator_payload.\n")
	b.WriteString("Do not add prose before or after the JSON inside evaluator_payload.\n")
	b.WriteString("Do not modify files or the workspace.\n")
	return b.String()
}

func ParseStallRecoveryResult(raw string) (*StallRecoveryResult, error) {
	var parsed StallRecoveryResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, evaluatorResultError("parse stall recovery json", err)
	}
	parsed.Action = strings.TrimSpace(parsed.Action)
	parsed.Diagnosis = strings.TrimSpace(parsed.Diagnosis)
	switch parsed.Action {
	case "wait", "restart", "continue", "escalate":
	default:
		return nil, evaluatorResultError(fmt.Sprintf("stall recovery action %q is invalid", parsed.Action), nil)
	}
	if parsed.Confidence < 0 || parsed.Confidence > 1 {
		return nil, evaluatorResultError("stall recovery confidence must be between 0 and 1", nil)
	}
	return &parsed, nil
}

func (e *Evaluator) StallRecovery(ctx context.Context, input StallRecoveryInput) (*StallRecoveryCallResult, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if !e.cfg.Evaluator.StallRecovery.Enabled {
		return nil, &UnavailableError{Reason: "stall_recovery_disabled"}
	}
	if !e.available {
		return nil, &UnavailableError{Reason: e.unavailableWhy}
	}
	response, err := e.execute(ctx, "stall_recovery", BuildStallRecoveryPrompt(input))
	if err != nil {
		return nil, err
	}
	assessment, _, err := decodeRunOutput(response, ParseStallRecoveryResult)
	if err != nil {
		return nil, evaluatorResultError("parse evaluator stall recovery", err)
	}
	return &StallRecoveryCallResult{
		Assessment: assessment,
		Meta:       response.Meta,
	}, nil
}
