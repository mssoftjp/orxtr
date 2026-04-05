package attach

import (
	"context"
	"strings"

	"github.com/mssoftjp/orxtr/internal/appserver"
	configx "github.com/mssoftjp/orxtr/internal/configx"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/execution"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type PrepareDeps struct {
	OsGetwd              func() (string, error)
	LoadConfig           func(string, configx.Overrides) (schema.Config, error)
	ResolveInitWorkspace func(string) (schema.WorkspaceInfo, error)
	ResolveWorkspace     func(string, bool) (schema.WorkspaceInfo, error)
	OpenStore            func() (*storepkg.Store, error)
	ProviderModel        func(schema.Config, string) string
	ProviderEffort       func(schema.Config, string) string
	PrepareRun           func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error)
	Finalize             func(context.Context, *storepkg.Store, *schema.RunRecord, *appserver.Thread) error
}

func Prepare(ctx context.Context, options Options, deps PrepareDeps, factory AppServerFactory) (*schema.RunRecord, []string, error) {
	sessionID := strings.TrimSpace(options.SessionID)
	if sessionID == "" {
		return nil, nil, errs.Wrap(errs.CodeConfigInvalid, "session-id is required", nil)
	}
	mode := strings.TrimSpace(options.Mode)
	if mode == "" {
		return nil, nil, errs.Wrap(errs.CodeConfigInvalid, "attach requires --mode when not using interactive mode selection", nil)
	}
	if deps.OsGetwd == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing cwd resolver", nil)
	}
	if deps.LoadConfig == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing config loader", nil)
	}
	if deps.ResolveInitWorkspace == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing init workspace resolver", nil)
	}
	if deps.ResolveWorkspace == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing workspace resolver", nil)
	}
	if deps.OpenStore == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing store opener", nil)
	}
	if deps.ProviderModel == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing provider model resolver", nil)
	}
	if deps.ProviderEffort == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing provider effort resolver", nil)
	}
	if deps.PrepareRun == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing run preparer", nil)
	}
	if deps.Finalize == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing attach finalizer", nil)
	}

	cwd, err := deps.OsGetwd()
	if err != nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "resolve current directory", err)
	}
	globalCfg, err := deps.LoadConfig("", configx.Overrides{})
	if err != nil {
		return nil, nil, err
	}
	providerName := execution.PickString(options.ProviderName, globalCfg.DefaultProvider)
	allowOutside := globalCfg.ExecutionPolicy.AllowOutsideGit
	if options.AllowOutsideGit != nil {
		allowOutside = *options.AllowOutsideGit
	}
	bootstrapWorkspace, err := deps.ResolveInitWorkspace(cwd)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := deps.LoadConfig(bootstrapWorkspace.WorkspaceRoot, configx.Overrides{
		DefaultProvider: options.ProviderName,
		DefaultRuleSet:  options.RuleSet,
		Model:           options.Model,
		AllowOutsideGit: options.AllowOutsideGit,
	})
	if err != nil {
		return nil, nil, err
	}
	providerName = execution.PickString(options.ProviderName, cfg.DefaultProvider)
	allowOutside = cfg.ExecutionPolicy.AllowOutsideGit
	if options.AllowOutsideGit != nil {
		allowOutside = *options.AllowOutsideGit
	}
	sessionInfo, err := ResolveSession(ctx, cfg, providerName, sessionID, allowOutside, bootstrapWorkspace, factory)
	if err != nil {
		return nil, nil, err
	}
	workspace := sessionInfo.Workspace
	if sessionInfo.Thread == nil {
		workspace, err = deps.ResolveWorkspace(cwd, allowOutside)
		if err != nil {
			return nil, nil, err
		}
	}
	cfg, err = deps.LoadConfig(workspace.WorkspaceRoot, configx.Overrides{
		DefaultProvider: options.ProviderName,
		DefaultRuleSet:  options.RuleSet,
		Model:           options.Model,
		AllowOutsideGit: options.AllowOutsideGit,
	})
	if err != nil {
		return nil, nil, err
	}
	providerName = execution.PickString(options.ProviderName, cfg.DefaultProvider)
	if err := execution.ValidateModeForWorkspace(mode, workspace); err != nil {
		return nil, nil, err
	}

	store, err := deps.OpenStore()
	if err != nil {
		return nil, nil, err
	}
	defer store.Close()
	_ = store.GC(ctx, cfg.RetentionDays)

	autoContinueEnabled, autoContinueLimit, err := execution.ResolveAskAutoContinue(options.AutoContinue, options.MaxAutoContinue)
	if err != nil {
		return nil, nil, err
	}
	run, warningLines, err := deps.PrepareRun(ctx, store, cfg, workspace, execution.PrepareInput{
		Prompt:              Prompt(providerName, sessionID, sessionInfo.Thread),
		ProviderName:        providerName,
		Mode:                mode,
		RuleSet:             execution.PickString(options.RuleSet, cfg.DefaultRuleSet),
		ContextMode:         cfg.ContextMode,
		Model:               execution.PickString(options.Model, deps.ProviderModel(cfg, providerName)),
		Effort:              execution.PickString(options.Effort, deps.ProviderEffort(cfg, providerName)),
		AllowOutsideGit:     allowOutside,
		ContinueSessionID:   sessionID,
		AutoContinue:        autoContinueEnabled,
		AutoContinueLimit:   autoContinueLimit,
		AutoContinueAttempt: 0,
	})
	if err != nil {
		return nil, nil, err
	}
	if err := deps.Finalize(ctx, store, run, sessionInfo.Thread); err != nil {
		return nil, warningLines, err
	}
	refreshed, err := store.GetRun(ctx, run.RunID)
	if err != nil {
		return nil, warningLines, err
	}
	warningLines = append(warningLines, sessionInfo.Warnings...)
	return refreshed, warningLines, nil
}
