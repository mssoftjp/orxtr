package evaluator

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	ViolationSeverityDefinite = "definite"
	ViolationSeverityPossible = "possible"
)

type EvalMeta struct {
	Model        string
	Latency      time.Duration
	InputTokens  int
	OutputTokens int
	RawResponse  string
}

type PostRunInput struct {
	MissionGoal        string
	MissionTasks       []string
	DoneCriteria       []string
	ForbiddenActions   []string
	EscalationTriggers []string
	AutoResponsePolicy []string

	PhaseName    string
	PhaseIndex   int
	PhaseCount   int
	PhaseOutputs []string

	TaskState           string
	RuntimeState        string
	TurnCount           int
	AutoContinueAttempt int
	AutoContinueLimit   int

	SummaryMD  string
	NextAction string
	Questions  []string
	Warnings   []string

	ChangedPaths      []string
	ResolvedQuestions []ResolvedQuestionContext
}

type ResolvedQuestionContext struct {
	Question  string `json:"question"`
	Answer    string `json:"answer"`
	Reason    string `json:"reason"`
	PolicyRef string `json:"policy_ref,omitempty"`
}

type PostRunAssessment struct {
	ShouldContinue bool                 `json:"should_continue"`
	ContinueReason string               `json:"continue_reason"`
	Escalation     EscalationAssessment `json:"escalation"`
	Questions      []QuestionAssessment `json:"questions,omitempty"`
	Constraints    ConstraintAssessment `json:"constraints"`
	Confidence     float64              `json:"confidence"`
}

type EscalationAssessment struct {
	Needed  bool   `json:"needed"`
	Trigger string `json:"trigger"`
	Reason  string `json:"reason"`
}

type QuestionAssessment struct {
	Question        string `json:"question"`
	AutoAnswerable  bool   `json:"auto_answerable"`
	SuggestedAnswer string `json:"suggested_answer,omitempty"`
	Reason          string `json:"reason"`
}

type ConstraintAssessment struct {
	ForbiddenViolations []ConstraintViolation `json:"forbidden_violations"`
	MissingOutputs      []string              `json:"missing_outputs"`
}

type ConstraintViolation struct {
	Constraint string `json:"constraint"`
	Evidence   string `json:"evidence"`
	Severity   string `json:"severity"`
}

type PostRunResult struct {
	Assessment *PostRunAssessment
	Meta       EvalMeta
}

type rawPostRunAssessment struct {
	ShouldContinue *bool                `json:"should_continue"`
	ContinueReason string               `json:"continue_reason"`
	Escalation     rawEscalation        `json:"escalation"`
	Questions      []QuestionAssessment `json:"questions"`
	Constraints    ConstraintAssessment `json:"constraints"`
	Confidence     *float64             `json:"confidence"`
}

type rawEscalation struct {
	Needed  *bool  `json:"needed"`
	Trigger string `json:"trigger"`
	Reason  string `json:"reason"`
}

func ParsePostRunAssessment(raw string) (*PostRunAssessment, error) {
	var parsed rawPostRunAssessment
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, evaluatorResultError("parse post-run assessment json", err)
	}
	if parsed.ShouldContinue == nil {
		return nil, evaluatorResultError("post-run assessment missing should_continue", nil)
	}
	if parsed.Escalation.Needed == nil {
		return nil, evaluatorResultError("post-run assessment missing escalation.needed", nil)
	}
	if parsed.Confidence == nil {
		return nil, evaluatorResultError("post-run assessment missing confidence", nil)
	}
	assessment := &PostRunAssessment{
		ShouldContinue: *parsed.ShouldContinue,
		ContinueReason: strings.TrimSpace(parsed.ContinueReason),
		Escalation: EscalationAssessment{
			Needed:  *parsed.Escalation.Needed,
			Trigger: strings.TrimSpace(parsed.Escalation.Trigger),
			Reason:  strings.TrimSpace(parsed.Escalation.Reason),
		},
		Questions:   sanitizeQuestionAssessments(parsed.Questions),
		Constraints: sanitizeConstraints(parsed.Constraints),
		Confidence:  *parsed.Confidence,
	}
	if err := validatePostRunAssessment(assessment); err != nil {
		return nil, err
	}
	return assessment, nil
}

func sanitizeQuestionAssessments(in []QuestionAssessment) []QuestionAssessment {
	if len(in) == 0 {
		return nil
	}
	out := make([]QuestionAssessment, 0, len(in))
	for _, question := range in {
		question.Question = strings.TrimSpace(question.Question)
		question.SuggestedAnswer = strings.TrimSpace(question.SuggestedAnswer)
		question.Reason = strings.TrimSpace(question.Reason)
		if question.Question == "" {
			continue
		}
		out = append(out, question)
	}
	return out
}

func sanitizeConstraints(in ConstraintAssessment) ConstraintAssessment {
	out := ConstraintAssessment{
		MissingOutputs: make([]string, 0, len(in.MissingOutputs)),
	}
	for _, output := range in.MissingOutputs {
		output = strings.TrimSpace(output)
		if output == "" {
			continue
		}
		out.MissingOutputs = append(out.MissingOutputs, output)
	}
	if len(in.ForbiddenViolations) == 0 {
		return out
	}
	out.ForbiddenViolations = make([]ConstraintViolation, 0, len(in.ForbiddenViolations))
	for _, violation := range in.ForbiddenViolations {
		violation.Constraint = strings.TrimSpace(violation.Constraint)
		violation.Evidence = strings.TrimSpace(violation.Evidence)
		violation.Severity = strings.TrimSpace(violation.Severity)
		if violation.Severity == "" {
			violation.Severity = ViolationSeverityPossible
		}
		if violation.Constraint == "" {
			continue
		}
		out.ForbiddenViolations = append(out.ForbiddenViolations, violation)
	}
	return out
}

func validatePostRunAssessment(assessment *PostRunAssessment) error {
	if assessment == nil {
		return evaluatorResultError("missing post-run assessment", nil)
	}
	if assessment.Confidence < 0 || assessment.Confidence > 1 {
		return evaluatorResultError("post-run assessment confidence must be between 0 and 1", nil)
	}
	for _, violation := range assessment.Constraints.ForbiddenViolations {
		switch violation.Severity {
		case ViolationSeverityDefinite, ViolationSeverityPossible:
		default:
			return evaluatorResultError(fmt.Sprintf("post-run assessment violation severity %q is invalid", violation.Severity), nil)
		}
	}
	return nil
}
