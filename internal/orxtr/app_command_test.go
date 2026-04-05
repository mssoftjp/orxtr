package orxtr

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppRunPrintsUsageForNoArgsAndUnknownCommand(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)

	if code := app.Run(context.Background(), nil); code != 40 {
		t.Fatalf("Run(nil) code = %d, want 40", code)
	}
	if got := stderr.String(); !strings.Contains(got, "usage: orxtr") {
		t.Fatalf("stderr = %q, want usage text", got)
	}

	stderr.Reset()
	if code := app.Run(context.Background(), []string{"bogus"}); code != 40 {
		t.Fatalf("Run(unknown) code = %d, want 40", code)
	}
	if got := stderr.String(); !strings.Contains(got, "unknown command: bogus") || !strings.Contains(got, "usage: orxtr") {
		t.Fatalf("stderr = %q, want unknown command and usage", got)
	}
}

func TestAppRunHelp(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)

	if code := app.Run(context.Background(), []string{"help"}); code != 0 {
		t.Fatalf("Run(help) code = %d, want 0", code)
	}
	if got := stdout.String(); !strings.Contains(got, "Commands:") || !strings.Contains(got, "version") {
		t.Fatalf("stdout = %q, want help output", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestConsumeGlobalFlagsHandlesNonInteractiveBeforeSubcommandArgs(t *testing.T) {
	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})

	got := app.consumeGlobalFlags([]string{"--non-interactive", "ask", "--", "--non-interactive"})
	want := []string{"ask", "--", "--non-interactive"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("consumeGlobalFlags(leading) = %#v, want %#v", got, want)
	}
	if !app.nonInteractive {
		t.Fatal("consumeGlobalFlags() did not set nonInteractive for leading flag")
	}

	app.nonInteractive = false
	got = app.consumeGlobalFlags([]string{"mission", "--non-interactive", "status"})
	want = []string{"mission", "status"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("consumeGlobalFlags(positional) = %#v, want %#v", got, want)
	}
	if !app.nonInteractive {
		t.Fatal("consumeGlobalFlags() did not consume subcommand-adjacent global flag")
	}

	app.nonInteractive = false
	got = app.consumeGlobalFlags([]string{"ask", "--", "--non-interactive"})
	want = []string{"ask", "--", "--non-interactive"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("consumeGlobalFlags(after terminator) = %#v, want %#v", got, want)
	}
	if app.nonInteractive {
		t.Fatal("consumeGlobalFlags() unexpectedly consumed arg after --")
	}
}

func TestGlobalNonInteractiveFlagWorksAfterSubcommand(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)

	if code := app.Run(context.Background(), []string{"mission", "--non-interactive"}); code != 40 {
		t.Fatalf("Run(mission --non-interactive) = %d, want 40", code)
	}
	if got := stderr.String(); strings.Contains(got, "unknown mission subcommand") || !strings.Contains(got, "orxtr mission <init|validate|start|continue|status|show|report|list|stop|promote|discard|artifacts|artifact|approve|reject|skip|abort> ...") {
		t.Fatalf("stderr = %q", got)
	}

	stdout.Reset()
	stderr.Reset()
	app = NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"config", "--non-interactive"}); code != 40 {
		t.Fatalf("Run(config --non-interactive) = %d, want 40", code)
	}
	if got := stderr.String(); strings.Contains(got, "flag provided but not defined") || !strings.Contains(got, "orxtr config <show|edit|where>") {
		t.Fatalf("stderr = %q", got)
	}
}

func TestCommandHelpExitsZero(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	t.Run("retired ask", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"ask", "--help"}); code != 40 {
			t.Fatalf("Run(ask --help) code = %d, want 40", code)
		}
		if !strings.Contains(stderr.String(), "has been retired") || !strings.Contains(stderr.String(), "mission-only execution") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("completion", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"completion", "--help"}); code != 0 {
			t.Fatalf("Run(completion --help) code = %d, want 0", code)
		}
		if !strings.Contains(stderr.String(), "orxtr completion <shell>") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("reference", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"reference", "--help"}); code != 0 {
			t.Fatalf("Run(reference --help) code = %d, want 0", code)
		}
		if !strings.Contains(stderr.String(), "orxtr reference [toml|exits]") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("mission", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"mission", "--help"}); code != 0 {
			t.Fatalf("Run(mission --help) code = %d, want 0", code)
		}
		if !strings.Contains(stderr.String(), "orxtr mission <init|validate|start|continue|status|show|report|list|stop|promote|discard|artifacts|artifact|approve|reject|skip|abort> ...") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("retired runs", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"runs", "--help"}); code != 40 {
			t.Fatalf("Run(runs --help) code = %d, want 40", code)
		}
		if !strings.Contains(stderr.String(), "has been retired") || !strings.Contains(stderr.String(), "orxtr mission start") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("config", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"config", "--help"}); code != 0 {
			t.Fatalf("Run(config --help) code = %d, want 0", code)
		}
		if !strings.Contains(stderr.String(), "orxtr config <show|edit|where>") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("notify", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"notify", "--help"}); code != 0 {
			t.Fatalf("Run(notify --help) code = %d, want 0", code)
		}
		if !strings.Contains(stderr.String(), "orxtr notify <test>") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("hook", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)
		if code := app.Run(context.Background(), []string{"hook", "--help"}); code != 0 {
			t.Fatalf("Run(hook --help) code = %d, want 0", code)
		}
		if !strings.Contains(stderr.String(), "orxtr hook <install|uninstall> <shell>") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})
}

