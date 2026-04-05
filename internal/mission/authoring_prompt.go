package mission

import (
	"fmt"
	"strings"
)

type missionDraftPromptInput struct {
	Goal            string
	Attempt         int
	LastCandidate   string
	LastError       string
	ExampleMission  string
	WorkspaceRoot   string
	WorkspaceIsGit  bool
	DefaultProvider string
}

func buildMissionDraftPrompt(input missionDraftPromptInput) string {
	var b strings.Builder
	b.WriteString("You are authoring an orxtr phased mission TOML.\n")
	b.WriteString("Return a valid orxtr structured result.\n")
	b.WriteString("Put the complete mission TOML in artifacts[\"mission.toml\"].\n")
	b.WriteString("Set task_state to done, next_action to none, and questions to [].\n")
	b.WriteString("Do not rely on summary_md as the mission payload.\n\n")

	b.WriteString("## Goal\n")
	b.WriteString(strings.TrimSpace(input.Goal))
	b.WriteString("\n\n")

	b.WriteString("## Mission Schema Reference\n")
	b.WriteString("- Emit one mission TOML file, not prose.\n")
	b.WriteString("- The draft must define a phased mission with ordered [[phases]].\n")
	b.WriteString("- The mission must pass orxtr's real validator.\n")
	b.WriteString("- Prefer the smallest structure that still fits the goal.\n")
	b.WriteString("- Omit provider/model/effort unless there is a concrete reason to override inherited defaults.\n")
	b.WriteString("- When setting max_auto_continue, keep it conservative: prefer 3 for inspect/review/integrate phases and 4 for implement/fix-style mutate phases.\n")
	b.WriteString("- Do not use high continuation limits such as 8 or 10 unless the goal explicitly justifies them.\n")
	b.WriteString("- Avoid checkpoint, drift, evaluator, savepoint, and auto-response policy unless the goal clearly justifies them.\n")
	if input.WorkspaceIsGit {
		b.WriteString("- In git-backed workspaces, a non-trivial mutate mission should usually end with integrate.\n")
	}

	b.WriteString("\n## Shared Authoring Inventory\n")
	b.WriteString(buildAuthoringInventorySection())

	b.WriteString("\n## Example Mission\n```toml\n")
	b.WriteString(strings.TrimSpace(input.ExampleMission))
	b.WriteString("\n```\n")

	if input.Attempt > 1 {
		b.WriteString("\n## Repair Retry\n")
		fmt.Fprintf(&b, "This is repair attempt %d.\n", input.Attempt)
		b.WriteString("Repair the prior draft instead of redrafting from scratch.\n")
		b.WriteString("Keep valid structure and only change what is needed to satisfy validation.\n")
		if strings.TrimSpace(input.LastError) != "" {
			b.WriteString("\n### Validator Error\n")
			b.WriteString(strings.TrimSpace(input.LastError))
			b.WriteString("\n")
		}
		if strings.TrimSpace(input.LastCandidate) != "" {
			b.WriteString("\n### Prior Draft\n```toml\n")
			b.WriteString(strings.TrimSpace(input.LastCandidate))
			b.WriteString("\n```\n")
		}
	}

	b.WriteString("\n## Output Contract\n")
	b.WriteString("- Return one valid mission TOML in artifacts[\"mission.toml\"].\n")
	b.WriteString("- Use conventional artifacts such as plan.md, implementation.md, check.md, review.md, final.md, integrate.md.\n")
	b.WriteString("- Keep the mission aligned with phased scaffold defaults unless the goal or workspace signals justify specialization.\n")
	return b.String()
}

func buildAuthoringInventorySection() string {
	return strings.TrimSpace(`
- Workflow shape:
  - emit only the phased shape in this slice
  - the standard sequence is plan -> implement -> check -> review -> fix -> integrate
- Phase roles:
  - plan: inspect code and write the implementation plan
  - implement: perform the main changes
  - check: inspect plan coverage, interpret deterministic validation, and decide insufficiency routing before review
  - review: inspect for bugs, regressions, risks, and missing tests
  - fix: address valid findings and summarize final state
  - integrate: let orxtr manage the final integration flow
- Verification roles:
  - drift: in-flight scope and alignment monitoring during a phase
  - check: deterministic evidence interpretation and adequacy routing
  - verification_gates: mission-level project-defined deterministic acceptance checks
  - phase gates: boundary routing and approval via auto | quality_gate | conditional | human_approval
  - review: semantic inspection after deterministic evidence is summarized
- Gate patterns:
  - auto
  - quality_gate
  - conditional
  - human_approval
  - prefer non-stop routing over human approval when the mission can continue safely
- Verification gate details:
  - verification_gates can declare class = deterministic | environment
  - verification_gates can declare precondition = provider_auth:<provider>
  - unmet preconditions skip the gate instead of failing it
  - failed gates can be triaged as fixable | flaky | fundamental and mapped back to retry | ignore | escalate
- Isolation guidance:
  - inherit existing runtime defaults
  - prefer worktree for non-trivial mutate work
  - do not invent separate authoring-only isolation semantics
- Verification patterns:
  - check-phase deterministic validation interpretation and insufficiency routing
  - inspect phases with on_insufficient should return artifact_verdicts for each declared output
  - if an audit reports partially_done or not_done, mark the relevant output verdict insufficient unless the unfinished work is explicitly deferred to a later phase
  - keep machine-readable verdicts in artifact_verdicts and evaluator_payload rather than summary_md
  - verification_gates for project-defined deterministic checks
  - review/fix loop for non-trivial mutate work
  - on_insufficient = rework | accept_with_warning | stop | discard for inspect-style phases
  - on_budget_exhausted = pause | stop | discard at mission or phase scope when cost is a hard boundary
- Artifact naming conventions:
  - plan.md
  - implementation.md
  - check.md
  - review.md
  - final.md
  - integrate.md
- Provider/model/effort guidance:
  - inherit by default
  - override only with a concrete reason
  - keep provider switching out of the default path
  - drift cross mode is the narrow current-state exception unless evaluator_provider overrides it
- Auto-continue guidance:
  - max_auto_continue only caps provider continuation within a phase; it is not a reroute cap
  - prefer conservative explicit limits when the mission sets them
  - plan/check/review/integrate usually use 3
  - implement/fix usually use 4
  - avoid 8 or 10 unless the mission has a specific, defended reason
`)
}
