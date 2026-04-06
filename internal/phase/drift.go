package phase

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

const defaultDriftAutoCorrectionLimit = 2

var driftNumberPattern = regexp.MustCompile(`-?\d+`)

func resolveDriftPolicy(m *schema.Mission, phase schema.Phase) *schema.DriftPolicy {
	if phase.Drift != nil {
		return phase.Drift
	}
	if m != nil {
		return m.Drift
	}
	return nil
}

func driftUsesEvaluator(policy *schema.DriftPolicy) bool {
	return mission.DriftUsesEvaluator(policy)
}

func missionHasDriftPolicy(m *schema.Mission) bool {
	if m == nil {
		return false
	}
	if m.Drift != nil && m.Drift.Enabled {
		return true
	}
	for _, phase := range m.Phases {
		if phase.Drift != nil && phase.Drift.Enabled {
			return true
		}
	}
	return false
}

func missionHasPausingDriftPolicy(m *schema.Mission) bool {
	if m == nil {
		return false
	}
	if driftPolicyCanPause(m.Drift) {
		return true
	}
	for _, phase := range m.Phases {
		if driftPolicyCanPause(phase.Drift) {
			return true
		}
	}
	return false
}

func driftPolicyCanPause(policy *schema.DriftPolicy) bool {
	if policy == nil || !policy.Enabled {
		return false
	}
	return execution.PickString(strings.TrimSpace(policy.Action), schema.DriftActionPause) != schema.DriftActionNotify
}

