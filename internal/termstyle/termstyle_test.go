package termstyle

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestNewAutoDisabledForBuffer(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, "auto")
	if s.Enabled() {
		t.Fatal("expected color disabled for bytes.Buffer")
	}
	if got := s.Success("ok"); got != "ok" {
		t.Fatalf("Success() = %q, want plain text", got)
	}
	if IsTTY(&buf) {
		t.Fatal("IsTTY(bytes.Buffer) = true, want false")
	}
}

func TestNewAlways(t *testing.T) {
	var buf bytes.Buffer
	s := New(&buf, "always")
	if !s.Enabled() {
		t.Fatal("expected color enabled with always mode")
	}
	if got := s.Success("ok"); !strings.Contains(got, "\033[") {
		t.Fatalf("Success() = %q, want ANSI codes", got)
	}
}

func TestNewNever(t *testing.T) {
	s := New(os.Stdout, "never")
	if s.Enabled() {
		t.Fatal("expected color disabled with never mode")
	}
}

func TestStylerMethods(t *testing.T) {
	s := New(nil, "always")
	methods := map[string]func(string) string{
		"Success": s.Success,
		"Error":   s.Error,
		"Warning": s.Warning,
		"Info":    s.Info,
		"Bold":    s.Bold,
		"Dim":     s.Dim,
		"Magenta": s.Magenta,
		"Blue":    s.Blue,
	}
	for name, fn := range methods {
		got := fn("test")
		if !strings.Contains(got, "\033[") || !strings.HasSuffix(got, "\033[0m") {
			t.Errorf("%s(\"test\") = %q, want ANSI wrapped", name, got)
		}
		if !strings.Contains(got, "test") {
			t.Errorf("%s(\"test\") = %q, missing original text", name, got)
		}
	}
}

func TestStatusBadge(t *testing.T) {
	plain := New(nil, "never")
	if got := plain.StatusBadge(true, false); got != "✔" {
		t.Fatalf("StatusBadge(ok) = %q", got)
	}
	if got := plain.StatusBadge(true, true); got != "⚠" {
		t.Fatalf("StatusBadge(warn) = %q", got)
	}
	if got := plain.StatusBadge(false, false); got != "✖" {
		t.Fatalf("StatusBadge(fail) = %q", got)
	}
}

func TestSectionHeader(t *testing.T) {
	plain := New(nil, "never")
	header := plain.SectionHeader("Run")
	if !strings.HasPrefix(header, "── Run ") {
		t.Fatalf("SectionHeader() = %q", header)
	}
	if !strings.Contains(header, "───") {
		t.Fatalf("SectionHeader() missing separator: %q", header)
	}
}

func TestSpinnerFrames(t *testing.T) {
	frames := SpinnerFrames()
	if len(frames) == 0 {
		t.Fatal("SpinnerFrames() returned empty")
	}
}
