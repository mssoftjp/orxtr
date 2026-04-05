package provider

import (
	"context"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/errs"
	claudecore "github.com/mssoftjp/orxtr/internal/provider/claude"
	codexcore "github.com/mssoftjp/orxtr/internal/provider/codex"
	copilotcore "github.com/mssoftjp/orxtr/internal/provider/copilot"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type ObservedSettings struct {
	Model  string
	Effort string
}

type NativeInstructionSupport struct {
	Candidates func(workspaceRoot string) []string
	SyncPath   func(workspaceRoot string) string
	Title      string
}

type Registration struct {
	Name          string
	NewRuntime    func(cfg schema.Config, deps providerapi.ProcessDeps) providerapi.Provider
	Command       func(cfg schema.Config) string
	DefaultModel  func(cfg schema.Config) string
	DefaultEffort func(cfg schema.Config) string
	DetectReady   func(ctx context.Context, cfg schema.Config) error

	NewSessionClient    func(ctx context.Context, cfg schema.Config, cc appserver.CommandContextFunc) (appserver.Client, error)
	NativeInstructions  *NativeInstructionSupport
	ReadObservedSetting func(sessionPath string, run *schema.RunRecord) (ObservedSettings, error)
	ExtractErrorCode    func(payload map[string]any) string
	IsTransientError    func(code string) bool
}

var registrations = map[string]Registration{
	schema.ProviderCodex: {
		Name: schema.ProviderCodex,
		NewRuntime: func(cfg schema.Config, deps providerapi.ProcessDeps) providerapi.Provider {
			return codexcore.NewRuntime(cfg, deps)
		},
		Command:       func(cfg schema.Config) string { return cfg.Providers.Codex.Command },
		DefaultModel:  func(cfg schema.Config) string { return cfg.Providers.Codex.Model },
		DefaultEffort: func(cfg schema.Config) string { return cfg.Providers.Codex.Effort },
		DetectReady: func(ctx context.Context, cfg schema.Config) error {
			_, err := codexcore.New(cfg, exec.LookPath, exec.CommandContext).Detect(ctx)
			return err
		},
		NewSessionClient: func(ctx context.Context, cfg schema.Config, cc appserver.CommandContextFunc) (appserver.Client, error) {
			return appserver.NewCodexClient(ctx, cfg, cc)
		},
		NativeInstructions: &NativeInstructionSupport{
			Candidates: func(workspaceRoot string) []string {
				return []string{
					filepath.Join(workspaceRoot, "AGENTS.override.md"),
					filepath.Join(workspaceRoot, "AGENTS.md"),
				}
			},
			SyncPath: func(workspaceRoot string) string {
				return filepath.Join(workspaceRoot, "AGENTS.override.md")
			},
			Title: "orxtr Synced Instructions",
		},
		ReadObservedSetting: func(sessionPath string, run *schema.RunRecord) (ObservedSettings, error) {
			settings, err := codexcore.ReadObservedSettingsForRun(sessionPath, run)
			if err != nil {
				return ObservedSettings{}, err
			}
			return ObservedSettings{Model: settings.Model, Effort: settings.Effort}, nil
		},
		ExtractErrorCode: codexcore.ExtractErrorCode,
		IsTransientError: codexcore.IsTransientErrorCode,
	},
	schema.ProviderClaude: {
		Name: schema.ProviderClaude,
		NewRuntime: func(cfg schema.Config, deps providerapi.ProcessDeps) providerapi.Provider {
			return claudecore.NewRuntime(cfg, deps)
		},
		Command:       func(cfg schema.Config) string { return cfg.Providers.Claude.Command },
		DefaultModel:  func(cfg schema.Config) string { return cfg.Providers.Claude.Model },
		DefaultEffort: func(cfg schema.Config) string { return cfg.Providers.Claude.Effort },
		DetectReady: func(ctx context.Context, cfg schema.Config) error {
			_, err := claudecore.New(cfg, exec.LookPath, exec.CommandContext).Detect(ctx)
			return err
		},
		NativeInstructions: &NativeInstructionSupport{
			Candidates: func(workspaceRoot string) []string {
				return []string{
					filepath.Join(workspaceRoot, "CLAUDE.md"),
					filepath.Join(workspaceRoot, ".claude", "CLAUDE.md"),
					filepath.Join(workspaceRoot, ".claude", "settings.json"),
					filepath.Join(workspaceRoot, ".claude", "settings.local.json"),
				}
			},
			SyncPath: func(workspaceRoot string) string {
				return filepath.Join(workspaceRoot, ".claude", "CLAUDE.md")
			},
			Title: "orxtr Synced Claude Instructions",
		},
		ExtractErrorCode: claudecore.ExtractErrorCode,
		IsTransientError: claudecore.IsTransientErrorCode,
	},
	schema.ProviderCopilot: {
		Name: schema.ProviderCopilot,
		NewRuntime: func(cfg schema.Config, deps providerapi.ProcessDeps) providerapi.Provider {
			return copilotcore.NewRuntime(cfg, deps)
		},
		Command:       func(cfg schema.Config) string { return cfg.Providers.Copilot.Command },
		DefaultModel:  func(cfg schema.Config) string { return cfg.Providers.Copilot.Model },
		DefaultEffort: func(cfg schema.Config) string { return cfg.Providers.Copilot.Effort },
		DetectReady: func(ctx context.Context, cfg schema.Config) error {
			_, err := copilotcore.New(cfg, exec.LookPath, exec.CommandContext).Detect(ctx)
			return err
		},
		ExtractErrorCode: copilotcore.ExtractErrorCode,
		IsTransientError: copilotcore.IsTransientErrorCode,
	},
}

func RegistrationFor(name string) (Registration, bool) {
	reg, ok := registrations[strings.TrimSpace(name)]
	return reg, ok
}

func SupportedProviders() []string {
	names := make([]string, 0, len(registrations))
	for name := range registrations {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func SupportsSessions(name string) bool {
	reg, ok := RegistrationFor(name)
	return ok && reg.NewSessionClient != nil
}

func ProvidersWithSessions() []string {
	names := make([]string, 0, len(registrations))
	for _, name := range SupportedProviders() {
		if SupportsSessions(name) {
			names = append(names, name)
		}
	}
	return names
}

func ProvidersWithNativeInstructions() []string {
	names := make([]string, 0, len(registrations))
	for _, name := range SupportedProviders() {
		reg := registrations[name]
		if reg.NativeInstructions != nil {
			names = append(names, name)
		}
	}
	return names
}

func DetectReady(ctx context.Context, cfg schema.Config, name string) error {
	reg, ok := RegistrationFor(name)
	if !ok {
		return errs.Wrap(errs.CodeProviderNotFound, "provider not found: "+name, nil)
	}
	if reg.DetectReady != nil {
		return reg.DetectReady(ctx, cfg)
	}
	if reg.NewRuntime == nil {
		return errs.Wrap(errs.CodeProviderUnsupported, "provider runtime is unavailable: "+name, nil)
	}
	_, err := reg.NewRuntime(cfg, providerapi.ProcessDeps{}).Detect(ctx)
	return err
}

func Command(cfg schema.Config, name string) string {
	reg, ok := RegistrationFor(name)
	if !ok || reg.Command == nil {
		return ""
	}
	return reg.Command(cfg)
}

func DefaultModel(cfg schema.Config, name string) string {
	reg, ok := RegistrationFor(name)
	if !ok || reg.DefaultModel == nil {
		return ""
	}
	return reg.DefaultModel(cfg)
}

func DefaultEffort(cfg schema.Config, name string) string {
	reg, ok := RegistrationFor(name)
	if !ok || reg.DefaultEffort == nil {
		return ""
	}
	return reg.DefaultEffort(cfg)
}

func AllowOutsideGit(cfg schema.Config) bool {
	return cfg.ExecutionPolicy.AllowOutsideGit
}

func NewSessionClient(ctx context.Context, cfg schema.Config, name string, cc appserver.CommandContextFunc) (appserver.Client, error) {
	reg, ok := RegistrationFor(name)
	if !ok {
		return nil, errs.Wrap(errs.CodeProviderNotFound, "provider not found: "+name, nil)
	}
	if reg.NewSessionClient == nil {
		return nil, errs.Wrap(errs.CodeProviderUnsupported, "session lookup is not supported for provider: "+name, nil)
	}
	return reg.NewSessionClient(ctx, cfg, cc)
}

func NativeInstructionCandidates(workspaceRoot, name string) []string {
	reg, ok := RegistrationFor(name)
	if !ok || reg.NativeInstructions == nil || reg.NativeInstructions.Candidates == nil {
		return nil
	}
	return reg.NativeInstructions.Candidates(workspaceRoot)
}

func NativeInstructionSyncPath(workspaceRoot, name string) (string, bool) {
	reg, ok := RegistrationFor(name)
	if !ok || reg.NativeInstructions == nil || reg.NativeInstructions.SyncPath == nil {
		return "", false
	}
	return reg.NativeInstructions.SyncPath(workspaceRoot), true
}

func NativeInstructionTitle(name string) string {
	reg, ok := RegistrationFor(name)
	if !ok || reg.NativeInstructions == nil {
		return ""
	}
	return reg.NativeInstructions.Title
}

func ReadObservedSettingsForRun(name, sessionPath string, run *schema.RunRecord) (ObservedSettings, bool, error) {
	reg, ok := RegistrationFor(name)
	if !ok || reg.ReadObservedSetting == nil {
		return ObservedSettings{}, false, nil
	}
	settings, err := reg.ReadObservedSetting(sessionPath, run)
	return settings, true, err
}

func ExtractProviderErrorCode(name string, payload map[string]any) string {
	reg, ok := RegistrationFor(name)
	if !ok || reg.ExtractErrorCode == nil {
		return ""
	}
	return reg.ExtractErrorCode(payload)
}

func IsTransientProviderError(name, providerCode, text string) bool {
	reg, ok := RegistrationFor(name)
	if ok && reg.IsTransientError != nil && reg.IsTransientError(providerCode) {
		return true
	}
	if knownNonTransientErrorCode(text) {
		return false
	}
	if strings.TrimSpace(providerCode) != "" {
		return false
	}
	return transientRetryableMessage(text)
}
