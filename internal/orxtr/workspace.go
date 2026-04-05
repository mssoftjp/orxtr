package orxtr

import (
	"time"

	ids "github.com/mssoftjp/orxtr/internal/ids"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

func ResolveWorkspace(cwd string, allowOutsideGit bool) (WorkspaceInfo, error) {
	return workspacepkg.ResolveWith(cwd, allowOutsideGit, RealPath, workspacepkg.GitRoot, filepathRel)
}

func ResolveInitWorkspace(cwd string) (WorkspaceInfo, error) {
	return workspacepkg.ResolveInitWith(cwd, RealPath, workspacepkg.GitRoot)
}

func NewRunID(now time.Time) string {
	return ids.RunID(now)
}

func NewMissionRunID(now time.Time) string {
	return ids.MissionRunID(now)
}

func gitRoot(cwd string) (string, error) {
	return workspacepkg.GitRoot(cwd)
}
