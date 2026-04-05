package mission

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mssoftjp/orxtr/internal/catalog"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const (
	ScaffoldTemplatePhased     = "phased"
	ScaffoldTemplatePhasedTest = "phased-test"
)

func RenderScaffold(templateName, missionPath, goal string) (string, error) {
	templateName = strings.TrimSpace(templateName)
	if templateName == "" {
		templateName = ScaffoldTemplatePhased
	}
	goal = strings.TrimSpace(goal)
	if goal == "" {
		base := strings.TrimSuffix(filepath.Base(strings.TrimSpace(missionPath)), filepath.Ext(strings.TrimSpace(missionPath)))
		base = strings.ReplaceAll(base, "-", " ")
		base = strings.ReplaceAll(base, "_", " ")
		goal = strings.TrimSpace(base)
		if goal == "" {
			goal = "Fill in the mission goal"
		}
	}
	switch templateName {
	case ScaffoldTemplatePhased:
		fullHint, err := scaffoldModelHint("full")
		if err != nil {
			return "", err
		}
		miniHint, err := scaffoldModelHint("mini")
		if err != nil {
			return "", err
		}
		return fmt.Sprintf(`goal = %q
tasks = ["plan the change", "implement the change", "check plan coverage", "review the implementation", "fix valid findings", "integrate the candidate"]
done_criteria = ["declared outputs are present and verified", "the final candidate is integrated or verified as ready to integrate"]
coding_conventions = ["inspect the surrounding code before editing", "keep internal/orxtr thin and push logic into focused packages where possible"]

# Auto-flow policy: guides evaluator auto-responses when providers return needs_input
auto_response_policy = ["prefer existing patterns over inventing new abstractions", "fix lint and test errors automatically", "if unsure about scope, keep changes minimal"]

# Safety net: only escalate to human for truly destructive actions
escalation_triggers = ["delete production", "drop database", "force push to main"]

# Standard mission flow:
# 1. plan -> implement -> check -> review -> fix -> integrate
# 2. every inspect phase has on_insufficient so routing never stalls
# 3. savepoints auto-accept; use gate = "human_approval" for explicit human stops
# 4. provider/model/effort inherit from config.toml; uncomment to override per phase
# 5. on_budget_exhausted = pause | stop | discard at mission or phase scope when cost is a hard boundary

[[phases]]
name = "plan"
# provider = "codex"   # or "claude"
# %s
# effort = "high"
prompt = """
Inspect the relevant code and write a concise implementation plan for this mission.
"""
mode = "inspect"
max_auto_continue = 3
outputs = ["plan.md"]
on_insufficient = "accept_with_warning"

[[phases]]
name = "implement"
# provider = "codex"   # or "claude"
# %s
# effort = "medium"
prompt = """
Implement the approved plan, update tests, and summarize the result.
"""
mode = "mutate"
max_auto_continue = 4
inputs = ["plan.md"]
outputs = ["implementation.md"]

[[phases]]
name = "check"
# provider = "codex"   # or "claude"
# %s
# effort = "medium"
prompt = """
Check whether the implementation actually covers the approved plan before review.
Summarize deterministic validation results, what is proven vs still weakly validated,
and whether insufficient or blocked outcomes should route back to implement.
Do not do semantic bug-hunting here; reserve that for review.
Return artifact_verdicts for each declared output.
If any substantive plan item is partially_done or not_done, mark the relevant output verdict insufficient unless the unfinished work is explicitly deferred to a later phase.
Keep task_state=done for a completed audit; use blocked only for external dependency or policy blockers.
"""
mode = "inspect"
max_auto_continue = 3
inputs = ["plan.md", "implementation.md"]
outputs = ["check.md"]
on_insufficient = "rework"
rework_target = "implement"

[[phases]]
name = "review"
# provider = "codex"   # or "claude"
# %s
# effort = "high"
prompt = """
Review the implementation with a code-review mindset.
Focus on bugs, regressions, risks, and missing tests.
"""
mode = "inspect"
max_auto_continue = 3
inputs = ["plan.md", "implementation.md", "check.md"]
outputs = ["review.md"]
on_insufficient = "rework"
rework_target = "implement"

[[phases]]
name = "fix"
# provider = "codex"   # or "claude"
# %s
# effort = "medium"
prompt = """
Address the valid check and review findings, run verification, and summarize the final state.
Treat verification as the project-defined acceptance commands and deterministic checks, not as a replacement for review.
"""
mode = "mutate"
max_auto_continue = 4
inputs = ["plan.md", "implementation.md", "check.md", "review.md"]
outputs = ["final.md"]
savepoint = true
savepoint_auto_accept = true
savepoint_message = "candidate: finalize implementation"

[[phases]]
name = "integrate"
# provider = "codex"   # or "claude"
# %s
# effort = "medium"
prompt = """
Let orxtr perform the final integration flow. If integration fails, route the work back with precise guidance.
"""
mode = "mutate"
max_auto_continue = 3
inputs = ["final.md"]
outputs = ["integrate.md"]
on_insufficient = "rework"
rework_target = "fix"
`, goal, fullHint, fullHint, fullHint, fullHint, fullHint, miniHint), nil
	case ScaffoldTemplatePhasedTest:
		codexMini, err := scaffoldModelValue(schema.ProviderCodex, "mini")
		if err != nil {
			return "", err
		}
		claudeMini, err := scaffoldModelValue(schema.ProviderClaude, "mini")
		if err != nil {
			return "", err
		}
		return fmt.Sprintf(`goal = %q
tasks = ["plan the test change", "implement the test change", "check routing and coverage", "review with an alternate provider", "fix valid findings", "integrate the candidate"]
done_criteria = ["declared outputs are present and verified", "the final candidate is integrated or verified as ready to integrate"]
coding_conventions = ["inspect the surrounding code before editing", "keep internal/orxtr thin and push logic into focused packages where possible"]

# Auto-flow policy: guides evaluator auto-responses when providers return needs_input
auto_response_policy = ["prefer existing patterns over inventing new abstractions", "fix lint and test errors automatically", "if unsure about scope, keep changes minimal"]

# Safety net: only escalate to human for truly destructive actions
escalation_triggers = ["delete production", "drop database", "force push to main"]

# Test mission flow:
# 1. two providers split the work: one for plan/implement/fix/integrate, another for check/review
# 2. swap provider assignments to match your preference or contract
# 3. model and effort selections are test-only defaults to reduce token usage
# 4. every inspect phase has on_insufficient so routing never stalls

[[phases]]
name = "plan"
provider = "codex"
model = %q
effort = "medium"
prompt = """
Inspect the relevant code and write a concise implementation plan for this test mission.
"""
mode = "inspect"
max_auto_continue = 3
outputs = ["plan.md"]
on_insufficient = "accept_with_warning"

[[phases]]
name = "implement"
provider = "codex"
model = %q
effort = "medium"
prompt = """
Implement the approved plan for the test mission, update tests, and summarize the result.
"""
mode = "mutate"
max_auto_continue = 4
inputs = ["plan.md"]
outputs = ["implementation.md"]

[[phases]]
name = "check"
provider = "claude"
model = %q
effort = "medium"
prompt = """
Check whether the implementation actually follows the plan and whether the routing still makes sense.
Summarize deterministic validation results, what is proven vs still weakly validated,
and whether insufficient or blocked outcomes should route back to implement.
Do not do semantic bug-hunting here; reserve that for review.
Return artifact_verdicts for each declared output.
If any substantive plan item is partially_done or not_done, mark the relevant output verdict insufficient unless the unfinished work is explicitly deferred to a later phase.
Keep task_state=done for a completed audit; use blocked only for external dependency or policy blockers.
"""
mode = "inspect"
max_auto_continue = 3
inputs = ["plan.md", "implementation.md"]
outputs = ["check.md"]
on_insufficient = "rework"
rework_target = "implement"

[[phases]]
name = "review"
provider = "claude"
model = %q
effort = "medium"
prompt = """
Review the implementation with a code-review mindset.
Focus on bugs, regressions, risks, and missing tests.
"""
mode = "inspect"
max_auto_continue = 3
inputs = ["plan.md", "implementation.md", "check.md"]
outputs = ["review.md"]
on_insufficient = "rework"
rework_target = "implement"

[[phases]]
name = "fix"
provider = "codex"
model = %q
effort = "medium"
prompt = """
Address the valid check and review findings, run verification, and summarize the final state.
Treat verification as the project-defined acceptance commands and deterministic checks, not as a replacement for review.
"""
mode = "mutate"
max_auto_continue = 4
inputs = ["plan.md", "implementation.md", "check.md", "review.md"]
outputs = ["final.md"]
savepoint = true
savepoint_auto_accept = true
savepoint_message = "candidate: finalize implementation"

[[phases]]
name = "integrate"
provider = "codex"
model = %q
effort = "medium"
prompt = """
Let orxtr perform the final integration flow for this test mission. If integration fails, route the work back with precise guidance.
"""
mode = "mutate"
max_auto_continue = 3
inputs = ["final.md"]
outputs = ["integrate.md"]
on_insufficient = "rework"
rework_target = "fix"
`, goal, codexMini, codexMini, claudeMini, claudeMini, codexMini, codexMini), nil
	default:
		return "", fmt.Errorf("unsupported mission template %q", templateName)
	}
}

func scaffoldModelHint(tier string) (string, error) {
	left, ok := catalog.MustBuiltin().FirstModelByTier(schema.ProviderCodex, tier)
	if !ok {
		return "", fmt.Errorf("missing built-in model for provider %q tier %q", schema.ProviderCodex, tier)
	}
	right, ok := catalog.MustBuiltin().FirstModelByTier(schema.ProviderClaude, tier)
	if !ok {
		return "", fmt.Errorf("missing built-in model for provider %q tier %q", schema.ProviderClaude, tier)
	}
	spacer := "  "
	if strings.TrimSpace(tier) == "full" {
		spacer = "    "
	}
	return fmt.Sprintf(`model = %q%s# or %q`, left.Value, spacer, right.Value), nil
}

func scaffoldModelValue(provider, tier string) (string, error) {
	entry, ok := catalog.MustBuiltin().FirstModelByTier(provider, tier)
	if !ok {
		return "", fmt.Errorf("missing built-in model for provider %q tier %q", provider, tier)
	}
	return entry.Value, nil
}
