package claude

import (
	"context"
	"encoding/json"
	"os"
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
	return schema.ProviderClaude
}

func (p *Provider) Detect(ctx context.Context) (schema.Capabilities, error) {
	p.capsOnce.Do(func() {
		p.caps, p.capsErr = p.detect(ctx)
	})
	return p.caps, p.capsErr
}

func (p *Provider) detect(ctx context.Context) (schema.Capabilities, error) {
	if _, err := p.lookPath(p.cfg.Providers.Claude.Command); err != nil {
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderNotFound, "claude binary not found on PATH", err)
	}
	auth := p.commandContext(ctx, p.cfg.Providers.Claude.Command, "auth", "status")
	out, err := auth.Output()
	if err != nil {
		err = providerapi.AttachContextCause(ctx, err)
		if ctx.Err() != nil {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderRuntime, "claude auth status did not complete before the provider context ended", err)
		}
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderAuthRequired, "claude auth status failed", err)
	}
	var status struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "parse claude auth status", err)
	}
	if !status.LoggedIn {
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderAuthRequired, "claude auth status reports loggedOut", nil)
	}
	help, err := p.commandContext(ctx, p.cfg.Providers.Claude.Command, "--help").CombinedOutput()
	if err != nil {
		err = providerapi.AttachContextCause(ctx, err)
		if ctx.Err() != nil {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderRuntime, "claude --help did not complete before the provider context ended", err)
		}
		return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "claude --help failed", err)
	}
	helpText := string(help)
	required := []string{"--print", "--output-format", "--json-schema", "--permission-mode", "--resume", "--verbose", "--tools"}
	for _, flag := range required {
		if !strings.Contains(helpText, flag) {
			return schema.Capabilities{}, errs.Wrap(errs.CodeProviderUnsupported, "claude is missing required flag "+flag, nil)
		}
	}
	return schema.Capabilities{
		SupportsResume:                 true,
		SupportsStructuredOutputSchema: strings.Contains(helpText, "--json-schema"),
		SupportsJSONLStreamOutput:      strings.Contains(helpText, "--output-format"),
	}, nil
}

func (p *Provider) BuildArgs(spec providerapi.RunSpec, sessionID string) ([]string, error) {
	schemaBytes, err := os.ReadFile(spec.SchemaPath)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "read claude schema", err)
	}
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--json-schema", strings.TrimSpace(string(schemaBytes)),
	}
	args = append(args, p.ModeArgs(spec.Mode)...)
	if sessionID != "" {
		args = append(args, "-r", sessionID)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	return args, nil
}

func (p *Provider) ModeArgs(mode string) []string {
	eval := p.ResolvePermissions(mode)
	if mode == schema.ModeMutate {
		return claudeModeArgs(eval.PermissionMode, eval.EffectiveAllowedTools, false)
	}
	return claudeModeArgs(eval.PermissionMode, eval.EffectiveAllowedTools, true)
}

func (p *Provider) ResolvePermissions(mode string) schema.PermissionEvaluation {
	return permx.ClaudePermissionEvaluation(p.cfg, mode)
}

func claudeModeArgs(permissionMode string, allowedTools []string, alwaysRestrict bool) []string {
	args := []string{"--permission-mode", permissionMode}
	if len(allowedTools) == 0 || (!alwaysRestrict && permissionMode != "dontAsk") {
		return args
	}
	joined := strings.Join(allowedTools, ",")
	// Restrict the available tool set first, then auto-approve that same
	// narrowed set so provider behavior stays deterministic under dontAsk.
	return append(args, "--tools", joined, "--allowedTools", joined)
}
