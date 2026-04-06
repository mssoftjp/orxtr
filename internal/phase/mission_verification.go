package phase

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type gateTriageAssessor interface {
	GateFailureTriage(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error)
}

type phaseGateTriageDecision struct {
	Action         string
	Assessments    []evaluator.GateTriageAssessment
	UsedEvaluator  bool
	FallbackReason string
	Meta           evaluator.EvalMeta
}

func reviewMissionVerification(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, currentRun *schema.RunRecord, m *schema.Mission, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (*schema.RunRecord, bool, error) {
	phaseIndex := -1
	if missionRun != nil {
		phaseIndex = missionRun.CurrentPhase
	}
	if phaseIndex < 0 && m != nil {
		phaseIndex = len(m.Phases) - 1
	}
	return reviewPhaseVerification(ctx, store, missionRun, currentRun, m, phaseIndex, cfg, workspace, deps, nowFn)
}

func reviewPhaseVerification(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, currentRun *schema.RunRecord, m *schema.Mission, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (*schema.RunRecord, bool, error) {
	if missionRun == nil || currentRun == nil || m == nil || len(m.VerificationGates) == 0 || len(m.Phases) == 0 {
		return currentRun, false, nil
	}
	if phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) || phaseIndex >= len(m.Phases) {
		return currentRun, false, phaseStateError(fmt.Sprintf("mission verification phase index %d is out of range", phaseIndex), nil)
	}
	phaseDef := m.Phases[phaseIndex]
	runVerificationGates := executorRunVerificationGates(deps)
	gateDeps := mission.GateDeps{
		RunCommand:           executorRunCommand(deps),
		Artifacts:            mission.MissionRunGateArtifactsThroughPhase(workspace.WorkspaceRoot, missionRun.MissionRunID, missionRun.Phases, m, phaseIndex),
		EvaluatePrecondition: gatePreconditionEvaluator(cfg),
	}

	for {
		results, err := runVerificationGates(ctx, m, workspace.WorkspaceRoot, gateDeps)
		if err != nil {
			return nil, false, err
		}
		summary, allPassed := mission.GatesSummary(results)
		recordPhaseVerification(missionRun, phaseIndex, schemaVerificationResults(results), summary, verificationStatusFromResults(results), summary)
		missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
		if store != nil {
			if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
				return nil, false, err
			}
		}
		warnLines([]string{summary}, deps.Warn)

		if !hasFailedMissionGateResults(results) && hasSkippedMissionGates(results) {
			appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Response:      "gate_preconditions_unmet",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
			return currentRun, false, nil
		}

		if allPassed {
			if allVerificationGatesSkipped(results) {
				appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
					Response:      "gate_preconditions_unmet",
					Justification: summary,
					PolicyRef:     "verification_gates",
				})
				return currentRun, false, nil
			}
			appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Response:      "all_gates_passed",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
			return currentRun, false, nil
		}

		triageDecision, err := evaluateMissionGateTriage(ctx, cfg, currentRun, m, results, deps.NewGateTriageEvaluator)
		if err != nil {
			return nil, false, err
		}
		if triageDecision.UsedEvaluator {
			appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Type:           "gate_failure_triage",
				Response:       triageDecision.Action,
				Justification:  summary,
				PolicyRef:      "evaluator.gate_triage",
				EvaluatorModel: triageDecision.Meta.Model,
				LatencyMS:      int(triageDecision.Meta.Latency / time.Millisecond),
				InputTokens:    triageDecision.Meta.InputTokens,
				OutputTokens:   triageDecision.Meta.OutputTokens,
				FallbackUsed:   triageDecision.FallbackReason != "",
				FallbackReason: triageDecision.FallbackReason,
				Assessment:     phaseGateTriageAssessmentsJSON(triageDecision.Assessments),
			})
		}

		switch triageDecision.Action {
		case schema.GateFailureIgnore:
			recordPhaseVerification(missionRun, phaseIndex, missionRun.Phases[phaseIndex].VerificationResults, summary, "ignored_failures", summary)
			missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
			if store != nil {
				if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
					return nil, false, err
				}
			}
			appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Response:      "gate_failures_ignored",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
			return currentRun, false, nil
		case schema.GateFailureRetry:
			recordPhaseVerification(missionRun, phaseIndex, missionRun.Phases[phaseIndex].VerificationResults, summary, "retry_scheduled", summary)
			missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
			if store != nil {
				if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
					return nil, false, err
				}
			}
			if !triageDecision.UsedEvaluator || triageDecision.FallbackReason != "" {
				appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
					Response:      "verification_gate_retry_recommended",
					Justification: summary,
					PolicyRef:     "verification_gates",
				})
				_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, summary, deps, nowFn)
				return currentRun, true, err
			}
			if deps.PrepareContinueRun == nil {
				appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
					Response:      "verification_gate_retry_recommended",
					Justification: summary,
					PolicyRef:     "verification_gates",
				})
				_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, "verification gate retry required, but no continuation preparer is configured", deps, nowFn)
				return currentRun, true, err
			}
			if ok, reason := execution.CanScheduleAutomaticContinuation(currentRun); !ok {
				appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
					Response:      "verification_gate_retry_unavailable",
					Justification: reason,
					PolicyRef:     "verification_gates",
				})
				_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, "verification gate retry required but automatic continuation is unavailable: "+reason, deps, nowFn)
				return currentRun, true, err
			}
			appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Response:      "gate_retry",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})

			prompt := execution.GateRetryPromptWithTriage(currentRun, m, results, triageDecision.Assessments)
			if !phaseRunBudgetAvailable(missionRun, phaseIndex) {
				reason := phaseRetryBudgetExhaustedReason(missionRun, phaseIndex)
				appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
					Response:      "verification_gate_retry_budget_exhausted",
					Justification: reason,
					PolicyRef:     "phase.max_runs",
				})
				_, pauseErr := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, reason, deps, nowFn)
				return currentRun, true, pauseErr
			}
			nextRun, warningLines, err := preparePhaseContinueRunWithBudget(ctx, store, missionRun, currentRun, phaseIndex, cfg, workspace, deps, prompt)
			warnLines(warningLines, deps.Warn)
			if err != nil {
				_, pauseErr := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, fmt.Sprintf("verification gate retry preparation failed: %v", err), deps, nowFn)
				return currentRun, true, pauseErr
			}

			currentRun.ContinuedByRunID = nextRun.RunID
			currentRun.UpdatedAt = schema.NowRFC3339(nowFn())
			if err := store.UpsertRun(ctx, currentRun); err != nil {
				return nil, false, err
			}

			missionRun.Status = schema.MissionRunRunning
			missionRun.CompletedAt = ""
			clearPhaseVerification(missionRun, phaseIndex)
			missionRun.CurrentPhase = phaseIndex
			missionRun.Phases[phaseIndex].Status = schema.PhaseStatusRunning
			missionRun.Phases[phaseIndex].RunID = nextRun.RunID
			clearPhaseRunSnapshot(missionRun, phaseIndex, false)
			applyPhaseRunSnapshot(missionRun, phaseIndex, nextRun)
			missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
			if store != nil {
				if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
					return nil, false, err
				}
			}

			finalRun, err := executePhaseRunChain(ctx, store, nextRun, missionRun, m, phaseDef, phaseIndex, cfg, workspace, deps)
			if err != nil {
				return nil, false, err
			}
			finalRun, paused, err := finalizePhaseRun(ctx, store, missionRun, finalRun, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn)
			if err != nil {
				return nil, false, err
			}
			currentRun = finalRun
			if paused {
				return currentRun, true, nil
			}
		default:
			recordPhaseVerification(missionRun, phaseIndex, missionRun.Phases[phaseIndex].VerificationResults, summary, "escalated", summary)
			missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
			if store != nil {
				if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
					return nil, false, err
				}
			}
			appendVerificationDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Response:      "gate_escalation",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
			_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, summary, deps, nowFn)
			return currentRun, true, err
		}
	}
}

