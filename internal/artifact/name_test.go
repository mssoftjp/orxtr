package artifact

import "testing"

func TestValidateName(t *testing.T) {
	if err := ValidateName("plan.md", "artifact"); err != nil {
		t.Fatalf("ValidateName(valid) = %v", err)
	}
	if err := ValidateName(" nested/plan.md ", "artifact"); err == nil {
		t.Fatal("ValidateName(nested) error = nil, want failure")
	}
	if err := ValidateName(" ", "artifact"); err == nil {
		t.Fatal("ValidateName(empty) error = nil, want failure")
	}
}

func TestFilterMap(t *testing.T) {
	filtered := FilterMap(map[string]string{
		"plan.md":                      "# Plan\n",
		" files_created_or_updated:[ ": "invalid",
		"nested/plan.md":               "invalid",
	})
	if len(filtered) != 1 {
		t.Fatalf("len(filtered) = %d, want 1 (%+v)", len(filtered), filtered)
	}
	if filtered["plan.md"] != "# Plan\n" {
		t.Fatalf("filtered = %+v, want plan.md entry", filtered)
	}
}
