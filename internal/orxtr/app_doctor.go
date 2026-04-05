package orxtr

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
	"github.com/mssoftjp/orxtr/internal/permx"
	"github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func (a *App) buildDoctorReport(ctx context.Context, deep bool) (DoctorReport, error) {
	cwd, _ := osGetwd()
	workspace, _ := ResolveInitWorkspace(cwd)
	cfg, err := LoadConfig(workspace.WorkspaceRoot, ConfigOverrides{})
	if err != nil {
		cfg = DefaultConfig()
	}
	report := DoctorReport{GeneratedAt: nowRFC3339(time.Now())}
	providerNames := provider.SupportedProviders()
	providerChecks := make([][]DoctorCheck, len(providerNames))
	if deep {
		for i, providerName := range providerNames {
			providerChecks[i] = a.providerDoctorChecks(ctx, cfg, providerName, true)
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(len(providerNames))
		for i, providerName := range providerNames {
			go func(idx int, name string) {
				defer wg.Done()
				providerChecks[idx] = a.providerDoctorChecks(ctx, cfg, name, false)
			}(i, providerName)
		}
		wg.Wait()
	}
	for _, checks := range providerChecks {
		report.Checks = append(report.Checks, checks...)
	}
	if _, err := execLookPath("git"); err != nil {
		report.Checks = append(report.Checks, DoctorCheck{Name: "git binary", OK: false, Detail: "git command is not available", Code: CodeGitRequired})
	} else {
		report.Checks = append(report.Checks, DoctorCheck{Name: "git binary", OK: true, Detail: "git found"})
	}
	if workspace.IsGitRepo {
		report.Checks = append(report.Checks, DoctorCheck{Name: "git workspace", OK: true, Detail: workspace.WorkspaceRoot})
	} else {
		report.Checks = append(report.Checks, DoctorCheck{Name: "git workspace", OK: false, Detail: "current directory is not in a git repository", Code: CodeGitRequired})
	}
	if check := doctorORXPathCheck(runtime.GOOS); check != nil {
		report.Checks = append(report.Checks, *check)
	}
	report.Checks = append(report.Checks, doctorZshHookChecks(runtime.GOOS)...)
	report.Checks = append(report.Checks, evaluatorDoctorChecks(cfg)...)
	nativePaths, err := contextCollector().DetectAllNativeInstructionPaths(workspace.WorkspaceRoot)
	if err != nil {
		return DoctorReport{}, err
	}
	if len(nativePaths) == 0 {
		report.Checks = append(report.Checks, DoctorCheck{Name: "native instructions", OK: true, Detail: "no provider-native instruction files detected at workspace root"})
	} else {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:    "native instructions",
			OK:      true,
			Warning: true,
			Detail:  strings.Join(nativePaths, ", "),
		})
	}
	return report, nil
}

func doctorORXPathCheck(goos string) *DoctorCheck {
	if goos != "darwin" {
		return nil
	}
	check := DoctorCheck{Name: "orxtr path", OK: true}
	currentExe, err := osExecutable()
	if err != nil {
		check.Warning = true
		check.Detail = "could not resolve the current orxtr executable path"
		return &check
	}
	currentExe, err = RealPath(currentExe)
	if err != nil {
		check.Warning = true
		check.Detail = "could not resolve the current orxtr executable path"
		return &check
	}
	pathExe, err := execLookPath("orxtr")
	if err != nil {
		check.Warning = true
		check.Detail = fmt.Sprintf("current executable is %s, but `orxtr` is not on PATH", currentExe)
		return &check
	}
	pathExe, err = RealPath(pathExe)
	if err != nil {
		check.Warning = true
		check.Detail = fmt.Sprintf("current executable is %s, but the PATH entry for `orxtr` could not be resolved", currentExe)
		return &check
	}
	if currentExe != pathExe {
		check.Warning = true
		check.Detail = fmt.Sprintf("current executable is %s, but PATH resolves `orxtr` to %s", currentExe, pathExe)
		return &check
	}
	check.Detail = fmt.Sprintf("PATH resolves `orxtr` to %s", pathExe)
	return &check
}

