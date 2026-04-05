package configx

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/mssoftjp/orxtr/internal/catalog"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/permx"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type Overrides struct {
	DefaultProvider string
	DefaultRuleSet  string
	ContextMode     string
	Model           string
	AllowOutsideGit *bool
	VerboseProvider *bool
}

type FileConfig struct {
	// SYNC: keep partialHasValues in sync with this struct and all nested config structs.
	DefaultProvider                *string              `toml:"default_provider"`
	DefaultRuleSet                 *string              `toml:"default_rule_set"`
	ContextMode                    *string              `toml:"context_mode"`
	AllowNativeProjectInstructions *string              `toml:"allow_native_project_instructions"`
	MissionDefaults                *FileMissionDefaults `toml:"mission_defaults"`
	StallTimeoutSeconds            *int                 `toml:"stall_timeout_seconds"`
	StallRecoveryGraceSeconds      *int                 `toml:"stall_recovery_grace_seconds"`
	RunTimeoutSeconds              *int                 `toml:"run_timeout_seconds"`
	HeartbeatIntervalSeconds       *int                 `toml:"heartbeat_interval_seconds"`
	RetentionDays                  *int                 `toml:"retention_days"`
	ExecutionPolicy                *FileExecutionPolicy `toml:"execution_policy"`
	Providers                      *FileProviders       `toml:"providers"`
	Context                        *FileContextConfig   `toml:"context"`
	UI                             *FileUIConfig        `toml:"ui"`
	Evaluator                      *FileEvaluatorConfig `toml:"evaluator"`
}

type FileExecutionPolicy struct {
	AllowOutsideGit *bool `toml:"allow_outside_git"`
}

type FileMissionDefaults struct {
	MaxAutoContinue  *int `toml:"max_auto_continue"`
	TokenBudgetTotal *int `toml:"token_budget_total"`
}

type FileProviders struct {
	Codex   *FileCodexProviderConfig   `toml:"codex"`
	Claude  *FileClaudeProviderConfig  `toml:"claude"`
	Copilot *FileCopilotProviderConfig `toml:"copilot"`
}

type FileCodexProviderConfig struct {
	Command        *string `toml:"command"`
	Model          *string `toml:"model"`
	Effort         *string `toml:"effort"`
	SandboxInspect *string `toml:"sandbox_inspect"`
	SandboxMutate  *string `toml:"sandbox_mutate"`
	Approval       *string `toml:"approval"`
}

type FileClaudeProviderConfig struct {
	Command             *string   `toml:"command"`
	Model               *string   `toml:"model"`
	Effort              *string   `toml:"effort"`
	PermissionInspect   *string   `toml:"permission_inspect"`
	PermissionMutate    *string   `toml:"permission_mutate"`
	AllowedToolsInspect *[]string `toml:"allowed_tools_inspect"`
	AllowedToolsMutate  *[]string `toml:"allowed_tools_mutate"`
}

type FileCopilotProviderConfig struct {
	Command *string `toml:"command"`
	Model   *string `toml:"model"`
	Effort  *string `toml:"effort"`
}

type FileContextConfig struct {
	IncludeGit   *bool `toml:"include_git"`
	IncludeShell *bool `toml:"include_shell"`
	MaxGitPaths  *int  `toml:"max_git_paths"`
}

type FileUIConfig struct {
	Color                 *string `toml:"color"`
	VerboseProviderStderr *bool   `toml:"verbose_provider_stderr"`
	NotifyLevel           *string `toml:"notify_level"`
	NotifyCommand         *string `toml:"notify_command"`
}

type FileEvaluatorConfig struct {
	Enabled         *bool                `toml:"enabled"`
	Provider        *string              `toml:"provider"`
	Model           *string              `toml:"model"`
	Effort          *string              `toml:"effort"`
	TimeoutSeconds  *int                 `toml:"timeout_seconds"`
	PostRun         *FileEvaluatorToggle `toml:"post_run"`
	PhaseCompletion *FileEvaluatorToggle `toml:"phase_completion"`
	GateTriage      *FileEvaluatorToggle `toml:"gate_triage"`
	ConflictTriage  *FileEvaluatorToggle `toml:"conflict_triage"`
	FailureTriage   *FileEvaluatorToggle `toml:"failure_triage"`
	StallRecovery   *FileEvaluatorToggle `toml:"stall_recovery"`
}

type FileEvaluatorToggle struct {
	Enabled *bool `toml:"enabled"`
}

type ConfigLayer struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Applied bool   `json:"applied"`
}

type ConfigValueSource struct {
	Layer  string `json:"layer"`
	Detail string `json:"detail,omitempty"`
	Path   string `json:"path,omitempty"`
}

type ResolvedConfig struct {
	Config      schema.Config                `json:"config"`
	Precedence  []ConfigLayer                `json:"precedence"`
	ValueSource map[string]ConfigValueSource `json:"value_source"`
}

