package evaluator

import (
	"strings"
	"testing"
)

func TestBuildPostRunPrompt(t *testing.T) {
	prompt := BuildPostRunPrompt(PostRunInput{
		MissionGoal:         "Ship the endpoint",
		MissionTasks:        []string{"Add handler", "Add tests"},
		DoneCriteria:        []string{"Tests pass"},
		ForbiddenActions:    []string{"Do not modify auth"},
		EscalationTriggers:  []string{"database migration"},
		AutoResponsePolicy:  []string{"Prefer existing patterns"},
		PhaseName:           "implement-api",
		PhaseIndex:          0,
		PhaseCount:          2,
		PhaseOutputs:        []string{"handler.go", "handler_test.go"},
		RuntimeState:        "completed",
		TaskState:           "needs_input",
		TurnCount:           3,
		AutoContinueAttempt: 1,
		AutoContinueLimit:   4,
		SummaryMD:           "Implemented most of the handler.",
		NextAction:          "Add tests",
		Questions:           []string{"Should I keep the existing route layout?"},
		Warnings:            []string{"Tests not run yet"},
		ChangedPaths:        []string{"internal/api/handler.go"},
		ResolvedQuestions: []ResolvedQuestionContext{{
			Question:  "Should I reuse the service layer?",
			Answer:    "Yes, reuse the existing service layer.",
			Reason:    "Mission policy prefers existing patterns.",
			PolicyRef: "auto_response_policy[0]",
		}},
	})

	for _, needle := range []string{
		"Ship the endpoint",
		"Add handler",
		"Do not modify auth",
		"database migration",
		"Prefer existing patterns",
		`Phase 1/2: "implement-api"`,
		"handler.go, handler_test.go",
		"Should I keep the existing route layout?",
		"Previously Auto-Resolved Questions",
		"Policy source: auto_response_policy[0]",
		"Evidence boundary:",
		`task_state = "done"`,
		`summary_md = a short human-readable summary`,
		`Set evaluator_payload to a serialized JSON object`,
		`should_continue: boolean`,
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, prompt)
		}
	}
	if strings.Contains(prompt, "Set summary_md to a serialized JSON object") {
		t.Fatalf("prompt should not route machine payload through summary_md:\n%s", prompt)
	}
}

func TestTruncatePromptText(t *testing.T) {
	text := truncatePromptText(strings.Repeat("a", 20), 10)
	if !strings.Contains(text, "[truncated]") {
		t.Fatalf("truncatePromptText() = %q", text)
	}
}
