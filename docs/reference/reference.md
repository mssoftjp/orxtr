# orxtr Reference

Complete operational reference for orxtr commands, configuration, mission TOML format, and runtime behaviors. This document is also suitable as context for LLMs operating orxtr.

## Commands

### `orxtr mission`

Manage phased missions that split a workflow into multiple provider runs with artifact handoff between phases.

```bash
orxtr mission init feature.toml
orxtr mission init --goal "Refresh mission docs" feature.toml
orxtr mission validate feature.toml
orxtr mission start feature.toml
orxtr mission start --json feature.toml
orxtr mission start --detach feature.toml
orxtr mission start --isolation inplace feature.toml
orxtr mission start --isolation worktree --target-branch main --promotion squash feature.toml
orxtr mission start --checkpoint-every 3 feature.toml
orxtr mission start --checkpoint-max-turns 20 feature.toml
orxtr mission start --drift-check --drift-every 3 --drift-action notify feature.toml
orxtr mission status
orxtr mission show
orxtr mission show --checkpoints
orxtr mission show --drift
orxtr mission continue
orxtr mission continue --accept-suggestion
orxtr mission continue --ignore-drift
orxtr mission approve
orxtr mission reject "Simplify the data layer"
orxtr mission skip
orxtr mission abort
orxtr mission promote --detail
orxtr mission discard --delete-branch
orxtr mission list
orxtr mission list --limit 5
orxtr mission artifacts
orxtr mission artifact plan.md
```

**Subcommands:**

| Subcommand | Description |
|---|---|
| `init` | Scaffold a mission TOML file from a template, or with `--goal` attempt AI-assisted drafting for the default phased template |
| `validate` | Validate mission TOML syntax, phase ordering, verification-gate inventory, artifact references, prompt budgets, and routing fields |
| `start` | Start a phased mission (supports `--json`, `--detach`, `--isolation`, `--target-branch`, `--promotion`, `--checkpoint-*`, and `--drift-*` flags) |
| `status` | Show phased mission progress and verification results |
| `show` | Full mission view with per-phase runs, inputs/outputs, artifacts, checkpoints, and drift history |
| `report` | Human-friendly execution report with `--write`, `--json`, `--debug`, and `--run` flags. Terminal and paused missions auto-materialize the report; `--write` lets you generate or refresh it explicitly. `--debug` expands with quota, evaluator health, recovery, and savepoint context. `--run` selects a specific mission run |
| `continue` | Resume a paused mission or restart detached supervision |
| `approve` | Approve current human-approval pause |
| `reject` | Reject phase and rerun with feedback |
| `skip` | Skip failed phase and continue |
| `abort` | Mark paused mission as failed |
| `promote` | Run the manual integration fallback for a completed worktree-isolated mission |
| `discard` | Remove a worktree-isolated mission's execution worktree (optionally delete the candidate branch) |
| `list` | List recent mission runs |
| `artifacts` | Show artifacts for a mission run |
| `artifact` | Print a specific mission artifact |

#### `mission init` authoring routes

- Default `phased` template + non-empty `--goal`: AI-assisted drafting with up to two repair passes, then deterministic scaffold fallback.
- `phased-test` template: test-oriented scaffold that splits work across two providers — one for plan/implement/fix/integrate, another for check/review. Swap provider assignments to match your preference or contract.
- Any other template or no `--goal`: deterministic scaffold directly.

On a TTY, `mission init` can prompt for path, goal, template, and optional seed policies. The init summary distinguishes the route via `authoring: ai_generated` vs `authoring: fallback_template`.

#### `mission start` isolation defaults

Defaults to managed `worktree` isolation in git-backed workspaces when orxtr can resolve a target branch. Falls back to `inplace` on detached HEAD without `--target-branch`. Use `--isolation inplace` only when you intentionally want to run in the current checkout.

#### `mission continue` pause awareness

| Pause type | Behavior |
|---|---|
| Approval | Advance to the next phase |
| Findings-routing | Accept findings and enter `fix` |
| Checkpoint | Continue current phase, optionally with steering feedback |
| Drift | Continue with evaluator guidance, ignore it, or pass custom feedback |
| Savepoint | Explicitly continue to finish the pending savepoint, or abort |
| Failure | Retry the current phase, optionally with feedback |
| Detached running | Restart supervision if the supervisor died |

