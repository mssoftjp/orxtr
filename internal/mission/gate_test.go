package mission

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestRunGatesAllPass(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test ./...", FailureAction: "retry"},
			{Name: "lint", Command: "golangci-lint run", FailureAction: "escalate"},
		},
	}
	deps := GateDeps{
		RunCommand: func(_ context.Context, _, _ string) (string, int, error) {
			return "ok", 0, nil
		},
	}
	results, err := RunGates(context.Background(), m, "/tmp", deps)
	if err != nil {
		t.Fatalf("RunGates: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results len = %d, want 2", len(results))
	}
	for i, r := range results {
		if !r.Passed {
			t.Errorf("gate[%d] should pass", i)
		}
	}
}

func TestRunGatesFailRetry(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test", FailureAction: "retry"},
			{Name: "lint", Command: "lint", FailureAction: "escalate"},
		},
	}
	callCount := 0
	deps := GateDeps{
		RunCommand: func(_ context.Context, _, cmd string) (string, int, error) {
			callCount++
			if cmd == "go test" {
				return "FAIL", 1, nil
			}
			return "ok", 0, nil
		},
	}
	results, err := RunGates(context.Background(), m, "/tmp", deps)
	if err != nil {
		t.Fatalf("RunGates: %v", err)
	}
	// retry doesn't stop the chain, so both gates should run
	if len(results) != 2 {
		t.Fatalf("results len = %d, want 2", len(results))
	}
	if results[0].Passed {
		t.Error("gate[0] should fail")
	}
	if !results[1].Passed {
		t.Error("gate[1] should pass")
	}
}

func TestRunGatesFailEscalateStopsEarly(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{
			{Name: "lint", Command: "lint", FailureAction: "escalate"},
			{Name: "test", Command: "go test", FailureAction: "retry"},
		},
	}
	deps := GateDeps{
		RunCommand: func(_ context.Context, _, cmd string) (string, int, error) {
			if cmd == "lint" {
				return "lint error", 1, nil
			}
			return "ok", 0, nil
		},
	}
	results, err := RunGates(context.Background(), m, "/tmp", deps)
	if err != nil {
		t.Fatalf("RunGates: %v", err)
	}
	// escalate stops after first failure
	if len(results) != 1 {
		t.Fatalf("results len = %d, want 1 (should stop at escalate)", len(results))
	}
	if results[0].Passed {
		t.Error("gate[0] should fail")
	}
}

func TestRunGatesNilMission(t *testing.T) {
	results, err := RunGates(context.Background(), nil, "/tmp", GateDeps{})
	if err != nil {
		t.Fatalf("RunGates: %v", err)
	}
	if results != nil {
		t.Error("expected nil results for nil mission")
	}
}

func TestRunGatesNoGates(t *testing.T) {
	m := &schema.Mission{Goal: "test"}
	results, err := RunGates(context.Background(), m, "/tmp", GateDeps{})
	if err != nil {
		t.Fatalf("RunGates: %v", err)
	}
	if results != nil {
		t.Error("expected nil results for empty gates")
	}
}

func TestRunGatesCommandError(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test", FailureAction: "retry"},
		},
	}
	deps := GateDeps{
		RunCommand: func(_ context.Context, _, _ string) (string, int, error) {
			return "", -1, fmt.Errorf("exec failed")
		},
	}
	_, err := RunGates(context.Background(), m, "/tmp", deps)
	if err == nil {
		t.Fatal("expected error for command execution failure")
	}
}

func TestRunGatesDefaultFailureAction(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test", FailureAction: ""},
		},
	}
	deps := GateDeps{
		RunCommand: func(_ context.Context, _, _ string) (string, int, error) {
			return "FAIL", 1, nil
		},
	}
	results, err := RunGates(context.Background(), m, "/tmp", deps)
	if err != nil {
		t.Fatalf("RunGates: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results len = %d", len(results))
	}
	if results[0].FailureAction != schema.GateFailureRetry {
		t.Errorf("default failure_action = %q, want %q", results[0].FailureAction, schema.GateFailureRetry)
	}
}

