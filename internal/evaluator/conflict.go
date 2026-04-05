package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type ConflictTriageInput struct {
	MissionGoal     string
	TargetBranch    string
	CandidateBranch string
	Operation       string
	Output          string
	Files           []ConflictTriageFile
}

type ConflictTriageFile struct {
	Path    string `json:"path"`
	Excerpt string `json:"excerpt,omitempty"`
}

type ConflictTriageResult struct {
	Classification string                     `json:"classification"`
	Summary        string                     `json:"summary"`
	Files          []ConflictTriageAssessment `json:"files"`
}

type ConflictTriageAssessment struct {
	Path           string  `json:"path"`
	Classification string  `json:"classification"`
	Resolution     string  `json:"resolution,omitempty"`
	Reason         string  `json:"reason,omitempty"`
	Confidence     float64 `json:"confidence"`
}

type ConflictTriageCallResult struct {
	Triage *ConflictTriageResult
	Meta   EvalMeta
}

type rawConflictTriageResult struct {
	Classification string                     `json:"classification"`
	Summary        string                     `json:"summary"`
	Files          []ConflictTriageAssessment `json:"files"`
}

func BuildConflictTriagePrompt(input ConflictTriageInput) string {
	var b strings.Builder
	b.WriteString("You are a git conflict analyst for orxtr promotion recovery.\n\n")
	b.WriteString("## Context\n")
	b.WriteString("Mission goal: ")
	b.WriteString(strings.TrimSpace(input.MissionGoal))
	b.WriteString("\n")
	if strings.TrimSpace(input.TargetBranch) != "" {
		b.WriteString("Target branch: ")
		b.WriteString(strings.TrimSpace(input.TargetBranch))
		b.WriteString("\n")
	}
	if strings.TrimSpace(input.CandidateBranch) != "" {
		b.WriteString("Candidate branch: ")
		b.WriteString(strings.TrimSpace(input.CandidateBranch))
		b.WriteString("\n")
	}
	if strings.TrimSpace(input.Operation) != "" {
		b.WriteString("Operation: ")
		b.WriteString(strings.TrimSpace(input.Operation))
		b.WriteString("\n")
	}
	if len(input.Files) > 0 {
		b.WriteString("\nConflicted files:\n")
		for _, file := range input.Files {
			if path := strings.TrimSpace(file.Path); path != "" {
				b.WriteString("- ")
				b.WriteString(path)
				b.WriteByte('\n')
				if excerpt := strings.TrimSpace(file.Excerpt); excerpt != "" {
					b.WriteString("  conflict excerpt:\n")
					b.WriteString("  ```\n")
					for _, line := range strings.Split(truncatePromptText(excerpt, 2048), "\n") {
						b.WriteString("  ")
						b.WriteString(line)
						b.WriteByte('\n')
					}
					b.WriteString("  ```\n")
				}
			}
		}
	}
	if strings.TrimSpace(input.Output) != "" {
		b.WriteString("\nGit output:\n```\n")
		b.WriteString(truncatePromptText(input.Output, 4096))
		if !strings.HasSuffix(input.Output, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}
	b.WriteString("\n## Instructions\n")
	b.WriteString("Classify whether the conflict is mechanical, semantic, or unclear.\n")
	b.WriteString("Only use safe resolutions when every conflicted file is mechanical and the conflict excerpt makes the full-file resolution unambiguous.\n")
	b.WriteString("Valid resolutions are:\n")
	b.WriteString(`- "take_target"` + "\n")
	b.WriteString(`- "take_candidate"` + "\n")
	b.WriteString(`- "" when no safe automatic resolution should be applied` + "\n\n")
	b.WriteString("## Response Requirements\n")
	b.WriteString("Return an orxtr structured result with:\n")
	b.WriteString(`- task_state = "done"` + "\n")
	b.WriteString(`- next_action = "none"` + "\n")
	b.WriteString("- questions = []\n")
	b.WriteString("- warnings = []\n")
	b.WriteString("- summary_md = a short human-readable summary of the conflict triage in 1-3 sentences\n")
	b.WriteString("Set evaluator_payload to serialized JSON with this shape:\n")
	b.WriteString(`{"classification":"mechanical","summary":"...","files":[{"path":"file.txt","classification":"mechanical","resolution":"take_candidate","reason":"generated file overwrite","confidence":0.0}]}`)
	b.WriteString("\n")
	b.WriteString("Do not put JSON in summary_md.\n")
	b.WriteString("Do not wrap the JSON in markdown fences inside evaluator_payload.\n")
	b.WriteString("Do not add prose before or after the JSON inside evaluator_payload.\n")
	b.WriteString("Do not create files or modify the workspace just to report this triage.\n")
	return b.String()
}

func ParseConflictTriageResult(raw string) (*ConflictTriageResult, error) {
	var parsed rawConflictTriageResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, evaluatorResultError("parse conflict triage json", err)
	}
	result := &ConflictTriageResult{
		Classification: strings.TrimSpace(parsed.Classification),
		Summary:        strings.TrimSpace(parsed.Summary),
	}
	switch result.Classification {
	case "mechanical", "semantic", "unclear":
	default:
		return nil, evaluatorResultError(fmt.Sprintf("conflict triage classification %q is invalid", result.Classification), nil)
	}
	if len(parsed.Files) == 0 {
		return result, nil
	}
	result.Files = make([]ConflictTriageAssessment, 0, len(parsed.Files))
	for _, file := range parsed.Files {
		file.Path = strings.TrimSpace(file.Path)
		file.Classification = strings.TrimSpace(file.Classification)
		file.Resolution = strings.TrimSpace(file.Resolution)
		file.Reason = strings.TrimSpace(file.Reason)
		if file.Path == "" {
			continue
		}
		switch file.Classification {
		case "mechanical", "semantic", "unclear":
		default:
			return nil, evaluatorResultError(fmt.Sprintf("conflict triage file classification %q is invalid", file.Classification), nil)
		}
		switch file.Resolution {
		case "", "take_target", "take_candidate":
		default:
			return nil, evaluatorResultError(fmt.Sprintf("conflict triage resolution %q is invalid", file.Resolution), nil)
		}
		if file.Confidence < 0 || file.Confidence > 1 {
			return nil, evaluatorResultError(fmt.Sprintf("conflict triage confidence for %q must be between 0 and 1", file.Path), nil)
		}
		result.Files = append(result.Files, file)
	}
	return result, nil
}

func (e *Evaluator) ConflictTriage(ctx context.Context, input ConflictTriageInput) (*ConflictTriageCallResult, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if !e.cfg.Evaluator.ConflictTriage.Enabled {
		return nil, &UnavailableError{Reason: "conflict_triage_disabled"}
	}
	if !e.available {
		return nil, &UnavailableError{Reason: e.unavailableWhy}
	}
	response, err := e.execute(ctx, "conflict_triage", BuildConflictTriagePrompt(input))
	if err != nil {
		return nil, err
	}
	triage, _, err := decodeRunOutput(response, ParseConflictTriageResult)
	if err != nil {
		return nil, evaluatorResultError("parse evaluator conflict triage", err)
	}
	return &ConflictTriageCallResult{
		Triage: triage,
		Meta:   response.Meta,
	}, nil
}
