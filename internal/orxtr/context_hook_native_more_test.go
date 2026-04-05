package orxtr

import (
	"github.com/mssoftjp/orxtr/internal/rundir"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitContextHookAndNativeCoverage(t *testing.T) {
	t.Run("git output and status parsing branches", func(t *testing.T) {
		origCmd := execCommand
		defer func() { execCommand = origCmd }()

		execCommand = func(name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "exit 1")
		}
		if _, err := contextCollector().GitOutput(t.TempDir(), "status"); err == nil {
			t.Fatal("contextCollector().GitOutput() error = nil, want failure")
		}

		execCommand = func(name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "printf 'X\\n?? untracked.txt\\n M modified.txt\\nM  staged.txt\\nMM both.txt\\n'")
		}
		staged, modified, untracked, err := contextCollector().GitStatusLists(t.TempDir())
		if err != nil {
			t.Fatalf("contextCollector().GitStatusLists(): %v", err)
		}
		if len(staged) != 2 || len(modified) != 2 || len(untracked) != 1 {
			t.Fatalf("contextCollector().GitStatusLists() = %v/%v/%v", staged, modified, untracked)
		}
	})

	t.Run("capture git snapshot outside and inside repo", func(t *testing.T) {
		if snapshot, err := contextCollector().CaptureGitSnapshot(t.TempDir(), 1); err != nil || snapshot != nil {
			t.Fatalf("contextCollector().CaptureGitSnapshot(non-git) = %#v/%v, want nil", snapshot, err)
		}

		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		for _, cmd := range [][]string{
			{"git", "init", repo},
			{"git", "-C", repo, "config", "user.name", "orxtr Test"},
			{"git", "-C", repo, "config", "user.email", "orxtr@example.com"},
		} {
			if out, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %v\n%s", cmd, err, string(out))
			}
		}
		if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("one\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(tracked): %v", err)
		}
		if out, err := exec.Command("git", "-C", repo, "add", "tracked.txt").CombinedOutput(); err != nil {
			t.Fatalf("git add: %v\n%s", err, string(out))
		}
		if out, err := exec.Command("git", "-C", repo, "commit", "-m", "init").CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v\n%s", err, string(out))
		}
		if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("two\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(modified): %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(staged): %v", err)
		}
		if out, err := exec.Command("git", "-C", repo, "add", "staged.txt").CombinedOutput(); err != nil {
			t.Fatalf("git add staged: %v\n%s", err, string(out))
		}
		if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("u\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(untracked): %v", err)
		}
		snapshot, err := contextCollector().CaptureGitSnapshot(repo, 1)
		if err != nil {
			t.Fatalf("contextCollector().CaptureGitSnapshot(repo): %v", err)
		}
		if snapshot == nil || !snapshot.Dirty || len(snapshot.Modified) != 1 || len(snapshot.Staged) != 1 || len(snapshot.Untracked) != 1 {
			t.Fatalf("snapshot = %#v", snapshot)
		}
	})

	t.Run("load shell snapshot invalid json", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceDir, _, err := contextCollector().EnsureWorkspaceRuntimeDirs("ws_shell_invalid")
		if err != nil {
			t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(): %v", err)
		}
		if err := os.WriteFile(rundir.WorkspaceShellPath(workspaceDir), []byte("{bad json"), 0o600); err != nil {
			t.Fatalf("WriteFile(shell): %v", err)
		}
		if _, err := contextCollector().LoadShellSnapshot("ws_shell_invalid"); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().LoadShellSnapshot(invalid) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("install zsh hook appends only once", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		zshrc := filepath.Join(home, ".zshrc")
		if err := os.WriteFile(zshrc, []byte("export PATH=/tmp/bin"), 0o600); err != nil {
			t.Fatalf("WriteFile(.zshrc): %v", err)
		}
		result, err := hookManager().InstallZshHook()
		if err != nil {
			t.Fatalf("hookManager().InstallZshHook(): %v", err)
		}
		scriptPath := result.Path
		if _, err := hookManager().InstallZshHook(); err != nil {
			t.Fatalf("InstallZshHook(second): %v", err)
		}
		data, err := os.ReadFile(zshrc)
		if err != nil {
			t.Fatalf("ReadFile(.zshrc): %v", err)
		}
		if strings.Count(string(data), `source "`+scriptPath+`"`) != 1 {
			t.Fatalf(".zshrc = %q", string(data))
		}
	})

	t.Run("record shell preexec and precmd reuse pending fields", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		if err := hookManager().RecordShellPreexec(workspaceRoot, "go test ./...", "2026-03-17T00:00:00Z", 42, "/dev/ttys001"); err != nil {
			t.Fatalf("hookManager().RecordShellPreexec(): %v", err)
		}
		if err := hookManager().RecordShellPrecmd(workspaceRoot, "", "", "2026-03-17T00:00:05Z", 1, 0, ""); err != nil {
			t.Fatalf("hookManager().RecordShellPrecmd(): %v", err)
		}
		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		snapshot, err := contextCollector().LoadShellSnapshot(workspace.WorkspaceID)
		if err != nil {
			t.Fatalf("contextCollector().LoadShellSnapshot(): %v", err)
		}
		if snapshot == nil || snapshot.Command != "go test ./..." || snapshot.ShellPID != 42 || snapshot.TTY != "/dev/ttys001" {
			t.Fatalf("snapshot = %#v", snapshot)
		}
	})

	t.Run("build native instruction for claude and read error", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr/rules): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("# base\n\nrule\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(rule): %v", err)
		}
		result, err := hookManager().BuildNativeInstruction(store.GlobalRulesRoot(), workspaceRoot, ProviderClaude, "base", nil)
		if err != nil {
			t.Fatalf("BuildNativeInstruction(claude): %v", err)
		}
		if !strings.Contains(string(result.Content), "Claude Instructions") {
			t.Fatalf("content = %q", string(result.Content))
		}
		if err := os.MkdirAll(result.Path, 0o700); err != nil {
			t.Fatalf("MkdirAll(result.Path): %v", err)
		}
		if err := hookManager().WriteNativeInstruction(result, false); ErrorCode(err) != CodeInternal {
			t.Fatalf("hookManager().WriteNativeInstruction(read error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}
