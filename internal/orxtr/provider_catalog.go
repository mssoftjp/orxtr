package orxtr

import (
	"strings"

	"github.com/mssoftjp/orxtr/internal/catalog"
)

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
	entries := catalog.MustBuiltin().Models(providerName)
	out := make([]providerModelCatalogEntry, len(entries))
	for i, entry := range entries {
		out[i] = providerModelCatalogEntry{
			Label:   entry.Label,
			Value:   entry.Value,
			Efforts: entry.Efforts,
		}
	}
	return out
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
	return catalog.MustBuiltin().DefaultEfforts(providerName)
}

func providerCatalogEfforts(providerName, modelValue string) []string {
	modelValue = strings.TrimSpace(modelValue)
	if modelValue == "" || modelValue == providerSettingUseDefault || modelValue == providerSettingManual {
		return providerDefaultEfforts(providerName)
	}
	return catalog.MustBuiltin().EffortsFor(providerName, modelValue)
}

func providerModelOptions(providerName string, includeSkip bool) []interactiveOption {
	options := []interactiveOption{
		{Label: "Provider default", Value: providerSettingUseDefault},
	}
	options = append(options, providerSuggestedModelOptions(providerName)...)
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
