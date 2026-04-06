package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	missionrun "github.com/mssoftjp/orxtr/internal/missionrun"
	phasepkg "github.com/mssoftjp/orxtr/internal/phase"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRunMissionValidateJSON(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "test@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "README.md"), []byte("test\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, workspaceRoot, "add", "README.md")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "init")
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"
tasks = ["plan", "review"]
done_criteria = ["documented"]

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "review"
prompt = "Review {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["review.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d", code)
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if !report.Phased || report.Phases != 2 || report.MissionHash == "" {
		t.Fatalf("report = %+v", report)
	}
	resolvedWorkspaceRoot, err := RealPath(workspaceRoot)
	if err != nil {
		t.Fatalf("RealPath(workspaceRoot): %v", err)
	}
	if report.WorkspaceRoot != resolvedWorkspaceRoot {
		t.Fatalf("report.WorkspaceRoot = %q, want %q", report.WorkspaceRoot, resolvedWorkspaceRoot)
	}
	if len(report.Providers) != 1 || report.Providers[0] != "codex" {
		t.Fatalf("report.Providers = %+v", report.Providers)
	}
	if len(report.PhaseBudgets) != 2 {
		t.Fatalf("len(report.PhaseBudgets) = %d, want 2", len(report.PhaseBudgets))
	}
	if got := report.PhaseGateTypes[schema.PhaseGateAuto]; got != 2 {
		t.Fatalf("report.PhaseGateTypes = %+v", report.PhaseGateTypes)
	}
	if report.PhaseBudgets[0].CompiledBytes == 0 {
		t.Fatalf("report.PhaseBudgets[0] = %+v", report.PhaseBudgets[0])
	}
	if report.PhaseBudgets[1].MaxCompiledBytes < report.PhaseBudgets[1].CompiledBytes {
		t.Fatalf("report.PhaseBudgets[1] = %+v", report.PhaseBudgets[1])
	}
	if len(report.PhaseBudgets[1].Warnings) == 0 {
		t.Fatalf("report.PhaseBudgets[1].Warnings = %+v, want at least one warning", report.PhaseBudgets[1].Warnings)
	}
}

func TestRunMissionValidateWarnsOnRestrictedClaudeMutateTools(t *testing.T) {
	cfg := DefaultConfig()
	if warnings := missionValidationClaudeMutateWarnings(cfg, ProviderClaude, ModeMutate); len(warnings) != 0 {
		t.Fatalf("default warnings = %#v, want none", warnings)
	}

	cfg.Providers.Claude.PermissionMutate = "dontAsk"
	cfg.Providers.Claude.AllowedToolsMutate = []string{"Read", "Grep", "Glob"}
	warnings := missionValidationClaudeMutateWarnings(cfg, ProviderClaude, ModeMutate)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "missing Edit, Write, Bash") {
		t.Fatalf("warnings = %#v", warnings)
	}
}

func TestRunMissionValidateReportsMissionDefaults(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[mission_defaults]
max_auto_continue = 4
token_budget_total = 120000

[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate --json) code = %d, stderr=%q", code, stderr.String())
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if report.MissionAutoContinue != 4 || report.MissionAutoContinueSource != missionpkg.MissionSettingSourceConfig {
		t.Fatalf("report auto-continue = %+v", report)
	}
	if report.MissionTokenBudgetTotal != 120000 || report.MissionTokenBudgetSource != missionpkg.MissionSettingSourceConfig {
		t.Fatalf("report token budget = %+v", report)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	for _, needle := range []string{
		"mission auto-continue: 4 (config mission default)",
		"mission token budget: 120000 (config mission default)",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("mission validate output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunMissionValidateRejectsNonPhasedMission(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Legacy mission"
tasks = ["one"]
done_criteria = ["done"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 40 {
		t.Fatalf("Run(mission validate legacy) code = %d, stderr=%q", code, stderr.String())
	}
	if text := stderr.String(); !strings.Contains(text, "mission does not define [[phases]]") || !strings.Contains(text, "single-phase mission") {
		t.Fatalf("stderr = %q", text)
	}
}

func TestRunMissionValidateShowsExplicitZeroMissionOverrides(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[mission_defaults]
max_auto_continue = 4
token_budget_total = 120000

[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"
max_auto_continue = 0
token_budget_total = 0

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate --json) code = %d, stderr=%q", code, stderr.String())
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if !report.MissionAutoContinueConfigured || report.MissionAutoContinue != 0 || report.MissionAutoContinueSource != missionpkg.MissionSettingSourceMissionTOML {
		t.Fatalf("report auto-continue = %+v", report)
	}
	if !report.MissionTokenBudgetConfigured || report.MissionTokenBudgetTotal != 0 || report.MissionTokenBudgetSource != missionpkg.MissionSettingSourceMissionTOML {
		t.Fatalf("report token budget = %+v", report)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	for _, needle := range []string{
		"mission auto-continue: 0 (mission TOML)",
		"mission token budget: 0 (mission TOML)",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("mission validate output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunMissionValidateJSONIncludesVerificationInventory(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"

[[phases]]
name = "check"
prompt = "Check"
provider = "codex"
mode = "inspect"
gate = "human_approval"
outputs = ["check.md"]

[[verification_gates]]
name = "unit"
command = "go test ./..."
failure_action = "retry"
class = "deterministic"

[[verification_gates]]
name = "cross-provider"
command = "echo ok"
failure_action = "ignore"
class = "environment"
precondition = "provider_auth:claude"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d", code)
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if got := report.VerificationGateClasses[schema.VerificationGateClassDeterministic]; got != 1 {
		t.Fatalf("report.VerificationGateClasses = %+v", report.VerificationGateClasses)
	}
	if got := report.VerificationGateClasses[schema.VerificationGateClassEnvironment]; got != 1 {
		t.Fatalf("report.VerificationGateClasses = %+v", report.VerificationGateClasses)
	}
	if len(report.VerificationGatePreconditions) != 1 {
		t.Fatalf("report.VerificationGatePreconditions = %+v", report.VerificationGatePreconditions)
	}
	if report.VerificationGatePreconditions[0].Name != "cross-provider" || report.VerificationGatePreconditions[0].Precondition != "provider_auth:claude" {
		t.Fatalf("report.VerificationGatePreconditions = %+v", report.VerificationGatePreconditions)
	}
	if got := report.PhaseGateTypes[schema.PhaseGateHumanApproval]; got != 1 {
		t.Fatalf("report.PhaseGateTypes = %+v", report.PhaseGateTypes)
	}
}

func TestRunMissionValidateRejectsRemovedDeterministicAutoResponsePolicySyntax(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"
auto_response_policy = ["Should I keep the existing API? => Yes, keep it."]

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code == 0 {
		t.Fatal("Run(mission validate) should fail for removed deterministic auto_response_policy syntax")
	}
	if !strings.Contains(stderr.String(), "auto_response_policy[0]") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "auto_response_answers") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunMissionValidateJSONIncludesInsufficientRoutingPolicy(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "check"
prompt = "Check {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["check.md"]
on_insufficient = "accept_with_warning"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d", code)
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if got := report.PhaseBudgets[1].InsufficientRouting; got != "accept_with_warning" {
		t.Fatalf("report.PhaseBudgets[1].InsufficientRouting = %q", got)
	}
}

func TestRunMissionValidateJSONIncludesDiscardRoutingPolicy(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"

[[phases]]
name = "check"
prompt = "Check"
provider = "codex"
mode = "inspect"
outputs = ["check.md"]
on_insufficient = "discard"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d", code)
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if got := report.PhaseBudgets[0].InsufficientRouting; got != "discard" {
		t.Fatalf("report.PhaseBudgets[0].InsufficientRouting = %q", got)
	}
}

func TestRunMissionValidateJSONIncludesBudgetExhaustedPolicy(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"
on_budget_exhausted = "discard"

[[phases]]
name = "check"
prompt = "Check"
provider = "codex"
mode = "inspect"
outputs = ["check.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d", code)
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if got := report.PhaseBudgets[0].BudgetExhaustedPolicy; got != schema.BudgetExhaustedActionDiscard {
		t.Fatalf("report.PhaseBudgets[0].BudgetExhaustedPolicy = %q", got)
	}
}

func TestMissionStatusAndShowDisplayTokenBudget(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionRun := &MissionRun{
		MissionRunID:         "mr_budget_render",
		WorkspaceID:          "ws_budget_render",
		WorkspaceRoot:        workspaceRoot,
		MissionPath:          missionPath,
		MissionHash:          "mission-hash",
		Status:               MissionRunPausedFailure,
		CurrentPhase:         0,
		TokenBudgetTotal:     400,
		TokenBudgetRemaining: 0,
		TokenBudgetStatus:    schema.TokenBudgetStatusExhausted,
		TokenBudgetReason:    "budget_exhausted_mission",
		InputTokens:          250,
		OutputTokens:         160,
		TotalTokens:          410,
		TokenUsageReliable:   true,
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:               schema.EvaluatorHealthDegraded,
			ConsecutiveFallbacks: 3,
			LastFallbackReason:   "low_confidence_gate_triage:0.20",
		},
		CreatedAt: nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt: nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal:             "Enforce the mission budget",
		TokenBudgetTotal: 400,
		Phases: []Phase{{
			Name:   "implement",
			Prompt: "Implement",
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d, stderr=%q", code, stderr.String())
	}
	statusText := stdout.String()
	for _, needle := range []string{
		"Tokens: in=250 out=160 total=410",
		"Token budget: 400 limit · 0 remaining (budget exhausted)",
		"Evaluator health: degraded fallback_streak=3 (low_confidence_gate_triage:0.20)",
		"Action: evaluator health is degraded (low_confidence_gate_triage:0.20); inspect `orxtr mission show` before trusting further auto-advance",
	} {
		if !strings.Contains(statusText, needle) {
			t.Fatalf("mission status output missing %q:\n%s", needle, statusText)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionStatus(context.Background(), []string{"--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus(--json) code = %d, stderr=%q", code, stderr.String())
	}
	var statusPayload missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &statusPayload); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if statusPayload.EvaluatorHealth == nil || statusPayload.EvaluatorHealth.Status != schema.EvaluatorHealthDegraded {
		t.Fatalf("statusPayload.EvaluatorHealth = %+v", statusPayload.EvaluatorHealth)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionShow(context.Background(), []string{missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow() code = %d, stderr=%q", code, stderr.String())
	}
	showText := stdout.String()
	for _, needle := range []string{
		"Tokens: in=250 out=160 total=410",
		"Token budget: 400 limit · 0 remaining (budget exhausted)",
		"Evaluator health: degraded fallback_streak=3 (low_confidence_gate_triage:0.20)",
		"Action: evaluator health is degraded (low_confidence_gate_triage:0.20); inspect `orxtr mission show` before trusting further auto-advance",
	} {
		if !strings.Contains(showText, needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, showText)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionShow(context.Background(), []string{"--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow(--json) code = %d, stderr=%q", code, stderr.String())
	}
	var showReport missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &showReport); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if showReport.ReportRun == nil || showReport.ReportRun.EvaluatorHealth == nil || showReport.ReportRun.EvaluatorHealth.Status != schema.EvaluatorHealthDegraded {
		t.Fatalf("showReport.ReportRun = %+v", showReport.ReportRun)
	}
}

func TestMissionStatusAndShowDisplayQuota(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionRun := &MissionRun{
		MissionRunID:          "mr_quota_render",
		WorkspaceID:           "ws_quota_render",
		WorkspaceRoot:         workspaceRoot,
		MissionPath:           filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:           "mission-hash",
		Status:                MissionRunPausedQuota,
		CurrentPhase:          1,
		QuotaStatus:           schema.QuotaStatusThresholdReached,
		QuotaReason:           "session quota threshold reached for provider codex: 18% remaining <= 20%",
		QuotaAction:           schema.QuotaThresholdActionPauseAtBoundary,
		QuotaProvider:         schema.ProviderCodex,
		QuotaWindow:           schema.QuotaWindowSession,
		QuotaRemainingPercent: 18,
		QuotaThresholdPercent: 20,
		QuotaSnapshots: []QuotaSnapshot{
			{Provider: schema.ProviderCodex, Window: schema.QuotaWindowSession, RemainingPercent: 18, ResetsAt: "2026-04-01T00:00:00Z", Reliable: true},
			{Provider: schema.ProviderCodex, Window: schema.QuotaWindowWeekly, RemainingPercent: 62, ResetsAt: "2026-04-07T00:00:00Z", Reliable: true},
		},
		CreatedAt: nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt: nowRFC3339(time.Now()),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusCompleted},
			{Name: "implement", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal: "Render quota status",
		Quota: &QuotaPolicy{
			Enabled: true,
			Defaults: QuotaDefaults{
				OnThreshold: schema.QuotaThresholdActionPauseAtBoundary,
			},
			Windows: QuotaWindows{
				Session: QuotaWindow{Enabled: true, ThresholdPercent: 20},
				Weekly:  QuotaWindow{Enabled: true, ThresholdPercent: 10},
			},
		},
		Phases: []Phase{
			{Name: "plan", Prompt: "Plan"},
			{Name: "implement", Prompt: "Implement"},
		},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d", code)
	}
	statusText := stdout.String()
	for _, needle := range []string{
		"Quota: codex session=18% reset=2026-04-01T00:00:00Z weekly=62% reset=2026-04-07T00:00:00Z threshold_reached action=pause_at_boundary",
		"Action: session quota threshold reached for provider codex: 18% remaining <= 20%. Wait for quota to recover, then use `orxtr mission continue` to resume, or `orxtr mission abort` to stop",
	} {
		if !strings.Contains(statusText, needle) {
			t.Fatalf("mission status output missing %q:\n%s", needle, statusText)
		}
	}

	stdout.Reset()
	if code := app.runMissionShow(context.Background(), []string{missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow() code = %d", code)
	}
	showText := stdout.String()
	if !strings.Contains(showText, "Quota: codex session=18% reset=2026-04-01T00:00:00Z weekly=62% reset=2026-04-07T00:00:00Z threshold_reached action=pause_at_boundary") {
		t.Fatalf("mission show output missing quota line:\n%s", showText)
	}
}

func TestMissionStatusAndShowDisplayAutoContinueDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionRun := &MissionRun{
		MissionRunID:  "mr_auto_continue_render",
		WorkspaceID:   "ws_auto_continue_render",
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
		MissionHash:   "mission-hash",
		Status:        MissionRunRunning,
		CurrentPhase:  0,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now()),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusRunning},
			{Name: "implement", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal:            "Render mission auto-continue defaults",
		MaxAutoContinue: 3,
		Phases: []Phase{
			{Name: "plan", Prompt: "Plan"},
			{Name: "implement", Prompt: "Implement", MaxAutoContinue: 5},
		},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d, stderr=%q", code, stderr.String())
	}
	statusText := stdout.String()
	for _, needle := range []string{
		"Auto-continue: 3 provider continuation attempts by default",
		"Auto-continue: provider continuation limit=3 (mission default)",
		"Auto-continue: provider continuation limit=5 (phase override)",
	} {
		if !strings.Contains(statusText, needle) {
			t.Fatalf("mission status output missing %q:\n%s", needle, statusText)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionStatus(context.Background(), []string{"--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus(--json) code = %d, stderr=%q", code, stderr.String())
	}
	var payload missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if payload.MissionAutoContinue != 3 {
		t.Fatalf("payload.MissionAutoContinue = %d, want 3", payload.MissionAutoContinue)
	}
	if len(payload.PhaseAutoContinue) != 2 {
		t.Fatalf("payload.PhaseAutoContinue = %+v", payload.PhaseAutoContinue)
	}
	if payload.PhaseAutoContinue[0].Limit != 3 || payload.PhaseAutoContinue[0].Source != "mission default" {
		t.Fatalf("payload.PhaseAutoContinue[0] = %+v", payload.PhaseAutoContinue[0])
	}
	if payload.PhaseAutoContinue[1].Limit != 5 || payload.PhaseAutoContinue[1].Source != "phase override" {
		t.Fatalf("payload.PhaseAutoContinue[1] = %+v", payload.PhaseAutoContinue[1])
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionShow(context.Background(), []string{missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow() code = %d, stderr=%q", code, stderr.String())
	}
	showText := stdout.String()
	for _, needle := range []string{
		"Auto-continue: 3 provider continuation attempts by default",
		"Auto-continue: provider continuation limit=3 (mission default)",
		"Auto-continue: provider continuation limit=5 (phase override)",
	} {
		if !strings.Contains(showText, needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, showText)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionShow(context.Background(), []string{"--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow(--json) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if report.Mission == nil || report.Mission.MaxAutoContinue != 3 {
		t.Fatalf("report.Mission = %+v", report.Mission)
	}
	if len(report.Phases) != 2 {
		t.Fatalf("report.Phases = %+v", report.Phases)
	}
	if !report.Phases[0].AutoContinue || report.Phases[0].AutoContinueLimit != 3 || report.Phases[0].AutoContinueSource != "mission default" {
		t.Fatalf("report.Phases[0] = %+v", report.Phases[0])
	}
	if !report.Phases[1].AutoContinue || report.Phases[1].AutoContinueLimit != 5 || report.Phases[1].AutoContinueSource != "phase override" {
		t.Fatalf("report.Phases[1] = %+v", report.Phases[1])
	}
}

func TestMissionStatusAndShowDisplayPendingAndPhaseTokenBudget(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionRun := &MissionRun{
		MissionRunID:         "mr_budget_pending",
		WorkspaceID:          "ws_budget_pending",
		WorkspaceRoot:        workspaceRoot,
		MissionPath:          missionPath,
		MissionHash:          "mission-hash",
		Status:               MissionRunRunning,
		CurrentPhase:         0,
		TokenBudgetTotal:     400,
		TokenBudgetRemaining: 400,
		TokenBudgetStatus:    schema.TokenBudgetStatusPendingUsage,
		TokenBudgetReason:    "budget_pending_usage_mission",
		CreatedAt:            nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:            nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:                 "implement",
			Status:               PhaseStatusRunning,
			TokenBudgetTotal:     100,
			TokenBudgetRemaining: 30,
			TokenBudgetStatus:    schema.TokenBudgetStatusWithin,
			InputTokens:          50,
			OutputTokens:         20,
			TotalTokens:          70,
			TokenUsageReliable:   true,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal:             "Enforce the mission budget",
		TokenBudgetTotal: 400,
		Phases: []Phase{{
			Name:             "implement",
			Prompt:           "Implement",
			TokenBudgetTotal: 100,
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d, stderr=%q", code, stderr.String())
	}
	statusText := stdout.String()
	if !strings.Contains(statusText, "Token budget: 400 limit · unknown remaining (usage pending)") {
		t.Fatalf("mission status output = %s", statusText)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionShow(context.Background(), []string{missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow() code = %d, stderr=%q", code, stderr.String())
	}
	showText := stdout.String()
	for _, needle := range []string{
		"Token budget: 400 limit · unknown remaining (usage pending)",
		"Token budget: 100 limit · 30 remaining",
		"Tokens: in=50 out=20 total=70",
	} {
		if !strings.Contains(showText, needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, showText)
		}
	}
}

func TestMissionStatusAndShowUseFrozenMissionDefaultsFromSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[mission_defaults]
max_auto_continue = 9
token_budget_total = 500000
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionRun := &MissionRun{
		MissionRunID:         "mr_frozen_defaults",
		WorkspaceID:          "ws_frozen_defaults",
		WorkspaceRoot:        workspaceRoot,
		MissionPath:          missionPath,
		MissionHash:          "mission-hash",
		Status:               MissionRunRunning,
		CurrentPhase:         0,
		TokenBudgetTotal:     120000,
		TokenBudgetRemaining: 120000,
		TokenBudgetStatus:    schema.TokenBudgetStatusPendingUsage,
		TokenBudgetReason:    "budget_pending_usage_mission",
		CreatedAt:            nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:            nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:   "plan",
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal:             "Use frozen defaults",
		MaxAutoContinue:  4,
		TokenBudgetTotal: 120000,
		EffectiveSources: &schema.MissionEffectiveSources{
			MaxAutoContinue:  missionpkg.MissionSettingSourceConfig,
			TokenBudgetTotal: missionpkg.MissionSettingSourceConfig,
		},
		Phases: []Phase{{
			Name:   "plan",
			Prompt: "Plan",
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d, stderr=%q", code, stderr.String())
	}
	statusText := stdout.String()
	for _, needle := range []string{
		"Auto-continue: 4 provider continuation attempts by default (config mission default)",
		"Mission budget: limit=120000 (config mission default)",
	} {
		if !strings.Contains(statusText, needle) {
			t.Fatalf("mission status output missing %q:\n%s", needle, statusText)
		}
	}
	if strings.Contains(statusText, "500000") || strings.Contains(statusText, "limit=9") {
		t.Fatalf("mission status should not re-resolve current config:\n%s", statusText)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionStatus(context.Background(), []string{"--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus(--json) code = %d, stderr=%q", code, stderr.String())
	}
	var payload missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if payload.MissionAutoContinue != 4 || payload.MissionAutoContinueSource != missionpkg.MissionSettingSourceConfig {
		t.Fatalf("status payload auto-continue = %+v", payload)
	}
	if payload.MissionTokenBudgetTotal != 120000 || payload.MissionTokenBudgetSource != missionpkg.MissionSettingSourceConfig {
		t.Fatalf("status payload token budget = %+v", payload)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionShow(context.Background(), []string{missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow() code = %d, stderr=%q", code, stderr.String())
	}
	showText := stdout.String()
	for _, needle := range []string{
		"Auto-continue: 4 provider continuation attempts by default (config mission default)",
		"Mission budget: limit=120000 (config mission default)",
	} {
		if !strings.Contains(showText, needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, showText)
		}
	}
	if strings.Contains(showText, "500000") || strings.Contains(showText, "limit=9") {
		t.Fatalf("mission show should not re-resolve current config:\n%s", showText)
	}
}

func TestMissionStatusAndShowDisplayExplicitZeroMissionOverridesFromSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionRun := &MissionRun{
		MissionRunID:         "mr_zero_defaults",
		WorkspaceID:          "ws_zero_defaults",
		WorkspaceRoot:        workspaceRoot,
		MissionPath:          missionPath,
		MissionHash:          "mission-hash",
		Status:               MissionRunRunning,
		CurrentPhase:         0,
		TokenBudgetTotal:     0,
		TokenBudgetRemaining: 0,
		TokenBudgetStatus:    schema.TokenBudgetStatusPendingUsage,
		TokenBudgetReason:    "budget_pending_usage_mission",
		CreatedAt:            nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:            nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:   "plan",
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal:             "Use explicit zero mission settings",
		MaxAutoContinue:  0,
		TokenBudgetTotal: 0,
		EffectiveSources: &schema.MissionEffectiveSources{
			MaxAutoContinue:  missionpkg.MissionSettingSourceMissionTOML,
			TokenBudgetTotal: missionpkg.MissionSettingSourceMissionTOML,
		},
		Phases: []Phase{{
			Name:   "plan",
			Prompt: "Plan",
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d, stderr=%q", code, stderr.String())
	}
	statusText := stdout.String()
	for _, needle := range []string{
		"Auto-continue: 0 provider continuation attempts by default (mission TOML)",
		"Mission budget: limit=0 (mission TOML)",
	} {
		if !strings.Contains(statusText, needle) {
			t.Fatalf("mission status output missing %q:\n%s", needle, statusText)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionStatus(context.Background(), []string{"--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus(--json) code = %d, stderr=%q", code, stderr.String())
	}
	var payload missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if !payload.MissionAutoContinueConfigured || payload.MissionAutoContinue != 0 || payload.MissionAutoContinueSource != missionpkg.MissionSettingSourceMissionTOML {
		t.Fatalf("status payload auto-continue = %+v", payload)
	}
	if !payload.MissionTokenBudgetConfigured || payload.MissionTokenBudgetTotal != 0 || payload.MissionTokenBudgetSource != missionpkg.MissionSettingSourceMissionTOML {
		t.Fatalf("status payload token budget = %+v", payload)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runMissionShow(context.Background(), []string{missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionShow() code = %d, stderr=%q", code, stderr.String())
	}
	showText := stdout.String()
	for _, needle := range []string{
		"Auto-continue: 0 provider continuation attempts by default (mission TOML)",
		"Mission budget: limit=0 (mission TOML)",
	} {
		if !strings.Contains(showText, needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, showText)
		}
	}
}

func TestRunMissionShowFailsWhenStartedMissionSnapshotIsMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Fallback should not be used"
max_auto_continue = 9
token_budget_total = 999999

[[phases]]
name = "plan"
prompt = "Plan"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionRun := &MissionRun{
		MissionRunID:  "mr_missing_snapshot",
		WorkspaceID:   "ws_missing_snapshot",
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
		MissionHash:   "mission-hash",
		Status:        MissionRunRunning,
		CurrentPhase:  0,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:   "plan",
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runMissionShow(context.Background(), []string{missionRun.MissionRunID}); code == 0 {
		t.Fatalf("runMissionShow() unexpectedly succeeded, stdout=%q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "mission snapshot not found for started mission") {
		t.Fatalf("runMissionShow() stderr = %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "999999") || strings.Contains(stdout.String(), "Fallback should not be used") {
		t.Fatalf("runMissionShow() should not fall back to mission TOML:\n%s", stdout.String())
	}
}

func TestRunMissionValidateRejectsLegacyGateArtifactPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "conditional"
gate_command = "test -s .orxtr/artifacts/plan.md"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code == 0 {
		t.Fatal("Run(mission validate) should fail for legacy gate artifact path")
	}
	if out := stderr.String(); !strings.Contains(out, "references legacy .orxtr/artifacts path; use {{artifact_path:plan.md}} instead") {
		t.Fatalf("stderr = %q", out)
	}
}

func TestRunMissionInitWritesScaffoldAndValidatesIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	missionPath := filepath.Join(workspaceRoot, "feature.toml")
	if code := app.Run(context.Background(), []string{"mission", "init", missionPath}); code != 0 {
		t.Fatalf("Run(mission init) code = %d, stderr=%q", code, stderr.String())
	}
	data, err := os.ReadFile(missionPath)
	if err != nil {
		t.Fatalf("ReadFile(mission): %v", err)
	}
	loaded, _, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(mission): %v", err)
	}
	wantPhaseNames := []string{"plan", "implement", "check", "review", "fix", "integrate"}
	if len(loaded.Phases) != len(wantPhaseNames) {
		t.Fatalf("len(loaded.Phases) = %d, want %d", len(loaded.Phases), len(wantPhaseNames))
	}
	for i, want := range wantPhaseNames {
		if loaded.Phases[i].Name != want {
			t.Fatalf("loaded.Phases[%d].Name = %q, want %q", i, loaded.Phases[i].Name, want)
		}
	}
	fixPhase := loaded.Phases[len(loaded.Phases)-2]
	if !reflect.DeepEqual(fixPhase.Outputs, []string{"final.md"}) {
		t.Fatalf("fixPhase.Outputs = %v, want [final.md]", fixPhase.Outputs)
	}
	integratePhase := loaded.Phases[len(loaded.Phases)-1]
	if !reflect.DeepEqual(integratePhase.Inputs, []string{"final.md"}) {
		t.Fatalf("integratePhase.Inputs = %v, want [final.md]", integratePhase.Inputs)
	}
	if !reflect.DeepEqual(integratePhase.Outputs, []string{"integrate.md"}) {
		t.Fatalf("integratePhase.Outputs = %v, want [integrate.md]", integratePhase.Outputs)
	}
	for _, needle := range []string{
		`name = "plan"`,
		`name = "implement"`,
		`name = "check"`,
		`name = "review"`,
		`name = "fix"`,
		`name = "integrate"`,
		`max_auto_continue = 3`,
		`max_auto_continue = 4`,
		`model = "gpt-5.4"`,
		`effort = "high"`,
		`effort = "medium"`,
	} {
		if !strings.Contains(string(data), needle) {
			t.Fatalf("scaffold missing %q:\n%s", needle, data)
		}
	}
	if !strings.Contains(stdout.String(), "Mission scaffolded.") || !strings.Contains(stdout.String(), "  Phases: 6") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestApplyMissionInitPoliciesAddsQuotaGuardrail(t *testing.T) {
	content, err := missionpkg.RenderScaffold(missionpkg.ScaffoldTemplatePhased, "mission.toml", "Ship quota guardrail")
	if err != nil {
		t.Fatalf("RenderScaffold(): %v", err)
	}
	patched, err := applyMissionInitPolicies([]byte(content), true, 20, 10, schema.QuotaThresholdActionPauseAtBoundary, 0, false, "")
	if err != nil {
		t.Fatalf("applyMissionInitPolicies(): %v", err)
	}
	var loaded Mission
	if err := toml.Unmarshal(patched, &loaded); err != nil {
		t.Fatalf("toml.Unmarshal(): %v", err)
	}
	if loaded.Quota == nil || !loaded.Quota.Enabled {
		t.Fatalf("loaded.Quota = %#v", loaded.Quota)
	}
	if loaded.Quota.Windows.Session.ThresholdPercent != 20 || !loaded.Quota.Windows.Session.Enabled {
		t.Fatalf("loaded.Quota.Windows.Session = %+v", loaded.Quota.Windows.Session)
	}
	if loaded.Quota.Windows.Weekly.ThresholdPercent != 10 || !loaded.Quota.Windows.Weekly.Enabled {
		t.Fatalf("loaded.Quota.Windows.Weekly = %+v", loaded.Quota.Windows.Weekly)
	}
	if loaded.Quota.Defaults.OnThreshold != schema.QuotaThresholdActionPauseAtBoundary {
		t.Fatalf("loaded.Quota.Defaults.OnThreshold = %q", loaded.Quota.Defaults.OnThreshold)
	}
}

func TestRunMissionInitGoalUsesAIGeneratedDraftWhenAvailable(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				payload := `{"task_state":"done","summary_md":"drafted","next_action":"none","questions":[],"warnings":[],"artifacts":{"mission.toml":"goal = \"Improve operator UX\"\ntasks = [\"plan the change\", \"implement the change\"]\ndone_criteria = [\"declared outputs are present and verified\"]\n\n[[phases]]\nname = \"plan\"\nprompt = \"Plan the change\"\nmode = \"inspect\"\noutputs = [\"plan.md\"]\n\n[[phases]]\nname = \"implement\"\nprompt = \"Implement the change\"\nmode = \"mutate\"\ninputs = [\"plan.md\"]\noutputs = [\"final.md\"]\n"}}`
				if err := os.WriteFile(spec.ResultPath, []byte(payload), 0o600); err != nil {
					t.Fatalf("WriteFile(result): %v", err)
				}
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) {
				return nil, nil
			},
		}, nil
	}

	missionPath := filepath.Join(workspaceRoot, "feature.toml")
	if code := app.Run(context.Background(), []string{"mission", "init", "--goal", "Improve operator UX", missionPath}); code != 0 {
		t.Fatalf("Run(mission init goal ai) code = %d, stderr=%q", code, stderr.String())
	}
	loaded, _, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(mission): %v", err)
	}
	if len(loaded.Phases) != 2 {
		t.Fatalf("len(loaded.Phases) = %d, want 2", len(loaded.Phases))
	}
	for _, needle := range []string{
		"Mission drafted.",
		"  Source: ai_generated",
		"  Provider: codex",
		"  Attempts: 1",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("stdout missing %q:\n%s", needle, stdout.String())
		}
	}
	for _, unwanted := range []string{
		"mission_hash:",
		"authoring:",
		"\nnext:",
	} {
		if strings.Contains(stdout.String(), unwanted) {
			t.Fatalf("stdout should not contain old structured field %q:\n%s", unwanted, stdout.String())
		}
	}
}

func TestRunMissionInitGoalFallsBackWhenProviderUnavailable(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			detectFn: func(context.Context) (Capabilities, error) {
				return Capabilities{}, Wrap(CodeProviderNotFound, "missing provider", nil)
			},
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				t.Fatal("unexpected provider start for fallback path")
				return nil, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) {
				return nil, nil
			},
		}, nil
	}

	missionPath := filepath.Join(workspaceRoot, "feature.toml")
	if code := app.Run(context.Background(), []string{"mission", "init", "--goal", "Improve operator UX", missionPath}); code != 0 {
		t.Fatalf("Run(mission init goal fallback) code = %d, stderr=%q", code, stderr.String())
	}
	data, err := os.ReadFile(missionPath)
	if err != nil {
		t.Fatalf("ReadFile(mission): %v", err)
	}
	if !strings.Contains(string(data), `name = "integrate"`) {
		t.Fatalf("fallback scaffold missing integrate phase:\n%s", data)
	}
	for _, needle := range []string{
		"Mission drafted.",
		"  Source: fallback_template",
		"  Fallback reason: provider_unavailable",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("stdout missing %q:\n%s", needle, stdout.String())
		}
	}
	for _, unwanted := range []string{
		"mission_hash:",
		"authoring:",
		"\nnext:",
	} {
		if strings.Contains(stdout.String(), unwanted) {
			t.Fatalf("stdout should not contain old structured field %q:\n%s", unwanted, stdout.String())
		}
	}
}

func TestRunMissionStartDefaultsToWorktreeIsolationInGitRepo(t *testing.T) {
	sourceRoot := withIsolatedWorkspace(t)
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	runGit(t, sourceRoot, "config", "user.email", "orxtr@example.com")
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("seed\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	missionPath := filepath.Join(sourceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Default worktree mission"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "inspect"
prompt = "Write note.md"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[],"artifacts":{"note.md":"# Note\n"}}`), 0o600); err != nil {
					t.Fatalf("WriteFile(result): %v", err)
				}
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.turn.completed"})
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) {
				return nil, nil
			},
		}, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start default worktree) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(started): %v", err)
	}
	if started.IsolationMode != schema.IsolationWorktree {
		t.Fatalf("started.IsolationMode = %q, want %q", started.IsolationMode, schema.IsolationWorktree)
	}
	if started.ExecutionWorkspaceRoot == "" || started.ExecutionWorkspaceRoot == sourceRoot {
		t.Fatalf("started.ExecutionWorkspaceRoot = %q", started.ExecutionWorkspaceRoot)
	}
	if started.TargetBranch != "main" {
		t.Fatalf("started.TargetBranch = %q, want main", started.TargetBranch)
	}
	if started.PromotionStatus != schema.PromotionReady {
		t.Fatalf("started.PromotionStatus = %q, want %q", started.PromotionStatus, schema.PromotionReady)
	}
}

func TestRunMissionInitPhasedTestTemplate(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	missionPath := filepath.Join(workspaceRoot, "feature-test.toml")
	if code := app.Run(context.Background(), []string{"mission", "init", "--template", missionpkg.ScaffoldTemplatePhasedTest, missionPath}); code != 0 {
		t.Fatalf("Run(mission init phased-test) code = %d, stderr=%q", code, stderr.String())
	}
	data, err := os.ReadFile(missionPath)
	if err != nil {
		t.Fatalf("ReadFile(mission): %v", err)
	}
	for _, needle := range []string{
		`provider = "codex"`,
		`model = "gpt-5.4-mini"`,
		`effort = "medium"`,
		`provider = "claude"`,
		`model = "claude-sonnet-4-6"`,
	} {
		if !strings.Contains(string(data), needle) {
			t.Fatalf("phased-test scaffold missing %q:\n%s", needle, data)
		}
	}
	if !strings.Contains(stdout.String(), "  Template: phased-test") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunMissionInitGoalBypassesAIForNonDefaultTemplate(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		t.Fatal("providerFactory should not be called for non-default template")
		return nil, nil
	}

	missionPath := filepath.Join(workspaceRoot, "feature-test.toml")
	if code := app.Run(context.Background(), []string{"mission", "init", "--template", missionpkg.ScaffoldTemplatePhasedTest, "--goal", "Exercise the test profile", missionPath}); code != 0 {
		t.Fatalf("Run(mission init phased-test goal) code = %d, stderr=%q", code, stderr.String())
	}
	data, err := os.ReadFile(missionPath)
	if err != nil {
		t.Fatalf("ReadFile(mission): %v", err)
	}
	if !strings.Contains(string(data), `model = "gpt-5.4-mini"`) || !strings.Contains(stdout.String(), "Mission scaffolded.") {
		t.Fatalf("unexpected output/data:\nstdout=%s\nfile=%s", stdout.String(), data)
	}
}

func TestMissionValidateUsesPhaseModelForProviderDetect(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]

[providers.claude]

[providers.copilot]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Validate provider detect models"
tasks = ["plan", "check", "review"]
done_criteria = ["validated"]

[[phases]]
name = "plan"
prompt = "Plan"
provider = "codex"
model = "gpt-5.4-mini"
effort = "medium"
mode = "inspect"

[[phases]]
name = "check"
prompt = "Check"
provider = "claude"
model = "claude-sonnet-4-6"
effort = "medium"
mode = "inspect"

[[phases]]
name = "review"
prompt = "Review"
provider = "copilot"
model = "gpt-5-mini"
effort = "high"
mode = "inspect"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	capturedModels := map[string]string{}
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		capturedModels[name] = missionProviderModel(cfg, name, "")
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d, stdout=%q", code, stdout.String())
	}

	if capturedModels[ProviderCodex] != "gpt-5.4-mini" {
		t.Fatalf("captured codex model = %q", capturedModels[ProviderCodex])
	}
	if capturedModels[ProviderClaude] != "claude-sonnet-4-6" {
		t.Fatalf("captured claude model = %q", capturedModels[ProviderClaude])
	}
	if capturedModels[ProviderCopilot] != "gpt-5-mini" {
		t.Fatalf("captured copilot model = %q", capturedModels[ProviderCopilot])
	}
}

func TestRunMissionValidateIncludesDriftEvaluatorProvider(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Validate drift providers"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"

[phases.drift]
enabled = true
evaluate_every_n_turns = 1
mode = "cross"
action = "pause"
max_drift_score = 4
`)

	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate drift providers) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(validate): %v", err)
	}
	if len(report.Providers) != 2 || report.Providers[0] != ProviderCodex || report.Providers[1] != ProviderClaude {
		t.Fatalf("report.Providers = %#v", report.Providers)
	}
}

func TestRunMissionValidateIncludesMissionEvaluatorProvider(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Validate mission evaluator provider"
tasks = ["implement"]
done_criteria = ["completed"]

[evaluator]
enabled = true
provider = "claude"

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
`)

	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate mission evaluator provider) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(validate): %v", err)
	}
	if len(report.Providers) != 2 || report.Providers[0] != ProviderCodex || report.Providers[1] != ProviderClaude {
		t.Fatalf("report.Providers = %#v", report.Providers)
	}
}

func TestRunMissionValidateReportsEvaluatorResolution(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Validate evaluator resolution"
tasks = ["implement"]
done_criteria = ["completed"]

[evaluator]
provider = "claude"

[evaluator.post_run]
enabled = false

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
`)

	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate --json evaluator resolution) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(validate): %v", err)
	}
	if len(report.PhaseBudgets) != 1 {
		t.Fatalf("len(report.PhaseBudgets) = %d, want 1", len(report.PhaseBudgets))
	}
	evaluator := report.PhaseBudgets[0].Evaluator
	if !evaluator.Enabled || evaluator.EnabledSource != "mission_default" {
		t.Fatalf("evaluator = %+v", evaluator)
	}
	if evaluator.Provider != ProviderClaude || evaluator.ProviderSource != "mission_override" {
		t.Fatalf("evaluator = %+v", evaluator)
	}
	if evaluator.PostRunEnabled || evaluator.PostRunSource != "mission_override" {
		t.Fatalf("evaluator = %+v", evaluator)
	}
	if evaluator.PhaseCompletionEnabled || evaluator.PhaseCompletionInactiveReason != "single_phase_mission" || !evaluator.GateTriageEnabled {
		t.Fatalf("evaluator = %+v", evaluator)
	}
	if !evaluator.ConflictTriageEnabled || evaluator.ConflictTriageSource != "mission_default" {
		t.Fatalf("evaluator = %+v", evaluator)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate evaluator resolution) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Evaluator: Enabled via Claude (implicit mission default; provider from explicit mission override; Post-run check: off [explicit mission override] · Phase completion check: off [single-phase mission] · Gate resolution: on · Conflict resolution: on · Failure recovery: on · Stall recovery: on)") {
		t.Fatalf("mission validate evaluator resolution output = %q", stdout.String())
	}
}

func TestRunMissionValidateMasksSinglePhasePhaseCompletion(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Validate single-phase evaluator resolution"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`)

	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]

[evaluator]
enabled = true
provider = "claude"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate --json single phase) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(validate): %v", err)
	}
	if len(report.PhaseBudgets) != 1 {
		t.Fatalf("len(report.PhaseBudgets) = %d, want 1", len(report.PhaseBudgets))
	}
	evaluator := report.PhaseBudgets[0].Evaluator
	if evaluator.Provider != ProviderClaude || evaluator.ProviderSource != "config" || evaluator.EnabledSource != "config" {
		t.Fatalf("evaluator = %+v", evaluator)
	}
	if evaluator.PhaseCompletionEnabled || evaluator.PhaseCompletionInactiveReason != "single_phase_mission" {
		t.Fatalf("evaluator = %+v", evaluator)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate single phase) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Phase completion check: off [single-phase mission]") {
		t.Fatalf("mission validate single-phase output = %q", stdout.String())
	}
}

func TestRunMissionValidateWarnsWhenGitBackedMissionOmitsIntegratePhase(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "test@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(workspaceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, workspaceRoot, "add", "README.md")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "init")

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Validate integrate authoring warning"
tasks = ["plan", "fix"]
done_criteria = ["done"]

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "fix"
prompt = "Finalize the implementation"
provider = "codex"
mode = "mutate"
inputs = ["plan.md"]
outputs = ["final.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(workspaceRoot): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate --json) code = %d, stderr=%q", code, stderr.String())
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(validate): %v", err)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], `final "integrate" phase`) {
		t.Fatalf("report.Warnings = %#v", report.Warnings)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `warning: git-backed phased missions should usually end with a final "integrate" phase`) {
		t.Fatalf("mission validate output = %q", stdout.String())
	}
}

func TestRunMissionValidateRejectsMissingSeedArtifact(t *testing.T) {
	_, missionPath, app, _, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Seed artifact validation"
tasks = ["review"]
done_criteria = ["reviewed"]

[[phases]]
name = "review"
prompt = "Review {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
`)

	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 40 {
		t.Fatalf("Run(mission validate missing seed) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "requires seed artifact") || !strings.Contains(stderr.String(), ".orxtr/inputs/plan.md") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunMissionValidateRejectsPromptBudgetOverflow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	hugePrompt := strings.Repeat("x", compiledPromptLimit)
	missionText := fmt.Sprintf(`
goal = "Overflow prompt budget"
tasks = ["plan"]
done_criteria = ["validated"]

[[phases]]
name = "plan"
prompt = """%s"""
provider = "codex"
mode = "inspect"
`, hugePrompt)
	if err := os.WriteFile(missionPath, []byte(missionText), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 40 {
		t.Fatalf("Run(mission validate overflow) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "compiled prompt exceeds 64 KiB") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunMissionValidateUsesMissionPathWorkspace(t *testing.T) {
	fixture := setupMissionPathWorkspaceFixture(t, `
goal = "Validate mission workspace"
tasks = ["inspect"]
done_criteria = ["validated"]

[[phases]]
name = "inspect"
prompt = "Inspect the workspace"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`)

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", "--json", fixture.MissionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d", code)
	}

	var report missionValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	resolvedMissionRoot := fixture.resolvedMissionRoot(t)
	if report.WorkspaceRoot != resolvedMissionRoot {
		t.Fatalf("report.WorkspaceRoot = %q, want %q", report.WorkspaceRoot, resolvedMissionRoot)
	}
}

func TestRunMissionStartUsesMissionPathWorkspace(t *testing.T) {
	fixture := setupMissionPathWorkspaceFixture(t, `
goal = "Start mission workspace"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "inspect"
prompt = "Write note.md"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`)

	capturedWorkspaceRoot := ""
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				capturedWorkspaceRoot = spec.WorkspaceRoot
				if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[],"artifacts":{"note.md":"# Note\n"}}`), 0o600); err != nil {
					t.Fatalf("WriteFile(result): %v", err)
				}
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.turn.completed"})
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) {
				return nil, nil
			},
		}, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", fixture.MissionPath}); code != 0 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(started): %v", err)
	}
	resolvedMissionRoot := fixture.resolvedMissionRoot(t)
	if started.WorkspaceRoot != resolvedMissionRoot {
		t.Fatalf("started.WorkspaceRoot = %q, want %q", started.WorkspaceRoot, resolvedMissionRoot)
	}
	if capturedWorkspaceRoot != resolvedMissionRoot {
		t.Fatalf("provider workspace root = %q, want %q", capturedWorkspaceRoot, resolvedMissionRoot)
	}
}

