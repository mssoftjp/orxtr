package configx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func strPtr(v string) *string { return &v }
func intPtr(v int) *int       { return &v }
func boolPtr(v bool) *bool    { return &v }

func TestDefaultAndRender(t *testing.T) {
	cfg := Default()
	if cfg.DefaultProvider != schema.ProviderCodex {
		t.Fatalf("Default() = %#v", cfg)
	}
	if cfg.RunTimeoutSeconds != 0 {
		t.Fatalf("Default().RunTimeoutSeconds = %d, want 0", cfg.RunTimeoutSeconds)
	}
	if cfg.StallRecoveryGraceSeconds != 60 {
		t.Fatalf("Default().StallRecoveryGraceSeconds = %d, want 60", cfg.StallRecoveryGraceSeconds)
	}
	if cfg.Evaluator.EnabledExplicit {
		t.Fatalf("Default().Evaluator.EnabledExplicit = true, want false")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `default_provider = "codex"`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing default_provider")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `notify_level = "default"`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing notify_level")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `[evaluator]`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing evaluator section")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `[mission_defaults]`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing mission_defaults section")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `[evaluator.failure_triage]`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing failure_triage section")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `[evaluator.stall_recovery]`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing stall_recovery section")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), "[evaluator]\nenabled = true") {
		t.Fatal("RenderDefaultWorkspaceConfig() should explicitly enable the top-level evaluator")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `[execution_policy]`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing execution_policy section")
	}
	localText := string(RenderDefaultWorkspaceLocalConfig())
	if strings.Contains(localText, `[providers.codex]`) {
		t.Fatal("RenderDefaultWorkspaceLocalConfig() should not preseed empty provider sections")
	}
	if strings.Contains(localText, "\nnotify_level = ") || strings.Contains(localText, "\nverbose_provider_stderr = false") {
		t.Fatal("RenderDefaultWorkspaceLocalConfig() should remain comment-only by default")
	}
	if !strings.Contains(localText, "This layer is optional") {
		t.Fatal("RenderDefaultWorkspaceLocalConfig() should explain that local.toml is optional")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `[providers.copilot]`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing copilot section")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `model = "gpt-5.4-mini"`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing codex mini model")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `model = "claude-sonnet-4-6"`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing claude mini model")
	}
	if cfg.Providers.Copilot.Command != "copilot" {
		t.Fatalf("Default().Providers.Copilot = %#v", cfg.Providers.Copilot)
	}
	if cfg.Evaluator.Provider != schema.ProviderCodex || cfg.Evaluator.Model != "" {
		t.Fatalf("Default evaluator = %#v", cfg.Evaluator)
	}
	if cfg.Evaluator.Effort != "high" {
		t.Fatalf("Default().Evaluator.Effort = %q, want high", cfg.Evaluator.Effort)
	}
	if !cfg.Evaluator.StallRecovery.Enabled {
		t.Fatalf("Default stall recovery toggle = %#v", cfg.Evaluator)
	}
	if got := cfg.Providers.Claude.AllowedToolsMutate; len(got) != 6 || got[3] != "Edit" || got[5] != "Bash" {
		t.Fatalf("Default().Providers.Claude.AllowedToolsMutate = %#v", got)
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `effort = "high"`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing evaluator effort default")
	}
	if !strings.Contains(string(RenderDefaultWorkspaceConfig()), `allowed_tools_mutate = ["Read", "Grep", "Glob", "Edit", "Write", "Bash"]`) {
		t.Fatal("RenderDefaultWorkspaceConfig() missing allowed_tools_mutate")
	}
}

func TestClassifyConfigLayerUsesGlobalStateRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ORXTR_STATE_ROOT", filepath.Join(home, "custom-state"))

	if got := classifyConfigLayer(filepath.Join(home, "custom-state", "config.toml")); got != "global" {
		t.Fatalf("classifyConfigLayer(global) = %q, want global", got)
	}
	if got := classifyConfigLayer(filepath.Join(home, "workspace", ".orxtr", "config.toml")); got != "workspace" {
		t.Fatalf("classifyConfigLayer(workspace) = %q, want workspace", got)
	}
}

