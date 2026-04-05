package phase

import (
	"testing"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestPhaseStaticGateFailureActionIgnoresSkippedGates(t *testing.T) {
	results := []mission.GateResult{
		{Name: "env", Skipped: true, FailureAction: schema.GateFailureEscalate},
		{Name: "test", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	if got := phaseStaticGateFailureAction(results); got != schema.GateFailureRetry {
		t.Fatalf("phaseStaticGateFailureAction() = %q, want %q", got, schema.GateFailureRetry)
	}
}

func TestMissingMissionGateAssessmentIgnoresSkippedGates(t *testing.T) {
	results := []mission.GateResult{
		{Name: "env", Skipped: true, FailureAction: schema.GateFailureEscalate},
		{Name: "test", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	assessments := []evaluator.GateTriageAssessment{{
		Name:              "test",
		FailureType:       "fixable",
		RecommendedAction: schema.GateFailureRetry,
	}}
	if missingMissionGateAssessment(results, assessments) {
		t.Fatal("missingMissionGateAssessment() = true, want false")
	}
}

func TestFailedMissionGateResultsExcludeSkipped(t *testing.T) {
	results := []mission.GateResult{
		{Name: "env", Skipped: true},
		{Name: "pass", Passed: true},
		{Name: "fail", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	filtered := failedMissionGateResults(results)
	if len(filtered) != 1 || filtered[0].Name != "fail" {
		t.Fatalf("failedMissionGateResults() = %+v", filtered)
	}
}