func TestRunMissionStartNativeInstructionScopeUsesMissionWorkspace(t *testing.T) {
	missionText := `
goal = "Start mission workspace"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "inspect"
prompt = "Write note.md"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`

	newAppForMissionStart := func(t *testing.T, capturedWorkspaceRoot *string, stdout, stderr *bytes.Buffer) *App {
		t.Helper()
		app := NewApp(stdout, stderr)
		app.providerFactory = func(cfg Config, name string) (Provider, error) {
			return &mockProvider{
				startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
					*capturedWorkspaceRoot = spec.WorkspaceRoot
					if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[],"artifacts":{"note.md":"# Note\n"}}`), 0o600); err != nil {
						t.Fatalf("WriteFile(result): %v", err)
					}
					_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.turn.completed"})
					return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
				},
				resumeFn: func(RunSpec, string, EventSink) (Handle, error) {
					return nil, nil
				},
			}, nil
		}
		return app
	}

	t.Run("ignores caller root native instructions", func(t *testing.T) {
		fixture := setupMissionPathWorkspaceFixture(t, missionText)
		callerAgentsPath := fixture.writeCallerNativeInstruction(t, "# caller only\n")
		resolvedMissionRoot := fixture.resolvedMissionRoot(t)

		var capturedWorkspaceRoot string
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := newAppForMissionStart(t, &capturedWorkspaceRoot, &stdout, &stderr)
		if code := app.Run(context.Background(), []string{"mission", "start", "--json", fixture.MissionPath}); code != 0 {
			t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
		}
		if capturedWorkspaceRoot != resolvedMissionRoot {
			t.Fatalf("provider workspace root = %q, want %q", capturedWorkspaceRoot, resolvedMissionRoot)
		}
		if strings.Contains(stderr.String(), callerAgentsPath) {
			t.Fatalf("stderr unexpectedly referenced caller native instructions: %q", stderr.String())
		}
		if strings.Contains(stderr.String(), "native project instruction detected") {
			t.Fatalf("stderr unexpectedly warned for caller-root native instructions: %q", stderr.String())
		}
	})

	t.Run("warns for mission root native instructions", func(t *testing.T) {
		fixture := setupMissionPathWorkspaceFixture(t, missionText)
		missionAgentsPath := fixture.writeMissionNativeInstruction(t, "# mission only\n")
		resolvedMissionRoot := fixture.resolvedMissionRoot(t)

		var capturedWorkspaceRoot string
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := newAppForMissionStart(t, &capturedWorkspaceRoot, &stdout, &stderr)
		if code := app.Run(context.Background(), []string{"mission", "start", "--json", fixture.MissionPath}); code != 0 {
			t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
		}
		if capturedWorkspaceRoot != resolvedMissionRoot {
			t.Fatalf("provider workspace root = %q, want %q", capturedWorkspaceRoot, resolvedMissionRoot)
		}
		if !strings.Contains(stderr.String(), missionAgentsPath) {
			t.Fatalf("stderr = %q, want mission native instruction path", stderr.String())
		}
	})
}

func TestRunMissionStartWorktreeIsolationUsesExecutionWorktree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md", ".orxtr/config.toml")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "local.toml"), []byte("[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\nmodel = \"local-model\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(local config): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr", "inputs"), 0o700); err != nil {
		t.Fatalf("MkdirAll(inputs): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "inputs", "seed.md"), []byte("seed artifact\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(seed): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr", "runtime", "missions", "mr_old", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(old runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "runtime", "missions", "mr_old", "artifacts", "stale.md"), []byte("stale runtime\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(old runtime): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(legacy artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "artifacts", "stale.md"), []byte("stale artifact\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale artifact): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	missionPath := filepath.Join(sourceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Worktree mission"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "inspect"
prompt = "Read {{artifact:seed.md}} and write note.md"
provider = "codex"
mode = "inspect"
inputs = ["seed.md"]
outputs = ["note.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var capturedWorkspaceRoot string
	var capturedPrompt string
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				capturedWorkspaceRoot = spec.WorkspaceRoot
				prompt, err := os.ReadFile(spec.CompiledPromptPath)
				if err != nil {
					t.Fatalf("ReadFile(prompt): %v", err)
				}
				capturedPrompt = string(prompt)
				if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[],"artifacts":{"note.md":"# Note\n"}}`), 0o600); err != nil {
					t.Fatalf("WriteFile(result): %v", err)
				}
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.turn.completed"})
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) {
				return nil, nil
			},
		}, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--isolation", "worktree", missionPath}); code != 0 {
		t.Fatalf("Run(mission start worktree) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(started): %v", err)
	}
	resolvedSourceRoot, err := RealPath(sourceRoot)
	if err != nil {
		t.Fatalf("RealPath(sourceRoot): %v", err)
	}
	if started.IsolationMode != schema.IsolationWorktree {
		t.Fatalf("started.IsolationMode = %q", started.IsolationMode)
	}
	if started.SourceWorkspaceRoot != resolvedSourceRoot {
		t.Fatalf("started.SourceWorkspaceRoot = %q, want %q", started.SourceWorkspaceRoot, resolvedSourceRoot)
	}
	if started.ExecutionWorkspaceRoot == "" || started.ExecutionWorkspaceRoot == sourceRoot {
		t.Fatalf("started.ExecutionWorkspaceRoot = %q", started.ExecutionWorkspaceRoot)
	}
	if started.WorkspaceRoot != started.ExecutionWorkspaceRoot {
		t.Fatalf("started.WorkspaceRoot = %q, want execution root %q", started.WorkspaceRoot, started.ExecutionWorkspaceRoot)
	}
	if started.TargetBranch == "" || started.CandidateBranch == "" || started.BaseHead == "" {
		t.Fatalf("started branch metadata = %+v", started)
	}
	if started.PromotionStatus != schema.PromotionReady || started.PromotionStrategy != schema.PromotionStrategyMerge {
		t.Fatalf("started promotion = status %q strategy %q", started.PromotionStatus, started.PromotionStrategy)
	}
	if capturedWorkspaceRoot != started.ExecutionWorkspaceRoot {
		t.Fatalf("provider workspace root = %q, want %q", capturedWorkspaceRoot, started.ExecutionWorkspaceRoot)
	}
	if !strings.Contains(capturedPrompt, "seed artifact") {
		t.Fatalf("compiled prompt missing copied seed artifact:\n%s", capturedPrompt)
	}

	if _, err := os.Stat(filepath.Join(started.ExecutionWorkspaceRoot, ".orxtr", "local.toml")); !os.IsNotExist(err) {
		t.Fatalf("execution worktree should not copy local config, err=%v", err)
	}
	if _, err := os.ReadFile(filepath.Join(started.ExecutionWorkspaceRoot, ".orxtr", "runtime", "missions", started.MissionRunID, "artifacts", "seed.md")); err != nil {
		t.Fatalf("ReadFile(runtime seed artifact): %v", err)
	}
	if _, err := os.Stat(filepath.Join(started.ExecutionWorkspaceRoot, ".orxtr", "runtime", "missions", started.MissionRunID)); err != nil {
		t.Fatalf("Stat(runtime namespace): %v", err)
	}
	if _, err := os.ReadFile(filepath.Join(started.ExecutionWorkspaceRoot, ".orxtr", "runtime", "missions", started.MissionRunID, "artifacts", "note.md")); err != nil {
		t.Fatalf("ReadFile(runtime note artifact): %v", err)
	}
	if _, err := os.Stat(filepath.Join(started.ExecutionWorkspaceRoot, ".orxtr", "runtime", "missions", "mr_old")); !os.IsNotExist(err) {
		t.Fatalf("execution worktree should not inherit old runtime trees, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(started.ExecutionWorkspaceRoot, ".orxtr", "artifacts", "stale.md")); !os.IsNotExist(err) {
		t.Fatalf("execution worktree should not inherit old legacy artifacts, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(sourceRoot, ".orxtr", "artifacts", "note.md")); !os.IsNotExist(err) {
		t.Fatalf("source workspace should not receive isolated note artifact, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(sourceRoot, ".orxtr", "runtime", "missions", started.MissionRunID, "artifacts", "note.md")); !os.IsNotExist(err) {
		t.Fatalf("source workspace should not receive isolated runtime artifact, err=%v", err)
	}
}

func TestRunMissionStartAndStatusJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Phased mission"
tasks = ["plan", "review"]
done_criteria = ["plan and review completed"]

[evaluator.phase_completion]
enabled = false

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "review"
prompt = "Review {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["review.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md":   "plan artifact\n",
				"review.md": "review artifact\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunCompleted || len(started.Phases) != 2 {
		t.Fatalf("started = %+v", started)
	}
	if len(started.Phases[0].Artifacts) != 1 || started.Phases[0].Artifacts[0] != "plan.md" {
		t.Fatalf("phase[0] artifacts = %+v", started.Phases[0].Artifacts)
	}
	if len(started.Phases[1].Artifacts) != 1 || started.Phases[1].Artifacts[0] != "review.md" {
		t.Fatalf("phase[1] artifacts = %+v", started.Phases[1].Artifacts)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	loaded, err := store.GetMissionRun(context.Background(), started.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status != MissionRunCompleted {
		t.Fatalf("loaded.Status = %q", loaded.Status)
	}
	planArtifactPath := filepath.Join(store.PathsForRun(&RunRecord{
		WorkspaceID: loaded.WorkspaceID,
		RunID:       loaded.Phases[0].RunID,
	}).ArtifactsDir, "plan.md")
	planArtifact, err := os.ReadFile(planArtifactPath)
	if err != nil {
		t.Fatalf("ReadFile(plan artifact): %v", err)
	}
	if strings.TrimSpace(string(planArtifact)) != "plan artifact" {
		t.Fatalf("plan artifact = %q", string(planArtifact))
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json"}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}

	var status MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if status.MissionRunID != started.MissionRunID || status.Status != MissionRunCompleted {
		t.Fatalf("status = %+v", status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "artifacts"}); code != 0 {
		t.Fatalf("Run(mission artifacts) code = %d, stderr=%q", code, stderr.String())
	}
	if text := stdout.String(); !strings.Contains(text, "plan.md") || !strings.Contains(text, "review.md") {
		t.Fatalf("artifacts output = %q", text)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "artifact", "plan.md"}); code != 0 {
		t.Fatalf("Run(mission artifact) code = %d, stderr=%q", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "plan artifact" {
		t.Fatalf("artifact output = %q", stdout.String())
	}

	if err := os.Remove(planArtifactPath); err != nil {
		t.Fatalf("Remove(plan artifact): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "artifact", "plan.md"}); code != 0 {
		t.Fatalf("Run(mission artifact local-first) code = %d, stderr=%q", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "plan artifact" {
		t.Fatalf("local-first artifact output = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "list", "--json"}); code != 0 {
		t.Fatalf("Run(mission list) code = %d, stderr=%q", code, stderr.String())
	}
	var listed []MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatalf("json.Unmarshal(list): %v", err)
	}
	if len(listed) != 1 || listed[0].MissionRunID != started.MissionRunID {
		t.Fatalf("listed = %+v", listed)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show"}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"1. plan", "2. review", "completed", "gate: auto", "inputs:", "outputs:", `plan.md <- phase "plan"`, "artifacts/plan.md", "artifacts/review.md"} {
		if !strings.Contains(strings.ToLower(stdout.String()), strings.ToLower(needle)) {
			t.Fatalf("mission show output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json"}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if shown.ReportRun == nil || shown.ReportRun.MissionRunID != started.MissionRunID || len(shown.Phases) != 2 {
		t.Fatalf("shown = %+v", shown)
	}
	if shown.Phases[0].Summary != "completed" || len(shown.Phases[0].Artifacts) != 1 || shown.Phases[0].Artifacts[0].Name != "plan.md" {
		t.Fatalf("shown phases = %+v", shown.Phases)
	}
	if shown.Phases[0].Gate != "auto" || len(shown.Phases[0].Outputs) != 1 || !shown.Phases[0].Outputs[0].Available {
		t.Fatalf("shown.Phases[0] = %+v", shown.Phases[0])
	}
	if len(shown.Phases[1].Inputs) != 1 || !shown.Phases[1].Inputs[0].Available || shown.Phases[1].Inputs[0].PhaseName != "plan" {
		t.Fatalf("shown.Phases[1] = %+v", shown.Phases[1])
	}
}

func TestRunMissionStartWorktreePersistsSourceWorkspaceWarning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "scratch.txt"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(scratch): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	missionPath := filepath.Join(sourceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Worktree mission"

[[phases]]
name = "inspect"
prompt = "Write note.md"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[],"artifacts":{"note.md":"# Note\n"}}`), 0o600); err != nil {
					t.Fatalf("WriteFile(result): %v", err)
				}
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.turn.completed"})
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) { return nil, nil },
		}, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--isolation", "worktree", missionPath}); code != 0 {
		t.Fatalf("Run(mission start worktree) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(started): %v", err)
	}
	if len(started.Warnings) == 0 {
		t.Fatalf("started.Warnings = %#v, want source workspace advisory", started.Warnings)
	}
	if !strings.Contains(started.Warnings[0], "promotion-relevant local changes") || !strings.Contains(started.Warnings[0], "scratch.txt") {
		t.Fatalf("started.Warnings[0] = %q", started.Warnings[0])
	}
}

func TestMissionStartSourceWorkspaceWarningsIncludeBranchMismatchAndDirty(t *testing.T) {
	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(repo): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")
	runGit(t, sourceRoot, "branch", "-M", "main")
	runGit(t, sourceRoot, "checkout", "-q", "-b", "feature/mismatch")
	if err := os.WriteFile(filepath.Join(sourceRoot, "scratch.txt"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(scratch): %v", err)
	}
	missionPath := filepath.Join(sourceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Warning inventory"

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "mutate"
outputs = ["integrate.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	warnings, err := missionStartSourceWorkspaceWarnings(context.Background(), WorkspaceInfo{
		WorkspaceRoot: sourceRoot,
		IsGitRepo:     true,
	}, "main", missionPath)
	if err != nil {
		t.Fatalf("missionStartSourceWorkspaceWarnings(): %v", err)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %#v, want branch mismatch and dirty-source warnings", warnings)
	}
	if !strings.Contains(warnings[0], `instead of target branch "main"`) {
		t.Fatalf("warnings[0] = %q", warnings[0])
	}
	if !strings.Contains(warnings[1], "promotion-relevant local changes") || !strings.Contains(warnings[1], "scratch.txt") {
		t.Fatalf("warnings[1] = %q", warnings[1])
	}
}

func TestRunMissionShowIncludesSeedInputAndActionHint(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Seed artifact mission"
tasks = ["plan"]
done_criteria = ["plan reviewed"]

[[phases]]
name = "plan"
prompt = "Review {{artifact:seed.md}} and produce a plan"
provider = "codex"
mode = "inspect"
inputs = ["seed.md"]
outputs = ["plan.md"]
gate = "human_approval"
`)

	seedDir := filepath.Join(workspaceRoot, ".orxtr", "inputs")
	if err := os.MkdirAll(seedDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(seedDir): %v", err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "seed.md"), []byte("seed artifact\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(seed): %v", err)
	}

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "review-ready plan",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "plan from seed\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start review seed) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start review seed): %v", err)
	}
	if started.Status != MissionRunPausedApproval {
		t.Fatalf("started = %+v", started)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json review seed) code = %d, stderr=%q", code, stderr.String())
	}

	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show review seed): %v", err)
	}
	if !strings.Contains(shown.ActionHint, "orxtr mission approve") {
		t.Fatalf("shown.ActionHint = %q", shown.ActionHint)
	}
	if len(shown.Phases) != 1 || len(shown.Phases[0].Inputs) != 1 {
		t.Fatalf("shown = %+v", shown)
	}
	input := shown.Phases[0].Inputs[0]
	if !input.Available || !input.Seed || !strings.HasSuffix(input.Path, filepath.Join(".orxtr", "inputs", "seed.md")) {
		t.Fatalf("shown.Phases[0].Inputs[0] = %+v", input)
	}
	if shown.Phases[0].Gate != "human_approval" || len(shown.Phases[0].Outputs) != 1 || !shown.Phases[0].Outputs[0].Available {
		t.Fatalf("shown.Phases[0] = %+v", shown.Phases[0])
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show review seed) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"Action:", "orxtr mission approve", "Gate: human_approval", "seed.md <- seed", "plan.md ->"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show review seed output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestMissionCommandsReadCanonicalArtifactsForHistoricalSparseRuns(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Historical artifact readability"
tasks = ["plan"]
done_criteria = ["plan captured"]

[[phases]]
name = "plan"
prompt = "Write the plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Now()
	run := &RunRecord{
		RunID:         "run_historical_sparse",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		MissionPath:   missionPath,
		MissionRunID:  "mr_historical_sparse",
		PhaseIndex:    0,
		PhaseName:     "plan",
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-90 * time.Second)),
		EndedAt:       nowRFC3339(now.Add(-90 * time.Second)),
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "historical plan",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_historical_sparse",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunCompleted,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-90 * time.Second)),
		CompletedAt:   nowRFC3339(now.Add(-90 * time.Second)),
		Phases: []PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal: "Historical artifact readability",
		Phases: []Phase{{
			Name:    "plan",
			Prompt:  "Write the plan",
			Outputs: []string{"plan.md"},
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	planPath := filepath.Join(store.PathsForRun(run).ArtifactsDir, "plan.md")
	if err := os.MkdirAll(filepath.Dir(planPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(plan artifact): %v", err)
	}
	if err := os.WriteFile(planPath, []byte("historical plan artifact\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(plan artifact): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "artifacts", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission artifacts sparse) code = %d, stderr=%q", code, stderr.String())
	}
	if out := strings.TrimSpace(stdout.String()); out != "no artifacts recorded" {
		t.Fatalf("artifacts output = %q", out)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "artifact", missionRun.MissionRunID, "plan.md"}); code == 0 {
		t.Fatal("Run(mission artifact sparse) unexpectedly succeeded")
	}
	if !strings.Contains(stderr.String(), `artifact "plan.md" not found`) {
		t.Fatalf("stderr = %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json sparse) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show sparse): %v", err)
	}
	if len(shown.Artifacts) != 0 {
		t.Fatalf("shown.Artifacts = %+v", shown.Artifacts)
	}
	if len(shown.Phases) != 1 || len(shown.Phases[0].Outputs) != 1 || shown.Phases[0].Outputs[0].Available {
		t.Fatalf("shown.Phases = %+v", shown.Phases)
	}
	if got := shown.Phases[0].Outputs[0].Path; got != "" {
		t.Fatalf("shown.Phases[0].Outputs[0].Path = %q, want empty", got)
	}
}

func TestRunMissionShowKeepsPendingOutputsDistinctFromMissing(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Pending output mission"
tasks = ["plan", "implement"]
done_criteria = ["reviewed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "human_approval"

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["notes.md"]
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "pending-output plan\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start pending output) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start pending output): %v", err)
	}
	if started.Status != MissionRunPausedApproval || len(started.Phases) != 2 || started.Phases[1].Status != PhaseStatusPending {
		t.Fatalf("started = %+v", started)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json pending output) code = %d, stderr=%q", code, stderr.String())
	}

	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show pending output): %v", err)
	}
	if len(shown.Phases) != 2 {
		t.Fatalf("shown = %+v", shown)
	}
	if len(shown.Phases[1].Outputs) != 1 || shown.Phases[1].Outputs[0].Status != "pending" || shown.Phases[1].Outputs[0].Available {
		t.Fatalf("shown.Phases[1].Outputs = %+v", shown.Phases[1].Outputs)
	}
	if len(shown.Phases[1].Inputs) != 1 || shown.Phases[1].Inputs[0].Status != "available" || shown.Phases[1].Inputs[0].PhaseName != "plan" {
		t.Fatalf("shown.Phases[1].Inputs = %+v", shown.Phases[1].Inputs)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show pending output) code = %d, stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "notes.md -> missing") || !strings.Contains(stdout.String(), "notes.md -> not produced yet") {
		t.Fatalf("mission show pending output rendering = %q", stdout.String())
	}
}

