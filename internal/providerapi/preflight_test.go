package providerapi

import (
	"errors"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
)

func TestIsPreflightWarning(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "rate limit warning",
			err:  errs.Wrap(errs.CodeProviderRuntime, "provider deep preflight failed", errors.New("HTTP 429 too many requests")),
			want: true,
		},
		{
			name: "model unavailable warning",
			err:  errs.Wrap(errs.CodeProviderUnsupported, "provider deep preflight failed", errors.New(`model "haiku" is not allowed by availableModels`)),
			want: true,
		},
		{
			name: "auth required is fatal",
			err:  errs.Wrap(errs.CodeProviderAuthRequired, "provider deep preflight failed", errors.New("sign in again")),
			want: false,
		},
		{
			name: "generic runtime failure is fatal",
			err:  errs.Wrap(errs.CodeProviderRuntime, "provider deep preflight failed", errors.New("process exited 1")),
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPreflightWarning(tc.err); got != tc.want {
				t.Fatalf("IsPreflightWarning(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsPreflightAuthText(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{name: "login", text: "Please login again", want: true},
		{name: "sign in", text: "You must sign in first", want: true},
		{name: "authenticate", text: "Authenticate to continue", want: true},
		{name: "logged out", text: "session logged out", want: true},
		{name: "authentication failed", text: "authentication failed", want: true},
		{name: "rate limit", text: "HTTP 429 too many requests", want: false},
		{name: "model unavailable", text: "model is not available", want: false},
		{name: "generic runtime", text: "process exited 1", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPreflightAuthText(tc.text); got != tc.want {
				t.Fatalf("IsPreflightAuthText(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}
