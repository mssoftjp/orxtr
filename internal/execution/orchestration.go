package execution

import (
	"context"
	"path/filepath"
	"strings"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/provider"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type AskOptions struct {
	Prompt          string
	ProviderName    string
	Mode            string
	RuleSet         string
	Rules           []string
	ContextMode     string
	Model           string
	Effort          string
	Detach          bool
	AllowOutsideGit *bool
	AutoContinue    *bool
	MaxAutoContinue int
	MissionPath     string
}

type ContinueOptions struct {
	RunID           string
	Prompt          string
	RuleSet         string
	Rules           []string
	Model           string
	Effort          string
	Detach          bool
	AutoContinue    *bool
	MaxAutoContinue int
	MissionPath     string
}

type OrchestrationDeps struct {
	OsGetwd                          func() (string, error)
	LoadConfig                       func(string, configx.Overrides) (schema.Config, error)
	ResolveInitWorkspace             func(string) (schema.WorkspaceInfo, error)
	ResolveWorkspace                 func(string, bool) (schema.WorkspaceInfo, error)
	ResolveCurrentWorkspaceForLookup func() (schema.WorkspaceInfo, error)
	ContinueWorkspaceInfo            func(*schema.RunRecord) schema.WorkspaceInfo
	OpenStore                        func() (*storepkg.Store, error)
	PrepareRun                       func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error)
	PreviewRun                       func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*PreparePreview, error)
	SpawnDetachedSupervisor          func(string) error
	ExecuteRunChain                  func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error)
	Warn                             func(string)
}

type AskPreview struct {
	WorkspaceRoot      string   `json:"workspace_root"`
	Provider           string   `json:"provider"`
	Mode               string   `json:"mode"`
	RuleSet            string   `json:"rule_set"`
	ContextMode        string   `json:"context_mode"`
	Model              string   `json:"model,omitempty"`
	Effort             string   `json:"effort,omitempty"`
	AllowOutsideGit    bool     `json:"allow_outside_git"`
	AutoContinue       bool     `json:"auto_continue"`
	AutoContinueLimit  int      `json:"auto_continue_limit"`
	RunTimeoutSeconds  int      `json:"run_timeout_seconds"`
	PromptBytes        int      `json:"prompt_bytes"`
	RulesBytes         int      `json:"rules_bytes"`
	ContextBytes       int      `json:"context_bytes"`
	CompiledBytes      int      `json:"compiled_bytes"`
	PromptHash         string   `json:"prompt_hash"`
	NativeInstructions []string `json:"native_instruction_paths,omitempty"`
	Warnings           []string `json:"warnings"`
	TrimWarnings       []string `json:"trim_warnings,omitempty"`
	CompiledPrompt     string   `json:"compiled_prompt"`
}