func TestRunMissionStatusAndShowIncludeVerificationResults(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Verification mission"
tasks = ["plan"]
done_criteria = ["verified"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[verification_gates]]
name = "lint"
command = "false"
failure_action = "escalate"
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "verified plan\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 1 {
		t.Fatalf("Run(mission start verification failure) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start verification failure): %v", err)
	}
	if started.Status != MissionRunPausedFailure || len(started.VerificationResults) != 1 || started.VerificationResults[0].Name != "lint" || started.VerificationResults[0].Passed {
		t.Fatalf("started = %+v", started)
	}
	if len(started.Phases) != 1 || len(started.Phases[0].VerificationResults) != 1 || started.Phases[0].VerificationStatus != "escalated" {
		t.Fatalf("started phase verification = %+v", started.Phases)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose"}); code != 0 {
		t.Fatalf("Run(mission status verification failure) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"Verification", "status:  failed", "gate:  lint [FAIL] exit=1 action=escalate", "Verification: escalated"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status verification output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json verification failure) code = %d, stderr=%q", code, stderr.String())
	}

	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show verification failure): %v", err)
	}
	if shown.ReportRun == nil || len(shown.ReportRun.VerificationResults) != 1 || shown.ReportRun.VerificationResults[0].Name != "lint" || shown.ReportRun.VerificationResults[0].Passed {
		t.Fatalf("shown = %+v", shown)
	}
	if !strings.Contains(shown.ReportRun.VerificationSummary, "lint: FAIL") {
		t.Fatalf("shown.ReportRun.VerificationSummary = %q", shown.ReportRun.VerificationSummary)
	}
	if len(shown.Phases) != 1 || shown.Phases[0].Verification == nil || shown.Phases[0].Verification.EffectiveStatus != "escalated" {
		t.Fatalf("shown phase verification = %+v", shown.Phases)
	}
	if len(shown.Phases[0].VerificationResults) != 1 || shown.Phases[0].VerificationResults[0].Name != "lint" || shown.Phases[0].VerificationResults[0].Passed {
		t.Fatalf("shown phase verification results = %+v", shown.Phases[0].VerificationResults)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show verification failure) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"Verification", "lint [FAIL] exit=1 action=escalate", "Verification gates:", "Verification: escalated"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show verification output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionStatusAndShowSurfaceMissingDeclaredOutputs(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Implementation mission"
tasks = ["implement"]
done_criteria = ["implementation note exists"]

[[phases]]
name = "implement"
prompt = "Implement the list command"
provider = "codex"
mode = "inspect"
outputs = ["implementation.md", "notes.md"]
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.ChangedPaths = []string{"cmd/todo/main.go"}
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "implemented the command but forgot the artifact",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 1 {
		t.Fatalf("Run(mission start missing outputs) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start missing outputs): %v", err)
	}
	if started.Status != MissionRunPausedFailure || len(started.Phases) != 1 || started.Phases[0].Status != PhaseStatusFailed {
		t.Fatalf("started = %+v", started)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json missing outputs) code = %d, stderr=%q", code, stderr.String())
	}
	var status missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("json.Unmarshal(status missing outputs): %v", err)
	}
	if status.ActionHint == "" || !strings.Contains(status.ActionHint, "orxtr mission continue") {
		t.Fatalf("status.ActionHint = %q", status.ActionHint)
	}
	if status.CurrentErrorCode != CodeResultInvalid {
		t.Fatalf("status.CurrentErrorCode = %q, want %q", status.CurrentErrorCode, CodeResultInvalid)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json missing outputs) code = %d, stderr=%q", code, stderr.String())
	}

	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show missing outputs): %v", err)
	}
	if shown.ActionHint == "" || !strings.Contains(shown.ActionHint, "implementation.md") {
		t.Fatalf("shown.ActionHint = %q", shown.ActionHint)
	}
	if len(shown.Phases) != 1 {
		t.Fatalf("shown = %+v", shown)
	}
	if shown.Phases[0].TaskState != TaskPartial || shown.Phases[0].ErrorCode != CodeResultInvalid {
		t.Fatalf("shown.Phases[0] = %+v", shown.Phases[0])
	}
	if len(shown.Phases[0].Outputs) != 2 || shown.Phases[0].Outputs[0].Status != "missing" || shown.Phases[0].Outputs[0].Available || shown.Phases[0].Outputs[1].Status != "missing" || shown.Phases[0].Outputs[1].Available {
		t.Fatalf("shown.Phases[0].Outputs = %+v", shown.Phases[0].Outputs)
	}
}

