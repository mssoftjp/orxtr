package codex

import (
	"context"
	"os/exec"
	"strings"
	"sync"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/permx"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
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
	return &Provider{
		cfg:            cfg,
		lookPath:       lookPath,
		commandContext: commandContext,
	}
}

func (p *Provider) Name() string {
	return schema.ProviderCodex
}

func (p *Provider) Detect(ctx context.Context) (schema.Capabilities, error) {
	p.capsOnce.Do(func() {
		p.caps, p.capsErr = p.detect(ctx)
	})
	return p.caps, p.capsErr
}

func (p *Provider) detect(ctx context.Context) (schema.Capabilities, error) {
	if _, err := p.lookPath(p.cfg.Providers.Codex.Command); err != nil {
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderNotFound, "codex binary not found on PATH", err)
	}
	login := p.commandContext(ctx, p.cfg.Providers.Codex.Command, "login", "status")
	if err := login.Run(); err != nil {
		err = providerapi.AttachContextCause(ctx, err)
		if ctx.Err() != nil {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderRuntime, "codex login status did not complete before the provider context ended", err)
		}
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderAuthRequired, "codex login status failed", err)
	}
	help, err := p.commandContext(ctx, p.cfg.Providers.Codex.Command, "exec", "--help").CombinedOutput()
	if err != nil {
		err = providerapi.AttachContextCause(ctx, err)
		if ctx.Err() != nil {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderRuntime, "codex exec --help did not complete before the provider context ended", err)
		}
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "codex exec --help failed", err)
	}
	helpText := string(help)
	required := []string{"--json", "--output-schema", "--output-last-message", "--sandbox", "--skip-git-repo-check"}
	for _, flag := range required {
		if !strings.Contains(helpText, flag) {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "codex exec is missing required flag "+flag, nil)
		}
	}
	resumeHelp, err := p.commandContext(ctx, p.cfg.Providers.Codex.Command, "exec", "resume", "--help").CombinedOutput()
	if err != nil {
		err = providerapi.AttachContextCause(ctx, err)
		if ctx.Err() != nil {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderRuntime, "codex exec resume --help did not complete before the provider context ended", err)
		}
	}
	caps := schema.Capabilities{
		SupportsResume:                 err == nil || strings.Contains(helpText, "resume"),
		SupportsApprovalFlag:           strings.Contains(helpText, "--ask-for-approval"),
		SupportsConfigOverride:         strings.Contains(helpText, "--config"),
		SupportsDirectResultFile:       strings.Contains(helpText, "--output-last-message"),
		SupportsStructuredOutputSchema: strings.Contains(helpText, "--output-schema"),
		SupportsJSONLStreamOutput:      strings.Contains(helpText, "--json"),
	}
	if err == nil {
		resumeText := string(resumeHelp)
		caps.SupportsResumeCD = strings.Contains(resumeText, "--cd")
		caps.SupportsResumeSchema = strings.Contains(resumeText, "--output-schema")
	}
	if !caps.SupportsResume {
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "codex exec resume capability is unavailable", nil)
	}
	return caps, nil
}

func (p *Provider) BuildStartArgs(spec providerapi.RunSpec, caps schema.Capabilities) []string {
	args := []string{
		"exec",
		"--json",
		"--output-schema", spec.SchemaPath,
		"--output-last-message", spec.ResultPath,
		"--sandbox", p.SandboxForMode(spec.Mode),
		"--cd", spec.WorkspaceRoot,
	}
	args = append(args, p.BaseConfigArgs(caps)...)
	if caps.SupportsApprovalFlag {
		args = append(args, "--ask-for-approval", p.cfg.Providers.Codex.Approval)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--config", `model_reasoning_effort="`+spec.Effort+`"`)
	}
	if spec.AllowOutsideGit {
		args = append(args, "--skip-git-repo-check")
	}
	args = append(args, "-")
	return args
}

func (p *Provider) BuildResumeArgs(spec providerapi.RunSpec, caps schema.Capabilities, sessionID string) []string {
	args := []string{
		"exec", "resume",
		"--json",
		"--output-last-message", spec.ResultPath,
	}
	args = append(args, p.BaseConfigArgs(caps)...)
	if caps.SupportsResumeSchema {
		args = append(args, "--output-schema", spec.SchemaPath)
	}
	if caps.SupportsApprovalFlag {
		args = append(args, "--ask-for-approval", p.cfg.Providers.Codex.Approval)
	}
	if caps.SupportsResumeCD {
		args = append(args, "--cd", spec.WorkspaceRoot)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--config", `model_reasoning_effort="`+spec.Effort+`"`)
	}
	if spec.AllowOutsideGit {
		args = append(args, "--skip-git-repo-check")
	}
	args = append(args, sessionID, "-")
	return args
}

func (p *Provider) SandboxForMode(mode string) string {
	if mode == schema.ModeMutate {
		return p.cfg.Providers.Codex.SandboxMutate
	}
	return p.cfg.Providers.Codex.SandboxInspect
}

func (p *Provider) ResolvePermissions(mode string) schema.PermissionEvaluation {
	return permx.CodexPermissionEvaluation(p.cfg, mode)
}

func (p *Provider) BaseConfigArgs(caps schema.Capabilities) []string {
	if !caps.SupportsConfigOverride {
		return nil
	}
	return []string{"--config", "suppress_unstable_features_warning=true"}
}
