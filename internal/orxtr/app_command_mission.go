package orxtr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/mssoftjp/orxtr/internal/execution"
	"github.com/mssoftjp/orxtr/internal/live"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/missionrun"
	phasepkg "github.com/mssoftjp/orxtr/internal/phase"
	codexcore "github.com/mssoftjp/orxtr/internal/provider/codex"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

const missionReadRecoveryTransitionGrace = 5 * time.Second

type missionValidationReport struct {
	MissionPath                   string                              `json:"mission_path"`
	MissionHash                   string                              `json:"mission_hash"`
	WorkspaceRoot                 string                              `json:"workspace_root,omitempty"`
	Goal                          string                              `json:"goal"`
	Phased                        bool                                `json:"phased"`
	Phases                        int                                 `json:"phases"`
	VerificationGates             int                                 `json:"verification_gates"`
	MissionAutoContinue           int                                 `json:"mission_auto_continue"`
	MissionAutoContinueConfigured bool                                `json:"mission_auto_continue_configured"`
	MissionAutoContinueSource     string                              `json:"mission_auto_continue_source,omitempty"`
	MissionTokenBudgetTotal       int                                 `json:"mission_token_budget_total"`
	MissionTokenBudgetConfigured  bool                                `json:"mission_token_budget_total_configured"`
	MissionTokenBudgetSource      string                              `json:"mission_token_budget_source,omitempty"`
	VerificationGateClasses       map[string]int                      `json:"verification_gate_classes,omitempty"`
	VerificationGatePreconditions []missionValidationGatePrecondition `json:"verification_gate_preconditions,omitempty"`
	PhaseGateTypes                map[string]int                      `json:"phase_gate_types,omitempty"`
	Providers                     []string                            `json:"providers,omitempty"`
	Warnings                      []string                            `json:"warnings,omitempty"`
	PhaseBudgets                  []missionValidationPhaseBudget      `json:"phase_budgets,omitempty"`
}

type missionInitWizardView struct {
	MissionFile     interactiveTextPromptView
	Goal            interactiveTextPromptView
	Template        interactiveSelectPromptView
	SeedQuota       interactiveConfirmPromptView
	SessionQuota    interactiveTextPromptView
	WeeklyQuota     interactiveTextPromptView
	QuotaAction     interactiveSelectPromptView
	SeedCheckpoint  interactiveConfirmPromptView
	CheckpointEvery interactiveTextPromptView
	SeedDrift       interactiveConfirmPromptView
	DriftEvaluator  interactiveSelectPromptView
}

type missionStartWizardView struct {
	MissionFile     interactiveSelectPromptView
	RunDetached     interactiveConfirmPromptView
	Isolation       interactiveSelectPromptView
	TargetBranch    interactiveTextPromptView
	SeedCheckpoint  interactiveConfirmPromptView
	CheckpointEvery interactiveTextPromptView
	SeedDrift       interactiveConfirmPromptView
	DriftEvaluator  interactiveSelectPromptView
}

func missionInitTemplateOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "phased", Value: missionpkg.ScaffoldTemplatePhased, Desc: "Plan, implement, check, review, fix, integrate"},
		{Label: "phased-test", Value: missionpkg.ScaffoldTemplatePhasedTest, Desc: "Test-focused plan, implement, check, review cycle"},
	}
}

func missionDriftEvaluatorOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "codex", Value: ProviderCodex, Desc: "Use Codex for drift evaluation"},
		{Label: "claude", Value: ProviderClaude, Desc: "Use Claude for drift evaluation"},
	}
}

func missionQuotaActionOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "pause_at_boundary", Value: schema.QuotaThresholdActionPauseAtBoundary, Desc: "Stop at the next clean phase boundary"},
		{Label: "pause_after_turn", Value: schema.QuotaThresholdActionPauseAfterTurn, Desc: "Stop as soon as the current turn finishes"},
	}
}

func missionStartIsolationOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "worktree", Value: schema.IsolationWorktree, Desc: "Managed isolated worktree"},
		{Label: "inplace", Value: schema.IsolationInPlace, Desc: "Run in the current workspace"},
	}
}

func missionStartIsolationOptionsForMission(missionPath string) []interactiveOption {
	missionPath = strings.TrimSpace(missionPath)
	if missionPath == "" {
		return missionStartIsolationOptions()
	}
	missionSnapshot, _, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil || missionSnapshot == nil || !missionpkg.MissionHasSavepoints(missionSnapshot) {
		return missionStartIsolationOptions()
	}
	return []interactiveOption{
		{Label: "worktree", Value: schema.IsolationWorktree, Desc: "Required because this mission uses savepoints"},
	}
}

func missionFilePickerOptions(candidates []string) []interactiveOption {
	options := make([]interactiveOption, 0, len(candidates)+1)
	for _, candidate := range candidates {
		options = append(options, interactiveOption{Label: displayPath(candidate), Value: candidate, Desc: "existing mission file"})
	}
	options = append(options, interactiveOption{Label: "Enter another path", Value: "__manual__", Desc: "Type a mission path manually"})
	return options
}

func missionInitInteractiveView(defaultGoal string) missionInitWizardView {
	return missionInitWizardView{
		MissionFile:     interactiveTextPromptView{Label: "Mission file", Default: "mission.toml", AllowEmpty: false},
		Goal:            interactiveTextPromptView{Label: "Mission goal", Default: defaultGoal, AllowEmpty: false},
		Template:        interactiveSelectPromptView{Label: "Template", Options: missionInitTemplateOptions()},
		SeedQuota:       interactiveConfirmPromptView{Label: "Enable provider quota guardrail?", DefaultYes: false},
		SessionQuota:    interactiveTextPromptView{Label: "Session quota threshold % (0 to disable)", Default: "20", AllowEmpty: false},
		WeeklyQuota:     interactiveTextPromptView{Label: "Weekly quota threshold % (0 to disable)", Default: "10", AllowEmpty: false},
		QuotaAction:     interactiveSelectPromptView{Label: "When quota threshold is reached", Options: missionQuotaActionOptions()},
		SeedCheckpoint:  interactiveConfirmPromptView{Label: "Seed checkpoint review pauses?", DefaultYes: false},
		CheckpointEvery: interactiveTextPromptView{Label: "Checkpoint every N turns", Default: "3", AllowEmpty: false},
		SeedDrift:       interactiveConfirmPromptView{Label: "Seed drift checks?", DefaultYes: false},
		DriftEvaluator:  interactiveSelectPromptView{Label: "Drift evaluator", Options: missionDriftEvaluatorOptions()},
	}
}

func missionStartInteractiveView(targetBranch string, missionFileOptions []interactiveOption) missionStartWizardView {
	return missionStartWizardView{
		MissionFile:     interactiveSelectPromptView{Label: "Mission file", Options: missionFileOptions},
		RunDetached:     interactiveConfirmPromptView{Label: "Run detached?", DefaultYes: false},
		Isolation:       interactiveSelectPromptView{Label: "Isolation", Options: missionStartIsolationOptions()},
		TargetBranch:    interactiveTextPromptView{Label: "Target branch", Default: targetBranch, AllowEmpty: true},
		SeedCheckpoint:  interactiveConfirmPromptView{Label: "Add checkpoint pauses?", DefaultYes: false},
		CheckpointEvery: interactiveTextPromptView{Label: "Checkpoint every N turns", Default: "3", AllowEmpty: false},
		SeedDrift:       interactiveConfirmPromptView{Label: "Enable drift checks?", DefaultYes: false},
		DriftEvaluator:  interactiveSelectPromptView{Label: "Drift evaluator", Options: missionDriftEvaluatorOptions()},
	}
}

func missionInitProgressSummary(stage int, pathValue, goalValue, templateValue string, quotaEnabled bool, sessionQuota int, weeklyQuota int, quotaAction string, checkpointEvery int, driftCheck bool, driftEvaluator string) configInteractiveSummary {
	lines := []string{
		"orxtr will generate a phased mission plan from your goal using the default provider.",
		"If generation fails, a template scaffold is used instead.",
	}
	switch stage {
	case 0:
		lines = append(lines,
			"Choose where to write the mission file.",
		)
	case 1:
		lines = append(lines,
			"Mission file: "+displayPath(pathValue),
			"Describe what you want to accomplish. orxtr will break this into phases.",
		)
	case 2:
		lines = append(lines,
			"Mission file: "+displayPath(pathValue),
			"Goal: "+summarizeInline(goalValue, 120),
			"Choose a template for the mission.",
		)
	case 3:
		lines = append(lines,
			"Template: "+templateValue,
			"Decide whether to add provider quota guardrails.",
		)
	case 4:
		lines = append(lines,
			"Template: "+templateValue,
			"Set the session quota threshold. Use 0 to disable it.",
		)
	case 5:
		lines = append(lines,
			"Template: "+templateValue,
			"Set the weekly quota threshold. Use 0 to disable it.",
		)
	case 6:
		lines = append(lines,
			"Template: "+templateValue,
			"Choose how orxtr should pause when a quota threshold is reached.",
		)
	case 7:
		lines = append(lines,
			"Template: "+templateValue,
			"Decide whether to seed checkpoint review pauses.",
		)
	case 8:
		lines = append(lines,
			"Template: "+templateValue,
			fmt.Sprintf("Checkpoint every: %d turns", checkpointEvery),
			"Choose how often orxtr should pause for checkpoints.",
		)
	case 9:
		lines = append(lines,
			"Template: "+templateValue,
			"Decide whether to seed drift checks.",
		)
	case 10:
		lines = append(lines,
			"Template: "+templateValue,
			"Choose which provider should evaluate drift.",
		)
	default:
		lines = append(lines,
			"Ready to generate the mission.",
			"Mission file: "+displayPath(pathValue),
			"Goal: "+summarizeInline(goalValue, 120),
			"Template: "+templateValue,
		)
		if checkpointEvery > 0 {
			lines = append(lines, fmt.Sprintf("Checkpoint every: %d turns", checkpointEvery))
		}
		if quotaEnabled {
			lines = append(lines, "Quota guardrail: enabled")
			lines = append(lines, fmt.Sprintf("Session quota threshold: %d%%", sessionQuota))
			lines = append(lines, fmt.Sprintf("Weekly quota threshold: %d%%", weeklyQuota))
			if strings.TrimSpace(quotaAction) != "" {
				lines = append(lines, "Quota action: "+quotaAction)
			}
		}
		if driftCheck {
			lines = append(lines, "Drift checks: enabled")
			if strings.TrimSpace(driftEvaluator) != "" {
				lines = append(lines, "Drift evaluator: "+driftEvaluator)
			}
		}
	}
	return configInteractiveSummary{Title: "New mission", Lines: lines}
}

func missionStartProgressSummary(stage int, missionPath string, detach bool, isolationMode, targetBranch string, checkpointEvery int, driftCheck bool, driftEvaluator string) configInteractiveSummary {
	lines := []string{
		"Start a mission after validation and any requested guardrail updates.",
		"Mission routing is used first, then provider defaults from orxtr config.",
	}
	switch stage {
	case 0:
		lines = append(lines,
			"Choose an existing mission file or enter one manually.",
		)
	case 1:
		lines = append(lines,
			"Mission file: "+displayPath(missionPath),
			"Choose whether to run in the foreground or detached.",
		)
	case 2:
		lines = append(lines,
			"Mission file: "+displayPath(missionPath),
			"Detached: "+boolLabel(detach),
			"Choose the isolation mode for this run.",
		)
	case 3:
		lines = append(lines,
			"Mission file: "+displayPath(missionPath),
			"Isolation: "+isolationMode,
			"Choose the branch the worktree should integrate back into.",
		)
	case 4:
		lines = append(lines,
			"Mission file: "+displayPath(missionPath),
			"Isolation: "+isolationMode,
			"Decide whether to add checkpoint pauses if they are missing.",
		)
	case 5:
		lines = append(lines,
			"Mission file: "+displayPath(missionPath),
			fmt.Sprintf("Checkpoint every: %d turns", checkpointEvery),
			"Choose how often orxtr should pause for checkpoints.",
		)
	case 6:
		lines = append(lines,
			"Mission file: "+displayPath(missionPath),
			"Isolation: "+isolationMode,
			"Decide whether to enable drift checks if they are missing.",
		)
	case 7:
		lines = append(lines,
			"Mission file: "+displayPath(missionPath),
			"Isolation: "+isolationMode,
			"Choose which provider should evaluate drift.",
		)
	default:
		lines = append(lines,
			"Ready to launch the mission.",
			"Mission file: "+displayPath(missionPath),
			"Detached: "+boolLabel(detach),
			"Isolation: "+isolationMode,
		)
		if strings.TrimSpace(targetBranch) != "" {
			lines = append(lines, "Target branch: "+targetBranch)
		}
		if checkpointEvery > 0 {
			lines = append(lines, fmt.Sprintf("Checkpoint every: %d turns", checkpointEvery))
		}
		if driftCheck {
			lines = append(lines, "Drift checks: enabled")
			if strings.TrimSpace(driftEvaluator) != "" {
				lines = append(lines, "Drift evaluator: "+driftEvaluator)
			}
		}
	}
	return configInteractiveSummary{Title: "Mission start", Lines: lines}
}

func missionStartPhaseChain(m *Mission) string {
	if m == nil || len(m.Phases) == 0 {
		return ""
	}
	parts := make([]string, 0, len(m.Phases))
	for _, phase := range m.Phases {
		name := strings.TrimSpace(phase.Name)
		if name == "" {
			continue
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, " -> ")
}

func missionStartExecutionSummary(cfg Config, m *Mission) string {
	if m == nil || len(m.Phases) == 0 {
		return ""
	}
	first := m.Phases[0]
	providerName := strings.TrimSpace(execution.PickString(first.Provider, cfg.DefaultProvider))
	if providerName == "" {
		providerName = ProviderCodex
	}
	model := strings.TrimSpace(missionProviderModel(cfg, providerName, first.Model))
	if model == "" {
		return providerName
	}
	return providerName + "/" + model
}

func missionRunCompactPhase(run *MissionRun) string {
	if run == nil {
		return ""
	}
	current := currentMissionPhase(run)
	if current == nil {
		return ""
	}
	return fmt.Sprintf("%s (%d/%d)", current.Name, run.CurrentPhase+1, len(run.Phases))
}

func renderMissionStartPreflight(w io.Writer, label, missionPath string, m *Mission, executionSummary string, executionPlan *missionStartExecutionPlan, existing []*MissionRun, warnings []string) {
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Pre-start Check")
	_, _ = fmt.Fprintf(w, "  Mission:   %s\n", displayPath(missionPath))
	if strings.TrimSpace(label) != "" {
		_, _ = fmt.Fprintf(w, "  Label:     %s\n", label)
	}
	if phases := missionStartPhaseChain(m); phases != "" {
		_, _ = fmt.Fprintf(w, "  Phases:    %s\n", phases)
	}
	if strings.TrimSpace(executionSummary) != "" {
		_, _ = fmt.Fprintf(w, "  Provider:  %s\n", executionSummary)
	}
	if executionPlan != nil {
		isolation := strings.TrimSpace(executionPlan.IsolationMode)
		if isolation == "" {
			isolation = schema.IsolationInPlace
		}
		line := isolation
		if isolation == schema.IsolationWorktree && strings.TrimSpace(executionPlan.TargetBranch) != "" {
			line += " (target: " + executionPlan.TargetBranch + ")"
		}
		_, _ = fmt.Fprintf(w, "  Isolation: %s\n", line)
	}
	if len(existing) > 0 {
		_, _ = fmt.Fprintf(w, "\n  %d existing mission(s) already use this TOML:\n", len(existing))
		for _, run := range existing {
			_, _ = fmt.Fprintf(w, "    %s  %s  %s  %s\n", missionLabelDisplay(run), missionRunStatusDisplay(run.Status), missionRunCompactPhase(run), relativeAge(run.UpdatedAt, timeNow()))
		}
	}
	if len(warnings) > 0 {
		for _, warning := range warnings {
			_, _ = fmt.Fprintf(w, "\n  Warning: %s\n", warning)
		}
	}
	_, _ = fmt.Fprintln(w)
}

func (a *App) confirmMissionStart(label, missionPath string, m *Mission, cfg Config, executionPlan *missionStartExecutionPlan, existing []*MissionRun, warnings []string) (bool, error) {
	renderMissionStartPreflight(a.stdout, label, missionPath, m, missionStartExecutionSummary(cfg, m), executionPlan, existing, warnings)
	reader := a.interactiveReader()
	confirmed, ok, err := runInteractiveConfirmLine(reader, interactiveConfirmPromptView{Label: "Proceed and start a new mission?", DefaultYes: false},
		func() { _, _ = fmt.Fprint(a.stdout, "Proceed and start a new mission? [y/N] ") },
		func() {},
		func() { _, _ = fmt.Fprintln(a.stdout, "enter y or n") },
	)
	if err != nil {
		return false, err
	}
	return ok && confirmed, nil
}

func boolLabel(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

type missionValidationGatePrecondition struct {
	Name         string `json:"name"`
	Precondition string `json:"precondition"`
	Class        string `json:"class,omitempty"`
}

type missionValidationPhaseBudget struct {
	Name                  string               `json:"name"`
	Provider              string               `json:"provider,omitempty"`
	Mode                  string               `json:"mode,omitempty"`
	RuleSet               string               `json:"rule_set,omitempty"`
	OnInsufficient        string               `json:"on_insufficient,omitempty"`
	ReworkTarget          string               `json:"rework_target,omitempty"`
	InsufficientRouting   string               `json:"insufficient_routing,omitempty"`
	BudgetExhaustedPolicy string               `json:"budget_exhausted_policy,omitempty"`
	Evaluator             missionEvaluatorView `json:"evaluator"`
	PromptBytes           int                  `json:"prompt_bytes"`
	MaxPromptBytes        int                  `json:"max_prompt_bytes,omitempty"`
	RulesBytes            int                  `json:"rules_bytes"`
	ContextBytes          int                  `json:"context_bytes"`
	CompiledBytes         int                  `json:"compiled_bytes"`
	MaxCompiledBytes      int                  `json:"max_compiled_bytes,omitempty"`
	Warnings              []string             `json:"warnings,omitempty"`
}

type missionArtifactRef struct {
	Name      string `json:"name"`
	PhaseName string `json:"phase_name"`
	RunID     string `json:"run_id"`
	Path      string `json:"path"`
}

func (a *App) runMission(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission")
	if len(args) == 0 {
		if a.interactiveEnabled() {
			return a.runMissionHub(ctx)
		}
		a.printCommandHelp("mission", fs)
		return 40
	}
	switch args[0] {
	case "-h", "--help", "help":
		a.printCommandHelp("mission", fs)
		return 0
	case "validate":
		return a.runMissionValidate(ctx, args[1:])
	case "init":
		return a.runMissionInit(ctx, args[1:])
	case "start":
		return a.runMissionStart(ctx, args[1:])
	case "status":
		return a.runMissionStatus(ctx, args[1:])
	case "show":
		return a.runMissionShow(ctx, args[1:])
	case "report":
		return a.runMissionReport(ctx, args[1:])
	case "continue":
		return a.runMissionContinue(ctx, args[1:])
	case "approve":
		return a.runMissionApprove(ctx, args[1:])
	case "reject":
		return a.runMissionReject(ctx, args[1:])
	case "skip":
		return a.runMissionSkip(ctx, args[1:])
	case "abort":
		return a.runMissionAbort(ctx, args[1:])
	case "stop":
		return a.runMissionStop(ctx, args[1:])
	case "promote":
		return a.runMissionPromote(ctx, args[1:])
	case "discard":
		return a.runMissionDiscard(ctx, args[1:])
	case "list":
		return a.runMissionList(ctx, args[1:])
	case "artifacts":
		return a.runMissionArtifacts(ctx, args[1:])
	case "artifact":
		return a.runMissionArtifact(ctx, args[1:])
	default:
		_, _ = fmt.Fprintf(a.stderr, "unknown mission subcommand: %s\n", args[0])
		a.printCommandHelp("mission", fs)
		return 40
	}
}

func (a *App) runMissionHub(ctx context.Context) int {
	if code := a.ensureInteractiveWorkspaceInitialized(ctx); code != 0 {
		return code
	}
	return a.runMissionDashboardHub(ctx, "Mission", false)
}

func (a *App) runMissionDashboardHub(ctx context.Context, label string, includeGlobal bool) int {
	if code := a.ensureInteractiveWorkspaceInitialized(ctx); code != 0 {
		return code
	}
	session := a.interactiveSession()
	defer closeInteractiveSession(session)
	for {
		store, err := openStore()
		if err != nil {
			return a.renderError(err)
		}
		items, err := loadMissionDashboardItems(ctx, store)
		_ = store.Close()
		if err != nil {
			return a.renderError(err)
		}
		detailLines := missionDashboardDetailLines(items)
		if includeGlobal {
			detailLines = missionDashboardHomeDetailLines(items)
		}
		choice, ok, err := session.Select(interactiveSelectPromptView{
			Label:       label,
			Options:     missionDashboardOptions(items, includeGlobal),
			DetailTitle: "Active missions",
			DetailLines: detailLines,
		})
		if err != nil {
			return a.renderError(err)
		}
		if !ok || choice == "back" || choice == "quit" {
			return 0
		}
		if strings.HasPrefix(choice, "mission:") {
			if code := a.runMissionDashboardDetail(ctx, session, strings.TrimPrefix(choice, "mission:")); code != 0 {
				return code
			}
			continue
		}
		switch choice {
		case "init":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionInit(ctx, nil) }); code != 0 {
				return code
			}
		case "start":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionStart(ctx, nil) }); code != 0 {
				return code
			}
		case "continue":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionContinue(ctx, nil) }); code != 0 {
				return code
			}
		case "status":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionStatus(ctx, nil) }); code != 0 {
				return code
			}
		case "show":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionShow(ctx, nil) }); code != 0 {
				return code
			}
		case "stop":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionStop(ctx, nil) }); code != 0 {
				return code
			}
		case "report":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionReport(ctx, nil) }); code != 0 {
				return code
			}
		case "list":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionList(ctx, nil) }); code != 0 {
				return code
			}
		case "promote":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionPromote(ctx, nil) }); code != 0 {
				return code
			}
		case "discard":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionDiscard(ctx, nil) }); code != 0 {
				return code
			}
		case "config":
			if code := a.runConfigHub(ctx); code != 0 {
				return code
			}
		case "doctor":
			if code := a.runDoctor(ctx, nil); code != 0 {
				return code
			}
		case "reference":
			if code := a.presentReferenceHomePage(); code != 0 {
				return code
			}
		}
	}
}

