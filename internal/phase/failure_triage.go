package phase

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/live"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	providercore "github.com/mssoftjp/orxtr/internal/provider"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type failureTriageAssessor interface {
	FailureTriage(context.Context, evaluator.FailureTriageInput) (*evaluator.FailureTriageCallResult, error)
}

type failureTriageDecision struct {
	Assessment     *evaluator.FailureTriageResult
	AssessmentMeta evaluator.EvalMeta
	FallbackReason string
}

const failureTriageConfidenceThreshold = 0.5

type failureTriageRoute struct {
	Action        string
	Prompt        string
	Justification string
	Detail        string
	PolicyRef     string
}

func shouldAssessFailurePause(run *schema.RunRecord) bool {
	if run == nil || live.IsDone(run) {
		return false
	}
	if strings.TrimSpace(run.TokenBudgetReason) != "" {
		return false
	}
	switch run.RuntimeState {
	case schema.RuntimeCompleted:
		switch run.TaskState {
		case schema.TaskNeedsInput, schema.TaskBlocked:
			return false
		case schema.TaskPartial:
			return strings.TrimSpace(run.ErrorCode) != errs.CodeResultInvalid
		case schema.TaskRetryable:
			return !isFailureTriageTransientRetryable(run)
		default:
			return false
		}
	case schema.RuntimeFailed, schema.RuntimeInterrupted:
		return !isFailureTriageTransientRetryable(run)
	default:
		return false
	}
}

func deterministicFailureClassification(run *schema.RunRecord) string {
	if run == nil {
		return ""
	}
	switch {
	case strings.TrimSpace(run.TokenBudgetReason) != "":
		return strings.TrimSpace(run.TokenBudgetReason)
	case isInterruptedMissingResult(run):
		return "interrupted_missing_result"
	case strings.TrimSpace(run.ErrorCode) == errs.CodeResultInvalid:
		return "result_invalid"
	case isFailureTriageTransientRetryable(run):
		return "transient_provider_failure"
	default:
		return failureTriageRecoveryClass(run)
	}
}

func maybeAssessFailurePause(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, cfg schema.Config, deps ExecutorDeps) failureTriageDecision {
	if run == nil || m == nil || !shouldAssessFailurePause(run) {
		return failureTriageDecision{}
	}
	cfg = effectiveMissionEvaluatorConfig(cfg, m, run.Provider)
	if !cfg.Evaluator.FailureTriage.Enabled {
		return failureTriageDecision{}
	}

	newEvaluator := deps.NewFailureTriageEvaluator
	if newEvaluator == nil {
		newEvaluator = func(cfg schema.Config) (failureTriageAssessor, error) {
			return evaluator.New(cfg)
		}
	}
	assessor, err := newEvaluator(cfg)
	if err != nil {
		return failureTriageDecision{FallbackReason: fmt.Sprintf("build_evaluator: %v", err)}
	}

	input := evaluator.FailureTriageInput{
		MissionGoal:                 m.Goal,
		PhaseName:                   phaseDef.Name,
		Provider:                    run.Provider,
		RuntimeState:                run.RuntimeState,
		TaskState:                   run.TaskState,
		ErrorCode:                   run.ErrorCode,
		ProviderErrorCode:           run.ProviderErrorCode,
		ErrorMessage:                run.ErrorMessage,
		FailureSummary:              summarizeRunFailure(run),
		ChangedPaths:                append([]string(nil), run.ChangedPaths...),
		ReportedOutputs:             phaseReportedOutputs(store, run, phaseDef, deps),
		OutputEvidence:              phaseOutputEvidence(store, run, phaseDef, deps),
		StderrExcerpt:               readFailureTriageStderrExcerpt(store, run, deps),
		DeterministicClassification: deterministicFailureClassification(run),
		RecoveryClass:               strings.TrimSpace(run.RecoveryClass),
	}
	if run.Result != nil {
		input.SummaryMD = run.Result.SummaryMD
		input.NextAction = run.Result.NextAction
		input.Warnings = append([]string(nil), run.Result.Warnings...)
	}

	result, err := assessor.FailureTriage(ctx, input)
	if err != nil {
		return failureTriageDecision{FallbackReason: err.Error()}
	}
	if result.Assessment != nil && result.Assessment.Confidence < failureTriageConfidenceThreshold {
		return failureTriageDecision{
			AssessmentMeta: result.Meta,
			FallbackReason: fmt.Sprintf("low_confidence_failure_triage:%.2f", result.Assessment.Confidence),
		}
	}
	return failureTriageDecision{
		Assessment:     result.Assessment,
		AssessmentMeta: result.Meta,
	}
}

