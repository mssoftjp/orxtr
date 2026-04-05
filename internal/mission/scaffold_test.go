package mission

import (
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestRenderScaffoldPhasedTest(t *testing.T) {
	text, err := RenderScaffold(ScaffoldTemplatePhasedTest, "feature_test.toml", "Exercise the test profile")
	if err != nil {
		t.Fatalf("RenderScaffold(phased-test): %v", err)
	}
	for _, needle := range []string{
		`provider = "codex"`,
		`model = "gpt-5.4-mini"`,
		`effort = "medium"`,
		`provider = "claude"`,
		`model = "claude-sonnet-4-6"`,
		`max_auto_continue = 3`,
		`max_auto_continue = 4`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("RenderScaffold(phased-test) missing %q:\n%s", needle, text)
		}
	}
}

func TestRenderScaffoldPhasedDocumentsRoutingPolicies(t *testing.T) {
	text, err := RenderScaffold(ScaffoldTemplatePhased, "feature.toml", "Exercise routing policies")
	if err != nil {
		t.Fatalf("RenderScaffold(phased): %v", err)
	}
	for _, needle := range []string{
		`phase gates are auto | quality_gate | human_approval | conditional`,
		`drift is in-flight alignment control; check interprets deterministic evidence; review is semantic inspection`,
		`on_insufficient = "rework"`,
		`rework_target = "implement"`,
		`accept_with_warning | stop | discard`,
		`verification_gates can declare class = deterministic | environment and precondition = provider_auth:<provider>`,
		`on_budget_exhausted = pause | stop | discard`,
		`keep provider continuation conservative by default: inspect/review/integrate phases use 3, implement/fix use 4`,
		`Summarize deterministic validation results, what is proven vs still weakly validated,`,
		`Do not do semantic bug-hunting here; reserve that for review.`,
		`Return artifact_verdicts for each declared output.`,
		`If any substantive plan item is partially_done or not_done, mark the relevant output verdict insufficient`,
		`Keep task_state=done for a completed audit; use blocked only for external dependency or policy blockers.`,
		`Treat verification as the project-defined acceptance commands and deterministic checks, not as a replacement for review.`,
		`provider verdicts report a blocked result`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("RenderScaffold(phased) missing %q:\n%s", needle, text)
		}
	}
}

func TestAppendAutoResponseAnswers(t *testing.T) {
	var b strings.Builder
	appendAutoResponseAnswers(&b, []schema.AutoResponseAnswer{
		{
			QuestionMatch: []string{"  login  ", "", "auth"},
			Answer:        "  Use the shared sandbox account. ",
			Basis:         " onboarding.md ",
		},
		{
			Answer: "  Routine answer  ",
		},
		{
			QuestionMatch: []string{"skip"},
			Answer:        "   ",
		},
	})

	text := b.String()
	for _, needle := range []string{
		"Auto-response answers:",
		"- match: login, auth -> Use the shared sandbox account. [basis: onboarding.md]",
		"- match: (any routine question) -> Routine answer",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("appendAutoResponseAnswers() missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "skip") {
		t.Fatalf("appendAutoResponseAnswers() rendered blank answer entry:\n%s", text)
	}
}

func TestRenderScaffoldDefaultsGoalFromMissionPath(t *testing.T) {
	text, err := RenderScaffold("", "feature_test.toml", "")
	if err != nil {
		t.Fatalf("RenderScaffold(defaults): %v", err)
	}
	for _, needle := range []string{
		`goal = "feature test"`,
		`provider = "codex"`,
		`model = "gpt-5.4"`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("RenderScaffold(defaults) missing %q:\n%s", needle, text)
		}
	}
}

func TestRenderScaffoldUsesFallbackGoalWhenMissionPathIsBlank(t *testing.T) {
	text, err := RenderScaffold("", "---.toml", "")
	if err != nil {
		t.Fatalf("RenderScaffold(fallback goal): %v", err)
	}
	if !strings.Contains(text, `goal = "Fill in the mission goal"`) {
		t.Fatalf("RenderScaffold(fallback goal) = %s", text)
	}
}

func TestRenderScaffoldRejectsUnknownTemplate(t *testing.T) {
	if _, err := RenderScaffold("unknown", "feature.toml", "Goal"); err == nil {
		t.Fatal("RenderScaffold(unknown) error = nil, want failure")
	}
}
