package phase

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/autoiteration"
	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/execution"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/missionrun"
	"github.com/mssoftjp/orxtr/internal/quota"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
	"github.com/mssoftjp/orxtr/internal/tokenbudget"
)

type ExecuteInput struct {
	Mission           *schema.Mission
	MissionPath       string
	MissionHash       string
	Label             string
	StartWarnings     []string
	Config            schema.Config
	Workspace         schema.WorkspaceInfo
	SourceWorkspace   schema.WorkspaceInfo
	MissionRunID      string
	IsolationMode     string
	TargetBranch      string
	CandidateBranch   string
	BaseHead          string
	PromotionStrategy string
}

type ResumeInput struct {
	MissionRun         *schema.MissionRun
	Mission            *schema.Mission
	Config             schema.Config
	Workspace          schema.WorkspaceInfo
	Feedback           string
	RetryCurrentPhase  bool
	UseDriftSuggestion bool
	IgnoreDrift        bool
}

type RunCompletedHook func(context.Context, *storepkg.Store, *schema.RunRecord) (bool, error)

type IntegratePhaseResult struct {
	Result   *schema.ProviderResult
	Decision *schema.SupervisoryDecision
}

type missionExecutionAdvance struct {
	Stop                 bool
	NextPhaseIndex       int
	ArtifactSources      map[string]string
	PhaseFeedback        string
	PendingAutoIteration *autoiteration.Event
}

type ExecutorDeps struct {
	PrepareRun              func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error)
	ExecuteRunChain         func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error)
	ExecuteRunChainWithHook func(context.Context, *storepkg.Store, *schema.RunRecord, RunCompletedHook) (*schema.RunRecord, error)
	PrepareContinueRun      func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, *schema.RunRecord, string) (*schema.RunRecord, []string, error)
	ExecuteIntegratePhase   func(context.Context, *storepkg.Store, ExecuteInput, *schema.MissionRun, schema.Phase, int, *schema.RunRecord) (*IntegratePhaseResult, error)
	AppendDecision          func(*storepkg.Store, *schema.RunRecord, schema.SupervisoryDecision) error
	NotifyCheckpoint        func(context.Context, *schema.MissionRun, schema.CheckpointRecord) error
	NotifyDrift             func(context.Context, *schema.MissionRun, schema.DriftRecord) error
	FetchQuotaSnapshots     func(context.Context, string) ([]schema.QuotaSnapshot, error)

	Now                         func() time.Time
	NewMissionRunID             func(time.Time) string
	ProviderModel               func(schema.Config, string) string
	ProviderEffort              func(schema.Config, string) string
	RunCommand                  func(context.Context, string, string) (string, int, error)
	RunVerificationGates        func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error)
	NewPhaseCompletionEvaluator func(schema.Config) (phaseCompletionAssessor, error)
	NewGateTriageEvaluator      func(schema.Config) (gateTriageAssessor, error)
	NewFailureTriageEvaluator   func(schema.Config) (failureTriageAssessor, error)
	GitDiff                     func(context.Context, string) (string, error)
	GitDiffStaged               func(context.Context, string) (string, error)
	MaterializeMissionReport    func(context.Context, *storepkg.Store, *schema.MissionRun) error
	Warn                        func(string)

	FileExists      func(string) bool
	ReadFile        func(string) ([]byte, error)
	EnsureDir       func(string, os.FileMode) error
	WriteFileAtomic func(string, []byte, os.FileMode) error
}

func ExecuteMission(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	if err := validateMissionExecution(store, input.Mission, deps, true); err != nil {
		return nil, err
	}
	missionRun, err := PrepareMissionRun(ctx, store, input, deps)
	if err != nil {
		return nil, err
	}
	if missionRun != nil && missionRun.Status != schema.MissionRunRunning {
		return missionRun, nil
	}
	return executeMissionPhases(ctx, store, input, deps, missionRun, 0, map[string]string{}, "", nil)
}

func PrepareMissionRun(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	if err := validateMissionPreparation(store, input.Mission, deps, true); err != nil {
		return nil, err
	}
	nowFn := executorNow(deps)
	now := nowFn()
	missionRunID := strings.TrimSpace(input.MissionRunID)
	if missionRunID == "" {
		missionRunID = deps.NewMissionRunID(now)
	}
	sourceWorkspace := input.SourceWorkspace
	if strings.TrimSpace(sourceWorkspace.WorkspaceRoot) == "" {
		sourceWorkspace = input.Workspace
	}
	isolationMode := strings.TrimSpace(input.IsolationMode)
	if isolationMode == "" {
		isolationMode = schema.IsolationInPlace
	}
	promotionStatus := ""
	if isolationMode == schema.IsolationWorktree {
		promotionStatus = schema.PromotionPending
	}
	savepointIdentity, err := mission.PreflightMissionSavepoints(ctx, input.Mission, input.Workspace, isolationMode, input.CandidateBranch)
	if err != nil {
		return nil, err
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           missionRunID,
		Label:                  strings.TrimSpace(input.Label),
		WorkspaceID:            input.Workspace.WorkspaceID,
		WorkspaceRoot:          input.Workspace.WorkspaceRoot,
		RepoID:                 input.Workspace.RepoID,
		SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
		ExecutionWorkspaceID:   input.Workspace.WorkspaceID,
		ExecutionWorkspaceRoot: input.Workspace.WorkspaceRoot,
		IsolationMode:          isolationMode,
		TargetBranch:           strings.TrimSpace(input.TargetBranch),
		CandidateBranch:        strings.TrimSpace(input.CandidateBranch),
		BaseHead:               strings.TrimSpace(input.BaseHead),
		PromotionStatus:        promotionStatus,
		PromotionStrategy:      strings.TrimSpace(input.PromotionStrategy),
		Warnings:               append([]string(nil), input.StartWarnings...),
		TokenBudgetTotal:       input.Mission.TokenBudgetTotal,
		SavepointIdentity:      savepointIdentity,
		MissionPath:            input.MissionPath,
		MissionHash:            input.MissionHash,
		CurrentPhase:           0,
		Status:                 schema.MissionRunRunning,
		CreatedAt:              schema.NowRFC3339(now),
		UpdatedAt:              schema.NowRFC3339(now),
		Phases:                 make([]schema.PhaseStatus, len(input.Mission.Phases)),
	}
	tokenbudget.InitializeMissionBudget(missionRun)
	autoiteration.Initialize(missionRun, input.Mission)
	for i, phaseDef := range input.Mission.Phases {
		providerName := strings.TrimSpace(execution.PickString(phaseDef.Provider, input.Config.DefaultProvider))
		if providerName == "" {
			providerName = schema.ProviderCodex
		}
		missionRun.Phases[i] = schema.PhaseStatus{
			Name:                phaseDef.Name,
			Status:              schema.PhaseStatusPending,
			MaxRuns:             mission.ResolvePhaseMaxRuns(phaseDef),
			ConfiguredEvaluator: phaseConfiguredEvaluatorSnapshot(input.Config, input.Mission, configx.PhaseProviderHint(providerName)),
			TokenBudgetTotal:    resolvedPhaseTokenBudget(input.Mission, phaseDef),
		}
		tokenbudget.InitializePhaseBudget(&missionRun.Phases[i])
	}
	if paused, err := maybePauseForQuotaAtPhaseStart(ctx, store, missionRun, input.Mission, input.Config, 0, deps, nowFn); err != nil {
		return nil, err
	} else if paused {
		missionRun.Status = schema.MissionRunPausedQuota
	}
	if _, err := mission.EnsureMissionRuntimeDir(input.Workspace.WorkspaceRoot, missionRun.MissionRunID, artifactDeps(deps)); err != nil {
		return nil, err
	}
	if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
		return nil, err
	}
	if err := writeMissionRunSnapshot(store, missionRun, input.Mission, deps); err != nil {
		return nil, err
	}
	if err := writeMissionRunArtifactManifest(store, missionRun, mission.NewArtifactManifest(missionRun.MissionRunID), deps); err != nil {
		return nil, err
	}
	return missionRun, nil
}

func applyPhaseRunSnapshot(missionRun *schema.MissionRun, phaseIndex int, run *schema.RunRecord) {
	if missionRun == nil || run == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return
	}
	phase := &missionRun.Phases[phaseIndex]
	if strings.TrimSpace(run.RunID) != "" {
		phase.RunID = run.RunID
	}
	phase.StartedAt = strings.TrimSpace(run.StartedAt)
	phase.EndedAt = strings.TrimSpace(run.EndedAt)
	phase.ErrorCode = strings.TrimSpace(run.ErrorCode)
	phase.ErrorMessage = strings.TrimSpace(run.ErrorMessage)
	phase.TaskState = strings.TrimSpace(run.TaskState)
	if live.IsDone(run) {
		phase.FailureSummary = ""
	} else {
		phase.FailureSummary = strings.TrimSpace(summarizeRunFailure(run))
	}
	phase.TurnCount = run.TurnCount
	phase.ChangedPaths = append([]string(nil), run.ChangedPaths...)
	if run.ExitCode != nil {
		exit := *run.ExitCode
		phase.ExitCode = &exit
	} else {
		phase.ExitCode = nil
	}
	if phase.StartedAt != "" && phase.EndedAt != "" {
		start, errStart := time.Parse(time.RFC3339, phase.StartedAt)
		end, errEnd := time.Parse(time.RFC3339, phase.EndedAt)
		if errStart == nil && errEnd == nil && !end.Before(start) {
			phase.DurationMS = int(end.Sub(start) / time.Millisecond)
		}
	}
}

func clearPhaseRunSnapshot(missionRun *schema.MissionRun, phaseIndex int, clearRunID bool) {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return
	}
	phase := &missionRun.Phases[phaseIndex]
	if clearRunID {
		phase.RunID = ""
	}
	phase.StartedAt = ""
	phase.EndedAt = ""
	phase.DurationMS = 0
	phase.ErrorCode = ""
	phase.ErrorMessage = ""
	phase.ExitCode = nil
	phase.TurnCount = 0
	phase.ChangedPaths = nil
	phase.TaskState = ""
	phase.FailureSummary = ""
}

func phaseRetryBudget(limitPhase schema.PhaseStatus) int {
	if limitPhase.MaxRuns > 0 {
		return limitPhase.MaxRuns
	}
	return 1
}

func phaseRunBudgetAvailable(missionRun *schema.MissionRun, phaseIndex int) bool {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return false
	}
	phase := missionRun.Phases[phaseIndex]
	return phase.RunCount < phaseRetryBudget(phase)
}

func incrementPhaseRunCount(missionRun *schema.MissionRun, phaseIndex int) {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return
	}
	missionRun.Phases[phaseIndex].RunCount++
}

func ResumeMission(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	if err := validateMissionPreparation(store, input.Mission, deps, false); err != nil {
		return nil, err
	}
	if err := validateMissionRun(input.MissionRun, input.Mission); err != nil {
		return nil, err
	}
	switch input.MissionRun.Status {
	case schema.MissionRunPausedCheckpoint:
	case schema.MissionRunPausedDrift:
		if deps.ExecuteRunChainWithHook == nil {
			return nil, phaseInternalError("missing drift-capable phase run executor", nil)
		}
		if deps.PrepareContinueRun == nil {
			return nil, phaseInternalError("missing phase continuation preparer", nil)
		}
	default:
		if err := validateMissionExecution(store, input.Mission, deps, false); err != nil {
			return nil, err
		}
	}

	startIndex := input.MissionRun.CurrentPhase
	nowFn := executorNow(deps)
	feedback := strings.TrimSpace(input.Feedback)
	var artifactLimit int
	switch input.MissionRun.Status {
	case schema.MissionRunPausedCheckpoint:
		if input.RetryCurrentPhase {
			return nil, phaseStateError("checkpoint-paused missions continue the current phase instead of retrying it", nil)
		}
		return resumeMissionCheckpoint(ctx, store, input, deps)
	case schema.MissionRunPausedDrift:
		if input.RetryCurrentPhase {
			return nil, phaseStateError("drift-paused missions continue the current phase instead of retrying it", nil)
		}
		return resumeMissionDrift(ctx, store, input, deps)
	case schema.MissionRunPausedApproval, schema.MissionRunPausedFindingsRouting:
		if input.RetryCurrentPhase {
			artifactLimit = startIndex
		} else {
			if input.MissionRun.Status == schema.MissionRunPausedApproval {
				phaseDef := input.Mission.Phases[startIndex]
				if !finalPhaseNeedsDeferredSavepoint(input.Mission, startIndex, phaseDef) {
					paused, err := maybePauseForAcceptedBoundarySavepoint(ctx, store, input.MissionRun, phaseDef, startIndex, input.MissionRun.Phases[startIndex].RunID, deps, nowFn)
					if err != nil {
						return nil, err
					}
					if paused {
						return input.MissionRun, nil
					}
				}
				return resumeMissionAcceptedBoundary(ctx, store, input, deps, feedback)
			}
			startIndex++
			artifactLimit = startIndex
			if startIndex > len(input.Mission.Phases) {
				return nil, phaseStateError("mission run next phase is out of range", nil)
			}
			if startIndex == len(input.Mission.Phases) && feedback != "" {
				return nil, phaseStateError("feedback cannot be applied after the final phase; use reject to rerun the current phase", nil)
			}
		}
	case schema.MissionRunPausedFailure:
		if !input.RetryCurrentPhase {
			return nil, phaseStateError("paused mission failures must retry the current phase", nil)
		}
		return resumeMissionFailure(ctx, store, input, deps)
	case schema.MissionRunPausedQuota:
		if input.RetryCurrentPhase {
			return nil, phaseStateError("quota-paused missions continue from the pending phase instead of retrying the current phase", nil)
		}
		artifactLimit = startIndex
	case schema.MissionRunPausedSavepoint:
		if input.RetryCurrentPhase {
			return nil, phaseStateError("paused savepoint missions continue from the accepted boundary instead of retrying the phase", nil)
		}
		return resumeMissionSavepoint(ctx, store, input, deps)
	default:
		return nil, phaseStateError(fmt.Sprintf("mission run is not resumable from status %q", input.MissionRun.Status), nil)
	}

	if input.RetryCurrentPhase {
		input.MissionRun.Phases[startIndex].Status = schema.PhaseStatusRunning
		clearPhaseRunSnapshot(input.MissionRun, startIndex, false)
	}
	artifactSources, err := missionArtifactSources(ctx, store, input.MissionRun, artifactLimit)
	if err != nil {
		return nil, err
	}
	if err := writeMissionRunSnapshot(store, input.MissionRun, input.Mission, deps); err != nil {
		return nil, err
	}
	if paused, err := maybePauseForQuotaAtPhaseStart(ctx, store, input.MissionRun, input.Mission, input.Config, startIndex, deps, nowFn); err != nil {
		return nil, err
	} else if paused {
		return input.MissionRun, nil
	}
	return executeMissionPhases(ctx, store, ExecuteInput{
		Mission:     input.Mission,
		MissionPath: input.MissionRun.MissionPath,
		MissionHash: input.MissionRun.MissionHash,
		Config:      input.Config,
		Workspace:   input.Workspace,
	}, deps, input.MissionRun, startIndex, artifactSources, feedback, nil)
}

func ContinueMissionRun(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	if err := validateMissionExecution(store, input.Mission, deps, false); err != nil {
		return nil, err
	}
	if err := validateMissionRun(input.MissionRun, input.Mission); err != nil {
		return nil, err
	}
	if input.MissionRun.Status != schema.MissionRunRunning {
		return nil, phaseStateError(fmt.Sprintf("mission run is not continuable from status %q", input.MissionRun.Status), nil)
	}

	startIndex := runningMissionResumeIndex(input.MissionRun)
	artifactSources, err := missionArtifactSources(ctx, store, input.MissionRun, startIndex)
	if err != nil {
		return nil, err
	}
	if err := writeMissionRunSnapshot(store, input.MissionRun, input.Mission, deps); err != nil {
		return nil, err
	}
	if paused, err := maybePauseForQuotaAtPhaseStart(ctx, store, input.MissionRun, input.Mission, input.Config, startIndex, deps, executorNow(deps)); err != nil {
		return nil, err
	} else if paused {
		return input.MissionRun, nil
	}
	return executeMissionPhases(ctx, store, ExecuteInput{
		Mission:     input.Mission,
		MissionPath: input.MissionRun.MissionPath,
		MissionHash: input.MissionRun.MissionHash,
		Config:      input.Config,
		Workspace:   input.Workspace,
	}, deps, input.MissionRun, startIndex, artifactSources, "", nil)
}

