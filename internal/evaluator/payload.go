package evaluator

import (
	"fmt"
	"strings"
)

const (
	payloadSourceProviderEvaluator = "provider_result.evaluator_payload"
)

type payloadCandidate struct {
	Text   string
	Source string
}

func decodeRunOutput[T any](output *RunOutput, parse func(string) (*T, error)) (*T, payloadCandidate, error) {
	if output == nil {
		return nil, payloadCandidate{}, evaluatorResultError("missing evaluator output", nil)
	}
	candidates := payloadCandidates(output.RawPayload, output.PayloadSource, runOutputExtraPayloads(output), payloadCandidate{})
	var validationErr error
	var primaryValidationErr error
	for _, candidate := range candidates {
		parsed, err := parse(candidate.Text)
		if err != nil {
			if primaryValidationErr == nil && isPrimaryPayloadCandidate(candidate, output.RawPayload, output.PayloadSource) {
				primaryValidationErr = err
			}
			validationErr = err
			continue
		}
		return parsed, candidate, nil
	}
	if primaryValidationErr != nil {
		return nil, payloadCandidate{}, primaryValidationErr
	}
	if validationErr != nil {
		return nil, payloadCandidate{}, validationErr
	}
	return nil, payloadCandidate{}, evaluatorResultError("missing evaluator payload", nil)
}

func runOutputExtraPayloads(output *RunOutput) []string {
	if output == nil || output.ProviderResult == nil {
		return nil
	}
	extras := make([]string, 0, 1)
	if text := strings.TrimSpace(output.ProviderResult.SummaryMD); text != "" {
		extras = append(extras, text)
	}
	if len(extras) == 0 {
		return nil
	}
	return extras
}

func MachinePayloadJSONCandidates(primary string, extras []string) []string {
	candidates := payloadCandidates(primary, "primary", extras, payloadCandidate{})
	if len(candidates) == 0 {
		return nil
	}
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.Text)
	}
	return out
}

func payloadCandidates(primary string, primarySource string, extras []string, fallback payloadCandidate) []payloadCandidate {
	out := make([]payloadCandidate, 0, 8)
	seen := make(map[string]struct{})
	add := func(text string, source string, expand bool) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		appendCandidate := func(value string) {
			value = strings.TrimSpace(value)
			if value == "" {
				return
			}
			if _, ok := seen[value]; ok {
				return
			}
			seen[value] = struct{}{}
			out = append(out, payloadCandidate{
				Text:   value,
				Source: strings.TrimSpace(source),
			})
		}
		appendCandidate(text)
		if !expand {
			return
		}
		for _, candidate := range extractedJSONCandidates(text) {
			appendCandidate(candidate)
		}
	}
	add(primary, primarySource, true)
	for i, extra := range extras {
		add(extra, fmt.Sprintf("extra_raw_text[%d]", i), true)
	}
	add(fallback.Text, fallback.Source, true)
	if len(out) == 0 {
		return nil
	}
	return out
}

func extractedJSONCandidates(text string) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	out := make([]string, 0, 4)
	seen := make(map[string]struct{})
	appendCandidate := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	if strings.Contains(trimmed, "```") {
		for _, part := range strings.Split(trimmed, "```") {
			part = strings.TrimSpace(part)
			part = strings.TrimPrefix(part, "json")
			part = strings.TrimSpace(part)
			appendCandidate(part)
		}
	}
	appendCandidate(jsonSliceCandidate(trimmed, "{", "}"))
	if len(out) == 0 {
		return nil
	}
	return out
}

func jsonSliceCandidate(text string, startToken string, endToken string) string {
	start := strings.Index(text, startToken)
	end := strings.LastIndex(text, endToken)
	if start < 0 || end <= start {
		return ""
	}
	return strings.TrimSpace(text[start : end+len(endToken)])
}

func isPrimaryPayloadCandidate(candidate payloadCandidate, primary string, primarySource string) bool {
	return strings.TrimSpace(primary) != "" &&
		strings.TrimSpace(candidate.Source) == strings.TrimSpace(primarySource)
}
