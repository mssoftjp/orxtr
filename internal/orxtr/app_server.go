package orxtr

import (
	"context"

	appserver "github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/provider"
)

type AppServerClient = appserver.Client
type AppServerThread = appserver.Thread
type AppServerThreadListParams = appserver.ThreadListParams
type codexAppServerClient = appserver.CodexClient

type appServerFactory func(Config, string) (AppServerClient, error)

func defaultAppServerFactory(cfg Config, providerName string) (AppServerClient, error) {
	return provider.NewSessionClient(context.Background(), cfg, providerName, execCommandContext)
}

func newCodexAppServerClient(ctx context.Context, cfg Config) (*codexAppServerClient, error) {
	return appserver.NewCodexClient(ctx, cfg, execCommandContext)
}
