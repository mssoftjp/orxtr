package mission

import (
	"fmt"
	"path/filepath"
	"strings"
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
		return fmt.Sprintf(`goal = %q
tasks = ["plan the change", "implement the change", "check plan coverage", "review the implementation", "fix valid findings", "integrate the candidate"]
done_criteria = ["declared outputs are present and verified", "the final candidate is integrated or verified as ready to integrate"]
coding_conventions = ["inspect the surrounding code before editing", "keep internal/orxtr thin and push logic into focused packages where possible"]

# Standard mission flow:
# 1. plan -> implement -> check -> review -> fix -> integrate
# 2. in git-backed workspaces, orxtr mission start defaults to worktree isolation
# 3. phase gates are auto | quality_gate | human_approval | conditional
# 4. drift is in-flight alignment control; check interprets deterministic evidence; review is semantic inspection
# 5. check/review/integrate can route with on_insufficient = rework | accept_with_warning | stop | discard
# 6. verification_gates are the mission-level home for project-defined deterministic checks
# 7. verification_gates can declare class = deterministic | environment and precondition = provider_auth:<provider>
# 8. on_budget_exhausted = pause | stop | discard can be set at mission or phase scope when cost is a hard boundary
# 9. the final integrate phase is orxtr-managed; in worktree mode it performs promotion, conflict handling, and integrated verification
# 10. keep provider continuation conservative by default: inspect/review/integrate phases use 3, implement/fix use 4

[[phases]]
name = "plan"
provider = "codex"
model = "gpt-5.4"
effort = "high"
prompt = """
Inspect the relevant code and write a concise implementation plan for this mission.
"""
mode = "inspect"
max_auto_continue = 3
outputs = ["plan.md"]

[[phases]]
name = "implement"
provider = "codex"
model = "gpt-5.4"
effort = "medium"
prompt = """
Implement the approved plan, update tests, and summarize the result.
"""
mode = "mutate"
max_auto_continue = 4
inputs = ["plan.md"]
outputs = ["implementation.md"]

[[phases]]
name = "check"
provider = "codex"
model = "gpt-5.4"
effort = "medium"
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
# alternatives: accept_with_warning | stop | discard

[[phases]]
name = "review"
provider = "codex"
model = "gpt-5.4"
effort = "high"
prompt = """
Review the implementation with a code-review mindset.
Focus on bugs, regressions, risks, and missing tests.
"""
mode = "inspect"
max_auto_continue = 3
inputs = ["plan.md", "implementation.md", "check.md"]
outputs = ["review.md"]

[[phases]]
name = "fix"
provider = "codex"
model = "gpt-5.4"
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
savepoint_message = "candidate: finalize implementation"

[[phases]]
name = "integrate"
provider = "codex"
model = "gpt-5.4"
effort = "high"
prompt = """
Let orxtr perform the final integration flow. If integration fails, route the work back with precise guidance.
"""
mode = "mutate"
max_auto_continue = 3
inputs = ["final.md"]
outputs = ["integrate.md"]
on_insufficient = "rework"
rework_target = "fix"
# integrate can also stop or discard when provider verdicts report a blocked result
`, goal), nil
	case ScaffoldTemplatePhasedTest:
		return fmt.Sprintf(`goal = %q
tasks = ["plan the test change", "implement the test change", "check routing and coverage", "review with an alternate provider", "fix valid findings", "integrate the candidate"]
done_criteria = ["declared outputs are present and verified", "the final candidate is integrated or verified as ready to integrate"]
coding_conventions = ["inspect the surrounding code before editing", "keep internal/orxtr thin and push logic into focused packages where possible"]

# Test mission flow:
# 1. keep codex as the main worker on plan / implement / fix
# 2. use claude for confirmation and review-oriented inspection
# 3. phase gates are auto | quality_gate | human_approval | conditional
# 4. drift is in-flight alignment control; check interprets deterministic evidence; review is semantic inspection
# 5. check/review/integrate can route with on_insufficient = rework | accept_with_warning | stop | discard
# 6. verification_gates are the mission-level home for project-defined deterministic checks
# 7. verification_gates can declare class = deterministic | environment and precondition = provider_auth:<provider>
# 8. these model and effort selections are test-only defaults intended to reduce token usage
# 9. keep provider continuation conservative by default: inspect/review/integrate phases use 3, implement/fix use 4

[[phases]]
name = "plan"
provider = "codex"
model = "gpt-5.4-mini"
effort = "medium"
prompt = """
Inspect the relevant code and write a concise implementation plan for this test mission.
"""
mode = "inspect"
max_auto_continue = 3
outputs = ["plan.md"]

[[phases]]
name = "implement"
provider = "codex"
model = "gpt-5.4-mini"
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
model = "claude-sonnet-4-6"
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
# alternatives: accept_with_warning | stop | discard

[[phases]]
name = "review"
provider = "claude"
model = "claude-sonnet-4-6"
effort = "medium"
prompt = """
Review the implementation with a code-review mindset.
Focus on bugs, regressions, risks, and missing tests.
"""
mode = "inspect"
max_auto_continue = 3
inputs = ["plan.md", "implementation.md", "check.md"]
outputs = ["review.md"]

[[phases]]
name = "fix"
provider = "codex"
model = "gpt-5.4-mini"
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
savepoint_message = "candidate: finalize implementation"

[[phases]]
name = "integrate"
provider = "codex"
model = "gpt-5.4-mini"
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
# integrate can also stop or discard when provider verdicts report a blocked result
`, goal), nil
	default:
		return "", fmt.Errorf("unsupported mission template %q", templateName)
	}
}