On a TTY with no explicit arguments, `continue` opens an interactive picker.

### `orxtr doctor`

```bash
orxtr doctor
orxtr doctor --deep
orxtr doctor --json
```

`--deep` runs provider preflight checks that may consume provider usage or premium requests.

### `orxtr notify`

```bash
orxtr notify test
orxtr notify test --kind completed
orxtr notify test --title "orxtr: build finished" --message "The detached mission completed successfully."
```

`orxtr notify test` loads the effective config for the current workspace, requires `ui.notify_command` to be configured, and executes that command with synthetic `ORXTR_NOTIFY_*` values. Prefer pointing `ui.notify_command` at a script path such as `./scripts/notify-macos.sh` or `./scripts/notify-ntfy.sh` instead of embedding a long shell snippet directly in config.

### `orxtr version`

```bash
orxtr version
orxtr version --json
```

### `orxtr config`

```bash
orxtr config show
orxtr config show --json
orxtr config edit common --layer workspace --default-provider claude
orxtr config edit runtime --layer global --stall-timeout-seconds 120
orxtr config edit evaluator --layer global --evaluator-provider claude
orxtr config edit ui --layer local --notify-level default --verbose-provider-stderr true
orxtr config edit policy --layer workspace --allow-outside-git true
orxtr config edit provider codex --layer workspace --provider-model gpt-5.4-mini --provider-effort xhigh
orxtr config where
orxtr config where --all
orxtr config where --json
```

`orxtr config edit` only writes the layer you select with `--layer`. Provider edits accept `codex`, `claude`, and `copilot`.

### `orxtr init`

```bash
orxtr init
```

Creates `.orxtr/` with `config.toml`, `local.toml`, `inputs/`, and `rules/base.md`. On a TTY, also prompts for initial provider, provider tuning, and evaluator defaults.

### `orxtr sync-native`

```bash
orxtr sync-native --provider codex
orxtr sync-native --provider claude
orxtr sync-native --stdout
orxtr sync-native --force
orxtr sync-native --force --rule-set custom
orxtr sync-native --rule extra-rules.md
```

Generates `AGENTS.override.md` for Codex, `.claude/CLAUDE.md` for Claude Code. `--rule-set` selects a named rule set; `--rule` adds extra rule files.

### `orxtr hook`

```bash
orxtr hook install zsh
orxtr hook uninstall zsh
```

### `orxtr completion`

```bash
orxtr completion zsh > ~/.orxtr/_orx && echo 'fpath=(~/.orxtr $fpath)' >> ~/.zshrc
orxtr completion bash >> ~/.bashrc
orxtr completion fish > ~/.config/fish/completions/orxtr.fish
```

### `orxtr reference`

```bash
orxtr reference
orxtr reference toml
orxtr reference exits
```

Print the embedded operational reference that ships with the installed orxtr build.
On a TTY, the same guide is available from the `Reference` entry in the orxtr home screen.

### `orxtr cancel`

Deprecated. Use `orxtr mission abort` for phased missions.

## Phased Missions

Phased missions split one workflow into multiple runs with explicit artifact handoff between phases. Each phase can use a different provider.

If a phase omits `provider`, orxtr uses `default_provider` (default: `codex`).

### Mission TOML format

