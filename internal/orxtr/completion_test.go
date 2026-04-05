package orxtr

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestCompletionGeneratesZsh(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runCompletion([]string{"zsh"}); code != 0 {
		t.Fatalf("runCompletion(zsh) code = %d, want 0", code)
	}
	text := stdout.String()
	if !strings.Contains(text, "#compdef orxtr") {
		t.Fatalf("zsh completion missing #compdef: %s", text[:100])
	}
	for _, cmd := range []string{"cancel", "doctor", "notify", "config", "init", "sync-native", "mission", "hook", "completion", "version"} {
		if !strings.Contains(text, cmd) {
			t.Fatalf("zsh completion missing command %q", cmd)
		}
	}
	for _, flag := range []string{"1:notify subcommand:(test)", "--kind=[Notification kind]:kind:(action_required completed failed info test)", "--title=[Notification title]", "--message=[Notification message]", "1:config subcommand:(show edit where)", "init validate start continue status show list stop promote discard artifacts artifact approve reject skip abort", "--template=[Mission template]", "--checkpoint-every=[Seed checkpoint review every N turns]", "--isolation=[Execution isolation mode]", "--target-branch=[Target branch for isolated execution]", "--promotion=[Integration strategy for isolated worktree missions]", "--file=[Read feedback from file]", "--delete-branch[Delete the candidate branch after discard]", "--detail[Print the latest promotion attempt detail after the summary]"} {
		if !strings.Contains(text, flag) {
			t.Fatalf("zsh completion missing flag %q", flag)
		}
	}
	if !strings.Contains(text, "1:action:(install uninstall)") {
		t.Fatalf("zsh completion missing hook uninstall subcommand: %s", text)
	}
	if !strings.Contains(text, "--layer=[Config layer]:layer:(global workspace local)") ||
		!strings.Contains(text, "--default-rule-set=[Default rule set]") ||
		!strings.Contains(text, "--allow-native-project-instructions=[Native instruction policy]:policy:(warn error ignore)") ||
		!strings.Contains(text, "--stall-timeout-seconds=[Stall timeout seconds]") ||
		!strings.Contains(text, "--retention-days=[Retention days]") ||
		!strings.Contains(text, "--evaluator-model=[Evaluator model]") ||
		!strings.Contains(text, "--evaluator-timeout-seconds=[Evaluator timeout seconds]") ||
		!strings.Contains(text, "--notify-command=[Notification command]") ||
		!strings.Contains(text, "--verbose-provider-stderr=[Verbose provider stderr]:bool:(true false)") ||
		!strings.Contains(text, "--allow-outside-git=[Workspace allow_outside_git policy]:bool:(true false)") ||
		!strings.Contains(text, "--provider-model=[Provider model]") ||
		!strings.Contains(text, "--provider-effort=[Provider effort]") {
		t.Fatalf("zsh completion missing config edit flags: %s", text)
	}
	if !strings.Contains(text, "--template=[Mission template]:template:(phased phased-test)") {
		t.Fatalf("zsh completion missing phased-test template: %s", text)
	}
	for _, providerSet := range []string{"--provider=[Provider name]:provider:(claude codex)"} {
		if !strings.Contains(text, providerSet) {
			t.Fatalf("zsh completion missing provider set %q", providerSet)
		}
	}
	for _, removed := range []string{"'ask:", "'continue:", "'attach:", "'status:", "'runs:", "'show:", "'threads:", "--dry-run", "--decisions", "--all[List runs across all workspaces]", "--active[Only show active runs]"} {
		if strings.Contains(text, removed) {
			t.Fatalf("zsh completion still advertises retired surface %q", removed)
		}
	}
}

func TestCompletionGeneratesBash(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runCompletion([]string{"bash"}); code != 0 {
		t.Fatalf("runCompletion(bash) code = %d, want 0", code)
	}
	text := stdout.String()
	if !strings.Contains(text, "complete -F _orx orxtr") {
		t.Fatalf("bash completion missing complete command: %s", text[:100])
	}
	for _, flag := range []string{"--kind", "--title", "--message", "--limit", "--template", "--goal", "--force", "--checkpoint-every", "--drift-check", "--drift-evaluator", "--isolation", "--target-branch", "--promotion", "--file", "--delete-branch", "--detail", "--default-rule-set", "--allow-native-project-instructions", "--stall-timeout-seconds", "--retention-days", "--evaluator-model", "--evaluator-timeout-seconds", "--notify-command", "--verbose-provider-stderr", "test", "show edit where", "init validate start continue status show list stop promote discard artifacts artifact approve reject skip abort"} {
		if !strings.Contains(text, flag) {
			t.Fatalf("bash completion missing flag %q", flag)
		}
	}
	if !strings.Contains(text, `compgen -W "install uninstall"`) {
		t.Fatalf("bash completion missing hook uninstall subcommand: %s", text)
	}
	for _, providerSet := range []string{`sync-native) COMPREPLY=($(compgen -W "claude codex" -- "${cur}"))`} {
		if !strings.Contains(text, providerSet) {
			t.Fatalf("bash completion missing provider routing %q", providerSet)
		}
	}
	for _, removed := range []string{"\n    ask)", "\n    continue)", "\n    attach)", "\n    status)", "\n    runs)", "\n    show)", "\n    threads)", "--dry-run", "--decisions", `COMPREPLY=($(compgen -W "--json --all --active --limit" -- "${cur}"))`} {
		if strings.Contains(text, removed) {
			t.Fatalf("bash completion still advertises retired surface %q", removed)
		}
	}
}