func TestRunGatesResolvesArtifactPathTemplate(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{
			{Name: "artifact-check", Command: "test -s {{artifact_path:plan.md}}"},
		},
	}
	deps := GateDeps{
		Artifacts: map[string]ResolvedArtifact{
			"plan.md": {Name: "plan.md", Path: "/tmp/runtime/plan.md"},
		},
		RunCommand: func(_ context.Context, _, command string) (string, int, error) {
			if command != "test -s '/tmp/runtime/plan.md'" {
				t.Fatalf("resolved command = %q", command)
			}
			return "ok", 0, nil
		},
	}
	results, err := RunGates(context.Background(), m, "/tmp", deps)
	if err != nil {
		t.Fatalf("RunGates: %v", err)
	}
	if len(results) != 1 || results[0].Command != "test -s '/tmp/runtime/plan.md'" {
		t.Fatalf("results = %+v", results)
	}
}

func TestRunGatesSkipsWhenPreconditionIsUnmet(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{{
			Name:          "cross-provider",
			Command:       "go test ./...",
			FailureAction: schema.GateFailureEscalate,
			Class:         schema.VerificationGateClassEnvironment,
			Precondition:  "provider_auth:claude",
		}},
	}
	runCalled := false
	results, err := RunGates(context.Background(), m, "/tmp", GateDeps{
		EvaluatePrecondition: func(context.Context, schema.VerificationGate) (GatePreconditionResult, error) {
			return GatePreconditionResult{Reason: "claude auth is not ready"}, nil
		},
		RunCommand: func(_ context.Context, _, _ string) (string, int, error) {
			runCalled = true
			return "", 0, nil
		},
	})
	if err != nil {
		t.Fatalf("RunGates(): %v", err)
	}
	if runCalled {
		t.Fatal("RunCommand should not be called when a gate precondition is unmet")
	}
	if len(results) != 1 || !results[0].Skipped {
		t.Fatalf("results = %+v", results)
	}
	summary, allPassed := GatesSummary(results)
	if !allPassed {
		t.Fatalf("allPassed = false, want true; summary=%q", summary)
	}
	if !strings.Contains(summary, "SKIP") || !strings.Contains(summary, "claude auth is not ready") {
		t.Fatalf("summary = %q", summary)
	}
}