func driftLogPath(store *storepkg.Store, missionRun *schema.MissionRun) string {
	if missionRun == nil {
		return ""
	}
	workspaceRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if workspaceRoot == "" {
		workspaceRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	if workspaceRoot != "" {
		return mission.WorkspaceMissionDriftLogPath(workspaceRoot, missionRun.MissionRunID)
	}
	if store == nil {
		return ""
	}
	return rundir.DriftJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
}

func appendDriftRecord(store *storepkg.Store, missionRun *schema.MissionRun, drift schema.DriftRecord) error {
	return mission.AppendDriftLocalFirst(store, missionRun, drift, nil, mission.ArtifactDeps{})
}

func latestDriftRecord(store *storepkg.Store, missionRun *schema.MissionRun) (*schema.DriftRecord, error) {
	return mission.LatestDriftRecordLocalFirst(store, missionRun)
}

func resolveDriftAction(policy *schema.DriftPolicy) string {
	if policy == nil {
		return schema.DriftActionPause
	}
	return execution.PickString(strings.TrimSpace(policy.Action), schema.DriftActionPause)
}

func driftAutoCorrectionLimit(policy *schema.DriftPolicy) int {
	if policy == nil || policy.MaxAutoCorrections <= 0 {
		return defaultDriftAutoCorrectionLimit
	}
	return policy.MaxAutoCorrections
}

func parseDriftGateValue(output string) int {
	match := driftNumberPattern.FindString(output)
	if match == "" {
		return 0
	}
	value, err := strconv.Atoi(match)
	if err != nil {
		return 0
	}
	return value
}

func truncateDriftOutput(output string) string {
	output = strings.TrimSpace(output)
	if len(output) <= 1024 {
		return output
	}
	return strings.TrimSpace(output[:1024]) + " ..."
}

func runDriftGates(ctx context.Context, workspaceRoot string, policy *schema.DriftPolicy, runCommand func(context.Context, string, string) (string, int, error)) ([]schema.DriftGateResult, error) {
	if policy == nil || len(policy.Gates) == 0 {
		return nil, nil
	}
	results := make([]schema.DriftGateResult, 0, len(policy.Gates))
	for _, gate := range policy.Gates {
		output, exitCode, err := runCommand(ctx, workspaceRoot, gate.Command)
		if err != nil {
			return nil, err
		}
		value := parseDriftGateValue(output)
		passed := exitCode == 0
		if gate.MaxValue > 0 && value > gate.MaxValue {
			passed = false
		}
		results = append(results, schema.DriftGateResult{
			Name:    gate.Name,
			Passed:  passed,
			Value:   value,
			Output:  truncateDriftOutput(output),
			Message: strings.TrimSpace(gate.Message),
		})
	}
	return results, nil
}

func driftGateFailures(results []schema.DriftGateResult) []schema.DriftGateResult {
	failed := make([]schema.DriftGateResult, 0, len(results))
	for _, result := range results {
		if !result.Passed {
			failed = append(failed, result)
		}
	}
	return failed
}

func driftScore(policy *schema.DriftPolicy) int {
	if policy != nil && policy.MaxDriftScore > 0 {
		return policy.MaxDriftScore
	}
	if policy != nil && strings.TrimSpace(policy.Threshold) == schema.DriftThresholdMinor {
		return 3
	}
	return 4
}

func driftClassification(policy *schema.DriftPolicy, score int) string {
	if score >= 4 || (policy != nil && strings.TrimSpace(policy.Threshold) == schema.DriftThresholdMajor) {
		return schema.DriftClassificationMajor
	}
	return schema.DriftClassificationMinor
}

func buildGateDriftResult(policy *schema.DriftPolicy, failures []schema.DriftGateResult) *schema.DriftResult {
	if len(failures) == 0 {
		return nil
	}
	concerns := make([]string, 0, len(failures))
	for _, failure := range failures {
		concern := strings.TrimSpace(failure.Message)
		if concern == "" {
			concern = fmt.Sprintf("drift gate %q failed", failure.Name)
		}
		concerns = append(concerns, concern)
	}
	score := driftScore(policy)
	return &schema.DriftResult{
		DriftScore:         score,
		Classification:     driftClassification(policy, score),
		Explanation:        concerns[0],
		SpecificConcerns:   concerns,
		RecommendedAction:  "steer",
		SteeringSuggestion: "Address the failed drift checks, reduce scope where needed, and realign the phase with the mission goal before continuing.",
	}
}

func driftResultTriggers(policy *schema.DriftPolicy, result *schema.DriftResult) bool {
	if result == nil {
		return false
	}
	if result.DriftScore >= driftScore(policy) {
		return true
	}
	threshold := schema.DriftThresholdMajor
	if policy != nil {
		threshold = execution.PickString(policy.Threshold, schema.DriftThresholdMajor)
	}
	switch strings.TrimSpace(threshold) {
	case schema.DriftThresholdMinor:
		return result.Classification == schema.DriftClassificationMinor || result.Classification == schema.DriftClassificationMajor
	default:
		return result.Classification == schema.DriftClassificationMajor
	}
}

func cumulativeChangedPathsInPhase(ctx context.Context, store *storepkg.Store, run *schema.RunRecord) ([]string, error) {
	if run == nil {
		return nil, nil
	}
	seen := make(map[string]struct{})
	paths := make([]string, 0, len(run.ChangedPaths))
	for current := run; current != nil; {
		for _, changedPath := range current.ChangedPaths {
			if _, ok := seen[changedPath]; ok {
				continue
			}
			seen[changedPath] = struct{}{}
			paths = append(paths, changedPath)
		}
		parentID := strings.TrimSpace(current.ContinueOfRunID)
		if parentID == "" {
			break
		}
		parent, err := store.GetRun(ctx, parentID)
		if err != nil {
			return nil, err
		}
		if parent.MissionRunID != run.MissionRunID || parent.PhaseIndex != run.PhaseIndex {
			break
		}
		current = parent
	}
	sort.Strings(paths)
	return paths, nil
}

func executePlainRunChain(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps) (*schema.RunRecord, error) {
	if deps.ExecuteRunChain != nil {
		return deps.ExecuteRunChain(ctx, store, run)
	}
	if deps.ExecuteRunChainWithHook != nil {
		return deps.ExecuteRunChainWithHook(ctx, store, run, nil)
	}
	return nil, fmt.Errorf("missing phase run executor")
}

type phaseDriftRuntime struct {
	store *storepkg.Store
	cfg   schema.Config
	deps  ExecutorDeps
}

func (r phaseDriftRuntime) ChangedPathsInPhase(ctx context.Context, run *schema.RunRecord) ([]string, error) {
	return cumulativeChangedPathsInPhase(ctx, r.store, run)
}

func (r phaseDriftRuntime) GitDiff(ctx context.Context, workspaceRoot string) string {
	return gitDiff(ctx, r.deps, workspaceRoot)
}

func (r phaseDriftRuntime) PrepareDriftRun(ctx context.Context, input evaluator.DriftExecutionInput) (*schema.RunRecord, []string, error) {
	if r.deps.PrepareRun == nil {
		return nil, nil, fmt.Errorf("missing phase run preparer")
	}
	return r.deps.PrepareRun(ctx, r.store, r.cfg, input.Workspace, execution.PrepareInput{
		Prompt:                input.Prompt,
		ProviderName:          input.ProviderName,
		Mode:                  schema.ModeInspect,
		RuleSet:               input.RuleSet,
		ContextMode:           input.ContextMode,
		Model:                 input.Model,
		AllowOutsideGit:       input.AllowOutsideGit,
		MissionPath:           input.MissionPath,
		PromptMissionAware:    true,
		SkipVerificationGates: true,
		MissionRunID:          input.MissionRunID,
		PhaseIndex:            input.PhaseIndex,
		PhaseName:             input.PhaseName,
		SourceWorkspaceRoot:   input.SourceWorkspaceRoot,
		CandidateBranch:       input.CandidateBranch,
		TargetBranch:          input.TargetBranch,
		IsDriftEvaluation:     true,
		DriftForRunID:         input.SourceRunID,
	})
}

func (r phaseDriftRuntime) ExecutePreparedRun(ctx context.Context, run *schema.RunRecord) (*schema.RunRecord, error) {
	return executePlainRunChain(ctx, r.store, run, r.deps)
}

func (r phaseDriftRuntime) RawResultTexts(run *schema.RunRecord) []string {
	if run == nil {
		return nil
	}
	rawPath := ""
	if r.store != nil {
		rawPath = strings.TrimSpace(r.store.PathsForRun(run).RawEvents)
	}
	if rawPath == "" {
		if resultPath := strings.TrimSpace(run.ResultPath); resultPath != "" {
			rawPath = filepath.Join(filepath.Dir(resultPath), "provider.stdout.jsonl")
		}
	}
	return evaluator.RawEvaluatorResultTexts(rawPath)
}

func runDriftEvaluation(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, policy *schema.DriftPolicy, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps) (*schema.DriftRecord, []string, error) {
	if !driftUsesEvaluator(policy) {
		return nil, nil, nil
	}
	assessor, err := evaluator.NewWithDeps(cfg, evaluator.Deps{
		DriftRuntime: phaseDriftRuntime{
			store: store,
			cfg:   cfg,
			deps:  deps,
		},
	})
	if err != nil {
		return nil, nil, err
	}
	callResult, err := assessor.DriftEvaluation(ctx, evaluator.DriftEvaluationInput{
		MissionRunID: missionRun.MissionRunID,
		SourceRunID:  run.RunID,
		Mission:      m,
		Phase:        phaseDef,
		PhaseIndex:   run.PhaseIndex,
		PhaseRun:     run,
		Policy:       policy,
		Workspace:    workspace,
	})
	warningLines := []string(nil)
	if callResult != nil {
		warningLines = append(warningLines, callResult.Warnings...)
	}
	var record *schema.DriftRecord
	if callResult != nil && callResult.Run != nil {
		record = &schema.DriftRecord{
			EvaluatorProvider: strings.TrimSpace(callResult.Run.Provider),
			EvaluatorRunID:    callResult.Run.RunID,
			EvaluatorModel:    strings.TrimSpace(callResult.Meta.Model),
			LatencyMS:         int(callResult.Meta.Latency / time.Millisecond),
			InputTokens:       callResult.Meta.InputTokens,
			OutputTokens:      callResult.Meta.OutputTokens,
		}
	}
	if err != nil {
		return record, warningLines, err
	}
	if callResult == nil || callResult.Result == nil {
		return record, warningLines, fmt.Errorf("drift evaluator did not return valid drift JSON")
	}
	if record == nil {
		return nil, warningLines, fmt.Errorf("drift evaluator did not produce a persisted run")
	}
	record.Result = callResult.Result
	return record, warningLines, nil
}

func nextAutoCorrectionSeq(previous *schema.DriftRecord, action string) int {
	if action != schema.DriftActionAutoCorrect {
		return 0
	}
	if previous != nil && previous.ActionTaken == schema.DriftActionAutoCorrect {
		return previous.AutoCorrectionSeq + 1
	}
	return 1
}

func buildDriftCorrection(record schema.DriftRecord) *schema.DriftCorrection {
	if record.Result == nil {
		return &schema.DriftCorrection{
			Explanation: "Realign this phase with the mission goal before the next turn.",
		}
	}
	return &schema.DriftCorrection{
		DriftScore:        record.Result.DriftScore,
		Classification:    strings.TrimSpace(record.Result.Classification),
		Explanation:       strings.TrimSpace(record.Result.Explanation),
		Concerns:          append([]string(nil), record.Result.SpecificConcerns...),
		RecommendedAction: strings.TrimSpace(record.Result.RecommendedAction),
		Suggestion:        strings.TrimSpace(record.Result.SteeringSuggestion),
		Confidence:        record.Result.Confidence,
	}
}

func appendDriftEvaluationFallbackDecision(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps, ts string, record *schema.DriftRecord, reason error) {
	if store == nil || run == nil || deps.AppendDecision == nil || reason == nil {
		return
	}
	decision := evaluator.DriftFallbackDecision(ts, run.RunID, record, reason)
	_ = deps.AppendDecision(store, run, decision)
}

func pauseMissionDrift(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseIndex int, deps ExecutorDeps, nowFn func() time.Time) (*schema.MissionRun, error) {
	if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		missionRun.Phases[phaseIndex].Status = schema.PhaseStatusRunning
	}
	missionRun.CurrentPhase = phaseIndex
	missionRun.Status = schema.MissionRunPausedDrift
	missionRun.CompletedAt = ""
	if nowFn == nil {
		nowFn = time.Now
	}
	missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
		return nil, err
	}
	return missionRun, nil
}

