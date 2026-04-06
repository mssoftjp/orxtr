package orxtr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/live"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	missionrun "github.com/mssoftjp/orxtr/internal/missionrun"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	"github.com/mssoftjp/orxtr/internal/supervision"
)

type missionShowReport struct {
	ReportRun                     *MissionRun              `json:"mission_run"`
	ReadRecoveryApplied           bool                     `json:"read_recovery_applied,omitempty"`
	Mission                       *Mission                 `json:"mission,omitempty"`
	MissionAutoContinue           int                      `json:"mission_auto_continue"`
	MissionAutoContinueConfigured bool                     `json:"mission_auto_continue_configured"`
	MissionAutoContinueSource     string                   `json:"mission_auto_continue_source,omitempty"`
	MissionTokenBudgetTotal       int                      `json:"mission_token_budget_total"`
	MissionTokenBudgetConfigured  bool                     `json:"mission_token_budget_total_configured"`
	MissionTokenBudgetSource      string                   `json:"mission_token_budget_source,omitempty"`
	Phases                        []missionShowPhase       `json:"phases"`
	Artifacts                     []missionArtifactRef     `json:"artifacts,omitempty"`
	Verification                  *missionVerificationView `json:"verification,omitempty"`
	ActionHint                    string                   `json:"action_hint,omitempty"`
	LatestPromotionAttempt        *PromotionAttempt        `json:"latest_promotion_attempt,omitempty"`
	RepoView                      *missionrun.RepoView     `json:"repo_view,omitempty"`
	LatestCheckpoint              *CheckpointRecord        `json:"latest_checkpoint,omitempty"`
	Checkpoints                   []CheckpointRecord       `json:"checkpoints,omitempty"`
	LatestDrift                   *DriftRecord             `json:"latest_drift,omitempty"`
	Drifts                        []DriftRecord            `json:"drifts,omitempty"`
	LatestSavepoint               *SavepointRecord         `json:"latest_savepoint,omitempty"`
	Savepoints                    []SavepointRecord        `json:"savepoints,omitempty"`
}

type missionShowPhase struct {
	Name                  string                            `json:"name"`
	Status                string                            `json:"status"`
	RunID                 string                            `json:"run_id,omitempty"`
	RunCount              int                               `json:"run_count,omitempty"`
	MaxRuns               int                               `json:"max_runs,omitempty"`
	RunChain              []missionShowRun                  `json:"run_chain,omitempty"`
	Provider              string                            `json:"provider,omitempty"`
	Mode                  string                            `json:"mode,omitempty"`
	Model                 string                            `json:"model,omitempty"`
	Effort                string                            `json:"effort,omitempty"`
	RuleSet               string                            `json:"rule_set,omitempty"`
	Gate                  string                            `json:"gate,omitempty"`
	AutoContinue          bool                              `json:"auto_continue,omitempty"`
	AutoContinueLimit     int                               `json:"auto_continue_limit,omitempty"`
	AutoContinueAttempt   int                               `json:"auto_continue_attempt,omitempty"`
	AutoContinueSource    string                            `json:"auto_continue_source,omitempty"`
	OnInsufficient        string                            `json:"on_insufficient,omitempty"`
	ReworkTarget          string                            `json:"rework_target,omitempty"`
	InsufficientRouting   string                            `json:"insufficient_routing,omitempty"`
	BudgetExhaustedPolicy string                            `json:"budget_exhausted_policy,omitempty"`
	Evaluator             *missionEvaluatorView             `json:"evaluator,omitempty"`
	EvaluatorActivity     string                            `json:"evaluator_activity,omitempty"`
	Inputs                []missionShowInput                `json:"inputs,omitempty"`
	Outputs               []missionShowOutput               `json:"outputs,omitempty"`
	RuntimeState          string                            `json:"runtime_state,omitempty"`
	TaskState             string                            `json:"task_state,omitempty"`
	Summary               string                            `json:"summary,omitempty"`
	FailureSummary        string                            `json:"failure_summary,omitempty"`
	FailureTriage         *schema.FailureTriageSummary      `json:"failure_triage,omitempty"`
	StallRecovery         *schema.StallRecoverySummary      `json:"stall_recovery,omitempty"`
	InlineIntervention    *schema.InlineInterventionSummary `json:"inline_intervention,omitempty"`
	Warnings              []string                          `json:"warnings,omitempty"`
	ErrorCode             string                            `json:"error_code,omitempty"`
	ErrorMessage          string                            `json:"error_message,omitempty"`
	InputTokens           int                               `json:"input_tokens,omitempty"`
	OutputTokens          int                               `json:"output_tokens,omitempty"`
	TotalTokens           int                               `json:"total_tokens,omitempty"`
	TokenUsageReliable    bool                              `json:"token_usage_reliable,omitempty"`
	TokenBudgetTotal      int                               `json:"token_budget_total,omitempty"`
	TokenBudgetRemaining  int                               `json:"token_budget_remaining,omitempty"`
	TokenBudgetStatus     string                            `json:"token_budget_status,omitempty"`
	TokenBudgetReason     string                            `json:"token_budget_reason,omitempty"`
	Verification          *missionVerificationView          `json:"verification,omitempty"`
	VerificationResults   []VerificationGateResult          `json:"verification_results,omitempty"`
	VerificationSummary   string                            `json:"verification_summary,omitempty"`
	Artifacts             []missionArtifactRef              `json:"artifacts,omitempty"`
	ProviderVerdicts      []PhaseArtifactVerdictStatus      `json:"provider_verdicts,omitempty"`
	RoutingOutcome        *PhaseRoutingOutcome              `json:"routing_outcome,omitempty"`
}