```toml
goal = "Add structured error codes to the API layer with backward-compatible JSON responses."
tasks = [
  "inspect existing error handling and plan the migration path",
  "implement error code types, response wrappers, and handler updates",
  "check plan coverage",
  "review for backward compatibility and missing coverage",
  "fix review findings",
  "integrate the candidate",
]
done_criteria = [
  "all existing API tests pass without modification",
  "new error responses include a machine-readable `code` field",
  "no breaking changes to existing JSON response shapes",
]
allowed_assumptions = [
  "the current error responses use unstructured string messages",
  "clients may already parse the existing JSON shape, so field removal is a breaking change",
]
forbidden_actions = [
  "do not remove or rename existing JSON response fields",
  "do not change HTTP status codes for existing endpoints",
  "do not modify unrelated packages outside the API layer",
]
escalation_triggers = [
  "a backward-compatible migration is not possible without a versioned endpoint",
  "existing tests rely on exact error string matching that conflicts with the new structure",
]
auto_response_policy = [
  "prefer minimal diffs",
  "fix lint and test errors automatically",
]
# Safety cap; actual usage varies by model and task complexity.
token_budget_total = 30000000
on_budget_exhausted = "pause"

[checkpoint]
on_max_turns = 14
action = "review"

[drift]
enabled = true
evaluate_every_n_turns = 5
mode = "self"
threshold = "minor"
action = "pause"
max_drift_score = 3
max_auto_corrections = 1
custom_criteria = [
  "Do not change HTTP status codes or remove existing JSON fields.",
  "Keep changes scoped to the API error layer.",
]

[[phases]]
name = "plan"
provider = "codex"
model = "gpt-5.4"
effort = "medium"
mode = "inspect"
max_auto_continue = 3
token_budget_total = 5000000
on_budget_exhausted = "pause"
prompt = """
Inspect the current API error handling before editing anything.

Key areas to examine:
- handler functions and their error return paths
- existing error response JSON shapes
- test assertions that depend on current error formats

Write plan.md with:
1. Current error handling patterns and their locations
2. Proposed error code type and response wrapper design
3. Migration strategy that preserves backward compatibility
4. Files to edit, in dependency order
5. Risks where the change might break existing clients
"""
outputs = ["plan.md"]
on_insufficient = "accept_with_warning"

[[phases]]
name = "implement"
provider = "codex"
model = "gpt-5.4-mini"
effort = "high"
mode = "mutate"
inputs = ["plan.md"]
outputs = ["implementation_notes.md"]
max_auto_continue = 4
token_budget_total = 15000000
on_budget_exhausted = "pause"
prompt = """
Implement the error code migration described in plan.md.

Requirements:
- add error code constants and a structured error response type
- update API handlers to use the new error type
- keep all existing JSON fields so current clients are not broken
- add the new `code` field alongside existing fields
- update or add tests for the new error structure

Write implementation_notes.md summarizing what changed and any
design decisions made during implementation.
"""

[[phases]]
name = "check"
provider = "codex"
model = "gpt-5.4"
effort = "medium"
mode = "inspect"
inputs = ["plan.md", "implementation_notes.md"]
outputs = ["check.md"]
max_auto_continue = 3
token_budget_total = 5000000
on_budget_exhausted = "pause"
on_insufficient = "rework"
rework_target = "implement"
prompt = """
Check whether the implementation satisfies the planned migration.

Write check.md with:
- completed items from the plan
- missing or incomplete items
- backward compatibility verification: are existing JSON fields preserved?
- test coverage for new error code paths

Use artifact_verdicts for check.md.
Mark insufficient if existing response shapes were broken or if
new error codes lack test coverage.
"""

[[phases]]
name = "review"
provider = "codex"
model = "gpt-5.4"
effort = "high"
mode = "inspect"
inputs = ["plan.md", "implementation_notes.md", "check.md"]
outputs = ["review.md"]
max_auto_continue = 3
token_budget_total = 5000000
on_budget_exhausted = "pause"
on_insufficient = "rework"
rework_target = "implement"
prompt = """
Review the implementation with a code-review mindset.

Focus on:
- backward compatibility regressions
- error code consistency across handlers
- missing edge cases in error paths
- test quality and coverage gaps

Write review.md with concrete findings first, summary second.
Use artifact_verdicts for review.md.
"""

[[phases]]
name = "fix"
provider = "codex"
model = "gpt-5.4-mini"
effort = "high"
mode = "mutate"
inputs = ["plan.md", "implementation_notes.md", "check.md", "review.md"]
outputs = ["final.md"]
max_auto_continue = 4
token_budget_total = 5000000
on_budget_exhausted = "pause"
savepoint = true
savepoint_auto_accept = true
savepoint_message = "candidate: add structured error codes"
prompt = """
Address the valid findings from check.md and review.md.
Do not make changes beyond what the findings require.

Write final.md summarizing:
- resolved findings
- findings intentionally left for follow-up
"""

[[phases]]
name = "integrate"
provider = "codex"
model = "gpt-5.4-mini"
effort = "medium"
mode = "mutate"
inputs = ["final.md"]
outputs = ["integrate.md"]
max_auto_continue = 3
on_insufficient = "rework"
rework_target = "fix"
prompt = """
Let orxtr perform the final integration flow.
If integration fails, route the work back with precise guidance.
"""

[[verification_gates]]
name = "tests"
command = "go test ./..."
failure_action = "escalate"
class = "deterministic"
precondition = "provider_auth:codex"

[[verification_gates]]
name = "backward_compat"
command = "rg -n '\"message\"' internal/api/response.go"
failure_action = "escalate"
class = "deterministic"
```

