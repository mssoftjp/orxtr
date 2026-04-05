package orxtr

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
)

func (a *App) runHook(ctx context.Context, args []string) int {
	if len(args) == 0 && a.interactiveEnabled() {
		return a.runHookHub(ctx)
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		a.printCommandHelp("hook", flag.NewFlagSet("hook", flag.ContinueOnError))
		return 0
	}
	if len(args) != 2 {
		return a.renderError(Wrap(CodeInternal, "usage: orxtr hook <install|uninstall> zsh", nil))
	}
	if args[1] != "zsh" {
		return a.renderError(Wrap(CodeInternal, "unsupported hook shell", nil))
	}
	switch args[0] {
	case "install":
		result, err := hookManager().InstallZshHook()
		if err != nil {
			return a.renderError(err)
		}
		_, _ = fmt.Fprintln(a.stdout, result.Path)
		a.writeHookCLIStatus(result)
		return 0
	default:
		if args[0] != "uninstall" {
			return a.renderError(Wrap(CodeInternal, "usage: orxtr hook <install|uninstall> zsh", nil))
		}
		result, err := hookManager().UninstallZshHook()
		if err != nil {
			return a.renderError(err)
		}
		_, _ = fmt.Fprintln(a.stdout, result.Path)
		a.writeHookCLIStatus(result)
		return 0
	}
}

func (a *App) writeHookCLIStatus(result hookpkg.HookChangeResult) {
	if a == nil || a.stderr == nil {
		return
	}
	title, lines := hookHubResultDetail(result)
	if strings.TrimSpace(title) == "" {
		return
	}
	_, _ = fmt.Fprintln(a.stderr, title)
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		_, _ = fmt.Fprintf(a.stderr, "- %s\n", line)
	}
}

func (a *App) runHookHub(ctx context.Context) int {
	_ = ctx
	session := a.interactiveSession()
	defer closeInteractiveSession(session)
	var detailTitle string
	var detailLines []string
	for {
		choice, ok, err := session.Select(interactiveSelectPromptView{
			Label:       "Shell hook",
			Options:     hookHubOptions(),
			DetailTitle: detailTitle,
			DetailLines: detailLines,
		})
		if err != nil {
			return a.renderError(err)
		}
		if !ok || choice == "back" {
			return 0
		}
		switch choice {
		case "install":
			result, err := hookManager().InstallZshHook()
			if err != nil {
				return a.renderError(err)
			}
			detailTitle, detailLines = hookHubResultDetail(result)
		case "uninstall":
			result, err := hookManager().UninstallZshHook()
			if err != nil {
				return a.renderError(err)
			}
			detailTitle, detailLines = hookHubResultDetail(result)
		}
	}
}

func hookHubResultDetail(result hookpkg.HookChangeResult) (string, []string) {
	switch result.Status {
	case "installed":
		return "Shell hook installed", []string{
			"zsh hook script: " + result.Path,
			"reload your shell with `exec zsh` to pick up the new hook in the current terminal",
		}
	case "updated":
		return "Shell hook updated", []string{
			"zsh hook script: " + result.Path,
			"the shell integration changed; reload your shell with `exec zsh` in the current terminal",
		}
	case "already_installed":
		return "Shell hook already installed", []string{
			"zsh hook script already points at: " + result.Path,
			"no files changed",
		}
	case "removed":
		return "Shell hook removed", []string{
			"zsh hook script removed from orxtr state: " + result.Path,
			"reload your shell with `exec zsh` to remove the hook from the current terminal session",
		}
	default:
		return "Shell hook already removed", []string{
			"no orxtr-managed zsh hook was present at: " + result.Path,
			"no files changed",
		}
	}
}

func hookHubOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "Install zsh hook", Value: "install", Desc: "Create or refresh the orxtr shell integration"},
		{Label: "Uninstall zsh hook", Value: "uninstall", Desc: "Remove the orxtr shell integration from zsh"},
		{Label: "Back", Value: "back", Desc: "Go back to Config"},
	}
}

func (a *App) runInternalShellRecord(args []string) int {
	fs := flag.NewFlagSet("shell-record", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var phase, cwd, command, startedAt, endedAt, tty string
	var exitCode, shellPID int
	fs.StringVar(&phase, "phase", "", "")
	fs.StringVar(&cwd, "cwd", "", "")
	fs.StringVar(&command, "command", "", "")
	fs.StringVar(&startedAt, "started-at", "", "")
	fs.StringVar(&endedAt, "ended-at", "", "")
	fs.StringVar(&tty, "tty", "", "")
	fs.IntVar(&exitCode, "exit-code", 0, "")
	fs.IntVar(&shellPID, "shell-pid", 0, "")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	hm := hookManager()
	switch phase {
	case "preexec":
		if err := hm.RecordShellPreexec(cwd, command, startedAt, shellPID, tty); err != nil {
			return 1
		}
		return 0
	case "precmd":
		if err := hm.RecordShellPrecmd(cwd, command, startedAt, endedAt, exitCode, shellPID, tty); err != nil {
			return 1
		}
		return 0
	default:
		return 1
	}
}
