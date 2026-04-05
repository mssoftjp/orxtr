package orxtr

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const (
	configLayerGlobal    = "global"
	configLayerWorkspace = "workspace"
	configLayerLocal     = "local"
)

type configEditOptions struct {
	Layer                          string
	DefaultProvider                string
	DefaultRuleSet                 string
	ContextMode                    string
	AllowNativeProjectInstructions string
	StallTimeout                   string
	StallRecoveryGrace             string
	RunTimeout                     string
	HeartbeatInterval              string
	RetentionDays                  string
	EvaluatorProvider              string
	EvaluatorModel                 string
	EvaluatorEffort                string
	EvaluatorTimeout               string
	NotifyLevel                    string
	NotifyCommand                  string
	VerboseProviderStderr          string
	Color                          string
	ProviderModel                  string
	ProviderEffort                 string
	AllowOutsideGit                string
}

type configInteractiveSummary struct {
	Title string
	Lines []string
}

type configLocationLine struct {
	Name  string
	Path  string
	State string
}

type configLocationView struct {
	WorkspaceRoot string
	Layers        []configLocationLine
}

type resolvedConfigTextView struct {
	Locations configLocationView
	Entries   []resolvedConfigEntry
}

func (a *App) runConfig(ctx context.Context, args []string) int {
	_ = ctx
	fs := a.newFlagSet("config")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	args = fs.Args()
	if len(args) == 0 {
		if a.interactiveEnabled() {
			return a.runConfigHub(ctx)
		}
		a.printCommandHelp("config", fs)
		return 40
	}
	switch args[0] {
	case "show":
		return a.runConfigShow(args[1:])
	case "edit":
		return a.runConfigEdit(ctx, args[1:])
	case "where":
		return a.runConfigWhere(args[1:])
	default:
		return a.renderError(Wrap(CodeConfigInvalid, "unsupported config subcommand", nil))
	}
}

func (a *App) runConfigHub(ctx context.Context) int {
	if code := a.ensureInteractiveWorkspaceInitialized(ctx); code != 0 {
		return code
	}
	session := a.interactiveSession()
	defer closeInteractiveSession(session)
	for {
		choice, ok, err := session.Select(interactiveSelectPromptView{Label: "Config", Options: configHubOptions()})
		if err != nil {
			return a.renderError(err)
		}
		if !ok || choice == "back" {
			return 0
		}
		switch choice {
		case "show":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runConfigShow(nil) }); code != 0 {
				return code
			}
		case "hook":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runHookHub(ctx) }); code != 0 {
				return code
			}
		case "common", "runtime", "evaluator", "ui", "policy":
			if code := a.runInteractiveHubCommand(session, func() int { return a.runConfigEdit(ctx, []string{choice}) }); code != 0 {
				return code
			}
		}
	}
}

func configHubOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "Show config", Value: "show", Desc: "View effective settings and their sources"},
		{Label: "Edit general", Value: "common", Desc: "Provider, rule set, and context settings"},
		{Label: "Edit runtime", Value: "runtime", Desc: "Timeouts, heartbeat, and retention"},
		{Label: "Edit policy", Value: "policy", Desc: "Workspace execution policy settings"},
		{Label: "Edit evaluator", Value: "evaluator", Desc: "Evaluator provider, model, and check settings"},
		{Label: "Edit UI", Value: "ui", Desc: "Notifications, color, and verbosity"},
		{Label: "Shell hook", Value: "hook", Desc: "Install or remove zsh shell integration"},
		{Label: "Back", Value: "back", Desc: "Go back to orxtr home"},
	}
}

func configEditAreaOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "Common defaults", Value: "common", Desc: "default_provider, default_rule_set, context_mode, allow_native_project_instructions"},
		{Label: "Runtime", Value: "runtime", Desc: "timeouts, heartbeat interval, and retention"},
		{Label: "Policy", Value: "policy", Desc: "execution_policy.allow_outside_git"},
		{Label: "Evaluator", Value: "evaluator", Desc: "provider, model, effort, timeout"},
		{Label: "UI", Value: "ui", Desc: "notify_level, notify_command, verbose_provider_stderr, color"},
		{Label: "Cancel", Value: "cancel", Desc: "Cancel config edit"},
	}
}

func configEditLayerOptions(workspaceRoot string) []interactiveOption {
	options := []interactiveOption{
		{Label: "Global", Value: configLayerGlobal, Desc: "Apply to ~/.orxtr/config.toml"},
	}
	if strings.TrimSpace(workspaceRoot) != "" {
		options = append(options,
			interactiveOption{Label: "Workspace", Value: configLayerWorkspace, Desc: "Apply to .orxtr/config.toml"},
			interactiveOption{Label: "Local", Value: configLayerLocal, Desc: "Apply to .orxtr/local.toml"},
		)
	}
	return options
}

func configContextModeOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "auto", Value: "auto", Desc: "Collect normal context automatically"},
		{Label: "minimal", Value: "minimal", Desc: "Trim context aggressively"},
		{Label: "none", Value: "none", Desc: "Disable extra context collection"},
	}
}

func configEvaluatorProviderOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "codex", Value: ProviderCodex, Desc: "Use Codex for evaluator passes"},
		{Label: "claude", Value: ProviderClaude, Desc: "Use Claude for evaluator passes"},
	}
}

func configNotifyLevelOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "required", Value: "required", Desc: "Notify only when action is required"},
		{Label: "default", Value: "default", Desc: "Notify on action required, completion, and failure"},
		{Label: "verbose", Value: "verbose", Desc: "Also notify on checkpoint and drift events"},
		{Label: "none", Value: "none", Desc: "Disable notifications"},
	}
}

func configColorOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "auto", Value: "auto", Desc: "Enable ANSI when stdout is a TTY"},
		{Label: "always", Value: "always", Desc: "Always render color"},
		{Label: "never", Value: "never", Desc: "Disable color output"},
	}
}

func configAllowNativeProjectInstructionsOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "warn", Value: "warn", Desc: "Allow native instructions and emit a warning"},
		{Label: "error", Value: "error", Desc: "Reject native project instructions"},
		{Label: "ignore", Value: "ignore", Desc: "Allow without warning"},
	}
}

func configDefaultRuleSetOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "Inherited / base default", Value: "use_default", Desc: "Remove the layer override so inherited config or the built-in base rule set applies"},
		{Label: "Enter rule set", Value: providerSettingManual, Desc: "Type any available rule-set name manually"},
	}
}

func configNotifyCommandOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "Disabled", Value: "disable", Desc: "Clear ui.notify_command and suppress command execution"},
		{Label: "Enter command", Value: providerSettingManual, Desc: "Type the shell command orxtr should execute on notification"},
	}
}

func displayConfigTextSelection(value, emptyLabel string) string {
	switch strings.TrimSpace(value) {
	case "":
		return ""
	case "use_default":
		return emptyLabel
	case "disable":
		return "disabled"
	default:
		return value
	}
}

func configRuntimePromptDefaults(cfg Config) map[string]string {
	return map[string]string{
		"stall_timeout_seconds":        fmt.Sprintf("%d", cfg.StallTimeoutSeconds),
		"stall_recovery_grace_seconds": fmt.Sprintf("%d", cfg.StallRecoveryGraceSeconds),
		"run_timeout_seconds":          fmt.Sprintf("%d", cfg.RunTimeoutSeconds),
		"heartbeat_interval_seconds":   fmt.Sprintf("%d", cfg.HeartbeatIntervalSeconds),
		"retention_days":               fmt.Sprintf("%d", cfg.RetentionDays),
	}
}

func configDisplayKeyLabel(key string) string {
	switch strings.TrimSpace(key) {
	case "default_provider":
		return "Default provider"
	case "default_rule_set":
		return "Default rule set"
	case "context_mode":
		return "Context mode"
	case "allow_native_project_instructions":
		return "Native project instructions"
	case "stall_timeout_seconds":
		return "Stall timeout (seconds)"
	case "stall_recovery_grace_seconds":
		return "Stall recovery grace (seconds)"
	case "run_timeout_seconds":
		return "Run timeout (seconds)"
	case "heartbeat_interval_seconds":
		return "Heartbeat interval (seconds)"
	case "retention_days":
		return "Retention days"
	case "execution_policy.allow_outside_git":
		return "Allow outside git"
	case "evaluator.provider":
		return "Evaluator provider"
	case "evaluator.model":
		return "Evaluator model"
	case "evaluator.effort":
		return "Evaluator effort"
	case "evaluator.timeout_seconds":
		return "Evaluator timeout (seconds)"
	case "ui.notify_level":
		return "Notification level"
	case "ui.notify_command":
		return "Notification command"
	case "ui.verbose_provider_stderr":
		return "Verbose provider stderr"
	case "ui.color":
		return "Color mode"
	case "provider":
		return "Provider"
	}
	if strings.HasPrefix(key, "providers.") && strings.HasSuffix(key, ".model") {
		return "Model"
	}
	if strings.HasPrefix(key, "providers.") && strings.HasSuffix(key, ".effort") {
		return "Effort"
	}
	return key
}

func configDisplayKey(key string) string {
	label := configDisplayKeyLabel(key)
	if strings.TrimSpace(label) == "" || label == key {
		return key
	}
	return fmt.Sprintf("%s (%s)", label, key)
}

func configPromptLabel(key string) string {
	label := configDisplayKeyLabel(key)
	if label == "" {
		return key
	}
	return label
}

func configPromptLabelWithDefault(key, note string) string {
	label := configPromptLabel(key)
	if strings.TrimSpace(note) == "" {
		return label
	}
	return fmt.Sprintf("%s (%s)", label, note)
}

func configSelectionLine(key, value string) string {
	return configDisplayKey(key) + ": " + value
}

func configChangeLine(key, value string) string {
	return configDisplayKey(key) + " -> " + value
}

func configRuntimeTextView(label, defaultValue string) interactiveTextPromptView {
	displayLabel := configPromptLabel(label)
	if label == "run_timeout_seconds" {
		displayLabel = "Run timeout (seconds, 0 to disable)"
	}
	return interactiveTextPromptView{
		Label:      displayLabel,
		Default:    defaultValue,
		AllowEmpty: false,
		AllowBack:  true,
	}
}

func configTextView(label, defaultValue string) interactiveTextPromptView {
	return interactiveTextPromptView{
		Label:      configPromptLabel(label),
		Default:    defaultValue,
		AllowEmpty: false,
		AllowBack:  true,
	}
}

func configEditPreviewSummary(layer, path string, diffLines []string) configInteractiveSummary {
	lines := []string{
		"Review these config changes before applying them.",
		fmt.Sprintf("Layer: %s", configEditLayerLabel(layer)),
		fmt.Sprintf("File: %s", displayPath(path)),
		fmt.Sprintf("Changes: %d", len(diffLines)),
	}
	lines = append(lines, diffLines...)
	return configInteractiveSummary{
		Title: "Planned config changes",
		Lines: lines,
	}
}

