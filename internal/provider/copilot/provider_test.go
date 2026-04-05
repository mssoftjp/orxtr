package copilot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestDetect(t *testing.T) {
	script := writeExecutable(t, "fake-copilot.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '-p --output-format --resume --allow-all-tools --no-ask-user --no-custom-instructions --available-tools --excluded-tools --add-dir'
  exit 0
fi
if [ "${1:-}" = "-p" ]; then
  exit 0
fi
exit 1
`)
	cfg := configx.Default()
	cfg.Providers.Copilot.Command = script
	p := New(cfg, exec.LookPath, exec.CommandContext)
	caps, err := p.Detect(context.Background())
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if !caps.SupportsResume || !caps.SupportsJSONLStreamOutput || caps.SupportsStructuredOutputSchema || caps.SupportsDirectResultFile {
		t.Fatalf("caps = %+v", caps)
	}
}

func TestDoctorDetectDoesNotRunReadinessPrompt(t *testing.T) {
	script := writeExecutable(t, "fake-copilot-no-probe.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '-p --output-format --resume --allow-all-tools --no-ask-user --no-custom-instructions --available-tools --excluded-tools --add-dir'
  exit 0
fi
printf '%s\n' 'unexpected prompt execution' >&2
exit 1
`)
	cfg := configx.Default()
	cfg.Providers.Copilot.Command = script
	if _, err := New(cfg, exec.LookPath, exec.CommandContext).DoctorDetect(context.Background()); err != nil {
		t.Fatalf("DoctorDetect() = %v, want nil", err)
	}
}

func TestDetectRequiresReadinessPrompt(t *testing.T) {
	script := writeExecutable(t, "fake-copilot-requires-probe.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '-p --output-format --resume --allow-all-tools --no-ask-user --no-custom-instructions --available-tools --excluded-tools --add-dir'
  exit 0
fi
printf '%s\n' 'please sign in again' >&2
exit 1
`)
	cfg := configx.Default()
	cfg.Providers.Copilot.Command = script
	_, err := New(cfg, exec.LookPath, exec.CommandContext).Detect(context.Background())
	if errs.Code(err) != errs.CodeProviderAuthRequired {
		t.Fatalf("Detect() code = %q, want %q (err=%v)", errs.Code(err), errs.CodeProviderAuthRequired, err)
	}
}

func TestBuildArgs(t *testing.T) {
	cfg := configx.Default()
	spec := newRunSpec(t, "build", schema.ModeInspect)
	spec.Model = "gpt-5"
	spec.Effort = "high"
	args := New(cfg, nil, nil).BuildArgs(spec, "prompt text", "session-1")
	joined := joinToolList(args)
	for _, want := range []string{"-p,prompt text", "--output-format,json", "--resume=session-1", "--model,gpt-5", "--reasoning-effort,high", "--excluded-tools"} {
		if !containsCSV(joined, want) {
			t.Fatalf("BuildArgs() = %v, missing %q", args, want)
		}
	}
}

func TestDetectTimeoutReturnsProviderRuntime(t *testing.T) {
	script := writeExecutable(t, "fake-copilot-timeout.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  sleep 2
  exit 0
fi
exit 0
`)
	cfg := configx.Default()
	cfg.Providers.Copilot.Command = script
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, err := New(cfg, exec.LookPath, exec.CommandContext).Detect(ctx)
	if errs.Code(err) != errs.CodeProviderRuntime {
		t.Fatalf("Detect() code = %q, want %q (err=%v)", errs.Code(err), errs.CodeProviderRuntime, err)
	}
}

func writeExecutable(t *testing.T, name, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	return path
}

func containsCSV(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