func appendFailureTriageDecision(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps, nowFn func() time.Time, decision failureTriageDecision) {
	if store == nil || run == nil || deps.AppendDecision == nil {
		return
	}
	if decision.Assessment == nil && strings.TrimSpace(decision.FallbackReason) == "" {
		return
	}
	supervisory := schema.SupervisoryDecision{
		TS:        schema.NowRFC3339(nowFn()),
		RunID:     run.RunID,
		Type:      "failure_triage_assessment",
		Response:  "pause",
		PolicyRef: "evaluator.failure_triage",
	}
	if decision.Assessment != nil {
		supervisory.Response = decision.Assessment.RecommendedAction
		supervisory.Justification = pickNonEmpty(decision.Assessment.Diagnosis, summarizeRunFailure(run))
		supervisory.Detail = pickNonEmpty(decision.Assessment.FailureType, deterministicFailureClassification(run))
		supervisory.EvaluatorModel = decision.AssessmentMeta.Model
		supervisory.LatencyMS = int(decision.AssessmentMeta.Latency / time.Millisecond)
		supervisory.InputTokens = decision.AssessmentMeta.InputTokens
		supervisory.OutputTokens = decision.AssessmentMeta.OutputTokens
		supervisory.Confidence = decision.Assessment.Confidence
		payload, _ := json.Marshal(decision.Assessment)
		supervisory.Assessment = payload
	} else if strings.TrimSpace(decision.FallbackReason) != "" {
		supervisory.Justification = "generic pause retained because failure triage fallback was used"
		supervisory.Detail = summarizeRunFailure(run)
		supervisory.EvaluatorModel = decision.AssessmentMeta.Model
		supervisory.LatencyMS = int(decision.AssessmentMeta.Latency / time.Millisecond)
		supervisory.InputTokens = decision.AssessmentMeta.InputTokens
		supervisory.OutputTokens = decision.AssessmentMeta.OutputTokens
		supervisory.FallbackUsed = true
		supervisory.FallbackReason = strings.TrimSpace(decision.FallbackReason)
	}
	_ = deps.AppendDecision(store, run, supervisory)
	_ = missionpkg.TrackEvaluatorHealthFromDecision(store, run, supervisory)
}

func appendFailureTriageRoutingDecision(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps, nowFn func() time.Time, response string, route failureTriageRoute, detail string) {
	if store == nil || run == nil || deps.AppendDecision == nil {
		return
	}
	_ = deps.AppendDecision(store, run, schema.SupervisoryDecision{
		TS:            schema.NowRFC3339(nowFn()),
		RunID:         run.RunID,
		Type:          "failure_triage_routing",
		Response:      strings.TrimSpace(response),
		Justification: strings.TrimSpace(route.Justification),
		PolicyRef:     pickNonEmpty(strings.TrimSpace(route.PolicyRef), "automatic_continuation"),
		Detail:        pickNonEmpty(strings.TrimSpace(detail), strings.TrimSpace(route.Detail)),
	})
}

func failureTriageRouteForRun(run *schema.RunRecord, decision failureTriageDecision) failureTriageRoute {
	if run == nil {
		return failureTriageRoute{Action: "pause", PolicyRef: "automatic_continuation"}
	}
	if isInterruptedMissingResult(run) {
		return failureTriageRoute{
			Action:        "retry",
			Prompt:        interruptedMissingResultRetryPrompt(run),
			Justification: "automatic continuation retained control because the prior run was interrupted before structured result emission",
			Detail:        "interrupted_missing_result",
			PolicyRef:     "automatic_continuation",
		}
	}
	if isFailureTriageTransientRetryable(run) {
		return failureTriageRoute{
			Action:        "retry",
			Prompt:        failureTriageRetryPrompt(run, nil),
			Justification: "automatic continuation retained control because the failure is deterministically transient and retryable",
			Detail:        deterministicFailureClassification(run),
			PolicyRef:     "automatic_continuation",
		}
	}
	if decision.Assessment != nil && strings.TrimSpace(decision.Assessment.RecommendedAction) == "retry" {
		return failureTriageRoute{
			Action:        "retry",
			Prompt:        failureTriageRetryPrompt(run, decision.Assessment),
			Justification: pickNonEmpty(decision.Assessment.Diagnosis, "failure triage recommended retry"),
			Detail:        pickNonEmpty(decision.Assessment.RetryHint, decision.Assessment.FailureType),
			PolicyRef:     "evaluator.failure_triage",
		}
	}
	route := failureTriageRoute{
		Action:        "pause",
		Justification: "failure triage did not recommend an automatic retry",
		Detail:        summarizeRunFailure(run),
		PolicyRef:     "automatic_continuation",
	}
	if strings.TrimSpace(decision.FallbackReason) != "" {
		route.Justification = "automatic retry was not scheduled because failure triage fell back to the default pause path"
		route.Detail = strings.TrimSpace(decision.FallbackReason)
	}
	return route
}