func doctorZshHookChecks(goos string) []DoctorCheck {
	if goos != "darwin" {
		return nil
	}
	stateRoot, err := StateRoot()
	if err != nil {
		return []DoctorCheck{doctorHookWarningCheck("zsh hook", "could not resolve orxtr state root to inspect hook installation")}
	}
	scriptPath := hookpkg.ZshHookScriptPath(stateRoot)
	if !FileExists(scriptPath) {
		return []DoctorCheck{doctorHookWarningCheck("zsh hook", "not installed; run `orxtr hook install zsh` after placing the binary in its final location")}
	}

	hookCheck := DoctorCheck{
		Name:   "zsh hook",
		OK:     true,
		Detail: fmt.Sprintf("installed at %s", scriptPath),
	}
	scriptData, err := osReadFile(scriptPath)
	if err != nil {
		hookCheck.Warning = true
		hookCheck.Detail = fmt.Sprintf("hook script exists at %s, but it could not be read", scriptPath)
		return []DoctorCheck{hookCheck}
	}
	bakedExe, ok := hookpkg.ParseRenderedZshHookBinary(string(scriptData))
	if !ok {
		hookCheck.Warning = true
		hookCheck.Detail = fmt.Sprintf("hook script exists at %s, but the baked orxtr executable path could not be parsed", scriptPath)
		return []DoctorCheck{hookCheck}
	}
	if !FileExists(bakedExe) {
		hookCheck.Warning = true
		hookCheck.Detail = fmt.Sprintf("hook script exists at %s, but the baked orxtr executable path %s no longer exists", scriptPath, bakedExe)
	} else if currentExe, err := doctorCurrentExecutablePath(); err == nil {
		if bakedResolved, err := RealPath(bakedExe); err == nil {
			bakedExe = bakedResolved
		}
		if bakedExe != currentExe {
			hookCheck.Warning = true
			hookCheck.Detail = fmt.Sprintf("hook script exists at %s, but it points to %s while the current executable is %s", scriptPath, bakedExe, currentExe)
		} else {
			hookCheck.Detail = fmt.Sprintf("installed at %s; current script points to %s", scriptPath, bakedExe)
		}
	} else {
		hookCheck.Warning = true
		hookCheck.Detail = fmt.Sprintf("hook script exists at %s and points to %s, but the current executable path could not be resolved", scriptPath, bakedExe)
	}

	shellConfigCheck := doctorZshHookShellConfigCheck(scriptPath)
	return []DoctorCheck{hookCheck, shellConfigCheck}
}

func doctorZshHookShellConfigCheck(scriptPath string) DoctorCheck {
	check := DoctorCheck{Name: "zsh hook shell config", OK: true}
	home, err := osUserHomeDir()
	if err != nil {
		check.Warning = true
		check.Detail = "hook script exists, but the user home directory could not be resolved"
		return check
	}
	zshrc := filepath.Join(home, ".zshrc")
	if !FileExists(zshrc) {
		check.Warning = true
		check.Detail = fmt.Sprintf("hook script exists at %s, but %s does not exist", scriptPath, zshrc)
		return check
	}
	data, err := osReadFile(zshrc)
	if err != nil {
		check.Warning = true
		check.Detail = fmt.Sprintf("hook script exists at %s, but %s could not be read", scriptPath, zshrc)
		return check
	}
	sourceLine := hookpkg.ZshHookSourceLine(scriptPath)
	if !strings.Contains(string(data), sourceLine) {
		check.Warning = true
		check.Detail = fmt.Sprintf("%s does not source %s", zshrc, scriptPath)
		return check
	}
	check.Detail = fmt.Sprintf("%s sources %s", zshrc, scriptPath)
	return check
}

func doctorCurrentExecutablePath() (string, error) {
	exe, err := osExecutable()
	if err != nil {
		return "", err
	}
	return RealPath(exe)
}

func doctorHookWarningCheck(name, detail string) DoctorCheck {
	return DoctorCheck{Name: name, OK: true, Warning: true, Detail: detail}
}

func evaluatorDoctorChecks(cfg Config) []DoctorCheck {
	provider := strings.TrimSpace(cfg.Evaluator.Provider)
	if provider == "" {
		provider = ProviderCodex
	}
	switch provider {
	case ProviderCodex, ProviderClaude:
	default:
		return []DoctorCheck{{
			Name:    "evaluator provider",
			OK:      true,
			Warning: true,
			Detail:  "unsupported evaluator provider " + provider,
			Code:    CodeConfigInvalid,
		}}
	}
	detail := "enabled via " + provider + " provider login"
	if model := strings.TrimSpace(cfg.Evaluator.Model); model != "" {
		detail += " (model override: " + model + ")"
	}
	return []DoctorCheck{{
		Name:   "evaluator provider",
		OK:     true,
		Detail: detail,
	}}
}

