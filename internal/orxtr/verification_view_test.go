package orxtr

import (
	"strings"
	"testing"
)

func TestMissionVerificationStatusSkipped(t *testing.T) {
	results := []VerificationGateResult{{
		Name:       "cross-provider",
		Skipped:    true,
		SkipReason: "claude auth is not ready",
	}}
	if got := missionVerificationStatus(results); got != "skipped" {
		t.Fatalf("missionVerificationStatus() = %q, want %q", got, "skipped")
	}
}

func TestBuildMissionVerificationViewSkippedPreconditions(t *testing.T) {
	view := buildMissionVerificationView("Verification gates:\n  cross-provider: SKIP (claude auth is not ready)", []VerificationGateResult{{
		Name:         "cross-provider",
		Class:        "environment",
		Precondition: "provider_auth:claude",
		Skipped:      true,
		SkipReason:   "claude auth is not ready",
	}}, []SupervisoryDecision{{
		Response:      "gate_preconditions_unmet",
		PolicyRef:     "verification_gates",
		Justification: "Verification gates:\n  cross-provider: SKIP (claude auth is not ready)",
	}})
	if view == nil {
		t.Fatal("buildMissionVerificationView() = nil")
	}
	if view.EffectiveStatus != "skipped" {
		t.Fatalf("view.EffectiveStatus = %q, want %q", view.EffectiveStatus, "skipped")
	}
	if view.LatestResponse != "gate_preconditions_unmet" {
		t.Fatalf("view.LatestResponse = %q", view.LatestResponse)
	}
	if !strings.Contains(view.EffectiveSummary, "preconditions were not met") {
		t.Fatalf("view.EffectiveSummary = %q", view.EffectiveSummary)
	}
}

func TestBuildMissionVerificationViewPartialPreconditions(t *testing.T) {
	view := buildMissionVerificationView("Verification gates:\n  deterministic: PASS (exit 0)\n  environment: SKIP (claude auth is not ready)", []VerificationGateResult{
		{Name: "deterministic", Passed: true, ExitCode: 0},
		{Name: "environment", Skipped: true, SkipReason: "claude auth is not ready"},
	}, []SupervisoryDecision{{
		Response:      "gate_preconditions_unmet",
		PolicyRef:     "verification_gates",
		Justification: "Verification gates:\n  deterministic: PASS (exit 0)\n  environment: SKIP (claude auth is not ready)",
	}})
	if view == nil {
		t.Fatal("buildMissionVerificationView() = nil")
	}
	if view.RawStatus != "partial" {
		t.Fatalf("view.RawStatus = %q, want %q", view.RawStatus, "partial")
	}
	if view.EffectiveStatus != "partial" {
		t.Fatalf("view.EffectiveStatus = %q, want %q", view.EffectiveStatus, "partial")
	}
}
