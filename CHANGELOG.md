# Changelog

## v0.1.2 — 2026-04-08

- Replaced the SQLite-backed store index with the file-based store index and cleaned up related store internals.
- Added `max_runs` handling and improved mission recovery in read-only workspaces so reroutes and retries behave more predictably under constrained execution.
- Hardened evaluator processing by splitting the evaluator-only structured schema, adding `summary_md` payload fallback parsing, and preventing evaluator-only insufficient results from overriding explicit provider `sufficient` verdicts.
- Tightened release automation by generating GitHub release notes from the matching changelog section and fixing release archive install verification.
- Simplified the published artifact matrix to the supported darwin/arm64 release archive.

## v0.1.1 — 2026-04-06

- Refined the mission-centric CLI and interactive hub flows for creating, reviewing, and promoting missions.
- Added a built-in provider/model catalog and improved workspace configuration templates for more autonomous mission execution.
- Expanded mission diagnostics, permissions handling, savepoint/status rendering, and supervision summaries.
- Improved installation and onboarding documentation in both English and Japanese.
- Updated CI and release automation, including stronger local lint enforcement before push and refreshed Go/linter workflow settings.
- Bumped key dependencies including `modernc.org/sqlite`, `github.com/pelletier/go-toml/v2`, and `github.com/fsnotify/fsnotify`.
- Fixed multiple environment-sensitive tests and lint regressions that previously blocked reliable release packaging.

## v0.1.0 — 2026-04-05

Initial public preview release.

orxtr is a local CLI orchestrator for AI coding agents. It wraps provider CLIs and adds phased mission pipelines, worktree isolation, supervision, and durable state to multi-step AI workflows.

- **Phased mission execution** — define multi-step AI workflows (plan → implement → review → fix) as TOML files and run them end-to-end
- **Provider integrations** — Codex, Claude Code, and Copilot as swappable worker backends
- **Worktree isolation** — missions run in managed git worktrees; main checkout stays clean
- **Checkpoints and drift detection** — periodic supervision with AI-backed evaluation
- **Token and quota budgets** — configurable safety caps with pause-on-exhaustion
- **Verification gates** — run shell commands (tests, linters) as phase exit conditions
- **AI-assisted mission drafting** — `orxtr mission init --goal` scaffolds a full mission TOML
- **Interactive CLI** — guided wizard for mission creation and workspace setup
- **Durable state** — mission progress, artifacts, and run history persist locally in SQLite
- **Notification system** — configurable callbacks on mission completion/failure with sample adapters for macOS and ntfy
- **Machine-readable output** — `--json` flag on mission subcommands and structured exit codes for automation
- **Environment diagnostics** — `orxtr doctor` checks providers, git, and auth readiness
- **Embedded reference** — `orxtr reference` serves the full operational guide from the binary
