package execution

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type gateTriageAssessor interface {
	GateFailureTriage(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error)
}

type gateTriageDecision struct {
	Action         string
	Assessments    []evaluator.GateTriageAssessment
	UsedEvaluator  bool
	FallbackReason string
	Meta           evaluator.EvalMeta
}

const gateTriageConfidenceThreshold = 0.5

func evaluateGateTriage(ctx context.Context, cfg schema.Config, current *schema.RunRecord, m *schema.Mission, results []mission.GateResult, newEvaluator func(schema.Config) (gateTriageAssessor, error)) (gateTriageDecision, error) {
	decision := gateTriageDecision{Action: staticGateFailureAction(results)}
	if current == nil || m == nil || len(results) == 0 {
		return decision, nil
	}
	if !cfg.Evaluator.GateTriage.Enabled {
		return decision, nil
	}
	if newEvaluator == nil {
		newEvaluator = func(cfg schema.Config) (gateTriageAssessor, error) {
			return evaluator.New(cfg)
		}
	}
	assessor, err := newEvaluator(cfg)
	if err != nil {
		decision.FallbackReason = fmt.Sprintf("build_evaluator: %v", err)
		return decision, nil
	}
	callResult, err := assessor.GateFailureTriage(ctx, buildGateTriageInput(current, m, results))
	if err != nil {
		decision.FallbackReason = err.Error()
		return decision, nil
	}
	decision.UsedEvaluator = true
	decision.Meta = callResult.Meta
	decision.Assessments = append([]evaluator.GateTriageAssessment(nil), callResult.Triage.Gates...)
	if missing := missingFailedGateNames(results, decision.Assessments); len(missing) > 0 {
		decision.FallbackReason = "missing_failed_gate_assessment:" + strings.Join(missing, ",")
		return gateTriageDecision{
			Action:         staticGateFailureAction(results),
			UsedEvaluator:  true,
			FallbackReason: decision.FallbackReason,
			Meta:           decision.Meta,
			Assessments:    decision.Assessments,
		}, nil
	}
	if lowConfidenceGateAssessment(decision.Assessments) {
		decision.FallbackReason = fmt.Sprintf("low_confidence_gate_triage:%.2f", minimumGateConfidence(decision.Assessments))
		return gateTriageDecision{
			Action:         staticGateFailureAction(results),
			UsedEvaluator:  true,
			FallbackReason: decision.FallbackReason,
			Meta:           decision.Meta,
			Assessments:    decision.Assessments,
		}, nil
	}
	decision.Action = mergeGateActions(staticGateFailureAction(results), triagedGateFailureAction(decision.Assessments))
	return decision, nil
}

func buildGateTriageInput(current *schema.RunRecord, m *schema.Mission, results []mission.GateResult) evaluator.GateTriageInput {
	failedResults := failedGateResults(results)
	phaseIndex := -1
	if current.PhaseName != "" || current.PhaseIndex > 0 {
		phaseIndex = current.PhaseIndex
	}
	var missionGoal string
	if m != nil {
		missionGoal = m.Goal
	}
	input := evaluator.GateTriageInput{
		MissionGoal:      missionGoal,
		ChangedPaths:     append([]string(nil), current.ChangedPaths...),
		PhaseIndex:       phaseIndex,
		PassingGateCount: len(results) - len(failedResults),
	}
	if current.Result != nil {
		input.SummaryMD = current.Result.SummaryMD
	}
	if current.PhaseName != "" {
		input.PhaseName = current.PhaseName
	}
	if m != nil && current.PhaseIndex >= 0 && current.PhaseIndex < len(m.Phases) {
		input.GateContext = strings.TrimSpace(m.Phases[current.PhaseIndex].Prompt)
	}
	input.Gates = make([]evaluator.GateTriageEntry, 0, len(failedResults))
	for _, result := range failedResults {
		input.Gates = append(input.Gates, evaluator.GateTriageEntry{
			Name:          result.Name,
			Command:       result.Command,
			Passed:        result.Passed,
			ExitCode:      result.ExitCode,
			Output:        result.Output,
			FailureAction: result.FailureAction,
		})
	}
	return input
}

func staticGateFailureAction(results []mission.GateResult) string {
	hasRetry := false
	hasIgnore := false
	for _, result := range results {
		if result.Passed || result.Skipped {
			continue
		}
		switch result.FailureAction {
		case schema.GateFailureEscalate:
			return schema.GateFailureEscalate
		case schema.GateFailureIgnore:
			hasIgnore = true
		default:
			hasRetry = true
		}
	}
	if hasRetry {
		return schema.GateFailureRetry
	}
	if hasIgnore {
		return schema.GateFailureIgnore
	}
	return schema.GateFailureRetry
}

func triagedGateFailureAction(assessments []evaluator.GateTriageAssessment) string {
	if len(assessments) == 0 {
		return schema.GateFailureRetry
	}
	allFlaky := true
	for _, assessment := range assessments {
		if assessment.FailureType == "fundamental" {
			return schema.GateFailureEscalate
		}
		if assessment.FailureType != "flaky" {
			allFlaky = false
		}
	}
	if allFlaky {
		return schema.GateFailureIgnore
	}
	return schema.GateFailureRetry
}

func mergeGateActions(staticAction string, triagedAction string) string {
	return MergeGateFailureActions(staticAction, triagedAction)
}