func TestRunMissionStatusAndShowExposeEffectiveVerificationOutcome(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Verification mission"
tasks = ["ship"]
done_criteria = ["verified"]

[[phases]]
name = "ship"
prompt = "Ship it"
provider = "codex"
mode = "mutate"

[[verification_gates]]
name = "artifact-check"
command = "false"
failure_action = "retry"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := nowRFC3339(time.Now())
	run := &RunRecord{
		RunID:         "run_verification_triaged",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeMutate,
		RuleSet:       "base",
		MissionPath:   missionPath,
		MissionRunID:  "mr_verification_triaged",
		PhaseIndex:    0,
		PhaseName:     "ship",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     now,
		UpdatedAt:     now,
		EndedAt:       now,
		PromptHash:    "verification-triaged-hash",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "Shipped the app.",
			NextAction: "none",
		},
	}
	createPreparedRunWithPrompt(t, store, run, "ship prompt")

	missionRun := &MissionRun{
		MissionRunID:        "mr_verification_triaged",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		MissionPath:         missionPath,
		CurrentPhase:        0,
		Status:              MissionRunCompleted,
		CreatedAt:           now,
		UpdatedAt:           now,
		CompletedAt:         now,
		VerificationSummary: "Verification gates:\n  artifact-check: FAIL (exit 1)",
		VerificationResults: []VerificationGateResult{{
			Name:          "artifact-check",
			Command:       "false",
			Passed:        false,
			Output:        "temporary DNS resolution failure",
			ExitCode:      1,
			FailureAction: "retry",
		}},
		Phases: []PhaseStatus{{
			Name:   "ship",
			Status: PhaseStatusCompleted,
			RunID:  run.RunID,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)
	if err := missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now().Add(-2 * time.Second)),
		RunID:         run.RunID,
		Type:          "gate_failure_triage",
		Response:      "ignore",
		Justification: missionRun.VerificationSummary,
		PolicyRef:     "evaluator.gate_triage",
		Assessment:    json.RawMessage(`{"gates":[{"name":"artifact-check","failure_type":"flaky","recommended_action":"retry","diagnosis":"transient network issue","confidence":0.93}]}`),
	}); err != nil {
		t.Fatalf("AppendDecision(gate triage): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now().Add(-time.Second)),
		RunID:         run.RunID,
		Response:      "gate_failures_ignored",
		Justification: missionRun.VerificationSummary,
		PolicyRef:     "verification_gates",
	}); err != nil {
		t.Fatalf("AppendDecision(gate outcome): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json) code = %d, stderr=%q", code, stderr.String())
	}
	var status missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if status.Verification == nil {
		t.Fatalf("status.Verification = nil")
	}
	if status.Verification.RawStatus != "failed" || status.Verification.EffectiveStatus != "ignored_failures" || status.Verification.LatestResponse != "gate_failures_ignored" {
		t.Fatalf("status.Verification = %+v", status.Verification)
	}
	if len(status.Verification.Triage) != 1 || status.Verification.Triage[0].FailureType != "flaky" {
		t.Fatalf("status.Verification.Triage = %+v", status.Verification.Triage)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Verification",
		"status:  failed",
		"effective_status:  ignored_failures",
		"latest_response:  gate_failures_ignored",
		"triage:  artifact-check [flaky] action=retry confidence=0.93",
		"raw_summary:",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status effective verification output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if shown.Verification == nil || shown.Verification.EffectiveStatus != "ignored_failures" {
		t.Fatalf("shown.Verification = %+v", shown.Verification)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"effective_status:  ignored_failures",
		"triage:  artifact-check [flaky] action=retry confidence=0.93",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show effective verification output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionStatusShowsEvaluatorSummaryPerPhase(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Evaluator summary mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Now()
	runPlan := &RunRecord{
		RunID:         "run_phase_plan_final",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-3 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		EndedAt:       nowRFC3339(now.Add(-2 * time.Minute)),
		PromptHash:    "phase-plan",
		MissionPath:   missionPath,
		MissionRunID:  "mr_evaluator_summary",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "plan complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(context.Background(), runPlan); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(runPlan).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(now.Add(-2 * time.Minute)),
		RunID:          runPlan.RunID,
		Type:           "phase_completion_assessment",
		Response:       "advance",
		PolicyRef:      "evaluator.phase_completion",
		EvaluatorModel: "gpt-5.4-medium",
		Confidence:     0.88,
		Assessment:     json.RawMessage(`{"proceed":true,"confidence":0.88}`),
	}); err != nil {
		t.Fatalf("AppendDecision(plan): %v", err)
	}

	runImplementPrev := &RunRecord{
		RunID:             "run_phase_impl_prev",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          ProviderCodex,
		Mode:              ModeInspect,
		RuleSet:           "base",
		RuntimeState:      RuntimeCompleted,
		TaskState:         TaskNeedsInput,
		ProviderSessionID: "session-impl",
		CreatedAt:         nowRFC3339(now.Add(-90 * time.Second)),
		UpdatedAt:         nowRFC3339(now.Add(-80 * time.Second)),
		EndedAt:           nowRFC3339(now.Add(-80 * time.Second)),
		PromptHash:        "phase-impl-prev",
		MissionPath:       missionPath,
		MissionRunID:      "mr_evaluator_summary",
		PhaseIndex:        1,
		PhaseName:         "implement",
		Result: &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "need small clarification",
			NextAction: "continue",
			Questions:  []string{"Use the existing API?"},
		},
	}
	if err := store.UpsertRun(context.Background(), runImplementPrev); err != nil {
		t.Fatalf("UpsertRun(implement prev): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(runImplementPrev).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(now.Add(-79 * time.Second)),
		RunID:          runImplementPrev.RunID,
		Type:           "post_run_assessment",
		Response:       "evaluator_post_run_assessed",
		PolicyRef:      "evaluator.post_run",
		EvaluatorModel: "gpt-5.4-medium",
		Confidence:     0.91,
		Assessment:     json.RawMessage(`{"should_continue":true,"confidence":0.91}`),
	}); err != nil {
		t.Fatalf("AppendDecision(implement assessed): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(runImplementPrev).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(now.Add(-78 * time.Second)),
		RunID:         runImplementPrev.RunID,
		Response:      "auto_continued",
		PolicyRef:     "evaluator.post_run",
		AgentQuestion: "Use the existing API?",
	}); err != nil {
		t.Fatalf("AppendDecision(implement auto continued): %v", err)
	}

	runImplementCurrent := &RunRecord{
		RunID:             "run_phase_impl_current",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		InvocationCWD:     workspace.WorkspaceRoot,
		Provider:          ProviderCodex,
		Mode:              ModeInspect,
		RuleSet:           "base",
		RuntimeState:      RuntimeRunning,
		TaskState:         TaskInProgress,
		ProviderSessionID: "session-impl",
		ContinueOfRunID:   runImplementPrev.RunID,
		CreatedAt:         nowRFC3339(now.Add(-70 * time.Second)),
		UpdatedAt:         nowRFC3339(now.Add(-10 * time.Second)),
		PromptHash:        "phase-impl-current",
		MissionPath:       missionPath,
		MissionRunID:      "mr_evaluator_summary",
		PhaseIndex:        1,
		PhaseName:         "implement",
	}
	if err := store.UpsertRun(context.Background(), runImplementCurrent); err != nil {
		t.Fatalf("UpsertRun(implement current): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_evaluator_summary",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  1,
		Status:        MissionRunRunning,
		CreatedAt:     nowRFC3339(now.Add(-3 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-10 * time.Second)),
		Phases: []PhaseStatus{
			{Name: "plan", RunID: runPlan.RunID, Status: PhaseStatusCompleted, Artifacts: []string{"plan.md"}},
			{Name: "implement", RunID: runImplementCurrent.RunID, Status: PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status evaluator summary) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		`Evaluator config: Enabled via Codex (implicit mission default; provider follows run provider; all checks active)`,
		`Evaluator: phase completion assessed (confidence: 0.88, proceed: yes)`,
		`Evaluator: 1 post-run assessment, 1 auto-answered question`,
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status evaluator summary missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json evaluator summary) code = %d, stderr=%q", code, stderr.String())
	}
	var payload struct {
		MissionRunID    string                         `json:"mission_run_id"`
		PhaseEvaluators []missionPhaseEvaluatorSummary `json:"phase_evaluators"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(status evaluator summary): %v", err)
	}
	if len(payload.PhaseEvaluators) != 2 {
		t.Fatalf("len(payload.PhaseEvaluators) = %d, want 2 (%+v)", len(payload.PhaseEvaluators), payload.PhaseEvaluators)
	}
	if payload.PhaseEvaluators[0].ConfiguredSummary != "Enabled via Codex (implicit mission default; provider follows run provider; all checks active)" {
		t.Fatalf("phase 0 configured summary = %+v", payload.PhaseEvaluators[0])
	}
	if payload.PhaseEvaluators[0].Resolution == nil || payload.PhaseEvaluators[0].Resolution.EnabledSource != "mission_default" || payload.PhaseEvaluators[0].Resolution.Provider != ProviderCodex {
		t.Fatalf("phase 0 resolution = %+v", payload.PhaseEvaluators[0].Resolution)
	}
	if payload.PhaseEvaluators[0].Summary != "phase completion assessed (confidence: 0.88, proceed: yes)" {
		t.Fatalf("phase 0 evaluator summary = %+v", payload.PhaseEvaluators[0])
	}
	if payload.PhaseEvaluators[1].ConfiguredSummary != "Enabled via Codex (implicit mission default; provider follows run provider; all checks active)" {
		t.Fatalf("phase 1 configured summary = %+v", payload.PhaseEvaluators[1])
	}
	if payload.PhaseEvaluators[1].PostRunAssessments != 1 || payload.PhaseEvaluators[1].AutoResolvedQuestions != 1 {
		t.Fatalf("phase 1 evaluator summary = %+v", payload.PhaseEvaluators[1])
	}
}

func TestRunMissionStatusUsesStoredEvaluatorResolutionAfterConfigChange(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Stored evaluator resolution mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`)

	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]

[evaluator]
enabled = true
provider = "claude"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		final := *run
		now := nowRFC3339(time.Now())
		final.RuntimeState = RuntimeCompleted
		final.TaskState = TaskDone
		final.UpdatedAt = now
		final.EndedAt = now
		final.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"note.md": "note artifact\n",
			},
		}
		if err := store.UpsertRun(ctx, &final); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return &final, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if len(started.Phases) != 1 || started.Phases[0].ConfiguredEvaluator == nil {
		t.Fatalf("started.Phases = %+v", started.Phases)
	}

	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[[[\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(broken config): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json stored evaluator) code = %d, stderr=%q", code, stderr.String())
	}
	var payload struct {
		MissionRunID    string                         `json:"mission_run_id"`
		PhaseEvaluators []missionPhaseEvaluatorSummary `json:"phase_evaluators"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if len(payload.PhaseEvaluators) != 1 || payload.PhaseEvaluators[0].Resolution == nil {
		t.Fatalf("payload.PhaseEvaluators = %+v", payload.PhaseEvaluators)
	}
	resolution := payload.PhaseEvaluators[0].Resolution
	if resolution.Provider != ProviderClaude || resolution.ProviderSource != "config" || resolution.EnabledSource != "config" {
		t.Fatalf("resolution = %+v", resolution)
	}
	if resolution.PhaseCompletionEnabled || resolution.PhaseCompletionInactiveReason != "single_phase_mission" {
		t.Fatalf("resolution = %+v", resolution)
	}
	if !resolution.ConflictTriageEnabled || resolution.ConflictTriageSource != "config" {
		t.Fatalf("resolution = %+v", resolution)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status stored evaluator) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		`Evaluator config: Enabled via Claude (explicit config; Post-run check: on · Phase completion check: off [single-phase mission] · Gate resolution: on · Conflict resolution: on · Failure recovery: on · Stall recovery: on)`,
		`Phase completion check: off [single-phase mission]`,
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status stored evaluator output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionStartCrossProviderIntegration(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	config := []byte(fmt.Sprintf(`default_provider = "codex"

[execution_policy]
allow_outside_git = true

[providers.codex]
command = %q
approval = "never"
sandbox_inspect = "read-only"
sandbox_mutate = "workspace-write"

[providers.claude]
command = %q
permission_inspect = "dontAsk"
permission_mutate = "dontAsk"
allowed_tools_inspect = ["Read", "Grep", "Glob"]
`, codexPath, claudePath))
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	t.Setenv("FAKE_CLAUDE_ARTIFACTS_JSON", `{"plan.md":"# Plan\n\nImplement the handler.\n"}`)
	t.Setenv("FAKE_CODEX_ARTIFACTS_JSON", `{"notes.md":"Implemented from claude plan.\n"}`)

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Cross provider mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "claude"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["notes.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start cross-provider) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunCompleted || len(started.Phases) != 2 {
		t.Fatalf("started = %+v", started)
	}
	if started.Phases[0].Artifacts[0] != "plan.md" || started.Phases[1].Artifacts[0] != "notes.md" {
		t.Fatalf("started.Phases = %+v", started.Phases)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	planRun, err := store.GetRun(context.Background(), started.Phases[0].RunID)
	if err != nil {
		t.Fatalf("GetRun(plan): %v", err)
	}
	implementRun, err := store.GetRun(context.Background(), started.Phases[1].RunID)
	if err != nil {
		t.Fatalf("GetRun(implement): %v", err)
	}
	if planRun.Provider != ProviderClaude || implementRun.Provider != ProviderCodex {
		t.Fatalf("providers = %q/%q, want %q/%q", planRun.Provider, implementRun.Provider, ProviderClaude, ProviderCodex)
	}

	prompt := loadMissionRunPrompt(t, store, started.Phases[1].RunID)
	if !strings.Contains(prompt, "Implement the handler.") {
		t.Fatalf("implement prompt missing claude artifact:\n%s", prompt)
	}
}

func TestRunMissionStartCrossProviderDelimiterFallbackIntegration(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	config := []byte(fmt.Sprintf(`default_provider = "codex"

[execution_policy]
allow_outside_git = true

[providers.codex]
command = %q
approval = "never"
sandbox_inspect = "read-only"
sandbox_mutate = "workspace-write"

[providers.claude]
command = %q
permission_inspect = "dontAsk"
permission_mutate = "dontAsk"
allowed_tools_inspect = ["Read", "Grep", "Glob"]
`, codexPath, claudePath))
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	t.Setenv("FAKE_CLAUDE_SUMMARY_MD", "Plan summary")
	t.Setenv("FAKE_CLAUDE_ARTIFACTS_JSON", `{"plan.md":"# Plan\n\nUse provider artifacts.\n"}`)
	t.Setenv("FAKE_CODEX_ARTIFACTS_JSON", `{"notes.md":"Implemented from delimiter fallback.\n"}`)

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Cross provider delimiter fallback mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "claude"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["notes.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start cross-provider fallback) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunCompleted || len(started.Phases) != 2 {
		t.Fatalf("started = %+v", started)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, started.Phases[1].RunID)
	if !strings.Contains(prompt, "Use provider artifacts.") {
		t.Fatalf("implement prompt missing canonical artifact content:\n%s", prompt)
	}
}

func TestRunMissionStartConditionalGateReview(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Conditional review mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "conditional"
gate_command = "test ! -s '{{artifact_path:plan.md}}'"

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md":  "plan artifact\n",
				"notes.md": "implement artifact\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start conditional review) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedApproval || started.Phases[0].Status != PhaseStatusCompleted || started.Phases[1].Status != PhaseStatusPending {
		t.Fatalf("started = %+v", started)
	}
	data, err := os.ReadFile(filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", started.MissionRunID, "artifacts", "plan.md"))
	if err != nil {
		t.Fatalf("ReadFile(runtime artifact): %v", err)
	}
	if strings.TrimSpace(string(data)) != "plan artifact" {
		t.Fatalf("runtime artifact = %q", string(data))
	}
}

func TestRunMissionContinueConditionalGateFailureRetriesAndPasses(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Conditional failure mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[evaluator.phase_completion]
enabled = false

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "conditional"
gate_command = "test -f gate-ok && test -s '{{artifact_path:plan.md}}'"
gate_failure_action = "escalate"

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				run.PhaseName + ".md": run.PhaseName + " artifact\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 1 {
		t.Fatalf("Run(mission start conditional failure) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedFailure || started.Phases[0].Status != PhaseStatusCompleted {
		t.Fatalf("started = %+v", started)
	}

	if err := os.WriteFile(filepath.Join(workspaceRoot, "gate-ok"), []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile(gate-ok): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", started.MissionRunID, "Retry conditional gate"}); code != 0 {
		t.Fatalf("Run(mission continue conditional failure) code = %d, stderr=%q", code, stderr.String())
	}

	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted || len(resumed.Phases) != 2 || resumed.Phases[1].Status != PhaseStatusCompleted {
		t.Fatalf("resumed = %+v", resumed)
	}
	if resumed.Phases[0].RunID == "" || resumed.Phases[0].RunID == started.Phases[0].RunID {
		t.Fatalf("resumed phase[0] run id = %q, started = %q", resumed.Phases[0].RunID, started.Phases[0].RunID)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, resumed.Phases[0].RunID)
	if !strings.Contains(prompt, "Retry conditional gate") {
		t.Fatalf("retry prompt missing feedback:\n%s", prompt)
	}
}

func TestRunMissionContinueAdvancesForegroundRunningAcceptedBoundary(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Recover accepted boundary mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[evaluator.phase_completion]
enabled = false

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "implement"
prompt = "Implement the plan"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	_, missionHash, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(): %v", err)
	}

	now := time.Now()
	planRun := &RunRecord{
		RunID:         "run_foreground_accepted_boundary_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-time.Minute)),
		EndedAt:       nowRFC3339(now.Add(-time.Minute)),
		PromptHash:    "foreground-accepted-boundary-plan",
		MissionPath:   missionPath,
		MissionRunID:  "mr_foreground_accepted_boundary",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "plan complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "plan artifact\n",
			},
		},
	}
	if err := store.UpsertRun(context.Background(), planRun); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	createPreparedRunWithPrompt(t, store, planRun, "plan prompt")

	missionRun := &MissionRun{
		MissionRunID:           "mr_foreground_accepted_boundary",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		ExecutionWorkspaceID:   workspace.WorkspaceID,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            missionHash,
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		CreatedAt:              nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:              nowRFC3339(now.Add(-time.Minute)),
		Phases: []PhaseStatus{
			{Name: "plan", RunID: planRun.RunID, Status: PhaseStatusCompleted, Artifacts: []string{"plan.md"}},
			{Name: "implement", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), snapshot); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "implement complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "done\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(implement): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission continue foreground accepted boundary) code = %d, stderr=%q", code, stderr.String())
	}

	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted {
		t.Fatalf("resumed.Status = %q, want %q", resumed.Status, MissionRunCompleted)
	}
	if len(resumed.Phases) != 2 || resumed.Phases[1].Status != PhaseStatusCompleted || resumed.Phases[1].RunID == "" {
		t.Fatalf("resumed.Phases = %+v", resumed.Phases)
	}
	if resumed.Phases[0].RunID != planRun.RunID {
		t.Fatalf("plan run id = %q, want %q", resumed.Phases[0].RunID, planRun.RunID)
	}
}

func TestRunMissionStartDetachJSON(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Detached mission"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
`)

	var detachedMissionRunID string
	app.missionDetachRunner = func(missionRunID string) error {
		detachedMissionRunID = missionRunID
		return nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--detach", missionPath}); code != 0 {
		t.Fatalf("Run(mission start --detach) code = %d, stderr=%q", code, stderr.String())
	}

	var payload map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(detach): %v", err)
	}
	if payload["mission_run_id"] == "" || payload["mission_run_id"] != detachedMissionRunID {
		t.Fatalf("detach payload = %+v, runner = %q", payload, detachedMissionRunID)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionRun, err := store.GetMissionRun(context.Background(), payload["mission_run_id"])
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if !missionRun.Detached || missionRun.Status != MissionRunRunning || missionRun.Phases[0].Status != PhaseStatusPending {
		t.Fatalf("missionRun = %+v", missionRun)
	}
}

func TestRunMissionStartRejectsNonPhasedMission(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Legacy mission"
tasks = ["one"]
done_criteria = ["done"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stderr bytes.Buffer
	app := NewApp(&bytes.Buffer{}, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "start", missionPath}); code != 40 {
		t.Fatalf("Run(mission start legacy) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "mission does not define [[phases]]") || !strings.Contains(stderr.String(), "single-phase mission") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunMissionApproveAdvancesPausedApproval(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Approve human-approval mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "human_approval"

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["notes.md"]
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts:  map[string]string{},
		}
		switch run.PhaseName {
		case "plan":
			run.Result.Artifacts["plan.md"] = "approved plan"
		case "implement":
			run.Result.Artifacts["notes.md"] = "implementation notes"
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedApproval {
		t.Fatalf("started.Status = %q", started.Status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "approve", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission approve) code = %d, stderr=%q", code, stderr.String())
	}
	var approved MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &approved); err != nil {
		t.Fatalf("json.Unmarshal(approve): %v", err)
	}
	if approved.Status != MissionRunCompleted || len(approved.Phases) != 2 || approved.Phases[1].RunID == "" {
		t.Fatalf("approved = %+v", approved)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, approved.Phases[1].RunID)
	if !strings.Contains(prompt, "approved plan") {
		t.Fatalf("implement prompt missing artifact:\n%s", prompt)
	}
}

func TestRunMissionStartInteractiveApproveAdvancesForegroundHumanApproval(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Interactive approve mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "human_approval"

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["notes.md"]
`)

	app.stdin = strings.NewReader("a\n")
	app.missionReviewTTY = func() bool { return true }
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts:  map[string]string{},
		}
		switch run.PhaseName {
		case "plan":
			run.Result.Artifacts["plan.md"] = "approved plan"
		case "implement":
			run.Result.Artifacts["notes.md"] = "implemented"
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", missionPath}); code != 0 {
		t.Fatalf("Run(mission start interactive approve) code = %d, stderr=%q", code, stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "Human approval") || !strings.Contains(out, "Status: Completed") {
		t.Fatalf("stdout = %q", out)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := currentWorkspaceForLookupForTest()
	if err != nil {
		t.Fatalf("currentWorkspaceForLookupForTest(): %v", err)
	}
	runs, err := store.ListMissionRuns(context.Background(), workspace.WorkspaceID, 1)
	if err != nil {
		t.Fatalf("ListMissionRuns(): %v", err)
	}
	if len(runs) != 1 || runs[0].Status != MissionRunCompleted {
		t.Fatalf("runs = %+v", runs)
	}

	prompt := loadMissionRunPrompt(t, store, runs[0].Phases[1].RunID)
	if !strings.Contains(prompt, "approved plan") {
		t.Fatalf("implement prompt missing artifact:\n%s", prompt)
	}
}

func TestRunMissionStartInteractiveRejectShowsArtifactAndRerunsPhase(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Interactive reject mission"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "human_approval"
`)

	app.stdin = strings.NewReader("s\nplan.md\nr\nSimplify the data layer\nq\n")
	app.missionReviewTTY = func() bool { return true }
	planRuns := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		planRuns++
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "phase summary",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": fmt.Sprintf("plan iteration %d", planRuns),
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", missionPath}); code != 0 {
		t.Fatalf("Run(mission start interactive reject) code = %d, stderr=%q", code, stderr.String())
	}
	if planRuns != 2 {
		t.Fatalf("planRuns = %d, want 2", planRuns)
	}
	out := stdout.String()
	if !strings.Contains(out, "Artifact: plan.md") || !strings.Contains(out, "plan iteration 1") || !strings.Contains(out, "Status: Paused - Awaiting Approval") {
		t.Fatalf("stdout = %q", out)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := currentWorkspaceForLookupForTest()
	if err != nil {
		t.Fatalf("currentWorkspaceForLookupForTest(): %v", err)
	}
	runs, err := store.ListMissionRuns(context.Background(), workspace.WorkspaceID, 1)
	if err != nil {
		t.Fatalf("ListMissionRuns(): %v", err)
	}
	if len(runs) != 1 || runs[0].Status != MissionRunPausedApproval {
		t.Fatalf("runs = %+v", runs)
	}

	prompt := loadMissionRunPrompt(t, store, runs[0].Phases[0].RunID)
	if !strings.Contains(prompt, "Simplify the data layer") {
		t.Fatalf("rejected prompt missing feedback:\n%s", prompt)
	}
}

func TestRunMissionRejectRetriesPausedApprovalPhase(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Reject human-approval mission"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "human_approval"
`)

	planRuns := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		planRuns++
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "plan iteration",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedApproval {
		t.Fatalf("started.Status = %q", started.Status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "reject", "--json", started.MissionRunID, "Simplify the data layer"}); code != 0 {
		t.Fatalf("Run(mission reject) code = %d, stderr=%q", code, stderr.String())
	}
	var rejected MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &rejected); err != nil {
		t.Fatalf("json.Unmarshal(reject): %v", err)
	}
	if rejected.Status != MissionRunPausedApproval || rejected.Phases[0].RunID == "" || rejected.Phases[0].RunID == started.Phases[0].RunID {
		t.Fatalf("rejected = %+v", rejected)
	}
	if planRuns != 2 {
		t.Fatalf("planRuns = %d, want 2", planRuns)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, rejected.Phases[0].RunID)
	if !strings.Contains(prompt, "Simplify the data layer") {
		t.Fatalf("rejected prompt missing feedback:\n%s", prompt)
	}
}

func TestRunMissionContinueRetriesPausedFailure(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Continue failed mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]
`)

	implementRuns := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		implementRuns++
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		if implementRuns == 1 {
			run.TaskState = TaskNeedsInput
			run.Result = &ProviderResult{
				TaskState:  TaskNeedsInput,
				SummaryMD:  "Need more work",
				NextAction: "revise",
				Questions:  []string{"What should change?"},
			}
		} else {
			run.TaskState = TaskDone
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  "completed",
				NextAction: "none",
				Artifacts: map[string]string{
					"notes.md": "finished notes",
				},
			}
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 1 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedFailure {
		t.Fatalf("started.Status = %q", started.Status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", started.MissionRunID, "Finish the missing notes"}); code != 0 {
		t.Fatalf("Run(mission continue) code = %d, stderr=%q", code, stderr.String())
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted || resumed.Phases[0].RunID == "" {
		t.Fatalf("resumed = %+v", resumed)
	}
	if implementRuns != 2 {
		t.Fatalf("implementRuns = %d, want 2", implementRuns)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, resumed.Phases[0].RunID)
	if !strings.Contains(prompt, "Finish the missing notes") {
		t.Fatalf("continue prompt missing feedback:\n%s", prompt)
	}
}

func TestRunMissionContinueRechecksVerificationBeforeAdvancing(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Continue verification-gated mission"
tasks = ["implement"]
done_criteria = ["completed"]

[evaluator.phase_completion]
enabled = false

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[[phases]]
name = "followup"
prompt = "Use the verified notes"
provider = "codex"
mode = "inspect"
outputs = ["followup.md"]

[[verification_gates]]
name = "artifact-check"
command = "grep -q 'verified notes' {{artifact_path:notes.md}}"
failure_action = "escalate"
`)

	implementRuns := 0
	followupRuns := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		switch run.PhaseName {
		case "implement":
			implementRuns++
			content := "draft notes"
			if implementRuns > 1 {
				content = "verified notes"
			}
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  "phase complete",
				NextAction: "none",
				Artifacts: map[string]string{
					"notes.md": content,
				},
			}
		case "followup":
			followupRuns++
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  "followup complete",
				NextAction: "none",
				Artifacts: map[string]string{
					"followup.md": "completed",
				},
			}
		default:
			t.Fatalf("unexpected phase %q", run.PhaseName)
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 1 {
		t.Fatalf("Run(mission start verification retry) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start verification retry): %v", err)
	}
	if started.Status != MissionRunPausedFailure {
		t.Fatalf("started.Status = %q, want %q", started.Status, MissionRunPausedFailure)
	}
	if implementRuns != 1 || followupRuns != 0 {
		t.Fatalf("implementRuns=%d followupRuns=%d, want 1/0", implementRuns, followupRuns)
	}
	if len(started.Phases) != 2 || started.Phases[0].VerificationStatus != "escalated" {
		t.Fatalf("started phase verification = %+v", started.Phases)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", started.MissionRunID, "Fix the notes so verification passes"}); code != 0 {
		t.Fatalf("Run(mission continue verification retry) code = %d, stderr=%q", code, stderr.String())
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue verification retry): %v", err)
	}
	if resumed.Status != MissionRunCompleted {
		t.Fatalf("resumed.Status = %q, want %q", resumed.Status, MissionRunCompleted)
	}
	if implementRuns != 2 || followupRuns != 1 {
		t.Fatalf("implementRuns=%d followupRuns=%d, want 2/1", implementRuns, followupRuns)
	}
	if resumed.Phases[0].VerificationStatus != "passed" || len(resumed.Phases[0].VerificationResults) != 1 || !resumed.Phases[0].VerificationResults[0].Passed {
		t.Fatalf("resumed implement verification = %+v", resumed.Phases[0])
	}
	if resumed.Phases[1].RunID == "" {
		t.Fatalf("followup phase did not run: %+v", resumed.Phases[1])
	}
}

func TestRunMissionContinueRechecksVerificationBeforeFinalCompletion(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Final verification-gated mission"
tasks = ["implement"]
done_criteria = ["completed"]

[evaluator.phase_completion]
enabled = false

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[[verification_gates]]
name = "artifact-check"
command = "grep -q 'verified notes' {{artifact_path:notes.md}}"
failure_action = "escalate"
`)

	implementRuns := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		implementRuns++
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		content := "draft notes"
		if implementRuns > 1 {
			content = "verified notes"
		}
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "phase complete",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": content,
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 1 {
		t.Fatalf("Run(mission start final verification retry) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start final verification retry): %v", err)
	}
	if started.Status != MissionRunPausedFailure {
		t.Fatalf("started.Status = %q, want %q", started.Status, MissionRunPausedFailure)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", started.MissionRunID, "Fix the notes so verification passes"}); code != 0 {
		t.Fatalf("Run(mission continue final verification retry) code = %d, stderr=%q", code, stderr.String())
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue final verification retry): %v", err)
	}
	if resumed.Status != MissionRunCompleted {
		t.Fatalf("resumed.Status = %q, want %q", resumed.Status, MissionRunCompleted)
	}
	if implementRuns != 2 {
		t.Fatalf("implementRuns = %d, want 2", implementRuns)
	}
	if len(resumed.Phases) != 1 || resumed.Phases[0].VerificationStatus != "passed" || len(resumed.Phases[0].VerificationResults) != 1 || !resumed.Phases[0].VerificationResults[0].Passed {
		t.Fatalf("resumed phase verification = %+v", resumed.Phases)
	}
}