func configEditApplyOutcomeLine(scope, providerName string, diffLines []string) string {
	area := strings.TrimSpace(configEditAreaLabel(scope))
	if area == "" {
		area = "Config"
	}
	switch strings.TrimSpace(scope) {
	case "provider":
		if strings.TrimSpace(providerName) != "" {
			area = fmt.Sprintf("%s (%s)", area, providerName)
		}
	}
	if len(diffLines) == 1 {
		return fmt.Sprintf("This updates %s with 1 setting.", area)
	}
	return fmt.Sprintf("This updates %s with %d settings.", area, len(diffLines))
}

func configEditProgressSummary(scope, providerName string, opts configEditOptions, workspaceRoot string) configInteractiveSummary {
	lines := []string{}
	if breadcrumb := strings.TrimSpace(configEditBreadcrumb(scope, providerName, opts)); breadcrumb != "" {
		lines = append(lines, breadcrumb)
	}
	if layer := strings.TrimSpace(opts.Layer); layer != "" {
		lines = append(lines, "Layer: "+configEditLayerLabel(layer))
		if path, err := resolveConfigLayerPath(layer, workspaceRoot); err == nil {
			lines = append(lines, "File: "+displayPath(path))
		}
	}
	if name := strings.TrimSpace(providerName); name != "" {
		lines = append(lines, "Provider: "+name)
	}
	lines = append(lines, configEditSelectedValueLines(scope, providerName, opts)...)
	return configInteractiveSummary{
		Title: "Config edit",
		Lines: lines,
	}
}

func configEditBreadcrumb(scope, providerName string, opts configEditOptions) string {
	parts := []string{"Config edit"}
	if area := strings.TrimSpace(configEditAreaLabel(scope)); area != "" {
		parts = append(parts, area)
	}
	if layer := strings.TrimSpace(opts.Layer); layer != "" {
		parts = append(parts, configEditLayerLabel(layer))
	}
	if name := strings.TrimSpace(providerName); name != "" {
		parts = append(parts, name)
	}
	key := configEditCurrentKey(scope, providerName, opts)
	if key != "" {
		if key == "review" {
			parts = append(parts, "Review")
		} else {
			parts = append(parts, configDisplayKey(key))
		}
	}
	return strings.Join(parts, " > ")
}

func configEditLayerLabel(layer string) string {
	switch strings.TrimSpace(layer) {
	case configLayerGlobal:
		return "Global"
	case configLayerWorkspace:
		return "Workspace"
	case configLayerLocal:
		return "Local"
	default:
		return layer
	}
}

func configEditCurrentKey(scope, providerName string, opts configEditOptions) string {
	switch strings.TrimSpace(scope) {
	case "common":
		switch {
		case strings.TrimSpace(opts.DefaultProvider) == "":
			return "default_provider"
		case strings.TrimSpace(opts.DefaultRuleSet) == "":
			return "default_rule_set"
		case strings.TrimSpace(opts.ContextMode) == "":
			return "context_mode"
		case strings.TrimSpace(opts.AllowNativeProjectInstructions) == "":
			return "allow_native_project_instructions"
		default:
			return "review"
		}
	case "runtime":
		switch {
		case strings.TrimSpace(opts.StallTimeout) == "":
			return "stall_timeout_seconds"
		case strings.TrimSpace(opts.StallRecoveryGrace) == "":
			return "stall_recovery_grace_seconds"
		case strings.TrimSpace(opts.RunTimeout) == "":
			return "run_timeout_seconds"
		case strings.TrimSpace(opts.HeartbeatInterval) == "":
			return "heartbeat_interval_seconds"
		case strings.TrimSpace(opts.RetentionDays) == "":
			return "retention_days"
		default:
			return "review"
		}
	case "policy":
		if strings.TrimSpace(opts.AllowOutsideGit) == "" {
			return "execution_policy.allow_outside_git"
		}
		return "review"
	case "evaluator":
		switch {
		case strings.TrimSpace(opts.EvaluatorProvider) == "":
			return "evaluator.provider"
		case strings.TrimSpace(opts.EvaluatorModel) == "":
			return "evaluator.model"
		case strings.TrimSpace(opts.EvaluatorEffort) == "":
			return "evaluator.effort"
		case strings.TrimSpace(opts.EvaluatorTimeout) == "":
			return "evaluator.timeout_seconds"
		default:
			return "review"
		}
	case "ui":
		switch {
		case strings.TrimSpace(opts.NotifyLevel) == "":
			return "ui.notify_level"
		case strings.TrimSpace(opts.NotifyCommand) == "":
			return "ui.notify_command"
		case strings.TrimSpace(opts.VerboseProviderStderr) == "":
			return "ui.verbose_provider_stderr"
		case strings.TrimSpace(opts.Color) == "":
			return "ui.color"
		default:
			return "review"
		}
	case "provider":
		switch {
		case strings.TrimSpace(providerName) == "":
			return "provider"
		case strings.TrimSpace(opts.ProviderModel) == "":
			return "providers." + providerName + ".model"
		case strings.TrimSpace(opts.ProviderEffort) == "":
			return "providers." + providerName + ".effort"
		default:
			return "review"
		}
	default:
		return ""
	}
}

func configEditAreaLabel(scope string) string {
	switch strings.TrimSpace(scope) {
	case "common":
		return "Common defaults"
	case "runtime":
		return "Runtime"
	case "policy":
		return "Policy"
	case "evaluator":
		return "Evaluator"
	case "ui":
		return "UI"
	case "provider":
		return "Provider"
	default:
		return ""
	}
}

func configEditSelectedValueLines(scope, providerName string, opts configEditOptions) []string {
	lines := []string{}
	switch strings.TrimSpace(scope) {
	case "common":
		if v := strings.TrimSpace(opts.DefaultProvider); v != "" {
			lines = append(lines, configSelectionLine("default_provider", v))
		}
		if v := displayConfigTextSelection(opts.DefaultRuleSet, "inherited / base default"); v != "" {
			lines = append(lines, configSelectionLine("default_rule_set", v))
		}
		if v := strings.TrimSpace(opts.ContextMode); v != "" {
			lines = append(lines, configSelectionLine("context_mode", v))
		}
		if v := strings.TrimSpace(opts.AllowNativeProjectInstructions); v != "" {
			lines = append(lines, configSelectionLine("allow_native_project_instructions", v))
		}
	case "runtime":
		if v := strings.TrimSpace(opts.StallTimeout); v != "" {
			lines = append(lines, configSelectionLine("stall_timeout_seconds", v))
		}
		if v := strings.TrimSpace(opts.StallRecoveryGrace); v != "" {
			lines = append(lines, configSelectionLine("stall_recovery_grace_seconds", v))
		}
		if v := strings.TrimSpace(opts.RunTimeout); v != "" {
			lines = append(lines, configSelectionLine("run_timeout_seconds", v))
		}
		if v := strings.TrimSpace(opts.HeartbeatInterval); v != "" {
			lines = append(lines, configSelectionLine("heartbeat_interval_seconds", v))
		}
		if v := strings.TrimSpace(opts.RetentionDays); v != "" {
			lines = append(lines, configSelectionLine("retention_days", v))
		}
	case "policy":
		if v := strings.TrimSpace(opts.AllowOutsideGit); v != "" && !strings.EqualFold(v, providerSettingSkip) {
			lines = append(lines, configSelectionLine("execution_policy.allow_outside_git", v))
		}
	case "evaluator":
		if v := strings.TrimSpace(opts.EvaluatorProvider); v != "" {
			lines = append(lines, configSelectionLine("evaluator.provider", v))
		}
		if v := displayProviderSettingValue(opts.EvaluatorModel, "provider default"); v != "" {
			lines = append(lines, configSelectionLine("evaluator.model", v))
		}
		if v := displayProviderSettingValue(opts.EvaluatorEffort, "provider default"); v != "" {
			lines = append(lines, configSelectionLine("evaluator.effort", v))
		}
		if v := strings.TrimSpace(opts.EvaluatorTimeout); v != "" {
			lines = append(lines, configSelectionLine("evaluator.timeout_seconds", v))
		}
	case "ui":
		if v := strings.TrimSpace(opts.NotifyLevel); v != "" {
			lines = append(lines, configSelectionLine("ui.notify_level", v))
		}
		if v := displayConfigTextSelection(opts.NotifyCommand, "disabled"); v != "" {
			lines = append(lines, configSelectionLine("ui.notify_command", v))
		}
		if v := strings.TrimSpace(opts.VerboseProviderStderr); v != "" {
			lines = append(lines, configSelectionLine("ui.verbose_provider_stderr", v))
		}
		if v := strings.TrimSpace(opts.Color); v != "" {
			lines = append(lines, configSelectionLine("ui.color", v))
		}
	case "provider":
		if v := displayProviderSettingValue(opts.ProviderModel, "provider default"); v != "" {
			lines = append(lines, configSelectionLine("providers."+providerName+".model", v))
		}
		if v := displayProviderSettingValue(opts.ProviderEffort, "provider default"); v != "" {
			lines = append(lines, configSelectionLine("providers."+providerName+".effort", v))
		}
	}
	return lines
}

func (a *App) renderConfigInteractiveSummary(view configInteractiveSummary) {
	a.renderInteractiveSummary(view.Title, view.Lines)
}

func (a *App) runConfigShow(args []string) int {
	fs := a.newFlagSet("config show")
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "Output as JSON")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "config show does not accept positional arguments", nil))
	}
	workspaceRoot, err := currentConfigWorkspaceRoot()
	if err != nil {
		return a.renderError(err)
	}
	resolved, err := LoadResolvedConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		return a.renderError(err)
	}
	if jsonOut {
		if err := a.writeJSON(resolved); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if presented, err := a.presentScreenPage(buildResolvedConfigScreenPage(buildResolvedConfigTextView(resolved))); presented {
		if err != nil {
			return a.renderError(err)
		}
		return 0
	}
	a.renderResolvedConfig(resolved)
	return 0
}

func (a *App) runConfigWhere(args []string) int {
	fs := a.newFlagSet("config where")
	var jsonOut bool
	var includeAll bool
	fs.BoolVar(&jsonOut, "json", false, "Output as JSON")
	fs.BoolVar(&includeAll, "all", false, "Include inactive config files in text output")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "config where does not accept positional arguments", nil))
	}
	workspaceRoot, err := currentConfigWorkspaceRoot()
	if err != nil {
		return a.renderError(err)
	}
	resolved, err := LoadResolvedConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		return a.renderError(err)
	}
	payload := map[string]any{
		"workspace_root": workspaceRoot,
		"precedence":     resolved.Precedence,
	}
	if jsonOut {
		if err := a.writeJSON(payload); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	a.renderConfigPaths(configFilePaths(resolved.Precedence, includeAll))
	return 0
}

func (a *App) renderConfigPaths(paths []string) {
	for _, path := range paths {
		fmt.Fprintln(a.stdout, path)
	}
}