func Default() schema.Config {
	return schema.Config{
		DefaultProvider:                schema.ProviderCodex,
		DefaultRuleSet:                 "base",
		ContextMode:                    "auto",
		AllowNativeProjectInstructions: "warn",
		MissionDefaults:                schema.MissionDefaults{},
		StallTimeoutSeconds:            300,
		StallRecoveryGraceSeconds:      60,
		RunTimeoutSeconds:              0,
		HeartbeatIntervalSeconds:       1,
		RetentionDays:                  30,
		ExecutionPolicy: schema.ExecutionPolicy{
			AllowOutsideGit: false,
		},
		Providers: schema.Providers{
			Codex: schema.CodexProviderConfig{
				Command:        "codex",
				Model:          "",
				Effort:         "",
				SandboxInspect: "read-only",
				SandboxMutate:  "workspace-write",
				Approval:       "never",
			},
			Claude: schema.ClaudeProviderConfig{
				Command:             "claude",
				Model:               "",
				Effort:              "",
				PermissionInspect:   "dontAsk",
				PermissionMutate:    "dontAsk",
				AllowedToolsInspect: permx.ClaudeAllowedToolsForCapabilities(permx.DefaultCapabilitiesForMode(schema.ModeInspect)),
				AllowedToolsMutate:  permx.ClaudeAllowedToolsForCapabilities(permx.DefaultCapabilitiesForMode(schema.ModeMutate)),
			},
			Copilot: schema.CopilotProviderConfig{
				Command: "copilot",
				Model:   "",
				Effort:  "",
			},
		},
		Context: schema.ContextConfig{
			IncludeGit:   true,
			IncludeShell: true,
			MaxGitPaths:  100,
		},
		UI: schema.UIConfig{
			Color:                 "auto",
			VerboseProviderStderr: false,
			NotifyLevel:           "default",
			NotifyCommand:         "",
		},
		Evaluator: schema.EvaluatorConfig{
			Enabled:        true,
			Provider:       schema.ProviderCodex,
			Model:          "",
			Effort:         "high",
			TimeoutSeconds: 300,
			PostRun: schema.EvaluatorToggle{
				Enabled: true,
			},
			PhaseCompletion: schema.EvaluatorToggle{
				Enabled: true,
			},
			GateTriage: schema.EvaluatorToggle{
				Enabled: true,
			},
			ConflictTriage: schema.EvaluatorToggle{
				Enabled: true,
			},
			FailureTriage: schema.EvaluatorToggle{
				Enabled: true,
			},
			StallRecovery: schema.EvaluatorToggle{
				Enabled: true,
			},
		},
	}
}

func Load(paths []string, overrides Overrides) (schema.Config, error) {
	resolved, err := LoadResolved(paths, overrides)
	if err != nil {
		return schema.Config{}, err
	}
	return resolved.Config, nil
}

func LoadResolved(paths []string, overrides Overrides) (ResolvedConfig, error) {
	if _, ok := lookupEnvTrimmed("ORXTR_MODE"); ok {
		return ResolvedConfig{}, deprecatedModeConfigError("ORXTR_MODE is deprecated; remove it and pass --mode to `orxtr ask`/`orxtr attach`, and set mode explicitly on each mission phase")
	}
	cfg := Default()
	sources := defaultValueSources()
	precedence := []ConfigLayer{
		{Name: "default", Applied: true},
	}
	for _, path := range paths {
		if !pathExists(path) {
			precedence = append(precedence, ConfigLayer{Name: classifyConfigLayer(path), Path: path})
			continue
		}
		partial, err := LoadPartial(path)
		if err != nil {
			return ResolvedConfig{}, err
		}
		Merge(&cfg, partial)
		layer := ConfigLayer{Name: classifyConfigLayer(path), Path: path, Applied: partialHasValues(partial)}
		precedence = append(precedence, layer)
		recordFileSources(sources, partial, layer)
	}
	envApplied := applyEnvOverrides(&cfg, sources)
	precedence = append(precedence, ConfigLayer{Name: "env", Applied: envApplied})
	cliApplied := applyCLIOverrides(&cfg, overrides, sources)
	precedence = append(precedence, ConfigLayer{Name: "cli", Applied: cliApplied})
	if err := Validate(cfg); err != nil {
		return ResolvedConfig{}, err
	}
	return ResolvedConfig{
		Config:      cfg,
		Precedence:  precedence,
		ValueSource: sources,
	}, nil
}

func applyCLIOverrides(cfg *schema.Config, overrides Overrides, sources map[string]ConfigValueSource) bool {
	applied := false
	if overrides.DefaultProvider != "" {
		cfg.DefaultProvider = overrides.DefaultProvider
		sources["default_provider"] = ConfigValueSource{Layer: "cli", Detail: "--provider"}
		applied = true
	}
	if overrides.DefaultRuleSet != "" {
		cfg.DefaultRuleSet = overrides.DefaultRuleSet
		sources["default_rule_set"] = ConfigValueSource{Layer: "cli", Detail: "--rule-set"}
		applied = true
	}
	if overrides.ContextMode != "" {
		cfg.ContextMode = overrides.ContextMode
		sources["context_mode"] = ConfigValueSource{Layer: "cli", Detail: "--context"}
		applied = true
	}
	if overrides.Model != "" {
		if applyActiveProviderModel(cfg, overrides.Model) {
			recordActiveProviderSettingSource(sources, cfg.DefaultProvider, "model", ConfigValueSource{Layer: "cli", Detail: "--model"})
			applied = true
		}
	}
	if overrides.AllowOutsideGit != nil {
		cfg.ExecutionPolicy.AllowOutsideGit = *overrides.AllowOutsideGit
		sources["execution_policy.allow_outside_git"] = ConfigValueSource{Layer: "cli", Detail: "--allow-outside-git"}
		applied = true
	}
	if overrides.VerboseProvider != nil {
		cfg.UI.VerboseProviderStderr = *overrides.VerboseProvider
		sources["ui.verbose_provider_stderr"] = ConfigValueSource{Layer: "cli", Detail: "--verbose-provider-stderr"}
		applied = true
	}
	return applied
}

