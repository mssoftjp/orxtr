package orxtr

import (
	"context"
	"fmt"
	"os"
	"strings"

	attachpkg "github.com/mssoftjp/orxtr/internal/attach"
	"github.com/mssoftjp/orxtr/internal/execution"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/provider"
)

type askInteractiveAssistView struct {
	Provider interactiveSelectPromptView
	Model    interactiveSelectPromptView
	Manual   interactiveTextPromptView
	Effort   interactiveSelectPromptView
	Mode     interactiveSelectPromptView
	Prompt   interactiveTextPromptView
}

func askInteractiveView(providerName, model string) askInteractiveAssistView {
	return askInteractiveAssistView{
		Provider: interactiveSelectPromptView{Label: "Provider", Options: providerOptions()},
		Model: interactiveSelectPromptView{
			Label:   "Model",
			Options: providerModelOptions(providerName, false),
		},
		Manual: interactiveTextPromptView{
			Label:      "Model name",
			Default:    "",
			AllowEmpty: false,
		},
		Effort: interactiveSelectPromptView{
			Label:   "Effort",
			Options: providerEffortOptions(providerName, model, false),
		},
		Mode:   interactiveSelectPromptView{Label: "Mode", Options: modeOptions()},
		Prompt: interactiveTextPromptView{Label: "Task prompt", Default: "", AllowEmpty: false},
	}
}

func askInteractiveSummary(providerName, model, effort, mode string) (string, []string) {
	lines := []string{
		"Run a one-off task outside the phased mission workflow.",
	}
	switch {
	case strings.TrimSpace(providerName) == "":
		lines = append(lines,
			"Choose the provider for this run.",
		)
	case model == "":
		lines = append(lines,
			"Provider: "+providerName,
			"Choose a model, use the provider default, or enter one manually.",
		)
	case effort == "":
		lines = append(lines,
			"Provider: "+providerName,
			"Model: "+displayProviderSettingValue(model, "provider default"),
			"Choose the reasoning effort for this run.",
		)
	case strings.TrimSpace(mode) == "":
		lines = append(lines,
			"Provider: "+providerName,
			"Model: "+displayProviderSettingValue(model, "provider default"),
			"Effort: "+displayProviderSettingValue(effort, "provider default"),
			"Choose whether this run should inspect or mutate the workspace.",
		)
	default:
		lines = append(lines,
			"Provider: "+providerName,
			"Model: "+displayProviderSettingValue(model, "provider default"),
			"Effort: "+displayProviderSettingValue(effort, "provider default"),
			"Mode: "+mode,
			"Describe the task you want orxtr to run.",
		)
	}
	return "Legacy run", lines
}

