package repopath

import "strings"

// Segment normalizes a repo ID into the managed path segment used under
// ~/.orxtr/worktrees, ~/.orxtr/trial-worktrees, and related repo-scoped paths.
func Segment(repoID string) string {
	repoID = strings.TrimSpace(repoID)
	repoID = strings.TrimPrefix(repoID, "repo_")
	if repoID == "" {
		return "workspace"
	}
	return repoID
}