func loadMissionDashboardItems(ctx context.Context, store *Store) ([]missionRunListItem, error) {
	if store == nil {
		return nil, nil
	}
	workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
	if err != nil {
		return nil, err
	}
	runs, err := listMissionRunsForLookup(ctx, store, workspace, 20)
	if err != nil {
		return nil, err
	}
	active := make([]*MissionRun, 0, len(runs))
	for _, run := range runs {
		if missionRunIsActiveForCoTargetWarning(run) {
			active = append(active, run)
		}
	}
	if len(active) == 0 {
		return nil, nil
	}
	repoView, err := buildMissionRepoView(ctx, store, workspace, active)
	if err != nil {
		return missionRunListItems(nil, active), nil
	}
	return missionRunListItemsWithExecutionSummary(ctx, store, repoView, active), nil
}

func missionDashboardDetailLines(items []missionRunListItem) []string {
	if len(items) == 0 {
		return []string{
			"No active missions.",
			"Start a new mission or initialize one with `orxtr mission init`.",
		}
	}
	lines := make([]string, 0, len(items))
	for _, item := range items {
		run := item.MissionRun
		if run == nil {
			continue
		}
		provider := strings.TrimSpace(item.ExecutionProvider)
		if provider == "" {
			provider = "-"
		}
		if model := strings.TrimSpace(item.ExecutionModel); model != "" {
			provider += "/" + model
		}
		lines = append(lines, fmt.Sprintf("%s  %s  %s  %s  %s", missionLabelDisplay(run), missionRunStatusDisplay(run.Status), missionRunCompactPhase(run), relativeAge(run.UpdatedAt, timeNow()), provider))
	}
	return lines
}

func missionDashboardHomeDetailLines(items []missionRunListItem) []string {
	lines := append([]string(nil), missionDashboardDetailLines(items)...)
	lines = append(lines,
		"",
		"Tip",
		"---",
		"Easier from Codex or Claude Code.",
		"Ask your agent to read `orxtr reference`, create a mission,",
		"validate it, and start it for you.",
		"",
		"Example prompt",
		"--------------",
		"Use orxtr for this task. First read `orxtr reference`.",
		"Then create a `mission.toml` for the work below, validate it,",
		"and start the mission. Finally report the mission file path",
		"and run id.",
	)
	return lines
}

func missionDashboardOptions(items []missionRunListItem, includeGlobal bool) []interactiveOption {
	options := make([]interactiveOption, 0, len(items)+8)
	for _, item := range items {
		run := item.MissionRun
		if run == nil {
			continue
		}
		desc := missionRunStatusDisplay(run.Status)
		if phase := missionRunCompactPhase(run); phase != "" {
			desc += "   " + phase
		}
		options = append(options, interactiveOption{
			Label: missionLabelDisplay(run),
			Value: "mission:" + run.MissionRunID,
			Desc:  desc,
		})
	}
	if includeGlobal {
		options = append(options,
			interactiveOption{Label: "New", Value: "init", Desc: "Create a new mission"},
			interactiveOption{Label: "Start", Value: "start", Desc: "Start a new mission"},
			interactiveOption{Label: "Continue", Value: "continue", Desc: "Resume a paused mission"},
			interactiveOption{Label: "List", Value: "list", Desc: "List recent missions"},
			interactiveOption{Label: "Config", Value: "config", Desc: "Edit providers and defaults"},
			interactiveOption{Label: "Doctor", Value: "doctor", Desc: "Check providers and git setup"},
			interactiveOption{Label: "Reference", Value: "reference", Desc: "Open the embedded guide"},
			interactiveOption{Label: "Quit", Value: "quit"},
		)
		return options
	}
	options = append(options,
		interactiveOption{Label: "New", Value: "init", Desc: "Create a new mission"},
		interactiveOption{Label: "Start", Value: "start", Desc: "Start a mission"},
		interactiveOption{Label: "Continue", Value: "continue", Desc: "Continue a paused mission"},
		interactiveOption{Label: "Status", Value: "status", Desc: "Check mission progress"},
		interactiveOption{Label: "Details", Value: "show", Desc: "View full mission details"},
		interactiveOption{Label: "Stop", Value: "stop", Desc: "Stop or clean up a mission"},
		interactiveOption{Label: "Report", Value: "report", Desc: "View the execution report"},
		interactiveOption{Label: "List", Value: "list", Desc: "List recent missions"},
		interactiveOption{Label: "Promote", Value: "promote", Desc: "Merge a completed mission into the target branch"},
		interactiveOption{Label: "Discard", Value: "discard", Desc: "Remove a mission worktree"},
		interactiveOption{Label: "Back", Value: "back", Desc: "Go back to orxtr home"},
	)
	return options
}

func missionDashboardItemByID(items []missionRunListItem, missionRunID string) *missionRunListItem {
	for i := range items {
		if items[i].MissionRun != nil && strings.TrimSpace(items[i].MissionRunID) == strings.TrimSpace(missionRunID) {
			return &items[i]
		}
	}
	return nil
}

func missionDashboardDetailOptions(run *MissionRun) []interactiveOption {
	options := []interactiveOption{
		{Label: "Status", Value: "status", Desc: "Show compact mission status"},
		{Label: "Details", Value: "show", Desc: "Show full mission detail"},
	}
	switch {
	case run == nil:
	case run.Status == MissionRunRunning:
		options = append(options, interactiveOption{Label: "Stop", Value: "stop", Desc: "Cancel the active run and abort the mission"})
	case strings.HasPrefix(run.Status, "paused_"):
		options = append(options,
			interactiveOption{Label: "Continue", Value: "continue", Desc: "Resume the paused mission"},
			interactiveOption{Label: "Stop", Value: "stop", Desc: "Abort this mission"},
		)
	case run.Status == MissionRunCompleted || run.Status == MissionRunFailed:
		if run.IsolationMode == schema.IsolationWorktree {
			options = append(options, interactiveOption{Label: "Stop", Value: "stop", Desc: "Clean up this mission worktree"})
		}
	}
	if run != nil && missionPromoteAllowedWithMode(run, false) == nil {
		options = append(options, interactiveOption{Label: "Promote", Value: "promote", Desc: "Promote this mission to the target branch"})
	}
	if run != nil && missionDiscardAllowed(run) == nil {
		options = append(options, interactiveOption{Label: "Discard", Value: "discard", Desc: "Discard this mission worktree"})
	}
	options = append(options, interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission dashboard"})
	return options
}

func missionDashboardDetailLinesForItem(item missionRunListItem) []string {
	run := item.MissionRun
	if run == nil {
		return nil
	}
	lines := []string{
		"Status: " + missionRunStatusDisplay(run.Status),
		"Phase: " + missionShowValue(missionRunCompactPhase(run), "-"),
		"Elapsed: " + relativeAge(run.UpdatedAt, timeNow()),
	}
	provider := strings.TrimSpace(item.ExecutionProvider)
	if provider != "" {
		if model := strings.TrimSpace(item.ExecutionModel); model != "" {
			provider += "/" + model
		}
		lines = append(lines, "Provider: "+provider)
	}
	current := currentMissionPhase(run)
	if current != nil && strings.TrimSpace(current.ErrorCode) != "" {
		lines = append(lines, "Error: "+current.ErrorCode)
	}
	return lines
}

func (a *App) runMissionDashboardDetail(ctx context.Context, session interactiveSession, missionRunID string) int {
	for {
		store, err := openStore()
		if err != nil {
			return a.renderError(err)
		}
		items, err := loadMissionDashboardItems(ctx, store)
		item := missionDashboardItemByID(items, missionRunID)
		_ = store.Close()
		if err != nil {
			return a.renderError(err)
		}
		if item == nil || item.MissionRun == nil {
			session.Summary("Mission unavailable", []string{"The selected mission is no longer active.", "Use `orxtr mission list` to review recent missions."})
			return 0
		}
		run := item.MissionRun
		choice, ok, err := session.Select(interactiveSelectPromptView{
			Label:       missionLabelDisplay(run),
			Options:     missionDashboardDetailOptions(run),
			AllowBack:   true,
			DetailTitle: "Mission",
			DetailLines: missionDashboardDetailLinesForItem(*item),
		})
		if err != nil {
			return a.renderError(err)
		}
		if !ok || choice == "back" || choice == interactiveBackValue {
			return 0
		}
		switch choice {
		case "status":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionStatus(ctx, []string{run.MissionRunID}) }); code != 0 {
				return code
			}
		case "show":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionShow(ctx, []string{run.MissionRunID}) }); code != 0 {
				return code
			}
		case "continue":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionContinue(ctx, []string{run.MissionRunID}) }); code != 0 {
				return code
			}
		case "stop":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionStop(ctx, []string{run.MissionRunID}) }); code != 0 {
				return code
			}
		case "promote":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionPromote(ctx, []string{run.MissionRunID}) }); code != 0 {
				return code
			}
		case "discard":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runMissionDiscard(ctx, []string{run.MissionRunID}) }); code != 0 {
				return code
			}
		}
	}
}

func (a *App) runMissionValidate(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission validate")
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) != 1 {
		a.printCommandHelp("mission validate", fs)
		return 40
	}

	missionPath, err := resolveMissionCLIPath(fs.Args()[0])
	if err != nil {
		return a.renderError(err)
	}
	m, missionHash, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		return a.renderError(err)
	}
	if len(m.Phases) == 0 {
		return a.renderError(nonPhasedMissionExecutionError())
	}

	workspaceRoot := ""
	var workspace WorkspaceInfo
	providers := []string(nil)
	phaseBudgets := []missionValidationPhaseBudget(nil)
	cfg := Config{}
	haveConfig := false
	resolvedCfg, resolvedWorkspace, resolvedProviders, permissionWarnings, err := a.validateMissionEnvironment(ctx, missionPath, m)
	if err != nil {
		return a.renderError(err)
	}
	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()
	phaseBudgets, err = estimateMissionPromptBudgets(ctx, store, resolvedCfg, resolvedWorkspace, m)
	if err != nil {
		return a.renderError(err)
	}
	cfg = resolvedCfg
	haveConfig = true
	workspace = resolvedWorkspace
	workspaceRoot = resolvedWorkspace.WorkspaceRoot
	providers = resolvedProviders

	report := missionValidationReport{
		MissionPath:                   missionPath,
		MissionHash:                   missionHash,
		WorkspaceRoot:                 workspaceRoot,
		Goal:                          m.Goal,
		Phased:                        true,
		Phases:                        len(m.Phases),
		VerificationGates:             len(m.VerificationGates),
		VerificationGateClasses:       missionValidationVerificationGateClasses(m),
		VerificationGatePreconditions: missionValidationVerificationGatePreconditions(m),
		PhaseGateTypes:                missionValidationPhaseGateTypes(m),
		Providers:                     providers,
		Warnings:                      append(missionValidationWarnings(workspace, m), permissionWarnings...),
		PhaseBudgets:                  phaseBudgets,
	}
	if haveConfig {
		report.MissionAutoContinue = missionpkg.ResolveMissionMaxAutoContinue(m, &cfg.MissionDefaults)
		report.MissionAutoContinueSource = missionpkg.MissionMaxAutoContinueSource(m, &cfg.MissionDefaults)
		report.MissionAutoContinueConfigured = strings.TrimSpace(report.MissionAutoContinueSource) != ""
		report.MissionTokenBudgetTotal = missionpkg.ResolveMissionTokenBudgetTotal(m, &cfg.MissionDefaults)
		report.MissionTokenBudgetSource = missionpkg.MissionTokenBudgetSource(m, &cfg.MissionDefaults)
		report.MissionTokenBudgetConfigured = strings.TrimSpace(report.MissionTokenBudgetSource) != ""
	}
	if jsonOut {
		if err := a.writeJSON(report); err != nil {
			return a.renderError(err)
		}
		return 0
	}

	_, _ = fmt.Fprintln(a.stdout, "mission valid")
	_, _ = fmt.Fprintf(a.stdout, "path: %s\n", displayPath(report.MissionPath))
	if report.WorkspaceRoot != "" {
		_, _ = fmt.Fprintf(a.stdout, "workspace: %s\n", displayPath(report.WorkspaceRoot))
	}
	_, _ = fmt.Fprintf(a.stdout, "goal: %s\n", summarizeInline(report.Goal, 120))
	_, _ = fmt.Fprintf(a.stdout, "phases: %d\n", report.Phases)
	_, _ = fmt.Fprintf(a.stdout, "verification gates: %d\n", report.VerificationGates)
	if report.MissionAutoContinueConfigured {
		_, _ = fmt.Fprintf(a.stdout, "mission auto-continue: %d", report.MissionAutoContinue)
		if strings.TrimSpace(report.MissionAutoContinueSource) != "" {
			_, _ = fmt.Fprintf(a.stdout, " (%s)", report.MissionAutoContinueSource)
		}
		_, _ = fmt.Fprintln(a.stdout)
	}
	if report.MissionTokenBudgetConfigured {
		_, _ = fmt.Fprintf(a.stdout, "mission token budget: %d", report.MissionTokenBudgetTotal)
		if strings.TrimSpace(report.MissionTokenBudgetSource) != "" {
			_, _ = fmt.Fprintf(a.stdout, " (%s)", report.MissionTokenBudgetSource)
		}
		_, _ = fmt.Fprintln(a.stdout)
	}
	if len(report.VerificationGateClasses) > 0 {
		_, _ = fmt.Fprintf(a.stdout, "verification gate classes: %s\n", formatValidationCountMap(report.VerificationGateClasses))
	}
	if len(report.VerificationGatePreconditions) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "verification gate preconditions:")
		for _, item := range report.VerificationGatePreconditions {
			line := fmt.Sprintf("  - %s: %s", item.Name, item.Precondition)
			if strings.TrimSpace(item.Class) != "" {
				line += " [" + item.Class + "]"
			}
			_, _ = fmt.Fprintln(a.stdout, line)
		}
	}
	if len(report.PhaseGateTypes) > 0 {
		_, _ = fmt.Fprintf(a.stdout, "phase gate types: %s\n", formatValidationCountMap(report.PhaseGateTypes))
	}
	if len(report.Providers) > 0 {
		_, _ = fmt.Fprintf(a.stdout, "providers: %s\n", strings.Join(report.Providers, ", "))
	}
	for _, warning := range report.Warnings {
		_, _ = fmt.Fprintf(a.stdout, "warning: %s\n", warning)
	}
	if len(report.PhaseBudgets) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "phase budgets:")
		for _, phase := range report.PhaseBudgets {
			_, _ = fmt.Fprintf(a.stdout, "  - %s: prompt=%dB compiled=%dB", phase.Name, phase.PromptBytes, phase.CompiledBytes)
			if phase.MaxCompiledBytes > phase.CompiledBytes {
				_, _ = fmt.Fprintf(a.stdout, "..%dB", phase.MaxCompiledBytes)
			}
			_, _ = fmt.Fprintln(a.stdout)
			if routing := strings.TrimSpace(phase.InsufficientRouting); routing != "" {
				_, _ = fmt.Fprintf(a.stdout, "    insufficient policy: %s\n", routing)
			}
			if policy := strings.TrimSpace(phase.BudgetExhaustedPolicy); policy != "" {
				_, _ = fmt.Fprintf(a.stdout, "    budget exhausted policy: %s\n", humanizeDisplayCode(policy))
			}
			if strings.TrimSpace(phase.Evaluator.Summary) != "" {
				_, _ = fmt.Fprintf(a.stdout, "    Evaluator: %s\n", phase.Evaluator.Summary)
			}
			for _, warning := range phase.Warnings {
				_, _ = fmt.Fprintf(a.stdout, "    warning: %s\n", warning)
			}
		}
	}
	return 0
}

