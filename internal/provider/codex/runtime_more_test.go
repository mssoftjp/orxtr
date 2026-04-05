package codex

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRuntimeStartAndResumeDetectFailures(t *testing.T) {
	cfg := configx.Default()
	cfg.Providers.Codex.Command = filepath.Join(t.TempDir(), "missing-codex")
	runtime := NewRuntime(cfg, providerapi.ProcessDeps{})
	spec := newRuntimeRunSpec(t, "run_codex_detect_fail", schema.ModeInspect)

	if _, err := runtime.Start(context.Background(), spec, func(schema.ProviderEvent) error { return nil }); err == nil {
		t.Fatal("Start(detect fail) error = nil, want failure")
	}
	if _, err := runtime.Resume(context.Background(), spec, "resume-session", func(schema.ProviderEvent) error { return nil }); err == nil {
		t.Fatal("Resume(detect fail) error = nil, want failure")
	}
}

func TestRuntimePreflight(t *testing.T) {
	script := writeRuntimeExecutable(t, "fake-codex-preflight.sh", `#!/bin/sh
set -eu

if [ "${1:-}" = "login" ] && [ "${2:-}" = "status" ]; then
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "--help" ]; then
  printf '%s\n' '--json --output-schema --output-last-message --sandbox --skip-git-repo-check --ask-for-approval --config resume'
  exit 0
fi
if [ "${1:-}" = "exec" ] && [ "${2:-}" = "resume" ] && [ "${3:-}" = "--help" ]; then
  printf '%s\n' '--cd --output-schema'
  exit 0
fi
if [ "${1:-}" = "exec" ]; then
  cat >/dev/null
  if [ "${FAKE_CODEX_PREFLIGHT_AUTH_FAIL:-}" = "1" ]; then
    printf '%s\n' 'ERROR codex_core::auth: Failed to refresh token: refresh_token_reused' >&2
    trap 'exit 0' TERM INT
    sleep 30
    exit 1
  fi
  printf '{"type":"thread.started","thread_id":"preflight-session","timestamp":"2026-03-17T00:00:00Z"}\n'
  trap 'exit 0' TERM INT
  sleep 30
  exit 0
fi
exit 1
`)

	cfg := configx.Default()
	cfg.Providers.Codex.Command = script
	runtime := NewRuntime(cfg, providerapi.ProcessDeps{
		ExecLookPath:       exec.LookPath,
		ExecCommandContext: exec.CommandContext,
		ExecCmdWait:        func(cmd *exec.Cmd) error { return cmd.Wait() },
	})

	t.Run("success", func(t *testing.T) {
		t.Setenv("FAKE_CODEX_PREFLIGHT_AUTH_FAIL", "")
		if err := runtime.Preflight(context.Background()); err != nil {
			t.Fatalf("Preflight() = %v, want nil", err)
		}
	})

	t.Run("auth failure", func(t *testing.T) {
		t.Setenv("FAKE_CODEX_PREFLIGHT_AUTH_FAIL", "1")
		err := runtime.Preflight(context.Background())
		if errs.Code(err) != errs.CodeProviderAuthRequired {
			t.Fatalf("Preflight() code = %q, want %q (err=%v)", errs.Code(err), errs.CodeProviderAuthRequired, err)
		}
		if !strings.Contains(err.Error(), "codex auth") {
			t.Fatalf("Preflight() error = %v", err)
		}
	})
}
