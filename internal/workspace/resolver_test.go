package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	ids "github.com/mssoftjp/orxtr/internal/ids"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	testutil "github.com/mssoftjp/orxtr/internal/testutil"
)

func isolatedTempDir(t *testing.T) string {
	t.Helper()
	_, anchorFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	return testutil.OutsideRepoTempDir(t, anchorFile, "orxtr-workspace-test-")
}

func TestResolveGitRepo(t *testing.T) {
	root := isolatedTempDir(t)
	runGit(t, root, "init", "-q")
	subdir := filepath.Join(root, "sub", "dir")
	if err := os.MkdirAll(subdir, 0o700); err != nil {
		t.Fatal(err)
	}
	resolvedRoot, err := realPath(root)
	if err != nil {
		t.Fatal(err)
	}
	resolvedSubdir, err := realPath(subdir)
	if err != nil {
		t.Fatal(err)
	}

	info, err := Resolve(subdir, false)
	if err != nil {
		t.Fatalf("Resolve(): %v", err)
	}
	if info.WorkspaceRoot != resolvedRoot {
		t.Fatalf("WorkspaceRoot = %q, want %q", info.WorkspaceRoot, resolvedRoot)
	}
	if info.InvocationCWD != resolvedSubdir {
		t.Fatalf("InvocationCWD = %q, want %q", info.InvocationCWD, resolvedSubdir)
	}
	if info.RelativeCWD != filepath.Join("sub", "dir") {
		t.Fatalf("RelativeCWD = %q", info.RelativeCWD)
	}
	if info.WorkspaceID != ids.WorkspaceID(resolvedRoot) {
		t.Fatalf("WorkspaceID = %q, want %q", info.WorkspaceID, ids.WorkspaceID(resolvedRoot))
	}
	resolvedCommonDir, err := realPath(filepath.Join(root, ".git"))
	if err != nil {
		t.Fatalf("realPath(.git): %v", err)
	}
	if info.RepoID != ids.RepoID(resolvedCommonDir) {
		t.Fatalf("RepoID = %q, want %q", info.RepoID, ids.RepoID(resolvedCommonDir))
	}
	if !info.IsGitRepo {
		t.Fatal("IsGitRepo = false, want true")
	}

	initInfo, err := ResolveInit(subdir)
	if err != nil {
		t.Fatalf("ResolveInit(): %v", err)
	}
	if !initInfo.IsGitRepo || initInfo.RelativeCWD != "" {
		t.Fatalf("ResolveInit() = %+v", initInfo)
	}
	if initInfo.RepoID != ids.RepoID(resolvedCommonDir) {
		t.Fatalf("ResolveInit() RepoID = %q, want %q", initInfo.RepoID, ids.RepoID(resolvedCommonDir))
	}
}

func TestResolveOutsideGitAndFallbacks(t *testing.T) {
	root := isolatedTempDir(t)
	resolvedRoot, err := realPath(root)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Resolve(root, false); errs.Code(err) != errs.CodeGitRequired {
		t.Fatalf("Resolve(non-git,false) code = %q", errs.Code(err))
	}

	info, err := Resolve(root, true)
	if err != nil {
		t.Fatalf("Resolve(non-git,true): %v", err)
	}
	if info.WorkspaceRoot != resolvedRoot || info.InvocationCWD != resolvedRoot || info.IsGitRepo {
		t.Fatalf("Resolve(non-git,true) = %+v", info)
	}
	if info.RepoID != ids.WorkspaceID(resolvedRoot) {
		t.Fatalf("Resolve(non-git,true) RepoID = %q, want %q", info.RepoID, ids.WorkspaceID(resolvedRoot))
	}

	initInfo, err := ResolveInit(root)
	if err != nil {
		t.Fatalf("ResolveInit(non-git): %v", err)
	}
	if initInfo.WorkspaceRoot != resolvedRoot || initInfo.InvocationCWD != resolvedRoot || initInfo.IsGitRepo {
		t.Fatalf("ResolveInit(non-git) = %+v", initInfo)
	}
	if initInfo.RepoID != ids.WorkspaceID(resolvedRoot) {
		t.Fatalf("ResolveInit(non-git) RepoID = %q, want %q", initInfo.RepoID, ids.WorkspaceID(resolvedRoot))
	}
}

