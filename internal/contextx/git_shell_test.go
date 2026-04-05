package contextx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestCaptureGitSnapshotAndCollect(t *testing.T) {
	repo := t.TempDir()
	runGitContextx(t, repo, "init")
	runGitContextx(t, repo, "config", "user.email", "orxtr@example.com")
	runGitContextx(t, repo, "config", "user.name", "orxtr Test")

	trackedPath := filepath.Join(repo, "tracked.txt")
	if err := os.WriteFile(trackedPath, []byte("one\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(tracked): %v", err)
	}
	runGitContextx(t, repo, "add", "tracked.txt")
	runGitContextx(t, repo, "commit", "-m", "init")

	if err := os.WriteFile(trackedPath, []byte("two\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(modified): %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(staged): %v", err)
	}
	runGitContextx(t, repo, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("u\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(untracked): %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("native"), 0o600); err != nil {
		t.Fatalf("WriteFile(AGENTS.md): %v", err)
	}

	stateRoot := filepath.Join(t.TempDir(), "state")
	collector := New(Dependencies{
		FileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		RealPath:        fsutil.RealPath,
		ReadJSON:        fsutil.ReadJSON,
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		ExecCommand:     exec.Command,
		StateRoot:       func() (string, error) { return stateRoot, nil },
		EnsureDir:       fsutil.EnsureDir,
		GitRoot: func(root string) (string, error) {
			if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
				return "", err
			}
			return root, nil
		},
	})

	workspaceDir, _, err := collector.EnsureWorkspaceRuntimeDirs("ws_collect")
	if err != nil {
		t.Fatalf("EnsureWorkspaceRuntimeDirs(): %v", err)
	}
	shell := schema.ShellSnapshot{
		WorkspaceRoot: repo,
		CWD:           repo,
		Command:       "go test ./...",
		ExitCode:      0,
		StartedAt:     "2026-03-19T00:00:00Z",
		EndedAt:       "2026-03-19T00:00:01Z",
		ShellPID:      42,
		TTY:           "/dev/ttys001",
	}
	if err := fsutil.WriteJSONAtomic(rundir.WorkspaceShellPath(workspaceDir), shell, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(shell): %v", err)
	}

	snapshot, err := collector.CaptureGitSnapshot(repo, 1)
	if err != nil {
		t.Fatalf("CaptureGitSnapshot(): %v", err)
	}
	if snapshot == nil || !snapshot.Dirty || len(snapshot.Modified) != 1 || len(snapshot.Staged) != 1 || len(snapshot.Untracked) != 1 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	for _, path := range append(append([]string{}, snapshot.Modified...), append(snapshot.Staged, snapshot.Untracked...)...) {
		if snapshot.FileHashes[path] == "" {
			t.Fatalf("snapshot.FileHashes[%q] = %q, want hash", path, snapshot.FileHashes[path])
		}
	}

	ctxData, nativePaths, gitSnapshot, err := collector.Collect(schema.Config{
		Context: schema.ContextConfig{
			IncludeGit:   true,
			IncludeShell: true,
			MaxGitPaths:  5,
		},
	}, schema.WorkspaceInfo{
		WorkspaceRoot: repo,
		InvocationCWD: repo,
		RelativeCWD:   ".",
		WorkspaceID:   "ws_collect",
		IsGitRepo:     true,
	}, schema.ProviderCodex, schema.ModeInspect, "full")
	if err != nil {
		t.Fatalf("Collect(full): %v", err)
	}
	if gitSnapshot == nil || ctxData["git_context"] == nil || ctxData["shell_context"] == nil {
		t.Fatalf("context data = %#v, gitSnapshot = %#v", ctxData, gitSnapshot)
	}
	if len(nativePaths) != 1 || nativePaths[0] == "" {
		t.Fatalf("nativePaths = %v", nativePaths)
	}
}

