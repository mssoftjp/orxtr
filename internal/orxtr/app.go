package orxtr

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mssoftjp/orxtr/internal/termstyle"
)

type App struct {
	stdin                     io.Reader
	stdout                    io.Writer
	stderr                    io.Writer
	style                     termstyle.Styler
	errStyle                  termstyle.Styler
	nonInteractive            bool
	interactiveSessionFactory interactiveSessionFactory
	providerFactory           func(Config, string) (Provider, error)
	appServerFactory          appServerFactory
	quotaSnapshotFetcher      func(context.Context, string) ([]QuotaSnapshot, error)
	detachRunner              func(string) error
	missionDetachRunner       func(string) error
	runChainRunner            func(context.Context, *Store, *RunRecord) (*RunRecord, error)
	runChainRunnerWithHook    func(context.Context, *Store, *RunRecord, func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error)
	missionReviewTTY          func() bool
}

func NewApp(stdout, stderr io.Writer) *App {
	return &App{
		stdin:            os.Stdin,
		stdout:           stdout,
		stderr:           stderr,
		style:            termstyle.New(stdout, "auto"),
		errStyle:         termstyle.New(stderr, "auto"),
		providerFactory:  defaultProviderFactory,
		appServerFactory: defaultAppServerFactory,
	}
}

// applyColorMode reconfigures the stylers based on the loaded config.
func (a *App) applyColorMode(colorMode string) {
	a.style = termstyle.New(a.stdout, colorMode)
	a.errStyle = termstyle.New(a.stderr, colorMode)
}

func (a *App) applyConfiguredColorMode() {
	cfg := DefaultConfig()
	workspaceRoot := ""
	if cwd, err := osGetwd(); err == nil {
		if workspace, err := ResolveInitWorkspace(cwd); err == nil {
			workspaceRoot = workspace.WorkspaceRoot
		}
	}
	if loaded, err := LoadConfig(workspaceRoot, ConfigOverrides{}); err == nil {
		cfg = loaded
	}
	a.applyColorMode(cfg.UI.Color)
}

func (a *App) Run(ctx context.Context, args []string) int {
	a.nonInteractive = false
	args = a.consumeGlobalFlags(args)
	a.applyConfiguredColorMode()
	if len(args) == 0 {
		if a.interactiveEnabled() {
			return a.runHomeHub(ctx)
		}
		a.printUsage()
		return 40
	}
	switch args[0] {
	case "-h", "--help", "help":
		a.printHelp()
		return 0
	case "-version", "--version", "version":
		return a.runVersion(args[1:])
	case "ask":
		return a.renderRetiredSingleRunCommand("ask")
	case "attach":
		return a.renderRetiredSingleRunCommand("attach")
	case "threads":
		return a.renderRetiredSingleRunCommand("threads")
	case "continue":
		return a.renderRetiredSingleRunCommand("continue")
	case "status":
		return a.renderRetiredSingleRunCommand("status")
	case "runs":
		return a.renderRetiredSingleRunCommand("runs")
	case "show":
		return a.renderRetiredSingleRunCommand("show")
	case "cancel":
		return a.runCancel(ctx, args[1:])
	case "doctor":
		return a.runDoctor(ctx, args[1:])
	case "notify":
		return a.runNotify(ctx, args[1:])
	case "config":
		return a.runConfig(ctx, args[1:])
	case "init":
		return a.runInit(ctx, args[1:])
	case "sync-native":
		return a.runSyncNative(ctx, args[1:])
	case "mission":
		return a.runMission(ctx, args[1:])
	case "hook":
		return a.runHook(ctx, args[1:])
	case "completion":
		return a.runCompletion(args[1:])
	case "reference":
		return a.runReference(ctx, args[1:])
	case "internal":
		return a.runInternal(ctx, args[1:])
	default:
		_, _ = fmt.Fprintf(a.stderr, "unknown command: %s\n", args[0])
		a.printUsage()
		return 40
	}
}

func (a *App) renderRetiredSingleRunCommand(name string) int {
	message := fmt.Sprintf("`orxtr %s` has been retired; orxtr now supports mission-only execution. Create a phased mission with `orxtr mission init`, validate it with `orxtr mission validate`, and start it with `orxtr mission start`.", strings.TrimSpace(name))
	return a.renderError(Wrap(CodeConfigInvalid, message, nil))
}

func (a *App) consumeGlobalFlags(args []string) []string {
	if len(args) == 0 {
		return args
	}
	filtered := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			filtered = append(filtered, args[i:]...)
			return filtered
		}
		if arg == "--non-interactive" {
			a.nonInteractive = true
			continue
		}
		if strings.TrimSpace(arg) == "" {
			filtered = append(filtered, arg)
			continue
		}
		filtered = append(filtered, arg)
	}
	return filtered
}
