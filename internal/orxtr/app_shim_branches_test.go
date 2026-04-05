package orxtr

import (
	"context"
	"errors"
	"io"
	"testing"
)

func TestAppShimmedBranchCoverage(t *testing.T) {
	t.Run("provider doctor checks warning and git missing", func(t *testing.T) {
		orig := execLookPath
		defer func() { execLookPath = orig }()
		execLookPath = func(file string) (string, error) {
			return "", errors.New("missing")
		}

		app := NewApp(io.Discard, io.Discard)
		cfg := DefaultConfig()
		cfg.DefaultProvider = ProviderCodex

		claudeChecks := app.providerDoctorChecks(context.Background(), cfg, ProviderClaude, false)
		if len(claudeChecks) != 1 || !claudeChecks[0].Warning || !claudeChecks[0].OK {
			t.Fatalf("claude checks = %+v, want warning-only missing binary", claudeChecks)
		}

		codexChecks := app.providerDoctorChecks(context.Background(), cfg, ProviderCodex, false)
		if len(codexChecks) != 1 || codexChecks[0].OK || codexChecks[0].Warning {
			t.Fatalf("codex checks = %+v, want fatal missing binary", codexChecks)
		}

		report, err := app.buildDoctorReport(context.Background(), false)
		if err != nil {
			t.Fatalf("buildDoctorReport(): %v", err)
		}
		foundGitFailure := false
		for _, check := range report.Checks {
			if check.Name == "git binary" && !check.OK && check.Code == CodeGitRequired {
				foundGitFailure = true
			}
		}
		if !foundGitFailure {
			t.Fatalf("doctor report missing git failure: %+v", report.Checks)
		}
	})
}