func (a *App) runAsk(ctx context.Context, args []string) int {
	fs := a.newFlagSet("ask")
	var providerName, mode, ruleSet, filePath, contextMode, model, effort, missionPath string
	var jsonOut, detach, dryRun bool
	allowOutside := optionalBoolFlag{}
	autoContinue := optionalBoolFlag{}
	var maxAutoContinue int
	rules := stringListFlag{}
	fs.StringVar(&providerName, "provider", "", "Provider to use (codex, claude, copilot)")
	fs.StringVar(&mode, "mode", "", "Execution mode (inspect, mutate)")
	fs.StringVar(&ruleSet, "rule-set", "", "Rule set name")
	fs.Var(&rules, "rule", "Additional rule file (repeatable)")
	fs.StringVar(&filePath, "file", "", "Read prompt from file path")
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&detach, "detach", false, "Run in background (detached)")
	fs.BoolVar(&dryRun, "dry-run", false, "Preview the resolved config and compiled prompt without invoking the provider")
	fs.StringVar(&contextMode, "context", "", "Context mode (auto, minimal, none)")
	fs.Var(&allowOutside, "allow-outside-git", "Allow running outside a git repository")
	fs.Var(&autoContinue, "auto-continue", "Automatically continue completed needs_input/retryable runs")
	fs.IntVar(&maxAutoContinue, "max-auto-continue", 0, "Max auto-continue attempts (0 = unlimited)")
	fs.StringVar(&model, "model", "", "Override the provider model")
	fs.StringVar(&effort, "effort", "", "Override the provider effort")
	fs.StringVar(&missionPath, "mission", "", "Path to mission TOML file")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	interactivePrompt := ""
	if filePath == "" && len(fs.Args()) == 0 && a.interactiveEnabled() && !jsonOut {
		session := a.interactiveSession()
		defer closeInteractiveSession(session)
		for {
			view := askInteractiveView(providerName, model)
			title, lines := askInteractiveSummary(providerName, model, effort, mode)
			session.Summary(title, lines)
			if strings.TrimSpace(providerName) == "" {
				value, ok, err := session.Select(view.Provider)
				if err != nil {
					return a.renderError(err)
				}
				if !ok {
					return 0
				}
				providerName = value
				view = askInteractiveView(providerName, model)
			}
			if model == "" {
				modelView := view.Model
				modelView.AllowBack = strings.TrimSpace(providerName) != ""
				value, ok, err := session.Select(modelView)
				if err != nil {
					return a.renderError(err)
				}
				if !ok {
					return 0
				}
				if value == interactiveBackValue {
					providerName = ""
					continue
				}
				switch value {
				case providerSettingUseDefault:
					model = providerSettingUseDefault
				case providerSettingManual:
					manualView := view.Manual
					manualView.Default = ""
					manualValue, manualOK, manualErr := session.Text(manualView)
					if manualErr != nil {
						return a.renderError(manualErr)
					}
					if !manualOK {
						continue
					}
					model = manualValue
				default:
					model = value
				}
			}
			if effort == "" {
				effortView := view.Effort
				effortView.AllowBack = true
				value, ok, err := session.Select(effortView)
				if err != nil {
					return a.renderError(err)
				}
				if !ok {
					return 0
				}
				if value == interactiveBackValue {
					model = ""
					continue
				}
				effort = value
			}
			if strings.TrimSpace(mode) == "" {
				modeView := view.Mode
				modeView.AllowBack = true
				value, ok, err := session.Select(modeView)
				if err != nil {
					return a.renderError(err)
				}
				if !ok {
					return 0
				}
				if value == interactiveBackValue {
					mode = ""
					effort = ""
					continue
				}
				mode = value
			}
			value, ok, err := session.Text(view.Prompt)
			if err != nil {
				return a.renderError(err)
			}
			if !ok {
				mode = ""
				continue
			}
			interactivePrompt = value
			break
		}
	}
	if model == providerSettingUseDefault {
		model = ""
	}
	if effort == providerSettingUseDefault {
		effort = ""
	}
	promptArgs := fs.Args()
	if interactivePrompt != "" {
		promptArgs = []string{interactivePrompt}
	}
	prompt, err := execution.ResolvePrompt(filePath, promptArgs, promptDeps())
	if err != nil {
		return a.renderError(err)
	}
	if err := validateAskMissionPath(missionPath); err != nil {
		return a.renderError(err)
	}
	if strings.TrimSpace(mode) == "" && a.interactiveEnabled() && !jsonOut {
		session := a.interactiveSession()
		defer closeInteractiveSession(session)
		value, ok, err := session.Select(interactiveSelectPromptView{Label: "Mode", Options: modeOptions()})
		if err != nil {
			return a.renderError(err)
		}
		if !ok {
			return 0
		}
		mode = value
	}
	if strings.TrimSpace(mode) == "" {
		return a.renderError(Wrap(CodeConfigInvalid, "ask requires --mode when not using interactive mode selection", nil))
	}
	if dryRun {
		if detach {
			return a.renderError(Wrap(CodeConfigInvalid, "--dry-run cannot be combined with --detach", nil))
		}
		preview, err := a.previewAsk(ctx, prepareOptions{
			Prompt:          prompt,
			ProviderName:    providerName,
			Mode:            mode,
			RuleSet:         ruleSet,
			Rules:           []string(rules),
			ContextMode:     contextMode,
			Model:           model,
			Effort:          effort,
			JSON:            jsonOut,
			AllowOutsideGit: allowOutside.ptr(),
			AutoContinue:    autoContinue.ptr(),
			MaxAutoContinue: maxAutoContinue,
			MissionPath:     missionPath,
		})
		if err != nil {
			return a.renderError(err)
		}
		a.renderAskPreview(preview, jsonOut)
		return 0
	}
	run, envelope, err := a.prepareAndRun(ctx, prepareOptions{
		Prompt:          prompt,
		ProviderName:    providerName,
		Mode:            mode,
		RuleSet:         ruleSet,
		Rules:           []string(rules),
		ContextMode:     contextMode,
		Model:           model,
		Effort:          effort,
		JSON:            jsonOut,
		Detach:          detach,
		AllowOutsideGit: allowOutside.ptr(),
		AutoContinue:    autoContinue.ptr(),
		MaxAutoContinue: maxAutoContinue,
		MissionPath:     missionPath,
	})
	if err != nil {
		return a.renderError(err)
	}
	if detach {
		if err := a.renderDetachedRunID(run.RunID, jsonOut); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	a.renderEnvelope(envelope, jsonOut)
	return ExitCodeForRun(run)
}

