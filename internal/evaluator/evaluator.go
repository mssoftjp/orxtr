package evaluator

import (
	"context"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type Runner interface {
	Run(context.Context, RunInput) (*RunOutput, error)
}

type RunInput struct {
	Purpose string
	Prompt  string
}

type RunOutput struct {
	ProviderResult    *schema.ProviderResult
	RawProviderResult string
	RawPayload        string
	PayloadSource     string
	Meta              EvalMeta
}

type Deps struct {
	Runner       Runner
	DriftRuntime DriftRuntime
}

type Evaluator struct {
	cfg            schema.Config
	runner         Runner
	driftRuntime   DriftRuntime
	available      bool
	unavailableWhy string
}

type UnavailableError struct {
	Reason string
}

func (e *UnavailableError) Error() string {
	return "evaluator unavailable: " + e.Reason
}

func New(cfg schema.Config) (*Evaluator, error) {
	return NewWithDeps(cfg, Deps{})
}

func NewWithDeps(cfg schema.Config, deps Deps) (*Evaluator, error) {
	e := &Evaluator{
		cfg:          cfg,
		driftRuntime: deps.DriftRuntime,
	}
	if !cfg.Evaluator.PostRun.Enabled &&
		!cfg.Evaluator.PhaseCompletion.Enabled &&
		!cfg.Evaluator.GateTriage.Enabled &&
		!cfg.Evaluator.ConflictTriage.Enabled &&
		!cfg.Evaluator.FailureTriage.Enabled &&
		!cfg.Evaluator.StallRecovery.Enabled {
		e.unavailableWhy = "all_toggles_disabled"
		return e, nil
	}
	if !supportsEvaluatorProvider(evaluatorProviderName(cfg)) {
		e.unavailableWhy = "unsupported_provider"
		return e, nil
	}
	if deps.Runner != nil {
		e.runner = deps.Runner
	} else {
		e.runner = newProviderRunner(cfg)
	}
	e.available = e.runner != nil
	if !e.available {
		e.unavailableWhy = "missing_runner"
	}
	return e, nil
}

func (e *Evaluator) Available() bool {
	return e != nil && e.available
}

func (e *Evaluator) UnavailableReason() string {
	if e == nil {
		return "missing_evaluator"
	}
	return e.unavailableWhy
}

func (e *Evaluator) execute(ctx context.Context, purpose string, prompt string) (*RunOutput, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if !e.available || e.runner == nil {
		return nil, &UnavailableError{Reason: e.unavailableWhy}
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, evaluatorPromptError("evaluator prompt is empty")
	}
	return e.runner.Run(ctx, RunInput{
		Purpose: purpose,
		Prompt:  prompt,
	})
}

func evaluatorProviderName(cfg schema.Config) string {
	provider := strings.TrimSpace(cfg.Evaluator.Provider)
	if provider != "" {
		return provider
	}
	return schema.ProviderCodex
}

func supportsEvaluatorProvider(provider string) bool {
	switch strings.TrimSpace(provider) {
	case schema.ProviderCodex, schema.ProviderClaude:
		return true
	default:
		return false
	}
}

func evaluatorModelName(cfg schema.Config) string {
	if model := strings.TrimSpace(cfg.Evaluator.Model); model != "" {
		return model
	}
	if model := strings.TrimSpace(providerModel(cfg, evaluatorProviderName(cfg))); model != "" {
		return model
	}
	return evaluatorProviderName(cfg) + ":default"
}

func evaluatorEffortName(cfg schema.Config) string {
	effort, err := normalizeEvaluatorEffort(evaluatorProviderName(cfg), cfg.Evaluator.Effort)
	if err != nil {
		return strings.TrimSpace(cfg.Evaluator.Effort)
	}
	return effort
}

func normalizeEvaluatorEffort(provider, effort string) (string, error) {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch effort {
	case "":
		return "", nil
	case "mid":
		effort = "medium"
	case "low", "medium", "high", "xhigh", "max":
	default:
		return "", errs.Wrap(errs.CodeConfigInvalid, "evaluator effort must be low, medium, high, xhigh, max, or empty", nil)
	}
	switch strings.TrimSpace(provider) {
	case "":
		return effort, nil
	case schema.ProviderClaude:
		if effort == "xhigh" {
			return "max", nil
		}
		return effort, nil
	case schema.ProviderCodex:
		if effort == "max" {
			return "xhigh", nil
		}
		switch effort {
		case "low", "medium", "high", "xhigh":
			return effort, nil
		default:
			return "", errs.Wrap(errs.CodeConfigInvalid, "evaluator effort must be low, medium, high, xhigh, or empty for provider codex", nil)
		}
	default:
		return effort, nil
	}
}

func evaluatorTimeout(cfg schema.Config) time.Duration {
	if cfg.Evaluator.TimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(cfg.Evaluator.TimeoutSeconds) * time.Second
}

func evaluatorQuietThreshold(cfg schema.Config) time.Duration {
	return evaluatorTimeout(cfg)
}

func evaluatorHeartbeatInterval(cfg schema.Config) time.Duration {
	if cfg.HeartbeatIntervalSeconds > 0 {
		return time.Duration(cfg.HeartbeatIntervalSeconds) * time.Second
	}
	return 2 * time.Second
}

func providerModel(cfg schema.Config, provider string) string {
	switch provider {
	case schema.ProviderClaude:
		return cfg.Providers.Claude.Model
	default:
		return cfg.Providers.Codex.Model
	}
}

func (e *Evaluator) PostRunAssessment(ctx context.Context, input PostRunInput) (*PostRunResult, error) {
	if e == nil {
		return nil, &UnavailableError{Reason: "missing_evaluator"}
	}
	if !e.cfg.Evaluator.PostRun.Enabled {
		return nil, &UnavailableError{Reason: "post_run_disabled"}
	}
	if !e.available {
		return nil, &UnavailableError{Reason: e.unavailableWhy}
	}
	response, err := e.execute(ctx, "post_run", BuildPostRunPrompt(input))
	if err != nil {
		return nil, err
	}
	assessment, _, err := decodeRunOutput(response, ParsePostRunAssessment)
	if err != nil {
		return nil, evaluatorResultError("parse evaluator post-run assessment", err)
	}
	return &PostRunResult{
		Assessment: assessment,
		Meta:       response.Meta,
	}, nil
}
