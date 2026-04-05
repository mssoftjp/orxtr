# Changelog

## v0.1.0 — 2026-04-XX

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
