package orxtr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
)

func TestRenderedDefaultWorkspaceConfigs(t *testing.T) {
	configText := string(RenderDefaultWorkspaceConfig())
	if !strings.Contains(configText, `default_provider = "codex"`) {
		t.Fatalf("workspace config missing default_provider: %s", configText)
	}
	if !strings.Contains(configText, `[providers.claude]`) {
		t.Fatalf("workspace config missing claude section: %s", configText)
	}

	localText := string(RenderDefaultWorkspaceLocalConfig())
	if strings.Contains(localText, `[providers.codex]`) || strings.Contains(localText, `verbose_provider_stderr = false`) {
		t.Fatalf("workspace local config unexpected: %s", localText)
	}
	if !strings.Contains(localText, "This layer is optional") {
		t.Fatalf("workspace local config should explain optional layer: %s", localText)
	}
}

func TestIsMissingCommand(t *testing.T) {
	_, err := os.ReadFile(filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("ReadFile() unexpectedly succeeded")
	}
	if !IsMissingCommand(err) {
		t.Fatalf("IsMissingCommand(%v) = false, want true", err)
	}
	if IsMissingCommand(errors.New("plain")) {
		t.Fatal("IsMissingCommand(plain error) = true, want false")
	}
}

func TestFilteredProviderEnv(t *testing.T) {
	env := providerapi.FilteredEnv([]string{
		"PATH=/bin",
		"ORXTR_SECRET=value",
		"HOME=/tmp/home",
	})
	got := strings.Join(env, "\n")
	if strings.Contains(got, "ORXTR_SECRET") {
		t.Fatalf("filteredProviderEnv() = %v, want ORXTR_ entries removed", env)
	}
	if !strings.Contains(got, "PATH=/bin") || !strings.Contains(got, "HOME=/tmp/home") {
		t.Fatalf("filteredProviderEnv() dropped non-orxtr entries: %v", env)
	}
}

func TestResolveContinueAutoContinue(t *testing.T) {
	run := &RunRecord{AutoContinue: true, AutoContinueLimit: 4}

	enabled, limit, err := resolveContinueAutoContinue(run, nil, 0)
	if err != nil {
		t.Fatalf("resolveContinueAutoContinue() error = %v", err)
	}
	if !enabled || limit != 4 {
		t.Fatalf("resolveContinueAutoContinue() = %v/%d, want true/4", enabled, limit)
	}

	requested := false
	enabled, limit, err = resolveContinueAutoContinue(run, &requested, 0)
	if err != nil {
		t.Fatalf("resolveContinueAutoContinue(disable) error = %v", err)
	}
	if enabled || limit != 0 {
		t.Fatalf("resolveContinueAutoContinue(disable) = %v/%d, want false/0", enabled, limit)
	}

	requested = true
	enabled, limit, err = resolveContinueAutoContinue(nil, &requested, 0)
	if err != nil {
		t.Fatalf("resolveContinueAutoContinue(default limit) error = %v", err)
	}
	if !enabled || limit != defaultAutoContinueLimit {
		t.Fatalf("resolveContinueAutoContinue(default limit) = %v/%d, want true/%d", enabled, limit, defaultAutoContinueLimit)
	}

	if _, _, err := resolveContinueAutoContinue(nil, nil, -1); err == nil {
		t.Fatal("resolveContinueAutoContinue() returned nil error for negative limit")
	}
}

func TestSummaryStatusAndExitCodeForRun(t *testing.T) {
	statusCases := []struct {
		name string
		run  *RunRecord
		want string
	}{
		{name: "nil", run: nil, want: "unknown"},
		{name: "active", run: &RunRecord{RuntimeState: RuntimeRunning, TaskState: TaskInProgress}, want: "ongoing"},
		{name: "done", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskDone}, want: "done"},
		{name: "needs follow up", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskRetryable}, want: "needs_follow_up"},
		{name: "partial output", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskPartial}, want: "needs_follow_up"},
		{name: "fallback", run: &RunRecord{RuntimeState: RuntimeFailed, TaskState: TaskDone}, want: RuntimeFailed},
	}
	for _, tt := range statusCases {
		t.Run("status/"+tt.name, func(t *testing.T) {
			if got := SummaryStatus(tt.run); got != tt.want {
				t.Fatalf("SummaryStatus() = %q, want %q", got, tt.want)
			}
		})
	}

	exitCases := []struct {
		name string
		run  *RunRecord
		want int
	}{
		{name: "done", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskDone}, want: 0},
		{name: "needs input", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskNeedsInput}, want: 20},
		{name: "blocked", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskBlocked}, want: 21},
		{name: "retryable", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskRetryable}, want: 22},
		{name: "partial output", run: &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskPartial}, want: 23},
		{name: "failed", run: &RunRecord{RuntimeState: RuntimeFailed, TaskState: TaskRetryable}, want: 30},
		{name: "default", run: &RunRecord{RuntimeState: RuntimeQueued, TaskState: TaskInProgress}, want: 40},
	}
	for _, tt := range exitCases {
		t.Run("exit/"+tt.name, func(t *testing.T) {
			if got := ExitCodeForRun(tt.run); got != tt.want {
				t.Fatalf("ExitCodeForRun() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRunEventErrorf(t *testing.T) {
	err := RunEventErrorf("failed %s", "event")
	if err == nil {
		t.Fatal("RunEventErrorf() returned nil")
	}
	if ErrorCode(err) != CodeInternal {
		t.Fatalf("ErrorCode() = %q, want %q", ErrorCode(err), CodeInternal)
	}
	if !strings.Contains(err.Error(), "failed event") {
		t.Fatalf("err.Error() = %q, want formatted message", err.Error())
	}
}

func TestValidateConfigRejectsInvalidFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "default provider", mutate: func(cfg *Config) { cfg.DefaultProvider = "bogus" }},
		{name: "context mode", mutate: func(cfg *Config) { cfg.ContextMode = "bogus" }},
		{name: "native instructions", mutate: func(cfg *Config) { cfg.AllowNativeProjectInstructions = "bogus" }},
		{name: "timeouts", mutate: func(cfg *Config) { cfg.StallTimeoutSeconds = 0 }},
		{name: "max git paths", mutate: func(cfg *Config) { cfg.Context.MaxGitPaths = 0 }},
		{name: "codex command", mutate: func(cfg *Config) { cfg.Providers.Codex.Command = "" }},
		{name: "codex approval", mutate: func(cfg *Config) { cfg.Providers.Codex.Approval = "ask" }},
		{name: "codex sandbox", mutate: func(cfg *Config) { cfg.Providers.Codex.SandboxInspect = "" }},
		{name: "claude command", mutate: func(cfg *Config) { cfg.Providers.Claude.Command = "" }},
		{name: "claude inspect permission", mutate: func(cfg *Config) { cfg.Providers.Claude.PermissionInspect = "bogus" }},
		{name: "claude mutate permission", mutate: func(cfg *Config) { cfg.Providers.Claude.PermissionMutate = "bogus" }},
		{name: "claude allowed tools", mutate: func(cfg *Config) { cfg.Providers.Claude.AllowedToolsInspect = nil }},
		{name: "notify level", mutate: func(cfg *Config) { cfg.UI.NotifyLevel = "bogus" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tt.mutate(&cfg)
			if err := validateConfig(cfg); ErrorCode(err) != CodeConfigInvalid {
				t.Fatalf("validateConfig() error code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
			}
		})
	}
	if err := validateConfig(DefaultConfig()); err != nil {
		t.Fatalf("validateConfig(DefaultConfig()) = %v, want nil", err)
	}
}