func resumeMissionFailure(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	phaseIndex := input.MissionRun.CurrentPhase
	if phaseIndex < 0 || phaseIndex >= len(input.MissionRun.Phases) {
		return nil, phaseStateError("mission run current phase is out of range", nil)
	}
	if strings.TrimSpace(input.Mission.Phases[phaseIndex].Name) == schema.PhaseBuiltinIntegrate {
		resetMissionPhaseTail(input.MissionRun, phaseIndex)
		input.MissionRun.CurrentPhase = phaseIndex
		input.MissionRun.PromotionBlockedCode = ""
		input.MissionRun.PromotionBlockedReason = ""
		input.MissionRun.UpdatedAt = schema.NowRFC3339(executorNow(deps)())
		if err := persistMissionRunState(ctx, store, input.MissionRun, deps); err != nil {
			return nil, err
		}
		artifactSources, err := missionArtifactSources(ctx, store, input.MissionRun, phaseIndex)
		if err != nil {
			return nil, err
		}
		if err := writeMissionRunSnapshot(store, input.MissionRun, input.Mission, deps); err != nil {
			return nil, err
		}
		return executeMissionPhases(ctx, store, ExecuteInput{
			Mission:     input.Mission,
			MissionPath: input.MissionRun.MissionPath,
			MissionHash: input.MissionRun.MissionHash,
			Config:      input.Config,
			Workspace:   input.Workspace,
		}, deps, input.MissionRun, phaseIndex, artifactSources, strings.TrimSpace(input.Feedback), nil)
	}
	if deps.PrepareContinueRun == nil {
		return nil, phaseInternalError("missing phase continuation preparer", nil)
	}
	phase := input.MissionRun.Phases[phaseIndex]
	if strings.TrimSpace(phase.RunID) == "" {
		resetMissionPhaseTail(input.MissionRun, phaseIndex)
		input.MissionRun.CurrentPhase = phaseIndex
		input.MissionRun.UpdatedAt = schema.NowRFC3339(executorNow(deps)())
		if err := persistMissionRunState(ctx, store, input.MissionRun, deps); err != nil {
			return nil, err
		}
		artifactSources, err := missionArtifactSources(ctx, store, input.MissionRun, phaseIndex)
		if err != nil {
			return nil, err
		}
		if err := writeMissionRunSnapshot(store, input.MissionRun, input.Mission, deps); err != nil {
			return nil, err
		}
		if paused, err := maybePauseForQuotaAtPhaseStart(ctx, store, input.MissionRun, input.Mission, input.Config, phaseIndex, deps, executorNow(deps)); err != nil {
			return nil, err
		} else if paused {
			return input.MissionRun, nil
		}
		return executeMissionPhases(ctx, store, ExecuteInput{
			Mission:     input.Mission,
			MissionPath: input.MissionRun.MissionPath,
			MissionHash: input.MissionRun.MissionHash,
			Config:      input.Config,
			Workspace:   input.Workspace,
		}, deps, input.MissionRun, phaseIndex, artifactSources, strings.TrimSpace(input.Feedback), nil)
	}
	targetRun, err := store.GetRun(ctx, phase.RunID)
	if err != nil {
		return nil, err
	}
	targetRun, err = missionrun.ResolveLeafRun(ctx, store, targetRun)
	if err != nil {
		return nil, err
	}
	if targetRun == nil || strings.TrimSpace(targetRun.RunID) == "" {
		return nil, phaseStateError("paused failure phase does not have a resumable run", nil)
	}
	instruction := strings.TrimSpace(input.Feedback)
	if instruction == "" {
		instruction = "Resume the failed phase in the existing orxtr-managed thread and finish the requested work."
	}
	run, warningLines, err := preparePhaseContinueRunWithBudget(ctx, store, input.MissionRun, targetRun, phaseIndex, input.Config, input.Workspace, deps, execution.ManualContinuePrompt(targetRun, instruction))
	if err != nil {
		return nil, err
	}
	warnLines(warningLines, deps.Warn)

	targetRun.ContinuedByRunID = run.RunID
	targetRun.UpdatedAt = schema.NowRFC3339(executorNow(deps)())
	if err := store.UpsertRun(ctx, targetRun); err != nil {
		return nil, err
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

func SkipMission(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	if err := validateMissionExecution(store, input.Mission, deps, false); err != nil {
		return nil, err
	}
	if err := validateMissionRun(input.MissionRun, input.Mission); err != nil {
		return nil, err
	}
	if input.MissionRun.Status != schema.MissionRunPausedFailure {
		return nil, phaseStateError(fmt.Sprintf("mission run is not skippable from status %q", input.MissionRun.Status), nil)
	}

	startIndex := input.MissionRun.CurrentPhase + 1
	input.MissionRun.Status = schema.MissionRunRunning
	input.MissionRun.CompletedAt = ""
	input.MissionRun.Phases[input.MissionRun.CurrentPhase].Status = schema.PhaseStatusSkipped

	artifactSources, err := missionArtifactSources(ctx, store, input.MissionRun, startIndex)
	if err != nil {
		return nil, err
	}
	if err := writeMissionRunSnapshot(store, input.MissionRun, input.Mission, deps); err != nil {
		return nil, err
	}
	return executeMissionPhases(ctx, store, ExecuteInput{
		Mission:     input.Mission,
		MissionPath: input.MissionRun.MissionPath,
		MissionHash: input.MissionRun.MissionHash,
		Config:      input.Config,
		Workspace:   input.Workspace,
	}, deps, input.MissionRun, startIndex, artifactSources, "", nil)
}

func AbortMission(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, deps ExecutorDeps) (*schema.MissionRun, error) {
	if store == nil {
		return nil, phaseInternalError("missing store", nil)
	}
	if missionRun == nil {
		return nil, phaseInternalError("missing mission run", nil)
	}
	switch missionRun.Status {
	case schema.MissionRunPausedApproval, schema.MissionRunPausedFindingsRouting, schema.MissionRunPausedCheckpoint, schema.MissionRunPausedDrift, schema.MissionRunPausedSavepoint, schema.MissionRunPausedFailure:
	default:
		return nil, phaseStateError(fmt.Sprintf("mission run is not abortable from status %q", missionRun.Status), nil)
	}

	nowFn := executorNow(deps)
	if missionRun.CurrentPhase >= 0 && missionRun.CurrentPhase < len(missionRun.Phases) && missionRun.Phases[missionRun.CurrentPhase].Status == schema.PhaseStatusRunning {
		missionRun.Phases[missionRun.CurrentPhase].Status = schema.PhaseStatusFailed
		clearPhaseRunSnapshot(missionRun, missionRun.CurrentPhase, false)
	}
	clearMissionTransitionState(missionRun)
	missionRun.PendingAction = ""
	missionRun.PendingFeedback = ""
	if err := mission.ClearPendingSavepoint(ctx, store, missionRun, nowFn(), artifactDeps(deps)); err != nil {
		return nil, err
	}
	missionRun.Status = schema.MissionRunFailed
	missionRun.CompletedAt = ""
	missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
		return nil, err
	}
	return missionRun, nil
}

func executeMissionPhases(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps, missionRun *schema.MissionRun, startIndex int, artifactSources map[string]string, phaseFeedback string, initialAutoIteration *autoiteration.Event) (*schema.MissionRun, error) {
	nowFn := executorNow(deps)
	pendingAutoIteration := initialAutoIteration
	currentIndex := startIndex

	if currentIndex >= len(input.Mission.Phases) {
		if len(input.Mission.Phases) == 0 {
			return completeMissionRun(ctx, store, missionRun, nowFn(), deps)
		}
		finalIndex := len(input.Mission.Phases) - 1
		if finalPhaseNeedsDeferredSavepoint(input.Mission, finalIndex, input.Mission.Phases[finalIndex]) {
			runID := ""
			if finalIndex >= 0 && finalIndex < len(missionRun.Phases) {
				runID = strings.TrimSpace(missionRun.Phases[finalIndex].RunID)
			}
			paused, err := maybePauseForDeferredFinalSavepoint(ctx, store, missionRun, input.Mission, finalIndex, runID, deps, nowFn)
			if err != nil {
				return nil, err
			}
			if paused {
				return missionRun, nil
			}
		}
		return completeMissionRun(ctx, store, missionRun, nowFn(), deps)
	}

	for currentIndex < len(input.Mission.Phases) {
		i := currentIndex
		phaseDef := input.Mission.Phases[i]
		if strings.TrimSpace(phaseFeedback) != "" {
			missionRun.PendingFeedback = ""
		}
		if err := heartbeatMissionTransitionPending(ctx, store, missionRun, deps, nowFn); err != nil {
			return nil, err
		}
		missionRun.CurrentPhase = i
		missionRun.Status = schema.MissionRunRunning
		missionRun.Phases[i].Name = phaseDef.Name
		missionRun.Phases[i].Status = schema.PhaseStatusRunning
		missionRun.Phases[i].RunID = ""
		clearPhaseRunSnapshot(missionRun, i, true)
		missionRun.Phases[i].ClearDiagnostics()
		missionRun.Phases[i].Artifacts = nil
		clearPhaseVerification(missionRun, i)
		missionRun.CompletedAt = ""
		missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
		if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
			return nil, err
		}

		artifacts, err := resolveMissionArtifacts(ctx, store, input.Workspace, missionRun.SourceWorkspaceRoot, missionRun.MissionRunID, artifactSources, phaseDef.Inputs, artifactDeps(deps))
		if err != nil {
			return pauseMissionRun(ctx, store, missionRun, i, schema.PhaseStatusFailed, schema.MissionRunPausedFailure, err.Error(), deps, nowFn)
		}

		providerName := execution.PickString(phaseDef.Provider, input.Config.DefaultProvider)
		if providerName == "" {
			providerName = schema.ProviderCodex
		}
		if providerName == "" {
			return nil, phaseConfigError(fmt.Sprintf("phase %q does not resolve a provider", phaseDef.Name), nil)
		}
		mode := strings.TrimSpace(phaseDef.Mode)
		if mode == "" {
			return nil, phaseConfigError(fmt.Sprintf("phase %q must set mode = \"inspect\" or \"mutate\"", phaseDef.Name), nil)
		}
		if err := execution.ValidateModeForWorkspace(mode, input.Workspace); err != nil {
			return nil, err
		}
		model := phaseDef.Model
		if model == "" && deps.ProviderModel != nil {
			model = deps.ProviderModel(input.Config, providerName)
		}
		effort := phaseDef.Effort
		if effort == "" && deps.ProviderEffort != nil {
			effort = deps.ProviderEffort(input.Config, providerName)
		}
		effort, err = mission.NormalizePhaseEffort(providerName, effort)
		if err != nil {
			return nil, errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phase %q effort %s", phaseDef.Name, err.Error()), nil)
		}
		resolvedPhase := phaseDef
		resolvedPhase.Provider = providerName
		resolvedPhase.Mode = mode
		resolvedPhase.RuleSet = execution.PickString(phaseDef.RuleSet, input.Config.DefaultRuleSet)
		resolvedPhase.Model = model
		resolvedPhase.Effort = effort

		promptResult, err := mission.BuildPhasePromptResult(mission.PhasePromptInput{
			Mission:       input.Mission,
			Phase:         resolvedPhase,
			PhaseIndex:    i,
			TotalPhases:   len(input.Mission.Phases),
			WorkspaceRoot: input.Workspace.WorkspaceRoot,
			MissionRunID:  missionRun.MissionRunID,
			Artifacts:     artifacts,
			GitDiff:       gitDiff(ctx, deps, input.Workspace.WorkspaceRoot),
			GitDiffStaged: gitDiffStaged(ctx, deps, input.Workspace.WorkspaceRoot),
		})
		if err != nil {
			return nil, err
		}
		prompt := promptResult.Prompt
		if phaseFeedback != "" {
			prompt = applyPhaseFeedback(prompt, phaseFeedback)
			phaseFeedback = "" //nolint:ineffassign // one-shot: clear so later loop iterations don't re-apply
		}
		autoContinueEnabled, autoContinueLimit, err := execution.ResolveAskAutoContinueWithDefault(
			nil,
			mission.ResolvePhaseAutoContinueLimit(input.Mission, phaseDef),
			execution.DefaultAutoContinueLimit,
		)
		if err != nil {
			return nil, err
		}

		run, warningLines, err := deps.PrepareRun(ctx, store, input.Config, input.Workspace, execution.PrepareInput{
			Prompt:                prompt,
			ProviderName:          providerName,
			Mode:                  mode,
			RuleSet:               resolvedPhase.RuleSet,
			ContextMode:           input.Config.ContextMode,
			Model:                 model,
			Effort:                effort,
			AllowOutsideGit:       allowOutsideGit(input.Config),
			AutoContinue:          autoContinueEnabled,
			AutoContinueLimit:     autoContinueLimit,
			TokenBudgetTotal:      resolvedPhaseTokenBudget(input.Mission, phaseDef),
			RunTimeoutSeconds:     input.Config.RunTimeoutSeconds,
			MissionPath:           input.MissionPath,
			PromptMissionAware:    true,
			SkipVerificationGates: true,
			MissionRunID:          missionRun.MissionRunID,
			PhaseIndex:            i,
			PhaseName:             phaseDef.Name,
			MissionSectionBytes:   promptResult.Metrics.MissionSectionBytes,
			ArtifactInlineBytes:   promptResult.Metrics.ArtifactInlineBytes,
			SourceWorkspaceRoot:   missionRun.SourceWorkspaceRoot,
			CandidateBranch:       missionRun.CandidateBranch,
			TargetBranch:          missionRun.TargetBranch,
		})
		if err != nil {
			return nil, err
		}
		if pendingAutoIteration != nil {
			autoiteration.TagRun(run, *pendingAutoIteration)
			if err := store.UpsertRun(ctx, run); err != nil {
				return nil, err
			}
			pendingAutoIteration = nil //nolint:ineffassign // one-shot: clear so later iterations don't re-tag
		}
		incrementPhaseRunCount(missionRun, i)
		warnLines(warningLines, deps.Warn)

		missionRun.Phases[i].RunID = run.RunID
		applyPhaseRunSnapshot(missionRun, i, run)
		clearMissionTransitionState(missionRun)
		runProvider := strings.TrimSpace(execution.PickString(run.Provider, providerName))
		missionRun.Phases[i].ConfiguredEvaluator = phaseConfiguredEvaluatorSnapshot(input.Config, input.Mission, configx.RunProviderHint(runProvider))
		missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
		if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
			return nil, err
		}
		if strings.TrimSpace(phaseDef.Name) == schema.PhaseBuiltinIntegrate {
			advance, err := executeBuiltInIntegratePhase(ctx, store, input, deps, missionRun, run, resolvedPhase, i, nowFn)
			if err != nil {
				return nil, err
			}
			if advance == nil || advance.Stop {
				return missionRun, nil
			}
			currentIndex = advance.NextPhaseIndex
			artifactSources = advance.ArtifactSources
			phaseFeedback = advance.PhaseFeedback
			pendingAutoIteration = advance.PendingAutoIteration
			continue
		}

		finalRun, err := executePhaseRunChain(ctx, store, run, missionRun, input.Mission, resolvedPhase, i, input.Config, input.Workspace, deps)
		if err != nil {
			return nil, err
		}
		finalRun, phasePaused, err := finalizePhaseRun(ctx, store, missionRun, finalRun, input.Mission, resolvedPhase, i, input.Config, input.Workspace, deps, nowFn)
		if err != nil {
			return nil, err
		}
		if phasePaused {
			return missionRun, nil
		}
		advance, err := advanceAfterCompletedPhase(ctx, store, input, deps, missionRun, finalRun, phaseDef, i, artifacts, nowFn)
		if err != nil {
			return nil, err
		}
		if advance.Stop {
			return missionRun, nil
		}
		currentIndex = advance.NextPhaseIndex
		artifactSources = advance.ArtifactSources
		phaseFeedback = advance.PhaseFeedback
		pendingAutoIteration = advance.PendingAutoIteration
	}
	return missionRun, nil
}

func continueAfterCompletedPhase(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps, missionRun *schema.MissionRun, finalRun *schema.RunRecord, phaseDef schema.Phase, phaseIndex int, resolvedArtifacts []mission.ResolvedArtifact, nowFn func() time.Time) (*schema.MissionRun, error) {
	advance, err := advanceAfterCompletedPhase(ctx, store, input, deps, missionRun, finalRun, phaseDef, phaseIndex, resolvedArtifacts, nowFn)
	if err != nil {
		return nil, err
	}
	if advance.Stop {
		return missionRun, nil
	}
	return executeMissionPhases(ctx, store, input, deps, missionRun, advance.NextPhaseIndex, advance.ArtifactSources, advance.PhaseFeedback, advance.PendingAutoIteration)
}

