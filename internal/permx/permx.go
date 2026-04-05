package permx

import (
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func DefaultCapabilitiesForMode(mode string) []schema.PermissionCapability {
	return schema.DefaultPermissionCapabilitiesForMode(mode)
}

func EvaluateProviderPermissions(provider string, cfg schema.Config, mode string) schema.PermissionEvaluation {
	switch strings.TrimSpace(provider) {
	case schema.ProviderClaude:
		return ClaudePermissionEvaluation(cfg, mode)
	case schema.ProviderCopilot:
		return CopilotPermissionEvaluation(mode)
	case schema.ProviderCodex:
		fallthrough
	default:
		return CodexPermissionEvaluation(cfg, mode)
	}
}

func ClaudeAllowedToolsForCapabilities(capabilities []schema.PermissionCapability) []string {
	capabilities = schema.NormalizePermissionCapabilities(capabilities)
	tools := make([]string, 0, len(capabilities)+1)
	for _, capability := range capabilities {
		switch capability {
		case schema.PermCapRead:
			tools = append(tools, "Read", "Grep", "Glob")
		case schema.PermCapFileEdit:
			tools = append(tools, "Edit", "Write")
		case schema.PermCapShell:
			tools = append(tools, "Bash")
		}
	}
	return dedupeTools(tools)
}

func ClaudePermissionEvaluation(cfg schema.Config, mode string) schema.PermissionEvaluation {
	eval := schema.PermissionEvaluation{
		Provider: schema.ProviderClaude,
		Mode:     strings.TrimSpace(mode),
		Status:   schema.PermissionEvaluationKnown,
	}
	if strings.TrimSpace(mode) == schema.ModeMutate {
		eval.PermissionMode = strings.TrimSpace(cfg.Providers.Claude.PermissionMutate)
		if eval.PermissionMode != "dontAsk" {
			eval.Status = schema.PermissionEvaluationUnknown
			eval.EffectivePermissions = map[string]any{
				"permission_mode": eval.PermissionMode,
			}
			return eval
		}
		tools, source := claudeModeTools(cfg, mode)
		eval.EffectiveAllowedTools = append([]string(nil), tools...)
		eval.AllowedToolsSource = source
		eval.EffectiveCapabilities = capabilitiesForClaudeTools(tools)
		eval.UnsupportedCapabilities = []schema.PermissionCapability{schema.PermCapWeb, schema.PermCapNotebook}
		eval.EffectivePermissions = map[string]any{
			"permission_mode": eval.PermissionMode,
			"allowed_tools":   append([]string(nil), tools...),
		}
		return eval
	}
	eval.PermissionMode = strings.TrimSpace(cfg.Providers.Claude.PermissionInspect)
	tools, source := claudeModeTools(cfg, mode)
	eval.EffectiveAllowedTools = append([]string(nil), tools...)
	eval.AllowedToolsSource = source
	eval.EffectiveCapabilities = capabilitiesForClaudeTools(tools)
	eval.UnsupportedCapabilities = []schema.PermissionCapability{schema.PermCapWeb, schema.PermCapNotebook}
	eval.EffectivePermissions = map[string]any{
		"permission_mode": eval.PermissionMode,
		"allowed_tools":   append([]string(nil), tools...),
	}
	return eval
}

func CodexPermissionEvaluation(cfg schema.Config, mode string) schema.PermissionEvaluation {
	sandbox := strings.TrimSpace(cfg.Providers.Codex.SandboxInspect)
	if strings.TrimSpace(mode) == schema.ModeMutate {
		sandbox = strings.TrimSpace(cfg.Providers.Codex.SandboxMutate)
	}
	effective := []schema.PermissionCapability{schema.PermCapRead}
	switch sandbox {
	case "workspace-write", "danger-full-access":
		effective = []schema.PermissionCapability{schema.PermCapRead, schema.PermCapFileEdit, schema.PermCapShell}
	}
	return schema.PermissionEvaluation{
		Provider:                schema.ProviderCodex,
		Mode:                    strings.TrimSpace(mode),
		Status:                  schema.PermissionEvaluationKnown,
		EffectiveCapabilities:   effective,
		UnsupportedCapabilities: []schema.PermissionCapability{schema.PermCapWeb, schema.PermCapNotebook},
		EffectivePermissions: map[string]any{
			"sandbox": sandbox,
		},
	}
}

func CopilotPermissionEvaluation(mode string) schema.PermissionEvaluation {
	effective := []schema.PermissionCapability{schema.PermCapRead, schema.PermCapFileEdit, schema.PermCapShell}
	permissions := map[string]any{
		"allow_all_tools": true,
	}
	if strings.TrimSpace(mode) != schema.ModeMutate {
		effective = []schema.PermissionCapability{schema.PermCapRead}
		permissions["excluded_tools"] = []string{
			"write", "edit", "apply_patch", "create_file", "delete_file", "rename_file", "move_file", "bash",
		}
	}
	return schema.PermissionEvaluation{
		Provider:                schema.ProviderCopilot,
		Mode:                    strings.TrimSpace(mode),
		Status:                  schema.PermissionEvaluationKnown,
		EffectiveCapabilities:   effective,
		UnsupportedCapabilities: []schema.PermissionCapability{schema.PermCapWeb, schema.PermCapNotebook},
		EffectivePermissions:    permissions,
	}
}

func claudeModeTools(cfg schema.Config, mode string) ([]string, string) {
	if strings.TrimSpace(mode) == schema.ModeMutate {
		return claudeConfiguredTools(cfg.Providers.Claude.AllowedToolsMutate, cfg.Providers.Claude.AllowedToolsMutateConfigured, mode)
	}
	return claudeConfiguredTools(cfg.Providers.Claude.AllowedToolsInspect, cfg.Providers.Claude.AllowedToolsInspectConfigured, mode)
}

func claudeConfiguredTools(tools []string, configured bool, mode string) ([]string, string) {
	defaultTools := ClaudeAllowedToolsForCapabilities(DefaultCapabilitiesForMode(mode))
	if configured {
		if len(tools) == 0 {
			return nil, schema.AllowedToolsSourceEmptyExplicit
		}
		return dedupeTools(append([]string(nil), tools...)), schema.AllowedToolsSourceConfig
	}
	normalized := dedupeTools(append([]string(nil), tools...))
	if len(normalized) > 0 && !stringSlicesEqual(normalized, defaultTools) {
		return normalized, schema.AllowedToolsSourceConfig
	}
	if len(normalized) > 0 {
		return normalized, schema.AllowedToolsSourceDefault
	}
	return defaultTools, schema.AllowedToolsSourceDefault
}

func capabilitiesForClaudeTools(tools []string) []schema.PermissionCapability {
	tools = dedupeTools(tools)
	capabilities := make([]schema.PermissionCapability, 0, 3)
	if hasAnyTool(tools, "Read", "Grep", "Glob") {
		capabilities = append(capabilities, schema.PermCapRead)
	}
	if hasAnyTool(tools, "Edit", "Write") {
		capabilities = append(capabilities, schema.PermCapFileEdit)
	}
	if hasAnyTool(tools, "Bash") {
		capabilities = append(capabilities, schema.PermCapShell)
	}
	return schema.NormalizePermissionCapabilities(capabilities)
}

func hasAnyTool(have []string, names ...string) bool {
	set := make(map[string]struct{}, len(have))
	for _, name := range have {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		set[name] = struct{}{}
	}
	for _, name := range names {
		if _, ok := set[name]; ok {
			return true
		}
	}
	return false
}

func dedupeTools(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func stringSlicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
