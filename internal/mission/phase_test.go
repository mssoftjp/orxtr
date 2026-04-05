package mission

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestValidatePhases(t *testing.T) {
	t.Run("valid phased mission", func(t *testing.T) {
		m := &schema.Mission{
			Goal: "Ship phased workflow",
			Tasks: []string{
				"Write a plan",
			},
			Checkpoint: &schema.CheckpointPolicy{
				EveryNTurns: 5,
				Action:      schema.CheckpointActionReview,
			},
			Drift: &schema.DriftPolicy{
				Enabled:             true,
				EvaluateEveryNTurns: 3,
				Mode:                schema.DriftModeCross,
				Threshold:           schema.DriftThresholdMajor,
				Action:              schema.DriftActionPause,
				MaxDriftScore:       4,
			},
			Phases: []schema.Phase{
				{
					Name:     "plan",
					Prompt:   "Write a plan",
					Provider: schema.ProviderClaude,
					Mode:     schema.ModeInspect,
					Effort:   "high",
					Outputs:  []string{"plan.md"},
					Gate:     schema.PhaseGateQualityGate,
				},
				{
					Name:     "implement",
					Prompt:   "Implement {{artifact:plan.md}}",
					Provider: schema.ProviderCodex,
					Mode:     schema.ModeMutate,
					Inputs:   []string{"plan.md"},
					Outputs:  []string{"notes.md"},
				},
				{
					Name:              "review",
					Prompt:            "Review the changes",
					Mode:              schema.ModeInspect,
					Inputs:            []string{"notes.md", "seed.md"},
					Outputs:           []string{"review.md"},
					Gate:              schema.PhaseGateConditional,
					GateCommand:       "test -s '{{artifact_path:review.md}}'",
					GateFailureAction: gateFailureReview,
				},
			},
		}
		if err := Validate(m); err != nil {
			t.Fatalf("Validate(valid phases): %v", err)
		}
	})

	t.Run("quality gate stays quality gate", func(t *testing.T) {
		m := &schema.Mission{
			Goal: "Ship phased workflow",
			Phases: []schema.Phase{{
				Name:   "plan",
				Prompt: "Write a plan",
				Mode:   schema.ModeInspect,
				Gate:   schema.PhaseGateQualityGate,
			}},
		}
		if err := Validate(m); err != nil {
			t.Fatalf("Validate(quality gate): %v", err)
		}
		resolved, err := ResolveMissionPhaseGate(m, m.Phases[0].Gate)
		if err != nil {
			t.Fatalf("ResolveMissionPhaseGate(): %v", err)
		}
		if resolved != schema.PhaseGateQualityGate {
			t.Fatalf("resolved gate = %q, want %q", resolved, schema.PhaseGateQualityGate)
		}
	})

	t.Run("human approval gate stays human approval", func(t *testing.T) {
		m := &schema.Mission{
			Goal: "Ship phased workflow",
			Phases: []schema.Phase{{
				Name:   "plan",
				Prompt: "Write a plan",
				Mode:   schema.ModeInspect,
				Gate:   schema.PhaseGateHumanApproval,
			}},
		}
		if err := Validate(m); err != nil {
			t.Fatalf("Validate(human approval gate): %v", err)
		}
		resolved, err := ResolveMissionPhaseGate(m, m.Phases[0].Gate)
		if err != nil {
			t.Fatalf("ResolveMissionPhaseGate(): %v", err)
		}
		if resolved != schema.PhaseGateHumanApproval {
			t.Fatalf("resolved gate = %q, want %q", resolved, schema.PhaseGateHumanApproval)
		}
	})

	cases := []struct {
		name    string
		mission *schema.Mission
		wantErr string
	}{
		{
			name: "savepoint auto accept requires savepoint",
			mission: &schema.Mission{
				Goal: "savepoint",
				Phases: []schema.Phase{{
					Name:                "plan",
					Prompt:              "a",
					Mode:                schema.ModeInspect,
					SavepointAutoAccept: boolPtr(false),
				}},
			},
			wantErr: "savepoint_auto_accept is only valid",
		},
		{
			name: "savepoint message requires savepoint",
			mission: &schema.Mission{
				Goal: "savepoint",
				Phases: []schema.Phase{{
					Name:             "plan",
					Prompt:           "a",
					Mode:             schema.ModeInspect,
					SavepointMessage: "checkpoint",
				}},
			},
			wantErr: "savepoint_message is only valid",
		},
		{
			name: "blank savepoint message rejected",
			mission: &schema.Mission{
				Goal: "savepoint",
				Phases: []schema.Phase{{
					Name:             "plan",
					Prompt:           "a",
					Mode:             schema.ModeInspect,
					Savepoint:        true,
					SavepointMessage: "   ",
				}},
			},
			wantErr: "savepoint_message must not be blank",
		},
		{
			name: "valid savepoint auto accept override",
			mission: &schema.Mission{
				Goal: "savepoint",
				Phases: []schema.Phase{{
					Name:                "plan",
					Prompt:              "a",
					Mode:                schema.ModeInspect,
					Savepoint:           true,
					SavepointAutoAccept: boolPtr(false),
				}},
			},
			wantErr: "",
		},
		{
			name: "invalid mission checkpoint action",
			mission: &schema.Mission{
				Goal:       "checkpoint",
				Checkpoint: &schema.CheckpointPolicy{Action: "pause"},
				Phases:     []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect}},
			},
			wantErr: "action must be review, notify, or auto",
		},
		{
			name: "valid mission checkpoint auto action",
			mission: &schema.Mission{
				Goal:       "checkpoint",
				Checkpoint: &schema.CheckpointPolicy{Action: schema.CheckpointActionAuto},
				Phases:     []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect}},
			},
			wantErr: "",
		},
		{
			name: "invalid phase checkpoint glob",
			mission: &schema.Mission{
				Goal: "checkpoint",
				Phases: []schema.Phase{{
					Name:       "plan",
					Prompt:     "a",
					Mode:       schema.ModeInspect,
					Checkpoint: &schema.CheckpointPolicy{OnFilePatterns: []string{"["}},
				}},
			},
			wantErr: "is not a valid glob",
		},
		{
			name: "task boundary without tasks",
			mission: &schema.Mission{
				Goal:       "checkpoint",
				Checkpoint: &schema.CheckpointPolicy{OnTaskBoundary: true},
				Phases:     []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect}},
			},
			wantErr: "requires mission.tasks",
		},
		{
			name: "invalid drift mode",
			mission: &schema.Mission{
				Goal:  "drift",
				Drift: &schema.DriftPolicy{Mode: "async"},
				Phases: []schema.Phase{{
					Name:   "plan",
					Prompt: "a",
					Mode:   schema.ModeInspect,
				}},
			},
			wantErr: "mode must be self, cross, or gate",
		},
		{
			name: "invalid drift gate command",
			mission: &schema.Mission{
				Goal: "drift",
				Phases: []schema.Phase{{
					Name:   "plan",
					Prompt: "a",
					Mode:   schema.ModeInspect,
					Drift: &schema.DriftPolicy{
						Gates: []schema.DriftGate{{Name: "scope"}},
					},
				}},
			},
			wantErr: "gates[0].command is required",
		},
		{
			name: "rework target requires earlier phase",
			mission: &schema.Mission{
				Goal: "rework",
				Phases: []schema.Phase{
					{Name: "implement", Prompt: "a", Mode: schema.ModeMutate},
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnInsufficient: schema.PhaseOnInsufficientRework, ReworkTarget: "review"},
					{Name: "review", Prompt: "c", Mode: schema.ModeInspect},
				},
			},
			wantErr: `rework_target "review" must reference an earlier phase`,
		},
		{
			name: "rework target may reference earlier inspect phase",
			mission: &schema.Mission{
				Goal: "rework",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "a", Mode: schema.ModeInspect},
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnInsufficient: schema.PhaseOnInsufficientRework, ReworkTarget: "plan"},
				},
			},
			wantErr: "",
		},
		{
			name: "valid rework target",
			mission: &schema.Mission{
				Goal: "rework",
				Phases: []schema.Phase{
					{Name: "implement", Prompt: "a", Mode: schema.ModeMutate},
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnInsufficient: schema.PhaseOnInsufficientRework, ReworkTarget: "implement"},
				},
			},
			wantErr: "",
		},
		{
			name: "accept with warning forbids rework target",
			mission: &schema.Mission{
				Goal: "routing",
				Phases: []schema.Phase{
					{Name: "implement", Prompt: "a", Mode: schema.ModeMutate},
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnInsufficient: schema.PhaseOnInsufficientAcceptWithWarning, ReworkTarget: "implement"},
				},
			},
			wantErr: "rework_target is only valid when on_insufficient=rework",
		},
		{
			name: "valid accept with warning",
			mission: &schema.Mission{
				Goal: "routing",
				Phases: []schema.Phase{
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnInsufficient: schema.PhaseOnInsufficientAcceptWithWarning},
				},
			},
			wantErr: "",
		},
		{
			name: "valid stop",
			mission: &schema.Mission{
				Goal: "routing",
				Phases: []schema.Phase{
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnInsufficient: schema.PhaseOnInsufficientStop},
				},
			},
			wantErr: "",
		},
		{
			name: "valid discard",
			mission: &schema.Mission{
				Goal: "routing",
				Phases: []schema.Phase{
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnInsufficient: schema.PhaseOnInsufficientDiscard},
				},
			},
			wantErr: "",
		},
		{
			name: "valid budget exhausted discard",
			mission: &schema.Mission{
				Goal: "routing",
				Phases: []schema.Phase{
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnBudgetExhausted: schema.BudgetExhaustedActionDiscard},
				},
			},
			wantErr: "",
		},
		{
			name: "invalid budget exhausted action",
			mission: &schema.Mission{
				Goal: "routing",
				Phases: []schema.Phase{
					{Name: "check", Prompt: "b", Mode: schema.ModeInspect, OnBudgetExhausted: "retry"},
				},
			},
			wantErr: "on_budget_exhausted must be pause, stop, discard, or empty",
		},
		{
			name: "integrate phase must be mutate",
			mission: &schema.Mission{
				Goal: "integrate",
				Phases: []schema.Phase{
					{Name: "implement", Prompt: "a", Mode: schema.ModeMutate},
					{Name: schema.PhaseBuiltinIntegrate, Prompt: "b", Mode: schema.ModeInspect},
				},
			},
			wantErr: `mode must be mutate for "integrate"`,
		},
		{
			name: "integrate phase rejects savepoint settings",
			mission: &schema.Mission{
				Goal: "integrate",
				Phases: []schema.Phase{
					{Name: "implement", Prompt: "a", Mode: schema.ModeMutate},
					{Name: schema.PhaseBuiltinIntegrate, Prompt: "b", Mode: schema.ModeMutate, Savepoint: true},
				},
			},
			wantErr: `savepoint settings are not supported for "integrate"`,
		},
		{
			name: "valid integrate phase",
			mission: &schema.Mission{
				Goal: "integrate",
				Phases: []schema.Phase{
					{Name: "implement", Prompt: "a", Mode: schema.ModeMutate},
					{Name: schema.PhaseBuiltinIntegrate, Prompt: "b", Mode: schema.ModeMutate, OnInsufficient: schema.PhaseOnInsufficientRework, ReworkTarget: "implement"},
				},
			},
			wantErr: "",
		},
		{
			name: "duplicate phase names",
			mission: &schema.Mission{
				Goal: "dup",
				Phases: []schema.Phase{
					{Name: "plan", Prompt: "a", Mode: schema.ModeInspect},
					{Name: "plan", Prompt: "b", Mode: schema.ModeInspect},
				},
			},
			wantErr: "must be unique",
		},
		{
			name: "invalid provider",
			mission: &schema.Mission{
				Goal:   "provider",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Provider: "gemini"}},
			},
			wantErr: "provider must be codex, claude, copilot, or empty",
		},
		{
			name: "codex effort supported",
			mission: &schema.Mission{
				Goal:   "effort",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Provider: schema.ProviderCodex, Effort: "mid"}},
			},
			wantErr: "",
		},
		{
			name: "copilot provider supported",
			mission: &schema.Mission{
				Goal:   "effort",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Provider: schema.ProviderCopilot, Effort: "high"}},
			},
			wantErr: "",
		},
		{
			name: "invalid effort value",
			mission: &schema.Mission{
				Goal:   "effort",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Provider: schema.ProviderClaude, Effort: "turbo"}},
			},
			wantErr: "must be low, medium, high, xhigh, max, or empty",
		},
		{
			name: "later produced input",
			mission: &schema.Mission{
				Goal: "graph",
				Phases: []schema.Phase{
					{Name: "implement", Prompt: "a", Mode: schema.ModeInspect, Inputs: []string{"plan.md"}},
					{Name: "plan", Prompt: "b", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}},
				},
			},
			wantErr: "before it is produced",
		},
		{
			name: "quality gate valid",
			mission: &schema.Mission{
				Goal:   "quality gate",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Gate: schema.PhaseGateQualityGate}},
			},
			wantErr: "",
		},
		{
			name: "legacy ai_review gate rejected",
			mission: &schema.Mission{
				Goal:   "legacy ai review",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Gate: "ai_review"}},
			},
			wantErr: "gate must be auto, quality_gate, human_approval, conditional, or empty",
		},
		{
			name: "conditional gate missing command",
			mission: &schema.Mission{
				Goal:   "conditional",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Gate: schema.PhaseGateConditional}},
			},
			wantErr: "gate_command is required",
		},
		{
			name: "gate command on non conditional gate",
			mission: &schema.Mission{
				Goal:   "conditional",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Gate: schema.PhaseGateQualityGate, GateCommand: "true"}},
			},
			wantErr: "gate_command is only valid",
		},
		{
			name: "conditional gate rejects legacy flat artifact path",
			mission: &schema.Mission{
				Goal: "conditional",
				Phases: []schema.Phase{{
					Name:        "plan",
					Prompt:      "a",
					Mode:        schema.ModeInspect,
					Outputs:     []string{"plan.md"},
					Gate:        schema.PhaseGateConditional,
					GateCommand: "test -s .orxtr/artifacts/plan.md",
				}},
			},
			wantErr: "references legacy .orxtr/artifacts path; use {{artifact_path:plan.md}} instead",
		},
		{
			name: "conditional gate rejects runtime mission artifact path",
			mission: &schema.Mission{
				Goal: "conditional",
				Phases: []schema.Phase{{
					Name:        "plan",
					Prompt:      "a",
					Mode:        schema.ModeInspect,
					Outputs:     []string{"plan.md"},
					Gate:        schema.PhaseGateConditional,
					GateCommand: "test -s .orxtr/runtime/missions/mr_123/artifacts/plan.md",
				}},
			},
			wantErr: "references runtime mission artifact path; use {{artifact_path:plan.md}} instead",
		},
		{
			name: "conditional gate rejects legacy artifact directory reference",
			mission: &schema.Mission{
				Goal: "conditional",
				Phases: []schema.Phase{{
					Name:        "plan",
					Prompt:      "a",
					Mode:        schema.ModeInspect,
					Outputs:     []string{"plan.md"},
					Gate:        schema.PhaseGateConditional,
					GateCommand: "find .orxtr/artifacts/ -type f",
				}},
			},
			wantErr: "references legacy .orxtr/artifacts paths",
		},
		{
			name: "conditional gate rejects runtime mission directory reference",
			mission: &schema.Mission{
				Goal: "conditional",
				Phases: []schema.Phase{{
					Name:        "plan",
					Prompt:      "a",
					Mode:        schema.ModeInspect,
					Outputs:     []string{"plan.md"},
					Gate:        schema.PhaseGateConditional,
					GateCommand: "find .orxtr/runtime/missions/ -type f",
				}},
			},
			wantErr: "references runtime mission artifact paths",
		},
		{
			name: "conditional gate rejects runtime mission shell variable path",
			mission: &schema.Mission{
				Goal: "conditional",
				Phases: []schema.Phase{{
					Name:        "plan",
					Prompt:      "a",
					Mode:        schema.ModeInspect,
					Outputs:     []string{"plan.md"},
					Gate:        schema.PhaseGateConditional,
					GateCommand: "ls .orxtr/runtime/missions/${MR}/artifacts/",
				}},
			},
			wantErr: "references runtime mission artifact paths",
		},
		{
			name: "conditional gate rejects non artifact_path token",
			mission: &schema.Mission{
				Goal: "conditional",
				Phases: []schema.Phase{{
					Name:        "plan",
					Prompt:      "a",
					Mode:        schema.ModeInspect,
					Inputs:      []string{"plan.md"},
					Gate:        schema.PhaseGateConditional,
					GateCommand: "grep -q {{artifact:plan.md}} summary.txt",
				}},
			},
			wantErr: "uses unsupported gate template variable",
		},
		{
			name: "conditional gate rejects unavailable artifact_path",
			mission: &schema.Mission{
				Goal: "conditional",
				Phases: []schema.Phase{{
					Name:        "plan",
					Prompt:      "a",
					Mode:        schema.ModeInspect,
					Outputs:     []string{"plan.md"},
					Gate:        schema.PhaseGateConditional,
					GateCommand: "test -s '{{artifact_path:review.md}}'",
				}},
			},
			wantErr: "references artifact path \"review.md\" but it is not available to this gate",
		},
		{
			name: "gate failure action on non conditional gate",
			mission: &schema.Mission{
				Goal:   "conditional",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, GateFailureAction: schema.GateFailureEscalate}},
			},
			wantErr: "gate_failure_action is only valid",
		},
		{
			name: "invalid artifact name",
			mission: &schema.Mission{
				Goal:   "artifact",
				Phases: []schema.Phase{{Name: "plan", Prompt: "a", Mode: schema.ModeInspect, Outputs: []string{"nested/plan.md"}}},
			},
			wantErr: "must be a simple file name",
		},
		{
			name: "template artifact not listed in inputs",
			mission: &schema.Mission{
				Goal:   "artifact",
				Phases: []schema.Phase{{Name: "plan", Prompt: "Review {{artifact:plan.md}}", Mode: schema.ModeInspect}},
			},
			wantErr: "not listed in inputs",
		},
		{
			name: "unsupported template variable",
			mission: &schema.Mission{
				Goal:   "artifact",
				Phases: []schema.Phase{{Name: "plan", Prompt: "Review {{phase:unknown}}", Mode: schema.ModeInspect}},
			},
			wantErr: "unsupported template variable",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.mission)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestParsePhases(t *testing.T) {
	m, err := Parse([]byte(`
goal = "Phased mission"
max_auto_continue = 4

[checkpoint]
every_n_turns = 5
action = "review"

[drift]
enabled = true
evaluate_every_n_turns = 4
mode = "cross"
threshold = "major"
action = "pause"
max_drift_score = 4

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "claude"
mode = "inspect"
effort = "high"
outputs = ["plan.md"]
gate = "quality_gate"

[phases.checkpoint]
every_n_turns = 2
action = "notify"

[phases.drift]
enabled = true
evaluate_every_n_turns = 2
mode = "gate"

[[phases.drift.gates]]
name = "scope_check"
command = "git diff --stat | wc -l"
max_value = 20

[[phases]]
name = "implement"
prompt = "Implement the plan"
provider = "codex"
mode = "mutate"
inputs = ["plan.md"]
outputs = ["notes.md"]
max_auto_continue = 5
`))
	if err != nil {
		t.Fatalf("Parse(phases): %v", err)
	}
	if len(m.Phases) != 2 {
		t.Fatalf("len(Phases) = %d, want 2", len(m.Phases))
	}
	if m.Checkpoint == nil || m.Checkpoint.EveryNTurns != 5 {
		t.Fatalf("parsed mission checkpoint = %+v", m.Checkpoint)
	}
	if m.Drift == nil || m.Drift.Mode != schema.DriftModeCross || m.Drift.EvaluateEveryNTurns != 4 {
		t.Fatalf("parsed mission drift = %+v", m.Drift)
	}
	if m.MaxAutoContinue != 4 {
		t.Fatalf("parsed mission max_auto_continue = %d, want 4", m.MaxAutoContinue)
	}
	if m.Phases[0].Name != "plan" || m.Phases[1].MaxAutoContinue != 5 {
		t.Fatalf("parsed phases = %+v", m.Phases)
	}
	if m.Phases[0].Effort != "high" {
		t.Fatalf("parsed phase effort = %q, want high", m.Phases[0].Effort)
	}
	if m.Phases[0].Checkpoint == nil || m.Phases[0].Checkpoint.Action != schema.CheckpointActionNotify {
		t.Fatalf("parsed phase checkpoint = %+v", m.Phases[0].Checkpoint)
	}
	if m.Phases[0].Drift == nil || m.Phases[0].Drift.Mode != schema.DriftModeGate || len(m.Phases[0].Drift.Gates) != 1 {
		t.Fatalf("parsed phase drift = %+v", m.Phases[0].Drift)
	}
}