func validateAskMissionPath(missionPath string) error {
	missionPath = strings.TrimSpace(missionPath)
	if missionPath == "" {
		return nil
	}
	resolved, err := resolveMissionCLIPath(missionPath)
	if err != nil {
		return err
	}
	missionSnapshot, _, err := missionpkg.LoadAndValidate(resolved)
	if err != nil {
		return err
	}
	if len(missionSnapshot.Phases) > 0 {
		return Wrap(CodeConfigInvalid, "mission already defines [[phases]]; execute it with `orxtr mission start <mission.toml>`", nil)
	}
	return nil
}

func (a *App) runAttach(ctx context.Context, args []string) int {
	fs := a.newFlagSet("attach")
	var providerName, sessionID, mode, ruleSet, model, effort string
	var jsonOut bool
	allowOutside := optionalBoolFlag{}
	autoContinue := optionalBoolFlag{}
	var maxAutoContinue int
	fs.StringVar(&providerName, "provider", "", "Provider to use (codex, claude, copilot)")
	fs.StringVar(&sessionID, "session-id", "", "Provider session ID to import")
	fs.StringVar(&mode, "mode", "", "Execution mode (inspect, mutate)")
	fs.StringVar(&ruleSet, "rule-set", "", "Rule set name")
	fs.StringVar(&model, "model", "", "Override the provider model")
	fs.StringVar(&effort, "effort", "", "Override the provider effort")
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.Var(&allowOutside, "allow-outside-git", "Allow running outside a git repository")
	fs.Var(&autoContinue, "auto-continue", "Automatically continue completed needs_input/retryable runs")
	fs.IntVar(&maxAutoContinue, "max-auto-continue", 0, "Max auto-continue attempts (0 = unlimited)")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "attach does not accept positional arguments", nil))
	}
	if strings.TrimSpace(sessionID) == "" {
		return a.renderError(Wrap(CodeConfigInvalid, "session-id is required", nil))
	}
	if strings.TrimSpace(mode) == "" && a.interactiveEnabled() && !jsonOut {
		session := a.interactiveSession()
		defer closeInteractiveSession(session)
		value, ok, err := session.Select(interactiveSelectPromptView{Label: "Mode", Options: modeOptions()})
		if err != nil {
			return a.renderError(err)
		}
		if !ok {
			return 0
		}
		mode = value
	}
	if strings.TrimSpace(mode) == "" {
		return a.renderError(Wrap(CodeConfigInvalid, "attach requires --mode when not using interactive mode selection", nil))
	}
	run, warningLines, err := attachpkg.Prepare(ctx, attachpkg.Options{
		ProviderName:    providerName,
		SessionID:       sessionID,
		Mode:            mode,
		RuleSet:         ruleSet,
		Model:           model,
		Effort:          effort,
		AllowOutsideGit: allowOutside.ptr(),
		AutoContinue:    autoContinue.ptr(),
		MaxAutoContinue: maxAutoContinue,
	}, attachPrepareDeps(a), attachAppServerFactory(a))
	if err != nil {
		return a.renderError(err)
	}
	envelope, err := a.envelopeForRun(ctx, run)
	if err != nil {
		return a.renderError(err)
	}
	for _, line := range warningLines {
		_, _ = fmt.Fprintln(a.stderr, line)
	}
	a.renderEnvelope(envelope, jsonOut)
	return 0
}

