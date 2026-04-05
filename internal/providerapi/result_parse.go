package providerapi

import (
	"encoding/json"
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

// ResultParseOptions is currently empty. It remains as an explicit seam so
// provider-local callers do not need another signature churn if shared result
// parsing grows new opt-in behavior later.
type ResultParseOptions struct{}

// ResultHandoffKind defines the only supported Layer 1 to Layer 2 handoff
// shapes. Provider-local locator code must hand shared normalization either a
// structured value, a raw text candidate, or an explicit no-result signal.
type ResultHandoffKind string

const (
	ResultHandoffNone  ResultHandoffKind = "none"
	ResultHandoffText  ResultHandoffKind = "text"
	ResultHandoffValue ResultHandoffKind = "value"
)

// ResultHandoff is the code-facing boundary contract between provider-local
// result location and shared result normalization.
//
// Providers should construct this via NoResultHandoff, TextResultHandoff, or
// ValueResultHandoff so the supported handoff shapes remain explicit.
type ResultHandoff struct {
	Kind       ResultHandoffKind
	Text       string
	Value      any
	NestedKeys []string
}

func NoResultHandoff() ResultHandoff {
	return ResultHandoff{Kind: ResultHandoffNone}
}

func TextResultHandoff(text string) ResultHandoff {
	return ResultHandoff{
		Kind: ResultHandoffText,
		Text: text,
	}
}

func ValueResultHandoff(value any, nestedKeys ...string) ResultHandoff {
	return ResultHandoff{
		Kind:       ResultHandoffValue,
		Value:      value,
		NestedKeys: append([]string(nil), nestedKeys...),
	}
}

func ParseProviderResultHandoff(handoff ResultHandoff, opts ResultParseOptions) *schema.ProviderResult {
	switch handoff.Kind {
	case ResultHandoffNone:
		return nil
	case ResultHandoffText:
		result, _ := ParseProviderResultText(handoff.Text, opts)
		return result
	case ResultHandoffValue:
		return parseProviderResultFromValue(handoff.Value, handoff.NestedKeys, opts)
	default:
		return nil
	}
}

func ParseProviderResultText(text string, opts ResultParseOptions) (*schema.ProviderResult, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, false
	}
	candidates := []string{trimmed}
	if strings.Contains(trimmed, "```") {
		for _, part := range strings.Split(trimmed, "```") {
			part = strings.TrimSpace(part)
			part = strings.TrimPrefix(part, "json")
			part = strings.TrimSpace(part)
			if part != "" {
				candidates = append(candidates, part)
			}
		}
	}
	if start, end := strings.Index(trimmed, "{"), strings.LastIndex(trimmed, "}"); start >= 0 && end > start {
		candidates = append(candidates, trimmed[start:end+1])
	}
	for _, candidate := range candidates {
		if result, ok := ParseProviderResultCandidate(candidate); ok {
			return result, true
		}
	}
	return nil, false
}

func ParseProviderResultCandidate(candidate string) (*schema.ProviderResult, bool) {
	result, err := schema.ParseProviderResultJSON([]byte(candidate))
	if err != nil {
		return nil, false
	}
	if err := schema.ValidateProviderResult(result); err != nil {
		return nil, false
	}
	return result, true
}

func ParseProviderResultFromValue(value any, nestedKeys []string, opts ResultParseOptions) *schema.ProviderResult {
	return ParseProviderResultHandoff(ValueResultHandoff(value, nestedKeys...), opts)
}

func parseProviderResultFromValue(value any, nestedKeys []string, opts ResultParseOptions) *schema.ProviderResult {
	if result := parseProviderResultValue(value, opts); result != nil {
		return result
	}
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range nestedKeys {
			nested, ok := typed[key]
			if !ok {
				continue
			}
			if result := parseProviderResultFromValue(nested, nestedKeys, opts); result != nil {
				return result
			}
		}
	case []any:
		for _, item := range typed {
			if result := parseProviderResultFromValue(item, nestedKeys, opts); result != nil {
				return result
			}
		}
	}
	return nil
}

func parseProviderResultValue(value any, opts ResultParseOptions) *schema.ProviderResult {
	switch typed := value.(type) {
	case string:
		if result, ok := ParseProviderResultText(typed, opts); ok {
			return result
		}
	case map[string]any, []any:
		data, err := json.Marshal(typed)
		if err == nil {
			if result, ok := ParseProviderResultText(string(data), opts); ok {
				return result
			}
		}
		if m, ok := typed.(map[string]any); ok {
			if text := ExtractString(m, "text", "content"); text != "" {
				if result, ok := ParseProviderResultText(text, opts); ok {
					return result
				}
			}
		}
	}
	return nil
}

func extractStringSlice(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		out = append(out, text)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func extractArtifactVerdicts(value any) map[string]schema.ArtifactVerdict {
	if value == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	result, err := schema.ParseProviderResultJSON([]byte(`{"task_state":"done","summary_md":"ok","artifact_verdicts":` + string(data) + `}`))
	if err != nil || result == nil {
		return nil
	}
	return result.ArtifactVerdicts
}
