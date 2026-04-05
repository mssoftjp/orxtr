package orxtr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/execution"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	"github.com/mssoftjp/orxtr/internal/supervision"
)

const (
	missionReportMarkdownFilename      = "mission-report.md"
	missionReportJSONFilename          = "mission-report.json"
	missionReportDebugMarkdownFilename = "mission-report-debug.md"
	missionReportAttemptCountKind      = "phase_entry_aggregate"
	missionReportRoutingPrecision      = "aggregate"
)

type missionReportOptions struct {
	Debug bool
}

type missionReportPaths struct {
	WorkspaceDir      string
	WorkspaceMarkdown string
	WorkspaceJSON     string
	WorkspaceDebugMD  string
	StateRootDir      string
	StateRootMarkdown string
	StateRootJSON     string
	StateRootDebugMD  string
}

type missionExecutionReport struct {
	GeneratedAt      string                          `json:"generated_at"`
	View             string                          `json:"view,omitempty"`
	Mission          missionExecutionReportMission   `json:"mission"`
	Summary          missionExecutionReportSummary   `json:"summary"`
	Phases           []missionExecutionReportPhase   `json:"phases"`
	Routing          []missionExecutionReportRouting `json:"routing,omitempty"`
	Verification     *missionExecutionVerification   `json:"verification,omitempty"`
	Checkpoints      []CheckpointRecord              `json:"checkpoints,omitempty"`
	Drift            []DriftRecord                   `json:"drift,omitempty"`
	Savepoints       []SavepointRecord               `json:"savepoints,omitempty"`
	PendingSavepoint *PendingSavepointRecord         `json:"pending_savepoint,omitempty"`
	Warnings         []string                        `json:"warnings,omitempty"`
	Artifacts        []missionArtifactRef            `json:"artifacts,omitempty"`
	ActionHint       string                          `json:"action_hint,omitempty"`
	Debug            *missionExecutionReportDebug    `json:"debug,omitempty"`
}

type missionExecutionReportMission struct {
	MissionRunID           string `json:"mission_run_id"`
	MissionPath            string `json:"mission_path,omitempty"`
	Goal                   string `json:"goal,omitempty"`
	Status                 string `json:"status"`
	IsolationMode          string `json:"isolation_mode,omitempty"`
	WorkspaceRoot          string `json:"workspace_root,omitempty"`
	ExecutionWorkspace     string `json:"execution_workspace_root,omitempty"`
	TargetBranch           string `json:"target_branch,omitempty"`
	CandidateBranch        string `json:"candidate_branch,omitempty"`
	PromotionStatus        string `json:"promotion_status,omitempty"`
	PromotionBlockedCode   string `json:"promotion_blocked_code,omitempty"`
	PromotionBlockedReason string `json:"promotion_blocked_reason,omitempty"`
	Detached               bool   `json:"detached,omitempty"`
	ReadRecoveryApplied    bool   `json:"read_recovery_applied,omitempty"`
	CreatedAt              string `json:"created_at,omitempty"`
	UpdatedAt              string `json:"updated_at,omitempty"`
	CompletedAt            string `json:"completed_at,omitempty"`
	InProgressSnapshot     bool   `json:"in_progress_snapshot,omitempty"`
}

type missionExecutionReportSummary struct {
	Outcome              string `json:"outcome,omitempty"`
	ActionHint           string `json:"action_hint,omitempty"`
	PhaseCount           int    `json:"phase_count"`
	CompletedPhaseCount  int    `json:"completed_phase_count,omitempty"`
	WarningCount         int    `json:"warning_count,omitempty"`
	InputTokens          int    `json:"input_tokens,omitempty"`
	OutputTokens         int    `json:"output_tokens,omitempty"`
	TotalTokens          int    `json:"total_tokens,omitempty"`
	TokenUsageReliable   bool   `json:"token_usage_reliable,omitempty"`
	TokenBudgetTotal     int    `json:"token_budget_total,omitempty"`
	TokenBudgetRemaining int    `json:"token_budget_remaining,omitempty"`
	TokenBudgetStatus    string `json:"token_budget_status,omitempty"`
	TokenBudgetReason    string `json:"token_budget_reason,omitempty"`
	DurationSeconds      *int   `json:"duration_seconds,omitempty"`
	DurationHuman        string `json:"duration_human,omitempty"`
	VerificationPassed   int    `json:"verification_passed,omitempty"`
	VerificationFailed   int    `json:"verification_failed,omitempty"`
	VerificationSkipped  int    `json:"verification_skipped,omitempty"`
	VerificationSummary  string `json:"verification_summary,omitempty"`
}

type missionExecutionReportPhase struct {
	Index                int                               `json:"index"`
	Name                 string                            `json:"name"`
	Status               string                            `json:"status"`
	RunID                string                            `json:"run_id,omitempty"`
	Provider             string                            `json:"provider,omitempty"`
	Mode                 string                            `json:"mode,omitempty"`
	Model                string                            `json:"model,omitempty"`
	Effort               string                            `json:"effort,omitempty"`
	TaskState            string                            `json:"task_state,omitempty"`
	Summary              string                            `json:"summary,omitempty"`
	FailureSummary       string                            `json:"failure_summary,omitempty"`
	FailureTriage        *schema.FailureTriageSummary      `json:"failure_triage,omitempty"`
	StallRecovery        *schema.StallRecoverySummary      `json:"stall_recovery,omitempty"`
	InlineIntervention   *schema.InlineInterventionSummary `json:"inline_intervention,omitempty"`
	AttemptCount         int                               `json:"attempt_count,omitempty"`
	AttemptCountKind     string                            `json:"attempt_count_kind,omitempty"`
	StartedAt            string                            `json:"started_at,omitempty"`
	EndedAt              string                            `json:"ended_at,omitempty"`
	DurationMS           int                               `json:"duration_ms,omitempty"`
	ErrorCode            string                            `json:"error_code,omitempty"`
	ErrorMessage         string                            `json:"error_message,omitempty"`
	ExitCode             *int                              `json:"exit_code,omitempty"`
	TurnCount            int                               `json:"turn_count,omitempty"`
	InputTokens          int                               `json:"input_tokens,omitempty"`
	OutputTokens         int                               `json:"output_tokens,omitempty"`
	TotalTokens          int                               `json:"total_tokens,omitempty"`
	TokenUsageReliable   bool                              `json:"token_usage_reliable,omitempty"`
	TokenBudgetTotal     int                               `json:"token_budget_total,omitempty"`
	TokenBudgetRemaining int                               `json:"token_budget_remaining,omitempty"`
	TokenBudgetStatus    string                            `json:"token_budget_status,omitempty"`
	TokenBudgetReason    string                            `json:"token_budget_reason,omitempty"`
	VerificationSummary  string                            `json:"verification_summary,omitempty"`
	VerificationStatus   string                            `json:"verification_status,omitempty"`
	VerificationReason   string                            `json:"verification_reason,omitempty"`
	VerificationResults  []VerificationGateResult          `json:"verification_results,omitempty"`
	ProviderVerdicts     []PhaseArtifactVerdictStatus      `json:"provider_verdicts,omitempty"`
	RoutingOutcome       *PhaseRoutingOutcome              `json:"routing_outcome,omitempty"`
	Artifacts            []missionArtifactRef              `json:"artifacts,omitempty"`
	ChangedPaths         []string                          `json:"changed_paths,omitempty"`
}