func driftResumePrompt(drift *schema.DriftRecord, feedback string, includeSuggestion bool) string {
	var b strings.Builder
	b.WriteString("## Drift Correction\n\n")
	if drift != nil {
		b.WriteString("The supervisor paused this phase for drift review")
		if drift.Seq > 0 {
			fmt.Fprintf(&b, " #%d", drift.Seq)
		}
		if drift.TurnCount > 0 {
			fmt.Fprintf(&b, " after %d turns", drift.TurnCount)
		}
		b.WriteString(".\n")
		if drift.Result != nil {
			if explanation := strings.TrimSpace(drift.Result.Explanation); explanation != "" {
				b.WriteString("\nAssessment:\n")
				b.WriteString(explanation)
				b.WriteString("\n")
			}
			if len(drift.Result.SpecificConcerns) > 0 {
				b.WriteString("\nConcerns:\n")
				for _, concern := range drift.Result.SpecificConcerns {
					b.WriteString("- ")
					b.WriteString(strings.TrimSpace(concern))
					b.WriteByte('\n')
				}
			}
			if includeSuggestion {
				if suggestion := strings.TrimSpace(drift.Result.SteeringSuggestion); suggestion != "" {
					b.WriteString("\nSuggested correction:\n")
					b.WriteString(suggestion)
					b.WriteString("\n")
				}
			}
		}
	} else {
		b.WriteString("The supervisor paused this phase for drift review.\n")
	}
	feedback = strings.TrimSpace(feedback)
	if feedback != "" {
		b.WriteString("\nUser feedback:\n")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	b.WriteString("\nContinue working on the current phase with the above guidance in mind.\n")
	return b.String()
}

func handleDriftAfterRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, policy *schema.DriftPolicy, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (bool, error) {
	if policy == nil || !policy.Enabled || missionRun == nil || run == nil || live.IsDone(run) {
		return false, nil
	}
	turnCount, err := countTurnsInPhase(ctx, store, run)
	if err != nil {
		return false, err
	}
	if policy.EvaluateEveryNTurns <= 0 || turnCount == 0 || turnCount%policy.EvaluateEveryNTurns != 0 {
		return false, nil
	}

	gateResults, err := runDriftGates(ctx, run.WorkspaceRoot, policy, executorRunCommand(deps))
	if err != nil {
		return false, err
	}
	failures := driftGateFailures(gateResults)
	if len(failures) == 0 && !driftUsesEvaluator(policy) {
		return false, nil
	}

	missionRun.DriftSeq++
	previous, err := latestDriftRecord(store, missionRun)
	if err != nil {
		return false, err
	}
	record := schema.DriftRecord{
		Seq:         missionRun.DriftSeq,
		TS:          schema.NowRFC3339(nowFn()),
		RunID:       run.RunID,
		PhaseIndex:  phaseIndex,
		PhaseName:   phaseDef.Name,
		TurnCount:   turnCount,
		GateResults: append([]schema.DriftGateResult(nil), gateResults...),
	}
	if len(failures) > 0 {
		record.Result = buildGateDriftResult(policy, failures)
	} else {
		evalRecord, warningLines, err := runDriftEvaluation(ctx, store, missionRun, run, m, phaseDef, policy, cfg, workspace, deps)
		warnLines(warningLines, deps.Warn)
		if err != nil {
			warnLines([]string{fmt.Sprintf("drift evaluation failed: %v", err)}, deps.Warn)
			appendDriftEvaluationFallbackDecision(store, run, deps, record.TS, evalRecord, err)
			missionRun.DriftSeq--
			return false, nil
		}
		record.EvaluatorProvider = evalRecord.EvaluatorProvider
		record.EvaluatorRunID = evalRecord.EvaluatorRunID
		record.EvaluatorModel = evalRecord.EvaluatorModel
		record.LatencyMS = evalRecord.LatencyMS
		record.InputTokens = evalRecord.InputTokens
		record.OutputTokens = evalRecord.OutputTokens
		record.Result = evalRecord.Result
	}

	action := "continue"
	if len(failures) > 0 || driftResultTriggers(policy, record.Result) {
		action = resolveDriftAction(policy)
		record.AutoCorrectionSeq = nextAutoCorrectionSeq(previous, action)
		if action == schema.DriftActionAutoCorrect && record.AutoCorrectionSeq > driftAutoCorrectionLimit(policy) {
			action = schema.DriftActionPause
			record.AutoCorrectionSeq = 0
		}
	}
	record.ActionTaken = action
	if err := appendDriftRecord(store, missionRun, record); err != nil {
		return false, err
	}
	if deps.AppendDecision != nil {
		justification := "drift evaluation did not require intervention"
		if record.Result != nil && strings.TrimSpace(record.Result.Explanation) != "" {
			justification = record.Result.Explanation
		}
		supervisory := schema.SupervisoryDecision{
			TS:            record.TS,
			RunID:         run.RunID,
			Justification: justification,
			Response:      "drift_" + action,
			PolicyRef:     "drift",
		}
		if record.EvaluatorRunID != "" {
			supervisory.Type = "drift_evaluation"
			supervisory.PolicyRef = "evaluator.drift"
			supervisory.EvaluatorRunID = record.EvaluatorRunID
			supervisory.EvaluatorModel = record.EvaluatorModel
			supervisory.LatencyMS = record.LatencyMS
			supervisory.InputTokens = record.InputTokens
			supervisory.OutputTokens = record.OutputTokens
			if record.Result != nil {
				supervisory.Confidence = record.Result.Confidence
				payload, _ := json.Marshal(record.Result)
				supervisory.Assessment = payload
				supervisory.Detail = pickNonEmpty(strings.TrimSpace(record.Result.RecommendedAction), strings.TrimSpace(record.Result.Classification))
			}
		}
		_ = deps.AppendDecision(store, run, supervisory)
	}

	switch action {
	case "continue":
		missionRun.UpdatedAt = record.TS
		if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
			return false, err
		}
		return false, nil
	case schema.DriftActionNotify:
		missionRun.UpdatedAt = record.TS
		if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
			return false, err
		}
		if deps.NotifyDrift != nil {
			if err := deps.NotifyDrift(ctx, missionRun, record); err != nil {
				warnLines([]string{fmt.Sprintf("drift notification failed: %v", err)}, deps.Warn)
			}
		}
		return false, nil
	case schema.DriftActionAutoCorrect:
		if run.Result == nil {
			run.Result = &schema.ProviderResult{TaskState: run.TaskState}
			schema.NormalizeProviderResult(run.Result)
		}
		run.DriftCorrection = buildDriftCorrection(record)
		run.UpdatedAt = record.TS
		if err := store.UpsertRun(ctx, run); err != nil {
			return false, err
		}
		return false, nil
	default:
		missionRun.Phases[phaseIndex].RunID = run.RunID
		applyPhaseRunSnapshot(missionRun, phaseIndex, run)
		if _, err := pauseMissionDrift(ctx, store, missionRun, phaseIndex, deps, nowFn); err != nil {
			return false, err
		}
		return true, nil
	}
}