func TestRunGatesRejectsLegacySnapshotPathAtExecution(t *testing.T) {
	m := &schema.Mission{
		Goal: "test",
		VerificationGates: []schema.VerificationGate{
			{Name: "artifact-check", Command: "test -s .orxtr/artifacts/plan.md"},
		},
	}
	_, err := RunGates(context.Background(), m, "/tmp", GateDeps{
		Artifacts: map[string]ResolvedArtifact{
			"plan.md": {Name: "plan.md", Path: "/tmp/runtime/plan.md"},
		},
		RunCommand: func(_ context.Context, _, _ string) (string, int, error) {
			t.Fatal("RunCommand should not be called when validation fails")
			return "", 0, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "references legacy .orxtr/artifacts path") {
		t.Fatalf("RunGates() error = %v", err)
	}
}

func TestGatesSummary(t *testing.T) {
	results := []GateResult{
		{Name: "test", Passed: true, ExitCode: 0},
		{Name: "lint", Passed: false, ExitCode: 1},
	}
	summary, allPassed := GatesSummary(results)
	if allPassed {
		t.Error("allPassed should be false")
	}
	if summary == "" {
		t.Error("summary should not be empty")
	}
}

func TestMissionRunGateArtifactsThroughPhase(t *testing.T) {
	snapshot := &schema.Mission{
		Phases: []schema.Phase{
			{Name: "plan", Outputs: []string{"plan.md"}},
			{Name: "implement", Outputs: []string{"patch.diff"}},
		},
	}
	phases := []schema.PhaseStatus{
		{Name: "plan", Artifacts: []string{"notes.md"}},
		{Name: "implement", Artifacts: []string{"report.md"}},
	}

	artifacts := MissionRunGateArtifactsThroughPhase("/workspace", "mr_123", phases, snapshot, 0)
	if len(artifacts) != 2 {
		t.Fatalf("len(artifacts) = %d, want 2", len(artifacts))
	}
	if _, ok := artifacts["plan.md"]; !ok {
		t.Fatalf("artifacts missing plan.md: %+v", artifacts)
	}
	if _, ok := artifacts["notes.md"]; !ok {
		t.Fatalf("artifacts missing notes.md: %+v", artifacts)
	}
	if _, ok := artifacts["patch.diff"]; ok {
		t.Fatalf("artifacts unexpectedly include later phase output: %+v", artifacts)
	}

	allArtifacts := MissionRunGateArtifacts("/workspace", "mr_123", phases, snapshot)
	if len(allArtifacts) != 4 {
		t.Fatalf("len(allArtifacts) = %d, want 4", len(allArtifacts))
	}
	if got := allArtifacts["report.md"].Path; got != filepath.Join("/workspace", ".orxtr", "runtime", "missions", "mr_123", "artifacts", "report.md") {
		t.Fatalf("report path = %q", got)
	}
}

func TestGatesSummaryAllPass(t *testing.T) {
	results := []GateResult{
		{Name: "test", Passed: true, ExitCode: 0},
	}
	_, allPassed := GatesSummary(results)
	if !allPassed {
		t.Error("allPassed should be true")
	}
}

func TestGatesSummaryEmpty(t *testing.T) {
	summary, allPassed := GatesSummary(nil)
	if !allPassed {
		t.Error("empty gates should count as all passed")
	}
	if summary == "" {
		t.Error("summary should not be empty")
	}
}

func TestMissionRunGateArtifactsThroughPhaseIncludesDeclaredMissingOutputs(t *testing.T) {
	artifacts := MissionRunGateArtifactsThroughPhase("/workspace", "mr_123", []schema.PhaseStatus{
		{Artifacts: []string{"present.md"}},
	}, &schema.Mission{
		Phases: []schema.Phase{
			{Outputs: []string{"present.md", "missing.md"}},
		},
	}, 0)

	if len(artifacts) != 2 {
		t.Fatalf("artifacts len = %d, want 2 (%+v)", len(artifacts), artifacts)
	}
	if artifacts["present.md"].Path != "/workspace/.orxtr/runtime/missions/mr_123/artifacts/present.md" {
		t.Fatalf("present artifact path = %q", artifacts["present.md"].Path)
	}
	if artifacts["missing.md"].Path != "/workspace/.orxtr/runtime/missions/mr_123/artifacts/missing.md" {
		t.Fatalf("missing artifact path = %q", artifacts["missing.md"].Path)
	}
}

func TestDefaultRunCommandUsesIsolatedTempAndGoCache(t *testing.T) {
	workspaceRoot := t.TempDir()
	resolvedWorkspaceRoot, err := filepath.EvalSymlinks(workspaceRoot)
	if err != nil {
		resolvedWorkspaceRoot = workspaceRoot
	}
	output, exitCode, err := DefaultRunCommand(context.Background(), workspaceRoot, `printf '%s
%s
%s
%s
%s
' "$PWD" "$TMPDIR" "$TMP" "$TEMP" "$GOCACHE"`)
	if err != nil {
		t.Fatalf("DefaultRunCommand(): %v", err)
	}
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, want 0, output=%q", exitCode, output)
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 5 {
		t.Fatalf("output lines = %d, want 5: %q", len(lines), output)
	}
	if lines[0] != resolvedWorkspaceRoot {
		t.Fatalf("pwd = %q, want %q", lines[0], resolvedWorkspaceRoot)
	}
	for i, path := range lines[1:] {
		if path == "" {
			t.Fatalf("env path %d is empty", i)
		}
		if strings.HasPrefix(path, workspaceRoot+string(os.PathSeparator)) || path == workspaceRoot {
			t.Fatalf("env path %q should not live under workspace root %q", path, workspaceRoot)
		}
	}
	if !strings.Contains(lines[4], "go-build") {
		t.Fatalf("GOCACHE path = %q, want isolated go-build dir", lines[4])
	}
}