type missionExecutionReportRouting struct {
	PhaseName        string               `json:"phase_name,omitempty"`
	PhaseIndex       int                  `json:"phase_index,omitempty"`
	TargetPhase      string               `json:"target_phase,omitempty"`
	TargetPhaseIndex int                  `json:"target_phase_index,omitempty"`
	BlockedCode      string               `json:"blocked_code,omitempty"`
	Count            int                  `json:"count,omitempty"`
	LastTriggeredAt  string               `json:"last_triggered_at,omitempty"`
	HistoryPrecision string               `json:"history_precision"`
	LatestOutcome    *PhaseRoutingOutcome `json:"latest_outcome,omitempty"`
}

type missionExecutionVerification struct {
	Summary string                   `json:"summary,omitempty"`
	Passed  int                      `json:"passed,omitempty"`
	Failed  int                      `json:"failed,omitempty"`
	Skipped int                      `json:"skipped,omitempty"`
	Results []VerificationGateResult `json:"results,omitempty"`
}

type missionExecutionReportDebug struct {
	QuotaStatus         string                        `json:"quota_status,omitempty"`
	QuotaReason         string                        `json:"quota_reason,omitempty"`
	QuotaAction         string                        `json:"quota_action,omitempty"`
	QuotaProvider       string                        `json:"quota_provider,omitempty"`
	QuotaWindow         string                        `json:"quota_window,omitempty"`
	QuotaRemaining      int                           `json:"quota_remaining_percent,omitempty"`
	QuotaThreshold      int                           `json:"quota_threshold_percent,omitempty"`
	QuotaSnapshots      []QuotaSnapshot               `json:"quota_snapshots,omitempty"`
	EvaluatorHealth     *schema.EvaluatorHealthStatus `json:"evaluator_health,omitempty"`
	RecoveryReason      string                        `json:"recovery_reason,omitempty"`
	TransitionState     string                        `json:"transition_state,omitempty"`
	TransitionUpdatedAt string                        `json:"transition_updated_at,omitempty"`
	PendingAction       string                        `json:"pending_action,omitempty"`
	PendingFeedback     string                        `json:"pending_feedback,omitempty"`
	AutoIteration       *schema.AutoIterationState    `json:"auto_iteration,omitempty"`
}

func (a *App) runMissionReport(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission report")
	var jsonOut bool
	var debug bool
	var write bool
	var runID string
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&debug, "debug", false, "Expand the report with shallow debug details")
	fs.BoolVar(&write, "write", false, "Materialize report files under .orxtr/runtime/missions/<id>/report/")
	fs.StringVar(&runID, "run", "", "Select a mission run ID")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission report", fs)
		return 40
	}
	if len(fs.Args()) == 1 && strings.TrimSpace(runID) == "" {
		runID = fs.Args()[0]
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRun, readRecovered, err := loadSelectedMissionRunWithReadRecovery(ctx, store, strings.TrimSpace(runID))
	if err != nil {
		return a.renderError(err)
	}
	if missionRun == nil {
		return a.renderError(Wrap(CodeRunNotFound, "mission run not found", nil))
	}

	paths := missionReportPathsForRun(store, missionRun)
	if !write {
		if report, md, ok := loadCurrentMaterializedMissionReport(paths, missionRun, debug); ok {
			if jsonOut {
				return a.renderMissionReportJSON(report)
			}
			_, _ = io.WriteString(a.stdout, md)
			return 0
		}
	}

	report, md, debugMD, err := a.buildMissionReportArtifacts(ctx, store, missionRun, readRecovered, missionReportOptions{
		Debug: debug,
	})
	if err != nil {
		return a.renderError(err)
	}
	if write {
		if warnings, err := writeMissionReportArtifacts(paths, report, md, debugMD, debug); err != nil {
			return a.renderError(err)
		} else {
			if changed, err := persistMissionReportWarnings(ctx, store, missionRun, warnings); err != nil {
				_, _ = fmt.Fprintf(a.stderr, "warning: failed to persist report warnings to mission state: %v\n", err)
			} else if changed {
				refreshedReport, refreshedMD, refreshedDebugMD, _, err := rebuildAndWriteMissionReport(ctx, store, missionRun, debug)
				if err != nil {
					_, _ = fmt.Fprintf(a.stderr, "warning: failed to refresh workspace-local mission report after warning persistence: %v\n", err)
				} else {
					report = refreshedReport
					md = refreshedMD
					debugMD = refreshedDebugMD
				}
			}
		}
	}
	if jsonOut {
		return a.renderMissionReportJSON(report)
	}
	if debug && debugMD != "" {
		_, _ = io.WriteString(a.stdout, debugMD)
		return 0
	}
	_, _ = io.WriteString(a.stdout, md)
	return 0
}

func (a *App) renderMissionReportJSON(report missionExecutionReport) int {
	if err := json.NewEncoder(a.stdout).Encode(report); err != nil {
		return a.renderError(err)
	}
	return 0
}

func (a *App) buildMissionReportArtifacts(ctx context.Context, store *Store, missionRun *MissionRun, readRecovered bool, opts missionReportOptions) (missionExecutionReport, string, string, error) {
	report, err := buildMissionExecutionReport(ctx, store, missionRun, readRecovered, opts)
	if err != nil {
		return missionExecutionReport{}, "", "", err
	}
	md := renderMissionExecutionReportMarkdown(report, false)
	debugMD := ""
	if opts.Debug {
		debugMD = renderMissionExecutionReportMarkdown(report, true)
	}
	return report, md, debugMD, nil
}