func resumeMissionDrift(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	if input.MissionRun == nil {
		return nil, fmt.Errorf("missing mission run")
	}
	if deps.PrepareContinueRun == nil {
		return nil, fmt.Errorf("missing phase continuation preparer")
	}
	phaseIndex := input.MissionRun.CurrentPhase
	if phaseIndex < 0 || phaseIndex >= len(input.MissionRun.Phases) {
		return nil, fmt.Errorf("mission drift phase is out of range")
	}
	currentPhase := input.MissionRun.Phases[phaseIndex]
	if strings.TrimSpace(currentPhase.RunID) == "" {
		return nil, fmt.Errorf("drift-paused mission does not have a resumable phase run")
	}
	targetRun, err := store.GetRun(ctx, currentPhase.RunID)
	if err != nil {
		return nil, err
	}
	latestDrift, err := latestDriftRecord(store, input.MissionRun)
	if err != nil {
		return nil, err
	}
	feedback := strings.TrimSpace(input.Feedback)
	includeSuggestion := input.UseDriftSuggestion
	if includeSuggestion && latestDrift != nil && latestDrift.Result != nil {
		if suggestion := strings.TrimSpace(latestDrift.Result.SteeringSuggestion); suggestion != "" && feedback == suggestion {
			feedback = ""
		}
	}
	prompt := driftResumePrompt(latestDrift, feedback, includeSuggestion)
	run, warningLines, err := preparePhaseContinueRunWithBudget(ctx, store, input.MissionRun, targetRun, phaseIndex, input.Config, input.Workspace, deps, prompt)
	if err != nil {
		return nil, err
	}
	warnLines(warningLines, deps.Warn)

	targetRun.ContinuedByRunID = run.RunID
	targetRun.UpdatedAt = schema.NowRFC3339(executorNow(deps)())
	if err := store.UpsertRun(ctx, targetRun); err != nil {
		return nil, err
	}
	if deps.AppendDecision != nil {
		response := "drift_continue"
		justification := "continue current phase after drift review"
		switch {
		case input.IgnoreDrift:
			response = "drift_ignore"
			justification = "continue current phase despite drift warning"
		case input.UseDriftSuggestion:
			response = "drift_accept_suggestion"
			justification = "continue current phase with evaluator suggestion"
		case strings.TrimSpace(input.Feedback) != "":
			response = "drift_steer"
			justification = strings.TrimSpace(input.Feedback)
		}
		_ = deps.AppendDecision(store, targetRun, schema.SupervisoryDecision{
			TS:            targetRun.UpdatedAt,
			RunID:         targetRun.RunID,
			Response:      response,
			Justification: justification,
			PolicyRef:     "drift",
		})
	}

	input.MissionRun.Status = schema.MissionRunRunning
	input.MissionRun.CompletedAt = ""
	input.MissionRun.PendingAction = ""
	input.MissionRun.PendingFeedback = ""
	input.MissionRun.Phases[phaseIndex].Status = schema.PhaseStatusRunning
	input.MissionRun.Phases[phaseIndex].RunID = run.RunID
	clearPhaseRunSnapshot(input.MissionRun, phaseIndex, false)
	applyPhaseRunSnapshot(input.MissionRun, phaseIndex, run)
	input.MissionRun.UpdatedAt = schema.NowRFC3339(executorNow(deps)())
	if err := persistMissionRunState(ctx, store, input.MissionRun, deps); err != nil {
		return nil, err
	}

	finalRun, err := executePhaseRunChain(ctx, store, run, input.MissionRun, input.Mission, input.Mission.Phases[phaseIndex], phaseIndex, input.Config, input.Workspace, deps)
	if err != nil {
		return nil, err
	}
	finalRun, phasePaused, err := finalizePhaseRun(ctx, store, input.MissionRun, finalRun, input.Mission, input.Mission.Phases[phaseIndex], phaseIndex, input.Config, input.Workspace, deps, executorNow(deps))
	if err != nil {
		return nil, err
	}
	if phasePaused {
		return input.MissionRun, nil
	}
	resolvedArtifacts, err := resolvePhaseBoundaryArtifacts(ctx, store, ExecuteInput{
		Mission:     input.Mission,
		MissionPath: input.MissionRun.MissionPath,
		MissionHash: input.MissionRun.MissionHash,
		Config:      input.Config,
		Workspace:   input.Workspace,
	}, input.MissionRun, input.Mission.Phases[phaseIndex], phaseIndex, deps)
	if err != nil {
		return nil, err
	}
	return continueAfterCompletedPhase(ctx, store, ExecuteInput{
		Mission:     input.Mission,
		MissionPath: input.MissionRun.MissionPath,
		MissionHash: input.MissionRun.MissionHash,
		Config:      input.Config,
		Workspace:   input.Workspace,
	}, deps, input.MissionRun, finalRun, input.Mission.Phases[phaseIndex], phaseIndex, resolvedArtifacts, executorNow(deps))
}
