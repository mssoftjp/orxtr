package orxtr

import (
	"context"
	"os"
	"time"

	"github.com/mssoftjp/orxtr/internal/attach"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func attachPrepareDeps(a *App) attach.PrepareDeps {
	return attach.PrepareDeps{
		OsGetwd:              osGetwd,
		LoadConfig:           LoadConfig,
		ResolveInitWorkspace: ResolveInitWorkspace,
		ResolveWorkspace:     ResolveWorkspace,
		OpenStore:            openStore,
		ProviderModel:        ProviderModel,
		ProviderEffort:       ProviderEffort,
		PrepareRun: func(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, input prepareRunInput) (*RunRecord, []string, error) {
			return a.prepareRun(ctx, store, cfg, workspace, input)
		},
		Finalize: func(ctx context.Context, store *Store, run *RunRecord, thread *AppServerThread) error {
			return attach.Finalize(ctx, attach.FinalizeDeps{
				ValidateResult:  func(r schema.ProviderResult) error { return validateResult(r) },
				WriteJSONAtomic: func(p string, v any, m os.FileMode) error { return WriteJSONAtomic(p, v, m) },
				NowRFC3339:      func(t time.Time) string { return nowRFC3339(t) },
				Now:             func() time.Time { return timeNow() },
			}, store, run, thread)
		},
	}
}

func attachAppServerFactory(a *App) attach.AppServerFactory {
	if a.appServerFactory == nil {
		return nil
	}
	return attach.AppServerFactory(a.appServerFactory)
}