func advanceAfterCompletedPhase(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps, missionRun *schema.MissionRun, finalRun *schema.RunRecord, phaseDef schema.Phase, phaseIndex int, resolvedArtifacts []mission.ResolvedArtifact, nowFn func() time.Time) (*missionExecutionAdvance, error) {
	nextPhase := phaseIndex + 1
	var pendingAutoIteration *autoiteration.Event
	quotaDecision, err := refreshQuotaBoundary(ctx, store, missionRun, input.Mission, input.Config, nextPhase, deps, nowFn)
	if err != nil {
		return nil, err
	}
	if quotaDecision.Blocked && quotaDecision.Action == schema.QuotaThresholdActionPauseAfterTurn {
		if err := pauseForQuotaBoundary(ctx, store, missionRun, finalRun, nextPhase, quotaDecision, deps, nowFn); err != nil {
			return nil, err
		}
		return &missionExecutionAdvance{Stop: true}, nil
	}
	if len(input.Mission.VerificationGates) > 0 {
		var verificationPaused bool
		finalRun, verificationPaused, err = reviewPhaseVerification(ctx, store, missionRun, finalRun, input.Mission, phaseIndex, input.Config, input.Workspace, deps, nowFn)
		if err != nil {
			return nil, err
		}
		if verificationPaused {
			return &missionExecutionAdvance{Stop: true}, nil
		}
	}
	if paused, err := maybePauseForTokenBudget(ctx, store, missionRun, finalRun, input.Mission, phaseDef, phaseIndex, input.Config, input.Workspace, deps, nowFn); err != nil {
		return nil, err
	} else if paused {
		return &missionExecutionAdvance{Stop: true}, nil
	}
	if advance, handled, err := planAutoReworkCompletedPhase(ctx, store, input, deps, missionRun, finalRun, phaseIndex, nowFn); err != nil {
		return nil, err
	} else if handled {
		return advance, nil
	}

	resolvedGate, err := mission.ResolveMissionPhaseGate(input.Mission, phaseDef.Gate)
	if err != nil {
		return nil, err
	}
	resolvedGate = execution.PickString(resolvedGate, schema.PhaseGateAuto)
	switch resolvedGate {
	case schema.PhaseGateHumanApproval:
		if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedApproval, `phase requires human approval`, deps, nowFn); err != nil {
			return nil, err
		}
		return &missionExecutionAdvance{Stop: true}, nil
	case schema.PhaseGateQualityGate:
		var paused bool
		var autoEvent *autoiteration.Event
		finalRun, autoEvent, paused, err = qualityGateBoundary(ctx, store, missionRun, finalRun, input.Mission, phaseDef, phaseIndex, input.Config, input.Workspace, deps, nowFn)
		if err != nil {
			return nil, err
		}
		if paused {
			return &missionExecutionAdvance{Stop: true}, nil
		}
		if autoEvent != nil {
			pendingAutoIteration = autoEvent
		}
	case schema.PhaseGateConditional:
		var paused bool
		finalRun, paused, err = handleConditionalPhaseBoundary(ctx, store, input, deps, missionRun, finalRun, phaseDef, phaseIndex, resolvedArtifacts, nowFn)
		if err != nil {
			return nil, err
		}
		if paused {
			return &missionExecutionAdvance{Stop: true}, nil
		}
	}
	if shouldCreateAcceptedBoundarySavepoint(ctx, store, finalRun, phaseDef, resolvedGate) {
		isFinalPhase := phaseIndex == len(input.Mission.Phases)-1
		if !isFinalPhase || len(input.Mission.VerificationGates) == 0 {
			paused, err := maybePauseForAcceptedBoundarySavepoint(ctx, store, missionRun, phaseDef, phaseIndex, finalRun.RunID, deps, nowFn)
			if err != nil {
				return nil, err
			}
			if paused {
				return &missionExecutionAdvance{Stop: true}, nil
			}
		}
	}
	if nextPhase >= len(input.Mission.Phases) {
		if finalPhaseNeedsDeferredSavepoint(input.Mission, phaseIndex, phaseDef) {
			paused, err := maybePauseForDeferredFinalSavepoint(ctx, store, missionRun, input.Mission, phaseIndex, finalRun.RunID, deps, nowFn)
			if err != nil {
				return nil, err
			}
			if paused {
				return &missionExecutionAdvance{Stop: true}, nil
			}
		}
		if _, err := completeMissionRun(ctx, store, missionRun, nowFn(), deps); err != nil {
			return nil, err
		}
		return &missionExecutionAdvance{Stop: true}, nil
	}

	if err := markMissionTransitionPending(ctx, store, missionRun, deps, nowFn); err != nil {
		return nil, err
	}
	if quotaDecision.Blocked && quotaDecision.Action == schema.QuotaThresholdActionPauseAtBoundary {
		if err := pauseForQuotaBoundary(ctx, store, missionRun, finalRun, nextPhase, quotaDecision, deps, nowFn); err != nil {
			return nil, err
		}
		return &missionExecutionAdvance{Stop: true}, nil
	}
	artifactSources, err := missionArtifactSources(ctx, store, missionRun, nextPhase)
	if err != nil {
		return nil, err
	}
	updateArtifactSources(artifactSources, finalRun.RunID, missionRun.Phases[phaseIndex].Artifacts)
	return &missionExecutionAdvance{
		NextPhaseIndex:       nextPhase,
		ArtifactSources:      artifactSources,
		PhaseFeedback:        phaseAdvanceFeedback(missionRun, store, finalRun),
		PendingAutoIteration: pendingAutoIteration,
	}, nil
}

func maybePauseForQuotaAtPhaseStart(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, m *schema.Mission, cfg schema.Config, phaseIndex int, deps ExecutorDeps, nowFn func() time.Time) (bool, error) {
	decision, err := refreshQuotaBoundary(ctx, store, missionRun, m, cfg, phaseIndex, deps, nowFn)
	if err != nil {
		return false, err
	}
	if !decision.Blocked {
		return false, nil
	}
	if phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return false, nil
	}
	recordMissionRunWarning(missionRun, "mission start paused by quota guardrail: "+decision.Detail)
	if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusPending, schema.MissionRunPausedQuota, decision.Detail, deps, nowFn); err != nil {
		return false, err
	}
	return true, nil
}

func refreshQuotaBoundary(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, m *schema.Mission, cfg schema.Config, phaseIndex int, deps ExecutorDeps, nowFn func() time.Time) (quota.Evaluation, error) {
	if missionRun == nil || m == nil || phaseIndex < 0 || phaseIndex >= len(m.Phases) {
		if err := clearQuotaBoundaryState(ctx, store, missionRun, deps, nowFn); err != nil {
			return quota.Evaluation{}, err
		}
		return quota.Evaluation{}, nil
	}
	if deps.FetchQuotaSnapshots == nil || !quota.Enabled(m) {
		if err := clearQuotaBoundaryState(ctx, store, missionRun, deps, nowFn); err != nil {
			return quota.Evaluation{}, err
		}
		return quota.Evaluation{}, nil
	}
	providerName := strings.TrimSpace(execution.PickString(m.Phases[phaseIndex].Provider, cfg.DefaultProvider))
	if providerName == "" {
		if err := clearQuotaBoundaryState(ctx, store, missionRun, deps, nowFn); err != nil {
			return quota.Evaluation{}, err
		}
		return quota.Evaluation{}, nil
	}
	if providerName != schema.ProviderCodex {
		if err := clearQuotaBoundaryState(ctx, store, missionRun, deps, nowFn); err != nil {
			return quota.Evaluation{}, err
		}
		return quota.Evaluation{}, nil
	}
	fetchedAt := schema.NowRFC3339(nowFn())
	snapshots, fetchErr := deps.FetchQuotaSnapshots(ctx, providerName)
	if fetchErr != nil {
		if deps.Warn != nil {
			deps.Warn(fmt.Sprintf("quota snapshot unavailable for provider %s: %v", providerName, fetchErr))
		}
		snapshots = quota.UnknownSnapshots(m, providerName, fetchedAt)
	}
	if len(snapshots) == 0 {
		snapshots = quota.UnknownSnapshots(m, providerName, fetchedAt)
	}
	eval := quota.EvaluateMission(m, providerName, snapshots)
	if fetchErr != nil && strings.TrimSpace(eval.Detail) == "" {
		eval.Provider = providerName
		eval.Action = quota.ResolvedAction(m)
		eval.Status = schema.QuotaStatusUnknown
		eval.Detail = fmt.Sprintf("quota snapshot unavailable for provider %s", providerName)
	}
	quota.ApplyMissionRun(missionRun, snapshots, eval)
	missionRun.UpdatedAt = fetchedAt
	if store != nil {
		if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
			return quota.Evaluation{}, err
		}
	}
	return eval, nil
}

func pauseForQuotaBoundary(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, phaseIndex int, decision quota.Evaluation, deps ExecutorDeps, nowFn func() time.Time) error {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return nil
	}
	appendPhaseBoundaryDecision(store, run, deps, nowFn, schema.SupervisoryDecision{
		Type:          "quota_threshold_boundary",
		Response:      decision.Action,
		Justification: fmt.Sprintf("provider quota threshold reached before starting phase %q", missionRun.Phases[phaseIndex].Name),
		PolicyRef:     "quota",
		Detail:        decision.Detail,
	})
	_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusPending, schema.MissionRunPausedQuota, decision.Detail, deps, nowFn)
	return err
}

func clearQuotaBoundaryState(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, deps ExecutorDeps, nowFn func() time.Time) error {
	if missionRun == nil {
		return nil
	}
	if len(missionRun.QuotaSnapshots) == 0 &&
		strings.TrimSpace(missionRun.QuotaStatus) == "" &&
		strings.TrimSpace(missionRun.QuotaReason) == "" &&
		strings.TrimSpace(missionRun.QuotaAction) == "" &&
		strings.TrimSpace(missionRun.QuotaProvider) == "" &&
		strings.TrimSpace(missionRun.QuotaWindow) == "" &&
		missionRun.QuotaRemainingPercent == 0 &&
		missionRun.QuotaThresholdPercent == 0 {
		return nil
	}
	quota.ClearMissionRun(missionRun)
	if nowFn == nil {
		nowFn = time.Now
	}
	missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
	if store != nil {
		return persistMissionRunState(ctx, store, missionRun, deps)
	}
	return nil
}

func recordMissionRunWarning(missionRun *schema.MissionRun, warning string) {
	if missionRun == nil {
		return
	}
	warning = strings.TrimSpace(warning)
	if warning == "" {
		return
	}
	for _, existing := range missionRun.Warnings {
		if strings.TrimSpace(existing) == warning {
			return
		}
	}
	missionRun.Warnings = append(missionRun.Warnings, warning)
}

func qualityGateBoundary(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, finalRun *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (*schema.RunRecord, *autoiteration.Event, bool, error) {
	if store == nil || missionRun == nil || finalRun == nil || m == nil {
		return finalRun, nil, false, nil
	}
	if mission.EvaluatorHealthDegraded(missionRun) {
		appendPhaseBoundaryDecision(store, finalRun, deps, nowFn, schema.SupervisoryDecision{
			Type:           "phase_quality_gate",
			Response:       "human_approval",
			Justification:  "quality gate requires human approval because evaluator health is degraded",
			PolicyRef:      "evaluator.health",
			Detail:         mission.EvaluatorHealthDetail(missionRun),
		})
		_, pauseErr := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedApproval, "phase requires human approval because evaluator health is degraded", deps, nowFn)
		return finalRun, nil, true, pauseErr
	}
	assessment, warningLines, err := runPhaseCompletionAssessment(ctx, store, finalRun, m, phaseDef, phaseIndex, cfg, workspace, deps)
	warnLines(warningLines, deps.Warn)
	if err != nil {
		appendPhaseBoundaryDecision(store, finalRun, deps, nowFn, schema.SupervisoryDecision{
			Type:           "phase_quality_gate",
			Response:       "fallback_human_approval",
			Justification:  "quality gate evaluator unavailable",
			PolicyRef:      "evaluator.phase_completion",
			FallbackUsed:   true,
			FallbackReason: err.Error(),
		})
		_, pauseErr := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedApproval, "phase requires human approval", deps, nowFn)
		return finalRun, nil, true, pauseErr
	}
	payload, _ := json.Marshal(assessment.Result)
	if qualityGateApproved(assessment.Result) {
		appendPhaseBoundaryDecision(store, finalRun, deps, nowFn, schema.SupervisoryDecision{
			Type:           "phase_quality_gate",
			Response:       "auto_approve",
			Justification:  pickNonEmpty(assessment.Result.Recommendation, "quality gate approved the boundary"),
			PolicyRef:      "evaluator.phase_completion",
			EvaluatorModel: assessment.AssessmentMeta.Model,
			LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
			InputTokens:    assessment.AssessmentMeta.InputTokens,
			OutputTokens:   assessment.AssessmentMeta.OutputTokens,
			Confidence:     assessment.Result.Confidence,
			Assessment:     payload,
		})
		return finalRun, nil, false, nil
	}
	recoveryRoute := qualityGateRecoveryRouteForPhase(m, phaseDef, phaseIndex)
	if disposition := qualityGateRecoveryDispositionForPhase(assessment.Result, recoveryRoute); disposition.Active && disposition.AutoRecover {
		autoEvent := &autoiteration.Event{
			Mechanism:        schema.AutoIterationMechanismGateRetry,
			SourcePhase:      strings.TrimSpace(phaseDef.Name),
			SourcePhaseIndex: phaseIndex,
			TargetPhase:      strings.TrimSpace(recoveryRoute.NextPhase),
			TargetPhaseIndex: phaseIndex + 1,
			TriggeredAt:      schema.NowRFC3339(nowFn()),
		}
		if decision := autoiteration.BudgetBeforeEvent(missionRun); decision.Blocked {
			autoiteration.RecordStop(missionRun, decision.Reason, decision.Detail, autoEvent.TriggeredAt)
			appendPhaseBoundaryDecision(store, finalRun, deps, nowFn, schema.SupervisoryDecision{
				Type:           "phase_quality_gate",
				Response:       decision.Reason,
				Justification:  "quality gate recommended automatic recovery but auto-iteration budget blocked another automatic recovery",
				PolicyRef:      "auto_iteration",
				Detail:         decision.Detail,
				EvaluatorModel: assessment.AssessmentMeta.Model,
				LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
				InputTokens:    assessment.AssessmentMeta.InputTokens,
				OutputTokens:   assessment.AssessmentMeta.OutputTokens,
				Confidence:     assessment.Result.Confidence,
				Assessment:     payload,
			})
			_, pauseErr := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, decision.Detail, deps, nowFn)
			return finalRun, nil, true, pauseErr
		}
		payload, _ = json.Marshal(map[string]any{
			"proceed":         assessment.Result.Proceed,
			"confidence":      assessment.Result.Confidence,
			"recommendation":  assessment.Result.Recommendation,
			"next_phase":      recoveryRoute.NextPhase,
			"recovery_prompt": disposition.Feedback,
			"route_reason":    recoveryRoute.Reason,
		})
		appendPhaseBoundaryDecision(store, finalRun, deps, nowFn, schema.SupervisoryDecision{
			Type:           "phase_quality_gate",
			Response:       "auto_recover",
			Justification:  disposition.Justification,
			PolicyRef:      "evaluator.phase_completion",
			Detail:         disposition.Detail,
			EvaluatorModel: assessment.AssessmentMeta.Model,
			LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
			InputTokens:    assessment.AssessmentMeta.InputTokens,
			OutputTokens:   assessment.AssessmentMeta.OutputTokens,
			Confidence:     assessment.Result.Confidence,
			Assessment:     payload,
		})
		autoiteration.RecordEvent(missionRun, *autoEvent)
		missionRun.PendingFeedback = disposition.Feedback
		return finalRun, autoEvent, false, nil
	}
	appendPhaseBoundaryDecision(store, finalRun, deps, nowFn, schema.SupervisoryDecision{
		Type:           "phase_quality_gate",
		Response:       "human_approval",
		Justification:  qualityGatePauseReason(assessment.Result),
		PolicyRef:      "evaluator.phase_completion",
		EvaluatorModel: assessment.AssessmentMeta.Model,
		LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
		InputTokens:    assessment.AssessmentMeta.InputTokens,
		OutputTokens:   assessment.AssessmentMeta.OutputTokens,
		Confidence:     assessment.Result.Confidence,
		Assessment:     payload,
	})
	_, pauseErr := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedApproval, qualityGatePauseReason(assessment.Result), deps, nowFn)
	return finalRun, nil, true, pauseErr
}