type missionShowRun struct {
	RunID         string   `json:"run_id"`
	Provider      string   `json:"provider,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	RuntimeState  string   `json:"runtime_state,omitempty"`
	TaskState     string   `json:"task_state,omitempty"`
	ErrorCode     string   `json:"error_code,omitempty"`
	Summary       string   `json:"summary,omitempty"`
	Effort        string   `json:"effort,omitempty"`
	ChangedPaths  []string `json:"changed_paths,omitempty"`
	ModifiedByRun []string `json:"modified_by_run,omitempty"`
}

type missionShowInput struct {
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	PhaseName string `json:"phase_name,omitempty"`
	RunID     string `json:"run_id,omitempty"`
	Seed      bool   `json:"seed,omitempty"`
	Available bool   `json:"available"`
	Status    string `json:"status,omitempty"`
}

type missionShowOutput struct {
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	RunID     string `json:"run_id,omitempty"`
	Available bool   `json:"available"`
	Status    string `json:"status,omitempty"`
}

type missionShowDeclaredArtifact struct {
	PhaseName   string
	PhaseStatus string
	RunID       string
}

func (a *App) runMissionShow(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission show")
	var jsonOut bool
	var showCheckpoints bool
	var showDrift bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&showCheckpoints, "checkpoints", false, "Include checkpoint history")
	fs.BoolVar(&showDrift, "drift", false, "Include drift history")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission show", fs)
		return 40
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRunID := ""
	if len(fs.Args()) == 1 {
		missionRunID = strings.TrimSpace(fs.Args()[0])
	}
	missionRun, readRecovered, err := loadSelectedMissionRunReadOnly(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	report, err := a.buildMissionShowReport(ctx, store, missionRun, readRecovered, showCheckpoints, showDrift)
	if err != nil {
		return a.renderError(err)
	}
	if err := a.renderMissionShow(report, jsonOut); err != nil {
		return a.renderError(err)
	}
	return 0
}

func (a *App) buildMissionShowReport(ctx context.Context, store *Store, missionRun *MissionRun, readRecovered bool, includeCheckpoints bool, includeDrift bool) (missionShowReport, error) {
	report := missionShowReport{ReportRun: missionRun, ReadRecoveryApplied: readRecovered}
	if missionRun == nil {
		return report, Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	latestPromotion, err := missionpkg.LatestPromotionAttempt(rundir.PromotionJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		return report, err
	}
	report.LatestPromotionAttempt = latestPromotion
	checkpoints, err := missionpkg.ReadCheckpoints(rundir.CheckpointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		return report, err
	}
	if len(checkpoints) > 0 {
		latest := checkpoints[len(checkpoints)-1]
		report.LatestCheckpoint = &latest
		if includeCheckpoints {
			report.Checkpoints = checkpoints
		}
	}
	drifts, err := missionpkg.ReadDriftRecords(rundir.DriftJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		return report, err
	}
	if len(drifts) > 0 {
		latest := drifts[len(drifts)-1]
		report.LatestDrift = &latest
		if includeDrift {
			report.Drifts = drifts
		}
	}
	savepoints, err := missionpkg.ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		return report, err
	}
	if len(savepoints) > 0 {
		latest := savepoints[len(savepoints)-1]
		report.LatestSavepoint = &latest
		report.Savepoints = savepoints
	}

	missionSnapshot, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		return report, err
	}
	report.Mission = missionSnapshot
	report.MissionAutoContinue = missionpkg.ResolveMissionMaxAutoContinue(missionSnapshot, nil)
	report.MissionAutoContinueSource = missionpkg.MissionMaxAutoContinueSource(missionSnapshot, nil)
	report.MissionAutoContinueConfigured = strings.TrimSpace(report.MissionAutoContinueSource) != ""
	report.MissionTokenBudgetTotal = missionpkg.ResolveMissionTokenBudgetTotal(missionSnapshot, nil)
	report.MissionTokenBudgetSource = missionpkg.MissionTokenBudgetSource(missionSnapshot, nil)
	report.MissionTokenBudgetConfigured = strings.TrimSpace(report.MissionTokenBudgetSource) != ""
	report.Artifacts = missionArtifactsForRun(ctx, store, missionRun, missionSnapshot)
	cfg, cfgErr := LoadConfig(missionRunConfigRoot(missionRun), ConfigOverrides{})
	haveMissionConfig := cfgErr == nil
	report.Phases = make([]missionShowPhase, 0, len(missionRun.Phases))
	availableInputs := make(map[string]missionArtifactRef)
	declaredOutputs := make(map[string]missionShowDeclaredArtifact)
	configRoot := missionRunConfigRoot(missionRun)
	executionRoot := missionRunExecutionRoot(missionRun)

	for i, phase := range missionRun.Phases {
		var phaseDef Phase
		if missionSnapshot != nil && i < len(missionSnapshot.Phases) {
			phaseDef = missionSnapshot.Phases[i]
		}
		item := missionShowPhase{
			Name:                  missionShowPhaseName(phase, phaseDef),
			Status:                phase.Status,
			RunID:                 phase.RunID,
			RunCount:              phase.RunCount,
			MaxRuns:               phase.MaxRuns,
			Provider:              strings.TrimSpace(phaseDef.Provider),
			Mode:                  strings.TrimSpace(phaseDef.Mode),
			Model:                 strings.TrimSpace(phaseDef.Model),
			Effort:                strings.TrimSpace(phaseDef.Effort),
			RuleSet:               strings.TrimSpace(phaseDef.RuleSet),
			Gate:                  missionShowGate(missionSnapshot, phaseDef.Gate),
			OnInsufficient:        strings.TrimSpace(phaseDef.OnInsufficient),
			ReworkTarget:          strings.TrimSpace(phaseDef.ReworkTarget),
			InsufficientRouting:   missionValidationInsufficientRouting(phaseDef),
			BudgetExhaustedPolicy: missionpkg.ConfiguredBudgetExhaustedPolicy(missionSnapshot, phaseDef),
			Inputs:                missionShowInputs(configRoot, phaseDef.Inputs, availableInputs, declaredOutputs),
			InputTokens:           phase.InputTokens,
			OutputTokens:          phase.OutputTokens,
			TotalTokens:           phase.TotalTokens,
			TokenUsageReliable:    phase.TokenUsageReliable,
			TokenBudgetTotal:      phase.TokenBudgetTotal,
			TokenBudgetRemaining:  phase.TokenBudgetRemaining,
			TokenBudgetStatus:     phase.TokenBudgetStatus,
			TokenBudgetReason:     phase.TokenBudgetReason,
			Verification:          missionVerificationViewForPhase(ctx, store, phase),
			VerificationResults:   append([]VerificationGateResult(nil), phase.VerificationResults...),
			VerificationSummary:   phase.VerificationSummary,
			ProviderVerdicts:      append([]PhaseArtifactVerdictStatus(nil), phase.ProviderVerdicts...),
			RoutingOutcome:        phase.RoutingOutcome,
			TaskState:             "",
			FailureSummary:        "",
			FailureTriage:         phase.FailureTriage,
			StallRecovery:         phase.StallRecovery,
			InlineIntervention:    phase.InlineIntervention,
		}
		if phase.HasDiagnosticSummary() {
			item.TaskState = strings.TrimSpace(phase.TaskState)
			item.FailureSummary = strings.TrimSpace(phase.FailureSummary)
		}
		autoContinue := buildMissionPhaseAutoContinueSummary(missionSnapshot, phaseDef, nil)
		item.AutoContinue = autoContinue.Enabled
		item.AutoContinueLimit = autoContinue.Limit
		item.AutoContinueAttempt = autoContinue.Attempt
		item.AutoContinueSource = autoContinue.Source
		var run *RunRecord
		for _, artifact := range report.Artifacts {
			if artifact.RunID == phase.RunID {
				item.Artifacts = append(item.Artifacts, artifact)
			}
		}
		if phase.RunID == "" {
			if evaluator := missionEvaluatorViewForStoredPhase(phase); evaluator != nil {
				item.Evaluator = evaluator
			} else if haveMissionConfig {
				evaluator := missionEvaluatorViewForPhase(cfg, missionSnapshot, phaseDef, nil)
				item.Evaluator = &evaluator
			}
			item.Outputs = missionShowOutputs(executionRoot, missionRun.MissionRunID, phaseDef.Outputs, item.Artifacts, phase.Status, nil, nil)
			report.Phases = append(report.Phases, item)
			for _, output := range phaseDef.Outputs {
				name := strings.TrimSpace(output)
				if name == "" {
					continue
				}
				declaredOutputs[name] = missionShowDeclaredArtifact{
					PhaseName:   item.Name,
					PhaseStatus: phase.Status,
					RunID:       phase.RunID,
				}
			}
			continue
		}
		run, err = store.GetRun(ctx, phase.RunID)
		if err != nil {
			return report, err
		}
		run, err = supervision.RecoverRunForRead(ctx, store, run, readDeps())
		if err != nil {
			return report, err
		}
		item.Provider = run.Provider
		item.Mode = run.Mode
		item.Model = run.Model
		item.Effort = run.Effort
		item.RuleSet = run.RuleSet
		autoContinue = buildMissionPhaseAutoContinueSummary(missionSnapshot, phaseDef, run)
		item.AutoContinue = autoContinue.Enabled
		item.AutoContinueLimit = autoContinue.Limit
		item.AutoContinueAttempt = autoContinue.Attempt
		item.AutoContinueSource = autoContinue.Source
		item.RuntimeState = run.RuntimeState
		item.TaskState = run.TaskState
		item.ErrorCode = run.ErrorCode
		item.ErrorMessage = run.ErrorMessage
		if run.Result != nil {
			item.Summary = run.Result.SummaryMD
			item.Warnings = append(item.Warnings, run.Result.Warnings...)
		}
		if strings.TrimSpace(phase.FailureSummary) != "" {
			item.FailureSummary = strings.TrimSpace(phase.FailureSummary)
		}
		if evaluator := missionEvaluatorViewForStoredPhase(phase); evaluator != nil {
			item.Evaluator = evaluator
		} else if haveMissionConfig {
			evaluator := missionEvaluatorViewForPhase(cfg, missionSnapshot, phaseDef, run)
			item.Evaluator = &evaluator
		}
		if phase.HasDiagnosticSummary() {
			item.EvaluatorActivity = ""
		} else {
			item.EvaluatorActivity = missionRunPhaseEvaluatorSummary(ctx, store, phase, phaseDef, missionSnapshot, cfg, haveMissionConfig).Summary
		}
		item.RunChain, err = missionShowRunChain(ctx, store, run)
		if err != nil {
			return report, err
		}
		item.Outputs = missionShowOutputs(executionRoot, missionRun.MissionRunID, phaseDef.Outputs, item.Artifacts, phase.Status, run, item.RunChain)
		report.Phases = append(report.Phases, item)
		for _, artifact := range item.Artifacts {
			availableInputs[artifact.Name] = artifact
		}
		for _, output := range phaseDef.Outputs {
			name := strings.TrimSpace(output)
			if name == "" {
				continue
			}
			declaredOutputs[name] = missionShowDeclaredArtifact{
				PhaseName:   item.Name,
				PhaseStatus: phase.Status,
				RunID:       phase.RunID,
			}
		}
	}

	report.ActionHint = missionShowActionHint(missionRun, report.Phases)
	report.Verification = missionVerificationViewForMissionRun(ctx, store, missionRun)
	if repoView, err := buildMissionRepoView(ctx, store, WorkspaceInfo{
		WorkspaceID: missionRun.WorkspaceID,
		RepoID:      strings.TrimSpace(missionRun.RepoID),
	}, []*MissionRun{missionRun}); err == nil {
		report.RepoView = repoView
	}
	return report, nil
}

func (a *App) renderMissionShow(report missionShowReport, jsonOut bool) error {
	if jsonOut {
		return json.NewEncoder(a.stdout).Encode(report)
	}
	if report.ReportRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}

	s := a.style
	_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Mission"), displayPath(report.ReportRun.MissionPath))
	_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Mission run"), report.ReportRun.MissionRunID)
	if report.ReportRun.RepoID != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Repository"), report.ReportRun.RepoID)
	}
	if report.ReportRun.IsolationMode != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Isolation"), report.ReportRun.IsolationMode)
	}
	if report.ReportRun.SourceWorkspaceRoot != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Source workspace"), displayPath(report.ReportRun.SourceWorkspaceRoot))
	}
	if report.ReportRun.ExecutionWorkspaceRoot != "" && report.ReportRun.ExecutionWorkspaceRoot != report.ReportRun.SourceWorkspaceRoot {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Execution workspace"), displayPath(report.ReportRun.ExecutionWorkspaceRoot))
	}
	if reason := strings.TrimSpace(report.ReportRun.RecoveryReason); reason != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Recovery"), missionRecoveryReasonSummary(reason))
	}
	if state := strings.TrimSpace(report.ReportRun.TransitionState); state != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Transition"), missionTransitionStateSummary(state, report.ReportRun.TransitionUpdatedAt))
	}
	if report.ReportRun.TargetBranch != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Target branch"), report.ReportRun.TargetBranch)
	}
	if report.ReportRun.CandidateBranch != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Candidate branch"), report.ReportRun.CandidateBranch)
	}
	if report.ReportRun.PromotionStatus != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Promotion"), missionPromotionSummary(report.ReportRun))
	}
	for _, warning := range report.ReportRun.Warnings {
		warning = strings.TrimSpace(warning)
		if warning == "" {
			continue
		}
		_, _ = fmt.Fprintf(a.stdout, "%s %s\n", s.Warning("Warning:"), warning)
	}
	if report.LatestPromotionAttempt != nil {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Promotion attempt"), promotionAttemptSummary(report.LatestPromotionAttempt))
		for _, detail := range promotionAttemptDetailLines(report.LatestPromotionAttempt) {
			_, _ = fmt.Fprintf(a.stdout, "  %s\n", detail)
		}
		if len(report.LatestPromotionAttempt.VerificationNotes) > 0 {
			for _, note := range report.LatestPromotionAttempt.VerificationNotes {
				_, _ = fmt.Fprintf(a.stdout, "  %s\n", note)
			}
		}
	}
	renderRepoViewSection(a.stdout, s, report.RepoView, report.ReportRun.MissionRunID)
	_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Status"), missionRunStatusSummary(report.ReportRun))
	if report.ReadRecoveryApplied {
		_, _ = fmt.Fprintf(a.stdout, "%s: repaired mission state during this read\n", s.Bold("Read recovery"))
	}
	if report.ReportRun.Detached {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Detached"), missionRunDetachedSummary(report.ReportRun))
	}
	if report.ActionHint != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Action"), report.ActionHint)
	}
	if report.MissionAutoContinueConfigured {
		_, _ = fmt.Fprintf(a.stdout, "%s: %d provider continuation attempts by default", s.Bold("Auto-continue"), report.MissionAutoContinue)
		if strings.TrimSpace(report.MissionAutoContinueSource) != "" {
			_, _ = fmt.Fprintf(a.stdout, " (%s)", report.MissionAutoContinueSource)
		}
		_, _ = fmt.Fprintln(a.stdout)
	}
	if report.MissionTokenBudgetConfigured {
		_, _ = fmt.Fprintf(a.stdout, "%s: limit=%d", s.Bold("Mission budget"), report.MissionTokenBudgetTotal)
		if strings.TrimSpace(report.MissionTokenBudgetSource) != "" {
			_, _ = fmt.Fprintf(a.stdout, " (%s)", report.MissionTokenBudgetSource)
		}
		_, _ = fmt.Fprintln(a.stdout)
	}
	if summary := renderAutoIterationSummary(report.ReportRun.AutoIteration); summary != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Auto-iteration"), summary)
	}
	if usage := renderAutoIterationTokens(report.ReportRun.AutoIteration); usage != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Auto-iteration tokens"), usage)
	}
	if usageLine := renderTokenUsageLine(report.ReportRun.InputTokens, report.ReportRun.OutputTokens, report.ReportRun.TotalTokens, report.ReportRun.TokenUsageReliable); usageLine != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Tokens"), usageLine)
	}
	if budgetLine := renderTokenBudgetLine(report.ReportRun.TokenBudgetTotal, report.ReportRun.TokenBudgetRemaining, report.ReportRun.TokenBudgetStatus, report.ReportRun.TokenBudgetReason); budgetLine != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Token budget"), budgetLine)
	}
	if quotaLine := renderMissionQuotaLine(report.ReportRun); quotaLine != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Quota"), quotaLine)
	}
	if healthLine := renderEvaluatorHealthLine(report.ReportRun.EvaluatorHealth); healthLine != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Evaluator health"), healthLine)
	}
	if report.LatestCheckpoint != nil {
		reason, includesTurnCount := missionShowCheckpointReason(report.LatestCheckpoint.Reason)
		_, _ = fmt.Fprintf(a.stdout, "%s: #%d %s", s.Bold("Checkpoint"), report.LatestCheckpoint.Seq, reason)
		if report.LatestCheckpoint.TurnCount > 0 && !includesTurnCount {
			_, _ = fmt.Fprintf(a.stdout, " (turns=%d)", report.LatestCheckpoint.TurnCount)
		}
		_, _ = fmt.Fprintln(a.stdout)
		renderMissionShowCheckpointDetails(a.stdout, report.LatestCheckpoint, "  ")
	}
	if report.LatestDrift != nil {
		_, _ = fmt.Fprintf(a.stdout, "%s: #%d %s", s.Bold("Drift"), report.LatestDrift.Seq, report.LatestDrift.ActionTaken)
		if report.LatestDrift.Result != nil {
			_, _ = fmt.Fprintf(a.stdout, " [%s %d/5]", report.LatestDrift.Result.Classification, report.LatestDrift.Result.DriftScore)
		}
		if report.LatestDrift.TurnCount > 0 {
			_, _ = fmt.Fprintf(a.stdout, " (turns=%d)", report.LatestDrift.TurnCount)
		}
		_, _ = fmt.Fprintln(a.stdout)
		renderMissionShowDriftDetails(a.stdout, report.LatestDrift, "  ")
	}
	if report.ReportRun.PendingAction != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Pending action"), report.ReportRun.PendingAction)
	}
	if report.LatestSavepoint != nil {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Savepoint"), missionShowSavepointSummary(report.LatestSavepoint))
	}
	if report.ReportRun.PendingSavepoint != nil {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Pending savepoint"), missionShowPendingSavepointSummary(report.ReportRun.PendingSavepoint))
	}
	if report.Mission != nil {
		_, _ = fmt.Fprintf(a.stdout, "%s: %s\n", s.Bold("Goal"), summarizeInline(report.Mission.Goal, 160))
		_, _ = fmt.Fprintf(a.stdout, "%s: %d\n", s.Bold("Verification gates"), len(report.Mission.VerificationGates))
	}
	if len(report.Artifacts) > 0 {
		_, _ = fmt.Fprintf(a.stdout, "%s:\n", s.Bold("Artifact paths"))
		for _, artifact := range report.Artifacts {
			_, _ = fmt.Fprintf(a.stdout, "  %s -> %s\n", artifact.Name, displayPath(artifact.Path))
		}
	}

	_, _ = fmt.Fprintln(a.stdout)
	_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Phases"))
	for i, phase := range report.Phases {
		_, _ = fmt.Fprintf(a.stdout, "  %d. %s [%s]\n", i+1, phase.Name, phaseStatusDisplay(phase.Status))
		if phase.RunID != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Run: %s\n", phase.RunID)
		}
		meta := strings.Join([]string{
			missionShowValue(phase.Provider, "mission default"),
			missionShowValue(phase.Mode, "mission default"),
		}, " / ")
		if phase.Model != "" {
			meta = strings.TrimSpace(meta + " / " + phase.Model)
		}
		if phase.Effort != "" {
			meta = strings.TrimSpace(meta + " / effort=" + phase.Effort)
		}
		_, _ = fmt.Fprintf(a.stdout, "     Provider: %s\n", meta)
		_, _ = fmt.Fprintf(a.stdout, "     Gate: %s\n", missionShowValue(phase.Gate, schema.PhaseGateAuto))
		if routing := strings.TrimSpace(phase.InsufficientRouting); routing != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Insufficient policy: %s\n", routing)
		}
		if policy := strings.TrimSpace(phase.BudgetExhaustedPolicy); policy != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Budget exhausted policy: %s\n", humanizeDisplayCode(policy))
		}
		if phase.AutoContinue {
			_, _ = fmt.Fprintf(a.stdout, "     Auto-continue: %s\n", missionPhaseAutoContinueText(missionPhaseAutoContinueSummary{
				PhaseName: phase.Name,
				Enabled:   phase.AutoContinue,
				Limit:     phase.AutoContinueLimit,
				Attempt:   phase.AutoContinueAttempt,
				Source:    phase.AutoContinueSource,
			}))
		}
		if phase.MaxRuns > 0 {
			_, _ = fmt.Fprintf(a.stdout, "     Retry budget: %d/%d\n", phase.RunCount, phase.MaxRuns)
		}
		if phase.Evaluator != nil && strings.TrimSpace(phase.Evaluator.Summary) != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Evaluator: %s\n", phase.Evaluator.Summary)
		}
		if summary := strings.TrimSpace(phase.EvaluatorActivity); summary != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Evaluator activity: %s\n", summary)
		}
		if summary := summarizePhaseProviderVerdicts(phase.ProviderVerdicts); summary != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Provider verdict: %s\n", summary)
		}
		if summary := summarizePhaseRoutingOutcome(phase.RoutingOutcome); summary != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Routing: %s\n", summary)
		}
		if phase.RuleSet != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Rule set: %s\n", phase.RuleSet)
		}
		if phase.RuntimeState != "" || phase.TaskState != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Runtime: %s/%s\n", phase.RuntimeState, phase.TaskState)
		}
		if len(phase.RunChain) > 1 {
			_, _ = fmt.Fprintln(a.stdout, "     Run chain:")
			for _, entry := range phase.RunChain {
				_, _ = fmt.Fprintf(a.stdout, "       %s %s/%s %s/%s\n", entry.RunID, missionShowValue(entry.RuntimeState, "?"), missionShowValue(entry.TaskState, "?"), missionShowValue(entry.Provider, "?"), missionShowValue(entry.Mode, "?"))
				if entry.ErrorCode != "" {
					_, _ = fmt.Fprintf(a.stdout, "         Error: %s\n", entry.ErrorCode)
				}
				if summary := strings.TrimSpace(entry.Summary); summary != "" {
					_, _ = fmt.Fprintf(a.stdout, "         Summary: %s\n", summarizeInline(summaryForDisplay(summary), 160))
				}
				if entry.Effort != "" {
					_, _ = fmt.Fprintf(a.stdout, "         Effort: %s\n", entry.Effort)
				}
				if paths := missionShowRunPaths(entry); len(paths) > 0 {
					_, _ = fmt.Fprintf(a.stdout, "         Changed: %s\n", missionShowPathSummary(paths))
				}
			}
		}
		if len(phase.Inputs) > 0 {
			_, _ = fmt.Fprintln(a.stdout, "     Inputs:")
			for _, input := range phase.Inputs {
				_, _ = fmt.Fprintf(a.stdout, "       %s <- %s\n", input.Name, missionShowInputSummary(input))
			}
		}
		if len(phase.Outputs) > 0 {
			_, _ = fmt.Fprintln(a.stdout, "     Outputs:")
			for _, output := range phase.Outputs {
				_, _ = fmt.Fprintf(a.stdout, "       %s -> %s\n", output.Name, missionShowOutputSummary(output))
			}
		}
		if strings.TrimSpace(phase.Summary) != "" {
			writeLabeledBlock(a.stdout, s, "summary:", summaryForDisplay(phase.Summary))
		}
		if strings.TrimSpace(phase.FailureSummary) != "" {
			writeLabeledBlock(a.stdout, s, "failure_summary:", phase.FailureSummary)
		}
		if phase.FailureTriage != nil {
			_, _ = fmt.Fprintf(a.stdout, "     Failure triage: %s\n", missionShowFailureTriageSummary(phase.FailureTriage))
		}
		if phase.StallRecovery != nil {
			_, _ = fmt.Fprintf(a.stdout, "     Stall recovery: %s\n", missionShowStallRecoverySummary(phase.StallRecovery))
		}
		if phase.InlineIntervention != nil {
			_, _ = fmt.Fprintf(a.stdout, "     Inline intervention: %s\n", missionShowInlineInterventionSummary(phase.InlineIntervention))
		}
		if usageLine := renderTokenUsageLine(phase.InputTokens, phase.OutputTokens, phase.TotalTokens, phase.TokenUsageReliable); usageLine != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Tokens: %s\n", usageLine)
		}
		if budgetLine := renderTokenBudgetLine(phase.TokenBudgetTotal, phase.TokenBudgetRemaining, phase.TokenBudgetStatus, phase.TokenBudgetReason); budgetLine != "" {
			_, _ = fmt.Fprintf(a.stdout, "     Token budget: %s\n", budgetLine)
		}
		if phase.Verification != nil {
			status := missionShowValue(phase.Verification.EffectiveStatus, phase.Verification.RawStatus)
			summary := strings.TrimSpace(phase.Verification.EffectiveSummary)
			if summary == "" {
				summary = strings.TrimSpace(phase.VerificationSummary)
			}
			if summary != "" {
				_, _ = fmt.Fprintf(a.stdout, "     Verification: %s - %s\n", status, summarizeInline(summaryForDisplay(summary), 160))
			} else if status != "" {
				_, _ = fmt.Fprintf(a.stdout, "     Verification: %s\n", status)
			}
		}
		if phase.ErrorCode != "" || phase.ErrorMessage != "" {
			if phase.ErrorCode != "" {
				_, _ = fmt.Fprintf(a.stdout, "     Error code: %s\n", phase.ErrorCode)
			}
			if phase.ErrorMessage != "" {
				writeLabeledBlock(a.stdout, s, "error:", phase.ErrorMessage)
			}
		}
		for _, warning := range phase.Warnings {
			_, _ = fmt.Fprintf(a.stdout, "     %s %s\n", s.Warning("⚠"), warning)
		}
		if len(phase.Artifacts) > 0 {
			_, _ = fmt.Fprintln(a.stdout, "     Artifacts:")
			for _, artifact := range phase.Artifacts {
				_, _ = fmt.Fprintf(a.stdout, "       %s - %s\n", artifact.Name, displayPath(artifact.Path))
			}
		}
	}

	if len(report.Artifacts) > 0 {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Artifacts"))
		for _, artifact := range report.Artifacts {
			_, _ = fmt.Fprintf(a.stdout, "  %s\t%s\t%s\n", artifact.Name, artifact.PhaseName, displayPath(artifact.Path))
		}
	}
	if len(report.Savepoints) > 0 || report.ReportRun.PendingSavepoint != nil {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Savepoints"))
		for _, savepoint := range report.Savepoints {
			_, _ = fmt.Fprintf(a.stdout, "  #%d %s\n", savepoint.Seq, missionShowSavepointSummary(&savepoint))
		}
		if report.ReportRun.PendingSavepoint != nil {
			_, _ = fmt.Fprintf(a.stdout, "  pending %s\n", missionShowPendingSavepointSummary(report.ReportRun.PendingSavepoint))
		}
	}
	if len(report.Checkpoints) > 0 {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Checkpoints"))
		for _, checkpoint := range report.Checkpoints {
			reason, includesTurnCount := missionShowCheckpointReason(checkpoint.Reason)
			line := fmt.Sprintf("  #%d %s", checkpoint.Seq, reason)
			if checkpoint.TurnCount > 0 && !includesTurnCount {
				line += fmt.Sprintf(" (turns=%d)", checkpoint.TurnCount)
			}
			if checkpoint.UserResponse != "" {
				line += " -> " + checkpoint.UserResponse
			}
			_, _ = fmt.Fprintln(a.stdout, line)
			renderMissionShowCheckpointDetails(a.stdout, &checkpoint, "     ")
		}
	}
	if len(report.Drifts) > 0 {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Drift"))
		for _, drift := range report.Drifts {
			line := fmt.Sprintf("  #%d %s", drift.Seq, drift.ActionTaken)
			if drift.Result != nil {
				line += fmt.Sprintf(" [%s %d/5]", drift.Result.Classification, drift.Result.DriftScore)
			}
			if drift.TurnCount > 0 {
				line += fmt.Sprintf(" (turns=%d)", drift.TurnCount)
			}
			if drift.EvaluatorProvider != "" {
				line += fmt.Sprintf(" via %s", drift.EvaluatorProvider)
			}
			_, _ = fmt.Fprintln(a.stdout, line)
			renderMissionShowDriftDetails(a.stdout, &drift, "     ")
		}
	}
	if len(report.ReportRun.VerificationResults) > 0 {
		_, _ = fmt.Fprintln(a.stdout)
		renderMissionVerificationSection(a.stdout, s, report.ReportRun.VerificationSummary, report.ReportRun.VerificationResults, report.Verification)
	}
	return nil
}

func missionShowPhaseName(status PhaseStatus, phaseDef Phase) string {
	if name := strings.TrimSpace(status.Name); name != "" {
		return name
	}
	return strings.TrimSpace(phaseDef.Name)
}

func missionShowGate(m *schema.Mission, gate string) string {
	resolved, err := missionpkg.ResolveMissionPhaseGate(m, gate)
	if err == nil && strings.TrimSpace(resolved) != "" {
		return resolved
	}
	if strings.TrimSpace(gate) == "" {
		return schema.PhaseGateAuto
	}
	return strings.TrimSpace(gate)
}

func missionShowInputs(workspaceRoot string, names []string, available map[string]missionArtifactRef, declared map[string]missionShowDeclaredArtifact) []missionShowInput {
	if len(names) == 0 {
		return nil
	}
	inputs := make([]missionShowInput, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		item := missionShowInput{Name: name}
		if artifact, ok := available[name]; ok {
			item.Path = artifact.Path
			item.PhaseName = artifact.PhaseName
			item.RunID = artifact.RunID
			item.Available = true
			item.Status = "available"
			inputs = append(inputs, item)
			continue
		}
		seedPath := missionpkg.WorkspaceInputPath(workspaceRoot, name)
		if info, err := os.Stat(seedPath); err == nil && !info.IsDir() {
			item.Path = seedPath
			item.Seed = true
			item.Available = true
			item.Status = "seed"
			inputs = append(inputs, item)
			continue
		}
		if source, ok := declared[name]; ok {
			item.PhaseName = source.PhaseName
			item.RunID = source.RunID
			switch source.PhaseStatus {
			case PhaseStatusPending:
				item.Status = "awaiting"
			case PhaseStatusRunning:
				item.Status = "awaiting"
			case PhaseStatusSkipped:
				item.Status = "skipped"
			default:
				item.Status = "missing"
			}
			inputs = append(inputs, item)
			continue
		}
		item.Status = "missing"
		inputs = append(inputs, item)
	}
	if len(inputs) == 0 {
		return nil
	}
	return inputs
}

func missionShowOutputs(executionRoot, missionRunID string, names []string, artifacts []missionArtifactRef, phaseStatus string, run *RunRecord, runChain []missionShowRun) []missionShowOutput {
	if len(names) == 0 {
		return nil
	}
	byName := make(map[string]missionArtifactRef, len(artifacts))
	for _, artifact := range artifacts {
		byName[artifact.Name] = artifact
	}
	outputs := make([]missionShowOutput, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		item := missionShowOutput{Name: name}
		if artifact, ok := byName[name]; ok {
			item.Path = artifact.Path
			item.RunID = artifact.RunID
			item.Available = true
			item.Status = "available"
		} else if status, path, ok := missionShowObservedWorkspaceOutput(executionRoot, missionRunID, phaseStatus, run, runChain, name); ok {
			item.Path = path
			item.RunID = run.RunID
			item.Available = true
			item.Status = status
		} else {
			item.Status = missionShowOutputStatus(phaseStatus)
		}
		outputs = append(outputs, item)
	}
	if len(outputs) == 0 {
		return nil
	}
	return outputs
}

func missionShowObservedWorkspaceOutput(executionRoot, missionRunID, phaseStatus string, run *RunRecord, runChain []missionShowRun, name string) (string, string, bool) {
	if strings.TrimSpace(executionRoot) == "" || run == nil || strings.TrimSpace(name) == "" {
		return "", "", false
	}
	if phaseStatus != PhaseStatusRunning {
		return "", "", false
	}
	if strings.TrimSpace(missionRunID) != "" {
		path := missionpkg.WorkspaceMissionArtifactPath(executionRoot, missionRunID, name)
		relPath, err := filepath.Rel(executionRoot, path)
		if err == nil && missionShowRunProducedOutput(run, runChain, filepath.Clean(relPath), name) {
			info, statErr := os.Stat(path)
			if statErr != nil || info.IsDir() {
				return "", "", false
			}
			if live.IsDone(run) {
				return "checkpoint_pending", path, true
			}
			return "provisional", path, true
		}
	}
	return "", "", false
}

func missionShowRunProducedOutput(run *RunRecord, runChain []missionShowRun, artifactRelPath, outputName string) bool {
	if len(runChain) > 0 {
		for _, current := range runChain {
			if missionShowPathListProducedOutput(missionShowRunPaths(current), artifactRelPath, outputName) {
				return true
			}
		}
		return false
	}
	if run == nil {
		return false
	}
	return missionShowPathListProducedOutput(runObservedPaths(run), artifactRelPath, outputName)
}

func missionShowPathListProducedOutput(paths []string, artifactRelPath, outputName string) bool {
	artifactRelPath = filepath.Clean(strings.TrimSpace(artifactRelPath))
	outputName = strings.TrimSpace(outputName)
	for _, path := range paths {
		clean := filepath.Clean(strings.TrimSpace(path))
		if clean == artifactRelPath || clean == outputName {
			return true
		}
	}
	return false
}

func runObservedPaths(run *RunRecord) []string {
	if run == nil {
		return nil
	}
	if run.ModifiedByRun != nil {
		return run.ModifiedByRun
	}
	return run.ChangedPaths
}

func missionShowActionHint(missionRun *MissionRun, phases []missionShowPhase) string {
	if missionRun == nil {
		return ""
	}
	if missionRun.PendingAction != "" {
		return fmt.Sprintf("detached action %q is queued for the supervisor", missionRun.PendingAction)
	}
	if missionRunFinalizationPending(missionRun) {
		if missionRun.Detached && missionRun.SupervisorPID > 0 {
			return "final phase completion is still being reconciled by the detached supervisor; wait for orxtr to finish finalization before intervening"
		}
		return "final phase completion is still being reconciled; inspect `orxtr mission status` again before trying to continue, skip, or abort"
	}
	if hint := missionShowDetachedReconciliationHint(missionRun, phases); hint != "" {
		return hint
	}
	if missionRun.Status == MissionRunRunning && missionRun.Detached && missionRun.SupervisorPID == 0 {
		return "use `orxtr mission continue` to restart detached supervision"
	}
	if missionpkg.EvaluatorHealthDegraded(missionRun) {
		if detail := strings.TrimSpace(missionpkg.EvaluatorHealthDetail(missionRun)); detail != "" {
			return fmt.Sprintf("evaluator health is degraded (%s); inspect `orxtr mission show` before trusting further auto-advance", detail)
		}
		return "evaluator health is degraded; inspect `orxtr mission show` before trusting further auto-advance"
	}
	switch missionRun.Status {
	case MissionRunPausedApproval:
		return "use `orxtr mission approve` to advance or `orxtr mission reject \"feedback\"` to rerun the current phase"
	case MissionRunPausedFindingsRouting:
		return "use `orxtr mission continue` to accept the findings and advance to fix, `orxtr mission reject \"feedback\"` to rerun the review phase, or `orxtr mission abort` to stop"
	case MissionRunPausedCheckpoint:
		return "use `orxtr mission continue [mission-run-id] \"feedback\"` to steer the current phase or `orxtr mission abort` to stop"
	case MissionRunPausedDrift:
		return "use `orxtr mission continue --accept-suggestion`, `orxtr mission continue [mission-run-id] \"feedback\"`, or `orxtr mission continue --ignore-drift`, and use `orxtr mission abort` to stop"
	case MissionRunPausedSavepoint:
		return "use `orxtr mission continue` to finish the pending savepoint and advance, or `orxtr mission abort` to stop"
	case MissionRunPausedFailure:
		if hint := missionShowPromotionBlockedHint(missionRun, phases); hint != "" {
			return hint
		}
		if hint := missionShowAutoIterationHint(missionRun); hint != "" {
			return hint
		}
		switch missionRun.RecoveryReason {
		case schema.MissionRecoveryReasonStaleSupervisorHandoff:
			return "orxtr recovered a stale phase handoff; use `orxtr mission continue` to resume, `orxtr mission skip` to continue without the failed phase, or `orxtr mission abort` to stop"
		case schema.MissionRecoveryReasonFailedPhaseRun:
			return "the current phase ended in a terminal failure. Inspect `orxtr mission show`, then use `orxtr mission continue` to retry, `orxtr mission skip` to continue without it, or `orxtr mission abort` to stop"
		case schema.MissionRecoveryReasonMissingPhaseRunRecord:
			return "the current phase lost its recorded run. Use `orxtr mission continue` to recreate the phase thread, `orxtr mission skip` to continue without it, or `orxtr mission abort` to stop"
		case schema.MissionRecoveryReasonInterruptedPhaseRun:
			return "the current phase was interrupted during detached execution. Use `orxtr mission continue` to retry in the existing thread, `orxtr mission skip` to continue without it, or `orxtr mission abort` to stop"
		}
		if hint := missionShowPausedFailureHint(phases); hint != "" {
			return hint
		}
		return "use `orxtr mission continue [mission-run-id] \"feedback\"` to retry, `orxtr mission skip` to continue, or `orxtr mission abort` to stop"
	case MissionRunPausedQuota:
		if reason := strings.TrimSpace(missionRun.QuotaReason); reason != "" {
			return reason + ". Wait for quota to recover, then use `orxtr mission continue` to resume, or `orxtr mission abort` to stop"
		}
		return "provider quota threshold paused this mission. Wait for quota to recover, then use `orxtr mission continue` to resume, or `orxtr mission abort` to stop"
	}
	return ""
}

