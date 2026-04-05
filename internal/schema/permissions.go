package schema

import (
	"fmt"
	"strings"
)

type PermissionCapability string

const (
	PermCapRead     PermissionCapability = "read"
	PermCapFileEdit PermissionCapability = "file_edit"
	PermCapShell    PermissionCapability = "shell"
	PermCapWeb      PermissionCapability = "web"
	PermCapNotebook PermissionCapability = "notebook"
)

type PermissionEvaluationStatus string

const (
	PermissionEvaluationKnown   PermissionEvaluationStatus = "known"
	PermissionEvaluationUnknown PermissionEvaluationStatus = "unknown"
)

type PermissionCheckStatus string

const (
	PermissionCheckSatisfied    PermissionCheckStatus = "satisfied"
	PermissionCheckInsufficient PermissionCheckStatus = "insufficient"
	PermissionCheckUnknown      PermissionCheckStatus = "unknown"
	PermissionCheckUnsupported  PermissionCheckStatus = "unsupported"
)

const (
	AllowedToolsSourceDefault       = "default"
	AllowedToolsSourceConfig        = "config"
	AllowedToolsSourceEmptyExplicit = "empty_explicit"
)

type PermissionEvaluation struct {
	Provider                string                     `json:"provider,omitempty"`
	Mode                    string                     `json:"mode,omitempty"`
	Status                  PermissionEvaluationStatus `json:"status,omitempty"`
	PermissionMode          string                     `json:"permission_mode,omitempty"`
	EffectiveCapabilities   []PermissionCapability     `json:"effective_capabilities,omitempty"`
	UnsupportedCapabilities []PermissionCapability     `json:"unsupported_capabilities,omitempty"`
	EffectiveAllowedTools   []string                   `json:"effective_allowed_tools,omitempty"`
	AllowedToolsSource      string                     `json:"allowed_tools_source,omitempty"`
	EffectivePermissions    map[string]any             `json:"effective_permissions,omitempty"`
}

type PermissionRequirementCheck struct {
	Status                  PermissionCheckStatus  `json:"status,omitempty"`
	Required                []PermissionCapability `json:"required,omitempty"`
	EffectiveCapabilities   []PermissionCapability `json:"effective_capabilities,omitempty"`
	MissingCapabilities     []PermissionCapability `json:"missing_capabilities,omitempty"`
	UnsupportedCapabilities []PermissionCapability `json:"unsupported_capabilities,omitempty"`
}

func DefaultPermissionCapabilitiesForMode(mode string) []PermissionCapability {
	switch strings.TrimSpace(mode) {
	case ModeMutate:
		return []PermissionCapability{PermCapRead, PermCapFileEdit, PermCapShell}
	case ModeInspect:
		return []PermissionCapability{PermCapRead}
	default:
		return nil
	}
}

func NormalizePermissionCapabilities(values []PermissionCapability) []PermissionCapability {
	if len(values) == 0 {
		return nil
	}
	out := make([]PermissionCapability, 0, len(values))
	seen := make(map[PermissionCapability]struct{}, len(values))
	for _, value := range values {
		value = PermissionCapability(strings.TrimSpace(string(value)))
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

func ValidatePermissionCapabilities(values []PermissionCapability) error {
	for _, value := range NormalizePermissionCapabilities(values) {
		switch value {
		case PermCapRead, PermCapFileEdit, PermCapShell, PermCapWeb, PermCapNotebook:
		default:
			return fmt.Errorf("unknown permission capability %q", value)
		}
	}
	return nil
}

func ResolvePhasePermissionRequirements(phase Phase) []PermissionCapability {
	if normalized := NormalizePermissionCapabilities(phase.Requires); len(normalized) > 0 {
		return normalized
	}
	return DefaultPermissionCapabilitiesForMode(phase.Mode)
}

func (eval PermissionEvaluation) Check(required []PermissionCapability) PermissionRequirementCheck {
	required = NormalizePermissionCapabilities(required)
	check := PermissionRequirementCheck{
		Required:              append([]PermissionCapability(nil), required...),
		EffectiveCapabilities: append([]PermissionCapability(nil), NormalizePermissionCapabilities(eval.EffectiveCapabilities)...),
	}
	if len(required) == 0 {
		check.Status = PermissionCheckSatisfied
		return check
	}
	if eval.Status == PermissionEvaluationUnknown {
		check.Status = PermissionCheckUnknown
		return check
	}
	have := make(map[PermissionCapability]struct{}, len(eval.EffectiveCapabilities))
	for _, capability := range NormalizePermissionCapabilities(eval.EffectiveCapabilities) {
		have[capability] = struct{}{}
	}
	unsupported := make(map[PermissionCapability]struct{}, len(eval.UnsupportedCapabilities))
	for _, capability := range NormalizePermissionCapabilities(eval.UnsupportedCapabilities) {
		unsupported[capability] = struct{}{}
	}
	for _, capability := range required {
		if _, ok := unsupported[capability]; ok {
			check.UnsupportedCapabilities = append(check.UnsupportedCapabilities, capability)
			continue
		}
		if _, ok := have[capability]; ok {
			continue
		}
		check.MissingCapabilities = append(check.MissingCapabilities, capability)
	}
	switch {
	case len(check.UnsupportedCapabilities) > 0:
		check.Status = PermissionCheckUnsupported
	case len(check.MissingCapabilities) > 0:
		check.Status = PermissionCheckInsufficient
	default:
		check.Status = PermissionCheckSatisfied
	}
	return check
}
