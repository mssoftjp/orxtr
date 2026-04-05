package providerapi

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestParseProviderResultHandoffNoResult(t *testing.T) {
	result := ParseProviderResultHandoff(NoResultHandoff(), ResultParseOptions{})
	if result != nil {
		t.Fatalf("ParseProviderResultHandoff(no result) = %#v", result)
	}
}

func TestParseProviderResultHandoffText(t *testing.T) {
	result := ParseProviderResultHandoff(
		TextResultHandoff("```json\n{\"task_state\":\"done\",\"summary_md\":\"ok\",\"evaluator_payload\":\"{\\\"ok\\\":true}\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}\n```"),
		ResultParseOptions{},
	)
	if result == nil || result.SummaryMD != "ok" || result.EvaluatorPayload != `{"ok":true}` {
		t.Fatalf("ParseProviderResultHandoff(text) = %#v", result)
	}
}

func TestParseProviderResultTextExtractsJSON(t *testing.T) {
	result, ok := ParseProviderResultText("```json\n{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}\n```", ResultParseOptions{})
	if !ok || result == nil || result.SummaryMD != "ok" {
		t.Fatalf("ParseProviderResultText() = %#v %v", result, ok)
	}
}

func TestParseProviderResultTextRejectsSummaryFallback(t *testing.T) {
	result, ok := ParseProviderResultText("Plan summary\n\n--- BEGIN plan.md ---\n# Plan\n--- END plan.md ---", ResultParseOptions{})
	if ok || result != nil {
		t.Fatalf("ParseProviderResultText(summary fallback) = %#v %v", result, ok)
	}
}

func TestParseProviderResultFromValueNestedContent(t *testing.T) {
	result := ParseProviderResultHandoff(
		ValueResultHandoff(
			map[string]any{
				"type": "assistant.message",
				"data": map[string]any{
					"content": "{\"task_state\":\"done\",\"summary_md\":\"nested\"}",
				},
			},
			"structured_output", "result", "content", "message", "data",
		),
		ResultParseOptions{},
	)
	if result == nil || result.SummaryMD != "nested" || result.NextAction != "none" {
		t.Fatalf("ParseProviderResultHandoff(value) = %#v", result)
	}
}

func TestParseProviderResultFromValuePreservesEvaluatorPayload(t *testing.T) {
	result := ParseProviderResultHandoff(
		ValueResultHandoff(
			map[string]any{
				"structured_output": map[string]any{
					"task_state":        "done",
					"summary_md":        "human summary",
					"evaluator_payload": `{"decision":"continue"}`,
					"next_action":       "none",
					"questions":         []any{},
					"warnings":          []any{},
				},
			},
			"structured_output",
		),
		ResultParseOptions{},
	)
	if result == nil || result.EvaluatorPayload != `{"decision":"continue"}` {
		t.Fatalf("ParseProviderResultHandoff(value evaluator_payload) = %#v", result)
	}
}

func TestParseProviderResultTextFiltersInvalidArtifactValues(t *testing.T) {
	result, ok := ParseProviderResultText("{\"task_state\":\"done\",\"summary_md\":\"ok\",\"artifacts\":{\"plan.md\":\"# Plan\\n\",\"bad\":[\"not-a-string\"]}}", ResultParseOptions{})
	if !ok || result == nil {
		t.Fatalf("ParseProviderResultText(artifacts) = %#v %v", result, ok)
	}
	if len(result.Artifacts) != 1 || result.Artifacts["plan.md"] == "" {
		t.Fatalf("Artifacts = %#v", result.Artifacts)
	}
}

func TestParseProviderResultTextParsesArtifactVerdictsAndIgnoresMalformedEntries(t *testing.T) {
	result, ok := ParseProviderResultText(`{
		"task_state":"done",
		"summary_md":"ok",
		"artifact_verdicts":{
			"check.md":{"status":"insufficient","summary":"beta.txt is missing","reasons":["missing beta.txt"]},
			"bad.md":{"status":"mystery"},
			"also_bad":"not-an-object"
		}
	}`, ResultParseOptions{})
	if !ok || result == nil {
		t.Fatalf("ParseProviderResultText(artifact_verdicts) = %#v %v", result, ok)
	}
	if len(result.ArtifactVerdicts) != 1 {
		t.Fatalf("ArtifactVerdicts = %#v", result.ArtifactVerdicts)
	}
	verdict := result.ArtifactVerdicts["check.md"]
	if verdict.Status != "insufficient" || verdict.Summary != "beta.txt is missing" || len(verdict.Reasons) != 1 {
		t.Fatalf("verdict = %#v", verdict)
	}
}

