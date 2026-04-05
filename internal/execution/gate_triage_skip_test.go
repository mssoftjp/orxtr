package execution

import (
	"testing"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestStaticGateFailureActionIgnoresSkippedGates(t *testing.T) {
	results := []mission.GateResult{
		{Name: "env", Skipped: true, FailureAction: schema.GateFailureEscalate},
		{Name: "test", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	if got := staticGateFailureAction(results); got != schema.GateFailureRetry {
		t.Fatalf("staticGateFailureAction() = %q, want %q", got, schema.GateFailureRetry)
	}
}

func TestMissingFailedGateAssessmentIgnoresSkippedGates(t *testing.T) {
	results := []mission.GateResult{
		{Name: "env", Skipped: true, FailureAction: schema.GateFailureEscalate},
		{Name: "test", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	assessments := []evaluator.GateTriageAssessment{{
		Name:              "test",
		FailureType:       "fixable",
		RecommendedAction: schema.GateFailureRetry,
	}}
	if missingFailedGateAssessment(results, assessments) {
		t.Fatal("missingFailedGateAssessment() = true, want false")
	}
}

func TestFailedGateResultsExcludeSkipped(t *testing.T) {
	results := []mission.GateResult{
		{Name: "env", Skipped: true},
		{Name: "pass", Passed: true},
		{Name: "fail", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	filtered := failedGateResults(results)
	if len(filtered) != 1 || filtered[0].Name != "fail" {
		t.Fatalf("failedGateResults() = %+v", filtered)
	}
}