func (a *App) runMissionInit(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission init")
	var templateName, goal string
	var force bool
	var quotaEnabled bool
	var quotaSessionPercent int
	var quotaWeeklyPercent int
	var quotaOnThreshold string
	var checkpointEvery int
	var driftCheck bool
	var driftEvaluator string
	fs.StringVar(&templateName, "template", missionpkg.ScaffoldTemplatePhased, "Mission template to scaffold")
	fs.StringVar(&goal, "goal", "", "Mission goal text (defaults to the file name)")
	fs.BoolVar(&force, "force", false, "Overwrite an existing mission file")
	fs.IntVar(&checkpointEvery, "checkpoint-every", 0, "Seed a mission-level checkpoint policy with review pauses every N turns")
	fs.BoolVar(&driftCheck, "drift-check", false, "Seed a mission-level drift policy with defaults")
	fs.StringVar(&driftEvaluator, "drift-evaluator", "", "Seed drift evaluator provider override (codex or claude)")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) != 1 {
		if a.interactiveEnabled() && len(fs.Args()) == 0 {
			session := a.interactiveSession()
			defer closeInteractiveSession(session)
			view := missionInitInteractiveView(goal)
			var pathValue, goalValue, templateValue string
			enableQuota := false
			enableCheckpoint := false
			enableDrift := false
			stage := 0
			for stage < 11 {
				summary := missionInitProgressSummary(stage, pathValue, goalValue, templateValue, quotaEnabled, quotaSessionPercent, quotaWeeklyPercent, quotaOnThreshold, checkpointEvery, driftCheck, driftEvaluator)
				session.Summary(summary.Title, summary.Lines)
				switch stage {
				case 0:
					value, ok, err := session.Text(view.MissionFile)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						return 0
					}
					pathValue = value
					stage = 1
				case 1:
					value, ok, err := session.Text(view.Goal)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						pathValue = ""
						stage = 0
						continue
					}
					goalValue = value
					stage = 2
				case 2:
					templateView := view.Template
					templateView.AllowBack = true
					value, ok, err := session.Select(templateView)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						return 0
					}
					if value == interactiveBackValue {
						stage = 1
						continue
					}
					templateValue = value
					stage = 3
				case 3:
					value, ok, err := session.Confirm(view.SeedQuota)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						stage = 2
						continue
					}
					enableQuota = value
					quotaEnabled = value
					if !enableQuota {
						quotaSessionPercent = 0
						quotaWeeklyPercent = 0
						quotaOnThreshold = ""
						stage = 7
						continue
					}
					stage = 4
				case 4:
					value, ok, err := session.Text(view.SessionQuota)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						stage = 3
						continue
					}
					if _, scanErr := fmt.Sscanf(value, "%d", &quotaSessionPercent); scanErr != nil {
						return a.renderError(Wrap(CodeConfigInvalid, "quota.windows.session.threshold_percent must be an integer", scanErr))
					}
					stage = 5
				case 5:
					value, ok, err := session.Text(view.WeeklyQuota)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						stage = 4
						continue
					}
					if _, scanErr := fmt.Sscanf(value, "%d", &quotaWeeklyPercent); scanErr != nil {
						return a.renderError(Wrap(CodeConfigInvalid, "quota.windows.weekly.threshold_percent must be an integer", scanErr))
					}
					stage = 6
				case 6:
					quotaView := view.QuotaAction
					quotaView.AllowBack = true
					value, ok, err := session.Select(quotaView)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						return 0
					}
					if value == interactiveBackValue {
						stage = 5
						continue
					}
					quotaOnThreshold = value
					stage = 7
				case 7:
					value, ok, err := session.Confirm(view.SeedCheckpoint)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						if enableQuota {
							stage = 6
						} else {
							stage = 3
						}
						continue
					}
					enableCheckpoint = value
					if !enableCheckpoint {
						checkpointEvery = 0
						stage = 9
						continue
					}
					stage = 8
				case 8:
					value, ok, err := session.Text(view.CheckpointEvery)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						stage = 7
						continue
					}
					if _, scanErr := fmt.Sscanf(value, "%d", &checkpointEvery); scanErr != nil {
						return a.renderError(Wrap(CodeConfigInvalid, "checkpoint.every_n_turns must be an integer", scanErr))
					}
					stage = 9
				case 9:
					value, ok, err := session.Confirm(view.SeedDrift)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						if enableCheckpoint {
							stage = 8
						} else {
							stage = 7
						}
						continue
					}
					enableDrift = value
					driftCheck = enableDrift
					if !enableDrift {
						driftEvaluator = ""
						stage = 11
						continue
					}
					stage = 10
				case 10:
					driftView := view.DriftEvaluator
					driftView.AllowBack = true
					value, ok, err := session.Select(driftView)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						return 0
					}
					if value == interactiveBackValue {
						stage = 9
						continue
					}
					driftEvaluator = value
					stage = 11
				}
			}
			return a.runMissionInitWithOptions(ctx, pathValue, templateValue, goalValue, force, quotaEnabled, quotaSessionPercent, quotaWeeklyPercent, quotaOnThreshold, checkpointEvery, driftCheck, driftEvaluator)
		}
		a.printCommandHelp("mission init", fs)
		return 40
	}
	return a.runMissionInitWithOptions(ctx, fs.Args()[0], templateName, goal, force, quotaEnabled, quotaSessionPercent, quotaWeeklyPercent, quotaOnThreshold, checkpointEvery, driftCheck, driftEvaluator)
}

func (a *App) runMissionInitWithOptions(ctx context.Context, requestedPath, templateName, goal string, force bool, quotaEnabled bool, quotaSessionPercent int, quotaWeeklyPercent int, quotaOnThreshold string, checkpointEvery int, driftCheck bool, driftEvaluator string) int {
	missionPath, err := resolveMissionCLIPath(requestedPath)
	if err != nil {
		return a.renderError(err)
	}
	if !force {
		if _, err := os.Stat(missionPath); err == nil {
			return a.renderError(Wrap(CodeConfigInvalid, "mission file already exists; use --force to overwrite it", nil))
		} else if !os.IsNotExist(err) {
			return a.renderError(Wrap(CodeInternal, "stat mission file", err))
		}
	}

	if strings.TrimSpace(goal) != "" && strings.TrimSpace(templateName) == missionpkg.ScaffoldTemplatePhased {
		cwd, err := osGetwd()
		if err != nil {
			return a.renderError(Wrap(CodeInternal, "resolve current directory", err))
		}
		workspace, err := ResolveInitWorkspace(missionWorkspaceBase(cwd, missionPath))
		if err != nil {
			return a.renderError(err)
		}
		cfg, err := LoadConfig(workspace.WorkspaceRoot, ConfigOverrides{})
		if err != nil {
			return a.renderError(err)
		}
		store, err := openStore()
		if err != nil {
			return a.renderError(err)
		}
		globalRuleRoot := store.GlobalRulesRoot()
		if err := store.Close(); err != nil {
			return a.renderError(Wrap(CodeInternal, "close store", err))
		}

		draft, err := missionpkg.DraftMission(ctx, missionpkg.DraftRequest{
			MissionPath:    missionPath,
			Goal:           goal,
			TemplateName:   templateName,
			Config:         cfg,
			Workspace:      workspace,
			GlobalRuleRoot: globalRuleRoot,
			ProviderFor: func(cfg schema.Config, name string) (Provider, error) {
				return a.providerFor(cfg, name)
			},
		})
		if err != nil {
			return a.renderError(err)
		}
		content, err := applyMissionInitPolicies(draft.Content, quotaEnabled, quotaSessionPercent, quotaWeeklyPercent, quotaOnThreshold, checkpointEvery, driftCheck, driftEvaluator)
		if err != nil {
			return a.renderError(err)
		}
		m, _, err := writeMissionInitContent(missionPath, content)
		if err != nil {
			return a.renderError(err)
		}
		_, _ = fmt.Fprintln(a.stdout, "Mission drafted.")
		_, _ = fmt.Fprintf(a.stdout, "  Path: %s\n", displayPath(missionPath))
		_, _ = fmt.Fprintf(a.stdout, "  Source: %s\n", draft.Source)
		if draft.Provider != "" {
			_, _ = fmt.Fprintf(a.stdout, "  Provider: %s\n", draft.Provider)
		}
		_, _ = fmt.Fprintf(a.stdout, "  Attempts: %d\n", draft.Attempts)
		if draft.FallbackReason != "" {
			_, _ = fmt.Fprintf(a.stdout, "  Fallback reason: %s\n", draft.FallbackReason)
		}
		_, _ = fmt.Fprintf(a.stdout, "  Goal: %s\n", summarizeInline(m.Goal, 120))
		_, _ = fmt.Fprintf(a.stdout, "  Phases: %d\n", len(m.Phases))
		for _, warning := range draft.Warnings {
			_, _ = fmt.Fprintf(a.stdout, "  Warning: %s\n", warning)
		}
		_, _ = fmt.Fprintf(a.stdout, "\nNext: review the generated mission, then run:\n  orxtr mission start %s\n", displayPath(missionPath))
		return 0
	}

	content, err := missionpkg.RenderScaffold(templateName, missionPath, goal)
	if err != nil {
		return a.renderError(Wrap(CodeConfigInvalid, "render mission scaffold", err))
	}
	contentBytes, err := applyMissionInitPolicies([]byte(content), quotaEnabled, quotaSessionPercent, quotaWeeklyPercent, quotaOnThreshold, checkpointEvery, driftCheck, driftEvaluator)
	if err != nil {
		return a.renderError(err)
	}
	m, _, err := writeMissionInitContent(missionPath, contentBytes)
	if err != nil {
		return a.renderError(err)
	}
	_, _ = fmt.Fprintln(a.stdout, "Mission scaffolded.")
	_, _ = fmt.Fprintf(a.stdout, "  Path: %s\n", displayPath(missionPath))
	_, _ = fmt.Fprintf(a.stdout, "  Template: %s\n", templateName)
	_, _ = fmt.Fprintf(a.stdout, "  Goal: %s\n", summarizeInline(m.Goal, 120))
	_, _ = fmt.Fprintf(a.stdout, "  Phases: %d\n", len(m.Phases))
	_, _ = fmt.Fprintf(a.stdout, "\nNext: validate the mission, then run:\n  orxtr mission start %s\n", displayPath(missionPath))
	return 0
}

func applyMissionInitPolicies(content []byte, quotaEnabled bool, quotaSessionPercent int, quotaWeeklyPercent int, quotaOnThreshold string, checkpointEvery int, driftCheck bool, driftEvaluator string) ([]byte, error) {
	if !quotaEnabled && checkpointEvery == 0 && !driftCheck && strings.TrimSpace(driftEvaluator) == "" {
		return content, nil
	}
	var mission schema.Mission
	if err := toml.Unmarshal(content, &mission); err != nil {
		return nil, Wrap(CodeConfigInvalid, "parse generated mission", err)
	}
	if checkpointEvery < 0 {
		return nil, Wrap(CodeConfigInvalid, "--checkpoint-every must be >= 0", nil)
	}
	if quotaSessionPercent < 0 || quotaSessionPercent > 100 {
		return nil, Wrap(CodeConfigInvalid, "quota.windows.session.threshold_percent must be between 0 and 100", nil)
	}
	if quotaWeeklyPercent < 0 || quotaWeeklyPercent > 100 {
		return nil, Wrap(CodeConfigInvalid, "quota.windows.weekly.threshold_percent must be between 0 and 100", nil)
	}
	if quotaEnabled {
		if mission.Quota == nil {
			mission.Quota = &schema.QuotaPolicy{}
		}
		mission.Quota.Enabled = true
		mission.Quota.Defaults.OnThreshold = strings.TrimSpace(quotaOnThreshold)
		mission.Quota.Windows.Session = schema.QuotaWindow{
			Enabled:          quotaSessionPercent > 0,
			ThresholdPercent: quotaSessionPercent,
		}
		mission.Quota.Windows.Weekly = schema.QuotaWindow{
			Enabled:          quotaWeeklyPercent > 0,
			ThresholdPercent: quotaWeeklyPercent,
		}
	}
	if checkpointEvery > 0 && mission.Checkpoint == nil {
		mission.Checkpoint = &schema.CheckpointPolicy{
			EveryNTurns: checkpointEvery,
			Action:      schema.CheckpointActionReview,
		}
	}
	if driftCheck || strings.TrimSpace(driftEvaluator) != "" {
		if mission.Drift == nil {
			mission.Drift = &schema.DriftPolicy{
				Enabled:             true,
				EvaluateEveryNTurns: 3,
				Action:              schema.DriftActionPause,
			}
		}
		mission.Drift.Enabled = true
		if strings.TrimSpace(driftEvaluator) != "" {
			mission.Drift.EvaluatorProvider = strings.TrimSpace(driftEvaluator)
		}
	}
	data, err := toml.Marshal(mission)
	if err != nil {
		return nil, Wrap(CodeInternal, "marshal mission scaffold", err)
	}
	return data, nil
}

func writeMissionInitContent(missionPath string, content []byte) (*Mission, string, error) {
	if err := os.MkdirAll(filepath.Dir(missionPath), 0o700); err != nil {
		return nil, "", Wrap(CodeInternal, "create mission directory", err)
	}
	if err := WriteFileAtomic(missionPath, content, 0o600); err != nil {
		return nil, "", Wrap(CodeInternal, "write mission scaffold", err)
	}
	return missionpkg.LoadAndValidate(missionPath)
}

func (a *App) runMissionStart(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission start")
	var jsonOut, detach, assumeYes bool
	var isolationMode string
	var targetBranch string
	var promotionStrategy string
	var label string
	var driftCheck bool
	var driftEvery int
	var driftEvaluator string
	var driftAction string
	var checkpointPatterns stringListFlag
	var checkpointEvery int
	var checkpointMaxTurns int
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&detach, "detach", false, "Run the phased mission in background")
	fs.BoolVar(&assumeYes, "yes", false, "Skip pre-start confirmation")
	fs.BoolVar(&assumeYes, "y", false, "Skip pre-start confirmation")
	fs.StringVar(&label, "label", "", "Persistent human-friendly mission label")
	fs.StringVar(&isolationMode, "isolation", "", "Execution isolation mode: worktree (default in git repos) or inplace")
	fs.StringVar(&targetBranch, "target-branch", "", "Target branch for isolated worktree execution")
	fs.StringVar(&promotionStrategy, "promotion", "", "Integration strategy for isolated worktree missions: merge, squash, or ff-only")
	fs.BoolVar(&driftCheck, "drift-check", false, "Enable drift evaluation with defaults")
	fs.IntVar(&driftEvery, "drift-every", 0, "Evaluate drift every N completed turns")
	fs.StringVar(&driftEvaluator, "drift-evaluator", "", "Evaluator provider override for drift checks")
	fs.StringVar(&driftAction, "drift-action", "", "Action to take on drift: pause, notify, or auto_correct")
	fs.IntVar(&checkpointEvery, "checkpoint-every", 0, "Pause every N completed turns")
	fs.Var(&checkpointPatterns, "checkpoint-on", "Pause when a changed path matches this glob (repeatable)")
	fs.IntVar(&checkpointMaxTurns, "checkpoint-max-turns", 0, "Pause when the phase reaches this many turns")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) != 1 {
		if a.interactiveEnabled() && len(fs.Args()) == 0 && !jsonOut {
			session := a.interactiveSession()
			defer closeInteractiveSession(session)
			view := missionStartInteractiveView(targetBranch, nil)
			missionPath := ""
			stage := 0
			enableCheckpoint := false
			enableDrift := false
			for stage < 8 {
				summary := missionStartProgressSummary(stage, missionPath, detach, isolationMode, targetBranch, checkpointEvery, driftCheck, driftEvaluator)
				session.Summary(summary.Title, summary.Lines)
				switch stage {
				case 0:
					value, ok, err := a.promptMissionFile(session)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						return 0
					}
					missionPath = value
					stage = 1
				case 1:
					value, ok, err := session.Confirm(view.RunDetached)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						missionPath = ""
						stage = 0
						continue
					}
					detach = value
					stage = 2
				case 2:
					isolationView := view.Isolation
					isolationView.Options = missionStartIsolationOptionsForMission(missionPath)
					isolationView.AllowBack = true
					value, ok, err := session.Select(isolationView)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						return 0
					}
					if value == interactiveBackValue {
						stage = 1
						continue
					}
					isolationMode = value
					if isolationMode == schema.IsolationWorktree {
						stage = 3
					} else {
						targetBranch = ""
						stage = 4
					}
				case 3:
					value, ok, err := session.Text(view.TargetBranch)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						stage = 2
						continue
					}
					targetBranch = value
					stage = 4
				case 4:
					value, ok, err := session.Confirm(view.SeedCheckpoint)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						if isolationMode == schema.IsolationWorktree {
							stage = 3
						} else {
							stage = 2
						}
						continue
					}
					enableCheckpoint = value
					if !enableCheckpoint {
						checkpointEvery = 0
						stage = 6
						continue
					}
					stage = 5
				case 5:
					value, ok, err := session.Text(view.CheckpointEvery)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						stage = 4
						continue
					}
					if _, scanErr := fmt.Sscanf(value, "%d", &checkpointEvery); scanErr != nil {
						return a.renderError(Wrap(CodeConfigInvalid, "checkpoint.every_n_turns must be an integer", scanErr))
					}
					stage = 6
				case 6:
					value, ok, err := session.Confirm(view.SeedDrift)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						if enableCheckpoint {
							stage = 5
						} else {
							stage = 4
						}
						continue
					}
					enableDrift = value
					driftCheck = enableDrift
					if !enableDrift {
						driftEvaluator = ""
						stage = 8
						continue
					}
					stage = 7
				case 7:
					driftView := view.DriftEvaluator
					driftView.AllowBack = true
					value, ok, err := session.Select(driftView)
					if err != nil {
						return a.renderError(err)
					}
					if !ok {
						return 0
					}
					if value == interactiveBackValue {
						stage = 6
						continue
					}
					driftEvaluator = value
					stage = 8
				}
			}
			return a.runMissionStartWithOptions(ctx, missionPath, jsonOut, detach, assumeYes, label, isolationMode, targetBranch, promotionStrategy, driftCheck, driftEvery, driftEvaluator, driftAction, checkpointPatterns, checkpointEvery, checkpointMaxTurns)
		}
		a.printCommandHelp("mission start", fs)
		return 40
	}
	return a.runMissionStartWithOptions(ctx, fs.Args()[0], jsonOut, detach, assumeYes, label, isolationMode, targetBranch, promotionStrategy, driftCheck, driftEvery, driftEvaluator, driftAction, checkpointPatterns, checkpointEvery, checkpointMaxTurns)
}

