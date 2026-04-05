package orxtr

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpContainsGroupedCommands(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	code := app.Run(context.TODO(), []string{"help"})
	if code != 0 {
		t.Fatalf("Run(help) code = %d, want 0", code)
	}
	text := stdout.String()
	for _, section := range []string{"Commands:", "Deprecated:"} {
		if !strings.Contains(text, section) {
			t.Fatalf("help output missing section %q:\n%s", section, text)
		}
	}
	for _, cmd := range []string{"cancel", "doctor", "notify", "config", "init", "sync-native", "mission", "hook", "completion", "reference", "version"} {
		if !strings.Contains(text, cmd) {
			t.Fatalf("help output missing command %q:\n%s", cmd, text)
		}
	}
	for _, removed := range []string{"\n  ask", "\n  continue", "\n  attach", "\n  status", "\n  runs", "\n  show", "\n  threads"} {
		if strings.Contains(text, removed) {
			t.Fatalf("help output still advertises retired command %q:\n%s", removed, text)
		}
	}
	if !strings.Contains(text, "--non-interactive") || !strings.Contains(text, "before or after the subcommand") {
		t.Fatalf("help output missing non-interactive hint:\n%s", text)
	}
	if !strings.Contains(text, "orxtr <command> --help") {
		t.Fatalf("help output missing per-command hint:\n%s", text)
	}
	if !strings.Contains(text, referenceHelpHint) {
		t.Fatalf("help output missing reference hint:\n%s", text)
	}
}

func TestPerCommandHelpIsAvailable(t *testing.T) {
	for _, cmd := range []string{"cancel", "doctor", "notify", "notify test", "config", "config show", "config edit", "config where", "version", "completion", "reference", "mission", "mission init", "mission validate", "mission start", "mission status", "mission show", "mission report", "mission continue", "mission approve", "mission reject", "mission skip", "mission abort", "mission stop", "mission promote", "mission discard", "mission list", "mission artifacts", "mission artifact"} {
		t.Run(cmd, func(t *testing.T) {
			help, ok := commandHelps[cmd]
			if !ok {
				t.Fatalf("no help entry for command %q", cmd)
			}
			if help.Usage == "" || help.Desc == "" {
				t.Fatalf("help entry for %q has empty usage or desc", cmd)
			}
			if len(help.Examples) == 0 {
				t.Fatalf("help entry for %q has no examples", cmd)
			}
		})
	}
}

func TestRetiredCommandsNoLongerHavePublicHelpEntries(t *testing.T) {
	for _, cmd := range []string{"ask", "continue", "attach", "status", "runs", "show", "threads"} {
		if _, ok := commandHelps[cmd]; ok {
			t.Fatalf("retired command %q still has a public help entry", cmd)
		}
	}
}

func TestMissionHelpMentionsRoutingAndRecoverySurfaces(t *testing.T) {
	if !strings.Contains(commandHelps["mission validate"].Desc, "on_insufficient / on_budget_exhausted") {
		t.Fatalf("mission validate help = %q", commandHelps["mission validate"].Desc)
	}
	if !strings.Contains(commandHelps["mission status"].Desc, "read-recovery") {
		t.Fatalf("mission status help = %q", commandHelps["mission status"].Desc)
	}
	if !strings.Contains(commandHelps["mission show"].Desc, "provider verdicts") || !strings.Contains(commandHelps["mission show"].Desc, "routing outcomes") {
		t.Fatalf("mission show help = %q", commandHelps["mission show"].Desc)
	}
	if !strings.Contains(commandHelps["mission report"].Desc, "workspace-local report") || !strings.Contains(commandHelps["mission report"].Desc, "best-effort") {
		t.Fatalf("mission report help = %q", commandHelps["mission report"].Desc)
	}
	foundDetail := false
	for _, example := range commandHelps["mission promote"].Examples {
		if strings.Contains(example, "--detail") {
			foundDetail = true
			break
		}
	}
	if !foundDetail {
		t.Fatalf("mission promote help examples = %#v", commandHelps["mission promote"].Examples)
	}
	if !strings.Contains(commandHelps["reference"].Desc, "embedded operational reference") {
		t.Fatalf("reference help = %q", commandHelps["reference"].Desc)
	}
}

func TestFlagDescriptionsNotEmpty(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)
	fs := app.newFlagSet("test-flags")
	fs.String("json", "", "Output as JSON")
	usage := &bytes.Buffer{}
	fs.SetOutput(usage)
	fs.PrintDefaults()
	text := usage.String()
	if !strings.Contains(text, "Output as JSON") {
		t.Fatalf("flag description not rendered: %q", text)
	}
}

func TestHelpUsesConfiguredColorMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\ncolor = \"always\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{"help"}); code != 0 {
		t.Fatalf("Run(help) code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "\033[") {
		t.Fatalf("help output missing ANSI styling despite ui.color=always: %q", stdout.String())
	}
}