func missionShowFailureTriageSummary(summary *schema.FailureTriageSummary) string {
	if summary == nil {
		return ""
	}
	parts := []string{missionShowValue(summary.Response, "unknown")}
	if detail := strings.TrimSpace(summary.BlockedClassification); detail != "" {
		parts = append(parts, detail)
	}
	if summary.Confidence > 0 {
		parts = append(parts, fmt.Sprintf("confidence=%.2f", summary.Confidence))
	}
	if detail := strings.TrimSpace(summary.Detail); detail != "" {
		parts = append(parts, summarizeInline(detail, 160))
	}
	if fallback := strings.TrimSpace(summary.FallbackReason); fallback != "" {
		parts = append(parts, "fallback="+fallback)
	}
	return strings.Join(parts, ", ")
}

func missionShowStallRecoverySummary(summary *schema.StallRecoverySummary) string {
	if summary == nil {
		return ""
	}
	parts := []string{missionShowValue(summary.Response, "unknown")}
	if action := strings.TrimSpace(summary.AppliedAction); action != "" {
		parts = append(parts, "applied="+action)
	}
	if summary.Confidence > 0 {
		parts = append(parts, fmt.Sprintf("confidence=%.2f", summary.Confidence))
	}
	if detail := strings.TrimSpace(summary.Detail); detail != "" {
		parts = append(parts, summarizeInline(detail, 160))
	}
	if fallback := strings.TrimSpace(summary.FallbackReason); fallback != "" {
		parts = append(parts, "fallback="+fallback)
	}
	return strings.Join(parts, ", ")
}