func TestAppRunVersion(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)

	if code := app.Run(context.Background(), []string{"version"}); code != 0 {
		t.Fatalf("Run(version) code = %d, want 0", code)
	}
	if got := stdout.String(); !strings.Contains(got, "0.1.1") {
		t.Fatalf("stdout = %q, want version output", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRenderErrorMapsCodesAndSupportsUnwrap(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)

	cases := []struct {
		err  error
		want int
	}{
		{err: Wrap(CodeResultInvalid, "bad result", nil), want: 22},
		{err: Wrap(CodeProviderRuntime, "provider failed", nil), want: 22},
		{err: Wrap(CodeRunTimeout, "timed out", nil), want: 22},
		{err: Wrap(CodeProviderUnsupported, "bad provider", nil), want: 40},
		{err: Wrap(CodeRunNotFound, "missing run", nil), want: 1},
		{err: errors.New("plain failure"), want: 1},
	}
	for _, tc := range cases {
		if got := app.renderError(tc.err); got != tc.want {
			t.Fatalf("renderError(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}

	pathErr := &os.PathError{Op: "open", Path: "/tmp/missing", Err: os.ErrNotExist}
	wrapped := Wrap(CodeInternal, "wrapped", pathErr)
	var target *os.PathError
	if !errors.As(wrapped, &target) {
		t.Fatal("wrapped error does not unwrap to os.PathError")
	}

	stderr.Reset()
	missionErr := Wrap(CodeConfigInvalid, "read mission file", &os.PathError{Op: "open", Path: "mission.toml", Err: os.ErrNotExist})
	if got := app.renderError(missionErr); got != 40 {
		t.Fatalf("renderError(mission) = %d, want 40", got)
	}
	if text := stderr.String(); !strings.Contains(text, "Check the --mission path") {
		t.Fatalf("renderError(mission) stderr missing mission hint: %q", text)
	}

	stderr.Reset()
	configErr := Wrap(CodeConfigInvalid, "providers.claude.permission_inspect is invalid", nil)
	if got := app.renderError(configErr); got != 40 {
		t.Fatalf("renderError(config) = %d, want 40", got)
	}
	if text := stderr.String(); strings.Contains(text, "Check the --mission path") {
		t.Fatalf("renderError(config) should not use mission hint: %q", text)
	}
	if text := stderr.String(); !strings.Contains(text, "Check .orxtr/config.toml syntax") {
		t.Fatalf("renderError(config) stderr missing default config hint: %q", text)
	}

	stderr.Reset()
	feedbackErr := Wrap(CodePromptEmpty, "feedback is required", nil)
	if got := app.renderError(feedbackErr); got != 40 {
		t.Fatalf("renderError(feedback required) = %d, want 40", got)
	}
	if text := stderr.String(); !strings.Contains(text, "Provide feedback as an argument") {
		t.Fatalf("renderError(feedback required) stderr missing feedback hint: %q", text)
	}

	stderr.Reset()
	missionRunErr := Wrap(CodeRunNotFound, "mission run not found", nil)
	if got := app.renderError(missionRunErr); got != 1 {
		t.Fatalf("renderError(mission run not found) = %d, want 1", got)
	}
	if text := stderr.String(); !strings.Contains(text, "orxtr mission list") || strings.Contains(text, "run lookups") {
		t.Fatalf("renderError(mission run not found) stderr hint = %q", text)
	}

	stderr.Reset()
	noMissionRunsErr := Wrap(CodeRunNotFound, "no mission runs found", nil)
	if got := app.renderError(noMissionRunsErr); got != 1 {
		t.Fatalf("renderError(no mission runs found) = %d, want 1", got)
	}
	if text := stderr.String(); !strings.Contains(text, "orxtr mission list") || strings.Contains(text, "No matching item was found") {
		t.Fatalf("renderError(no mission runs found) stderr hint = %q", text)
	}

	stderr.Reset()
	missionResumeErr := Wrap(CodeRunNotResumable, "mission continue requires paused_failure status", nil)
	if got := app.renderError(missionResumeErr); got != 1 {
		t.Fatalf("renderError(mission resumable) = %d, want 1", got)
	}
	if text := stderr.String(); !strings.Contains(text, "Check `orxtr mission status`") {
		t.Fatalf("renderError(mission resumable) stderr hint = %q", text)
	}

	stderr.Reset()
	authErr := Wrap(CodeProviderAuthRequired, "codex deep preflight failed", errors.New("Codex authentication failed during execution: sign in again with `codex auth`, then retry the run."))
	if got := app.renderError(authErr); got != 40 {
		t.Fatalf("renderError(auth) = %d, want 40", got)
	}
	if text := stderr.String(); !strings.Contains(text, "Re-login with `codex auth`") || !strings.Contains(text, "doctor --deep") {
		t.Fatalf("renderError(auth) stderr missing codex auth hint: %q", text)
	}

	stderr.Reset()
	rateLimitErr := Wrap(CodeProviderRuntime, "provider failed", errors.New("HTTP 429 rate limit exceeded"))
	if got := app.renderError(rateLimitErr); got != 22 {
		t.Fatalf("renderError(rate limit) = %d, want 22", got)
	}
	if text := stderr.String(); !strings.Contains(text, "rate limits") {
		t.Fatalf("renderError(rate limit) stderr missing diagnostic hint: %q", text)
	}
}

func TestRunAskRejectsPhasedMissionTOMLWithMissionStartGuidance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "feature.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Phased work"

[[phases]]
name = "plan"
prompt = "Inspect"
mode = "inspect"
outputs = ["plan.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"ask", "--mode", "inspect", "--mission", missionPath, "do work"}); code != 40 {
		t.Fatalf("Run(ask --mission phased) code = %d, stderr=%q", code, stderr.String())
	}
	if text := stderr.String(); !strings.Contains(text, "orxtr mission start") {
		t.Fatalf("stderr = %q, want mission start guidance", text)
	}
}