func handleConditionalPhaseBoundary(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps, missionRun *schema.MissionRun, finalRun *schema.RunRecord, phaseDef schema.Phase, phaseIndex int, resolvedArtifacts []mission.ResolvedArtifact, nowFn func() time.Time) (*schema.RunRecord, bool, error) {
	currentRun := finalRun
	staticAction := execution.PickString(phaseDef.GateFailureAction, "review")
	for {
		gateArtifacts := phaseGateArtifacts(resolvedArtifacts, input.Workspace.WorkspaceRoot, missionRun.MissionRunID, missionRun.Phases[phaseIndex].Artifacts)
		availableArtifacts := make([]string, 0, len(gateArtifacts))
		for name := range gateArtifacts {
			availableArtifacts = append(availableArtifacts, name)
		}
		if err := mission.ValidateGateCommand(phaseDef.GateCommand, availableArtifacts, fmt.Sprintf("phase %q gate_command", phaseDef.Name)); err != nil {
			return nil, false, err
		}
		gateCommand, err := mission.ResolveGateTemplate(phaseDef.GateCommand, gateArtifacts)
		if err != nil {
			return nil, false, err
		}
		output, exitCode, err := executorRunCommand(deps)(ctx, input.Workspace.WorkspaceRoot, gateCommand)
		if err != nil {
			return nil, false, err
		}
		if exitCode == 0 {
			return currentRun, false, nil
		}
		gateResult := mission.GateResult{
			Name:          phaseDef.Name,
			Command:       gateCommand,
			Passed:        false,
			ExitCode:      exitCode,
			Output:        output,
			FailureAction: staticAction,
		}
		triage, err := evaluateConditionalGateTriage(ctx, input.Config, currentRun, input.Mission, phaseIndex, gateResult, deps.NewGateTriageEvaluator)
		if err != nil {
			return nil, false, err
		}
		if triage.UsedEvaluator {
			appendPhaseBoundaryDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Type:           "conditional_gate_triage",
				Response:       triage.Action,
				Justification:  fmt.Sprintf("conditional gate failed for phase %q", phaseDef.Name),
				PolicyRef:      "evaluator.gate_triage",
				EvaluatorModel: triage.Meta.Model,
				LatencyMS:      int(triage.Meta.Latency / time.Millisecond),
				InputTokens:    triage.Meta.InputTokens,
				OutputTokens:   triage.Meta.OutputTokens,
				FallbackUsed:   triage.FallbackReason != "",
				FallbackReason: triage.FallbackReason,
				Assessment:     phaseGateTriageAssessmentsJSON(triage.Assessments),
			})
		}
		if !triage.UsedEvaluator || triage.FallbackReason != "" {
			return pauseConditionalGateByStaticAction(ctx, store, missionRun, phaseDef, phaseIndex, staticAction, deps, nowFn)
		}
		switch triage.Action {
		case schema.GateFailureIgnore:
			appendPhaseBoundaryDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Type:          "conditional_gate_routing",
				Response:      "ignore",
				Justification: fmt.Sprintf("conditional gate failure for phase %q was classified as flaky", phaseDef.Name),
				PolicyRef:     "phase_boundary",
				Detail:        output,
			})
			return currentRun, false, nil
		case schema.GateFailureRetry:
			appendPhaseBoundaryDecision(store, currentRun, deps, nowFn, schema.SupervisoryDecision{
				Type:          "conditional_gate_routing",
				Response:      "retry",
				Justification: fmt.Sprintf("conditional gate failure for phase %q was classified as fixable", phaseDef.Name),
				PolicyRef:     "phase_boundary",
				Detail:        output,
			})
			prepared, err := preparePhaseContinuationRetry(ctx, store, missionRun, currentRun, phaseIndex, input.Config, input.Workspace, deps, nowFn, "conditional gate", schema.AutoIterationMechanismGateRetry, execution.GateRetryPromptWithTriage(currentRun, input.Mission, []mission.GateResult{gateResult}, triage.Assessments))
			if err != nil {
				return nil, false, err
			}
			if prepared.NextRun == nil {
				return pauseConditionalGateByStaticAction(ctx, store, missionRun, phaseDef, phaseIndex, staticAction, deps, nowFn)
			}
			warnLines(prepared.WarningLines, deps.Warn)
			nextFinalRun, err := executePhaseRunChain(ctx, store, prepared.NextRun, missionRun, input.Mission, phaseDef, phaseIndex, input.Config, input.Workspace, deps)
			if err != nil {
				return nil, false, err
			}
			nextFinalRun, phasePaused, err := finalizePhaseRun(ctx, store, missionRun, nextFinalRun, input.Mission, phaseDef, phaseIndex, input.Config, input.Workspace, deps, nowFn)
			if err != nil {
				return nil, false, err
			}
			if phasePaused {
				return nextFinalRun, true, nil
			}
			currentRun = nextFinalRun
		default:
			return pauseConditionalGateByStaticAction(ctx, store, missionRun, phaseDef, phaseIndex, staticAction, deps, nowFn)
		}
	}
}

func evaluateConditionalGateTriage(ctx context.Context, cfg schema.Config, current *schema.RunRecord, m *schema.Mission, phaseIndex int, result mission.GateResult, newEvaluator func(schema.Config) (gateTriageAssessor, error)) (phaseGateTriageDecision, error) {
	decision := phaseGateTriageDecision{Action: schema.GateFailureEscalate}
	if current == nil || m == nil {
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
	input := buildMissionGateTriageInput(current, m, []mission.GateResult{result})
	input.PhaseIndex = phaseIndex
	input.GateContext = "conditional"
	callResult, err := assessor.GateFailureTriage(ctx, input)
	if err != nil {
		decision.FallbackReason = err.Error()
		return decision, nil
	}
	decision.UsedEvaluator = true
	decision.Meta = callResult.Meta
	decision.Assessments = append([]evaluator.GateTriageAssessment(nil), callResult.Triage.Gates...)
	if len(decision.Assessments) == 0 {
		decision.FallbackReason = "missing_failed_gate_assessment"
		return decision, nil
	}
	decision.Action = phaseTriagedGateFailureAction(decision.Assessments)
	return decision, nil
}

func pauseConditionalGateByStaticAction(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseDef schema.Phase, phaseIndex int, action string, deps ExecutorDeps, nowFn func() time.Time) (*schema.RunRecord, bool, error) {
	status := schema.MissionRunPausedApproval
	if action == schema.GateFailureEscalate {
		status = schema.MissionRunPausedFailure
	}
	if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, status, fmt.Sprintf("conditional gate failed for phase %q", phaseDef.Name), deps, nowFn); err != nil {
		return nil, false, err
	}
	return nil, true, nil
}

func appendPhaseBoundaryDecision(store *storepkg.Store, run *schema.RunRecord, deps ExecutorDeps, nowFn func() time.Time, decision schema.SupervisoryDecision) {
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

func qualityGateApproved(result *evaluator.PhaseCompletionResult) bool {
	if result == nil || !result.Proceed || result.Confidence < phaseCompletionConfidenceThreshold {
		return false
	}
	for _, missing := range result.OutputVerification.Missing {
		if missing.Critical {
			return false
		}
	}
	for _, violation := range result.ForbiddenCheck.Violations {
		if violation.Severity == evaluator.ViolationSeverityDefinite {
			return false
		}
	}
	return true
}

func qualityGatePauseReason(result *evaluator.PhaseCompletionResult) string {
	if result == nil {
		return "phase requires human approval"
	}
	if result.Confidence < phaseCompletionConfidenceThreshold {
		return "quality gate confidence is too low for automatic approval"
	}
	for _, violation := range result.ForbiddenCheck.Violations {
		if violation.Severity == evaluator.ViolationSeverityDefinite {
			return pickNonEmpty(result.Recommendation, "quality gate found a definite forbidden-action concern")
		}
	}
	if !result.Proceed {
		return pickNonEmpty(result.Recommendation, "quality gate did not approve the boundary")
	}
	return "phase requires human approval"
}

func resumeMissionSavepoint(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	nowFn := executorNow(deps)
	if input.MissionRun != nil && input.MissionRun.PendingSavepoint == nil {
		runID := ""
		if input.MissionRun.CurrentPhase >= 0 && input.MissionRun.CurrentPhase < len(input.MissionRun.Phases) {
			runID = input.MissionRun.Phases[input.MissionRun.CurrentPhase].RunID
		}
		existing, err := finalAcceptedBoundarySavepointExists(store, input.MissionRun, input.MissionRun.CurrentPhase, runID)
		if err != nil {
			return nil, err
		}
		if existing {
			return resumeMissionAcceptedBoundary(ctx, store, input, deps, "")
		}
	}
	if err := mission.ResumePendingSavepoint(ctx, store, input.MissionRun, nowFn(), artifactDeps(deps)); err != nil {
		_, pauseErr := pauseMissionRun(ctx, store, input.MissionRun, input.MissionRun.CurrentPhase, schema.PhaseStatusCompleted, schema.MissionRunPausedSavepoint, err.Error(), deps, nowFn)
		if pauseErr != nil {
			return nil, pauseErr
		}
		return input.MissionRun, nil
	}
	return resumeMissionAcceptedBoundary(ctx, store, input, deps, "")
}

func resumeMissionAcceptedBoundary(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps, feedback string) (*schema.MissionRun, error) {
	nowFn := executorNow(deps)
	nextPhase := input.MissionRun.CurrentPhase + 1
	if nextPhase >= len(input.MissionRun.Phases) {
		return finalizeMissionAcceptedBoundary(ctx, store, input, deps, nowFn)
	}

	artifactSources, err := missionArtifactSources(ctx, store, input.MissionRun, nextPhase)
	if err != nil {
		return nil, err
	}
	if err := writeMissionRunSnapshot(store, input.MissionRun, input.Mission, deps); err != nil {
		return nil, err
	}
	return executeMissionPhases(ctx, store, ExecuteInput{
		Mission:     input.Mission,
		MissionPath: input.MissionRun.MissionPath,
		MissionHash: input.MissionRun.MissionHash,
		Config:      input.Config,
		Workspace:   input.Workspace,
	}, deps, input.MissionRun, nextPhase, artifactSources, feedback, nil)
}

func resolvePhaseBoundaryArtifacts(ctx context.Context, store *storepkg.Store, input ExecuteInput, missionRun *schema.MissionRun, phaseDef schema.Phase, phaseIndex int, deps ExecutorDeps) ([]mission.ResolvedArtifact, error) {
	artifactSources, err := missionArtifactSources(ctx, store, missionRun, phaseIndex)
	if err != nil {
		return nil, err
	}
	return resolveMissionArtifacts(ctx, store, input.Workspace, missionRun.SourceWorkspaceRoot, missionRun.MissionRunID, artifactSources, phaseDef.Inputs, artifactDeps(deps))
}

func maybePauseForAcceptedBoundarySavepoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseDef schema.Phase, phaseIndex int, runID string, deps ExecutorDeps, nowFn func() time.Time) (bool, error) {
	if !phaseDef.Savepoint {
		return false, nil
	}
	if err := mission.MaybeCreatePhaseSavepoint(ctx, store, missionRun, phaseDef, phaseIndex, runID, nowFn(), artifactDeps(deps)); err != nil {
		if _, pauseErr := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedSavepoint, err.Error(), deps, nowFn); pauseErr != nil {
			return false, pauseErr
		}
		return true, nil
	}
	if shouldAutoAcceptBoundarySavepoint(phaseDef) {
		_ = appendSavepointBoundaryDecision(store, missionRun, runID, schema.SupervisoryDecision{
			TS:            schema.NowRFC3339(nowFn()),
			RunID:         runID,
			Type:          "savepoint_boundary",
			Response:      "auto_accept",
			Justification: "accepted-boundary savepoint recorded without pausing mission execution",
			PolicyRef:     "savepoint",
			Detail:        savepointBoundaryPolicyDetail(phaseDef),
		})
		return false, nil
	}
	_ = appendSavepointBoundaryDecision(store, missionRun, runID, schema.SupervisoryDecision{
		TS:            schema.NowRFC3339(nowFn()),
		RunID:         runID,
		Type:          "savepoint_boundary",
		Response:      "manual_accept",
		Justification: "accepted-boundary savepoint requires explicit operator confirmation before the mission advances",
		PolicyRef:     "savepoint",
		Detail:        savepointBoundaryPolicyDetail(phaseDef),
	})
	_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedSavepoint, "accepted-boundary savepoint created; explicit acceptance required", deps, nowFn)
	return true, err
}

func maybePauseForDeferredFinalSavepoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, m *schema.Mission, phaseIndex int, runID string, deps ExecutorDeps, nowFn func() time.Time) (bool, error) {
	if missionRun == nil || m == nil || phaseIndex < 0 || phaseIndex >= len(m.Phases) {
		return false, nil
	}
	if !finalPhaseNeedsDeferredSavepoint(m, phaseIndex, m.Phases[phaseIndex]) {
		return false, nil
	}
	alreadyRecorded, err := finalAcceptedBoundarySavepointExists(store, missionRun, phaseIndex, runID)
	if err != nil {
		return false, err
	}
	if alreadyRecorded {
		return false, nil
	}
	return maybePauseForAcceptedBoundarySavepoint(ctx, store, missionRun, m.Phases[phaseIndex], phaseIndex, runID, deps, nowFn)
}

func finalizeMissionAcceptedBoundary(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps, nowFn func() time.Time) (*schema.MissionRun, error) {
	finalIndex := input.MissionRun.CurrentPhase
	if finalIndex < 0 || finalIndex >= len(input.Mission.Phases) {
		return nil, phaseStateError("mission run current phase is out of range", nil)
	}
	if len(input.Mission.VerificationGates) > 0 && !missionVerificationAlreadyAccepted(input.MissionRun) {
		finalRun, err := missionAcceptedBoundaryRun(ctx, store, input.MissionRun)
		if err != nil {
			return nil, err
		}
		if finalRun == nil {
			return nil, phaseStateError("final accepted boundary is missing the completed phase run", nil)
		}
		var phasePaused bool
		_, phasePaused, err = reviewPhaseVerification(ctx, store, input.MissionRun, finalRun, input.Mission, finalIndex, input.Config, input.Workspace, deps, nowFn)
		if err != nil {
			return nil, err
		}
		if phasePaused {
			return input.MissionRun, nil
		}
	}
	if finalPhaseNeedsDeferredSavepoint(input.Mission, finalIndex, input.Mission.Phases[finalIndex]) {
		paused, err := maybePauseForDeferredFinalSavepoint(ctx, store, input.MissionRun, input.Mission, finalIndex, input.MissionRun.Phases[finalIndex].RunID, deps, nowFn)
		if err != nil {
			return nil, err
		}
		if paused {
			return input.MissionRun, nil
		}
	}
	return completeMissionRun(ctx, store, input.MissionRun, nowFn(), deps)
}

func completeMissionRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, now time.Time, deps ExecutorDeps) (*schema.MissionRun, error) {
	if store == nil || missionRun == nil {
		return missionRun, nil
	}
	if err := store.WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		return completeMissionRunUnlocked(ctx, store, missionRun, now, deps)
	}); err != nil {
		return nil, err
	}
	return missionRun, nil
}

func completeMissionRunUnlocked(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, now time.Time, deps ExecutorDeps) error {
	missionRun.Status = schema.MissionRunCompleted
	missionRun.CompletedAt = schema.NowRFC3339(now)
	missionRun.UpdatedAt = missionRun.CompletedAt
	clearMissionTransitionState(missionRun)
	if missionRun.IsolationMode == schema.IsolationWorktree {
		missionRun.PromotionStatus = schema.PromotionReady
	}
	if len(missionRun.Phases) > 0 {
		missionRun.CurrentPhase = len(missionRun.Phases) - 1
	}
	return persistMissionRunStateUnlocked(ctx, store, missionRun, deps)
}

func completeMissionRunWithFinalPhase(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseIndex int, runID string, now time.Time, deps ExecutorDeps) (*schema.MissionRun, error) {
	if store == nil || missionRun == nil {
		return missionRun, nil
	}
	if err := store.WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		nowText := schema.NowRFC3339(now)
		if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
			missionRun.Phases[phaseIndex].Status = schema.PhaseStatusCompleted
			if strings.TrimSpace(runID) != "" {
				missionRun.Phases[phaseIndex].RunID = runID
			}
		}
		missionRun.UpdatedAt = nowText
		return completeMissionRunUnlocked(ctx, store, missionRun, now, deps)
	}); err != nil {
		return nil, err
	}
	return missionRun, nil
}

func resolvedPhaseTokenBudget(m *schema.Mission, phase schema.Phase) int {
	return mission.ResolvePhaseTokenBudgetTotalWithDefaults(m, phase, nil)
}

func maybePauseForTokenBudget(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, finalRun *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (bool, error) {
	if missionRun == nil {
		return false, nil
	}
	if store != nil && strings.TrimSpace(missionRun.MissionRunID) != "" {
		latest, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
		if err != nil {
			return false, err
		}
		if latest != nil {
			*missionRun = *latest
		}
	}
	missionVerificationAlreadyAccepted(missionRun)
	run := finalRun
	if run == nil {
		var err error
		run, err = missionAcceptedBoundaryRun(ctx, store, missionRun)
		if err != nil {
			return false, err
		}
	}
	status, reason, scope := blockingTokenBudgetBoundary(missionRun, phaseIndex, run)
	if !tokenbudget.BlocksAutomation(status) {
		return false, nil
	}
	if decision, ok, err := evaluateTokenBudgetBoundaryAdvance(ctx, store, missionRun, run, m, phaseDef, phaseIndex, cfg, workspace, deps, nowFn, status, reason, scope); err != nil {
		return false, err
	} else if ok {
		if decision != nil && deps.AppendDecision != nil && run != nil {
			_ = deps.AppendDecision(store, run, *decision)
		}
		return false, nil
	}
	if handled, err := enforceBudgetExhaustedPolicy(ctx, store, missionRun, run, m, phaseDef, phaseIndex, deps, nowFn, status, reason, scope); err != nil {
		return false, err
	} else if handled {
		return true, nil
	}
	_, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, reason, deps, nowFn)
	return true, err
}

func enforceBudgetExhaustedPolicy(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, deps ExecutorDeps, nowFn func() time.Time, status, reason, scope string) (bool, error) {
	if strings.TrimSpace(status) != schema.TokenBudgetStatusExhausted || missionRun == nil {
		return false, nil
	}
	action := mission.ResolveBudgetExhaustedPolicy(m, phaseDef)
	switch action {
	case "", schema.BudgetExhaustedActionPause:
		return false, nil
	case schema.BudgetExhaustedActionStop, schema.BudgetExhaustedActionDiscard:
		appendPhaseBoundaryDecision(store, run, deps, nowFn, schema.SupervisoryDecision{
			Type:          "token_budget_boundary",
			Response:      action,
			Justification: budgetExhaustedPolicyJustification(action, scope, status),
			PolicyRef:     "token_budget.on_exhausted",
			Detail:        reason,
		})
		var err error
		failureReason := budgetExhaustedPolicyFailureReason(action, scope, reason)
		if action == schema.BudgetExhaustedActionDiscard {
			err = discardMissionRun(ctx, store, missionRun, phaseIndex, failureReason, deps, nowFn)
		} else {
			err = failMissionRun(ctx, store, missionRun, phaseIndex, failureReason, deps, nowFn)
		}
		if err != nil {
			return false, err
		}
		return true, nil
	default:
		return false, nil
	}
}