func missionShowInlineInterventionSummary(summary *schema.InlineInterventionSummary) string {
	if summary == nil {
		return ""
	}
	parts := []string{missionShowValue(summary.Trigger, "unknown")}
	if len(summary.DeniedTools) > 0 {
		parts = append(parts, "denied="+strings.Join(summary.DeniedTools, "/"))
	}
	if action := strings.TrimSpace(summary.ActionTaken); action != "" {
		parts = append(parts, "action="+action)
	}
	if detail := strings.TrimSpace(summary.Detail); detail != "" {
		parts = append(parts, summarizeInline(detail, 160))
	}
	return strings.Join(parts, ", ")
}

func missionShowDetachedReconciliationHint(missionRun *MissionRun, phases []missionShowPhase) string {
	if missionRun == nil || missionRun.Status != MissionRunRunning || !missionRun.Detached || missionRun.SupervisorPID <= 0 {
		return ""
	}
	if strings.TrimSpace(missionRun.TransitionState) == schema.MissionTransitionPhaseHandoffPending {
		return "phase handoff is still being reconciled by the detached supervisor; wait for orxtr to finish the transition before intervening"
	}
	currentIndex := missionRun.CurrentPhase
	if currentIndex < 0 || currentIndex >= len(phases) {
		return ""
	}
	current := phases[currentIndex]
	if current.Status != PhaseStatusRunning {
		return ""
	}
	switch strings.TrimSpace(current.RuntimeState) {
	case schema.RuntimeInterrupted:
		return "detached supervisor is still reconciling the current phase after an interrupted run; wait for orxtr to resume or pause it before intervening"
	case schema.RuntimeCompleted:
		if strings.TrimSpace(current.TaskState) != "" && strings.TrimSpace(current.TaskState) != schema.TaskDone {
			return "detached supervisor is still reconciling the current phase after a terminal follow-up state; wait for orxtr to resume or pause it before intervening"
		}
	}
	return ""
}

