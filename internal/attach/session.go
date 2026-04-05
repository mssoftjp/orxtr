package attach

import (
	"context"

	"github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/schema"
	"github.com/mssoftjp/orxtr/internal/workspace"
)

// AppServerFactory creates an app server client for session resolution.
type AppServerFactory func(schema.Config, string) (appserver.Client, error)

func sessionLookupFallbackWarning(providerName string) string {
	return providerName + " session lookup unavailable; attaching without session validation"
}

// ResolveSession looks up session info from the provider's session tooling.
// If the provider does not support session lookup or it is unavailable, it
// returns the fallback workspace with an explanatory warning.
func ResolveSession(
	ctx context.Context,
	cfg schema.Config,
	providerName, sessionID string,
	allowOutsideGit bool,
	fallback schema.WorkspaceInfo,
	factory AppServerFactory,
) (SessionInfo, error) {
	info := SessionInfo{Workspace: fallback}
	if !provider.SupportsSessions(providerName) || factory == nil {
		info.Warnings = append(info.Warnings, sessionLookupFallbackWarning(providerName))
		return info, nil
	}
	client, err := factory(cfg, providerName)
	if err != nil {
		info.Warnings = append(info.Warnings, sessionLookupFallbackWarning(providerName))
		return info, nil
	}
	defer func() { _ = client.Close() }()

	thread, err := client.ReadThread(ctx, sessionID)
	if err != nil {
		if errs.Code(err) == errs.CodeProviderUnsupported {
			info.Warnings = append(info.Warnings, sessionLookupFallbackWarning(providerName))
			return info, nil
		}
		return info, err
	}
	info.Thread = thread
	if thread.CWD == "" {
		return info, nil
	}
	ws, err := workspace.Resolve(thread.CWD, allowOutsideGit)
	if err != nil {
		return info, err
	}
	thread.CWD = ws.InvocationCWD
	info.Workspace = ws
	return info, nil
}
