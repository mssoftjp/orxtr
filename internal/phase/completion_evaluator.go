package phase

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/live"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

const phaseCompletionConfidenceThreshold = 0.5

type phaseCompletionAssessment struct {
	Result         *evaluator.PhaseCompletionResult
	AssessmentMeta evaluator.EvalMeta
}

type phaseOutputObservation struct {
	Name    string
	Found   bool
	Content string
	Source  string
}

type deterministicPhaseCompletionCheck struct {
	FoundOutputs   []string
	MissingOutputs []string
	Detail         string
	Prompt         string
}

type phaseCompletionAssessor interface {
	PhaseCompletionAssessment(context.Context, evaluator.PhaseCompletionInput) (*evaluator.PhaseCompletionCallResult, error)
}

func phaseCompletionEnabled(cfg schema.Config, m *schema.Mission, providerHint string) bool {
	if m == nil || len(m.Phases) <= 1 {
		return false
	}
	cfg = effectiveMissionEvaluatorConfig(cfg, m, providerHint)
	return cfg.Evaluator.PhaseCompletion.Enabled
}

func runPhaseCompletionAssessment(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps) (*phaseCompletionAssessment, []string, error) {
	_ = store
	if run == nil || m == nil {
		return nil, nil, nil
	}
	cfg = effectiveMissionEvaluatorConfig(cfg, m, run.Provider)
	reportedOutputs := phaseReportedOutputs(store, run, phaseDef, deps)
	input := evaluator.PhaseCompletionInput{
		MissionGoal:         m.Goal,
		DoneCriteria:        append([]string(nil), m.DoneCriteria...),
		ForbiddenActions:    append([]string(nil), m.ForbiddenActions...),
		PhaseName:           phaseDef.Name,
		PhaseIndex:          phaseIndex,
		PhaseCount:          len(m.Phases),
		PhasePrompt:         phaseDef.Prompt,
		PhaseMode:           phaseDef.Mode,
		PhaseOutputs:        append([]string(nil), phaseDef.Outputs...),
		OnInsufficient:      phaseDef.OnInsufficient,
		AutoContinueAttempt: run.AutoContinueAttempt,
		AutoContinueLimit:   run.AutoContinueLimit,
		ReportedOutputs:     reportedOutputs,
		OutputEvidence:      phaseOutputEvidence(store, run, phaseDef, deps),
		ChangedPaths:        append([]string(nil), run.ChangedPaths...),
		GitDiff:             gitDiff(ctx, deps, workspace.WorkspaceRoot),
	}
	if run.Result != nil {
		input.SummaryMD = run.Result.SummaryMD
		input.NextAction = run.Result.NextAction
		input.Warnings = append([]string(nil), run.Result.Warnings...)
	}

	newEvaluator := deps.NewPhaseCompletionEvaluator
	if newEvaluator == nil {
		newEvaluator = func(cfg schema.Config) (phaseCompletionAssessor, error) {
			return evaluator.New(cfg)
		}
	}
	assessor, err := newEvaluator(cfg)
	if err != nil {
		return nil, nil, err
	}
	result, err := assessor.PhaseCompletionAssessment(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	return &phaseCompletionAssessment{
		Result:         result.Assessment,
		AssessmentMeta: result.Meta,
	}, nil, nil
}

func phaseReportedOutputs(store *storepkg.Store, run *schema.RunRecord, phaseDef schema.Phase, deps ExecutorDeps) []string {
	observations := phaseOutputObservations(store, run, phaseDef, deps)
	if len(observations) == 0 {
		return nil
	}
	reported := make([]string, 0, len(observations))
	for _, observation := range observations {
		if !observation.Found {
			continue
		}
		reported = append(reported, observation.Name)
	}
	if len(reported) == 0 {
		return nil
	}
	sort.Strings(reported)
	return reported
}

func phaseOutputEvidence(store *storepkg.Store, run *schema.RunRecord, phaseDef schema.Phase, deps ExecutorDeps) []evaluator.PhaseOutputEvidence {
	observations := phaseOutputObservations(store, run, phaseDef, deps)
	if len(observations) == 0 {
		return nil
	}
	outputs := make([]evaluator.PhaseOutputEvidence, 0, len(observations))
	for _, observation := range observations {
		if !observation.Found || observation.Content == "" {
			continue
		}
		outputs = append(outputs, evaluator.PhaseOutputEvidence{
			Name:    observation.Name,
			Content: observation.Content,
			Source:  observation.Source,
		})
	}
	if len(outputs) == 0 {
		return nil
	}
	return outputs
}

func phaseOutputObservations(store *storepkg.Store, run *schema.RunRecord, phaseDef schema.Phase, deps ExecutorDeps) []phaseOutputObservation {
	if run == nil || len(phaseDef.Outputs) == 0 {
		return nil
	}
	allowRecovered := phaseOutputAllowsRecoveredResult(run, phaseDef)
	artifactDeps := artifactDeps(deps)
	readFile := artifactDeps.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	result := phaseArtifactResult(store, run, readFile, deps.Warn)
	artifacts := map[string]string{}
	if result != nil && result.Artifacts != nil {
		artifacts = result.Artifacts
	}
	delimitedArtifacts := extractDelimitedArtifacts(result, phaseDef.Outputs)
	outputs := make([]phaseOutputObservation, 0, len(phaseDef.Outputs))
	for _, name := range phaseDef.Outputs {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		outputs = append(outputs, observePhaseOutput(store, run, name, artifacts, delimitedArtifacts, readFile, allowRecovered))
	}
	if len(outputs) == 0 {
		return nil
	}
	return outputs
}

func phaseOutputAllowsRecoveredResult(run *schema.RunRecord, phaseDef schema.Phase) bool {
	mode := strings.TrimSpace(phaseDef.Mode)
	if mode == "" && run != nil {
		mode = strings.TrimSpace(run.Mode)
	}
	return mode == schema.ModeInspect
}

func observePhaseOutput(store *storepkg.Store, run *schema.RunRecord, name string, artifacts map[string]string, delimitedArtifacts map[string]string, readFile func(string) ([]byte, error), allowRecovered bool) phaseOutputObservation {
	observation := phaseOutputObservation{Name: name}
	content, found, source := readPhaseOutputMaterialized(store, run, name, readFile)
	if found {
		observation.Found = true
		observation.Content = content
		observation.Source = source
		return observation
	}
	if !allowRecovered {
		return observation
	}
	if value, ok := artifacts[name]; ok {
		observation.Found = true
		observation.Content = strings.TrimSpace(value)
		observation.Source = "provider_artifact"
		return observation
	}
	if value, ok := delimitedArtifacts[name]; ok {
		observation.Found = true
		observation.Content = strings.TrimSpace(value)
		observation.Source = "summary_delimiter"
		return observation
	}
	return observation
}

func readPhaseOutputMaterialized(store *storepkg.Store, run *schema.RunRecord, name string, readFile func(string) ([]byte, error)) (string, bool, string) {
	if run == nil || strings.TrimSpace(name) == "" || readFile == nil {
		return "", false, ""
	}
	if store != nil {
		paths := store.PathsForRun(run)
		if data, err := readFile(filepath.Join(paths.ArtifactsDir, name)); err == nil {
			return strings.TrimSpace(string(data)), true, "run_artifact"
		}
	}
	runtimePath := missionpkg.WorkspaceMissionArtifactPath(run.WorkspaceRoot, run.MissionRunID, name)
	if runtimeArtifactWrittenDuringRun(run, runtimePath) || runObservedWorkspaceArtifact(run, name) {
		if data, err := readFile(runtimePath); err == nil {
			return strings.TrimSpace(string(data)), true, "runtime_projection"
		}
	}
	return "", false, ""
}

func runObservedWorkspaceArtifact(run *schema.RunRecord, name string) bool {
	if run == nil || strings.TrimSpace(name) == "" {
		return false
	}
	target := normalizeRunObservedPath(filepath.Join(".orxtr", "runtime", "missions", strings.TrimSpace(run.MissionRunID), "artifacts", name))
	for _, path := range run.ModifiedByRun {
		if normalizeRunObservedPath(path) == target {
			return true
		}
	}
	for _, path := range run.ChangedPaths {
		if normalizeRunObservedPath(path) == target {
			return true
		}
	}
	return false
}

func normalizeRunObservedPath(path string) string {
	path = filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	if path == "." {
		return ""
	}
	path = strings.TrimPrefix(path, "/")
	return path
}

func applyPhaseCompletionAssessment(result *evaluator.PhaseCompletionResult) (string, string) {
	if result == nil {
		return "advance", ""
	}
	for _, violation := range result.ForbiddenCheck.Violations {
		if violation.Severity == evaluator.ViolationSeverityDefinite {
			return "pause", "forbidden_violation:" + violation.Constraint
		}
	}
	for _, missing := range result.OutputVerification.Missing {
		if missing.Critical {
			return "retry", "missing_critical_output:" + missing.Output
		}
	}
	if result.Proceed {
		if result.Confidence < phaseCompletionConfidenceThreshold {
			return "advance_with_warning", "low_confidence_assessment"
		}
		return "advance", ""
	}
	if result.Confidence < phaseCompletionConfidenceThreshold {
		return "pause", "low_confidence_assessment"
	}
	switch result.Quality.Rating {
	case "insufficient":
		return "pause", pickNonEmpty(result.Recommendation, "phase_completion_insufficient")
	default:
		return "retry", pickNonEmpty(result.Recommendation, "phase_completion_retry")
	}
}

func phaseCompletionRetryPrompt(result *evaluator.PhaseCompletionResult) string {
	var b strings.Builder
	b.WriteString("## Phase Completion Review\n\n")
	b.WriteString("An automated review found that the phase is not yet complete.\n\n")
	if result != nil {
		if strings.TrimSpace(result.Recommendation) != "" {
			b.WriteString("### Assessment\n")
			b.WriteString(strings.TrimSpace(result.Recommendation))
			b.WriteString("\n")
		}
		if len(result.OutputVerification.Missing) > 0 {
			b.WriteString("\n### Missing Outputs\n")
			for _, missing := range result.OutputVerification.Missing {
				b.WriteString("- ")
				b.WriteString(strings.TrimSpace(missing.Output))
				if strings.TrimSpace(missing.Reason) != "" {
					b.WriteString(": ")
					b.WriteString(strings.TrimSpace(missing.Reason))
				}
				b.WriteByte('\n')
			}
		}
		if len(result.Quality.Concerns) > 0 {
			b.WriteString("\n### Quality Concerns\n")
			for _, concern := range result.Quality.Concerns {
				b.WriteString("- ")
				b.WriteString(strings.TrimSpace(concern))
				b.WriteByte('\n')
			}
		}
	}
	b.WriteString("\nAddress these issues to complete the phase. Focus on the missing or incomplete items and avoid redoing work that is already satisfactory.\n")
	return b.String()
}

func maybeReviewPhaseCompletion(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (*schema.RunRecord, bool, error) {
	providerHint := ""
	if run != nil {
		providerHint = run.Provider
	}
	evaluatorEnabled := phaseCompletionEnabled(cfg, m, providerHint)
	currentRun := run
	routingPolicy := phaseCompletionRoutingPolicyForPhase(m, phaseDef, phaseIndex)
	route := reviewFindingsRouteForPhase(m, phaseDef, phaseIndex)
	resolvedGate, gateErr := missionpkg.ResolveMissionPhaseGate(m, phaseDef.Gate)
	if gateErr != nil {
		resolvedGate = strings.TrimSpace(phaseDef.Gate)
	}
	for {
		if check := computeDeterministicPhaseCompletionCheck(store, currentRun, phaseDef, deps); check != nil {
			if err := markRunForDeterministicCompletionBlocker(ctx, store, currentRun, check, nowFn); err != nil {
				return nil, false, err
			}
			nextRun, paused, err := retryPhaseCompletion(ctx, store, missionRun, currentRun, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn, "phase output", check.Prompt)
			if err != nil || paused {
				return nextRun, paused, err
			}
			currentRun = nextRun
			if !live.IsDone(currentRun) {
				return currentRun, false, nil
			}
			if _, err := captureAndPersistPhaseArtifacts(ctx, store, missionRun, currentRun, phaseIndex, phaseDef, deps, nowFn); err != nil {
				return nil, false, err
			}
			continue
		}
		verdict := phaseCompletionExplicitInsufficientVerdict(store, currentRun, phaseDef, deps)
		if !evaluatorEnabled {
			if disposition := phaseCompletionRoutingDispositionForPhase(nil, routingPolicy, verdict); disposition.Active {
				appendPhaseCompletionRoutingDecision(store, currentRun, deps, nowFn, nil, disposition)
				projectPhaseRoutingOutcome(missionRun, phaseIndex, disposition)
				return currentRun, false, nil
			}
			return currentRun, false, nil
		}
		assessment, warningLines, err := runPhaseCompletionAssessment(ctx, store, currentRun, m, phaseDef, phaseIndex, cfg, workspace, deps)
		warnLines(warningLines, deps.Warn)
		if err != nil {
			warnLines([]string{fmt.Sprintf("phase completion assessment failed: %v", err)}, deps.Warn)
			if disposition := phaseCompletionRoutingDispositionForPhase(nil, routingPolicy, verdict); disposition.Active {
				appendPhaseCompletionRoutingDecision(store, currentRun, deps, nowFn, nil, disposition)
				projectPhaseRoutingOutcome(missionRun, phaseIndex, disposition)
				return currentRun, false, nil
			}
			return currentRun, false, nil
		}
		action, detail := applyPhaseCompletionAssessment(assessment.Result)
		if deps.AppendDecision != nil && assessment.Result != nil {
			payload, _ := json.Marshal(assessment.Result)
			decision := schema.SupervisoryDecision{
				TS:             schema.NowRFC3339(nowFn()),
				RunID:          currentRun.RunID,
				Type:           "phase_completion_assessment",
				Response:       action,
				Justification:  pickNonEmpty(detail, assessment.Result.Recommendation),
				PolicyRef:      "evaluator.phase_completion",
				Detail:         detail,
				EvaluatorModel: assessment.AssessmentMeta.Model,
				LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
				InputTokens:    assessment.AssessmentMeta.InputTokens,
				OutputTokens:   assessment.AssessmentMeta.OutputTokens,
				Confidence:     assessment.Result.Confidence,
				Assessment:     payload,
			}
			_ = deps.AppendDecision(store, currentRun, decision)
			_ = missionpkg.TrackEvaluatorHealthFromDecision(store, currentRun, decision)
		}
		if disposition := phaseCompletionRoutingDispositionForPhase(assessment.Result, routingPolicy, verdict); disposition.Active {
			appendPhaseCompletionRoutingDecision(store, currentRun, deps, nowFn, assessment, disposition)
			projectPhaseRoutingOutcome(missionRun, phaseIndex, disposition)
			return currentRun, false, nil
		}
		if disposition := reviewFindingsDispositionForPhase(assessment.Result, route); disposition.Active {
			appendReviewFindingsRoutingDecision(store, currentRun, deps, nowFn, assessment, disposition)
			if disposition.AutoAdvance {
				return currentRun, false, nil
			}
			missionRun.Phases[phaseIndex].RunID = currentRun.RunID
			_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFindingsRouting, disposition.Detail, deps, nowFn)
			return currentRun, true, err
		}
		if resolvedGate == schema.PhaseGateQualityGate {
			return currentRun, false, nil
		}
		switch action {
		case "advance", "advance_with_warning":
			return currentRun, false, nil
		case "pause":
			missionRun.Phases[phaseIndex].RunID = currentRun.RunID
			_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusFailed, schema.MissionRunPausedFailure, detail, deps, nowFn)
			return currentRun, true, err
		default:
			nextRun, paused, err := retryPhaseCompletion(ctx, store, missionRun, currentRun, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn, "phase completion", phaseCompletionRetryPrompt(assessment.Result))
			if err != nil || paused {
				return nextRun, paused, err
			}
			currentRun = nextRun
			if !live.IsDone(currentRun) {
				return currentRun, false, nil
			}
			if _, err := captureAndPersistPhaseArtifacts(ctx, store, missionRun, currentRun, phaseIndex, phaseDef, deps, nowFn); err != nil {
				return nil, false, err
			}
		}
	}
}