func (a *App) runMissionStartWithOptions(ctx context.Context, requestedMissionPath string, jsonOut, detach, assumeYes bool, requestedLabel, isolationMode, targetBranch, promotionStrategy string, driftCheck bool, driftEvery int, driftEvaluator, driftAction string, checkpointPatterns stringListFlag, checkpointEvery, checkpointMaxTurns int) int {
	missionPath, err := resolveMissionCLIPath(requestedMissionPath)
	if err != nil {
		return a.renderError(err)
	}
	m, missionHash, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		return a.renderError(err)
	}
	m, err = applyMissionStartCheckpointOverrides(m, missionStartCheckpointOverrides{
		EveryNTurns:    checkpointEvery,
		OnFilePatterns: checkpointPatterns,
		OnMaxTurns:     checkpointMaxTurns,
	})
	if err != nil {
		return a.renderError(err)
	}
	m, err = applyMissionStartDriftOverrides(m, missionStartDriftOverrides{
		Enabled:             driftCheck,
		EvaluateEveryNTurns: driftEvery,
		EvaluatorProvider:   strings.TrimSpace(driftEvaluator),
		Action:              strings.TrimSpace(driftAction),
	})
	if err != nil {
		return a.renderError(err)
	}
	if len(m.Phases) == 0 {
		return a.renderError(nonPhasedMissionExecutionError())
	}

	cwd, err := osGetwd()
	if err != nil {
		return a.renderError(Wrap(CodeInternal, "resolve current directory", err))
	}

	workspaceBase := missionWorkspaceBase(cwd, missionPath)
	configRoot := ""
	if initWorkspace, initErr := ResolveInitWorkspace(workspaceBase); initErr == nil {
		configRoot = initWorkspace.WorkspaceRoot
	}
	cfg, err := LoadConfig(configRoot, ConfigOverrides{})
	if err != nil {
		return a.renderError(err)
	}
	m = missionpkg.MissionWithConfigDefaults(m, &cfg.MissionDefaults)

	workspace, err := ResolveWorkspace(workspaceBase, phasedMissionAllowOutsideGit(m, cfg))
	if err != nil {
		return a.renderError(err)
	}
	permissionWarnings, err := missionPermissionWarnings(cfg, m)
	if err != nil {
		return a.renderError(err)
	}
	isolationMode = resolveMissionStartIsolationMode(ctx, isolationMode, workspace)

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()
	scopeRuns, err := listMissionRunsForLookup(ctx, store, workspace, 0)
	if err != nil {
		return a.renderError(err)
	}
	label := strings.TrimSpace(requestedLabel)
	if label != "" {
		if err := validateMissionLabel(label); err != nil {
			return a.renderError(err)
		}
		if missionRunLabelConflicts(scopeRuns, label, "") {
			return a.renderError(Wrap(CodeConfigInvalid, fmt.Sprintf("mission label %q is already in use in this workspace scope", label), nil))
		}
	} else {
		label = nextAutoMissionLabel(scopeRuns, missionPath)
	}
	if isolationMode == schema.IsolationWorktree {
		inventory, err := sweepMissionRepoWorktrees(ctx, store, workspace, workspace.WorkspaceRoot, cfg)
		if err != nil {
			return a.renderError(err)
		}
		if inventory.ExecutionWorktreeCount >= missionrun.DefaultMaxExecutionWorktreesPerRepo {
			return a.renderError(Wrap(CodeWorkspaceLocked, fmt.Sprintf("repository %q already has %d managed execution worktrees; finish integration, discard, or wait for cleanup before starting another isolated mission", workspace.RepoID, inventory.ExecutionWorktreeCount), nil))
		}
	}

	executionPlan, err := resolveMissionStartExecutionPlan(ctx, store, workspace, isolationMode, targetBranch, promotionStrategy, missionPath)
	if err != nil {
		return a.renderError(err)
	}
	existingSameMission := activeMissionRunsForPath(scopeRuns, missionPath, executionPlan.MissionRunID)
	startWarnings := append([]string(nil), executionPlan.Warnings...)
	startWarnings = append(startWarnings, permissionWarnings...)
	if len(existingSameMission) > 0 {
		startWarnings = append(startWarnings, fmt.Sprintf("%d existing mission(s) already use this mission file", len(existingSameMission)))
	}
	if !jsonOut && a.interactiveEnabled() && !a.nonInteractive && !assumeYes && len(startWarnings) > 0 {
		confirmed, err := a.confirmMissionStart(label, missionPath, m, cfg, executionPlan, existingSameMission, startWarnings)
		if err != nil {
			return a.renderError(err)
		}
		if !confirmed {
			_, _ = fmt.Fprintln(a.stdout, "Aborted. No mission started.")
			return 0
		}
	} else if !jsonOut && len(startWarnings) > 0 {
		for _, warning := range startWarnings {
			_, _ = fmt.Fprintf(a.stdout, "warning: %s\n", warning)
		}
	}
	defer func() {
		if executionPlan == nil || executionPlan.IsolationMode != schema.IsolationWorktree || strings.TrimSpace(executionPlan.MissionRunID) == "" {
			return
		}
		if _, err := store.GetMissionRun(ctx, executionPlan.MissionRunID); err == nil {
			return
		}
		cleanupAbandonedMissionExecutionPlan(ctx, executionPlan)
	}()

	progress := a.commandProgressReporter(jsonOut, detach)
	input := phasepkg.ExecuteInput{
		Mission:           m,
		MissionPath:       missionPath,
		MissionHash:       missionHash,
		Label:             label,
		StartWarnings:     startWarnings,
		Config:            cfg,
		Workspace:         executionPlan.Workspace,
		SourceWorkspace:   executionPlan.SourceWorkspace,
		MissionRunID:      executionPlan.MissionRunID,
		IsolationMode:     executionPlan.IsolationMode,
		TargetBranch:      executionPlan.TargetBranch,
		CandidateBranch:   executionPlan.CandidateBranch,
		BaseHead:          executionPlan.BaseHead,
		PromotionStrategy: executionPlan.PromotionStrategy,
	}
	if detach {
		missionRun, err := phasepkg.PrepareMissionRun(ctx, store, input, phasepkg.ExecutorDeps{
			Now:                 timeNow,
			NewMissionRunID:     NewMissionRunID,
			FetchQuotaSnapshots: a.fetchQuotaSnapshots,
		})
		if err != nil {
			return a.renderError(err)
		}
		if missionRun.Status != schema.MissionRunRunning {
			return a.finishMissionCommand(ctx, store, missionRun, m, cfg, executionPlan.Workspace, jsonOut)
		}
		missionRun.Detached = true
		missionRun.UpdatedAt = nowRFC3339(timeNow())
		if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
			return a.renderError(err)
		}
		if a.missionDetachRunner != nil {
			err = a.missionDetachRunner(missionRun.MissionRunID)
		} else {
			err = spawnDetachedMissionSupervisor(missionRun.MissionRunID, missionDetachSpawnDeps())
		}
		if err != nil {
			return a.renderError(err)
		}
		if err := a.renderDetachedMissionRunID(missionRun.MissionRunID, jsonOut); err != nil {
			return a.renderError(err)
		}
		return 0
	}

	missionRun, err := phasepkg.ExecuteMission(ctx, store, input, phaseExecutorDeps(a, progress))
	if err != nil {
		return a.renderError(err)
	}
	return a.finishMissionCommand(ctx, store, missionRun, m, cfg, executionPlan.Workspace, jsonOut)
}

func nonPhasedMissionExecutionError() error {
	return Wrap(CodeConfigInvalid, "mission does not define [[phases]]; orxtr now requires phased missions for execution. Convert this file into a single-phase mission, or run `orxtr mission init <mission.toml>` to scaffold a phased mission.", nil)
}

func (a *App) promptMissionFile(session interactiveSession) (string, bool, error) {
	workspaceRoot, err := currentConfigWorkspaceRoot()
	if err != nil {
		return "", false, err
	}
	candidates := discoverMissionFiles(workspaceRoot)
	for len(candidates) > 0 {
		view := missionStartInteractiveView("",
			missionFilePickerOptions(candidates),
		)
		value, ok, err := session.Select(view.MissionFile)
		if err != nil || !ok {
			return "", ok, err
		}
		if value != "__manual__" {
			return value, true, nil
		}
		textView := missionInitInteractiveView("")
		value, ok, err = session.Text(textView.MissionFile)
		if err != nil {
			return "", false, err
		}
		if !ok {
			continue
		}
		return value, true, nil
	}
	textView := missionInitInteractiveView("")
	return session.Text(textView.MissionFile)
}

func discoverMissionFiles(workspaceRoot string) []string {
	root := strings.TrimSpace(workspaceRoot)
	if root == "" {
		if cwd, err := osGetwd(); err == nil {
			root = cwd
		}
	}
	if root == "" {
		return nil
	}
	found := []string{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".orxtr":
				if path != root {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".toml") {
			return nil
		}
		if _, _, loadErr := missionpkg.LoadAndValidate(path); loadErr == nil {
			found = append(found, path)
		}
		if len(found) >= 20 {
			return io.EOF
		}
		return nil
	})
	sort.Strings(found)
	return found
}

type missionStartCheckpointOverrides struct {
	EveryNTurns    int
	OnFilePatterns []string
	OnMaxTurns     int
}

type missionStartDriftOverrides struct {
	Enabled             bool
	EvaluateEveryNTurns int
	EvaluatorProvider   string
	Action              string
}

func applyMissionStartCheckpointOverrides(m *schema.Mission, overrides missionStartCheckpointOverrides) (*schema.Mission, error) {
	if m == nil {
		return nil, Wrap(CodeConfigInvalid, "mission is required", nil)
	}
	if overrides.EveryNTurns < 0 {
		return nil, Wrap(CodeConfigInvalid, "--checkpoint-every must be >= 0", nil)
	}
	if overrides.OnMaxTurns < 0 {
		return nil, Wrap(CodeConfigInvalid, "--checkpoint-max-turns must be >= 0", nil)
	}
	patterns := make([]string, 0, len(overrides.OnFilePatterns))
	for i, pattern := range overrides.OnFilePatterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			return nil, Wrap(CodeConfigInvalid, fmt.Sprintf("--checkpoint-on[%d] must not be empty", i), nil)
		}
		if _, err := filepath.Match(pattern, "checkpoint.validation"); err != nil {
			return nil, Wrap(CodeConfigInvalid, fmt.Sprintf("--checkpoint-on[%d] is not a valid glob", i), err)
		}
		patterns = append(patterns, pattern)
	}
	if overrides.EveryNTurns == 0 && overrides.OnMaxTurns == 0 && len(patterns) == 0 {
		return m, nil
	}
	if m.Checkpoint != nil {
		return m, nil
	}
	clone := *m
	if len(m.Tasks) > 0 {
		clone.Tasks = append([]string(nil), m.Tasks...)
	}
	if len(m.DoneCriteria) > 0 {
		clone.DoneCriteria = append([]string(nil), m.DoneCriteria...)
	}
	if len(m.AllowedAssumptions) > 0 {
		clone.AllowedAssumptions = append([]string(nil), m.AllowedAssumptions...)
	}
	if len(m.ForbiddenActions) > 0 {
		clone.ForbiddenActions = append([]string(nil), m.ForbiddenActions...)
	}
	if len(m.CodingConventions) > 0 {
		clone.CodingConventions = append([]string(nil), m.CodingConventions...)
	}
	if len(m.VerificationGates) > 0 {
		clone.VerificationGates = append([]schema.VerificationGate(nil), m.VerificationGates...)
	}
	if len(m.AutoResponsePolicy) > 0 {
		clone.AutoResponsePolicy = append([]string(nil), m.AutoResponsePolicy...)
	}
	if len(m.EscalationTriggers) > 0 {
		clone.EscalationTriggers = append([]string(nil), m.EscalationTriggers...)
	}
	if len(m.Phases) > 0 {
		clone.Phases = append([]schema.Phase(nil), m.Phases...)
	}
	clone.Checkpoint = &schema.CheckpointPolicy{
		EveryNTurns:    overrides.EveryNTurns,
		OnFilePatterns: patterns,
		OnMaxTurns:     overrides.OnMaxTurns,
		Action:         schema.CheckpointActionReview,
	}
	return &clone, nil
}

func applyMissionStartDriftOverrides(m *schema.Mission, overrides missionStartDriftOverrides) (*schema.Mission, error) {
	if m == nil {
		return nil, Wrap(CodeConfigInvalid, "mission is required", nil)
	}
	if overrides.EvaluateEveryNTurns < 0 {
		return nil, Wrap(CodeConfigInvalid, "--drift-every must be >= 0", nil)
	}
	if overrides.EvaluatorProvider != "" && overrides.EvaluatorProvider != ProviderCodex && overrides.EvaluatorProvider != ProviderClaude {
		return nil, Wrap(CodeConfigInvalid, "--drift-evaluator must be codex or claude", nil)
	}
	if overrides.Action != "" {
		switch overrides.Action {
		case schema.DriftActionPause, schema.DriftActionNotify, schema.DriftActionAutoCorrect:
		default:
			return nil, Wrap(CodeConfigInvalid, "--drift-action must be pause, notify, or auto_correct", nil)
		}
	}
	if !overrides.Enabled && overrides.EvaluateEveryNTurns == 0 && overrides.EvaluatorProvider == "" && overrides.Action == "" {
		return m, nil
	}
	if m.Drift != nil {
		return m, nil
	}
	clone := *m
	if len(m.Tasks) > 0 {
		clone.Tasks = append([]string(nil), m.Tasks...)
	}
	if len(m.DoneCriteria) > 0 {
		clone.DoneCriteria = append([]string(nil), m.DoneCriteria...)
	}
	if len(m.AllowedAssumptions) > 0 {
		clone.AllowedAssumptions = append([]string(nil), m.AllowedAssumptions...)
	}
	if len(m.ForbiddenActions) > 0 {
		clone.ForbiddenActions = append([]string(nil), m.ForbiddenActions...)
	}
	if len(m.CodingConventions) > 0 {
		clone.CodingConventions = append([]string(nil), m.CodingConventions...)
	}
	if len(m.VerificationGates) > 0 {
		clone.VerificationGates = append([]schema.VerificationGate(nil), m.VerificationGates...)
	}
	if len(m.AutoResponsePolicy) > 0 {
		clone.AutoResponsePolicy = append([]string(nil), m.AutoResponsePolicy...)
	}
	if len(m.EscalationTriggers) > 0 {
		clone.EscalationTriggers = append([]string(nil), m.EscalationTriggers...)
	}
	if len(m.Phases) > 0 {
		clone.Phases = append([]schema.Phase(nil), m.Phases...)
	}
	driftMode := schema.DriftModeSelf
	if overrides.EvaluatorProvider != "" {
		driftMode = ""
	}
	clone.Drift = &schema.DriftPolicy{
		Enabled:             true,
		EvaluateEveryNTurns: defaultInt(overrides.EvaluateEveryNTurns, 5),
		EvaluatorProvider:   overrides.EvaluatorProvider,
		Mode:                driftMode,
		Threshold:           schema.DriftThresholdMajor,
		Action:              execution.PickString(overrides.Action, schema.DriftActionPause),
		MaxDriftScore:       4,
		MaxAutoCorrections:  2,
	}
	return &clone, nil
}

func defaultInt(value, fallback int) int {
	if value != 0 {
		return value
	}
	return fallback
}

func resolveMissionStartIsolationMode(ctx context.Context, raw string, workspace WorkspaceInfo) string {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		return raw
	}
	if workspace.IsGitRepo {
		if _, err := resolveMissionTargetBranch(ctx, workspace.WorkspaceRoot, ""); err == nil {
			return schema.IsolationWorktree
		}
		return schema.IsolationInPlace
	}
	return schema.IsolationInPlace
}

func (a *App) runMissionStatus(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission status")
	var jsonOut bool
	var verbose bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&verbose, "verbose", false, "Show detailed mission status")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission status", fs)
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
	if err := a.renderMissionRunWithOptions(store, missionRun, jsonOut, missionRenderOptions{
		ReadRecoveryApplied: readRecovered,
		Compact:             !verbose,
	}); err != nil {
		return a.renderError(err)
	}
	return 0
}

func (a *App) runMissionContinue(ctx context.Context, args []string) int {
	if len(args) == 0 && a.interactiveEnabled() {
		return a.runMissionContinueInteractive(ctx)
	}
	return a.runMissionResume(ctx, "continue", args)
}

func (a *App) runMissionContinueInteractive(ctx context.Context) int {
	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
	if err != nil {
		return a.renderError(err)
	}
	runs, err := listMissionRunsForLookup(ctx, store, workspace, 10)
	if err != nil {
		return a.renderError(err)
	}
	options := missionContinuePickerOptions(runs)
	if len(options) == 0 {
		return a.renderError(Wrap(CodeRunNotFound, "no paused mission runs found", nil))
	}
	session := a.interactiveSession()
	defer closeInteractiveSession(session)
	for {
		selected, ok, err := session.Select(interactiveSelectPromptView{Label: "Choose a mission to continue", Options: options})
		if err != nil {
			return a.renderError(err)
		}
		if !ok {
			return 0
		}
		missionRun, err := loadSelectedMissionRun(ctx, store, selected)
		if err != nil {
			return a.renderError(err)
		}
		summary, err := buildMissionContinueSummary(ctx, store, missionRun)
		if err != nil {
			return a.renderError(err)
		}

		action, feedback, err := a.promptMissionContinueAction(session, missionRun, summary)
		if err != nil {
			return a.renderError(err)
		}
		if action == interactiveBackValue {
			continue
		}
		if strings.TrimSpace(action) == "" {
			return 0
		}
		switch action {
		case "approve":
			return a.runMissionApprove(ctx, []string{missionRun.MissionRunID})
		case "reject":
			return a.runMissionReject(ctx, []string{missionRun.MissionRunID, feedback})
		case "abort":
			return a.runMissionAbort(ctx, []string{missionRun.MissionRunID})
		case "skip":
			return a.runMissionSkip(ctx, []string{missionRun.MissionRunID})
		case "accept_suggestion":
			return a.runMissionResume(ctx, "continue", []string{"--accept-suggestion", missionRun.MissionRunID})
		case "ignore_drift":
			return a.runMissionResume(ctx, "continue", []string{"--ignore-drift", missionRun.MissionRunID})
		case "continue":
			if strings.TrimSpace(feedback) == "" {
				return a.runMissionResume(ctx, "continue", []string{missionRun.MissionRunID})
			}
			return a.runMissionResume(ctx, "continue", []string{missionRun.MissionRunID, feedback})
		default:
			return 0
		}
	}
}

type interactiveActionOption struct {
	Option          interactiveOption
	NeedsFeedback   bool
	FeedbackLabel   string
	NormalizedValue string
}

type missionContinueSummaryItem struct {
	Label string
	Value string
}

type missionContinueSummary struct {
	Title string
	Items []missionContinueSummaryItem
}

type missionExecutionSummary struct {
	Provider string
	Model    string
	Effort   string
	Source   string
}

func missionContinueActionPreviewLines(summary missionContinueSummary, action interactiveActionOption) []string {
	lines := append([]string(nil), missionContinueSummaryLines(summary)...)
	lines = append(lines, "step: review action", "action: "+action.Option.Label)
	if outcome := missionContinueActionOutcomeLine(action); outcome != "" {
		lines = append(lines, outcome)
	}
	if action.NeedsFeedback {
		lines = append(lines, "next: provide operator feedback")
	} else {
		lines = append(lines, "next: execute this recovery action")
	}
	return lines
}

func missionContinueActionOutcomeLine(action interactiveActionOption) string {
	switch normalizedInteractiveActionValue(action) {
	case "approve":
		return "result: advance to the next mission phase"
	case "reject":
		return "result: rerun the current phase with operator feedback"
	case "abort":
		return "result: stop the mission immediately"
	case "skip":
		return "result: skip the current phase and continue"
	case "accept_suggestion":
		return "result: resume with the latest drift suggestion"
	case "ignore_drift":
		return "result: resume without evaluator steering"
	case "continue":
		if action.NeedsFeedback {
			return "result: resume with additional operator steering"
		}
		return "result: resume the current mission flow"
	default:
		return ""
	}
}

func (a *App) promptMissionContinueAction(session interactiveSession, missionRun *MissionRun, summary missionContinueSummary) (string, string, error) {
	if missionRun == nil {
		return "", "", nil
	}
	session.Summary(summary.Title, missionContinueSummaryLines(summary))
	actionOptions, err := missionContinueActionOptions(missionRun)
	if err != nil {
		return "", "", err
	}
	options := make([]interactiveOption, 0, len(actionOptions))
	actionsByValue := make(map[string]interactiveActionOption, len(actionOptions))
	for _, action := range actionOptions {
		options = append(options, action.Option)
		actionsByValue[action.Option.Value] = action
	}
	for {
		choice, ok, err := session.Select(interactiveSelectPromptView{Label: "Next action", Options: options, AllowBack: true})
		if err != nil || !ok {
			return "", "", err
		}
		if choice == interactiveBackValue {
			return interactiveBackValue, "", nil
		}
		if choice == "back" {
			return interactiveBackValue, "", nil
		}
		selected := actionsByValue[choice]
		session.Summary(fmt.Sprintf("%s: %s", summary.Title, selected.Option.Label), missionContinueActionPreviewLines(summary, selected))
		if !selected.NeedsFeedback {
			return normalizedInteractiveActionValue(selected), "", nil
		}
		feedbackLabel := selected.FeedbackLabel
		if strings.TrimSpace(feedbackLabel) == "" {
			feedbackLabel = "Feedback"
		}
		session.Summary(
			fmt.Sprintf("%s: %s", summary.Title, selected.Option.Label),
			append(missionContinueActionPreviewLines(summary, selected), "step: provide feedback", "feedback: required"),
		)
		feedback, ok, err := session.Text(interactiveTextPromptView{Label: feedbackLabel, AllowEmpty: false})
		if err != nil {
			return "", "", err
		}
		if !ok {
			continue
		}
		return normalizedInteractiveActionValue(selected), feedback, nil
	}
}

func missionContinuePickerOptions(runs []*MissionRun) []interactiveOption {
	options := make([]interactiveOption, 0, len(runs))
	for _, run := range runs {
		if !missionRunVisibleInContinueInteractive(run) {
			continue
		}
		label := fmt.Sprintf("%s [%s]", run.MissionRunID, run.Status)
		desc := displayPath(run.MissionPath)
		if current := currentMissionPhase(run); current != nil && strings.TrimSpace(current.Name) != "" {
			desc += " phase=" + current.Name
		}
		if recovery := missionContinueRecoveryLabel(run.Status); recovery != "" {
			desc += " recovery=" + recovery
		}
		options = append(options, interactiveOption{Label: label, Value: run.MissionRunID, Desc: desc})
	}
	return options
}

