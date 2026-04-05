package phase

import "github.com/mssoftjp/orxtr/internal/errs"

func wrapPhaseError(code, message string, err error) error {
	if existing := errs.Code(err); existing != "" {
		return errs.Recode(existing, message, err)
	}
	return errs.Wrap(code, message, err)
}

func phaseConfigError(message string, err error) error {
	return wrapPhaseError(errs.CodeConfigInvalid, message, err)
}

func phaseInternalError(message string, err error) error {
	return wrapPhaseError(errs.CodeInternal, message, err)
}

func phaseStateError(message string, err error) error {
	return wrapPhaseError(errs.CodeRunNotResumable, message, err)
}