func missionShowAutoIterationHint(missionRun *MissionRun) string {
	if missionRun == nil || missionRun.AutoIteration == nil {
		return ""
	}
	reason := strings.TrimSpace(missionRun.AutoIteration.LastStopReason)
	detail := strings.TrimSpace(missionRun.AutoIteration.LastStopDetail)
	switch reason {
	case schema.AutoIterationStopReasonIterationBudgetExhausted, schema.AutoIterationStopReasonTokenCeilingExhausted:
		if detail == "" {
			detail = reason
		}
		return fmt.Sprintf("%s. Inspect the loop reason, then use `orxtr mission continue [mission-run-id] \"feedback\"` to retry the current phase, or `orxtr mission abort` to stop", detail)
	default:
		return ""
	}
}

func missionShowPromotionBlockedHint(missionRun *MissionRun, phases []missionShowPhase) string {
	if missionRun == nil || strings.TrimSpace(missionRun.PromotionBlockedCode) == "" {
		return ""
	}
	guidance := integrateResumeGuidance(missionRun.PromotionBlockedCode, missionRun.PromotionBlockedReason)
	if missionRun.CurrentPhase >= 0 && missionRun.CurrentPhase < len(phases) && phases[missionRun.CurrentPhase].RoutingOutcome != nil {
		if custom := strings.TrimSpace(phases[missionRun.CurrentPhase].RoutingOutcome.ResumeGuidance); custom != "" {
			guidance = custom
		}
		if blocked := strings.TrimSpace(phases[missionRun.CurrentPhase].RoutingOutcome.AutomationBlockedReason); blocked != "" {
			return fmt.Sprintf("%s. %s. Then use `orxtr mission continue` to rerun integrate, or `orxtr mission abort` to stop", blocked, guidance)
		}
	}
	return fmt.Sprintf("%s. Then use `orxtr mission continue` to rerun integrate, or `orxtr mission abort` to stop", guidance)
}