func missionContinueActionOptions(missionRun *MissionRun) ([]interactiveActionOption, error) {
	if !missionRunVisibleInContinueInteractive(missionRun) {
		return nil, Wrap(CodeRunNotResumable, "mission continue interactive requires paused_approval, paused_findings_routing, paused_quota, paused_checkpoint, paused_drift, paused_savepoint, or paused_failure status", nil)
	}
	switch missionRun.Status {
	case MissionRunPausedApproval:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Approve", Value: "approve", Desc: "Advance to the next phase"}},
			{Option: interactiveOption{Label: "Reject with feedback", Value: "reject", Desc: "Rerun the current phase with operator feedback"}, NeedsFeedback: true, FeedbackLabel: "Feedback"},
			{Option: interactiveOption{Label: "Abort", Value: "abort", Desc: "Stop the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	case MissionRunPausedFindingsRouting:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Continue", Value: "continue", Desc: "Accept findings and advance"}},
			{Option: interactiveOption{Label: "Reject with feedback", Value: "reject", Desc: "Rerun the current phase"}, NeedsFeedback: true, FeedbackLabel: "Feedback"},
			{Option: interactiveOption{Label: "Abort", Value: "abort", Desc: "Stop the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	case MissionRunPausedCheckpoint:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Continue", Value: "continue", Desc: "Resume from the checkpoint"}},
			{Option: interactiveOption{Label: "Continue with feedback", Value: "continue_feedback", Desc: "Resume with steering feedback"}, NeedsFeedback: true, FeedbackLabel: "Feedback", NormalizedValue: "continue"},
			{Option: interactiveOption{Label: "Abort", Value: "abort", Desc: "Stop the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	case MissionRunPausedDrift:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Accept suggestion", Value: "accept_suggestion", Desc: "Apply the latest drift steering suggestion"}},
			{Option: interactiveOption{Label: "Continue with feedback", Value: "continue_feedback", Desc: "Resume with custom steering"}, NeedsFeedback: true, FeedbackLabel: "Feedback", NormalizedValue: "continue"},
			{Option: interactiveOption{Label: "Ignore drift", Value: "ignore_drift", Desc: "Resume without evaluator steering"}},
			{Option: interactiveOption{Label: "Abort", Value: "abort", Desc: "Stop the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	case MissionRunPausedSavepoint:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Continue", Value: "continue", Desc: "Accept the savepoint and advance"}},
			{Option: interactiveOption{Label: "Abort", Value: "abort", Desc: "Stop the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	case MissionRunPausedFailure:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Retry current phase", Value: "continue", Desc: "Resume the failed phase"}},
			{Option: interactiveOption{Label: "Retry with feedback", Value: "continue_feedback", Desc: "Resume with operator steering"}, NeedsFeedback: true, FeedbackLabel: "Feedback", NormalizedValue: "continue"},
			{Option: interactiveOption{Label: "Skip phase", Value: "skip", Desc: "Continue without the failed phase"}},
			{Option: interactiveOption{Label: "Abort", Value: "abort", Desc: "Stop the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	case MissionRunPausedQuota:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Continue", Value: "continue", Desc: "Re-check quota and continue"}},
			{Option: interactiveOption{Label: "Abort", Value: "abort", Desc: "Stop the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	default:
		return []interactiveActionOption{
			{Option: interactiveOption{Label: "Continue", Value: "continue", Desc: "Resume the mission"}},
			{Option: interactiveOption{Label: "Back", Value: "back", Desc: "Return to the mission picker"}},
		}, nil
	}
}

func normalizedInteractiveActionValue(option interactiveActionOption) string {
	if strings.TrimSpace(option.NormalizedValue) != "" {
		return option.NormalizedValue
	}
	return option.Option.Value
}

func missionContinueSummaryView(missionRun *MissionRun, executionSummary missionExecutionSummary) missionContinueSummary {
	if missionRun == nil {
		return missionContinueSummary{}
	}
	items := []missionContinueSummaryItem{
		{Label: "Run", Value: missionRun.MissionRunID},
		{Label: "Status", Value: missionRunStatusDisplay(missionRun.Status)},
		{Label: "Recovery", Value: missionContinueRecoveryLabel(missionRun.Status)},
		{Label: "Step", Value: "choose action"},
		{Label: "Path", Value: displayPath(missionRun.MissionPath)},
	}
	if current := currentMissionPhase(missionRun); current != nil && strings.TrimSpace(current.Name) != "" {
		items = append(items, missionContinueSummaryItem{Label: "Phase", Value: current.Name})
	}
	if provider := strings.TrimSpace(executionSummary.Provider); provider != "" {
		items = append(items, missionContinueSummaryItem{Label: "Provider", Value: provider})
	}
	if model := strings.TrimSpace(executionSummary.Model); model != "" {
		items = append(items, missionContinueSummaryItem{Label: "Model", Value: model})
	}
	if effort := strings.TrimSpace(executionSummary.Effort); effort != "" {
		items = append(items, missionContinueSummaryItem{Label: "Effort", Value: effort})
	}
	if source := strings.TrimSpace(humanMissionExecutionSource(executionSummary.Source)); source != "" {
		items = append(items, missionContinueSummaryItem{Label: "Source", Value: source})
	}
	if hint := strings.TrimSpace(missionShowActionHint(missionRun, nil)); hint != "" {
		items = append(items, missionContinueSummaryItem{Label: "Guidance", Value: hint})
	}
	if budget := strings.TrimSpace(renderTokenBudgetLine(missionRun.TokenBudgetTotal, missionRun.TokenBudgetRemaining, missionRun.TokenBudgetStatus, missionRun.TokenBudgetReason)); budget != "" {
		items = append(items, missionContinueSummaryItem{Label: "Token budget", Value: budget})
	}
	if quotaLine := strings.TrimSpace(renderMissionQuotaLine(missionRun)); quotaLine != "" {
		items = append(items, missionContinueSummaryItem{Label: "Quota", Value: quotaLine})
	}
	return missionContinueSummary{
		Title: fmt.Sprintf("Continue %s", missionRun.MissionRunID),
		Items: items,
	}
}

func humanMissionExecutionSource(source string) string {
	switch strings.TrimSpace(source) {
	case "run":
		return "current run"
	case "resolved_config":
		return "resolved config"
	default:
		return strings.TrimSpace(source)
	}
}

func buildMissionContinueSummary(ctx context.Context, store *Store, missionRun *MissionRun) (missionContinueSummary, error) {
	executionSummary, err := resolveCurrentPhaseExecutionSummary(ctx, store, missionRun)
	if err != nil {
		return missionContinueSummary{}, err
	}
	return missionContinueSummaryView(missionRun, executionSummary), nil
}

func missionContinueRecoveryLabel(status string) string {
	switch strings.TrimSpace(status) {
	case MissionRunPausedApproval:
		return "approval gate"
	case MissionRunPausedFindingsRouting:
		return "findings routing"
	case MissionRunPausedCheckpoint:
		return "checkpoint resume"
	case MissionRunPausedDrift:
		return "drift handling"
	case MissionRunPausedSavepoint:
		return "savepoint decision"
	case MissionRunPausedFailure:
		return "failure recovery"
	case MissionRunPausedQuota:
		return "quota guardrail"
	default:
		return ""
	}
}

func missionContinueSummaryLines(view missionContinueSummary) []string {
	lines := make([]string, 0, len(view.Items))
	for _, item := range view.Items {
		if strings.TrimSpace(item.Label) == "" || strings.TrimSpace(item.Value) == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s: %s", item.Label, item.Value))
	}
	return lines
}

func missionRunVisibleInContinueInteractive(missionRun *MissionRun) bool {
	if missionRun == nil {
		return false
	}
	if err := missionRunActionAllowedAfterDiscard(missionRun, "mission continue"); err != nil {
		return false
	}
	switch missionRun.Status {
	case MissionRunPausedApproval,
		MissionRunPausedFindingsRouting,
		MissionRunPausedQuota,
		MissionRunPausedCheckpoint,
		MissionRunPausedDrift,
		MissionRunPausedSavepoint,
		MissionRunPausedFailure:
		return true
	default:
		return false
	}
}

func (a *App) runMissionApprove(ctx context.Context, args []string) int {
	return a.runMissionResume(ctx, "approve", args)
}

func (a *App) runMissionReject(ctx context.Context, args []string) int {
	return a.runMissionResume(ctx, "reject", args)
}

func (a *App) runMissionSkip(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission skip")
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission skip", fs)
		return 40
	}

	missionRunID := ""
	if len(fs.Args()) == 1 {
		missionRunID = strings.TrimSpace(fs.Args()[0])
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRun, err := loadSelectedMissionRun(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	if err := missionSkipAllowed(missionRun); err != nil {
		return a.renderError(err)
	}
	if missionRun.Detached {
		shouldSpawn, err := scheduleDetachedMissionAction(ctx, store, missionRun, "skip", "")
		if err != nil {
			return a.renderError(err)
		}
		if shouldSpawn {
			if a.missionDetachRunner != nil {
				err = a.missionDetachRunner(missionRun.MissionRunID)
			} else {
				err = spawnDetachedMissionSupervisor(missionRun.MissionRunID, missionDetachSpawnDeps())
			}
			if err != nil {
				return a.renderError(err)
			}
		}
		if err := a.renderDetachedMissionRunID(missionRun.MissionRunID, jsonOut); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	missionSnapshot, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		return a.renderError(err)
	}
	cfg, workspace, err := loadMissionRuntimeConfigAndWorkspace(missionRun)
	if err != nil {
		return a.renderError(err)
	}

	progress := a.commandProgressReporter(jsonOut, false)
	skipped, err := phasepkg.SkipMission(ctx, store, phasepkg.ResumeInput{
		MissionRun: missionRun,
		Mission:    missionSnapshot,
		Config:     cfg,
		Workspace:  workspace,
	}, phaseExecutorDeps(a, progress))
	if err != nil {
		return a.renderError(err)
	}
	return a.finishMissionCommand(ctx, store, skipped, missionSnapshot, cfg, workspace, jsonOut)
}

func (a *App) runMissionAbort(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission abort")
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission abort", fs)
		return 40
	}

	missionRunID := ""
	if len(fs.Args()) == 1 {
		missionRunID = strings.TrimSpace(fs.Args()[0])
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRun, err := loadSelectedMissionRun(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	aborted, err := abortMissionRun(ctx, store, missionRun)
	if err != nil {
		return a.renderError(err)
	}
	if err := a.renderMissionRun(store, aborted, jsonOut); err != nil {
		return a.renderError(err)
	}
	return missionRunExitCode(aborted.Status)
}

func abortMissionRun(ctx context.Context, store *Store, missionRun *MissionRun) (*MissionRun, error) {
	if err := missionAbortAllowed(missionRun); err != nil {
		return nil, err
	}
	if missionRun.Status == MissionRunPausedCheckpoint {
		if _, err := missionpkg.UpdateLatestCheckpointResponseLocalFirst(
			store,
			missionRun,
			"abort",
			"",
			nil,
			missionpkg.ArtifactDeps{},
		); err != nil {
			return nil, err
		}
	}
	return phasepkg.AbortMission(ctx, store, missionRun, phasepkg.ExecutorDeps{
		Now: timeNow,
		MaterializeMissionReport: func(ctx context.Context, store *Store, missionRun *MissionRun) error {
			return materializeMissionReportBestEffort(ctx, store, missionRun, false)
		},
	})
}

func missionStopPickerOptions(runs []*MissionRun) []interactiveOption {
	options := make([]interactiveOption, 0, len(runs))
	for _, run := range runs {
		if run == nil || run.PromotionStatus == schema.PromotionDiscarded {
			continue
		}
		label := missionLabelDisplay(run)
		desc := missionRunStatusDisplay(run.Status)
		if phase := missionRunCompactPhase(run); phase != "" {
			desc += "  " + phase
		}
		options = append(options, interactiveOption{Label: label, Value: label, Desc: desc})
	}
	return options
}

func (a *App) confirmMissionStop(message string) (bool, error) {
	reader := a.interactiveReader()
	confirmed, ok, err := runInteractiveConfirmLine(reader, interactiveConfirmPromptView{Label: message, DefaultYes: false},
		func() { _, _ = fmt.Fprintf(a.stdout, "%s [y/N] ", message) },
		func() {},
		func() { _, _ = fmt.Fprintln(a.stdout, "enter y or n") },
	)
	if err != nil {
		return false, err
	}
	return ok && confirmed, nil
}

func missionStopSummary(run *MissionRun) string {
	if run == nil {
		return ""
	}
	parts := []string{missionLabelDisplay(run), missionRunStatusDisplay(run.Status)}
	if phase := missionRunCompactPhase(run); phase != "" {
		parts = append(parts, phase)
	}
	return strings.Join(parts, "  ")
}

func (a *App) runMissionStop(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission stop")
	var cleanup bool
	fs.BoolVar(&cleanup, "cleanup", false, "Also remove the worktree and branch when possible")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission stop", fs)
		return 40
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	ref := ""
	if len(fs.Args()) == 1 {
		ref = strings.TrimSpace(fs.Args()[0])
	}
	if ref == "" && a.interactiveEnabled() {
		_, runs, err := missionLookupRuns(ctx, store)
		if err != nil {
			return a.renderError(err)
		}
		options := missionStopPickerOptions(runs)
		if len(options) == 0 {
			return a.renderError(Wrap(CodeRunNotFound, "no mission runs found", nil))
		}
		session := a.interactiveSession()
		defer closeInteractiveSession(session)
		selected, ok, err := session.Select(interactiveSelectPromptView{Label: "Which mission should stop?", Options: options})
		if err != nil {
			return a.renderError(err)
		}
		if !ok {
			return 0
		}
		ref = selected
	}

	missionRun, err := loadSelectedMissionRun(ctx, store, ref)
	if err != nil {
		return a.renderError(err)
	}
	if a.interactiveEnabled() && !a.nonInteractive {
		_, _ = fmt.Fprintln(a.stdout, missionStopSummary(missionRun))
		confirmed, err := a.confirmMissionStop("Stop this mission?")
		if err != nil {
			return a.renderError(err)
		}
		if !confirmed {
			_, _ = fmt.Fprintln(a.stdout, "Aborted. Mission unchanged.")
			return 0
		}
	}

	stopped := missionRun
	switch missionRun.Status {
	case MissionRunRunning:
		var cancelErr error
		current := currentMissionPhase(missionRun)
		if current == nil || strings.TrimSpace(current.RunID) == "" {
			cancelErr = Wrap(CodeRunNotResumable, "mission is running without an attached phase run; forcing stop through reconciliation", nil)
		} else {
			run, runErr := store.GetRun(ctx, current.RunID)
			if runErr != nil {
				return a.renderError(runErr)
			}
			_, cancelErr = cancelActiveRunAndWait(ctx, store, run, 30*time.Second)
		}
		recovered, _, recoverErr := recoverMissionRunForReadResult(ctx, store, missionRun, true)
		if recoverErr != nil {
			if cancelErr != nil {
				return a.renderError(cancelErr)
			}
			return a.renderError(recoverErr)
		}
		stopped = recovered
		if stopped.Status == MissionRunRunning {
			stopped, err = pauseMissionRunForReadRecovery(ctx, store, stopped, missionRunRecoveryReasonForSupervisorError(stopped))
			if err != nil {
				if cancelErr != nil {
					return a.renderError(cancelErr)
				}
				return a.renderError(err)
			}
		}
		if stopped.Status != MissionRunCompleted && stopped.Status != MissionRunFailed {
			stopped, err = abortMissionRun(ctx, store, stopped)
			if err != nil {
				return a.renderError(err)
			}
		}
	case MissionRunPausedApproval, MissionRunPausedFindingsRouting, MissionRunPausedQuota, MissionRunPausedCheckpoint, MissionRunPausedDrift, MissionRunPausedSavepoint, MissionRunPausedFailure:
		stopped, err = abortMissionRun(ctx, store, missionRun)
		if err != nil {
			return a.renderError(err)
		}
	case MissionRunCompleted, MissionRunFailed:
		stopped = missionRun
	default:
		return a.renderError(Wrap(CodeRunNotResumable, fmt.Sprintf("mission stop is not allowed from status %q", missionRun.Status), nil))
	}

	if !cleanup && a.interactiveEnabled() && !a.nonInteractive && stopped.IsolationMode == schema.IsolationWorktree && missionDiscardAllowed(stopped) == nil {
		confirmed, err := a.confirmMissionStop("Clean up worktree and branch?")
		if err != nil {
			return a.renderError(err)
		}
		cleanup = confirmed
	}
	if cleanup && stopped.IsolationMode == schema.IsolationWorktree && missionDiscardAllowed(stopped) == nil {
		result, err := discardMissionRun(ctx, store, stopped, true)
		if err != nil {
			return a.renderError(err)
		}
		stopped = result.MissionRun
	}

	if err := a.renderMissionRun(store, stopped, false); err != nil {
		return a.renderError(err)
	}
	return missionRunExitCode(stopped.Status)
}

func (a *App) runMissionPromote(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission promote")
	var jsonOut bool
	var detail bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&detail, "detail", false, "Print the latest promotion attempt detail as JSON after the summary")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission promote", fs)
		return 40
	}

	missionRunID := ""
	if len(fs.Args()) == 1 {
		missionRunID = strings.TrimSpace(fs.Args()[0])
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRun, err := loadSelectedMissionRun(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	snapshot, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		return a.renderError(err)
	}
	result, err := promoteMissionRun(ctx, store, missionRun, snapshot)
	if err != nil {
		return a.renderError(err)
	}
	if jsonOut {
		if err := a.writeJSON(result); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if err := a.renderMissionRun(store, result.MissionRun, false); err != nil {
		return a.renderError(err)
	}
	switch result.MissionRun.PromotionStatus {
	case schema.PromotionPromoted:
		_, _ = fmt.Fprintf(a.stdout, "manual integration promoted isolated mission into %s using %s\n", result.MissionRun.TargetBranch, result.MissionRun.PromotionStrategy)
	case schema.PromotionBlocked:
		_, _ = fmt.Fprintf(a.stdout, "manual integration blocked: %s\n", result.MissionRun.PromotionBlockedReason)
	default:
		_, _ = fmt.Fprintf(a.stdout, "manual integration status: %s\n", result.MissionRun.PromotionStatus)
	}
	if detail && result.Attempt != nil {
		_, _ = fmt.Fprintln(a.stdout)
		if data, marshalErr := json.MarshalIndent(result.Attempt, "", "  "); marshalErr == nil {
			_, _ = fmt.Fprintln(a.stdout, string(data))
		} else {
			return a.renderError(Wrap(CodeInternal, "marshal promotion attempt detail", marshalErr))
		}
	}
	return 0
}

func (a *App) runMissionDiscard(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission discard")
	var jsonOut bool
	var deleteBranch bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&deleteBranch, "delete-branch", false, "Delete the candidate branch after discarding the mission")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission discard", fs)
		return 40
	}

	missionRunID := ""
	if len(fs.Args()) == 1 {
		missionRunID = strings.TrimSpace(fs.Args()[0])
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRun, err := loadSelectedMissionRun(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	result, err := discardMissionRun(ctx, store, missionRun, deleteBranch)
	if err != nil {
		return a.renderError(err)
	}
	if jsonOut {
		if err := a.writeJSON(result); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if err := a.renderMissionRun(store, result.MissionRun, false); err != nil {
		return a.renderError(err)
	}
	switch {
	case result.BranchDeleted:
		_, _ = fmt.Fprintln(a.stdout, "discarded isolated mission; removed execution worktree and deleted candidate branch")
	case result.WorktreeRemoved:
		_, _ = fmt.Fprintln(a.stdout, "discarded isolated mission; removed execution worktree and kept candidate branch")
	default:
		_, _ = fmt.Fprintln(a.stdout, "discarded isolated mission; execution worktree was already absent")
	}
	return 0
}

func (a *App) runMissionList(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission list")
	var jsonOut bool
	var verbose bool
	limit := 20
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&verbose, "verbose", false, "Show detailed mission list")
	fs.IntVar(&limit, "limit", limit, "Maximum number of mission runs to show")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 0 {
		a.printCommandHelp("mission list", fs)
		return 40
	}
	if limit <= 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "limit must be >= 1", nil))
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
	if err != nil {
		return a.renderError(err)
	}
	runs, err := listMissionRunsForLookup(ctx, store, workspace, limit)
	if err != nil {
		return a.renderError(err)
	}
	repoView, err := buildMissionRepoView(ctx, store, workspace, runs)
	if err != nil {
		return a.renderError(err)
	}
	items := missionRunListItemsWithExecutionSummary(ctx, store, repoView, runs)
	if !jsonOut {
		if presented, err := a.presentScreenPage(buildMissionRunListScreenPage(buildMissionRunListTextView(items, verbose), verbose)); presented {
			if err != nil {
				return a.renderError(err)
			}
			return 0
		}
	}
	a.renderMissionRuns(items, jsonOut, verbose)
	return 0
}

func (a *App) runMissionArtifacts(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission artifacts")
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 1 {
		a.printCommandHelp("mission artifacts", fs)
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
	missionRun, err := loadSelectedMissionRun(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	snapshot, _ := loadMissionSnapshotForMissionRun(store, missionRun)
	artifacts := missionArtifactsForRun(ctx, store, missionRun, snapshot)
	if jsonOut {
		if err := a.writeJSON(artifacts); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if len(artifacts) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "no artifacts recorded")
		return 0
	}
	for _, artifact := range artifacts {
		_, _ = fmt.Fprintf(a.stdout, "%s\t%s\t%s\n", artifact.Name, artifact.PhaseName, displayPath(artifact.Path))
	}
	return 0
}

func (a *App) runMissionArtifact(ctx context.Context, args []string) int {
	fs := a.newFlagSet("mission artifact")
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) == 0 || len(fs.Args()) > 2 {
		a.printCommandHelp("mission artifact", fs)
		return 40
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRunID := ""
	name := ""
	switch len(fs.Args()) {
	case 1:
		name = strings.TrimSpace(fs.Args()[0])
	case 2:
		missionRunID = strings.TrimSpace(fs.Args()[0])
		name = strings.TrimSpace(fs.Args()[1])
	}
	missionRun, err := loadSelectedMissionRun(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	artifact, err := resolveMissionArtifactRef(ctx, store, missionRun, name)
	if err != nil {
		return a.renderError(err)
	}
	data, err := osReadFile(artifact.Path)
	if err != nil {
		return a.renderError(Wrap(CodeInternal, "read artifact file", err))
	}
	if jsonOut {
		payload := map[string]any{
			"mission_run_id": missionRun.MissionRunID,
			"name":           artifact.Name,
			"phase_name":     artifact.PhaseName,
			"run_id":         artifact.RunID,
			"path":           artifact.Path,
			"content":        string(data),
		}
		if err := a.writeJSON(payload); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if _, err := a.stdout.Write(data); err != nil {
		return a.renderError(err)
	}
	return 0
}

func (a *App) runMissionResume(ctx context.Context, action string, args []string) int {
	fs := a.newFlagSet("mission " + action)
	var jsonOut bool
	var filePath string
	var acceptSuggestion bool
	var ignoreDrift bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	if action != "approve" {
		fs.StringVar(&filePath, "file", "", "Read feedback from file path")
	}
	if action == "continue" {
		fs.BoolVar(&acceptSuggestion, "accept-suggestion", false, "Resume a drift-paused mission using the evaluator suggestion")
		fs.BoolVar(&ignoreDrift, "ignore-drift", false, "Resume a drift-paused mission without applying evaluator steering")
	}
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if acceptSuggestion && ignoreDrift {
		return a.renderError(Wrap(CodeConfigInvalid, "--accept-suggestion and --ignore-drift cannot be used together", nil))
	}

	var missionRunID string
	var feedback string
	var err error
	switch action {
	case "approve":
		if len(fs.Args()) > 1 {
			a.printCommandHelp("mission approve", fs)
			return 40
		}
		if len(fs.Args()) == 1 {
			missionRunID = strings.TrimSpace(fs.Args()[0])
		}
	default:
		missionRunID, args = splitMissionResumeArgs(fs.Args(), filePath)
		feedback, err = resolveMissionResumeFeedback(filePath, args)
		if err != nil {
			return a.renderError(err)
		}
		if action == "continue" && (acceptSuggestion || ignoreDrift) && strings.TrimSpace(feedback) != "" {
			return a.renderError(Wrap(CodeConfigInvalid, "custom feedback cannot be combined with --accept-suggestion or --ignore-drift", nil))
		}
		if action == "reject" && strings.TrimSpace(feedback) == "" {
			return a.renderError(Wrap(CodePromptEmpty, "feedback is required", nil))
		}
	}

	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	missionRun, err := loadSelectedMissionRun(ctx, store, missionRunID)
	if err != nil {
		return a.renderError(err)
	}
	if action == "continue" && (acceptSuggestion || ignoreDrift) && missionRun.Status != MissionRunPausedDrift {
		return a.renderError(Wrap(CodeRunNotResumable, "--accept-suggestion and --ignore-drift require paused_drift status", nil))
	}
	if action == "continue" && acceptSuggestion {
		latestDrift, err := missionpkg.LatestDriftRecord(rundir.DriftJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
		if err != nil {
			return a.renderError(err)
		}
		if latestDrift == nil || latestDrift.Result == nil || strings.TrimSpace(latestDrift.Result.SteeringSuggestion) == "" {
			return a.renderError(Wrap(CodeRunNotResumable, "latest drift evaluation does not include a steering suggestion", nil))
		}
		feedback = strings.TrimSpace(latestDrift.Result.SteeringSuggestion)
	}
	if action == "continue" && ignoreDrift {
		feedback = ""
	}
	if action == "continue" && missionRun.Detached && missionRun.Status == MissionRunRunning {
		if missionRun.SupervisorPID > 0 {
			return a.renderError(Wrap(CodeRunNotResumable, "detached mission is already running under supervision", nil))
		}
		missionRun.PendingAction = ""
		missionRun.PendingFeedback = ""
		missionRun.UpdatedAt = nowRFC3339(timeNow())
		if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
			return a.renderError(err)
		}
		if a.missionDetachRunner != nil {
			err = a.missionDetachRunner(missionRun.MissionRunID)
		} else {
			err = spawnDetachedMissionSupervisor(missionRun.MissionRunID, missionDetachSpawnDeps())
		}
		if err != nil {
			return a.renderError(err)
		}
		if err := a.renderDetachedMissionRunID(missionRun.MissionRunID, jsonOut); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	missionSnapshot, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		return a.renderError(err)
	}
	cfg, workspace, err := loadMissionRuntimeConfigAndWorkspace(missionRun)
	if err != nil {
		return a.renderError(err)
	}
	if action == "continue" && missionRun.Status == MissionRunPausedFailure {
		current := currentMissionPhase(missionRun)
		if current != nil && strings.TrimSpace(current.TaskState) == schema.TaskBlocked && missionSnapshot != nil && missionRun.CurrentPhase >= 0 && missionRun.CurrentPhase < len(missionSnapshot.Phases) {
			eval, check, checkErr := missionPhasePermissionCheck(cfg, missionSnapshot.Phases[missionRun.CurrentPhase])
			if checkErr != nil {
				return a.renderError(checkErr)
			}
			switch check.Status {
			case schema.PermissionCheckInsufficient, schema.PermissionCheckUnknown, schema.PermissionCheckUnsupported:
				if !jsonOut {
					_, _ = fmt.Fprintf(a.stdout, "warning: %s\n", missionPhasePermissionWarning(missionSnapshot.Phases[missionRun.CurrentPhase], eval, check))
				}
			}
		}
	}
	if action == "continue" && missionContinueRunningAllowed(missionRun) {
		progress := a.commandProgressReporter(jsonOut, false)
		continued, err := phasepkg.ContinueMissionRun(ctx, store, phasepkg.ResumeInput{
			MissionRun: missionRun,
			Mission:    missionSnapshot,
			Config:     cfg,
			Workspace:  workspace,
		}, phaseExecutorDeps(a, progress))
		if err != nil {
			return a.renderError(err)
		}
		return a.finishMissionCommand(ctx, store, continued, missionSnapshot, cfg, workspace, jsonOut)
	}

	retryCurrentPhase, err := missionResumeMode(missionRun, action)
	if err != nil {
		return a.renderError(err)
	}
	if missionRun.Detached {
		pendingAction := action
		if action == "continue" {
			switch {
			case acceptSuggestion:
				pendingAction = "accept_suggestion"
			case ignoreDrift:
				pendingAction = "ignore_drift"
			}
		}
		shouldSpawn, err := scheduleDetachedMissionAction(ctx, store, missionRun, pendingAction, feedback)
		if err != nil {
			return a.renderError(err)
		}
		if shouldSpawn {
			if a.missionDetachRunner != nil {
				err = a.missionDetachRunner(missionRun.MissionRunID)
			} else {
				err = spawnDetachedMissionSupervisor(missionRun.MissionRunID, missionDetachSpawnDeps())
			}
			if err != nil {
				return a.renderError(err)
			}
		}
		if err := a.renderDetachedMissionRunID(missionRun.MissionRunID, jsonOut); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	progress := a.commandProgressReporter(jsonOut, false)
	resumed, err := phasepkg.ResumeMission(ctx, store, phasepkg.ResumeInput{
		MissionRun:         missionRun,
		Mission:            missionSnapshot,
		Config:             cfg,
		Workspace:          workspace,
		Feedback:           feedback,
		RetryCurrentPhase:  retryCurrentPhase,
		UseDriftSuggestion: acceptSuggestion,
		IgnoreDrift:        ignoreDrift,
	}, phaseExecutorDeps(a, progress))
	if err != nil {
		return a.renderError(err)
	}
	return a.finishMissionCommand(ctx, store, resumed, missionSnapshot, cfg, workspace, jsonOut)
}

func loadSelectedMissionRun(ctx context.Context, store *Store, missionRunID string) (*MissionRun, error) {
	missionRun, _, err := loadSelectedMissionRunWithReadRecovery(ctx, store, missionRunID)
	return missionRun, err
}

func loadSelectedMissionRunWithReadRecovery(ctx context.Context, store *Store, missionRunID string) (*MissionRun, bool, error) {
	var missionRun *MissionRun
	var err error
	if strings.TrimSpace(missionRunID) != "" {
		missionRun, err = resolveMissionRunRef(ctx, store, missionRunID)
		if err != nil {
			return nil, false, err
		}
		return recoverMissionRunForReadResult(ctx, store, missionRun, false)
	}
	workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
	if err != nil {
		return nil, false, err
	}
	runs, err := listMissionRunsForLookup(ctx, store, workspace, 1)
	if err != nil {
		return nil, false, err
	}
	if len(runs) == 0 {
		return nil, false, Wrap(CodeRunNotFound, "no mission runs found", nil)
	}
	return recoverMissionRunForReadResult(ctx, store, runs[0], false)
}

func loadSelectedMissionRunReadOnly(ctx context.Context, store *Store, missionRunID string) (*MissionRun, bool, error) {
	var missionRun *MissionRun
	var err error
	if strings.TrimSpace(missionRunID) != "" {
		missionRun, err = resolveMissionRunRef(ctx, store, missionRunID)
		if err != nil {
			return nil, false, err
		}
		return recoverMissionRunForReadOnlyResult(ctx, store, missionRun, false)
	}
	workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
	if err != nil {
		return nil, false, err
	}
	runs, err := listMissionRunsForLookup(ctx, store, workspace, 1)
	if err != nil {
		return nil, false, err
	}
	if len(runs) == 0 {
		return nil, false, Wrap(CodeRunNotFound, "no mission runs found", nil)
	}
	return recoverMissionRunForReadOnlyResult(ctx, store, runs[0], false)
}

func listMissionRunsForLookup(ctx context.Context, store *Store, workspace WorkspaceInfo, limit int) ([]*MissionRun, error) {
	return missionrun.ListMissionRunsForRepo(ctx, store, workspace, limit, resolveRepoIDForRoot)
}

func resolveRepoIDForRoot(root string) (string, error) {
	workspace, err := ResolveInitWorkspace(root)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(workspace.RepoID), nil
}

func buildMissionRepoView(ctx context.Context, store *Store, workspace WorkspaceInfo, runs []*MissionRun) (*missionrun.RepoView, error) {
	if store == nil {
		return nil, nil
	}
	resolvedRepoID := strings.TrimSpace(workspace.RepoID)
	if resolvedRepoID == "" && len(runs) > 0 {
		var err error
		resolvedRepoID, err = missionrun.InferMissionRunRepoID(runs[0], resolveRepoIDForRoot)
		if err != nil {
			return nil, err
		}
	}
	if resolvedRepoID == "" {
		return nil, nil
	}
	repoRuns, err := missionrun.ListMissionRunsForRepo(ctx, store, WorkspaceInfo{
		WorkspaceID: workspace.WorkspaceID,
		RepoID:      resolvedRepoID,
	}, 0, resolveRepoIDForRoot)
	if err != nil {
		return nil, err
	}
	if len(repoRuns) > 0 {
		runs = repoRuns
	}
	cfg := DefaultConfig()
	configRoot := strings.TrimSpace(workspace.WorkspaceRoot)
	if configRoot == "" && len(runs) > 0 {
		configRoot = missionRunConfigRoot(runs[0])
	}
	if configRoot != "" {
		if loaded, err := LoadConfig(configRoot, ConfigOverrides{}); err == nil {
			cfg = loaded
		}
	}
	view, err := missionrun.BuildRepoViewWithPolicy(store, runs, missionrun.DefaultWorktreeLifecyclePolicy(timeNow(), cfg.RetentionDays))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(view.RepoID) == "" {
		view.RepoID = resolvedRepoID
	}
	return &view, nil
}

func recoverMissionRunForRead(ctx context.Context, store *Store, missionRun *MissionRun) (*MissionRun, error) {
	recovered, _, err := recoverMissionRunForReadResult(ctx, store, missionRun, false)
	return recovered, err
}

func recoverMissionRunForReadWithStaleSupervisor(ctx context.Context, store *Store, missionRun *MissionRun, forceStaleSupervisor bool) (*MissionRun, error) {
	recovered, _, err := recoverMissionRunForReadResult(ctx, store, missionRun, forceStaleSupervisor)
	return recovered, err
}

func recoverMissionRunForReadOnlyResult(ctx context.Context, store *Store, missionRun *MissionRun, forceStaleSupervisor bool) (*MissionRun, bool, error) {
	if store == nil || missionRun == nil {
		return missionRun, false, nil
	}
	changed := false
	readRecovered := false
	liveSupervisor := missionRun.SupervisorPID > 0 && PIDAlive(missionRun.SupervisorPID)
	staleSupervisor := forceStaleSupervisor || (missionRun.SupervisorPID > 0 && !liveSupervisor)
	if staleSupervisor {
		missionRun.SupervisorPID = 0
		changed = true
		readRecovered = true
	}
	if missionRun.Status != MissionRunRunning {
		if changed {
			persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
		}
		return missionRun, readRecovered, nil
	}
	decision := decideMissionReadRecovery(missionRun, nil, staleSupervisor, liveSupervisor)
	if decision.Action == missionReadRecoveryReconcile {
		recovered, err := resumeMissionPhaseTransitionForRead(ctx, store, missionRun)
		if err == nil && recovered != nil {
			return recovered, true, nil
		}
		addReadRecoveryWarning(missionRun, "read recovery detected a stale supervisor handoff; mission state was left unchanged")
		if changed {
			persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
		}
		return missionRun, true, nil
	}
	current := currentMissionPhase(missionRun)
	if current == nil {
		if changed {
			persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
		}
		return missionRun, readRecovered, nil
	}
	if decision.Action == missionReadRecoveryPause {
		addReadRecoveryWarning(missionRun, "read recovery detected a missing phase run record; mission state was left unchanged")
		if changed {
			persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
		}
		return missionRun, true, nil
	}
	run, err := store.GetRun(ctx, current.RunID)
	if err != nil {
		if ErrorCode(err) == CodeRunNotFound {
			addReadRecoveryWarning(missionRun, "read recovery could not resolve the current phase run; mission state was left unchanged")
			if changed {
				persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
			}
			return missionRun, true, nil
		}
		return nil, readRecovered, err
	}
	run, err = missionrun.ResolveLeafRun(ctx, store, run)
	if err != nil {
		return nil, readRecovered, err
	}
	if run != nil && strings.TrimSpace(run.RunID) != "" && current.RunID != run.RunID {
		current.RunID = run.RunID
		changed = true
		readRecovered = true
	}
	run, err = supervision.RecoverRunForRead(ctx, store, run, readDeps())
	if err != nil {
		return nil, readRecovered, err
	}
	if live.IsActive(run.RuntimeState) || live.IsDone(run) {
		if changed {
			persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
		}
		return missionRun, readRecovered, nil
	}
	decision = decideMissionReadRecovery(missionRun, run, staleSupervisor, liveSupervisor)
	if decision.Action == missionReadRecoveryDefer {
		if changed {
			persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
		}
		return missionRun, readRecovered, nil
	}
	addReadRecoveryWarning(missionRun, "read recovery found an interrupted phase run; mission state was left unchanged")
	if changed {
		persistReadOnlyMissionRunBestEffort(ctx, store, missionRun)
	}
	return missionRun, true, nil
}

func persistReadOnlyMissionRunBestEffort(ctx context.Context, store *Store, missionRun *MissionRun) {
	if store == nil || missionRun == nil {
		return
	}
	missionRun.UpdatedAt = nowRFC3339(timeNow())
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		addReadRecoveryWarning(missionRun, "read recovery could not persist non-fatal metadata: "+err.Error())
	}
}

func recoverMissionRunForReadResult(ctx context.Context, store *Store, missionRun *MissionRun, forceStaleSupervisor bool) (*MissionRun, bool, error) {
	if store == nil || missionRun == nil {
		return missionRun, false, nil
	}
	changed := false
	readRecovered := false
	liveSupervisor := missionRun.SupervisorPID > 0 && PIDAlive(missionRun.SupervisorPID)
	staleSupervisor := forceStaleSupervisor || (missionRun.SupervisorPID > 0 && !liveSupervisor)
	if staleSupervisor {
		missionRun.SupervisorPID = 0
		changed = true
		readRecovered = true
	}
	if missionRun.Status != MissionRunRunning {
		if changed {
			missionRun.UpdatedAt = nowRFC3339(timeNow())
			if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
				return nil, readRecovered, err
			}
		}
		return missionRun, readRecovered, nil
	}
	decision := decideMissionReadRecovery(missionRun, nil, staleSupervisor, liveSupervisor)
	if decision.Action == missionReadRecoveryReconcile {
		recovered, err := resumeMissionPhaseTransitionForRead(ctx, store, missionRun)
		if err == nil && recovered != nil {
			return recovered, true, nil
		}
		paused, pauseErr := pauseMissionRunForReadRecovery(ctx, store, missionRun, schema.MissionRecoveryReasonStaleSupervisorHandoff)
		return paused, true, pauseErr
	}
	current := currentMissionPhase(missionRun)
	if current == nil {
		if changed {
			missionRun.UpdatedAt = nowRFC3339(timeNow())
			if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
				return nil, readRecovered, err
			}
		}
		return missionRun, readRecovered, nil
	}
	if decision.Action == missionReadRecoveryPause {
		paused, err := pauseMissionRunForReadRecovery(ctx, store, missionRun, decision.Reason)
		return paused, true, err
	}
	run, err := store.GetRun(ctx, current.RunID)
	if err != nil {
		if ErrorCode(err) == CodeRunNotFound {
			paused, pauseErr := pauseMissionRunForReadRecovery(ctx, store, missionRun, schema.MissionRecoveryReasonMissingPhaseRunRecord)
			return paused, true, pauseErr
		}
		return nil, readRecovered, err
	}
	run, err = missionrun.ResolveLeafRun(ctx, store, run)
	if err != nil {
		return nil, readRecovered, err
	}
	if run != nil && strings.TrimSpace(run.RunID) != "" && current.RunID != run.RunID {
		current.RunID = run.RunID
		changed = true
		readRecovered = true
	}
	run, err = supervision.RecoverRunForRead(ctx, store, run, readDeps())
	if err != nil {
		return nil, readRecovered, err
	}
	if live.IsActive(run.RuntimeState) || live.IsDone(run) {
		if changed {
			missionRun.UpdatedAt = nowRFC3339(timeNow())
			if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
				return nil, readRecovered, err
			}
		}
		return missionRun, readRecovered, nil
	}
	decision = decideMissionReadRecovery(missionRun, run, staleSupervisor, liveSupervisor)
	if decision.Action == missionReadRecoveryDefer {
		if changed {
			missionRun.UpdatedAt = nowRFC3339(timeNow())
			if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
				return nil, readRecovered, err
			}
		}
		return missionRun, readRecovered, nil
	}
	paused, err := pauseMissionRunForReadRecovery(ctx, store, missionRun, decision.Reason)
	return paused, true, err
}

func addReadRecoveryWarning(missionRun *MissionRun, warning string) {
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

type missionReadRecoveryAction string

const (
	missionReadRecoveryNone      missionReadRecoveryAction = ""
	missionReadRecoveryReconcile missionReadRecoveryAction = "reconcile"
	missionReadRecoveryDefer     missionReadRecoveryAction = "defer"
	missionReadRecoveryPause     missionReadRecoveryAction = "pause"
)

type missionReadRecoveryDecision struct {
	Action missionReadRecoveryAction
	Reason string
}

func decideMissionReadRecovery(missionRun *MissionRun, run *RunRecord, staleSupervisor bool, liveSupervisor bool) missionReadRecoveryDecision {
	if missionRun == nil || missionRun.Status != MissionRunRunning {
		return missionReadRecoveryDecision{}
	}
	if shouldResumeMissionPhaseTransition(missionRun, staleSupervisor) {
		return missionReadRecoveryDecision{
			Action: missionReadRecoveryReconcile,
			Reason: schema.MissionRecoveryReasonStaleSupervisorHandoff,
		}
	}
	current := currentMissionPhase(missionRun)
	if current == nil {
		return missionReadRecoveryDecision{Action: missionReadRecoveryNone}
	}
	if strings.TrimSpace(current.RunID) == "" {
		return missionReadRecoveryDecision{
			Action: missionReadRecoveryPause,
			Reason: schema.MissionRecoveryReasonMissingPhaseRunRecord,
		}
	}
	if run == nil {
		return missionReadRecoveryDecision{Action: missionReadRecoveryNone}
	}
	if shouldDeferMissionReadPause(missionRun, run, staleSupervisor, liveSupervisor) {
		return missionReadRecoveryDecision{
			Action: missionReadRecoveryDefer,
			Reason: missionReadRecoveryReason(run),
		}
	}
	return missionReadRecoveryDecision{
		Action: missionReadRecoveryPause,
		Reason: missionReadRecoveryReason(run),
	}
}

func pauseMissionRunForReadRecovery(ctx context.Context, store *Store, missionRun *MissionRun, reason string) (*MissionRun, error) {
	if missionRun.CurrentPhase >= 0 && missionRun.CurrentPhase < len(missionRun.Phases) && missionRun.Phases[missionRun.CurrentPhase].Status == PhaseStatusRunning {
		missionRun.Phases[missionRun.CurrentPhase].Status = PhaseStatusFailed
	}
	missionRun.Status = MissionRunPausedFailure
	missionRun.RecoveryReason = strings.TrimSpace(reason)
	missionRun.TransitionState = ""
	missionRun.TransitionUpdatedAt = ""
	missionRun.SupervisorPID = 0
	missionRun.PendingAction = ""
	missionRun.PendingFeedback = ""
	missionRun.CompletedAt = ""
	missionRun.UpdatedAt = nowRFC3339(timeNow())
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		return nil, err
	}
	return missionRun, nil
}

func missionReadRecoveryReason(run *RunRecord) string {
	if run == nil {
		return schema.MissionRecoveryReasonMissingPhaseRunRecord
	}
	if strings.TrimSpace(run.RuntimeState) == schema.RuntimeFailed {
		return schema.MissionRecoveryReasonFailedPhaseRun
	}
	return schema.MissionRecoveryReasonInterruptedPhaseRun
}

func missionRunRecoveryReasonForSupervisorError(missionRun *MissionRun) string {
	if missionRun == nil {
		return schema.MissionRecoveryReasonInterruptedPhaseRun
	}
	if shouldResumeMissionPhaseTransition(missionRun, true) {
		return schema.MissionRecoveryReasonStaleSupervisorHandoff
	}
	current := currentMissionPhase(missionRun)
	if current == nil {
		return schema.MissionRecoveryReasonInterruptedPhaseRun
	}
	if strings.TrimSpace(current.RunID) == "" {
		return schema.MissionRecoveryReasonMissingPhaseRunRecord
	}
	return schema.MissionRecoveryReasonInterruptedPhaseRun
}

func shouldResumeMissionPhaseTransition(missionRun *MissionRun, staleSupervisor bool) bool {
	if missionRun == nil || missionRun.Status != MissionRunRunning {
		return false
	}
	startIndex := runningMissionResumeIndexForRead(missionRun)
	if startIndex < 0 || startIndex > len(missionRun.Phases) {
		return false
	}
	if startIndex == len(missionRun.Phases) {
		if !phaseStatusCompletedOrSkipped(currentMissionPhase(missionRun)) {
			return false
		}
		if missionRun.TransitionState == schema.MissionTransitionPhaseHandoffPending && transitionStateExpired(missionRun.TransitionUpdatedAt) {
			return true
		}
		return staleSupervisor
	}
	if startIndex <= missionRun.CurrentPhase {
		return false
	}
	if strings.TrimSpace(missionRun.Phases[startIndex].RunID) != "" {
		return false
	}
	if missionRun.TransitionState == schema.MissionTransitionPhaseHandoffPending && transitionStateExpired(missionRun.TransitionUpdatedAt) {
		return true
	}
	return staleSupervisor && phaseStatusCompletedOrSkipped(currentMissionPhase(missionRun))
}

func shouldDeferMissionReadPause(missionRun *MissionRun, run *RunRecord, staleSupervisor bool, liveSupervisor bool) bool {
	if missionRun == nil || run == nil {
		return false
	}
	if staleSupervisor || !missionRun.Detached || !liveSupervisor {
		return false
	}
	switch strings.TrimSpace(run.RuntimeState) {
	case schema.RuntimeInterrupted:
		return true
	case schema.RuntimeCompleted:
		return !live.IsDone(run)
	default:
		return false
	}
}

func phaseStatusCompletedOrSkipped(phase *PhaseStatus) bool {
	if phase == nil {
		return false
	}
	switch phase.Status {
	case PhaseStatusCompleted, PhaseStatusSkipped:
		return true
	default:
		return false
	}
}

func runningMissionResumeIndexForRead(missionRun *MissionRun) int {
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
	if phaseStatusCompletedOrSkipped(&missionRun.Phases[startIndex]) {
		startIndex++
		for startIndex < len(missionRun.Phases) && phaseStatusCompletedOrSkipped(&missionRun.Phases[startIndex]) {
			startIndex++
		}
	}
	return startIndex
}

func transitionStateExpired(updatedAt string) bool {
	updatedAt = strings.TrimSpace(updatedAt)
	if updatedAt == "" {
		return true
	}
	ts, err := time.Parse(time.RFC3339, updatedAt)
	if err != nil {
		return true
	}
	return timeNow().Sub(ts) >= missionReadRecoveryTransitionGrace
}

func resumeMissionPhaseTransitionForRead(ctx context.Context, store *Store, missionRun *MissionRun) (*MissionRun, error) {
	if store == nil || missionRun == nil {
		return missionRun, nil
	}
	snapshot, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		return nil, err
	}
	cfg, workspace, err := loadMissionRuntimeConfigAndWorkspace(missionRun)
	if err != nil {
		return nil, err
	}
	missionRun.RecoveryReason = schema.MissionRecoveryReasonStaleSupervisorHandoff
	return phasepkg.ContinueMissionRun(ctx, store, phasepkg.ResumeInput{
		MissionRun: missionRun,
		Mission:    snapshot,
		Config:     cfg,
		Workspace:  workspace,
	}, phaseExecutorDeps(NewApp(io.Discard, io.Discard), nil))
}

func resolveMissionCLIPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", Wrap(CodeConfigInvalid, "mission path is required", nil)
	}
	abs, err := filepathAbs(path)
	if err != nil {
		return "", Wrap(CodeInternal, "resolve mission path", err)
	}
	canonical, err := canonicalizePathCase(abs)
	if err != nil {
		return "", Wrap(CodeInternal, "canonicalize mission path", err)
	}
	resolved, err := RealPath(canonical)
	if err != nil {
		return "", Wrap(CodeInternal, "resolve mission path", err)
	}
	return filepath.Clean(resolved), nil
}

func canonicalizePathCase(path string) (string, error) {
	path = filepath.Clean(strings.TrimSpace(path))
	if path == "" {
		return "", nil
	}
	volume := filepath.VolumeName(path)
	rest := strings.TrimPrefix(path, volume)
	hasLeadingSep := strings.HasPrefix(rest, string(filepath.Separator))
	rest = strings.TrimPrefix(rest, string(filepath.Separator))
	parts := []string{}
	if rest != "" {
		parts = strings.Split(rest, string(filepath.Separator))
	}
	current := volume
	if hasLeadingSep {
		current += string(filepath.Separator)
	}
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		match := part
		if current != "" {
			entries, err := osReadDir(current)
			if err == nil {
				for _, entry := range entries {
					if strings.EqualFold(entry.Name(), part) {
						match = entry.Name()
						break
					}
				}
			}
		}
		current = filepath.Join(current, match)
	}
	if current == "" {
		return path, nil
	}
	return current, nil
}