func PrepareAsk(ctx context.Context, options AskOptions, deps OrchestrationDeps) (*schema.RunRecord, error) {
	if deps.OsGetwd == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing cwd resolver", nil)
	}
	if deps.LoadConfig == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing config loader", nil)
	}
	if deps.ResolveInitWorkspace == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing init workspace resolver", nil)
	}
	if deps.ResolveWorkspace == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing workspace resolver", nil)
	}
	if deps.OpenStore == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing store opener", nil)
	}
	if deps.PrepareRun == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing run preparer", nil)
	}
	if deps.SpawnDetachedSupervisor == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing detached supervisor launcher", nil)
	}
	if deps.ExecuteRunChain == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing run chain executor", nil)
	}
	mode := strings.TrimSpace(options.Mode)
	if mode == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "ask requires --mode when not using interactive mode selection", nil)
	}

	cwd, err := deps.OsGetwd()
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "resolve current directory", err)
	}
	bootstrapWorkspace, err := deps.ResolveInitWorkspace(cwd)
	if err != nil {
		return nil, err
	}
	bootstrapCfg, err := deps.LoadConfig(bootstrapWorkspace.WorkspaceRoot, configx.Overrides{
		AllowOutsideGit: options.AllowOutsideGit,
	})
	if err != nil {
		return nil, err
	}
	allowOutside := bootstrapCfg.ExecutionPolicy.AllowOutsideGit
	if options.AllowOutsideGit != nil {
		allowOutside = *options.AllowOutsideGit
	}
	workspace, err := deps.ResolveWorkspace(cwd, allowOutside)
	if err != nil {
		return nil, err
	}
	cfg, err := deps.LoadConfig(workspace.WorkspaceRoot, configx.Overrides{
		DefaultProvider: options.ProviderName,
		DefaultRuleSet:  options.RuleSet,
		ContextMode:     options.ContextMode,
		Model:           options.Model,
		AllowOutsideGit: options.AllowOutsideGit,
	})
	if err != nil {
		return nil, err
	}
	providerName := PickString(options.ProviderName, cfg.DefaultProvider)
	if err := ValidateModeForWorkspace(mode, workspace); err != nil {
		return nil, err
	}
	store, err := deps.OpenStore()
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	_ = store.GC(ctx, cfg.RetentionDays)
	autoContinueEnabled, autoContinueLimit, err := ResolveAskAutoContinue(options.AutoContinue, options.MaxAutoContinue)
	if err != nil {
		return nil, err
	}
	run, warningLines, err := deps.PrepareRun(ctx, store, cfg, workspace, PrepareInput{
		Prompt:              options.Prompt,
		OriginalPrompt:      options.Prompt,
		ProviderName:        providerName,
		Mode:                mode,
		RuleSet:             PickString(options.RuleSet, cfg.DefaultRuleSet),
		Rules:               options.Rules,
		ContextMode:         PickString(options.ContextMode, cfg.ContextMode),
		Model:               PickString(options.Model, providerModel(cfg, providerName)),
		Effort:              PickString(options.Effort, providerEffort(cfg, providerName)),
		AllowOutsideGit:     allowOutside,
		ContinueSessionID:   "",
		ContinueOfRunID:     "",
		AutoContinue:        autoContinueEnabled,
		AutoContinueLimit:   autoContinueLimit,
		AutoContinueAttempt: 0,
		TokenBudgetTotal:    0,
		RunTimeoutSeconds:   cfg.RunTimeoutSeconds,
		MissionPath:         options.MissionPath,
	})
	if err != nil {
		return nil, err
	}
	warnLines(warningLines, deps.Warn)
	return finishPreparedRun(ctx, store, run, options.Detach, deps)
}