func TestNormalizePhaseEffort(t *testing.T) {
	got, err := NormalizePhaseEffort(schema.ProviderClaude, "mid")
	if err != nil {
		t.Fatalf("NormalizePhaseEffort(mid): %v", err)
	}
	if got != "medium" {
		t.Fatalf("NormalizePhaseEffort(mid) = %q, want medium", got)
	}
	got, err = NormalizePhaseEffort(schema.ProviderCodex, "max")
	if err != nil {
		t.Fatalf("NormalizePhaseEffort(codex max): %v", err)
	}
	if got != "xhigh" {
		t.Fatalf("NormalizePhaseEffort(codex max) = %q, want xhigh", got)
	}
	got, err = NormalizePhaseEffort(schema.ProviderClaude, "xhigh")
	if err != nil {
		t.Fatalf("NormalizePhaseEffort(claude xhigh): %v", err)
	}
	if got != "max" {
		t.Fatalf("NormalizePhaseEffort(claude xhigh) = %q, want max", got)
	}
}

func TestResolvePhaseTemplate(t *testing.T) {
	plan := ResolvedArtifact{
		Name:    "plan.md",
		Path:    "/tmp/plan.md",
		Content: []byte("Plan body"),
	}
	text, err := ResolvePhaseTemplate(
		"Goal={{mission:goal}} Name={{phase:name}} Index={{phase:index}}/{{phase:total}} Diff={{git:diff}} Plan={{artifact:plan.md}} Path={{artifact_path:plan.md}}",
		PhaseTemplateData{
			Mission:     &schema.Mission{Goal: "Ship it"},
			Phase:       schema.Phase{Name: "implement"},
			PhaseIndex:  1,
			TotalPhases: 3,
			Artifacts: map[string]ResolvedArtifact{
				plan.Name: plan,
			},
			GitDiff: "diff --git",
		},
	)
	if err != nil {
		t.Fatalf("ResolvePhaseTemplate(): %v", err)
	}
	for _, needle := range []string{"Ship it", "implement", "1/3", "diff --git", "Plan body", "/tmp/plan.md"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("resolved template missing %q: %s", needle, text)
		}
	}

	if _, err := ResolvePhaseTemplate("{{unknown:value}}", PhaseTemplateData{}); err == nil {
		t.Fatal("ResolvePhaseTemplate() should reject unknown variables")
	}
	if _, err := ResolvePhaseTemplate("{{artifact:missing.md}}", PhaseTemplateData{}); err == nil {
		t.Fatal("ResolvePhaseTemplate() should reject missing artifacts")
	}
}