func phasedMissionAllowOutsideGit(m *Mission, cfg Config) bool {
	if m == nil || len(m.Phases) == 0 {
		return false
	}
	for _, phase := range m.Phases {
		mode := strings.TrimSpace(phase.Mode)
		if mode == "" {
			return false
		}
		if mode == ModeMutate {
			return false
		}
		if !AllowOutsideGit(cfg) {
			return false
		}
	}
	return true
}

func (a *App) validateMissionEnvironment(ctx context.Context, missionPath string, m *Mission) (Config, WorkspaceInfo, []string, []string, error) {
	cwd, err := osGetwd()
	if err != nil {
		return Config{}, WorkspaceInfo{}, nil, nil, Wrap(CodeInternal, "resolve current directory", err)
	}

	workspaceBase := missionWorkspaceBase(cwd, missionPath)
	configRoot := ""
	if initWorkspace, initErr := ResolveInitWorkspace(workspaceBase); initErr == nil {
		configRoot = initWorkspace.WorkspaceRoot
	}
	cfg, err := LoadConfig(configRoot, ConfigOverrides{})
	if err != nil {
		return Config{}, WorkspaceInfo{}, nil, nil, err
	}

	workspace, err := ResolveWorkspace(workspaceBase, phasedMissionAllowOutsideGit(m, cfg))
	if err != nil {
		return Config{}, WorkspaceInfo{}, nil, nil, err
	}

	providers, warnings, err := a.validateMissionProviders(ctx, cfg, workspace, m)
	if err != nil {
		return Config{}, WorkspaceInfo{}, nil, nil, err
	}
	if err := validateMissionSeedArtifacts(m, workspace.WorkspaceRoot); err != nil {
		return Config{}, WorkspaceInfo{}, nil, nil, err
	}

	return cfg, workspace, providers, warnings, nil
}

func (a *App) validateMissionProviders(ctx context.Context, cfg Config, workspace WorkspaceInfo, m *Mission) ([]string, []string, error) {
	providerPhases := make(map[string]string)
	providerModels := make(map[string]string)
	providers := make([]string, 0, len(m.Phases))
	warnings := make([]string, 0)
	for _, phase := range m.Phases {
		providerName := execution.PickString(phase.Provider, cfg.DefaultProvider)
		if providerName == "" {
			providerName = schema.ProviderCodex
		}
		if strings.TrimSpace(providerName) == "" {
			return nil, nil, Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q does not resolve a provider", phase.Name), nil)
		}
		mode := strings.TrimSpace(phase.Mode)
		if strings.TrimSpace(mode) == "" {
			return nil, nil, Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q must set mode = \"inspect\" or \"mutate\"", phase.Name), nil)
		}
		if err := execution.ValidateModeForWorkspace(mode, workspace); err != nil {
			return nil, nil, err
		}
		if _, seen := providerPhases[providerName]; !seen {
			providerPhases[providerName] = phase.Name
			providers = append(providers, providerName)
		}
		if _, seen := providerModels[providerName]; !seen {
			providerModels[providerName] = missionProviderModel(cfg, providerName, phase.Model)
		}
		driftPolicy := phase.Drift
		if driftPolicy == nil {
			driftPolicy = m.Drift
		}
		if missionpkg.DriftUsesEvaluator(driftPolicy) {
			evaluatorProvider := missionpkg.ResolveDriftEvaluatorProvider(driftPolicy, providerName)
			if strings.TrimSpace(evaluatorProvider) == "" {
				return nil, nil, Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q drift policy does not resolve an evaluator provider", phase.Name), nil)
			}
			if _, seen := providerPhases[evaluatorProvider]; !seen {
				providerPhases[evaluatorProvider] = phase.Name + " drift evaluator"
				providers = append(providers, evaluatorProvider)
			}
		}
		evaluatorResolution := missionPhaseEvaluatorResolution(cfg, m, phase, nil)
		if evaluatorResolution.Config.Enabled {
			evaluatorProvider := strings.TrimSpace(evaluatorResolution.Config.Provider)
			if evaluatorProvider == "" {
				return nil, nil, Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q evaluator does not resolve a provider", phase.Name), nil)
			}
			if _, seen := providerPhases[evaluatorProvider]; !seen {
				providerPhases[evaluatorProvider] = phase.Name + " evaluator"
				providers = append(providers, evaluatorProvider)
			}
		}
	}

	for _, providerName := range providers {
		detectCfg := cfg
		applyProviderModel(&detectCfg, providerName, providerModels[providerName])
		provider, err := a.providerFor(detectCfg, providerName)
		if err != nil {
			return nil, nil, err
		}
		if _, err := provider.Detect(ctx); err != nil {
			return nil, nil, Wrap(ErrorCode(err), fmt.Sprintf("validate provider %q for phase %q", providerName, providerPhases[providerName]), err)
		}
	}
	for _, phase := range m.Phases {
		eval, check, err := missionPhasePermissionCheck(cfg, phase)
		if err != nil {
			return nil, nil, err
		}
		switch check.Status {
		case schema.PermissionCheckInsufficient:
			return nil, nil, missionPhasePermissionError(phase, eval, check)
		case schema.PermissionCheckUnknown, schema.PermissionCheckUnsupported:
			warnings = append(warnings, missionPhasePermissionWarning(phase, eval, check))
		}
	}
	return providers, dedupeMissionValidationWarnings(warnings), nil
}

func missionValidationWarnings(workspace WorkspaceInfo, m *Mission) []string {
	if m == nil || len(m.Phases) == 0 || !workspace.IsGitRepo {
		return nil
	}
	lastPhase := strings.TrimSpace(m.Phases[len(m.Phases)-1].Name)
	if lastPhase == schema.PhaseBuiltinIntegrate {
		return nil
	}
	return []string{
		"git-backed phased missions should usually end with a final \"integrate\" phase; use `orxtr mission promote` only for explicit manual fallback flows",
	}
}

func missionValidationVerificationGateClasses(m *Mission) map[string]int {
	if m == nil || len(m.VerificationGates) == 0 {
		return nil
	}
	counts := make(map[string]int)
	for _, gate := range m.VerificationGates {
		class := strings.TrimSpace(gate.Class)
		if class == "" {
			class = schema.VerificationGateClassDeterministic
		}
		counts[class]++
	}
	return counts
}

func missionValidationVerificationGatePreconditions(m *Mission) []missionValidationGatePrecondition {
	if m == nil || len(m.VerificationGates) == 0 {
		return nil
	}
	items := make([]missionValidationGatePrecondition, 0, len(m.VerificationGates))
	for _, gate := range m.VerificationGates {
		precondition := strings.TrimSpace(gate.Precondition)
		if precondition == "" {
			continue
		}
		class := strings.TrimSpace(gate.Class)
		if class == "" {
			class = schema.VerificationGateClassDeterministic
		}
		items = append(items, missionValidationGatePrecondition{
			Name:         strings.TrimSpace(gate.Name),
			Precondition: precondition,
			Class:        class,
		})
	}
	if len(items) == 0 {
		return nil
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Name < items[j].Name
	})
	return items
}

func missionValidationPhaseGateTypes(m *Mission) map[string]int {
	if m == nil || len(m.Phases) == 0 {
		return nil
	}
	counts := make(map[string]int)
	for _, phase := range m.Phases {
		gate := strings.TrimSpace(phase.Gate)
		if gate == "" {
			gate = schema.PhaseGateAuto
		}
		counts[gate]++
	}
	return counts
}

func formatValidationCountMap(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", key, counts[key]))
	}
	return strings.Join(parts, ", ")
}

func missionProviderModel(cfg Config, providerName, phaseModel string) string {
	if model := strings.TrimSpace(phaseModel); model != "" {
		return model
	}
	switch providerName {
	case ProviderCodex:
		return cfg.Providers.Codex.Model
	case ProviderClaude:
		return cfg.Providers.Claude.Model
	case ProviderCopilot:
		return cfg.Providers.Copilot.Model
	default:
		return ""
	}
}

func missionProviderEffort(cfg Config, providerName, phaseEffort string) string {
	if effort := strings.TrimSpace(phaseEffort); effort != "" {
		normalized, err := missionpkg.NormalizePhaseEffort(providerName, effort)
		if err == nil {
			return normalized
		}
		return effort
	}
	return ProviderEffort(cfg, providerName)
}

func resolveCurrentPhaseExecutionSummary(ctx context.Context, store *Store, missionRun *MissionRun) (missionExecutionSummary, error) {
	if missionRun == nil {
		return missionExecutionSummary{}, nil
	}
	current := currentMissionPhase(missionRun)
	if current == nil {
		return missionExecutionSummary{}, nil
	}
	if store != nil && strings.TrimSpace(current.RunID) != "" {
		run, err := store.GetRun(ctx, current.RunID)
		if err != nil {
			return missionExecutionSummary{}, err
		}
		run, err = supervision.RecoverRunForRead(ctx, store, run, readDeps())
		if err != nil {
			return missionExecutionSummary{}, err
		}
		return missionExecutionSummary{
			Provider: strings.TrimSpace(run.Provider),
			Model:    strings.TrimSpace(run.Model),
			Effort:   strings.TrimSpace(run.Effort),
			Source:   "run",
		}, nil
	}
	if store == nil {
		return missionExecutionSummary{}, nil
	}
	snapshot, err := loadMissionSnapshotForMissionRun(store, missionRun)
	if err != nil {
		return missionExecutionSummary{}, err
	}
	cfg, err := LoadConfig(missionRunConfigRoot(missionRun), ConfigOverrides{})
	if err != nil {
		return missionExecutionSummary{}, err
	}
	var phaseDef Phase
	if snapshot != nil && missionRun.CurrentPhase >= 0 && missionRun.CurrentPhase < len(snapshot.Phases) {
		phaseDef = snapshot.Phases[missionRun.CurrentPhase]
	}
	providerName := strings.TrimSpace(execution.PickString(phaseDef.Provider, cfg.DefaultProvider))
	if providerName == "" {
		return missionExecutionSummary{}, nil
	}
	return missionExecutionSummary{
		Provider: providerName,
		Model:    strings.TrimSpace(missionProviderModel(cfg, providerName, phaseDef.Model)),
		Effort:   strings.TrimSpace(missionProviderEffort(cfg, providerName, phaseDef.Effort)),
		Source:   "resolved_config",
	}, nil
}

