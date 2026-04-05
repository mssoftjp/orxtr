package mission

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func strPtr(v string) *string { return &v }

func TestParse(t *testing.T) {
	toml := `
goal = "Implement feature X"
tasks = ["write handler", "add tests", "update docs"]
done_criteria = ["all tests pass", "lint clean"]
allowed_assumptions = ["use existing db schema"]
forbidden_actions = ["drop tables", "change API contract"]
coding_conventions = ["use tabs", "camelCase locals"]
auto_response_policy = ["fix lint errors automatically", "prefer minimal diffs"]
escalation_triggers = ["schema migration", "new dependency", "API contract change"]

[[auto_response_answers]]
question_match = ["existing api", "existing pattern"]
answer = "Yes. Follow the existing API and pattern unless a phase explicitly says otherwise."
basis = "Prefer the existing implementation shape for routine choices."

[[verification_gates]]
name = "test"
command = "go test ./..."
failure_action = "retry"

[[verification_gates]]
name = "lint"
command = "golangci-lint run"
failure_action = "escalate"
`
	m, err := Parse([]byte(toml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Goal != "Implement feature X" {
		t.Errorf("goal = %q, want %q", m.Goal, "Implement feature X")
	}
	if len(m.Tasks) != 3 {
		t.Errorf("tasks len = %d, want 3", len(m.Tasks))
	}
	if len(m.DoneCriteria) != 2 {
		t.Errorf("done_criteria len = %d, want 2", len(m.DoneCriteria))
	}
	if len(m.AllowedAssumptions) != 1 {
		t.Errorf("allowed_assumptions len = %d, want 1", len(m.AllowedAssumptions))
	}
	if len(m.ForbiddenActions) != 2 {
		t.Errorf("forbidden_actions len = %d, want 2", len(m.ForbiddenActions))
	}
	if len(m.CodingConventions) != 2 {
		t.Errorf("coding_conventions len = %d, want 2", len(m.CodingConventions))
	}
	if len(m.AutoResponsePolicy) != 2 {
		t.Errorf("auto_response_policy len = %d, want 2", len(m.AutoResponsePolicy))
	}
	if len(m.AutoResponseAnswers) != 1 {
		t.Fatalf("auto_response_answers len = %d, want 1", len(m.AutoResponseAnswers))
	}
	if got := m.AutoResponseAnswers[0].Answer; got != "Yes. Follow the existing API and pattern unless a phase explicitly says otherwise." {
		t.Errorf("auto_response_answers[0].answer = %q", got)
	}
	if len(m.EscalationTriggers) != 3 {
		t.Errorf("escalation_triggers len = %d, want 3", len(m.EscalationTriggers))
	}
	if len(m.VerificationGates) != 2 {
		t.Fatalf("verification_gates len = %d, want 2", len(m.VerificationGates))
	}
	if m.VerificationGates[0].Name != "test" {
		t.Errorf("gate[0].name = %q", m.VerificationGates[0].Name)
	}
	if m.VerificationGates[0].FailureAction != "retry" {
		t.Errorf("gate[0].failure_action = %q", m.VerificationGates[0].FailureAction)
	}
	if m.VerificationGates[1].FailureAction != "escalate" {
		t.Errorf("gate[1].failure_action = %q", m.VerificationGates[1].FailureAction)
	}
}

func TestParseMinimal(t *testing.T) {
	m, err := Parse([]byte(`goal = "just a goal"`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Goal != "just a goal" {
		t.Errorf("goal = %q", m.Goal)
	}
	if len(m.Tasks) != 0 {
		t.Errorf("tasks should be empty, got %d", len(m.Tasks))
	}
}

func TestParseEvaluatorOverride(t *testing.T) {
	m, err := Parse([]byte(`
goal = "Use mission evaluator override"

[evaluator]
enabled = true
provider = "claude"
timeout_seconds = 20

[evaluator.phase_completion]
enabled = false
`))
	if err != nil {
		t.Fatalf("Parse evaluator override: %v", err)
	}
	if m.Evaluator == nil || m.Evaluator.Enabled == nil || !*m.Evaluator.Enabled {
		t.Fatalf("mission evaluator = %#v", m.Evaluator)
	}
	if m.Evaluator.Provider == nil || *m.Evaluator.Provider != schema.ProviderClaude {
		t.Fatalf("mission evaluator provider = %#v", m.Evaluator)
	}
	if m.Evaluator.PhaseCompletion == nil || m.Evaluator.PhaseCompletion.Enabled == nil || *m.Evaluator.PhaseCompletion.Enabled {
		t.Fatalf("mission evaluator phase_completion = %#v", m.Evaluator)
	}
}

func TestParseInvalidTOML(t *testing.T) {
	_, err := Parse([]byte(`not valid toml {{{`))
	if err == nil {
		t.Fatal("expected error for invalid TOML")
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mission *schema.Mission
		wantErr bool
		errMsg  string
	}{
		{
			name:    "nil mission",
			mission: nil,
			wantErr: true,
			errMsg:  "nil",
		},
		{
			name:    "empty goal",
			mission: &schema.Mission{Goal: ""},
			wantErr: true,
			errMsg:  "goal is required",
		},
		{
			name:    "whitespace goal",
			mission: &schema.Mission{Goal: "  "},
			wantErr: true,
			errMsg:  "goal is required",
		},
		{
			name:    "valid minimal",
			mission: &schema.Mission{Goal: "Do the thing"},
			wantErr: false,
		},
		{
			name:    "valid mission budget exhausted policy",
			mission: &schema.Mission{Goal: "Do the thing", OnBudgetExhausted: schema.BudgetExhaustedActionDiscard},
			wantErr: false,
		},
		{
			name: "valid quota policy",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Quota: &schema.QuotaPolicy{
					Enabled: true,
					Defaults: schema.QuotaDefaults{
						OnThreshold: schema.QuotaThresholdActionPauseAtBoundary,
					},
					Windows: schema.QuotaWindows{
						Session: schema.QuotaWindow{Enabled: true, ThresholdPercent: 20},
						Weekly:  schema.QuotaWindow{Enabled: true, ThresholdPercent: 10},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "invalid quota action",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Quota: &schema.QuotaPolicy{
					Enabled: true,
					Defaults: schema.QuotaDefaults{
						OnThreshold: "stop",
					},
				},
			},
			wantErr: true,
			errMsg:  "quota.defaults.on_threshold must be pause_after_turn, pause_at_boundary, or empty",
		},
		{
			name: "invalid quota threshold",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Quota: &schema.QuotaPolicy{
					Enabled: true,
					Windows: schema.QuotaWindows{
						Session: schema.QuotaWindow{Enabled: true, ThresholdPercent: 101},
					},
				},
			},
			wantErr: true,
			errMsg:  "quota.windows.session.threshold_percent must be between 0 and 100",
		},
		{
			name:    "invalid mission budget exhausted policy",
			mission: &schema.Mission{Goal: "Do the thing", OnBudgetExhausted: "retry"},
			wantErr: true,
			errMsg:  "on_budget_exhausted must be pause, stop, discard, or empty",
		},
		{
			name: "gate missing name",
			mission: &schema.Mission{
				Goal: "Do the thing",
				VerificationGates: []schema.VerificationGate{
					{Name: "", Command: "test"},
				},
			},
			wantErr: true,
			errMsg:  "name is required",
		},
		{
			name: "gate missing command",
			mission: &schema.Mission{
				Goal: "Do the thing",
				VerificationGates: []schema.VerificationGate{
					{Name: "test", Command: ""},
				},
			},
			wantErr: true,
			errMsg:  "command is required",
		},
		{
			name: "gate invalid failure_action",
			mission: &schema.Mission{
				Goal: "Do the thing",
				VerificationGates: []schema.VerificationGate{
					{Name: "test", Command: "go test", FailureAction: "explode"},
				},
			},
			wantErr: true,
			errMsg:  "failure_action must be",
		},
		{
			name: "gate invalid class",
			mission: &schema.Mission{
				Goal: "Do the thing",
				VerificationGates: []schema.VerificationGate{
					{Name: "test", Command: "go test", Class: "unknown"},
				},
			},
			wantErr: true,
			errMsg:  "class must be deterministic or environment",
		},
		{
			name: "gate invalid precondition",
			mission: &schema.Mission{
				Goal: "Do the thing",
				VerificationGates: []schema.VerificationGate{
					{Name: "test", Command: "go test", Precondition: "provider_auth:unknown"},
				},
			},
			wantErr: true,
			errMsg:  "must reference codex, claude, or copilot",
		},
		{
			name: "gate valid with empty failure_action defaults",
			mission: &schema.Mission{
				Goal: "Do the thing",
				VerificationGates: []schema.VerificationGate{
					{Name: "test", Command: "go test", FailureAction: ""},
				},
			},
			wantErr: false,
		},
		{
			name: "verification gate accepts artifact_path template",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "artifact-check", Command: "test -s '{{artifact_path:plan.md}}'"},
				},
			},
			wantErr: false,
		},
		{
			name: "verification gate rejects legacy flat path",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "artifact-check", Command: "test -s .orxtr/artifacts/plan.md"},
				},
			},
			wantErr: true,
			errMsg:  "references legacy .orxtr/artifacts path; use {{artifact_path:plan.md}} instead",
		},
		{
			name: "verification gate rejects runtime path",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "artifact-check", Command: "test -s .orxtr/runtime/missions/mr_123/artifacts/plan.md"},
				},
			},
			wantErr: true,
			errMsg:  "references runtime mission artifact path; use {{artifact_path:plan.md}} instead",
		},
		{
			name: "verification gate rejects legacy artifact directory reference",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "artifact-check", Command: "find .orxtr/artifacts/ -type f"},
				},
			},
			wantErr: true,
			errMsg:  "references legacy .orxtr/artifacts paths",
		},
		{
			name: "verification gate rejects runtime mission shell variable path",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "artifact-check", Command: "ls .orxtr/runtime/missions/${MR}/artifacts/"},
				},
			},
			wantErr: true,
			errMsg:  "references runtime mission artifact paths",
		},
		{
			name: "verification gate rejects unsupported template variable",
			mission: &schema.Mission{
				Goal: "Do the thing",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "artifact-check", Command: "cat {{artifact:plan.md}}"},
				},
			},
			wantErr: true,
			errMsg:  "uses unsupported gate template variable",
		},
		{
			name: "verification gate rejects change-required git diff when first phase is inspect",
			mission: &schema.Mission{
				Goal: "Refresh docs",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Plan the work", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
					{Name: "implement", Prompt: "Edit docs", Mode: schema.ModeMutate, Inputs: []string{"plan.md"}, Outputs: []string{"summary.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "readmes-changed", Command: "sh -c 'git diff --name-only -- README.md docs/ja/README.md | grep -q .'", FailureAction: "escalate"},
				},
			},
			wantErr: true,
			errMsg:  "requires git-diff-visible workspace changes",
		},
		{
			name: "verification gate allows non-change git diff check when first phase is inspect",
			mission: &schema.Mission{
				Goal: "Refresh docs",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "Plan the work", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
					{Name: "implement", Prompt: "Edit docs", Mode: schema.ModeMutate, Inputs: []string{"plan.md"}, Outputs: []string{"summary.md"}},
				},
				VerificationGates: []schema.VerificationGate{
					{Name: "git-diff-check", Command: "git diff --check", FailureAction: "escalate"},
				},
			},
			wantErr: false,
		},
		{
			name: "invalid evaluator override provider",
			mission: &schema.Mission{
				Goal:      "Do the thing",
				Evaluator: &schema.EvaluatorConfigOverride{Provider: strPtr("bad-provider")},
			},
			wantErr: true,
			errMsg:  "codex or claude",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.mission)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q should contain %q", err.Error(), tt.errMsg)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateRejectsMalformedDeterministicAutoResponsePolicy(t *testing.T) {
	err := Validate(&schema.Mission{
		Goal:               "Implement feature X",
		AutoResponsePolicy: []string{"existing api =>   "},
	})
	if err == nil {
		t.Fatal("Validate() error = nil, want malformed policy error")
	}
	if !strings.Contains(err.Error(), "auto_response_policy[0]") {
		t.Fatalf("Validate() error = %q", err)
	}
}

