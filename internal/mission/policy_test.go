package mission

import (
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestPhaseAutoContinueWrappers(t *testing.T) {
	phase := schema.Phase{Name: "implement"}
	mission := &schema.Mission{
		MaxAutoContinue: 3,
		Phases:          []schema.Phase{phase},
	}

	if got := ResolvePhaseAutoContinueLimit(mission, phase); got != 3 {
		t.Fatalf("ResolvePhaseAutoContinueLimit() = %d, want 3", got)
	}
	if got := PhaseAutoContinueSource(mission, phase); got != MissionSettingSourceMission {
		t.Fatalf("PhaseAutoContinueSource() = %q, want %q", got, MissionSettingSourceMission)
	}
	if !PhaseUsesMissionAutoContinueDefault(mission, phase) {
		t.Fatal("PhaseUsesMissionAutoContinueDefault() = false, want true")
	}

	phase.MaxAutoContinue = 1
	if got := ResolvePhaseAutoContinueLimit(mission, phase); got != 1 {
		t.Fatalf("ResolvePhaseAutoContinueLimit(phase override) = %d, want 1", got)
	}
	if got := PhaseAutoContinueSource(mission, phase); got != MissionSettingSourcePhaseOverride {
		t.Fatalf("PhaseAutoContinueSource(phase override) = %q, want %q", got, MissionSettingSourcePhaseOverride)
	}
	if PhaseUsesMissionAutoContinueDefault(mission, phase) {
		t.Fatal("PhaseUsesMissionAutoContinueDefault(phase override) = true, want false")
	}
}

func TestResolveBudgetExhaustedPolicy(t *testing.T) {
	tests := []struct {
		name       string
		mission    *schema.Mission
		phase      schema.Phase
		want       string
		configured string
	}{
		{
			name:       "phase override wins",
			mission:    &schema.Mission{OnBudgetExhausted: schema.BudgetExhaustedActionDiscard},
			phase:      schema.Phase{OnBudgetExhausted: schema.BudgetExhaustedActionStop},
			want:       schema.BudgetExhaustedActionStop,
			configured: schema.BudgetExhaustedActionStop,
		},
		{
			name:       "mission default applies",
			mission:    &schema.Mission{OnBudgetExhausted: schema.BudgetExhaustedActionDiscard},
			phase:      schema.Phase{},
			want:       schema.BudgetExhaustedActionDiscard,
			configured: schema.BudgetExhaustedActionDiscard,
		},
		{
			name:       "fallback pause when unset",
			mission:    &schema.Mission{},
			phase:      schema.Phase{},
			want:       schema.BudgetExhaustedActionPause,
			configured: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveBudgetExhaustedPolicy(tc.mission, tc.phase); got != tc.want {
				t.Fatalf("ResolveBudgetExhaustedPolicy() = %q, want %q", got, tc.want)
			}
			if got := ConfiguredBudgetExhaustedPolicy(tc.mission, tc.phase); got != tc.configured {
				t.Fatalf("ConfiguredBudgetExhaustedPolicy() = %q, want %q", got, tc.configured)
			}
		})
	}
}

func TestResolveQuotaThresholdAction(t *testing.T) {
	if got := ResolveQuotaThresholdAction(nil); got != schema.QuotaThresholdActionPauseAtBoundary {
		t.Fatalf("ResolveQuotaThresholdAction(nil) = %q, want %q", got, schema.QuotaThresholdActionPauseAtBoundary)
	}

	mission := &schema.Mission{
		Quota: &schema.QuotaPolicy{
			Defaults: schema.QuotaDefaults{OnThreshold: schema.QuotaThresholdActionPauseAfterTurn},
		},
	}
	if got := ResolveQuotaThresholdAction(mission); got != schema.QuotaThresholdActionPauseAfterTurn {
		t.Fatalf("ResolveQuotaThresholdAction(authored) = %q, want %q", got, schema.QuotaThresholdActionPauseAfterTurn)
	}
}

func TestDriftEvaluatorResolution(t *testing.T) {
	tests := []struct {
		name            string
		policy          *schema.DriftPolicy
		currentProvider string
		wantUses        bool
		wantProvider    string
	}{
		{
			name:            "disabled drift uses no evaluator",
			policy:          &schema.DriftPolicy{Enabled: false, Mode: schema.DriftModeSelf},
			currentProvider: schema.ProviderCodex,
			wantUses:        false,
			wantProvider:    "",
		},
		{
			name:            "self uses current provider",
			policy:          &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeSelf},
			currentProvider: schema.ProviderClaude,
			wantUses:        true,
			wantProvider:    schema.ProviderClaude,
		},
		{
			name:            "cross flips codex to claude",
			policy:          &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeCross},
			currentProvider: schema.ProviderCodex,
			wantUses:        true,
			wantProvider:    schema.ProviderClaude,
		},
		{
			name:            "cross unknown provider yields empty",
			policy:          &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeCross},
			currentProvider: schema.ProviderCopilot,
			wantUses:        true,
			wantProvider:    "",
		},
		{
			name:            "gate bypasses evaluator",
			policy:          &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeGate},
			currentProvider: schema.ProviderCodex,
			wantUses:        false,
			wantProvider:    "",
		},
		{
			name:            "explicit evaluator provider wins",
			policy:          &schema.DriftPolicy{Enabled: true, Mode: schema.DriftModeCross, EvaluatorProvider: schema.ProviderCodex},
			currentProvider: schema.ProviderClaude,
			wantUses:        true,
			wantProvider:    schema.ProviderCodex,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DriftUsesEvaluator(tc.policy); got != tc.wantUses {
				t.Fatalf("DriftUsesEvaluator() = %v, want %v", got, tc.wantUses)
			}
			if got := ResolveDriftEvaluatorProvider(tc.policy, tc.currentProvider); got != tc.wantProvider {
				t.Fatalf("ResolveDriftEvaluatorProvider() = %q, want %q", got, tc.wantProvider)
			}
		})
	}
}
