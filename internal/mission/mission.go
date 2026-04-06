package mission

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"

	"github.com/pelletier/go-toml/v2"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

// Load reads and parses a mission TOML file.
func Load(path string) (*schema.Mission, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "read mission file", err)
	}
	return Parse(data)
}

// Parse decodes mission TOML bytes.
func Parse(data []byte) (*schema.Mission, error) {
	var m schema.Mission
	if err := toml.Unmarshal(data, &m); err != nil {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "parse mission file", err)
	}
	var presence struct {
		MaxAutoContinue  *int `toml:"max_auto_continue"`
		TokenBudgetTotal *int `toml:"token_budget_total"`
		Phases           []struct {
			MaxRuns          *int `toml:"max_runs"`
			MaxAutoContinue  *int `toml:"max_auto_continue"`
			TokenBudgetTotal *int `toml:"token_budget_total"`
		} `toml:"phases"`
	}
	if err := toml.Unmarshal(data, &presence); err != nil {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "parse mission file", err)
	}
	m.MaxAutoContinueSet = presence.MaxAutoContinue != nil
	m.TokenBudgetTotalSet = presence.TokenBudgetTotal != nil
	for i := range m.Phases {
		if i >= len(presence.Phases) {
			break
		}
		m.Phases[i].MaxRunsSet = presence.Phases[i].MaxRuns != nil
		m.Phases[i].MaxAutoContinueSet = presence.Phases[i].MaxAutoContinue != nil
		m.Phases[i].TokenBudgetTotalSet = presence.Phases[i].TokenBudgetTotal != nil
	}
	return &m, nil
}

// Validate ensures a mission contains the minimum required fields.
func Validate(m *schema.Mission) error {
	if m == nil {
		return errs.Wrap(errs.CodeConfigInvalid, "mission is nil", nil)
	}
	if strings.TrimSpace(m.Goal) == "" {
		return errs.Wrap(errs.CodeConfigInvalid, "mission goal is required", nil)
	}
	if m.TokenBudgetTotal < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, "token_budget_total must be >= 0", nil)
	}
	if err := validateBudgetExhaustedPolicy(m.OnBudgetExhausted, "on_budget_exhausted"); err != nil {
		return err
	}
	if err := validateQuotaPolicy(m.Quota, "quota"); err != nil {
		return err
	}
	if m.MaxAutoContinue < 0 {
		return errs.Wrap(errs.CodeConfigInvalid, "max_auto_continue must be >= 0", nil)
	}
	if m.Recovery != nil {
		if strings.TrimSpace(m.Recovery.ParentMissionRunID) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, "recovery.parent_mission_run_id is required", nil)
		}
		if m.Recovery.ParentPhaseIndex < 0 {
			return errs.Wrap(errs.CodeConfigInvalid, "recovery.parent_phase_index must be >= 0", nil)
		}
		if strings.TrimSpace(m.Recovery.Artifact) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, "recovery.artifact is required", nil)
		}
	}
	if m.Evaluator != nil {
		cfg := configx.Default()
		configx.ApplyEvaluatorOverride(&cfg, m.Evaluator)
		if err := configx.Validate(cfg); err != nil {
			return err
		}
	}
	if _, err := NormalizeAutoResponsePolicy(m.AutoResponsePolicy); err != nil {
		return errs.Wrap(errs.CodeConfigInvalid, err.Error(), nil)
	}
	for i, answer := range m.AutoResponseAnswers {
		if strings.TrimSpace(answer.Answer) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("auto_response_answers[%d].answer is required", i), nil)
		}
		if len(answer.QuestionMatch) > 0 && len(trimmedValues(answer.QuestionMatch)) == 0 {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("auto_response_answers[%d].question_match must contain at least one non-empty entry", i), nil)
		}
	}
	if err := validatePhases(m); err != nil {
		return err
	}
	availableArtifacts := missionVerificationGateArtifacts(m)
	for i, gate := range m.VerificationGates {
		if strings.TrimSpace(gate.Name) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("verification_gates[%d].name is required", i), nil)
		}
		if strings.TrimSpace(gate.Command) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("verification_gates[%d].command is required", i), nil)
		}
		switch gate.FailureAction {
		case schema.GateFailureRetry, schema.GateFailureEscalate, schema.GateFailureIgnore, "":
		default:
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("verification_gates[%d].failure_action must be retry, escalate, or ignore", i), nil)
		}
		switch strings.TrimSpace(gate.Class) {
		case "", schema.VerificationGateClassDeterministic, schema.VerificationGateClassEnvironment:
		default:
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("verification_gates[%d].class must be deterministic or environment", i), nil)
		}
		if err := validateVerificationGatePrecondition(gate.Precondition, fmt.Sprintf("verification_gates[%d].precondition", i)); err != nil {
			return err
		}
		if err := ValidateGateCommand(gate.Command, availableArtifacts, fmt.Sprintf("verification_gates[%d].command", i)); err != nil {
			return err
		}
		if err := validateVerificationGateExecutionCompatibility(m, gate, i); err != nil {
			return err
		}
	}
	return nil
}