### Verification stack

| Layer | Role |
|---|---|
| `drift` | In-flight scope and alignment control while a phase is running |
| `check` | Inspect plan coverage and determine insufficiency routing before review |
| `verification_gates` | Mission-level project-defined deterministic acceptance commands after phase completion |
| Phase gates | Boundary routing via `auto`, `quality_gate`, `conditional`, or `human_approval` |
| `review` | Semantic inspection for bugs, regressions, risks, and missing tests |

### Phase gates

| Gate | Behavior |
|---|---|
| `auto` | Proceed immediately |
| `quality_gate` | AI-mediated review: evaluator can `auto_approve` or `auto_recover`, otherwise human approval |
| `human_approval` | Pause for human approval |
| `conditional` | Proceed if `gate_command` succeeds; on failure, evaluator triage or static `gate_failure_action` |

### Verification gates

Each gate can declare:

- `class`: `deterministic` or `environment` (default: `deterministic`)
- `precondition`: e.g. `provider_auth:<provider>` — unmet preconditions skip the gate

Failed gates can trigger evaluator-backed triage: `fundamental` → escalate, `flaky` → ignore, `fixable` → retry.

### Routing policies

Inspection phases can declare routing for insufficient/blocked results:

```toml
on_insufficient = "rework"     # rework | accept_with_warning | stop | discard
rework_target = "implement"    # required when on_insufficient = "rework"
on_budget_exhausted = "stop"   # pause | stop | discard
```

Provider results can return structured `artifact_verdicts` per output. orxtr prefers these over legacy summary string matching.

### Token budgets

```toml
token_budget_total = 30000000
on_budget_exhausted = "pause"   # pause | stop | discard
```

- Declarable at mission or phase level; phase budgets override mission budgets.
- Usage accumulated from provider-reported `usage` metadata.
- Budget boundaries evaluated after observed usage and at continuation/phase boundaries.

Status values: `within_budget`, `budget_exhausted`, `usage_unavailable`, `pending_usage`.

### Provider quota thresholds

```toml
[quota]
enabled = true

[quota.defaults]
on_threshold = "pause_after_turn"

[quota.windows.session]
enabled = true
threshold_percent = 20

[quota.windows.weekly]
enabled = true
threshold_percent = 10
```

Independent from token budgets. Currently integrates quota snapshots for `codex`. Fetched at mission start and phase boundaries.

### Artifact resolution

Later phases read artifacts from:

1. Earlier phases in the same mission run
2. Seed inputs in `.orxtr/inputs/`

Reference artifacts in gates with `{{artifact_path:name}}`.

### Worktree isolation

```bash
orxtr mission start --isolation worktree --target-branch main feature.toml
orxtr mission start --isolation worktree --promotion squash feature.toml
orxtr mission start --isolation inplace feature.toml
```

| Flag | Description |
|---|---|
| `--isolation` | `worktree` (default when target branch resolvable) or `inplace` |
| `--target-branch` | Merge target for the candidate branch |
| `--promotion` | Merge strategy: `merge`, `squash`, or `ff-only` |

The built-in final `integrate` phase performs promotion in `worktree` isolation and reruns verification in `inplace`.

Integrate phase constraints:

- Must be the final phase
- Must use `mode = "mutate"`
- Cannot declare phase gates, checkpoint policy, drift policy, or savepoint settings
- In `worktree` isolation, runs orxtr-managed promotion/integration logic
- In `inplace` isolation, reruns mission verification gates against the current checkout

When the integrate phase encounters promotion blockers, orxtr records codes such as `verification_failure`, `rebase_conflict`, `merge_conflict`, `source_workspace_dirty`, `source_workspace_branch_mismatch`, and `target_head_drift`. With `on_insufficient = "rework"` and `rework_target = "fix"`, these can reroute automatically back into `fix`.

### Savepoints

```toml
[[phases]]
name = "implement"
mode = "mutate"
savepoint = true
savepoint_auto_accept = true
savepoint_message = "implement: apply plan"
```

Creates incremental git commits on the candidate branch. Requires `worktree` isolation and git config. With `savepoint_auto_accept = true`, the savepoint serves as a recovery point without pausing for human confirmation. Use `gate = "human_approval"` on the phase instead when explicit human stops are needed.

### `max_auto_continue` defaults

Config default (`[mission_defaults].max_auto_continue`) applies uniformly to all phases. The scaffold templates use conservative per-phase values: `3` for `plan`/`check`/`review`/`integrate`, `4` for `implement`/`fix`. Phase-level values override the config default.

## Checkpoints & Drift Detection

### Checkpoints

```toml
[checkpoint]
every_n_turns = 5
on_file_patterns = ["db/migrations/*"]
on_max_turns = 20
on_task_boundary = true
action = "auto"       # "review", "notify", or "auto"
```

CLI seed flags: `--checkpoint-every`, `--checkpoint-max-turns`, `--checkpoint-on`.

### Drift detection

```toml
[drift]
enabled = true
evaluate_every_n_turns = 5
mode = "self"             # "self", "cross", or "gate"
threshold = "minor"
action = "pause"          # "pause", "notify", or "auto_correct"
max_drift_score = 3
max_auto_corrections = 2
custom_criteria = ["Must not add new dependencies"]

[[drift.gates]]
name = "lint"
command = "golangci-lint run"
max_value = 0
```

| Mode | Description |
|---|---|
| `self` | Same provider evaluates its own work in a fresh session |
| `cross` | A different provider evaluates the work |
| `gate` | Deterministic checks (tests, lint, scripts) |

CLI seed flags: `--drift-check`, `--drift-every`, `--drift-action`, `--drift-evaluator`.

Resume from drift pause:

```bash
orxtr mission continue --accept-suggestion
orxtr mission continue --ignore-drift
orxtr mission continue "Custom steering feedback"
orxtr mission continue --file feedback.md
```

## AI-Backed Evaluation

The evaluator subsystem provides semantic assessment during mission execution.

- In phased missions, the evaluator is always enabled.
- Evaluator provider follows the run/phase provider unless overridden.
- `post_run`, `phase_completion`, `gate_triage`, `conflict_triage`, `failure_triage`, `stall_recovery` are on by default.
- `phase_completion` is suppressed for single-phase missions.

### Evaluation contexts

| Context | Description |
|---|---|
| Post-run | Assess quality and completeness after a run finishes |
| Phase completion | Verify outputs and done criteria before proceeding |
| Gate triage | Classify gate failures → retry, escalate, or ignore |
| Conflict triage | Assess promotion conflicts → retry, abort, or manual |
| Failure triage | Classify failed phases → retry, skip, or abort |
| Stall recovery | Recover phases when the provider stops making progress |

## Configuration

### Layered TOML configuration

| Priority | Layer | File | Git-shared | Purpose |
|----------|-------|------|------------|---------|
| 1 (lowest) | Global | `~/.orxtr/config.toml` | — | Machine-wide defaults |
| 2 | Workspace | `<repo>/.orxtr/config.toml` | Yes | Team-shared project settings |
| 3 | Local | `<repo>/.orxtr/local.toml` | No | Personal overrides |
| 4 | Env vars | `ORXTR_PROVIDER`, `ORXTR_MODEL`, `ORXTR_EFFORT`, etc. | — | Session/CI overrides |
| 5 (highest) | CLI flags | — | — | One-off overrides |