func configFilePaths(precedence []ConfigLayer, includeAll bool) []string {
	paths := make([]string, 0, len(precedence))
	for _, layer := range precedence {
		path := strings.TrimSpace(layer.Path)
		if path == "" {
			continue
		}
		if !includeAll && !layer.Applied {
			continue
		}
		paths = append(paths, path)
	}
	return paths
}

func (a *App) runConfigEdit(ctx context.Context, args []string) int {
	_ = ctx
	fs := a.newFlagSet("config edit")
	var opts configEditOptions
	fs.StringVar(&opts.Layer, "layer", "", "Config layer to edit (global, workspace, local)")
	fs.StringVar(&opts.DefaultProvider, "default-provider", "", "Set default_provider")
	fs.StringVar(&opts.DefaultRuleSet, "default-rule-set", "", "Set default_rule_set (or use_default)")
	fs.StringVar(&opts.ContextMode, "context-mode", "", "Set context_mode")
	fs.StringVar(&opts.AllowNativeProjectInstructions, "allow-native-project-instructions", "", "Set allow_native_project_instructions")
	fs.StringVar(&opts.StallTimeout, "stall-timeout-seconds", "", "Set stall_timeout_seconds")
	fs.StringVar(&opts.StallRecoveryGrace, "stall-recovery-grace-seconds", "", "Set stall_recovery_grace_seconds")
	fs.StringVar(&opts.RunTimeout, "run-timeout-seconds", "", "Set run_timeout_seconds")
	fs.StringVar(&opts.HeartbeatInterval, "heartbeat-interval-seconds", "", "Set heartbeat_interval_seconds")
	fs.StringVar(&opts.RetentionDays, "retention-days", "", "Set retention_days")
	fs.StringVar(&opts.EvaluatorProvider, "evaluator-provider", "", "Set evaluator.provider")
	fs.StringVar(&opts.EvaluatorModel, "evaluator-model", "", "Set evaluator.model (or use_default)")
	fs.StringVar(&opts.EvaluatorEffort, "evaluator-effort", "", "Set evaluator.effort (or use_default)")
	fs.StringVar(&opts.EvaluatorTimeout, "evaluator-timeout-seconds", "", "Set evaluator.timeout_seconds")
	fs.StringVar(&opts.NotifyLevel, "notify-level", "", "Set ui.notify_level")
	fs.StringVar(&opts.NotifyCommand, "notify-command", "", "Set ui.notify_command (or disable)")
	fs.StringVar(&opts.VerboseProviderStderr, "verbose-provider-stderr", "", "Set ui.verbose_provider_stderr (true or false)")
	fs.StringVar(&opts.Color, "color", "", "Set ui.color")
	fs.StringVar(&opts.ProviderModel, "provider-model", "", "Set providers.<name>.model")
	fs.StringVar(&opts.ProviderEffort, "provider-effort", "", "Set providers.<name>.effort")
	fs.StringVar(&opts.AllowOutsideGit, "allow-outside-git", "", "Set execution_policy.allow_outside_git (true, false, or use_default)")
	leadingArgs, flagArgs := splitConfigEditLeadingArgs(args)
	if code, handled := a.parseFlagSet(fs, flagArgs); handled {
		return code
	}
	args = append(leadingArgs, fs.Args()...)
	scope := ""
	providerName := ""
	if len(args) > 0 {
		scope = strings.TrimSpace(args[0])
		switch scope {
		case "common", "runtime", "evaluator", "ui", "policy":
			if len(args) > 1 {
				a.printCommandHelp("config edit", fs)
				return 40
			}
		case "provider":
			if len(args) > 2 {
				a.printCommandHelp("config edit", fs)
				return 40
			}
			if len(args) == 2 {
				providerName = strings.TrimSpace(args[1])
			}
		default:
			return a.renderError(Wrap(CodeConfigInvalid, "config edit target must be common, runtime, policy, evaluator, ui, or provider <name>", nil))
		}
	}
	if scope == "" && !a.interactiveEnabled() {
		a.printCommandHelp("config edit", fs)
		return 40
	}

	workspaceRoot, err := currentConfigWorkspaceRoot()
	if err != nil {
		return a.renderError(err)
	}
	var interactiveSession interactiveSession
	if a.interactiveEnabled() {
		interactiveSession = a.interactiveSession()
		defer closeInteractiveSession(interactiveSession)
		for {
			scope, providerName, err = a.completeConfigEditInteractive(interactiveSession, scope, providerName, &opts, workspaceRoot)
			if err != nil {
				return a.renderError(err)
			}
			if scope == "" {
				return 0
			}

			targetPath, err := resolveConfigLayerPath(opts.Layer, workspaceRoot)
			if err != nil {
				return a.renderError(err)
			}
			currentText, err := loadConfigLayerText(targetPath)
			if err != nil {
				return a.renderError(err)
			}
			currentPartial, err := loadConfigLayerPartialForEdit(targetPath)
			if err != nil {
				return a.renderError(err)
			}
			ops, err := configEditOperations(scope, providerName, opts)
			if err != nil {
				return a.renderError(err)
			}
			if len(ops) == 0 {
				return a.renderError(Wrap(CodeConfigInvalid, "no config changes were requested", nil))
			}
			editedPartial := currentPartial
			changeLines := make([]string, 0, len(ops))
			for _, op := range ops {
				op.apply(&editedPartial)
				changeLines = append(changeLines, op.changeLine)
			}
			editedText := currentText
			for _, op := range ops {
				if op.remove {
					editedText = unsetSimpleTOMLKey(editedText, op.section, op.key)
					continue
				}
				editedText = setSimpleTOMLKey(editedText, op.section, op.key, op.rawValue)
			}
			editedText = sanitizeEditedConfigText(scope, editedText)
			editedText = ensureTrailingNewline(editedText)
			editedPartial, err = loadPatchedConfigPartial(editedText)
			if err != nil {
				return a.renderError(err)
			}

			beforeCfg, err := resolveEditedConfig(workspaceRoot, "", fileConfig{})
			if err != nil {
				return a.renderError(err)
			}
			afterResolved, err := resolveEditedConfig(workspaceRoot, targetPath, editedPartial)
			if err != nil {
				return a.renderError(err)
			}

			diffLines := summarizeConfigChanges(scope, providerName, beforeCfg, afterResolved)
			if len(diffLines) == 0 {
				diffLines = changeLines
			}

			view := configEditPreviewSummary(opts.Layer, targetPath, diffLines)
			view.Lines = append(view.Lines, configEditApplyOutcomeLine(scope, providerName, diffLines))
			interactiveSession.Summary(view.Title, view.Lines)
			confirmed, ok, err := interactiveSession.Confirm(interactiveConfirmPromptView{Label: "Apply these changes?", DefaultYes: true})
			if err != nil {
				return a.renderError(err)
			}
			if !ok {
				if !stepBackConfigEditReview(scope, &providerName, &opts) {
					fmt.Fprintln(a.stdout, "config edit canceled")
					return 0
				}
				continue
			}
			if !confirmed {
				fmt.Fprintln(a.stdout, "config edit canceled")
				return 0
			}

			if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
				return a.renderError(Wrap(CodeInternal, "create config directory", err))
			}
			if err := WriteFileAtomic(targetPath, []byte(editedText), 0o600); err != nil {
				return a.renderError(Wrap(CodeInternal, "write config file", err))
			}

			fmt.Fprintf(a.stdout, "updated %s\n", displayPath(targetPath))
			for _, line := range diffLines {
				fmt.Fprintf(a.stdout, "- %s\n", line)
			}
			return 0
		}
	}
	if opts.Layer == "" {
		return a.renderError(Wrap(CodeConfigInvalid, "config edit requires --layer outside interactive mode", nil))
	}

	targetPath, err := resolveConfigLayerPath(opts.Layer, workspaceRoot)
	if err != nil {
		return a.renderError(err)
	}
	currentText, err := loadConfigLayerText(targetPath)
	if err != nil {
		return a.renderError(err)
	}
	currentPartial, err := loadConfigLayerPartialForEdit(targetPath)
	if err != nil {
		return a.renderError(err)
	}
	ops, err := configEditOperations(scope, providerName, opts)
	if err != nil {
		return a.renderError(err)
	}
	if len(ops) == 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "no config changes were requested", nil))
	}
	editedPartial := currentPartial
	changeLines := make([]string, 0, len(ops))
	for _, op := range ops {
		op.apply(&editedPartial)
		changeLines = append(changeLines, op.changeLine)
	}
	editedText := currentText
	for _, op := range ops {
		if op.remove {
			editedText = unsetSimpleTOMLKey(editedText, op.section, op.key)
			continue
		}
		editedText = setSimpleTOMLKey(editedText, op.section, op.key, op.rawValue)
	}
	editedText = sanitizeEditedConfigText(scope, editedText)
	editedText = ensureTrailingNewline(editedText)
	editedPartial, err = loadPatchedConfigPartial(editedText)
	if err != nil {
		return a.renderError(err)
	}

	beforeCfg, err := resolveEditedConfig(workspaceRoot, "", fileConfig{})
	if err != nil {
		return a.renderError(err)
	}
	afterResolved, err := resolveEditedConfig(workspaceRoot, targetPath, editedPartial)
	if err != nil {
		return a.renderError(err)
	}

	diffLines := summarizeConfigChanges(scope, providerName, beforeCfg, afterResolved)
	if len(diffLines) == 0 {
		diffLines = changeLines
	}

	if a.interactiveEnabled() {
		view := configEditPreviewSummary(opts.Layer, targetPath, diffLines)
		view.Lines = append(view.Lines, configEditApplyOutcomeLine(scope, providerName, diffLines))
		interactiveSession.Summary(view.Title, view.Lines)
		confirmed, ok, err := interactiveSession.Confirm(interactiveConfirmPromptView{Label: "Apply these changes?", DefaultYes: true})
		if err != nil {
			return a.renderError(err)
		}
		if !ok || !confirmed {
			fmt.Fprintln(a.stdout, "config edit canceled")
			return 0
		}
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return a.renderError(Wrap(CodeInternal, "create config directory", err))
	}
	if err := WriteFileAtomic(targetPath, []byte(editedText), 0o600); err != nil {
		return a.renderError(Wrap(CodeInternal, "write config file", err))
	}

	fmt.Fprintf(a.stdout, "updated %s\n", displayPath(targetPath))
	for _, line := range diffLines {
		fmt.Fprintf(a.stdout, "- %s\n", line)
	}
	return 0
}

