package evaluator

import "github.com/mssoftjp/orxtr/internal/errs"

func wrapEvaluatorError(code, message string, err error) error {
	if existing := errs.Code(err); existing != "" {
		return errs.Recode(existing, message, err)
	}
	return errs.Wrap(code, message, err)
}

func evaluatorConfigError(message string, err error) error {
	return wrapEvaluatorError(errs.CodeConfigInvalid, message, err)
}

func evaluatorInternalError(message string, err error) error {
	return wrapEvaluatorError(errs.CodeInternal, message, err)
}

func evaluatorPromptError(message string) error {
	return errs.Wrap(errs.CodePromptEmpty, message, nil)
}

func evaluatorResultError(message string, err error) error {
	return wrapEvaluatorError(errs.CodeResultInvalid, message, err)
}