func TestCompletionGeneratesFish(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runCompletion([]string{"fish"}); code != 0 {
		t.Fatalf("runCompletion(fish) code = %d, want 0", code)
	}
	text := stdout.String()
	if !strings.Contains(text, "complete -c orxtr") {
		t.Fatalf("fish completion missing complete command: %s", text[:100])
	}
	for _, flag := range []string{"-l kind", "-l title", "-l message", "-l limit", "-l template", "-l goal", "-l force", "-l checkpoint-every", "-l drift-check", "-l drift-evaluator", "-l isolation", "-l target-branch", "-l promotion", "-l file", "-l delete-branch", "-l detail", "-l default-rule-set", "-l allow-native-project-instructions", "-l stall-timeout-seconds", "-l retention-days", "-l evaluator-model", "-l evaluator-timeout-seconds", "-l notify-command", "-l verbose-provider-stderr", "Test notification delivery", "Send a synthetic notification", "Inspect or edit orxtr config", "Write a phased mission scaffold", "Validate mission TOML", "Show the full phased mission view", "Resume a paused mission", "Reject the current human-approval pause", "Skip the current failed phase", "Abort the current mission", "Run the manual integration fallback for an isolated mission", "Discard a completed isolated mission"} {
		if !strings.Contains(text, flag) {
			t.Fatalf("fish completion missing flag %q", flag)
		}
	}
	if !strings.Contains(text, `complete -c orxtr -n "__fish_seen_subcommand_from hook" -xa "install uninstall"`) {
		t.Fatalf("fish completion missing hook uninstall subcommand: %s", text)
	}
	if !strings.Contains(text, `complete -c orxtr -n "__fish_seen_subcommand_from init; and string match -q 'mission' -- (commandline -opc)" -l template`) {
		t.Fatalf("fish completion missing nested mission init guard: %s", text)
	}
	if strings.Contains(text, `complete -c orxtr -n "__fish_seen_subcommand_from init" -l template`) {
		t.Fatalf("fish completion still binds mission init flags to top-level init: %s", text)
	}
	if !strings.Contains(text, `complete -c orxtr -n "__fish_seen_subcommand_from config" -a "edit" -d "Edit a config layer"`) {
		t.Fatalf("fish completion missing config edit subcommand: %s", text)
	}
	for _, providerSet := range []string{`complete -c orxtr -n "__fish_seen_subcommand_from sync-native" -l provider -xa "claude codex" -d "Provider name"`} {
		if !strings.Contains(text, providerSet) {
			t.Fatalf("fish completion missing provider routing %q", providerSet)
		}
	}
	for _, removed := range []string{
		`complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "ask" -d`,
		`complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "continue" -d`,
		`complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "attach" -d`,
		`complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "status" -d`,
		`complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "runs" -d`,
		`complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "show" -d`,
		`complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "threads" -d`,
		"-l dry-run",
		"-l decisions",
		`__fish_seen_subcommand_from runs" -l all`,
		`__fish_seen_subcommand_from runs" -l active`,
	} {
		if strings.Contains(text, removed) {
			t.Fatalf("fish completion still advertises retired surface %q", removed)
		}
	}
}

func TestCompletionUnsupportedShell(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)
	if code := app.runCompletion([]string{"powershell"}); code != 40 {
		t.Fatalf("runCompletion(powershell) code = %d, want 40", code)
	}
}

func TestCompletionNoArgs(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)
	if code := app.runCompletion(nil); code != 40 {
		t.Fatalf("runCompletion(nil) code = %d, want 40", code)
	}
}

func TestCompletionHelpExitsZero(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)
	if code := app.runCompletion([]string{"--help"}); code != 0 {
		t.Fatalf("runCompletion(--help) code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "orxtr completion <shell>") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCompletionFromMainDispatch(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	code := app.Run(context.TODO(), []string{"completion", "zsh"})
	if code != 0 {
		t.Fatalf("Run(completion zsh) code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "#compdef orxtr") {
		t.Fatal("completion via dispatch did not produce zsh output")
	}
}
