package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OutsideRepoTempDir creates a temporary directory under a base path that does
// not resolve inside the repository containing anchorFile.
func OutsideRepoTempDir(t testing.TB, anchorFile, prefix string) string {
	t.Helper()

	repoRoot, err := repoRootFor(anchorFile)
	if err != nil {
		t.Fatalf("repoRootFor(%q): %v", anchorFile, err)
	}

	var lastErr error
	for _, base := range tempBaseCandidates() {
		root, err := os.MkdirTemp(base, prefix)
		if err != nil {
			lastErr = err
			continue
		}
		resolvedRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			_ = os.RemoveAll(root)
			lastErr = err
			continue
		}
		if isWithinPath(resolvedRoot, repoRoot) {
			_ = os.RemoveAll(root)
			lastErr = fmt.Errorf("temp dir %q resolved inside repo root %q", resolvedRoot, repoRoot)
			continue
		}
		t.Cleanup(func() { _ = os.RemoveAll(resolvedRoot) })
		return resolvedRoot
	}

	t.Fatalf("create repo-external temp dir: %v", lastErr)
	return ""
}

func repoRootFor(anchorFile string) (string, error) {
	dir := filepath.Dir(anchorFile)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.EvalSymlinks(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found from %q", anchorFile)
		}
		dir = parent
	}
}

func tempBaseCandidates() []string {
	seen := map[string]struct{}{}
	var candidates []string
	for _, candidate := range []string{"/private/tmp", "/tmp", "/var/tmp", os.TempDir()} {
		if candidate == "" {
			continue
		}
		resolved := candidate
		if eval, err := filepath.EvalSymlinks(candidate); err == nil {
			resolved = eval
		}
		if _, err := os.Stat(resolved); err != nil {
			continue
		}
		if _, ok := seen[resolved]; ok {
			continue
		}
		seen[resolved] = struct{}{}
		candidates = append(candidates, resolved)
	}
	return candidates
}

func isWithinPath(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}