func TestResolveGateTemplate(t *testing.T) {
	resolved, err := ResolveGateTemplate("test -s {{artifact_path:plan.md}}", map[string]ResolvedArtifact{
		"plan.md": {Name: "plan.md", Path: "/tmp/plan.md"},
	})
	if err != nil {
		t.Fatalf("ResolveGateTemplate(): %v", err)
	}
	if resolved != "test -s '/tmp/plan.md'" {
		t.Fatalf("ResolveGateTemplate() = %q", resolved)
	}

	quoted, err := ResolveGateTemplate(`test -s "{{artifact_path:plan.md}}"`, map[string]ResolvedArtifact{
		"plan.md": {Name: "plan.md", Path: `/tmp/dir with spaces/quote's plan.md`},
	})
	if err != nil {
		t.Fatalf("ResolveGateTemplate(quoted): %v", err)
	}
	if quoted != `test -s '/tmp/dir with spaces/quote'\''s plan.md'` {
		t.Fatalf("ResolveGateTemplate(quoted) = %q", quoted)
	}

	if _, err := ResolveGateTemplate("cat {{artifact:plan.md}}", map[string]ResolvedArtifact{
		"plan.md": {Name: "plan.md", Path: "/tmp/plan.md"},
	}); err == nil {
		t.Fatal("ResolveGateTemplate() should reject non-artifact_path variables")
	}
}