func computeDeterministicPhaseCompletionCheck(store *storepkg.Store, run *schema.RunRecord, phaseDef schema.Phase, deps ExecutorDeps) *deterministicPhaseCompletionCheck {
	if run == nil || len(phaseDef.Outputs) == 0 {
		return nil
	}
	observations := phaseOutputObservations(store, run, phaseDef, deps)
	if len(observations) == 0 {
		return nil
	}
	found := make([]string, 0, len(observations))
	missing := make([]string, 0, len(observations))
	for _, observation := range observations {
		if observation.Found {
			found = append(found, observation.Name)
			continue
		}
		missing = append(missing, observation.Name)
	}
	if len(missing) == 0 {
		return nil
	}
	return &deterministicPhaseCompletionCheck{
		FoundOutputs:   found,
		MissingOutputs: missing,
		Detail:         fmt.Sprintf("phase %q is missing declared outputs: %s", phaseDef.Name, strings.Join(missing, ", ")),
		Prompt:         deterministicPhaseCompletionRetryPrompt(run, phaseDef, missing, found),
	}
}

func deterministicPhaseCompletionRetryPrompt(run *schema.RunRecord, phaseDef schema.Phase, missingOutputs, foundOutputs []string) string {
	var b strings.Builder
	b.WriteString("## Deterministic Completion Check\n\n")
	b.WriteString("orxtr could not verify that the phase produced every declared output.\n")
	if len(missingOutputs) > 0 {
		b.WriteString("\n### Missing Outputs\n")
		for _, name := range missingOutputs {
			b.WriteString("- ")
			b.WriteString(name)
			b.WriteByte('\n')
		}
	}
	if len(foundOutputs) > 0 {
		b.WriteString("\n### Outputs Already Observed\n")
		for _, name := range foundOutputs {
			b.WriteString("- ")
			b.WriteString(name)
			b.WriteByte('\n')
		}
	}
	if phaseDef.Mode == schema.ModeInspect {
		b.WriteString("\nReturn the missing outputs in the final structured result artifacts map before setting task_state=done.\n")
	} else {
		if len(missingOutputs) == 0 || run == nil || strings.TrimSpace(run.WorkspaceRoot) == "" || strings.TrimSpace(run.MissionRunID) == "" {
			b.WriteString("\nWrite the missing outputs under the current mission runtime artifacts directory before setting task_state=done.\n")
			return b.String()
		}
		b.WriteString("\nWrite the missing outputs to these exact paths before setting task_state=done:\n")
		for _, name := range missingOutputs {
			path := missionpkg.WorkspaceMissionArtifactPath(run.WorkspaceRoot, run.MissionRunID, name)
			b.WriteString("- `")
			b.WriteString(path)
			b.WriteString("`\n")
		}
	}
	return b.String()
}