func applyActiveProviderModel(cfg *schema.Config, model string) bool {
	return applyProviderModel(cfg, cfg.DefaultProvider, model)
}

func applyActiveProviderEffort(cfg *schema.Config, effort string) bool {
	return applyProviderEffort(cfg, cfg.DefaultProvider, effort)
}

func applyProviderModel(cfg *schema.Config, providerName, model string) bool {
	if cfg == nil {
		return false
	}
	model = strings.TrimSpace(model)
	switch strings.TrimSpace(providerName) {
	case schema.ProviderCodex:
		cfg.Providers.Codex.Model = model
	case schema.ProviderClaude:
		cfg.Providers.Claude.Model = model
	case schema.ProviderCopilot:
		cfg.Providers.Copilot.Model = model
	default:
		return false
	}
	return true
}

func applyProviderEffort(cfg *schema.Config, providerName, effort string) bool {
	if cfg == nil {
		return false
	}
	effort = strings.TrimSpace(effort)
	switch strings.TrimSpace(providerName) {
	case schema.ProviderCodex:
		cfg.Providers.Codex.Effort = effort
	case schema.ProviderClaude:
		cfg.Providers.Claude.Effort = effort
	case schema.ProviderCopilot:
		cfg.Providers.Copilot.Effort = effort
	default:
		return false
	}
	return true
}

func recordActiveProviderSettingSource(sources map[string]ConfigValueSource, providerName, setting string, source ConfigValueSource) {
	if sources == nil {
		return
	}
	var key string
	switch strings.TrimSpace(providerName) {
	case schema.ProviderCodex:
		key = "providers.codex." + setting
	case schema.ProviderClaude:
		key = "providers.claude." + setting
	case schema.ProviderCopilot:
		key = "providers.copilot." + setting
	default:
		return
	}
	sources[key] = source
}

func LoadPartial(path string) (FileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return FileConfig{}, errs.Wrap(errs.CodeConfigInvalid, "read config file", err)
	}
	if err := rejectDeprecatedConfigKeys(data); err != nil {
		return FileConfig{}, err
	}
	var partial FileConfig
	if err := toml.Unmarshal(data, &partial); err != nil {
		return FileConfig{}, errs.Wrap(errs.CodeConfigInvalid, "parse config file", err)
	}
	return partial, nil
}

func Merge(dst *schema.Config, partial FileConfig) {
	if partial.DefaultProvider != nil {
		dst.DefaultProvider = *partial.DefaultProvider
	}
	if partial.DefaultRuleSet != nil {
		dst.DefaultRuleSet = *partial.DefaultRuleSet
	}
	if partial.ContextMode != nil {
		dst.ContextMode = *partial.ContextMode
	}
	if partial.AllowNativeProjectInstructions != nil {
		dst.AllowNativeProjectInstructions = *partial.AllowNativeProjectInstructions
	}
	if partial.MissionDefaults != nil {
		if partial.MissionDefaults.MaxAutoContinue != nil {
			dst.MissionDefaults.MaxAutoContinue = *partial.MissionDefaults.MaxAutoContinue
		}
		if partial.MissionDefaults.TokenBudgetTotal != nil {
			dst.MissionDefaults.TokenBudgetTotal = *partial.MissionDefaults.TokenBudgetTotal
		}
	}
	if partial.StallTimeoutSeconds != nil {
		dst.StallTimeoutSeconds = *partial.StallTimeoutSeconds
	}
	if partial.StallRecoveryGraceSeconds != nil {
		dst.StallRecoveryGraceSeconds = *partial.StallRecoveryGraceSeconds
	}
	if partial.RunTimeoutSeconds != nil {
		dst.RunTimeoutSeconds = *partial.RunTimeoutSeconds
	}
	if partial.HeartbeatIntervalSeconds != nil {
		dst.HeartbeatIntervalSeconds = *partial.HeartbeatIntervalSeconds
	}
	if partial.RetentionDays != nil {
		dst.RetentionDays = *partial.RetentionDays
	}
	if partial.ExecutionPolicy != nil && partial.ExecutionPolicy.AllowOutsideGit != nil {
		dst.ExecutionPolicy.AllowOutsideGit = *partial.ExecutionPolicy.AllowOutsideGit
	}
	if partial.Providers != nil && partial.Providers.Codex != nil {
		src := partial.Providers.Codex
		if src.Command != nil {
			dst.Providers.Codex.Command = *src.Command
		}
		if src.Model != nil {
			dst.Providers.Codex.Model = *src.Model
		}
		if src.Effort != nil {
			dst.Providers.Codex.Effort = *src.Effort
		}
		if src.SandboxInspect != nil {
			dst.Providers.Codex.SandboxInspect = *src.SandboxInspect
			dst.Providers.Codex.SandboxInspectConfigured = true
		}
		if src.SandboxMutate != nil {
			dst.Providers.Codex.SandboxMutate = *src.SandboxMutate
			dst.Providers.Codex.SandboxMutateConfigured = true
		}
		if src.Approval != nil {
			dst.Providers.Codex.Approval = *src.Approval
		}
	}
	if partial.Providers != nil && partial.Providers.Claude != nil {
		src := partial.Providers.Claude
		if src.Command != nil {
			dst.Providers.Claude.Command = *src.Command
		}
		if src.Model != nil {
			dst.Providers.Claude.Model = *src.Model
		}
		if src.Effort != nil {
			dst.Providers.Claude.Effort = *src.Effort
		}
		if src.PermissionInspect != nil {
			dst.Providers.Claude.PermissionInspect = *src.PermissionInspect
		}
		if src.PermissionMutate != nil {
			dst.Providers.Claude.PermissionMutate = *src.PermissionMutate
		}
		if src.AllowedToolsInspect != nil {
			dst.Providers.Claude.AllowedToolsInspect = append([]string(nil), (*src.AllowedToolsInspect)...)
			dst.Providers.Claude.AllowedToolsInspectConfigured = true
		}
		if src.AllowedToolsMutate != nil {
			dst.Providers.Claude.AllowedToolsMutate = append([]string(nil), (*src.AllowedToolsMutate)...)
			dst.Providers.Claude.AllowedToolsMutateConfigured = true
		}
	}
	if partial.Providers != nil && partial.Providers.Copilot != nil {
		src := partial.Providers.Copilot
		if src.Command != nil {
			dst.Providers.Copilot.Command = *src.Command
		}
		if src.Model != nil {
			dst.Providers.Copilot.Model = *src.Model
		}
		if src.Effort != nil {
			dst.Providers.Copilot.Effort = *src.Effort
		}
	}
	if partial.Context != nil {
		if partial.Context.IncludeGit != nil {
			dst.Context.IncludeGit = *partial.Context.IncludeGit
		}
		if partial.Context.IncludeShell != nil {
			dst.Context.IncludeShell = *partial.Context.IncludeShell
		}
		if partial.Context.MaxGitPaths != nil {
			dst.Context.MaxGitPaths = *partial.Context.MaxGitPaths
		}
	}
	if partial.UI != nil {
		if partial.UI.Color != nil {
			dst.UI.Color = *partial.UI.Color
		}
		if partial.UI.VerboseProviderStderr != nil {
			dst.UI.VerboseProviderStderr = *partial.UI.VerboseProviderStderr
		}
		if partial.UI.NotifyLevel != nil {
			dst.UI.NotifyLevel = *partial.UI.NotifyLevel
		}
		if partial.UI.NotifyCommand != nil {
			dst.UI.NotifyCommand = *partial.UI.NotifyCommand
		}
	}
	if partial.Evaluator != nil {
		ApplyEvaluatorOverride(dst, &schema.EvaluatorConfigOverride{
			Enabled:         partial.Evaluator.Enabled,
			Provider:        partial.Evaluator.Provider,
			Model:           partial.Evaluator.Model,
			Effort:          partial.Evaluator.Effort,
			TimeoutSeconds:  partial.Evaluator.TimeoutSeconds,
			PostRun:         fileEvaluatorToggleToOverride(partial.Evaluator.PostRun),
			PhaseCompletion: fileEvaluatorToggleToOverride(partial.Evaluator.PhaseCompletion),
			GateTriage:      fileEvaluatorToggleToOverride(partial.Evaluator.GateTriage),
			ConflictTriage:  fileEvaluatorToggleToOverride(partial.Evaluator.ConflictTriage),
			FailureTriage:   fileEvaluatorToggleToOverride(partial.Evaluator.FailureTriage),
			StallRecovery:   fileEvaluatorToggleToOverride(partial.Evaluator.StallRecovery),
		})
	}
}