func clearPhaseVerification(missionRun *schema.MissionRun, phaseIndex int) {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return
	}
	phase := &missionRun.Phases[phaseIndex]
	phase.VerificationResults = nil
	phase.VerificationSummary = ""
	phase.VerificationStatus = ""
	phase.VerificationReason = ""
	syncMissionVerificationAggregate(missionRun)
}

func recordPhaseVerification(missionRun *schema.MissionRun, phaseIndex int, results []schema.VerificationGateResult, summary, status, reason string) {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return
	}
	phase := &missionRun.Phases[phaseIndex]
	phase.VerificationResults = append([]schema.VerificationGateResult(nil), results...)
	phase.VerificationSummary = summary
	phase.VerificationStatus = strings.TrimSpace(status)
	phase.VerificationReason = strings.TrimSpace(reason)
	syncMissionVerificationAggregate(missionRun)
}

func syncMissionVerificationAggregate(missionRun *schema.MissionRun) {
	if missionRun == nil {
		return
	}
	verifiedPhases := 0
	for _, phase := range missionRun.Phases {
		if len(phase.VerificationResults) > 0 || strings.TrimSpace(phase.VerificationSummary) != "" || strings.TrimSpace(phase.VerificationStatus) != "" {
			verifiedPhases++
		}
	}
	if verifiedPhases == 0 {
		missionRun.VerificationResults = nil
		missionRun.VerificationSummary = ""
		return
	}
	missionRun.VerificationResults = aggregateMissionVerificationResults(missionRun.Phases, verifiedPhases > 1)
	missionRun.VerificationSummary = aggregateMissionVerificationSummary(missionRun.Phases)
}

