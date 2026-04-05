package orxtr

import (
	live "github.com/mssoftjp/orxtr/internal/live"

	"github.com/mssoftjp/orxtr/internal/execution"
)

func SummaryStatus(run *RunRecord) string {
	return live.SummaryStatus(run)
}

func continueWorkspaceInfo(target *RunRecord) WorkspaceInfo {
	return execution.ContinueWorkspaceInfo(target, executionRuntimeDeps())
}

func pathWithinRoot(root, path string) bool {
	return execution.PathWithinRoot(root, path)
}

func executionRuntimeDeps() execution.RuntimeDeps {
	return execution.RuntimeDeps{
		OsGetwd:    func() (string, error) { return osGetwd() },
		RealPath:   RealPath,
		FileExists: FileExists,
		GitRoot:    gitRoot,
	}
}
