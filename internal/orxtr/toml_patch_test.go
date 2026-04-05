package orxtr

import (
	"strings"
	"testing"
)

func TestSetSimpleTOMLKeyInsertsIntoExistingTerminalSection(t *testing.T) {
	input := "[evaluator]\n" +
		"enabled = false\n"

	got := setSimpleTOMLKey(input, []string{"evaluator"}, "provider", quoted("codex"))

	if strings.Count(got, "[evaluator]") != 1 {
		t.Fatalf("setSimpleTOMLKey() duplicated section header:\n%s", got)
	}
	if !strings.Contains(got, "provider = \"codex\"") {
		t.Fatalf("setSimpleTOMLKey() missing inserted key:\n%s", got)
	}
}

func TestUnsetSimpleTOMLKeyRemovesExistingRootKey(t *testing.T) {
	input := "default_provider = \"codex\"\n" +
		"default_rule_set = \"workspace\"\n" +
		"\n[evaluator]\n" +
		"enabled = false\n"

	got := unsetSimpleTOMLKey(input, nil, "default_rule_set")

	if strings.Contains(got, "default_rule_set") {
		t.Fatalf("unsetSimpleTOMLKey() kept removed key:\n%s", got)
	}
	if !strings.Contains(got, "default_provider = \"codex\"") || !strings.Contains(got, "[evaluator]") {
		t.Fatalf("unsetSimpleTOMLKey() removed unrelated content:\n%s", got)
	}
}

func TestPatchWorkspaceConfigDefaultsHandlesTerminalEvaluatorSection(t *testing.T) {
	input := []byte("[evaluator]\n" +
		"enabled = false\n")

	got, err := patchWorkspaceConfigDefaults(input, "codex", "", "")
	if err != nil {
		t.Fatalf("patchWorkspaceConfigDefaults() error = %v", err)
	}
	text := string(got)
	if strings.Count(text, "[evaluator]") != 1 {
		t.Fatalf("patchWorkspaceConfigDefaults() duplicated evaluator section:\n%s", text)
	}
	if !strings.Contains(text, "default_provider = \"codex\"") {
		t.Fatalf("patchWorkspaceConfigDefaults() missing default_provider:\n%s", text)
	}
	if !strings.Contains(text, "enabled = true") {
		t.Fatalf("patchWorkspaceConfigDefaults() missing evaluator.enabled update:\n%s", text)
	}
}