func TestResolveGitWorktreesShareRepoID(t *testing.T) {
	root := isolatedTempDir(t)
	runGit(t, root, "init", "-q")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}
	runGit(t, root, "add", "README.md")
	runGit(t, root, "commit", "-q", "-m", "init")

	worktreeRoot := filepath.Join(isolatedTempDir(t), "worktree")
	runGit(t, root, "worktree", "add", "-q", "-b", "feature/worktree", worktreeRoot)

	mainInfo, err := Resolve(root, false)
	if err != nil {
		t.Fatalf("Resolve(main): %v", err)
	}
	worktreeInfo, err := Resolve(worktreeRoot, false)
	if err != nil {
		t.Fatalf("Resolve(worktree): %v", err)
	}
	if mainInfo.WorkspaceID == worktreeInfo.WorkspaceID {
		t.Fatalf("workspace ids should differ: %+v %+v", mainInfo, worktreeInfo)
	}
	if mainInfo.RepoID == "" || mainInfo.RepoID != worktreeInfo.RepoID {
		t.Fatalf("repo ids should match: %+v %+v", mainInfo, worktreeInfo)
	}
}

func TestCurrentForLookupWith(t *testing.T) {
	t.Run("returns current workspace outside git", func(t *testing.T) {
		cwd := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(cwd, 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		info, err := CurrentForLookupWith(
			func() (string, error) { return cwd, nil },
			func(string, bool) (schema.WorkspaceInfo, error) {
				return schema.WorkspaceInfo{}, errors.New("not git")
			},
			func(cwd string) (schema.WorkspaceInfo, error) {
				return schema.WorkspaceInfo{WorkspaceRoot: cwd, InvocationCWD: cwd}, nil
			},
		)
		if err != nil {
			t.Fatalf("CurrentForLookupWith(): %v", err)
		}
		if info.WorkspaceRoot != cwd || info.InvocationCWD != cwd {
			t.Fatalf("workspace = %+v", info)
		}
	})

	t.Run("prefers resolved workspace", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "workspace")
		cwd := filepath.Join(root, "sub")
		if err := os.MkdirAll(cwd, 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		info, err := CurrentForLookupWith(
			func() (string, error) { return cwd, nil },
			func(string, bool) (schema.WorkspaceInfo, error) {
				return schema.WorkspaceInfo{WorkspaceRoot: root, InvocationCWD: cwd, IsGitRepo: true}, nil
			},
			func(string) (schema.WorkspaceInfo, error) {
				t.Fatal("unexpected fallback")
				return schema.WorkspaceInfo{}, nil
			},
		)
		if err != nil {
			t.Fatalf("CurrentForLookupWith(): %v", err)
		}
		if info.WorkspaceRoot != root || !info.IsGitRepo {
			t.Fatalf("workspace = %+v", info)
		}
	})

	t.Run("getwd failure", func(t *testing.T) {
		t.Setenv("PWD", "")
		_, err := CurrentForLookupWith(
			func() (string, error) { return "", errors.New("cwd failed") },
			func(string, bool) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
			func(string) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		)
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("CurrentForLookupWith(getwd fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("falls back to PWD when getwd fails", func(t *testing.T) {
		cwd := t.TempDir()
		t.Setenv("PWD", cwd)
		info, err := CurrentForLookupWith(
			func() (string, error) { return "", errors.New("cwd failed") },
			func(string, bool) (schema.WorkspaceInfo, error) {
				return schema.WorkspaceInfo{}, errors.New("not git")
			},
			func(cwd string) (schema.WorkspaceInfo, error) {
				return schema.WorkspaceInfo{WorkspaceRoot: cwd, InvocationCWD: cwd}, nil
			},
		)
		if err != nil {
			t.Fatalf("CurrentForLookupWith(PWD fallback): %v", err)
		}
		if info.WorkspaceRoot != cwd || info.InvocationCWD != cwd {
			t.Fatalf("workspace = %+v", info)
		}
	})

	t.Run("returns error for stale PWD when getwd fails", func(t *testing.T) {
		cwd := filepath.Join(t.TempDir(), "missing")
		t.Setenv("PWD", cwd)
		_, err := CurrentForLookupWith(
			func() (string, error) { return "", errors.New("cwd failed") },
			func(string, bool) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
			func(string) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		)
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("CurrentForLookupWith(stale PWD) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("returns error for stale cwd when getwd succeeds", func(t *testing.T) {
		cwd := filepath.Join(t.TempDir(), "missing")
		_, err := CurrentForLookupWith(
			func() (string, error) { return cwd, nil },
			func(string, bool) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
			func(string) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
		)
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("CurrentForLookupWith(stale cwd) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})
}

func TestCurrentForLookup(t *testing.T) {
	root := isolatedTempDir(t)
	resolvedRoot, err := realPath(root)
	if err != nil {
		t.Fatalf("realPath(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()

	if err := os.Chdir(root); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	info, err := CurrentForLookup()
	if err != nil {
		t.Fatalf("CurrentForLookup(): %v", err)
	}
	if info.WorkspaceRoot != resolvedRoot || info.InvocationCWD != resolvedRoot || info.IsGitRepo {
		t.Fatalf("CurrentForLookup() = %+v", info)
	}
}

func TestResolveShimFailures(t *testing.T) {
	origAbs := filepathAbs
	origEval := filepathEvalSymlinks
	origRel := filepathRel
	origGitRevParseOutput := gitRevParseOutput
	origGitCommandTimeout := gitCommandTimeout
	origGitCommonDirFn := gitCommonDirFn
	t.Cleanup(func() {
		filepathAbs = origAbs
		filepathEvalSymlinks = origEval
		filepathRel = origRel
		gitRevParseOutput = origGitRevParseOutput
		gitCommandTimeout = origGitCommandTimeout
		gitCommonDirFn = origGitCommonDirFn
	})

	filepathAbs = func(string) (string, error) { return "", errors.New("abs fail") }
	if _, err := Resolve("ignored", true); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("Resolve(abs fail) code = %q", errs.Code(err))
	}

	filepathAbs = origAbs
	filepathEvalSymlinks = func(string) (string, error) { return "", errors.New("eval fail") }
	if _, err := Resolve("ignored", true); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("Resolve(eval fail) code = %q", errs.Code(err))
	}

	filepathEvalSymlinks = origEval
	filepathRel = func(string, string) (string, error) { return "", errors.New("rel fail") }
	root := isolatedTempDir(t)
	info, err := Resolve(root, true)
	if err != nil {
		t.Fatalf("Resolve(rel fail): %v", err)
	}
	if info.RelativeCWD != "" {
		t.Fatalf("RelativeCWD = %q, want empty", info.RelativeCWD)
	}

	info, err = ResolveWith(root, true, realPath, GitRoot, filepathRel)
	if err != nil {
		t.Fatalf("ResolveWith(rel fail): %v", err)
	}
	if info.RelativeCWD != "" {
		t.Fatalf("ResolveWith(rel fail) RelativeCWD = %q, want empty", info.RelativeCWD)
	}

	filepathRel = origRel
	info, err = ResolveInitWith(root, realPath, func(string) (string, error) { return "", errors.New("not git") })
	if err != nil {
		t.Fatalf("ResolveInitWith(): %v", err)
	}
	if info.WorkspaceRoot == "" || info.InvocationCWD == "" || info.IsGitRepo {
		t.Fatalf("ResolveInitWith() = %+v", info)
	}
	if _, err := ResolveInitWith(root, func(string) (string, error) {
		return "", errs.Wrap(errs.CodeInternal, "first realpath", errors.New("boom"))
	}, GitRoot); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ResolveInitWith(first realpath fail) code = %q", errs.Code(err))
	}

	secondPathErr := errs.Wrap(errs.CodeInternal, "second realpath", errors.New("boom"))
	calls := 0
	if _, err := ResolveWith(root, true, func(path string) (string, error) {
		calls++
		if calls == 2 {
			return "", secondPathErr
		}
		return realPath(path)
	}, func(string) (string, error) {
		return root, nil
	}, filepathRel); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ResolveWith(second realpath fail) code = %q", errs.Code(err))
	}
	calls = 0
	if _, err := ResolveInitWith(root, func(path string) (string, error) {
		calls++
		if calls == 2 {
			return "", secondPathErr
		}
		return realPath(path)
	}, func(string) (string, error) {
		return root, nil
	}); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ResolveInitWith(second realpath fail) code = %q", errs.Code(err))
	}

	missing, err := realPath(filepath.Join(isolatedTempDir(t), "missing"))
	if err != nil {
		t.Fatalf("realPath(missing): %v", err)
	}
	if !filepath.IsAbs(missing) {
		t.Fatalf("realPath(missing) = %q, want absolute path", missing)
	}
}

func TestGitRevParseTimeout(t *testing.T) {
	origGitRevParseOutput := gitRevParseOutput
	origGitCommandTimeout := gitCommandTimeout
	origGitCommonDirFn := gitCommonDirFn
	t.Cleanup(func() {
		gitRevParseOutput = origGitRevParseOutput
		gitCommandTimeout = origGitCommandTimeout
		gitCommonDirFn = origGitCommonDirFn
	})

	gitCommandTimeout = 10 * time.Millisecond
	gitRevParseOutput = func(ctx context.Context, cwd string, args ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	if _, err := GitRoot(isolatedTempDir(t)); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("GitRoot(timeout) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
	if _, err := GitCommonDir(isolatedTempDir(t)); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("GitCommonDir(timeout) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
	if _, err := Resolve(isolatedTempDir(t), false); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("Resolve(timeout) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
	if _, err := Resolve(isolatedTempDir(t), true); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("Resolve(timeout,allowOutsideGit) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
	if _, err := ResolveInit(isolatedTempDir(t)); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("ResolveInit(timeout) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
	if _, err := CurrentForLookupWith(
		func() (string, error) { return isolatedTempDir(t), nil },
		Resolve,
		ResolveInit,
	); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("CurrentForLookupWith(timeout) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
}

func TestResolvePropagatesGitCommonDirTimeout(t *testing.T) {
	origGitCommonDirFn := gitCommonDirFn
	t.Cleanup(func() {
		gitCommonDirFn = origGitCommonDirFn
	})

	root := isolatedTempDir(t)
	gitCommonDirFn = func(string) (string, error) {
		return "", errs.Wrap(errs.CodeGitTimeout, "resolve git common dir", context.DeadlineExceeded)
	}

	if _, err := ResolveWith(root, true, realPath, func(string) (string, error) { return root, nil }, filepathRel); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("ResolveWith(common-dir timeout) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
	if _, err := ResolveInitWith(root, realPath, func(string) (string, error) { return root, nil }); errs.Code(err) != errs.CodeGitTimeout {
		t.Fatalf("ResolveInitWith(common-dir timeout) code = %q, want %q", errs.Code(err), errs.CodeGitTimeout)
	}
}

func TestResolveLoopErrors(t *testing.T) {
	root := isolatedTempDir(t)
	loopA := filepath.Join(root, "loop-a")
	loopB := filepath.Join(root, "loop-b")
	if err := os.Symlink(loopB, loopA); err != nil {
		t.Fatalf("Symlink(loopA): %v", err)
	}
	if err := os.Symlink(loopA, loopB); err != nil {
		t.Fatalf("Symlink(loopB): %v", err)
	}

	if _, err := Resolve(loopA, true); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("Resolve(loop) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
	if _, err := ResolveInit(loopA); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ResolveInit(loop) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
	if _, err := CurrentForLookupWith(
		func() (string, error) { return loopA, nil },
		Resolve,
		ResolveInit,
	); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("CurrentForLookupWith(loop) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
