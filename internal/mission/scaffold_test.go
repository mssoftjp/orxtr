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
		// auto-flow infrastructure
		`auto_response_policy = [`,
		`escalation_triggers = [`,
		// routing on every inspect phase
		`on_insufficient = "rework"`,
		`rework_target = "implement"`,
		`rework_target = "fix"`,
		// savepoint auto-accept
		`savepoint_auto_accept = true`,
		// commented-out provider/model hints
		`# provider = "codex"   # or "claude"`,
		`# model = "gpt-5.4"    # or "claude-opus-4-6"`,
		`# model = "gpt-5.4-mini"  # or "claude-sonnet-4-6"`,  // integrate
		// on_budget_exhausted documented in header
		`on_budget_exhausted = pause | stop | discard`,
		// check-phase prompt content
		`Summarize deterministic validation results, what is proven vs still weakly validated,`,
		`Do not do semantic bug-hunting here; reserve that for review.`,
		`Return artifact_verdicts for each declared output.`,
		`If any substantive plan item is partially_done or not_done, mark the relevant output verdict insufficient`,
		`Keep task_state=done for a completed audit; use blocked only for external dependency or policy blockers.`,
		`Treat verification as the project-defined acceptance commands and deterministic checks, not as a replacement for review.`,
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
		`# provider = "codex"`,
		`# model = "gpt-5.4"`,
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
