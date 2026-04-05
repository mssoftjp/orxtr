package orxtr

import "strings"

const (
	providerSettingUseDefault = "__provider_default__"
	providerSettingManual     = "__manual__"
	providerSettingSkip       = "skip"
)

type providerModelCatalogEntry struct {
	Label   string
	Value   string
	Efforts []string
}

func providerModelCatalog(providerName string) []providerModelCatalogEntry {
	switch strings.TrimSpace(providerName) {
	case ProviderCodex:
		return []providerModelCatalogEntry{
			{
				Label:   "GPT-5.4 mini",
				Value:   "gpt-5.4-mini",
				Efforts: []string{"low", "medium", "high", "xhigh"},
			},
			{
				Label:   "GPT-5.4",
				Value:   "gpt-5.4",
				Efforts: []string{"low", "medium", "high", "xhigh"},
			},
		}
	case ProviderClaude:
		return []providerModelCatalogEntry{
			{
				Label:   "Claude Sonnet 4.6",
				Value:   "claude-sonnet-4-6",
				Efforts: []string{"low", "medium", "high"},
			},
			{
				Label:   "Claude Opus 4.6",
				Value:   "claude-opus-4-6",
				Efforts: []string{"low", "medium", "high", "max"},
			},
		}
	case ProviderCopilot:
		return []providerModelCatalogEntry{
			{
				Label:   "GPT-5 mini",
				Value:   "gpt-5-mini",
				Efforts: []string{"low", "medium", "high"},
			},
		}
	default:
		return nil
	}
}

func providerSuggestedModelOptions(providerName string) []interactiveOption {
	catalog := providerModelCatalog(providerName)
	options := make([]interactiveOption, 0, len(catalog))
	for _, entry := range catalog {
		options = append(options, interactiveOption{
			Label: entry.Label,
			Value: entry.Value,
		})
	}
	return options
}

func evaluatorModelOptions(providerName string) []interactiveOption {
	options := []interactiveOption{
		{Label: "Provider default", Value: providerSettingUseDefault},
	}
	options = append(options, providerSuggestedModelOptions(providerName)...)
	return options
}

func providerDefaultEfforts(providerName string) []string {
	switch strings.TrimSpace(providerName) {
	case ProviderCodex:
		return []string{"low", "medium", "high", "xhigh"}
	case ProviderClaude:
		return []string{"low", "medium", "high"}
	case ProviderCopilot:
		return []string{"low", "medium", "high"}
	default:
		return nil
	}
}

func providerCatalogEfforts(providerName, modelValue string) []string {
	modelValue = strings.TrimSpace(modelValue)
	if modelValue == "" || modelValue == providerSettingUseDefault || modelValue == providerSettingManual {
		return providerDefaultEfforts(providerName)
	}
	for _, entry := range providerModelCatalog(providerName) {
		if entry.Value == modelValue {
			return append([]string(nil), entry.Efforts...)
		}
	}
	return providerDefaultEfforts(providerName)
}

func effortDescription(value string) string {
	switch strings.TrimSpace(value) {
	case "low":
		return "Lower latency, lighter reasoning"
	case "medium":
		return "Balanced reasoning depth"
	case "high":
		return "Deeper reasoning"
	case "xhigh":
		return "Maximum Codex reasoning depth"
	case "max":
		return "Maximum Claude reasoning depth"
	default:
		return ""
	}
}

func providerModelOptions(providerName string, includeSkip bool) []interactiveOption {
	options := []interactiveOption{
		{Label: "Provider default", Value: providerSettingUseDefault},
	}
	options = append(options, providerSuggestedModelOptions(providerName)...)
	options = append(options, interactiveOption{Label: "Enter another model…", Value: providerSettingManual})
	if includeSkip {
		options = append(options, interactiveOption{Label: "Skip", Value: providerSettingSkip})
	}
	return options
}

func providerEffortOptions(providerName, modelValue string, includeSkip bool) []interactiveOption {
	options := []interactiveOption{
		{Label: "Provider default", Value: providerSettingUseDefault},
	}
	for _, effort := range providerCatalogEfforts(providerName, modelValue) {
		options = append(options, interactiveOption{
			Label: effort,
			Value: effort,
		})
	}
	if includeSkip {
		options = append(options, interactiveOption{Label: "Skip", Value: providerSettingSkip})
	}
	return options
}

func displayProviderSettingValue(value, emptyLabel string) string {
	switch strings.TrimSpace(value) {
	case "", providerSettingSkip:
		return ""
	case providerSettingUseDefault:
		return emptyLabel
	default:
		return value
	}
}
