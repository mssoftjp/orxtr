package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type FailureTriageInput struct {
	MissionGoal                 string
	PhaseName                   string
	Provider                    string
	RuntimeState                string
	TaskState                   string
	ErrorCode                   string
	ProviderErrorCode           string
	ErrorMessage                string
	FailureSummary              string
	SummaryMD                   string
	NextAction                  string
	Warnings                    []string
	ChangedPaths                []string
	ReportedOutputs             []string
	OutputEvidence              []PhaseOutputEvidence
	StderrExcerpt               string
	DeterministicClassification string
	RecoveryClass               string
}

type FailureTriageResult struct {
	FailureType       string  `json:"failure_type"`
	Diagnosis         string  `json:"diagnosis"`
	RecommendedAction string  `json:"recommended_action"`
	RetryHint         string  `json:"retry_hint,omitempty"`
	Confidence        float64 `json:"confidence"`
}

type FailureTriageCallResult struct {
	Assessment *FailureTriageResult
	Meta       EvalMeta
}

func BuildFailureTriagePrompt(input FailureTriageInput) string {
	var b strings.Builder
	b.WriteString("You are a failure triage analyst for an orxtr mission run.\n\n")
	b.WriteString("## Context\n")
	b.WriteString("Mission goal: ")
	b.WriteString(strings.TrimSpace(input.MissionGoal))
	b.WriteString("\n")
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
	if runtimeState := strings.TrimSpace(input.RuntimeState); runtimeState != "" {
		b.WriteString("Runtime state: ")
		b.WriteString(runtimeState)
		b.WriteString("\n")
	}
	if taskState := strings.TrimSpace(input.TaskState); taskState != "" {
		b.WriteString("Task state: ")
		b.WriteString(taskState)
		b.WriteString("\n")
	}
	if classification := strings.TrimSpace(input.DeterministicClassification); classification != "" {
		b.WriteString("Heuristic pre-classification (confirm or override): ")
		b.WriteString(classification)
		b.WriteString("\n")
	}
	if recoveryClass := strings.TrimSpace(input.RecoveryClass); recoveryClass != "" {
		b.WriteString("Current recovery class: ")
		b.WriteString(recoveryClass)
		b.WriteString("\n")
	}
	if code := strings.TrimSpace(input.ErrorCode); code != "" {
		b.WriteString("Error code: ")
		b.WriteString(code)
		b.WriteString("\n")
	}
	if providerCode := strings.TrimSpace(input.ProviderErrorCode); providerCode != "" {
		b.WriteString("Provider error code: ")
		b.WriteString(providerCode)
		b.WriteString("\n")
	}
	if message := strings.TrimSpace(input.ErrorMessage); message != "" {
		b.WriteString("Error message: ")
		b.WriteString(message)
		b.WriteString("\n")
	}
	if summary := strings.TrimSpace(input.FailureSummary); summary != "" {
		b.WriteString("Failure summary: ")
		b.WriteString(summary)
		b.WriteString("\n")
	}

	if summary := strings.TrimSpace(input.SummaryMD); summary != "" {
		b.WriteString("\n## Agent Summary\n")
		b.WriteString(truncatePromptText(summary, 2048))
		b.WriteString("\n")
	}
	if next := strings.TrimSpace(input.NextAction); next != "" {
		b.WriteString("\n## Agent Next Action\n")
		b.WriteString(truncatePromptText(next, 512))
		b.WriteString("\n")
	}
	appendList(&b, "Warnings", input.Warnings)
	appendList(&b, "Changed Files", input.ChangedPaths)
	appendList(&b, "Reported Outputs", input.ReportedOutputs)

	if len(input.OutputEvidence) > 0 {
		b.WriteString("\n## Output Evidence\n")
		for _, output := range input.OutputEvidence {
			name := strings.TrimSpace(output.Name)
			if name == "" {
				continue
			}
			b.WriteString("\n### Output: ")
			b.WriteString(name)
			b.WriteString("\n")
			if source := strings.TrimSpace(output.Source); source != "" {
				b.WriteString("Source: ")
				b.WriteString(source)
				b.WriteString("\n")
			}
			b.WriteString("Content:\n```\n")
			b.WriteString(truncatePromptText(output.Content, 1024))
			if !strings.HasSuffix(output.Content, "\n") {
				b.WriteByte('\n')
			}
			b.WriteString("```\n")
		}
	}
	if stderr := strings.TrimSpace(input.StderrExcerpt); stderr != "" {
		b.WriteString("\n## Stderr Excerpt\n```\n")
		b.WriteString(truncatePromptText(stderr, 2048))
		if !strings.HasSuffix(stderr, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}

	b.WriteString("\n## Instructions\n")
	appendEvidenceBoundary(&b, "Judge only from the supplied mission context, agent summary, changed files, outputs, stderr excerpt, and failure metadata. Do not assume hidden provider state or repository facts beyond that evidence.")
	b.WriteString("Classify this failure and recommend the next orxtr policy action.\n")
	b.WriteString("Do not invent execution mechanics. orxtr decides retry budgets and whether any retry is allowed.\n")
	b.WriteString("Valid failure_type values:\n")
	b.WriteString(`- "transient"` + "\n")
	b.WriteString(`- "recoverable"` + "\n")
	b.WriteString(`- "platform"` + "\n")
	b.WriteString(`- "ambiguous"` + "\n\n")
	b.WriteString("Valid recommended_action values:\n")
	b.WriteString(`- "retry"` + "\n")
	b.WriteString(`- "pause"` + "\n")
	b.WriteString(`- "escalate"` + "\n\n")
	b.WriteString("## Response Requirements\n")
	b.WriteString("Return an orxtr structured result with:\n")
	b.WriteString(`- task_state = "done"` + "\n")
	b.WriteString(`- next_action = "none"` + "\n")
	b.WriteString("- questions = []\n")
	b.WriteString("- warnings = []\n")
	b.WriteString("- summary_md = a short human-readable summary of the failure triage in 1-3 sentences\n")
	b.WriteString("Set evaluator_payload to serialized JSON with this shape:\n")
	b.WriteString(`{"failure_type":"recoverable","diagnosis":"...","recommended_action":"pause","retry_hint":"...","confidence":0.0}`)
	b.WriteString("\n")
	b.WriteString("Do not put JSON in summary_md.\n")
	b.WriteString("Do not wrap the JSON in markdown fences inside evaluator_payload.\n")
	b.WriteString("Do not add prose before or after the JSON inside evaluator_payload.\n")
	b.WriteString("Do not create files or modify the workspace just to report this triage.\n")
	return b.String()
}

func ParseFailureTriageResult(raw string) (*FailureTriageResult, error) {
	var parsed FailureTriageResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, evaluatorResultError("parse failure triage json", err)
	}
	parsed.FailureType = strings.TrimSpace(parsed.FailureType)
	parsed.Diagnosis = strings.TrimSpace(parsed.Diagnosis)
	parsed.RecommendedAction = strings.TrimSpace(parsed.RecommendedAction)
	parsed.RetryHint = strings.TrimSpace(parsed.RetryHint)
	switch parsed.FailureType {
	case "transient", "recoverable", "platform", "ambiguous":
	default:
		return nil, evaluatorResultError(fmt.Sprintf("failure triage failure_type %q is invalid", parsed.FailureType), nil)
	}
	switch parsed.RecommendedAction {
	case "retry", "pause", "escalate":
	default:
		return nil, evaluatorResultError(fmt.Sprintf("failure triage recommended_action %q is invalid", parsed.RecommendedAction), nil)
	}
	if parsed.Confidence < 0 || parsed.Confidence > 1 {
		return nil, evaluatorResultError("failure triage confidence must be between 0 and 1", nil)
	}
	return &parsed, nil
}

func (e *Evaluator) FailureTriage(ctx context.Context, input FailureTriageInput) (*FailureTriageCallResult, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if !e.cfg.Evaluator.FailureTriage.Enabled {
		return nil, &UnavailableError{Reason: "failure_triage_disabled"}
	}
	if !e.available {
		return nil, &UnavailableError{Reason: e.unavailableWhy}
	}
	response, err := e.execute(ctx, "failure_triage", BuildFailureTriagePrompt(input))
	if err != nil {
		return nil, err
	}
	assessment, _, err := decodeRunOutput(response, ParseFailureTriageResult)
	if err != nil {
		return nil, evaluatorResultError("parse evaluator failure triage", err)
	}
	return &FailureTriageCallResult{
		Assessment: assessment,
		Meta:       response.Meta,
	}, nil
}
