package orxtr

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestE2EPhasedMissionMutatesCLIAndPassesVerification(t *testing.T) {
	modCache := goEnvValue(t, "GOMODCACHE")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GOMODCACHE", modCache)
	t.Setenv("GOCACHE", filepath.Join(t.TempDir(), "go-build"))
	t.Setenv("ORXTR_STATE_ROOT", filepath.Join(t.TempDir(), "state"))

	repoRoot := filepath.Clean(filepath.Join(mustGetwd(t), "..", ".."))
	binPath := filepath.Join(t.TempDir(), "orxtr")
	build := exec.Command("go", "build", "-o", binPath, "./cmd/orxtr")
	build.Dir = repoRoot
	build.Env = os.Environ()
	out, err := build.CombinedOutput()
	if err != nil {
		t.Fatalf("build orxtr binary: %v\n%s", err, out)
	}

	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	writeMissionCLIFixture(t, workspace)

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(workspace, ".orxtr", "config.toml"), []byte(fmt.Sprintf(`
default_provider = "codex"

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
`, codexPath, claudePath)), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Setenv("FAKE_CLAUDE_ARTIFACTS_JSON", `{"plan.md":"# Plan\n\nAdd a list command that prints numbered items from the CLI arguments.\n"}`)
	t.Setenv("FAKE_CLAUDE_PHASE_COMPLETION_SUMMARY_MD", `{"proceed":true,"recommendation":"phase complete","criteria_assessment":[],"output_verification":{"expected":["plan.md"],"found":["plan.md"],"missing":[]},"forbidden_check":{"violations":[]},"quality":{"rating":"sufficient","concerns":[]},"confidence":0.95}`)
	t.Setenv("FAKE_CODEX_SUMMARY_MD", "implemented the list command")
	t.Setenv("FAKE_CODEX_PHASE_COMPLETION_SUMMARY_MD", `{"proceed":true,"recommendation":"phase complete","criteria_assessment":[],"output_verification":{"expected":["implementation.md"],"found":["implementation.md"],"missing":[]},"forbidden_check":{"violations":[]},"quality":{"rating":"sufficient","concerns":[]},"confidence":0.95}`)
	t.Setenv("FAKE_CODEX_ARTIFACTS_JSON", `{"implementation.md":"# Implementation\n\nAdded a `+"`list`"+` command that prints numbered items.\n"}`)
	t.Setenv("FAKE_CODEX_WRITE_FILES_JSON", marshalFakeFilesJSON(t, map[string]string{
		"cmd/todo/main.go": `package main

import (
	"fmt"
	"os"
	"strings"
)

func run(args []string) (string, int) {
	if len(args) == 0 {
		return "usage: todo <command> [items...]", 1
	}
	switch args[0] {
	case "list":
		if len(args) == 1 {
			return "no todo items", 0
		}
		lines := make([]string, 0, len(args)-1)
		for i, item := range args[1:] {
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, item))
		}
		return strings.Join(lines, "\n"), 0
	case "add":
		return "add is not implemented yet", 1
	default:
		return fmt.Sprintf("unknown command %q", args[0]), 1
	}
}

func main() {
	out, code := run(os.Args[1:])
	if strings.TrimSpace(out) != "" {
		fmt.Println(out)
	}
	os.Exit(code)
}
`,
	}))

	missionPath := filepath.Join(workspace, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Implement a tiny todo CLI workflow"
tasks = ["plan the change", "implement the list command"]
done_criteria = ["the list command prints numbered items", "go test ./... passes"]

[[verification_gates]]
name = "go-test"
command = "if grep -q 'case \"list\"' cmd/todo/main.go; then go test ./...; else test -s '{{artifact_path:plan.md}}'; fi"
failure_action = "escalate"

[[phases]]
name = "plan"
provider = "claude"
mode = "inspect"
outputs = ["plan.md"]
prompt = """
Write a concise implementation plan for the todo CLI.
"""

[[phases]]
name = "implement"
provider = "codex"
mode = "mutate"
inputs = ["plan.md"]
outputs = ["implementation.md"]
prompt = """
Use {{artifact:plan.md}} to implement the list command in the tiny todo CLI.
Return a short implementation note as the implementation.md artifact.
"""
`), 0o600); err != nil {
		t.Fatalf("write mission: %v", err)
	}

	validateOut := runCmd(t, workspace, binPath, "mission", "validate", "--json", missionPath)
	var validateReport missionValidationReport
	if err := json.Unmarshal([]byte(commandJSONPayload(validateOut)), &validateReport); err != nil {
		t.Fatalf("parse mission validate output: %v\n%s", err, validateOut)
	}
	if len(validateReport.Providers) != 2 || validateReport.Providers[0] != ProviderClaude || validateReport.Providers[1] != ProviderCodex {
		t.Fatalf("validate providers = %+v", validateReport.Providers)
	}
	if len(validateReport.PhaseBudgets) != 2 {
		t.Fatalf("validate phase budgets = %+v", validateReport.PhaseBudgets)
	}
	if !validateReport.PhaseBudgets[0].Evaluator.Enabled || validateReport.PhaseBudgets[0].Evaluator.EnabledSource != "mission_default" || validateReport.PhaseBudgets[0].Evaluator.Provider != ProviderClaude || validateReport.PhaseBudgets[0].Evaluator.ProviderSource != "phase_provider" {
		t.Fatalf("validate phase 0 evaluator = %+v", validateReport.PhaseBudgets[0].Evaluator)
	}
	if !validateReport.PhaseBudgets[0].Evaluator.PhaseCompletionEnabled {
		t.Fatalf("validate phase 0 phase completion = %+v", validateReport.PhaseBudgets[0].Evaluator)
	}
	if !validateReport.PhaseBudgets[1].Evaluator.Enabled || validateReport.PhaseBudgets[1].Evaluator.Provider != ProviderCodex || validateReport.PhaseBudgets[1].Evaluator.ProviderSource != "phase_provider" {
		t.Fatalf("validate phase 1 evaluator = %+v", validateReport.PhaseBudgets[1].Evaluator)
	}
	if !validateReport.PhaseBudgets[1].Evaluator.PhaseCompletionEnabled {
		t.Fatalf("validate phase 1 phase completion = %+v", validateReport.PhaseBudgets[1].Evaluator)
	}

	startOut := runCmd(t, workspace, binPath, "mission", "start", "--json", missionPath)
	var started MissionRun
	if err := json.Unmarshal([]byte(commandJSONPayload(startOut)), &started); err != nil {
		t.Fatalf("parse mission start output: %v\n%s", err, startOut)
	}
	if started.Status != MissionRunCompleted || len(started.Phases) != 2 {
		t.Fatalf("started = %+v", started)
	}
	if len(started.VerificationResults) != 2 || !started.VerificationResults[0].Passed || !started.VerificationResults[1].Passed {
		t.Fatalf("verification results = %+v", started.VerificationResults)
	}
	if len(started.Phases[0].VerificationResults) != 1 || len(started.Phases[1].VerificationResults) != 1 {
		t.Fatalf("phase verification results = %+v", started.Phases)
	}
	if started.Phases[0].Artifacts[0] != "plan.md" || started.Phases[1].Artifacts[0] != "implementation.md" {
		t.Fatalf("phase artifacts = %+v", started.Phases)
	}

	mainData, err := os.ReadFile(filepath.Join(workspace, "cmd", "todo", "main.go"))
	if err != nil {
		t.Fatalf("read mutated main.go: %v", err)
	}
	if !strings.Contains(string(mainData), `case "list":`) {
		t.Fatalf("mutated main.go missing list command:\n%s", string(mainData))
	}

	artifactOut := runCmd(t, workspace, binPath, "mission", "artifact", started.MissionRunID, "implementation.md")
	if !strings.Contains(artifactOut, "Added a `list` command") {
		t.Fatalf("mission artifact output = %q", artifactOut)
	}

	statusOut := runCmd(t, workspace, binPath, "mission", "status", "--json", started.MissionRunID)
	var status missionRunRenderPayload
	if err := json.Unmarshal([]byte(commandJSONPayload(statusOut)), &status); err != nil {
		t.Fatalf("parse mission status output: %v\n%s", err, statusOut)
	}
	if status.Status != MissionRunCompleted || len(status.PhaseEvaluators) != 2 {
		t.Fatalf("status payload = %+v", status)
	}
	if status.PhaseEvaluators[0].Resolution == nil || status.PhaseEvaluators[0].Resolution.EnabledSource != "mission_default" || status.PhaseEvaluators[0].Resolution.Provider != ProviderClaude || status.PhaseEvaluators[0].Resolution.ProviderSource != "run_provider" {
		t.Fatalf("status phase 0 evaluator = %+v", status.PhaseEvaluators[0])
	}
	if !status.PhaseEvaluators[0].Resolution.PhaseCompletionEnabled {
		t.Fatalf("status phase 0 phase completion = %+v", status.PhaseEvaluators[0].Resolution)
	}
	if status.PhaseEvaluators[1].Resolution == nil || status.PhaseEvaluators[1].Resolution.Provider != ProviderCodex || status.PhaseEvaluators[1].Resolution.ProviderSource != "run_provider" {
		t.Fatalf("status phase 1 evaluator = %+v", status.PhaseEvaluators[1])
	}
	if !status.PhaseEvaluators[1].Resolution.PhaseCompletionEnabled {
		t.Fatalf("status phase 1 phase completion = %+v", status.PhaseEvaluators[1].Resolution)
	}

	showOut := runCmd(t, workspace, binPath, "mission", "show", "--json", started.MissionRunID)
	var shown missionShowReport
	if err := json.Unmarshal([]byte(commandJSONPayload(showOut)), &shown); err != nil {
		t.Fatalf("parse mission show output: %v\n%s", err, showOut)
	}
	if shown.ReportRun == nil || shown.ReportRun.Status != MissionRunCompleted {
		t.Fatalf("shown = %+v", shown)
	}
	if len(shown.Phases) != 2 || shown.Phases[0].Provider != ProviderClaude || shown.Phases[1].Provider != ProviderCodex {
		t.Fatalf("shown phases = %+v", shown.Phases)
	}
	if shown.Phases[0].Evaluator == nil || shown.Phases[0].Evaluator.Provider != ProviderClaude || shown.Phases[0].Evaluator.ProviderSource != "run_provider" {
		t.Fatalf("shown phase 0 evaluator = %+v", shown.Phases[0].Evaluator)
	}
	if shown.Phases[1].Evaluator == nil || shown.Phases[1].Evaluator.Provider != ProviderCodex || shown.Phases[1].Evaluator.ProviderSource != "run_provider" {
		t.Fatalf("shown phase 1 evaluator = %+v", shown.Phases[1].Evaluator)
	}
	if shown.ReportRun.VerificationSummary == "" || len(shown.ReportRun.VerificationResults) != 2 || !shown.ReportRun.VerificationResults[0].Passed || !shown.ReportRun.VerificationResults[1].Passed {
		t.Fatalf("shown verification = %+v / %q", shown.ReportRun.VerificationResults, shown.ReportRun.VerificationSummary)
	}
	if shown.Phases[0].Verification == nil || shown.Phases[1].Verification == nil {
		t.Fatalf("shown phase verification = %+v", shown.Phases)
	}

	verify := exec.Command("go", "test", "./...")
	verify.Dir = workspace
	verify.Env = os.Environ()
	verifyOut, err := verify.CombinedOutput()
	if err != nil {
		t.Fatalf("go test fixture workspace: %v\n%s", err, verifyOut)
	}
}

func TestE2ECrossProviderMissionWorkflow(t *testing.T) {
	if os.Getenv("ORXTR_E2E_CODEX") != "1" || os.Getenv("ORXTR_E2E_CLAUDE") != "1" {
		t.Skip("set ORXTR_E2E_CODEX=1 and ORXTR_E2E_CLAUDE=1 to run real cross-provider mission smoke tests")
	}
	if os.Getenv("CODEX_SANDBOX_NETWORK_DISABLED") == "1" {
		t.Skip("real cross-provider mission smoke tests require network access")
	}
	t.Setenv("ORXTR_STATE_ROOT", filepath.Join(t.TempDir(), "state"))

	repoRoot := filepath.Clean(filepath.Join(mustGetwd(t), "..", ".."))
	binPath := filepath.Join(t.TempDir(), "orxtr")
	build := exec.Command("go", "build", "-o", binPath, "./cmd/orxtr")
	build.Dir = repoRoot
	build.Env = os.Environ()
	out, err := build.CombinedOutput()
	if err != nil {
		t.Fatalf("build orxtr binary: %v\n%s", err, out)
	}

	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".orxtr", "config.toml"), []byte(`
default_provider = "codex"

[execution_policy]
allow_outside_git = true

[providers.codex]

[providers.claude]
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	missionPath := filepath.Join(workspace, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Cross provider smoke mission"
tasks = ["plan", "implement"]
done_criteria = ["phases complete"]

[[phases]]
name = "plan"
provider = "claude"
mode = "inspect"
outputs = ["plan.md"]
prompt = """
Return exactly one valid final schema response.
Set task_state to done.
Set summary_md to "claude plan complete".
Set next_action to "none".
Set questions to [].
Set warnings to [].
Set artifacts to {"plan.md":"# Plan\n\n1. Create notes.md\n2. Keep it brief.\n"}.
Do not use tools.
"""

[[phases]]
name = "implement"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["notes.md"]
prompt = """
Read the provided artifact first.
Return exactly one valid final schema response.
Set task_state to done.
Set summary_md to "codex implementation complete".
Set next_action to "none".
Set questions to [].
Set warnings to [].
Set artifacts to {"notes.md":"Implemented from the claude plan.\n"}.
Do not use tools.
"""
`), 0o600); err != nil {
		t.Fatalf("write mission: %v", err)
	}

	validateOut := runCmd(t, workspace, binPath, "mission", "validate", "--json", missionPath)
	var validateReport missionValidationReport
	if err := json.Unmarshal([]byte(validateOut), &validateReport); err != nil {
		t.Fatalf("parse mission validate output: %v\n%s", err, validateOut)
	}
	if len(validateReport.Providers) != 2 {
		t.Fatalf("validate providers = %+v", validateReport.Providers)
	}

	startOut := runCmd(t, workspace, binPath, "mission", "start", "--json", missionPath)
	var started MissionRun
	if err := json.Unmarshal([]byte(startOut), &started); err != nil {
		t.Fatalf("parse mission start output: %v\n%s", err, startOut)
	}
	if started.Status != MissionRunCompleted || len(started.Phases) != 2 {
		t.Fatalf("started = %+v", started)
	}

	showOut := runCmd(t, workspace, binPath, "mission", "show", "--json", started.MissionRunID)
	var shown missionShowReport
	if err := json.Unmarshal([]byte(showOut), &shown); err != nil {
		t.Fatalf("parse mission show output: %v\n%s", err, showOut)
	}
	if shown.ReportRun == nil || shown.ReportRun.Status != MissionRunCompleted {
		t.Fatalf("shown = %+v", shown)
	}
	if len(shown.Phases) != 2 || shown.Phases[0].Provider != ProviderClaude || shown.Phases[1].Provider != ProviderCodex {
		t.Fatalf("shown.Phases = %+v", shown.Phases)
	}

	artifactOut := runCmd(t, workspace, binPath, "mission", "artifact", started.MissionRunID, "plan.md")
	if artifactOut == "" {
		t.Fatal("mission artifact returned empty output")
	}

	statusDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(statusDeadline) {
		statusOut := runCmd(t, workspace, binPath, "mission", "status", "--json", started.MissionRunID)
		var current MissionRun
		if err := json.Unmarshal([]byte(statusOut), &current); err != nil {
			t.Fatalf("parse mission status output: %v\n%s", err, statusOut)
		}
		if current.Status == MissionRunCompleted {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("mission %s did not remain completed", started.MissionRunID)
}

func writeMissionCLIFixture(t *testing.T, workspace string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(workspace, "cmd", "todo"), 0o700); err != nil {
		t.Fatalf("mkdir cmd/todo: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "go.mod"), []byte(`module example.com/todo

go 1.24
`), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "cmd", "todo", "main.go"), []byte(`package main

import (
	"fmt"
	"os"
	"strings"
)

func run(args []string) (string, int) {
	if len(args) == 0 {
		return "usage: todo <command> [items...]", 1
	}
	switch args[0] {
	case "add":
		return "add is not implemented yet", 1
	default:
		return fmt.Sprintf("unknown command %q", args[0]), 1
	}
}

func main() {
	out, code := run(os.Args[1:])
	if strings.TrimSpace(out) != "" {
		fmt.Println(out)
	}
	os.Exit(code)
}
`), 0o600); err != nil {
		t.Fatalf("write initial main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "cmd", "todo", "main_test.go"), []byte(`package main

import "testing"

func TestRunListCommand(t *testing.T) {
	out, code := run([]string{"list", "milk", "bread"})
	if code != 0 {
		t.Fatalf("run(list) code = %d, want 0", code)
	}
	if out != "1. milk\n2. bread" {
		t.Fatalf("run(list) output = %q", out)
	}
}
`), 0o600); err != nil {
		t.Fatalf("write main_test.go: %v", err)
	}
	init := exec.Command("git", "init")
	init.Dir = workspace
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("git init fixture workspace: %v\n%s", err, out)
	}
}

func marshalFakeFilesJSON(t *testing.T, files map[string]string) string {
	t.Helper()
	data, err := json.Marshal(files)
	if err != nil {
		t.Fatalf("json.Marshal(fake files): %v", err)
	}
	return string(data)
}

func goEnvValue(t *testing.T, key string) string {
	t.Helper()
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	cmd := exec.Command("go", "env", key)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go env %s: %v\n%s", key, err, out)
	}
	value := strings.TrimSpace(string(out))
	if value == "" {
		t.Fatalf("go env %s returned empty value", key)
	}
	return value
}

func commandJSONPayload(output string) string {
	output = strings.TrimSpace(output)
	if output == "" {
		return output
	}
	for i := len(output) - 1; i >= 0; i-- {
		switch output[i] {
		case '{', '[':
			candidate := strings.TrimSpace(output[i:])
			if json.Valid([]byte(candidate)) {
				return candidate
			}
		}
	}
	return output
}
