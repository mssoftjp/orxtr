package evaluator

import (
	"strings"
	"testing"
)

func TestBuildFailureTriagePromptIncludesProviderErrorCode(t *testing.T) {
	prompt := BuildFailureTriagePrompt(FailureTriageInput{
		MissionGoal:                 "Stabilize autonomous recovery",
		PhaseName:                   "implement",
		Provider:                    "claude",
		RuntimeState:                "failed",
		TaskState:                   "retryable_error",
		ErrorCode:                   "E_PROVIDER_RUNTIME",
		ProviderErrorCode:           "overloaded_error",
		ErrorMessage:                "provider overloaded",
		FailureSummary:              "request failed after partial progress",
		DeterministicClassification: "transient_provider_failure",
	})
	if !strings.Contains(prompt, "Provider: claude") {
		t.Fatalf("prompt missing provider: %s", prompt)
	}
	if !strings.Contains(prompt, "Provider error code: overloaded_error") {
		t.Fatalf("prompt missing provider error code: %s", prompt)
	}
	if !strings.Contains(prompt, "Heuristic pre-classification (confirm or override): transient_provider_failure") {
		t.Fatalf("prompt missing heuristic framing: %s", prompt)
	}
	if !strings.Contains(prompt, "Evidence boundary:") {
		t.Fatalf("prompt missing evidence boundary: %s", prompt)
	}
	if !strings.Contains(prompt, "Set evaluator_payload to serialized JSON") {
		t.Fatalf("prompt missing evaluator_payload transport: %s", prompt)
	}
	if !strings.Contains(prompt, "summary_md = a short human-readable summary") {
		t.Fatalf("prompt missing summary_md guidance: %s", prompt)
	}
	if strings.Contains(prompt, "Set summary_md to serialized JSON") {
		t.Fatalf("prompt should not route machine payload through summary_md: %s", prompt)
	}
}

func TestParseStallRecoveryResult(t *testing.T) {
	result, err := ParseStallRecoveryResult(`{"action":"continue","diagnosis":"provider looks wedged after a long quiet period","confidence":0.82}`)
	if err != nil {
		t.Fatalf("ParseStallRecoveryResult(): %v", err)
	}
	if result.Action != "continue" || result.Confidence != 0.82 {
		t.Fatalf("result = %+v", result)
	}
}

func TestBuildStallRecoveryPromptIncludesExpandedContext(t *testing.T) {
	prompt := BuildStallRecoveryPrompt(StallRecoveryInput{
		MissionGoal:         "Recover stalled runs",
		PhaseName:           "implement",
		Provider:            "codex",
		RuntimeState:        "stalled",
		TurnCount:           3,
		LastEventAt:         "2026-03-27T10:00:00Z",
		LastEventType:       "provider.turn.started",
		LastEventPayload:    `{"session_id":"abc"}`,
		ElapsedStallSeconds: 45,
		SummaryMD:           "Implemented most of the change before the provider went quiet.",
		NextAction:          "Run the final test pass",
		Warnings:            []string{"Long-running verification step"},
		ChangedPaths:        []string{"internal/api/handler.go"},
		StallTimeoutSeconds: 30,
		GraceSeconds:        15,
	})
	for _, needle := range []string{
		"Configured stall threshold: 30s + grace 15s",
		"Latest Agent Summary",
		"Recently Changed Files",
		"Evidence boundary:",
		"Treat restart and continue as consequential recovery actions",
		"Set evaluator_payload to serialized JSON",
		"summary_md = a short human-readable summary",
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, prompt)
		}
	}
	if strings.Contains(prompt, "Set summary_md to serialized JSON") {
		t.Fatalf("prompt should not route machine payload through summary_md:\n%s", prompt)
	}
}
