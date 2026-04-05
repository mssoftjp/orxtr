package evaluator

import (
	"encoding/json"
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const (
	driftDiffPromptLimit        = 16 * 1024
	driftSummaryPromptLimit     = 4 * 1024
	driftNextActionLimit        = 512
	driftEvaluationArtifactName = "drift_evaluation.json"
)

type DriftPromptInput struct {
	MissionGoal      string
	MissionTasks     []string
	DoneCriteria     []string
	ForbiddenActions []string
	PhaseName        string
	PhasePrompt      string
	CustomCriteria   []string
	SummaryMD        string
	NextAction       string
	ChangedPaths     []string
	GitDiff          string
}

type rawDriftEvaluationResult struct {
	DriftScore         *int     `json:"drift_score"`
	Classification     string   `json:"classification"`
	Explanation        string   `json:"explanation"`
	SpecificConcerns   []string `json:"specific_concerns"`
	RecommendedAction  string   `json:"recommended_action"`
	SteeringSuggestion string   `json:"steering_suggestion"`
	Confidence         *float64 `json:"confidence"`
}

func BuildDriftEvaluationPrompt(input DriftPromptInput) string {
	var b strings.Builder
	b.WriteString("## Drift Evaluation\n\n")
	b.WriteString("You are evaluating whether an orxtr-managed coding run is still aligned with its mission.\n")
	b.WriteString("Do not edit files. Read the mission, current phase context, diff, and latest summary, then assess whether the work is on track.\n")
	b.WriteString("Do not default to on_track when the supplied evidence is ambiguous or incomplete.\n")
	b.WriteString("Judge only from the supplied mission, phase context, latest summary, changed files, and diff. Do not assume repository state beyond that evidence.\n\n")

	if goal := strings.TrimSpace(input.MissionGoal); goal != "" {
		b.WriteString("### Mission\n")
		b.WriteString("Goal: ")
		b.WriteString(goal)
		b.WriteString("\n")
	}
	appendList(&b, "Tasks", input.MissionTasks)
	appendList(&b, "Done criteria", input.DoneCriteria)
	appendList(&b, "Forbidden actions", input.ForbiddenActions)

	if phaseName := strings.TrimSpace(input.PhaseName); phaseName != "" {
		b.WriteString("\n### Current Phase\n")
		b.WriteString("Name: ")
		b.WriteString(phaseName)
		b.WriteByte('\n')
		if prompt := strings.TrimSpace(input.PhasePrompt); prompt != "" {
			b.WriteString("Prompt:\n")
			b.WriteString(prompt)
			b.WriteString("\n")
		}
	}

	appendList(&b, "Custom Evaluation Criteria", input.CustomCriteria)

	b.WriteString("\n### Work Done So Far\n")
	if summary := strings.TrimSpace(input.SummaryMD); summary != "" {
		b.WriteString("Latest summary:\n")
		b.WriteString(truncatePromptText(summary, driftSummaryPromptLimit))
		b.WriteString("\n")
	}
	if nextAction := strings.TrimSpace(input.NextAction); nextAction != "" {
		b.WriteString("\nLatest next action: ")
		b.WriteString(truncatePromptText(nextAction, driftNextActionLimit))
		b.WriteByte('\n')
	}
	appendList(&b, "Changed files in this phase", input.ChangedPaths)
	if diff := truncatePromptText(input.GitDiff, driftDiffPromptLimit); diff != "(empty)" {
		b.WriteString("\nGit diff (truncated):\n```diff\n")
		b.WriteString(diff)
		if !strings.HasSuffix(diff, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}

	b.WriteString("\n### Response Requirements\n")
	b.WriteString("Return an orxtr structured result with:\n")
	b.WriteString(`- task_state = "done"` + "\n")
	b.WriteString(`- next_action = "none"` + "\n")
	b.WriteString("- questions = []\n")
	b.WriteString("- warnings = []\n")
	b.WriteString("- summary_md = a short human-readable summary of the drift evaluation in 1-3 sentences\n")
	b.WriteString("Set evaluator_payload to a serialized JSON object with exactly these fields:\n")
	b.WriteString(`- drift_score: integer from 1 to 5` + "\n")
	b.WriteString(`- classification: "on_track" | "minor_drift" | "major_drift"` + "\n")
	b.WriteString(`- explanation: string` + "\n")
	b.WriteString(`- specific_concerns: string[]` + "\n")
	b.WriteString(`- recommended_action: "continue" | "steer" | "abort"` + "\n")
	b.WriteString(`- steering_suggestion: string` + "\n")
	b.WriteString(`- confidence: number between 0 and 1` + "\n")
	b.WriteString("Do not put JSON in summary_md.\n")
	b.WriteString("Do not wrap the JSON in markdown fences inside evaluator_payload.\n")
	b.WriteString("Do not add prose before or after the JSON inside evaluator_payload.\n")
	b.WriteString("Do not create files or modify the workspace just to report this review.\n")
	return b.String()
}

func ParseDriftEvaluationResult(raw string) (*schema.DriftResult, error) {
	var parsed rawDriftEvaluationResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, evaluatorResultError("parse drift evaluation json", err)
	}
	if parsed.DriftScore == nil {
		return nil, evaluatorResultError("drift_score is required", nil)
	}
	if parsed.Confidence == nil {
		return nil, evaluatorResultError("confidence is required", nil)
	}
	result := &schema.DriftResult{
		DriftScore:         *parsed.DriftScore,
		Classification:     strings.TrimSpace(parsed.Classification),
		Explanation:        strings.TrimSpace(parsed.Explanation),
		SpecificConcerns:   trimmedValues(parsed.SpecificConcerns),
		RecommendedAction:  strings.TrimSpace(parsed.RecommendedAction),
		SteeringSuggestion: strings.TrimSpace(parsed.SteeringSuggestion),
		Confidence:         *parsed.Confidence,
	}
	if err := validateDriftEvaluationResult(result); err != nil {
		return nil, err
	}
	return result, nil
}

func validateDriftEvaluationResult(result *schema.DriftResult) error {
	if result == nil {
		return evaluatorResultError("missing drift result", nil)
	}
	if result.DriftScore < 1 || result.DriftScore > 5 {
		return evaluatorResultError("drift_score must be between 1 and 5", nil)
	}
	switch strings.TrimSpace(result.Classification) {
	case schema.DriftClassificationOnTrack, schema.DriftClassificationMinor, schema.DriftClassificationMajor:
	default:
		return evaluatorResultError("classification must be on_track, minor_drift, or major_drift", nil)
	}
	if strings.TrimSpace(result.Explanation) == "" {
		return evaluatorResultError("explanation is required", nil)
	}
	switch action := strings.TrimSpace(result.RecommendedAction); action {
	case "continue", "steer", "abort":
	default:
		return evaluatorResultError("recommended_action must be continue, steer, or abort", nil)
	}
	if result.Confidence < 0 || result.Confidence > 1 {
		return evaluatorResultError("confidence must be between 0 and 1", nil)
	}
	return nil
}

func DriftFallbackDecision(ts string, runID string, record *schema.DriftRecord, reason error) schema.SupervisoryDecision {
	fallbackReason := ""
	if reason != nil {
		fallbackReason = strings.TrimSpace(reason.Error())
	}
	decision := schema.SupervisoryDecision{
		TS:             ts,
		RunID:          runID,
		Type:           "drift_evaluation",
		Response:       "drift_continue",
		Justification:  "drift evaluator failed, so orxtr kept the current phase running instead of pausing on weak evidence",
		PolicyRef:      "evaluator.drift",
		Detail:         fallbackReason,
		FallbackUsed:   true,
		FallbackReason: fallbackReason,
	}
	if record != nil {
		decision.EvaluatorRunID = strings.TrimSpace(record.EvaluatorRunID)
		decision.EvaluatorModel = strings.TrimSpace(record.EvaluatorModel)
		decision.LatencyMS = record.LatencyMS
		decision.InputTokens = record.InputTokens
		decision.OutputTokens = record.OutputTokens
	}
	return decision
}
