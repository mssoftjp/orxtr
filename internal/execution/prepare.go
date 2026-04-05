package execution

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/pathpolicy"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
	"github.com/mssoftjp/orxtr/internal/tokenbudget"
)

// PrepareInput describes the inputs needed to prepare a run.
type PrepareInput struct {
	Prompt                string
	OriginalPrompt        string
	PromptProfile         string
	ProviderName          string
	Mode                  string
	RuleSet               string
	Rules                 []string
	ContextMode           string
	Model                 string
	Effort                string
	AllowOutsideGit       bool
	ContinueSessionID     string
	ContinueOfRunID       string
	AutoContinue          bool
	AutoContinueLimit     int
	AutoContinueAttempt   int
	TokenBudgetTotal      int
	RunTimeoutSeconds     int
	MissionPath           string
	PromptMissionAware    bool
	SkipVerificationGates bool
	MissionRunID          string
	PhaseIndex            int
	PhaseName             string
	MissionSectionBytes   int
	ArtifactInlineBytes   int
	SourceWorkspaceRoot   string
	CandidateBranch       string
	TargetBranch          string
	IsDriftEvaluation     bool
	DriftForRunID         string
}

// PrepareDeps contains the collaborators required to build and persist a run.
type PrepareDeps struct {
	CollectContext               func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error)
	ApplyNativeInstructionPolicy func(schema.Config, []string) ([]string, error)
	CompilePrompt                func(rulepkg.CompileInput) (schema.CompileResult, error)
	NewRunID                     func(time.Time) string
	Now                          func() time.Time
}

type PreparePreview struct {
	Run                   *schema.RunRecord
	Prompt                string
	ContextJSON           string
	RulesText             string
	PromptBytes           int
	ContextBytes          int
	RulesBytes            int
	CompiledBytes         int
	NativeInstructionPath []string
	Warnings              []string
	TrimWarnings          []string
}

type preparedRunBundle struct {
	run            *schema.RunRecord
	compiled       schema.CompileResult
	preparedPrompt string
	contextData    map[string]any
	gitBefore      *schema.GitSnapshot
	nativePaths    []string
	warnings       []string
	loadedMission  *schema.Mission
}

// PrepareRun compiles prompt/context state and persists a queued run record.
func PrepareRun(ctx context.Context, store *storepkg.Store, deps PrepareDeps, cfg schema.Config, workspace schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
	bundle, err := buildPreparedRun(ctx, store, deps, cfg, workspace, input)
	if err != nil {
		return nil, nil, err
	}
	if bundle.loadedMission != nil {
		if err := mission.WriteMissionSnapshot(store.PathsForRun(bundle.run).MissionJSON, bundle.loadedMission); err != nil {
			return nil, nil, err
		}
	}
	if err := store.CreatePreparedRun(ctx, bundle.run, bundle.compiled, bundle.contextData, bundle.gitBefore); err != nil {
		return nil, nil, err
	}
	return bundle.run, bundle.warnings, nil
}

func PreviewRun(ctx context.Context, store *storepkg.Store, deps PrepareDeps, cfg schema.Config, workspace schema.WorkspaceInfo, input PrepareInput) (*PreparePreview, error) {
	bundle, err := buildPreparedRun(ctx, store, deps, cfg, workspace, input)
	if err != nil {
		return nil, err
	}
	return &PreparePreview{
		Run:                   bundle.run,
		Prompt:                string(bundle.compiled.Prompt),
		ContextJSON:           string(bundle.compiled.ContextJSON),
		RulesText:             string(bundle.compiled.RulesText),
		PromptBytes:           len(bundle.preparedPrompt),
		ContextBytes:          len(bundle.compiled.ContextJSON),
		RulesBytes:            len(bundle.compiled.RulesText),
		CompiledBytes:         len(bundle.compiled.Prompt),
		NativeInstructionPath: append([]string(nil), bundle.nativePaths...),
		Warnings:              append([]string(nil), bundle.warnings...),
		TrimWarnings:          append([]string(nil), bundle.compiled.TrimWarnings...),
	}, nil
}