func ApplyEvaluatorOverride(dst *schema.Config, override *schema.EvaluatorConfigOverride) {
	if dst == nil || override == nil {
		return
	}
	if override.Enabled != nil {
		dst.Evaluator.Enabled = true
		dst.Evaluator.EnabledExplicit = true
	}
	if override.Provider != nil {
		dst.Evaluator.Provider = *override.Provider
		dst.Evaluator.ProviderExplicit = true
	}
	if override.Model != nil {
		dst.Evaluator.Model = *override.Model
	}
	if override.Effort != nil {
		dst.Evaluator.Effort = *override.Effort
	}
	if override.TimeoutSeconds != nil {
		dst.Evaluator.TimeoutSeconds = *override.TimeoutSeconds
	}
	if override.PostRun != nil && override.PostRun.Enabled != nil {
		dst.Evaluator.PostRun.Enabled = *override.PostRun.Enabled
	}
	if override.PhaseCompletion != nil && override.PhaseCompletion.Enabled != nil {
		dst.Evaluator.PhaseCompletion.Enabled = *override.PhaseCompletion.Enabled
	}
	if override.GateTriage != nil && override.GateTriage.Enabled != nil {
		dst.Evaluator.GateTriage.Enabled = *override.GateTriage.Enabled
	}
	if override.ConflictTriage != nil && override.ConflictTriage.Enabled != nil {
		dst.Evaluator.ConflictTriage.Enabled = *override.ConflictTriage.Enabled
	}
	if override.FailureTriage != nil && override.FailureTriage.Enabled != nil {
		dst.Evaluator.FailureTriage.Enabled = *override.FailureTriage.Enabled
	}
	if override.StallRecovery != nil && override.StallRecovery.Enabled != nil {
		dst.Evaluator.StallRecovery.Enabled = *override.StallRecovery.Enabled
	}
}

func ApplyMissionEvaluatorDefaults(dst *schema.Config, override *schema.EvaluatorConfigOverride, providerHint string) {
	if dst == nil {
		return
	}
	dst.Evaluator = ResolveMissionEvaluator(*dst, override, PhaseProviderHint(providerHint)).Config
}

func fileEvaluatorToggleToOverride(toggle *FileEvaluatorToggle) *schema.EvaluatorToggleOverride {
	if toggle == nil {
		return nil
	}
	return &schema.EvaluatorToggleOverride{Enabled: toggle.Enabled}
}