func markRunForDeterministicCompletionBlocker(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, check *deterministicPhaseCompletionCheck, nowFn func() time.Time) error {
	if store == nil || run == nil || check == nil {
		return nil
	}
	taskState := schema.TaskRetryable
	if len(check.FoundOutputs) > 0 || runHasObservedWorkProduct(run) {
		taskState = schema.TaskPartial
	}
	if run.TaskState == taskState && run.ErrorCode == errs.CodeResultInvalid && run.ErrorMessage == check.Detail {
		return nil
	}
	run.TaskState = taskState
	run.ErrorCode = errs.CodeResultInvalid
	run.ErrorMessage = check.Detail
	if nowFn != nil {
		run.UpdatedAt = schema.NowRFC3339(nowFn())
	}
	return store.UpsertRun(ctx, run)
}

func runHasObservedWorkProduct(run *schema.RunRecord) bool {
	if run == nil {
		return false
	}
	if len(run.ModifiedByRun) > 0 {
		return true
	}
	return len(run.ChangedPaths) > 0
}

func retryPhaseCompletion(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, currentRun *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time, reasonLabel string, prompt string) (*schema.RunRecord, bool, error) {
	prepared, err := preparePhaseContinuationRetry(ctx, store, missionRun, currentRun, phaseIndex, cfg, workspace, deps, nowFn, reasonLabel, schema.AutoIterationMechanismProviderContinuation, prompt)
	if err != nil {
		return nil, false, err
	}
	if prepared.NextRun == nil {
		missionRun.Phases[phaseIndex].RunID = currentRun.RunID
		_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusFailed, schema.MissionRunPausedFailure, prepared.PauseMessage, deps, nowFn)
		return currentRun, true, err
	}
	warnLines(prepared.WarningLines, deps.Warn)
	finalRun, err := executePhaseRunChain(ctx, store, prepared.NextRun, missionRun, m, phaseDef, phaseIndex, cfg, workspace, deps)
	if err != nil {
		return nil, false, err
	}
	if missionRun.Status == schema.MissionRunPausedCheckpoint || missionRun.Status == schema.MissionRunPausedDrift {
		return finalRun, true, nil
	}
	return finalRun, false, nil
}