func blockingTokenBudgetBoundary(missionRun *schema.MissionRun, phaseIndex int, run *schema.RunRecord) (string, string, string) {
	if missionRun == nil {
		return "", "", ""
	}
	if tokenbudget.BlocksAutomation(missionRun.TokenBudgetStatus) {
		return missionRun.TokenBudgetStatus, missionRun.TokenBudgetReason, "mission"
	}
	if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		phase := missionRun.Phases[phaseIndex]
		if tokenbudget.BlocksAutomation(phase.TokenBudgetStatus) {
			return phase.TokenBudgetStatus, phase.TokenBudgetReason, "phase"
		}
	}
	if run != nil && tokenbudget.BlocksAutomation(run.TokenBudgetStatus) {
		return run.TokenBudgetStatus, run.TokenBudgetReason, "run"
	}
	return "", "", ""
}

func evaluateTokenBudgetBoundaryAdvance(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time, status string, reason string, scope string) (*schema.SupervisoryDecision, bool, error) {
	if missionRun == nil || run == nil || m == nil {
		return nil, false, nil
	}
	finalPhase := phaseIndex == len(m.Phases)-1
	if scope == "mission" && !finalPhase {
		return nil, false, nil
	}
	if phaseVerificationPassed(missionRun, phaseIndex) {
		return &schema.SupervisoryDecision{
			TS:            schema.NowRFC3339(nowFn()),
			RunID:         run.RunID,
			Type:          "token_budget_boundary",
			Response:      "advance",
			Justification: fmt.Sprintf("phase verification already passed before %s", tokenBudgetBoundaryLabel(scope, status)),
			PolicyRef:     "token_budget",
			Detail:        reason,
		}, true, nil
	}
	if check := computeDeterministicPhaseCompletionCheck(store, run, phaseDef, deps); check == nil {
		return &schema.SupervisoryDecision{
			TS:            schema.NowRFC3339(nowFn()),
			RunID:         run.RunID,
			Type:          "token_budget_boundary",
			Response:      "advance",
			Justification: fmt.Sprintf("phase completion is already proven at the %s", tokenBudgetBoundaryLabel(scope, status)),
			PolicyRef:     "token_budget",
			Detail:        reason,
		}, true, nil
	}
	if mission.EvaluatorHealthDegraded(missionRun) {
		appendPhaseBoundaryDecision(store, run, deps, nowFn, schema.SupervisoryDecision{
			Type:          "token_budget_boundary",
			Response:      "pause",
			Justification: fmt.Sprintf("token budget boundary requires human approval because evaluator health is degraded at the %s", tokenBudgetBoundaryLabel(scope, status)),
			PolicyRef:     "evaluator.health",
			Detail:        pickNonEmpty(mission.EvaluatorHealthDetail(missionRun), reason),
		})
		return nil, false, nil
	}
	if !phaseCompletionEnabled(cfg, m, run.Provider) {
		return nil, false, nil
	}
	assessment, warningLines, err := runPhaseCompletionAssessment(ctx, store, run, m, phaseDef, phaseIndex, cfg, workspace, deps)
	warnLines(warningLines, deps.Warn)
	if err != nil {
		warnLines([]string{fmt.Sprintf("token budget completion assessment failed: %v", err)}, deps.Warn)
		return nil, false, nil
	}
	if assessment == nil || assessment.Result == nil {
		return nil, false, nil
	}
	action, detail := applyPhaseCompletionAssessment(assessment.Result)
	switch action {
	case "advance", "advance_with_warning":
		payload, _ := json.Marshal(assessment.Result)
		return &schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(nowFn()),
			RunID:          run.RunID,
			Type:           "token_budget_boundary",
			Response:       "advance",
			Justification:  pickNonEmpty(detail, assessment.Result.Recommendation),
			PolicyRef:      "token_budget",
			Detail:         reason,
			EvaluatorModel: assessment.AssessmentMeta.Model,
			LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
			InputTokens:    assessment.AssessmentMeta.InputTokens,
			OutputTokens:   assessment.AssessmentMeta.OutputTokens,
			Confidence:     assessment.Result.Confidence,
			Assessment:     payload,
		}, true, nil
	default:
		return nil, false, nil
	}
}

func phaseVerificationPassed(missionRun *schema.MissionRun, phaseIndex int) bool {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return false
	}
	phase := missionRun.Phases[phaseIndex]
	if strings.TrimSpace(phase.VerificationStatus) == "passed" {
		return true
	}
	if len(phase.VerificationResults) == 0 {
		return false
	}
	for _, result := range phase.VerificationResults {
		if !result.Passed {
			return false
		}
	}
	return true
}

func tokenBudgetBoundaryLabel(scope string, status string) string {
	scope = strings.TrimSpace(scope)
	status = strings.TrimSpace(status)
	if scope == "" {
		scope = "phase"
	}
	if status == "" {
		return fmt.Sprintf("%s token budget boundary", scope)
	}
	return fmt.Sprintf("%s token budget boundary (%s)", scope, status)
}

func budgetExhaustedPolicyJustification(action, scope, status string) string {
	label := tokenBudgetBoundaryLabel(scope, status)
	switch strings.TrimSpace(action) {
	case schema.BudgetExhaustedActionDiscard:
		return fmt.Sprintf("%s triggered mission discard policy", label)
	case schema.BudgetExhaustedActionStop:
		return fmt.Sprintf("%s triggered mission stop policy", label)
	default:
		return fmt.Sprintf("%s triggered budget policy %q", label, strings.TrimSpace(action))
	}
}

func budgetExhaustedPolicyFailureReason(action, scope, reason string) string {
	reason = strings.TrimSpace(reason)
	switch strings.TrimSpace(action) {
	case schema.BudgetExhaustedActionDiscard:
		if reason != "" {
			return "token budget exhausted and discard policy applied: " + reason
		}
		return fmt.Sprintf("%s exhausted token budget and discard policy applied", pickNonEmpty(strings.TrimSpace(scope), "phase"))
	case schema.BudgetExhaustedActionStop:
		if reason != "" {
			return "token budget exhausted and stop policy applied: " + reason
		}
		return fmt.Sprintf("%s exhausted token budget and stop policy applied", pickNonEmpty(strings.TrimSpace(scope), "phase"))
	default:
		return reason
	}
}

func finalPhaseNeedsDeferredSavepoint(m *schema.Mission, phaseIndex int, phaseDef schema.Phase) bool {
	return m != nil && phaseDef.Savepoint && phaseIndex == len(m.Phases)-1 && len(m.VerificationGates) > 0
}

func missionVerificationAlreadyAccepted(missionRun *schema.MissionRun) bool {
	if missionRun == nil || missionRun.CurrentPhase < 0 || missionRun.CurrentPhase >= len(missionRun.Phases) {
		return false
	}
	phase := &missionRun.Phases[missionRun.CurrentPhase]
	if len(phase.VerificationResults) > 0 || strings.TrimSpace(phase.VerificationSummary) != "" || strings.TrimSpace(phase.VerificationStatus) != "" {
		return true
	}
	if len(missionRun.VerificationResults) == 0 && strings.TrimSpace(missionRun.VerificationSummary) == "" {
		return false
	}
	phase.VerificationResults = append([]schema.VerificationGateResult(nil), missionRun.VerificationResults...)
	phase.VerificationSummary = missionRun.VerificationSummary
	if phase.VerificationStatus == "" {
		status := "passed"
		if len(missionRun.VerificationResults) == 0 {
			status = "not_run"
		}
		for _, result := range missionRun.VerificationResults {
			if !result.Passed {
				status = "failed"
				break
			}
		}
		phase.VerificationStatus = status
	}
	if phase.VerificationReason == "" {
		phase.VerificationReason = missionRun.VerificationSummary
	}
	return true
}

func missionAcceptedBoundaryRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun) (*schema.RunRecord, error) {
	if store == nil || missionRun == nil || missionRun.CurrentPhase < 0 || missionRun.CurrentPhase >= len(missionRun.Phases) {
		return nil, nil
	}
	runID := strings.TrimSpace(missionRun.Phases[missionRun.CurrentPhase].RunID)
	if runID == "" {
		return nil, nil
	}
	run, err := store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	return missionrun.ResolveLeafRun(ctx, store, run)
}

func finalAcceptedBoundarySavepointExists(store *storepkg.Store, missionRun *schema.MissionRun, phaseIndex int, runID string) (bool, error) {
	if store == nil || missionRun == nil {
		return false, nil
	}
	records, err := mission.ReadWorkspaceLocalSavepoints(missionRun)
	if err != nil {
		return false, err
	}
	if len(records) == 0 {
		records, err = mission.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
		if err != nil {
			return false, err
		}
	}
	for _, record := range records {
		if record.PhaseIndex != phaseIndex {
			continue
		}
		if strings.TrimSpace(runID) != "" && strings.TrimSpace(record.RunID) != strings.TrimSpace(runID) {
			continue
		}
		return true, nil
	}
	return false, nil
}

func shouldCreateAcceptedBoundarySavepoint(ctx context.Context, store *storepkg.Store, finalRun *schema.RunRecord, phaseDef schema.Phase, resolvedGate string) bool {
	if !phaseDef.Savepoint {
		return false
	}
	switch resolvedGate {
	case schema.PhaseGateHumanApproval:
		return false
	case schema.PhaseGateAuto:
		return !phaseAutoAdvancedReviewFindings(ctx, store, finalRun)
	case schema.PhaseGateQualityGate:
		return !phaseAutoRecoveredReview(store, finalRun)
	case schema.PhaseGateConditional:
		return true
	default:
		return false
	}
}

func shouldAutoAcceptBoundarySavepoint(phaseDef schema.Phase) bool {
	return phaseDef.SavepointAutoAccept == nil || *phaseDef.SavepointAutoAccept
}

func savepointBoundaryPolicyDetail(phaseDef schema.Phase) string {
	switch {
	case phaseDef.SavepointAutoAccept == nil:
		return "default_auto_accept"
	case *phaseDef.SavepointAutoAccept:
		return "explicit_auto_accept"
	default:
		return "explicit_manual_accept"
	}
}

func appendSavepointBoundaryDecision(store *storepkg.Store, missionRun *schema.MissionRun, runID string, decision schema.SupervisoryDecision) error {
	if store == nil || missionRun == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	if decision.TS == "" {
		decision.TS = schema.NowRFC3339(time.Now())
	}
	if decision.RunID == "" {
		decision.RunID = strings.TrimSpace(runID)
	}
	return mission.AppendDecision(store.PathsForRun(&schema.RunRecord{
		WorkspaceID: missionRun.WorkspaceID,
		RunID:       strings.TrimSpace(runID),
	}).DecisionsJSONL, decision)
}

func phaseAutoAdvancedReviewFindings(ctx context.Context, store *storepkg.Store, run *schema.RunRecord) bool {
	if store == nil || run == nil || strings.TrimSpace(run.RunID) == "" {
		return false
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		return false
	}
	for i := len(decisions) - 1; i >= 0; i-- {
		decision := decisions[i]
		if decision.Type != "review_findings_routing" {
			continue
		}
		return decision.Response == "auto_advance"
	}
	return false
}

func phaseAutoRecoveredReview(store *storepkg.Store, run *schema.RunRecord) bool {
	decision, ok := latestQualityGateDecision(store, run)
	return ok && decision.Response == "auto_recover"
}

type phaseCompletionRoutingDecision struct {
	Action                  string  `json:"action"`
	Source                  string  `json:"source"`
	TargetPhase             string  `json:"target_phase"`
	TargetPhaseIndex        int     `json:"target_phase_index"`
	Feedback                string  `json:"feedback"`
	ReworkPrompt            string  `json:"rework_prompt"`
	Justification           string  `json:"justification"`
	Detail                  string  `json:"detail"`
	ProviderVerdictArtifact string  `json:"provider_verdict_artifact"`
	ProviderVerdictStatus   string  `json:"provider_verdict_status"`
	BlockedCode             string  `json:"blocked_code"`
	BlockedReason           string  `json:"blocked_reason"`
	AutoRerouteCount        int     `json:"auto_reroute_count"`
	AutoRerouteLimit        int     `json:"auto_reroute_limit"`
	ResumeGuidance          string  `json:"resume_guidance"`
	AutomationBlockedReason string  `json:"automation_blocked_reason"`
	EvaluatorProceed        *bool   `json:"evaluator_proceed"`
	EvaluatorConfidence     float64 `json:"evaluator_confidence"`
	EvaluatorRecommendation string  `json:"recommendation"`
}

func nextPhaseAutoRerouteCount(missionRun *schema.MissionRun, phaseIndex int, payload phaseCompletionRoutingDecision) int {
	if missionRun == nil {
		return 1
	}
	sourcePhase := ""
	if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		sourcePhase = strings.TrimSpace(missionRun.Phases[phaseIndex].Name)
	}
	targetPhase := strings.TrimSpace(payload.TargetPhase)
	blockedCode := strings.TrimSpace(payload.BlockedCode)
	for _, counter := range missionRun.AutoRerouteCounters {
		if counter.SourcePhaseIndex != phaseIndex || counter.TargetPhaseIndex != payload.TargetPhaseIndex {
			continue
		}
		if strings.TrimSpace(counter.SourcePhase) != sourcePhase || strings.TrimSpace(counter.TargetPhase) != targetPhase {
			continue
		}
		if strings.TrimSpace(counter.BlockedCode) != blockedCode {
			continue
		}
		return counter.Count + 1
	}
	return 1
}

func recordPhaseAutoReroute(missionRun *schema.MissionRun, phaseIndex int, payload phaseCompletionRoutingDecision, nowText string) {
	if missionRun == nil {
		return
	}
	sourcePhase := ""
	if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		sourcePhase = strings.TrimSpace(missionRun.Phases[phaseIndex].Name)
	}
	targetPhase := strings.TrimSpace(payload.TargetPhase)
	blockedCode := strings.TrimSpace(payload.BlockedCode)
	for i := range missionRun.AutoRerouteCounters {
		counter := &missionRun.AutoRerouteCounters[i]
		if counter.SourcePhaseIndex != phaseIndex || counter.TargetPhaseIndex != payload.TargetPhaseIndex {
			continue
		}
		if strings.TrimSpace(counter.SourcePhase) != sourcePhase || strings.TrimSpace(counter.TargetPhase) != targetPhase {
			continue
		}
		if strings.TrimSpace(counter.BlockedCode) != blockedCode {
			continue
		}
		counter.Count++
		counter.LastTriggeredAt = nowText
		return
	}
	missionRun.AutoRerouteCounters = append(missionRun.AutoRerouteCounters, schema.AutoRerouteCounter{
		SourcePhase:      sourcePhase,
		SourcePhaseIndex: phaseIndex,
		TargetPhase:      targetPhase,
		TargetPhaseIndex: payload.TargetPhaseIndex,
		BlockedCode:      blockedCode,
		Count:            1,
		LastTriggeredAt:  nowText,
	})
}

func prunePhaseAutoRerouteCountersForBlockedCode(missionRun *schema.MissionRun, phaseIndex int, blockedCode string) {
	if missionRun == nil || strings.TrimSpace(blockedCode) == "" || len(missionRun.AutoRerouteCounters) == 0 {
		return
	}
	keep := missionRun.AutoRerouteCounters[:0]
	for _, counter := range missionRun.AutoRerouteCounters {
		if counter.SourcePhaseIndex == phaseIndex && strings.TrimSpace(counter.BlockedCode) != strings.TrimSpace(blockedCode) {
			continue
		}
		keep = append(keep, counter)
	}
	missionRun.AutoRerouteCounters = keep
}

func clearPhaseAutoRerouteCounters(missionRun *schema.MissionRun, phaseIndex int) {
	if missionRun == nil || len(missionRun.AutoRerouteCounters) == 0 {
		return
	}
	keep := missionRun.AutoRerouteCounters[:0]
	for _, counter := range missionRun.AutoRerouteCounters {
		if counter.SourcePhaseIndex == phaseIndex {
			continue
		}
		keep = append(keep, counter)
	}
	missionRun.AutoRerouteCounters = keep
}

func updatePhaseRoutingAutoRerouteState(missionRun *schema.MissionRun, phaseIndex int, count, limit int, guidance, blockedReason string) {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) {
		return
	}
	outcome := missionRun.Phases[phaseIndex].RoutingOutcome
	if outcome == nil {
		return
	}
	outcome.AutoRerouteCount = count
	outcome.AutoRerouteLimit = limit
	if strings.TrimSpace(guidance) != "" {
		outcome.ResumeGuidance = strings.TrimSpace(guidance)
	}
	if strings.TrimSpace(blockedReason) != "" {
		outcome.AutomationBlockedReason = strings.TrimSpace(blockedReason)
	}
}

func phaseCompletionPauseReason(payload phaseCompletionRoutingDecision, decision schema.SupervisoryDecision) string {
	if reason := strings.TrimSpace(payload.AutomationBlockedReason); reason != "" {
		return reason
	}
	if reason := strings.TrimSpace(payload.ResumeGuidance); reason != "" {
		return reason
	}
	if reason := strings.TrimSpace(payload.BlockedReason); reason != "" {
		return reason
	}
	if reason := strings.TrimSpace(payload.Justification); reason != "" {
		return reason
	}
	if reason := strings.TrimSpace(decision.Justification); reason != "" {
		return reason
	}
	if reason := strings.TrimSpace(payload.Detail); reason != "" {
		return reason
	}
	if reason := strings.TrimSpace(decision.Detail); reason != "" {
		return reason
	}
	return "phase completion routing paused the mission"
}

