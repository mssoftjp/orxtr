package errs

import (
	"errors"
	"fmt"
)

const (
	CodeConfigInvalid        = "E_CONFIG_INVALID"
	CodeProviderNotFound     = "E_PROVIDER_NOT_FOUND"
	CodeProviderAuthRequired = "E_PROVIDER_AUTH_REQUIRED"
	CodeProviderUnsupported  = "E_PROVIDER_UNSUPPORTED"
	CodeProviderRuntime      = "E_PROVIDER_RUNTIME"
	CodeGitRequired          = "E_GIT_REQUIRED"
	CodeGitTimeout           = "E_GIT_TIMEOUT"
	CodeWorkspaceLocked      = "E_WORKSPACE_LOCKED"
	CodePromptEmpty          = "E_PROMPT_EMPTY"
	CodeRunNotFound          = "E_RUN_NOT_FOUND"
	CodeRunNotResumable      = "E_RUN_NOT_RESUMABLE"
	CodeContinuationCycle    = "E_CONTINUATION_CYCLE"
	CodeRunTimeout           = "E_RUN_TIMEOUT"
	CodeResultInvalid        = "E_RESULT_INVALID"
	CodeCancelFailed         = "E_CANCEL_FAILED"
	CodeInternal             = "E_INTERNAL"
)

type Error struct {
	Code    string
	Message string
	Err     error
}

func (e *Error) Error() string {
	switch {
	case e == nil:
		return ""
	case e.Err == nil:
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	default:
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
	}
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func Wrap(code, message string, err error) error {
	if err == nil {
		return &Error{Code: code, Message: message}
	}
	var coded *Error
	if errors.As(err, &coded) {
		return err
	}
	return &Error{Code: code, Message: message, Err: err}
}

func Recode(code, message string, err error) error {
	if err == nil {
		return &Error{Code: code, Message: message}
	}
	var coded *Error
	if errors.As(err, &coded) && coded.Code == code && coded.Message == message {
		return err
	}
	return &Error{Code: code, Message: message, Err: err}
}

func Code(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

// Hint returns an actionable suggestion for the given error code.
func Hint(code string) string {
	if h, ok := hints[code]; ok {
		return h
	}
	return ""
}

var hints = map[string]string{
	CodeConfigInvalid:        "Check .orxtr/config.toml syntax. Run 'orxtr init' to regenerate defaults.",
	CodeProviderNotFound:     "Install the provider CLI and ensure it is in your PATH. Run 'orxtr doctor' to verify.",
	CodeProviderAuthRequired: "Authenticate with the provider CLI first (e.g. 'codex auth' or 'claude login').",
	CodeProviderUnsupported:  "This provider does not support the requested operation. Try a different provider with --provider.",
	CodeProviderRuntime:      "The provider started but failed during execution. Check auth/network, inspect mission state, then retry through the mission workflow.",
	CodeGitRequired:          "Run this command inside a git repository, or use --allow-outside-git.",
	CodeGitTimeout:           "Git did not respond in time. Check the repository state or external git hooks, then retry.",
	CodeWorkspaceLocked:      "Another operation is in progress. Inspect the active mission, or use 'orxtr cancel' only for a legacy run-scoped interruption.",
	CodePromptEmpty:          "Provide the required prompt or feedback for this command, or use --file when supported.",
	CodeRunNotFound:          "No matching item was found. Re-check the identifier and inspect the relevant current state before retrying.",
	CodeRunNotResumable:      "This item is not in a resumable state. Check its current status and use the matching recovery command.",
	CodeContinuationCycle:    "Run continuation links are inconsistent. Inspect the run chain and repair the stored continuation pointers before retrying.",
	CodeRunTimeout:           "The run hit its absolute timeout. Inspect status/events, then continue or retry if the work is still needed.",
	CodeResultInvalid:        "The provider returned an unexpected result. Inspect the mission state and retry through the mission workflow.",
	CodeCancelFailed:         "Cancel did not complete cleanly. Re-check the mission or legacy run state before retrying.",
	CodeInternal:             "Unexpected orxtr failure. Re-run with 'orxtr doctor' and inspect the run stderr/events for details.",
}