func buildMissionExecutionReport(ctx context.Context, store *Store, missionRun *MissionRun, readRecovered bool, opts missionReportOptions) (missionExecutionReport, error) {
	if missionRun == nil {
		return missionExecutionReport{}, Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	snapshot, err := loadMissionSnapshotForMissionRunLocal(missionRun)
	if err != nil {
		return missionExecutionReport{}, err
	}
	manifest, err := loadMissionArtifactManifestForMissionRunLocal(missionRun)
	if err != nil {
		return missionExecutionReport{}, err
	}
	report := missionExecutionReport{
		GeneratedAt: schema.NowRFC3339(timeNow()),
		View:        "default",
		Mission: missionExecutionReportMission{
			MissionRunID:           missionRun.MissionRunID,
			MissionPath:            missionRun.MissionPath,
			Status:                 missionRun.Status,
			IsolationMode:          missionRun.IsolationMode,
			WorkspaceRoot:          missionRun.WorkspaceRoot,
			ExecutionWorkspace:     missionRun.ExecutionWorkspaceRoot,
			TargetBranch:           missionRun.TargetBranch,
			CandidateBranch:        missionRun.CandidateBranch,
			PromotionStatus:        missionRun.PromotionStatus,
			PromotionBlockedCode:   missionRun.PromotionBlockedCode,
			PromotionBlockedReason: missionRun.PromotionBlockedReason,
			Detached:               missionRun.Detached,
			ReadRecoveryApplied:    readRecovered,
			CreatedAt:              missionRun.CreatedAt,
			UpdatedAt:              missionRun.UpdatedAt,
			CompletedAt:            missionRun.CompletedAt,
			InProgressSnapshot:     !missionRunTerminal(missionRun.Status),
		},
		Summary: missionExecutionReportSummary{
			ActionHint:           strings.TrimSpace(missionShowActionHint(missionRun, nil)),
			PhaseCount:           len(missionRun.Phases),
			CompletedPhaseCount:  missionCompletedPhaseCount(missionRun),
			InputTokens:          missionRun.InputTokens,
			OutputTokens:         missionRun.OutputTokens,
			TotalTokens:          missionRun.TotalTokens,
			TokenUsageReliable:   missionRun.TokenUsageReliable,
			TokenBudgetTotal:     missionRun.TokenBudgetTotal,
			TokenBudgetRemaining: missionRun.TokenBudgetRemaining,
			TokenBudgetStatus:    missionRun.TokenBudgetStatus,
			TokenBudgetReason:    missionRun.TokenBudgetReason,
		},
		ActionHint: strings.TrimSpace(missionShowActionHint(missionRun, nil)),
		Debug: &missionExecutionReportDebug{
			QuotaStatus:         missionRun.QuotaStatus,
			QuotaReason:         missionRun.QuotaReason,
			QuotaAction:         missionRun.QuotaAction,
			QuotaProvider:       missionRun.QuotaProvider,
			QuotaWindow:         missionRun.QuotaWindow,
			QuotaRemaining:      missionRun.QuotaRemainingPercent,
			QuotaThreshold:      missionRun.QuotaThresholdPercent,
			QuotaSnapshots:      append([]QuotaSnapshot(nil), missionRun.QuotaSnapshots...),
			EvaluatorHealth:     missionRun.EvaluatorHealth,
			RecoveryReason:      missionRun.RecoveryReason,
			TransitionState:     missionRun.TransitionState,
			TransitionUpdatedAt: missionRun.TransitionUpdatedAt,
			PendingAction:       missionRun.PendingAction,
			PendingFeedback:     missionRun.PendingFeedback,
			AutoIteration:       missionRun.AutoIteration,
		},
	}
	if opts.Debug {
		report.View = "debug"
	}
	if snapshot != nil {
		report.Mission.Goal = snapshot.Goal
	}
	report.Summary.Outcome = missionReportOutcome(report.Mission, missionRun)
	if duration, human := missionRunDurationSummary(missionRun); duration != nil {
		report.Summary.DurationSeconds = duration
		report.Summary.DurationHuman = human
	}
	if verification := buildMissionExecutionVerification(missionRun.VerificationSummary, missionRun.VerificationResults); verification != nil {
		report.Verification = verification
		report.Summary.VerificationSummary = verification.Summary
		report.Summary.VerificationPassed = verification.Passed
		report.Summary.VerificationFailed = verification.Failed
		report.Summary.VerificationSkipped = verification.Skipped
	}
	report.Artifacts = missionReportArtifactsForRun(missionRun, manifest)
	report.Warnings = missionReportWarnings(missionRun)
	report.Summary.WarningCount = len(report.Warnings)
	report.Phases = buildMissionExecutionReportPhases(ctx, store, missionRun, snapshot, report.Artifacts)
	report.Routing = buildMissionExecutionRouting(missionRun, report.Phases)
	report.PendingSavepoint = missionRun.PendingSavepoint

	loadMissionExecutionReportWorkspaceLocalExtras(missionRun, &report)
	if !opts.Debug {
		report.Debug = pruneMissionExecutionReportDebug(report.Debug)
	}
	return report, nil
}

func buildMissionExecutionVerification(summary string, results []VerificationGateResult) *missionExecutionVerification {
	if strings.TrimSpace(summary) == "" && len(results) == 0 {
		return nil
	}
	view := &missionExecutionVerification{
		Summary: strings.TrimSpace(summary),
		Results: append([]VerificationGateResult(nil), results...),
	}
	for _, result := range results {
		switch {
		case result.Skipped:
			view.Skipped++
		case result.Passed:
			view.Passed++
		default:
			view.Failed++
		}
	}
	return view
}

func buildMissionExecutionReportPhases(ctx context.Context, store *Store, missionRun *MissionRun, snapshot *Mission, artifacts []missionArtifactRef) []missionExecutionReportPhase {
	phases := make([]missionExecutionReportPhase, 0, len(missionRun.Phases))
	configRoot := missionRunConfigRoot(missionRun)
	cfg, _ := LoadConfig(configRoot, ConfigOverrides{})
	for i, phase := range missionRun.Phases {
		var phaseDef Phase
		if snapshot != nil && i < len(snapshot.Phases) {
			phaseDef = snapshot.Phases[i]
		}
		providerName := strings.TrimSpace(execution.PickString(phaseDef.Provider, cfg.DefaultProvider))
		if providerName == "" {
			providerName = schema.ProviderCodex
		}
		item := missionExecutionReportPhase{
			Index:                i,
			Name:                 missionShowPhaseName(phase, phaseDef),
			Status:               phase.Status,
			RunID:                phase.RunID,
			Provider:             providerName,
			Mode:                 strings.TrimSpace(phaseDef.Mode),
			Model:                strings.TrimSpace(execution.PickString(phaseDef.Model, ProviderModel(cfg, providerName))),
			Effort:               strings.TrimSpace(execution.PickString(phaseDef.Effort, ProviderEffort(cfg, providerName))),
			TaskState:            "",
			FailureSummary:       "",
			FailureTriage:        phase.FailureTriage,
			StallRecovery:        phase.StallRecovery,
			InlineIntervention:   phase.InlineIntervention,
			AttemptCount:         missionPhaseAttemptCount(missionRun, phase, i),
			AttemptCountKind:     missionReportAttemptCountKind,
			StartedAt:            phase.StartedAt,
			EndedAt:              phase.EndedAt,
			DurationMS:           phase.DurationMS,
			ErrorCode:            phase.ErrorCode,
			ErrorMessage:         phase.ErrorMessage,
			ExitCode:             phase.ExitCode,
			TurnCount:            phase.TurnCount,
			InputTokens:          phase.InputTokens,
			OutputTokens:         phase.OutputTokens,
			TotalTokens:          phase.TotalTokens,
			TokenUsageReliable:   phase.TokenUsageReliable,
			TokenBudgetTotal:     phase.TokenBudgetTotal,
			TokenBudgetRemaining: phase.TokenBudgetRemaining,
			TokenBudgetStatus:    phase.TokenBudgetStatus,
			TokenBudgetReason:    phase.TokenBudgetReason,
			VerificationSummary:  phase.VerificationSummary,
			VerificationStatus:   phase.VerificationStatus,
			VerificationReason:   phase.VerificationReason,
			VerificationResults:  append([]VerificationGateResult(nil), phase.VerificationResults...),
			ProviderVerdicts:     append([]PhaseArtifactVerdictStatus(nil), phase.ProviderVerdicts...),
			RoutingOutcome:       phase.RoutingOutcome,
			ChangedPaths:         append([]string(nil), phase.ChangedPaths...),
		}
		if phase.HasDiagnosticSummary() {
			item.TaskState = strings.TrimSpace(phase.TaskState)
			item.FailureSummary = strings.TrimSpace(phase.FailureSummary)
		}
		for _, artifact := range artifacts {
			if artifact.RunID == phase.RunID || (artifact.PhaseName != "" && artifact.PhaseName == item.Name) {
				item.Artifacts = append(item.Artifacts, artifact)
			}
		}
		if store != nil && strings.TrimSpace(phase.RunID) != "" {
			run, err := store.GetRun(ctx, phase.RunID)
			if err == nil {
				if recovered, recoverErr := supervision.RecoverRunForRead(ctx, store, run, readDeps()); recoverErr == nil && recovered != nil {
					run = recovered
				}
				item.TaskState = strings.TrimSpace(run.TaskState)
				if run.Result != nil {
					item.Summary = strings.TrimSpace(run.Result.SummaryMD)
				}
			}
		}
		if item.AttemptCount == 0 && phase.Status != schema.PhaseStatusPending {
			item.AttemptCount = 1
		}
		phases = append(phases, item)
	}
	return phases
}

func buildMissionExecutionRouting(missionRun *MissionRun, phases []missionExecutionReportPhase) []missionExecutionReportRouting {
	if missionRun == nil {
		return nil
	}
	items := make([]missionExecutionReportRouting, 0, len(missionRun.AutoRerouteCounters))
	for _, counter := range missionRun.AutoRerouteCounters {
		if counter.Count <= 0 {
			continue
		}
		item := missionExecutionReportRouting{
			PhaseName:        counter.SourcePhase,
			PhaseIndex:       counter.SourcePhaseIndex,
			TargetPhase:      counter.TargetPhase,
			TargetPhaseIndex: counter.TargetPhaseIndex,
			BlockedCode:      counter.BlockedCode,
			Count:            counter.Count,
			LastTriggeredAt:  counter.LastTriggeredAt,
			HistoryPrecision: missionReportRoutingPrecision,
		}
		if counter.SourcePhaseIndex >= 0 && counter.SourcePhaseIndex < len(phases) {
			item.LatestOutcome = phases[counter.SourcePhaseIndex].RoutingOutcome
			if item.PhaseName == "" {
				item.PhaseName = phases[counter.SourcePhaseIndex].Name
			}
		}
		items = append(items, item)
	}
	for i, phase := range phases {
		if phase.RoutingOutcome == nil || phase.RoutingOutcome.Action == "" {
			continue
		}
		found := false
		for _, item := range items {
			if item.PhaseIndex == i {
				found = true
				break
			}
		}
		if found {
			continue
		}
		targetIndex := 0
		if phase.RoutingOutcome.TargetPhaseIndex != nil {
			targetIndex = *phase.RoutingOutcome.TargetPhaseIndex
		}
		items = append(items, missionExecutionReportRouting{
			PhaseName:        phase.Name,
			PhaseIndex:       i,
			TargetPhase:      phase.RoutingOutcome.TargetPhase,
			TargetPhaseIndex: targetIndex,
			BlockedCode:      phase.RoutingOutcome.BlockedCode,
			HistoryPrecision: missionReportRoutingPrecision,
			LatestOutcome:    phase.RoutingOutcome,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].PhaseIndex != items[j].PhaseIndex {
			return items[i].PhaseIndex < items[j].PhaseIndex
		}
		if items[i].TargetPhaseIndex != items[j].TargetPhaseIndex {
			return items[i].TargetPhaseIndex < items[j].TargetPhaseIndex
		}
		return items[i].PhaseName < items[j].PhaseName
	})
	return items
}

func missionReportArtifactsForRun(missionRun *MissionRun, manifest *missionpkg.ArtifactManifest) []missionArtifactRef {
	if missionRun == nil {
		return nil
	}
	executionRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if executionRoot == "" {
		executionRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	phaseForRun := make(map[string]string, len(missionRun.Phases))
	seen := map[string]struct{}{}
	for _, phase := range missionRun.Phases {
		if runID := strings.TrimSpace(phase.RunID); runID != "" {
			phaseForRun[runID] = phase.Name
		}
	}
	items := make([]missionArtifactRef, 0)
	appendArtifact := func(name string, runID string) {
		name = strings.TrimSpace(name)
		runID = strings.TrimSpace(runID)
		if name == "" {
			return
		}
		key := name + "\x00" + runID
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		path := ""
		if executionRoot != "" {
			path = missionpkg.WorkspaceMissionArtifactPath(executionRoot, missionRun.MissionRunID, name)
		}
		items = append(items, missionArtifactRef{
			Name:      name,
			PhaseName: phaseForRun[runID],
			RunID:     runID,
			Path:      path,
		})
	}
	if manifest != nil {
		for _, name := range manifest.Names() {
			appendArtifact(name, manifest.RunIDFor(name))
		}
	}
	for _, phase := range missionRun.Phases {
		for _, name := range phase.Artifacts {
			appendArtifact(name, phase.RunID)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Name != items[j].Name {
			return items[i].Name < items[j].Name
		}
		return items[i].RunID < items[j].RunID
	})
	return items
}

func missionReportWarnings(missionRun *MissionRun) []string {
	if missionRun == nil {
		return nil
	}
	warnings := make([]string, 0, len(missionRun.Warnings)+4)
	seen := map[string]struct{}{}
	appendWarning := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		if _, ok := seen[line]; ok {
			return
		}
		seen[line] = struct{}{}
		warnings = append(warnings, line)
	}
	for _, warning := range missionRun.Warnings {
		appendWarning(warning)
	}
	if !missionRun.TokenUsageReliable && missionRun.TotalTokens > 0 {
		appendWarning("token usage includes estimated values")
	}
	if health := missionRun.EvaluatorHealth; health != nil && strings.TrimSpace(health.LastFallbackReason) != "" {
		appendWarning("evaluator fallback: " + strings.TrimSpace(health.LastFallbackReason))
	}
	if strings.TrimSpace(missionRun.QuotaReason) != "" && missionRun.QuotaStatus != "" {
		appendWarning(fmt.Sprintf("quota %s: %s", missionRun.QuotaStatus, missionRun.QuotaReason))
	}
	return warnings
}

func loadMissionExecutionReportWorkspaceLocalExtras(missionRun *MissionRun, report *missionExecutionReport) {
	if missionRun == nil || report == nil {
		return
	}
	if checkpoints, err := missionpkg.ReadWorkspaceLocalCheckpoints(missionRun); err == nil {
		report.Checkpoints = checkpoints
	}
	if drifts, err := missionpkg.ReadWorkspaceLocalDriftRecords(missionRun); err == nil {
		report.Drift = drifts
	}
	if savepoints, err := missionpkg.ReadWorkspaceLocalSavepoints(missionRun); err == nil {
		report.Savepoints = savepoints
	}
}

func renderMissionExecutionReportMarkdown(report missionExecutionReport, debug bool) string {
	var b strings.Builder
	write := func(format string, args ...any) {
		_, _ = fmt.Fprintf(&b, format, args...)
	}
	write("# Mission Execution Report\n\n")
	write("## Summary\n")
	write("- Mission run: `%s`\n", report.Mission.MissionRunID)
	if report.Mission.MissionPath != "" {
		write("- Mission: `%s`\n", displayPath(report.Mission.MissionPath))
	}
	if report.Mission.Goal != "" {
		write("- Goal: %s\n", summarizeInline(report.Mission.Goal, 140))
	}
	write("- Status: `%s`\n", report.Mission.Status)
	if report.Summary.Outcome != "" {
		write("- Outcome: %s\n", report.Summary.Outcome)
	}
	if report.Mission.CandidateBranch != "" || report.Mission.TargetBranch != "" {
		write("- Branches: `%s` -> `%s`\n", missionReportValue(report.Mission.CandidateBranch, "n/a"), missionReportValue(report.Mission.TargetBranch, "n/a"))
	}
	if report.Mission.PromotionStatus != "" {
		write("- Promotion: `%s`\n", missionPromotionSummary(&MissionRun{
			PromotionStatus:        report.Mission.PromotionStatus,
			PromotionBlockedCode:   report.Mission.PromotionBlockedCode,
			PromotionBlockedReason: report.Mission.PromotionBlockedReason,
		}))
	}
	if report.Summary.DurationHuman != "" {
		write("- Duration: %s\n", report.Summary.DurationHuman)
	}
	if tokens := renderTokenUsageLine(report.Summary.InputTokens, report.Summary.OutputTokens, report.Summary.TotalTokens, report.Summary.TokenUsageReliable); tokens != "" {
		write("- Tokens: %s\n", tokens)
	}
	if budget := renderTokenBudgetLine(report.Summary.TokenBudgetTotal, report.Summary.TokenBudgetRemaining, report.Summary.TokenBudgetStatus, report.Summary.TokenBudgetReason); budget != "" {
		write("- Token budget: %s\n", budget)
	}
	write("- Phases: %d total, %d completed\n", report.Summary.PhaseCount, report.Summary.CompletedPhaseCount)
	if report.ActionHint != "" {
		write("- Next: %s\n", report.ActionHint)
	}
	write("\n## Outcome\n")
	if report.Mission.InProgressSnapshot {
		write("This is an in-progress snapshot generated before the mission reached a terminal state.\n")
	} else {
		write("This report captures the latest terminal snapshot for the mission run.\n")
	}
	if report.Mission.ReadRecoveryApplied {
		write("Read-time recovery repaired stale mission state before this report was built.\n")
	}
	write("\n## Phase Summary\n\n")
	write("| # | Phase | Status | Provider | Attempts | Tokens | Duration |\n")
	write("|---|---|---|---|---:|---:|---|\n")
	for _, phase := range report.Phases {
		write("| %d | %s | `%s` | %s | %d | %d | %s |\n",
			phase.Index+1,
			phase.Name,
			phase.Status,
			missionReportPhaseExecutionLabel(phase),
			phase.AttemptCount,
			phase.TotalTokens,
			missionReportPhaseDuration(phase),
		)
	}
	if len(report.Routing) > 0 {
		write("\n## Notable Events\n")
		for _, route := range report.Routing {
			line := fmt.Sprintf("- %s", missionReportValue(route.PhaseName, fmt.Sprintf("phase %d", route.PhaseIndex+1)))
			if route.Count > 0 {
				line += fmt.Sprintf(": rerouted %d time(s)", route.Count)
			}
			if route.TargetPhase != "" {
				line += fmt.Sprintf(" -> %s", route.TargetPhase)
			}
			if route.BlockedCode != "" {
				line += fmt.Sprintf(" (`%s`)", route.BlockedCode)
			}
			if route.LatestOutcome != nil && strings.TrimSpace(route.LatestOutcome.Action) != "" {
				line += fmt.Sprintf("; latest action `%s`", route.LatestOutcome.Action)
			}
			write("%s\n", line)
		}
	}
	if report.Verification != nil {
		write("\n## Verification Results\n")
		write("- Summary: %s\n", missionReportValue(report.Verification.Summary, "no summary"))
		write("- Passed: %d\n", report.Verification.Passed)
		write("- Failed: %d\n", report.Verification.Failed)
		write("- Skipped: %d\n", report.Verification.Skipped)
		for _, result := range report.Verification.Results {
			status := "failed"
			switch {
			case result.Skipped:
				status = "skipped"
			case result.Passed:
				status = "passed"
			}
			line := fmt.Sprintf("- `%s`: %s", result.Name, status)
			if result.ExitCode != 0 || result.Skipped {
				line += fmt.Sprintf(" (exit=%d)", result.ExitCode)
			}
			if result.SkipReason != "" {
				line += " - " + summarizeInline(result.SkipReason, 120)
			} else if result.Output != "" && !result.Passed {
				line += " - " + summarizeInline(summaryForDisplay(result.Output), 120)
			}
			write("%s\n", line)
		}
	}
	if len(report.Checkpoints) > 0 || len(report.Savepoints) > 0 || report.PendingSavepoint != nil {
		write("\n## Human Interventions\n")
		for _, checkpoint := range report.Checkpoints {
			line := fmt.Sprintf("- Checkpoint #%d in %s", checkpoint.Seq, checkpoint.PhaseName)
			if checkpoint.UserResponse != "" {
				line += " -> " + checkpoint.UserResponse
			}
			if checkpoint.UserFeedback != "" {
				line += ": " + summarizeInline(checkpoint.UserFeedback, 120)
			}
			write("%s\n", line)
		}
		for _, savepoint := range report.Savepoints {
			write("- Savepoint #%d in %s: %s\n", savepoint.Seq, savepoint.PhaseName, summarizeInline(savepoint.Reason, 120))
		}
		if report.PendingSavepoint != nil {
			write("- Pending savepoint in %s: %s\n", report.PendingSavepoint.PhaseName, summarizeInline(report.PendingSavepoint.Reason, 120))
		}
	}
	if len(report.Warnings) > 0 {
		write("\n## Warnings / Trust Modifiers\n")
		for _, warning := range report.Warnings {
			write("- %s\n", warning)
		}
	}
	if report.Mission.PromotionStatus != "" || report.Mission.TargetBranch != "" || report.Mission.CandidateBranch != "" {
		write("\n## Promotion / Branch Result\n")
		if report.Mission.CandidateBranch != "" || report.Mission.TargetBranch != "" {
			write("- Candidate: `%s`\n", missionReportValue(report.Mission.CandidateBranch, "n/a"))
			write("- Target: `%s`\n", missionReportValue(report.Mission.TargetBranch, "n/a"))
		}
		if report.Mission.PromotionStatus != "" {
			write("- Status: `%s`\n", report.Mission.PromotionStatus)
		}
		if report.Mission.PromotionBlockedReason != "" {
			write("- Blocked: %s\n", report.Mission.PromotionBlockedReason)
		}
	}
	if len(report.Artifacts) > 0 {
		write("\n## Artifacts\n")
		for _, artifact := range report.Artifacts {
			line := fmt.Sprintf("- `%s`", artifact.Name)
			if artifact.PhaseName != "" {
				line += fmt.Sprintf(" (%s)", artifact.PhaseName)
			}
			if artifact.Path != "" {
				line += fmt.Sprintf(" -> `%s`", displayPath(artifact.Path))
			}
			write("%s\n", line)
		}
	}
	recoveryReason := ""
	if report.Debug != nil {
		recoveryReason = strings.TrimSpace(report.Debug.RecoveryReason)
	}
	if report.Mission.Status == schema.MissionRunFailed || report.Mission.ReadRecoveryApplied || recoveryReason != "" {
		write("\n## Error / Recovery Appendix\n")
		if recoveryReason != "" {
			write("- Recovery: %s\n", missionRecoveryReasonSummary(recoveryReason))
		}
		for _, phase := range report.Phases {
			reason := missionReportPhaseReason(phase)
			if phase.ErrorCode != "" || phase.ErrorMessage != "" || reason != "" {
				write("- %s", phase.Name)
				if phase.ErrorCode != "" {
					write(": `%s`", phase.ErrorCode)
				}
				if phase.ErrorMessage != "" {
					if phase.ErrorCode != "" {
						write(" - %s", summarizeInline(phase.ErrorMessage, 160))
					} else {
						write(": %s", summarizeInline(phase.ErrorMessage, 160))
					}
				} else if reason != "" {
					if phase.ErrorCode != "" {
						write(" - %s", reason)
					} else {
						write(": %s", reason)
					}
				}
				write("\n")
			}
		}
	}
	if debug && report.Debug != nil {
		write("\n## Debug\n")
		if quotaLine := renderMissionQuotaLine(&MissionRun{
			QuotaStatus:           report.Debug.QuotaStatus,
			QuotaReason:           report.Debug.QuotaReason,
			QuotaAction:           report.Debug.QuotaAction,
			QuotaProvider:         report.Debug.QuotaProvider,
			QuotaWindow:           report.Debug.QuotaWindow,
			QuotaRemainingPercent: report.Debug.QuotaRemaining,
			QuotaThresholdPercent: report.Debug.QuotaThreshold,
		}); quotaLine != "" {
			write("- Quota: %s\n", quotaLine)
		}
		if healthLine := renderEvaluatorHealthLine(report.Debug.EvaluatorHealth); healthLine != "" {
			write("- Evaluator health: %s\n", healthLine)
		}
		if report.Debug.TransitionState != "" {
			write("- Transition: %s\n", missionTransitionStateSummary(report.Debug.TransitionState, report.Debug.TransitionUpdatedAt))
		}
		if report.Debug.PendingAction != "" {
			write("- Pending action: %s\n", report.Debug.PendingAction)
		}
		if summary := renderAutoIterationSummary(report.Debug.AutoIteration); summary != "" {
			write("- Auto-iteration: %s\n", summary)
		}
		if usage := renderAutoIterationTokens(report.Debug.AutoIteration); usage != "" {
			write("- Auto-iteration tokens: %s\n", usage)
		}
		if len(report.Drift) > 0 {
			for _, drift := range report.Drift {
				line := fmt.Sprintf("- Drift #%d in %s: %s", drift.Seq, drift.PhaseName, drift.ActionTaken)
				if drift.Result != nil {
					line += fmt.Sprintf(" [%s %d/5]", drift.Result.Classification, drift.Result.DriftScore)
				}
				write("%s\n", line)
			}
		}
	}
	if report.ActionHint != "" && report.Mission.InProgressSnapshot {
		write("\n## Next Action\n")
		write("- %s\n", report.ActionHint)
	}
	return b.String()
}

func loadMissionSnapshotForMissionRunLocal(missionRun *MissionRun) (*Mission, error) {
	if missionRun == nil {
		return nil, nil
	}
	workspaceRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if workspaceRoot == "" {
		workspaceRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	if workspaceRoot == "" {
		return nil, nil
	}
	return missionpkg.ReadMissionSnapshot(missionpkg.WorkspaceMissionSnapshotPath(workspaceRoot, missionRun.MissionRunID))
}

func loadMissionArtifactManifestForMissionRunLocal(missionRun *MissionRun) (*missionpkg.ArtifactManifest, error) {
	if missionRun == nil {
		return nil, nil
	}
	workspaceRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if workspaceRoot == "" {
		workspaceRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	if workspaceRoot == "" {
		return nil, nil
	}
	return missionpkg.ReadArtifactManifest(missionpkg.WorkspaceMissionArtifactManifestPath(workspaceRoot, missionRun.MissionRunID))
}

func missionReportPathsForRun(store *Store, missionRun *MissionRun) missionReportPaths {
	workspaceRoot := missionRunExecutionRoot(missionRun)
	workspaceDir := ""
	if workspaceRoot != "" && missionRun != nil {
		workspaceDir = filepath.Join(missionpkg.WorkspaceMissionRuntimeDir(workspaceRoot, missionRun.MissionRunID), "report")
	}
	stateRootDir := ""
	if store != nil && missionRun != nil {
		stateRootDir = filepath.Join(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID), "report")
	}
	return missionReportPaths{
		WorkspaceDir:      workspaceDir,
		WorkspaceMarkdown: filepath.Join(workspaceDir, missionReportMarkdownFilename),
		WorkspaceJSON:     filepath.Join(workspaceDir, missionReportJSONFilename),
		WorkspaceDebugMD:  filepath.Join(workspaceDir, missionReportDebugMarkdownFilename),
		StateRootDir:      stateRootDir,
		StateRootMarkdown: filepath.Join(stateRootDir, missionReportMarkdownFilename),
		StateRootJSON:     filepath.Join(stateRootDir, missionReportJSONFilename),
		StateRootDebugMD:  filepath.Join(stateRootDir, missionReportDebugMarkdownFilename),
	}
}

func writeMissionReportArtifacts(paths missionReportPaths, report missionExecutionReport, markdown string, debugMarkdown string, includeDebug bool) ([]string, error) {
	data, err := marshalMissionExecutionReport(report)
	if err != nil {
		return nil, err
	}
	if err := writeWorkspaceMissionReportArtifacts(paths, data, markdown, debugMarkdown, includeDebug); err != nil {
		return nil, err
	}
	var warnings []string
	if strings.TrimSpace(paths.StateRootDir) != "" {
		if err := os.MkdirAll(paths.StateRootDir, 0o700); err != nil {
			warnings = append(warnings, fmt.Sprintf("mission report persisted locally but failed to prepare state-root mirror: %v", err))
		} else {
			if err := fsutil.WriteFileAtomic(paths.StateRootMarkdown, []byte(markdown), 0o600); err != nil {
				warnings = append(warnings, fmt.Sprintf("mission report persisted locally but failed to mirror markdown to state root: %v", err))
			}
			if err := fsutil.WriteFileAtomic(paths.StateRootJSON, data, 0o600); err != nil {
				warnings = append(warnings, fmt.Sprintf("mission report persisted locally but failed to mirror json to state root: %v", err))
			}
			if includeDebug && strings.TrimSpace(debugMarkdown) != "" {
				if err := fsutil.WriteFileAtomic(paths.StateRootDebugMD, []byte(debugMarkdown), 0o600); err != nil {
					warnings = append(warnings, fmt.Sprintf("mission report persisted locally but failed to mirror debug markdown to state root: %v", err))
				}
			}
		}
	}
	return dedupeStrings(warnings), nil
}

func marshalMissionExecutionReport(report missionExecutionReport) ([]byte, error) {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return nil, Wrap(CodeInternal, "marshal mission report", err)
	}
	return append(data, '\n'), nil
}

func writeWorkspaceMissionReportArtifacts(paths missionReportPaths, data []byte, markdown string, debugMarkdown string, includeDebug bool) error {
	if strings.TrimSpace(paths.WorkspaceDir) == "" {
		return Wrap(CodeInternal, "workspace-local report path is unavailable", nil)
	}
	if err := os.MkdirAll(paths.WorkspaceDir, 0o700); err != nil {
		return Wrap(CodeInternal, "create workspace report dir", err)
	}
	if err := fsutil.WriteFileAtomic(paths.WorkspaceMarkdown, []byte(markdown), 0o600); err != nil {
		return Wrap(CodeInternal, "write mission report markdown", err)
	}
	if err := fsutil.WriteFileAtomic(paths.WorkspaceJSON, data, 0o600); err != nil {
		return Wrap(CodeInternal, "write mission report json", err)
	}
	if includeDebug && strings.TrimSpace(debugMarkdown) != "" {
		if err := fsutil.WriteFileAtomic(paths.WorkspaceDebugMD, []byte(debugMarkdown), 0o600); err != nil {
			return Wrap(CodeInternal, "write mission report debug markdown", err)
		}
	}
	return nil
}

func loadCurrentMaterializedMissionReport(paths missionReportPaths, missionRun *MissionRun, debug bool) (missionExecutionReport, string, bool) {
	jsonPath := paths.WorkspaceJSON
	mdPath := paths.WorkspaceMarkdown
	if debug {
		mdPath = paths.WorkspaceDebugMD
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		return missionExecutionReport{}, "", false
	}
	var report missionExecutionReport
	if err := json.Unmarshal(data, &report); err != nil {
		return missionExecutionReport{}, "", false
	}
	if strings.TrimSpace(report.Mission.UpdatedAt) != strings.TrimSpace(missionRun.UpdatedAt) {
		return missionExecutionReport{}, "", false
	}
	md, err := os.ReadFile(mdPath)
	if err != nil {
		return missionExecutionReport{}, "", false
	}
	return report, string(md), true
}

func missionRunTerminal(status string) bool {
	switch strings.TrimSpace(status) {
	case schema.MissionRunCompleted, schema.MissionRunFailed:
		return true
	default:
		return false
	}
}

func missionCompletedPhaseCount(missionRun *MissionRun) int {
	if missionRun == nil {
		return 0
	}
	count := 0
	for _, phase := range missionRun.Phases {
		if phase.Status == schema.PhaseStatusCompleted {
			count++
		}
	}
	return count
}

func missionRunDurationSummary(missionRun *MissionRun) (*int, string) {
	if missionRun == nil {
		return nil, ""
	}
	start, err := time.Parse(time.RFC3339, missionRun.CreatedAt)
	if err != nil {
		return nil, ""
	}
	endText := missionRun.CompletedAt
	if strings.TrimSpace(endText) == "" {
		endText = missionRun.UpdatedAt
	}
	end, err := time.Parse(time.RFC3339, endText)
	if err != nil || end.Before(start) {
		return nil, ""
	}
	seconds := int(end.Sub(start).Seconds())
	return &seconds, formatHumanDuration(end.Sub(start))
}

func missionReportPhaseReason(phase missionExecutionReportPhase) string {
	taskState := strings.TrimSpace(phase.TaskState)
	if taskState == "" || taskState == schema.TaskDone || taskState == schema.TaskInProgress {
		return ""
	}
	reason := strings.TrimSpace(phase.Summary)
	if reason == "" {
		return ""
	}
	text := summarizeInline(summaryForDisplay(reason), 160)
	return taskState + " - " + text
}

func missionPhaseAttemptCount(missionRun *MissionRun, phase PhaseStatus, phaseIndex int) int {
	if missionRun == nil {
		return 0
	}
	if strings.TrimSpace(phase.RunID) == "" && phase.Status == schema.PhaseStatusPending {
		return 0
	}
	count := 1
	for _, counter := range missionRun.AutoRerouteCounters {
		targetMatches := false
		if counter.TargetPhaseIndex == phaseIndex && phaseIndex >= 0 {
			targetMatches = true
		}
		if !targetMatches && strings.TrimSpace(counter.TargetPhase) != "" && strings.TrimSpace(counter.TargetPhase) == strings.TrimSpace(phase.Name) {
			targetMatches = true
		}
		if targetMatches && counter.Count > 0 {
			count += counter.Count
		}
	}
	return count
}

func missionReportOutcome(meta missionExecutionReportMission, missionRun *MissionRun) string {
	switch strings.TrimSpace(meta.Status) {
	case schema.MissionRunCompleted:
		if meta.PromotionStatus == schema.PromotionBlocked && strings.TrimSpace(meta.PromotionBlockedReason) != "" {
			return "mission completed, promotion blocked: " + meta.PromotionBlockedReason
		}
		if meta.PromotionStatus != "" {
			return "mission completed with promotion status " + meta.PromotionStatus
		}
		return "mission completed"
	case schema.MissionRunFailed:
		if missionRun != nil {
			for _, phase := range missionRun.Phases {
				if phase.Status == schema.PhaseStatusFailed && strings.TrimSpace(phase.ErrorCode) != "" {
					return "mission failed in " + phase.Name + " (" + phase.ErrorCode + ")"
				}
			}
		}
		return "mission failed"
	default:
		if strings.TrimSpace(meta.Status) == "" {
			return "mission status unavailable"
		}
		return "mission is currently " + meta.Status
	}
}

func missionReportPhaseExecutionLabel(phase missionExecutionReportPhase) string {
	parts := make([]string, 0, 4)
	if phase.Provider != "" {
		parts = append(parts, phase.Provider)
	}
	if phase.Mode != "" {
		parts = append(parts, phase.Mode)
	}
	if phase.Model != "" {
		parts = append(parts, phase.Model)
	}
	if phase.Effort != "" {
		parts = append(parts, "effort="+phase.Effort)
	}
	if len(parts) == 0 {
		return "n/a"
	}
	return strings.Join(parts, " / ")
}

func missionReportPhaseDuration(phase missionExecutionReportPhase) string {
	if phase.DurationMS > 0 {
		return formatHumanDuration(time.Duration(phase.DurationMS) * time.Millisecond)
	}
	if phase.StartedAt != "" && phase.EndedAt != "" {
		start, errStart := time.Parse(time.RFC3339, phase.StartedAt)
		end, errEnd := time.Parse(time.RFC3339, phase.EndedAt)
		if errStart == nil && errEnd == nil && !end.Before(start) {
			return formatHumanDuration(end.Sub(start))
		}
	}
	return "n/a"
}

func formatHumanDuration(d time.Duration) string {
	if d < time.Second {
		return d.String()
	}
	totalSeconds := int(d.Round(time.Second).Seconds())
	hours := totalSeconds / 3600
	minutes := (totalSeconds % 3600) / 60
	seconds := totalSeconds % 60
	parts := make([]string, 0, 3)
	if hours > 0 {
		parts = append(parts, strconv.Itoa(hours)+"h")
	}
	if minutes > 0 {
		parts = append(parts, strconv.Itoa(minutes)+"m")
	}
	if seconds > 0 || len(parts) == 0 {
		parts = append(parts, strconv.Itoa(seconds)+"s")
	}
	return strings.Join(parts, " ")
}

func missionReportValue(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func pruneMissionExecutionReportDebug(debug *missionExecutionReportDebug) *missionExecutionReportDebug {
	if debug == nil {
		return nil
	}
	pruned := *debug
	pruned.QuotaSnapshots = nil
	if pruned.EvaluatorHealth == nil &&
		pruned.RecoveryReason == "" &&
		pruned.TransitionState == "" &&
		pruned.PendingAction == "" &&
		pruned.QuotaStatus == "" &&
		pruned.AutoIteration == nil &&
		pruned.QuotaReason == "" {
		return nil
	}
	return &pruned
}

func materializeMissionReport(ctx context.Context, store *Store, missionRun *MissionRun, debug bool) error {
	if missionRun == nil {
		return nil
	}
	_, _, _, warnings, err := rebuildAndWriteMissionReport(ctx, store, missionRun, debug)
	if err != nil {
		return err
	}
	changed, err := persistMissionReportWarnings(ctx, store, missionRun, warnings)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	_, _, _, _, err = rebuildAndWriteMissionReport(ctx, store, missionRun, debug)
	return err
}

func materializeMissionReportBestEffort(ctx context.Context, store *Store, missionRun *MissionRun, debug bool) error {
	if missionRun == nil {
		return nil
	}
	if err := materializeMissionReport(ctx, store, missionRun, debug); err != nil {
		warning := "mission report materialization failed: " + strings.TrimSpace(err.Error())
		_, persistErr := persistMissionReportWarnings(ctx, store, missionRun, []string{warning})
		return persistErr
	}
	return nil
}

func persistMissionReportWarnings(ctx context.Context, store *Store, missionRun *MissionRun, warnings []string) (bool, error) {
	if store == nil || missionRun == nil || len(warnings) == 0 {
		return false, nil
	}
	changed := false
	for _, warning := range warnings {
		before := len(missionRun.Warnings)
		appendMissionRunWarning(missionRun, warning)
		if len(missionRun.Warnings) != before {
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	missionRun.UpdatedAt = schema.NowRFC3339(timeNow())
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		return false, err
	}
	return true, nil
}

func rebuildAndWriteMissionReport(ctx context.Context, store *Store, missionRun *MissionRun, debug bool) (missionExecutionReport, string, string, []string, error) {
	if missionRun == nil {
		return missionExecutionReport{}, "", "", nil, nil
	}
	app := NewApp(io.Discard, io.Discard)
	report, markdown, debugMarkdown, err := app.buildMissionReportArtifacts(ctx, store, missionRun, false, missionReportOptions{
		Debug: debug,
	})
	if err != nil {
		return missionExecutionReport{}, "", "", nil, err
	}
	warnings, err := writeMissionReportArtifacts(missionReportPathsForRun(store, missionRun), report, markdown, debugMarkdown, debug)
	if err != nil {
		return missionExecutionReport{}, "", "", nil, err
	}
	return report, markdown, debugMarkdown, warnings, nil
}

func appendMissionRunWarning(missionRun *MissionRun, warning string) {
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

func dedupeStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return out
}
