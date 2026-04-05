package copilot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/permx"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type LookPathFunc func(string) (string, error)
type CommandContextFunc func(context.Context, string, ...string) *exec.Cmd

type Provider struct {
	cfg            schema.Config
	lookPath       LookPathFunc
	commandContext CommandContextFunc
	capsOnce       sync.Once
	caps           schema.Capabilities
	capsErr        error
}

func New(cfg schema.Config, lookPath LookPathFunc, commandContext CommandContextFunc) *Provider {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if commandContext == nil {
		commandContext = exec.CommandContext
	}
	return &Provider{cfg: cfg, lookPath: lookPath, commandContext: commandContext}
}

func (p *Provider) Name() string { return schema.ProviderCopilot }

func (p *Provider) Detect(ctx context.Context) (schema.Capabilities, error) {
	p.capsOnce.Do(func() {
		p.caps, p.capsErr = p.detect(ctx)
	})
	return p.caps, p.capsErr
}

func (p *Provider) DoctorDetect(ctx context.Context) (schema.Capabilities, error) {
	return p.detectCapabilities(ctx)
}

func (p *Provider) detect(ctx context.Context) (schema.Capabilities, error) {
	caps, err := p.detectCapabilities(ctx)
	if err != nil {
		return schema.Capabilities{}, err
	}
	if err := p.readinessProbe(ctx, ""); err != nil {
		return schema.Capabilities{}, err
	}
	return caps, nil
}

func (p *Provider) detectCapabilities(ctx context.Context) (schema.Capabilities, error) {
	command := p.cfg.Providers.Copilot.Command
	if _, err := p.lookPath(command); err != nil {
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderNotFound, "copilot binary not found on PATH", err)
	}
	help, err := p.commandContext(ctx, command, "--help").CombinedOutput()
	if err != nil {
		err = providerapi.AttachContextCause(ctx, err)
		if ctx.Err() != nil {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderRuntime, "copilot --help did not complete before the provider context ended", err)
		}
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "copilot --help failed", err)
	}
	helpText := string(help)
	required := []string{
		"-p", "--output-format", "--resume", "--allow-all-tools", "--no-ask-user",
		"--no-custom-instructions", "--available-tools", "--excluded-tools", "--add-dir",
	}
	for _, flag := range required {
		if !strings.Contains(helpText, flag) {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "copilot is missing required flag "+flag, nil)
		}
	}
	return schema.Capabilities{
		SupportsResume:            true,
		SupportsJSONLStreamOutput: strings.Contains(helpText, "--output-format"),
	}, nil
}

func (p *Provider) readinessProbe(ctx context.Context, modelOverride string) error {
	dir, err := os.MkdirTemp("", "orxtr-copilot-detect-*")
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "create copilot detect workspace", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cmd := p.commandContext(
		ctx,
		p.cfg.Providers.Copilot.Command,
		"-p", "Reply with READY.",
		"--output-format", "json",
		"--allow-all-tools",
		"--no-ask-user",
		"--no-custom-instructions",
		"--add-dir", dir,
	)
	model := strings.TrimSpace(modelOverride)
	if model == "" {
		model = strings.TrimSpace(p.cfg.Providers.Copilot.Model)
	}
	if model != "" {
		cmd.Args = append(cmd.Args, "--model", model)
	}
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	err = providerapi.AttachContextCause(ctx, err)
	if ctx.Err() != nil {
		return errs.Wrap(errs.CodeProviderRuntime, "copilot deep preflight timed out before the session became ready", err)
	}
	text := strings.TrimSpace(string(out))
	if providerapi.IsPreflightAuthText(text) || strings.Contains(strings.ToLower(text), "keychain") {
		return errs.Wrap(errs.CodeProviderAuthRequired, "copilot deep preflight failed", errors.New("copilot authentication failed during execution: sign in again with `copilot`, then retry the run"))
	}
	probeModel := strings.TrimSpace(modelOverride)
	if probeModel == "" {
		probeModel = strings.TrimSpace(p.cfg.Providers.Copilot.Model)
	}
	if providerapi.IsPreflightModelUnavailableText(text) {
		detail := fmt.Sprintf("copilot deep preflight model %q may be unavailable or restricted; check GitHub Copilot model availability or policy settings", displayProbeModel(probeModel))
		return errs.Wrap(errs.CodeProviderUnsupported, "copilot deep preflight failed", errors.New(detail+": "+text))
	}
	if providerapi.IsPreflightRateLimitText(text) {
		return errs.Wrap(errs.CodeProviderRuntime, "copilot deep preflight failed", errors.New("Copilot deep preflight hit a rate limit or temporary throttle: "+text))
	}
	return errs.Wrap(errs.CodeProviderUnsupported, "copilot deep preflight failed", errors.New(strings.TrimSpace(text)))
}

func displayProbeModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return "default"
	}
	return model
}

func (p *Provider) ResolvePermissions(mode string) schema.PermissionEvaluation {
	return permx.CopilotPermissionEvaluation(mode)
}

func (p *Provider) BuildArgs(spec providerapi.RunSpec, prompt string, sessionID string) []string {
	args := []string{
		"-p", prompt,
		"--output-format", "json",
		"--add-dir", spec.WorkspaceRoot,
		"--no-custom-instructions",
	}
	if sessionID != "" {
		args = append(args, "--resume="+sessionID)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--reasoning-effort", spec.Effort)
	}
	return append(args, permissionArgs(spec.Mode)...)
}