func TestLoadAndLoadPartialAndMerge(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, "global.toml")
	workspace := filepath.Join(dir, "workspace.toml")

	if err := os.WriteFile(global, []byte(`default_provider = "claude"
[mission_defaults]
max_auto_continue = 5
[execution_policy]
allow_outside_git = true

[providers.codex]
command = "codex-custom"
approval = "never"
[providers.claude]
command = "claude-custom"
allowed_tools_inspect = ["Read"]
allowed_tools_mutate = ["Read", "Edit", "Write"]
[context]
include_shell = false
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workspace, []byte(`[execution_policy]
allow_outside_git = true

[providers.codex]
model = "gpt-x"
[providers.claude]
model = "claude-x"
permission_mutate = "auto"
[ui]
verbose_provider_stderr = true
notify_level = "verbose"
notify_command = "echo notify"
[evaluator]
enabled = true
provider = "claude"
model = "claude-opus"
effort = "xhigh"
[evaluator.post_run]
enabled = false
`), 0o600); err != nil {
		t.Fatal(err)
	}

	partial, err := LoadPartial(global)
	if err != nil {
		t.Fatalf("LoadPartial(): %v", err)
	}
	merged := Default()
	Merge(&merged, partial)
	if merged.DefaultProvider != schema.ProviderClaude || merged.MissionDefaults.MaxAutoContinue != 5 || merged.Providers.Codex.Command != "codex-custom" || merged.Context.IncludeShell {
		t.Fatalf("Merge() = %#v", merged)
	}
	if got := merged.Providers.Claude.AllowedToolsMutate; len(got) != 3 || got[1] != "Edit" {
		t.Fatalf("Merge mutate tools = %#v", got)
	}
	if !merged.ExecutionPolicy.AllowOutsideGit {
		t.Fatalf("Merge execution policy = %#v", merged.ExecutionPolicy)
	}

	cfg, err := Load([]string{filepath.Join(dir, "missing.toml"), global, workspace}, Overrides{
		DefaultRuleSet:  "repo",
		ContextMode:     "minimal",
		Model:           "override-model",
		AllowOutsideGit: boolPtr(false),
		VerboseProvider: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}
	if cfg.DefaultProvider != schema.ProviderClaude || cfg.DefaultRuleSet != "repo" {
		t.Fatalf("Load merged core = %#v", cfg)
	}
	if cfg.MissionDefaults.MaxAutoContinue != 5 {
		t.Fatalf("Load mission defaults = %#v", cfg.MissionDefaults)
	}
	if cfg.ContextMode != "minimal" || cfg.Providers.Codex.Model != "gpt-x" || cfg.Providers.Claude.Model != "override-model" {
		t.Fatalf("Load overrides = %#v", cfg)
	}
	if cfg.ExecutionPolicy.AllowOutsideGit || cfg.UI.VerboseProviderStderr {
		t.Fatalf("Load override bools = %#v", cfg)
	}
	if cfg.UI.NotifyLevel != "verbose" || cfg.UI.NotifyCommand != "echo notify" {
		t.Fatalf("Load notify config = %#v", cfg.UI)
	}
	if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != schema.ProviderClaude || cfg.Evaluator.Model != "claude-opus" || cfg.Evaluator.Effort != "xhigh" || cfg.Evaluator.PostRun.Enabled {
		t.Fatalf("Load evaluator config = %#v", cfg.Evaluator)
	}
	if !cfg.Evaluator.ProviderExplicit {
		t.Fatalf("Load evaluator explicitness = %#v, want provider explicit", cfg.Evaluator)
	}

	cfg, err = Load([]string{global}, Overrides{
		DefaultProvider: schema.ProviderCodex,
	})
	if err != nil {
		t.Fatalf("Load(override core): %v", err)
	}
	if cfg.DefaultProvider != schema.ProviderCodex {
		t.Fatalf("Load(override core) = %#v", cfg)
	}
}

func TestLoadResolvedAppliesEnvOverridesBeforeCLI(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "workspace.toml")
	if err := os.WriteFile(workspace, []byte(`default_provider = "claude"
default_rule_set = "workspace"

[execution_policy]
allow_outside_git = true

[providers.codex]
model = "workspace-model"

[providers.claude]
model = "workspace-model"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ORXTR_PROVIDER", "codex")
	t.Setenv("ORXTR_RULE_SET", "env-rule")
	t.Setenv("ORXTR_MODEL", "env-model")
	t.Setenv("ORXTR_EFFORT", "high")

	resolved, err := LoadResolved([]string{workspace}, Overrides{
		Model: "cli-model",
	})
	if err != nil {
		t.Fatalf("LoadResolved(): %v", err)
	}
	if resolved.Config.DefaultProvider != schema.ProviderCodex {
		t.Fatalf("DefaultProvider = %q, want codex", resolved.Config.DefaultProvider)
	}
	if resolved.Config.DefaultRuleSet != "env-rule" {
		t.Fatalf("DefaultRuleSet = %q, want env-rule", resolved.Config.DefaultRuleSet)
	}
	if resolved.Config.Providers.Codex.Model != "cli-model" || resolved.Config.Providers.Claude.Model != "workspace-model" {
		t.Fatalf("provider models = %#v", resolved.Config.Providers)
	}
	if resolved.Config.Providers.Codex.Effort != "high" || resolved.Config.Providers.Claude.Effort != "" {
		t.Fatalf("provider efforts = %#v", resolved.Config.Providers)
	}
	if got := resolved.ValueSource["default_provider"]; got.Layer != "env" || got.Detail != "ORXTR_PROVIDER" {
		t.Fatalf("default_provider source = %#v", got)
	}
	if got := resolved.ValueSource["default_rule_set"]; got.Layer != "env" || got.Detail != "ORXTR_RULE_SET" {
		t.Fatalf("default_rule_set source = %#v", got)
	}
	if got := resolved.ValueSource["providers.codex.model"]; got.Layer != "cli" || got.Detail != "--model" {
		t.Fatalf("providers.codex.model source = %#v", got)
	}
	if got := resolved.ValueSource["providers.codex.effort"]; got.Layer != "env" || got.Detail != "ORXTR_EFFORT" {
		t.Fatalf("providers.codex.effort source = %#v", got)
	}
	if got := resolved.ValueSource["providers.claude.model"]; got.Layer == "cli" || got.Detail == "--model" {
		t.Fatalf("providers.claude.model source should remain unchanged: %#v", got)
	}
}

func TestLoadResolvedMarksCommentOnlyLocalLayerInactive(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "workspace.toml")
	local := filepath.Join(dir, "local.toml")
	if err := os.WriteFile(workspace, []byte(`default_provider = "codex"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, RenderDefaultWorkspaceLocalConfig(), 0o600); err != nil {
		t.Fatal(err)
	}

	resolved, err := LoadResolved([]string{workspace, local}, Overrides{})
	if err != nil {
		t.Fatalf("LoadResolved(): %v", err)
	}
	if len(resolved.Precedence) != 5 {
		t.Fatalf("precedence len = %d, want 5", len(resolved.Precedence))
	}
	if !resolved.Precedence[1].Applied {
		t.Fatalf("workspace precedence = %#v, want applied", resolved.Precedence[1])
	}
	if resolved.Precedence[2].Applied {
		t.Fatalf("local precedence = %#v, want inactive for comment-only file", resolved.Precedence[2])
	}
}

func TestLoadResolvedMarksLocalLayerAppliedWhenItHasValues(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "workspace.toml")
	local := filepath.Join(dir, "local.toml")
	if err := os.WriteFile(workspace, []byte(`default_provider = "codex"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("[ui]\nnotify_level = \"verbose\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	resolved, err := LoadResolved([]string{workspace, local}, Overrides{})
	if err != nil {
		t.Fatalf("LoadResolved(): %v", err)
	}
	if len(resolved.Precedence) != 5 {
		t.Fatalf("precedence len = %d, want 5", len(resolved.Precedence))
	}
	if !resolved.Precedence[2].Applied {
		t.Fatalf("local precedence = %#v, want applied", resolved.Precedence[2])
	}
	if got := resolved.ValueSource["ui.notify_level"]; got.Layer != "global" && got.Layer != "workspace" && got.Layer != "local" {
		t.Fatalf("ui.notify_level source = %#v", got)
	}
	if got := resolved.ValueSource["ui.notify_level"]; got.Layer != "local" {
		t.Fatalf("ui.notify_level source = %#v, want local", got)
	}
}

func TestLoadPartialFailuresAndValidate(t *testing.T) {
	if _, err := LoadPartial(filepath.Join(t.TempDir(), "missing.toml")); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("LoadPartial(missing) code = %q", errs.Code(err))
	}

	invalid := filepath.Join(t.TempDir(), "invalid.toml")
	if err := os.WriteFile(invalid, []byte("default_provider = ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPartial(invalid); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("LoadPartial(invalid) code = %q", errs.Code(err))
	}

	deprecated := filepath.Join(t.TempDir(), "deprecated.toml")
	if err := os.WriteFile(deprecated, []byte("default_mode = \"inspect\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPartial(deprecated); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("LoadPartial(deprecated) code = %q", errs.Code(err))
	}
	if _, err := LoadResolved(nil, Overrides{}); err != nil {
		t.Fatalf("LoadResolved(default): %v", err)
	}
	removedNotifyOn := filepath.Join(t.TempDir(), "removed-notify-on.toml")
	if err := os.WriteFile(removedNotifyOn, []byte("[ui]\nnotify_on = \"terminal\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPartial(removedNotifyOn); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("LoadPartial(removed notify_on) code = %q", errs.Code(err))
	} else if !strings.Contains(err.Error(), "ui.notify_level") {
		t.Fatalf("LoadPartial(removed notify_on) error = %v", err)
	}
	t.Setenv("ORXTR_MODE", "inspect")
	if _, err := LoadResolved(nil, Overrides{}); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("LoadResolved(ORXTR_MODE) code = %q", errs.Code(err))
	}

	cases := []schema.Config{
		func() schema.Config { c := Default(); c.DefaultProvider = "bad"; return c }(),
		func() schema.Config { c := Default(); c.ContextMode = "bad"; return c }(),
		func() schema.Config { c := Default(); c.AllowNativeProjectInstructions = "bad"; return c }(),
		func() schema.Config { c := Default(); c.MissionDefaults.MaxAutoContinue = -1; return c }(),
		func() schema.Config { c := Default(); c.MissionDefaults.TokenBudgetTotal = -1; return c }(),
		func() schema.Config { c := Default(); c.RunTimeoutSeconds = -1; return c }(),
		func() schema.Config { c := Default(); c.StallTimeoutSeconds = 0; return c }(),
		func() schema.Config { c := Default(); c.StallRecoveryGraceSeconds = -1; return c }(),
		func() schema.Config { c := Default(); c.Context.MaxGitPaths = 0; return c }(),
		func() schema.Config { c := Default(); c.Providers.Codex.Command = ""; return c }(),
		func() schema.Config { c := Default(); c.Providers.Codex.Approval = "ask"; return c }(),
		func() schema.Config { c := Default(); c.Providers.Codex.SandboxInspect = ""; return c }(),
		func() schema.Config { c := Default(); c.Providers.Claude.Command = ""; return c }(),
		func() schema.Config { c := Default(); c.Providers.Claude.PermissionInspect = "bad"; return c }(),
		func() schema.Config { c := Default(); c.Providers.Claude.PermissionMutate = "bad"; return c }(),
		func() schema.Config { c := Default(); c.UI.NotifyLevel = "bad"; return c }(),
		func() schema.Config { c := Default(); c.Evaluator.Provider = "bad"; return c }(),
		func() schema.Config { c := Default(); c.Evaluator.TimeoutSeconds = 0; return c }(),
	}
	for i, cfg := range cases {
		if err := Validate(cfg); errs.Code(err) != errs.CodeConfigInvalid {
			t.Fatalf("Validate(case %d) code = %q", i, errs.Code(err))
		}
	}
	if err := Validate(Default()); err != nil {
		t.Fatalf("Validate(Default()) = %v", err)
	}

	invalidDir := t.TempDir()
	if _, err := Load([]string{invalidDir}, Overrides{}); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("Load(invalid path) code = %q", errs.Code(err))
	}

	bad := filepath.Join(t.TempDir(), "bad.toml")
	if err := os.WriteFile(bad, []byte(`default_provider = "bad"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load([]string{bad}, Overrides{}); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("Load(invalid config) code = %q", errs.Code(err))
	}
}

func TestMergeFullBranches(t *testing.T) {
	cfg := Default()
	Merge(&cfg, FileConfig{
		DefaultProvider:                strPtr(schema.ProviderClaude),
		DefaultRuleSet:                 strPtr("extra"),
		ContextMode:                    strPtr("none"),
		AllowNativeProjectInstructions: strPtr("error"),
		StallTimeoutSeconds:            intPtr(5),
		RunTimeoutSeconds:              intPtr(30),
		HeartbeatIntervalSeconds:       intPtr(3),
		RetentionDays:                  intPtr(9),
		ExecutionPolicy:                &FileExecutionPolicy{AllowOutsideGit: boolPtr(true)},
		Providers: &FileProviders{
			Codex: &FileCodexProviderConfig{
				Command:        strPtr("codex-alt"),
				Model:          strPtr("m1"),
				SandboxInspect: strPtr("si"),
				SandboxMutate:  strPtr("sm"),
				Approval:       strPtr("never"),
			},
			Claude: &FileClaudeProviderConfig{
				Command:             strPtr("claude-alt"),
				Model:               strPtr("m2"),
				PermissionInspect:   strPtr("auto"),
				PermissionMutate:    strPtr("plan"),
				AllowedToolsInspect: &[]string{"Read", "Glob"},
				AllowedToolsMutate:  &[]string{"Read", "Edit", "Write"},
			},
			Copilot: &FileCopilotProviderConfig{
				Command: strPtr("copilot-alt"),
				Model:   strPtr("m3"),
			},
		},
		Context: &FileContextConfig{
			IncludeGit:   boolPtr(false),
			IncludeShell: boolPtr(false),
			MaxGitPaths:  intPtr(9),
		},
		UI: &FileUIConfig{
			Color:                 strPtr("never"),
			VerboseProviderStderr: boolPtr(true),
			NotifyLevel:           strPtr("verbose"),
			NotifyCommand:         strPtr("echo notify"),
		},
		Evaluator: &FileEvaluatorConfig{
			Enabled:        boolPtr(true),
			Provider:       strPtr(schema.ProviderClaude),
			Model:          strPtr("claude-opus"),
			TimeoutSeconds: intPtr(25),
			PostRun: &FileEvaluatorToggle{
				Enabled: boolPtr(false),
			},
			PhaseCompletion: &FileEvaluatorToggle{
				Enabled: boolPtr(false),
			},
			GateTriage: &FileEvaluatorToggle{
				Enabled: boolPtr(true),
			},
			FailureTriage: &FileEvaluatorToggle{
				Enabled: boolPtr(false),
			},
		},
	})
	if cfg.DefaultProvider != schema.ProviderClaude || cfg.DefaultRuleSet != "extra" || cfg.ContextMode != "none" {
		t.Fatalf("Merge core = %#v", cfg)
	}
	if cfg.RunTimeoutSeconds != 30 {
		t.Fatalf("Merge run timeout = %d, want 30", cfg.RunTimeoutSeconds)
	}
	if cfg.Providers.Codex.Command != "codex-alt" || cfg.Providers.Claude.Command != "claude-alt" || cfg.Providers.Copilot.Command != "copilot-alt" || cfg.Context.IncludeGit || cfg.UI.Color != "never" {
		t.Fatalf("Merge nested = %#v", cfg)
	}
	if got := cfg.Providers.Claude.AllowedToolsMutate; len(got) != 3 || got[2] != "Write" {
		t.Fatalf("Merge mutate tools = %#v", got)
	}
	if cfg.UI.NotifyLevel != "verbose" || cfg.UI.NotifyCommand != "echo notify" {
		t.Fatalf("Merge ui notify = %#v", cfg.UI)
	}
	if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != schema.ProviderClaude || cfg.Evaluator.Model != "claude-opus" {
		t.Fatalf("Merge evaluator = %#v", cfg.Evaluator)
	}
	if cfg.Evaluator.PostRun.Enabled || cfg.Evaluator.PhaseCompletion.Enabled || !cfg.Evaluator.GateTriage.Enabled || cfg.Evaluator.FailureTriage.Enabled {
		t.Fatalf("Merge evaluator toggles = %#v", cfg.Evaluator)
	}
}

func TestApplyEvaluatorOverride(t *testing.T) {
	cfg := Default()
	override := &schema.EvaluatorConfigOverride{
		Enabled:         boolPtr(true),
		Provider:        strPtr(schema.ProviderClaude),
		Model:           strPtr("claude-opus"),
		Effort:          strPtr("xhigh"),
		TimeoutSeconds:  intPtr(25),
		PostRun:         &schema.EvaluatorToggleOverride{Enabled: boolPtr(false)},
		PhaseCompletion: &schema.EvaluatorToggleOverride{Enabled: boolPtr(false)},
		GateTriage:      &schema.EvaluatorToggleOverride{Enabled: boolPtr(true)},
		FailureTriage:   &schema.EvaluatorToggleOverride{Enabled: boolPtr(false)},
	}

	ApplyEvaluatorOverride(&cfg, override)

	if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != schema.ProviderClaude || cfg.Evaluator.Model != "claude-opus" || cfg.Evaluator.Effort != "xhigh" {
		t.Fatalf("ApplyEvaluatorOverride core = %#v", cfg.Evaluator)
	}
	if cfg.Evaluator.TimeoutSeconds != 25 {
		t.Fatalf("ApplyEvaluatorOverride timeout = %d, want 25", cfg.Evaluator.TimeoutSeconds)
	}
	if cfg.Evaluator.PostRun.Enabled || cfg.Evaluator.PhaseCompletion.Enabled || !cfg.Evaluator.GateTriage.Enabled || cfg.Evaluator.FailureTriage.Enabled {
		t.Fatalf("ApplyEvaluatorOverride toggles = %#v", cfg.Evaluator)
	}
}

func TestApplyMissionEvaluatorDefaults(t *testing.T) {
	cfg := Default()

	ApplyMissionEvaluatorDefaults(&cfg, nil, schema.ProviderClaude)

	if !cfg.Evaluator.Enabled {
		t.Fatal("Evaluator.Enabled = false, want true")
	}
	if cfg.Evaluator.Provider != schema.ProviderClaude {
		t.Fatalf("Evaluator.Provider = %q, want %q", cfg.Evaluator.Provider, schema.ProviderClaude)
	}

	cfg = Default()
	override := &schema.EvaluatorConfigOverride{
		Enabled:  boolPtr(false),
		Provider: strPtr(schema.ProviderCodex),
	}
	ApplyMissionEvaluatorDefaults(&cfg, override, schema.ProviderClaude)
	if !cfg.Evaluator.Enabled {
		t.Fatal("Evaluator.Enabled = false, want true even when legacy top-level override is false")
	}
	if cfg.Evaluator.Provider != schema.ProviderCodex {
		t.Fatalf("Evaluator.Provider = %q, want %q", cfg.Evaluator.Provider, schema.ProviderCodex)
	}

	cfg = Default()
	cfg.Evaluator.Provider = schema.ProviderCodex
	cfg.Evaluator.ProviderExplicit = true
	ApplyMissionEvaluatorDefaults(&cfg, nil, schema.ProviderClaude)
	if cfg.Evaluator.Provider != schema.ProviderCodex {
		t.Fatalf("Evaluator.Provider = %q, want %q", cfg.Evaluator.Provider, schema.ProviderCodex)
	}
}

func TestNormalizeEvaluatorEffortWithoutProviderHint(t *testing.T) {
	got, err := normalizeEvaluatorEffort("", "max")
	if err != nil {
		t.Fatalf("normalizeEvaluatorEffort(max): %v", err)
	}
	if got != "max" {
		t.Fatalf("normalizeEvaluatorEffort(max) = %q, want %q", got, "max")
	}

	got, err = normalizeEvaluatorEffort("", "xhigh")
	if err != nil {
		t.Fatalf("normalizeEvaluatorEffort(xhigh): %v", err)
	}
	if got != "xhigh" {
		t.Fatalf("normalizeEvaluatorEffort(xhigh) = %q, want %q", got, "xhigh")
	}
}

func TestResolveMissionEvaluator(t *testing.T) {
	t.Run("implicit mission default follows provider hint", func(t *testing.T) {
		cfg := Default()

		resolution := ResolveMissionEvaluator(cfg, nil, PhaseProviderHint(schema.ProviderClaude))

		if !resolution.Config.Enabled || resolution.Config.Provider != schema.ProviderClaude {
			t.Fatalf("resolution.Config = %#v", resolution.Config)
		}
		if resolution.EnabledSource != EvaluatorResolutionSourceMissionDefault {
			t.Fatalf("EnabledSource = %q", resolution.EnabledSource)
		}
		if resolution.ProviderSource != EvaluatorResolutionSourcePhaseProvider {
			t.Fatalf("ProviderSource = %q", resolution.ProviderSource)
		}
		if !resolution.Config.PhaseCompletion.Enabled {
			t.Fatalf("resolution.Config.PhaseCompletion.Enabled = false, want true")
		}
		if resolution.PostRunSource != EvaluatorResolutionSourceMissionDefault || resolution.PhaseCompletionSource != EvaluatorResolutionSourceMissionDefault || resolution.GateTriageSource != EvaluatorResolutionSourceMissionDefault || resolution.FailureTriageSource != EvaluatorResolutionSourceMissionDefault {
			t.Fatalf("toggle sources = %#v", resolution)
		}
	})

	t.Run("mission toggle override preserves implicit enablement", func(t *testing.T) {
		cfg := Default()

		resolution := ResolveMissionEvaluator(cfg, &schema.EvaluatorConfigOverride{
			PostRun: &schema.EvaluatorToggleOverride{Enabled: boolPtr(false)},
		}, PhaseProviderHint(schema.ProviderCodex))

		if !resolution.Config.Enabled {
			t.Fatal("resolution.Config.Enabled = false, want true")
		}
		if resolution.EnabledSource != EvaluatorResolutionSourceMissionDefault {
			t.Fatalf("EnabledSource = %q", resolution.EnabledSource)
		}
		if resolution.Config.PostRun.Enabled {
			t.Fatal("resolution.Config.PostRun.Enabled = true, want false")
		}
		if resolution.PostRunSource != EvaluatorResolutionSourceMissionOverride {
			t.Fatalf("PostRunSource = %q", resolution.PostRunSource)
		}
		if !resolution.Config.PhaseCompletion.Enabled {
			t.Fatal("resolution.Config.PhaseCompletion.Enabled = false, want true")
		}
		if resolution.PhaseCompletionSource != EvaluatorResolutionSourceMissionDefault || resolution.GateTriageSource != EvaluatorResolutionSourceMissionDefault || resolution.FailureTriageSource != EvaluatorResolutionSourceMissionDefault {
			t.Fatalf("resolution = %#v", resolution)
		}
	})

	t.Run("explicit config provider blocks provider hint", func(t *testing.T) {
		cfg := Default()
		cfg.Evaluator.ProviderExplicit = true

		resolution := ResolveMissionEvaluator(cfg, nil, PhaseProviderHint(schema.ProviderClaude))

		if !resolution.Config.Enabled {
			t.Fatalf("resolution.Config.Enabled = false, want true")
		}
		if resolution.ProviderSource != EvaluatorResolutionSourceConfig {
			t.Fatalf("ProviderSource = %q", resolution.ProviderSource)
		}
		if resolution.Config.Provider != schema.ProviderCodex {
			t.Fatalf("resolution.Config.Provider = %q, want %q", resolution.Config.Provider, schema.ProviderCodex)
		}
	})

	t.Run("explicit config and mission provider override stay sticky", func(t *testing.T) {
		cfg := Default()
		cfg.Evaluator.Enabled = true
		cfg.Evaluator.Provider = schema.ProviderCodex

		resolution := ResolveMissionEvaluator(cfg, &schema.EvaluatorConfigOverride{
			Provider: strPtr(schema.ProviderClaude),
		}, PhaseProviderHint(schema.ProviderCodex))

		if !resolution.Config.Enabled || resolution.Config.Provider != schema.ProviderClaude {
			t.Fatalf("resolution.Config = %#v", resolution.Config)
		}
		if resolution.EnabledSource != EvaluatorResolutionSourceMissionDefault {
			t.Fatalf("EnabledSource = %q", resolution.EnabledSource)
		}
		if resolution.ProviderSource != EvaluatorResolutionSourceMissionOverride {
			t.Fatalf("ProviderSource = %q", resolution.ProviderSource)
		}
	})

	t.Run("single-phase snapshot masks phase completion", func(t *testing.T) {
		cfg := Default()
		cfg.Evaluator.PhaseCompletion.Enabled = true

		snapshot := ResolveMissionEvaluatorSnapshot(cfg, nil, PhaseProviderHint(schema.ProviderCodex), 1)

		if !snapshot.Enabled || snapshot.Provider != schema.ProviderCodex {
			t.Fatalf("snapshot = %#v", snapshot)
		}
		if snapshot.PhaseCompletionEnabled {
			t.Fatalf("snapshot.PhaseCompletionEnabled = %t, want false", snapshot.PhaseCompletionEnabled)
		}
		if snapshot.PhaseCompletionInactiveReason != EvaluatorInactiveReasonSinglePhase {
			t.Fatalf("snapshot.PhaseCompletionInactiveReason = %q", snapshot.PhaseCompletionInactiveReason)
		}
		if !snapshot.PostRunEnabled || !snapshot.GateTriageEnabled || !snapshot.FailureTriageEnabled {
			t.Fatalf("snapshot = %#v", snapshot)
		}
	})
}