### Full configuration reference

```toml
default_provider = "codex"
default_rule_set = "base"
context_mode = "auto"
allow_native_project_instructions = "warn"

[mission_defaults]
max_auto_continue = 3
# token_budget_total = 30000000

stall_timeout_seconds = 300
stall_recovery_grace_seconds = 60
run_timeout_seconds = 0
heartbeat_interval_seconds = 1
retention_days = 30

[execution_policy]
allow_outside_git = false

[providers.codex]
command = "codex"
model = "gpt-5.4-mini"
effort = "medium"
sandbox_inspect = "read-only"
sandbox_mutate = "workspace-write"
approval = "never"

[providers.claude]
command = "claude"
model = "claude-sonnet-4-6"
effort = "medium"
permission_inspect = "dontAsk"
permission_mutate = "dontAsk"
allowed_tools_inspect = ["Read", "Grep", "Glob"]
allowed_tools_mutate = ["Read", "Grep", "Glob", "Edit", "Write", "Bash"]

[providers.copilot]
command = "copilot"
model = ""
effort = ""

[context]
include_git = true
include_shell = true
max_git_paths = 100

[ui]
color = "auto"
verbose_provider_stderr = false
notify_level = "default"
notify_command = ""

[evaluator]
provider = "codex"
model = ""
effort = "high"
timeout_seconds = 300

[evaluator.post_run]
enabled = true

[evaluator.phase_completion]
enabled = true

[evaluator.gate_triage]
enabled = true

[evaluator.conflict_triage]
enabled = true

[evaluator.failure_triage]
enabled = true

[evaluator.stall_recovery]
enabled = true
```

### Notification environment variables

When `ui.notify_command` is set, orxtr exports generic notification variables plus run-, mission-, or event-specific fields depending on the caller.

Generic fields:

- `ORXTR_NOTIFY_KIND`
- `ORXTR_NOTIFY_TITLE`
- `ORXTR_NOTIFY_MESSAGE`

`ORXTR_NOTIFY_KIND` is one of:

- `action_required`
- `completed`
- `failed`
- `info`
- `test`

Run notification fields:

- `ORXTR_RUN_ID`
- `ORXTR_WORKSPACE_ID`
- `ORXTR_WORKSPACE_ROOT`
- `ORXTR_PROVIDER`
- `ORXTR_RUNTIME_STATE`
- `ORXTR_TASK_STATE`
- `ORXTR_STATUS`
- `ORXTR_MISSION_PATH`
- `ORXTR_ERROR_CODE`
- `ORXTR_ERROR_MESSAGE`
- `ORXTR_NOTIFY_RESPONSE`
- `ORXTR_NOTIFY_POLICY`
- `ORXTR_NOTIFY_QUESTION`
- `ORXTR_NOTIFY_JUSTIFICATION`

Mission notification fields:

- `ORXTR_MISSION_RUN_ID`
- `ORXTR_MISSION_STATUS`
- `ORXTR_MISSION_PATH`
- `ORXTR_WORKSPACE_ID`
- `ORXTR_WORKSPACE_ROOT`
- `ORXTR_MISSION_PHASE_INDEX`
- `ORXTR_MISSION_PHASE_NAME`
- `ORXTR_MISSION_PHASE_STATUS`
- `ORXTR_MISSION_PHASE_RUN_ID`

Checkpoint-specific fields:

- `ORXTR_CHECKPOINT_SEQ`
- `ORXTR_CHECKPOINT_REASON`
- `ORXTR_CHECKPOINT_ACTION`
- `ORXTR_CHECKPOINT_TURN_COUNT`

Drift-specific fields:

- `ORXTR_DRIFT_SEQ`
- `ORXTR_DRIFT_ACTION`
- `ORXTR_DRIFT_TURN_COUNT`
- `ORXTR_DRIFT_SCORE`
- `ORXTR_DRIFT_CLASSIFICATION`
- `ORXTR_DRIFT_EXPLANATION`

`orxtr notify test` also exports:

- `ORXTR_NOTIFY_TEST=1`

### Execution policy

`execution_policy.allow_outside_git` controls whether orxtr may run in directories that are not inside a git repository. The default is `false`.