func stepBackConfigEditReview(scope string, providerName *string, opts *configEditOptions) bool {
	if opts == nil {
		return false
	}
	switch scope {
	case "common":
		switch {
		case strings.TrimSpace(opts.AllowNativeProjectInstructions) != "":
			opts.AllowNativeProjectInstructions = ""
		case strings.TrimSpace(opts.ContextMode) != "":
			opts.ContextMode = ""
		case strings.TrimSpace(opts.DefaultRuleSet) != "":
			opts.DefaultRuleSet = ""
		case strings.TrimSpace(opts.DefaultProvider) != "":
			opts.DefaultProvider = ""
		case strings.TrimSpace(opts.Layer) != "":
			opts.Layer = ""
		default:
			return false
		}
	case "runtime":
		switch {
		case strings.TrimSpace(opts.RetentionDays) != "":
			opts.RetentionDays = ""
		case strings.TrimSpace(opts.HeartbeatInterval) != "":
			opts.HeartbeatInterval = ""
		case strings.TrimSpace(opts.RunTimeout) != "":
			opts.RunTimeout = ""
		case strings.TrimSpace(opts.StallRecoveryGrace) != "":
			opts.StallRecoveryGrace = ""
		case strings.TrimSpace(opts.StallTimeout) != "":
			opts.StallTimeout = ""
		case strings.TrimSpace(opts.Layer) != "":
			opts.Layer = ""
		default:
			return false
		}
	case "policy":
		switch {
		case strings.TrimSpace(opts.AllowOutsideGit) != "":
			opts.AllowOutsideGit = ""
		case strings.TrimSpace(opts.Layer) != "":
			opts.Layer = ""
		default:
			return false
		}
	case "evaluator":
		switch {
		case strings.TrimSpace(opts.EvaluatorTimeout) != "":
			opts.EvaluatorTimeout = ""
		case strings.TrimSpace(opts.EvaluatorEffort) != "":
			opts.EvaluatorEffort = ""
		case strings.TrimSpace(opts.EvaluatorModel) != "":
			opts.EvaluatorModel = ""
		case strings.TrimSpace(opts.EvaluatorProvider) != "":
			opts.EvaluatorProvider = ""
		case strings.TrimSpace(opts.Layer) != "":
			opts.Layer = ""
		default:
			return false
		}
	case "ui":
		switch {
		case strings.TrimSpace(opts.Color) != "":
			opts.Color = ""
		case strings.TrimSpace(opts.VerboseProviderStderr) != "":
			opts.VerboseProviderStderr = ""
		case strings.TrimSpace(opts.NotifyCommand) != "":
			opts.NotifyCommand = ""
		case strings.TrimSpace(opts.NotifyLevel) != "":
			opts.NotifyLevel = ""
		case strings.TrimSpace(opts.Layer) != "":
			opts.Layer = ""
		default:
			return false
		}
	case "provider":
		switch {
		case strings.TrimSpace(opts.AllowOutsideGit) != "":
			opts.AllowOutsideGit = ""
		case strings.TrimSpace(opts.ProviderEffort) != "":
			opts.ProviderEffort = ""
		case strings.TrimSpace(opts.ProviderModel) != "":
			opts.ProviderModel = ""
		case providerName != nil && strings.TrimSpace(*providerName) != "":
			*providerName = ""
		case strings.TrimSpace(opts.Layer) != "":
			opts.Layer = ""
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func splitConfigEditLeadingArgs(args []string) ([]string, []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return nil, args
	}
	leading := []string{args[0]}
	rest := args[1:]
	if args[0] == "provider" && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		leading = append(leading, rest[0])
		rest = rest[1:]
	}
	return leading, rest
}

func (a *App) completeConfigEditInteractive(session interactiveSession, scope, providerName string, opts *configEditOptions, workspaceRoot string) (string, string, error) {
	stage := 0
	scopePreset := strings.TrimSpace(scope) != ""
	runtimeDefaults := map[string]string{}
	runtimeDefaultsLoaded := false
	resolvedDefaults := DefaultConfig()
	resolvedDefaultsLoaded := false
	loadResolvedDefaults := func() Config {
		if resolvedDefaultsLoaded {
			return resolvedDefaults
		}
		resolvedDefaultsLoaded = true
		if resolved, err := loadResolvedConfigForEdit(workspaceRoot); err == nil {
			resolvedDefaults = resolved
		}
		return resolvedDefaults
	}
	refreshProgress := func() {
		progress := configEditProgressSummary(scope, providerName, *opts, workspaceRoot)
		session.Summary(progress.Title, progress.Lines)
	}
	selectPrompt := func(view interactiveSelectPromptView) (string, bool, error) {
		refreshProgress()
		return session.Select(view)
	}
	textPrompt := func(view interactiveTextPromptView) (string, bool, error) {
		refreshProgress()
		return session.Text(view)
	}
	for {
		refreshProgress()
		switch scope {
		case "":
			choice, ok, err := selectPrompt(interactiveSelectPromptView{Label: "Choose config area", Options: configEditAreaOptions()})
			if err != nil {
				return "", "", err
			}
			if !ok || choice == "cancel" {
				return "", "", nil
			}
			scope = choice
			stage = 0
		default:
			if strings.TrimSpace(opts.Layer) == "" {
				layer, ok, err := selectPrompt(interactiveSelectPromptView{Label: "Choose config layer", Options: configEditLayerOptions(workspaceRoot), AllowBack: strings.TrimSpace(scope) != ""})
				if err != nil {
					return "", "", err
				}
				if !ok {
					return "", "", nil
				}
				if layer == interactiveBackValue {
					if scopePreset {
						return "", "", nil
					}
					scope = ""
					continue
				}
				opts.Layer = layer
			}
			switch scope {
			case "common":
				if stage <= 0 && strings.TrimSpace(opts.DefaultProvider) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("default_provider"), Options: providerOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.Layer = ""
						continue
					}
					opts.DefaultProvider = value
				}
				stage = 1
				if strings.TrimSpace(opts.DefaultRuleSet) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("default_rule_set"), Options: configDefaultRuleSetOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.DefaultProvider = ""
						stage = 0
						continue
					}
					if value == providerSettingManual {
						value, ok, err = textPrompt(configTextView("default_rule_set", loadResolvedDefaults().DefaultRuleSet))
						if err != nil {
							return "", "", err
						}
						if !ok {
							stage = 2
							continue
						}
						if value == interactiveBackValue {
							stage = 2
							continue
						}
					}
					opts.DefaultRuleSet = value
				}
				stage = 2
				if strings.TrimSpace(opts.ContextMode) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("context_mode"), Options: configContextModeOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.DefaultRuleSet = ""
						stage = 2
						continue
					}
					opts.ContextMode = value
				}
				stage = 3
				if strings.TrimSpace(opts.AllowNativeProjectInstructions) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{
						Label:     configPromptLabelWithDefault("allow_native_project_instructions", "default: warn"),
						Options:   configAllowNativeProjectInstructionsOptions(),
						AllowBack: true,
					})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.ContextMode = ""
						stage = 2
						continue
					}
					opts.AllowNativeProjectInstructions = value
				}
				return scope, providerName, nil
			case "runtime":
				if !runtimeDefaultsLoaded {
					runtimeDefaultsLoaded = true
					if resolved, err := loadResolvedConfigForEdit(workspaceRoot); err == nil {
						runtimeDefaults = configRuntimePromptDefaults(resolved)
					}
				}
				if stage <= 0 && strings.TrimSpace(opts.StallTimeout) == "" {
					value, ok, err := textPrompt(configRuntimeTextView("stall_timeout_seconds", runtimeDefaults["stall_timeout_seconds"]))
					if err != nil {
						return "", "", err
					}
					if !ok {
						return "", "", nil
					}
					if value == interactiveBackValue {
						opts.Layer = ""
						continue
					}
					opts.StallTimeout = value
				}
				stage = 1
				if strings.TrimSpace(opts.StallRecoveryGrace) == "" {
					value, ok, err := textPrompt(configRuntimeTextView("stall_recovery_grace_seconds", runtimeDefaults["stall_recovery_grace_seconds"]))
					if err != nil {
						return "", "", err
					}
					if !ok {
						return "", "", nil
					}
					if value == interactiveBackValue {
						opts.StallTimeout = ""
						stage = 0
						continue
					}
					opts.StallRecoveryGrace = value
				}
				stage = 2
				if strings.TrimSpace(opts.RunTimeout) == "" {
					value, ok, err := textPrompt(configRuntimeTextView("run_timeout_seconds", runtimeDefaults["run_timeout_seconds"]))
					if err != nil {
						return "", "", err
					}
					if !ok {
						return "", "", nil
					}
					if value == interactiveBackValue {
						opts.StallRecoveryGrace = ""
						stage = 1
						continue
					}
					opts.RunTimeout = value
				}
				stage = 3
				if strings.TrimSpace(opts.HeartbeatInterval) == "" {
					value, ok, err := textPrompt(configRuntimeTextView("heartbeat_interval_seconds", runtimeDefaults["heartbeat_interval_seconds"]))
					if err != nil {
						return "", "", err
					}
					if !ok {
						return "", "", nil
					}
					if value == interactiveBackValue {
						opts.RunTimeout = ""
						stage = 2
						continue
					}
					opts.HeartbeatInterval = value
				}
				stage = 4
				if strings.TrimSpace(opts.RetentionDays) == "" {
					value, ok, err := textPrompt(configRuntimeTextView("retention_days", runtimeDefaults["retention_days"]))
					if err != nil {
						return "", "", err
					}
					if !ok {
						return "", "", nil
					}
					if value == interactiveBackValue {
						opts.HeartbeatInterval = ""
						stage = 3
						continue
					}
					opts.RetentionDays = value
				}
				return scope, providerName, nil
			case "policy":
				if stage <= 0 && strings.TrimSpace(opts.AllowOutsideGit) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{
						Label:     configPromptLabel("execution_policy.allow_outside_git"),
						Options:   configAllowOutsideGitOptions(),
						AllowBack: true,
					})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.Layer = ""
						continue
					}
					opts.AllowOutsideGit = value
				}
				return scope, providerName, nil
			case "evaluator":
				if stage <= 0 && strings.TrimSpace(opts.EvaluatorProvider) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("evaluator.provider"), Options: configEvaluatorProviderOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.Layer = ""
						continue
					}
					opts.EvaluatorProvider = value
				}
				stage = 1
				if strings.TrimSpace(opts.EvaluatorModel) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("evaluator.model"), Options: evaluatorModelOptions(opts.EvaluatorProvider), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.EvaluatorProvider = ""
						stage = 0
						continue
					}
					opts.EvaluatorModel = value
				}
				stage = 2
				if strings.TrimSpace(opts.EvaluatorEffort) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{
						Label:     configPromptLabel("evaluator.effort"),
						Options:   providerEffortOptions(opts.EvaluatorProvider, opts.EvaluatorModel, false),
						AllowBack: true,
					})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.EvaluatorModel = ""
						stage = 1
						continue
					}
					opts.EvaluatorEffort = value
				}
				stage = 3
				if strings.TrimSpace(opts.EvaluatorTimeout) == "" {
					value, ok, err := textPrompt(configTextView("evaluator.timeout_seconds", fmt.Sprintf("%d", loadResolvedDefaults().Evaluator.TimeoutSeconds)))
					if err != nil {
						return "", "", err
					}
					if !ok {
						return "", "", nil
					}
					if value == interactiveBackValue {
						opts.EvaluatorEffort = ""
						stage = 2
						continue
					}
					opts.EvaluatorTimeout = value
				}
				return scope, providerName, nil
			case "ui":
				if stage <= 0 && strings.TrimSpace(opts.NotifyLevel) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("ui.notify_level"), Options: configNotifyLevelOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.Layer = ""
						continue
					}
					opts.NotifyLevel = value
				}
				stage = 1
				if strings.TrimSpace(opts.NotifyCommand) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("ui.notify_command"), Options: configNotifyCommandOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.NotifyLevel = ""
						stage = 0
						continue
					}
					if value == providerSettingManual {
						value, ok, err = textPrompt(configTextView("ui.notify_command", loadResolvedDefaults().UI.NotifyCommand))
						if err != nil {
							return "", "", err
						}
						if !ok {
							stage = 1
							continue
						}
						if value == interactiveBackValue {
							stage = 1
							continue
						}
					}
					opts.NotifyCommand = value
				}
				stage = 2
				if strings.TrimSpace(opts.VerboseProviderStderr) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{
						Label:     configPromptLabel("ui.verbose_provider_stderr"),
						Options:   boolOptions("Enabled", "Disabled"),
						AllowBack: true,
					})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.NotifyCommand = ""
						stage = 1
						continue
					}
					opts.VerboseProviderStderr = value
				}
				stage = 3
				if strings.TrimSpace(opts.Color) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel("ui.color"), Options: configColorOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.VerboseProviderStderr = ""
						stage = 2
						continue
					}
					opts.Color = value
				}
				return scope, providerName, nil
			case "provider":
				if stage <= 0 && strings.TrimSpace(providerName) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: "Provider", Options: providerOptions(), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.Layer = ""
						continue
					}
					providerName = value
				}
				stage = 1
				if strings.TrimSpace(opts.ProviderModel) == "" {
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel(fmt.Sprintf("providers.%s.model", providerName)), Options: providerModelOptions(providerName, true), AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						providerName = ""
						stage = 0
						continue
					}
					if value == providerSettingManual {
						value, ok, err = textPrompt(interactiveTextPromptView{
							Label:      configPromptLabel(fmt.Sprintf("providers.%s.model", providerName)),
							Default:    "",
							AllowEmpty: false,
							AllowBack:  true,
						})
						if err != nil {
							return "", "", err
						}
						if !ok {
							stage = 1
							continue
						}
						if value == interactiveBackValue {
							stage = 1
							continue
						}
					}
					opts.ProviderModel = value
				}
				stage = 2
				if strings.TrimSpace(opts.ProviderEffort) == "" {
					options := providerEffortOptions(providerName, opts.ProviderModel, true)
					value, ok, err := selectPrompt(interactiveSelectPromptView{Label: configPromptLabel(fmt.Sprintf("providers.%s.effort", providerName)), Options: options, AllowBack: true})
					if err != nil || !ok {
						return "", "", err
					}
					if value == interactiveBackValue {
						opts.ProviderModel = ""
						stage = 1
						continue
					}
					opts.ProviderEffort = value
				}
				return scope, providerName, nil
			}
		}
	}
}