func aggregateMissionVerificationResults(phases []schema.PhaseStatus, includePhaseName bool) []schema.VerificationGateResult {
	var results []schema.VerificationGateResult
	for _, phase := range phases {
		for _, result := range phase.VerificationResults {
			item := result
			if includePhaseName && strings.TrimSpace(phase.Name) != "" {
				item.Name = strings.TrimSpace(phase.Name) + "/" + strings.TrimSpace(result.Name)
			}
			results = append(results, item)
		}
	}
	if len(results) == 0 {
		return nil
	}
	return results
}

func aggregateMissionVerificationSummary(phases []schema.PhaseStatus) string {
	lines := make([]string, 0, len(phases))
	for _, phase := range phases {
		if strings.TrimSpace(phase.VerificationStatus) == "" && strings.TrimSpace(phase.VerificationSummary) == "" && len(phase.VerificationResults) == 0 {
			continue
		}
		name := strings.TrimSpace(phase.Name)
		if name == "" {
			name = "phase"
		}
		status := strings.TrimSpace(phase.VerificationStatus)
		if status == "" {
			status = verificationStatusFromResults(phaseVerificationGateResults(phase))
		}
		reason := strings.TrimSpace(phase.VerificationReason)
		if reason == "" {
			reason = strings.TrimSpace(phase.VerificationSummary)
		}
		line := fmt.Sprintf("  %s: %s", name, status)
		if reason != "" {
			line += " - " + summarizeVerificationReason(reason)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return "Phase verification:\n" + strings.Join(lines, "\n")
}

func summarizeVerificationReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return ""
	}
	reason = strings.ReplaceAll(reason, "\n", " ")
	return strings.Join(strings.Fields(reason), " ")
}

func phaseVerificationGateResults(phase schema.PhaseStatus) []mission.GateResult {
	results := make([]mission.GateResult, 0, len(phase.VerificationResults))
	for _, result := range phase.VerificationResults {
		results = append(results, mission.GateResult{
			Name:          result.Name,
			Command:       result.Command,
			Passed:        result.Passed,
			Output:        result.Output,
			ExitCode:      result.ExitCode,
			FailureAction: result.FailureAction,
			Class:         result.Class,
			Precondition:  result.Precondition,
			Skipped:       result.Skipped,
			SkipReason:    result.SkipReason,
		})
	}
	return results
}

func verificationStatusFromResults(results []mission.GateResult) string {
	if len(results) == 0 {
		return "not_run"
	}
	skipped := 0
	passed := 0
	for _, result := range results {
		if result.Skipped {
			skipped++
			continue
		}
		if !result.Passed {
			return "failed"
		}
		passed++
	}
	if skipped == len(results) {
		return "skipped"
	}
	if skipped > 0 && passed > 0 {
		return "partial"
	}
	return "passed"
}

