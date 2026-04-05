package contextx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const (
	gitDeletedPathHash   = "__orxtr_deleted__"
	gitDirectoryPathHash = "__orxtr_directory__"
)

// CaptureGitSnapshot reads git status from the given workspace root.
func (c *Collector) CaptureGitSnapshot(root string, maxPaths int) (*schema.GitSnapshot, error) {
	if _, err := c.deps.GitRoot(root); err != nil {
		return nil, nil
	}
	branch, err := c.gitBranch(root)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "read git branch", err)
	}
	head, err := c.gitHead(root)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "read git head", err)
	}
	staged, modified, untracked, err := c.GitStatusLists(root)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "read git status", err)
	}
	limitAndSort := func(values []string) []string {
		sort.Strings(values)
		if len(values) > maxPaths {
			values = append([]string(nil), values[:maxPaths]...)
		}
		return values
	}
	staged = limitAndSort(staged)
	modified = limitAndSort(modified)
	untracked = limitAndSort(untracked)
	fileHashes, err := c.captureGitFileHashes(root, staged, modified, untracked)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "read git file hashes", err)
	}
	return &schema.GitSnapshot{
		Branch:     strings.TrimSpace(branch),
		Head:       strings.TrimSpace(head),
		Dirty:      len(staged)+len(modified)+len(untracked) > 0,
		Staged:     staged,
		Modified:   modified,
		Untracked:  untracked,
		FileHashes: fileHashes,
	}, nil
}

func (c *Collector) gitBranch(root string) (string, error) {
	branch, err := c.GitOutput(root, "symbolic-ref", "--short", "HEAD")
	if err == nil {
		return strings.TrimSpace(branch), nil
	}
	branch, err = c.GitOutput(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(branch), nil
}

func (c *Collector) gitHead(root string) (string, error) {
	head, err := c.GitOutput(root, "rev-parse", "--short", "HEAD")
	if err == nil {
		return strings.TrimSpace(head), nil
	}
	hasCommit, verifyErr := c.gitHasCommittedHead(root)
	if verifyErr == nil && !hasCommit {
		return "", nil
	}
	return "", err
}

func (c *Collector) gitHasCommittedHead(root string) (bool, error) {
	cmd := c.deps.ExecCommand("git", "rev-parse", "--verify", "--quiet", "HEAD")
	cmd.Dir = root
	out, err := cmd.Output()
	if err == nil {
		return strings.TrimSpace(string(out)) != "", nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func (c *Collector) GitOutput(root string, args ...string) (string, error) {
	cmd := c.deps.ExecCommand("git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (c *Collector) GitStatusLists(root string) ([]string, []string, []string, error) {
	cmd := c.deps.ExecCommand("git", "status", "--porcelain", "--untracked-files=all")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, nil, err
	}
	var staged, modified, untracked []string
	out = bytes.TrimRight(out, "\n")
	if len(out) == 0 {
		return staged, modified, untracked, nil
	}
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		if len(line) < 3 {
			continue
		}
		status := string(line[:2])
		path := strings.TrimSpace(string(line[3:]))
		if path == "" {
			continue
		}
		switch {
		case status == "??":
			untracked = append(untracked, path)
		default:
			if status[0] != ' ' {
				staged = append(staged, path)
			}
			if status[1] != ' ' {
				modified = append(modified, path)
			}
		}
	}
	return staged, modified, untracked, nil
}

func (c *Collector) captureGitFileHashes(root string, lists ...[]string) (map[string]string, error) {
	set := map[string]struct{}{}
	for _, list := range lists {
		for _, path := range list {
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			set[path] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil, nil
	}
	paths := make([]string, 0, len(set))
	for path := range set {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	hashes := make(map[string]string, len(paths))
	existing := make([]string, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(path)))
		switch {
		case err == nil && info.IsDir():
			hashes[path] = gitDirectoryPathHash
		case err == nil:
			existing = append(existing, path)
		case os.IsNotExist(err):
			hashes[path] = gitDeletedPathHash
		default:
			return nil, err
		}
	}
	if len(existing) == 0 {
		return hashes, nil
	}

	cmd := c.deps.ExecCommand("git", "hash-object", "--stdin-paths")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(strings.Join(existing, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(existing) {
		return nil, fmt.Errorf("hash-object returned %d hashes for %d paths", len(lines), len(existing))
	}
	for i, path := range existing {
		hashes[path] = strings.TrimSpace(lines[i])
	}
	return hashes, nil
}

func ToAnySlice(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}
