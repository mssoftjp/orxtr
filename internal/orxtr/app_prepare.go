package orxtr

import (
	"context"
	"fmt"
	"time"

	"github.com/mssoftjp/orxtr/internal/contextx"
	"github.com/mssoftjp/orxtr/internal/execution"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

type prepareOptions struct {
	Prompt          string
	ProviderName    string
	Mode            string
	RuleSet         string
	Rules           []string
	ContextMode     string
	Model           string
	Effort          string
	JSON            bool
	Detach          bool
	AllowOutsideGit *bool
	AutoContinue    *bool
	MaxAutoContinue int
	MissionPath     string
}

func (a *App) prepareAndRun(ctx context.Context, options prepareOptions) (*RunRecord, RunEnvelope, error) {
	progress := a.commandProgressReporter(options.JSON, options.Detach)
	run, err := execution.PrepareAsk(ctx, execution.AskOptions{
		Prompt:          options.Prompt,
		ProviderName:    options.ProviderName,
		Mode:            options.Mode,
		RuleSet:         options.RuleSet,
		Rules:           options.Rules,
		ContextMode:     options.ContextMode,
		Model:           options.Model,
		Effort:          options.Effort,
		Detach:          options.Detach,
		AllowOutsideGit: options.AllowOutsideGit,
		AutoContinue:    options.AutoContinue,
		MaxAutoContinue: options.MaxAutoContinue,
		MissionPath:     options.MissionPath,
	}, executionOrchestrationDeps(a, progress))
	if err != nil {
		return nil, RunEnvelope{}, err
	}
	envelope, err := a.envelopeForRun(ctx, run)
	if err != nil {
		return nil, RunEnvelope{}, err
	}
	return run, envelope, nil
}

type continueOptions struct {
	RunID           string
	Prompt          string
	RuleSet         string
	Rules           []string
	Model           string
	Effort          string
	JSON            bool
	Detach          bool
	AutoContinue    *bool
	MaxAutoContinue int
	MissionPath     string
}

type AskPreview = execution.AskPreview

func (a *App) prepareAndRunContinue(ctx context.Context, options continueOptions) (*RunRecord, RunEnvelope, error) {
	progress := a.commandProgressReporter(options.JSON, options.Detach)
	run, err := execution.PrepareContinue(ctx, execution.ContinueOptions{
		RunID:           options.RunID,
		Prompt:          options.Prompt,
		RuleSet:         options.RuleSet,
		Rules:           options.Rules,
		Model:           options.Model,
		Effort:          options.Effort,
		Detach:          options.Detach,
		AutoContinue:    options.AutoContinue,
		MaxAutoContinue: options.MaxAutoContinue,
		MissionPath:     options.MissionPath,
	}, executionOrchestrationDeps(a, progress))
	if err != nil {
		return nil, RunEnvelope{}, err
	}
	envelope, err := a.envelopeForRun(ctx, run)
	if err != nil {
		return nil, RunEnvelope{}, err
	}
	return run, envelope, nil
}

func (a *App) previewAsk(ctx context.Context, options prepareOptions) (*AskPreview, error) {
	return execution.PreviewAsk(ctx, execution.AskOptions{
		Prompt:          options.Prompt,
		ProviderName:    options.ProviderName,
		Mode:            options.Mode,
		RuleSet:         options.RuleSet,
		Rules:           options.Rules,
		ContextMode:     options.ContextMode,
		Model:           options.Model,
		Effort:          options.Effort,
		AllowOutsideGit: options.AllowOutsideGit,
		AutoContinue:    options.AutoContinue,
		MaxAutoContinue: options.MaxAutoContinue,
		MissionPath:     options.MissionPath,
	}, executionOrchestrationDeps(a, a.commandProgressReporter(options.JSON, false)))
}

type prepareRunInput = execution.PrepareInput

func executionPrepareDeps() execution.PrepareDeps {
	collector := contextCollector()
	return execution.PrepareDeps{
		CollectContext:               collector.Collect,
		ApplyNativeInstructionPolicy: contextx.ApplyNativeInstructionPolicy,
		CompilePrompt:                CompilePrompt,
		NewRunID:                     NewRunID,
		Now:                          func() time.Time { return timeNow() },
	}
}

func (a *App) prepareRun(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, input prepareRunInput) (*RunRecord, []string, error) {
	return execution.PrepareRun(ctx, store, executionPrepareDeps(), cfg, workspace, input)
}

func executionOrchestrationDeps(a *App, progress func(supervision.ProgressUpdate)) execution.OrchestrationDeps {
	return execution.OrchestrationDeps{
		OsGetwd:              osGetwd,
		LoadConfig:           LoadConfig,
		ResolveInitWorkspace: ResolveInitWorkspace,
		ResolveWorkspace:     ResolveWorkspace,
		ResolveCurrentWorkspaceForLookup: func() (WorkspaceInfo, error) {
			return workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
		},
		ContinueWorkspaceInfo: continueWorkspaceInfo,
		OpenStore:             openStore,
		PrepareRun: func(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, input prepareRunInput) (*RunRecord, []string, error) {
			return a.prepareRun(ctx, store, cfg, workspace, input)
		},
		PreviewRun: func(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, input prepareRunInput) (*execution.PreparePreview, error) {
			return execution.PreviewRun(ctx, store, executionPrepareDeps(), cfg, workspace, input)
		},
		SpawnDetachedSupervisor: func(runID string) error {
			if a.detachRunner != nil {
				return a.detachRunner(runID)
			}
			return supervision.SpawnDetachedSupervisor(runID, supervisionSpawnDeps())
		},
		ExecuteRunChain: func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
			if a.runChainRunner != nil {
				return a.runChainRunner(ctx, store, run)
			}
			return execution.ExecuteRunChain(ctx, store, run, executionChainDeps(a, progress))
		},
		Warn: func(line string) {
			_, _ = fmt.Fprintln(a.stderr, line)
		},
	}
}

func (a *App) envelopeForRun(ctx context.Context, run *RunRecord) (RunEnvelope, error) {
	store, err := openStore()
	if err != nil {
		return RunEnvelope{}, err
	}
	defer func() { _ = store.Close() }()
	refreshed, err := store.GetRun(ctx, run.RunID)
	if err != nil {
		return RunEnvelope{}, err
	}
	refreshed = a.enrichRunObservedProviderMetadata(ctx, store, refreshed)
	return BuildEnvelope(refreshed, store.PathsForRun(refreshed)), nil
}
