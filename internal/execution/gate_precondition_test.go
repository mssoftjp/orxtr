package execution

import (
	"context"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/errs"
	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestGatePreconditionEvaluatorSupportsCopilot(t *testing.T) {
	origDetect := detectGateProviderAuthFn
	t.Cleanup(func() { detectGateProviderAuthFn = origDetect })
	detectGateProviderAuthFn = func(context.Context, schema.Config, string) error { return nil }

	cfg := configx.Default()

	result, err := gatePreconditionEvaluator(cfg)(context.Background(), schema.VerificationGate{Precondition: "provider_auth:copilot"})
	if err != nil {
		t.Fatalf("gatePreconditionEvaluator(copilot): %v", err)
	}
	if !result.Met {
		t.Fatalf("result = %+v, want Met=true", result)
	}
}

func TestGatePreconditionEvaluatorTreatsCopilotTimeoutAsUnmet(t *testing.T) {
	origDetect := detectGateProviderAuthFn
	t.Cleanup(func() { detectGateProviderAuthFn = origDetect })
	detectGateProviderAuthFn = func(ctx context.Context, _ schema.Config, _ string) error {
		<-ctx.Done()
		return errs.Wrap(errs.CodeProviderRuntime, "copilot --help did not complete before the provider context ended", context.DeadlineExceeded)
	}

	cfg := configx.Default()
	cfg.RunTimeoutSeconds = 1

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