type reviewFindingsRoute struct {
	ReviewLike         bool
	HasNextPhase       bool
	HasForbiddenPolicy bool
	AutoAdvance        bool
	CurrentPhase       string
	NextPhase          string
	RoutedOutputs      []string
	Reason             string
}

type phaseCompletionRoutingPolicy struct {
	Enabled          bool
	Action           string
	HasTarget        bool
	CurrentPhase     string
	TargetPhase      string
	TargetPhaseIndex int
	Reason           string
}

type phaseCompletionRoutingDisposition struct {
	Active           bool
	Action           string
	Source           string
	TargetPhase      string
	TargetPhaseIndex int
	Justification    string
	Detail           string
	Feedback         string
	Verdict          phaseCompletionVerdictSignal
}

type phaseCompletionVerdictSignal struct {
	Observed bool
	Active   bool
	Source   string
	Status   string
	Summary  string
	Legacy   bool
}

type reviewFindingsDisposition struct {
	Active        bool
	AutoAdvance   bool
	Justification string
	Detail        string
}

type qualityGateRecoveryRoute struct {
	HasNextPhase       bool
	HasForbiddenPolicy bool
	AutoRecover        bool
	CurrentPhase       string
	NextPhase          string
	Reason             string
}

type qualityGateRecoveryDisposition struct {
	Active        bool
	AutoRecover   bool
	Justification string
	Detail        string
	Feedback      string
}

func phaseCompletionRoutingPolicyForPhase(m *schema.Mission, phaseDef schema.Phase, phaseIndex int) phaseCompletionRoutingPolicy {
	policy := phaseCompletionRoutingPolicy{
		CurrentPhase:     strings.TrimSpace(phaseDef.Name),
		TargetPhaseIndex: -1,
	}
	policy.Action = strings.TrimSpace(phaseDef.OnInsufficient)
	if policy.Action == "" {
		return policy
	}
	policy.Enabled = true
	if policy.Action != schema.PhaseOnInsufficientRework {
		return policy
	}
	targetName := strings.TrimSpace(phaseDef.ReworkTarget)
	if targetName == "" {
		policy.Reason = "rework target is not configured"
		return policy
	}
	if m == nil {
		policy.Reason = "mission definition is unavailable"
		return policy
	}
	for i := range m.Phases {
		name := strings.TrimSpace(m.Phases[i].Name)
		if name != targetName {
			continue
		}
		policy.HasTarget = true
		policy.TargetPhase = name
		policy.TargetPhaseIndex = i
		if i >= phaseIndex {
			policy.Reason = fmt.Sprintf("rework target %q must precede phase %q", targetName, policy.CurrentPhase)
			return policy
		}
		return policy
	}
	policy.Reason = fmt.Sprintf("rework target %q does not exist", targetName)
	return policy
}