func (a *App) runThreads(ctx context.Context, args []string) int {
	fs := a.newFlagSet("threads")
	var providerName, cwd, search, cursor string
	var jsonOut bool
	var limit int
	fs.StringVar(&providerName, "provider", "", "Provider to use")
	fs.StringVar(&cwd, "cwd", "", "Filter by working directory")
	fs.StringVar(&search, "search", "", "Search term to filter threads")
	fs.StringVar(&cursor, "cursor", "", "Pagination cursor")
	fs.IntVar(&limit, "limit", 20, "Max results to return")
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "threads does not accept positional arguments", nil))
	}
	cwd = strings.TrimSpace(cwd)
	if cwd != "" {
		resolved, err := RealPath(cwd)
		if err != nil {
			return a.renderError(err)
		}
		cwd = resolved
	}
	configRoot := ""
	if cwd != "" {
		workspace, err := ResolveInitWorkspace(cwd)
		if err == nil {
			configRoot = workspace.WorkspaceRoot
		}
	}
	cfg, err := LoadConfig(configRoot, ConfigOverrides{
		DefaultProvider: providerName,
	})
	if err != nil {
		return a.renderError(err)
	}
	providerName = execution.PickString(providerName, cfg.DefaultProvider)
	if !provider.SupportsSessions(providerName) {
		return a.renderError(Wrap(CodeProviderUnsupported, "session lookup is not supported for provider: "+providerName, nil))
	}
	if a.appServerFactory == nil {
		return a.renderError(Wrap(CodeProviderUnsupported, "app-server client is not configured", nil))
	}
	client, err := a.appServerFactory(cfg, providerName)
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = client.Close() }()

	threads, nextCursor, err := client.ListThreads(ctx, AppServerThreadListParams{
		Limit:      limit,
		CWD:        cwd,
		SearchTerm: search,
		Cursor:     cursor,
	})
	if err != nil {
		return a.renderError(err)
	}
	if jsonOut {
		if err := a.writeJSON(map[string]any{
			"provider":    providerName,
			"threads":     threads,
			"next_cursor": nextCursor,
		}); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	for _, thread := range threads {
		label := threadDisplayLabel(thread)
		_, _ = fmt.Fprintf(a.stdout, "%s %s %s %s\n", thread.ID, thread.StatusType, thread.CWD, label)
	}
	if nextCursor != "" {
		_, _ = fmt.Fprintf(a.stdout, "next_cursor: %s\n", nextCursor)
	}
	return 0
}

func (a *App) runContinue(ctx context.Context, args []string) int {
	fs := a.newFlagSet("continue")
	var ruleSet, filePath, model, effort, missionPath string
	var jsonOut, detach bool
	autoContinue := optionalBoolFlag{}
	var maxAutoContinue int
	rules := stringListFlag{}
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&detach, "detach", false, "Run in background (detached)")
	fs.StringVar(&ruleSet, "rule-set", "", "Rule set name")
	fs.Var(&rules, "rule", "Additional rule file (repeatable)")
	fs.Var(&autoContinue, "auto-continue", "Automatically continue completed needs_input/retryable runs")
	fs.IntVar(&maxAutoContinue, "max-auto-continue", 0, "Max auto-continue attempts (0 = unlimited)")
	fs.StringVar(&model, "model", "", "Override the provider model")
	fs.StringVar(&effort, "effort", "", "Override the provider effort")
	fs.StringVar(&filePath, "file", "", "Read prompt from file path")
	fs.StringVar(&missionPath, "mission", "", "Path to mission TOML file")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	runID, promptArgs := execution.SplitContinueArgs(fs.Args(), filePath)
	prompt, err := execution.ResolvePrompt(filePath, promptArgs, promptDeps())
	if err != nil {
		return a.renderError(err)
	}
	run, envelope, err := a.prepareAndRunContinue(ctx, continueOptions{
		RunID:           runID,
		Prompt:          prompt,
		RuleSet:         ruleSet,
		Rules:           []string(rules),
		Model:           model,
		Effort:          effort,
		JSON:            jsonOut,
		Detach:          detach,
		AutoContinue:    autoContinue.ptr(),
		MaxAutoContinue: maxAutoContinue,
		MissionPath:     missionPath,
	})
	if err != nil {
		return a.renderError(err)
	}
	if detach {
		if err := a.renderDetachedRunID(run.RunID, jsonOut); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	a.renderEnvelope(envelope, jsonOut)
	return ExitCodeForRun(run)
}

func promptDeps() execution.PromptDeps {
	return execution.PromptDeps{
		ReadFile: osReadFile,
		ReadPrompt: func() (string, error) {
			return execution.ReadPrompt(os.Stdin)
		},
		StdinPiped: func() bool {
			stat, err := os.Stdin.Stat()
			return err == nil && (stat.Mode()&os.ModeCharDevice) == 0
		},
	}
}
