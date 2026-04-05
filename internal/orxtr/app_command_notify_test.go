package orxtr

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNotifyTestExecutesConfiguredCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := setupNotifyTestWorkspace(t, "[ui]\nnotify_level = \"required\"\nnotify_command = \"echo notify\"\n")
	chdirForTest(t, workspaceRoot)

	envPath := filepath.Join(t.TempDir(), "notify.env")
	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "env > '"+envPath+"'")
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	code := app.Run(context.Background(), []string{"notify", "test"})
	if code != 0 {
		t.Fatalf("Run(notify test) code = %d, want 0, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "notification command executed") {
		t.Fatalf("stdout = %q", stdout.String())
	}

	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	envText := string(envData)
	for _, needle := range []string{
		"ORXTR_NOTIFY_KIND=test",
		"ORXTR_NOTIFY_TITLE=orxtr: test notification",
		"ORXTR_NOTIFY_MESSAGE=This is a test notification from orxtr.",
		"ORXTR_NOTIFY_TEST=1",
	} {
		if !strings.Contains(envText, needle) {
			t.Fatalf("notification env missing %q:\n%s", needle, envText)
		}
	}
	if strings.Contains(envText, "ORXTR_RUN_ID=") || strings.Contains(envText, "ORXTR_MISSION_RUN_ID=") {
		t.Fatalf("notify test env unexpectedly includes run or mission identifiers:\n%s", envText)
	}
}

func TestNotifyTestRequiresNotifyCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := setupNotifyTestWorkspace(t, "[ui]\nnotify_level = \"required\"\n")
	chdirForTest(t, workspaceRoot)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	code := app.Run(context.Background(), []string{"notify", "test"})
	if code != 40 {
		t.Fatalf("Run(notify test) code = %d, want 40", code)
	}
	if !strings.Contains(stderr.String(), "ui.notify_command is not set") || !strings.Contains(stderr.String(), "orxtr config edit ui") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestNotifyTestUsesGlobalConfigOutsideWorkspace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Setenv("ORXTR_STATE_ROOT", stateRoot)
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(stateRoot): %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte("[ui]\nnotify_level = \"required\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(global config): %v", err)
	}
	chdirForTest(t, t.TempDir())

	envPath := filepath.Join(t.TempDir(), "notify-global.env")
	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "env > '"+envPath+"'")
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	code := app.Run(context.Background(), []string{"notify", "test", "--kind", "info"})
	if code != 0 {
		t.Fatalf("Run(notify test global config) code = %d, want 0, stderr=%q", code, stderr.String())
	}
	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	if !strings.Contains(string(envData), "ORXTR_NOTIFY_KIND=info") {
		t.Fatalf("global notify env = %q", string(envData))
	}
}

func TestNotifyTestRejectsInvalidKind(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := setupNotifyTestWorkspace(t, "[ui]\nnotify_level = \"required\"\nnotify_command = \"echo notify\"\n")
	chdirForTest(t, workspaceRoot)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	code := app.Run(context.Background(), []string{"notify", "test", "--kind", "bogus"})
	if code != 40 {
		t.Fatalf("Run(notify test --kind bogus) code = %d, want 40", code)
	}
	if !strings.Contains(stderr.String(), "notify test --kind must be action_required, completed, failed, info, or test") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestNotifyTestSurfacesCommandFailureDetail(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := setupNotifyTestWorkspace(t, "[ui]\nnotify_level = \"required\"\nnotify_command = \"echo notify\"\n")
	chdirForTest(t, workspaceRoot)

	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "echo boom >&2; exit 7")
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	code := app.Run(context.Background(), []string{"notify", "test", "--kind", "completed"})
	if code != 1 {
		t.Fatalf("Run(notify test --kind completed) code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "notification command") || !strings.Contains(stderr.String(), "exit status 7") || !strings.Contains(stderr.String(), "boom") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestNotifyTestHelpExitsZero(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	code := app.Run(context.Background(), []string{"notify", "test", "--help"})
	if code != 0 {
		t.Fatalf("Run(notify test --help) code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "orxtr notify test [flags]") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func setupNotifyTestWorkspace(t *testing.T, config string) string {
	t.Helper()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	return workspaceRoot
}

func chdirForTest(t *testing.T, dir string) {
	t.Helper()
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
}