func missionShowPausedFailureHint(phases []missionShowPhase) string {
	for i := len(phases) - 1; i >= 0; i-- {
		phase := phases[i]
		if missionShowPhaseHasPartialOutput(phase) {
			if missing := missingMissionOutputs(phase); len(missing) > 0 {
				return fmt.Sprintf("inspect the files changed by the failed phase, confirm the missing outputs (%s), then `orxtr mission continue [mission-run-id]`; use `orxtr mission skip` to continue without it, or `orxtr mission abort` to stop", strings.Join(missing, ", "))
			}
			return "inspect the files changed by the failed phase, then `orxtr mission continue [mission-run-id]` to finish or confirm the final result; use `orxtr mission skip` to continue without it, or `orxtr mission abort` to stop"
		}
		if strings.TrimSpace(phase.ErrorCode) != errs.CodeProviderAuthRequired {
			if hint := errs.DiagnosticHint(strings.TrimSpace(phase.ErrorCode), strings.TrimSpace(phase.ErrorMessage)); hint != "" {
				return hint + " Then use `orxtr mission continue`, `orxtr mission skip`, or `orxtr mission abort`."
			}
			continue
		}
		switch strings.TrimSpace(phase.Provider) {
		case schema.ProviderCodex:
			return "re-login with `codex auth` first, then `orxtr mission continue` to retry, `orxtr mission skip` to continue, or `orxtr mission abort` to stop"
		case schema.ProviderClaude:
			return "re-login with `claude login` first, then `orxtr mission continue` to retry, `orxtr mission skip` to continue, or `orxtr mission abort` to stop"
		default:
			return "re-authenticate the provider first, then `orxtr mission continue` to retry, `orxtr mission skip` to continue, or `orxtr mission abort` to stop"
		}
	}
	return ""
}

