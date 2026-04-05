package execution

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

// ValidateModeForWorkspace checks that the given mode is compatible with
// the workspace. Mutate mode requires a git repository.
func ValidateModeForWorkspace(mode string, workspace schema.WorkspaceInfo) error {
	if mode == schema.ModeMutate && !workspace.IsGitRepo {
		return errs.Wrap(errs.CodeGitRequired, "mutate mode requires a git repository", nil)
	}
	return nil
}

// RuntimeDeps provides injectable functions for runtime helpers.
type RuntimeDeps struct {
	OsGetwd    func() (string, error)
	RealPath   func(string) (string, error)
	FileExists func(string) bool
	GitRoot    func(string) (string, error)
}

// ContinueWorkspaceInfo builds WorkspaceInfo for a continuation run by
// resolving the current directory relative to the target run's workspace.
func ContinueWorkspaceInfo(target *schema.RunRecord, deps RuntimeDeps) schema.WorkspaceInfo {
	invocationCWD := target.WorkspaceRoot
	relativeCWD := ""
	if cwd, err := deps.OsGetwd(); err == nil {
		if resolved, err := deps.RealPath(cwd); err == nil && PathWithinRoot(target.WorkspaceRoot, resolved) {
			invocationCWD = resolved
			if rel, err := filepath.Rel(target.WorkspaceRoot, resolved); err == nil && rel != "." {
				relativeCWD = rel
			}
		}
	}
	isGit := deps.FileExists(filepath.Join(target.WorkspaceRoot, ".git"))
	if !isGit {
		_, err := deps.GitRoot(target.WorkspaceRoot)
		isGit = err == nil
	}
	return schema.WorkspaceInfo{
		WorkspaceRoot: target.WorkspaceRoot,
		InvocationCWD: invocationCWD,
		RelativeCWD:   relativeCWD,
		WorkspaceID:   target.WorkspaceID,
		RepoID:        target.RepoID,
		IsGitRepo:     isGit,
	}
}

// PathWithinRoot reports whether path is equal to or underneath root.
func PathWithinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..")
}

// PickString returns primary if non-empty, otherwise fallback.
func PickString(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}
