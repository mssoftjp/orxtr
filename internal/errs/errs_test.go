package errs

import (
	"errors"
	"strings"
	"testing"
)

func TestErrorFormattingAndUnwrap(t *testing.T) {
	if got := (*Error)(nil).Error(); got != "" {
		t.Fatalf("nil Error.Error() = %q", got)
	}
	if got := (*Error)(nil).Unwrap(); got != nil {
		t.Fatalf("nil Error.Unwrap() = %#v", got)
	}

	plain := &Error{Code: CodeInternal, Message: "plain"}
	if got := plain.Error(); got != CodeInternal+": plain" {
		t.Fatalf("plain Error() = %q", got)
	}
	if plain.Unwrap() != nil {
		t.Fatal("plain Unwrap() != nil")
	}

	base := errors.New("boom")
	wrapped := &Error{Code: CodeInternal, Message: "wrapped", Err: base}
	if got := wrapped.Error(); !strings.Contains(got, "wrapped: boom") {
		t.Fatalf("wrapped Error() = %q", got)
	}
	if !errors.Is(wrapped, base) {
		t.Fatal("wrapped does not unwrap to base")
	}
}

func TestWrapAndCode(t *testing.T) {
	if got := Code(errors.New("plain")); got != "" {
		t.Fatalf("Code(plain) = %q", got)
	}

	err := Wrap(CodeInternal, "message", nil)
	if got := Code(err); got != CodeInternal {
		t.Fatalf("Code(Wrap(nil)) = %q", got)
	}

	inner := &Error{Code: CodeProviderUnsupported, Message: "keep"}
	if got := Wrap(CodeInternal, "outer", inner); got != inner {
		t.Fatalf("Wrap(coded) = %#v", got)
	}

	plain := errors.New("plain")
	wrapped := Wrap(CodeInternal, "outer", plain)
	if got := Code(wrapped); got != CodeInternal {
		t.Fatalf("Code(Wrap(plain)) = %q", got)
	}
}

func TestRecodeOverridesExistingCodeWhilePreservingCause(t *testing.T) {
	base := errors.New("deadline")
	inner := Wrap(CodeProviderRuntime, "provider failed", base)

	recoded := Recode(CodeRunTimeout, "timed out", inner)
	if got := Code(recoded); got != CodeRunTimeout {
		t.Fatalf("Code(Recode(coded)) = %q, want %q", got, CodeRunTimeout)
	}
	if !errors.Is(recoded, base) {
		t.Fatal("Recode(coded) does not preserve underlying cause")
	}
}

func TestHintIncludesInternal(t *testing.T) {
	if got := Hint(CodeInternal); got == "" {
		t.Fatal("Hint(CodeInternal) = empty, want actionable hint")
	}
}

func TestHintReturnsActionableMessages(t *testing.T) {
	for _, code := range []string{
		CodeConfigInvalid, CodeProviderNotFound, CodeProviderAuthRequired,
		CodeProviderUnsupported, CodeProviderRuntime, CodeGitRequired, CodeWorkspaceLocked,
		CodePromptEmpty, CodeRunNotFound, CodeRunNotResumable,
		CodeResultInvalid, CodeCancelFailed,
	} {
		hint := Hint(code)
		if hint == "" {
			t.Errorf("Hint(%q) returned empty", code)
		}
	}
	if got := Hint("UNKNOWN"); got != "" {
		t.Errorf("Hint(UNKNOWN) = %q, want empty", got)
	}
}

func TestDiagnosticHintUsesConcreteFailureModes(t *testing.T) {
	tests := []struct {
		name    string
		code    string
		message string
		want    string
	}{
		{name: "auth", code: CodeProviderRuntime, message: "Codex authentication failed during execution", want: "codex auth"},
		{name: "rate limit", code: CodeProviderRuntime, message: "HTTP 429 rate limit exceeded", want: "rate limits"},
		{name: "missing executable", code: CodeProviderRuntime, message: "exec: executable file not found in $PATH", want: "provider binary"},
		{name: "sandbox", code: CodeProviderRuntime, message: "request rejected by sandbox policy", want: "sandbox"},
		{name: "network", code: CodeProviderRuntime, message: "dial tcp: connection timed out", want: "network"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DiagnosticHint(tc.code, tc.message); !strings.Contains(strings.ToLower(got), strings.ToLower(tc.want)) {
				t.Fatalf("DiagnosticHint(%q, %q) = %q, want substring %q", tc.code, tc.message, got, tc.want)
			}
		})
	}
}

func TestDiagnosticHintDoesNotTreatWorkspaceMissingFileAsMissingBinary(t *testing.T) {
	if got := DiagnosticHint(CodeProviderRuntime, "open /workspace/output.txt: no such file or directory"); got != "" {
		t.Fatalf("DiagnosticHint(normal missing file) = %q, want empty", got)
	}
}