func MergeGateFailureActions(staticAction string, triagedAction string) string {
	switch staticAction {
	case schema.GateFailureEscalate:
		return schema.GateFailureEscalate
	case schema.GateFailureIgnore:
		if triagedAction == schema.GateFailureEscalate {
			return schema.GateFailureEscalate
		}
		return schema.GateFailureIgnore
	case schema.GateFailureRetry:
		switch triagedAction {
		case schema.GateFailureEscalate, schema.GateFailureIgnore:
			return triagedAction
		default:
			return schema.GateFailureRetry
		}
	default:
		if triagedAction != "" {
			return triagedAction
		}
		return staticAction
	}
}

func missingFailedGateAssessment(results []mission.GateResult, assessments []evaluator.GateTriageAssessment) bool {
	return len(missingFailedGateNames(results, assessments)) > 0
}

func missingFailedGateNames(results []mission.GateResult, assessments []evaluator.GateTriageAssessment) []string {
	required := map[string]struct{}{}
	for _, result := range failedGateResults(results) {
		required[result.Name] = struct{}{}
	}
	for _, assessment := range assessments {
		delete(required, assessment.Name)
	}
	if len(required) == 0 {
		return nil
	}
	missing := make([]string, 0, len(required))
	for name := range required {
		missing = append(missing, name)
	}
	return missing
}

func lowConfidenceGateAssessment(assessments []evaluator.GateTriageAssessment) bool {
	return minimumGateConfidence(assessments) < gateTriageConfidenceThreshold
}

func minimumGateConfidence(assessments []evaluator.GateTriageAssessment) float64 {
	if len(assessments) == 0 {
		return 0
	}
	minConfidence := assessments[0].Confidence
	for _, assessment := range assessments[1:] {
		if assessment.Confidence < minConfidence {
			minConfidence = assessment.Confidence
		}
	}
	return minConfidence
}

func failedGateResults(results []mission.GateResult) []mission.GateResult {
	filtered := make([]mission.GateResult, 0, len(results))
	for _, result := range results {
		if result.Passed || result.Skipped {
			continue
		}
		filtered = append(filtered, result)
	}
	return filtered
}

func hasFailedVerificationGates(results []mission.GateResult) bool {
	for _, result := range results {
		if result.Passed || result.Skipped {
			continue
		}
		return true
	}
	return false
}

func hasSkippedVerificationGates(results []mission.GateResult) bool {
	for _, result := range results {
		if result.Skipped {
			return true
		}
	}
	return false
}

func gateTriageAssessmentsJSON(assessments []evaluator.GateTriageAssessment) json.RawMessage {
	if len(assessments) == 0 {
		return nil
	}
	payload, err := json.Marshal(struct {
		Gates []evaluator.GateTriageAssessment `json:"gates"`
	}{Gates: assessments})
	if err != nil {
		return nil
	}
	return payload
}

func GateRetryPromptWithTriage(run *schema.RunRecord, m *schema.Mission, results []mission.GateResult, assessments []evaluator.GateTriageAssessment) string {
	var b strings.Builder
	b.WriteString("Continue the existing orxtr-managed thread.\n\n")
	if section := recoveryContextSection(run, "verification_retry"); section != "" {
		b.WriteString(section)
		b.WriteString("\n\n")
	}
	b.WriteString("## Verification Gate Failures\n\n")
	b.WriteString("The previous run completed successfully, but verification gates detected issues:\n\n")
	for _, r := range results {
		if !r.Passed {
			b.WriteString(fmt.Sprintf("### %s (exit %d)\n", r.Name, r.ExitCode))
			b.WriteString("```\n")
			output := r.Output
			if len(output) > 2048 {
				output = output[:2048] + "\n... (truncated)"
			}
			b.WriteString(output)
			if !strings.HasSuffix(output, "\n") {
				b.WriteByte('\n')
			}
			b.WriteString("```\n\n")
		}
	}
	if len(assessments) > 0 {
		b.WriteString("## Gate Failure Analysis\n\n")
		b.WriteString("An automated analysis classified the gate failures:\n\n")
		for _, assessment := range assessments {
			b.WriteString("### ")
			b.WriteString(strings.TrimSpace(assessment.Name))
			b.WriteString(": ")
			b.WriteString(strings.TrimSpace(assessment.FailureType))
			b.WriteString("\n")
			if strings.TrimSpace(assessment.Diagnosis) != "" {
				b.WriteString(strings.TrimSpace(assessment.Diagnosis))
				b.WriteString("\n")
			}
			if strings.TrimSpace(assessment.RetryHint) != "" {
				b.WriteString("Fix hint: ")
				b.WriteString(strings.TrimSpace(assessment.RetryHint))
				b.WriteString("\n")
			}
			b.WriteByte('\n')
		}
	}
	if section := mission.PromptSection(m); section != "" {
		b.WriteString(section)
		b.WriteByte('\n')
	}
	if section := originalRequestSection(run); section != "" {
		b.WriteString(section)
		b.WriteByte('\n')
	}
	if section := currentPhaseContinuationSection(run, m); section != "" {
		b.WriteString(section)
		b.WriteByte('\n')
	}
	if len(assessments) > 0 {
		b.WriteString("\nFocus on the fixable issues. Flaky failures may resolve on retry.\n")
	} else {
		b.WriteString("\nFix the failing verification gates and ensure all checks pass. Do not introduce regressions.\n")
	}
	b.WriteString("Do not restart completed work unless the gate failures show the earlier implementation is actually incomplete.\n")
	return b.String()
}