func phaseCompletionRoutingDispositionForPhase(result *evaluator.PhaseCompletionResult, policy phaseCompletionRoutingPolicy, verdict phaseCompletionVerdictSignal) phaseCompletionRoutingDisposition {
	if !policy.Enabled {
		return phaseCompletionRoutingDisposition{}
	}
	if result != nil {
		for _, missing := range result.OutputVerification.Missing {
			if missing.Critical {
				return phaseCompletionRoutingDisposition{}
			}
		}
	}
	if policy.Action == schema.PhaseOnInsufficientRework && (!policy.HasTarget || policy.TargetPhaseIndex < 0) {
		return phaseCompletionRoutingDisposition{}
	}
	providerTriggered := verdict.Active
	evaluatorTriggered := phaseCompletionEvaluatorInsufficient(result)
	if !providerTriggered && !evaluatorTriggered {
		return phaseCompletionRoutingDisposition{}
	}
	// When the provider explicitly returned a sufficient verdict, the evaluator
	// alone cannot override it into a rework — the provider has direct knowledge
	// of its own output quality that the evaluator is second-guessing.
	if verdict.Observed && !verdict.Active && evaluatorTriggered && !providerTriggered {
		return phaseCompletionRoutingDisposition{}
	}
	source := schema.PhaseRoutingSourceEvaluator
	switch {
	case providerTriggered && evaluatorTriggered:
		source = schema.PhaseRoutingSourceCombined
	case providerTriggered:
		source = schema.PhaseRoutingSourceProviderVerdict
	}
	justification := pickFirstNonEmpty(
		recommendationText(result),
		verdict.Summary,
		fmt.Sprintf("phase %q reported an insufficient result", policy.CurrentPhase),
	)
	return phaseCompletionRoutingDisposition{
		Active:           true,
		Action:           policy.Action,
		Source:           source,
		TargetPhase:      policy.TargetPhase,
		TargetPhaseIndex: policy.TargetPhaseIndex,
		Justification:    justification,
		Detail:           phaseCompletionRoutingDetail(policy),
		Feedback:         phaseCompletionRoutingPrompt(result, policy),
		Verdict:          verdict,
	}
}

func phaseCompletionExplicitInsufficientVerdict(store *storepkg.Store, run *schema.RunRecord, phaseDef schema.Phase, deps ExecutorDeps) phaseCompletionVerdictSignal {
	if run != nil && run.Result != nil && len(run.Result.ArtifactVerdicts) > 0 {
		var firstObserved phaseCompletionVerdictSignal
		for _, name := range phaseDef.Outputs {
			name = strings.TrimSpace(name)
			verdict, ok := run.Result.ArtifactVerdicts[name]
			if !ok {
				continue
			}
			signal := artifactVerdictSignal(name, verdict, false)
			if signal.Active {
				return signal
			}
			if !firstObserved.Observed {
				firstObserved = signal
			}
		}
		names := make([]string, 0, len(run.Result.ArtifactVerdicts))
		for name := range run.Result.ArtifactVerdicts {
			names = append(names, name)
		}
		sort.Strings(names)
		if len(names) > 0 {
			for _, name := range names {
				signal := artifactVerdictSignal(name, run.Result.ArtifactVerdicts[name], false)
				if signal.Active {
					return signal
				}
				if !firstObserved.Observed {
					firstObserved = signal
				}
			}
		}
		if firstObserved.Observed {
			return firstObserved
		}
	}
	return phaseCompletionVerdictSignal{}
}

func artifactVerdictSignal(source string, verdict schema.ArtifactVerdict, legacy bool) phaseCompletionVerdictSignal {
	status := strings.TrimSpace(verdict.Status)
	active := status == schema.ArtifactVerdictInsufficient || status == schema.ArtifactVerdictBlocked
	return phaseCompletionVerdictSignal{
		Observed: true,
		Active:   active,
		Source:   strings.TrimSpace(source),
		Status:   status,
		Summary:  strings.TrimSpace(verdict.Summary),
		Legacy:   legacy,
	}
}

func appendPhaseCompletionRoutingDecision(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps, nowFn func() time.Time, assessment *phaseCompletionAssessment, disposition phaseCompletionRoutingDisposition) {
	if deps.AppendDecision == nil || run == nil || !disposition.Active {
		return
	}
	var proceed *bool
	confidence := 0.0
	recommendation := ""
	evaluatorModel := ""
	latencyMS := 0
	inputTokens := 0
	outputTokens := 0
	if assessment != nil && assessment.Result != nil {
		proceed = &assessment.Result.Proceed
		confidence = assessment.Result.Confidence
		recommendation = assessment.Result.Recommendation
		evaluatorModel = assessment.AssessmentMeta.Model
		latencyMS = int(assessment.AssessmentMeta.Latency / time.Millisecond)
		inputTokens = assessment.AssessmentMeta.InputTokens
		outputTokens = assessment.AssessmentMeta.OutputTokens
	}
	payload, _ := json.Marshal(map[string]any{
		"action":                    disposition.Action,
		"source":                    disposition.Source,
		"justification":             disposition.Justification,
		"detail":                    disposition.Detail,
		"evaluator_model":           evaluatorModel,
		"evaluator_proceed":         proceed,
		"evaluator_confidence":      confidence,
		"recommendation":            recommendation,
		"target_phase":              disposition.TargetPhase,
		"target_phase_index":        disposition.TargetPhaseIndex,
		"feedback":                  disposition.Feedback,
		"rework_prompt":             disposition.Feedback,
		"provider_verdict_artifact": disposition.Verdict.Source,
		"provider_verdict_status":   disposition.Verdict.Status,
	})
	_ = deps.AppendDecision(store, run, schema.SupervisoryDecision{
		TS:             schema.NowRFC3339(nowFn()),
		RunID:          run.RunID,
		Type:           "phase_completion_routing",
		Response:       phaseCompletionRoutingResponse(disposition.Action),
		Justification:  disposition.Justification,
		PolicyRef:      "phase.on_insufficient",
		Detail:         disposition.Detail,
		EvaluatorModel: evaluatorModel,
		LatencyMS:      latencyMS,
		InputTokens:    inputTokens,
		OutputTokens:   outputTokens,
		Confidence:     confidence,
		Assessment:     payload,
	})
}

