package orxtr

import (
	"context"
	"fmt"
	"strings"
)

const (
	defaultNotifyTestKind    = "test"
	defaultNotifyTestTitle   = "orxtr: test notification"
	defaultNotifyTestMessage = "This is a test notification from orxtr."
)

func (a *App) runNotify(ctx context.Context, args []string) int {
	fs := a.newFlagSet("notify")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	args = fs.Args()
	if len(args) == 0 {
		a.printCommandHelp("notify", fs)
		return 40
	}
	switch args[0] {
	case "test":
		return a.runNotifyTest(ctx, args[1:])
	default:
		return a.renderError(Wrap(CodeConfigInvalid, "unsupported notify subcommand", nil))
	}
}

func (a *App) runNotifyTest(ctx context.Context, args []string) int {
	fs := a.newFlagSet("notify test")
	kind := defaultNotifyTestKind
	title := defaultNotifyTestTitle
	message := defaultNotifyTestMessage
	fs.StringVar(&kind, "kind", kind, "Notification kind (action_required, completed, failed, info, test)")
	fs.StringVar(&title, "title", title, "Notification title")
	fs.StringVar(&message, "message", message, "Notification message")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "notify test does not accept positional arguments", nil))
	}
	if !validNotifyTestKind(kind) {
		return a.renderError(Wrap(CodeConfigInvalid, "notify test --kind must be action_required, completed, failed, info, or test", nil))
	}

	workspaceRoot, err := currentConfigWorkspaceRoot()
	if err != nil {
		return a.renderError(err)
	}
	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		return a.renderError(err)
	}
	command := strings.TrimSpace(cfg.UI.NotifyCommand)
	if command == "" {
		return a.renderError(missingNotifyCommandError(workspaceRoot))
	}

	workdir := workspaceRoot
	if strings.TrimSpace(workdir) == "" {
		workdir, err = currentWorkingDir()
		if err != nil {
			return a.renderError(err)
		}
	}
	plan := &detachedNotificationPlan{
		Kind:    kind,
		Title:   title,
		Message: message,
	}
	env := append(append([]string(nil), notificationBaseEnv(plan)...), "ORXTR_NOTIFY_TEST=1")
	if err := executeNotificationCommand(ctx, notificationCommandRequest{
		Command: command,
		Dir:     workdir,
		Env:     env,
		Context: "notification command",
	}); err != nil {
		return a.renderError(err)
	}
	if _, err := fmt.Fprintln(a.stdout, "notification command executed"); err != nil {
		return a.renderError(err)
	}
	return 0
}

func validNotifyTestKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "action_required", "completed", "failed", "info", "test":
		return true
	default:
		return false
	}
}

func missingNotifyCommandError(workspaceRoot string) error {
	if strings.TrimSpace(workspaceRoot) != "" {
		return Wrap(CodeConfigInvalid, "ui.notify_command is not set; configure one with `orxtr config edit ui --layer local --notify-command './scripts/notify-macos.sh'` or point it at another adapter script", nil)
	}
	return Wrap(CodeConfigInvalid, "ui.notify_command is not set; configure one with `orxtr config edit ui --layer global --notify-command '/absolute/path/to/notify-macos.sh'` or point it at another adapter script", nil)
}

func currentWorkingDir() (string, error) {
	cwd, err := osGetwd()
	if err != nil {
		return "", Wrap(CodeInternal, "resolve current directory", err)
	}
	return cwd, nil
}