func Validate(cfg schema.Config) error {
	switch cfg.DefaultProvider {
	case schema.ProviderCodex, schema.ProviderClaude, schema.ProviderCopilot:
	default:
		return errs.Wrap(errs.CodeConfigInvalid, "default_provider must be codex, claude, or copilot", nil)
	}
	switch cfg.ContextMode {
	case "auto", "minimal", "none":
	default:
		return errs.Wrap(errs.CodeConfigInvalid, "context_mode must be auto, minimal, or none", nil)
	}
	switch cfg.AllowNativeProjectInstructions {
	case "warn", "error", "ignore":
	default:
		return errs.Wrap(errs.CodeConfigInvalid, "allow_native_project_instructions must be warn, error, or ignore", nil)
	}
	if cfg.MissionDefaults.MaxAutoContinue < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, "mission_defaults.max_auto_continue must be >= 0", nil)
	}
	if cfg.MissionDefaults.TokenBudgetTotal < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, "mission_defaults.token_budget_total must be >= 0", nil)
	}
	if cfg.StallTimeoutSeconds <= 0 || cfg.StallRecoveryGraceSeconds < 0 || cfg.HeartbeatIntervalSeconds <= 0 || cfg.RetentionDays < 0 || cfg.RunTimeoutSeconds < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, "timeouts and retention must be positive", nil)
	}
	if cfg.Context.MaxGitPaths <= 0 {
		return errs.Wrap(errs.CodeConfigInvalid, "context.max_git_paths must be positive", nil)
	}
	if cfg.Providers.Codex.Command == "" {
		return errs.Wrap(errs.CodeConfigInvalid, "providers.codex.command is required", nil)
	}
	if _, err := normalizeProviderEffort(schema.ProviderCodex, cfg.Providers.Codex.Effort); err != nil {
		return errs.Wrap(errs.CodeConfigInvalid, "providers.codex.effort "+err.Error(), nil)
	}
	if cfg.Providers.Codex.Approval != "never" {
		return errs.Wrap(errs.CodeConfigInvalid, "providers.codex.approval must be never", nil)
	}
	if cfg.Providers.Codex.SandboxInspect == "" || cfg.Providers.Codex.SandboxMutate == "" {
		return errs.Wrap(errs.CodeConfigInvalid, "codex sandbox modes are required", nil)
	}
	if cfg.Providers.Claude.Command == "" {
		return errs.Wrap(errs.CodeConfigInvalid, "providers.claude.command is required", nil)
	}
	if _, err := normalizeProviderEffort(schema.ProviderClaude, cfg.Providers.Claude.Effort); err != nil {
		return errs.Wrap(errs.CodeConfigInvalid, "providers.claude.effort "+err.Error(), nil)
	}
	switch cfg.Providers.Claude.PermissionInspect {
	case "acceptEdits", "bypassPermissions", "default", "dontAsk", "plan", "auto":
	default:
		return errs.Wrap(errs.CodeConfigInvalid, "providers.claude.permission_inspect is invalid", nil)
	}
	switch cfg.Providers.Claude.PermissionMutate {
	case "acceptEdits", "bypassPermissions", "default", "dontAsk", "plan", "auto":
	default:
		return errs.Wrap(errs.CodeConfigInvalid, "providers.claude.permission_mutate is invalid", nil)
	}
	if cfg.Providers.Copilot.Command == "" {
		return errs.Wrap(errs.CodeConfigInvalid, "providers.copilot.command is required", nil)
	}
	if _, err := normalizeProviderEffort(schema.ProviderCopilot, cfg.Providers.Copilot.Effort); err != nil {
		return errs.Wrap(errs.CodeConfigInvalid, "providers.copilot.effort "+err.Error(), nil)
	}
	switch cfg.UI.NotifyLevel {
	case "none", "required", "default", "verbose":
	default:
		return errs.Wrap(errs.CodeConfigInvalid, "ui.notify_level must be none, required, default, or verbose", nil)
	}
	if cfg.Evaluator.Provider == "" {
		return errs.Wrap(errs.CodeConfigInvalid, "evaluator.provider is required", nil)
	}
	switch cfg.Evaluator.Provider {
	case schema.ProviderCodex, schema.ProviderClaude:
	default:
		return errs.Wrap(errs.CodeConfigInvalid, "evaluator.provider must be codex or claude", nil)
	}
	if _, err := normalizeEvaluatorEffort("", cfg.Evaluator.Effort); err != nil {
		return errs.Wrap(errs.CodeConfigInvalid, "evaluator.effort "+err.Error(), nil)
	}
	if cfg.Evaluator.TimeoutSeconds <= 0 {
		return errs.Wrap(errs.CodeConfigInvalid, "evaluator.timeout_seconds must be positive", nil)
	}
	return nil
}

func normalizeEvaluatorEffort(provider, effort string) (string, error) {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch effort {
	case "":
		return "", nil
	case "mid":
		effort = "medium"
	case "low", "medium", "high", "xhigh", "max":
	default:
		return "", fmt.Errorf("must be low, medium, high, xhigh, max, or empty")
	}
	switch strings.TrimSpace(provider) {
	case "":
		return effort, nil
	case schema.ProviderClaude:
		if effort == "xhigh" {
			return "max", nil
		}
		return effort, nil
	case schema.ProviderCodex:
		if effort == "max" {
			return "xhigh", nil
		}
		switch effort {
		case "low", "medium", "high", "xhigh":
			return effort, nil
		default:
			return "", fmt.Errorf("must be low, medium, high, xhigh, or empty for provider codex")
		}
	default:
		return effort, nil
	}
}

