package mission

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/schema"
)

// GateResult captures the outcome of running a single verification gate.
type GateResult struct {
	Name          string `json:"name"`
	Command       string `json:"command"`
	Passed        bool   `json:"passed"`
	Output        string `json:"output"`
	ExitCode      int    `json:"exit_code"`
	FailureAction string `json:"failure_action"`
	Class         string `json:"class,omitempty"`
	Precondition  string `json:"precondition,omitempty"`
	Skipped       bool   `json:"skipped,omitempty"`
	SkipReason    string `json:"skip_reason,omitempty"`
}

type GatePreconditionResult struct {
	Met    bool
	Reason string
}

// GateDeps provides injectable execution dependencies for gate running.
type GateDeps struct {
	RunCommand           func(ctx context.Context, dir, command string) (output string, exitCode int, err error)
	Artifacts            map[string]ResolvedArtifact
	EvaluatePrecondition func(context.Context, schema.VerificationGate) (GatePreconditionResult, error)
}

// DefaultRunCommand executes a shell command in the given directory.
func DefaultRunCommand(ctx context.Context, dir, command string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	gateEnvRoot, err := os.MkdirTemp("", "orxtr-gate-env-")
	if err != nil {
		return "", -1, fmt.Errorf("create gate temp root: %w", err)
	}
	defer func() { _ = os.RemoveAll(gateEnvRoot) }()
	gateTmpDir := filepath.Join(gateEnvRoot, "tmp")
	goCacheDir := filepath.Join(gateEnvRoot, "go-build")
	goTmpDir := filepath.Join(gateEnvRoot, "go-tmp")
	for _, path := range []string{gateTmpDir, goCacheDir, goTmpDir} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return "", -1, fmt.Errorf("prepare gate temp path %q: %w", path, err)
		}
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"TMPDIR="+gateTmpDir,
		"TMP="+gateTmpDir,
		"TEMP="+gateTmpDir,
		"GOCACHE="+goCacheDir,
		"GOTMPDIR="+goTmpDir,
	)
	out, err := cmd.CombinedOutput()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return string(out), -1, err
		}
	}
	return string(out), exitCode, nil
}

// RunGates executes all verification gates from a mission and returns results.
// It stops early when a gate fails with "escalate" action.
func RunGates(ctx context.Context, m *schema.Mission, workspaceRoot string, deps GateDeps) ([]GateResult, error) {
	if m == nil || len(m.VerificationGates) == 0 {
		return nil, nil
	}
	runCmd := deps.RunCommand
	if runCmd == nil {
		runCmd = DefaultRunCommand
	}
	var results []GateResult
	for _, gate := range m.VerificationGates {
		availableArtifacts := make([]string, 0, len(deps.Artifacts))
		for name := range deps.Artifacts {
			availableArtifacts = append(availableArtifacts, name)
		}
		if err := ValidateGateCommand(gate.Command, availableArtifacts, fmt.Sprintf("verification gate %q command", gate.Name)); err != nil {
			return results, err
		}
		command, err := ResolveGateTemplate(gate.Command, deps.Artifacts)
		if err != nil {
			return results, fmt.Errorf("gate %q command resolution error: %w", gate.Name, err)
		}
		failureAction := gate.FailureAction
		if failureAction == "" {
			failureAction = schema.GateFailureRetry
		}
		class := strings.TrimSpace(gate.Class)
		if class == "" {
			class = schema.VerificationGateClassDeterministic
		}
		if deps.EvaluatePrecondition != nil {
			precondition := strings.TrimSpace(gate.Precondition)
			if precondition != "" {
				check, err := deps.EvaluatePrecondition(ctx, gate)
				if err != nil {
					return results, fmt.Errorf("gate %q precondition error: %w", gate.Name, err)
				}
				if !check.Met {
					results = append(results, GateResult{
						Name:          gate.Name,
						Command:       command,
						Passed:        false,
						ExitCode:      0,
						FailureAction: failureAction,
						Class:         class,
						Precondition:  precondition,
						Skipped:       true,
						SkipReason:    strings.TrimSpace(check.Reason),
					})
					continue
				}
			}
		}
		output, exitCode, err := runCmd(ctx, workspaceRoot, command)
		if err != nil {
			return results, fmt.Errorf("gate %q execution error: %w", gate.Name, err)
		}
		passed := exitCode == 0
		result := GateResult{
			Name:          gate.Name,
			Command:       command,
			Passed:        passed,
			Output:        truncateOutput(output, 4096),
			ExitCode:      exitCode,
			FailureAction: failureAction,
			Class:         class,
			Precondition:  strings.TrimSpace(gate.Precondition),
		}
		results = append(results, result)
		if !passed && failureAction == schema.GateFailureEscalate {
			break
		}
	}
	return results, nil
}

// GatesSummary returns a human-readable summary of gate results and
// whether all gates passed.
func GatesSummary(results []GateResult) (summary string, allPassed bool) {
	if len(results) == 0 {
		return "no verification gates configured", true
	}
	allPassed = true
	var lines []string
	passedCount := 0
	skippedCount := 0
	for _, r := range results {
		if r.Skipped {
			skippedCount++
			status := "SKIP"
			line := fmt.Sprintf("  %s: %s", r.Name, status)
			if strings.TrimSpace(r.SkipReason) != "" {
				line += " (" + strings.TrimSpace(r.SkipReason) + ")"
			}
			lines = append(lines, line)
			continue
		}
		status := "PASS"
		if !r.Passed {
			status = "FAIL"
			allPassed = false
		} else {
			passedCount++
		}
		lines = append(lines, fmt.Sprintf("  %s: %s (exit %d)", r.Name, status, r.ExitCode))
	}
	if passedCount == 0 && skippedCount > 0 && allPassed {
		lines = append([]string{fmt.Sprintf("  summary: %d skipped due to unmet preconditions", skippedCount)}, lines...)
	}
	return "Verification gates:\n" + strings.Join(lines, "\n"), allPassed
}

func truncateOutput(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "\n... (truncated)"
}

func MissionRunGateArtifacts(workspaceRoot, missionRunID string, phases []schema.PhaseStatus, snapshot *schema.Mission) map[string]ResolvedArtifact {
	return MissionRunGateArtifactsThroughPhase(workspaceRoot, missionRunID, phases, snapshot, len(phases)-1)
}

func MissionRunGateArtifactsThroughPhase(workspaceRoot, missionRunID string, phases []schema.PhaseStatus, snapshot *schema.Mission, maxPhaseIndex int) map[string]ResolvedArtifact {
	artifacts := make(map[string]ResolvedArtifact)
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	missionRunID = strings.TrimSpace(missionRunID)
	if workspaceRoot == "" || missionRunID == "" || maxPhaseIndex < 0 {
		return artifacts
	}
	if maxPhaseIndex >= len(phases) {
		maxPhaseIndex = len(phases) - 1
	}
	for i := 0; i <= maxPhaseIndex; i++ {
		phase := phases[i]
		names := append([]string(nil), missionRunGateArtifactNames(snapshot, i)...)
		names = append(names, phase.Artifacts...)
		for _, name := range names {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			artifacts[name] = ResolvedArtifact{
				Name: name,
				Path: filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRunID, "artifacts", name),
			}
		}
	}
	return artifacts
}

func missionRunGateArtifactNames(snapshot *schema.Mission, phaseIndex int) []string {
	if snapshot == nil || phaseIndex < 0 || phaseIndex >= len(snapshot.Phases) {
		return nil
	}
	return append([]string(nil), snapshot.Phases[phaseIndex].Outputs...)
}
