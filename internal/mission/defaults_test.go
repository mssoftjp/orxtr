package mission

import (
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestParseTracksExplicitZeroAsConfigured(t *testing.T) {
	m, err := Parse([]byte(`
goal = "Ship defaults"
max_auto_continue = 0
token_budget_total = 0

[[phases]]
name = "plan"
prompt = "Plan"
max_auto_continue = 0
token_budget_total = 0
`))
	if err != nil {
		t.Fatalf("Parse(): %v", err)
	}
	if !m.MaxAutoContinueSet || !m.TokenBudgetTotalSet {
		t.Fatalf("mission explicit zero flags = %+v", m)
	}
	if len(m.Phases) != 1 || !m.Phases[0].MaxAutoContinueSet || !m.Phases[0].TokenBudgetTotalSet {
		t.Fatalf("phase explicit zero flags = %+v", m.Phases)
	}
	if got := ResolveMissionMaxAutoContinue(m, &schema.MissionDefaults{MaxAutoContinue: 5}); got != 0 {
		t.Fatalf("ResolveMissionMaxAutoContinue(explicit zero) = %d, want 0", got)
	}
	if got := ResolveMissionTokenBudgetTotal(m, &schema.MissionDefaults{TokenBudgetTotal: 50000}); got != 0 {
		t.Fatalf("ResolveMissionTokenBudgetTotal(explicit zero) = %d, want 0", got)
	}
	if got := ResolvePhaseAutoContinueLimitWithDefaults(m, m.Phases[0], &schema.MissionDefaults{MaxAutoContinue: 5}); got != 0 {
		t.Fatalf("ResolvePhaseAutoContinueLimitWithDefaults(explicit zero) = %d, want 0", got)
	}
	if got := ResolvePhaseTokenBudgetTotalWithDefaults(m, m.Phases[0], &schema.MissionDefaults{TokenBudgetTotal: 50000}); got != 0 {
		t.Fatalf("ResolvePhaseTokenBudgetTotalWithDefaults(explicit zero) = %d, want 0", got)
	}
}

func TestMissionWithConfigDefaultsClonesAndRecordsSources(t *testing.T) {
	original := &schema.Mission{
		Goal:   "Ship defaults",
		Phases: []schema.Phase{{Name: "plan", Prompt: "Plan"}},
	}
	defaults := &schema.MissionDefaults{
		MaxAutoContinue:  4,
		TokenBudgetTotal: 120000,
	}

	effective := MissionWithConfigDefaults(original, defaults)
	if effective == original {
		t.Fatal("MissionWithConfigDefaults() should clone the mission")
	}
	if original.MaxAutoContinue != 0 || original.TokenBudgetTotal != 0 {
		t.Fatalf("original mission mutated = %+v", original)
	}
	if effective.MaxAutoContinue != 4 || effective.TokenBudgetTotal != 120000 {
		t.Fatalf("effective mission = %+v", effective)
	}
	if effective.EffectiveSources == nil || effective.EffectiveSources.MaxAutoContinue != MissionSettingSourceConfig || effective.EffectiveSources.TokenBudgetTotal != MissionSettingSourceConfig {
		t.Fatalf("effective sources = %+v", effective.EffectiveSources)
	}
}

func TestPhaseAutoContinueSourceWithDefaultsDistinguishesMissionAndConfig(t *testing.T) {
	phase := schema.Phase{Name: "plan", Prompt: "Plan"}
	authored := &schema.Mission{Goal: "Ship", MaxAutoContinue: 3, Phases: []schema.Phase{phase}}
	if got := PhaseAutoContinueSourceWithDefaults(authored, phase, nil); got != MissionSettingSourceMission {
		t.Fatalf("PhaseAutoContinueSourceWithDefaults(authored) = %q, want %q", got, MissionSettingSourceMission)
	}

	defaulted := MissionWithConfigDefaults(&schema.Mission{Goal: "Ship", Phases: []schema.Phase{phase}}, &schema.MissionDefaults{MaxAutoContinue: 5})
	if got := PhaseAutoContinueSourceWithDefaults(defaulted, phase, nil); got != MissionSettingSourceConfig {
		t.Fatalf("PhaseAutoContinueSourceWithDefaults(config) = %q, want %q", got, MissionSettingSourceConfig)
	}
	if got := ResolvePhaseAutoContinueLimitWithDefaults(nil, phase, &schema.MissionDefaults{MaxAutoContinue: 5}); got != 5 {
		t.Fatalf("ResolvePhaseAutoContinueLimitWithDefaults(config) = %d, want 5", got)
	}
}

func TestResolvePhaseTokenBudgetTotalWithDefaults(t *testing.T) {
	phase := schema.Phase{Name: "plan", Prompt: "Plan"}
	defaults := &schema.MissionDefaults{TokenBudgetTotal: 50000}
	if got := ResolvePhaseTokenBudgetTotalWithDefaults(nil, phase, defaults); got != 50000 {
		t.Fatalf("ResolvePhaseTokenBudgetTotalWithDefaults(config) = %d, want 50000", got)
	}
	if got := ResolvePhaseTokenBudgetTotalWithDefaults(&schema.Mission{TokenBudgetTotal: 40000}, phase, defaults); got != 40000 {
		t.Fatalf("ResolvePhaseTokenBudgetTotalWithDefaults(mission) = %d, want 40000", got)
	}
	if got := ResolvePhaseTokenBudgetTotalWithDefaults(&schema.Mission{TokenBudgetTotal: 40000}, schema.Phase{TokenBudgetTotal: 10000}, defaults); got != 10000 {
		t.Fatalf("ResolvePhaseTokenBudgetTotalWithDefaults(phase) = %d, want 10000", got)
	}
}

func TestMissionTokenBudgetSource(t *testing.T) {
	authored := &schema.Mission{TokenBudgetTotal: 40000}
	if got := MissionTokenBudgetSource(authored, nil); got != MissionSettingSourceMissionTOML {
		t.Fatalf("MissionTokenBudgetSource(authored) = %q, want %q", got, MissionSettingSourceMissionTOML)
	}

	defaulted := MissionWithConfigDefaults(&schema.Mission{Goal: "Ship"}, &schema.MissionDefaults{TokenBudgetTotal: 50000})
	if got := MissionTokenBudgetSource(defaulted, nil); got != MissionSettingSourceConfig {
		t.Fatalf("MissionTokenBudgetSource(config) = %q, want %q", got, MissionSettingSourceConfig)
	}

	stored := &schema.Mission{
		EffectiveSources: &schema.MissionEffectiveSources{
			TokenBudgetTotal: "snapshot imported",
		},
	}
	if got := MissionTokenBudgetSource(stored, nil); got != "snapshot imported" {
		t.Fatalf("MissionTokenBudgetSource(stored) = %q, want %q", got, "snapshot imported")
	}
}

func TestPhaseAutoContinueSourceWithDefaultsPreservesUnknownStoredSource(t *testing.T) {
	m := &schema.Mission{
		EffectiveSources: &schema.MissionEffectiveSources{
			MaxAutoContinue: "snapshot imported",
		},
	}
	if got := PhaseAutoContinueSourceWithDefaults(m, schema.Phase{Name: "plan"}, nil); got != "snapshot imported" {
		t.Fatalf("PhaseAutoContinueSourceWithDefaults(unknown stored source) = %q, want %q", got, "snapshot imported")
	}
}
