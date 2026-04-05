package execution

import (
	"io"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
)

// PromptDeps provides injectable filesystem and stdin behavior for prompt
// resolution.
type PromptDeps struct {
	ReadFile   func(string) ([]byte, error)
	ReadPrompt func() (string, error)
	StdinPiped func() bool
}

// ResolvePrompt resolves prompt text from a file, positional args, or stdin.
func ResolvePrompt(filePath string, args []string, deps PromptDeps) (string, error) {
	if filePath != "" {
		if deps.ReadFile == nil {
			return "", errs.Wrap(errs.CodeInternal, "missing prompt file reader", nil)
		}
		data, err := deps.ReadFile(filePath)
		if err != nil {
			return "", errs.Wrap(errs.CodeInternal, "read prompt file", err)
		}
		if strings.TrimSpace(string(data)) == "" {
			return "", errs.Wrap(errs.CodePromptEmpty, "prompt cannot be empty", nil)
		}
		return string(data), nil
	}
	if len(args) == 1 && args[0] == "-" {
		if deps.ReadPrompt == nil {
			return "", errs.Wrap(errs.CodeInternal, "missing prompt reader", nil)
		}
		return deps.ReadPrompt()
	}
	if len(args) > 0 {
		text := strings.TrimSpace(strings.Join(args, " "))
		if text == "" {
			return "", errs.Wrap(errs.CodePromptEmpty, "prompt cannot be empty", nil)
		}
		return text, nil
	}
	if deps.StdinPiped != nil && deps.StdinPiped() {
		if deps.ReadPrompt == nil {
			return "", errs.Wrap(errs.CodeInternal, "missing prompt reader", nil)
		}
		return deps.ReadPrompt()
	}
	return "", errs.Wrap(errs.CodePromptEmpty, "prompt is required", nil)
}

// ReadPrompt reads a prompt from stdin-like input and rejects blank text.
func ReadPrompt(reader io.Reader) (string, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return "", errs.Wrap(errs.CodeInternal, "read prompt from stdin", err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", errs.Wrap(errs.CodePromptEmpty, "prompt cannot be empty", nil)
	}
	return text, nil
}

// SplitContinueArgs separates an optional run id from continuation prompt args.
func SplitContinueArgs(args []string, filePath string) (string, []string) {
	if len(args) == 0 {
		return "", nil
	}
	if len(args) == 1 {
		if filePath != "" || strings.HasPrefix(args[0], "run_") {
			return args[0], nil
		}
		return "", args
	}
	return args[0], args[1:]
}
