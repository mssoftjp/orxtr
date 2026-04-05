package mission

import (
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestClassifyQuestions(t *testing.T) {
	tests := []struct {
		name       string
		mission    *schema.Mission
		questions  []string
		summary    string
		wantResult ClassifyResult
		wantMatch  string
	}{
		{
			name:       "nil mission auto-responds",
			mission:    nil,
			questions:  []string{"should I continue?"},
			summary:    "working",
			wantResult: ClassifyAutoRespond,
		},
		{
			name: "no triggers auto-responds",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: nil,
			},
			questions:  []string{"should I continue?"},
			summary:    "working",
			wantResult: ClassifyAutoRespond,
		},
		{
			name: "trigger matches in question",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: []string{"schema migration", "new dependency"},
			},
			questions:  []string{"I need to add a new dependency for JSON parsing"},
			summary:    "",
			wantResult: ClassifyEscalate,
			wantMatch:  "new dependency",
		},
		{
			name: "trigger matches in summary",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: []string{"API contract change"},
			},
			questions:  []string{},
			summary:    "The endpoint requires an API contract change",
			wantResult: ClassifyEscalate,
			wantMatch:  "API contract change",
		},
		{
			name: "case insensitive matching",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: []string{"Schema Migration"},
			},
			questions:  []string{"we need a schema migration"},
			wantResult: ClassifyEscalate,
			wantMatch:  "Schema Migration",
		},
		{
			name: "matches punctuation-normalized phrase",
			mission: &schema.Mission{
				EscalationTriggers: []string{"schema migration"},
			},
			questions:  []string{"Should I proceed with a schema-migration?"},
			wantResult: ClassifyEscalate,
			wantMatch:  "schema migration",
		},
		{
			name: "does not match incidental substring",
			mission: &schema.Mission{
				EscalationTriggers: []string{"schema migration"},
			},
			questions:  []string{"I am documenting schematic migration risks for later."},
			wantResult: ClassifyAutoRespond,
		},
		{
			name: "does not match word boundary inside larger token",
			mission: &schema.Mission{
				EscalationTriggers: []string{"new dependency"},
			},
			questions:  []string{"This note mentions a reneweddependency draft variable name only."},
			wantResult: ClassifyAutoRespond,
		},
		{
			name: "does not match merged word variant",
			mission: &schema.Mission{
				EscalationTriggers: []string{"api contract change"},
			},
			summary:    "This only discusses apicontractchange naming from a legacy comment.",
			wantResult: ClassifyAutoRespond,
		},
		{
			name: "matches across line breaks after normalization",
			mission: &schema.Mission{
				EscalationTriggers: []string{"api contract change"},
			},
			summary:    "This requires an API\ncontract change before we can continue.",
			wantResult: ClassifyEscalate,
			wantMatch:  "api contract change",
		},
		{
			name: "no match auto-responds",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: []string{"schema migration", "new dependency"},
			},
			questions:  []string{"should I use tabs or spaces?"},
			summary:    "formatting question",
			wantResult: ClassifyAutoRespond,
		},
		{
			name: "empty trigger skipped",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: []string{"", "  ", "real trigger"},
			},
			questions:  []string{"this is unrelated"},
			summary:    "",
			wantResult: ClassifyAutoRespond,
		},
		{
			name: "empty trigger with matching content",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: []string{"", "real trigger"},
			},
			questions:  []string{"this is a real trigger scenario"},
			summary:    "",
			wantResult: ClassifyEscalate,
			wantMatch:  "real trigger",
		},
		{
			name: "multiple questions one matches",
			mission: &schema.Mission{
				Goal:               "build it",
				EscalationTriggers: []string{"destructive migration"},
			},
			questions:  []string{"which style?", "need destructive migration?"},
			summary:    "",
			wantResult: ClassifyEscalate,
			wantMatch:  "destructive migration",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, match := ClassifyQuestions(tt.mission, tt.questions, tt.summary)
			if result != tt.wantResult {
				t.Errorf("result = %q, want %q", result, tt.wantResult)
			}
			if tt.wantMatch != "" && match != tt.wantMatch {
				t.Errorf("match = %q, want %q", match, tt.wantMatch)
			}
		})
	}
}
