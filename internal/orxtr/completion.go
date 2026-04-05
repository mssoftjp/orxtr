package orxtr

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/provider"
)

func (a *App) runCompletion(args []string) int {
	fs := a.newFlagSet("completion")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	args = fs.Args()
	if len(args) == 0 {
		a.printCommandHelp("completion", fs)
		return 40
	}
	switch args[0] {
	case "zsh":
		_, _ = fmt.Fprint(a.stdout, zshCompletion)
		return 0
	case "bash":
		_, _ = fmt.Fprint(a.stdout, bashCompletion)
		return 0
	case "fish":
		_, _ = fmt.Fprint(a.stdout, fishCompletion)
		return 0
	default:
		_, _ = fmt.Fprintf(a.stderr, "unsupported shell: %s (use zsh, bash, or fish)\n", args[0])
		return 40
	}
}

var (
	completionNativeSyncProviders = strings.Join(provider.ProvidersWithNativeInstructions(), " ")
)

var zshCompletion = fmt.Sprintf(`#compdef orxtr

_orx() {
  local -a commands
  commands=(
    'mission:Manage phased missions'
    'config:Inspect or edit orxtr config'
    'init:Initialize workspace config'
    'cancel:Cancel an active legacy run'
    'doctor:Diagnose environment and provider capability'
    'notify:Test notification delivery'
    'sync-native:Sync orxtr rules to provider instruction files'
    'hook:Manage shell hooks'
    'completion:Generate shell completion script'
    'version:Show build version and metadata'
    'help:Show usage information'
  )

  _arguments -C \
    '1:command:->cmd' \
    '*::arg:->args'

  case "$state" in
    cmd)
      _describe -t commands 'orxtr commands' commands
      ;;
    args)
      case "$words[1]" in
        cancel)
          _arguments \
            '--follow[Follow run chain]' \
            '*:run_id:'
          ;;
        doctor)
          _arguments '--json[Output as JSON]'
          ;;
        notify)
          if (( CURRENT <= 3 )); then
            _arguments '1:notify subcommand:(test)'
          else
            case "$words[2]" in
              test)
                _arguments \
                  '--kind=[Notification kind]:kind:(action_required completed failed info test)' \
                  '--title=[Notification title]:title:' \
                  '--message=[Notification message]:message:'
                ;;
            esac
          fi
          ;;
        config)
          if (( CURRENT <= 3 )); then
            _arguments '1:config subcommand:(show edit where)'
          else
            case "$words[2]" in
              show)
                _arguments '--json[Output as JSON]'
                ;;
              where)
                _arguments '--json[Output as JSON]'
                ;;
              edit)
                _arguments \
                  '--layer=[Config layer]:layer:(global workspace local)' \
                  '--default-provider=[Default provider]:provider:(codex claude copilot)' \
                  '--default-rule-set=[Default rule set]:rule_set:' \
                  '--context-mode=[Context mode]:context:(auto minimal none)' \
                  '--allow-native-project-instructions=[Native instruction policy]:policy:(warn error ignore)' \
                  '--stall-timeout-seconds=[Stall timeout seconds]:number:' \
                  '--stall-recovery-grace-seconds=[Stall recovery grace seconds]:number:' \
                  '--run-timeout-seconds=[Run timeout seconds]:number:' \
                  '--heartbeat-interval-seconds=[Heartbeat interval seconds]:number:' \
                  '--retention-days=[Retention days]:number:' \
	                  '--evaluator-provider=[Evaluator provider]:provider:(codex claude)' \
	                  '--evaluator-model=[Evaluator model]:model:' \
	                  '--evaluator-effort=[Evaluator effort]:effort:(low medium high xhigh max use_default)' \
                  '--evaluator-timeout-seconds=[Evaluator timeout seconds]:number:' \
                  '--notify-level=[Notification policy]:notify:(none required default verbose)' \
                  '--notify-command=[Notification command]:command:' \
                  '--verbose-provider-stderr=[Verbose provider stderr]:bool:(true false)' \
                  '--color=[Color output]:color:(auto always never)' \
                  '--provider-model=[Provider model]:model:_files' \
                  '--provider-effort=[Provider effort]:effort:(low medium high xhigh max)' \
                  '--allow-outside-git=[Workspace allow_outside_git policy]:bool:(true false)' \
                  '*:edit target:(common runtime policy evaluator ui provider codex claude copilot)'
                ;;
            esac
          fi
          ;;
        sync-native)
          _arguments \
            '--provider=[Provider name]:provider:(%s)' \
            '--rule-set=[Rule set name]:ruleset:' \
            '--rule=[Additional rule file]:rule:_files' \
            '--stdout[Write to stdout instead of file]' \
            '--force[Overwrite existing file]'
          ;;
        mission)
          if (( CURRENT <= 3 )); then
            _arguments '1:mission subcommand:(init validate start continue status show list stop promote discard artifacts artifact approve reject skip abort)'
          else
            case "$words[2]" in
              init)
                _arguments \
                  '--template=[Mission template]:template:(phased phased-test)' \
                  '--goal=[Mission goal]:goal:' \
                  '--force[Overwrite an existing mission file]' \
                  '--checkpoint-every=[Seed checkpoint review every N turns]:number:' \
                  '--drift-check[Seed drift policy with defaults]' \
                  '--drift-evaluator=[Drift evaluator provider]:provider:(codex claude)' \
                  '*:mission file:_files'
                ;;
              validate)
                _arguments \
                  '--json[Output as JSON]' \
                  '*:mission file:_files'
                ;;
              start)
                _arguments \
                  '--json[Output as JSON]' \
                  '--yes[Skip pre-start confirmation]' \
                  '--label=[Human-friendly mission label]:label:' \
                  '--detach[Run in background]' \
                  '--isolation=[Execution isolation mode]:isolation:(worktree inplace)' \
                  '--target-branch=[Target branch for isolated execution]:branch:' \
                  '--promotion=[Integration strategy for isolated worktree missions]:strategy:(merge squash ff-only)' \
                  '--drift-check[Enable drift evaluation]' \
                  '--drift-every=[Evaluate drift every N completed turns]:number:' \
                  '--drift-evaluator=[Evaluator provider override]:provider:(codex claude)' \
                  '--drift-action=[Action to take on drift]:action:(pause notify auto_correct)' \
                  '--checkpoint-every=[Pause every N completed turns]:number:' \
                  '--checkpoint-on=[Pause when a changed path matches this glob]:glob:' \
                  '--checkpoint-max-turns=[Pause after this many turns]:number:' \
                  '*:mission file:_files'
                ;;
              show)
                _arguments \
                  '--json[Output as JSON]' \
                  '--checkpoints[Include checkpoint history]' \
                  '--drift[Include drift history]' \
                  '*:mission_run_id:'
                ;;
              status)
                _arguments \
                  '--json[Output as JSON]' \
                  '--verbose[Show detailed status]' \
                  '*:mission_run_id:'
                ;;
              approve|skip|abort)
                _arguments \
                  '--json[Output as JSON]' \
                  '*:mission_run_id:'
                ;;
              stop)
                _arguments \
                  '--cleanup[Clean up worktree and branch when possible]' \
                  '*:mission_run_id:'
                ;;
              promote)
                _arguments \
                  '--json[Output as JSON]' \
                  '--detail[Print the latest promotion attempt detail after the summary]' \
                  '*:mission_run_id:'
                ;;
              discard)
                _arguments \
                  '--json[Output as JSON]' \
                  '--delete-branch[Delete the candidate branch after discard]' \
                  '*:mission_run_id:'
                ;;
              continue)
                _arguments \
                  '--json[Output as JSON]' \
                  '--file=[Read feedback from file]:file:_files' \
                  '--accept-suggestion[Use the latest drift steering suggestion]' \
                  '--ignore-drift[Resume without evaluator steering]' \
                  '*:mission_run_id or feedback:'
                ;;
              reject)
                _arguments \
                  '--json[Output as JSON]' \
                  '--file=[Read feedback from file]:file:_files' \
                  '*:mission_run_id or feedback:'
                ;;
              list)
                _arguments \
                  '--json[Output as JSON]' \
                  '--verbose[Show detailed list output]' \
                  '--limit=[Maximum number of mission runs to show]:number:'
                ;;
              artifacts)
                _arguments \
                  '--json[Output as JSON]' \
                  '*:mission_run_id:'
                ;;
              artifact)
                _arguments \
                  '--json[Output as JSON]' \
                  '*:mission_run_id or artifact:'
                ;;
            esac
          fi
          ;;
        version)
          _arguments '--json[Output as JSON]'
          ;;
        hook)
          _arguments '1:action:(install uninstall)' '2:shell:(zsh)'
          ;;
        completion)
          _arguments '1:shell:(zsh bash fish)'
          ;;
      esac
      ;;
  esac
}

_orx "$@"
`, completionNativeSyncProviders)