Legacy provider-specific keys such as `providers.codex.allow_outside_git` are deprecated and rejected. Use `[execution_policy].allow_outside_git` instead.

## Rules

Markdown files injected as system instructions into every prompt, loaded in order (later takes precedence):

1. `<state-root>/rules/base.md` — global base rules
2. `<state-root>/rules/<rule-set>.md` — global rule set
3. `.orxtr/rules/base.md` — workspace base rules
4. `.orxtr/rules/<rule-set>.md` — workspace rule set
5. `--rule` CLI flags — inline rules

### Size limits

| Component | Limit |
|---|---|
| Total compiled prompt | 64 KiB |
| Rules section | 24 KiB |
| Context section | 16 KiB |

Trimming order when exceeded: shell history → git paths → global rules.

## Modes

| Mode | Description | Codex | Claude | Copilot |
|---|---|---|---|---|
| `inspect` | Read-only | `read-only` sandbox | `dontAsk` + read-only tools | `--excluded-tools` blocks writes |
| `mutate` | Read-write | `workspace-write` sandbox | `dontAsk` + `allowed_tools_mutate` | Full tool set |

For Claude mutate phases, `permission_mutate = "dontAsk"` only auto-approves the tools listed in `allowed_tools_mutate`. Keep file-changing tools such as `Edit`, `Write`, and `Bash` in that list unless you intentionally want a restricted mutate environment.

## Exit Codes

| Code | Meaning |
|---|---|
| `0` | Success |
| `20` | Needs user input |
| `21` | Blocked |
| `22` | Retryable error |
| `30` | Failed or interrupted |
| `40` | Usage error or invalid configuration |

## Native Instruction Files

orxtr warns when it detects `AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md`, `.claude/CLAUDE.md`, or `.claude/settings.local.json`. Control with `allow_native_project_instructions`: `warn` (default), `error`, or `ignore`.

Use `orxtr sync-native` to generate provider-native files from orxtr rules.

## Architecture

### Package map

- `cmd/orxtr` — CLI entrypoint
- `internal/orxtr` — command dispatch, rendering, dependency wiring
- `internal/execution` — run preparation, chaining, auto-continue, escalation
- `internal/supervision` — detached supervisor, provider execution, lifecycle
- `internal/mission` — loading, validation, verification gates, checkpoints, savepoints
- `internal/missionrun` — run aggregation, worktree lifecycle, continuation
- `internal/phase` — phase orchestration, artifact resolution, gate handling, evaluation
- `internal/evaluator` — semantic assessment: completion, drift, triage, prompts
- `internal/attach` — session import flow
- `internal/autoiteration`, `internal/tokenbudget`, `internal/quota` — continuation accounting, budgets, quotas
- `internal/contextx`, `internal/hook` — context collection, shell capture, native sync
- `internal/live` — state machine for runtime/task transitions
- `internal/provider/codex`, `internal/provider/claude`, `internal/provider/copilot` — provider runtimes
- `internal/store`, `internal/eventlog`, `internal/rundir` — persistence, events, run layout
- `internal/filewatch`, `internal/repopath` — file observation, path normalization
- `internal/providerapi`, `internal/appserver` — provider contracts, Codex app-server
- `internal/configx`, `internal/rule`, `internal/workspace` — config, rules, workspace resolution
- `internal/schema` — domain type definitions and constants
- `internal/artifact` — artifact naming and filtering
- `internal/errs` — error codes with hints
- `internal/ids` — ID generation
- `internal/buildinfo` — build metadata
- `internal/fsutil`, `internal/pathpolicy` — filesystem utilities, path filtering
- `internal/termstyle` — terminal styling
- `internal/shimenv` — test dependency injection

### Dependency direction

`cmd/orxtr` → `internal/orxtr` → workflow packages (`execution`, `supervision`, `mission`, `missionrun`, `phase`, `evaluator`, `attach`, `contextx`, `hook`) → support/domain packages (`autoiteration`, `tokenbudget`, `live`, `provider`, `providerapi`, `store`, `rundir`, `eventlog`, `filewatch`, `configx`, `rule`, `workspace`, `repopath`, `appserver`, `schema`, `artifact`, `errs`, `ids`, `buildinfo`, `fsutil`, `pathpolicy`, `termstyle`, `shimenv`) → standard library