func normalizeProviderEffort(provider, effort string) (string, error) {
	return schema.NormalizeProviderEffort(provider, effort)
}

func RenderDefaultWorkspaceConfig() []byte {
	codexModel := builtinProviderModel(schema.ProviderCodex, "mini")
	claudeModel := builtinProviderModel(schema.ProviderClaude, "mini")
	return []byte(fmt.Sprintf(`default_provider = "codex"
default_rule_set = "base"
context_mode = "auto"
allow_native_project_instructions = "warn"
stall_timeout_seconds = 300
stall_recovery_grace_seconds = 60
run_timeout_seconds = 0
heartbeat_interval_seconds = 1
retention_days = 30

[mission_defaults]
max_auto_continue = 3
# token_budget_total = 30000000

[execution_policy]
allow_outside_git = false

[providers.codex]
command = "codex"
model = %q
effort = "medium"
sandbox_inspect = "read-only"
sandbox_mutate = "workspace-write"
approval = "never"

[providers.claude]
command = "claude"
model = %q
effort = "medium"
permission_inspect = "dontAsk"
permission_mutate = "dontAsk"
allowed_tools_inspect = ["Read", "Grep", "Glob"]
allowed_tools_mutate = ["Read", "Grep", "Glob", "Edit", "Write", "Bash"]

[providers.copilot]
command = "copilot"

[context]
include_git = true
include_shell = true
max_git_paths = 100

[ui]
color = "auto"
verbose_provider_stderr = false
notify_level = "default"
# notify_command = ""

[evaluator]
enabled = true
provider = "codex"
model = ""
effort = "high"
timeout_seconds = 300

[evaluator.post_run]
enabled = true

[evaluator.phase_completion]
enabled = true

[evaluator.gate_triage]
enabled = true

[evaluator.conflict_triage]
enabled = true

[evaluator.failure_triage]
enabled = true

[evaluator.stall_recovery]
enabled = true
`, codexModel, claudeModel))
}

func builtinProviderModel(provider, tier string) string {
	entry, ok := catalog.MustBuiltin().FirstModelByTier(provider, tier)
	if !ok {
		panic(fmt.Sprintf("configx: missing built-in model for provider %q tier %q", provider, tier))
	}
	return entry.Value
}