var bashCompletion = fmt.Sprintf(`_orx() {
  local cur prev commands
  COMPREPLY=()
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"

  commands="mission config init cancel doctor notify sync-native hook completion version help"

  if [[ ${COMP_CWORD} -eq 1 ]]; then
    COMPREPLY=($(compgen -W "${commands}" -- "${cur}"))
    return 0
  fi

  case "${COMP_WORDS[1]}" in
    cancel)
      COMPREPLY=($(compgen -W "--follow" -- "${cur}"))
      ;;
    doctor|version)
      COMPREPLY=($(compgen -W "--json" -- "${cur}"))
      ;;
    notify)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=($(compgen -W "test" -- "${cur}"))
      else
        case "${COMP_WORDS[2]}" in
          test)
            COMPREPLY=($(compgen -W "--kind --title --message" -- "${cur}"))
            ;;
        esac
      fi
      ;;
    config)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=($(compgen -W "show edit where" -- "${cur}"))
      else
        case "${COMP_WORDS[2]}" in
          show|where)
            COMPREPLY=($(compgen -W "--json" -- "${cur}"))
            ;;
          edit)
	            COMPREPLY=($(compgen -W "--layer --default-provider --default-rule-set --context-mode --allow-native-project-instructions --stall-timeout-seconds --stall-recovery-grace-seconds --run-timeout-seconds --heartbeat-interval-seconds --retention-days --evaluator-provider --evaluator-model --evaluator-effort --evaluator-timeout-seconds --notify-level --notify-command --verbose-provider-stderr --color --provider-model --provider-effort --allow-outside-git common runtime policy evaluator ui provider codex claude copilot" -- "${cur}"))
            ;;
        esac
      fi
      ;;
    sync-native)
      COMPREPLY=($(compgen -W "--provider --rule-set --rule --stdout --force" -- "${cur}"))
      ;;
    mission)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=($(compgen -W "init validate start continue status show list stop promote discard artifacts artifact approve reject skip abort" -- "${cur}"))
      else
        case "${COMP_WORDS[2]}" in
          init)
            COMPREPLY=($(compgen -W "--template --goal --force --checkpoint-every --drift-check --drift-evaluator" -- "${cur}"))
            ;;
          validate|show|approve|skip|abort|artifacts|artifact)
            COMPREPLY=($(compgen -W "--json" -- "${cur}"))
            ;;
          status)
            COMPREPLY=($(compgen -W "--json --verbose" -- "${cur}"))
            ;;
          promote)
            COMPREPLY=($(compgen -W "--json --detail" -- "${cur}"))
            ;;
          start)
            COMPREPLY=($(compgen -W "--json --yes --label --detach --isolation --target-branch --promotion --drift-check --drift-every --drift-evaluator --drift-action --checkpoint-every --checkpoint-on --checkpoint-max-turns" -- "${cur}"))
            ;;
          continue|reject)
            COMPREPLY=($(compgen -W "--json --file" -- "${cur}"))
            ;;
          stop)
            COMPREPLY=($(compgen -W "--cleanup" -- "${cur}"))
            ;;
          discard)
            COMPREPLY=($(compgen -W "--json --delete-branch" -- "${cur}"))
            ;;
          list)
            COMPREPLY=($(compgen -W "--json --verbose --limit" -- "${cur}"))
            ;;
        esac
      fi
      ;;
    hook)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=($(compgen -W "install uninstall" -- "${cur}"))
      elif [[ ${COMP_CWORD} -eq 3 ]]; then
        COMPREPLY=($(compgen -W "zsh" -- "${cur}"))
      fi
      ;;
    completion)
      COMPREPLY=($(compgen -W "zsh bash fish" -- "${cur}"))
      ;;
  esac

  case "${prev}" in
    --provider)
      case "${COMP_WORDS[1]}" in
        sync-native) COMPREPLY=($(compgen -W "%s" -- "${cur}")) ;;
      esac
      ;;
    --file|--mission) COMPREPLY=($(compgen -f -- "${cur}")) ;;
  esac

  return 0
}

complete -F _orx orxtr
`, completionNativeSyncProviders)