Rules:

- Keep `internal/orxtr` thin. New orchestration behavior should land in a focused package first.
- Workflow packages may depend on support/domain packages, but not on `internal/orxtr`.
- Provider-specific behavior stays in `internal/provider/*` unless it becomes a shared contract in `internal/providerapi`.
- Shared types and state constants belong in `internal/schema`.
- Use `internal/store`, `internal/rundir`, and `internal/missionrun` for persistence and worktree lifecycle.

### Persistence model

orxtr persists state in two layers:

- **SQLite index** — fast lookup for workspaces, runs, mission runs, status, listing, and GC/recovery.
- **Run and mission-run files** — inspectable JSON/JSONL snapshots for prompts, context, events, results, mission state, decisions, checkpoints, drift, savepoints, promotion, and recovery.

The file layer is the durable and inspectable source. The SQLite index is the fast query surface. orxtr-owned snapshots are written atomically through temp-file-plus-rename. Read recovery and resync can rebuild missing index rows from persisted JSON snapshots.

### Runtime projection

Mission artifacts and state live in two places:

- Workspace-local under `.orxtr/runtime/missions/<mission-run-id>/` in the execution workspace (primary for phase handoff)
- State-root copies under `<state-root>/state/workspaces/<workspace-id>/` (mirrors for history and recovery)

Later phases resolve artifacts from:

1. Current mission run's workspace-local runtime projection
2. Earlier phases via state-root per-run copies
3. Seed inputs in `.orxtr/inputs/`

### State model

Runs track two dimensions:

- `runtime_state` — process lifecycle: `queued`, `starting`, `running`, `stalled`, `completed`, `failed`, `interrupted`
- `task_state` — task outcome: `in_progress`, `done`, `needs_input`, `blocked`, `retryable_error`, `partial_output`

Mission runs layer mission-level status on top: `running`, `paused_approval`, `paused_findings_routing`, `paused_checkpoint`, `paused_drift`, `paused_failure`, `paused_savepoint`, `completed`, `failed`, `aborted`.

This separation allows detached supervision, stale-supervisor recovery, auto-continue, and operator-facing diagnosis to coexist.

## Data Storage

Run data stored under `~/.orxtr/` (or `ORXTR_STATE_ROOT`). Mission execution also projects state under `.orxtr/runtime/missions/<mission-run-id>/` in the execution workspace.

```
<state-root>/
├── config.toml
├── rules/
├── worktrees/
├── trial-worktrees/
└── state/
    ├── index.sqlite
    └── workspaces/
        └── <workspace-id>/
            ├── mission-runs/
            │   └── <mission-run-id>/
            │       ├── mission-run.json
            │       ├── artifact-manifest.json
            │       ├── checkpoints.jsonl
            │       ├── drift.jsonl
            │       ├── savepoints.jsonl
            │       ├── promotion.jsonl
            │       └── lock
            └── runs/
                └── <run-id>/
                    ├── run.json
                    ├── prompt.compiled.md
                    ├── result.json
                    ├── context.json
                    ├── events.norm.jsonl
                    ├── provider.stdout.jsonl
                    ├── provider.stderr.log
                    ├── git.before.json
                    ├── git.after.json
                    ├── decisions.jsonl
                    ├── supervisor.pid
                    └── artifacts/
```

## Troubleshooting

### `orxtr doctor` reports a failure

Run `orxtr doctor --json`. Common issues:
- **Provider not found** — install the CLI and add to `PATH`
- **Auth required** — run the provider's auth flow (e.g. `codex auth`)
- **Not in a git repo** — enable `[execution_policy].allow_outside_git = true` if intentional

### Claude provider returns `retryable_error`

Inspect the affected mission with `orxtr mission show` and `orxtr mission report`.

### Inspecting what was sent to the provider

Each run saves `prompt.compiled.md` under `<state-root>/state/workspaces/<workspace-id>/runs/<run-id>/`.
