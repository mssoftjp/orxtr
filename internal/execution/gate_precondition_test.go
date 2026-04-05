package execution

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestGatePreconditionEvaluatorSupportsCopilot(t *testing.T) {
	script := writeGateProviderScript(t, `#!/bin/sh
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

	result, err := gatePreconditionEvaluator(cfg)(context.Background(), schema.VerificationGate{Precondition: "provider_auth:copilot"})
	if err != nil {
		t.Fatalf("gatePreconditionEvaluator(copilot): %v", err)
	}
	if !result.Met {
		t.Fatalf("result = %+v, want Met=true", result)
	}
}

func TestGatePreconditionEvaluatorTreatsCopilotTimeoutAsUnmet(t *testing.T) {
	script := writeGateProviderScript(t, `#!/bin/sh
set -eu
if [ "${1:-}" = "--help" ]; then
  sleep 2
  exit 0
fi
exit 0
`)
	cfg := configx.Default()
	cfg.RunTimeoutSeconds = 1
	cfg.Providers.Copilot.Command = script

	result, err := gatePreconditionEvaluator(cfg)(context.Background(), schema.VerificationGate{Precondition: "provider_auth:copilot"})
	if err != nil {
		t.Fatalf("gatePreconditionEvaluator(copilot timeout): %v", err)
	}
	if result.Met {
		t.Fatalf("result = %+v, want Met=false", result)
	}
	if !strings.Contains(result.Reason, "copilot precondition is not ready") {
		t.Fatalf("result.Reason = %q, want copilot precondition summary", result.Reason)
	}
	if !strings.Contains(result.Reason, "did not complete before the provider context ended") {
		t.Fatalf("result.Reason = %q, want timeout detail", result.Reason)
	}
}

func writeGateProviderScript(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "provider.sh")
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatalf("WriteFile(provider.sh): %v", err)
	}
	return path
}
