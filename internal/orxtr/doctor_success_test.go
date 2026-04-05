package orxtr

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
)

func TestRunDoctorSucceedsWithFakeProviders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	binDir := t.TempDir()
	codexPath := writeFakeCodexScript(t, binDir)
	claudePath := writeFakeClaudeScript(t, binDir)
	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(stateRoot): %v", err)
	}
	config := strings.Join([]string{
		`default_provider = "codex"`,
		``,
		`[providers.codex]`,
		`command = "` + codexPath + `"`,
		`approval = "never"`,
		`sandbox_inspect = "read-only"`,
		`sandbox_mutate = "workspace-write"`,
		``,
		`[providers.claude]`,
		`command = "` + claudePath + `"`,
		`permission_inspect = "dontAsk"`,
		`permission_mutate = "dontAsk"`,
		`allowed_tools_inspect = ["Read", "Grep", "Glob"]`,
		``,
		`[providers.copilot]`,
		`command = "definitely-not-a-real-copilot-binary"`,
		``,
	}, "\n")
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runDoctor(context.Background(), nil); code != 0 {
		t.Fatalf("runDoctor() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"✔ codex:",
		"required codex capabilities are available",
		"✔ claude:",
		"required claude capabilities are available",
		"✔ git binary",
		"✖ git workspace",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("doctor output missing %q:\n%s", needle, text)
		}
	}
	for _, unwanted := range []string{"✔ codex binary", "✔ codex provider", "✔ claude binary", "✔ claude provider"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("doctor output should collapse %q:\n%s", unwanted, text)
		}
	}
}

func TestRunDoctorReportsEvaluatorProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	binDir := t.TempDir()
	codexPath := writeFakeCodexScript(t, binDir)
	claudePath := writeFakeClaudeScript(t, binDir)
	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(stateRoot): %v", err)
	}
	config := strings.Join([]string{
		`default_provider = "codex"`,
		``,
		`[providers.codex]`,
		`command = "` + codexPath + `"`,
		`approval = "never"`,
		`sandbox_inspect = "read-only"`,
		`sandbox_mutate = "workspace-write"`,
		``,
		`[providers.claude]`,
		`command = "` + claudePath + `"`,
		`permission_inspect = "dontAsk"`,
		`permission_mutate = "dontAsk"`,
		`allowed_tools_inspect = ["Read", "Grep", "Glob"]`,
		``,
		`[providers.copilot]`,
		`command = "definitely-not-a-real-copilot-binary"`,
		``,
		`[evaluator]`,
		`enabled = true`,
		`provider = "claude"`,
		`model = "claude-opus"`,
		`[evaluator.gate_triage]`,
		`enabled = true`,
		``,
	}, "\n")
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runDoctor(context.Background(), nil); code != 0 {
		t.Fatalf("runDoctor() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"✔ evaluator provider",
		"enabled via claude provider login (model override: claude-opus)",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("doctor output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunDoctorExplainsNativeInstructionsInTextOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.md"), []byte("# native\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(AGENTS.md): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	binDir := t.TempDir()
	codexPath := writeFakeCodexScript(t, binDir)
	claudePath := writeFakeClaudeScript(t, binDir)
	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(stateRoot): %v", err)
	}
	config := strings.Join([]string{
		`default_provider = "codex"`,
		``,
		`[providers.codex]`,
		`command = "` + codexPath + `"`,
		`approval = "never"`,
		`sandbox_inspect = "read-only"`,
		`sandbox_mutate = "workspace-write"`,
		``,
		`[providers.claude]`,
		`command = "` + claudePath + `"`,
		`permission_inspect = "dontAsk"`,
		`permission_mutate = "dontAsk"`,
		`allowed_tools_inspect = ["Read", "Grep", "Glob"]`,
		``,
		`[providers.copilot]`,
		`command = "definitely-not-a-real-copilot-binary"`,
		``,
	}, "\n")
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runDoctor(context.Background(), nil); code != 0 {
		t.Fatalf("runDoctor() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"provider-native files detected outside orxtr sync; they may override orxtr-managed instructions:",
		filepath.Join(workspaceRoot, "AGENTS.md"),
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("doctor output missing %q:\n%s", needle, text)
		}
	}
}

func TestDoctorZshHookChecksWarnWhenHookIsMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ORXTR_STATE_ROOT", filepath.Join(t.TempDir(), "state"))

	checks := doctorZshHookChecks("darwin")
	if len(checks) != 1 {
		t.Fatalf("doctorZshHookChecks() len = %d, want 1 (%+v)", len(checks), checks)
	}
	check := checks[0]
	if check.Name != "zsh hook" || !check.OK || !check.Warning {
		t.Fatalf("doctorZshHookChecks() = %+v, want warning-only zsh hook check", check)
	}
	if !strings.Contains(check.Detail, "not installed") || !strings.Contains(check.Detail, "orxtr hook install zsh") {
		t.Fatalf("doctorZshHookChecks().Detail = %q", check.Detail)
	}
}

func TestDoctorZshHookChecksWarnWhenHookPointsToDifferentExecutable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Setenv("ORXTR_STATE_ROOT", stateRoot)

	if err := os.MkdirAll(filepath.Join(stateRoot, "hooks"), 0o700); err != nil {
		t.Fatalf("MkdirAll(hooks): %v", err)
	}
	currentExe := writeTestExecutable(t, t.TempDir(), "orxtr-current", "#!/bin/sh\nexit 0\n")
	oldExe := writeTestExecutable(t, t.TempDir(), "orxtr-old", "#!/bin/sh\nexit 0\n")
	scriptPath := hookpkg.ZshHookScriptPath(stateRoot)
	if err := os.WriteFile(scriptPath, []byte(hookpkg.RenderZshHook(oldExe)), 0o600); err != nil {
		t.Fatalf("WriteFile(script): %v", err)
	}
	zshrc := filepath.Join(os.Getenv("HOME"), ".zshrc")
	if err := os.WriteFile(zshrc, []byte(hookpkg.ZshHookSourceLine(scriptPath)+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(.zshrc): %v", err)
	}

	origExecutable := osExecutable
	defer func() { osExecutable = origExecutable }()
	osExecutable = func() (string, error) { return currentExe, nil }

	checks := doctorZshHookChecks("darwin")
	if len(checks) != 2 {
		t.Fatalf("doctorZshHookChecks() len = %d, want 2 (%+v)", len(checks), checks)
	}
	if checks[0].Name != "zsh hook" || !checks[0].OK || !checks[0].Warning {
		t.Fatalf("hook check = %+v, want warning-only zsh hook check", checks[0])
	}
	if !strings.Contains(checks[0].Detail, oldExe) || !strings.Contains(checks[0].Detail, currentExe) {
		t.Fatalf("hook check detail = %q", checks[0].Detail)
	}
	if checks[1].Name != "zsh hook shell config" || !checks[1].OK || checks[1].Warning {
		t.Fatalf("shell config check = %+v, want success", checks[1])
	}
	if !strings.Contains(checks[1].Detail, zshrc) || !strings.Contains(checks[1].Detail, scriptPath) {
		t.Fatalf("shell config detail = %q", checks[1].Detail)
	}
}
