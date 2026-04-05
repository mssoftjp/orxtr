package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	ids "github.com/mssoftjp/orxtr/internal/ids"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

var (
	filepathAbs          = filepath.Abs
	filepathRel          = filepath.Rel
	filepathEvalSymlinks = filepath.EvalSymlinks
	execCommandContext   = exec.CommandContext
	gitCommandTimeout    = 5 * time.Second
	gitRevParseOutput    = defaultGitRevParseOutput
	gitCommonDirFn       = GitCommonDir
)

func CurrentForLookup() (schema.WorkspaceInfo, error) {
	return CurrentForLookupWith(os.Getwd, Resolve, ResolveInit)
}

func CurrentForLookupWith(getwdFn func() (string, error), resolveFn func(string, bool) (schema.WorkspaceInfo, error), resolveInitFn func(string) (schema.WorkspaceInfo, error)) (schema.WorkspaceInfo, error) {
	cwd, err := getwdFn()
	if err != nil {
		// Deleted cwd can make Getwd fail even though the shell still exposes a
		// usable absolute path via PWD.
		cwd = strings.TrimSpace(os.Getenv("PWD"))
		if cwd == "" || !filepath.IsAbs(cwd) {
			return schema.WorkspaceInfo{}, errs.Wrap(errs.CodeInternal, "resolve current directory", err)
		}
	}
	if _, statErr := os.Stat(cwd); statErr != nil {
		return schema.WorkspaceInfo{}, errs.Wrap(errs.CodeInternal, "resolve current directory", statErr)
	}
	workspace, err := resolveFn(cwd, true)
	if err != nil {
		if shouldSurfaceGitResolutionError(err) {
			return schema.WorkspaceInfo{}, err
		}
		return resolveInitFn(cwd)
	}
	return workspace, nil
}

func Resolve(cwd string, allowOutsideGit bool) (schema.WorkspaceInfo, error) {
	return ResolveWith(cwd, allowOutsideGit, realPath, GitRoot, filepathRel)
}

func ResolveWith(cwd string, allowOutsideGit bool, realPathFn func(string) (string, error), gitRootFn func(string) (string, error), relFn func(string, string) (string, error)) (schema.WorkspaceInfo, error) {
	cwd, err := realPathFn(cwd)
	if err != nil {
		return schema.WorkspaceInfo{}, err
	}
	root, err := gitRootFn(cwd)
	isGit := err == nil
	if shouldSurfaceGitResolutionError(err) {
		return schema.WorkspaceInfo{}, err
	}
	if err != nil && !allowOutsideGit {
		return schema.WorkspaceInfo{}, errs.Wrap(errs.CodeGitRequired, "workspace is not inside a git repository; use --allow-outside-git to override", err)
	}
	if !isGit {
		root = cwd
	}
	workspaceRoot, err := realPathFn(root)
	if err != nil {
		return schema.WorkspaceInfo{}, err
	}
	rel, err := relFn(workspaceRoot, cwd)
	if err != nil {
		rel = "."
	}
	if rel == "." {
		rel = ""
	}
	repoID := ids.WorkspaceID(workspaceRoot)
	if isGit {
		repoID, err = repoIDForWorkspace(workspaceRoot)
		if err != nil {
			return schema.WorkspaceInfo{}, err
		}
	}
	return schema.WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: cwd,
		RelativeCWD:   rel,
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		RepoID:        repoID,
		IsGitRepo:     isGit,
	}, nil
}

func ResolveInit(cwd string) (schema.WorkspaceInfo, error) {
	return ResolveInitWith(cwd, realPath, GitRoot)
}

func ResolveInitWith(cwd string, realPathFn func(string) (string, error), gitRootFn func(string) (string, error)) (schema.WorkspaceInfo, error) {
	cwd, err := realPathFn(cwd)
	if err != nil {
		return schema.WorkspaceInfo{}, err
	}
	root, err := gitRootFn(cwd)
	isGit := err == nil
	if shouldSurfaceGitResolutionError(err) {
		return schema.WorkspaceInfo{}, err
	}
	if err != nil {
		root = cwd
	}
	workspaceRoot, err := realPathFn(root)
	if err != nil {
		return schema.WorkspaceInfo{}, err
	}
	repoID := ids.WorkspaceID(workspaceRoot)
	if isGit {
		repoID, err = repoIDForWorkspace(workspaceRoot)
		if err != nil {
			return schema.WorkspaceInfo{}, err
		}
	}
	return schema.WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: cwd,
		RelativeCWD:   "",
		WorkspaceID:   ids.WorkspaceID(workspaceRoot),
		RepoID:        repoID,
		IsGitRepo:     isGit,
	}, nil
}

func GitRoot(cwd string) (string, error) {
	out, err := gitRevParse(cwd, "resolve git repository root", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return out, nil
}

func GitCommonDir(cwd string) (string, error) {
	path, err := gitRevParse(cwd, "resolve git common dir", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", errs.Wrap(errs.CodeInternal, "resolve git common dir", errors.New("git returned empty common dir"))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	return realPath(path)
}

func gitRevParse(cwd string, description string, args ...string) (string, error) {
	timeout := gitCommandTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	out, err := gitRevParseOutput(ctx, cwd, args...)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errs.Wrap(errs.CodeGitTimeout, description, ctx.Err())
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func defaultGitRevParseOutput(ctx context.Context, cwd string, args ...string) ([]byte, error) {
	cmd := execCommandContext(ctx, "git", append([]string{"rev-parse"}, args...)...)
	cmd.Dir = cwd
	return cmd.Output()
}

func repoIDForWorkspace(workspaceRoot string) (string, error) {
	commonDir, err := gitCommonDirFn(workspaceRoot)
	if shouldSurfaceGitResolutionError(err) {
		return "", err
	}
	if err != nil || strings.TrimSpace(commonDir) == "" {
		return ids.WorkspaceID(workspaceRoot), nil
	}
	return ids.RepoID(commonDir), nil
}

func shouldSurfaceGitResolutionError(err error) bool {
	return errs.Code(err) == errs.CodeGitTimeout
}

func realPath(path string) (string, error) {
	abs, err := filepathAbs(path)
	if err != nil {
		return "", errs.Wrap(errs.CodeInternal, "resolve absolute path", err)
	}
	resolved, err := filepathEvalSymlinks(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return abs, nil
		}
		return "", errs.Wrap(errs.CodeInternal, "resolve symlink path", err)
	}
	return resolved, nil
}
