package orxtr

import (
	"context"
	"strings"

	"github.com/mssoftjp/orxtr/internal/provider"
)

func (a *App) enrichRunObservedProviderMetadata(ctx context.Context, store *Store, run *RunRecord) *RunRecord {
	if run == nil || strings.TrimSpace(run.ProviderSessionID) == "" {
		return run
	}
	if strings.TrimSpace(run.ObservedModel) != "" && strings.TrimSpace(run.ObservedEffort) != "" {
		return run
	}
	if a.appServerFactory == nil {
		return run
	}
	cfg, err := LoadConfig(run.WorkspaceRoot, ConfigOverrides{DefaultProvider: run.Provider})
	if err != nil {
		return run
	}
	client, err := a.appServerFactory(cfg, run.Provider)
	if err != nil {
		return run
	}
	defer func() { _ = client.Close() }()

	thread, err := client.ReadThread(ctx, run.ProviderSessionID)
	if err != nil || strings.TrimSpace(thread.Path) == "" {
		return run
	}
	settings, ok, err := provider.ReadObservedSettingsForRun(run.Provider, thread.Path, run)
	if err != nil || !ok {
		return run
	}
	if strings.TrimSpace(settings.Model) == "" && strings.TrimSpace(settings.Effort) == "" {
		return run
	}

	updated := *run
	changed := false
	if strings.TrimSpace(settings.Model) != "" && updated.ObservedModel != settings.Model {
		updated.ObservedModel = settings.Model
		changed = true
	}
	if strings.TrimSpace(settings.Effort) != "" && updated.ObservedEffort != settings.Effort {
		updated.ObservedEffort = settings.Effort
		changed = true
	}
	if !changed {
		return run
	}
	if store != nil {
		_ = store.UpsertRun(ctx, &updated)
	}
	return &updated
}