func missionShowSavepointSummary(savepoint *SavepointRecord) string {
	if savepoint == nil {
		return ""
	}
	state := "head"
	if savepoint.CreatedCommit {
		state = "commit"
	}
	summary := fmt.Sprintf("%s %s after %q", state, summarizeCommit(savepoint.Commit), savepoint.PhaseName)
	if msg := strings.TrimSpace(savepoint.Message); msg != "" {
		summary += " - " + msg
	}
	return summary
}

func missionShowSavepointCompactSummary(savepoint *SavepointRecord) string {
	if savepoint == nil {
		return ""
	}
	state := "head"
	if savepoint.CreatedCommit {
		state = "commit"
	}
	return fmt.Sprintf("%s %s after %q", state, summarizeCommit(savepoint.Commit), savepoint.PhaseName)
}

func missionShowPendingSavepointSummary(pending *PendingSavepointRecord) string {
	if pending == nil {
		return ""
	}
	state := "git pending"
	if pending.GitResolved {
		state = "recording pending"
	}
	summary := fmt.Sprintf("#%d %s after %q (%s)", pending.Seq, pending.AttemptID, pending.PhaseName, state)
	if commit := summarizeCommit(pending.Commit); commit != "" {
		summary += " " + commit
	}
	if msg := strings.TrimSpace(pending.Message); msg != "" {
		summary += " - " + msg
	}
	return summary
}