func validateVerificationGateExecutionCompatibility(m *schema.Mission, gate schema.VerificationGate, index int) error {
	if m == nil || len(m.Phases) == 0 {
		return nil
	}
	if !verificationGateRequiresWorkspaceChanges(gate.Command) {
		return nil
	}
	checkPhase := func(phase schema.Phase, indexOffset int, label string) error {
		if strings.TrimSpace(phase.Mode) != schema.ModeInspect {
			return nil
		}
		phaseName := strings.TrimSpace(phase.Name)
		if phaseName == "" {
			phaseName = fmt.Sprintf("phase %d", indexOffset)
		}
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf(
			"verification_gates[%d].command requires git-diff-visible workspace changes, but the %s %q runs in inspect mode; use artifact-based verification or move the acceptance checks after a mutate phase",
			index, label, phaseName,
		), nil)
	}
	if err := checkPhase(m.Phases[0], 0, "first phase"); err != nil {
		return err
	}
	return checkPhase(m.Phases[len(m.Phases)-1], len(m.Phases)-1, "final phase")
}

func verificationGateRequiresWorkspaceChanges(command string) bool {
	command = strings.TrimSpace(command)
	if command == "" {
		return false
	}
	lower := strings.ToLower(command)
	if !strings.Contains(lower, "git diff") {
		return false
	}
	sanitized := strings.NewReplacer(`'`, "", `"`, "", "`", "").Replace(lower)
	sanitized = strings.Join(strings.Fields(sanitized), " ")
	if strings.Contains(sanitized, "git diff --name-only") && strings.Contains(sanitized, "grep -q .") {
		return true
	}
	compact := strings.ReplaceAll(lower, " ", "")
	return strings.Contains(compact, "!gitdiff--quiet")
}

func validateVerificationGatePrecondition(raw, field string) error {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil
	}
	if provider, ok := strings.CutPrefix(value, "provider_auth:"); ok {
		switch strings.TrimSpace(provider) {
		case schema.ProviderCodex, schema.ProviderClaude, schema.ProviderCopilot:
			return nil
		default:
			return errs.Wrap(errs.CodeConfigInvalid, field+" must reference codex, claude, or copilot", nil)
		}
	}
	return errs.Wrap(errs.CodeConfigInvalid, field+" must use provider_auth:<provider>", nil)
}

// ContentHash returns a hex-encoded SHA-256 hash of the given mission bytes.
func ContentHash(data []byte) string {
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h)
}

// LoadAndValidate loads a mission file, validates it, and returns the
// parsed mission alongside its content hash.
func LoadAndValidate(path string) (*schema.Mission, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", errs.Wrap(errs.CodeConfigInvalid, "read mission file", err)
	}
	m, err := Parse(data)
	if err != nil {
		return nil, "", err
	}
	if err := Validate(m); err != nil {
		return nil, "", err
	}
	return m, ContentHash(data), nil
}

func missionVerificationGateArtifacts(m *schema.Mission) []string {
	if m == nil || len(m.Phases) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	artifacts := make([]string, 0)
	for _, phase := range m.Phases {
		for _, name := range phase.Outputs {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			artifacts = append(artifacts, name)
		}
	}
	return artifacts
}