func PreviewAsk(ctx context.Context, options AskOptions, deps OrchestrationDeps) (*AskPreview, error) {
	if deps.OsGetwd == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing cwd resolver", nil)
	}
	if deps.LoadConfig == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing config loader", nil)
	}
	if deps.ResolveInitWorkspace == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing init workspace resolver", nil)
	}
	if deps.ResolveWorkspace == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing workspace resolver", nil)
	}
	if deps.OpenStore == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing store opener", nil)
	}
	if deps.PreviewRun == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing run previewer", nil)
	}
	mode := strings.TrimSpace(options.Mode)
	if mode == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "ask requires --mode when not using interactive mode selection", nil)
	}

	cwd, err := deps.OsGetwd()
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "resolve current directory", err)
	}
	bootstrapWorkspace, err := deps.ResolveInitWorkspace(cwd)
	if err != nil {
		return nil, err
	}
	bootstrapCfg, err := deps.LoadConfig(bootstrapWorkspace.WorkspaceRoot, configx.Overrides{
		AllowOutsideGit: options.AllowOutsideGit,
	})
	if err != nil {
		return nil, err
	}
	allowOutside := bootstrapCfg.ExecutionPolicy.AllowOutsideGit
	if options.AllowOutsideGit != nil {
		allowOutside = *options.AllowOutsideGit
	}
	workspace, err := deps.ResolveWorkspace(cwd, allowOutside)
	if err != nil {
		return nil, err
	}
	cfg, err := deps.LoadConfig(workspace.WorkspaceRoot, configx.Overrides{
		DefaultProvider: options.ProviderName,
		DefaultRuleSet:  options.RuleSet,
		ContextMode:     options.ContextMode,
		Model:           options.Model,
		AllowOutsideGit: options.AllowOutsideGit,
	})
	if err != nil {
		return nil, err
	}
	providerName := PickString(options.ProviderName, cfg.DefaultProvider)
	if err := ValidateModeForWorkspace(mode, workspace); err != nil {
		return nil, err
	}
	store, err := deps.OpenStore()
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	autoContinueEnabled, autoContinueLimit, err := ResolveAskAutoContinue(options.AutoContinue, options.MaxAutoContinue)
	if err != nil {
		return nil, err
	}
	preview, err := deps.PreviewRun(ctx, store, cfg, workspace, PrepareInput{
		Prompt:              options.Prompt,
		OriginalPrompt:      options.Prompt,
		ProviderName:        providerName,
		Mode:                mode,
		RuleSet:             PickString(options.RuleSet, cfg.DefaultRuleSet),
		Rules:               options.Rules,
		ContextMode:         PickString(options.ContextMode, cfg.ContextMode),
		Model:               PickString(options.Model, providerModel(cfg, providerName)),
		Effort:              PickString(options.Effort, providerEffort(cfg, providerName)),
		AllowOutsideGit:     allowOutside,
		AutoContinue:        autoContinueEnabled,
		AutoContinueLimit:   autoContinueLimit,
		AutoContinueAttempt: 0,
		TokenBudgetTotal:    0,
		RunTimeoutSeconds:   cfg.RunTimeoutSeconds,
		MissionPath:         options.MissionPath,
	})
	if err != nil {
		return nil, err
	}
	return &AskPreview{
		WorkspaceRoot:      workspace.WorkspaceRoot,
		Provider:           providerName,
		Mode:               mode,
		RuleSet:            PickString(options.RuleSet, cfg.DefaultRuleSet),
		ContextMode:        PickString(options.ContextMode, cfg.ContextMode),
		Model:              PickString(options.Model, providerModel(cfg, providerName)),
		Effort:             PickString(options.Effort, providerEffort(cfg, providerName)),
		AllowOutsideGit:    allowOutside,
		AutoContinue:       autoContinueEnabled,
		AutoContinueLimit:  autoContinueLimit,
		RunTimeoutSeconds:  cfg.RunTimeoutSeconds,
		PromptBytes:        preview.PromptBytes,
		RulesBytes:         preview.RulesBytes,
		ContextBytes:       preview.ContextBytes,
		CompiledBytes:      preview.CompiledBytes,
		PromptHash:         preview.Run.PromptHash,
		NativeInstructions: preview.NativeInstructionPath,
		Warnings:           preview.Warnings,
		TrimWarnings:       preview.TrimWarnings,
		CompiledPrompt:     preview.Prompt,
	}, nil
}