func buildPreparedRun(ctx context.Context, store *storepkg.Store, deps PrepareDeps, cfg schema.Config, workspace schema.WorkspaceInfo, input PrepareInput) (*preparedRunBundle, error) {
	if strings.TrimSpace(input.Prompt) == "" {
		return nil, errs.Wrap(errs.CodePromptEmpty, "prompt cannot be empty", nil)
	}
	if deps.CollectContext == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing execution context collector", nil)
	}
	if deps.ApplyNativeInstructionPolicy == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing native instruction policy handler", nil)
	}
	if deps.CompilePrompt == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing prompt compiler", nil)
	}
	if deps.NewRunID == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing run id generator", nil)
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	now := nowFn()
	runID := deps.NewRunID(now)

	var (
		loadedMission *schema.Mission
		missionHash   string
	)
	if input.MissionPath != "" {
		var err error
		input.MissionPath = resolveMissionPath(input.MissionPath, workspace.InvocationCWD)
		loadedMission, missionHash, err = mission.LoadAndValidate(input.MissionPath)
		if err != nil {
			return nil, err
		}
		if input.TokenBudgetTotal <= 0 && len(loadedMission.Phases) == 0 {
			input.TokenBudgetTotal = loadedMission.TokenBudgetTotal
		}
	}

	contextData, nativePaths, gitBefore, err := deps.CollectContext(cfg, workspace, input.ProviderName, input.Mode, input.ContextMode)
	if err != nil {
		return nil, err
	}
	gitBefore = sanitizePreparedGitContext(contextData, gitBefore, workspace.WorkspaceRoot, input.MissionPath)
	warnings, err := deps.ApplyNativeInstructionPolicy(cfg, nativePaths)
	if err != nil {
		return nil, err
	}
	preparedPrompt := bindPreparedPromptRuntimeValues(
		preparedMissionPrompt(input.Prompt, loadedMission, input.PromptMissionAware),
		workspace.WorkspaceRoot,
		runID,
	)
	if input.MissionSectionBytes <= 0 {
		input.MissionSectionBytes = inferredMissionSectionBytes(input, loadedMission)
	}
	compiled, err := deps.CompilePrompt(rulepkg.CompileInput{
		GlobalRuleRoot: store.GlobalRulesRoot(),
		WorkspaceRoot:  workspace.WorkspaceRoot,
		RuleSet:        input.RuleSet,
		CLIRules:       input.Rules,
		Context:        contextData,
		UserPrompt:     preparedPrompt,
	})
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, compiled.TrimWarnings...)

	sourceWorkspaceRoot := strings.TrimSpace(input.SourceWorkspaceRoot)
	if sourceWorkspaceRoot == "" {
		sourceWorkspaceRoot = workspace.WorkspaceRoot
	}
	run := &schema.RunRecord{
		RunID:                  runID,
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		RepoID:                 workspace.RepoID,
		SourceWorkspaceRoot:    sourceWorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD:          workspace.InvocationCWD,
		Provider:               input.ProviderName,
		ProviderSessionID:      input.ContinueSessionID,
		Mode:                   input.Mode,
		RuleSet:                input.RuleSet,
		Model:                  input.Model,
		Effort:                 input.Effort,
		AutoContinue:           input.AutoContinue,
		AutoContinueLimit:      input.AutoContinueLimit,
		AutoContinueAttempt:    input.AutoContinueAttempt,
		TokenBudgetTotal:       input.TokenBudgetTotal,
		RuntimeState:           schema.RuntimeQueued,
		TaskState:              schema.TaskInProgress,
		ContinueOfRunID:        input.ContinueOfRunID,
		CreatedAt:              schema.NowRFC3339(now),
		UpdatedAt:              schema.NowRFC3339(now),
		PromptHash:             compiled.PromptHash,
		PromptMetrics: &schema.PromptMetrics{
			PromptBytes:         len(preparedPrompt),
			RulesBytes:          len(compiled.RulesText),
			ContextBytes:        len(compiled.ContextJSON),
			CompiledBytes:       len(compiled.Prompt),
			MissionSectionBytes: clampPromptMetric(input.MissionSectionBytes),
			ArtifactInlineBytes: clampPromptMetric(input.ArtifactInlineBytes),
		},
		OriginalPrompt:            originalPromptForRun(input),
		ContinuationPromptProfile: strings.TrimSpace(input.PromptProfile),
		RunTimeoutSeconds:         input.RunTimeoutSeconds,
		ResultPath:                store.PathsForRun(&schema.RunRecord{WorkspaceID: workspace.WorkspaceID, RunID: runID}).ResultJSON,
		AllowOutsideGit:           input.AllowOutsideGit,
		NativeInstructionPath:     nativePaths,
		MissionPath:               input.MissionPath,
		SkipVerificationGates:     input.SkipVerificationGates,
		MissionRunID:              input.MissionRunID,
		PhaseIndex:                input.PhaseIndex,
		PhaseName:                 input.PhaseName,
		CandidateBranch:           input.CandidateBranch,
		TargetBranch:              input.TargetBranch,
		IsDriftEvaluation:         input.IsDriftEvaluation,
		DriftForRunID:             input.DriftForRunID,
	}
	if missionHash != "" {
		run.MissionHash = missionHash
	}
	tokenbudget.InitializeRunBudget(run)
	return &preparedRunBundle{
		run:            run,
		compiled:       compiled,
		preparedPrompt: preparedPrompt,
		contextData:    contextData,
		gitBefore:      gitBefore,
		nativePaths:    nativePaths,
		warnings:       warnings,
		loadedMission:  loadedMission,
	}, nil
}

