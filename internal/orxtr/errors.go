package orxtr

import errs "github.com/mssoftjp/orxtr/internal/errs"

const (
	CodeConfigInvalid        = errs.CodeConfigInvalid
	CodeProviderNotFound     = errs.CodeProviderNotFound
	CodeProviderAuthRequired = errs.CodeProviderAuthRequired
	CodeProviderUnsupported  = errs.CodeProviderUnsupported
	CodeProviderRuntime      = errs.CodeProviderRuntime
	CodeGitRequired          = errs.CodeGitRequired
	CodeGitTimeout           = errs.CodeGitTimeout
	CodeWorkspaceLocked      = errs.CodeWorkspaceLocked
	CodePromptEmpty          = errs.CodePromptEmpty
	CodeRunNotFound          = errs.CodeRunNotFound
	CodeRunNotResumable      = errs.CodeRunNotResumable
	CodeRunTimeout           = errs.CodeRunTimeout
	CodeResultInvalid        = errs.CodeResultInvalid
	CodeCancelFailed         = errs.CodeCancelFailed
	CodeInternal             = errs.CodeInternal
)

type Error = errs.Error

func Wrap(code, message string, err error) error {
	return errs.Wrap(code, message, err)
}

func ErrorCode(err error) string {
	return errs.Code(err)
}
