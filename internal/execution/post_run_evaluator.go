package execution

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/schema"
)

const postRunAssessmentConfidenceThreshold = 0.6

type postRunAssessor interface {
	PostRunAssessment(context.Context, evaluator.PostRunInput) (*evaluator.PostRunResult, error)
}

type postRunAssessmentDecision struct {
	ShouldContinue bool
	Reason         string
	Resolved       []resolvedQuestion
	UsedEvaluator  bool
	FallbackReason string
	Assessment     *evaluator.PostRunAssessment
	AssessmentMeta evaluator.EvalMeta
}

func evaluatePostRunDecision(ctx context.Context, cfg schema.Config, run *schema.RunRecord, m *schema.Mission, newEvaluator func(schema.Config) (postRunAssessor, error)) (postRunAssessmentDecision, error) {
	decision := postRunAssessmentDecision{
		ShouldContinue: true,
	}
	if run == nil || m == nil || run.Result == nil {
		return decision, nil
	}
	if legacyStopReason := postRunEscalationStopReason(m, run.Result.Questions, run.Result.SummaryMD); legacyStopReason != "" {
		decision.ShouldContinue = false
		decision.Reason = legacyStopReason
		return decision, nil
	}

	originalQuestions := trimmedQuestions(run.Result.Questions)
	if run.TaskState == schema.TaskNeedsInput && len(originalQuestions) == 0 {
		decision.ShouldContinue = false
		decision.Reason = "missing_user_input_questions"
		return decision, nil
	}

	resolved, unresolved := resolveMissionQuestions(m, run.Result.Questions)
	decision.Resolved = append(decision.Resolved, resolved...)
	if len(unresolved) == 0 {
		decision.Reason = "deterministic_auto_response"
		return decision, nil
	}

	if !cfg.Evaluator.PostRun.Enabled {
		if run.TaskState == schema.TaskNeedsInput {
			decision.ShouldContinue = false
			decision.Reason = "unresolved_user_input"
		}
		return decision, nil
	}

	if newEvaluator == nil {
		newEvaluator = func(cfg schema.Config) (postRunAssessor, error) {
			return evaluator.New(cfg)
		}
	}
	assessor, err := newEvaluator(cfg)
	if err != nil {
		decision.FallbackReason = fmt.Sprintf("build_evaluator: %v", err)
		if run.TaskState == schema.TaskNeedsInput {
			decision.ShouldContinue = false
			decision.Reason = "unresolved_user_input"
		}
		return decision, nil
	}

	input := buildPostRunInput(run, m, resolved)
	input.Questions = unresolved
	result, err := assessor.PostRunAssessment(ctx, input)
	if err != nil {
		decision.FallbackReason = err.Error()
		if run.TaskState == schema.TaskNeedsInput {
			decision.ShouldContinue = false
			decision.Reason = "unresolved_user_input"
		}
		return decision, nil
	}

	decision.UsedEvaluator = true
	decision.Assessment = result.Assessment
	decision.AssessmentMeta = result.Meta

	if result.Assessment.Escalation.Needed {
		decision.ShouldContinue = false
		decision.Reason = "evaluator_escalation:" + pickNonEmpty(result.Assessment.Escalation.Trigger, "unspecified")
		return decision, nil
	}
	for _, violation := range result.Assessment.Constraints.ForbiddenViolations {
		if violation.Severity == evaluator.ViolationSeverityDefinite {
			decision.ShouldContinue = false
			decision.Reason = "evaluator_forbidden_violation:" + violation.Constraint
			return decision, nil
		}
	}
	if result.Assessment.Confidence < postRunAssessmentConfidenceThreshold {
		decision.FallbackReason = fmt.Sprintf("low_confidence:%.2f", result.Assessment.Confidence)
		if run.TaskState == schema.TaskNeedsInput {
			decision.ShouldContinue = false
			decision.Reason = "unresolved_user_input"
			return decision, nil
		}
		return decision, nil
	}
	for _, question := range result.Assessment.Questions {
		if !question.AutoAnswerable {
			decision.ShouldContinue = false
			decision.Reason = "evaluator_requires_user_input"
			return decision, nil
		}
	}

	evaluatorResolved, remainingUnresolved := reconcileEvaluatorResolvedQuestions(unresolved, result.Assessment.Questions)
	decision.Resolved = append(decision.Resolved, evaluatorResolved...)
	if run.TaskState == schema.TaskNeedsInput && len(remainingUnresolved) > 0 {
		decision.ShouldContinue = false
		decision.Reason = "evaluator_requires_user_input"
		return decision, nil
	}
	if !result.Assessment.ShouldContinue {
		decision.ShouldContinue = false
		decision.Reason = "evaluator_stop:" + pickNonEmpty(result.Assessment.ContinueReason, "assessment_requested_stop")
		return decision, nil
	}
	decision.Reason = "evaluator_continue"
	return decision, nil
}