func failureTriageRetryPrompt(run *schema.RunRecord, assessment *evaluator.FailureTriageResult) string {
	var instruction strings.Builder
	instruction.WriteString("orxtr scheduled an automatic retry for the current phase after failure triage.\n")
	if assessment != nil {
		if failureType := strings.TrimSpace(assessment.FailureType); failureType != "" {
			instruction.WriteString("\nFailure type: ")
			instruction.WriteString(failureType)
			instruction.WriteByte('\n')
		}
		if diagnosis := strings.TrimSpace(assessment.Diagnosis); diagnosis != "" {
			instruction.WriteString("\nDiagnosis: ")
			instruction.WriteString(diagnosis)
			instruction.WriteByte('\n')
		}
		if retryHint := strings.TrimSpace(assessment.RetryHint); retryHint != "" {
			instruction.WriteString("\nRetry hint: ")
			instruction.WriteString(retryHint)
			instruction.WriteByte('\n')
		}
	}
	if summary := strings.TrimSpace(summarizeRunFailure(run)); summary != "" {
		instruction.WriteString("\nFailure summary: ")
		instruction.WriteString(summary)
		instruction.WriteByte('\n')
	}
	instruction.WriteString("\nPreserve any valid work already on disk, diagnose the failure from the current workspace and recorded logs, and continue the phase from the last confirmed progress point.")
	return execution.ManualContinuePrompt(run, instruction.String())
}

func interruptedMissingResultRetryPrompt(run *schema.RunRecord) string {
	var instruction strings.Builder
	instruction.WriteString("orxtr scheduled an automatic retry because the previous attempt was interrupted before it wrote a valid structured result.\n")
	if summary := strings.TrimSpace(summarizeRunFailure(run)); summary != "" {
		instruction.WriteString("\nFailure summary: ")
		instruction.WriteString(summary)
		instruction.WriteByte('\n')
	}
	instruction.WriteString("\nPreserve any valid workspace progress from the interrupted attempt.\n")
	instruction.WriteString("Do not restart finished work blindly.\n")
	instruction.WriteString("Inspect the current files and logs, finish any missing work, and only return task_state=done after you have confirmed the actual completion state.\n")
	instruction.WriteString("If the task is already complete, emit the required structured result cleanly for this continuation run.\n")
	return execution.ManualContinuePrompt(run, instruction.String())
}

func readFailureTriageStderrExcerpt(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps) string {
	if store == nil || run == nil {
		return ""
	}
	readFile := deps.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	data, err := readFile(store.PathsForRun(run).StderrLog)
	if err != nil || len(data) == 0 {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return ""
	}
	return tailExcerpt(text, 2048)
}

func tailExcerpt(text string, limit int) string {
	text = strings.TrimSpace(text)
	if limit <= 0 || len(text) <= limit {
		return text
	}
	return strings.TrimSpace(text[len(text)-limit:])
}

func isFailureTriageTransientRetryable(run *schema.RunRecord) bool {
	if run == nil || run.TaskState != schema.TaskRetryable {
		return false
	}
	return providercore.IsTransientProviderError(run.Provider, run.ProviderErrorCode, run.ErrorCode+" "+run.ErrorMessage)
}

func failureTriageRecoveryClass(run *schema.RunRecord) string {
	if run == nil {
		return ""
	}
	switch {
	case isInterruptedMissingResult(run):
		return "interrupted_missing_result"
	case run.TaskState == schema.TaskNeedsInput:
		return "routine_input"
	case run.TaskState == schema.TaskPartial:
		return "partial_output"
	case run.TaskState == schema.TaskBlocked:
		return "blocked_review"
	case isFailureTriageTransientRetryable(run):
		return "transient_provider_failure"
	case run.TaskState == schema.TaskRetryable:
		return "retryable_failure"
	default:
		return "resume"
	}
}

func isInterruptedMissingResult(run *schema.RunRecord) bool {
	if run == nil {
		return false
	}
	if run.RuntimeState != schema.RuntimeInterrupted || run.TaskState != schema.TaskRetryable {
		return false
	}
	if strings.TrimSpace(run.ErrorCode) != errs.CodeResultInvalid {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(run.ErrorMessage))
	return strings.Contains(message, "result.json") && strings.Contains(message, "missing")
}
