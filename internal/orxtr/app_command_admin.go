package orxtr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mssoftjp/orxtr/internal/buildinfo"
	"github.com/mssoftjp/orxtr/internal/execution"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

type initInteractiveDefaultsView struct {
	Provider interactiveSelectPromptView
	Model    interactiveSelectPromptView
	Manual   interactiveTextPromptView
	Effort   interactiveSelectPromptView
}

var errInteractiveCanceled = errors.New("interactive canceled")

func initInteractiveView(providerName, model string) initInteractiveDefaultsView {
	return initInteractiveDefaultsView{
		Provider: interactiveSelectPromptView{Label: "Default provider", Options: providerOptions()},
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
	}
}

func initInteractiveSummary(providerName, model, effort string) (string, []string) {
	title := "orxtr — workspace setup"
	switch {
	case strings.TrimSpace(providerName) == "":
		return title, []string{
			"Initializing .orxtr/ in this workspace.",
			"Choose the defaults orxtr uses when commands don't specify a provider.",
		}
	case model == "":
		return title, []string{"provider: " + providerName}
	case effort == "":
		return title, []string{
			"provider: " + providerName,
			"model: " + displayProviderSettingValue(model, "Provider default"),
		}
	default:
		return title, []string{
			"provider: " + providerName,
			"model: " + displayProviderSettingValue(model, "Provider default"),
			"effort: " + displayProviderSettingValue(effort, "Provider default"),
		}
	}
}

