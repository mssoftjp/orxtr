package hook

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ZshHookScriptPath returns the canonical orxtr-managed zsh hook path.
func ZshHookScriptPath(stateRoot string) string {
	return filepath.Join(stateRoot, "hooks", "orxtr.zsh")
}

// ZshHookSourceLine returns the expected zsh source line for the hook script.
func ZshHookSourceLine(scriptPath string) string {
	return fmt.Sprintf("source %q", scriptPath)
}

// ParseRenderedZshHookBinary extracts the baked orxtr executable path from a
// rendered zsh hook script.
func ParseRenderedZshHookBinary(script string) (string, bool) {
	const prefix = "typeset -g ORXTR_HOOK_ORX_BIN="
	for _, line := range strings.Split(script, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		return parseSingleQuotedShellString(strings.TrimPrefix(line, prefix))
	}
	return "", false
}

func parseSingleQuotedShellString(value string) (string, bool) {
	if len(value) < 2 || value[0] != '\'' || value[len(value)-1] != '\'' {
		return "", false
	}
	unquoted := value[1 : len(value)-1]
	unquoted = strings.ReplaceAll(unquoted, `'\''`, `'`)
	return unquoted, true
}