func summarizeCommit(commit string) string {
	commit = strings.TrimSpace(commit)
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func missionShowPhaseHasPartialOutput(phase missionShowPhase) bool {
	if strings.TrimSpace(phase.TaskState) == schema.TaskPartial {
		return true
	}
	if strings.TrimSpace(phase.ErrorCode) != errs.CodeResultInvalid || len(phase.RunChain) == 0 {
		return false
	}
	return len(missionShowRunPaths(phase.RunChain[len(phase.RunChain)-1])) > 0
}

func missingMissionOutputs(phase missionShowPhase) []string {
	if len(phase.Outputs) == 0 {
		return nil
	}
	out := make([]string, 0, len(phase.Outputs))
	for _, output := range phase.Outputs {
		if output.Available {
			continue
		}
		out = append(out, output.Name)
	}
	return out
}

func missionShowValue(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func missionShowRunChain(ctx context.Context, store *Store, run *RunRecord) ([]missionShowRun, error) {
	if store == nil || run == nil {
		return nil, nil
	}
	chain := make([]missionShowRun, 0, 1)
	for current := run; current != nil; {
		chain = append(chain, missionShowRun{
			RunID:         current.RunID,
			Provider:      current.Provider,
			Mode:          current.Mode,
			RuntimeState:  current.RuntimeState,
			TaskState:     current.TaskState,
			ErrorCode:     current.ErrorCode,
			Effort:        current.Effort,
			ChangedPaths:  append([]string(nil), current.ChangedPaths...),
			ModifiedByRun: append([]string(nil), current.ModifiedByRun...),
		})
		if current.Result != nil {
			chain[len(chain)-1].Summary = current.Result.SummaryMD
		}
		if strings.TrimSpace(current.ContinueOfRunID) == "" {
			break
		}
		parent, err := store.GetRun(ctx, current.ContinueOfRunID)
		if err != nil {
			if errs.Code(err) == errs.CodeRunNotFound {
				break
			}
			return nil, err
		}
		if parent.MissionRunID != run.MissionRunID || parent.PhaseIndex != run.PhaseIndex || strings.TrimSpace(parent.PhaseName) != strings.TrimSpace(run.PhaseName) {
			break
		}
		current = parent
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain, nil
}

func missionShowRunPaths(run missionShowRun) []string {
	if len(run.ModifiedByRun) > 0 {
		return run.ModifiedByRun
	}
	return run.ChangedPaths
}

func missionShowPathSummary(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	const limit = 4
	items := make([]string, 0, limit+1)
	for i, path := range paths {
		if i == limit {
			items = append(items, fmt.Sprintf("... +%d more", len(paths)-limit))
			break
		}
		items = append(items, path)
	}
	return strings.Join(items, ", ")
}

func missionShowInputSummary(input missionShowInput) string {
	if !input.Available {
		switch input.Status {
		case "awaiting":
			if input.PhaseName != "" {
				return fmt.Sprintf("awaiting phase %q", input.PhaseName)
			}
			return "awaiting upstream phase"
		case "skipped":
			if input.PhaseName != "" {
				return fmt.Sprintf("skipped with phase %q", input.PhaseName)
			}
			return "skipped upstream phase"
		}
		if input.PhaseName != "" {
			return fmt.Sprintf("missing from phase %q", input.PhaseName)
		}
		return "missing"
	}
	if input.Seed {
		return "seed - " + displayPath(input.Path)
	}
	if input.PhaseName != "" {
		return fmt.Sprintf("phase %q - %s", input.PhaseName, displayPath(input.Path))
	}
	if input.RunID != "" {
		return fmt.Sprintf("run %s - %s", input.RunID, displayPath(input.Path))
	}
	return displayPath(input.Path)
}

func missionShowOutputSummary(output missionShowOutput) string {
	if output.Available && output.Status == "checkpoint_pending" {
		return displayPath(output.Path) + " [awaiting checkpoint acceptance]"
	}
	if output.Available && output.Status == "provisional" {
		return displayPath(output.Path) + " [provisional workspace output]"
	}
	if !output.Available {
		switch output.Status {
		case "pending":
			return "not produced yet [pending]"
		case "running":
			return "in progress [running]"
		case "skipped":
			return "skipped [skipped]"
		default:
			return "missing [missing]"
		}
	}
	return displayPath(output.Path) + " [available]"
}

func missionShowOutputStatus(phaseStatus string) string {
	switch phaseStatus {
	case PhaseStatusPending:
		return "pending"
	case PhaseStatusRunning:
		return "running"
	case PhaseStatusSkipped:
		return "skipped"
	default:
		return "missing"
	}
}

func renderMissionShowCheckpointDetails(w io.Writer, checkpoint *CheckpointRecord, indent string) {
	if checkpoint == nil {
		return
	}
	_, _ = fmt.Fprintf(w, "%sreason: %s\n", indent, missionShowCheckpointReasonOnly(checkpoint.Reason))
	writeIndentedList(w, indent, "changed paths:", checkpoint.ChangedPaths)
	writeIndentedBlock(w, indent, "summary:", checkpoint.SummaryMD)
	writeIndentedBlock(w, indent, "feedback:", checkpoint.UserFeedback)
}

func missionShowCheckpointReasonOnly(reason string) string {
	display, _ := missionShowCheckpointReason(reason)
	return display
}

func missionShowCheckpointReason(reason string) (string, bool) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "checkpoint triggered", false
	}
	if turnsText, ok := strings.CutPrefix(reason, "turn_interval:"); ok {
		if turns, err := strconv.Atoi(strings.TrimSpace(turnsText)); err == nil && turns > 0 {
			return fmt.Sprintf("completed %d %s in this phase", turns, pluralizeTurns(turns)), true
		}
		return "completed a scheduled turn checkpoint", false
	}
	if turnsText, ok := strings.CutPrefix(reason, "max_turns_reached:"); ok {
		if turns, err := strconv.Atoi(strings.TrimSpace(turnsText)); err == nil && turns > 0 {
			return fmt.Sprintf("reached the phase turn limit at %d %s", turns, pluralizeTurns(turns)), true
		}
		return "reached the phase turn limit", false
	}
	if rest, ok := strings.CutPrefix(reason, "file_pattern:"); ok {
		pattern, path, found := strings.Cut(rest, ":")
		pattern = strings.TrimSpace(pattern)
		path = strings.TrimSpace(path)
		switch {
		case found && pattern != "" && path != "":
			return fmt.Sprintf("file change matched %s (%s)", pattern, path), false
		case path != "":
			return fmt.Sprintf("file change matched %s", path), false
		default:
			return "file change matched a checkpoint pattern", false
		}
	}
	if taskName, ok := strings.CutPrefix(reason, "task_boundary:"); ok {
		taskName = strings.TrimSpace(taskName)
		if taskName != "" {
			return fmt.Sprintf("completed task %q", taskName), false
		}
		return "completed a task boundary", false
	}
	return reason, false
}

func pluralizeTurns(turns int) string {
	if turns == 1 {
		return "turn"
	}
	return "turns"
}

func renderMissionShowDriftDetails(w io.Writer, drift *DriftRecord, indent string) {
	if drift == nil {
		return
	}
	if drift.EvaluatorRunID != "" {
		_, _ = fmt.Fprintf(w, "%sevaluator_run: %s\n", indent, drift.EvaluatorRunID)
	}
	if drift.EvaluatorModel != "" {
		_, _ = fmt.Fprintf(w, "%sevaluator_model: %s\n", indent, drift.EvaluatorModel)
	}
	if drift.LatencyMS > 0 {
		_, _ = fmt.Fprintf(w, "%slatency_ms: %d\n", indent, drift.LatencyMS)
	}
	if drift.InputTokens > 0 || drift.OutputTokens > 0 {
		_, _ = fmt.Fprintf(w, "%stokens: in=%d out=%d\n", indent, drift.InputTokens, drift.OutputTokens)
	}
	if drift.Result != nil {
		writeIndentedBlock(w, indent, "explanation:", drift.Result.Explanation)
		writeIndentedList(w, indent, "concerns:", drift.Result.SpecificConcerns)
		if action := strings.TrimSpace(drift.Result.RecommendedAction); action != "" {
			_, _ = fmt.Fprintf(w, "%srecommended_action: %s\n", indent, action)
		}
		writeIndentedBlock(w, indent, "steering suggestion:", drift.Result.SteeringSuggestion)
	}
	writeIndentedGateResults(w, indent, drift.GateResults)
}

func writeIndentedBlock(w io.Writer, indent, label, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	_, _ = fmt.Fprintf(w, "%s%s\n", indent, label)
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		_, _ = fmt.Fprintf(w, "%s  %s\n", indent, strings.TrimRight(line, " \t"))
	}
}

func writeIndentedList(w io.Writer, indent, label string, values []string) {
	items := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		items = append(items, value)
	}
	if len(items) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "%s%s\n", indent, label)
	for _, value := range items {
		_, _ = fmt.Fprintf(w, "%s  - %s\n", indent, value)
	}
}

func writeIndentedGateResults(w io.Writer, indent string, results []schema.DriftGateResult) {
	if len(results) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "%sgate results:\n", indent)
	for _, result := range results {
		status := "passed"
		if !result.Passed {
			status = "failed"
		}
		line := fmt.Sprintf("%s  - %s: %s", indent, result.Name, status)
		if result.Value != 0 {
			line += fmt.Sprintf(" (value=%d)", result.Value)
		}
		_, _ = fmt.Fprintln(w, line)
		if message := strings.TrimSpace(result.Message); message != "" {
			_, _ = fmt.Fprintf(w, "%s    message: %s\n", indent, message)
		}
		if output := strings.TrimSpace(result.Output); output != "" {
			_, _ = fmt.Fprintf(w, "%s    output: %s\n", indent, summarizeInline(output, 160))
		}
	}
}
