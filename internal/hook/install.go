package hook

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

// Dependencies holds external functions needed by hook operations.
type Dependencies struct {
	StateRoot       func() (string, error)
	EnsureDir       func(string, os.FileMode) error
	WriteFileAtomic func(string, []byte, os.FileMode) error
	WriteJSONAtomic func(string, any, os.FileMode) error
	FileExists      func(string) bool
	RealPath        func(string) (string, error)
	ReadJSON        func(string, any) error
	OsExecutable    func() (string, error)
	OsUserHomeDir   func() (string, error)
	OsReadFile      func(string) ([]byte, error)
	OsOpenFile      func(string, int, os.FileMode) (*os.File, error)
	OsRemove        func(string) error

	// For shell recording
	ResolveWorkspace           func(cwd string, allowOutsideGit bool) (schema.WorkspaceInfo, error)
	EnsureWorkspaceRuntimeDirs func(workspaceID string) (string, string, error)

	// For native sync
	ResolveRules func(globalRuleRoot, workspaceRoot, ruleSet string, cliRules []string) ([]RuleFragment, error)
	RenderRules  func(fragments []RuleFragment) string
}

// Manager provides shell hook and native sync operations.
type Manager struct {
	deps Dependencies
}

type HookChangeResult struct {
	Path   string
	Status string
}

const (
	HookStatusInstalled        = "installed"
	HookStatusUpdated          = "updated"
	HookStatusAlreadyInstalled = "already_installed"
	HookStatusRemoved          = "removed"
	HookStatusAlreadyRemoved   = "already_removed"
)

// New creates a Manager with the given dependencies.
func New(deps Dependencies) *Manager {
	return &Manager{deps: deps}
}

func (m *Manager) fileExists(path string) bool {
	if m != nil && m.deps.FileExists != nil {
		return m.deps.FileExists(path)
	}
	_, err := os.Stat(path)
	return err == nil
}

func (m *Manager) readFile(path string) ([]byte, error) {
	if m != nil && m.deps.OsReadFile != nil {
		return m.deps.OsReadFile(path)
	}
	return os.ReadFile(path)
}

// InstallZshHook writes the zsh hook script and adds a source line to ~/.zshrc.
func (m *Manager) InstallZshHook() (HookChangeResult, error) {
	stateRoot, err := m.deps.StateRoot()
	if err != nil {
		return HookChangeResult{}, err
	}
	hooksDir := filepath.Join(stateRoot, "hooks")
	if err := m.deps.EnsureDir(hooksDir, 0o700); err != nil {
		return HookChangeResult{}, err
	}
	exe, err := m.deps.OsExecutable()
	if err != nil {
		return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "resolve orxtr executable for hook install", err)
	}
	exe, err = m.deps.RealPath(exe)
	if err != nil {
		return HookChangeResult{}, err
	}
	scriptPath := filepath.Join(hooksDir, "orxtr.zsh")
	scriptContent := []byte(RenderZshHook(exe))
	scriptExists := m.fileExists(scriptPath)
	scriptChanged := !scriptExists
	if scriptExists {
		existing, err := m.readFile(scriptPath)
		if err != nil {
			return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "read existing orxtr zsh hook script", err)
		}
		scriptChanged = string(existing) != string(scriptContent)
	}
	if scriptChanged {
		if err := m.deps.WriteFileAtomic(scriptPath, scriptContent, 0o600); err != nil {
			return HookChangeResult{}, err
		}
	}
	home, err := m.deps.OsUserHomeDir()
	if err != nil {
		return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "resolve user home directory", err)
	}
	zshrc := filepath.Join(home, ".zshrc")
	sourceLine := fmt.Sprintf("source %q", scriptPath)
	var current string
	if m.fileExists(zshrc) {
		data, err := m.readFile(zshrc)
		if err != nil {
			return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "read ~/.zshrc", err)
		}
		current = string(data)
	}
	sourceChanged := !strings.Contains(current, sourceLine)
	if sourceChanged {
		file, err := m.deps.OsOpenFile(zshrc, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "open ~/.zshrc", err)
		}
		if current != "" && !strings.HasSuffix(current, "\n") {
			if _, err := file.WriteString("\n"); err != nil {
				_ = file.Close()
				return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "append newline to ~/.zshrc", err)
			}
		}
		if _, err := file.WriteString(sourceLine + "\n"); err != nil {
			_ = file.Close()
			return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "append orxtr source line to ~/.zshrc", err)
		}
		if err := file.Close(); err != nil {
			return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "close ~/.zshrc", err)
		}
	}
	result := HookChangeResult{Path: scriptPath, Status: HookStatusAlreadyInstalled}
	switch {
	case !scriptExists && sourceChanged:
		result.Status = HookStatusInstalled
	case scriptChanged || sourceChanged:
		result.Status = HookStatusUpdated
	}
	return result, nil
}

