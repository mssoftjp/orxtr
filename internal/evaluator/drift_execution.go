package evaluator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type DriftEvaluationInput struct {
	MissionRunID string
	SourceRunID  string
	Mission      *schema.Mission
	Phase        schema.Phase
	PhaseIndex   int
	PhaseRun     *schema.RunRecord
	Policy       *schema.DriftPolicy
	Workspace    schema.WorkspaceInfo
}

type DriftEvaluationCallResult struct {
	Result   *schema.DriftResult
	Meta     EvalMeta
	Run      *schema.RunRecord
	Warnings []string
}

type DriftExecutionInput struct {
	Prompt              string
	ProviderName        string
	Model               string
	ContextMode         string
	AllowOutsideGit     bool
	Workspace           schema.WorkspaceInfo
	MissionRunID        string
	PhaseIndex          int
	PhaseName           string
	RuleSet             string
	MissionPath         string
	SourceWorkspaceRoot string
	CandidateBranch     string
	TargetBranch        string
	SourceRunID         string
}

type DriftRuntime interface {
	ChangedPathsInPhase(context.Context, *schema.RunRecord) ([]string, error)
	GitDiff(context.Context, string) string
	PrepareDriftRun(context.Context, DriftExecutionInput) (*schema.RunRecord, []string, error)
	ExecutePreparedRun(context.Context, *schema.RunRecord) (*schema.RunRecord, error)
	RawResultTexts(*schema.RunRecord) []string
}

func (e *Evaluator) DriftEvaluation(ctx context.Context, input DriftEvaluationInput) (*DriftEvaluationCallResult, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if input.Policy == nil || !mission.DriftUsesEvaluator(input.Policy) {
		return nil, &UnavailableError{Reason: "drift_disabled"}
	}
	if e.driftRuntime == nil {
		return nil, evaluatorInternalError("missing drift runtime", nil)
	}
	if input.PhaseRun == nil {
		return nil, evaluatorInternalError("missing drift source run", nil)
	}

	evaluatorProvider := mission.ResolveDriftEvaluatorProvider(input.Policy, input.PhaseRun.Provider)
	if evaluatorProvider == "" {
		return nil, evaluatorConfigError("drift policy does not resolve an evaluator provider", nil)
	}
	if !supportsEvaluatorProvider(evaluatorProvider) {
		return nil, &UnavailableError{Reason: "unsupported_provider"}
	}

	model := strings.TrimSpace(input.Policy.EvaluatorModel)
	if model == "" {
		model = strings.TrimSpace(providerModel(e.cfg, evaluatorProvider))
	}

	changedPaths, err := e.driftRuntime.ChangedPathsInPhase(ctx, input.PhaseRun)
	if err != nil {
		return nil, err
	}
	prompt := BuildDriftEvaluationPrompt(buildDriftPromptInput(input, changedPaths, e.driftRuntime.GitDiff(ctx, input.Workspace.WorkspaceRoot)))

	result := &DriftEvaluationCallResult{}
	run, warnings, err := e.driftRuntime.PrepareDriftRun(ctx, DriftExecutionInput{
		Prompt:              prompt,
		ProviderName:        evaluatorProvider,
		Model:               model,
		ContextMode:         e.cfg.ContextMode,
		AllowOutsideGit:     allowOutsideGit(e.cfg),
		Workspace:           input.Workspace,
		MissionRunID:        pickString(strings.TrimSpace(input.MissionRunID), strings.TrimSpace(input.PhaseRun.MissionRunID)),
		PhaseIndex:          input.PhaseIndex,
		PhaseName:           strings.TrimSpace(input.Phase.Name),
		RuleSet:             strings.TrimSpace(input.PhaseRun.RuleSet),
		MissionPath:         strings.TrimSpace(input.PhaseRun.MissionPath),
		SourceWorkspaceRoot: strings.TrimSpace(input.PhaseRun.SourceWorkspaceRoot),
		CandidateBranch:     strings.TrimSpace(input.PhaseRun.CandidateBranch),
		TargetBranch:        strings.TrimSpace(input.PhaseRun.TargetBranch),
		SourceRunID:         pickString(strings.TrimSpace(input.SourceRunID), strings.TrimSpace(input.PhaseRun.RunID)),
	})
	result.Warnings = append([]string(nil), warnings...)
	if err != nil {
		return result, err
	}

	finalRun, execErr := e.driftRuntime.ExecutePreparedRun(ctx, run)
	switch {
	case finalRun != nil:
		result.Run = finalRun
	case run != nil:
		result.Run = run
	}
	if result.Run != nil {
		result.Meta = driftEvaluationMeta(result.Run)
	}
	if execErr != nil {
		return result, execErr
	}
	if result.Run == nil {
		return result, evaluatorInternalError("drift evaluator did not produce a run", nil)
	}
	if !live.IsDone(result.Run) {
		return result, fmt.Errorf("drift evaluator run %s ended in %s / %s", result.Run.RunID, result.Run.RuntimeState, result.Run.TaskState)
	}

	parsed, err := parsePersistedDriftEvaluationResult(result.Run, e.driftRuntime.RawResultTexts(result.Run))
	if err != nil {
		return result, err
	}
	result.Result = parsed
	return result, nil
}

