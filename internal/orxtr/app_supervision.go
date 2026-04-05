package orxtr

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/autoiteration"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/missionrun"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
)

func executionChainDeps(a *App, progress func(supervision.ProgressUpdate)) execution.ChainDeps {
	return executionChainDepsWithHook(a, progress, nil)
}

func executionChainDepsWithHook(a *App, progress func(supervision.ProgressUpdate), onRunCompleted func(context.Context, *Store, *RunRecord) (bool, error)) execution.ChainDeps {
	return execution.ChainDeps{
		LoadConfig: loadRunConfig,
		ExecutePreparedRun: func(ctx context.Context, store *Store, cfg Config, run *RunRecord) error {
			return supervision.ExecutePreparedRun(ctx, store, cfg, run, supervisionExecuteDeps(a, progress))
		},
		PrepareAutoContinue: func(ctx context.Context, store *Store, target *RunRecord) (*RunRecord, []string, error) {
			return execution.PrepareAutoContinue(ctx, store, target, executionAutoContinueDeps(a))
		},
		LoadMissionSnapshot: func(store *Store, run *RunRecord) (*Mission, error) {
			return loadMissionSnapshot(store, run)
		},
		RunVerificationGates: func(ctx context.Context, m *Mission, workspaceRoot string, gateDeps mission.GateDeps) ([]mission.GateResult, error) {
			return mission.RunGates(ctx, m, workspaceRoot, gateDeps)
		},
		PrepareGateRetryContinue: func(ctx context.Context, store *Store, current *RunRecord, results []mission.GateResult) (*RunRecord, []string, error) {
			return prepareGateRetryContinue(ctx, a, store, current, results)
		},
		PrepareGateRetryContinueWithTriage: func(ctx context.Context, store *Store, current *RunRecord, results []mission.GateResult, triage []evaluator.GateTriageAssessment) (*RunRecord, []string, error) {
			return prepareGateRetryContinueWithTriage(ctx, a, store, current, results, triage)
		},
		OnRunCompleted: onRunCompleted,
		AppendDecision: func(store *Store, run *RunRecord, d SupervisoryDecision) error {
			return appendDecisionForRun(store, run, d)
		},
		Warn: func(line string) {
			_, _ = fmt.Fprintln(a.stderr, line)
		},
	}
}

func executionAutoContinueDeps(a *App) execution.PrepareAutoContinueDeps {
	return execution.PrepareAutoContinueDeps{
		LoadConfig: loadRunConfig,
		ContinueWorkspaceInfo: func(target *RunRecord) WorkspaceInfo {
			return continueWorkspaceInfo(target)
		},
		ProviderModel: func(cfg Config, provider string) string {
			return ProviderModel(cfg, provider)
		},
		ProviderEffort: func(cfg Config, provider string) string {
			return ProviderEffort(cfg, provider)
		},
		PrepareRun: func(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, input execution.PrepareInput) (*RunRecord, []string, error) {
			return a.prepareRun(ctx, store, cfg, workspace, input)
		},
		AppendLifecycleEvent: func(store *Store, run *RunRecord, eventType string, payload map[string]any) error {
			return supervision.AppendLifecycleEvent(store, run, eventType, payload)
		},
		UpsertRun: func(ctx context.Context, store *Store, run *RunRecord) error {
			return store.UpsertRun(ctx, run)
		},
		LoadMissionSnapshot: func(store *Store, run *RunRecord) (*Mission, error) {
			return loadMissionSnapshot(store, run)
		},
		AppendDecision: func(store *Store, run *RunRecord, d SupervisoryDecision) error {
			return appendDecisionForRun(store, run, d)
		},
		Now: func() time.Time {
			return timeNow()
		},
	}
}