func TestCollectAutoInspectUsesLeanContextProfile(t *testing.T) {
	repo := t.TempDir()
	runGitContextx(t, repo, "init")
	runGitContextx(t, repo, "config", "user.email", "orxtr@example.com")
	runGitContextx(t, repo, "config", "user.name", "orxtr Test")

	trackedPath := filepath.Join(repo, "tracked.txt")
	if err := os.WriteFile(trackedPath, []byte("one\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(tracked): %v", err)
	}
	runGitContextx(t, repo, "add", "tracked.txt")
	runGitContextx(t, repo, "commit", "-m", "init")
	if err := os.WriteFile(trackedPath, []byte("two\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(modified): %v", err)
	}

	stateRoot := filepath.Join(t.TempDir(), "state")
	collector := New(Dependencies{
		FileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		RealPath:        fsutil.RealPath,
		ReadJSON:        fsutil.ReadJSON,
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		ExecCommand:     exec.Command,
		StateRoot:       func() (string, error) { return stateRoot, nil },
		EnsureDir:       fsutil.EnsureDir,
		GitRoot: func(root string) (string, error) {
			if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
				return "", err
			}
			return root, nil
		},
	})

	ctxData, _, _, err := collector.Collect(schema.Config{
		Context: schema.ContextConfig{
			IncludeGit:   true,
			IncludeShell: true,
			MaxGitPaths:  5,
		},
	}, schema.WorkspaceInfo{
		WorkspaceRoot: repo,
		InvocationCWD: repo,
		RelativeCWD:   ".",
		WorkspaceID:   "ws_collect_auto_inspect",
		IsGitRepo:     true,
	}, schema.ProviderCodex, schema.ModeInspect, "auto")
	if err != nil {
		t.Fatalf("Collect(auto inspect): %v", err)
	}
	gitContext, _ := ctxData["git_context"].(map[string]any)
	if gitContext == nil {
		t.Fatalf("git_context = %#v", ctxData["git_context"])
	}
	if _, ok := gitContext["modified"]; ok {
		t.Fatalf("inspect auto profile should omit modified paths: %#v", gitContext)
	}
	if _, ok := ctxData["shell_context"]; ok {
		t.Fatalf("inspect auto profile should omit shell context: %#v", ctxData["shell_context"])
	}
	if gitContext["branch"] == "" || gitContext["dirty"] == nil {
		t.Fatalf("inspect auto profile should keep git summary: %#v", gitContext)
	}
}

func TestCollectAutoMutateKeepsRichContextProfile(t *testing.T) {
	repo := t.TempDir()
	runGitContextx(t, repo, "init")
	runGitContextx(t, repo, "config", "user.email", "orxtr@example.com")
	runGitContextx(t, repo, "config", "user.name", "orxtr Test")

	trackedPath := filepath.Join(repo, "tracked.txt")
	if err := os.WriteFile(trackedPath, []byte("one\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(tracked): %v", err)
	}
	runGitContextx(t, repo, "add", "tracked.txt")
	runGitContextx(t, repo, "commit", "-m", "init")
	if err := os.WriteFile(trackedPath, []byte("two\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(modified): %v", err)
	}

	stateRoot := filepath.Join(t.TempDir(), "state")
	collector := New(Dependencies{
		FileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		RealPath:        fsutil.RealPath,
		ReadJSON:        fsutil.ReadJSON,
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		ExecCommand:     exec.Command,
		StateRoot:       func() (string, error) { return stateRoot, nil },
		EnsureDir:       fsutil.EnsureDir,
		GitRoot: func(root string) (string, error) {
			if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
				return "", err
			}
			return root, nil
		},
	})

	workspaceDir, _, err := collector.EnsureWorkspaceRuntimeDirs("ws_collect_auto_mutate")
	if err != nil {
		t.Fatalf("EnsureWorkspaceRuntimeDirs(): %v", err)
	}
	shell := schema.ShellSnapshot{WorkspaceRoot: repo, CWD: repo, Command: "go test ./...", ExitCode: 0}
	if err := fsutil.WriteJSONAtomic(rundir.WorkspaceShellPath(workspaceDir), shell, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(shell): %v", err)
	}

	ctxData, _, _, err := collector.Collect(schema.Config{
		Context: schema.ContextConfig{
			IncludeGit:   true,
			IncludeShell: true,
			MaxGitPaths:  5,
		},
	}, schema.WorkspaceInfo{
		WorkspaceRoot: repo,
		InvocationCWD: repo,
		RelativeCWD:   ".",
		WorkspaceID:   "ws_collect_auto_mutate",
		IsGitRepo:     true,
	}, schema.ProviderCodex, schema.ModeMutate, "auto")
	if err != nil {
		t.Fatalf("Collect(auto mutate): %v", err)
	}
	gitContext, _ := ctxData["git_context"].(map[string]any)
	if gitContext == nil {
		t.Fatalf("git_context = %#v", ctxData["git_context"])
	}
	if _, ok := gitContext["modified"]; !ok {
		t.Fatalf("mutate auto profile should keep modified paths: %#v", gitContext)
	}
	if _, ok := ctxData["shell_context"]; !ok {
		t.Fatalf("mutate auto profile should keep shell context")
	}
}

func TestCaptureGitSnapshotAllowsUnbornHEAD(t *testing.T) {
	repo := t.TempDir()
	runGitContextx(t, repo, "init")
	runGitContextx(t, repo, "config", "user.email", "orxtr@example.com")
	runGitContextx(t, repo, "config", "user.name", "orxtr Test")

	if err := os.WriteFile(filepath.Join(repo, "draft.txt"), []byte("draft\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(draft): %v", err)
	}

	collector := New(Dependencies{
		FileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		RealPath:        fsutil.RealPath,
		ReadJSON:        fsutil.ReadJSON,
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		ExecCommand:     exec.Command,
		StateRoot:       func() (string, error) { return filepath.Join(t.TempDir(), "state"), nil },
		EnsureDir:       fsutil.EnsureDir,
		GitRoot: func(root string) (string, error) {
			if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
				return "", err
			}
			return root, nil
		},
	})

	snapshot, err := collector.CaptureGitSnapshot(repo, 10)
	if err != nil {
		t.Fatalf("CaptureGitSnapshot(): %v", err)
	}
	if snapshot == nil {
		t.Fatal("CaptureGitSnapshot() = nil, want snapshot")
	}
	if strings.TrimSpace(snapshot.Branch) == "" {
		t.Fatalf("snapshot.Branch = %q, want branch name", snapshot.Branch)
	}
	if snapshot.Head != "" {
		t.Fatalf("snapshot.Head = %q, want empty head for unborn branch", snapshot.Head)
	}
	if !snapshot.Dirty || len(snapshot.Untracked) != 1 || snapshot.Untracked[0] != "draft.txt" {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	if snapshot.FileHashes["draft.txt"] == "" {
		t.Fatalf("snapshot.FileHashes[draft.txt] = %q, want hash", snapshot.FileHashes["draft.txt"])
	}
}