func TestBuildPhasePrompt(t *testing.T) {
	workspaceRoot := t.TempDir()
	prompt, err := BuildPhasePrompt(PhasePromptInput{
		Mission: &schema.Mission{
			Goal:         "Build endpoint",
			DoneCriteria: []string{"tests pass"},
		},
		Phase: schema.Phase{
			Name:    "implement",
			Prompt:  "Implement {{artifact_path:plan.md}}",
			Mode:    schema.ModeMutate,
			Outputs: []string{"notes.md"},
		},
		PhaseIndex:    1,
		TotalPhases:   3,
		WorkspaceRoot: workspaceRoot,
		MissionRunID:  "mr_test",
		Artifacts: []ResolvedArtifact{
			{Name: "plan.md", Path: filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", "mr_test", "artifacts", "plan.md"), Content: []byte("small")},
			{Name: "review.md", Path: filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", "mr_test", "artifacts", "review.md"), Content: []byte(strings.Repeat("x", 64))},
		},
		ArtifactInlineLimit: 8,
	})
	if err != nil {
		t.Fatalf("BuildPhasePrompt(): %v", err)
	}
	for _, needle := range []string{
		"## Mission",
		"## Current Phase: implement (2 of 3)",
		"Implement " + filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", "mr_test", "artifacts", "plan.md"),
		"### plan.md",
		"small",
		"### review.md",
		"exceeds the inline threshold",
		"notes.md",
		WorkspaceMissionArtifactPath(workspaceRoot, "mr_test", "notes.md"),
		"Do not attempt work beyond this phase's scope",
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("BuildPhasePrompt() missing %q:\n%s", needle, prompt)
		}
	}
}

func TestBuildPhasePromptInspectArtifactFallbackInstructions(t *testing.T) {
	workspaceRoot := t.TempDir()
	prompt, err := BuildPhasePrompt(PhasePromptInput{
		Mission: &schema.Mission{Goal: "Write a plan"},
		Phase: schema.Phase{
			Name:    "plan",
			Prompt:  "Create a plan",
			Mode:    schema.ModeInspect,
			Outputs: []string{"plan.md"},
		},
		PhaseIndex:    0,
		TotalPhases:   1,
		WorkspaceRoot: workspaceRoot,
	})
	if err != nil {
		t.Fatalf("BuildPhasePrompt(): %v", err)
	}
	for _, needle := range []string{
		"structured output `artifacts` map using the declared file names as keys. This is the primary return channel for inspect-mode artifacts",
		"`artifact_verdicts` alongside `artifacts`",
		WorkspaceMissionArtifactPath(workspaceRoot, "<mission_run_id>", "plan.md"),
		"Also write each artifact to the workspace artifact directory if your environment allows it",
		"If your client cannot populate `artifacts`, append each artifact to `summary_md` using exact delimiter blocks",
		"--- BEGIN plan.md ---",
		"<content for plan.md>",
		"--- END plan.md ---",
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("BuildPhasePrompt() missing %q:\n%s", needle, prompt)
		}
	}
}