type configEditOp struct {
	section    []string
	key        string
	rawValue   string
	remove     bool
	changeLine string
	apply      func(*fileConfig)
}

func configEditOperations(scope, providerName string, opts configEditOptions) ([]configEditOp, error) {
	ops := []configEditOp{}
	switch scope {
	case "common":
		if value := strings.TrimSpace(opts.DefaultProvider); value != "" {
			ops = append(ops, configEditOp{
				key:        "default_provider",
				rawValue:   quoted(value),
				changeLine: configChangeLine("default_provider", value),
				apply: func(partial *fileConfig) {
					partial.DefaultProvider = stringPtr(value)
				},
			})
		}
		if value := strings.TrimSpace(opts.DefaultRuleSet); value != "" {
			if value == "use_default" {
				ops = append(ops, configEditOp{
					key:        "default_rule_set",
					remove:     true,
					changeLine: configChangeLine("default_rule_set", "inherited / base default"),
					apply: func(partial *fileConfig) {
						partial.DefaultRuleSet = nil
					},
				})
			} else {
				ops = append(ops, configEditOp{
					key:        "default_rule_set",
					rawValue:   quoted(value),
					changeLine: configChangeLine("default_rule_set", value),
					apply: func(partial *fileConfig) {
						partial.DefaultRuleSet = stringPtr(value)
					},
				})
			}
		}
		if value := strings.TrimSpace(opts.ContextMode); value != "" {
			ops = append(ops, configEditOp{
				key:        "context_mode",
				rawValue:   quoted(value),
				changeLine: configChangeLine("context_mode", value),
				apply: func(partial *fileConfig) {
					partial.ContextMode = stringPtr(value)
				},
			})
		}
		if value := strings.TrimSpace(opts.AllowNativeProjectInstructions); value != "" {
			switch value {
			case "warn", "error", "ignore":
			default:
				return nil, Wrap(CodeConfigInvalid, "allow_native_project_instructions must be warn, error, or ignore", nil)
			}
			ops = append(ops, configEditOp{
				key:        "allow_native_project_instructions",
				rawValue:   quoted(value),
				changeLine: configChangeLine("allow_native_project_instructions", value),
				apply: func(partial *fileConfig) {
					partial.AllowNativeProjectInstructions = stringPtr(value)
				},
			})
		}
	case "evaluator":
		if value := strings.TrimSpace(opts.EvaluatorProvider); value != "" {
			ops = append(ops, configEditOp{
				section:    []string{"evaluator"},
				key:        "provider",
				rawValue:   quoted(value),
				changeLine: configChangeLine("evaluator.provider", value),
				apply: func(partial *fileConfig) {
					if partial.Evaluator == nil {
						partial.Evaluator = &fileEvaluatorConfig{}
					}
					partial.Evaluator.Provider = stringPtr(value)
				},
			})
		}
		if value := strings.TrimSpace(opts.EvaluatorModel); value != "" {
			rawValue := value
			changeValue := value
			if value == "use_default" || value == providerSettingUseDefault {
				rawValue = ""
				changeValue = "provider default"
			}
			ops = append(ops, configEditOp{
				section:    []string{"evaluator"},
				key:        "model",
				rawValue:   quoted(rawValue),
				changeLine: configChangeLine("evaluator.model", changeValue),
				apply: func(partial *fileConfig) {
					if partial.Evaluator == nil {
						partial.Evaluator = &fileEvaluatorConfig{}
					}
					partial.Evaluator.Model = stringPtr(rawValue)
				},
			})
		}
		if value := strings.TrimSpace(opts.EvaluatorEffort); value != "" {
			rawValue := value
			changeValue := value
			if value == "use_default" || value == providerSettingUseDefault {
				rawValue = ""
				changeValue = "provider default"
			}
			ops = append(ops, configEditOp{
				section:    []string{"evaluator"},
				key:        "effort",
				rawValue:   quoted(rawValue),
				changeLine: configChangeLine("evaluator.effort", changeValue),
				apply: func(partial *fileConfig) {
					if partial.Evaluator == nil {
						partial.Evaluator = &fileEvaluatorConfig{}
					}
					partial.Evaluator.Effort = stringPtr(rawValue)
				},
			})
		}
		if value := strings.TrimSpace(opts.EvaluatorTimeout); value != "" {
			parsed, err := parseConfigInt(value, "evaluator.timeout_seconds", false)
			if err != nil {
				return nil, err
			}
			ops = append(ops, configEditOp{
				section:    []string{"evaluator"},
				key:        "timeout_seconds",
				rawValue:   fmt.Sprintf("%d", parsed),
				changeLine: configChangeLine("evaluator.timeout_seconds", fmt.Sprintf("%d", parsed)),
				apply: func(partial *fileConfig) {
					if partial.Evaluator == nil {
						partial.Evaluator = &fileEvaluatorConfig{}
					}
					partial.Evaluator.TimeoutSeconds = intPtr(parsed)
				},
			})
		}
	case "runtime":
		if value := strings.TrimSpace(opts.StallTimeout); value != "" {
			parsed, err := parseConfigInt(value, "stall_timeout_seconds", false)
			if err != nil {
				return nil, err
			}
			ops = append(ops, configEditOp{
				key:        "stall_timeout_seconds",
				rawValue:   fmt.Sprintf("%d", parsed),
				changeLine: configChangeLine("stall_timeout_seconds", fmt.Sprintf("%d", parsed)),
				apply: func(partial *fileConfig) {
					partial.StallTimeoutSeconds = intPtr(parsed)
				},
			})
		}
		if value := strings.TrimSpace(opts.StallRecoveryGrace); value != "" {
			parsed, err := parseConfigInt(value, "stall_recovery_grace_seconds", true)
			if err != nil {
				return nil, err
			}
			ops = append(ops, configEditOp{
				key:        "stall_recovery_grace_seconds",
				rawValue:   fmt.Sprintf("%d", parsed),
				changeLine: configChangeLine("stall_recovery_grace_seconds", fmt.Sprintf("%d", parsed)),
				apply: func(partial *fileConfig) {
					partial.StallRecoveryGraceSeconds = intPtr(parsed)
				},
			})
		}
		if value := strings.TrimSpace(opts.RunTimeout); value != "" {
			parsed, err := parseConfigInt(value, "run_timeout_seconds", true)
			if err != nil {
				return nil, err
			}
			ops = append(ops, configEditOp{
				key:        "run_timeout_seconds",
				rawValue:   fmt.Sprintf("%d", parsed),
				changeLine: configChangeLine("run_timeout_seconds", fmt.Sprintf("%d", parsed)),
				apply: func(partial *fileConfig) {
					partial.RunTimeoutSeconds = intPtr(parsed)
				},
			})
		}
		if value := strings.TrimSpace(opts.HeartbeatInterval); value != "" {
			parsed, err := parseConfigInt(value, "heartbeat_interval_seconds", false)
			if err != nil {
				return nil, err
			}
			ops = append(ops, configEditOp{
				key:        "heartbeat_interval_seconds",
				rawValue:   fmt.Sprintf("%d", parsed),
				changeLine: configChangeLine("heartbeat_interval_seconds", fmt.Sprintf("%d", parsed)),
				apply: func(partial *fileConfig) {
					partial.HeartbeatIntervalSeconds = intPtr(parsed)
				},
			})
		}
		if value := strings.TrimSpace(opts.RetentionDays); value != "" {
			parsed, err := parseConfigInt(value, "retention_days", true)
			if err != nil {
				return nil, err
			}
			ops = append(ops, configEditOp{
				key:        "retention_days",
				rawValue:   fmt.Sprintf("%d", parsed),
				changeLine: configChangeLine("retention_days", fmt.Sprintf("%d", parsed)),
				apply: func(partial *fileConfig) {
					partial.RetentionDays = intPtr(parsed)
				},
			})
		}
		if len(ops) == 0 {
			return nil, Wrap(CodeConfigInvalid, "config edit runtime requires one or more runtime flags", nil)
		}
	case "policy":
		raw := strings.TrimSpace(opts.AllowOutsideGit)
		if raw == "" {
			return nil, Wrap(CodeConfigInvalid, "config edit policy requires --allow-outside-git", nil)
		}
		if raw == "use_default" {
			ops = append(ops, configEditOp{
				section:    []string{"execution_policy"},
				key:        "allow_outside_git",
				remove:     true,
				changeLine: configChangeLine("execution_policy.allow_outside_git", "inherited / default"),
				apply: func(partial *fileConfig) {
					if partial.ExecutionPolicy != nil {
						partial.ExecutionPolicy.AllowOutsideGit = nil
					}
				},
			})
			break
		}
		value, err := parseConfigBool(raw)
		if err != nil {
			return nil, err
		}
		ops = append(ops, configEditOp{
			section:    []string{"execution_policy"},
			key:        "allow_outside_git",
			rawValue:   fmt.Sprintf("%t", value),
			changeLine: configChangeLine("execution_policy.allow_outside_git", fmt.Sprintf("%t", value)),
			apply: func(partial *fileConfig) {
				if partial.ExecutionPolicy == nil {
					partial.ExecutionPolicy = &fileExecutionPolicy{}
				}
				partial.ExecutionPolicy.AllowOutsideGit = &value
			},
		})
	case "ui":
		if value := strings.TrimSpace(opts.NotifyLevel); value != "" {
			ops = append(ops, configEditOp{
				section:    []string{"ui"},
				key:        "notify_level",
				rawValue:   quoted(value),
				changeLine: configChangeLine("ui.notify_level", value),
				apply: func(partial *fileConfig) {
					if partial.UI == nil {
						partial.UI = &fileUIConfig{}
					}
					partial.UI.NotifyLevel = stringPtr(value)
				},
			})
		}
		if value := strings.TrimSpace(opts.NotifyCommand); value != "" {
			rawValue := value
			changeValue := value
			if value == "disable" {
				rawValue = ""
				changeValue = "disabled"
			}
			ops = append(ops, configEditOp{
				section:    []string{"ui"},
				key:        "notify_command",
				rawValue:   quoted(rawValue),
				changeLine: configChangeLine("ui.notify_command", changeValue),
				apply: func(partial *fileConfig) {
					if partial.UI == nil {
						partial.UI = &fileUIConfig{}
					}
					partial.UI.NotifyCommand = stringPtr(rawValue)
				},
			})
		}
		if raw := strings.TrimSpace(opts.VerboseProviderStderr); raw != "" {
			value, err := parseConfigBool(raw)
			if err != nil {
				return nil, err
			}
			ops = append(ops, configEditOp{
				section:    []string{"ui"},
				key:        "verbose_provider_stderr",
				rawValue:   fmt.Sprintf("%t", value),
				changeLine: configChangeLine("ui.verbose_provider_stderr", fmt.Sprintf("%t", value)),
				apply: func(partial *fileConfig) {
					if partial.UI == nil {
						partial.UI = &fileUIConfig{}
					}
					partial.UI.VerboseProviderStderr = &value
				},
			})
		}
		if value := strings.TrimSpace(opts.Color); value != "" {
			ops = append(ops, configEditOp{
				section:    []string{"ui"},
				key:        "color",
				rawValue:   quoted(value),
				changeLine: configChangeLine("ui.color", value),
				apply: func(partial *fileConfig) {
					if partial.UI == nil {
						partial.UI = &fileUIConfig{}
					}
					partial.UI.Color = stringPtr(value)
				},
			})
		}
	case "provider":
		if strings.TrimSpace(providerName) == "" {
			return nil, Wrap(CodeConfigInvalid, "config edit provider requires a provider name", nil)
		}
		switch strings.TrimSpace(providerName) {
		case ProviderCodex:
			if value := strings.TrimSpace(opts.ProviderModel); value != "" && !strings.EqualFold(value, providerSettingSkip) {
				rawValue := value
				changeValue := value
				if value == providerSettingUseDefault {
					rawValue = ""
					changeValue = "provider default"
				}
				ops = append(ops, configEditOp{
					section:    []string{"providers", ProviderCodex},
					key:        "model",
					rawValue:   quoted(rawValue),
					changeLine: configChangeLine(fmt.Sprintf("providers.%s.model", providerName), changeValue),
					apply: func(partial *fileConfig) {
						if partial.Providers == nil {
							partial.Providers = &fileProviders{}
						}
						if partial.Providers.Codex == nil {
							partial.Providers.Codex = &fileCodexProviderConfig{}
						}
						partial.Providers.Codex.Model = stringPtr(rawValue)
					},
				})
			}
			if value := strings.TrimSpace(opts.ProviderEffort); value != "" && !strings.EqualFold(value, providerSettingSkip) {
				rawValue := value
				changeValue := value
				if value == providerSettingUseDefault {
					rawValue = ""
					changeValue = "provider default"
				}
				ops = append(ops, configEditOp{
					section:    []string{"providers", ProviderCodex},
					key:        "effort",
					rawValue:   quoted(rawValue),
					changeLine: configChangeLine(fmt.Sprintf("providers.%s.effort", providerName), changeValue),
					apply: func(partial *fileConfig) {
						if partial.Providers == nil {
							partial.Providers = &fileProviders{}
						}
						if partial.Providers.Codex == nil {
							partial.Providers.Codex = &fileCodexProviderConfig{}
						}
						partial.Providers.Codex.Effort = stringPtr(rawValue)
					},
				})
			}
		case ProviderClaude:
			if value := strings.TrimSpace(opts.ProviderModel); value != "" && !strings.EqualFold(value, providerSettingSkip) {
				rawValue := value
				changeValue := value
				if value == providerSettingUseDefault {
					rawValue = ""
					changeValue = "provider default"
				}
				ops = append(ops, configEditOp{
					section:    []string{"providers", ProviderClaude},
					key:        "model",
					rawValue:   quoted(rawValue),
					changeLine: configChangeLine(fmt.Sprintf("providers.%s.model", providerName), changeValue),
					apply: func(partial *fileConfig) {
						if partial.Providers == nil {
							partial.Providers = &fileProviders{}
						}
						if partial.Providers.Claude == nil {
							partial.Providers.Claude = &fileClaudeProviderConfig{}
						}
						partial.Providers.Claude.Model = stringPtr(rawValue)
					},
				})
			}
			if value := strings.TrimSpace(opts.ProviderEffort); value != "" && !strings.EqualFold(value, providerSettingSkip) {
				rawValue := value
				changeValue := value
				if value == providerSettingUseDefault {
					rawValue = ""
					changeValue = "provider default"
				}
				ops = append(ops, configEditOp{
					section:    []string{"providers", ProviderClaude},
					key:        "effort",
					rawValue:   quoted(rawValue),
					changeLine: configChangeLine(fmt.Sprintf("providers.%s.effort", providerName), changeValue),
					apply: func(partial *fileConfig) {
						if partial.Providers == nil {
							partial.Providers = &fileProviders{}
						}
						if partial.Providers.Claude == nil {
							partial.Providers.Claude = &fileClaudeProviderConfig{}
						}
						partial.Providers.Claude.Effort = stringPtr(rawValue)
					},
				})
			}
		case ProviderCopilot:
			if value := strings.TrimSpace(opts.ProviderModel); value != "" && !strings.EqualFold(value, providerSettingSkip) {
				rawValue := value
				changeValue := value
				if value == providerSettingUseDefault {
					rawValue = ""
					changeValue = "provider default"
				}
				ops = append(ops, configEditOp{
					section:    []string{"providers", ProviderCopilot},
					key:        "model",
					rawValue:   quoted(rawValue),
					changeLine: configChangeLine(fmt.Sprintf("providers.%s.model", providerName), changeValue),
					apply: func(partial *fileConfig) {
						if partial.Providers == nil {
							partial.Providers = &fileProviders{}
						}
						if partial.Providers.Copilot == nil {
							partial.Providers.Copilot = &fileCopilotProviderConfig{}
						}
						partial.Providers.Copilot.Model = stringPtr(rawValue)
					},
				})
			}
			if value := strings.TrimSpace(opts.ProviderEffort); value != "" && !strings.EqualFold(value, providerSettingSkip) {
				rawValue := value
				changeValue := value
				if value == providerSettingUseDefault {
					rawValue = ""
					changeValue = "provider default"
				}
				ops = append(ops, configEditOp{
					section:    []string{"providers", ProviderCopilot},
					key:        "effort",
					rawValue:   quoted(rawValue),
					changeLine: configChangeLine(fmt.Sprintf("providers.%s.effort", providerName), changeValue),
					apply: func(partial *fileConfig) {
						if partial.Providers == nil {
							partial.Providers = &fileProviders{}
						}
						if partial.Providers.Copilot == nil {
							partial.Providers.Copilot = &fileCopilotProviderConfig{}
						}
						partial.Providers.Copilot.Effort = stringPtr(rawValue)
					},
				})
			}
		default:
			return nil, Wrap(CodeConfigInvalid, "provider name must be codex, claude, or copilot", nil)
		}
		if len(ops) == 0 {
			return nil, Wrap(CodeConfigInvalid, "config edit provider requires --provider-model and/or --provider-effort outside interactive mode", nil)
		}
	default:
		return nil, Wrap(CodeConfigInvalid, "config edit target must be common, runtime, policy, evaluator, ui, or provider <name>", nil)
	}
	if (scope == "common" || scope == "evaluator" || scope == "ui") && len(ops) == 0 {
		return nil, Wrap(CodeConfigInvalid, "no config changes were requested", nil)
	}
	return ops, nil
}

