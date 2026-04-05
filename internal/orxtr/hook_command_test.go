package orxtr

import (
	"bytes"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunHookValidatesArguments(t *testing.T) {
	app := NewApp(io.Discard, io.Discard)

	if code := app.runHook(t.Context(), nil); code != 1 {
		t.Fatalf("runHook(nil) code = %d, want 1", code)
	}
	if code := app.runHook(t.Context(), []string{"install", "fish"}); code != 1 {
		t.Fatalf("runHook(fish) code = %d, want 1", code)
	}
	if code := app.runHook(t.Context(), []string{"uninstall"}); code != 1 {
		t.Fatalf("runHook(uninstall) code = %d, want 1", code)
	}
}

func TestInstallZshHookAppendsOnceAndHandlesMissingNewline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir(): %v", err)
	}
	zshrc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(zshrc, []byte("export PATH=/tmp/bin"), 0o600); err != nil {
		t.Fatalf("WriteFile(.zshrc): %v", err)
	}

	first, err := hookManager().InstallZshHook()
	if err != nil {
		t.Fatalf("hookManager().InstallZshHook(): %v", err)
	}
	second, err := hookManager().InstallZshHook()
	if err != nil {
		t.Fatalf("hookManager().InstallZshHook() second call: %v", err)
	}
	if first.Path != second.Path {
		t.Fatalf("hook path changed: %q vs %q", first.Path, second.Path)
	}
	if second.Status != "already_installed" {
		t.Fatalf("second status = %q, want already_installed", second.Status)
	}

	zshrcData, err := os.ReadFile(zshrc)
	if err != nil {
		t.Fatalf("ReadFile(.zshrc): %v", err)
	}
	if strings.Count(string(zshrcData), `source "`+first.Path+`"`) != 1 {
		t.Fatalf(".zshrc = %q, want single source line for %s", string(zshrcData), first.Path)
	}
	if !strings.Contains(string(zshrcData), "export PATH=/tmp/bin\nsource ") {
		t.Fatalf(".zshrc = %q, want appended source on new line", string(zshrcData))
	}
}

func TestRunHookInstallZshPrintsScriptPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runHook(t.Context(), []string{"install", "zsh"}); code != 0 {
		t.Fatalf("runHook(install zsh) code = %d, want 0", code)
	}
	if got := strings.TrimSpace(stdout.String()); !strings.HasSuffix(got, "orxtr.zsh") {
		t.Fatalf("stdout = %q, want hook script path", got)
	}
	if !strings.Contains(stderr.String(), "Shell hook installed") {
		t.Fatalf("stderr = %q, want install status", stderr.String())
	}
}

func TestRunHookInstallZshPrintsAlreadyInstalledOnNoop(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := hookManager().InstallZshHook(); err != nil {
		t.Fatalf("hookManager().InstallZshHook(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runHook(t.Context(), []string{"install", "zsh"}); code != 0 {
		t.Fatalf("runHook(install zsh second) code = %d, want 0", code)
	}
	if got := strings.TrimSpace(stdout.String()); !strings.HasSuffix(got, "orxtr.zsh") {
		t.Fatalf("stdout = %q, want hook script path", got)
	}
	if !strings.Contains(stderr.String(), "Shell hook already installed") {
		t.Fatalf("stderr = %q, want already installed status", stderr.String())
	}
}

func TestRunHookUninstallZshRemovesScriptAndSourceLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	installResult, err := hookManager().InstallZshHook()
	if err != nil {
		t.Fatalf("hookManager().InstallZshHook(): %v", err)
	}
	scriptPath := installResult.Path

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runHook(t.Context(), []string{"uninstall", "zsh"}); code != 0 {
		t.Fatalf("runHook(uninstall zsh) code = %d, want 0", code)
	}
	if got := strings.TrimSpace(stdout.String()); got != scriptPath {
		t.Fatalf("stdout = %q, want %q", got, scriptPath)
	}
	if !strings.Contains(stderr.String(), "Shell hook removed") {
		t.Fatalf("stderr = %q, want removed status", stderr.String())
	}
	if FileExists(scriptPath) {
		t.Fatalf("hook script %q still exists", scriptPath)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir(): %v", err)
	}
	zshrcData, err := os.ReadFile(filepath.Join(home, ".zshrc"))
	if err != nil {
		t.Fatalf("ReadFile(.zshrc): %v", err)
	}
	if strings.Contains(string(zshrcData), `source "`+scriptPath+`"`) {
		t.Fatalf(".zshrc still references %s: %q", scriptPath, string(zshrcData))
	}
}

func TestRunHookUninstallZshPrintsAlreadyRemovedOnNoop(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runHook(t.Context(), []string{"uninstall", "zsh"}); code != 0 {
		t.Fatalf("runHook(uninstall zsh noop) code = %d, want 0", code)
	}
	if got := strings.TrimSpace(stdout.String()); !strings.HasSuffix(got, "orxtr.zsh") {
		t.Fatalf("stdout = %q, want hook script path", got)
	}
	if !strings.Contains(stderr.String(), "Shell hook already removed") {
		t.Fatalf("stderr = %q, want already removed status", stderr.String())
	}
}

func TestRunInternalShellRecordCLIUsesPendingSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	if code := app.runInternalShellRecord([]string{
		"--phase", "preexec",
		"--cwd", workspaceRoot,
		"--command", "go test ./...",
		"--started-at", "2026-03-17T00:00:00Z",
		"--shell-pid", "2345",
		"--tty", "/dev/ttys001",
	}); code != 0 {
		t.Fatalf("runInternalShellRecord(preexec) code = %d, want 0", code)
	}

	if code := app.runInternalShellRecord([]string{
		"--phase", "precmd",
		"--cwd", workspaceRoot,
		"--ended-at", "2026-03-17T00:00:05Z",
		"--exit-code", "0",
	}); code != 0 {
		t.Fatalf("runInternalShellRecord(precmd) code = %d, want 0", code)
	}

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	shell, err := contextCollector().LoadShellSnapshot(workspace.WorkspaceID)
	if err != nil {
		t.Fatalf("contextCollector().LoadShellSnapshot(): %v", err)
	}
	if shell.Command != "go test ./..." || shell.StartedAt != "2026-03-17T00:00:00Z" || shell.TTY != "/dev/ttys001" {
		t.Fatalf("shell snapshot = %+v", shell)
	}
	if FileExists(rundir.WorkspacePendingShellPath(filepath.Join(filepath.Dir(rundir.WorkspaceShellPath(filepath.Join(t.TempDir(), workspace.WorkspaceID)))))) {
		t.Fatal("pending shell snapshot should be removed")
	}
}

func TestRunInternalShellRecordRejectsInvalidPhase(t *testing.T) {
	app := NewApp(io.Discard, io.Discard)
	if code := app.runInternalShellRecord([]string{"--phase", "bogus"}); code != 1 {
		t.Fatalf("runInternalShellRecord(bogus) code = %d, want 1", code)
	}
}
