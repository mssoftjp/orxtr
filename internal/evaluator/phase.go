package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	PhaseCompletionArtifactName = "phase_completion_assessment.json"
	phaseDiffPromptLimit        = 16 * 1024
	phaseOutputEvidenceLimit    = 4 * 1024
)

type PhaseCompletionInput struct {
	MissionGoal         string
	DoneCriteria        []string
	ForbiddenActions    []string
	PhaseName           string
	PhaseIndex          int
	PhaseCount          int
	PhasePrompt         string
	PhaseMode           string
	PhaseOutputs        []string
	OnInsufficient      string
	AutoContinueAttempt int
	AutoContinueLimit   int
	SummaryMD           string
	NextAction          string
	Warnings            []string
	ChangedPaths        []string
	GitDiff             string
	ReportedOutputs     []string
	OutputEvidence      []PhaseOutputEvidence
}

type PhaseOutputEvidence struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Source  string `json:"source,omitempty"`
}

type PhaseCompletionCallResult struct {
	Assessment *PhaseCompletionResult
	Meta       EvalMeta
}

type PhaseCompletionResult struct {
	Proceed            bool               `json:"proceed"`
	Recommendation     string             `json:"recommendation"`
	CriteriaAssessment []CriterionResult  `json:"criteria_assessment,omitempty"`
	OutputVerification OutputVerification `json:"output_verification"`
	ForbiddenCheck     ForbiddenCheck     `json:"forbidden_check"`
	Quality            QualityAssessment  `json:"quality"`
	Confidence         float64            `json:"confidence"`
}

type CriterionResult struct {
	Criterion string `json:"criterion"`
	Met       bool   `json:"met"`
	Evidence  string `json:"evidence"`
}

type OutputVerification struct {
	Expected []string              `json:"expected"`
	Found    []string              `json:"found"`
	Missing  []MissingOutputDetail `json:"missing"`
}

type MissingOutputDetail struct {
	Output   string `json:"output"`
	Critical bool   `json:"critical"`
	Reason   string `json:"reason"`
}

type ForbiddenCheck struct {
	Violations []ConstraintViolation `json:"violations"`
}

type QualityAssessment struct {
	Rating   string   `json:"rating"`
	Concerns []string `json:"concerns"`
}

type rawPhaseCompletionResult struct {
	Proceed            *bool              `json:"proceed"`
	Recommendation     string             `json:"recommendation"`
	CriteriaAssessment []CriterionResult  `json:"criteria_assessment"`
	OutputVerification OutputVerification `json:"output_verification"`
	ForbiddenCheck     ForbiddenCheck     `json:"forbidden_check"`
	Quality            QualityAssessment  `json:"quality"`
	Confidence         *float64           `json:"confidence"`
}