func clampPromptMetric(value int) int {
	if value < 0 {
		return 0
	}
	return value
}

func originalPromptForRun(input PrepareInput) string {
	if prompt := strings.TrimSpace(input.OriginalPrompt); prompt != "" {
		return prompt
	}
	if strings.TrimSpace(input.ContinueOfRunID) != "" {
		return ""
	}
	return strings.TrimSpace(input.Prompt)
}

func resolveMissionPath(path, baseDir string) string {
	if strings.TrimSpace(path) == "" || filepath.IsAbs(path) {
		return path
	}
	if strings.TrimSpace(baseDir) != "" {
		return filepath.Clean(filepath.Join(baseDir, path))
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

func preparedMissionPrompt(prompt string, loadedMission *schema.Mission, alreadyAware bool) string {
	if alreadyAware {
		return prompt
	}
	return mission.PromptWithMission(prompt, loadedMission)
}

func inferredMissionSectionBytes(input PrepareInput, loadedMission *schema.Mission) int {
	if loadedMission == nil || input.PromptMissionAware {
		return clampPromptMetric(input.MissionSectionBytes)
	}
	section := mission.PromptSection(loadedMission)
	if section == "" {
		return 0
	}
	if strings.TrimSpace(input.Prompt) == "" {
		return len(section)
	}
	return len(section) + 1
}

func bindPreparedPromptRuntimeValues(prompt, workspaceRoot, runID string) string {
	return providerapi.BindResultRecoveryPath(prompt, workspaceRoot, runID)
}

func sanitizePreparedGitContext(contextData map[string]any, gitSnapshot *schema.GitSnapshot, workspaceRoot, missionPath string) *schema.GitSnapshot {
	if gitSnapshot == nil {
		return nil
	}
	policy := pathpolicy.Policy{
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
	}
	filtered := policy.FilterGitSnapshot(gitSnapshot)
	if contextData == nil {
		return filtered
	}
	if existing, ok := contextData["git_context"].(map[string]any); ok && existing != nil {
		existing["branch"] = filtered.Branch
		existing["head"] = filtered.Head
		existing["dirty"] = filtered.Dirty
		if _, ok := existing["staged"]; ok {
			existing["staged"] = stringSliceToAny(filtered.Staged)
		}
		if _, ok := existing["modified"]; ok {
			existing["modified"] = stringSliceToAny(filtered.Modified)
		}
		if _, ok := existing["untracked"]; ok {
			existing["untracked"] = stringSliceToAny(filtered.Untracked)
		}
		contextData["git_context"] = existing
		return filtered
	}
	contextData["git_context"] = map[string]any{
		"branch":    filtered.Branch,
		"head":      filtered.Head,
		"dirty":     filtered.Dirty,
		"staged":    stringSliceToAny(filtered.Staged),
		"modified":  stringSliceToAny(filtered.Modified),
		"untracked": stringSliceToAny(filtered.Untracked),
	}
	return filtered
}

func stringSliceToAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}