func TestGitOutputStatusAndShellHelpers(t *testing.T) {
	t.Run("git output and status parsing", func(t *testing.T) {
		collector := New(Dependencies{
			ExecCommand: func(name string, args ...string) *exec.Cmd {
				if len(args) > 2 && args[0] == "status" && args[1] == "--porcelain" && args[2] == "--untracked-files=all" {
					return exec.Command("sh", "-c", "printf 'X\\n?? untracked.txt\\n M modified.txt\\nM  staged.txt\\nMM both.txt\\n'")
				}
				return exec.Command("sh", "-c", "exit 1")
			},
		})
		if _, err := collector.GitOutput(t.TempDir(), "status"); err == nil {
			t.Fatal("GitOutput() error = nil, want failure")
		}
		staged, modified, untracked, err := collector.GitStatusLists(t.TempDir())
		if err != nil {
			t.Fatalf("GitStatusLists(): %v", err)
		}
		if len(staged) != 2 || len(modified) != 2 || len(untracked) != 1 {
			t.Fatalf("GitStatusLists() = %v/%v/%v", staged, modified, untracked)
		}
	})

	t.Run("detect all native instruction paths", func(t *testing.T) {
		root := t.TempDir()
		for _, path := range []string{
			filepath.Join(root, "AGENTS.md"),
			filepath.Join(root, "AGENTS.override.md"),
			filepath.Join(root, "CLAUDE.md"),
			filepath.Join(root, ".claude", "CLAUDE.md"),
			filepath.Join(root, ".claude", "settings.json"),
			filepath.Join(root, ".claude", "settings.local.json"),
		} {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatalf("MkdirAll(%s): %v", path, err)
			}
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatalf("WriteFile(%s): %v", path, err)
			}
		}
		collector := New(Dependencies{
			FileExists: func(path string) bool {
				_, err := os.Stat(path)
				return err == nil
			},
			RealPath: fsutil.RealPath,
		})
		paths, err := collector.DetectAllNativeInstructionPaths(root)
		if err != nil {
			t.Fatalf("DetectAllNativeInstructionPaths(): %v", err)
		}
		if len(paths) != 6 {
			t.Fatalf("len(paths) = %d, want 6 (%v)", len(paths), paths)
		}
	})

	t.Run("shell snapshot helpers", func(t *testing.T) {
		stateRoot := filepath.Join(t.TempDir(), "state")
		collector := New(Dependencies{
			FileExists: func(path string) bool {
				_, err := os.Stat(path)
				return err == nil
			},
			ReadJSON:        fsutil.ReadJSON,
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			StateRoot:       func() (string, error) { return stateRoot, nil },
			EnsureDir:       fsutil.EnsureDir,
		})

		if shell, err := collector.LoadShellSnapshot("missing"); err != nil || shell != nil {
			t.Fatalf("LoadShellSnapshot(missing) = %#v/%v", shell, err)
		}
		workspaceDir, runsDir, err := collector.EnsureWorkspaceRuntimeDirs("ws_shell")
		if err != nil {
			t.Fatalf("EnsureWorkspaceRuntimeDirs(): %v", err)
		}
		if _, err := os.Stat(runsDir); err != nil {
			t.Fatalf("runsDir stat: %v", err)
		}
		shellPath := rundir.WorkspaceShellPath(workspaceDir)
		if err := os.WriteFile(shellPath, []byte("{bad json"), 0o600); err != nil {
			t.Fatalf("WriteFile(shell): %v", err)
		}
		if _, err := collector.LoadShellSnapshot("ws_shell"); err == nil {
			t.Fatal("LoadShellSnapshot(invalid) error = nil, want failure")
		}

		gitPath := filepath.Join(t.TempDir(), "git.json")
		if err := collector.WriteGitSnapshot(gitPath, &schema.GitSnapshot{Head: "abc"}); err != nil {
			t.Fatalf("WriteGitSnapshot(): %v", err)
		}
		if err := collector.WriteGitSnapshot(gitPath, nil); err != nil {
			t.Fatalf("WriteGitSnapshot(nil): %v", err)
		}
	})
}

func runGitContextx(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
