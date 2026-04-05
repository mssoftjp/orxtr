package supervision

import (
	"testing"

	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestDetectDeniedToolMatchesProviderTurnStartedPayload(t *testing.T) {
	tool, ok := detectDeniedTool(schema.ProviderEvent{
		Type: "provider.turn.started",
		Payload: map[string]any{
			"tool_name": "Write",
			"is_error":  true,
			"error":     "tool use denied by policy",
		},
	})
	if !ok || tool != "Write" {
		t.Fatalf("detectDeniedTool() = (%q, %v), want (Write, true)", tool, ok)
	}
}

func TestDeniedToolsBlockRequirementsRequiresWholeToolFamily(t *testing.T) {
	required := []schema.PermissionCapability{schema.PermCapFileEdit}
	if deniedToolsBlockRequirements(required, []string{"Edit"}) {
		t.Fatal("single Edit denial should not exhaust file_edit")
	}
	if !deniedToolsBlockRequirements(required, []string{"Edit", "Write"}) {
		t.Fatal("Edit+Write denials should exhaust file_edit")
	}
}

func TestRequiredCapabilitiesForInlineInterventionUsesPhaseRequires(t *testing.T) {
	run := &schema.RunRecord{
		Mode:       schema.ModeMutate,
		PhaseIndex: 0,
	}
	got := requiredCapabilitiesForInlineIntervention(nil, run, func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error) {
		return &schema.Mission{
			Phases: []schema.Phase{
				{
					Mode:     schema.ModeMutate,
					Requires: []schema.PermissionCapability{schema.PermCapFileEdit},
				},
			},
		}, nil
	})
	want := []schema.PermissionCapability{schema.PermCapFileEdit}
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("requiredCapabilitiesForInlineIntervention() = %#v, want %#v", got, want)
	}
}