func TestRunMissionCheckpointPauseShowAndContinue(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Checkpoint mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[phases.checkpoint]
every_n_turns = 1
action = "review"
`)

	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		if run.ContinueOfRunID == "" {
			run.ProviderSessionID = "session-checkpoint"
			run.TaskState = TaskNeedsInput
			run.TurnCount = 1
			run.ChangedPaths = []string{"internal/validator.go", "notes.md"}
			run.Result = &ProviderResult{
				TaskState:  TaskNeedsInput,
				SummaryMD:  "checkpoint summary",
				NextAction: "continue",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(start): %v", err)
			}
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("checkpoint hook did not pause mission run")
			}
			return run, nil
		}
		run.TaskState = TaskDone
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "finished notes",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(continue): %v", err)
		}
		if hook != nil {
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if paused {
				t.Fatal("completed checkpoint continuation should not pause")
			}
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start checkpoint) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedCheckpoint || started.Phases[0].Status != PhaseStatusRunning {
		t.Fatalf("started = %+v", started)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", "--checkpoints", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show checkpoint) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if report.LatestCheckpoint == nil || report.LatestCheckpoint.Reason != "turn_interval:1" || len(report.Checkpoints) != 1 {
		t.Fatalf("report checkpoints = %+v / %+v", report.LatestCheckpoint, report.Checkpoints)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--checkpoints", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show checkpoint human) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"Checkpoint:", "completed 1 turn in this phase", "reason:", "changed paths:", "internal/validator.go", "notes.md", "summary:", "checkpoint summary"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show checkpoint output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status checkpoint human) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"Checkpoint:", "completed 1 turn in this phase"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status checkpoint output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", started.MissionRunID, "Use the shared validator"}); code != 0 {
		t.Fatalf("Run(mission continue checkpoint) code = %d, stderr=%q", code, stderr.String())
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted || resumed.Phases[0].RunID == "" || resumed.Phases[0].RunID == started.Phases[0].RunID {
		t.Fatalf("resumed = %+v", resumed)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, resumed.Phases[0].RunID)
	if !strings.Contains(prompt, "Checkpoint Steering") || !strings.Contains(prompt, "Use the shared validator") {
		t.Fatalf("checkpoint continue prompt missing steering:\n%s", prompt)
	}
	reportPath := rundir.CheckpointsJSONLPath(store.MissionRunDir(resumed.WorkspaceID, resumed.MissionRunID))
	checkpoints, err := missionpkg.ReadCheckpoints(reportPath)
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 || checkpoints[0].UserResponse != "continue" || checkpoints[0].UserFeedback != "Use the shared validator" {
		t.Fatalf("checkpoints = %+v", checkpoints)
	}
}

func TestRunMissionStartAppliesCheckpointEveryFlag(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Checkpoint by CLI flag"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]
`)

	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		run.ProviderSessionID = "session-checkpoint-flag"
		run.TaskState = TaskNeedsInput
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "checkpoint summary",
			NextAction: "continue",
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(start): %v", err)
		}
		paused, err := hook(ctx, store, run)
		if err != nil {
			return nil, err
		}
		if !paused {
			t.Fatal("checkpoint flag did not pause mission run")
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--checkpoint-every", "1", missionPath}); code != 0 {
		t.Fatalf("Run(mission start checkpoint flag) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedCheckpoint || started.CheckpointSeq != 1 {
		t.Fatalf("started = %+v", started)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	reportPath := rundir.CheckpointsJSONLPath(store.MissionRunDir(started.WorkspaceID, started.MissionRunID))
	checkpoints, err := missionpkg.ReadCheckpoints(reportPath)
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 || checkpoints[0].Reason != "turn_interval:1" || checkpoints[0].Action != "review" {
		t.Fatalf("checkpoints = %+v", checkpoints)
	}
}

func TestRunMissionNotifyCheckpointContinuesAndNotifies(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Notify-only checkpoint"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[phases.checkpoint]
every_n_turns = 1
action = "notify"
`)

	envPath := filepath.Join(t.TempDir(), "checkpoint-notify.env")
	notifyPath := writeExecutableScript(t, t.TempDir(), "notify-checkpoint", "#!/bin/sh\nenv > '"+envPath+"'\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(fmt.Sprintf(`
[execution_policy]
allow_outside_git = true

[providers.codex]

[ui]
notify_level = "verbose"
notify_command = %q
`, notifyPath)), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		run.ProviderSessionID = "session-checkpoint-notify"
		run.TaskState = TaskNeedsInput
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "checkpoint summary",
			NextAction: "continue",
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(checkpoint): %v", err)
		}
		paused, err := hook(ctx, store, run)
		if err != nil {
			return nil, err
		}
		if paused {
			t.Fatal("notify checkpoint paused mission run")
		}

		run.TaskState = TaskDone
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "finished notes",
			},
		}
		run.UpdatedAt = nowRFC3339(time.Now())
		run.EndedAt = run.UpdatedAt
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(done): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start notify checkpoint) code = %d, stderr=%q", code, stderr.String())
	}
	var completed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &completed); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if completed.Status != MissionRunCompleted || len(completed.Phases) != 1 || len(completed.Phases[0].Artifacts) != 1 {
		t.Fatalf("completed = %+v", completed)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	reportPath := rundir.CheckpointsJSONLPath(store.MissionRunDir(completed.WorkspaceID, completed.MissionRunID))
	checkpoints, err := missionpkg.ReadCheckpoints(reportPath)
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 || checkpoints[0].Action != "notify" || checkpoints[0].Reason != "turn_interval:1" {
		t.Fatalf("checkpoints = %+v", checkpoints)
	}

	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	envText := string(envData)
	for _, needle := range []string{
		"ORXTR_NOTIFY_KIND=info",
		"ORXTR_CHECKPOINT_ACTION=notify",
		"ORXTR_CHECKPOINT_REASON=turn_interval:1",
		"ORXTR_MISSION_PHASE_NAME=implement",
	} {
		if !strings.Contains(envText, needle) {
			t.Fatalf("checkpoint notification env missing %q:\n%s", needle, envText)
		}
	}

	events, err := os.ReadFile(store.PathsForRun(&RunRecord{
		WorkspaceID: completed.WorkspaceID,
		RunID:       completed.Phases[0].RunID,
	}).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	if strings.Contains(string(events), "notification.sent") || strings.Contains(string(events), "notification.failed") {
		t.Fatalf("checkpoint notify unexpectedly wrote run notification events:\n%s", string(events))
	}
}

func TestRunMissionAbortFromPausedCheckpoint(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Checkpoint abort mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"

[phases.checkpoint]
every_n_turns = 1
action = "review"
`)

	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		run.ProviderSessionID = "session-checkpoint-abort"
		run.TaskState = TaskNeedsInput
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "checkpoint summary",
			NextAction: "continue",
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(start): %v", err)
		}
		paused, err := hook(ctx, store, run)
		if err != nil {
			return nil, err
		}
		if !paused {
			t.Fatal("checkpoint hook did not pause mission run")
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start checkpoint abort) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedCheckpoint {
		t.Fatalf("started.Status = %q", started.Status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "abort", "--json", started.MissionRunID}); code != 1 {
		t.Fatalf("Run(mission abort paused_checkpoint) code = %d, stderr=%q", code, stderr.String())
	}
	var aborted MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &aborted); err != nil {
		t.Fatalf("json.Unmarshal(abort): %v", err)
	}
	if aborted.Status != MissionRunFailed || aborted.Phases[0].Status != PhaseStatusFailed {
		t.Fatalf("aborted = %+v", aborted)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	checkpoints, err := missionpkg.ReadCheckpoints(rundir.CheckpointsJSONLPath(store.MissionRunDir(aborted.WorkspaceID, aborted.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(checkpoints) != 1 || checkpoints[0].UserResponse != "abort" {
		t.Fatalf("checkpoints = %+v", checkpoints)
	}
}

func TestRunMissionDriftPauseShowAndContinue(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Drift mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[phases.drift]
enabled = true
evaluate_every_n_turns = 1
mode = "gate"
action = "pause"
max_drift_score = 4

[[phases.drift.gates]]
name = "scope_check"
command = "printf 21"
max_value = 20
message = "Too many files changed"
`)

	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		if run.ContinueOfRunID == "" {
			run.ProviderSessionID = "session-drift"
			run.TaskState = TaskNeedsInput
			run.TurnCount = 1
			run.ChangedPaths = []string{"cmd/server/main.go", "internal/auth/service.go"}
			run.Result = &ProviderResult{
				TaskState:  TaskNeedsInput,
				SummaryMD:  "working on too much scope",
				NextAction: "continue",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(start): %v", err)
			}
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("drift hook did not pause mission run")
			}
			return run, nil
		}
		run.TaskState = TaskDone
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "finished notes",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(continue): %v", err)
		}
		if hook != nil {
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if paused {
				t.Fatal("completed drift continuation should not pause")
			}
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start drift) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedDrift || started.Phases[0].Status != PhaseStatusRunning {
		t.Fatalf("started = %+v", started)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", "--drift", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show drift) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if report.LatestDrift == nil || report.LatestDrift.Result == nil || report.LatestDrift.Result.Explanation != "Too many files changed" || len(report.Drifts) != 1 {
		t.Fatalf("report drift = %+v / %+v", report.LatestDrift, report.Drifts)
	}
	if !strings.Contains(report.ActionHint, "--accept-suggestion") {
		t.Fatalf("report.ActionHint = %q", report.ActionHint)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--drift", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show drift human) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"Drift:", "explanation:", "Too many files changed", "concerns:", "recommended_action: steer", "steering suggestion:", "gate results:", "scope_check: failed (value=21)"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show drift output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", started.MissionRunID, "Focus on the requested endpoint only"}); code != 0 {
		t.Fatalf("Run(mission continue drift) code = %d, stderr=%q", code, stderr.String())
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted || resumed.Phases[0].RunID == "" || resumed.Phases[0].RunID == started.Phases[0].RunID {
		t.Fatalf("resumed = %+v", resumed)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, resumed.Phases[0].RunID)
	if !strings.Contains(prompt, "Drift Correction") || !strings.Contains(prompt, "Too many files changed") || !strings.Contains(prompt, "Focus on the requested endpoint only") {
		t.Fatalf("drift continue prompt missing steering:\n%s", prompt)
	}
}

func TestRunMissionNotifyDriftContinuesAndNotifies(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Notify-only drift"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[phases.drift]
enabled = true
evaluate_every_n_turns = 1
mode = "gate"
action = "notify"
max_drift_score = 4

[[phases.drift.gates]]
name = "scope_check"
command = "printf 21"
max_value = 20
message = "Too many files changed"
`)

	envPath := filepath.Join(t.TempDir(), "drift-notify.env")
	notifyPath := writeExecutableScript(t, t.TempDir(), "notify-drift", "#!/bin/sh\nenv > '"+envPath+"'\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(fmt.Sprintf(`
[execution_policy]
allow_outside_git = true

[providers.codex]

[ui]
notify_level = "verbose"
notify_command = %q
`, notifyPath)), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		run.ProviderSessionID = "session-drift-notify"
		run.TaskState = TaskNeedsInput
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "working on too much scope",
			NextAction: "continue",
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(drift): %v", err)
		}
		paused, err := hook(ctx, store, run)
		if err != nil {
			return nil, err
		}
		if paused {
			t.Fatal("notify drift paused mission run")
		}

		run.TaskState = TaskDone
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "finished notes",
			},
		}
		run.UpdatedAt = nowRFC3339(time.Now())
		run.EndedAt = run.UpdatedAt
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(done): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start notify drift) code = %d, stderr=%q", code, stderr.String())
	}
	var completed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &completed); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if completed.Status != MissionRunCompleted || len(completed.Phases) != 1 || len(completed.Phases[0].Artifacts) != 1 {
		t.Fatalf("completed = %+v", completed)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	reportPath := rundir.DriftJSONLPath(store.MissionRunDir(completed.WorkspaceID, completed.MissionRunID))
	drifts, err := missionpkg.ReadDriftRecords(reportPath)
	if err != nil {
		t.Fatalf("ReadDriftRecords(): %v", err)
	}
	if len(drifts) != 1 || drifts[0].ActionTaken != "notify" || drifts[0].Result == nil || drifts[0].Result.Explanation != "Too many files changed" {
		t.Fatalf("drifts = %+v", drifts)
	}

	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	envText := string(envData)
	for _, needle := range []string{
		"ORXTR_NOTIFY_KIND=info",
		"ORXTR_DRIFT_ACTION=notify",
		"ORXTR_DRIFT_CLASSIFICATION=major_drift",
		"ORXTR_MISSION_PHASE_NAME=implement",
	} {
		if !strings.Contains(envText, needle) {
			t.Fatalf("drift notification env missing %q:\n%s", needle, envText)
		}
	}

	events, err := os.ReadFile(store.PathsForRun(&RunRecord{
		WorkspaceID: completed.WorkspaceID,
		RunID:       completed.Phases[0].RunID,
	}).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	if strings.Contains(string(events), "notification.sent") || strings.Contains(string(events), "notification.failed") {
		t.Fatalf("drift notify unexpectedly wrote run notification events:\n%s", string(events))
	}
}

func TestRunMissionStartWithDriftFlagsUsesEvaluatorProvider(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Implicit drift mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]
`)

	var evaluatorRuns []string
	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		if run.IsDriftEvaluation {
			evaluatorRuns = append(evaluatorRuns, run.Provider)
			run.Model = "gpt-5.4"
			run.ObservedModel = "gpt-5.4"
			run.StartedAt = now
			run.InputTokens = 220
			run.OutputTokens = 70
			run.TaskState = TaskDone
			run.EndedAt = now
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  `{"drift_score":4,"classification":"major_drift","explanation":"The run is broadening scope into auth refactoring.","specific_concerns":["Touches unrelated auth files"],"recommended_action":"steer","steering_suggestion":"Focus only on the requested endpoint.","confidence":0.91}`,
				NextAction: "none",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(eval): %v", err)
			}
			return run, nil
		}
		run.ProviderSessionID = "session-implicit-drift"
		run.TaskState = TaskNeedsInput
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "Refactoring auth before endpoint work",
			NextAction: "continue",
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(main): %v", err)
		}
		paused, err := hook(ctx, store, run)
		if err != nil {
			return nil, err
		}
		if !paused {
			t.Fatal("implicit drift hook did not pause mission run")
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--drift-check", "--drift-every", "1", "--drift-evaluator", "claude", missionPath}); code != 0 {
		t.Fatalf("Run(mission start implicit drift) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedDrift {
		t.Fatalf("started.Status = %q, want %q", started.Status, MissionRunPausedDrift)
	}
	if len(evaluatorRuns) != 1 || evaluatorRuns[0] != ProviderClaude {
		t.Fatalf("evaluatorRuns = %+v, want [%q]", evaluatorRuns, ProviderClaude)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	drifts, err := missionpkg.ReadDriftRecords(rundir.DriftJSONLPath(store.MissionRunDir(started.WorkspaceID, started.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadDriftRecords(): %v", err)
	}
	if len(drifts) != 1 || drifts[0].EvaluatorProvider != ProviderClaude || drifts[0].EvaluatorRunID == "" {
		t.Fatalf("drifts = %+v", drifts)
	}
	if drifts[0].EvaluatorModel != "gpt-5.4" || drifts[0].InputTokens != 220 || drifts[0].OutputTokens != 70 {
		t.Fatalf("drift evaluator metadata = %+v", drifts[0])
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--drift", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show implicit drift) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"evaluator_model: gpt-5.4", "tokens: in=220 out=70"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionContinueAcceptsDriftSuggestion(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Evaluator drift mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[phases.drift]
enabled = true
evaluate_every_n_turns = 1
mode = "cross"
action = "pause"
max_drift_score = 4
`)

	const suggestion = "Focus only on the requested endpoint."
	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		if run.IsDriftEvaluation {
			run.TaskState = TaskDone
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  `{"drift_score":4,"classification":"major_drift","explanation":"The run is broadening scope into auth refactoring.","specific_concerns":["Touches unrelated auth files"],"recommended_action":"steer","steering_suggestion":"` + suggestion + `","confidence":0.91}`,
				NextAction: "none",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(eval): %v", err)
			}
			return run, nil
		}
		if run.ContinueOfRunID == "" {
			run.ProviderSessionID = "session-drift-accept"
			run.TaskState = TaskNeedsInput
			run.TurnCount = 1
			run.Result = &ProviderResult{
				TaskState:  TaskNeedsInput,
				SummaryMD:  "Refactoring auth before endpoint work",
				NextAction: "continue",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(start): %v", err)
			}
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("drift evaluator hook did not pause mission run")
			}
			return run, nil
		}
		run.TaskState = TaskDone
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "finished notes",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(continue): %v", err)
		}
		if hook != nil {
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if paused {
				t.Fatal("completed drift continuation should not pause")
			}
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start evaluator drift) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", "--accept-suggestion", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission continue --accept-suggestion) code = %d, stderr=%q", code, stderr.String())
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted {
		t.Fatalf("resumed = %+v", resumed)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, resumed.Phases[0].RunID)
	if !strings.Contains(prompt, "Suggested correction") || !strings.Contains(prompt, suggestion) {
		t.Fatalf("accepted drift prompt missing suggestion:\n%s", prompt)
	}
	if strings.Contains(prompt, "User feedback:") {
		t.Fatalf("accepted drift prompt should not render user feedback:\n%s", prompt)
	}

	previousRun, err := store.GetRun(context.Background(), started.Phases[0].RunID)
	if err != nil {
		t.Fatalf("GetRun(previous): %v", err)
	}
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(previousRun).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) == 0 || decisions[len(decisions)-1].Response != "drift_accept_suggestion" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestRunMissionContinueIgnoreDriftOmitsSuggestion(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Ignore drift mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[phases.drift]
enabled = true
evaluate_every_n_turns = 1
mode = "cross"
action = "pause"
max_drift_score = 4
`)

	const suggestion = "Focus only on the requested endpoint."
	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		if run.IsDriftEvaluation {
			run.TaskState = TaskDone
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  `{"drift_score":4,"classification":"major_drift","explanation":"The run is broadening scope into auth refactoring.","specific_concerns":["Touches unrelated auth files"],"recommended_action":"steer","steering_suggestion":"` + suggestion + `","confidence":0.91}`,
				NextAction: "none",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(eval): %v", err)
			}
			return run, nil
		}
		if run.ContinueOfRunID == "" {
			run.ProviderSessionID = "session-drift-ignore"
			run.TaskState = TaskNeedsInput
			run.TurnCount = 1
			run.Result = &ProviderResult{
				TaskState:  TaskNeedsInput,
				SummaryMD:  "Refactoring auth before endpoint work",
				NextAction: "continue",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(start): %v", err)
			}
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("drift evaluator hook did not pause mission run")
			}
			return run, nil
		}
		run.TaskState = TaskDone
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "finished notes",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(continue): %v", err)
		}
		if hook != nil {
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if paused {
				t.Fatal("completed drift continuation should not pause")
			}
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start ignore drift) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", "--ignore-drift", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission continue --ignore-drift) code = %d, stderr=%q", code, stderr.String())
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted {
		t.Fatalf("resumed = %+v", resumed)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	prompt := loadMissionRunPrompt(t, store, resumed.Phases[0].RunID)
	if strings.Contains(prompt, "Suggested correction") || strings.Contains(prompt, suggestion) {
		t.Fatalf("ignored drift prompt should not include evaluator suggestion:\n%s", prompt)
	}

	previousRun, err := store.GetRun(context.Background(), started.Phases[0].RunID)
	if err != nil {
		t.Fatalf("GetRun(previous): %v", err)
	}
	decisions, err := missionpkg.ReadDecisions(store.PathsForRun(previousRun).DecisionsJSONL)
	if err != nil {
		t.Fatalf("ReadDecisions(): %v", err)
	}
	if len(decisions) == 0 || decisions[len(decisions)-1].Response != "drift_ignore" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestRunMissionSkipAdvancesAfterPausedFailure(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Skip failed phase"
tasks = ["implement", "finalize"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"

[[phases]]
name = "finalize"
prompt = "Finalize"
provider = "codex"
mode = "inspect"
outputs = ["summary.md"]
`)

	implementRuns := 0
	finalizeRuns := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		switch run.PhaseName {
		case "implement":
			implementRuns++
			run.TaskState = TaskNeedsInput
			run.Result = &ProviderResult{
				TaskState:  TaskNeedsInput,
				SummaryMD:  "Need a decision",
				NextAction: "wait",
				Questions:  []string{"What now?"},
			}
		case "finalize":
			finalizeRuns++
			run.TaskState = TaskDone
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  "completed",
				NextAction: "none",
				Artifacts: map[string]string{
					"summary.md": "final summary",
				},
			}
		default:
			t.Fatalf("unexpected phase %q", run.PhaseName)
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 1 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedFailure {
		t.Fatalf("started.Status = %q", started.Status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "skip", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission skip) code = %d, stderr=%q", code, stderr.String())
	}
	var skipped MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &skipped); err != nil {
		t.Fatalf("json.Unmarshal(skip): %v", err)
	}
	if skipped.Status != MissionRunCompleted {
		t.Fatalf("skipped.Status = %q", skipped.Status)
	}
	if skipped.Phases[0].Status != PhaseStatusSkipped || skipped.Phases[1].Status != PhaseStatusCompleted {
		t.Fatalf("skipped.Phases = %+v", skipped.Phases)
	}
	if implementRuns != 1 || finalizeRuns != 1 {
		t.Fatalf("implementRuns=%d finalizeRuns=%d", implementRuns, finalizeRuns)
	}
}

func TestRunMissionAbortMarksPausedMissionFailed(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Abort paused mission"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
gate = "human_approval"
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "plan",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if started.Status != MissionRunPausedApproval {
		t.Fatalf("started.Status = %q", started.Status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "abort", "--json", started.MissionRunID}); code != 1 {
		t.Fatalf("Run(mission abort) code = %d, stderr=%q", code, stderr.String())
	}
	var aborted MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &aborted); err != nil {
		t.Fatalf("json.Unmarshal(abort): %v", err)
	}
	if aborted.Status != MissionRunFailed {
		t.Fatalf("aborted.Status = %q", aborted.Status)
	}
}

func TestRunMissionStatusSurfacesInterruptedPhaseWithoutPausing(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Recover interrupted mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_mission_recover_status",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "recover-status",
		MissionPath:   missionPath,
		MissionRunID:  "mr_recover_status",
		PhaseIndex:    0,
		PhaseName:     "implement",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_recover_status",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status recover) code = %d, stderr=%q", code, stderr.String())
	}
	var recovered MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &recovered); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if recovered.Status != MissionRunRunning || recovered.Phases[0].Status != PhaseStatusRunning {
		t.Fatalf("recovered = %+v", recovered)
	}
	if !slices.Contains(recovered.Warnings, "read recovery found an interrupted phase run; mission state was left unchanged") {
		t.Fatalf("Warnings = %#v", recovered.Warnings)
	}
}

func TestRunMissionStatusSurfacesMissingCurrentRunWithoutPausing(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Recover missing mission run"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_recover_missing_run",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status missing run) code = %d, stderr=%q", code, stderr.String())
	}
	var recovered MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &recovered); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if recovered.Status != MissionRunRunning || recovered.Phases[0].Status != PhaseStatusRunning || recovered.PendingAction != "" {
		t.Fatalf("recovered = %+v", recovered)
	}
	if !slices.Contains(recovered.Warnings, "read recovery detected a missing phase run record; mission state was left unchanged") {
		t.Fatalf("Warnings = %#v", recovered.Warnings)
	}
}

func TestRunMissionStatusFollowsContinuationLeafBeforeRecovery(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Follow continuation leaf"
tasks = ["theme"]
done_criteria = ["completed"]

[[phases]]
name = "theme"
prompt = "Theme"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	parent := &RunRecord{
		RunID:             "run_parent_continue",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		Provider:          ProviderCodex,
		Mode:              ModeInspect,
		RuntimeState:      RuntimeCompleted,
		TaskState:         TaskNeedsInput,
		ContinuedByRunID:  "run_child_continue",
		CreatedAt:         nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:         nowRFC3339(time.Now().Add(-2 * time.Minute)),
		EndedAt:           nowRFC3339(time.Now().Add(-2 * time.Minute)),
		PromptHash:        "parent-continue",
		MissionPath:       missionPath,
		MissionRunID:      "mr_continue_leaf",
		PhaseIndex:        0,
		PhaseName:         "theme",
		ProviderSessionID: "session-parent",
		Result: &ProviderResult{
			TaskState: TaskNeedsInput,
			SummaryMD: "need theme choice",
			Questions: []string{"Which theme should I use?"},
		},
	}
	child := &RunRecord{
		RunID:             "run_child_continue",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspace.WorkspaceRoot,
		Provider:          ProviderCodex,
		Mode:              ModeInspect,
		RuntimeState:      RuntimeRunning,
		TaskState:         TaskInProgress,
		SupervisorPID:     os.Getpid(),
		ProviderSessionID: "session-parent",
		ContinueOfRunID:   parent.RunID,
		CreatedAt:         nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:         nowRFC3339(time.Now()),
		LastEventAt:       nowRFC3339(time.Now()),
		PromptHash:        "child-continue",
		MissionPath:       missionPath,
		MissionRunID:      "mr_continue_leaf",
		PhaseIndex:        0,
		PhaseName:         "theme",
	}
	if err := store.UpsertRun(context.Background(), parent); err != nil {
		t.Fatalf("UpsertRun(parent): %v", err)
	}
	if err := store.UpsertRun(context.Background(), child); err != nil {
		t.Fatalf("UpsertRun(child): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_continue_leaf",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		SupervisorPID: os.Getpid(),
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "theme",
			RunID:  parent.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status continuation leaf) code = %d, stderr=%q", code, stderr.String())
	}
	var recovered MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &recovered); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if recovered.Status != MissionRunRunning {
		t.Fatalf("status = %q, want %q", recovered.Status, MissionRunRunning)
	}
	if recovered.Phases[0].RunID != child.RunID {
		t.Fatalf("phase run id = %q, want %q", recovered.Phases[0].RunID, child.RunID)
	}
	if recovered.Phases[0].Status != PhaseStatusRunning {
		t.Fatalf("phase status = %q, want %q", recovered.Phases[0].Status, PhaseStatusRunning)
	}
}

func TestRunMissionStatusShowsAuthHintForPausedFailure(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Recover auth failure"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_auth_failure",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeFailed,
		TaskState:     TaskRetryable,
		ErrorCode:     CodeProviderAuthRequired,
		ErrorMessage:  "Codex authentication failed during execution: sign in again with `codex auth`, then retry the run.",
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "hash_auth_failure",
		MissionPath:   missionPath,
		MissionRunID:  "mr_auth_failure",
		PhaseIndex:    0,
		PhaseName:     "implement",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.WriteFile(paths.StderrLog, []byte("auth refresh failed\nrefresh_token_reused\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stderr): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_auth_failure",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedFailure,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusFailed,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json auth failure) code = %d, stderr=%q", code, stderr.String())
	}
	var payload struct {
		MissionRun
		ActionHint          string `json:"action_hint"`
		CurrentErrorCode    string `json:"current_error_code"`
		CurrentErrorMessage string `json:"current_error_message"`
		CurrentStderrTail   string `json:"current_stderr_tail"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(status auth failure): %v", err)
	}
	if payload.Status != MissionRunPausedFailure {
		t.Fatalf("payload.Status = %q", payload.Status)
	}
	if !strings.Contains(payload.ActionHint, "codex auth") {
		t.Fatalf("payload.ActionHint = %q", payload.ActionHint)
	}
	if payload.CurrentErrorCode != CodeProviderAuthRequired {
		t.Fatalf("payload.CurrentErrorCode = %q", payload.CurrentErrorCode)
	}
	if !strings.Contains(payload.CurrentErrorMessage, "sign in again") {
		t.Fatalf("payload.CurrentErrorMessage = %q", payload.CurrentErrorMessage)
	}
	if !strings.Contains(payload.CurrentStderrTail, "refresh_token_reused") {
		t.Fatalf("payload.CurrentStderrTail = %q", payload.CurrentStderrTail)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status auth failure) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Action: re-login with `codex auth` first",
		"Current error code: E_PROVIDER_AUTH_REQUIRED",
		"Codex authentication failed during execution",
		"current_stderr:",
		"refresh_token_reused",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status auth output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionStatusShowsBlockedSummaryFallback(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Show blocked summary fallback"
tasks = ["implement"]
done_criteria = ["blocked reason is visible"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "claude"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_blocked_summary_fallback",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderClaude,
		Mode:          ModeMutate,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskBlocked,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "blocked-summary-fallback",
		MissionPath:   missionPath,
		MissionRunID:  "mr_blocked_summary_fallback",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &ProviderResult{
			TaskState:  TaskBlocked,
			SummaryMD:  "file modification tools (Edit, Write, Bash) denied by permission policy",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_blocked_summary_fallback",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedFailure,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusFailed,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json blocked summary) code = %d, stderr=%q", code, stderr.String())
	}
	var payload struct {
		CurrentErrorMessage string `json:"current_error_message"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(status blocked summary): %v", err)
	}
	if !strings.Contains(payload.CurrentErrorMessage, "file modification tools") {
		t.Fatalf("payload.CurrentErrorMessage = %q", payload.CurrentErrorMessage)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status blocked summary) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"current_error:",
		"file modification tools (Edit, Write, Bash) denied by permission policy",
		"Reason: blocked - file modification tools (Edit, Write, Bash) denied by permission policy",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status blocked summary output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionContinueRestartsDetachedRunningMission(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Restart detached mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_detached_restart",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "detached-restart",
		MissionPath:   missionPath,
		MissionRunID:  "mr_detached_restart",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "done",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_detached_restart",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		Detached:      true,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var restartedMissionRunID string
	app.missionDetachRunner = func(missionRunID string) error {
		restartedMissionRunID = missionRunID
		return nil
	}

	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission continue detached restart) code = %d, stderr=%q", code, stderr.String())
	}

	var payload map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(detached restart): %v", err)
	}
	if payload["mission_run_id"] != missionRun.MissionRunID || restartedMissionRunID != missionRun.MissionRunID {
		t.Fatalf("payload = %+v, restarted = %q", payload, restartedMissionRunID)
	}

	reloaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if reloaded.PendingAction != "" || reloaded.PendingFeedback != "" {
		t.Fatalf("reloaded = %+v", reloaded)
	}
}

func TestRunMissionContinueRecoversInterruptedPhaseAndRetries(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Recover and continue mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_mission_recover_continue",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "recover-continue",
		MissionPath:   missionPath,
		MissionRunID:  "mr_recover_continue",
		PhaseIndex:    0,
		PhaseName:     "implement",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_recover_continue",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	retries := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		retries++
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "recovered",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "done",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", missionRun.MissionRunID, "Retry after recovery"}); code != 0 {
		t.Fatalf("Run(mission continue recover) code = %d, stderr=%q", code, stderr.String())
	}
	if retries != 1 {
		t.Fatalf("retries = %d, want 1", retries)
	}
	var resumed MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &resumed); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if resumed.Status != MissionRunCompleted || resumed.Phases[0].RunID == "" || resumed.Phases[0].RunID == run.RunID {
		t.Fatalf("resumed = %+v", resumed)
	}
	prompt := loadMissionRunPrompt(t, store, resumed.Phases[0].RunID)
	if !strings.Contains(prompt, "Retry after recovery") {
		t.Fatalf("continue prompt missing recovery feedback:\n%s", prompt)
	}
}

func TestRecoverMissionRunForReadResumesStalePhaseHandoff(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Resume stale handoff"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "implement"
prompt = "Implement from {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
`)
	codexPath := writeFakeCodexScript(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
default_provider = "codex"

[execution_policy]
allow_outside_git = true

[providers.codex]
command = "`+codexPath+`"
approval = "never"
sandbox_inspect = "read-only"
sandbox_mutate = "workspace-write"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	runPlan := &RunRecord{
		RunID:         "run_plan_handoff",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		EndedAt:       "2026-03-21T00:00:00Z",
		PromptHash:    "hash_plan_handoff",
		MissionPath:   missionPath,
		MissionRunID:  "mr_handoff_recovery",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "completed plan",
		},
	}
	if err := store.UpsertRun(context.Background(), runPlan); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	if _, err := missionpkg.WriteRunArtifact(store, runPlan, "plan.md", []byte("saved plan"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(plan): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_handoff_recovery",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_handoff_recovery",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		TransitionState:        schema.MissionTransitionPhaseHandoffPending,
		TransitionUpdatedAt:    nowRFC3339(time.Now().Add(-2 * missionReadRecoveryTransitionGrace)),
		CreatedAt:              nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:              nowRFC3339(time.Now().Add(-time.Minute)),
		Phases: []PhaseStatus{
			{Name: "plan", RunID: runPlan.RunID, Status: PhaseStatusCompleted, Artifacts: []string{"plan.md"}},
			{Name: "implement", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	manifest := missionpkg.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", runPlan.RunID)
	if err := missionpkg.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}

	mission, _, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), mission); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	recovered, err := recoverMissionRunForRead(context.Background(), store, missionRun)
	if err != nil {
		t.Fatalf("recoverMissionRunForRead(): %v", err)
	}
	if recovered.Status != MissionRunCompleted {
		t.Fatalf("recovered.Status = %q", recovered.Status)
	}
	if recovered.RecoveryReason != schema.MissionRecoveryReasonStaleSupervisorHandoff {
		t.Fatalf("RecoveryReason = %q", recovered.RecoveryReason)
	}
	if recovered.TransitionState != "" {
		t.Fatalf("TransitionState = %q, want cleared", recovered.TransitionState)
	}
	if recovered.Phases[1].RunID == "" || recovered.Phases[1].Status != PhaseStatusCompleted {
		t.Fatalf("phase 2 = %+v", recovered.Phases[1])
	}
}

func TestAdoptCompletedRecoveryMissionContinuesParentMission(t *testing.T) {
	workspaceRoot, _, app, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Recovery adoption workspace"
tasks = ["review", "fix"]
done_criteria = ["completed"]

[[phases]]
name = "placeholder"
prompt = "Placeholder"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	parentMissionPath := filepath.Join(workspaceRoot, "parent.toml")
	if err := os.WriteFile(parentMissionPath, []byte(`
goal = "Parent mission"
tasks = ["review", "fix"]
done_criteria = ["completed"]

[[phases]]
name = "review"
prompt = "Review"
provider = "codex"
mode = "inspect"
outputs = ["review.md"]

[[phases]]
name = "fix"
prompt = "Fix from {{artifact:review.md}}"
provider = "codex"
mode = "inspect"
inputs = ["review.md"]
outputs = ["fix.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(parent mission): %v", err)
	}
	parentMission, parentHash, err := missionpkg.LoadAndValidate(parentMissionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(parent): %v", err)
	}
	parentRun, err := phasepkg.PrepareMissionRun(context.Background(), store, phasepkg.ExecuteInput{
		Mission:     parentMission,
		MissionPath: parentMissionPath,
		MissionHash: parentHash,
		Config:      DefaultConfig(),
		Workspace:   workspace,
	}, phasepkg.ExecutorDeps{
		Now:             timeNow,
		NewMissionRunID: NewMissionRunID,
	})
	if err != nil {
		t.Fatalf("PrepareMissionRun(parent): %v", err)
	}
	parentRun.Status = MissionRunPausedFailure
	parentRun.CurrentPhase = 0
	parentRun.Phases[0].Status = PhaseStatusFailed
	parentRun.Phases[0].RunID = "run_parent_review_failed"
	parentRun.Phases[1].Status = PhaseStatusPending
	if err := store.UpsertMissionRun(context.Background(), parentRun); err != nil {
		t.Fatalf("UpsertMissionRun(parent): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(parentRun.WorkspaceID, parentRun.MissionRunID)), parentMission); err != nil {
		t.Fatalf("WriteMissionSnapshot(parent): %v", err)
	}

	childRunRecord := &RunRecord{
		RunID:         "run_child_recovery_review",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "hash_child_recovery_review",
		MissionPath:   filepath.Join(workspaceRoot, "child.toml"),
		MissionRunID:  "mr_child_recovery",
		PhaseIndex:    0,
		PhaseName:     "review_recovery",
		Result: &ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "recovery review complete",
		},
	}
	if err := store.UpsertRun(context.Background(), childRunRecord); err != nil {
		t.Fatalf("UpsertRun(child): %v", err)
	}
	if _, err := missionpkg.WriteRunArtifact(store, childRunRecord, "review.md", []byte("recovered review"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(child): %v", err)
	}

	childMissionPath := filepath.Join(workspaceRoot, "child.toml")
	if err := os.WriteFile(childMissionPath, []byte(fmt.Sprintf(`
goal = "Recovery mission"
tasks = ["recover review"]
done_criteria = ["completed"]

[recovery]
parent_mission_run_id = "%s"
parent_phase_index = 0
artifact = "review.md"
purpose = "review_recovery"

[[phases]]
name = "review_recovery"
prompt = "Recover the review artifact"
provider = "codex"
mode = "inspect"
outputs = ["review.md"]
`, parentRun.MissionRunID)), 0o600); err != nil {
		t.Fatalf("WriteFile(child mission): %v", err)
	}
	childMission, childHash, err := missionpkg.LoadAndValidate(childMissionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(child): %v", err)
	}
	childMissionRun := &MissionRun{
		MissionRunID:           "mr_child_recovery",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            childMissionPath,
		MissionHash:            childHash,
		CurrentPhase:           0,
		Status:                 MissionRunCompleted,
		CreatedAt:              nowRFC3339(time.Now()),
		UpdatedAt:              nowRFC3339(time.Now()),
		CompletedAt:            nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:      "review_recovery",
			RunID:     childRunRecord.RunID,
			Status:    PhaseStatusCompleted,
			Artifacts: []string{"review.md"},
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), childMissionRun); err != nil {
		t.Fatalf("UpsertMissionRun(child): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(childMissionRun.WorkspaceID, childMissionRun.MissionRunID)), childMission); err != nil {
		t.Fatalf("WriteMissionSnapshot(child): %v", err)
	}
	childManifest := missionpkg.NewArtifactManifest(childMissionRun.MissionRunID)
	childManifest.Set("review.md", childRunRecord.RunID)
	if err := missionpkg.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(childMissionRun.WorkspaceID, childMissionRun.MissionRunID)), childManifest); err != nil {
		t.Fatalf("WriteArtifactManifest(child): %v", err)
	}

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		completed := *run
		completed.RuntimeState = RuntimeCompleted
		completed.TaskState = TaskDone
		completed.UpdatedAt = nowRFC3339(time.Now())
		completed.EndedAt = completed.UpdatedAt
		completed.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "fix completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"fix.md": "done",
			},
		}
		if err := store.UpsertRun(ctx, &completed); err != nil {
			t.Fatalf("UpsertRun(fix): %v", err)
		}
		return &completed, nil
	}

	if _, err := app.adoptCompletedRecoveryMission(context.Background(), store, childMissionRun, childMission); err != nil {
		t.Fatalf("adoptCompletedRecoveryMission(): %v", err)
	}

	parentReloaded, err := store.GetMissionRun(context.Background(), parentRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(parent): %v", err)
	}
	if parentReloaded.Status != MissionRunCompleted {
		t.Fatalf("parent status = %q", parentReloaded.Status)
	}
	if parentReloaded.Phases[0].RunID != childRunRecord.RunID || parentReloaded.Phases[0].Status != PhaseStatusCompleted {
		t.Fatalf("parent phase 0 = %+v", parentReloaded.Phases[0])
	}
	if parentReloaded.Phases[1].RunID == "" || parentReloaded.Phases[1].Status != PhaseStatusCompleted {
		t.Fatalf("parent phase 1 = %+v", parentReloaded.Phases[1])
	}
}

func TestMissionStatusDisplaysRecoveryAndTransitionDetails(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Status recovery surface"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:        "mr_status_recovery_surface",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		MissionPath:         missionPath,
		CurrentPhase:        0,
		Status:              MissionRunRunning,
		RecoveryReason:      schema.MissionRecoveryReasonStaleSupervisorHandoff,
		TransitionState:     schema.MissionTransitionPhaseHandoffPending,
		TransitionUpdatedAt: "2026-03-26T12:00:00Z",
		CreatedAt:           "2026-03-26T11:59:00Z",
		UpdatedAt:           "2026-03-26T12:00:00Z",
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if err := app.renderMissionRun(store, missionRun, false); err != nil {
		t.Fatalf("renderMissionRun(): %v", err)
	}
	for _, needle := range []string{"Recovery: stale detached supervisor handoff was recovered", "Transition: phase handoff pending since 2026-03-26T12:00:00Z"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("rendered status missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRecoverMissionRunForReadDefersPauseDuringFinalizationWhileDetachedSupervisorIsLive(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Live detached supervisor recovery"
tasks = ["integrate"]
done_criteria = ["completed"]

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_live_supervisor_uncertain",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeInterrupted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_live_supervisor_uncertain",
		PhaseIndex:    0,
		PhaseName:     "integrate",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_live_supervisor_uncertain",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_live_supervisor_uncertain",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "integrate",
			RunID:  run.RunID,
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	recovered, readRecovered, err := recoverMissionRunForReadResult(context.Background(), store, missionRun, false)
	if err != nil {
		t.Fatalf("recoverMissionRunForReadResult(): %v", err)
	}
	if readRecovered {
		t.Fatal("readRecovered = true, want false for a deferred pause")
	}
	if recovered.Status != MissionRunRunning {
		t.Fatalf("recovered.Status = %q, want running", recovered.Status)
	}
	if recovered.RecoveryReason != "" {
		t.Fatalf("recovered.RecoveryReason = %q, want empty", recovered.RecoveryReason)
	}
	if recovered.SupervisorPID != os.Getpid() {
		t.Fatalf("recovered.SupervisorPID = %d, want %d", recovered.SupervisorPID, os.Getpid())
	}
	if recovered.Phases[0].Status != PhaseStatusCompleted {
		t.Fatalf("recovered.Phases[0].Status = %q, want completed", recovered.Phases[0].Status)
	}
}

func TestRecoverMissionRunForReadPausesFailedLeafEvenWhenDetachedSupervisorIsLive(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Live detached supervisor terminal failure"
tasks = ["integrate"]
done_criteria = ["completed"]

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_live_supervisor_failed_leaf",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeFailed,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_live_supervisor_failed_leaf",
		PhaseIndex:    0,
		PhaseName:     "integrate",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_live_supervisor_failed_leaf",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_live_supervisor_failed_leaf",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "integrate",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	recovered, readRecovered, err := recoverMissionRunForReadResult(context.Background(), store, missionRun, false)
	if err != nil {
		t.Fatalf("recoverMissionRunForReadResult(): %v", err)
	}
	if !readRecovered {
		t.Fatal("readRecovered = false, want true")
	}
	if recovered.Status != MissionRunPausedFailure {
		t.Fatalf("recovered.Status = %q, want paused_failure", recovered.Status)
	}
	if recovered.RecoveryReason != schema.MissionRecoveryReasonFailedPhaseRun {
		t.Fatalf("recovered.RecoveryReason = %q", recovered.RecoveryReason)
	}
	if recovered.SupervisorPID != 0 {
		t.Fatalf("recovered.SupervisorPID = %d, want 0", recovered.SupervisorPID)
	}
	if recovered.Phases[0].Status != PhaseStatusFailed {
		t.Fatalf("recovered.Phases[0].Status = %q, want failed", recovered.Phases[0].Status)
	}
}

func TestRecoverMissionRunForReadDefersInterruptedLeafWhileDetachedSupervisorIsLive(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Live detached supervisor interrupted leaf"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_live_supervisor_interrupted_leaf",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeInterrupted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_live_supervisor_interrupted_leaf",
		PhaseIndex:    0,
		PhaseName:     "implement",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_live_supervisor_interrupted_leaf",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_live_supervisor_interrupted_leaf",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	recovered, readRecovered, err := recoverMissionRunForReadResult(context.Background(), store, missionRun, false)
	if err != nil {
		t.Fatalf("recoverMissionRunForReadResult(): %v", err)
	}
	if readRecovered {
		t.Fatal("readRecovered = true, want false")
	}
	if recovered.Status != MissionRunRunning {
		t.Fatalf("recovered.Status = %q, want running", recovered.Status)
	}
	if recovered.RecoveryReason != "" {
		t.Fatalf("recovered.RecoveryReason = %q, want empty", recovered.RecoveryReason)
	}
	if recovered.SupervisorPID != os.Getpid() {
		t.Fatalf("recovered.SupervisorPID = %d, want %d", recovered.SupervisorPID, os.Getpid())
	}
	if recovered.Phases[0].Status != PhaseStatusRunning {
		t.Fatalf("recovered.Phases[0].Status = %q, want running", recovered.Phases[0].Status)
	}
}

func TestRecoverMissionRunForReadDefersCompletedRetryableLeafWhileDetachedSupervisorIsLive(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Live detached supervisor completed retryable leaf"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_live_supervisor_completed_retryable_leaf",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		EndedAt:       "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_live_supervisor_completed_retryable_leaf",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &ProviderResult{
			TaskState: schema.TaskRetryable,
			SummaryMD: "needs follow-up",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_live_supervisor_completed_retryable_leaf",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_live_supervisor_completed_retryable_leaf",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	recovered, readRecovered, err := recoverMissionRunForReadResult(context.Background(), store, missionRun, false)
	if err != nil {
		t.Fatalf("recoverMissionRunForReadResult(): %v", err)
	}
	if readRecovered {
		t.Fatal("readRecovered = true, want false")
	}
	if recovered.Status != MissionRunRunning {
		t.Fatalf("recovered.Status = %q, want running", recovered.Status)
	}
	if recovered.RecoveryReason != "" {
		t.Fatalf("recovered.RecoveryReason = %q, want empty", recovered.RecoveryReason)
	}
	if recovered.SupervisorPID != os.Getpid() {
		t.Fatalf("recovered.SupervisorPID = %d, want %d", recovered.SupervisorPID, os.Getpid())
	}
}

func TestRecoverMissionRunForReadPausesFailedLeafDuringFinalizationEvenWhenDetachedSupervisorIsLive(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Live detached supervisor failed finalization"
tasks = ["integrate"]
done_criteria = ["completed"]

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_live_supervisor_failed_finalization",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeFailed,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_live_supervisor_failed_finalization",
		PhaseIndex:    0,
		PhaseName:     "integrate",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_live_supervisor_failed_finalization",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_live_supervisor_failed_finalization",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "integrate",
			RunID:  run.RunID,
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	recovered, readRecovered, err := recoverMissionRunForReadResult(context.Background(), store, missionRun, false)
	if err != nil {
		t.Fatalf("recoverMissionRunForReadResult(): %v", err)
	}
	if !readRecovered {
		t.Fatal("readRecovered = false, want true")
	}
	if recovered.Status != MissionRunPausedFailure {
		t.Fatalf("recovered.Status = %q, want paused_failure", recovered.Status)
	}
	if recovered.RecoveryReason != schema.MissionRecoveryReasonFailedPhaseRun {
		t.Fatalf("recovered.RecoveryReason = %q", recovered.RecoveryReason)
	}
	if recovered.SupervisorPID != 0 {
		t.Fatalf("recovered.SupervisorPID = %d, want 0", recovered.SupervisorPID)
	}
	if recovered.Phases[0].Status != PhaseStatusCompleted {
		t.Fatalf("recovered.Phases[0].Status = %q, want completed", recovered.Phases[0].Status)
	}
}

func TestRecoverMissionRunForReadCompletesFinalPhaseAfterStaleDetachedSupervisor(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Final phase reconciliation"
tasks = ["integrate"]
done_criteria = ["completed"]

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_final_phase_completed",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:10Z",
		EndedAt:       "2026-03-29T00:00:10Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_final_phase_completed",
		PhaseIndex:    0,
		PhaseName:     "integrate",
		Result: &ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "integrated",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_final_phase_completed",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_final_phase_completed",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          999999,
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:10Z",
		Phases: []PhaseStatus{{
			Name:   "integrate",
			RunID:  run.RunID,
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	mission, _, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), mission); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	recovered, readRecovered, err := recoverMissionRunForReadResult(context.Background(), store, missionRun, false)
	if err != nil {
		t.Fatalf("recoverMissionRunForReadResult(): %v", err)
	}
	if !readRecovered {
		t.Fatal("readRecovered = false, want true")
	}
	if recovered.Status != MissionRunCompleted {
		t.Fatalf("recovered.Status = %q, want completed", recovered.Status)
	}
	if recovered.RecoveryReason != schema.MissionRecoveryReasonStaleSupervisorHandoff {
		t.Fatalf("recovered.RecoveryReason = %q", recovered.RecoveryReason)
	}
	if recovered.CompletedAt == "" {
		t.Fatal("recovered.CompletedAt = empty, want completion timestamp")
	}
	if recovered.SupervisorPID != 0 {
		t.Fatalf("recovered.SupervisorPID = %d, want 0", recovered.SupervisorPID)
	}
}

func TestMissionStatusDisplaysFinalizationPendingSummary(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Status finalization surface"
tasks = ["integrate"]
done_criteria = ["completed"]

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_status_finalization_pending",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		EndedAt:       "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_status_finalization_pending",
		PhaseIndex:    0,
		PhaseName:     "integrate",
		Result: &ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "integrated",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_status_finalization_pending",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_status_finalization_pending",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "integrate",
			RunID:  run.RunID,
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	mission, _, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), mission); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `Status: Running (phase 1/1 "integrate" completed, finalization pending)`) {
		t.Fatalf("mission status output missing finalization summary:\n%s", stdout.String())
	}
}

func TestMissionStatusDisplaysDetachedInterruptedReconciliationSummary(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Status interrupted reconciliation surface"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_status_interrupted_reconciliation",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeInterrupted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_status_interrupted_reconciliation",
		PhaseIndex:    0,
		PhaseName:     "implement",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_status_interrupted_reconciliation",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_status_interrupted_reconciliation",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("runMissionStatus() code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "Reconciliation: detached supervisor is reconciling the current phase after an interrupted run") {
		t.Fatalf("mission status output missing reconciliation summary:\n%s", text)
	}
	if !strings.Contains(text, "Action: detached supervisor is still reconciling the current phase after an interrupted run") {
		t.Fatalf("mission status output missing reconciliation action hint:\n%s", text)
	}
	if strings.Contains(text, "Read recovery: repaired mission state during this read") {
		t.Fatalf("mission status unexpectedly reported read recovery:\n%s", text)
	}
}

func TestMissionStatusRepeatedReadsDoNotPauseDetachedInterruptedMission(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Polling interrupted reconciliation safety"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_polling_interrupted_reconciliation",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeInterrupted,
		TaskState:     schema.TaskRetryable,
		CreatedAt:     "2026-03-29T00:00:00Z",
		UpdatedAt:     "2026-03-29T00:00:05Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_polling_interrupted_reconciliation",
		PhaseIndex:    0,
		PhaseName:     "implement",
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_polling_interrupted_reconciliation",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_polling_interrupted_reconciliation",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	for i := 0; i < 5; i++ {
		stdout.Reset()
		stderr.Reset()
		if code := app.runMissionStatus(context.Background(), []string{"--verbose", missionRun.MissionRunID}); code != 0 {
			t.Fatalf("runMissionStatus() iteration %d code = %d, stderr=%q", i, code, stderr.String())
		}
		loaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
		if err != nil {
			t.Fatalf("GetMissionRun() iteration %d: %v", i, err)
		}
		if loaded.Status != MissionRunRunning {
			t.Fatalf("iteration %d loaded.Status = %q, want running", i, loaded.Status)
		}
		if loaded.RecoveryReason != "" {
			t.Fatalf("iteration %d loaded.RecoveryReason = %q, want empty", i, loaded.RecoveryReason)
		}
		if loaded.SupervisorPID != os.Getpid() {
			t.Fatalf("iteration %d loaded.SupervisorPID = %d, want %d", i, loaded.SupervisorPID, os.Getpid())
		}
		if loaded.Phases[0].Status != PhaseStatusRunning {
			t.Fatalf("iteration %d loaded.Phases[0].Status = %q, want running", i, loaded.Phases[0].Status)
		}
	}
}

func TestRecoverMissionRunForReadPausesMissingPhaseRunRecordEvenWhenDetachedSupervisorIsLive(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Live detached supervisor missing run record"
tasks = ["integrate"]
done_criteria = ["completed"]

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_live_supervisor_missing_run",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		SourceWorkspaceRoot:    workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_live_supervisor_missing_run",
		CurrentPhase:           0,
		Status:                 MissionRunRunning,
		Detached:               true,
		SupervisorPID:          os.Getpid(),
		CreatedAt:              "2026-03-29T00:00:00Z",
		UpdatedAt:              "2026-03-29T00:00:05Z",
		Phases: []PhaseStatus{{
			Name:   "integrate",
			RunID:  "run_live_supervisor_missing_run",
			Status: PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	recovered, readRecovered, err := recoverMissionRunForReadResult(context.Background(), store, missionRun, false)
	if err != nil {
		t.Fatalf("recoverMissionRunForReadResult(): %v", err)
	}
	if !readRecovered {
		t.Fatal("readRecovered = false, want true")
	}
	if recovered.Status != MissionRunPausedFailure {
		t.Fatalf("recovered.Status = %q, want paused_failure", recovered.Status)
	}
	if recovered.RecoveryReason != schema.MissionRecoveryReasonMissingPhaseRunRecord {
		t.Fatalf("recovered.RecoveryReason = %q", recovered.RecoveryReason)
	}
	if recovered.SupervisorPID != 0 {
		t.Fatalf("recovered.SupervisorPID = %d, want 0", recovered.SupervisorPID)
	}
	if recovered.Phases[0].Status != PhaseStatusFailed {
		t.Fatalf("recovered.Phases[0].Status = %q, want failed", recovered.Phases[0].Status)
	}
}

func TestRunMissionApproveDetachedRejectsDifferentQueuedAction(t *testing.T) {
	workspaceRoot, missionPath, app, _, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Detached queued action conflict"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
gate = "human_approval"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:    "mr_detached_queue_conflict",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		MissionPath:     missionPath,
		CurrentPhase:    0,
		Status:          MissionRunPausedApproval,
		Detached:        true,
		PendingAction:   "reject",
		PendingFeedback: "needs more detail",
		CreatedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		Phases:          []PhaseStatus{{Name: "plan", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), snapshot); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	detachCalls := 0
	app.missionDetachRunner = func(string) error {
		detachCalls++
		return nil
	}

	if code := app.Run(context.Background(), []string{"mission", "approve", "--json", missionRun.MissionRunID}); code != 1 {
		t.Fatalf("Run(mission approve queued conflict) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), `queued action "reject"`) {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if detachCalls != 0 {
		t.Fatalf("detachCalls = %d, want 0", detachCalls)
	}

	reloaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if reloaded.PendingAction != "reject" || reloaded.PendingFeedback != "needs more detail" {
		t.Fatalf("reloaded = %+v", reloaded)
	}
}

func TestRunMissionApproveDetachedRetriesSameQueuedActionWithoutOverwrite(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Detached queued action retry"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
gate = "human_approval"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_detached_queue_retry",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedApproval,
		Detached:      true,
		PendingAction: "approve",
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases:        []PhaseStatus{{Name: "plan", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	detachCalls := 0
	app.missionDetachRunner = func(missionRunID string) error {
		detachCalls++
		if missionRunID != missionRun.MissionRunID {
			t.Fatalf("missionDetachRunner(%q), want %q", missionRunID, missionRun.MissionRunID)
		}
		return nil
	}

	if code := app.Run(context.Background(), []string{"mission", "approve", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission approve queued retry) code = %d, stderr=%q", code, stderr.String())
	}
	if detachCalls != 1 {
		t.Fatalf("detachCalls = %d, want 1", detachCalls)
	}

	var payload map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(approve retry): %v", err)
	}
	if payload["mission_run_id"] != missionRun.MissionRunID {
		t.Fatalf("payload = %+v", payload)
	}

	reloaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if reloaded.PendingAction != "approve" || reloaded.PendingFeedback != "" {
		t.Fatalf("reloaded = %+v", reloaded)
	}
}

func TestRunMissionApproveDetachedDoesNotRespawnActiveQueuedAction(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Detached active queued action"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
gate = "human_approval"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_detached_queue_active",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedApproval,
		Detached:      true,
		SupervisorPID: os.Getpid(),
		PendingAction: "approve",
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		Phases:        []PhaseStatus{{Name: "plan", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	detachCalls := 0
	app.missionDetachRunner = func(string) error {
		detachCalls++
		return nil
	}

	if code := app.Run(context.Background(), []string{"mission", "approve", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission approve active queued action) code = %d, stderr=%q", code, stderr.String())
	}
	if detachCalls != 0 {
		t.Fatalf("detachCalls = %d, want 0", detachCalls)
	}

	var payload map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(approve active): %v", err)
	}
	if payload["mission_run_id"] != missionRun.MissionRunID {
		t.Fatalf("payload = %+v", payload)
	}

	reloaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if reloaded.SupervisorPID != missionRun.SupervisorPID || reloaded.PendingAction != "approve" {
		t.Fatalf("reloaded = %+v", reloaded)
	}
}

func setupMissionCommandTestWorkspace(t *testing.T, missionText string) (string, string, *App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(missionText), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	return workspaceRoot, missionPath, NewApp(&stdout, &stderr), &stdout, &stderr
}

func writeMissionSnapshotForRunFromPath(t *testing.T, store *Store, missionRun *MissionRun, missionPath string) {
	t.Helper()
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), snapshot); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}
}

func TestMissionStatusAndListUseRepoLookupForWorktreeMissions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	execRoot := filepath.Join(t.TempDir(), "worktree")
	runGit(t, sourceRoot, "worktree", "add", "-q", "-b", "feature/orxtr-test", execRoot)

	missionPath := filepath.Join(execRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte("goal = \"Worktree mission\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(sourceRoot): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}
	execWorkspace, err := ResolveWorkspace(execRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(exec): %v", err)
	}
	if sourceWorkspace.WorkspaceID == execWorkspace.WorkspaceID {
		t.Fatalf("workspace ids should differ: %+v %+v", sourceWorkspace, execWorkspace)
	}
	if sourceWorkspace.RepoID == "" || sourceWorkspace.RepoID != execWorkspace.RepoID {
		t.Fatalf("repo ids should match: %+v %+v", sourceWorkspace, execWorkspace)
	}
	if err := store.EnsureWorkspace(context.Background(), execWorkspace); err != nil {
		t.Fatalf("EnsureWorkspace(exec): %v", err)
	}

	now := nowRFC3339(time.Now())
	missionRun := &MissionRun{
		MissionRunID:           "mr_repo_lookup",
		WorkspaceID:            execWorkspace.WorkspaceID,
		WorkspaceRoot:          execWorkspace.WorkspaceRoot,
		RepoID:                 execWorkspace.RepoID,
		SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
		ExecutionWorkspaceID:   execWorkspace.WorkspaceID,
		ExecutionWorkspaceRoot: execWorkspace.WorkspaceRoot,
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "master",
		CandidateBranch:        "feature/orxtr-test",
		PromotionStatus:        "ready",
		MissionPath:            missionPath,
		MissionHash:            "hash_repo_lookup",
		Status:                 MissionRunCompleted,
		CreatedAt:              now,
		UpdatedAt:              now,
		Phases:                 []PhaseStatus{{Name: "implement", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.AppendPromotionAttempt(
		rundir.PromotionJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)),
		PromotionAttempt{
			Seq:                1,
			TS:                 now,
			MissionRunID:       missionRun.MissionRunID,
			TargetBranch:       missionRun.TargetBranch,
			CandidateBranch:    missionRun.CandidateBranch,
			TargetHead:         "abc123",
			Strategy:           schema.PromotionStrategyMerge,
			MergeSucceeded:     true,
			VerificationPassed: true,
			FinalCommit:        "0123456789abcdef",
		},
	); err != nil {
		t.Fatalf("AppendPromotionAttempt(): %v", err)
	}
	siblingRoot := filepath.Join(store.Root(), "worktrees", strings.TrimPrefix(execWorkspace.RepoID, "repo_"), "mr_repo_lookup_sibling")
	if err := os.MkdirAll(siblingRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(siblingRoot): %v", err)
	}
	sibling := &MissionRun{
		MissionRunID:           "mr_repo_lookup_sibling",
		WorkspaceID:            "ws_repo_lookup_sibling",
		WorkspaceRoot:          siblingRoot,
		RepoID:                 execWorkspace.RepoID,
		SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
		ExecutionWorkspaceID:   "ws_repo_lookup_sibling",
		ExecutionWorkspaceRoot: siblingRoot,
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "master",
		CandidateBranch:        "feature/orxtr-sibling",
		PromotionStatus:        schema.PromotionBlocked,
		PromotionBlockedReason: "merge conflict",
		MissionPath:            filepath.Join(siblingRoot, "mission.toml"),
		MissionHash:            "hash_repo_lookup_sibling",
		Status:                 MissionRunCompleted,
		CreatedAt:              now,
		UpdatedAt:              nowRFC3339(time.Now().Add(1 * time.Minute)),
		Phases:                 []PhaseStatus{{Name: "review", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), sibling); err != nil {
		t.Fatalf("UpsertMissionRun(sibling): %v", err)
	}
	if err := missionpkg.AppendPromotionAttempt(
		rundir.PromotionJSONLPath(store.MissionRunDir(sibling.WorkspaceID, sibling.MissionRunID)),
		PromotionAttempt{
			Seq:             1,
			TS:              sibling.UpdatedAt,
			MissionRunID:    sibling.MissionRunID,
			TargetBranch:    sibling.TargetBranch,
			CandidateBranch: sibling.CandidateBranch,
			TargetHead:      "def456",
			Strategy:        schema.PromotionStrategyMerge,
			BlockingReason:  "merge conflict",
		},
	); err != nil {
		t.Fatalf("AppendPromotionAttempt(sibling): %v", err)
	}
	trialRoot := filepath.Join(store.Root(), "trial-worktrees", strings.TrimPrefix(execWorkspace.RepoID, "repo_"), sibling.MissionRunID+"-001")
	if err := os.MkdirAll(trialRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(trialRoot): %v", err)
	}
	if err := missionrun.WriteTrialWorktreeLease(trialRoot, missionrun.TrialWorktreeLease{
		MissionRunID: sibling.MissionRunID,
		Seq:          1,
		CreatedAt:    sibling.UpdatedAt,
	}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(trialRoot): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)

	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json) code = %d, stderr=%q", code, stderr.String())
	}
	var status missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if status.MissionRun == nil || status.MissionRunID != missionRun.MissionRunID || status.WorkspaceID != execWorkspace.WorkspaceID {
		t.Fatalf("status = %+v", status)
	}
	if status.LatestPromotionAttempt == nil || status.LatestPromotionAttempt.FinalCommit != "0123456789abcdef" {
		t.Fatalf("status latest promotion attempt = %+v", status.LatestPromotionAttempt)
	}
	if status.RepoView == nil || len(status.RepoView.Runs) != 2 {
		t.Fatalf("status repo_view = %+v", status.RepoView)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Isolation: worktree",
		"Source workspace: " + displayPath(sourceWorkspace.WorkspaceRoot),
		"Execution workspace: " + displayPath(execWorkspace.WorkspaceRoot),
		"Candidate branch: feature/orxtr-test",
		"Promotion: Ready",
		"Promotion attempt: #1 merge promoted 0123456789ab",
		"Related Missions",
		"mr_repo_lookup_sibling Completed promotion=Blocked worktree=retained",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "list", "--json"}); code != 0 {
		t.Fatalf("Run(mission list --json) code = %d, stderr=%q", code, stderr.String())
	}
	var listed []missionRunListItem
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatalf("json.Unmarshal(list): %v", err)
	}
	if len(listed) != 2 || listed[0].MissionRunID != sibling.MissionRunID || listed[1].MissionRunID != missionRun.MissionRunID {
		t.Fatalf("listed = %+v", listed)
	}
	if listed[0].ExecutionWorktreeState != "retained" || len(listed[0].ManagedWorktrees) != 2 {
		t.Fatalf("listed[0] = %+v", listed[0])
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "list", "--verbose"}); code != 0 {
		t.Fatalf("Run(mission list) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"target: master",
		"candidate: feature/orxtr-sibling",
		"worktree: retained",
		"trial: active",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission list output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestMissionStatusAndListInferRepoForLegacyWorktreeMissionRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	execRoot := filepath.Join(t.TempDir(), "worktree")
	runGit(t, sourceRoot, "worktree", "add", "-q", "-b", "feature/orxtr-legacy", execRoot)

	missionPath := filepath.Join(execRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte("goal = \"Legacy worktree mission\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(sourceRoot): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}
	execWorkspace, err := ResolveWorkspace(execRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(exec): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), execWorkspace); err != nil {
		t.Fatalf("EnsureWorkspace(exec): %v", err)
	}

	now := nowRFC3339(time.Now())
	missionRun := &MissionRun{
		MissionRunID:           "mr_repo_lookup_legacy",
		WorkspaceID:            execWorkspace.WorkspaceID,
		WorkspaceRoot:          execWorkspace.WorkspaceRoot,
		RepoID:                 "",
		SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
		ExecutionWorkspaceID:   execWorkspace.WorkspaceID,
		ExecutionWorkspaceRoot: execWorkspace.WorkspaceRoot,
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "master",
		CandidateBranch:        "feature/orxtr-legacy",
		PromotionStatus:        schema.PromotionReady,
		MissionPath:            missionPath,
		MissionHash:            "hash_repo_lookup_legacy",
		Status:                 MissionRunCompleted,
		CreatedAt:              now,
		UpdatedAt:              now,
		Phases:                 []PhaseStatus{{Name: "implement", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)

	if code := app.Run(context.Background(), []string{"mission", "status", "--json"}); code != 0 {
		t.Fatalf("Run(mission status --json) code = %d, stderr=%q", code, stderr.String())
	}
	var status missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if status.MissionRun == nil || status.MissionRunID != missionRun.MissionRunID {
		t.Fatalf("status = %+v", status)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "list", "--json"}); code != 0 {
		t.Fatalf("Run(mission list --json) code = %d, stderr=%q", code, stderr.String())
	}
	var listed []missionRunListItem
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatalf("json.Unmarshal(list): %v", err)
	}
	if len(listed) != 1 || listed[0].MissionRunID != missionRun.MissionRunID {
		t.Fatalf("listed = %+v", listed)
	}
}

func TestResolveMissionStartExecutionPlanIgnoresLocalConfigWhenPreparingWorktree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	localConfigPath := filepath.Join(sourceRoot, ".orxtr", "local.toml")
	if err := os.WriteFile(localConfigPath, []byte("[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(local.toml): %v", err)
	}
	if err := os.Chmod(localConfigPath, 0); err != nil {
		t.Fatalf("Chmod(local.toml): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}

	origTimeNow := timeNow
	fixedNow := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	timeNow = func() time.Time { return fixedNow }
	defer func() { timeNow = origTimeNow }()

	missionRunID := NewMissionRunID(fixedNow)
	candidateBranch := isolatedCandidateBranchName(sourceWorkspace.RepoID, missionRunID)
	executionRoot := isolatedMissionExecutionRoot(store, sourceWorkspace.RepoID, missionRunID)

	plan, err := resolveMissionStartExecutionPlan(context.Background(), store, sourceWorkspace, schema.IsolationWorktree, "main", schema.PromotionStrategyMerge, "")
	if err != nil {
		t.Fatalf("resolveMissionStartExecutionPlan(): %v", err)
	}
	if plan == nil || plan.CandidateBranch != candidateBranch {
		t.Fatalf("resolveMissionStartExecutionPlan() plan = %+v", plan)
	}
	if !gitBranchExists(t, sourceRoot, candidateBranch) {
		t.Fatalf("candidate branch %q should exist after successful setup", candidateBranch)
	}
	if _, statErr := os.Stat(executionRoot); statErr != nil {
		t.Fatalf("execution worktree %q should exist after setup, err=%v", executionRoot, statErr)
	}
	if _, statErr := os.Stat(filepath.Join(executionRoot, ".orxtr", "local.toml")); !os.IsNotExist(statErr) {
		t.Fatalf("execution worktree should not copy local.toml, err=%v", statErr)
	}
}

func TestRunMissionDiscardRemovesExecutionWorktree(t *testing.T) {
	for _, tc := range []struct {
		name         string
		deleteBranch bool
	}{
		{name: "keep branch", deleteBranch: false},
		{name: "delete branch", deleteBranch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())

			sourceRoot := filepath.Join(t.TempDir(), "repo")
			if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
				t.Fatalf("MkdirAll(sourceRoot): %v", err)
			}
			runGit(t, sourceRoot, "init", "-q")
			runGit(t, sourceRoot, "config", "user.email", "test@example.com")
			runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
			if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
				t.Fatalf("WriteFile(README): %v", err)
			}
			runGit(t, sourceRoot, "add", "README.md")
			runGit(t, sourceRoot, "commit", "-q", "-m", "init")

			execRoot := filepath.Join(t.TempDir(), "worktree")
			branchName := "feature/discard"
			if tc.deleteBranch {
				branchName = "feature/discard-delete"
			}
			runGit(t, sourceRoot, "worktree", "add", "-q", "-b", branchName, execRoot)

			prevWD, err := os.Getwd()
			if err != nil {
				t.Fatalf("Getwd(): %v", err)
			}
			t.Cleanup(func() { _ = os.Chdir(prevWD) })
			if err := os.Chdir(sourceRoot); err != nil {
				t.Fatalf("Chdir(sourceRoot): %v", err)
			}

			store, err := openStore()
			if err != nil {
				t.Fatalf("openStore(): %v", err)
			}
			defer func() { _ = store.Close() }()

			sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
			if err != nil {
				t.Fatalf("ResolveWorkspace(source): %v", err)
			}
			execWorkspace, err := ResolveWorkspace(execRoot, false)
			if err != nil {
				t.Fatalf("ResolveWorkspace(exec): %v", err)
			}
			if err := store.EnsureWorkspace(context.Background(), execWorkspace); err != nil {
				t.Fatalf("EnsureWorkspace(exec): %v", err)
			}

			now := nowRFC3339(time.Now())
			missionRun := &MissionRun{
				MissionRunID:           "mr_discard",
				WorkspaceID:            execWorkspace.WorkspaceID,
				WorkspaceRoot:          execWorkspace.WorkspaceRoot,
				RepoID:                 execWorkspace.RepoID,
				SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
				ExecutionWorkspaceID:   execWorkspace.WorkspaceID,
				ExecutionWorkspaceRoot: execWorkspace.WorkspaceRoot,
				IsolationMode:          schema.IsolationWorktree,
				TargetBranch:           "main",
				CandidateBranch:        branchName,
				PromotionStatus:        schema.PromotionReady,
				PromotionBlockedCode:   schema.PromotionBlockedCodeVerificationFailure,
				PromotionBlockedReason: "stale blocked state",
				MissionPath:            filepath.Join(execWorkspace.WorkspaceRoot, "mission.toml"),
				MissionHash:            "hash_discard",
				Status:                 MissionRunCompleted,
				SupervisorPID:          123,
				PendingAction:          "approve",
				PendingFeedback:        "queued",
				CreatedAt:              now,
				UpdatedAt:              now,
				Phases:                 []PhaseStatus{{Name: "implement", Status: PhaseStatusCompleted}},
			}
			if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
				t.Fatalf("UpsertMissionRun(): %v", err)
			}

			var stdout bytes.Buffer
			var stderr bytes.Buffer
			app := NewApp(&stdout, &stderr)
			args := []string{"mission", "discard", "--json"}
			if tc.deleteBranch {
				args = append(args, "--delete-branch")
			}
			if code := app.Run(context.Background(), args); code != 0 {
				t.Fatalf("Run(mission discard) code = %d, stderr=%q", code, stderr.String())
			}

			var result missionDiscardResult
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf("json.Unmarshal(result): %v", err)
			}
			if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionDiscarded {
				t.Fatalf("discard result = %+v", result)
			}
			if !result.WorktreeRemoved {
				t.Fatalf("discard result should report removed worktree: %+v", result)
			}
			if result.BranchDeleted != tc.deleteBranch {
				t.Fatalf("discard result branch_deleted = %v, want %v", result.BranchDeleted, tc.deleteBranch)
			}

			loaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
			if err != nil {
				t.Fatalf("GetMissionRun(): %v", err)
			}
			if loaded.PromotionStatus != schema.PromotionDiscarded {
				t.Fatalf("loaded mission run = %+v", loaded)
			}
			if loaded.PromotionBlockedCode != "" || loaded.PromotionBlockedReason != "" {
				t.Fatalf("discard should clear promotion blocked state: %+v", loaded)
			}
			if loaded.SupervisorPID != 0 || loaded.PendingAction != "" || loaded.PendingFeedback != "" {
				t.Fatalf("discard should clear queued action state: %+v", loaded)
			}
			if _, err := os.Stat(execWorkspace.WorkspaceRoot); !os.IsNotExist(err) {
				t.Fatalf("execution workspace still exists, err=%v", err)
			}
			branchExists := gitBranchExists(t, sourceRoot, branchName)
			if branchExists == tc.deleteBranch {
				t.Fatalf("branch %q exists = %v, want %v", branchName, branchExists, !tc.deleteBranch)
			}
		})
	}
}

func TestRunMissionDiscardAllowsCleanupAfterAutoDiscard(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	execRoot := filepath.Join(t.TempDir(), "worktree")
	branchName := "feature/auto-discard"
	runGit(t, sourceRoot, "worktree", "add", "-q", "-b", branchName, execRoot)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(sourceRoot): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}
	execWorkspace, err := ResolveWorkspace(execRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(exec): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), execWorkspace); err != nil {
		t.Fatalf("EnsureWorkspace(exec): %v", err)
	}

	now := nowRFC3339(time.Now())
	missionRun := &MissionRun{
		MissionRunID:           "mr_auto_discard_cleanup",
		WorkspaceID:            execWorkspace.WorkspaceID,
		WorkspaceRoot:          execWorkspace.WorkspaceRoot,
		RepoID:                 execWorkspace.RepoID,
		SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
		ExecutionWorkspaceID:   execWorkspace.WorkspaceID,
		ExecutionWorkspaceRoot: execWorkspace.WorkspaceRoot,
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "main",
		CandidateBranch:        branchName,
		PromotionStatus:        schema.PromotionDiscarded,
		MissionPath:            filepath.Join(execWorkspace.WorkspaceRoot, "mission.toml"),
		MissionHash:            "hash_auto_discard_cleanup",
		Status:                 MissionRunFailed,
		CreatedAt:              now,
		UpdatedAt:              now,
		CompletedAt:            now,
		Phases:                 []PhaseStatus{{Name: "check", Status: PhaseStatusFailed}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "discard", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission discard auto cleanup) code = %d, stderr=%q", code, stderr.String())
	}

	var result missionDiscardResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionDiscarded {
		t.Fatalf("discard result = %+v", result)
	}
	if !result.WorktreeRemoved {
		t.Fatalf("discard result should remove retained worktree after auto-discard: %+v", result)
	}
	if _, err := os.Stat(execWorkspace.WorkspaceRoot); !os.IsNotExist(err) {
		t.Fatalf("execution workspace still exists, err=%v", err)
	}
}

func TestRunMissionStartRefusesWhenRepoExecutionWorktreeLimitIsExceeded(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")
	missionPath := writeWorktreeMissionFile(t, sourceRoot)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}
	for i := 0; i < missionrun.DefaultMaxExecutionWorktreesPerRepo; i++ {
		missionRunID := fmt.Sprintf("mr_limit_%d", i+1)
		branchName := fmt.Sprintf("github.com/mssoftjp/orxtr/test-limit-%d", i+1)
		execRoot := isolatedMissionExecutionRoot(store, sourceWorkspace.RepoID, missionRunID)
		if err := os.MkdirAll(filepath.Dir(execRoot), 0o700); err != nil {
			t.Fatalf("MkdirAll(exec parent): %v", err)
		}
		runGit(t, sourceRoot, "worktree", "add", "-q", "-b", branchName, execRoot)
		execWorkspace, err := ResolveWorkspace(execRoot, false)
		if err != nil {
			t.Fatalf("ResolveWorkspace(exec): %v", err)
		}
		now := nowRFC3339(time.Now())
		missionRun := &MissionRun{
			MissionRunID:           missionRunID,
			WorkspaceID:            execWorkspace.WorkspaceID,
			WorkspaceRoot:          execWorkspace.WorkspaceRoot,
			RepoID:                 execWorkspace.RepoID,
			SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
			ExecutionWorkspaceID:   execWorkspace.WorkspaceID,
			ExecutionWorkspaceRoot: execWorkspace.WorkspaceRoot,
			IsolationMode:          schema.IsolationWorktree,
			TargetBranch:           "main",
			CandidateBranch:        branchName,
			PromotionStatus:        schema.PromotionReady,
			MissionPath:            filepath.Join(execWorkspace.WorkspaceRoot, "mission.toml"),
			MissionHash:            "hash_limit",
			Status:                 MissionRunCompleted,
			CreatedAt:              now,
			UpdatedAt:              now,
			CompletedAt:            now,
			Phases:                 []PhaseStatus{{Name: "inspect", Status: PhaseStatusCompleted}},
		}
		if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
			t.Fatalf("UpsertMissionRun(%s): %v", missionRunID, err)
		}
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(sourceRoot): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--isolation", "worktree", missionPath}); code == 0 {
		t.Fatalf("Run(mission start worktree) unexpectedly succeeded: stdout=%q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "managed execution worktrees") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunMissionStartCleansCleanupEligibleExecutionWorktrees(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(sourceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, ".orxtr", "config.toml"), []byte("retention_days = 0\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")
	missionPath := writeWorktreeMissionFile(t, sourceRoot)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}
	oldExecRoot := isolatedMissionExecutionRoot(store, sourceWorkspace.RepoID, "mr_cleanup")
	if err := os.MkdirAll(filepath.Dir(oldExecRoot), 0o700); err != nil {
		t.Fatalf("MkdirAll(old exec parent): %v", err)
	}
	runGit(t, sourceRoot, "worktree", "add", "-q", "-b", "github.com/mssoftjp/orxtr/test-cleanup", oldExecRoot)
	oldExecWorkspace, err := ResolveWorkspace(oldExecRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(old exec): %v", err)
	}
	oldRun := &MissionRun{
		MissionRunID:           "mr_cleanup",
		WorkspaceID:            oldExecWorkspace.WorkspaceID,
		WorkspaceRoot:          oldExecWorkspace.WorkspaceRoot,
		RepoID:                 oldExecWorkspace.RepoID,
		SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
		ExecutionWorkspaceID:   oldExecWorkspace.WorkspaceID,
		ExecutionWorkspaceRoot: oldExecWorkspace.WorkspaceRoot,
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "main",
		CandidateBranch:        "github.com/mssoftjp/orxtr/test-cleanup",
		PromotionStatus:        schema.PromotionPromoted,
		PromotionStrategy:      schema.PromotionStrategyMerge,
		MissionPath:            filepath.Join(oldExecWorkspace.WorkspaceRoot, "mission.toml"),
		MissionHash:            "hash_cleanup",
		Status:                 MissionRunCompleted,
		CreatedAt:              "2026-03-20T00:00:00Z",
		UpdatedAt:              "2026-03-20T00:00:00Z",
		CompletedAt:            "2026-03-20T00:00:00Z",
		PromotedAt:             "2026-03-20T00:00:00Z",
		Phases:                 []PhaseStatus{{Name: "inspect", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), oldRun); err != nil {
		t.Fatalf("UpsertMissionRun(old): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(sourceRoot): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"done","next_action":"none","questions":[],"warnings":[]}`), 0o600); err != nil {
					t.Fatalf("WriteFile(result): %v", err)
				}
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Type: "provider.turn.completed"})
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(RunSpec, string, EventSink) (Handle, error) { return nil, nil },
		}, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--isolation", "worktree", missionPath}); code != 0 {
		t.Fatalf("Run(mission start worktree) code = %d, stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(oldExecRoot); !os.IsNotExist(err) {
		t.Fatalf("cleanup-eligible execution worktree should be removed, err=%v", err)
	}
}

func TestDiscardedMissionRunBlocksFurtherActions(t *testing.T) {
	testCases := []struct {
		name   string
		status string
		check  func(*MissionRun) error
	}{
		{
			name:   "continue",
			status: MissionRunPausedApproval,
			check: func(missionRun *MissionRun) error {
				_, err := missionResumeMode(missionRun, "continue")
				return err
			},
		},
		{
			name:   "approve",
			status: MissionRunPausedApproval,
			check: func(missionRun *MissionRun) error {
				_, err := missionResumeMode(missionRun, "approve")
				return err
			},
		},
		{
			name:   "reject",
			status: MissionRunPausedApproval,
			check: func(missionRun *MissionRun) error {
				_, err := missionResumeMode(missionRun, "reject")
				return err
			},
		},
		{
			name:   "skip",
			status: MissionRunPausedFailure,
			check: func(missionRun *MissionRun) error {
				return missionSkipAllowed(missionRun)
			},
		},
		{
			name:   "abort",
			status: MissionRunPausedCheckpoint,
			check: func(missionRun *MissionRun) error {
				return missionAbortAllowed(missionRun)
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.check(&MissionRun{
				MissionRunID:        "mr_discarded",
				Status:              tc.status,
				PromotionStatus:     schema.PromotionDiscarded,
				WorkspaceID:         "ws_discarded",
				WorkspaceRoot:       "/tmp/discarded",
				SourceWorkspaceRoot: "/tmp/discarded",
			})
			if ErrorCode(err) != CodeRunNotResumable {
				t.Fatalf("error code = %q, err=%v", ErrorCode(err), err)
			}
			if !strings.Contains(err.Error(), "not allowed after mission discard") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestForcePauseMissionRunAfterSupervisorErrorUsesSpecificRecoveryReason(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Supervisor recovery reasons"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	tests := []struct {
		name     string
		runID    string
		phaseRun string
		want     string
	}{
		{
			name:     "interrupted phase run",
			runID:    "mr_supervisor_interrupted",
			phaseRun: "run_supervisor_interrupted",
			want:     schema.MissionRecoveryReasonInterruptedPhaseRun,
		},
		{
			name:  "missing phase run record",
			runID: "mr_supervisor_missing_run",
			want:  schema.MissionRecoveryReasonMissingPhaseRunRecord,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			now := nowRFC3339(time.Now().Add(-time.Minute))
			missionRun := &MissionRun{
				MissionRunID:  tc.runID,
				WorkspaceID:   workspace.WorkspaceID,
				WorkspaceRoot: workspace.WorkspaceRoot,
				MissionPath:   missionPath,
				CurrentPhase:  0,
				Status:        MissionRunRunning,
				SupervisorPID: 1234,
				CreatedAt:     now,
				UpdatedAt:     now,
				Phases: []PhaseStatus{{
					Name:   "implement",
					RunID:  tc.phaseRun,
					Status: PhaseStatusRunning,
				}},
			}
			if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
				t.Fatalf("UpsertMissionRun(): %v", err)
			}

			recovered, err := forcePauseMissionRunAfterSupervisorError(context.Background(), store, tc.runID)
			if err != nil {
				t.Fatalf("forcePauseMissionRunAfterSupervisorError(): %v", err)
			}
			if recovered.Status != MissionRunPausedFailure {
				t.Fatalf("recovered.Status = %q", recovered.Status)
			}
			if recovered.RecoveryReason != tc.want {
				t.Fatalf("recovered.RecoveryReason = %q, want %q", recovered.RecoveryReason, tc.want)
			}
			if recovered.SupervisorPID != 0 {
				t.Fatalf("recovered.SupervisorPID = %d, want 0", recovered.SupervisorPID)
			}
		})
	}
}

func TestMissionResumeModeForPausedReviewFindings(t *testing.T) {
	missionRun := &MissionRun{
		MissionRunID: "mr_review_findings",
		Status:       MissionRunPausedFindingsRouting,
	}

	retryCurrentPhase, err := missionResumeMode(missionRun, "continue")
	if err != nil {
		t.Fatalf("missionResumeMode(continue): %v", err)
	}
	if retryCurrentPhase {
		t.Fatal("missionResumeMode(continue) = retry current phase, want advance to next phase")
	}

	retryCurrentPhase, err = missionResumeMode(missionRun, "reject")
	if err != nil {
		t.Fatalf("missionResumeMode(reject): %v", err)
	}
	if !retryCurrentPhase {
		t.Fatal("missionResumeMode(reject) = advance, want retry current phase")
	}

	if _, err := missionResumeMode(missionRun, "approve"); err == nil {
		t.Fatal("missionResumeMode(approve) unexpectedly succeeded for paused_findings_routing")
	}
}

func TestMissionResumeModeForPausedSavepoint(t *testing.T) {
	missionRun := &MissionRun{
		MissionRunID: "mr_savepoint_pause",
		Status:       MissionRunPausedSavepoint,
	}

	retryCurrentPhase, err := missionResumeMode(missionRun, "continue")
	if err != nil {
		t.Fatalf("missionResumeMode(continue): %v", err)
	}
	if retryCurrentPhase {
		t.Fatal("missionResumeMode(continue) = retry current phase, want accepted-boundary advance")
	}

	if _, err := missionResumeMode(missionRun, "approve"); err == nil {
		t.Fatal("missionResumeMode(approve) unexpectedly succeeded for paused_savepoint")
	}
	if _, err := missionResumeMode(missionRun, "reject"); err == nil {
		t.Fatal("missionResumeMode(reject) unexpectedly succeeded for paused_savepoint")
	}
	if err := missionAbortAllowed(missionRun); err != nil {
		t.Fatalf("missionAbortAllowed(): %v", err)
	}
}

func TestMissionRunVisibleInContinueInteractive(t *testing.T) {
	tests := []struct {
		name    string
		run     *MissionRun
		visible bool
	}{
		{
			name: "paused approval",
			run: &MissionRun{
				MissionRunID: "mr_paused_approval",
				Status:       MissionRunPausedApproval,
			},
			visible: true,
		},
		{
			name: "paused savepoint",
			run: &MissionRun{
				MissionRunID: "mr_paused_savepoint",
				Status:       MissionRunPausedSavepoint,
			},
			visible: true,
		},
		{
			name: "completed",
			run: &MissionRun{
				MissionRunID: "mr_completed",
				Status:       MissionRunCompleted,
			},
			visible: false,
		},
		{
			name: "discarded paused failure",
			run: &MissionRun{
				MissionRunID:    "mr_discarded",
				Status:          MissionRunPausedFailure,
				PromotionStatus: schema.PromotionDiscarded,
			},
			visible: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := missionRunVisibleInContinueInteractive(tc.run); got != tc.visible {
				t.Fatalf("missionRunVisibleInContinueInteractive(%+v) = %v, want %v", tc.run, got, tc.visible)
			}
		})
	}
}

func TestMissionContinuePickerOptionsOmitsCompletedRuns(t *testing.T) {
	runs := []*MissionRun{
		{
			MissionRunID: "mr_paused",
			Status:       MissionRunPausedFailure,
			MissionPath:  "/tmp/paused.toml",
			Phases: []PhaseStatus{{
				Name:   "fix",
				Status: PhaseStatusFailed,
			}},
		},
		{
			MissionRunID: "mr_completed",
			Status:       MissionRunCompleted,
			MissionPath:  "/tmp/completed.toml",
		},
	}

	options := missionContinuePickerOptions(runs)
	if len(options) != 1 {
		t.Fatalf("missionContinuePickerOptions() len = %d, want 1", len(options))
	}
	if options[0].Value != "mr_paused" {
		t.Fatalf("missionContinuePickerOptions()[0] = %#v, want paused run", options[0])
	}
	if !strings.Contains(options[0].Desc, "phase=fix") {
		t.Fatalf("missionContinuePickerOptions()[0].Desc = %q, want phase name", options[0].Desc)
	}
	if !strings.Contains(options[0].Desc, "recovery=failure recovery") {
		t.Fatalf("missionContinuePickerOptions()[0].Desc = %q, want recovery label", options[0].Desc)
	}
}

func TestMissionContinueActionOptionsForPausedFailure(t *testing.T) {
	options, err := missionContinueActionOptions(&MissionRun{
		MissionRunID: "mr_paused_failure",
		Status:       MissionRunPausedFailure,
	})
	if err != nil {
		t.Fatalf("missionContinueActionOptions(): %v", err)
	}
	if len(options) != 5 {
		t.Fatalf("missionContinueActionOptions() len = %d, want 5", len(options))
	}
	if options[1].Option.Value != "continue_feedback" || !options[1].NeedsFeedback {
		t.Fatalf("retry-with-feedback option = %#v", options[1])
	}
	if got := normalizedInteractiveActionValue(options[1]); got != "continue" {
		t.Fatalf("normalizedInteractiveActionValue(retry-with-feedback) = %q, want continue", got)
	}
	lines := strings.Join(missionContinueActionPreviewLines(missionContinueSummary{
		Title: "Continue mr_paused_failure",
		Items: []missionContinueSummaryItem{
			{Label: "run", Value: "mr_paused_failure"},
			{Label: "status", Value: MissionRunPausedFailure},
		},
	}, options[1]), "\n")
	for _, want := range []string{
		"step: review action",
		"action: Retry with feedback",
		"result: resume with additional operator steering",
		"next: provide operator feedback",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("missionContinueActionPreviewLines() missing %q:\n%s", want, lines)
		}
	}
}