func phaseAutoRerouteLimitReachedReason(missionRun *schema.MissionRun, phaseIndex int, payload phaseCompletionRoutingDecision, nextCount int) string {
	sourcePhase := fmt.Sprintf("phase %d", phaseIndex)
	if missionRun != nil && phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) && strings.TrimSpace(missionRun.Phases[phaseIndex].Name) != "" {
		sourcePhase = fmt.Sprintf("phase %q", strings.TrimSpace(missionRun.Phases[phaseIndex].Name))
	}
	targetPhase := "prior phase"
	if strings.TrimSpace(payload.TargetPhase) != "" {
		targetPhase = fmt.Sprintf("phase %q", strings.TrimSpace(payload.TargetPhase))
	}
	blockedCode := strings.TrimSpace(payload.BlockedCode)
	if blockedCode == "" {
		blockedCode = "unknown_blocker"
	}
	return fmt.Sprintf("auto-reroute limit reached after %d/%d attempts for %s -> %s on blocker %q", nextCount-1, payload.AutoRerouteLimit, sourcePhase, targetPhase, blockedCode)
}

func maybeAutoReworkCompletedPhase(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps, missionRun *schema.MissionRun, finalRun *schema.RunRecord, phaseIndex int, nowFn func() time.Time) (bool, error) {
	advance, handled, err := planAutoReworkCompletedPhase(ctx, store, input, deps, missionRun, finalRun, phaseIndex, nowFn)
	if err != nil {
		return false, err
	}
	if !handled {
		return false, nil
	}
	_ = advance
	return true, nil
}

func planAutoReworkCompletedPhase(ctx context.Context, store *storepkg.Store, input ExecuteInput, deps ExecutorDeps, missionRun *schema.MissionRun, finalRun *schema.RunRecord, phaseIndex int, nowFn func() time.Time) (*missionExecutionAdvance, bool, error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	decision, payload, ok := latestPhaseCompletionRoutingDecision(store, finalRun)
	if !ok {
		return nil, false, nil
	}
	action := resolvedPhaseCompletionRoutingAction(decision, payload)
	projectPhaseRoutingOutcomeFromDecision(missionRun, phaseIndex, decision, payload, action)
	prunePhaseAutoRerouteCountersForBlockedCode(missionRun, phaseIndex, payload.BlockedCode)
	switch action {
	case schema.PhaseOnInsufficientAccept:
		return nil, false, nil
	case schema.PhaseOnInsufficientDiscard:
		reason := strings.TrimSpace(payload.Justification)
		if reason == "" {
			reason = strings.TrimSpace(decision.Justification)
		}
		if reason == "" {
			reason = strings.TrimSpace(payload.Detail)
		}
		if reason == "" {
			reason = "phase completion routing discarded the mission"
		}
		if err := discardMissionRun(ctx, store, missionRun, phaseIndex, reason, deps, nowFn); err != nil {
			return nil, false, err
		}
		return &missionExecutionAdvance{Stop: true}, true, nil
	case schema.PhaseOnInsufficientStop:
		reason := strings.TrimSpace(payload.Justification)
		if reason == "" {
			reason = strings.TrimSpace(decision.Justification)
		}
		if reason == "" {
			reason = strings.TrimSpace(payload.Detail)
		}
		if reason == "" {
			reason = "phase completion routing stopped the mission"
		}
		if err := failMissionRun(ctx, store, missionRun, phaseIndex, reason, deps, nowFn); err != nil {
			return nil, false, err
		}
		return &missionExecutionAdvance{Stop: true}, true, nil
	case schema.PhaseRoutingActionPause:
		reason := phaseCompletionPauseReason(payload, decision)
		if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, reason, deps, nowFn); err != nil {
			return nil, false, err
		}
		return &missionExecutionAdvance{Stop: true}, true, nil
	case schema.PhaseOnInsufficientRework:
	default:
		return nil, false, nil
	}
	if payload.TargetPhaseIndex < 0 {
		return nil, false, nil
	}
	if payload.TargetPhaseIndex >= phaseIndex {
		return nil, false, phaseStateError("phase completion rework target must precede the current phase", nil)
	}
	if payload.AutoRerouteLimit > 0 {
		nextCount := nextPhaseAutoRerouteCount(missionRun, phaseIndex, payload)
		updatePhaseRoutingAutoRerouteState(missionRun, phaseIndex, nextCount, payload.AutoRerouteLimit, payload.ResumeGuidance, "")
		if nextCount > payload.AutoRerouteLimit {
			blockedReason := phaseAutoRerouteLimitReachedReason(missionRun, phaseIndex, payload, nextCount)
			updatePhaseRoutingAutoRerouteState(missionRun, phaseIndex, nextCount, payload.AutoRerouteLimit, payload.ResumeGuidance, blockedReason)
			if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, blockedReason, deps, nowFn); err != nil {
				return nil, false, err
			}
			return &missionExecutionAdvance{Stop: true}, true, nil
		}
		recordPhaseAutoReroute(missionRun, phaseIndex, payload, schema.NowRFC3339(nowFn()))
	}
	if !phaseRunBudgetAvailable(missionRun, payload.TargetPhaseIndex) {
		reason := fmt.Sprintf("phase %q retry budget exhausted (%d/%d)", strings.TrimSpace(missionRun.Phases[payload.TargetPhaseIndex].Name), missionRun.Phases[payload.TargetPhaseIndex].RunCount, phaseRetryBudget(missionRun.Phases[payload.TargetPhaseIndex]))
		updatePhaseRoutingAutoRerouteState(missionRun, phaseIndex, 0, 0, payload.ResumeGuidance, reason)
		if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, reason, deps, nowFn); err != nil {
			return nil, false, err
		}
		return &missionExecutionAdvance{Stop: true}, true, nil
	}
	if budgetDecision := autoiteration.BudgetBeforeEvent(missionRun); budgetDecision.Blocked {
		at := schema.NowRFC3339(nowFn())
		autoiteration.RecordStop(missionRun, budgetDecision.Reason, budgetDecision.Detail, at)
		updatePhaseRoutingAutoRerouteState(missionRun, phaseIndex, 0, 0, payload.ResumeGuidance, budgetDecision.Detail)
		if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
			return nil, false, err
		}
		if _, err := pauseMissionRun(ctx, store, missionRun, phaseIndex, schema.PhaseStatusCompleted, schema.MissionRunPausedFailure, budgetDecision.Detail, deps, nowFn); err != nil {
			return nil, false, err
		}
		return &missionExecutionAdvance{Stop: true}, true, nil
	}
	rerouteEvent := autoiteration.Event{
		Mechanism:        schema.AutoIterationMechanismPhaseReroute,
		SourcePhase:      missionRun.Phases[phaseIndex].Name,
		SourcePhaseIndex: phaseIndex,
		TargetPhase:      missionRun.Phases[payload.TargetPhaseIndex].Name,
		TargetPhaseIndex: payload.TargetPhaseIndex,
		BlockedCode:      payload.BlockedCode,
		TriggeredAt:      schema.NowRFC3339(nowFn()),
	}
	autoiteration.RecordEvent(missionRun, rerouteEvent)
	resetMissionPhaseTail(missionRun, payload.TargetPhaseIndex)
	if err := markMissionTransitionPending(ctx, store, missionRun, deps, nowFn); err != nil {
		return nil, false, err
	}
	artifactSources, err := missionArtifactSources(ctx, store, missionRun, payload.TargetPhaseIndex)
	if err != nil {
		return nil, false, err
	}
	if err := writeMissionRunSnapshot(store, missionRun, input.Mission, deps); err != nil {
		return nil, false, err
	}
	return &missionExecutionAdvance{
		NextPhaseIndex:       payload.TargetPhaseIndex,
		ArtifactSources:      artifactSources,
		PhaseFeedback:        strings.TrimSpace(payloadFeedback(payload)),
		PendingAutoIteration: &rerouteEvent,
	}, true, nil
}

func phaseAdvanceFeedback(missionRun *schema.MissionRun, store *storepkg.Store, run *schema.RunRecord) string {
	if missionRun != nil {
		if feedback := strings.TrimSpace(missionRun.PendingFeedback); feedback != "" {
			return feedback
		}
	}
	decision, ok := latestQualityGateDecision(store, run)
	if !ok || decision.Response != "auto_recover" || len(decision.Assessment) == 0 {
		return ""
	}
	var payload struct {
		RecoveryPrompt string `json:"recovery_prompt"`
	}
	if err := json.Unmarshal(decision.Assessment, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.RecoveryPrompt)
}

func latestQualityGateDecision(store *storepkg.Store, run *schema.RunRecord) (schema.SupervisoryDecision, bool) {
	if store == nil || run == nil || strings.TrimSpace(run.RunID) == "" {
		return schema.SupervisoryDecision{}, false
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		return schema.SupervisoryDecision{}, false
	}
	for i := len(decisions) - 1; i >= 0; i-- {
		decision := decisions[i]
		if decision.Type == "phase_quality_gate" {
			return decision, true
		}
	}
	return schema.SupervisoryDecision{}, false
}

func latestPhaseCompletionRoutingDecision(store *storepkg.Store, run *schema.RunRecord) (schema.SupervisoryDecision, phaseCompletionRoutingDecision, bool) {
	if store == nil || run == nil || strings.TrimSpace(run.RunID) == "" {
		return schema.SupervisoryDecision{}, phaseCompletionRoutingDecision{}, false
	}
	decisions, err := mission.ReadDecisions(store.PathsForRun(run).DecisionsJSONL)
	if err != nil {
		return schema.SupervisoryDecision{}, phaseCompletionRoutingDecision{}, false
	}
	for i := len(decisions) - 1; i >= 0; i-- {
		decision := decisions[i]
		if decision.Type != "phase_completion_routing" {
			continue
		}
		payload := phaseCompletionRoutingDecision{TargetPhaseIndex: -1}
		if len(decision.Assessment) > 0 {
			_ = json.Unmarshal(decision.Assessment, &payload)
		}
		return decision, payload, true
	}
	return schema.SupervisoryDecision{}, phaseCompletionRoutingDecision{}, false
}

func resolvedPhaseCompletionRoutingAction(decision schema.SupervisoryDecision, payload phaseCompletionRoutingDecision) string {
	action := strings.TrimSpace(payload.Action)
	if action != "" {
		return action
	}
	switch strings.TrimSpace(decision.Response) {
	case "auto_rework":
		return schema.PhaseOnInsufficientRework
	case schema.PhaseRoutingActionPause:
		return schema.PhaseRoutingActionPause
	case schema.PhaseOnInsufficientAccept, schema.PhaseOnInsufficientDiscard, schema.PhaseOnInsufficientStop:
		return strings.TrimSpace(decision.Response)
	default:
		return ""
	}
}

func payloadFeedback(payload phaseCompletionRoutingDecision) string {
	if strings.TrimSpace(payload.Feedback) != "" {
		return payload.Feedback
	}
	return payload.ReworkPrompt
}

func projectPhaseRoutingOutcomeFromDecision(missionRun *schema.MissionRun, phaseIndex int, decision schema.SupervisoryDecision, payload phaseCompletionRoutingDecision, action string) {
	if missionRun == nil || phaseIndex < 0 || phaseIndex >= len(missionRun.Phases) || strings.TrimSpace(action) == "" {
		return
	}
	outcome := &schema.PhaseRoutingOutcome{
		Source:                  strings.TrimSpace(payload.Source),
		Action:                  action,
		TargetPhase:             strings.TrimSpace(payload.TargetPhase),
		Justification:           pickNonEmpty(payload.Justification, decision.Justification),
		Detail:                  pickNonEmpty(payload.Detail, decision.Detail),
		ProviderVerdictArtifact: strings.TrimSpace(payload.ProviderVerdictArtifact),
		ProviderVerdictStatus:   strings.TrimSpace(payload.ProviderVerdictStatus),
		BlockedCode:             strings.TrimSpace(payload.BlockedCode),
		BlockedReason:           strings.TrimSpace(payload.BlockedReason),
		AutoRerouteCount:        payload.AutoRerouteCount,
		AutoRerouteLimit:        payload.AutoRerouteLimit,
		ResumeGuidance:          strings.TrimSpace(payload.ResumeGuidance),
		AutomationBlockedReason: strings.TrimSpace(payload.AutomationBlockedReason),
		EvaluatorProceed:        payload.EvaluatorProceed,
		EvaluatorConfidence:     payload.EvaluatorConfidence,
		EvaluatorRecommendation: strings.TrimSpace(payload.EvaluatorRecommendation),
	}
	if payload.TargetPhaseIndex >= 0 {
		targetIndex := payload.TargetPhaseIndex
		outcome.TargetPhaseIndex = &targetIndex
	}
	missionRun.Phases[phaseIndex].RoutingOutcome = outcome
}

func failMissionRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseIndex int, reason string, deps ExecutorDeps, nowFn func() time.Time) error {
	if store == nil || missionRun == nil {
		return nil
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		missionRun.Phases[phaseIndex].Status = schema.PhaseStatusFailed
		if runID := strings.TrimSpace(missionRun.Phases[phaseIndex].RunID); runID != "" && store != nil {
			if run, err := store.GetRun(ctx, runID); err == nil {
				applyPhaseRunSnapshot(missionRun, phaseIndex, run)
			}
		}
	}
	clearMissionTransitionState(missionRun)
	missionRun.PendingAction = ""
	missionRun.PendingFeedback = ""
	missionRun.Status = schema.MissionRunFailed
	missionRun.CompletedAt = schema.NowRFC3339(nowFn())
	missionRun.UpdatedAt = missionRun.CompletedAt
	return persistMissionRunState(ctx, store, missionRun, deps)
}

func discardMissionRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseIndex int, reason string, deps ExecutorDeps, nowFn func() time.Time) error {
	if err := failMissionRun(ctx, store, missionRun, phaseIndex, reason, deps, nowFn); err != nil {
		return err
	}
	if missionRun == nil || missionRun.IsolationMode != schema.IsolationWorktree {
		return nil
	}
	missionRun.PromotionStatus = schema.PromotionDiscarded
	missionRun.PromotionBlockedCode = ""
	missionRun.PromotionBlockedReason = ""
	missionRun.SupervisorPID = 0
	missionRun.UpdatedAt = missionRun.CompletedAt
	return persistMissionRunState(ctx, store, missionRun, deps)
}

func validateMissionExecution(store *storepkg.Store, m *schema.Mission, deps ExecutorDeps, requireNewMissionRunID bool) error {
	if err := validateMissionPreparation(store, m, deps, requireNewMissionRunID); err != nil {
		return err
	}
	if deps.PrepareRun == nil {
		return phaseInternalError("missing phase run preparer", nil)
	}
	if deps.ExecuteRunChain == nil && deps.ExecuteRunChainWithHook == nil {
		return phaseInternalError("missing phase run executor", nil)
	}
	if (missionHasCheckpointPolicy(m) || missionHasDriftPolicy(m)) && deps.ExecuteRunChainWithHook == nil {
		return phaseInternalError("missing checkpoint/drift-capable phase run executor", nil)
	}
	if (missionHasCheckpointPolicy(m) || missionHasPausingDriftPolicy(m)) && deps.PrepareContinueRun == nil {
		return phaseInternalError("missing phase continuation preparer", nil)
	}
	if missionHasIntegratePhase(m) && deps.ExecuteIntegratePhase == nil {
		return phaseInternalError("missing integrate phase executor", nil)
	}
	return nil
}

func validateMissionPreparation(store *storepkg.Store, m *schema.Mission, deps ExecutorDeps, requireNewMissionRunID bool) error {
	if store == nil {
		return phaseInternalError("missing store", nil)
	}
	if m == nil {
		return phaseConfigError("missing mission", nil)
	}
	if len(m.Phases) == 0 {
		return phaseConfigError("mission does not define phases", nil)
	}
	if requireNewMissionRunID && deps.NewMissionRunID == nil {
		return phaseInternalError("missing mission run id generator", nil)
	}
	return nil
}

func validateMissionRun(missionRun *schema.MissionRun, m *schema.Mission) error {
	if missionRun == nil {
		return phaseStateError("missing mission run", nil)
	}
	if len(missionRun.Phases) != len(m.Phases) {
		return phaseStateError("mission run phases do not match mission definition", nil)
	}
	if missionRun.CurrentPhase < 0 || missionRun.CurrentPhase >= len(m.Phases) {
		return phaseStateError("mission run current phase is out of range", nil)
	}
	return nil
}

func executorNow(deps ExecutorDeps) func() time.Time {
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return nowFn
}

func executorRunVerificationGates(deps ExecutorDeps) func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
	if deps.RunVerificationGates != nil {
		return deps.RunVerificationGates
	}
	return func(ctx context.Context, m *schema.Mission, workspaceRoot string, gateDeps mission.GateDeps) ([]mission.GateResult, error) {
		if gateDeps.RunCommand == nil {
			gateDeps.RunCommand = executorRunCommand(deps)
		}
		return mission.RunGates(ctx, m, workspaceRoot, gateDeps)
	}
}

func executorRunCommand(deps ExecutorDeps) func(context.Context, string, string) (string, int, error) {
	if deps.RunCommand != nil {
		return deps.RunCommand
	}
	return mission.DefaultRunCommand
}

func writeMissionRunSnapshot(store *storepkg.Store, missionRun *schema.MissionRun, m *schema.Mission, deps ExecutorDeps) error {
	if store == nil || missionRun == nil || m == nil {
		return nil
	}
	return persistMissionSnapshotState(store, missionRun, m, deps)
}

