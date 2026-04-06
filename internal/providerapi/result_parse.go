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
	for _, candidate := range candidates {
		if result, ok := ParseProviderResultCandidateBestEffort(candidate); ok {
			return result, true
		}
	}
	return nil, false
}

func ParseProviderResultCandidate(candidate string) (*schema.ProviderResult, bool) {
	result, err := schema.ParseProviderResultJSON([]byte(candidate))
	if err == nil {
		if err := schema.ValidateProviderResult(result); err == nil {
			return result, true
		}
	}
	return nil, false
}

func ParseProviderResultCandidateBestEffort(candidate string) (*schema.ProviderResult, bool) {
	if recovered := bestEffortProviderResult(candidate); recovered != nil {
		return recovered, true
	}
	return nil, false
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

func bestEffortProviderResult(candidate string) *schema.ProviderResult {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(candidate), &raw); err == nil {
		if !hasTopLevelProviderResultKeys(raw) {
			return nil
		}
		result := &schema.ProviderResult{}
		var warnings []string
		if value, ok := raw["task_state"]; ok {
			_ = json.Unmarshal(value, &result.TaskState)
			result.TaskState = strings.TrimSpace(result.TaskState)
		}
		if value, ok := raw["summary_md"]; ok {
			_ = json.Unmarshal(value, &result.SummaryMD)
		}
		if value, ok := raw["evaluator_payload"]; ok {
			_ = json.Unmarshal(value, &result.EvaluatorPayload)
		}
		if value, ok := raw["next_action"]; ok {
			_ = json.Unmarshal(value, &result.NextAction)
			result.NextAction = strings.TrimSpace(result.NextAction)
		}
		if value, ok := raw["questions"]; ok {
			_ = json.Unmarshal(value, &result.Questions)
		}
		if value, ok := raw["warnings"]; ok {
			_ = json.Unmarshal(value, &warnings)
		}
		if value, ok := raw["artifacts"]; ok {
			result.Artifacts = parseStringArtifactsJSON(value)
		}
		if value, ok := raw["artifact_verdicts"]; ok {
			result.ArtifactVerdicts = extractArtifactVerdictsFromJSON(value)
		}
		if !hasRecoverableProviderResultContent(result) {
			return nil
		}
		result.Warnings = append(result.Warnings, warnings...)
		if !validProviderTaskState(result.TaskState) {
			result.TaskState = schema.TaskRetryable
		}
		if strings.TrimSpace(result.SummaryMD) == "" {
			result.SummaryMD = "Recovered partial provider result from malformed structured output."
		}
		if strings.TrimSpace(result.NextAction) == "" {
			if result.TaskState == schema.TaskRetryable {
				result.NextAction = "retry"
			} else {
				result.NextAction = "none"
			}
		}
		result.Warnings = append(result.Warnings, "provider_result_recovered_from_partial_json")
		schema.NormalizeProviderResult(result)
		if err := schema.ValidateProviderResult(result); err == nil {
			return result
		}
		return nil
	}

	if !looksLikeProviderResultText(candidate) {
		return nil
	}
	result := &schema.ProviderResult{
		TaskState:  schema.TaskRetryable,
		SummaryMD:  summarizeRawProviderOutput(candidate),
		NextAction: "retry",
		Warnings:   []string{"provider_result_recovered_from_raw_output"},
	}
	schema.NormalizeProviderResult(result)
	if err := schema.ValidateProviderResult(result); err == nil {
		return result
	}
	return nil
}

func hasTopLevelProviderResultKeys(raw map[string]json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	providerResultKeys := []string{
		"task_state",
		"summary_md",
		"next_action",
		"questions",
		"warnings",
		"artifacts",
		"artifact_verdicts",
		"evaluator_payload",
	}
	for _, key := range providerResultKeys {
		if _, ok := raw[key]; ok {
			return true
		}
	}
	return false
}

func hasRecoverableProviderResultContent(result *schema.ProviderResult) bool {
	if result == nil {
		return false
	}
	if strings.TrimSpace(result.SummaryMD) != "" {
		return true
	}
	if strings.TrimSpace(result.EvaluatorPayload) != "" {
		return true
	}
	if len(result.Questions) > 0 || len(result.Warnings) > 0 {
		return true
	}
	if len(result.Artifacts) > 0 || len(result.ArtifactVerdicts) > 0 {
		return true
	}
	return false
}

func looksLikeProviderResultText(candidate string) bool {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return false
	}
	if !strings.Contains(candidate, "{") || !strings.Contains(candidate, "}") {
		return false
	}
	providerResultKeys := []string{
		`"task_state"`,
		`"summary_md"`,
		`"next_action"`,
		`"questions"`,
		`"warnings"`,
		`"artifacts"`,
		`"artifact_verdicts"`,
		`"evaluator_payload"`,
	}
	for _, key := range providerResultKeys {
		if strings.Contains(candidate, key) {
			return true
		}
	}
	return false
}

func parseStringArtifactsJSON(data json.RawMessage) map[string]string {
	if len(data) == 0 {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	artifacts := make(map[string]string, len(raw))
	for key, value := range raw {
		var content string
		if err := json.Unmarshal(value, &content); err != nil {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" || strings.TrimSpace(content) == "" {
			continue
		}
		artifacts[key] = content
	}
	if len(artifacts) == 0 {
		return nil
	}
	return artifacts
}

func summarizeRawProviderOutput(candidate string) string {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return "Provider output was malformed; retrying with recovered state."
	}
	candidate = strings.Join(strings.Fields(candidate), " ")
	if len(candidate) > 160 {
		candidate = candidate[:157] + "..."
	}
	return "Recovered provider output after malformed structured result: " + candidate
}

func validProviderTaskState(taskState string) bool {
	switch strings.TrimSpace(taskState) {
	case schema.TaskDone, schema.TaskNeedsInput, schema.TaskBlocked, schema.TaskRetryable:
		return true
	default:
		return false
	}
}

func extractArtifactVerdictsFromJSON(data json.RawMessage) map[string]schema.ArtifactVerdict {
	if len(data) == 0 {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	verdicts := make(map[string]schema.ArtifactVerdict, len(raw))
	for key, value := range raw {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		var verdict schema.ArtifactVerdict
		if err := json.Unmarshal(value, &verdict); err != nil {
			continue
		}
		verdict.Status = strings.TrimSpace(verdict.Status)
		switch verdict.Status {
		case schema.ArtifactVerdictSufficient, schema.ArtifactVerdictInsufficient, schema.ArtifactVerdictBlocked:
		default:
			continue
		}
		verdict.Summary = strings.TrimSpace(verdict.Summary)
		verdict.Reasons = trimStringSlice(verdict.Reasons)
		verdicts[key] = verdict
	}
	if len(verdicts) == 0 {
		return nil
	}
	return verdicts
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

func trimStringSlice(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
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
	return extractArtifactVerdictsFromJSON(data)
}
