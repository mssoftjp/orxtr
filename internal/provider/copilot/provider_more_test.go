package copilot

import (
	"context"
	"os/exec"
	"testing"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
)

func TestReadinessProbeClassifiesModelUnavailableAndRateLimit(t *testing.T) {
	t.Run("model unavailable", func(t *testing.T) {
		script := writeExecutable(t, "fake-copilot-model-unavailable.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '-p --output-format --resume --allow-all-tools --no-ask-user --no-custom-instructions --available-tools --excluded-tools --add-dir --model'
  exit 0
fi
printf '%s\n' 'model "gpt-5-mini" is not allowed by availableModels' >&2
exit 1
`)
		cfg := configx.Default()
		cfg.Providers.Copilot.Command = script
		err := New(cfg, exec.LookPath, exec.CommandContext).readinessProbe(context.Background(), deepPreflightModel)
		if errs.Code(err) != errs.CodeProviderUnsupported {
			t.Fatalf("readinessProbe() code = %q, want %q (err=%v)", errs.Code(err), errs.CodeProviderUnsupported, err)
		}
		if err == nil || !containsCSV(err.Error(), `gpt-5-mini`) {
			t.Fatalf("readinessProbe() error = %v, want model hint", err)
		}
	})

	t.Run("rate limit", func(t *testing.T) {
		script := writeExecutable(t, "fake-copilot-rate-limit.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '-p --output-format --resume --allow-all-tools --no-ask-user --no-custom-instructions --available-tools --excluded-tools --add-dir --model'
  exit 0
fi
printf '%s\n' 'HTTP 429 too many requests' >&2
exit 1
`)
		cfg := configx.Default()
		cfg.Providers.Copilot.Command = script
		err := New(cfg, exec.LookPath, exec.CommandContext).readinessProbe(context.Background(), deepPreflightModel)
		if errs.Code(err) != errs.CodeProviderRuntime {
			t.Fatalf("readinessProbe() code = %q, want %q (err=%v)", errs.Code(err), errs.CodeProviderRuntime, err)
		}
	})
}