func phaseCompletionRoutingResponse(action string) string {
	if strings.TrimSpace(action) == schema.PhaseOnInsufficientRework {
		return "auto_rework"
	}
	return strings.TrimSpace(action)
}

func phaseCompletionRoutingDetail(policy phaseCompletionRoutingPolicy) string {
	switch strings.TrimSpace(policy.Action) {
	case schema.PhaseOnInsufficientAccept:
		return fmt.Sprintf("accepted insufficient outcome for phase %q and continued with warning", policy.CurrentPhase)
	case schema.PhaseOnInsufficientDiscard:
		return fmt.Sprintf("discarded mission continuation because phase %q reported an insufficient outcome", policy.CurrentPhase)
	case schema.PhaseOnInsufficientStop:
		return fmt.Sprintf("stopped mission because phase %q reported an insufficient outcome", policy.CurrentPhase)
	default:
		if strings.TrimSpace(policy.TargetPhase) == "" {
			return "auto-routed phase completion back to a previous phase"
		}
		return fmt.Sprintf("auto-routed phase %q back to phase %q", policy.CurrentPhase, policy.TargetPhase)
	}
}

func phaseCompletionRoutingPrompt(result *evaluator.PhaseCompletionResult, policy phaseCompletionRoutingPolicy) string {
	if strings.TrimSpace(policy.Action) != schema.PhaseOnInsufficientRework {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Check Rework Guidance\n\n")
	if strings.TrimSpace(policy.CurrentPhase) != "" {
		b.WriteString("The completion evaluator found that phase `")
		b.WriteString(policy.CurrentPhase)
		b.WriteString("` is not yet sufficient.\n")
	} else {
		b.WriteString("The completion evaluator found that this phase sequence is not yet sufficient.\n")
	}
	if rec := recommendationText(result); rec != "" {
		b.WriteString("\n### Assessment\n")
		b.WriteString(rec)
		b.WriteString("\n")
	}
	if result != nil && len(result.CriteriaAssessment) > 0 {
		missing := false
		for _, criterion := range result.CriteriaAssessment {
			if criterion.Met {
				continue
			}
			if !missing {
				b.WriteString("\n### Unmet Criteria\n")
				missing = true
			}
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(criterion.Criterion))
			if evidence := strings.TrimSpace(criterion.Evidence); evidence != "" {
				b.WriteString(": ")
				b.WriteString(evidence)
			}
			b.WriteByte('\n')
		}
	}
	if result != nil && len(result.Quality.Concerns) > 0 {
		b.WriteString("\n### Blocking Gaps\n")
		for _, concern := range result.Quality.Concerns {
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(concern))
			b.WriteByte('\n')
		}
	}
	b.WriteString("\nAddress the missing implementation work and required tests, but do not redo parts that are already sufficient.\n")
	return b.String()
}

func recommendationText(result *evaluator.PhaseCompletionResult) string {
	if result == nil {
		return ""
	}
	return strings.TrimSpace(result.Recommendation)
}

func projectPhaseRoutingOutcome(missionRun *schema.MissionRun, phaseIndex int, disposition phaseCompletionRoutingDisposition) {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) || !disposition.Active {
		return
	}
	outcome := &schema.PhaseRoutingOutcome{
		Source:                  disposition.Source,
		Action:                  disposition.Action,
		TargetPhase:             disposition.TargetPhase,
		Justification:           disposition.Justification,
		Detail:                  disposition.Detail,
		ProviderVerdictArtifact: disposition.Verdict.Source,
		ProviderVerdictStatus:   disposition.Verdict.Status,
	}
	if disposition.TargetPhaseIndex >= 0 {
		targetIndex := disposition.TargetPhaseIndex
		outcome.TargetPhaseIndex = &targetIndex
	}
	missionRun.Phases[phaseIndex].RoutingOutcome = outcome
}

func phaseCompletionEvaluatorInsufficient(result *evaluator.PhaseCompletionResult) bool {
	if result == nil || result.Proceed {
		return false
	}
	if result.Confidence < phaseCompletionConfidenceThreshold {
		return false
	}
	return strings.TrimSpace(result.Quality.Rating) == "insufficient"
}

func reviewFindingsRouteForPhase(m *schema.Mission, phaseDef schema.Phase, phaseIndex int) reviewFindingsRoute {
	currentPhase := phaseDef
	route := reviewFindingsRoute{
		ReviewLike:   phaseLooksLikeReview(currentPhase),
		CurrentPhase: strings.TrimSpace(phaseDef.Name),
	}
	if !route.ReviewLike {
		return route
	}
	outputs := trimmedNonEmptyStrings(phaseDef.Outputs)
	if len(outputs) == 0 {
		route.Reason = "review phase does not declare reusable outputs"
		return route
	}
	if m == nil || phaseIndex+1 >= len(m.Phases) {
		route.Reason = "review findings have no downstream fix phase"
		return route
	}
	route.HasForbiddenPolicy = len(m.ForbiddenActions) > 0
	next := m.Phases[phaseIndex+1]
	route.HasNextPhase = true
	route.NextPhase = strings.TrimSpace(next.Name)
	nextResolved := next
	nextMode := strings.TrimSpace(next.Mode)
	if nextMode != schema.ModeMutate {
		route.Reason = fmt.Sprintf("next phase %q is not a mutate phase", route.NextPhase)
		return route
	}
	if !phaseLooksLikeFix(nextResolved) {
		route.Reason = fmt.Sprintf("next phase %q is not an obvious fix phase", route.NextPhase)
		return route
	}
	shared := intersectTrimmed(outputs, next.Inputs)
	if len(shared) == 0 {
		route.Reason = fmt.Sprintf("next phase %q does not explicitly consume review outputs", route.NextPhase)
		return route
	}
	route.AutoAdvance = true
	route.RoutedOutputs = shared
	return route
}

