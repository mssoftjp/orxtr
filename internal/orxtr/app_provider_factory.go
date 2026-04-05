package orxtr

import (
	"context"
	"os"
	"os/exec"

	"github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/providerapi"
)

func (a *App) providerFor(cfg Config, name string) (Provider, error) {
	factory := a.providerFactory
	if factory == nil {
		factory = defaultProviderFactory
	}
	return factory(cfg, name)
}

func defaultProviderFactory(cfg Config, name string) (Provider, error) {
	return provider.NewRuntime(cfg, name, providerProcessDeps())
}

func providerProcessDeps() providerapi.ProcessDeps {
	return providerapi.ProcessDeps{
		ExecLookPath: func(s string) (string, error) { return execLookPath(s) },
		ExecCommandContext: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return execCommandContext(ctx, name, args...)
		},
		ExecCmdWait:     func(cmd *exec.Cmd) error { return execCmdWait(cmd) },
		WriteJSONAtomic: func(path string, value any, perm os.FileMode) error { return WriteJSONAtomic(path, value, perm) },
	}
}