func TestParseProviderResultTextRejectsTaskStateEnvelopeFallback(t *testing.T) {
	result, ok := ParseProviderResultText("{\"repository_name\":\"demo\",\"task_state\":\"done\"}", ResultParseOptions{})
	if ok || result != nil {
		t.Fatalf("ParseProviderResultText(task-state envelope) = %#v %v", result, ok)
	}
}

func TestParseProviderResultTextAllowsSummarylessDoneWithArtifacts(t *testing.T) {
	result, ok := ParseProviderResultText(`{"task_state":"done","artifacts":{"plan.md":"# Plan\n"}}`, ResultParseOptions{})
	if !ok || result == nil {
		t.Fatalf("ParseProviderResultText(summaryless done) = %#v %v", result, ok)
	}
	if result.SummaryMD == "" || result.NextAction != "none" {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseProviderResultFromValueRejectsNonResultContent(t *testing.T) {
	result := ParseProviderResultHandoff(
		ValueResultHandoff(
			map[string]any{
				"type": "assistant.message",
				"data": map[string]any{
					"content": "plain prose without result payload",
				},
			},
			"structured_output", "result", "content", "message", "data",
		),
		ResultParseOptions{},
	)
	if result != nil {
		t.Fatalf("ParseProviderResultHandoff(non-result) = %#v", result)
	}
}

func TestParseProviderResultFromValue(t *testing.T) {
	result := ParseProviderResultFromValue(
		map[string]any{
			"items": []any{
				map[string]any{"content": "skip"},
				map[string]any{
					"payload": map[string]any{
						"text": `{"task_state":"done","summary_md":"from value","next_action":"none","questions":[],"warnings":[]}`,
					},
				},
			},
		},
		[]string{"items", "payload", "text"},
		ResultParseOptions{},
	)
	if result == nil || result.SummaryMD != "from value" {
		t.Fatalf("ParseProviderResultFromValue() = %#v", result)
	}
}

func TestExtractStringSlice(t *testing.T) {
	got := extractStringSlice([]any{" first ", "", 1, " second "})
	want := []string{"first", "second"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extractStringSlice() = %#v, want %#v", got, want)
	}
	if got := extractStringSlice("not-a-slice"); got != nil {
		t.Fatalf("extractStringSlice(non-slice) = %#v, want nil", got)
	}
}

func TestExtractArtifactVerdicts(t *testing.T) {
	got := extractArtifactVerdicts(map[string]any{
		"review.md": map[string]any{
			"status":  "insufficient",
			"summary": "missing verification",
			"reasons": []string{" missing test ", ""},
		},
		"bad.md": map[string]any{
			"status": "mystery",
		},
	})
	want := map[string]schema.ArtifactVerdict{
		"review.md": {
			Status:  "insufficient",
			Summary: "missing verification",
			Reasons: []string{"missing test"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extractArtifactVerdicts() = %#v, want %#v", got, want)
	}
	if got := extractArtifactVerdicts(nil); got != nil {
		t.Fatalf("extractArtifactVerdicts(nil) = %#v, want nil", got)
	}
}

func TestResultRecoveryPaths(t *testing.T) {
	if got := WorkspaceResultRecoveryRelPath(" run_1 "); got != filepath.Join(".orxtr", "provider-results", "run_1.json") {
		t.Fatalf("WorkspaceResultRecoveryRelPath(run_1) = %q", got)
	}
	if got := WorkspaceResultRecoveryRelPath(" "); got != filepath.Join(".orxtr", "provider-results", "current.json") {
		t.Fatalf("WorkspaceResultRecoveryRelPath(blank) = %q", got)
	}

	root := t.TempDir()
	wantPath := filepath.Join(root, ".orxtr", "provider-results", "run_2.json")
	if got := WorkspaceResultRecoveryPath(root, "run_2"); got != wantPath {
		t.Fatalf("WorkspaceResultRecoveryPath() = %q, want %q", got, wantPath)
	}
	if got := WorkspaceResultRecoveryPath(" ", "run_2"); got != filepath.Join(".orxtr", "provider-results", "run_2.json") {
		t.Fatalf("WorkspaceResultRecoveryPath(blank root) = %q", got)
	}

	prompt := "Write result to " + ResultRecoveryPathToken
	if got := BindResultRecoveryPath(prompt, root, "run_2"); got != "Write result to "+wantPath {
		t.Fatalf("BindResultRecoveryPath() = %q", got)
	}
	if got := BindResultRecoveryPath("no token here", root, "run_2"); got != "no token here" {
		t.Fatalf("BindResultRecoveryPath(no token) = %q", got)
	}
}