func allVerificationGatesSkipped(results []mission.GateResult) bool {
	if len(results) == 0 {
		return false
	}
	for _, result := range results {
		if !result.Skipped {
			return false
		}
	}
	return true
}

func hasSkippedMissionGates(results []mission.GateResult) bool {
	for _, result := range results {
		if result.Skipped {
			return true
		}
	}
	return false
}

func hasFailedMissionGateResults(results []mission.GateResult) bool {
	return len(failedMissionGateResults(results)) > 0
}

func evaluateMissionGateTriage(ctx context.Context, cfg schema.Config, current *schema.RunRecord, m *schema.Mission, results []mission.GateResult, newEvaluator func(schema.Config) (gateTriageAssessor, error)) (phaseGateTriageDecision, error) {
	decision := phaseGateTriageDecision{Action: phaseStaticGateFailureAction(results)}
	if current == nil || m == nil || len(results) == 0 {
		return decision, nil
	}
	cfg = effectiveMissionEvaluatorConfig(cfg, m, current.Provider)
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
	callResult, err := assessor.GateFailureTriage(ctx, buildMissionGateTriageInput(current, m, results))
	if err != nil {
		decision.FallbackReason = err.Error()
		return decision, nil
	}
	decision.UsedEvaluator = true
	decision.Meta = callResult.Meta
	decision.Assessments = append([]evaluator.GateTriageAssessment(nil), callResult.Triage.Gates...)
	if missingMissionGateAssessment(results, decision.Assessments) {
		decision.FallbackReason = "missing_failed_gate_assessment"
		return decision, nil
	}
	decision.Action = mergeMissionGateActions(phaseStaticGateFailureAction(results), phaseTriagedGateFailureAction(decision.Assessments))
	return decision, nil
}

func buildMissionGateTriageInput(current *schema.RunRecord, m *schema.Mission, results []mission.GateResult) evaluator.GateTriageInput {
	failedResults := failedMissionGateResults(results)
	phaseIndex := -1
	if current.PhaseName != "" || current.PhaseIndex > 0 {
		phaseIndex = current.PhaseIndex
	}
	input := evaluator.GateTriageInput{
		MissionGoal:  m.Goal,
		ChangedPaths: append([]string(nil), current.ChangedPaths...),
		PhaseName:    current.PhaseName,
		PhaseIndex:   phaseIndex,
		GateContext:  "verification",
	}
	if current.Result != nil {
		input.SummaryMD = current.Result.SummaryMD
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

func appendVerificationDecision(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps, nowFn func() time.Time, decision schema.SupervisoryDecision) {
	if store == nil || run == nil || deps.AppendDecision == nil {
		return
	}
	if decision.TS == "" {
		decision.TS = schema.NowRFC3339(nowFn())
	}
	if decision.RunID == "" {
		decision.RunID = run.RunID
	}
	_ = deps.AppendDecision(store, run, decision)
	_ = mission.TrackEvaluatorHealthFromDecision(store, run, decision)
}

func phaseStaticGateFailureAction(results []mission.GateResult) string {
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

func phaseTriagedGateFailureAction(assessments []evaluator.GateTriageAssessment) string {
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

func mergeMissionGateActions(staticAction string, triagedAction string) string {
	return execution.MergeGateFailureActions(staticAction, triagedAction)
}

func missingMissionGateAssessment(results []mission.GateResult, assessments []evaluator.GateTriageAssessment) bool {
	required := map[string]struct{}{}
	for _, result := range failedMissionGateResults(results) {
		if result.Passed {
			continue
		}
		required[result.Name] = struct{}{}
	}
	for _, assessment := range assessments {
		delete(required, assessment.Name)
	}
	return len(required) > 0
}

func failedMissionGateResults(results []mission.GateResult) []mission.GateResult {
	filtered := make([]mission.GateResult, 0, len(results))
	for _, result := range results {
		if result.Passed || result.Skipped {
			continue
		}
		filtered = append(filtered, result)
	}
	return filtered
}

func phaseGateTriageAssessmentsJSON(assessments []evaluator.GateTriageAssessment) json.RawMessage {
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