func applyProviderModel(cfg *Config, providerName, model string) {
	if cfg == nil {
		return
	}
	model = strings.TrimSpace(model)
	switch providerName {
	case ProviderCodex:
		cfg.Providers.Codex.Model = model
	case ProviderClaude:
		cfg.Providers.Claude.Model = model
	case ProviderCopilot:
		cfg.Providers.Copilot.Model = model
	}
}

func missionWorkspaceBase(cwd, missionPath string) string {
	if strings.TrimSpace(missionPath) == "" {
		return cwd
	}
	return filepath.Dir(missionPath)
}

func validateMissionSeedArtifacts(m *Mission, workspaceRoot string) error {
	if m == nil || workspaceRoot == "" {
		return nil
	}
	produced := make(map[string]struct{})
	for _, phase := range m.Phases {
		for _, input := range phase.Inputs {
			name := strings.TrimSpace(input)
			if name == "" {
				continue
			}
			if _, ok := produced[name]; ok {
				continue
			}
			path := missionpkg.WorkspaceInputPath(workspaceRoot, name)
			if _, err := osReadFile(path); err != nil {
				return Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q requires seed artifact %q at %s", phase.Name, name, displayPath(path)), err)
			}
		}
		for _, output := range phase.Outputs {
			name := strings.TrimSpace(output)
			if name != "" {
				produced[name] = struct{}{}
			}
		}
	}
	return nil
}

func missionRunExitCode(status string) int {
	switch status {
	case MissionRunCompleted, MissionRunPausedApproval, MissionRunPausedFindingsRouting, MissionRunPausedCheckpoint, MissionRunPausedDrift:
		return 0
	case MissionRunPausedFailure, MissionRunFailed:
		return 1
	default:
		return 0
	}
}

func missionGitDiff(ctx context.Context, workspaceRoot string, staged bool) (string, error) {
	args := []string{"-C", workspaceRoot, "diff", "--no-ext-diff"}
	if staged {
		args = append(args, "--staged")
	} else {
		args = append(args, "HEAD")
	}
	cmd := execCommandContext(ctx, "git", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func phaseExecutorDeps(a *App, progress func(supervision.ProgressUpdate)) phasepkg.ExecutorDeps {
	return phasepkg.ExecutorDeps{
		PrepareRun: func(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, input prepareRunInput) (*RunRecord, []string, error) {
			return a.prepareRun(ctx, store, cfg, workspace, input)
		},
		ExecuteRunChain: func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
			if a.runChainRunner != nil {
				return a.runChainRunner(ctx, store, run)
			}
			if a.runChainRunnerWithHook != nil {
				return a.runChainRunnerWithHook(ctx, store, run, nil)
			}
			return execution.ExecuteRunChain(ctx, store, run, executionChainDeps(a, progress))
		},
		ExecuteRunChainWithHook: func(ctx context.Context, store *Store, run *RunRecord, hook phasepkg.RunCompletedHook) (*RunRecord, error) {
			if a.runChainRunnerWithHook != nil {
				return a.runChainRunnerWithHook(ctx, store, run, hook)
			}
			if a.runChainRunner != nil {
				return a.runChainRunner(ctx, store, run)
			}
			return execution.ExecuteRunChain(ctx, store, run, executionChainDepsWithHook(a, progress, hook))
		},
		PrepareContinueRun: func(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, target *RunRecord, prompt string) (*RunRecord, []string, error) {
			return prepareMissionCheckpointContinueRun(ctx, a, store, cfg, workspace, target, prompt)
		},
		ExecuteIntegratePhase: func(ctx context.Context, store *Store, input phasepkg.ExecuteInput, missionRun *MissionRun, phaseDef Phase, phaseIndex int, run *RunRecord) (*phasepkg.IntegratePhaseResult, error) {
			return executeIntegratePhase(ctx, store, input, missionRun, phaseDef, phaseIndex, run)
		},
		AppendDecision: func(store *Store, run *RunRecord, d SupervisoryDecision) error {
			return appendDecisionForRun(store, run, d)
		},
		NotifyCheckpoint: func(ctx context.Context, missionRun *MissionRun, checkpoint CheckpointRecord) error {
			return notifyMissionCheckpoint(ctx, missionRun, checkpoint)
		},
		NotifyDrift: func(ctx context.Context, missionRun *MissionRun, drift DriftRecord) error {
			return notifyMissionDrift(ctx, missionRun, drift)
		},
		FetchQuotaSnapshots: a.fetchQuotaSnapshots,
		Now:                 timeNow,
		NewMissionRunID:     NewMissionRunID,
		ProviderModel:       ProviderModel,
		ProviderEffort:      ProviderEffort,
		GitDiff: func(ctx context.Context, workspaceRoot string) (string, error) {
			return missionGitDiff(ctx, workspaceRoot, false)
		},
		GitDiffStaged: func(ctx context.Context, workspaceRoot string) (string, error) {
			return missionGitDiff(ctx, workspaceRoot, true)
		},
		MaterializeMissionReport: func(ctx context.Context, store *Store, missionRun *MissionRun) error {
			return materializeMissionReportBestEffort(ctx, store, missionRun, false)
		},
		Warn: func(line string) {
			_, _ = fmt.Fprintln(a.stderr, line)
		},
	}
}

func (a *App) fetchQuotaSnapshots(ctx context.Context, providerName string) ([]QuotaSnapshot, error) {
	if a != nil && a.quotaSnapshotFetcher != nil {
		return a.quotaSnapshotFetcher(ctx, providerName)
	}
	switch strings.TrimSpace(providerName) {
	case ProviderCodex:
		return codexcore.NewQuotaSource(nil).Fetch(ctx)
	default:
		return nil, nil
	}
}

func prepareMissionCheckpointContinueRun(ctx context.Context, a *App, store *Store, cfg Config, workspace WorkspaceInfo, target *RunRecord, prompt string) (*RunRecord, []string, error) {
	if a == nil || target == nil {
		return nil, nil, Wrap(CodeInternal, "missing checkpoint continuation target", nil)
	}
	model := target.Model
	if model == "" {
		model = ProviderModel(cfg, target.Provider)
	}
	effort := target.Effort
	if effort == "" {
		effort = ProviderEffort(cfg, target.Provider)
	}
	return a.prepareRun(ctx, store, cfg, workspace, execution.PrepareInput{
		Prompt:                prompt,
		OriginalPrompt:        execution.OriginalPrompt(target),
		ProviderName:          target.Provider,
		Mode:                  target.Mode,
		RuleSet:               target.RuleSet,
		ContextMode:           cfg.ContextMode,
		Model:                 model,
		Effort:                effort,
		AllowOutsideGit:       target.AllowOutsideGit,
		ContinueSessionID:     target.ProviderSessionID,
		ContinueOfRunID:       target.RunID,
		AutoContinue:          target.AutoContinue,
		AutoContinueLimit:     target.AutoContinueLimit,
		AutoContinueAttempt:   target.AutoContinueAttempt + 1,
		TokenBudgetTotal:      execution.ResolveContinuationTokenBudget(ctx, store, target),
		RunTimeoutSeconds:     target.RunTimeoutSeconds,
		MissionPath:           target.MissionPath,
		SkipVerificationGates: target.SkipVerificationGates,
		MissionRunID:          target.MissionRunID,
		PhaseIndex:            target.PhaseIndex,
		PhaseName:             target.PhaseName,
		SourceWorkspaceRoot:   target.SourceWorkspaceRoot,
		CandidateBranch:       target.CandidateBranch,
		TargetBranch:          target.TargetBranch,
	})
}

func loadMissionSnapshotForMissionRun(store *Store, missionRun *MissionRun) (*Mission, error) {
	if store == nil || missionRun == nil {
		return nil, Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	workspaceRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if workspaceRoot == "" {
		workspaceRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	if workspaceRoot != "" {
		snapshot, err := missionpkg.ReadMissionSnapshot(missionpkg.WorkspaceMissionSnapshotPath(workspaceRoot, missionRun.MissionRunID))
		if err != nil {
			return nil, err
		}
		if snapshot != nil {
			return snapshot, nil
		}
	}
	snapshotPath := rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	snapshot, err := missionpkg.ReadMissionSnapshot(snapshotPath)
	if err != nil {
		return nil, err
	}
	if snapshot != nil {
		return snapshot, nil
	}
	return nil, Wrap(CodeRunNotFound, "mission snapshot not found for started mission", nil)
}

func missionRunListItemsWithExecutionSummary(ctx context.Context, store *Store, repoView *missionrun.RepoView, runs []*MissionRun) []missionRunListItem {
	items := missionRunListItems(repoView, runs)
	for i := range items {
		summary, err := resolveCurrentPhaseExecutionSummary(ctx, store, items[i].MissionRun)
		if err != nil {
			continue
		}
		items[i].ExecutionProvider = summary.Provider
		items[i].ExecutionModel = summary.Model
		items[i].ExecutionEffort = summary.Effort
		items[i].ExecutionSource = summary.Source
	}
	return items
}

func splitMissionResumeArgs(args []string, filePath string) (string, []string) {
	if len(args) == 0 {
		return "", nil
	}
	if len(args) == 1 {
		if filePath != "" || looksLikeExplicitMissionRef(args[0]) {
			return args[0], nil
		}
		return "", args
	}
	return args[0], args[1:]
}

func looksLikeExplicitMissionRef(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	lower := strings.ToLower(value)
	return strings.HasPrefix(lower, "mr_") || strings.Contains(value, "#")
}

func resolveMissionResumeFeedback(filePath string, args []string) (string, error) {
	if strings.TrimSpace(filePath) == "" && len(args) == 0 && !promptDeps().StdinPiped() {
		return "", nil
	}
	return execution.ResolvePrompt(filePath, args, promptDeps())
}

func missionContinueRunningAllowed(missionRun *MissionRun) bool {
	if missionRun == nil || missionRun.Detached || missionRun.Status != MissionRunRunning {
		return false
	}
	current := currentMissionPhase(missionRun)
	if current == nil {
		return false
	}
	switch current.Status {
	case PhaseStatusCompleted, PhaseStatusSkipped:
		return true
	default:
		return false
	}
}

func missionResumeMode(missionRun *MissionRun, action string) (bool, error) {
	if missionRun == nil {
		return false, Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	if err := missionRunActionAllowedAfterDiscard(missionRun, "mission "+action); err != nil {
		return false, err
	}
	switch action {
	case "approve":
		if missionRun.Status != MissionRunPausedApproval {
			return false, Wrap(CodeRunNotResumable, "mission approve requires paused_approval status", nil)
		}
		return false, nil
	case "reject":
		if missionRun.Status != MissionRunPausedApproval && missionRun.Status != MissionRunPausedFindingsRouting {
			return false, Wrap(CodeRunNotResumable, "mission reject requires paused_approval or paused_findings_routing status", nil)
		}
		return true, nil
	case "continue":
		switch missionRun.Status {
		case MissionRunPausedApproval:
			return false, nil
		case MissionRunPausedFindingsRouting:
			return false, nil
		case MissionRunPausedCheckpoint:
			return false, nil
		case MissionRunPausedDrift:
			return false, nil
		case MissionRunPausedQuota:
			return false, nil
		case MissionRunPausedFailure:
			return true, nil
		case MissionRunPausedSavepoint:
			return false, nil
		default:
			return false, Wrap(CodeRunNotResumable, "mission continue requires paused_approval, paused_findings_routing, paused_quota, paused_checkpoint, paused_drift, paused_savepoint, or paused_failure status", nil)
		}
	default:
		return false, Wrap(CodeConfigInvalid, "unknown mission resume action", nil)
	}
}

func missionSkipAllowed(missionRun *MissionRun) error {
	if missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	if err := missionRunActionAllowedAfterDiscard(missionRun, "mission skip"); err != nil {
		return err
	}
	if missionRun.Status != MissionRunPausedFailure {
		return Wrap(CodeRunNotResumable, "mission skip requires paused_failure status", nil)
	}
	return nil
}

func missionAbortAllowed(missionRun *MissionRun) error {
	if missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	if err := missionRunActionAllowedAfterDiscard(missionRun, "mission abort"); err != nil {
		return err
	}
	switch missionRun.Status {
	case MissionRunPausedApproval, MissionRunPausedFindingsRouting, MissionRunPausedQuota, MissionRunPausedCheckpoint, MissionRunPausedDrift, MissionRunPausedSavepoint, MissionRunPausedFailure:
		return nil
	default:
		return Wrap(CodeRunNotResumable, "mission abort requires paused_approval, paused_findings_routing, paused_quota, paused_checkpoint, paused_drift, paused_savepoint, or paused_failure status", nil)
	}
}

func missionRunActionAllowedAfterDiscard(missionRun *MissionRun, action string) error {
	if missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	if missionRun.PromotionStatus == schema.PromotionDiscarded {
		return Wrap(CodeRunNotResumable, action+" is not allowed after mission discard", nil)
	}
	return nil
}

func missionPromoteAllowedWithMode(missionRun *MissionRun, allowRunning bool) error {
	if missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	if missionRun.IsolationMode != schema.IsolationWorktree {
		return Wrap(CodeConfigInvalid, "mission promote requires worktree isolation", nil)
	}
	switch missionRun.PromotionStatus {
	case schema.PromotionPromoted:
		return Wrap(CodeConfigInvalid, "mission has already been promoted", nil)
	case schema.PromotionDiscarded:
		return Wrap(CodeConfigInvalid, "mission has already been discarded", nil)
	}
	if !allowRunning && missionRun.SupervisorPID > 0 && PIDAlive(missionRun.SupervisorPID) {
		return Wrap(CodeRunNotResumable, "mission promote requires the detached mission to be stopped first", nil)
	}
	if allowRunning {
		switch missionRun.Status {
		case MissionRunRunning, MissionRunCompleted:
		default:
			return Wrap(CodeRunNotResumable, fmt.Sprintf("mission integration is not allowed from status %q", missionRun.Status), nil)
		}
	} else if missionRun.Status != MissionRunCompleted {
		return Wrap(CodeRunNotResumable, "mission promote requires completed status", nil)
	}
	switch missionRun.PromotionStatus {
	case "", schema.PromotionPending, schema.PromotionReady, schema.PromotionBlocked:
		return nil
	default:
		return Wrap(CodeRunNotResumable, fmt.Sprintf("mission promote is not allowed from promotion status %q", missionRun.PromotionStatus), nil)
	}
}

func missionDiscardAllowed(missionRun *MissionRun) error {
	if missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	if missionRun.IsolationMode != schema.IsolationWorktree {
		return Wrap(CodeConfigInvalid, "mission discard requires worktree isolation", nil)
	}
	switch missionRun.PromotionStatus {
	case schema.PromotionPromoted:
		return Wrap(CodeConfigInvalid, "mission has already been promoted", nil)
	}
	if missionRun.SupervisorPID > 0 && PIDAlive(missionRun.SupervisorPID) {
		return Wrap(CodeRunNotResumable, "mission discard requires the detached mission to be stopped first", nil)
	}
	switch missionRun.Status {
	case MissionRunRunning:
		return Wrap(CodeRunNotResumable, "mission discard requires a non-running mission", nil)
	case MissionRunPausedApproval, MissionRunPausedFindingsRouting, MissionRunPausedCheckpoint, MissionRunPausedDrift, MissionRunPausedFailure, MissionRunCompleted, MissionRunFailed:
		return nil
	default:
		return Wrap(CodeRunNotResumable, fmt.Sprintf("mission discard is not allowed from status %q", missionRun.Status), nil)
	}
}

func scheduleDetachedMissionAction(ctx context.Context, store *Store, missionRun *MissionRun, action string, feedback string) (bool, error) {
	if store == nil || missionRun == nil {
		return false, Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	action = strings.TrimSpace(action)
	feedback = strings.TrimSpace(feedback)
	if action == "" {
		return false, Wrap(CodeConfigInvalid, "detached mission action is required", nil)
	}
	if missionRun.SupervisorPID > 0 && !PIDAlive(missionRun.SupervisorPID) {
		missionRun.SupervisorPID = 0
	}
	if missionRun.PendingAction != "" {
		if missionRun.PendingAction == action && missionRun.PendingFeedback == feedback {
			if missionRun.SupervisorPID > 0 {
				return false, nil
			}
			return true, nil
		}
		if missionRun.SupervisorPID > 0 {
			return false, Wrap(CodeRunNotResumable, fmt.Sprintf("detached mission is already processing queued action %q", missionRun.PendingAction), nil)
		}
		return false, Wrap(CodeRunNotResumable, fmt.Sprintf("detached mission already has queued action %q", missionRun.PendingAction), nil)
	}
	if missionRun.SupervisorPID > 0 {
		return false, Wrap(CodeRunNotResumable, "detached mission is already running under supervision", nil)
	}
	missionRun.PendingAction = action
	missionRun.PendingFeedback = feedback
	missionRun.UpdatedAt = nowRFC3339(timeNow())
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		return false, err
	}
	return true, nil
}

func missionArtifactsForRun(ctx context.Context, store *Store, missionRun *MissionRun, snapshot *Mission) []missionArtifactRef {
	if store == nil || missionRun == nil {
		return nil
	}
	artifacts := make([]missionArtifactRef, 0)
	seen := make(map[string]struct{})
	executionRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if executionRoot == "" {
		executionRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	for _, phase := range missionRun.Phases {
		if phase.RunID == "" {
			continue
		}
		paths := store.PathsForRun(&RunRecord{
			WorkspaceID: missionRun.WorkspaceID,
			RunID:       phase.RunID,
		})
		recordedArtifacts := phase.Artifacts
		for _, name := range recordedArtifacts {
			key := phase.RunID + "\x00" + name
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			path := filepath.Join(paths.ArtifactsDir, name)
			if executionRoot != "" {
				runtimePath := missionpkg.WorkspaceMissionArtifactPath(executionRoot, missionRun.MissionRunID, name)
				if info, err := os.Stat(runtimePath); err == nil && !info.IsDir() {
					path = runtimePath
				}
			}
			artifacts = append(artifacts, missionArtifactRef{
				Name:      name,
				PhaseName: phase.Name,
				RunID:     phase.RunID,
				Path:      path,
			})
		}
		run, err := store.GetRun(ctx, phase.RunID)
		if err != nil {
			continue
		}
		for _, ref := range missionRuntimeArtifactRefs(run, missionRun, phase.Name) {
			key := ref.RunID + "\x00" + ref.Name
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			artifacts = append(artifacts, ref)
		}
	}
	return artifacts
}

func resolveMissionArtifactRef(ctx context.Context, store *Store, missionRun *MissionRun, name string) (missionArtifactRef, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return missionArtifactRef{}, Wrap(CodeConfigInvalid, "artifact name is required", nil)
	}
	snapshot, _ := loadMissionSnapshotForMissionRun(store, missionRun)
	artifacts := missionArtifactsForRun(ctx, store, missionRun, snapshot)
	for i := len(artifacts) - 1; i >= 0; i-- {
		if artifacts[i].Name == name {
			return artifacts[i], nil
		}
	}
	return missionArtifactRef{}, Wrap(CodeRunNotFound, fmt.Sprintf("artifact %q not found", name), nil)
}

func missionRuntimeArtifactRefs(run *RunRecord, missionRun *MissionRun, phaseName string) []missionArtifactRef {
	if run == nil || missionRun == nil {
		return nil
	}
	prefix := filepath.ToSlash(filepath.Join(".orxtr", "runtime", "missions", strings.TrimSpace(missionRun.MissionRunID), "artifacts")) + "/"
	refs := make([]missionArtifactRef, 0)
	seen := make(map[string]struct{})
	for _, observed := range runObservedPaths(run) {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(observed)))
		if !strings.HasPrefix(clean, prefix) {
			continue
		}
		name := strings.TrimSpace(strings.TrimPrefix(clean, prefix))
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		refs = append(refs, missionArtifactRef{
			Name:      name,
			PhaseName: phaseName,
			RunID:     run.RunID,
			Path:      missionpkg.WorkspaceMissionArtifactPath(run.WorkspaceRoot, missionRun.MissionRunID, name),
		})
	}
	return refs
}
