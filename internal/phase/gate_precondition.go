package phase

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func gatePreconditionEvaluator(cfg schema.Config) func(context.Context, schema.VerificationGate) (mission.GatePreconditionResult, error) {
	return func(ctx context.Context, gate schema.VerificationGate) (mission.GatePreconditionResult, error) {
		raw := strings.TrimSpace(gate.Precondition)
		if raw == "" {
			return mission.GatePreconditionResult{Met: true}, nil
		}
		providerName, ok := strings.CutPrefix(raw, "provider_auth:")
		if !ok {
			return mission.GatePreconditionResult{}, fmt.Errorf("unsupported gate precondition %q", raw)
		}
		providerName = strings.TrimSpace(providerName)
		if providerName == "" {
			return mission.GatePreconditionResult{}, fmt.Errorf("missing provider in gate precondition %q", raw)
		}
		detectCtx, cancel := context.WithTimeout(ctx, providerDetectTimeout(cfg))
		defer cancel()
		err := detectProviderAuth(detectCtx, cfg, providerName)
		if err == nil {
			return mission.GatePreconditionResult{Met: true}, nil
		}
		switch errs.Code(err) {
		case errs.CodeProviderAuthRequired:
			return mission.GatePreconditionResult{Reason: fmt.Sprintf("%s auth is not ready", providerName)}, nil
		case errs.CodeProviderNotFound, errs.CodeProviderUnsupported, errs.CodeProviderRuntime:
			// Provider-auth gates are bounded readiness checks. A slow or
			// unavailable CLI should skip the gate rather than fail mission setup.
			return mission.GatePreconditionResult{Reason: summarizeGatePreconditionError(providerName, err)}, nil
		default:
			return mission.GatePreconditionResult{}, err
		}
	}
}

func detectProviderAuth(ctx context.Context, cfg schema.Config, providerName string) error {
	if _, ok := provider.RegistrationFor(providerName); !ok {
		return fmt.Errorf("unsupported provider %q", providerName)
	}
	return provider.DetectReady(ctx, cfg, providerName)
}

func providerDetectTimeout(cfg schema.Config) time.Duration {
	if cfg.RunTimeoutSeconds > 0 && cfg.RunTimeoutSeconds < 10 {
		return time.Duration(cfg.RunTimeoutSeconds) * time.Second
	}
	return 10 * time.Second
}

func summarizeGatePreconditionError(providerName string, err error) string {
	message := strings.TrimSpace(err.Error())
	if message == "" {
		return fmt.Sprintf("%s precondition is not ready", providerName)
	}
	return fmt.Sprintf("%s precondition is not ready: %s", providerName, message)
}
