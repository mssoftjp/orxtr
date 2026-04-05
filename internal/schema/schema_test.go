package schema

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestNowRFC3339(t *testing.T) {
	ts := time.Date(2026, 3, 18, 12, 34, 56, 0, time.FixedZone("JST", 9*60*60))
	if got := NowRFC3339(ts); got != "2026-03-18T03:34:56Z" {
		t.Fatalf("NowRFC3339() = %q", got)
	}
}

func TestValidateProviderResultAllowsSummarylessDoneWithArtifacts(t *testing.T) {
	result := &ProviderResult{
		TaskState:  TaskDone,
		NextAction: "none",
		Artifacts: map[string]string{
			"plan.md": "# Plan\n",
		},
	}
	if err := ValidateProviderResult(result); err != nil {
		t.Fatalf("ValidateProviderResult() error = %v", err)
	}
	if result.SummaryMD == "" {
		t.Fatalf("SummaryMD = empty, want recovery placeholder")
	}
}

func TestParseProviderResultJSONPreservesEvaluatorPayload(t *testing.T) {
	result, err := ParseProviderResultJSON([]byte(`{
		"task_state":"done",
		"summary_md":"human summary",
		"evaluator_payload":"{\"proceed\":true}",
		"next_action":"none",
		"questions":[],
		"warnings":[]
	}`))
	if err != nil {
		t.Fatalf("ParseProviderResultJSON() error = %v", err)
	}
	if result.EvaluatorPayload != `{"proceed":true}` {
		t.Fatalf("EvaluatorPayload = %q", result.EvaluatorPayload)
	}
	if err := ValidateProviderResult(result); err != nil {
		t.Fatalf("ValidateProviderResult() error = %v", err)
	}
}

func TestValidateProviderResultRejectsSummarylessDoneWithoutEvidence(t *testing.T) {
	result := &ProviderResult{
		TaskState:  TaskDone,
		NextAction: "none",
	}
	if err := ValidateProviderResult(result); err == nil {
		t.Fatal("ValidateProviderResult() = nil, want error")
	}
}

func TestNormalizeProviderEffort(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		effort   string
		want     string
		wantErr  bool
	}{
		{name: "empty effort", provider: ProviderCodex, effort: "", want: ""},
		{name: "mid alias", provider: ProviderCodex, effort: " mid ", want: "medium"},
		{name: "claude xhigh becomes max", provider: ProviderClaude, effort: " XHIGH ", want: "max"},
		{name: "claude max stays max", provider: ProviderClaude, effort: "max", want: "max"},
		{name: "codex max becomes xhigh", provider: ProviderCodex, effort: " max ", want: "xhigh"},
		{name: "codex high stays high", provider: ProviderCodex, effort: "HIGH", want: "high"},
		{name: "copilot low allowed", provider: ProviderCopilot, effort: " low ", want: "low"},
		{name: "unknown provider keeps normalized effort", provider: "other", effort: " Medium ", want: "medium"},
		{name: "blank provider keeps normalized effort", provider: " ", effort: "high", want: "high"},
		{name: "invalid effort rejected", provider: ProviderClaude, effort: "turbo", wantErr: true},
		{name: "copilot rejects xhigh", provider: ProviderCopilot, effort: "xhigh", wantErr: true},
		{name: "copilot rejects max", provider: ProviderCopilot, effort: "max", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeProviderEffort(tc.provider, tc.effort)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeProviderEffort(%q, %q) error = nil, want error", tc.provider, tc.effort)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeProviderEffort(%q, %q) error = %v", tc.provider, tc.effort, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeProviderEffort(%q, %q) = %q, want %q", tc.provider, tc.effort, got, tc.want)
			}
		})
	}
}

func TestParseStringArtifacts(t *testing.T) {
	cases := []struct {
		name string
		data json.RawMessage
		want map[string]string
	}{
		{name: "empty", data: nil, want: nil},
		{name: "invalid json", data: json.RawMessage(`[`), want: nil},
		{
			name: "keeps only string values",
			data: json.RawMessage(`{"plan.md":"# Plan\n","count":1,"nested":{"ok":true},"empty":""}`),
			want: map[string]string{"plan.md": "# Plan\n", "empty": ""},
		},
		{name: "all invalid", data: json.RawMessage(`{"count":1,"nested":{"ok":true}}`), want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseStringArtifacts(tc.data); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseStringArtifacts() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestParseArtifactVerdicts(t *testing.T) {
	data := json.RawMessage(`{
		" plan.md ": {"status":" sufficient ","summary":" summary ","reasons":[" first ",""," second "]},
		"bad-status":{"status":"mystery","summary":"ignored"},
		" ":"skip blank key",
		"not-object":"bad"
	}`)
	got := parseArtifactVerdicts(data)
	want := map[string]ArtifactVerdict{
		"plan.md": {
			Status:  ArtifactVerdictSufficient,
			Summary: "summary",
			Reasons: []string{"first", "second"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseArtifactVerdicts() = %#v, want %#v", got, want)
	}

	if got := parseArtifactVerdicts(json.RawMessage(`{"bad":{"status":"mystery"}," ":"bad"}`)); got != nil {
		t.Fatalf("parseArtifactVerdicts(all invalid) = %#v, want nil", got)
	}
	if got := parseArtifactVerdicts(json.RawMessage(`{`)); got != nil {
		t.Fatalf("parseArtifactVerdicts(invalid json) = %#v, want nil", got)
	}
}

func TestNormalizeArtifactVerdicts(t *testing.T) {
	input := map[string]ArtifactVerdict{
		" plan.md ": {
			Status:  " blocked ",
			Summary: " blocked by auth ",
			Reasons: []string{" auth ", "", " login "},
		},
		" ": {
			Status:  ArtifactVerdictSufficient,
			Summary: "skip blank key",
		},
		"bad.md": {
			Status: "mystery",
		},
	}
	want := map[string]ArtifactVerdict{
		"plan.md": {
			Status:  ArtifactVerdictBlocked,
			Summary: "blocked by auth",
			Reasons: []string{"auth", "login"},
		},
	}
	if got := normalizeArtifactVerdicts(input); !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeArtifactVerdicts() = %#v, want %#v", got, want)
	}
	if got := normalizeArtifactVerdicts(map[string]ArtifactVerdict{"bad": {Status: "mystery"}}); got != nil {
		t.Fatalf("normalizeArtifactVerdicts(all invalid) = %#v, want nil", got)
	}
}

func TestNormalizeStringSlice(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		want   []string
	}{
		{name: "nil", values: nil, want: nil},
		{name: "empty", values: []string{}, want: nil},
		{name: "trim and keep order", values: []string{" first ", "", " second", "   ", "third "}, want: []string{"first", "second", "third"}},
		{name: "all blank", values: []string{" ", "\t"}, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeStringSlice(tc.values); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("normalizeStringSlice() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestValidArtifactVerdictStatus(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{status: ArtifactVerdictSufficient, want: true},
		{status: " " + ArtifactVerdictInsufficient + " ", want: true},
		{status: ArtifactVerdictBlocked, want: true},
		{status: "", want: false},
		{status: "unknown", want: false},
	}
	for _, tc := range cases {
		if got := validArtifactVerdictStatus(tc.status); got != tc.want {
			t.Fatalf("validArtifactVerdictStatus(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}