func TestMissionContinueSummaryViewIncludesGuidanceAndTokenBudget(t *testing.T) {
	view := missionContinueSummaryView(&MissionRun{
		MissionRunID:         "mr_paused_failure",
		MissionPath:          "/tmp/workspace/mission.toml",
		Status:               MissionRunPausedFailure,
		RecoveryReason:       schema.MissionRecoveryReasonInterruptedPhaseRun,
		TokenBudgetTotal:     200,
		TokenBudgetRemaining: 50,
		TokenBudgetStatus:    "within_budget",
		TokenBudgetReason:    "",
	}, missionExecutionSummary{
		Provider: ProviderCodex,
		Model:    "gpt-5.4-mini",
		Effort:   "high",
		Source:   "resolved_config",
	})

	if view.Title != "Continue mr_paused_failure" {
		t.Fatalf("missionContinueSummaryView().Title = %q", view.Title)
	}
	lines := strings.Join(missionContinueSummaryLines(view), "\n")
	for _, want := range []string{
		"Run: mr_paused_failure",
		"Status: Paused - Failure",
		"Recovery: failure recovery",
		"Step: choose action",
		"Path: /tmp/workspace/mission.toml",
		"Provider: " + ProviderCodex,
		"Model: gpt-5.4-mini",
		"Effort: high",
		"Source: resolved config",
		"Guidance:",
		"Token budget: 200 limit · 50 remaining",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("missionContinueSummaryView() missing %q:\n%s", want, lines)
		}
	}
}