func TestBuildPhasePromptInspectVerdictsRequiredForInsufficiencyRouting(t *testing.T) {
	workspaceRoot := t.TempDir()
	prompt, err := BuildPhasePrompt(PhasePromptInput{
		Mission: &schema.Mission{Goal: "Check the implementation"},
		Phase: schema.Phase{
			Name:           "check",
			Prompt:         "Audit the implementation",
			Mode:           schema.ModeInspect,
			Outputs:        []string{"check.md"},
			OnInsufficient: schema.PhaseOnInsufficientRework,
			ReworkTarget:   "implement",
		},
		PhaseIndex:    1,
		TotalPhases:   3,
		WorkspaceRoot: workspaceRoot,
	})
	if err != nil {
		t.Fatalf("BuildPhasePrompt(): %v", err)
	}
	for _, needle := range []string{
		"`artifact_verdicts` are required for every declared output because orxtr uses them for insufficiency routing",
		"If any substantive audit item is `partially_done` or `not_done`, mark the affected output verdict as `insufficient`",
		"Keep `task_state = \"done\"` for a completed audit",
		"Use `blocked` only for external dependency or policy blockers",
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("BuildPhasePrompt() missing %q:\n%s", needle, prompt)
		}
	}
}

func TestBuildPhasePromptUsesAgentCoreMissionSection(t *testing.T) {
	workspaceRoot := t.TempDir()
	prompt, err := BuildPhasePrompt(PhasePromptInput{
		Mission: &schema.Mission{
			Goal:               "Write the plan",
			VerificationGates:  []schema.VerificationGate{{Name: "test", Command: "go test ./..."}},
			AutoResponsePolicy: []string{"Prefer existing patterns"},
			EscalationTriggers: []string{"need product input"},
		},
		Phase: schema.Phase{
			Name:   "plan",
			Prompt: "Create the plan",
			Mode:   schema.ModeInspect,
		},
		PhaseIndex:    0,
		TotalPhases:   2,
		WorkspaceRoot: workspaceRoot,
	})
	if err != nil {
		t.Fatalf("BuildPhasePrompt(): %v", err)
	}
	for _, needle := range []string{"Verification gates:", "Auto-response policy:", "Escalate to user when"} {
		if strings.Contains(prompt, needle) {
			t.Fatalf("BuildPhasePrompt() should omit %q from the phase mission section:\n%s", needle, prompt)
		}
	}
}

