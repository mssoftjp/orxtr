package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/schema"
)

type GateTriageInput struct {
	Gates            []GateTriageEntry
	SummaryMD        string
	ChangedPaths     []string
	MissionGoal      string
	PhaseName        string
	PhaseIndex       int
	PassingGateCount int
	GateContext      string
}

type GateTriageEntry struct {
	Name          string `json:"name"`
	Command       string `json:"command"`
	Passed        bool   `json:"passed"`
	ExitCode      int    `json:"exit_code"`
	Output        string `json:"output"`
	FailureAction string `json:"failure_action"`
}

type GateTriageResult struct {
	Gates []GateTriageAssessment `json:"gates"`
}

type GateTriageAssessment struct {
	Name              string  `json:"name"`
	FailureType       string  `json:"failure_type"`
	Diagnosis         string  `json:"diagnosis"`
	RecommendedAction string  `json:"recommended_action"`
	RetryHint         string  `json:"retry_hint,omitempty"`
	Confidence        float64 `json:"confidence"`
}

type GateTriageCallResult struct {
	Triage *GateTriageResult
	Meta   EvalMeta
}

type rawGateTriageResult struct {
	Gates []GateTriageAssessment `json:"gates"`
}

func BuildGateTriagePrompt(input GateTriageInput) string {
	var b strings.Builder
	b.WriteString("You are a verification gate analyst for an AI coding mission.\n\n")
	b.WriteString("## Context\n")
	b.WriteString("Mission goal: ")
	b.WriteString(strings.TrimSpace(input.MissionGoal))
	b.WriteString("\n")
	if strings.TrimSpace(input.PhaseName) != "" {
		b.WriteString("Phase: ")
		b.WriteString(strings.TrimSpace(input.PhaseName))
		b.WriteString("\n")
	}
	if input.PhaseIndex >= 0 {
		fmt.Fprintf(&b, "Phase index: %d\n", input.PhaseIndex)
	}
	if strings.TrimSpace(input.GateContext) != "" {
		b.WriteString("Gate context: ")
		b.WriteString(strings.TrimSpace(input.GateContext))
		b.WriteString("\n")
	}
	if input.PassingGateCount > 0 {
		fmt.Fprintf(&b, "Passing gates omitted from detailed triage: %d\n", input.PassingGateCount)
	}
	b.WriteString("\n### Agent's Work Summary\n")
	b.WriteString(truncatePromptText(input.SummaryMD, 2048))
	b.WriteString("\n")
	appendList(&b, "Changed Files", input.ChangedPaths)

	b.WriteString("\n## Gate Results\n")
	for _, gate := range input.Gates {
		b.WriteString("\n### Gate: ")
		b.WriteString(strings.TrimSpace(gate.Name))
		b.WriteString("\nCommand: `")
		b.WriteString(strings.TrimSpace(gate.Command))
		b.WriteString("`\n")
		if gate.Passed {
			b.WriteString("Status: PASS\n")
		} else {
			fmt.Fprintf(&b, "Status: FAIL (exit code %d)\n", gate.ExitCode)
		}
		b.WriteString("Default action on failure: ")
		b.WriteString(strings.TrimSpace(gate.FailureAction))
		b.WriteString("\n")
		if !gate.Passed && strings.TrimSpace(gate.Output) != "" {
			b.WriteString("Output:\n```\n")
			b.WriteString(truncatePromptText(gate.Output, 4096))
			if !strings.HasSuffix(gate.Output, "\n") {
				b.WriteByte('\n')
			}
			b.WriteString("```\n")
		}
	}

	b.WriteString("\n## Instructions\n")
	appendEvidenceBoundary(&b, "Judge only from the supplied mission goal, phase context, agent summary, changed files, and gate outputs. Do not assume repository state or unseen test behavior beyond that evidence.")
	b.WriteString("For each failed gate, classify the failure and recommend an action.\n")
	b.WriteString("Failure types:\n")
	b.WriteString(`- "flaky": infrastructure issue or transient failure` + "\n")
	b.WriteString(`- "fixable": real but bounded issue likely fixable in one retry` + "\n")
	b.WriteString(`- "fundamental": deep problem or mismatch that likely needs guidance` + "\n\n")
	b.WriteString("## Response Requirements\n")
	b.WriteString("Return an orxtr structured result with:\n")
	b.WriteString(`- task_state = "done"` + "\n")
	b.WriteString(`- next_action = "none"` + "\n")
	b.WriteString("- questions = []\n")
	b.WriteString("- warnings = []\n")
	b.WriteString("- summary_md = a short human-readable summary of the gate triage in 1-3 sentences\n")
	b.WriteString("Set evaluator_payload to a serialized JSON object with this shape:\n")
	b.WriteString(`{"gates":[{"name":"test","failure_type":"fixable","diagnosis":"...","recommended_action":"retry","retry_hint":"...","confidence":0.0}]}`)
	b.WriteString("\n")
	b.WriteString("Do not put JSON in summary_md.\n")
	b.WriteString("Do not wrap the JSON in markdown fences inside evaluator_payload.\n")
	b.WriteString("Do not add prose before or after the JSON inside evaluator_payload.\n")
	b.WriteString("Do not create files or modify the workspace just to report this triage.\n")
	return b.String()
}

func ParseGateTriageResult(raw string) (*GateTriageResult, error) {
	var parsed rawGateTriageResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, evaluatorResultError("parse gate triage json", err)
	}
	result := &GateTriageResult{}
	if len(parsed.Gates) > 0 {
		result.Gates = make([]GateTriageAssessment, 0, len(parsed.Gates))
		for _, gate := range parsed.Gates {
			gate.Name = strings.TrimSpace(gate.Name)
			gate.FailureType = strings.TrimSpace(gate.FailureType)
			gate.Diagnosis = strings.TrimSpace(gate.Diagnosis)
			gate.RecommendedAction = strings.TrimSpace(gate.RecommendedAction)
			gate.RetryHint = strings.TrimSpace(gate.RetryHint)
			if gate.Name == "" {
				continue
			}
			if gate.Confidence < 0 || gate.Confidence > 1 {
				return nil, evaluatorResultError(fmt.Sprintf("gate triage confidence for %q must be between 0 and 1", gate.Name), nil)
			}
			switch gate.FailureType {
			case "flaky", "fixable", "fundamental":
			default:
				return nil, evaluatorResultError(fmt.Sprintf("gate triage failure_type %q is invalid", gate.FailureType), nil)
			}
			switch gate.RecommendedAction {
			case "", schema.GateFailureRetry, schema.GateFailureEscalate, schema.GateFailureIgnore:
			default:
				return nil, evaluatorResultError(fmt.Sprintf("gate triage recommended_action %q is invalid", gate.RecommendedAction), nil)
			}
			result.Gates = append(result.Gates, gate)
		}
	}
	return result, nil
}

func (e *Evaluator) GateFailureTriage(ctx context.Context, input GateTriageInput) (*GateTriageCallResult, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if !e.cfg.Evaluator.GateTriage.Enabled {
		return nil, &UnavailableError{Reason: "gate_triage_disabled"}
	}
	if !e.available {
		return nil, &UnavailableError{Reason: e.unavailableWhy}
	}
	response, err := e.execute(ctx, "gate_triage", BuildGateTriagePrompt(input))
	if err != nil {
		return nil, err
	}
	triage, _, err := decodeRunOutput(response, ParseGateTriageResult)
	if err != nil {
		return nil, evaluatorResultError("parse evaluator gate triage", err)
	}
	return &GateTriageCallResult{
		Triage: triage,
		Meta:   response.Meta,
	}, nil
}