func buildDriftPromptInput(input DriftEvaluationInput, changedPaths []string, gitDiff string) DriftPromptInput {
	promptInput := DriftPromptInput{
		PhaseName:      input.Phase.Name,
		PhasePrompt:    input.Phase.Prompt,
		ChangedPaths:   append([]string(nil), changedPaths...),
		GitDiff:        gitDiff,
		CustomCriteria: nil,
	}
	if input.Mission != nil {
		promptInput.MissionGoal = input.Mission.Goal
		promptInput.MissionTasks = append([]string(nil), input.Mission.Tasks...)
		promptInput.DoneCriteria = append([]string(nil), input.Mission.DoneCriteria...)
		promptInput.ForbiddenActions = append([]string(nil), input.Mission.ForbiddenActions...)
	}
	if input.Policy != nil {
		promptInput.CustomCriteria = append([]string(nil), input.Policy.CustomCriteria...)
	}
	if input.PhaseRun != nil && input.PhaseRun.Result != nil {
		promptInput.SummaryMD = input.PhaseRun.Result.SummaryMD
		promptInput.NextAction = input.PhaseRun.Result.NextAction
	}
	return promptInput
}

func parsePersistedDriftEvaluationResult(run *schema.RunRecord, rawTexts []string) (*schema.DriftResult, error) {
	if run == nil {
		return nil, fmt.Errorf("drift evaluator did not produce a result")
	}
	primary := ""
	primarySource := "primary"
	artifactFallback := ""
	fallback := ""
	if run.Result != nil {
		primary = strings.TrimSpace(run.Result.EvaluatorPayload)
		if primary != "" {
			primarySource = payloadSourceProviderEvaluator
		}
		if run.Result.Artifacts != nil {
			if artifact := strings.TrimSpace(run.Result.Artifacts[driftEvaluationArtifactName]); artifact != "" {
				artifactFallback = artifact
			}
		}
		fallback = run.Result.SummaryMD
	}
	extras := []string(nil)
	if len(rawTexts) > 0 {
		extras = make([]string, 0, len(rawTexts))
		if primary == "" {
			primary = rawTexts[len(rawTexts)-1]
			primarySource = "raw_evaluator_text"
			for i := len(rawTexts) - 2; i >= 0; i-- {
				extras = append(extras, rawTexts[i])
			}
		} else {
			for i := len(rawTexts) - 1; i >= 0; i-- {
				extras = append(extras, rawTexts[i])
			}
		}
	}
	if primary != "" {
		fallback = ""
	}

	candidates := payloadCandidates(primary, primarySource, extras, payloadCandidate{
		Text: strings.TrimSpace(fallback),
	})
	if artifactFallback != "" {
		candidates = append(candidates, payloadCandidate{
			Text:   artifactFallback,
			Source: "result.artifacts[" + driftEvaluationArtifactName + "]",
		})
	}
	var validationErr error
	var primaryValidationErr error
	for _, candidate := range candidates {
		if primaryValidationErr != nil && !isPrimaryPayloadCandidate(candidate, primary, primarySource) {
			continue
		}
		result, err := ParseDriftEvaluationResult(candidate.Text)
		if err != nil {
			if primaryValidationErr == nil && isPrimaryPayloadCandidate(candidate, primary, primarySource) {
				primaryValidationErr = err
			}
			validationErr = err
			continue
		}
		return result, nil
	}
	if primaryValidationErr != nil {
		return nil, primaryValidationErr
	}
	if validationErr != nil {
		return nil, validationErr
	}
	return nil, fmt.Errorf("drift evaluator did not return valid drift JSON")
}

func driftEvaluationMeta(run *schema.RunRecord) EvalMeta {
	if run == nil {
		return EvalMeta{}
	}
	model := strings.TrimSpace(run.ObservedModel)
	if model == "" {
		model = strings.TrimSpace(run.Model)
	}
	latency := time.Duration(0)
	startedAt := strings.TrimSpace(run.StartedAt)
	endedAt := strings.TrimSpace(run.EndedAt)
	if startedAt != "" && endedAt != "" {
		started, startErr := time.Parse(time.RFC3339, startedAt)
		ended, endErr := time.Parse(time.RFC3339, endedAt)
		if startErr == nil && endErr == nil && !ended.Before(started) {
			latency = ended.Sub(started)
		}
	}
	return EvalMeta{
		Model:        model,
		Latency:      latency,
		InputTokens:  run.InputTokens,
		OutputTokens: run.OutputTokens,
	}
}

func pickString(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func allowOutsideGit(cfg schema.Config) bool {
	return cfg.ExecutionPolicy.AllowOutsideGit
}