func summarizeConfigChanges(scope, providerName string, before Config, after Config) []string {
	lines := []string{}
	switch scope {
	case "common":
		lines = append(lines,
			summarizeConfigFieldChange("default_provider", before.DefaultProvider, after.DefaultProvider),
			summarizeConfigFieldChange("default_rule_set", before.DefaultRuleSet, after.DefaultRuleSet),
			summarizeConfigFieldChange("context_mode", before.ContextMode, after.ContextMode),
			summarizeConfigFieldChange("allow_native_project_instructions", before.AllowNativeProjectInstructions, after.AllowNativeProjectInstructions),
		)
	case "runtime":
		lines = append(lines,
			summarizeConfigFieldChange("stall_timeout_seconds", fmt.Sprintf("%d", before.StallTimeoutSeconds), fmt.Sprintf("%d", after.StallTimeoutSeconds)),
			summarizeConfigFieldChange("stall_recovery_grace_seconds", fmt.Sprintf("%d", before.StallRecoveryGraceSeconds), fmt.Sprintf("%d", after.StallRecoveryGraceSeconds)),
			summarizeConfigFieldChange("run_timeout_seconds", fmt.Sprintf("%d", before.RunTimeoutSeconds), fmt.Sprintf("%d", after.RunTimeoutSeconds)),
			summarizeConfigFieldChange("heartbeat_interval_seconds", fmt.Sprintf("%d", before.HeartbeatIntervalSeconds), fmt.Sprintf("%d", after.HeartbeatIntervalSeconds)),
			summarizeConfigFieldChange("retention_days", fmt.Sprintf("%d", before.RetentionDays), fmt.Sprintf("%d", after.RetentionDays)),
		)
	case "policy":
		lines = append(lines,
			summarizeConfigFieldChange("execution_policy.allow_outside_git", fmt.Sprintf("%t", before.ExecutionPolicy.AllowOutsideGit), fmt.Sprintf("%t", after.ExecutionPolicy.AllowOutsideGit)),
		)
	case "evaluator":
		lines = append(lines,
			summarizeConfigFieldChange("evaluator.provider", before.Evaluator.Provider, after.Evaluator.Provider),
			summarizeConfigFieldChange("evaluator.model", before.Evaluator.Model, after.Evaluator.Model),
			summarizeConfigFieldChange("evaluator.effort", before.Evaluator.Effort, after.Evaluator.Effort),
			summarizeConfigFieldChange("evaluator.timeout_seconds", fmt.Sprintf("%d", before.Evaluator.TimeoutSeconds), fmt.Sprintf("%d", after.Evaluator.TimeoutSeconds)),
		)
	case "ui":
		lines = append(lines,
			summarizeConfigFieldChange("ui.notify_level", before.UI.NotifyLevel, after.UI.NotifyLevel),
			summarizeConfigFieldChange("ui.notify_command", before.UI.NotifyCommand, after.UI.NotifyCommand),
			summarizeConfigFieldChange("ui.verbose_provider_stderr", fmt.Sprintf("%t", before.UI.VerboseProviderStderr), fmt.Sprintf("%t", after.UI.VerboseProviderStderr)),
			summarizeConfigFieldChange("ui.color", before.UI.Color, after.UI.Color),
		)
	case "provider":
		switch providerName {
		case ProviderCodex:
			lines = append(lines, summarizeConfigFieldChange("providers.codex.model", before.Providers.Codex.Model, after.Providers.Codex.Model))
			lines = append(lines, summarizeConfigFieldChange("providers.codex.effort", before.Providers.Codex.Effort, after.Providers.Codex.Effort))
		case ProviderClaude:
			lines = append(lines, summarizeConfigFieldChange("providers.claude.model", before.Providers.Claude.Model, after.Providers.Claude.Model))
			lines = append(lines, summarizeConfigFieldChange("providers.claude.effort", before.Providers.Claude.Effort, after.Providers.Claude.Effort))
		case ProviderCopilot:
			lines = append(lines, summarizeConfigFieldChange("providers.copilot.model", before.Providers.Copilot.Model, after.Providers.Copilot.Model))
			lines = append(lines, summarizeConfigFieldChange("providers.copilot.effort", before.Providers.Copilot.Effort, after.Providers.Copilot.Effort))
		}
	}
	filtered := lines[:0]
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			filtered = append(filtered, line)
		}
	}
	return filtered
}