func writeMissionRunArtifactManifest(store *storepkg.Store, missionRun *schema.MissionRun, manifest *mission.ArtifactManifest, deps ExecutorDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	return persistArtifactManifestState(store, missionRun, manifest, deps)
}

func phaseConfiguredEvaluatorSnapshot(cfg schema.Config, m *schema.Mission, providerHint configx.EvaluatorProviderHint) *schema.EvaluatorResolutionSnapshot {
	if m == nil {
		return nil
	}
	snapshot := configx.ResolveMissionEvaluatorSnapshot(cfg, m.Evaluator, providerHint, len(m.Phases))
	return &snapshot
}

func executePhaseRunChain(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, missionRun *schema.MissionRun, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps) (*schema.RunRecord, error) {
	checkpointPolicy := resolveCheckpointPolicy(m, phaseDef)
	driftPolicy := resolveDriftPolicy(m, phaseDef)
	if checkpointPolicy == nil && driftPolicy == nil {
		if deps.ExecuteRunChain != nil {
			return deps.ExecuteRunChain(ctx, store, run)
		}
		if deps.ExecuteRunChainWithHook != nil {
			return deps.ExecuteRunChainWithHook(ctx, store, run, nil)
		}
		return nil, phaseInternalError("phase run executor is required", nil)
	}
	if deps.ExecuteRunChainWithHook == nil {
		return nil, phaseInternalError("hook-capable phase run executor is required", nil)
	}
	nowFn := executorNow(deps)
	hook := func(ctx context.Context, store *storepkg.Store, current *schema.RunRecord) (bool, error) {
		if paused, err := handleDriftAfterRun(ctx, store, missionRun, current, m, phaseDef, phaseIndex, driftPolicy, cfg, workspace, deps, nowFn); err != nil || paused {
			return paused, err
		}
		return handleCheckpointAfterRun(ctx, store, missionRun, current, m, phaseDef, phaseIndex, checkpointPolicy, cfg, workspace, deps, nowFn)
	}
	return deps.ExecuteRunChainWithHook(ctx, store, run, hook)
}

func handleCheckpointAfterRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, policy *schema.CheckpointPolicy, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (bool, error) {
	if policy == nil || missionRun == nil || run == nil {
		return false, nil
	}
	turnCount, err := countTurnsInPhase(ctx, store, run)
	if err != nil {
		return false, err
	}
	fires, reason := evaluateCheckpoint(run, policy, turnCount)
	if !fires {
		return false, nil
	}
	alreadyRecorded, err := checkpointReasonAlreadyRecorded(ctx, store, missionRun, run, phaseIndex, reason)
	if err != nil {
		return false, err
	}
	if alreadyRecorded {
		return false, nil
	}
	action := execution.PickString(strings.TrimSpace(policy.Action), schema.CheckpointActionReview)
	autoDecision := schema.SupervisoryDecision{}
	if action == schema.CheckpointActionAuto {
		var err error
		action, autoDecision, err = evaluateAutoCheckpointAction(ctx, store, missionRun, run, m, phaseDef, phaseIndex, reason, cfg, workspace, deps, nowFn)
		if err != nil {
			return false, err
		}
		if autoDecision.Type != "" {
			appendPhaseBoundaryDecision(store, run, deps, nowFn, autoDecision)
		}
		if action == "continue" {
			return false, nil
		}
	}
	missionRun.CheckpointSeq++
	checkpoint := schema.CheckpointRecord{
		Seq:          missionRun.CheckpointSeq,
		TS:           schema.NowRFC3339(nowFn()),
		RunID:        run.RunID,
		PhaseIndex:   phaseIndex,
		PhaseName:    phaseDef.Name,
		TurnCount:    turnCount,
		Reason:       reason,
		Action:       action,
		ChangedPaths: append([]string(nil), run.ChangedPaths...),
	}
	if run.Result != nil {
		checkpoint.SummaryMD = run.Result.SummaryMD
	}
	if err := appendCheckpointRecord(store, missionRun, checkpoint); err != nil {
		return false, err
	}
	if autoDecision.Type == "" && deps.AppendDecision != nil {
		_ = deps.AppendDecision(store, run, schema.SupervisoryDecision{
			TS:            checkpoint.TS,
			RunID:         run.RunID,
			Response:      "checkpoint_" + checkpoint.Action,
			Justification: checkpoint.Reason,
			PolicyRef:     "checkpoint",
		})
	}
	switch checkpoint.Action {
	case schema.CheckpointActionNotify:
		missionRun.UpdatedAt = checkpoint.TS
		if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
			return false, err
		}
		if deps.NotifyCheckpoint != nil {
			if err := deps.NotifyCheckpoint(ctx, missionRun, checkpoint); err != nil {
				warnLines([]string{fmt.Sprintf("checkpoint notification failed: %v", err)}, deps.Warn)
			}
		}
		return false, nil
	default:
		missionRun.Phases[phaseIndex].RunID = run.RunID
		applyPhaseRunSnapshot(missionRun, phaseIndex, run)
		if _, err := pauseMissionCheckpoint(ctx, store, missionRun, phaseIndex, deps, nowFn); err != nil {
			return false, err
		}
		return true, nil
	}
}

func evaluateAutoCheckpointAction(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, m *schema.Mission, phaseDef schema.Phase, phaseIndex int, reason string, cfg schema.Config, workspace schema.WorkspaceInfo, deps ExecutorDeps, nowFn func() time.Time) (string, schema.SupervisoryDecision, error) {
	if check := computeDeterministicPhaseCompletionCheck(store, run, phaseDef, deps); check != nil {
		return schema.CheckpointActionReview, schema.SupervisoryDecision{
			TS:            schema.NowRFC3339(nowFn()),
			RunID:         run.RunID,
			Type:          "checkpoint_auto_assessment",
			Response:      schema.CheckpointActionReview,
			Justification: "checkpoint auto review found a deterministic completion blocker",
			PolicyRef:     "checkpoint.auto",
			Detail:        pickNonEmpty(check.Prompt, reason),
		}, nil
	}
	if mission.EvaluatorHealthDegraded(missionRun) {
		return schema.CheckpointActionNotify, schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(nowFn()),
			RunID:          run.RunID,
			Type:           "checkpoint_auto_assessment",
			Response:       schema.CheckpointActionNotify,
			Justification:  "checkpoint auto review fell back to notify because evaluator health is degraded",
			PolicyRef:      "evaluator.health",
			Detail:         reason,
			FallbackUsed:   true,
			FallbackReason: "evaluator_degraded:" + pickNonEmpty(mission.EvaluatorHealthDetail(missionRun), "fallback_streak"),
		}, nil
	}

	providerHint := ""
	if run != nil {
		providerHint = run.Provider
	}
	if m == nil {
		return schema.CheckpointActionNotify, schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(nowFn()),
			RunID:          run.RunID,
			Type:           "checkpoint_auto_assessment",
			Response:       schema.CheckpointActionNotify,
			Justification:  "checkpoint auto review fell back to notify because mission context was unavailable",
			PolicyRef:      "checkpoint.auto",
			Detail:         reason,
			FallbackUsed:   true,
			FallbackReason: "missing_mission_context",
		}, nil
	}
	cfg = effectiveMissionEvaluatorConfig(cfg, m, providerHint)
	if !cfg.Evaluator.PhaseCompletion.Enabled {
		return schema.CheckpointActionNotify, schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(nowFn()),
			RunID:          run.RunID,
			Type:           "checkpoint_auto_assessment",
			Response:       schema.CheckpointActionNotify,
			Justification:  "checkpoint auto review fell back to notify because the phase completion evaluator is unavailable",
			PolicyRef:      "checkpoint.auto",
			Detail:         reason,
			FallbackUsed:   true,
			FallbackReason: "phase_completion_unavailable",
		}, nil
	}

	assessment, warningLines, err := runPhaseCompletionAssessment(ctx, store, run, m, phaseDef, phaseIndex, cfg, workspace, deps)
	warnLines(warningLines, deps.Warn)
	if err != nil {
		return schema.CheckpointActionNotify, schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(nowFn()),
			RunID:          run.RunID,
			Type:           "checkpoint_auto_assessment",
			Response:       schema.CheckpointActionNotify,
			Justification:  "checkpoint auto review fell back to notify because the assessment failed",
			PolicyRef:      "checkpoint.auto",
			Detail:         reason,
			FallbackUsed:   true,
			FallbackReason: err.Error(),
		}, nil
	}

	action, justification := checkpointAutoActionFromAssessment(assessment.Result)
	payload, _ := json.Marshal(assessment.Result)
	return action, schema.SupervisoryDecision{
		TS:             schema.NowRFC3339(nowFn()),
		RunID:          run.RunID,
		Type:           "checkpoint_auto_assessment",
		Response:       action,
		Justification:  pickNonEmpty(justification, reason),
		PolicyRef:      "checkpoint.auto",
		Detail:         reason,
		EvaluatorModel: assessment.AssessmentMeta.Model,
		LatencyMS:      int(assessment.AssessmentMeta.Latency / time.Millisecond),
		InputTokens:    assessment.AssessmentMeta.InputTokens,
		OutputTokens:   assessment.AssessmentMeta.OutputTokens,
		Confidence:     assessment.Result.Confidence,
		Assessment:     payload,
	}, nil
}

func checkpointAutoActionFromAssessment(result *evaluator.PhaseCompletionResult) (string, string) {
	if result == nil {
		return schema.CheckpointActionNotify, "checkpoint auto review did not return an assessment"
	}
	for _, violation := range result.ForbiddenCheck.Violations {
		if violation.Severity == evaluator.ViolationSeverityDefinite {
			return schema.CheckpointActionReview, pickNonEmpty(result.Recommendation, "checkpoint auto review found a definite forbidden-action concern")
		}
	}
	for _, missing := range result.OutputVerification.Missing {
		if missing.Critical {
			return schema.CheckpointActionReview, pickNonEmpty(result.Recommendation, "checkpoint auto review found a critical missing output")
		}
	}
	if !result.Proceed {
		return schema.CheckpointActionReview, pickNonEmpty(result.Recommendation, "checkpoint auto review requested human inspection")
	}
	if result.Confidence < phaseCompletionConfidenceThreshold {
		return schema.CheckpointActionNotify, "checkpoint auto review confidence is low; notifying without pausing"
	}
	for _, violation := range result.ForbiddenCheck.Violations {
		if violation.Severity == evaluator.ViolationSeverityPossible {
			return schema.CheckpointActionNotify, pickNonEmpty(result.Recommendation, "checkpoint auto review found a possible forbidden-action concern")
		}
	}
	if len(result.OutputVerification.Missing) > 0 || len(result.Quality.Concerns) > 0 {
		return schema.CheckpointActionNotify, pickNonEmpty(result.Recommendation, "checkpoint auto review found minor follow-up concerns")
	}
	return "continue", pickNonEmpty(result.Recommendation, "checkpoint auto review approved continuing without interruption")
}

func resumeMissionCheckpoint(ctx context.Context, store *storepkg.Store, input ResumeInput, deps ExecutorDeps) (*schema.MissionRun, error) {
	if input.MissionRun == nil {
		return nil, phaseStateError("missing mission run", nil)
	}
	phaseIndex := input.MissionRun.CurrentPhase
	if phaseIndex < 0 || phaseIndex >= len(input.MissionRun.Phases) {
		return nil, phaseStateError("mission checkpoint phase is out of range", nil)
	}
	currentPhase := input.MissionRun.Phases[phaseIndex]
	if strings.TrimSpace(currentPhase.RunID) == "" {
		return nil, phaseStateError("checkpoint-paused mission does not have a resumable phase run", nil)
	}
	targetRun, err := store.GetRun(ctx, currentPhase.RunID)
	if err != nil {
		return nil, err
	}
	latestCheckpoint, err := latestCheckpointRecord(store, input.MissionRun)
	if err != nil {
		return nil, err
	}
	feedback := strings.TrimSpace(input.Feedback)
	markCheckpointContinued := func() error {
		_, err := updateLatestCheckpointResponse(store, input.MissionRun, "continue", feedback)
		return err
	}
	if live.IsDone(targetRun) && feedback == "" {
		input.MissionRun.Status = schema.MissionRunRunning
		input.MissionRun.CompletedAt = ""
		input.MissionRun.PendingAction = ""
		input.MissionRun.PendingFeedback = ""
		finalRun, phasePaused, err := finalizePhaseRun(ctx, store, input.MissionRun, targetRun, input.Mission, input.Mission.Phases[phaseIndex], phaseIndex, input.Config, input.Workspace, deps, executorNow(deps))
		if err != nil {
			return nil, err
		}
		if phasePaused {
			if err := markCheckpointContinued(); err != nil {
				return nil, err
			}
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
		resumed, err := continueAfterCompletedPhase(ctx, store, ExecuteInput{
			Mission:     input.Mission,
			MissionPath: input.MissionRun.MissionPath,
			MissionHash: input.MissionRun.MissionHash,
			Config:      input.Config,
			Workspace:   input.Workspace,
		}, deps, input.MissionRun, finalRun, input.Mission.Phases[phaseIndex], phaseIndex, resolvedArtifacts, executorNow(deps))
		if err != nil {
			return nil, err
		}
		if err := markCheckpointContinued(); err != nil {
			return nil, err
		}
		return resumed, nil
	}
	if deps.PrepareContinueRun == nil {
		return nil, phaseInternalError("missing phase continuation preparer", nil)
	}
	prompt := checkpointResumePrompt(latestCheckpoint, feedback)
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
		if err := markCheckpointContinued(); err != nil {
			return nil, err
		}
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
	resumed, err := continueAfterCompletedPhase(ctx, store, ExecuteInput{
		Mission:     input.Mission,
		MissionPath: input.MissionRun.MissionPath,
		MissionHash: input.MissionRun.MissionHash,
		Config:      input.Config,
		Workspace:   input.Workspace,
	}, deps, input.MissionRun, finalRun, input.Mission.Phases[phaseIndex], phaseIndex, resolvedArtifacts, executorNow(deps))
	if err != nil {
		return nil, err
	}
	if err := markCheckpointContinued(); err != nil {
		return nil, err
	}
	return resumed, nil
}

func applyPhaseFeedback(prompt, feedback string) string {
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		return prompt
	}
	return strings.TrimRight(prompt, "\n") + "\n\n## Resume Guidance\n\n" + feedback + "\n"
}

func capturePhaseArtifacts(store *storepkg.Store, run *schema.RunRecord, phaseDef schema.Phase, deps ExecutorDeps) ([]string, error) {
	if len(phaseDef.Outputs) == 0 {
		return nil, nil
	}
	found := make([]string, 0, len(phaseDef.Outputs))
	artifactDeps := artifactDeps(deps)
	readFile := artifactDeps.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	result := phaseArtifactResult(store, run, readFile, deps.Warn)
	switch phaseDef.Mode {
	case schema.ModeInspect:
		artifacts := map[string]string{}
		if result != nil && result.Artifacts != nil {
			artifacts = result.Artifacts
		}
		delimitedArtifacts := extractDelimitedArtifacts(result, phaseDef.Outputs)
		for _, name := range phaseDef.Outputs {
			path := mission.WorkspaceMissionArtifactPath(run.WorkspaceRoot, run.MissionRunID, name)
			// Inspect mode treats artifact values as inline content,
			// not file-path references.  Skip resolveMutateArtifactReferencePath
			// so that a content string that happens to match an existing
			// filename is not misinterpreted as a path.
			var (
				data []byte
				err  error
				ok   bool
			)
			switch {
			case artifacts[name] != "":
				warnLines([]string{fmt.Sprintf("phase %q recovered inspect artifact %q from provider result artifacts", phaseDef.Name, name)}, deps.Warn)
				data = []byte(artifacts[name])
				ok = true
			case delimitedArtifacts[name] != "":
				warnLines([]string{fmt.Sprintf("phase %q recovered inspect artifact %q from summary_md delimiters", phaseDef.Name, name)}, deps.Warn)
				data = []byte(delimitedArtifacts[name])
				ok = true
			case runObservedWorkspaceArtifact(run, name) && fsFileExists(artifactDeps.FileExists, path):
				warnLines([]string{fmt.Sprintf("phase %q recovered inspect artifact %q from workspace runtime file", phaseDef.Name, name)}, deps.Warn)
				data, err = readFile(path)
				if err != nil {
					return nil, err
				}
				ok = true
			case runtimeArtifactWrittenDuringRun(run, path):
				warnLines([]string{fmt.Sprintf("phase %q recovered inspect artifact %q from runtime artifact written during run", phaseDef.Name, name)}, deps.Warn)
				data, err = readFile(path)
				if err != nil {
					return nil, err
				}
				ok = true
			case len(phaseDef.Outputs) == 1 && result != nil && result.TaskState == schema.TaskDone && strings.TrimSpace(result.SummaryMD) != "":
				warnLines([]string{fmt.Sprintf("phase %q recovered inspect artifact %q from summary_md fallback", phaseDef.Name, name)}, deps.Warn)
				data = []byte(strings.TrimSpace(result.SummaryMD))
				ok = true
			}
			if !ok {
				warnLines([]string{fmt.Sprintf("phase %q did not return inspect artifact %q", phaseDef.Name, name)}, deps.Warn)
				continue
			}
			if err := writeCapturedPhaseArtifact(store, run, phaseDef.Name, name, data, deps); err != nil {
				return nil, err
			}
			found = append(found, name)
		}
	default:
		artifacts := map[string]string{}
		if result != nil && result.Artifacts != nil {
			artifacts = result.Artifacts
		}
		delimitedArtifacts := extractDelimitedArtifacts(result, phaseDef.Outputs)
		for _, name := range phaseDef.Outputs {
			path := mission.WorkspaceMissionArtifactPath(run.WorkspaceRoot, run.MissionRunID, name)
			artifactPath, artifactPathRejected := resolveMutateArtifactReferencePath(run, artifacts[name], artifactDeps.FileExists)
			var (
				data []byte
				err  error
			)
			switch {
			case artifactPath != "":
				path = artifactPath
				warnLines([]string{fmt.Sprintf("phase %q recovered mutate artifact %q from provider artifact path", phaseDef.Name, name)}, deps.Warn)
				data, err = readFile(path)
				if err != nil {
					return nil, err
				}
			case artifactPathRejected:
				warnLines([]string{fmt.Sprintf("phase %q ignored mutate artifact %q from provider result because the referenced path is outside the workspace root", phaseDef.Name, name)}, deps.Warn)
				continue
			case artifacts[name] != "":
				warnLines([]string{fmt.Sprintf("phase %q recovered mutate artifact %q from provider result artifacts", phaseDef.Name, name)}, deps.Warn)
				data = []byte(artifacts[name])
			case delimitedArtifacts[name] != "":
				warnLines([]string{fmt.Sprintf("phase %q recovered mutate artifact %q from summary_md delimiters", phaseDef.Name, name)}, deps.Warn)
				data = []byte(delimitedArtifacts[name])
			case runObservedWorkspaceArtifact(run, name) && fsFileExists(artifactDeps.FileExists, path):
				warnLines([]string{fmt.Sprintf("phase %q recovered mutate artifact %q from workspace runtime file", phaseDef.Name, name)}, deps.Warn)
				data, err = readFile(path)
				if err != nil {
					return nil, err
				}
			case runtimeArtifactWrittenDuringRun(run, path):
				warnLines([]string{fmt.Sprintf("phase %q recovered mutate artifact %q from runtime artifact written during run", phaseDef.Name, name)}, deps.Warn)
				data, err = readFile(path)
				if err != nil {
					return nil, err
				}
			default:
				warnLines([]string{fmt.Sprintf("phase %q did not write mutate artifact %q", phaseDef.Name, name)}, deps.Warn)
				continue
			}
			if err := writeCapturedPhaseArtifact(store, run, phaseDef.Name, name, data, deps); err != nil {
				return nil, err
			}
			found = append(found, name)
		}
	}
	return found, nil
}

