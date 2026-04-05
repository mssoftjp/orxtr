package orxtr

import (
	"flag"
	"fmt"
)

type commandHelp struct {
	Usage    string
	Desc     string
	Examples []string
}

const referenceHelpHint = "Run 'orxtr reference' for the full operational reference. Use 'orxtr reference toml' for mission TOML format and 'orxtr reference exits' for exit codes."

var commandHelps = map[string]commandHelp{
	"cancel": {
		Usage: "orxtr cancel [flags] [run_id]",
		Desc:  "Legacy run-scoped cancellation. Cancels an active run by sending SIGINT to the provider and waiting for graceful shutdown.",
		Examples: []string{
			`orxtr cancel`,
			`orxtr cancel run_abc123`,
		},
	},
	"doctor": {
		Usage: "orxtr doctor [flags]",
		Desc:  "Check environment health: provider CLIs, authentication, git, and workspace configuration. `orxtr doctor` stays non-billable; `orxtr doctor --deep` may consume provider usage or premium requests to verify execution readiness.",
		Examples: []string{
			`orxtr doctor`,
			`orxtr doctor --deep`,
			`orxtr doctor --json`,
		},
	},
	"notify": {
		Usage: "orxtr notify <test>",
		Desc:  "Exercise orxtr notification delivery. `test` loads the effective config, validates that `ui.notify_command` is configured, and executes the configured command with synthetic `ORXTR_NOTIFY_*` values.",
		Examples: []string{
			`orxtr notify test`,
			`orxtr notify test --kind completed`,
			`orxtr notify test --title "orxtr: test notification" --message "This is a test notification from orxtr."`,
		},
	},
	"notify test": {
		Usage: "orxtr notify test [flags]",
		Desc:  "Send a synthetic notification through the configured `ui.notify_command`. This is useful for validating local adapters such as `./scripts/notify-macos.sh` or `./scripts/notify-ntfy.sh` without running a detached mission.",
		Examples: []string{
			`orxtr notify test`,
			`orxtr notify test --kind action_required`,
			`orxtr notify test --title "orxtr: build finished" --message "The detached mission completed successfully."`,
		},
	},
	"config": {
		Usage: "orxtr config <show|edit|where>",
		Desc:  "Inspect or edit orxtr config. `show` renders effective values together with their sources, `edit` updates a chosen layer while keeping the current TOML schema, and `where` prints config file paths for the current workspace.",
		Examples: []string{
			`orxtr config show`,
			`orxtr config show --json`,
			`orxtr config edit common --layer workspace --default-provider claude`,
			`orxtr config where`,
		},
	},
	"config show": {
		Usage: "orxtr config show [flags]",
		Desc:  "Show the effective orxtr config for the current workspace together with its sources. Comment-only config files remain visible in the source list but display as inactive until they set a value.",
		Examples: []string{
			`orxtr config show`,
			`orxtr config show --json`,
		},
	},
	"config edit": {
		Usage: "orxtr config edit [flags] <common|runtime|policy|evaluator|ui|provider <name>>",
		Desc:  "Edit a config layer. On a TTY, orxtr prompts for the target layer and finite-choice values; outside interactive mode, pass --layer plus the relevant flags. Common edits cover provider, rule-set, context, and native-instruction defaults. Runtime edits cover timeout, heartbeat, and retention defaults. Policy edits cover allow_outside_git. Evaluator and UI edits cover model/timeout and notification/stderr behavior. Provider edits can change provider-specific model defaults and effort defaults.",
		Examples: []string{
			`orxtr config edit common --layer workspace --default-provider claude --default-rule-set repo --allow-native-project-instructions error`,
			`orxtr config edit runtime --layer global --stall-timeout-seconds 120 --run-timeout-seconds 0`,
			`orxtr config edit policy --layer workspace --allow-outside-git true`,
			`orxtr config edit evaluator --layer global --evaluator-provider claude --evaluator-model use_default --evaluator-effort use_default --evaluator-timeout-seconds 20`,
			`orxtr config edit ui --layer local --notify-level default --notify-command disable --verbose-provider-stderr true --color always`,
			`orxtr config edit provider codex --layer workspace --provider-model gpt-5.4-mini --provider-effort xhigh`,
		},
	},
	"config where": {
		Usage: "orxtr config where [flags]",
		Desc:  "Print config file paths for the current workspace. By default only files that set at least one value are shown; use --all to include inactive files. `--json` preserves the full precedence metadata.",
		Examples: []string{
			`orxtr config where`,
			`orxtr config where --all`,
			`orxtr config where --json`,
		},
	},
	"init": {
		Usage: "orxtr init",
		Desc:  "Initialize the .orxtr/ workspace directory with default config, local overrides, and a base rule file. On a TTY, orxtr can also patch the initial provider, provider tuning, and evaluator defaults.",
		Examples: []string{
			`orxtr init`,
		},
	},
	"sync-native": {
		Usage: "orxtr sync-native [flags]",
		Desc:  "Compile orxtr rules and write them to the provider's native instruction file (e.g. AGENTS.override.md, .claude/CLAUDE.md).",
		Examples: []string{
			`orxtr sync-native --provider codex`,
			`orxtr sync-native --provider claude`,
			`orxtr sync-native --stdout`,
			`orxtr sync-native --force --rule-set custom`,
		},
	},
	"hook": {
		Usage: "orxtr hook <install|uninstall> <shell>",
		Desc:  "Install or remove a shell hook that records commands for orxtr context collection. On a TTY with no explicit subcommand, orxtr opens the interactive shell-hook menu.",
		Examples: []string{
			`orxtr hook install zsh`,
			`orxtr hook uninstall zsh`,
		},
	},
	"mission": {
		Usage: "orxtr mission <init|validate|start|continue|status|show|report|list|stop|promote|discard|artifacts|artifact|approve|reject|skip|abort> ...",
		Desc:  "Manage phased missions end to end: scaffold a mission, start it, recover paused phases through `mission continue`, inspect progress, stop them with `mission stop`, and finalize isolated execution. `approve`, `reject`, `skip`, and `abort` remain available as explicit advanced/scripted verbs.",
		Examples: []string{
			`orxtr mission init feature.toml`,
			`orxtr mission start feature.toml`,
			`orxtr mission continue`,
			`orxtr mission status`,
			`orxtr mission show`,
			`orxtr mission report`,
			`orxtr mission list --limit 5`,
			`orxtr mission stop edit-events#2`,
			`orxtr mission validate feature.toml`,
			`orxtr mission status`,
			`orxtr mission approve`,
			`orxtr mission reject "Simplify the data layer"`,
			`orxtr mission promote`,
			`orxtr mission discard --delete-branch`,
			`orxtr mission artifacts`,
			`orxtr mission artifact plan.md`,
		},
	},
	"mission init": {
		Usage: "orxtr mission init [flags] <mission.toml>",
		Desc:  "Write the standard phased mission scaffold and validate it. On a TTY, orxtr can prompt for the mission file, goal, template, and optional checkpoint/drift seed policies. With the default phased template, `--goal` first attempts AI-assisted drafting with bounded repair retries, then falls back to the deterministic scaffold if drafting is unavailable or repeatedly invalid.",
		Examples: []string{
			`orxtr mission init feature.toml`,
			`orxtr mission init --template phased-test feature-test.toml`,
			`orxtr mission init --goal "Improve detached-run visibility" feature.toml`,
			`orxtr mission init --force feature.toml`,
		},
	},
	"mission validate": {
		Usage: "orxtr mission validate [flags] <mission.toml>",
		Desc:  "Validate mission TOML syntax plus phase ordering, gate config, verification-gate inventory, artifact references, prompt budgets, and routing policy fields such as on_insufficient / on_budget_exhausted.",
		Examples: []string{
			`orxtr mission validate feature.toml`,
			`orxtr mission validate --json feature.toml`,
		},
	},
	"mission start": {
		Usage: "orxtr mission start [flags] <mission.toml>",
		Desc:  "Start a phased mission. In git-backed workspaces, mission execution defaults to managed worktree isolation unless you explicitly pass --isolation inplace. Foreground runs prompt for approval at human-approval gates; detached runs pause for later CLI approval. On a TTY, orxtr shows a pre-start check when warnings or conflicts exist. Use `--yes` to skip that confirmation and `--label` to assign a human-friendly mission label.",
		Examples: []string{
			`orxtr mission start feature.toml`,
			`orxtr mission start --json feature.toml`,
			`orxtr mission start --label calendar-edit-v2 feature.toml`,
			`orxtr mission start --yes feature.toml`,
			`orxtr mission start --detach feature.toml`,
			`orxtr mission start --isolation worktree --target-branch main feature.toml`,
			`orxtr mission start --checkpoint-every 3 feature.toml`,
			`orxtr mission start --checkpoint-on "db/migrations/*" feature.toml`,
			`orxtr mission start --drift-check feature.toml`,
			`orxtr mission start --drift-check --drift-evaluator claude feature.toml`,
		},
	},
	"mission status": {
		Usage: "orxtr mission status [flags] [mission_ref]",
		Desc:  "Show compact phased mission progress with the next action first. Accepts a mission label or mission run ID. read-recovery details remain available in the detailed view. Use `--verbose` for the full mission status view and `--json` for the scripting payload.",
		Examples: []string{
			`orxtr mission status`,
			`orxtr mission status edit-events#2`,
			`orxtr mission status mr_abc123`,
			`orxtr mission status --verbose`,
			`orxtr mission status --json`,
		},
	},
	"mission show": {
		Usage: "orxtr mission show [flags] [mission_run_id]",
		Desc:  "Show the full phased mission view including per-phase runs, resolved inputs, declared outputs, provider verdicts, routing outcomes, deterministic verification results, semantic gate triage, and optional checkpoint or drift history.",
		Examples: []string{
			`orxtr mission show`,
			`orxtr mission show mr_abc123`,
			`orxtr mission show --json`,
			`orxtr mission show --checkpoints`,
			`orxtr mission show --drift`,
		},
	},
	"mission report": {
		Usage: "orxtr mission report [flags] [mission_run_id]",
		Desc:  "Show the human-friendly mission execution report. The default view reads an already materialized workspace-local report when current, otherwise generates one from workspace-local mission state. `--write` materializes `.orxtr/runtime/missions/<id>/report/` and mirrors it to state-root on a best-effort basis.",
		Examples: []string{
			`orxtr mission report`,
			`orxtr mission report mr_abc123`,
			`orxtr mission report --json`,
			`orxtr mission report --debug`,
			`orxtr mission report --write --run mr_abc123`,
		},
	},
	"mission continue": {
		Usage: "orxtr mission continue [flags] [mission_run_id] [feedback...]",
		Desc:  "Resume a paused mission. On a TTY with no explicit arguments, orxtr lets you pick the paused mission and shows a pause-aware recovery menu. Human-approval pauses advance to the next phase, findings-routing pauses accept the findings and advance to fix, checkpoint pauses continue the current phase with optional steering, drift pauses can accept or ignore evaluator guidance, savepoints require explicit acceptance, and failure pauses retry the current phase. Detached running missions restart background supervision.",
		Examples: []string{
			`orxtr mission continue`,
			`orxtr mission continue mr_abc123`,
			`orxtr mission continue --accept-suggestion mr_abc123`,
			`orxtr mission continue mr_abc123 "Use the existing auth pattern"`,
			`orxtr mission continue --ignore-drift mr_abc123`,
			`orxtr mission continue --file feedback.md`,
		},
	},
	"mission approve": {
		Usage: "orxtr mission approve [flags] [mission_run_id]",
		Desc:  "Approve the current human-approval pause and advance the mission.",
		Examples: []string{
			`orxtr mission approve`,
			`orxtr mission approve mr_abc123`,
			`orxtr mission approve --json mr_abc123`,
		},
	},
	"mission reject": {
		Usage: "orxtr mission reject [flags] [mission_run_id] <feedback...>",
		Desc:  "Reject the current human-approval pause and rerun the phase with additional feedback.",
		Examples: []string{
			`orxtr mission reject "Simplify the data layer"`,
			`orxtr mission reject mr_abc123 "Use smaller steps"`,
			`orxtr mission reject --file feedback.md`,
		},
	},
	"mission skip": {
		Usage: "orxtr mission skip [flags] [mission_run_id]",
		Desc:  "Skip the current failed phase and continue with the next phase.",
		Examples: []string{
			`orxtr mission skip`,
			`orxtr mission skip mr_abc123`,
			`orxtr mission skip --json mr_abc123`,
		},
	},
	"mission abort": {
		Usage: "orxtr mission abort [flags] [mission_run_id]",
		Desc:  "Mark a paused mission as failed without running more phases.",
		Examples: []string{
			`orxtr mission abort`,
			`orxtr mission abort mr_abc123`,
			`orxtr mission abort --json mr_abc123`,
		},
	},
	"mission stop": {
		Usage: "orxtr mission stop [flags] [mission_ref]",
		Desc:  "Stop a mission regardless of whether it is running or paused. Running missions are canceled first, then reconciled into an abortable state. With worktree isolation, orxtr can also clean up the managed worktree and candidate branch.",
		Examples: []string{
			`orxtr mission stop`,
			`orxtr mission stop edit-events#2`,
			`orxtr mission stop mr_abc123`,
			`orxtr mission stop --cleanup edit-events#2`,
		},
	},
	"mission promote": {
		Usage: "orxtr mission promote [flags] [mission_run_id]",
		Desc:  "Run the manual integration fallback for a completed worktree-isolated mission by creating a trial merge against the latest target branch, rerunning verification, and finalizing the merge when integration passes.",
		Examples: []string{
			`orxtr mission promote`,
			`orxtr mission promote mr_abc123`,
			`orxtr mission promote --json mr_abc123`,
			`orxtr mission promote --detail mr_abc123`,
		},
	},
	"mission discard": {
		Usage: "orxtr mission discard [flags] [mission_run_id]",
		Desc:  "Discard a worktree-isolated mission by marking it discarded and removing its execution worktree. Candidate branch deletion is opt-in.",
		Examples: []string{
			`orxtr mission discard`,
			`orxtr mission discard mr_abc123`,
			`orxtr mission discard --delete-branch mr_abc123`,
			`orxtr mission discard --json`,
		},
	},
	"mission list": {
		Usage: "orxtr mission list [flags]",
		Desc:  "List recent mission runs in the current workspace or repository. The default view is compact and label-first; use `--verbose` for target, isolation, and worktree detail.",
		Examples: []string{
			`orxtr mission list`,
			`orxtr mission list --limit 5`,
			`orxtr mission list --verbose`,
			`orxtr mission list --json`,
		},
	},
	"mission artifacts": {
		Usage: "orxtr mission artifacts [flags] [mission_run_id]",
		Desc:  "Show artifacts recorded for a mission run. Defaults to the latest mission run in the current workspace or repository.",
		Examples: []string{
			`orxtr mission artifacts`,
			`orxtr mission artifacts mr_abc123`,
			`orxtr mission artifacts --json`,
		},
	},
	"mission artifact": {
		Usage: "orxtr mission artifact [flags] [mission_run_id] <artifact_name>",
		Desc:  "Print a specific mission artifact. When no mission run is given, uses the latest mission run in the current workspace or repository.",
		Examples: []string{
			`orxtr mission artifact plan.md`,
			`orxtr mission artifact mr_abc123 plan.md`,
			`orxtr mission artifact --json review.md`,
		},
	},
	"completion": {
		Usage: "orxtr completion <shell>",
		Desc:  "Generate a shell completion script. Source the output in your shell profile.",
		Examples: []string{
			`orxtr completion zsh > ~/.orxtr/_orx && echo 'fpath=(~/.orxtr $fpath)' >> ~/.zshrc`,
			`orxtr completion bash >> ~/.bashrc`,
			`orxtr completion fish > ~/.config/fish/completions/orxtr.fish`,
		},
	},
	"reference": {
		Usage: "orxtr reference [toml|exits]",
		Desc:  "Print the embedded operational reference that ships with this orxtr build. Use `toml` to show the mission TOML section or `exits` to show the exit-code reference.",
		Examples: []string{
			`orxtr reference`,
			`orxtr reference toml`,
			`orxtr reference exits`,
		},
	},
	"version": {
		Usage: "orxtr version [flags]",
		Desc:  "Display the orxtr version, commit, and build date.",
		Examples: []string{
			`orxtr version`,
			`orxtr version --json`,
		},
	},
}

func (a *App) printCommandHelp(name string, fs *flag.FlagSet) {
	s := a.errStyle
	help, ok := commandHelps[name]
	if !ok {
		_, _ = fmt.Fprintf(a.stderr, "usage: orxtr %s [flags]\n", name)
		fs.PrintDefaults()
		return
	}

	_, _ = fmt.Fprintf(a.stderr, "%s\n\n", s.Bold(help.Usage))
	_, _ = fmt.Fprintf(a.stderr, "  %s\n", help.Desc)

	hasFlags := false
	fs.VisitAll(func(*flag.Flag) { hasFlags = true })
	if hasFlags {
		_, _ = fmt.Fprintf(a.stderr, "\n%s\n", s.Bold("Flags:"))
		fs.PrintDefaults()
	}

	if len(help.Examples) > 0 {
		_, _ = fmt.Fprintf(a.stderr, "\n%s\n", s.Bold("Examples:"))
		for _, ex := range help.Examples {
			_, _ = fmt.Fprintf(a.stderr, "  %s\n", s.Dim(ex))
		}
	}
	_, _ = fmt.Fprintf(a.stderr, "\n%s\n", s.Dim(referenceHelpHint))
}