func TestMissionRunListItemsWithExecutionSummaryIgnoresMissingPhaseRun(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "List mission"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "implement"
prompt = "Implement"
mode = "mutate"
`)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	items := missionRunListItemsWithExecutionSummary(context.Background(), store, nil, []*MissionRun{{
		MissionRunID: "mr_missing_run",
		MissionPath:  missionPath,
		WorkspaceID:  "ws_test",
		CurrentPhase: 0,
		Phases: []PhaseStatus{{
			Name:  "implement",
			RunID: "run_missing",
		}},
	}})
	if len(items) != 1 {
		t.Fatalf("len(items) = %d, want 1", len(items))
	}
	if items[0].ExecutionProvider != "" || items[0].ExecutionModel != "" || items[0].ExecutionEffort != "" {
		t.Fatalf("execution summary = %+v, want empty summary on missing run", items[0])
	}
}

func TestMissionRunListItemsWithExecutionSummaryIncludesResolvedConfigSource(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "List mission"

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "mutate"
`)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionRun := &MissionRun{
		MissionRunID:  "mr_execution_source",
		WorkspaceID:   "ws_execution_source",
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
		MissionHash:   "hash_execution_source",
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusPending,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal: "List mission",
		Phases: []Phase{{
			Name:     "implement",
			Prompt:   "Implement",
			Provider: "codex",
			Model:    "gpt-5.4-mini",
			Effort:   "high",
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	items := missionRunListItemsWithExecutionSummary(context.Background(), store, nil, []*MissionRun{missionRun})
	if len(items) != 1 {
		t.Fatalf("len(items) = %d, want 1", len(items))
	}
	if items[0].ExecutionProvider != ProviderCodex || items[0].ExecutionModel != "gpt-5.4-mini" || items[0].ExecutionEffort != "high" {
		t.Fatalf("execution summary = %+v", items[0])
	}
	if items[0].ExecutionSource != "resolved_config" {
		t.Fatalf("ExecutionSource = %q, want resolved_config", items[0].ExecutionSource)
	}
}

func TestRunMissionListJSONIncludesExecutionSource(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "List mission"

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	missionRun := &MissionRun{
		MissionRunID:  "mr_list_source",
		WorkspaceID:   "ws_list_source",
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
		MissionHash:   "hash_list_source",
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusPending,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal: "List mission",
		Phases: []Phase{{
			Name:     "implement",
			Prompt:   "Implement",
			Provider: "codex",
			Model:    "gpt-5.4-mini",
			Effort:   "high",
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	if code := app.Run(context.Background(), []string{"mission", "list", "--json"}); code != 0 {
		t.Fatalf("Run(mission list --json) code = %d, stderr=%q", code, stderr.String())
	}
	var listed []missionRunListItem
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatalf("json.Unmarshal(list): %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("len(listed) = %d, want 1", len(listed))
	}
	if listed[0].ExecutionSource != "resolved_config" {
		t.Fatalf("ExecutionSource = %q, want resolved_config", listed[0].ExecutionSource)
	}
}

func TestMissionStatusIncludesSavepointState(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Inspect status savepoints"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "implement"
prompt = "Implement"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_status_savepoint",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_status_savepoint",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedSavepoint,
		CreatedAt:     "2026-03-22T00:00:00Z",
		UpdatedAt:     "2026-03-22T00:01:00Z",
		PendingSavepoint: &PendingSavepointRecord{
			Seq:         2,
			AttemptID:   "sp-002",
			PhaseIndex:  0,
			PhaseName:   "implement",
			RunID:       "run_impl",
			GitResolved: true,
			Commit:      "fedcba9876543210",
		},
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusCompleted,
			RunID:  "run_impl",
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	if err := store.UpsertRun(context.Background(), &RunRecord{
		RunID:         "run_impl",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     missionRun.CreatedAt,
		UpdatedAt:     missionRun.UpdatedAt,
		MissionPath:   missionPath,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
	}); err != nil {
		t.Fatalf("UpsertRun(run_impl): %v", err)
	}
	if err := missionpkg.AppendSavepoint(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), SavepointRecord{
		Seq:           1,
		AttemptID:     "sp-001",
		TS:            "2026-03-22T00:00:30Z",
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
		RunID:         "run_impl",
		Commit:        "0123456789abcdef",
		CreatedCommit: true,
		Message:       "candidate: finalize",
	}); err != nil {
		t.Fatalf("AppendSavepoint(): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json) code = %d, stderr=%q", code, stderr.String())
	}
	var status missionRunRenderPayload
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if status.LatestSavepoint == nil || status.LatestSavepoint.AttemptID != "sp-001" {
		t.Fatalf("status.LatestSavepoint = %+v", status.LatestSavepoint)
	}
	if status.PendingSavepoint == nil || status.PendingSavepoint.AttemptID != "sp-002" {
		t.Fatalf("status.PendingSavepoint = %+v", status.PendingSavepoint)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Savepoint: commit 0123456789ab after \"implement\"",
		"Pending savepoint: #2 sp-002 after \"implement\" (recording pending) fedcba987654",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status compact output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Savepoint: commit 0123456789ab after \"implement\" - candidate: finalize",
		"Pending savepoint: #2 sp-002 after \"implement\" (recording pending) fedcba987654",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission status output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionPromoteMergesCommittedCandidateIntoTarget(t *testing.T) {
	fixture := newMissionPromotionFixture(t)

	if err := os.MkdirAll(filepath.Join(fixture.sourceRoot, ".orxtr", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(source artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, ".orxtr", "artifacts", "seed.md"), []byte("seed\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(seed artifact): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(fixture.execRoot, ".orxtr", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(exec artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.execRoot, ".orxtr", "artifacts", "promoted.md"), []byte("local artifact\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec artifact): %v", err)
	}
	writeMissionPromotionSnapshot(t, fixture.store, fixture.missionRun, &Mission{
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "promote", "--json"}); code != 0 {
		t.Fatalf("Run(mission promote) code = %d, stderr=%q", code, stderr.String())
	}

	var result missionPromoteResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionPromoted {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || !result.Attempt.MergeSucceeded || !result.Attempt.VerificationPassed || result.Attempt.FinalCommit == "" {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	if !result.TrialWorktreeRemoved {
		t.Fatalf("trial worktree should be removed: %+v", result)
	}

	data, err := os.ReadFile(filepath.Join(fixture.sourceRoot, "app.txt"))
	if err != nil {
		t.Fatalf("ReadFile(source app): %v", err)
	}
	if string(data) != "candidate line\n" {
		t.Fatalf("source app.txt = %q", string(data))
	}
	if _, err := os.Stat(filepath.Join(fixture.sourceRoot, ".orxtr", "artifacts", "promoted.md")); !os.IsNotExist(err) {
		t.Fatalf("promoted artifact should remain local-only, err=%v", err)
	}
	if gitCurrentBranch(t, fixture.sourceRoot) != "main" {
		t.Fatalf("current branch = %q, want main", gitCurrentBranch(t, fixture.sourceRoot))
	}
	if gitRevParse(t, fixture.sourceRoot, "HEAD") != result.Attempt.FinalCommit {
		t.Fatalf("HEAD = %q, attempt.FinalCommit = %q", gitRevParse(t, fixture.sourceRoot, "HEAD"), result.Attempt.FinalCommit)
	}

	attempts, err := missionpkg.ReadPromotionAttempts(rundir.PromotionJSONLPath(fixture.store.MissionRunDir(fixture.missionRun.WorkspaceID, fixture.missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadPromotionAttempts(): %v", err)
	}
	if len(attempts) != 1 || attempts[0].FinalCommit == "" {
		t.Fatalf("promotion attempts = %+v", attempts)
	}
}

func TestRunMissionPromoteBlocksOnTrialMergeConflictEvaluatorFallback(t *testing.T) {
	fixture := newMissionPromotionFixture(t)

	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, "app.txt"), []byte("main line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(source app): %v", err)
	}
	runGit(t, fixture.sourceRoot, "add", "app.txt")
	runGit(t, fixture.sourceRoot, "commit", "-q", "-m", "main update")
	blockedHead := gitRevParse(t, fixture.sourceRoot, "HEAD")

	writeMissionPromotionSnapshot(t, fixture.store, fixture.missionRun, &Mission{
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "promote", "--json"}); code != 0 {
		t.Fatalf("Run(mission promote conflict) code = %d, stderr=%q", code, stderr.String())
	}

	var result missionPromoteResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionBlocked {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || result.Attempt.MergeSucceeded {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	if !strings.Contains(result.MissionRun.PromotionBlockedReason, "evaluator fallback") {
		t.Fatalf("blocked reason = %q", result.MissionRun.PromotionBlockedReason)
	}
	if !strings.Contains(result.Attempt.EvaluatorFallback, "build_evaluator") &&
		!strings.Contains(result.Attempt.EvaluatorFallback, "unavailable") &&
		!strings.Contains(result.Attempt.EvaluatorFallback, "E_PROVIDER_AUTH_REQUIRED") &&
		!strings.Contains(result.Attempt.EvaluatorFallback, "E_PROVIDER_NOT_FOUND") {
		t.Fatalf("evaluator fallback = %q", result.Attempt.EvaluatorFallback)
	}
	if gitRevParse(t, fixture.sourceRoot, "HEAD") != blockedHead {
		t.Fatalf("target branch moved unexpectedly: got %q want %q", gitRevParse(t, fixture.sourceRoot, "HEAD"), blockedHead)
	}
	data, err := os.ReadFile(filepath.Join(fixture.sourceRoot, "app.txt"))
	if err != nil {
		t.Fatalf("ReadFile(source app): %v", err)
	}
	if string(data) != "main line\n" {
		t.Fatalf("source app.txt = %q", string(data))
	}
}

func TestRunMissionPromoteBlocksOnIntegratedVerificationFailure(t *testing.T) {
	fixture := newMissionPromotionFixture(t)

	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	writeMissionPromotionSnapshot(t, fixture.store, fixture.missionRun, &Mission{
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'missing text' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "promote", "--json"}); code != 0 {
		t.Fatalf("Run(mission promote verify fail) code = %d, stderr=%q", code, stderr.String())
	}

	var result missionPromoteResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionBlocked {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || !result.Attempt.MergeSucceeded || result.Attempt.VerificationPassed {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	data, err := os.ReadFile(filepath.Join(fixture.sourceRoot, "app.txt"))
	if err != nil {
		t.Fatalf("ReadFile(source app): %v", err)
	}
	if string(data) != "base line\n" {
		t.Fatalf("source app.txt = %q", string(data))
	}
}

func TestRunMissionPromoteDetailPrintsAttemptJSON(t *testing.T) {
	fixture := newMissionPromotionFixture(t)

	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	writeMissionPromotionSnapshot(t, fixture.store, fixture.missionRun, &Mission{
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'missing text' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "promote", "--detail"}); code != 0 {
		t.Fatalf("Run(mission promote --detail) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"manual integration blocked:",
		`"verification_passed": false`,
		`"merge_succeeded": true`,
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission promote --detail output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionPromotePrefersWorkspaceLocalArtifactInTrialWorktree(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	fixture.missionRun.Phases[0].Artifacts = []string{"plan.md"}
	now := nowRFC3339(time.Now())
	producerRun := &RunRecord{
		RunID:                  "run_plan_artifact",
		WorkspaceID:            fixture.missionRun.WorkspaceID,
		WorkspaceRoot:          fixture.execRoot,
		SourceWorkspaceRoot:    fixture.sourceRoot,
		ExecutionWorkspaceRoot: fixture.execRoot,
		Provider:               ProviderCodex,
		Mode:                   ModeInspect,
		RuleSet:                "base",
		RuntimeState:           RuntimeCompleted,
		TaskState:              TaskDone,
		CreatedAt:              now,
		UpdatedAt:              now,
		EndedAt:                now,
		MissionRunID:           fixture.missionRun.MissionRunID,
		PhaseIndex:             0,
		PhaseName:              "implement",
	}
	if err := fixture.store.UpsertRun(context.Background(), producerRun); err != nil {
		t.Fatalf("UpsertRun(plan artifact): %v", err)
	}
	if _, err := missionpkg.WriteRunArtifact(fixture.store, producerRun, "plan.md", []byte("stale canonical plan\n"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(plan): %v", err)
	}
	manifest := missionpkg.NewArtifactManifest(fixture.missionRun.MissionRunID)
	manifest.Set("plan.md", producerRun.RunID)
	if err := missionpkg.PersistArtifactManifestLocalFirst(fixture.store, fixture.missionRun, manifest, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistArtifactManifestLocalFirst(): %v", err)
	}
	if err := os.Remove(rundir.ArtifactManifestPath(fixture.store.MissionRunDir(fixture.missionRun.WorkspaceID, fixture.missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root manifest): %v", err)
	}
	fixture.missionRun.Phases[0].RunID = producerRun.RunID
	if err := fixture.store.UpsertMissionRun(context.Background(), fixture.missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(plan artifact): %v", err)
	}

	currentRuntimeArtifact := filepath.Join(fixture.execRoot, ".orxtr", "runtime", "missions", fixture.missionRun.MissionRunID, "artifacts", "plan.md")
	if err := os.MkdirAll(filepath.Dir(currentRuntimeArtifact), 0o700); err != nil {
		t.Fatalf("MkdirAll(current runtime): %v", err)
	}
	if err := os.WriteFile(currentRuntimeArtifact, []byte("runtime current\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(current runtime): %v", err)
	}
	staleRuntimeArtifact := filepath.Join(fixture.execRoot, ".orxtr", "runtime", "missions", "mr_old", "artifacts", "stale.md")
	if err := os.MkdirAll(filepath.Dir(staleRuntimeArtifact), 0o700); err != nil {
		t.Fatalf("MkdirAll(stale runtime): %v", err)
	}
	if err := os.WriteFile(staleRuntimeArtifact, []byte("stale runtime\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stale runtime): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(fixture.execRoot, ".orxtr", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(legacy artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.execRoot, ".orxtr", "artifacts", "stale.md"), []byte("legacy stale\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(legacy stale): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.execRoot, ".orxtr", "local.toml"), []byte("local\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(local.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}

	writeMissionPromotionSnapshot(t, fixture.store, fixture.missionRun, &Mission{
		VerificationGates: []VerificationGate{{
			Name: "runtime-only-current",
			Command: strings.Join([]string{
				"test -f {{artifact_path:plan.md}}",
				"grep -q 'runtime current' {{artifact_path:plan.md}}",
				"test ! -e .orxtr/local.toml",
			}, " && "),
			FailureAction: schema.GateFailureEscalate,
		}},
	})

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "promote", "--json"}); code != 0 {
		t.Fatalf("Run(mission promote runtime projection) code = %d, stderr=%q", code, stderr.String())
	}

	var result missionPromoteResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionPromoted {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || !result.Attempt.MergeSucceeded || !result.Attempt.VerificationPassed {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	if !result.TrialWorktreeRemoved {
		t.Fatalf("trial worktree should be removed after promotion")
	}
}

func TestRunMissionPromoteBlocksLegacySnapshotGatePath(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	fixture.missionRun.Phases[0].Artifacts = []string{"plan.md"}
	if err := fixture.store.UpsertMissionRun(context.Background(), fixture.missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(plan artifact): %v", err)
	}

	currentRuntimeArtifact := filepath.Join(fixture.execRoot, ".orxtr", "runtime", "missions", fixture.missionRun.MissionRunID, "artifacts", "plan.md")
	if err := os.MkdirAll(filepath.Dir(currentRuntimeArtifact), 0o700); err != nil {
		t.Fatalf("MkdirAll(current runtime): %v", err)
	}
	if err := os.WriteFile(currentRuntimeArtifact, []byte("current plan\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(current runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}

	writeMissionPromotionSnapshot(t, fixture.store, fixture.missionRun, &Mission{
		VerificationGates: []VerificationGate{{
			Name:          "legacy-path",
			Command:       "test -f .orxtr/artifacts/plan.md",
			FailureAction: schema.GateFailureEscalate,
		}},
	})

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "promote", "--json"}); code != 0 {
		t.Fatalf("Run(mission promote legacy gate) code = %d, stderr=%q", code, stderr.String())
	}

	var result missionPromoteResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("json.Unmarshal(result): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionBlocked {
		t.Fatalf("promotion result = %+v", result)
	}
	if !strings.Contains(result.MissionRun.PromotionBlockedReason, "references legacy .orxtr/artifacts path") {
		t.Fatalf("blocked reason = %q", result.MissionRun.PromotionBlockedReason)
	}
	if result.Attempt == nil || result.Attempt.VerificationPassed {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
}

func loadMissionRunPrompt(t *testing.T, store *Store, runID string) string {
	t.Helper()
	run, err := store.GetRun(context.Background(), runID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	path := rundir.PromptCompiledPath(store.PathsForRun(run).RunDir)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(prompt): %v", err)
	}
	return string(data)
}

func writeWorktreeMissionFile(t *testing.T, root string) string {
	t.Helper()
	missionPath := filepath.Join(root, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Worktree mission"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "inspect"
prompt = "Inspect the repository"
provider = "codex"
mode = "inspect"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	return missionPath
}

func gitBranchExists(t *testing.T, dir string, branch string) bool {
	t.Helper()
	cmd := exec.Command("git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = dir
	return cmd.Run() == nil
}

type missionPromotionFixture struct {
	sourceRoot string
	execRoot   string
	store      *Store
	missionRun *MissionRun
}

func newMissionPromotionFixture(t *testing.T) missionPromotionFixture {
	t.Helper()
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "app.txt"), []byte("base line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(app.txt): %v", err)
	}
	runGit(t, sourceRoot, "add", "app.txt")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	execRoot := filepath.Join(t.TempDir(), "worktree")
	branchName := "github.com/mssoftjp/orxtr/test-promotion"
	runGit(t, sourceRoot, "worktree", "add", "-q", "-b", branchName, execRoot)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(sourceRoot); err != nil {
		t.Fatalf("Chdir(sourceRoot): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}
	execWorkspace, err := ResolveWorkspace(execRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(exec): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), execWorkspace); err != nil {
		t.Fatalf("EnsureWorkspace(exec): %v", err)
	}

	now := nowRFC3339(time.Now())
	missionRun := &MissionRun{
		MissionRunID:           "mr_promote",
		WorkspaceID:            execWorkspace.WorkspaceID,
		WorkspaceRoot:          execWorkspace.WorkspaceRoot,
		RepoID:                 execWorkspace.RepoID,
		SourceWorkspaceRoot:    sourceWorkspace.WorkspaceRoot,
		ExecutionWorkspaceID:   execWorkspace.WorkspaceID,
		ExecutionWorkspaceRoot: execWorkspace.WorkspaceRoot,
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "main",
		CandidateBranch:        branchName,
		BaseHead:               gitRevParse(t, sourceRoot, "main"),
		PromotionStatus:        schema.PromotionReady,
		PromotionStrategy:      schema.PromotionStrategyMerge,
		MissionPath:            filepath.Join(execWorkspace.WorkspaceRoot, "mission.toml"),
		MissionHash:            "hash_promote",
		Status:                 MissionRunCompleted,
		CreatedAt:              now,
		UpdatedAt:              now,
		CompletedAt:            now,
		Phases:                 []PhaseStatus{{Name: "implement", Status: PhaseStatusCompleted}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	return missionPromotionFixture{
		sourceRoot: sourceRoot,
		execRoot:   execRoot,
		store:      store,
		missionRun: missionRun,
	}
}

func writeMissionPromotionSnapshot(t *testing.T, store *Store, missionRun *MissionRun, snapshot *Mission) {
	t.Helper()
	path := rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	if err := missionpkg.WriteMissionSnapshot(path, snapshot); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}
}

func gitRevParse(t *testing.T, dir string, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", ref)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git rev-parse %s failed: %v\n%s", ref, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func gitCurrentBranch(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "symbolic-ref", "--quiet", "--short", "HEAD")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git symbolic-ref failed: %v\n%s", err, string(out))
	}
	return strings.TrimSpace(string(out))
}
