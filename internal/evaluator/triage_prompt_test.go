package evaluator

import (
	"strings"
	"testing"
)

func TestBuildGateTriagePromptUsesDedicatedPayloadTransport(t *testing.T) {
	prompt := BuildGateTriagePrompt(GateTriageInput{
		MissionGoal: "Ship page",
		PhaseName:   "verify",
		Gates: []GateTriageEntry{{
			Name:          "test",
			Command:       "go test ./...",
			Passed:        false,
			ExitCode:      1,
			Output:        "assertion failed",
			FailureAction: "retry",
		}},
	})
	for _, needle := range []string{
		"Set evaluator_payload to a serialized JSON object",
		"summary_md = a short human-readable summary",
		`{"gates":[{"name":"test"`,
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, prompt)
		}
	}
	if strings.Contains(prompt, "Set summary_md to a serialized JSON object") {
		t.Fatalf("prompt should not route machine payload through summary_md:\n%s", prompt)
	}
}

func TestBuildConflictTriagePromptUsesDedicatedPayloadTransport(t *testing.T) {
	prompt := BuildConflictTriagePrompt(ConflictTriageInput{
		MissionGoal:     "Promote safely",
		TargetBranch:    "main",
		CandidateBranch: "codex/test",
		Operation:       "merge",
		Files: []ConflictTriageFile{{
			Path:    "go.mod",
			Excerpt: "<<<<<<< ours",
		}},
	})
	for _, needle := range []string{
		"Set evaluator_payload to serialized JSON",
		"summary_md = a short human-readable summary",
		`{"classification":"mechanical"`,
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, prompt)
		}
	}
	if strings.Contains(prompt, "Set summary_md to serialized JSON") {
		t.Fatalf("prompt should not route machine payload through summary_md:\n%s", prompt)
	}
}