// UninstallZshHook removes the orxtr-managed zsh hook script and removes its
// source line from ~/.zshrc when present.
func (m *Manager) UninstallZshHook() (HookChangeResult, error) {
	stateRoot, err := m.deps.StateRoot()
	if err != nil {
		return HookChangeResult{}, err
	}
	scriptPath := ZshHookScriptPath(stateRoot)

	home, err := m.deps.OsUserHomeDir()
	if err != nil {
		return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "resolve user home directory", err)
	}
	zshrc := filepath.Join(home, ".zshrc")
	sourceRemoved := false
	if m.fileExists(zshrc) {
		data, err := m.readFile(zshrc)
		if err != nil {
			return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "read ~/.zshrc", err)
		}
		if updated, changed := removeSourceLine(string(data), ZshHookSourceLine(scriptPath)); changed {
			sourceRemoved = true
			if err := m.deps.WriteFileAtomic(zshrc, []byte(updated), 0o600); err != nil {
				return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "rewrite ~/.zshrc without orxtr source line", err)
			}
		}
	}

	scriptRemoved := false
	if m.fileExists(scriptPath) {
		scriptRemoved = true
		if err := m.deps.OsRemove(scriptPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return HookChangeResult{}, errs.Wrap(errs.CodeInternal, "remove orxtr zsh hook script", err)
		}
	}
	result := HookChangeResult{Path: scriptPath, Status: HookStatusAlreadyRemoved}
	if scriptRemoved || sourceRemoved {
		result.Status = HookStatusRemoved
	}
	return result, nil
}

func removeSourceLine(content, sourceLine string) (string, bool) {
	if content == "" {
		return "", false
	}
	trailingNewline := strings.HasSuffix(content, "\n")
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	filtered := make([]string, 0, len(lines))
	changed := false
	for _, line := range lines {
		if strings.TrimSpace(line) == sourceLine {
			changed = true
			continue
		}
		filtered = append(filtered, line)
	}
	if !changed {
		return content, false
	}
	if len(filtered) == 0 {
		return "", true
	}
	updated := strings.Join(filtered, "\n")
	if trailingNewline {
		updated += "\n"
	}
	return updated, true
}

func RenderZshHook(orxBinary string) string {
	quotedOrx := ShellQuote(orxBinary)
	return strings.TrimSpace(fmt.Sprintf(`
if [[ -n "${ORXTR_ZSH_HOOK_LOADED:-}" ]]; then
  return 0
fi
typeset -g ORXTR_ZSH_HOOK_LOADED=1
typeset -g ORXTR_HOOK_ORX_BIN=%s
typeset -g ORXTR_HOOK_PREEXEC_COMMAND=""
typeset -g ORXTR_HOOK_PREEXEC_STARTED_AT=""

autoload -Uz add-zsh-hook

orxtr_hook_preexec() {
  ORXTR_HOOK_PREEXEC_COMMAND="$1"
  ORXTR_HOOK_PREEXEC_STARTED_AT="$(date -u +"%%Y-%%m-%%dT%%H:%%M:%%SZ")"
  local tty_path
  tty_path="$(tty 2>/dev/null || true)"
  command "$ORXTR_HOOK_ORX_BIN" internal shell-record \
    --phase preexec \
    --cwd "$PWD" \
    --command "$1" \
    --started-at "$ORXTR_HOOK_PREEXEC_STARTED_AT" \
    --shell-pid "$$" \
    --tty "$tty_path" >/dev/null 2>&1 || true
}

orxtr_hook_precmd() {
  local exit_code="$?"
  if [[ -z "${ORXTR_HOOK_PREEXEC_STARTED_AT:-}" ]]; then
    return
  fi
  local ended_at tty_path
  ended_at="$(date -u +"%%Y-%%m-%%dT%%H:%%M:%%SZ")"
  tty_path="$(tty 2>/dev/null || true)"
  command "$ORXTR_HOOK_ORX_BIN" internal shell-record \
    --phase precmd \
    --cwd "$PWD" \
    --command "${ORXTR_HOOK_PREEXEC_COMMAND:-}" \
    --started-at "${ORXTR_HOOK_PREEXEC_STARTED_AT:-}" \
    --ended-at "$ended_at" \
    --exit-code "$exit_code" \
    --shell-pid "$$" \
    --tty "$tty_path" >/dev/null 2>&1 || true
  ORXTR_HOOK_PREEXEC_COMMAND=""
  ORXTR_HOOK_PREEXEC_STARTED_AT=""
}

add-zsh-hook preexec orxtr_hook_preexec
add-zsh-hook precmd orxtr_hook_precmd
`, quotedOrx)) + "\n"
}

// ShellQuote wraps a string in single quotes, escaping embedded quotes.
func ShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
