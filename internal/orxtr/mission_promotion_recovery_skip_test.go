package orxtr

import (
	"testing"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestPromotionHasBlockingGateFailureIgnoresSkippedGates(t *testing.T) {
	results := []missionpkg.GateResult{
		{Name: "env", Skipped: true, FailureAction: schema.GateFailureEscalate},
	}
	if promotionHasBlockingGateFailure(results) {
		t.Fatal("promotionHasBlockingGateFailure() = true, want false")
	}
}

func TestStaticPromotionGateFailureActionIgnoresSkippedGates(t *testing.T) {
	results := []missionpkg.GateResult{
		{Name: "env", Skipped: true, FailureAction: schema.GateFailureEscalate},
		{Name: "verify", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	if got := staticPromotionGateFailureAction(results); got != schema.GateFailureRetry {
		t.Fatalf("staticPromotionGateFailureAction() = %q, want %q", got, schema.GateFailureRetry)
	}
}

func TestPromotionFailedGateResultsExcludeSkipped(t *testing.T) {
	results := []missionpkg.GateResult{
		{Name: "env", Skipped: true, FailureAction: schema.GateFailureEscalate},
		{Name: "pass", Passed: true, FailureAction: schema.GateFailureRetry},
		{Name: "ignored", Passed: false, FailureAction: schema.GateFailureIgnore},
		{Name: "verify", Passed: false, FailureAction: schema.GateFailureRetry},
	}
	filtered := promotionFailedGateResults(results)
	if len(filtered) != 1 || filtered[0].Name != "verify" {
		t.Fatalf("promotionFailedGateResults() = %+v", filtered)
	}
}