func summarizeConfigFieldChange(key, before, after string) string {
	if before == after {
		return ""
	}
	if strings.TrimSpace(before) == "" {
		before = "(not set)"
	}
	if strings.TrimSpace(after) == "" {
		after = "(not set)"
	}
	return fmt.Sprintf("%s: %s -> %s", configDisplayKey(key), before, after)
}

func resolveEditedConfig(workspaceRoot, editedPath string, editedPartial fileConfig) (Config, error) {
	cfg := DefaultConfig()
	for _, path := range configPathsForWorkspace(workspaceRoot) {
		partial, err := loadConfigLayerPartialForEdit(path)
		if err != nil {
			return Config{}, err
		}
		if path == editedPath {
			partial = editedPartial
		}
		mergeConfig(&cfg, partial)
	}
	if err := validateConfig(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func loadResolvedConfigForEdit(workspaceRoot string) (Config, error) {
	return resolveEditedConfig(workspaceRoot, "", fileConfig{})
}

func loadConfigLayerPartial(path string) (fileConfig, error) {
	if !FileExists(path) {
		return fileConfig{}, nil
	}
	return loadPartialConfig(path)
}

func loadConfigLayerPartialForEdit(path string) (fileConfig, error) {
	if !FileExists(path) {
		return fileConfig{}, nil
	}
	data, err := osReadFile(path)
	if err != nil {
		return fileConfig{}, Wrap(CodeInternal, "read config file", err)
	}
	var partial fileConfig
	if err := toml.Unmarshal(data, &partial); err != nil {
		return fileConfig{}, Wrap(CodeConfigInvalid, "parse config file", err)
	}
	return partial, nil
}

func sanitizeEditedConfigText(scope, text string) string {
	if strings.TrimSpace(scope) != "policy" {
		return text
	}
	for _, providerName := range []string{ProviderCodex, ProviderClaude, ProviderCopilot} {
		text = unsetSimpleTOMLKey(text, []string{"providers", providerName}, "allow_outside_git")
	}
	return text
}

func loadConfigLayerText(path string) (string, error) {
	if !FileExists(path) {
		return "", nil
	}
	data, err := osReadFile(path)
	if err != nil {
		return "", Wrap(CodeInternal, "read config file", err)
	}
	return string(data), nil
}

func currentConfigWorkspaceRoot() (string, error) {
	cwd, err := osGetwd()
	if err != nil {
		return "", Wrap(CodeInternal, "resolve current directory", err)
	}
	if workspace, err := ResolveInitWorkspace(cwd); err == nil {
		return workspace.WorkspaceRoot, nil
	}
	return "", nil
}

func configPathsForWorkspace(workspaceRoot string) []string {
	stateRoot, err := StateRoot()
	if err != nil {
		return nil
	}
	paths := []string{filepath.Join(stateRoot, "config.toml")}
	if workspaceRoot != "" {
		paths = append(paths,
			filepath.Join(workspaceRoot, ".orxtr", "config.toml"),
			filepath.Join(workspaceRoot, ".orxtr", "local.toml"),
		)
	}
	return paths
}

func resolveConfigLayerPath(layer, workspaceRoot string) (string, error) {
	switch strings.TrimSpace(layer) {
	case configLayerGlobal:
		stateRoot, err := StateRoot()
		if err != nil {
			return "", err
		}
		return filepath.Join(stateRoot, "config.toml"), nil
	case configLayerWorkspace:
		if strings.TrimSpace(workspaceRoot) == "" {
			return "", Wrap(CodeConfigInvalid, "workspace config requires running inside an initialized workspace", nil)
		}
		return filepath.Join(workspaceRoot, ".orxtr", "config.toml"), nil
	case configLayerLocal:
		if strings.TrimSpace(workspaceRoot) == "" {
			return "", Wrap(CodeConfigInvalid, "local config requires running inside an initialized workspace", nil)
		}
		return filepath.Join(workspaceRoot, ".orxtr", "local.toml"), nil
	default:
		return "", Wrap(CodeConfigInvalid, "config layer must be global, workspace, or local", nil)
	}
}

func parseConfigBool(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "yes", "y", "on", "enabled":
		return true, nil
	case "false", "no", "n", "off", "disabled":
		return false, nil
	default:
		return false, Wrap(CodeConfigInvalid, "boolean value must be true or false", nil)
	}
}

func parseConfigInt(value, key string, allowZero bool) (int, error) {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, Wrap(CodeConfigInvalid, key+" must be an integer", err)
	}
	if allowZero {
		if parsed < 0 {
			return 0, Wrap(CodeConfigInvalid, key+" must be >= 0", nil)
		}
		return parsed, nil
	}
	if parsed <= 0 {
		return 0, Wrap(CodeConfigInvalid, key+" must be > 0", nil)
	}
	return parsed, nil
}

func providerOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "codex", Value: ProviderCodex},
		{Label: "claude", Value: ProviderClaude},
		{Label: "copilot", Value: ProviderCopilot},
	}
}

func modeOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "inspect", Value: ModeInspect, Desc: "Read-only reasoning and inspection"},
		{Label: "mutate", Value: ModeMutate, Desc: "Code-writing and edits"},
	}
}

func boolOptions(trueLabel, falseLabel string) []interactiveOption {
	return []interactiveOption{
		{Label: trueLabel, Value: "true"},
		{Label: falseLabel, Value: "false"},
	}
}

func configAllowOutsideGitOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "Inherited / default", Value: "use_default", Desc: "Inherit from lower-precedence config or built-in default"},
		{Label: "Allowed", Value: "true"},
		{Label: "Blocked", Value: "false"},
	}
}

func stringPtr(value string) *string {
	v := value
	return &v
}

func intPtr(value int) *int {
	v := value
	return &v
}

type resolvedConfigEntry struct {
	Key    string
	Value  string
	Source string
}

func (a *App) renderResolvedConfig(resolved ResolvedConfig) {
	view := buildResolvedConfigTextView(resolved)
	fmt.Fprintln(a.stdout, "Sources")
	for _, layer := range view.Locations.Layers {
		fmt.Fprintf(a.stdout, "  %s %s\n", layer.Name, configSourceDisplay(layer))
	}
	fmt.Fprintln(a.stdout)
	fmt.Fprintln(a.stdout, "Effective Config")
	for _, item := range view.Entries {
		fmt.Fprintf(a.stdout, "  %s = %s (%s)\n", item.Key, item.Value, item.Source)
	}
}

func buildConfigLocationView(workspaceRoot string, precedence []ConfigLayer) configLocationView {
	view := configLocationView{
		WorkspaceRoot: workspaceRoot,
		Layers:        make([]configLocationLine, 0, len(precedence)),
	}
	for _, layer := range precedence {
		state := "inactive"
		if layer.Applied {
			state = "applied"
		}
		view.Layers = append(view.Layers, configLocationLine{
			Name:  layer.Name,
			Path:  displayPath(layer.Path),
			State: state,
		})
	}
	return view
}

func buildResolvedConfigTextView(resolved ResolvedConfig) resolvedConfigTextView {
	return resolvedConfigTextView{
		Locations: buildConfigLocationView("", resolved.Precedence),
		Entries:   resolvedConfigEntries(resolved),
	}
}

func buildResolvedConfigScreenPage(view resolvedConfigTextView) screenInteractivePage {
	summary := []string{}
	for _, layer := range view.Locations.Layers {
		summary = append(summary, fmt.Sprintf("%s %s", layer.Name, configSourceDisplay(layer)))
	}
	body := make([]string, 0, len(view.Entries))
	for _, item := range view.Entries {
		body = append(body, fmt.Sprintf("%s = %s (%s)", item.Key, item.Value, item.Source))
	}
	return screenInteractivePage{
		Title:        "Resolved config",
		SummaryTitle: "Sources",
		SummaryLines: summary,
		BodyTitle:    "Effective Config",
		BodyLines:    body,
		FooterTitle:  "Close",
		FooterLines:  screenDismissFooter(true),
	}
}