func reviewFindingsDispositionForPhase(result *evaluator.PhaseCompletionResult, route reviewFindingsRoute) reviewFindingsDisposition {
	if result == nil || !route.ReviewLike || result.Proceed {
		return reviewFindingsDisposition{}
	}
	if !route.HasNextPhase {
		return reviewFindingsDisposition{}
	}
	if qualityGateHasBlockingViolation(result.ForbiddenCheck.Violations, route.HasForbiddenPolicy) {
		return reviewFindingsDisposition{}
	}
	for _, missing := range result.OutputVerification.Missing {
		if missing.Critical {
			return reviewFindingsDisposition{}
		}
	}
	if result.Confidence < phaseCompletionConfidenceThreshold {
		return reviewFindingsDisposition{
			Active:        true,
			AutoAdvance:   false,
			Justification: pickNonEmpty(result.Recommendation, "review findings are low confidence"),
			Detail:        pickNonEmpty(route.Reason, "review findings are low confidence and require human routing"),
		}
	}
	if route.AutoAdvance {
		return reviewFindingsDisposition{
			Active:        true,
			AutoAdvance:   true,
			Justification: pickNonEmpty(result.Recommendation, "review findings are ready for the next fix phase"),
			Detail:        reviewFindingsAutoAdvanceDetail(route),
		}
	}
	return reviewFindingsDisposition{
		Active:        true,
		AutoAdvance:   false,
		Justification: pickNonEmpty(result.Recommendation, "review findings require routing"),
		Detail:        pickNonEmpty(route.Reason, "review findings require operator routing"),
	}
}

func appendReviewFindingsRoutingDecision(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps, nowFn func() time.Time, assessment *phaseCompletionAssessment, disposition reviewFindingsDisposition) {
	if deps.AppendDecision == nil || run == nil || assessment == nil || assessment.Result == nil {
		return
	}
	response := "manual_routing_required"
	if disposition.AutoAdvance {
		response = "auto_advance"
	}
	payload, _ := json.Marshal(map[string]any{
		"proceed":         assessment.Result.Proceed,
		"confidence":      assessment.Result.Confidence,
		"justification":   disposition.Justification,
		"detail":          disposition.Detail,
		"evaluator_model": assessment.AssessmentMeta.Model,
		"recommendation":  assessment.Result.Recommendation,
	})
	_ = deps.AppendDecision(store, run, schema.SupervisoryDecision{
		TS:             schema.NowRFC3339(nowFn()),
		RunID:          run.RunID,
		Type:           "review_findings_routing",
		Response:       response,
		Justification:  disposition.Justification,
		PolicyRef:      "phase.review_findings_routing",
		Detail:         disposition.Detail,
		EvaluatorModel: assessment.AssessmentMeta.Model,
		LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
		InputTokens:    assessment.AssessmentMeta.InputTokens,
		OutputTokens:   assessment.AssessmentMeta.OutputTokens,
		Confidence:     assessment.Result.Confidence,
		Assessment:     payload,
	})
}

func reviewFindingsAutoAdvanceDetail(route reviewFindingsRoute) string {
	if strings.TrimSpace(route.NextPhase) == "" {
		return "auto-advanced review findings into the next mutate phase"
	}
	if len(route.RoutedOutputs) == 0 {
		return fmt.Sprintf("auto-advanced review findings into phase %q", route.NextPhase)
	}
	return fmt.Sprintf("auto-advanced review findings into phase %q using %s", route.NextPhase, strings.Join(route.RoutedOutputs, ", "))
}

func qualityGateRecoveryRouteForPhase(m *schema.Mission, phaseDef schema.Phase, phaseIndex int) qualityGateRecoveryRoute {
	route := qualityGateRecoveryRoute{CurrentPhase: strings.TrimSpace(phaseDef.Name)}
	if m == nil || phaseIndex+1 >= len(m.Phases) {
		route.Reason = "quality gate denial has no downstream fix phase"
		return route
	}
	route.HasForbiddenPolicy = len(m.ForbiddenActions) > 0
	next := m.Phases[phaseIndex+1]
	route.HasNextPhase = true
	route.NextPhase = strings.TrimSpace(next.Name)
	nextResolved := next
	nextMode := strings.TrimSpace(next.Mode)
	if nextMode != schema.ModeMutate {
		route.Reason = fmt.Sprintf("next phase %q is not a mutate phase", route.NextPhase)
		return route
	}
	if !phaseLooksLikeFix(nextResolved) {
		route.Reason = fmt.Sprintf("next phase %q is not an obvious fix phase", route.NextPhase)
		return route
	}
	route.AutoRecover = true
	return route
}

func qualityGateRecoveryDispositionForPhase(result *evaluator.PhaseCompletionResult, route qualityGateRecoveryRoute) qualityGateRecoveryDisposition {
	if result == nil || result.Proceed || !route.HasNextPhase || !route.AutoRecover {
		return qualityGateRecoveryDisposition{}
	}
	if result.Confidence < phaseCompletionConfidenceThreshold {
		return qualityGateRecoveryDisposition{}
	}
	if qualityGateHasBlockingViolation(result.ForbiddenCheck.Violations, route.HasForbiddenPolicy) {
		return qualityGateRecoveryDisposition{}
	}
	return qualityGateRecoveryDisposition{
		Active:        true,
		AutoRecover:   true,
		Justification: pickNonEmpty(result.Recommendation, "quality gate routed the phase into the next fix phase"),
		Detail:        qualityGateAutoRecoverDetail(route),
		Feedback:      qualityGateRecoveryFeedback(result, route),
	}
}