func TestBuildPhasePromptIncludesTaskBoundaryMarkerInstruction(t *testing.T) {
	workspaceRoot := t.TempDir()
	prompt, err := BuildPhasePrompt(PhasePromptInput{
		Mission: &schema.Mission{
			Goal:  "Task boundary mission",
			Tasks: []string{"Implement endpoint"},
		},
		Phase: schema.Phase{
			Name:   "implement",
			Prompt: "Implement the endpoint",
			Mode:   schema.ModeInspect,
			Checkpoint: &schema.CheckpointPolicy{
				OnTaskBoundary: true,
			},
		},
		PhaseIndex:    0,
		TotalPhases:   1,
		WorkspaceRoot: workspaceRoot,
	})
	if err != nil {
		t.Fatalf("BuildPhasePrompt(): %v", err)
	}
	if !strings.Contains(prompt, "TASK_COMPLETE: <task name>") {
		t.Fatalf("BuildPhasePrompt() missing task boundary marker instruction:\n%s", prompt)
	}
}

func TestBuildPhasePromptIncludesMissionLevelTaskBoundaryMarkerInstruction(t *testing.T) {
	workspaceRoot := t.TempDir()
	prompt, err := BuildPhasePrompt(PhasePromptInput{
		Mission: &schema.Mission{
			Goal:  "Task boundary mission",
			Tasks: []string{"Implement endpoint"},
			Checkpoint: &schema.CheckpointPolicy{
				OnTaskBoundary: true,
			},
		},
		Phase: schema.Phase{
			Name:   "implement",
			Prompt: "Implement the endpoint",
			Mode:   schema.ModeInspect,
		},
		PhaseIndex:    0,
		TotalPhases:   1,
		WorkspaceRoot: workspaceRoot,
	})
	if err != nil {
		t.Fatalf("BuildPhasePrompt(): %v", err)
	}
	if !strings.Contains(prompt, "TASK_COMPLETE: <task name>") {
		t.Fatalf("BuildPhasePrompt() missing mission-level task boundary marker instruction:\n%s", prompt)
	}
}

