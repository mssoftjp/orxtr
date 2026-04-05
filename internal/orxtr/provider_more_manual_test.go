package orxtr

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderDetectFailureVariantsAndStartResumeDetectErrors(t *testing.T) {
	t.Run("codex detect failures", func(t *testing.T) {
		tmp := t.TempDir()
		loginFail := writeExecutableScript(t, tmp, "codex-login-fail", "#!/bin/sh\nif [ \"$1\" = \"login\" ]; then exit 1; fi\nexit 0\n")
		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = loginFail
		if _, err := NewCodexProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderAuthRequired {
			t.Fatalf("Detect(login fail) code = %q, want %q", ErrorCode(err), CodeProviderAuthRequired)
		}

		missingFlags := writeExecutableScript(t, tmp, "codex-missing-flags", "#!/bin/sh\nif [ \"$1\" = \"login\" ]; then exit 0; fi\nif [ \"$1\" = \"exec\" ] && [ \"$2\" = \"--help\" ]; then printf '%s\\n' '--json'; exit 0; fi\nif [ \"$1\" = \"exec\" ] && [ \"$2\" = \"resume\" ] && [ \"$3\" = \"--help\" ]; then exit 0; fi\nexit 0\n")
		cfg.Providers.Codex.Command = missingFlags
		if _, err := NewCodexProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(missing flags) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}

		spec, _ := prepareProviderSpec(t, ModeInspect)
		cfg.Providers.Codex.Command = filepath.Join(tmp, "missing-codex-binary")
		provider := NewCodexProvider(cfg)
		if _, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("Start(missing binary) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
		if _, err := provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("Resume(missing binary) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
	})

	t.Run("claude detect failures", func(t *testing.T) {
		tmp := t.TempDir()
		loggedOut := writeExecutableScript(t, tmp, "claude-logged-out", "#!/bin/sh\nif [ \"$1\" = \"auth\" ]; then printf '%s\\n' '{\"loggedIn\": false}'; exit 0; fi\nif [ \"$1\" = \"--help\" ]; then printf '%s\\n' '--print --output-format --json-schema --permission-mode --resume --verbose --tools'; exit 0; fi\nexit 0\n")
		cfg := DefaultConfig()
		cfg.Providers.Claude.Command = loggedOut
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderAuthRequired {
			t.Fatalf("Detect(logged out) code = %q, want %q", ErrorCode(err), CodeProviderAuthRequired)
		}

		badJSON := writeExecutableScript(t, tmp, "claude-bad-json", "#!/bin/sh\nif [ \"$1\" = \"auth\" ]; then printf '%s\\n' '{bad'; exit 0; fi\nexit 0\n")
		cfg.Providers.Claude.Command = badJSON
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(bad json) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}

		missingFlags := writeExecutableScript(t, tmp, "claude-missing-flags", "#!/bin/sh\nif [ \"$1\" = \"auth\" ]; then printf '%s\\n' '{\"loggedIn\": true}'; exit 0; fi\nif [ \"$1\" = \"--help\" ]; then printf '%s\\n' '--print'; exit 0; fi\nexit 0\n")
		cfg.Providers.Claude.Command = missingFlags
		if _, err := NewClaudeProvider(cfg).Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("Detect(missing flags) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}

		spec, _ := prepareProviderSpec(t, ModeInspect)
		cfg.Providers.Claude.Command = filepath.Join(tmp, "missing-claude-binary")
		provider := NewClaudeProvider(cfg)
		if _, err := provider.Start(context.Background(), spec, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("Start(missing binary) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
		if _, err := provider.Resume(context.Background(), spec, "session", func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("Resume(missing binary) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
	})
}

func TestProviderWaitAndStdoutAbortBranches(t *testing.T) {
	openTemp := func(t *testing.T, name string) *os.File {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(%s): %v", name, err)
		}
		return file
	}

	t.Run("codex wait on unstarted command", func(t *testing.T) {
		handle := &codexHandle{
			Cmd:        exec.Command("sh", "-c", "exit 0"),
			RawFile:    openTemp(t, "codex.raw"),
			StderrFile: openTemp(t, "codex.stderr"),
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != 1 {
			t.Fatalf("Wait() = %+v, want exit 1 for unstarted command", status)
		}
	})

	t.Run("claude wait on unstarted command", func(t *testing.T) {
		handle := &claudeHandle{
			Cmd:        exec.Command("sh", "-c", "exit 0"),
			RawFile:    openTemp(t, "claude.raw"),
			StderrFile: openTemp(t, "claude.stderr"),
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != 1 {
			t.Fatalf("Wait() = %+v, want exit 1 for unstarted command", status)
		}
	})

	t.Run("stdout keeps draining when sink returns error", func(t *testing.T) {
		codexRaw := openTemp(t, "codex-abort.raw")
		defer func() { _ = codexRaw.Close() }()
		codexStderr := openTemp(t, "codex-abort.stderr")
		defer func() { _ = codexStderr.Close() }()
		codexHandle := &codexHandle{RawFile: codexRaw, StderrFile: codexStderr, Done: make(chan struct{})}
		codexHandle.Wg.Add(1)
		count := 0
		codexHandle.ReadStdout(strings.NewReader("{\"type\":\"turn.started\"}\n{\"type\":\"turn.completed\"}\n"), "run-codex-abort", func(event ProviderEvent) error {
			count++
			if count == 1 {
				return errors.New("stop")
			}
			return nil
		})
		if count != 2 {
			t.Fatalf("codex sink count = %d, want 2", count)
		}

		claudeRaw := openTemp(t, "claude-abort.raw")
		defer func() { _ = claudeRaw.Close() }()
		claudeStderr := openTemp(t, "claude-abort.stderr")
		defer func() { _ = claudeStderr.Close() }()
		resultPath := filepath.Join(t.TempDir(), "claude-result.json")
		claudeHandle := &claudeHandle{RawFile: claudeRaw, StderrFile: claudeStderr, ResultPath: resultPath, Done: make(chan struct{})}
		claudeHandle.Wg.Add(1)
		count = 0
		claudeHandle.ReadStdout(strings.NewReader("{\"type\":\"assistant\",\"session_id\":\"s\"}\n{\"type\":\"result\",\"session_id\":\"s\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"done\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}}\n"), "run-claude-abort", func(event ProviderEvent) error {
			count++
			if count == 1 {
				return errors.New("stop")
			}
			return nil
		})
		if count != 2 {
			t.Fatalf("claude sink count = %d, want 2", count)
		}
		if _, err := os.Stat(resultPath); err != nil {
			t.Fatalf("resultPath stat = %v, want persisted result", err)
		}
	})

	t.Run("sandboxForMode mutate", func(t *testing.T) {
		cfg := DefaultConfig()
		if got := NewCodexProvider(cfg).SandboxForMode(ModeMutate); got != cfg.Providers.Codex.SandboxMutate {
			t.Fatalf("sandboxForMode(mutate) = %q, want %q", got, cfg.Providers.Codex.SandboxMutate)
		}
	})
}