func (a *App) providerDoctorChecks(ctx context.Context, cfg Config, providerName string, deep bool) []DoctorCheck {
	command := provider.Command(cfg, providerName)
	binaryName := providerName + " binary"
	providerCheckName := providerName + " provider"
	preflightCheckName := providerName + " preflight"
	checks := make([]DoctorCheck, 0, 3)
	if command == "" {
		checks = append(checks, DoctorCheck{Name: binaryName, OK: false, Detail: "provider command is not configured", Code: CodeConfigInvalid})
		return checks
	}
	if _, err := execLookPath(command); err != nil {
		check := DoctorCheck{
			Name:   binaryName,
			OK:     false,
			Detail: providerName + " command is not available",
			Code:   CodeProviderNotFound,
		}
		if providerName != cfg.DefaultProvider {
			check.OK = true
			check.Warning = true
		}
		checks = append(checks, check)
		return checks
	}
	checks = append(checks, DoctorCheck{Name: binaryName, OK: true, Detail: command + " found"})
	provider, err := a.providerFor(cfg, providerName)
	if err != nil {
		checks = append(checks, DoctorCheck{Name: providerCheckName, OK: false, Detail: err.Error(), Code: ErrorCode(err)})
		return checks
	}
	var capsErr error
	if doctorDetect, ok := provider.(DoctorDetectCapable); ok {
		_, capsErr = doctorDetect.DoctorDetect(ctx)
	} else {
		_, capsErr = provider.Detect(ctx)
	}
	if capsErr != nil {
		check := DoctorCheck{Name: providerCheckName, OK: false, Detail: capsErr.Error(), Code: ErrorCode(capsErr)}
		if providerName != cfg.DefaultProvider {
			check.OK = true
			check.Warning = true
		}
		checks = append(checks, check)
		return checks
	}
	checks = append(checks, DoctorCheck{Name: providerCheckName, OK: true, Detail: "required " + providerName + " capabilities are available"})
	for _, warning := range doctorCapabilityWarnings(cfg, providerName) {
		checks = append(checks, DoctorCheck{Name: providerName + " permissions", OK: true, Warning: true, Detail: warning})
	}
	if deep {
		spec := providerapi.PreflightSpec{
			Mode:                 schema.ModeMutate,
			EffectivePermissions: permx.EvaluateProviderPermissions(providerName, cfg, schema.ModeMutate).EffectivePermissions,
		}
		if preflight, ok := provider.(providerapi.PreflightWithSpecCapable); ok {
			if err := preflight.PreflightWithSpec(ctx, spec); err != nil {
				check := DoctorCheck{Name: preflightCheckName, OK: false, Detail: err.Error(), Code: ErrorCode(err)}
				if providerapi.IsPreflightWarning(err) || providerName != cfg.DefaultProvider {
					check.OK = true
					check.Warning = true
				}
				checks = append(checks, check)
			} else {
				checks = append(checks, DoctorCheck{Name: preflightCheckName, OK: true, Detail: "deep execution preflight passed"})
			}
		} else if preflight, ok := provider.(PreflightCapable); ok {
			if err := preflight.Preflight(ctx); err != nil {
				check := DoctorCheck{Name: preflightCheckName, OK: false, Detail: err.Error(), Code: ErrorCode(err)}
				if providerapi.IsPreflightWarning(err) || providerName != cfg.DefaultProvider {
					check.OK = true
					check.Warning = true
				}
				checks = append(checks, check)
			} else {
				checks = append(checks, DoctorCheck{Name: preflightCheckName, OK: true, Detail: "deep execution preflight passed"})
			}
		}
	}
	return checks
}

func doctorCapabilityWarnings(cfg Config, providerName string) []string {
	eval := permx.EvaluateProviderPermissions(providerName, cfg, schema.ModeMutate)
	check := eval.Check(schema.DefaultPermissionCapabilitiesForMode(schema.ModeMutate))
	switch check.Status {
	case schema.PermissionCheckUnknown:
		return []string{fmt.Sprintf("provider %q mutate effective capabilities are unverifiable in non-interactive mode; mutate phases may fail at runtime", providerName)}
	case schema.PermissionCheckUnsupported:
		return []string{fmt.Sprintf("provider %q does not support all default mutate capabilities; mutate phases may need explicit provider-specific overrides", providerName)}
	default:
		return nil
	}
}

func doctorExitCode(report DoctorReport) int {
	for _, check := range report.Checks {
		if !check.OK && !check.Warning && doctorFailureIsFatal(check.Code) {
			return 40
		}
	}
	return 0
}

func doctorFailureIsFatal(code string) bool {
	switch code {
	case CodeProviderNotFound, CodeProviderAuthRequired, CodeProviderUnsupported, CodeConfigInvalid, CodeInternal:
		return true
	default:
		return false
	}
}