func postRunEscalationStopReason(m *schema.Mission, questions []string, summary string) string {
	result, trigger := mission.ClassifyQuestions(m, questions, summary)
	if result != mission.ClassifyEscalate {
		return ""
	}
	return "escalation_trigger:" + strings.TrimSpace(trigger)
}

func buildPostRunInput(run *schema.RunRecord, m *schema.Mission, resolved []resolvedQuestion) evaluator.PostRunInput {
	input := evaluator.PostRunInput{
		TaskState:           run.TaskState,
		RuntimeState:        run.RuntimeState,
		TurnCount:           run.TurnCount,
		AutoContinueAttempt: run.AutoContinueAttempt,
		AutoContinueLimit:   run.AutoContinueLimit,
		ChangedPaths:        append([]string(nil), run.ChangedPaths...),
	}
	if m != nil {
		input.MissionGoal = m.Goal
		input.MissionTasks = append([]string(nil), m.Tasks...)
		input.DoneCriteria = append([]string(nil), m.DoneCriteria...)
		input.ForbiddenActions = append([]string(nil), m.ForbiddenActions...)
		input.EscalationTriggers = append([]string(nil), m.EscalationTriggers...)
		input.AutoResponsePolicy = append([]string(nil), m.AutoResponsePolicy...)
		if run.PhaseIndex >= 0 && run.PhaseIndex < len(m.Phases) {
			input.PhaseName = pickNonEmpty(run.PhaseName, m.Phases[run.PhaseIndex].Name)
			input.PhaseIndex = run.PhaseIndex
			input.PhaseCount = len(m.Phases)
			input.PhaseOutputs = append([]string(nil), currentPhaseOutputs(run, m)...)
		}
	}
	if run.Result != nil {
		input.SummaryMD = run.Result.SummaryMD
		input.NextAction = run.Result.NextAction
		input.Questions = append([]string(nil), run.Result.Questions...)
		input.Warnings = append([]string(nil), run.Result.Warnings...)
	}
	if len(resolved) > 0 {
		input.ResolvedQuestions = make([]evaluator.ResolvedQuestionContext, 0, len(resolved))
		for _, item := range resolved {
			input.ResolvedQuestions = append(input.ResolvedQuestions, evaluator.ResolvedQuestionContext{
				Question:  strings.TrimSpace(item.Question),
				Answer:    strings.TrimSpace(item.SuggestedAnswer),
				Reason:    strings.TrimSpace(item.Reason),
				PolicyRef: strings.TrimSpace(item.PolicyRef),
			})
		}
	}
	return input
}

func pickNonEmpty(primary string, fallback string) string {
	primary = strings.TrimSpace(primary)
	if primary != "" {
		return primary
	}
	return strings.TrimSpace(fallback)
}

func resolveMissionQuestions(m *schema.Mission, questions []string) ([]resolvedQuestion, []string) {
	if len(questions) == 0 {
		return nil, nil
	}
	resolved := make([]resolvedQuestion, 0, len(questions))
	unresolved := make([]string, 0, len(questions))
	for _, question := range trimmedQuestions(questions) {
		answer, ok := resolveMissionQuestion(m, question)
		if !ok {
			unresolved = append(unresolved, question)
			continue
		}
		resolved = append(resolved, answer)
	}
	return resolved, unresolved
}

func resolveMissionQuestion(m *schema.Mission, question string) (resolvedQuestion, bool) {
	question = strings.TrimSpace(question)
	if m == nil || question == "" {
		return resolvedQuestion{}, false
	}
	questionTokens := tokenizeForMatch(question)
	for i, rule := range m.AutoResponseAnswers {
		if strings.TrimSpace(rule.Answer) == "" {
			continue
		}
		if !matchesAutoResponseRule(questionTokens, rule.QuestionMatch) {
			continue
		}
		basis := strings.TrimSpace(rule.Basis)
		if basis == "" {
			basis = fmt.Sprintf("mission auto_response_answers[%d] matched", i)
		}
		return resolvedQuestion{
			Question:        question,
			SuggestedAnswer: strings.TrimSpace(rule.Answer),
			Reason:          basis,
			PolicyRef:       fmt.Sprintf("auto_response_answers[%d]", i),
			Source:          "deterministic",
		}, true
	}
	return resolvedQuestion{}, false
}

type unresolvedQuestionMatch struct {
	Original string
	Key      string
	Tokens   []string
}