func BuildPhaseCompletionPrompt(input PhaseCompletionInput) string {
	var b strings.Builder
	b.WriteString("You are a phase completion reviewer for an AI coding mission.\n\n")
	b.WriteString("## Mission\n")
	b.WriteString("Goal: ")
	b.WriteString(strings.TrimSpace(input.MissionGoal))
	b.WriteString("\n")
	appendList(&b, "Overall mission done criteria (context only; later phases may satisfy these)", input.DoneCriteria)
	appendList(&b, "Forbidden actions", input.ForbiddenActions)

	b.WriteString("\n## Phase ")
	fmt.Fprintf(&b, "%q (%d/%d)\n", strings.TrimSpace(input.PhaseName), input.PhaseIndex+1, input.PhaseCount)
	if strings.TrimSpace(input.PhasePrompt) != "" {
		b.WriteString("\n### Phase Prompt\n")
		b.WriteString(strings.TrimSpace(input.PhasePrompt))
		b.WriteString("\n")
	}
	appendList(&b, "Required Phase Outputs", input.PhaseOutputs)
	appendList(&b, "Reported Output Evidence From This Run", input.ReportedOutputs)
	appendPhaseOutputEvidence(&b, input.OutputEvidence)
	if input.AutoContinueLimit > 0 {
		fmt.Fprintf(&b, "\nAuto-continue attempt for this phase: %d/%d\n", input.AutoContinueAttempt, input.AutoContinueLimit)
	}

	b.WriteString("\n## Agent's Completion Report\n")
	b.WriteString("### Summary\n")
	b.WriteString(truncatePromptText(input.SummaryMD, postRunSummaryLimit))
	b.WriteString("\n")
	if strings.TrimSpace(input.NextAction) != "" {
		b.WriteString("\n### Stated Next Action\n")
		b.WriteString(strings.TrimSpace(input.NextAction))
		b.WriteString("\n")
	}
	appendList(&b, "Warnings", input.Warnings)
	appendList(&b, "Changed Files", input.ChangedPaths)
	if diff := truncatePromptText(input.GitDiff, phaseDiffPromptLimit); diff != "(empty)" {
		b.WriteString("\n### Git Diff (truncated)\n```diff\n")
		b.WriteString(diff)
		if !strings.HasSuffix(diff, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}

	b.WriteString("\n## Response Requirements\n")
	b.WriteString("Evaluate whether this phase can advance, not whether the whole mission is already finished.\n")
	b.WriteString("The evaluator runs in an isolated scratch directory, not the original repository checkout.\n")
	b.WriteString("Do not use local file listings from the evaluator workspace to infer whether repository files are present or missing.\n")
	b.WriteString("Base your judgment only on the supplied mission context, completion report, reported output evidence, changed files, and diff.\n")
	b.WriteString("When output evidence excerpts are supplied, treat them as direct evidence of the phase output content.\n")
	b.WriteString("Treat outputs owned by later phases as non-critical for the current phase unless the current phase was explicitly responsible for them.\n")
	if strings.TrimSpace(input.PhaseMode) == "inspect" && strings.TrimSpace(input.OnInsufficient) != "" {
		b.WriteString("This is an inspect phase with on_insufficient routing.\n")
		b.WriteString("If the agent's own audit or supplied output evidence explicitly reports any substantive item as partially_done or not_done, treat quality as insufficient and do not recommend advance unless the unfinished work is explicitly deferred to a later phase by mission design.\n")
		b.WriteString("Do not treat task_state=done for an audit artifact as proof that the phase was sufficient.\n")
	}
	b.WriteString("Return an orxtr structured result with:\n")
	b.WriteString(`- task_state = "done"` + "\n")
	b.WriteString(`- next_action = "none"` + "\n")
	b.WriteString("- questions = []\n")
	b.WriteString("- warnings = []\n")
	b.WriteString("- summary_md = a short human-readable summary of the review in 1-3 sentences\n")
	b.WriteString("Set evaluator_payload to a serialized JSON object with exactly these fields:\n")
	b.WriteString(`- proceed: boolean` + "\n")
	b.WriteString(`- recommendation: string` + "\n")
	b.WriteString(`- criteria_assessment: array of {"criterion": string, "met": boolean, "evidence": string}` + "\n")
	b.WriteString(`- output_verification: {"expected": string[], "found": string[], "missing": [{"output": string, "critical": boolean, "reason": string}]}` + "\n")
	b.WriteString(`- forbidden_check: {"violations": [{"constraint": string, "evidence": string, "severity": "possible"|"definite"}]}` + "\n")
	b.WriteString(`- quality: {"rating": "sufficient"|"needs_revision"|"insufficient", "concerns": string[]}` + "\n")
	b.WriteString(`- confidence: number between 0 and 1` + "\n")
	b.WriteString("Do not put JSON in summary_md.\n")
	b.WriteString("Do not wrap the JSON in markdown fences inside evaluator_payload.\n")
	b.WriteString("Do not add prose before or after the JSON inside evaluator_payload.\n")
	b.WriteString("Do not create files or modify the workspace just to report this review.\n")
	b.WriteString("Choose proceed based on the evidence in this phase; do not default it to true.\n")
	return b.String()
}

func appendPhaseOutputEvidence(b *strings.Builder, evidence []PhaseOutputEvidence) {
	if len(evidence) == 0 {
		return
	}
	b.WriteString("\n### Output Evidence Excerpts\n")
	for _, item := range evidence {
		name := strings.TrimSpace(item.Name)
		content := strings.TrimSpace(item.Content)
		if name == "" || content == "" {
			continue
		}
		b.WriteString("\n#### ")
		b.WriteString(name)
		if source := strings.TrimSpace(item.Source); source != "" {
			b.WriteString(" (")
			b.WriteString(source)
			b.WriteString(")")
		}
		b.WriteString("\n```text\n")
		excerpt := truncatePromptText(content, phaseOutputEvidenceLimit)
		b.WriteString(excerpt)
		if !strings.HasSuffix(excerpt, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}
}

func ParsePhaseCompletionResult(raw string) (*PhaseCompletionResult, error) {
	var parsed rawPhaseCompletionResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, evaluatorResultError("parse phase completion json", err)
	}
	if parsed.Proceed == nil {
		return nil, evaluatorResultError("phase completion result missing proceed", nil)
	}
	if parsed.Confidence == nil {
		return nil, evaluatorResultError("phase completion result missing confidence", nil)
	}
	result := &PhaseCompletionResult{
		Proceed:            *parsed.Proceed,
		Recommendation:     strings.TrimSpace(parsed.Recommendation),
		CriteriaAssessment: sanitizeCriteriaResults(parsed.CriteriaAssessment),
		OutputVerification: sanitizeOutputVerification(parsed.OutputVerification),
		ForbiddenCheck: ForbiddenCheck{
			Violations: sanitizeConstraints(ConstraintAssessment{
				ForbiddenViolations: parsed.ForbiddenCheck.Violations,
			}).ForbiddenViolations,
		},
		Quality: QualityAssessment{
			Rating:   strings.TrimSpace(parsed.Quality.Rating),
			Concerns: trimmedValues(parsed.Quality.Concerns),
		},
		Confidence: *parsed.Confidence,
	}
	if err := validatePhaseCompletionResult(result); err != nil {
		return nil, err
	}
	return result, nil
}

func (e *Evaluator) PhaseCompletionAssessment(ctx context.Context, input PhaseCompletionInput) (*PhaseCompletionCallResult, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if !e.cfg.Evaluator.PhaseCompletion.Enabled {
		return nil, &UnavailableError{Reason: "phase_completion_disabled"}
	}
	if !e.available {
		return nil, &UnavailableError{Reason: e.unavailableWhy}
	}
	response, err := e.execute(ctx, "phase_completion", BuildPhaseCompletionPrompt(input))
	if err != nil {
		return nil, err
	}
	assessment, _, err := decodeRunOutput(response, ParsePhaseCompletionResult)
	if err != nil {
		return nil, evaluatorResultError("parse evaluator phase completion assessment", err)
	}
	return &PhaseCompletionCallResult{
		Assessment: assessment,
		Meta:       response.Meta,
	}, nil
}

func sanitizeCriteriaResults(in []CriterionResult) []CriterionResult {
	if len(in) == 0 {
		return nil
	}
	out := make([]CriterionResult, 0, len(in))
	for _, item := range in {
		item.Criterion = strings.TrimSpace(item.Criterion)
		item.Evidence = strings.TrimSpace(item.Evidence)
		if item.Criterion == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func sanitizeOutputVerification(in OutputVerification) OutputVerification {
	out := OutputVerification{
		Expected: trimmedValues(in.Expected),
		Found:    trimmedValues(in.Found),
	}
	if len(in.Missing) == 0 {
		return out
	}
	out.Missing = make([]MissingOutputDetail, 0, len(in.Missing))
	for _, missing := range in.Missing {
		missing.Output = strings.TrimSpace(missing.Output)
		missing.Reason = strings.TrimSpace(missing.Reason)
		if missing.Output == "" {
			continue
		}
		out.Missing = append(out.Missing, missing)
	}
	return out
}

func validatePhaseCompletionResult(result *PhaseCompletionResult) error {
	if result == nil {
		return evaluatorResultError("missing phase completion result", nil)
	}
	if result.Confidence < 0 || result.Confidence > 1 {
		return evaluatorResultError("phase completion confidence must be between 0 and 1", nil)
	}
	switch result.Quality.Rating {
	case "", "sufficient", "needs_revision", "insufficient":
	default:
		return evaluatorResultError(fmt.Sprintf("phase completion quality rating %q is invalid", result.Quality.Rating), nil)
	}
	for _, violation := range result.ForbiddenCheck.Violations {
		switch violation.Severity {
		case "", ViolationSeverityDefinite, ViolationSeverityPossible:
		default:
			return evaluatorResultError(fmt.Sprintf("phase completion violation severity %q is invalid", violation.Severity), nil)
		}
	}
	return nil
}