// loadMissionSnapshot loads a mission JSON snapshot from the run directory.
func loadMissionSnapshot(store *Store, run *RunRecord) (*Mission, error) {
	if run.MissionPath == "" {
		return nil, nil
	}
	if strings.TrimSpace(run.MissionRunID) != "" && strings.TrimSpace(run.WorkspaceRoot) != "" {
		loaded, err := mission.ReadMissionSnapshot(mission.WorkspaceMissionSnapshotPath(run.WorkspaceRoot, run.MissionRunID))
		if err != nil || loaded != nil {
			return loaded, err
		}
	}
	paths := store.PathsForRun(run)
	loaded, err := mission.ReadMissionSnapshot(paths.MissionJSON)
	if err != nil || loaded != nil {
		return loaded, err
	}
	fallback, _, err := mission.LoadAndValidate(run.MissionPath)
	if err != nil {
		return nil, err
	}
	return fallback, nil
}

// appendDecisionForRun appends a supervisory decision to the run's decision log.
func appendDecisionForRun(store *Store, run *RunRecord, d SupervisoryDecision) error {
	paths := store.PathsForRun(run)
	return mission.AppendDecision(paths.DecisionsJSONL, d)
}

// prepareGateRetryContinue builds and persists a retry run after gate failures.
func prepareGateRetryContinue(ctx context.Context, a *App, store *Store, current *RunRecord, results []mission.GateResult) (*RunRecord, []string, error) {
	return prepareGateRetryContinueWithTriage(ctx, a, store, current, results, nil)
}

func prepareGateRetryContinueWithTriage(ctx context.Context, a *App, store *Store, current *RunRecord, results []mission.GateResult, triage []evaluator.GateTriageAssessment) (*RunRecord, []string, error) {
	return prepareGateRetryContinueWithDeps(ctx, store, current, results, triage, executionAutoContinueDeps(a))
}