func RenderDefaultWorkspaceLocalConfig() []byte {
	return []byte(`# Personal overrides for this workspace.
# This layer is optional. Leave it comment-only unless you need local-only settings.
#
# Example:
# [ui]
# notify_level = "default"
`)
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func applyEnvOverrides(cfg *schema.Config, sources map[string]ConfigValueSource) bool {
	applied := false
	if value, ok := lookupEnvTrimmed("ORXTR_PROVIDER"); ok {
		cfg.DefaultProvider = value
		sources["default_provider"] = ConfigValueSource{Layer: "env", Detail: "ORXTR_PROVIDER"}
		applied = true
	}
	if value, ok := lookupEnvTrimmed("ORXTR_RULE_SET"); ok {
		cfg.DefaultRuleSet = value
		sources["default_rule_set"] = ConfigValueSource{Layer: "env", Detail: "ORXTR_RULE_SET"}
		applied = true
	}
	if value, ok := lookupEnvTrimmed("ORXTR_MODEL"); ok {
		if applyActiveProviderModel(cfg, value) {
			recordActiveProviderSettingSource(sources, cfg.DefaultProvider, "model", ConfigValueSource{Layer: "env", Detail: "ORXTR_MODEL"})
			applied = true
		}
	}
	if value, ok := lookupEnvTrimmed("ORXTR_EFFORT"); ok {
		if applyActiveProviderEffort(cfg, value) {
			recordActiveProviderSettingSource(sources, cfg.DefaultProvider, "effort", ConfigValueSource{Layer: "env", Detail: "ORXTR_EFFORT"})
			applied = true
		}
	}
	return applied
}

func lookupEnvTrimmed(key string) (string, bool) {
	value, ok := os.LookupEnv(key)
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	return value, true
}

func classifyConfigLayer(path string) string {
	cleanPath := filepath.Clean(path)
	if stateRoot := defaultStateRoot(); stateRoot != "" && cleanPath == filepath.Join(stateRoot, "config.toml") {
		return "global"
	}
	switch {
	case strings.HasSuffix(cleanPath, string(os.PathSeparator)+"config.toml") && strings.Contains(cleanPath, string(os.PathSeparator)+".orxtr"+string(os.PathSeparator)):
		return "workspace"
	case strings.HasSuffix(cleanPath, string(os.PathSeparator)+"local.toml"):
		return "local"
	default:
		return "global"
	}
}

func defaultStateRoot() string {
	if env := os.Getenv("ORXTR_STATE_ROOT"); strings.TrimSpace(env) != "" {
		return filepath.Clean(env)
	}
	root, err := fsutil.StateRoot(os.UserHomeDir)
	if err != nil {
		return ""
	}
	return filepath.Clean(root)
}

func defaultValueSources() map[string]ConfigValueSource {
	sources := map[string]ConfigValueSource{}
	for _, key := range []string{
		"default_provider",
		"default_rule_set",
		"context_mode",
		"allow_native_project_instructions",
		"mission_defaults.max_auto_continue",
		"mission_defaults.token_budget_total",
		"stall_timeout_seconds",
		"stall_recovery_grace_seconds",
		"run_timeout_seconds",
		"heartbeat_interval_seconds",
		"retention_days",
		"execution_policy.allow_outside_git",
		"providers.codex.command",
		"providers.codex.model",
		"providers.codex.effort",
		"providers.codex.sandbox_inspect",
		"providers.codex.sandbox_mutate",
		"providers.codex.approval",
		"providers.claude.command",
		"providers.claude.model",
		"providers.claude.effort",
		"providers.claude.permission_inspect",
		"providers.claude.permission_mutate",
		"providers.claude.allowed_tools_inspect",
		"providers.claude.allowed_tools_mutate",
		"providers.copilot.command",
		"providers.copilot.model",
		"providers.copilot.effort",
		"context.include_git",
		"context.include_shell",
		"context.max_git_paths",
		"ui.color",
		"ui.verbose_provider_stderr",
		"ui.notify_level",
		"ui.notify_command",
		"evaluator.enabled",
		"evaluator.provider",
		"evaluator.model",
		"evaluator.effort",
		"evaluator.timeout_seconds",
		"evaluator.post_run.enabled",
		"evaluator.phase_completion.enabled",
		"evaluator.gate_triage.enabled",
		"evaluator.conflict_triage.enabled",
		"evaluator.failure_triage.enabled",
		"evaluator.stall_recovery.enabled",
	} {
		sources[key] = ConfigValueSource{Layer: "default"}
	}
	return sources
}

func recordFileSources(sources map[string]ConfigValueSource, partial FileConfig, layer ConfigLayer) {
	record := func(key string) {
		sources[key] = ConfigValueSource{Layer: layer.Name, Path: layer.Path}
	}
	if partial.DefaultProvider != nil {
		record("default_provider")
	}
	if partial.DefaultRuleSet != nil {
		record("default_rule_set")
	}
	if partial.ContextMode != nil {
		record("context_mode")
	}
	if partial.AllowNativeProjectInstructions != nil {
		record("allow_native_project_instructions")
	}
	if partial.MissionDefaults != nil {
		if partial.MissionDefaults.MaxAutoContinue != nil {
			record("mission_defaults.max_auto_continue")
		}
		if partial.MissionDefaults.TokenBudgetTotal != nil {
			record("mission_defaults.token_budget_total")
		}
	}
	if partial.StallTimeoutSeconds != nil {
		record("stall_timeout_seconds")
	}
	if partial.StallRecoveryGraceSeconds != nil {
		record("stall_recovery_grace_seconds")
	}
	if partial.RunTimeoutSeconds != nil {
		record("run_timeout_seconds")
	}
	if partial.HeartbeatIntervalSeconds != nil {
		record("heartbeat_interval_seconds")
	}
	if partial.RetentionDays != nil {
		record("retention_days")
	}
	if partial.ExecutionPolicy != nil && partial.ExecutionPolicy.AllowOutsideGit != nil {
		record("execution_policy.allow_outside_git")
	}
	if partial.Providers != nil && partial.Providers.Codex != nil {
		src := partial.Providers.Codex
		if src.Command != nil {
			record("providers.codex.command")
		}
		if src.Model != nil {
			record("providers.codex.model")
		}
		if src.Effort != nil {
			record("providers.codex.effort")
		}
		if src.SandboxInspect != nil {
			record("providers.codex.sandbox_inspect")
		}
		if src.SandboxMutate != nil {
			record("providers.codex.sandbox_mutate")
		}
		if src.Approval != nil {
			record("providers.codex.approval")
		}
	}
	if partial.Providers != nil && partial.Providers.Claude != nil {
		src := partial.Providers.Claude
		if src.Command != nil {
			record("providers.claude.command")
		}
		if src.Model != nil {
			record("providers.claude.model")
		}
		if src.Effort != nil {
			record("providers.claude.effort")
		}
		if src.PermissionInspect != nil {
			record("providers.claude.permission_inspect")
		}
		if src.PermissionMutate != nil {
			record("providers.claude.permission_mutate")
		}
		if src.AllowedToolsInspect != nil {
			record("providers.claude.allowed_tools_inspect")
		}
		if src.AllowedToolsMutate != nil {
			record("providers.claude.allowed_tools_mutate")
		}
	}
	if partial.Providers != nil && partial.Providers.Copilot != nil {
		src := partial.Providers.Copilot
		if src.Command != nil {
			record("providers.copilot.command")
		}
		if src.Model != nil {
			record("providers.copilot.model")
		}
		if src.Effort != nil {
			record("providers.copilot.effort")
		}
	}
	if partial.Context != nil {
		if partial.Context.IncludeGit != nil {
			record("context.include_git")
		}
		if partial.Context.IncludeShell != nil {
			record("context.include_shell")
		}
		if partial.Context.MaxGitPaths != nil {
			record("context.max_git_paths")
		}
	}
	if partial.UI != nil {
		if partial.UI.Color != nil {
			record("ui.color")
		}
		if partial.UI.VerboseProviderStderr != nil {
			record("ui.verbose_provider_stderr")
		}
		if partial.UI.NotifyLevel != nil {
			record("ui.notify_level")
		}
		if partial.UI.NotifyCommand != nil {
			record("ui.notify_command")
		}
	}
	if partial.Evaluator != nil {
		if partial.Evaluator.Enabled != nil {
			record("evaluator.enabled")
		}
		if partial.Evaluator.Provider != nil {
			record("evaluator.provider")
		}
		if partial.Evaluator.Model != nil {
			record("evaluator.model")
		}
		if partial.Evaluator.Effort != nil {
			record("evaluator.effort")
		}
		if partial.Evaluator.TimeoutSeconds != nil {
			record("evaluator.timeout_seconds")
		}
		if partial.Evaluator.PostRun != nil && partial.Evaluator.PostRun.Enabled != nil {
			record("evaluator.post_run.enabled")
		}
		if partial.Evaluator.PhaseCompletion != nil && partial.Evaluator.PhaseCompletion.Enabled != nil {
			record("evaluator.phase_completion.enabled")
		}
		if partial.Evaluator.GateTriage != nil && partial.Evaluator.GateTriage.Enabled != nil {
			record("evaluator.gate_triage.enabled")
		}
		if partial.Evaluator.ConflictTriage != nil && partial.Evaluator.ConflictTriage.Enabled != nil {
			record("evaluator.conflict_triage.enabled")
		}
		if partial.Evaluator.FailureTriage != nil && partial.Evaluator.FailureTriage.Enabled != nil {
			record("evaluator.failure_triage.enabled")
		}
		if partial.Evaluator.StallRecovery != nil && partial.Evaluator.StallRecovery.Enabled != nil {
			record("evaluator.stall_recovery.enabled")
		}
	}
}

func partialHasValues(partial FileConfig) bool {
	// SYNC: this must be updated whenever FileConfig or its nested file config structs gain fields.
	// Precedence views use this to decide whether an existing config file is "applied" or only present.
	if partial.DefaultProvider != nil ||
		partial.DefaultRuleSet != nil ||
		partial.ContextMode != nil ||
		partial.AllowNativeProjectInstructions != nil ||
		partial.StallTimeoutSeconds != nil ||
		partial.StallRecoveryGraceSeconds != nil ||
		partial.RunTimeoutSeconds != nil ||
		partial.HeartbeatIntervalSeconds != nil ||
		partial.RetentionDays != nil {
		return true
	}
	if partial.MissionDefaults != nil && (partial.MissionDefaults.MaxAutoContinue != nil || partial.MissionDefaults.TokenBudgetTotal != nil) {
		return true
	}
	if partial.ExecutionPolicy != nil && partial.ExecutionPolicy.AllowOutsideGit != nil {
		return true
	}
	if partial.Providers != nil {
		if src := partial.Providers.Codex; src != nil && (src.Command != nil || src.Model != nil || src.Effort != nil || src.SandboxInspect != nil || src.SandboxMutate != nil || src.Approval != nil) {
			return true
		}
		if src := partial.Providers.Claude; src != nil && (src.Command != nil || src.Model != nil || src.Effort != nil || src.PermissionInspect != nil || src.PermissionMutate != nil || src.AllowedToolsInspect != nil || src.AllowedToolsMutate != nil) {
			return true
		}
		if src := partial.Providers.Copilot; src != nil && (src.Command != nil || src.Model != nil || src.Effort != nil) {
			return true
		}
	}
	if partial.Context != nil && (partial.Context.IncludeGit != nil || partial.Context.IncludeShell != nil || partial.Context.MaxGitPaths != nil) {
		return true
	}
	if partial.UI != nil && (partial.UI.Color != nil || partial.UI.VerboseProviderStderr != nil || partial.UI.NotifyLevel != nil || partial.UI.NotifyCommand != nil) {
		return true
	}
	if partial.Evaluator != nil {
		if partial.Evaluator.Enabled != nil ||
			partial.Evaluator.Provider != nil ||
			partial.Evaluator.Model != nil ||
			partial.Evaluator.Effort != nil ||
			partial.Evaluator.TimeoutSeconds != nil {
			return true
		}
		if partial.Evaluator.PostRun != nil && partial.Evaluator.PostRun.Enabled != nil {
			return true
		}
		if partial.Evaluator.PhaseCompletion != nil && partial.Evaluator.PhaseCompletion.Enabled != nil {
			return true
		}
		if partial.Evaluator.GateTriage != nil && partial.Evaluator.GateTriage.Enabled != nil {
			return true
		}
		if partial.Evaluator.ConflictTriage != nil && partial.Evaluator.ConflictTriage.Enabled != nil {
			return true
		}
		if partial.Evaluator.FailureTriage != nil && partial.Evaluator.FailureTriage.Enabled != nil {
			return true
		}
		if partial.Evaluator.StallRecovery != nil && partial.Evaluator.StallRecovery.Enabled != nil {
			return true
		}
	}
	return false
}

func rejectDeprecatedConfigKeys(data []byte) error {
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		return errs.Wrap(errs.CodeConfigInvalid, "parse config file", err)
	}
	if _, ok := raw["default_mode"]; ok {
		return deprecatedModeConfigError("default_mode is deprecated; remove it and pass --mode to `orxtr ask`/`orxtr attach`, and set mode explicitly on each mission phase")
	}
	if ui, ok := raw["ui"].(map[string]any); ok {
		if _, ok := ui["notify_on"]; ok {
			return deprecatedModeConfigError(`ui.notify_on has been removed; use ui.notify_level = "none|required|default|verbose"`)
		}
	}
	if providers, ok := raw["providers"].(map[string]any); ok {
		for _, providerName := range []string{"codex", "claude", "copilot"} {
			entry, ok := providers[providerName].(map[string]any)
			if !ok {
				continue
			}
			if _, ok := entry["allow_outside_git"]; ok {
				return deprecatedModeConfigError("providers." + providerName + ".allow_outside_git is deprecated; use [execution_policy].allow_outside_git instead")
			}
		}
	}
	return nil
}

func deprecatedModeConfigError(message string) error {
	return errs.Wrap(errs.CodeConfigInvalid, message, nil)
}