var fishCompletion = fmt.Sprintf(`# Fish completions for orxtr
set -l commands mission config init cancel doctor notify sync-native hook completion version help

complete -c orxtr -f
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "mission" -d "Manage phased missions"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "config" -d "Inspect or edit orxtr config"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "init" -d "Initialize workspace config"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "cancel" -d "Cancel an active legacy run"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "doctor" -d "Diagnose environment and provider capability"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "notify" -d "Test notification delivery"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "sync-native" -d "Sync orxtr rules to provider instruction files"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "hook" -d "Manage shell hooks"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "completion" -d "Generate shell completion script"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "version" -d "Show build version and metadata"
complete -c orxtr -n "not __fish_seen_subcommand_from $commands" -a "help" -d "Show usage information"

# sync-native flags
complete -c orxtr -n "__fish_seen_subcommand_from sync-native" -l provider -xa "%s" -d "Provider name"
complete -c orxtr -n "__fish_seen_subcommand_from sync-native" -l rule-set -d "Rule set name"
complete -c orxtr -n "__fish_seen_subcommand_from sync-native" -l rule -rF -d "Additional rule file"
complete -c orxtr -n "__fish_seen_subcommand_from sync-native" -l stdout -d "Write to stdout"
complete -c orxtr -n "__fish_seen_subcommand_from sync-native" -l force -d "Overwrite existing file"

# mission subcommands
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "init" -d "Write a phased mission scaffold"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "validate" -d "Validate mission TOML"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "start" -d "Start a phased mission"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "status" -d "Show mission-run status"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "continue" -d "Resume a paused mission"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "show" -d "Show the full phased mission view"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "stop" -d "Stop or clean up a mission"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "approve" -d "Approve the current human-approval pause"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "reject" -d "Reject the current human-approval pause"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "skip" -d "Skip the current failed phase"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "abort" -d "Abort the current mission"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "promote" -d "Run the manual integration fallback for an isolated mission"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "discard" -d "Discard a completed isolated mission"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "list" -d "List mission runs"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "artifacts" -d "Show mission artifacts"
complete -c orxtr -n "__fish_seen_subcommand_from mission" -a "artifact" -d "Show a specific mission artifact"
complete -c orxtr -n "__fish_seen_subcommand_from init; and string match -q 'mission' -- (commandline -opc)" -l template -d "Mission template"
complete -c orxtr -n "__fish_seen_subcommand_from init; and string match -q 'mission' -- (commandline -opc)" -l goal -d "Mission goal"
complete -c orxtr -n "__fish_seen_subcommand_from init; and string match -q 'mission' -- (commandline -opc)" -l force -d "Overwrite existing mission file"
complete -c orxtr -n "__fish_seen_subcommand_from init; and string match -q 'mission' -- (commandline -opc)" -l checkpoint-every -d "Seed checkpoint review every N turns"
complete -c orxtr -n "__fish_seen_subcommand_from init; and string match -q 'mission' -- (commandline -opc)" -l drift-check -d "Seed drift policy with defaults"
complete -c orxtr -n "__fish_seen_subcommand_from init; and string match -q 'mission' -- (commandline -opc)" -l drift-evaluator -xa "codex claude" -d "Drift evaluator provider"
complete -c orxtr -n "__fish_seen_subcommand_from validate start status show continue approve reject skip abort promote discard artifacts artifact" -l json -d "Output as JSON"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l yes -d "Skip pre-start confirmation"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l label -d "Human-friendly mission label"
complete -c orxtr -n "__fish_seen_subcommand_from status list" -l verbose -d "Show detailed output"
complete -c orxtr -n "__fish_seen_subcommand_from stop" -l cleanup -d "Clean up worktree and branch when possible"
complete -c orxtr -n "__fish_seen_subcommand_from promote" -l detail -d "Print the latest promotion attempt detail after the summary"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l detach -d "Run in background"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l isolation -xa "worktree inplace" -d "Execution isolation mode"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l target-branch -d "Target branch for isolated execution"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l promotion -xa "merge squash ff-only" -d "Integration strategy for isolated worktree missions"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l drift-check -d "Enable drift evaluation"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l drift-every -d "Evaluate drift every N completed turns"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l drift-evaluator -xa "codex claude" -d "Evaluator provider override"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l drift-action -xa "pause notify auto_correct" -d "Action to take on drift"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l checkpoint-every -d "Pause every N completed turns"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l checkpoint-on -d "Pause when a changed path matches this glob"
complete -c orxtr -n "__fish_seen_subcommand_from start" -l checkpoint-max-turns -d "Pause after this many turns"
complete -c orxtr -n "__fish_seen_subcommand_from continue reject" -l file -rF -d "Read feedback from file"
complete -c orxtr -n "__fish_seen_subcommand_from discard" -l delete-branch -d "Delete the candidate branch after discard"
complete -c orxtr -n "__fish_seen_subcommand_from list" -l limit -d "Maximum number of mission runs to show"

# doctor/version flags
complete -c orxtr -n "__fish_seen_subcommand_from doctor version" -l json -d "Output as JSON"
complete -c orxtr -n "__fish_seen_subcommand_from doctor" -l deep -d "Run deep provider preflight checks when supported (may consume provider usage)"

# notify subcommands
complete -c orxtr -n "__fish_seen_subcommand_from notify" -a "test" -d "Send a synthetic notification"
complete -c orxtr -n "__fish_seen_subcommand_from test; and string match -q 'notify' -- (commandline -opc)" -l kind -xa "action_required completed failed info test" -d "Notification kind"
complete -c orxtr -n "__fish_seen_subcommand_from test; and string match -q 'notify' -- (commandline -opc)" -l title -d "Notification title"
complete -c orxtr -n "__fish_seen_subcommand_from test; and string match -q 'notify' -- (commandline -opc)" -l message -d "Notification message"

# config subcommands
complete -c orxtr -n "__fish_seen_subcommand_from config" -a "show" -d "Show effective config and sources"
complete -c orxtr -n "__fish_seen_subcommand_from config" -a "edit" -d "Edit a config layer"
complete -c orxtr -n "__fish_seen_subcommand_from config" -a "where" -d "Print config file paths"
complete -c orxtr -n "__fish_seen_subcommand_from show where; and string match -q 'config' -- (commandline -opc)" -l json -d "Output as JSON"
complete -c orxtr -n "__fish_seen_subcommand_from where; and string match -q 'config' -- (commandline -opc)" -l all -d "Include inactive config files"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l layer -xa "global workspace local" -d "Config layer"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l default-provider -xa "codex claude copilot" -d "default_provider"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l default-rule-set -d "default_rule_set"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l context-mode -xa "auto minimal none" -d "context_mode"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l allow-native-project-instructions -xa "warn error ignore" -d "allow_native_project_instructions"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l stall-timeout-seconds -d "stall_timeout_seconds"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l stall-recovery-grace-seconds -d "stall_recovery_grace_seconds"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l run-timeout-seconds -d "run_timeout_seconds"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l heartbeat-interval-seconds -d "heartbeat_interval_seconds"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l retention-days -d "retention_days"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l evaluator-provider -xa "codex claude" -d "evaluator.provider"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l evaluator-model -d "evaluator.model"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l evaluator-effort -xa "low medium high xhigh max use_default" -d "evaluator.effort"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l evaluator-timeout-seconds -d "evaluator.timeout_seconds"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l notify-level -xa "none required default verbose" -d "ui.notify_level"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l notify-command -d "ui.notify_command"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l verbose-provider-stderr -xa "true false" -d "ui.verbose_provider_stderr"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l color -xa "auto always never" -d "ui.color"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l provider-model -d "providers.<name>.model"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l provider-effort -xa "low medium high xhigh max" -d "providers.<name>.effort"
complete -c orxtr -n "__fish_seen_subcommand_from edit; and string match -q 'config' -- (commandline -opc)" -l allow-outside-git -xa "true false" -d "execution_policy.allow_outside_git"

# hook subcommands
complete -c orxtr -n "__fish_seen_subcommand_from hook" -xa "install uninstall" -d "Manage shell hook"

# completion subcommands
complete -c orxtr -n "__fish_seen_subcommand_from completion" -xa "zsh bash fish" -d "Shell type"
`, completionNativeSyncProviders)