func writeCapturedPhaseArtifact(store *storepkg.Store, run *schema.RunRecord, phaseName, name string, data []byte, deps ExecutorDeps) error {
	artifactDeps := artifactDeps(deps)
	if _, err := mission.WriteMissionRuntimeArtifact(run.WorkspaceRoot, run.MissionRunID, name, data, artifactDeps); err != nil {
		return err
	}
	if _, err := mission.WriteRunArtifact(store, run, name, data, artifactDeps); err != nil {
		warnLines([]string{fmt.Sprintf("phase %q persisted artifact %q locally but failed to mirror to state root: %v", phaseName, name, err)}, deps.Warn)
	}
	return nil
}

func resolveMutateArtifactReferencePath(run *schema.RunRecord, value string, exists func(string) bool) (string, bool) {
	value = strings.TrimSpace(value)
	if run == nil || value == "" || strings.ContainsAny(value, "\r\n") {
		return "", false
	}
	workspaceRoot := strings.TrimSpace(run.WorkspaceRoot)
	if workspaceRoot == "" {
		return "", false
	}
	resolvedWorkspaceRoot, err := fsutil.RealPath(workspaceRoot)
	if err != nil || resolvedWorkspaceRoot == "" {
		return "", false
	}
	candidates := []string{value}
	if !filepath.IsAbs(value) {
		candidates = append(candidates, filepath.Join(workspaceRoot, value))
	}
	for _, candidate := range candidates {
		if !fsFileExists(exists, candidate) {
			continue
		}
		resolvedCandidate, err := fsutil.RealPath(candidate)
		if err != nil || resolvedCandidate == "" {
			continue
		}
		if !execution.PathWithinRoot(resolvedWorkspaceRoot, resolvedCandidate) {
			return "", true
		}
		return resolvedCandidate, false
	}
	return "", false
}

func phaseArtifactResult(store *storepkg.Store, run *schema.RunRecord, readFile func(string) ([]byte, error), warn func(string)) *schema.ProviderResult {
	if run == nil {
		return nil
	}
	if run.Result != nil {
		return run.Result
	}
	if readFile == nil {
		readFile = os.ReadFile
	}

	resultPath := strings.TrimSpace(run.ResultPath)
	if resultPath == "" && store != nil {
		resultPath = store.PathsForRun(run).ResultJSON
	}
	if resultPath == "" {
		return nil
	}

	data, err := readFile(resultPath)
	if err != nil {
		return nil
	}

	var result schema.ProviderResult
	if err := json.Unmarshal(data, &result); err != nil {
		warnLines([]string{fmt.Sprintf("phase %q could not parse persisted result for artifact recovery", run.PhaseName)}, warn)
		return nil
	}
	schema.NormalizeProviderResult(&result)
	return &result
}

func extractDelimitedArtifacts(result *schema.ProviderResult, names []string) map[string]string {
	if result == nil || strings.TrimSpace(result.SummaryMD) == "" || len(names) == 0 {
		return nil
	}
	found := make(map[string]string, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		content, ok := extractDelimitedArtifact(result.SummaryMD, name)
		if !ok {
			continue
		}
		found[name] = content
	}
	if len(found) == 0 {
		return nil
	}
	return found
}

func extractDelimitedArtifact(summary, name string) (string, bool) {
	startMarker := fmt.Sprintf("--- BEGIN %s ---", name)
	endMarker := fmt.Sprintf("--- END %s ---", name)
	start := strings.Index(summary, startMarker)
	if start < 0 {
		return "", false
	}
	content := summary[start+len(startMarker):]
	content = strings.TrimPrefix(content, "\r\n")
	content = strings.TrimPrefix(content, "\n")
	end := strings.Index(content, endMarker)
	if end < 0 {
		return "", false
	}
	artifact := content[:end]
	artifact = strings.TrimSuffix(artifact, "\r\n")
	artifact = strings.TrimSuffix(artifact, "\n")
	return artifact, true
}

func runtimeArtifactWrittenDuringRun(run *schema.RunRecord, path string) bool {
	if run == nil || strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	startedAt := runAttemptStartTime(run)
	if startedAt.IsZero() {
		return true
	}
	return !info.ModTime().UTC().Before(startedAt)
}

func runAttemptStartTime(run *schema.RunRecord) time.Time {
	if run == nil {
		return time.Time{}
	}
	for _, candidate := range []string{
		strings.TrimSpace(run.StartedAt),
		strings.TrimSpace(run.CreatedAt),
	} {
		if candidate == "" {
			continue
		}
		if ts, err := time.Parse(time.RFC3339, candidate); err == nil {
			return ts.UTC()
		}
		if ts, err := time.Parse(time.RFC3339Nano, candidate); err == nil {
			return ts.UTC()
		}
	}
	return time.Time{}
}

func pauseMissionRun(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseIndex int, phaseStatus string, missionStatus string, warning string, deps ExecutorDeps, nowFn func() time.Time) (*schema.MissionRun, error) {
	if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		missionRun.Phases[phaseIndex].Status = phaseStatus
	}
	missionRun.CurrentPhase = phaseIndex
	missionRun.Status = missionStatus
	clearMissionTransitionState(missionRun)
	if nowFn == nil {
		nowFn = time.Now
	}
	missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
		return nil, err
	}
	_ = warning
	return missionRun, nil
}

func clearMissionTransitionState(missionRun *schema.MissionRun) {
	if missionRun == nil {
		return
	}
	missionRun.TransitionState = ""
	missionRun.TransitionUpdatedAt = ""
}

func resetMissionPhaseTail(missionRun *schema.MissionRun, startIndex int) {
	if missionRun == nil {
		return
	}
	if startIndex < 0 {
		startIndex = 0
	}
	if startIndex > len(missionRun.Phases) {
		startIndex = len(missionRun.Phases)
	}
	for i := startIndex; i < len(missionRun.Phases); i++ {
		missionRun.Phases[i].Status = schema.PhaseStatusPending
		missionRun.Phases[i].RunID = ""
		clearPhaseRunSnapshot(missionRun, i, true)
		missionRun.Phases[i].ClearDiagnostics()
		missionRun.Phases[i].Artifacts = nil
		missionRun.Phases[i].ProviderVerdicts = nil
		missionRun.Phases[i].RoutingOutcome = nil
		clearPhaseVerification(missionRun, i)
	}
	missionRun.Status = schema.MissionRunRunning
	missionRun.CompletedAt = ""
	missionRun.PendingAction = ""
	missionRun.PendingFeedback = ""
	clearMissionTransitionState(missionRun)
}

func markMissionTransitionPending(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, deps ExecutorDeps, nowFn func() time.Time) error {
	if store == nil || missionRun == nil {
		return nil
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	missionRun.TransitionState = schema.MissionTransitionPhaseHandoffPending
	missionRun.TransitionUpdatedAt = schema.NowRFC3339(nowFn())
	missionRun.UpdatedAt = missionRun.TransitionUpdatedAt
	return persistMissionRunState(ctx, store, missionRun, deps)
}

func heartbeatMissionTransitionPending(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, deps ExecutorDeps, nowFn func() time.Time) error {
	if store == nil || missionRun == nil || missionRun.TransitionState != schema.MissionTransitionPhaseHandoffPending {
		return nil
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	missionRun.TransitionUpdatedAt = schema.NowRFC3339(nowFn())
	missionRun.UpdatedAt = missionRun.TransitionUpdatedAt
	return persistMissionRunState(ctx, store, missionRun, deps)
}

func resolveMissionArtifacts(ctx context.Context, store *storepkg.Store, workspace schema.WorkspaceInfo, sourceWorkspaceRoot, missionRunID string, artifactSources map[string]string, names []string, deps mission.ArtifactDeps) ([]mission.ResolvedArtifact, error) {
	resolved := make([]mission.ResolvedArtifact, 0, len(names))
	for _, name := range names {
		artifact, err := resolveMissionArtifact(ctx, store, workspace, sourceWorkspaceRoot, missionRunID, artifactSources, name, deps)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, artifact)
	}
	return resolved, nil
}

func resolveMissionArtifact(ctx context.Context, store *storepkg.Store, workspace schema.WorkspaceInfo, sourceWorkspaceRoot, missionRunID string, artifactSources map[string]string, name string, deps mission.ArtifactDeps) (mission.ResolvedArtifact, error) {
	fileExists := deps.FileExists
	if fileExists == nil {
		fileExists = fsutil.FileExists
	}
	readFile := deps.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	projectedPath := mission.WorkspaceMissionArtifactPath(workspace.WorkspaceRoot, missionRunID, name)
	if fileExists(projectedPath) {
		content, err := readFile(projectedPath)
		if err != nil {
			return mission.ResolvedArtifact{}, err
		}
		return mission.ResolvedArtifact{
			Name:        name,
			Path:        projectedPath,
			SourceRunID: strings.TrimSpace(artifactSources[name]),
			Content:     content,
		}, nil
	}
	var (
		artifact mission.ResolvedArtifact
		err      error
	)
	if runID := strings.TrimSpace(artifactSources[name]); runID != "" {
		run, err := store.GetRun(ctx, runID)
		if err != nil {
			return mission.ResolvedArtifact{}, err
		}
		artifact, err = mission.ResolveArtifact(ctx, store, run, name, deps)
		if err != nil {
			return mission.ResolvedArtifact{}, err
		}
	} else {
		seedWorkspaceRoot := strings.TrimSpace(sourceWorkspaceRoot)
		if seedWorkspaceRoot == "" {
			seedWorkspaceRoot = workspace.WorkspaceRoot
		}
		artifact, err = mission.ResolveArtifactInWorkspace(ctx, store, seedWorkspaceRoot, nil, name, deps)
		if err != nil {
			return mission.ResolvedArtifact{}, err
		}
	}
	if artifact.Path != projectedPath {
		projectedPath, err = mission.WriteMissionRuntimeArtifact(workspace.WorkspaceRoot, missionRunID, name, artifact.Content, deps)
		if err != nil {
			return mission.ResolvedArtifact{}, err
		}
	}
	artifact.Path = projectedPath
	return artifact, nil
}

func runningMissionResumeIndex(missionRun *schema.MissionRun) int {
	if missionRun == nil || len(missionRun.Phases) == 0 {
		return 0
	}
	startIndex := missionRun.CurrentPhase
	if startIndex < 0 {
		return 0
	}
	if startIndex >= len(missionRun.Phases) {
		return len(missionRun.Phases)
	}
	switch missionRun.Phases[startIndex].Status {
	case schema.PhaseStatusCompleted, schema.PhaseStatusSkipped:
		startIndex++
		for startIndex < len(missionRun.Phases) {
			status := missionRun.Phases[startIndex].Status
			if status != schema.PhaseStatusCompleted && status != schema.PhaseStatusSkipped {
				break
			}
			startIndex++
		}
	}
	return startIndex
}

func missionArtifactSources(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, upto int) (map[string]string, error) {
	sources := map[string]string{}
	if missionRun == nil {
		return sources, nil
	}
	phaseSources := map[string]string{}
	if store != nil {
		manifest, err := mission.LoadArtifactManifestLocalFirst(store, missionRun)
		if err != nil {
			return nil, err
		}
		if upto < 0 || upto > len(missionRun.Phases) {
			upto = len(missionRun.Phases)
		}
		for i := 0; i < upto; i++ {
			updateArtifactSources(phaseSources, missionRun.Phases[i].RunID, missionRun.Phases[i].Artifacts)
		}
		if manifest == nil {
			return phaseSources, nil
		}
		for name, phaseRunID := range phaseSources {
			if manifestRunID := strings.TrimSpace(manifest.RunIDFor(name)); manifestRunID != "" && manifestRunID == phaseRunID {
				sources[name] = manifestRunID
			}
		}
		return sources, nil
	}
	if upto < 0 || upto > len(missionRun.Phases) {
		upto = len(missionRun.Phases)
	}
	for i := 0; i < upto; i++ {
		updateArtifactSources(phaseSources, missionRun.Phases[i].RunID, missionRun.Phases[i].Artifacts)
	}
	return phaseSources, nil
}

func updateArtifactSources(sources map[string]string, runID string, artifacts []string) {
	if sources == nil || strings.TrimSpace(runID) == "" {
		return
	}
	for _, name := range artifacts {
		if strings.TrimSpace(name) == "" {
			continue
		}
		sources[name] = runID
	}
}

func phaseGateArtifacts(inputs []mission.ResolvedArtifact, workspaceRoot, missionRunID string, outputs []string) map[string]mission.ResolvedArtifact {
	artifacts := make(map[string]mission.ResolvedArtifact, len(inputs)+len(outputs))
	for _, artifact := range inputs {
		artifacts[artifact.Name] = artifact
	}
	for _, name := range outputs {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		artifacts[name] = mission.ResolvedArtifact{
			Name: name,
			Path: mission.WorkspaceMissionArtifactPath(workspaceRoot, missionRunID, name),
		}
	}
	return artifacts
}

func fsFileExists(check func(string) bool, path string) bool {
	if check != nil {
		return check(path)
	}
	_, err := os.Stat(path)
	return err == nil
}

func summarizeRunFailure(run *schema.RunRecord) string {
	if run == nil {
		return "phase run failed"
	}
	if run.ErrorMessage != "" {
		return run.ErrorMessage
	}
	if run.Result != nil && run.Result.SummaryMD != "" {
		return run.Result.SummaryMD
	}
	return fmt.Sprintf("phase run ended with %s/%s", run.RuntimeState, run.TaskState)
}

func allowOutsideGit(cfg schema.Config) bool {
	return cfg.ExecutionPolicy.AllowOutsideGit
}

func artifactDeps(deps ExecutorDeps) mission.ArtifactDeps {
	return mission.ArtifactDeps{
		FileExists:      deps.FileExists,
		ReadFile:        deps.ReadFile,
		EnsureDir:       deps.EnsureDir,
		WriteFileAtomic: deps.WriteFileAtomic,
	}
}

func warnLines(lines []string, warn func(string)) {
	if warn == nil {
		return
	}
	for _, line := range lines {
		if line == "" {
			continue
		}
		warn(line)
	}
}

func schemaVerificationResults(results []mission.GateResult) []schema.VerificationGateResult {
	if len(results) == 0 {
		return nil
	}
	converted := make([]schema.VerificationGateResult, 0, len(results))
	for _, result := range results {
		converted = append(converted, schema.VerificationGateResult{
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
	return converted
}

func gitDiff(ctx context.Context, deps ExecutorDeps, workspaceRoot string) string {
	if deps.GitDiff == nil {
		return ""
	}
	value, err := deps.GitDiff(ctx, workspaceRoot)
	if err != nil {
		return ""
	}
	return value
}

func gitDiffStaged(ctx context.Context, deps ExecutorDeps, workspaceRoot string) string {
	if deps.GitDiffStaged == nil {
		return ""
	}
	value, err := deps.GitDiffStaged(ctx, workspaceRoot)
	if err != nil {
		return ""
	}
	return value
}
