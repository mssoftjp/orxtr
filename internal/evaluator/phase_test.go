package evaluator

import (
	"strings"
	"testing"
)

func TestBuildPhaseCompletionPromptAvoidsBiasedTemplateAndArtifactWrites(t *testing.T) {
	prompt := BuildPhaseCompletionPrompt(PhaseCompletionInput{
		MissionGoal:         "Ship a phase",
		DoneCriteria:        []string{"all phases complete"},
		PhaseName:           "draft",
		PhaseOutputs:        []string{"index.html"},
		AutoContinueAttempt: 1,
		AutoContinueLimit:   3,
		ReportedOutputs:     []string{"index.html"},
		OutputEvidence: []PhaseOutputEvidence{{
			Name:    "index.html",
			Content: "<html>ok</html>",
			Source:  "run_artifact",
		}},
	})
	if strings.Contains(prompt, `"proceed": true`) {
		t.Fatalf("prompt should not hardcode proceed=true:\n%s", prompt)
	}
	if strings.Contains(prompt, "exact JSON object below") {
		t.Fatalf("prompt should describe the JSON contract instead of forcing a literal object:\n%s", prompt)
	}
	if strings.Contains(prompt, PhaseCompletionArtifactName) {
		t.Fatalf("prompt should not require artifact writes for the review:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Do not create files or modify the workspace just to report this review.") {
		t.Fatalf("prompt missing no-write guidance:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Set evaluator_payload to a serialized JSON object") {
		t.Fatalf("prompt missing evaluator_payload guidance:\n%s", prompt)
	}
	if !strings.Contains(prompt, "summary_md = a short human-readable summary") {
		t.Fatalf("prompt missing human summary guidance:\n%s", prompt)
	}
	if strings.Contains(prompt, "Set summary_md to a serialized JSON object") {
		t.Fatalf("prompt should not route machine payload through summary_md:\n%s", prompt)
	}
	if !strings.Contains(prompt, "The evaluator runs in an isolated scratch directory") {
		t.Fatalf("prompt missing isolated evaluator warning:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Reported Output Evidence From This Run") || !strings.Contains(prompt, "index.html") {
		t.Fatalf("prompt missing output evidence:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Output Evidence Excerpts") || !strings.Contains(prompt, "<html>ok</html>") {
		t.Fatalf("prompt missing output evidence excerpts:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Auto-continue attempt for this phase: 1/3") {
		t.Fatalf("prompt missing retry context:\n%s", prompt)
	}
}

func TestBuildPhaseCompletionPromptAddsInspectInsufficiencyGuidance(t *testing.T) {
	prompt := BuildPhaseCompletionPrompt(PhaseCompletionInput{
		MissionGoal:    "Check the implementation",
		PhaseName:      "check",
		PhaseMode:      "inspect",
		OnInsufficient: "rework",
		PhaseOutputs:   []string{"check.md"},
		SummaryMD:      "2 items are partially_done",
		OutputEvidence: []PhaseOutputEvidence{{
			Name:    "check.md",
			Content: "1. partially_done: phase gate docs still lag runtime\n2. done: verification_gates inventory is aligned",
			Source:  "provider_artifact",
		}},
	})
	for _, needle := range []string{
		"This is an inspect phase with on_insufficient routing.",
		"explicitly reports any substantive item as partially_done or not_done, treat quality as insufficient",
		"Do not treat task_state=done for an audit artifact as proof that the phase was sufficient.",
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, prompt)
		}
	}
}

func TestSanitizeOutputVerification(t *testing.T) {
	got := sanitizeOutputVerification(OutputVerification{
		Expected: []string{" index.html ", "", " report.md "},
		Found:    []string{" index.html ", " ", "report.md"},
		Missing: []MissingOutputDetail{
			{Output: " notes.md ", Reason: " missing artifact ", Critical: true},
			{Output: " ", Reason: "skip"},
			{Output: "summary.md"},
		},
	})
	want := OutputVerification{
		Expected: []string{"index.html", "report.md"},
		Found:    []string{"index.html", "report.md"},
		Missing: []MissingOutputDetail{
			{Output: "notes.md", Reason: "missing artifact", Critical: true},
			{Output: "summary.md"},
		},
	}
	if got.Expected[0] != want.Expected[0] || got.Expected[1] != want.Expected[1] {
		t.Fatalf("Expected = %#v, want %#v", got.Expected, want.Expected)
	}
	if got.Found[0] != want.Found[0] || got.Found[1] != want.Found[1] {
		t.Fatalf("Found = %#v, want %#v", got.Found, want.Found)
	}
	if len(got.Missing) != len(want.Missing) {
		t.Fatalf("Missing len = %d, want %d", len(got.Missing), len(want.Missing))
	}
	for i := range want.Missing {
		if got.Missing[i] != want.Missing[i] {
			t.Fatalf("Missing[%d] = %#v, want %#v", i, got.Missing[i], want.Missing[i])
		}
	}
}