func (a *App) runVersion(args []string) int {
	fs := a.newFlagSet("version")
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "Output as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	info := buildinfo.Current()
	if jsonOut {
		if err := a.writeJSON(info); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if info.Date != "" {
		_, _ = fmt.Fprintf(a.stdout, "%s (%s, %s)\n", info.Version, info.Commit, info.Date)
		return 0
	}
	_, _ = fmt.Fprintf(a.stdout, "%s (%s)\n", info.Version, info.Commit)
	return 0
}

func (a *App) runDoctor(ctx context.Context, args []string) int {
	fs := a.newFlagSet("doctor")
	var jsonOut bool
	var deep bool
	fs.BoolVar(&jsonOut, "json", false, "Output as JSON")
	fs.BoolVar(&deep, "deep", false, "Run deep provider preflight checks when supported (may consume provider usage or premium requests)")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if !jsonOut && a.interactiveEnabled() {
		session := a.interactiveSession()
		defer closeInteractiveSession(session)
		if code, handled := a.runInteractiveDoctor(ctx, session, deep); handled {
			return code
		}
	}
	if deep && !jsonOut && !a.interactiveEnabled() {
		_, _ = fmt.Fprintln(a.stdout, "Running deep preflight checks now. This may consume provider usage or premium requests.")
	}
	report, err := a.buildDoctorReport(ctx, deep)
	if err != nil {
		return a.renderError(err)
	}
	if jsonOut {
		if err := a.writeJSON(report); err != nil {
			return a.renderError(err)
		}
		return doctorExitCode(report)
	}
	if presented, err := a.presentScreenPage(buildDoctorScreenPage(report, deep)); presented {
		if err != nil {
			return a.renderError(err)
		}
		return doctorExitCode(report)
	}
	s := a.style
	for _, check := range doctorDisplayChecks(report.Checks) {
		badge := s.StatusBadge(check.OK, check.Warning)
		name := s.Bold(check.Name)
		detail := doctorCheckDisplayDetail(check)
		if !check.OK && !check.Warning {
			detail = s.Error(detail)
		} else if check.Warning {
			detail = s.Warning(detail)
		} else {
			detail = s.Dim(detail)
		}
		_, _ = fmt.Fprintf(a.stdout, " %s %s: %s\n", badge, name, detail)
	}
	return doctorExitCode(report)
}

func (a *App) runInteractiveDoctor(ctx context.Context, session interactiveSession, deep bool) (int, bool) {
	presenter, ok := session.(interactivePagePresenter)
	if !ok {
		return 0, false
	}
	if renderer, ok := session.(interactivePageRenderer); ok {
		renderer.RenderPage(buildDoctorRunningPage(deep))
	}
	report, err := a.buildDoctorReport(ctx, deep)
	if err != nil {
		return a.renderError(err), true
	}
	presented, err := presenter.PresentPage(buildDoctorScreenPage(report, deep))
	if err != nil {
		return a.renderError(err), true
	}
	if !presented {
		return 0, false
	}
	return doctorExitCode(report), true
}

func buildDoctorScreenPage(report DoctorReport, deep bool) screenInteractivePage {
	displayChecks := doctorDisplayChecks(report.Checks)
	body := make([]string, 0, len(displayChecks))
	for _, check := range displayChecks {
		status := "OK"
		switch {
		case !check.OK && !check.Warning:
			status = "FAIL"
		case check.Warning:
			status = "WARN"
		}
		line := fmt.Sprintf("%-4s  %s: %s", status, check.Name, doctorCheckDisplayDetail(check))
		if strings.TrimSpace(check.Code) != "" {
			line += " [" + check.Code + "]"
		}
		body = append(body, line)
	}
	summary := []string{
		"Doctor run complete.",
		fmt.Sprintf("Generated at %s.", report.GeneratedAt),
	}
	if deep {
		summary = append(summary,
			"Deep preflight is enabled.",
			"It may consume provider usage or premium requests.",
		)
	}
	return screenInteractivePage{
		Title:        "Doctor",
		SummaryTitle: "Overview",
		SummaryLines: summary,
		BodyTitle:    "Checks",
		BodyLines:    body,
		FooterLines:  screenDismissFooter(true),
	}
}

func buildDoctorRunningPage(deep bool) screenInteractivePage {
	summary := []string{
		"Doctor is running.",
		"Checking provider availability now.",
	}
	if deep {
		summary = append(summary,
			"Deep preflight is enabled.",
			"It may consume provider usage or premium requests.",
		)
	}
	bodyLines := []string{
		"Running provider checks now.",
		"Results will replace this page when doctor completes.",
	}
	footerLines := []string{
		"Doctor is still running. Wait for the completed report.",
	}
	if deep {
		bodyLines = []string{
			"Running deep provider preflight checks now.",
			"This may consume provider usage or premium requests.",
		}
		footerLines = []string{
			"Deep preflight is still running. Wait for the completed report.",
		}
	}
	return screenInteractivePage{
		Title:        "Doctor",
		SummaryTitle: "Overview",
		SummaryLines: summary,
		BodyTitle:    "Checks",
		BodyLines:    bodyLines,
		FooterLines:  footerLines,
	}
}

func doctorDisplayChecks(checks []DoctorCheck) []DoctorCheck {
	display := make([]DoctorCheck, 0, len(checks))
	for i := 0; i < len(checks); i++ {
		if merged, ok := collapseDoctorSuccessChecks(checks, i); ok {
			display = append(display, merged)
			i++
			continue
		}
		display = append(display, checks[i])
	}
	return display
}

func collapseDoctorSuccessChecks(checks []DoctorCheck, idx int) (DoctorCheck, bool) {
	if idx+1 >= len(checks) {
		return DoctorCheck{}, false
	}
	left := checks[idx]
	right := checks[idx+1]
	if !left.OK || left.Warning || !right.OK || right.Warning {
		return DoctorCheck{}, false
	}
	if providerName, ok := matchedDoctorProviderSuccessPair(left.Name, right.Name); ok {
		return DoctorCheck{
			Name:   providerName,
			OK:     true,
			Detail: joinDoctorSuccessDetail(left.Detail, right.Detail),
		}, true
	}
	if left.Name == "git binary" && right.Name == "git workspace" {
		return DoctorCheck{
			Name:   "git",
			OK:     true,
			Detail: joinDoctorSuccessDetail(left.Detail, right.Detail),
		}, true
	}
	return DoctorCheck{}, false
}

func matchedDoctorProviderSuccessPair(leftName, rightName string) (string, bool) {
	if !strings.HasSuffix(leftName, " binary") {
		return "", false
	}
	providerName := strings.TrimSuffix(leftName, " binary")
	if rightName != providerName+" provider" {
		return "", false
	}
	return providerName, true
}

func joinDoctorSuccessDetail(left, right string) string {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	switch {
	case left == "":
		return right
	case right == "":
		return left
	default:
		return left + "; " + right
	}
}

func doctorCheckDisplayDetail(check DoctorCheck) string {
	detail := strings.TrimSpace(check.Detail)
	if code := strings.TrimSpace(check.Code); code != "" {
		detail = strings.TrimPrefix(detail, code+": ")
	}
	if check.Name != "native instructions" || !check.Warning || detail == "" {
		return detail
	}
	return "provider-native files detected outside orxtr sync; they may override orxtr-managed instructions: " + detail
}

func (a *App) runInit(ctx context.Context, args []string) int {
	fs := a.newFlagSet("init")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	_ = ctx
	cwd, err := osGetwd()
	if err != nil {
		return a.renderError(Wrap(CodeInternal, "resolve current directory", err))
	}
	workspace, err := ResolveInitWorkspace(cwd)
	if err != nil {
		return a.renderError(err)
	}
	orxDir := filepath.Join(workspace.WorkspaceRoot, ".orxtr")
	rulesDir := filepath.Join(orxDir, "rules")
	inputsDir := filepath.Join(orxDir, "inputs")
	if err := EnsureDir(rulesDir, 0o700); err != nil {
		return a.renderError(err)
	}
	if err := EnsureDir(inputsDir, 0o700); err != nil {
		return a.renderError(err)
	}
	files := map[string][]byte{
		filepath.Join(orxDir, "config.toml"): RenderDefaultWorkspaceConfig(),
		filepath.Join(orxDir, "local.toml"):  RenderDefaultWorkspaceLocalConfig(),
		filepath.Join(rulesDir, "base.md"):   []byte("# Workspace rules\n\nAdd repository-specific guidance here.\n"),
	}
	for path, data := range files {
		if FileExists(path) {
			continue
		}
		if err := WriteFileAtomic(path, data, 0o600); err != nil {
			return a.renderError(err)
		}
	}
	for _, path := range []string{
		".orxtr/local.toml",
		".orxtr/runtime/",
		".orxtr/provider-results/",
	} {
		if err := workspacepkg.EnsureIgnored(workspace.WorkspaceRoot, path); err != nil {
			return a.renderError(err)
		}
	}
	if a.interactiveEnabled() {
		if err := a.applyInteractiveInitDefaults(workspace.WorkspaceRoot); err != nil {
			if errors.Is(err, errInteractiveCanceled) {
				return 0
			}
			return a.renderError(err)
		}
	}
	_, _ = fmt.Fprintln(a.stdout, filepath.Join(workspace.WorkspaceRoot, ".orxtr"))
	return 0
}

func (a *App) applyInteractiveInitDefaults(workspaceRoot string) error {
	session := a.interactiveSession()
	defer closeInteractiveSession(session)
	return a.applyInteractiveInitDefaultsFromState(workspaceRoot, session, "", "", "")
}

func (a *App) applyInteractiveInitDefaultsFromState(workspaceRoot string, session interactiveSession, providerName, model, effort string) error {
	for {
		view := initInteractiveView(providerName, model)
		title, lines := initInteractiveSummary(providerName, model, effort)
		view.Provider.PageTitle = title
		view.Model.PageTitle = title
		view.Manual.PageTitle = title
		view.Effort.PageTitle = title
		session.Summary("", lines)
		if strings.TrimSpace(providerName) == "" {
			value, ok, err := session.Select(view.Provider)
			if err != nil {
				return err
			}
			if !ok {
				return errInteractiveCanceled
			}
			providerName = value
			continue
		}
		if model == "" {
			modelView := view.Model
			modelView.AllowBack = strings.TrimSpace(providerName) != ""
			value, ok, err := session.Select(modelView)
			if err != nil {
				return err
			}
			if !ok {
				return errInteractiveCanceled
			}
			if value == interactiveBackValue {
				providerName = ""
				continue
			}
			switch value {
			case providerSettingUseDefault:
				model = providerSettingUseDefault
				continue
			case providerSettingManual:
				manualView := view.Manual
				manualView.Default = ""
				manualValue, manualOK, manualErr := session.Text(manualView)
				if manualErr != nil {
					return manualErr
				}
				if !manualOK {
					continue
				}
				model = manualValue
				continue
			default:
				model = value
				continue
			}
		}
		if effort == "" {
			effortView := view.Effort
			effortView.AllowBack = true
			value, ok, err := session.Select(effortView)
			if err != nil {
				return err
			}
			if !ok {
				return errInteractiveCanceled
			}
			if value == interactiveBackValue {
				model = ""
				continue
			}
			effort = value
			continue
		}
		configPath := filepath.Join(workspaceRoot, ".orxtr", "config.toml")
		data, err := os.ReadFile(configPath)
		if err != nil {
			if !os.IsNotExist(err) {
				return Wrap(CodeInternal, "read workspace config", err)
			}
			data = RenderDefaultWorkspaceConfig()
		}
		if model == providerSettingUseDefault {
			model = ""
		}
		if effort == providerSettingUseDefault {
			effort = ""
		}
		updated, err := patchWorkspaceConfigDefaults(data, providerName, model, effort)
		if err != nil {
			return err
		}
		if err := WriteFileAtomic(configPath, updated, 0o600); err != nil {
			return Wrap(CodeInternal, "write workspace config", err)
		}
		return nil
	}
}

func patchWorkspaceConfigDefaults(data []byte, providerName, model, effort string) ([]byte, error) {
	text := string(data)
	text = setSimpleTOMLKey(text, nil, "default_provider", quoted(providerName))
	text = removeSimpleTOMLKey(text, "default_mode")
	text = setSimpleTOMLKey(text, []string{"evaluator"}, "enabled", "true")
	switch strings.TrimSpace(providerName) {
	case ProviderCodex:
		text = setSimpleTOMLKey(text, []string{"providers", ProviderCodex}, "model", quoted(model))
		text = setSimpleTOMLKey(text, []string{"providers", ProviderCodex}, "effort", quoted(effort))
	case ProviderClaude:
		text = setSimpleTOMLKey(text, []string{"providers", ProviderClaude}, "model", quoted(model))
		text = setSimpleTOMLKey(text, []string{"providers", ProviderClaude}, "effort", quoted(effort))
	case ProviderCopilot:
		text = setSimpleTOMLKey(text, []string{"providers", ProviderCopilot}, "model", quoted(model))
		text = setSimpleTOMLKey(text, []string{"providers", ProviderCopilot}, "effort", quoted(effort))
	}

	cfg, err := loadPatchedConfigPartial(text)
	if err != nil {
		return nil, err
	}
	resolved := DefaultConfig()
	mergeConfig(&resolved, cfg)
	if err := validateConfig(resolved); err != nil {
		return nil, err
	}
	return []byte(ensureTrailingNewline(text)), nil
}

func loadPatchedConfigPartial(text string) (fileConfig, error) {
	tmpDir, err := os.MkdirTemp("", "orxtr-config-patch-*")
	if err != nil {
		return fileConfig{}, Wrap(CodeInternal, "create temp dir for config validation", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	path := filepath.Join(tmpDir, "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return fileConfig{}, Wrap(CodeInternal, "write temp config", err)
	}
	return loadPartialConfig(path)
}

func (a *App) runSyncNative(ctx context.Context, args []string) int {
	fs := a.newFlagSet("sync-native")
	var providerName, ruleSet string
	var stdoutOnly, force bool
	rules := stringListFlag{}
	fs.StringVar(&providerName, "provider", "", "Provider to sync for (codex, claude)")
	fs.StringVar(&ruleSet, "rule-set", "", "Rule set name")
	fs.Var(&rules, "rule", "Additional rule file (repeatable)")
	fs.BoolVar(&stdoutOnly, "stdout", false, "Write to stdout instead of file")
	fs.BoolVar(&force, "force", false, "Overwrite existing instruction file")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	_ = ctx
	cwd, err := osGetwd()
	if err != nil {
		return a.renderError(Wrap(CodeInternal, "resolve current directory", err))
	}
	workspace, err := ResolveInitWorkspace(cwd)
	if err != nil {
		return a.renderError(err)
	}
	cfg, err := LoadConfig(workspace.WorkspaceRoot, ConfigOverrides{
		DefaultProvider: providerName,
		DefaultRuleSet:  ruleSet,
	})
	if err != nil {
		return a.renderError(err)
	}
	providerName = execution.PickString(providerName, cfg.DefaultProvider)
	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()
	hm := hookManager()
	result, err := hm.BuildNativeInstruction(store.GlobalRulesRoot(), workspace.WorkspaceRoot, providerName, execution.PickString(ruleSet, cfg.DefaultRuleSet), []string(rules))
	if err != nil {
		return a.renderError(err)
	}
	if stdoutOnly {
		_, _ = a.stdout.Write(result.Content)
		return 0
	}
	if err := hm.WriteNativeInstruction(result, force); err != nil {
		return a.renderError(err)
	}
	_, _ = fmt.Fprintln(a.stdout, result.Path)
	return 0
}

func (a *App) runInternal(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return a.renderError(Wrap(CodeInternal, "unsupported internal command", nil))
	}
	switch args[0] {
	case "supervise":
		if len(args) < 2 {
			return a.renderError(Wrap(CodeInternal, "missing run id for internal supervise", nil))
		}
		if err := supervision.SuperviseRun(ctx, args[1], supervisionRunDeps(a)); err != nil {
			return a.renderError(err)
		}
		return 0
	case "mission-supervise":
		if len(args) < 2 {
			return a.renderError(Wrap(CodeInternal, "missing mission run id for internal mission supervise", nil))
		}
		if err := a.superviseMissionRun(ctx, args[1]); err != nil {
			return a.renderError(err)
		}
		return 0
	case "shell-record":
		return a.runInternalShellRecord(args[1:])
	default:
		return a.renderError(Wrap(CodeInternal, "unsupported internal command", nil))
	}
}