func TestValidateAcceptsCopilotProviderAuthPrecondition(t *testing.T) {
	mission := &schema.Mission{
		Goal: "Do the thing",
		Phases: []schema.Phase{
			{Name: "plan", Prompt: "Write a plan", Mode: schema.ModeInspect},
		},
		VerificationGates: []schema.VerificationGate{
			{Name: "copilot-auth", Command: "true", Precondition: "provider_auth:copilot"},
		},
	}
	if err := Validate(mission); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestPromptSectionPreservesRemovedDeterministicAutoResponsePolicySyntaxForMigration(t *testing.T) {
	text := PromptSection(&schema.Mission{
		Goal: "Implement feature X",
		AutoResponsePolicy: []string{
			"Prefer existing patterns",
			"existing api, existing pattern => Yes. Keep the existing API shape unless a mission constraint requires a change.",
		},
	})
	if !strings.Contains(text, "Auto-response policy:\n- Prefer existing patterns") {
		t.Fatalf("PromptSection() missing guidance block:\n%s", text)
	}
	if !strings.Contains(text, "existing api, existing pattern => Yes. Keep the existing API shape unless a mission constraint requires a change.") {
		t.Fatalf("PromptSection() should preserve the invalid entry for migration visibility:\n%s", text)
	}
}

func TestAgentPromptSectionOmitsSupervisorPolicy(t *testing.T) {
	text := AgentPromptSection(&schema.Mission{
		Goal:               "Implement feature X",
		DoneCriteria:       []string{"tests pass"},
		VerificationGates:  []schema.VerificationGate{{Name: "test", Command: "go test ./..."}},
		AutoResponsePolicy: []string{"Prefer existing patterns"},
		EscalationTriggers: []string{"unclear requirements"},
	}, true)
	if !strings.Contains(text, "Done when:\n- tests pass") {
		t.Fatalf("AgentPromptSection() missing agent-core content:\n%s", text)
	}
	for _, needle := range []string{"Verification gates:", "Auto-response policy:", "Escalate to user when"} {
		if strings.Contains(text, needle) {
			t.Fatalf("AgentPromptSection() should omit %q:\n%s", needle, text)
		}
	}
	if !strings.Contains(text, "Final phase reminder:") {
		t.Fatalf("AgentPromptSection() missing final-phase verification reminder:\n%s", text)
	}
}

func TestContentHash(t *testing.T) {
	h1 := ContentHash([]byte("hello"))
	h2 := ContentHash([]byte("hello"))
	h3 := ContentHash([]byte("world"))
	if h1 != h2 {
		t.Error("same content should produce same hash")
	}
	if h1 == h3 {
		t.Error("different content should produce different hash")
	}
	if len(h1) != 64 {
		t.Errorf("hash length = %d, want 64 hex chars", len(h1))
	}
}

func TestLoadAndValidate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mission.toml")
	if err := os.WriteFile(path, []byte(`goal = "Test goal"`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, hash, err := LoadAndValidate(path)
	if err != nil {
		t.Fatalf("LoadAndValidate: %v", err)
	}
	if m.Goal != "Test goal" {
		t.Errorf("goal = %q", m.Goal)
	}
	if hash == "" {
		t.Error("hash should not be empty")
	}
}

func TestLoadAndValidateMissingFile(t *testing.T) {
	_, _, err := LoadAndValidate("/nonexistent/mission.toml")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestLoadAndValidateInvalidGoal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mission.toml")
	if err := os.WriteFile(path, []byte(`goal = ""`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := LoadAndValidate(path)
	if err == nil {
		t.Fatal("expected validation error")
	}
}