func PrepareContinue(ctx context.Context, options ContinueOptions, deps OrchestrationDeps) (*schema.RunRecord, error) {
	if deps.LoadConfig == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing config loader", nil)
	}
	if deps.ResolveCurrentWorkspaceForLookup == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing workspace lookup resolver", nil)
	}
	if deps.ContinueWorkspaceInfo == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing continuation workspace resolver", nil)
	}
	if deps.OpenStore == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing store opener", nil)
	}
	if deps.PrepareRun == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing run preparer", nil)
	}
	if deps.SpawnDetachedSupervisor == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing detached supervisor launcher", nil)
	}
	if deps.ExecuteRunChain == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing run chain executor", nil)
	}

	store, err := deps.OpenStore()
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()

	var target *schema.RunRecord
	if options.RunID != "" {
		target, err = store.GetRun(ctx, options.RunID)
	} else {
		workspace, lookupErr := deps.ResolveCurrentWorkspaceForLookup()
		if lookupErr != nil {
			return nil, lookupErr
		}
		target, err = store.LatestRun(ctx, workspace.WorkspaceID, true, false)
	}
	if err != nil {
		return nil, err
	}
	if target.ProviderSessionID == "" {
		return nil, errs.Wrap(errs.CodeRunNotResumable, "target run does not have a resumable provider session id", nil)
	}
	cfg, err := deps.LoadConfig(target.WorkspaceRoot, configx.Overrides{
		DefaultProvider: target.Provider,
		DefaultRuleSet:  options.RuleSet,
		Model:           options.Model,
	})
	if err != nil {
		return nil, err
	}
	workspace := deps.ContinueWorkspaceInfo(target)
	_ = store.GC(ctx, cfg.RetentionDays)
	autoContinueEnabled, autoContinueLimit, err := ResolveContinueAutoContinue(target, options.AutoContinue, options.MaxAutoContinue)
	if err != nil {
		return nil, err
	}
	missionPath := options.MissionPath
	if missionPath == "" {
		missionPath = target.MissionPath
		if missionPath != "" && !filepath.IsAbs(missionPath) {
			missionPath = resolveMissionPath(missionPath, target.InvocationCWD)
		}
	}
	run, warningLines, err := deps.PrepareRun(ctx, store, cfg, workspace, PrepareInput{
		Prompt:                ManualContinuePrompt(target, options.Prompt),
		OriginalPrompt:        OriginalPrompt(target),
		ProviderName:          target.Provider,
		Mode:                  target.Mode,
		RuleSet:               PickString(options.RuleSet, target.RuleSet),
		Rules:                 options.Rules,
		ContextMode:           cfg.ContextMode,
		Model:                 PickString(options.Model, providerModel(cfg, target.Provider)),
		Effort:                PickString(options.Effort, PickString(target.Effort, providerEffort(cfg, target.Provider))),
		AllowOutsideGit:       target.AllowOutsideGit,
		ContinueSessionID:     target.ProviderSessionID,
		ContinueOfRunID:       target.RunID,
		AutoContinue:          autoContinueEnabled,
		AutoContinueLimit:     autoContinueLimit,
		AutoContinueAttempt:   target.AutoContinueAttempt,
		TokenBudgetTotal:      ResolveContinuationTokenBudget(ctx, store, target),
		RunTimeoutSeconds:     target.RunTimeoutSeconds,
		MissionPath:           missionPath,
		SkipVerificationGates: target.SkipVerificationGates,
		MissionRunID:          target.MissionRunID,
		PhaseIndex:            target.PhaseIndex,
		PhaseName:             target.PhaseName,
		SourceWorkspaceRoot:   target.SourceWorkspaceRoot,
		CandidateBranch:       target.CandidateBranch,
		TargetBranch:          target.TargetBranch,
	})
	if err != nil {
		return nil, err
	}
	warnLines(warningLines, deps.Warn)
	return finishPreparedRun(ctx, store, run, options.Detach, deps)
}

func finishPreparedRun(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, detach bool, deps OrchestrationDeps) (*schema.RunRecord, error) {
	if detach {
		if err := deps.SpawnDetachedSupervisor(run.RunID); err != nil {
			return nil, err
		}
		return store.GetRun(ctx, run.RunID)
	}
	finalRun, err := deps.ExecuteRunChain(ctx, store, run)
	if err != nil {
		return nil, err
	}
	return store.GetRun(ctx, finalRun.RunID)
}

func warnLines(lines []string, warn func(string)) {
	if warn == nil {
		return
	}
	for _, line := range lines {
		warn(line)
	}
}

func providerModel(cfg schema.Config, providerName string) string {
	return provider.DefaultModel(cfg, providerName)
}

func providerEffort(cfg schema.Config, providerName string) string {
	effort, err := mission.NormalizePhaseEffort(providerName, provider.DefaultEffort(cfg, providerName))
	if err != nil {
		return ""
	}
	return effort
}