func qualityGateHasBlockingViolation(violations []evaluator.ConstraintViolation, hasForbiddenPolicy bool) bool {
	if !hasForbiddenPolicy {
		return false
	}
	for _, violation := range violations {
		if violation.Severity == evaluator.ViolationSeverityDefinite {
			return true
		}
	}
	return false
}

func qualityGateAutoRecoverDetail(route qualityGateRecoveryRoute) string {
	if strings.TrimSpace(route.NextPhase) == "" {
		return "auto-recovered into the next fix phase"
	}
	return fmt.Sprintf("auto-recovered into phase %q using evaluator guidance", route.NextPhase)
}

func qualityGateRecoveryFeedback(result *evaluator.PhaseCompletionResult, route qualityGateRecoveryRoute) string {
	if result == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("The previous phase did not pass the review boundary. Treat the following as supervisory recovery guidance and address it before considering the original phase complete.\n")
	if strings.TrimSpace(route.NextPhase) != "" {
		fmt.Fprintf(&b, "orxtr routed this recovery into phase %q automatically.\n", route.NextPhase)
	}
	if recommendation := strings.TrimSpace(result.Recommendation); recommendation != "" {
		b.WriteString("\nPrimary recommendation:\n")
		b.WriteString("- ")
		b.WriteString(recommendation)
		b.WriteByte('\n')
	}
	unmetCriteria := make([]string, 0, len(result.CriteriaAssessment))
	for _, criterion := range result.CriteriaAssessment {
		if criterion.Met {
			continue
		}
		line := strings.TrimSpace(criterion.Criterion)
		if evidence := strings.TrimSpace(criterion.Evidence); evidence != "" {
			line = line + ": " + evidence
		}
		if line != "" {
			unmetCriteria = append(unmetCriteria, line)
		}
	}
	if len(unmetCriteria) > 0 {
		b.WriteString("\nUnmet review criteria:\n")
		for _, line := range unmetCriteria {
			b.WriteString("- ")
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	if len(result.OutputVerification.Missing) > 0 {
		b.WriteString("\nMissing or incomplete outputs:\n")
		for _, missing := range result.OutputVerification.Missing {
			line := strings.TrimSpace(missing.Output)
			if reason := strings.TrimSpace(missing.Reason); reason != "" {
				line = line + ": " + reason
			}
			if line == "" {
				continue
			}
			b.WriteString("- ")
			b.WriteString(line)
			if missing.Critical {
				b.WriteString(" (critical)")
			}
			b.WriteByte('\n')
		}
	}
	if len(result.ForbiddenCheck.Violations) > 0 {
		b.WriteString("\nConstraint concerns to inspect carefully:\n")
		for _, violation := range result.ForbiddenCheck.Violations {
			line := strings.TrimSpace(violation.Constraint)
			if evidence := strings.TrimSpace(violation.Evidence); evidence != "" {
				line = line + ": " + evidence
			}
			if line == "" {
				continue
			}
			b.WriteString("- ")
			b.WriteString(line)
			if severity := strings.TrimSpace(violation.Severity); severity != "" {
				b.WriteString(" (")
				b.WriteString(severity)
				b.WriteString(")")
			}
			b.WriteByte('\n')
		}
	}
	if len(result.Quality.Concerns) > 0 {
		b.WriteString("\nQuality concerns:\n")
		for _, concern := range result.Quality.Concerns {
			concern = strings.TrimSpace(concern)
			if concern == "" {
				continue
			}
			b.WriteString("- ")
			b.WriteString(concern)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
}

func phaseLooksLikeReview(phase schema.Phase) bool {
	if strings.TrimSpace(phase.Mode) != schema.ModeInspect {
		return false
	}
	return phaseHasKeyword(phase, []string{"review", "inspect", "audit", "critique", "verify", "validation", "qa", "check"})
}

func phaseLooksLikeFix(phase schema.Phase) bool {
	if strings.TrimSpace(phase.Mode) != schema.ModeMutate {
		return false
	}
	return phaseHasKeyword(phase, []string{"fix", "address", "resolve", "repair", "remediate", "correct", "patch", "cleanup", "followup"})
}

func phaseHasKeyword(phase schema.Phase, keywords []string) bool {
	tokens := tokenizePhaseText(strings.TrimSpace(phase.Name) + " " + strings.TrimSpace(phase.Prompt))
	if len(tokens) == 0 {
		return false
	}
	for _, token := range tokens {
		for _, keyword := range keywords {
			if token == keyword {
				return true
			}
		}
	}
	return false
}

func tokenizePhaseText(text string) []string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return nil
	}
	var (
		tokens  []string
		current strings.Builder
	)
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

func trimmedNonEmptyStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}

func intersectTrimmed(left []string, right []string) []string {
	if len(left) == 0 || len(right) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(right))
	for _, value := range right {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		allowed[value] = struct{}{}
	}
	if len(allowed) == 0 {
		return nil
	}
	var out []string
	seen := map[string]struct{}{}
	for _, value := range left {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := allowed[value]; !ok {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func effectiveMissionEvaluatorConfig(cfg schema.Config, m *schema.Mission, providerHint string) schema.Config {
	effective := cfg
	if m == nil {
		return effective
	}
	effective.Evaluator = configx.ResolveMissionEvaluator(cfg, m.Evaluator, configx.RunProviderHint(providerHint)).Config
	return effective
}

func pickNonEmpty(primary string, fallback string) string {
	primary = strings.TrimSpace(primary)
	if primary != "" {
		return primary
	}
	return strings.TrimSpace(fallback)
}

func pickFirstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