func reconcileEvaluatorResolvedQuestions(unresolved []string, assessments []evaluator.QuestionAssessment) ([]resolvedQuestion, []string) {
	remaining := unresolvedQuestionMatches(unresolved)
	if len(remaining) == 0 {
		return nil, nil
	}
	resolved := make([]resolvedQuestion, 0, len(assessments))
	resolvedKeys := make(map[string]struct{}, len(remaining))
	for _, question := range assessments {
		if !question.AutoAnswerable {
			continue
		}
		suggested := strings.TrimSpace(question.SuggestedAnswer)
		if suggested == "" {
			continue
		}
		match, ok := matchEvaluatorQuestionToOriginal(remaining, resolvedKeys, question.Question)
		if !ok {
			continue
		}
		resolvedKeys[match.Key] = struct{}{}
		resolved = append(resolved, resolvedQuestion{
			Question:        match.Original,
			SuggestedAnswer: suggested,
			Reason:          strings.TrimSpace(question.Reason),
			PolicyRef:       "evaluator.post_run",
			Source:          "evaluator",
		})
	}
	stillUnresolved := make([]string, 0, len(remaining))
	for _, candidate := range remaining {
		if _, ok := resolvedKeys[candidate.Key]; ok {
			continue
		}
		stillUnresolved = append(stillUnresolved, candidate.Original)
	}
	return resolved, stillUnresolved
}

func unresolvedQuestionMatches(questions []string) []unresolvedQuestionMatch {
	trimmed := trimmedQuestions(questions)
	if len(trimmed) == 0 {
		return nil
	}
	out := make([]unresolvedQuestionMatch, 0, len(trimmed))
	seen := make(map[string]struct{}, len(trimmed))
	for _, question := range trimmed {
		key := normalizedQuestionKey(question)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, unresolvedQuestionMatch{
			Original: question,
			Key:      key,
			Tokens:   tokenizeForMatch(question),
		})
	}
	return out
}

func matchEvaluatorQuestionToOriginal(candidates []unresolvedQuestionMatch, resolvedKeys map[string]struct{}, evaluatorQuestion string) (unresolvedQuestionMatch, bool) {
	key := normalizedQuestionKey(evaluatorQuestion)
	if key != "" {
		for _, candidate := range candidates {
			if candidate.Key != key {
				continue
			}
			if _, taken := resolvedKeys[candidate.Key]; taken {
				return unresolvedQuestionMatch{}, false
			}
			return candidate, true
		}
	}

	evaluatorTokens := tokenizeForMatch(evaluatorQuestion)
	bestScore := 0.0
	bestIndex := -1
	tied := false
	for i, candidate := range candidates {
		if _, taken := resolvedKeys[candidate.Key]; taken {
			continue
		}
		score := questionSimilarityScore(candidate.Tokens, evaluatorTokens)
		if score < 0.6 {
			continue
		}
		if score > bestScore {
			bestScore = score
			bestIndex = i
			tied = false
			continue
		}
		if score == bestScore {
			tied = true
		}
	}
	if bestIndex < 0 || tied {
		return unresolvedQuestionMatch{}, false
	}
	return candidates[bestIndex], true
}

func normalizedQuestionKey(question string) string {
	return strings.Join(tokenizeForMatch(question), " ")
}

func questionSimilarityScore(a []string, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	aset := make(map[string]struct{}, len(a))
	for _, token := range a {
		aset[token] = struct{}{}
	}
	bset := make(map[string]struct{}, len(b))
	for _, token := range b {
		bset[token] = struct{}{}
	}
	shared := 0
	for token := range aset {
		if _, ok := bset[token]; ok {
			shared++
		}
	}
	if shared == 0 {
		return 0
	}
	return float64(shared*2) / float64(len(aset)+len(bset))
}

func matchesAutoResponseRule(questionTokens []string, patterns []string) bool {
	if len(questionTokens) == 0 {
		return false
	}
	if len(patterns) == 0 {
		return true
	}
	for _, pattern := range patterns {
		tokens := tokenizeForMatch(pattern)
		if len(tokens) == 0 {
			continue
		}
		if containsTokenSequence(questionTokens, tokens) {
			return true
		}
	}
	return false
}

func trimmedQuestions(questions []string) []string {
	out := make([]string, 0, len(questions))
	for _, question := range questions {
		question = strings.TrimSpace(question)
		if question == "" {
			continue
		}
		out = append(out, question)
	}
	return out
}

func tokenizeForMatch(text string) []string {
	lower := strings.ToLower(text)
	var tokens []string
	var current strings.Builder
	for _, r := range lower {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			current.WriteRune(r)
			continue
		}
		if current.Len() == 0 {
			continue
		}
		tokens = append(tokens, current.String())
		current.Reset()
	}
	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}
	return tokens
}

func containsTokenSequence(candidate []string, trigger []string) bool {
	if len(trigger) == 0 || len(candidate) < len(trigger) {
		return false
	}
	for i := 0; i <= len(candidate)-len(trigger); i++ {
		matched := true
		for j := range trigger {
			if candidate[i+j] != trigger[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