func TestResolveArtifactAndWriteRunArtifact(t *testing.T) {
	store := openMissionTestStore(t)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}

	parent := &schema.RunRecord{
		RunID:         "run_parent",
		WorkspaceID:   "ws_phase",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-21T00:00:00Z",
		UpdatedAt:     "2026-03-21T00:00:00Z",
		PromptHash:    "hash_parent",
	}
	child := &schema.RunRecord{
		RunID:           "run_child",
		WorkspaceID:     parent.WorkspaceID,
		WorkspaceRoot:   workspaceRoot,
		InvocationCWD:   workspaceRoot,
		Provider:        schema.ProviderCodex,
		Mode:            schema.ModeMutate,
		RuleSet:         "base",
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskDone,
		ContinueOfRunID: parent.RunID,
		CreatedAt:       "2026-03-21T00:01:00Z",
		UpdatedAt:       "2026-03-21T00:01:00Z",
		PromptHash:      "hash_child",
	}
	if err := store.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   parent.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	if err := store.UpsertRun(ctx, parent); err != nil {
		t.Fatalf("UpsertRun(parent): %v", err)
	}
	if err := store.UpsertRun(ctx, child); err != nil {
		t.Fatalf("UpsertRun(child): %v", err)
	}

	path, err := WriteRunArtifact(store, parent, "plan.md", []byte("artifact plan"), ArtifactDeps{})
	if err != nil {
		t.Fatalf("WriteRunArtifact(): %v", err)
	}
	if !strings.HasSuffix(path, filepath.Join("run_parent", "artifacts", "plan.md")) {
		t.Fatalf("WriteRunArtifact() path = %q", path)
	}
	inputPath, err := WriteInputArtifact(workspaceRoot, "plan.md", []byte("artifact plan"), ArtifactDeps{})
	if err != nil {
		t.Fatalf("WriteInputArtifact(): %v", err)
	}
	if inputPath != WorkspaceInputPath(workspaceRoot, "plan.md") {
		t.Fatalf("WriteInputArtifact() path = %q", inputPath)
	}
	runtimeDir, err := EnsureMissionRuntimeDir(workspaceRoot, "mr_test", ArtifactDeps{})
	if err != nil {
		t.Fatalf("EnsureMissionRuntimeDir(): %v", err)
	}
	if runtimeDir != WorkspaceMissionRuntimeDir(workspaceRoot, "mr_test") {
		t.Fatalf("EnsureMissionRuntimeDir() path = %q", runtimeDir)
	}
	for _, path := range []string{
		WorkspaceMissionArtifactsDir(workspaceRoot, "mr_test"),
		WorkspaceMissionStateDir(workspaceRoot, "mr_test"),
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat(%s): %v", path, err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", path)
		}
	}

	artifact, err := ResolveArtifact(ctx, store, child, "plan.md", ArtifactDeps{})
	if err != nil {
		t.Fatalf("ResolveArtifact(chain): %v", err)
	}
	if artifact.SourceRunID != parent.RunID || string(artifact.Content) != "artifact plan" {
		t.Fatalf("ResolveArtifact(chain) = %+v", artifact)
	}
	if data, err := os.ReadFile(inputPath); err != nil || string(data) != "artifact plan" {
		t.Fatalf("workspace input = %q / %v", string(data), err)
	}

	seedPath := WorkspaceInputPath(workspaceRoot, "seed.md")
	if err := os.MkdirAll(filepath.Dir(seedPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	if err := os.WriteFile(seedPath, []byte("seed artifact"), 0o600); err != nil {
		t.Fatalf("WriteFile(seed): %v", err)
	}

	seed, err := ResolveArtifact(ctx, store, child, "seed.md", ArtifactDeps{})
	if err != nil {
		t.Fatalf("ResolveArtifact(seed): %v", err)
	}
	if !seed.Seed || string(seed.Content) != "seed artifact" {
		t.Fatalf("ResolveArtifact(seed) = %+v", seed)
	}
	seedFromWorkspace, err := ResolveArtifactInWorkspace(ctx, store, workspaceRoot, nil, "seed.md", ArtifactDeps{})
	if err != nil {
		t.Fatalf("ResolveArtifactInWorkspace(seed): %v", err)
	}
	if !seedFromWorkspace.Seed || string(seedFromWorkspace.Content) != "seed artifact" {
		t.Fatalf("ResolveArtifactInWorkspace(seed) = %+v", seedFromWorkspace)
	}

	if _, err := ResolveArtifact(ctx, store, child, "missing.md", ArtifactDeps{}); err == nil {
		t.Fatal("ResolveArtifact(missing) should fail")
	}
}

func openMissionTestStore(t *testing.T) *storepkg.Store {
	t.Helper()
	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	return store
}

func boolPtr(v bool) *bool { return &v }