func configSourceDisplay(layer configLocationLine) string {
	value := strings.TrimSpace(layer.Path)
	if value == "" {
		value = configSourceDescription(layer.Name)
	}
	if layer.State == "inactive" {
		return value + " (inactive)"
	}
	return value
}

func configSourceDescription(name string) string {
	switch strings.TrimSpace(name) {
	case "default":
		return "built-in defaults"
	case "env":
		return "ORXTR_* environment overrides"
	case "cli":
		return "command-line overrides"
	default:
		return name
	}
}

func (a *App) renderAskPreview(preview *AskPreview, jsonOut bool) {
	if jsonOut {
		_ = a.writeJSON(preview)
		return
	}
	fmt.Fprintf(a.stdout, "provider: %s\n", preview.Provider)
	fmt.Fprintf(a.stdout, "mode: %s\n", preview.Mode)
	fmt.Fprintf(a.stdout, "rule set: %s\n", preview.RuleSet)
	fmt.Fprintf(a.stdout, "context mode: %s\n", preview.ContextMode)
	if preview.Model != "" {
		fmt.Fprintf(a.stdout, "model: %s\n", preview.Model)
	}
	if preview.Effort != "" {
		fmt.Fprintf(a.stdout, "effort: %s\n", preview.Effort)
	}
	fmt.Fprintf(a.stdout, "workspace root: %s\n", preview.WorkspaceRoot)
	fmt.Fprintf(a.stdout, "allow outside git: %t\n", preview.AllowOutsideGit)
	fmt.Fprintf(a.stdout, "auto-continue: %t\n", preview.AutoContinue)
	fmt.Fprintf(a.stdout, "auto-continue limit: %d\n", preview.AutoContinueLimit)
	fmt.Fprintf(a.stdout, "run timeout seconds: %d\n", preview.RunTimeoutSeconds)
	fmt.Fprintf(a.stdout, "prompt bytes: %d\n", preview.PromptBytes)
	fmt.Fprintf(a.stdout, "rules bytes: %d\n", preview.RulesBytes)
	fmt.Fprintf(a.stdout, "context bytes: %d\n", preview.ContextBytes)
	fmt.Fprintf(a.stdout, "compiled bytes: %d\n", preview.CompiledBytes)
	fmt.Fprintf(a.stdout, "prompt hash: %s\n", preview.PromptHash)
	if len(preview.NativeInstructions) > 0 {
		fmt.Fprintf(a.stdout, "native instruction paths: %s\n", strings.Join(preview.NativeInstructions, ", "))
	}
	if len(preview.Warnings) > 0 {
		fmt.Fprintln(a.stdout)
		fmt.Fprintln(a.stdout, "warnings:")
		for _, warning := range preview.Warnings {
			fmt.Fprintf(a.stdout, "- %s\n", warning)
		}
	}
	fmt.Fprintln(a.stdout)
	fmt.Fprintln(a.stdout, "compiled prompt:")
	fmt.Fprintln(a.stdout, preview.CompiledPrompt)
}

func resolvedConfigEntries(resolved ResolvedConfig) []resolvedConfigEntry {
	cfg := resolved.Config
	sourceLabel := func(key string) string {
		if source, ok := resolved.ValueSource[key]; ok {
			return source.Layer
		}
		return ""
	}
	return []resolvedConfigEntry{
		{Key: "default_provider", Value: quoted(cfg.DefaultProvider), Source: sourceLabel("default_provider")},
		{Key: "default_rule_set", Value: quoted(cfg.DefaultRuleSet), Source: sourceLabel("default_rule_set")},
		{Key: "context_mode", Value: quoted(cfg.ContextMode), Source: sourceLabel("context_mode")},
		{Key: "allow_native_project_instructions", Value: quoted(cfg.AllowNativeProjectInstructions), Source: sourceLabel("allow_native_project_instructions")},
		{Key: "mission_defaults.max_auto_continue", Value: fmt.Sprintf("%d", cfg.MissionDefaults.MaxAutoContinue), Source: sourceLabel("mission_defaults.max_auto_continue")},
		{Key: "mission_defaults.token_budget_total", Value: fmt.Sprintf("%d", cfg.MissionDefaults.TokenBudgetTotal), Source: sourceLabel("mission_defaults.token_budget_total")},
		{Key: "stall_timeout_seconds", Value: fmt.Sprintf("%d", cfg.StallTimeoutSeconds), Source: sourceLabel("stall_timeout_seconds")},
		{Key: "stall_recovery_grace_seconds", Value: fmt.Sprintf("%d", cfg.StallRecoveryGraceSeconds), Source: sourceLabel("stall_recovery_grace_seconds")},
		{Key: "run_timeout_seconds", Value: fmt.Sprintf("%d", cfg.RunTimeoutSeconds), Source: sourceLabel("run_timeout_seconds")},
		{Key: "heartbeat_interval_seconds", Value: fmt.Sprintf("%d", cfg.HeartbeatIntervalSeconds), Source: sourceLabel("heartbeat_interval_seconds")},
		{Key: "retention_days", Value: fmt.Sprintf("%d", cfg.RetentionDays), Source: sourceLabel("retention_days")},
		{Key: "execution_policy.allow_outside_git", Value: fmt.Sprintf("%t", cfg.ExecutionPolicy.AllowOutsideGit), Source: sourceLabel("execution_policy.allow_outside_git")},
		{Key: "providers.codex.command", Value: quoted(cfg.Providers.Codex.Command), Source: sourceLabel("providers.codex.command")},
		{Key: "providers.codex.model", Value: quoted(cfg.Providers.Codex.Model), Source: sourceLabel("providers.codex.model")},
		{Key: "providers.codex.effort", Value: quoted(cfg.Providers.Codex.Effort), Source: sourceLabel("providers.codex.effort")},
		{Key: "providers.codex.sandbox_inspect", Value: quoted(cfg.Providers.Codex.SandboxInspect), Source: sourceLabel("providers.codex.sandbox_inspect")},
		{Key: "providers.codex.sandbox_mutate", Value: quoted(cfg.Providers.Codex.SandboxMutate), Source: sourceLabel("providers.codex.sandbox_mutate")},
		{Key: "providers.codex.approval", Value: quoted(cfg.Providers.Codex.Approval), Source: sourceLabel("providers.codex.approval")},
		{Key: "providers.claude.command", Value: quoted(cfg.Providers.Claude.Command), Source: sourceLabel("providers.claude.command")},
		{Key: "providers.claude.model", Value: quoted(cfg.Providers.Claude.Model), Source: sourceLabel("providers.claude.model")},
		{Key: "providers.claude.effort", Value: quoted(cfg.Providers.Claude.Effort), Source: sourceLabel("providers.claude.effort")},
		{Key: "providers.claude.permission_inspect", Value: quoted(cfg.Providers.Claude.PermissionInspect), Source: sourceLabel("providers.claude.permission_inspect")},
		{Key: "providers.claude.permission_mutate", Value: quoted(cfg.Providers.Claude.PermissionMutate), Source: sourceLabel("providers.claude.permission_mutate")},
		{Key: "providers.claude.allowed_tools_inspect", Value: jsonString(cfg.Providers.Claude.AllowedToolsInspect), Source: sourceLabel("providers.claude.allowed_tools_inspect")},
		{Key: "providers.copilot.command", Value: quoted(cfg.Providers.Copilot.Command), Source: sourceLabel("providers.copilot.command")},
		{Key: "providers.copilot.model", Value: quoted(cfg.Providers.Copilot.Model), Source: sourceLabel("providers.copilot.model")},
		{Key: "providers.copilot.effort", Value: quoted(cfg.Providers.Copilot.Effort), Source: sourceLabel("providers.copilot.effort")},
		{Key: "context.include_git", Value: fmt.Sprintf("%t", cfg.Context.IncludeGit), Source: sourceLabel("context.include_git")},
		{Key: "context.include_shell", Value: fmt.Sprintf("%t", cfg.Context.IncludeShell), Source: sourceLabel("context.include_shell")},
		{Key: "context.max_git_paths", Value: fmt.Sprintf("%d", cfg.Context.MaxGitPaths), Source: sourceLabel("context.max_git_paths")},
		{Key: "ui.color", Value: quoted(cfg.UI.Color), Source: sourceLabel("ui.color")},
		{Key: "ui.verbose_provider_stderr", Value: fmt.Sprintf("%t", cfg.UI.VerboseProviderStderr), Source: sourceLabel("ui.verbose_provider_stderr")},
		{Key: "ui.notify_level", Value: quoted(cfg.UI.NotifyLevel), Source: sourceLabel("ui.notify_level")},
		{Key: "ui.notify_command", Value: quoted(cfg.UI.NotifyCommand), Source: sourceLabel("ui.notify_command")},
		{Key: "evaluator.enabled", Value: fmt.Sprintf("%t", cfg.Evaluator.Enabled), Source: sourceLabel("evaluator.enabled")},
		{Key: "evaluator.provider", Value: quoted(cfg.Evaluator.Provider), Source: sourceLabel("evaluator.provider")},
		{Key: "evaluator.model", Value: quoted(cfg.Evaluator.Model), Source: sourceLabel("evaluator.model")},
		{Key: "evaluator.effort", Value: quoted(cfg.Evaluator.Effort), Source: sourceLabel("evaluator.effort")},
		{Key: "evaluator.timeout_seconds", Value: fmt.Sprintf("%d", cfg.Evaluator.TimeoutSeconds), Source: sourceLabel("evaluator.timeout_seconds")},
		{Key: "evaluator.post_run.enabled", Value: fmt.Sprintf("%t", cfg.Evaluator.PostRun.Enabled), Source: sourceLabel("evaluator.post_run.enabled")},
		{Key: "evaluator.phase_completion.enabled", Value: fmt.Sprintf("%t", cfg.Evaluator.PhaseCompletion.Enabled), Source: sourceLabel("evaluator.phase_completion.enabled")},
		{Key: "evaluator.gate_triage.enabled", Value: fmt.Sprintf("%t", cfg.Evaluator.GateTriage.Enabled), Source: sourceLabel("evaluator.gate_triage.enabled")},
		{Key: "evaluator.conflict_triage.enabled", Value: fmt.Sprintf("%t", cfg.Evaluator.ConflictTriage.Enabled), Source: sourceLabel("evaluator.conflict_triage.enabled")},
		{Key: "evaluator.failure_triage.enabled", Value: fmt.Sprintf("%t", cfg.Evaluator.FailureTriage.Enabled), Source: sourceLabel("evaluator.failure_triage.enabled")},
		{Key: "evaluator.stall_recovery.enabled", Value: fmt.Sprintf("%t", cfg.Evaluator.StallRecovery.Enabled), Source: sourceLabel("evaluator.stall_recovery.enabled")},
	}
}

func quoted(value string) string {
	return fmt.Sprintf("%q", value)
}

func jsonString(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(data)
}
