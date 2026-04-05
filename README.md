# orxtr

[![CI](https://github.com/mssoftjp/orxtr/actions/workflows/ci.yml/badge.svg)](https://github.com/mssoftjp/orxtr/actions/workflows/ci.yml)
![Go](https://img.shields.io/github/go-mod/go-version/mssoftjp/orxtr)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

A local CLI orchestrator for AI coding agents. orxtr wraps provider CLIs (Codex, Claude Code) — using your existing subscriptions, not API keys — and adds structured execution: phased mission pipelines, worktree isolation, checkpoint/drift supervision, AI-backed evaluation, and durable state, so you can run multi-step AI tasks reproducibly from your terminal.

> **Status:** Public preview (v0.1.0). macOS (Apple Silicon). Copilot is usable as a worker provider on a limited basis.

## Why orxtr?

AI coding agents handle single-turn tasks well, but larger work — plan, implement, review, fix — requires you to manually steer every step, lose context between sessions, and hope the agent stays on track.

orxtr lets you define the full workflow once as a **mission** and takes care of the rest:

- **Subscription-based** — works through provider CLIs with your existing plans, no API keys or usage-based billing
- **Multi-phase execution** — chain planning, implementation, review, and fix stages into a single flow
- **Worktree isolation** — run in a managed git worktree so your main checkout stays clean
- **Checkpoints & drift detection** — supervise in-flight work with periodic AI-backed evaluation
- **Token & quota budgets** — guardrails that pause before you burn through limits
- **Verification gates** — run tests or linters as phase exit conditions
- **Durable state** — run history, artifacts, and mission progress persist locally across sessions

## Requirements

- macOS (Apple Silicon)
- git
- At least one provider CLI installed and authenticated:
  - [Codex](https://github.com/openai/codex) (`codex`)
  - [Claude Code](https://github.com/anthropics/claude-code) (`claude`)
- Go 1.24+ (only if building from source)

## Installation

### From release archive (recommended)

```bash
base="https://github.com/mssoftjp/orxtr/releases/latest/download"
curl -L -O "$base/checksums.txt"
archive="$(awk '/darwin_arm64\\.tar\\.gz$/ {print $2; exit}' checksums.txt)"
curl -L -O "$base/$archive"
shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf "$archive"
mkdir -p "$HOME/.local/bin"
install -m 0755 "${archive%.tar.gz}" "$HOME/.local/bin/orxtr"
orxtr doctor
```

Make sure `$HOME/.local/bin` is on your `PATH`:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

### From source

```bash
git clone https://github.com/mssoftjp/orxtr.git
cd orxtr
make install
orxtr version
```

## Quick Start

After installing orxtr, ask your AI agent (Codex or Claude Code):

> Use orxtr for this task. First run `orxtr doctor` to check the environment,
> then `orxtr init` to set up the workspace, then read `orxtr reference`.
> Create a `mission.toml` for the work below, validate it,
> and start the mission. Report the mission file path and run id.
>
> **Goal:** Refactor the auth module
> **Done when:** All existing tests pass, new session handling is in place

The agent reads the embedded reference, learns the mission TOML format, scaffolds a mission, validates it, and starts execution. orxtr then runs the mission as a phased pipeline (plan → implement → review → fix), pausing at approval gates and supervising with checkpoints and drift detection.

You can check progress anytime with `orxtr mission show` and `orxtr mission report`.

### Running missions manually

You can also run orxtr directly from the terminal:

```bash
orxtr doctor
cd your-repo
orxtr init
orxtr mission init --goal "Refactor the auth module" auth.toml
orxtr mission validate auth.toml
orxtr mission start auth.toml
```

### Example mission TOML

`orxtr mission init --goal` generates a full mission TOML with AI-assisted drafting. Below is a minimal hand-written example — see [`docs/reference/reference.md`](docs/reference/reference.md) for a complete annotated version with token budgets, checkpoints, drift detection, and verification gates.

```toml
goal = "Add structured error codes to the API layer."
tasks = ["plan the migration", "implement error codes", "review", "fix"]
done_criteria = ["existing API tests pass", "new error responses include a code field"]
forbidden_actions = ["do not remove existing JSON response fields"]
token_budget_total = 30000000   # safety cap; actual usage varies by model and task complexity
on_budget_exhausted = "pause"

[[phases]]
name = "plan"
mode = "inspect"
prompt = """
Inspect current API error handling patterns and response shapes.
Write plan.md with the migration strategy and files to edit.
"""
outputs = ["plan.md"]

[[phases]]
name = "implement"
mode = "mutate"
inputs = ["plan.md"]
prompt = """
Implement the error code migration described in plan.md.
Add the new `code` field alongside existing fields to keep backward compat.
"""
outputs = ["implementation_notes.md"]

[[phases]]
name = "review"
mode = "inspect"
inputs = ["plan.md", "implementation_notes.md"]
prompt = """
Review for backward compatibility regressions, missing test coverage,
and error code consistency across handlers.
"""
outputs = ["review.md"]

[[phases]]
name = "fix"
mode = "mutate"
inputs = ["review.md"]
prompt = "Address the valid review findings."

[[verification_gates]]
name = "tests"
command = "go test ./..."
failure_action = "escalate"
```

## Commands

| Command | Description |
|---|---|
| `orxtr doctor` | Diagnose environment (providers, git, auth) |
| `orxtr init` | Initialize workspace `.orxtr/` directory |
| `orxtr mission init` | Scaffold a mission TOML (with optional AI-assisted drafting) |
| `orxtr mission validate` | Validate a mission TOML before running |
| `orxtr mission start` | Start a phased mission |
| `orxtr mission status` | Show mission progress |
| `orxtr mission show` | Full mission view with phases, artifacts, checkpoints |
| `orxtr mission report` | Human-friendly execution report |
| `orxtr mission list` | List recent missions |
| `orxtr mission continue` | Resume a paused mission |
| `orxtr mission approve/reject/skip/abort` | Gate decisions |
| `orxtr mission promote` | Integrate completed worktree missions |
| `orxtr mission discard` | Discard a mission and optionally delete its branch |
| `orxtr mission artifacts` | List mission artifacts |
| `orxtr config show` | Inspect effective configuration |
| `orxtr config edit` | Update configuration values |
| `orxtr notify test` | Test notification delivery |
| `orxtr sync-native` | Sync rules to provider-native instruction files |
| `orxtr reference` | Show the embedded operational reference |
| `orxtr hook` | Install shell hooks |
| `orxtr completion` | Generate shell completions |

Every subcommand supports `--help`. Most mission subcommands accept `--json` for machine-readable output. On a TTY, bare `orxtr` and `orxtr mission` open interactive hubs.

## Scripting & Automation

When integrating orxtr into scripts or CI pipelines:

- Use `--json` flags for structured output: `orxtr mission status --json`, `orxtr mission show --json`, `orxtr mission report --json`
- Exit codes map to actionable states: `0` success, `20` needs input, `21` blocked, `22` retryable, `30` failed, `40` config error
- For detached workflows, set `ui.notify_level` and `ui.notify_command` for completion/failure callbacks
- Use `orxtr notify test` to validate your notification setup without running a mission
- Sample notification adapters: [`scripts/notify-macos.sh`](scripts/notify-macos.sh), [`scripts/notify-ntfy.sh`](scripts/notify-ntfy.sh)
- Run `orxtr reference` for the full embedded operational guide (also accessible from the interactive home screen)

See [`docs/reference/reference.md`](docs/reference/reference.md) for the complete reference including configuration, mission TOML format, and runtime behaviors.

## Documentation

| Document | Description |
|---|---|
| [Reference](docs/reference/reference.md) | Complete command, configuration, architecture, and mission reference |
| [Contributing](CONTRIBUTING.md) | Contributor workflow |
| [Releasing](docs/releasing.md) | Release process and versioning |

## Development

```bash
make build
make lint
make test
make cover
make ci
```

Enable the repository pre-push hook so lint runs automatically before each push:

```bash
make hooks
```

Install the current checkout into `~/.local/bin`:

```bash
make install
```

Provider smoke tests are opt-in and require credentials:

```bash
ORXTR_E2E_CODEX=1  go test ./internal/orxtr -run TestE2ECodexWorkflow -count=1
ORXTR_E2E_CLAUDE=1 go test ./internal/orxtr -run TestE2EClaudeWorkflow -count=1
```

## License

MIT. See [`LICENSE`](LICENSE).

---

[日本語ドキュメント](docs/ja/README.md)