func prepareGateRetryContinueWithDeps(ctx context.Context, store *Store, current *RunRecord, results []mission.GateResult, triage []evaluator.GateTriageAssessment, deps execution.PrepareAutoContinueDeps) (*RunRecord, []string, error) {
	loadMission := deps.LoadMissionSnapshot
	if loadMission == nil {
		loadMission = func(store *Store, run *RunRecord) (*Mission, error) {
			return loadMissionSnapshot(store, run)
		}
	}
	m, _ := loadMission(store, current)
	prompt := execution.GateRetryPrompt(current, m, results)
	if len(triage) > 0 {
		prompt = execution.GateRetryPromptWithTriage(current, m, results, triage)
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	cfg, err := deps.LoadConfig(current)
	if err != nil {
		return nil, nil, err
	}
	if store != nil && current.MissionRunID != "" {
		missionRun, err := store.GetMissionRun(ctx, current.MissionRunID)
		if err != nil {
			return nil, nil, err
		}
		if missionRun != nil {
			autoiteration.Initialize(missionRun, m)
			decision := autoiteration.BudgetBeforeEvent(missionRun)
			if decision.Blocked {
				at := nowRFC3339(nowFn())
				autoiteration.RecordStop(missionRun, decision.Reason, decision.Detail, at)
				if err := mission.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, mission.ArtifactDeps{}); err != nil {
					return nil, nil, err
				}
				return nil, nil, &autoiteration.BudgetBlockedError{Reason: decision.Reason, Detail: decision.Detail}
			}
		}
	}
	model := current.Model
	if model == "" && deps.ProviderModel != nil {
		model = deps.ProviderModel(cfg, current.Provider)
	}
	effort := current.Effort
	if effort == "" && deps.ProviderEffort != nil {
		effort = deps.ProviderEffort(cfg, current.Provider)
	}
	next, warningLines, err := deps.PrepareRun(ctx, store, cfg, deps.ContinueWorkspaceInfo(current), execution.PrepareInput{
		Prompt:                prompt,
		OriginalPrompt:        execution.OriginalPrompt(current),
		ProviderName:          current.Provider,
		Mode:                  current.Mode,
		RuleSet:               current.RuleSet,
		ContextMode:           cfg.ContextMode,
		Model:                 model,
		Effort:                effort,
		AllowOutsideGit:       current.AllowOutsideGit,
		ContinueSessionID:     current.ProviderSessionID,
		ContinueOfRunID:       current.RunID,
		AutoContinue:          current.AutoContinue,
		AutoContinueLimit:     current.AutoContinueLimit,
		AutoContinueAttempt:   current.AutoContinueAttempt + 1,
		TokenBudgetTotal:      execution.ResolveContinuationTokenBudget(ctx, store, current),
		RunTimeoutSeconds:     current.RunTimeoutSeconds,
		MissionPath:           current.MissionPath,
		SkipVerificationGates: current.SkipVerificationGates,
		MissionRunID:          current.MissionRunID,
		PhaseIndex:            current.PhaseIndex,
		PhaseName:             current.PhaseName,
		SourceWorkspaceRoot:   current.SourceWorkspaceRoot,
		CandidateBranch:       current.CandidateBranch,
		TargetBranch:          current.TargetBranch,
	})
	if err != nil {
		return nil, nil, err
	}
	autoEvent := autoiteration.Event{
		Mechanism:        schema.AutoIterationMechanismGateRetry,
		SourcePhase:      current.PhaseName,
		SourcePhaseIndex: current.PhaseIndex,
		TargetPhase:      current.PhaseName,
		TargetPhaseIndex: current.PhaseIndex,
		TriggeredAt:      nowRFC3339(nowFn()),
	}
	autoiteration.TagRun(next, autoEvent)
	if err := deps.UpsertRun(ctx, store, next); err != nil {
		return nil, nil, err
	}
	if err := recordMissionAutoIterationEvent(ctx, store, current.MissionRunID, autoEvent); err != nil {
		return nil, nil, err
	}
	current.ContinuedByRunID = next.RunID
	current.RecoveryClass = "verification_retry"
	current.UpdatedAt = nowRFC3339(nowFn())
	if err := deps.AppendLifecycleEvent(store, current, "run.gate_retry.scheduled", map[string]any{
		"next_run_id": next.RunID,
		"attempt":     next.AutoContinueAttempt,
	}); err != nil {
		return nil, nil, err
	}
	if err := deps.UpsertRun(ctx, store, current); err != nil {
		return nil, nil, err
	}
	if err := missionrun.AdvancePhaseRun(ctx, store, current, next, nowFn()); err != nil {
		return nil, nil, err
	}
	return next, warningLines, nil
}

func recordMissionAutoIterationEvent(ctx context.Context, store *Store, missionRunID string, event autoiteration.Event) error {
	if store == nil || missionRunID == "" {
		return nil
	}
	missionRun, err := store.GetMissionRun(ctx, missionRunID)
	if err != nil || missionRun == nil {
		return err
	}
	autoiteration.RecordEvent(missionRun, event)
	return mission.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, mission.ArtifactDeps{})
}

func supervisionSpawnDeps() supervision.SpawnDeps {
	return supervision.SpawnDeps{
		Executable: osExecutable,
		OpenFile:   osOpenFile,
		Command:    execCommand,
		LoadRun: func(ctx context.Context, runID string) (*RunRecord, error) {
			store, err := openStore()
			if err != nil {
				return nil, err
			}
			defer func() { _ = store.Close() }()
			return store.GetRun(ctx, runID)
		},
		Sleep: timeSleep,
	}
}

func supervisionRunDeps(a *App) supervision.SuperviseDeps {
	return supervision.SuperviseDeps{
		OpenStore: openStore,
		ExecuteRunChain: func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
			if a.runChainRunner != nil {
				return a.runChainRunner(ctx, store, run)
			}
			return execution.ExecuteRunChain(ctx, store, run, executionChainDeps(a, nil))
		},
		NotifyDetachedRun: func(ctx context.Context, store *Store, run *RunRecord) error {
			return notifyDetachedRun(ctx, store, run)
		},
		Now: timeNow,
		PID: os.Getpid,
	}
}
