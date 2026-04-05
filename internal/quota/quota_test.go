package quota

import (
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestEvaluateMissionBlocksOnKnownThresholdWindow(t *testing.T) {
	m := &schema.Mission{
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Defaults: schema.QuotaDefaults{
				OnThreshold: schema.QuotaThresholdActionPauseAfterTurn,
			},
			Windows: schema.QuotaWindows{
				Session: schema.QuotaWindow{Enabled: true, ThresholdPercent: 20},
				Weekly:  schema.QuotaWindow{Enabled: true, ThresholdPercent: 10},
			},
		},
	}

	result := EvaluateMission(m, schema.ProviderCodex, []schema.QuotaSnapshot{
		{Provider: schema.ProviderCodex, Window: schema.QuotaWindowSession, RemainingPercent: 18, Reliable: true},
		{Provider: schema.ProviderCodex, Window: schema.QuotaWindowWeekly, Reliable: false},
		{Provider: schema.ProviderClaude, Window: schema.QuotaWindowSession, RemainingPercent: 1, Reliable: true},
	})

	if !result.Blocked || result.Window != schema.QuotaWindowSession || result.RemainingPercent != 18 || result.Action != schema.QuotaThresholdActionPauseAfterTurn {
		t.Fatalf("EvaluateMission() = %+v", result)
	}
	if len(result.UnknownWindows) != 1 || result.UnknownWindows[0] != schema.QuotaWindowWeekly {
		t.Fatalf("UnknownWindows = %#v", result.UnknownWindows)
	}
}

func TestEvaluateMissionReturnsUnknownWhenAllWindowsAreUnknown(t *testing.T) {
	m := &schema.Mission{
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Windows: schema.QuotaWindows{
				Session: schema.QuotaWindow{Enabled: true, ThresholdPercent: 20},
				Weekly:  schema.QuotaWindow{Enabled: true, ThresholdPercent: 10},
			},
		},
	}

	result := EvaluateMission(m, schema.ProviderCodex, []schema.QuotaSnapshot{
		{Provider: schema.ProviderCodex, Window: schema.QuotaWindowSession, Reliable: false},
	})

	if result.Blocked || result.Status != schema.QuotaStatusUnknown || result.HasEffectiveRemaining {
		t.Fatalf("EvaluateMission() = %+v", result)
	}
	if len(result.UnknownWindows) != 2 {
		t.Fatalf("UnknownWindows = %#v, want both enabled windows", result.UnknownWindows)
	}
}

func TestMergeSnapshotsReplacesMatchingWindow(t *testing.T) {
	merged := MergeSnapshots([]schema.QuotaSnapshot{
		{Provider: schema.ProviderCodex, Window: schema.QuotaWindowSession, RemainingPercent: 90},
	}, []schema.QuotaSnapshot{
		{Provider: schema.ProviderCodex, Window: schema.QuotaWindowSession, RemainingPercent: 25},
		{Provider: schema.ProviderCodex, Window: schema.QuotaWindowWeekly, RemainingPercent: 50},
	})

	if len(merged) != 2 {
		t.Fatalf("len(merged) = %d, want 2", len(merged))
	}
	if merged[0].RemainingPercent != 25 || merged[1].Window != schema.QuotaWindowWeekly {
		t.Fatalf("merged = %#v", merged)
	}
}

func TestApplyMissionRunUsesEffectiveRemainingReason(t *testing.T) {
	missionRun := &schema.MissionRun{}
	ApplyMissionRun(missionRun, []schema.QuotaSnapshot{
		{Provider: schema.ProviderCodex, Window: schema.QuotaWindowSession, RemainingPercent: 55, Reliable: true},
	}, Evaluation{
		Status:                schema.QuotaStatusWithin,
		Action:                schema.QuotaThresholdActionPauseAtBoundary,
		Provider:              schema.ProviderCodex,
		EffectiveWindow:       schema.QuotaWindowSession,
		EffectiveRemaining:    55,
		HasEffectiveRemaining: true,
	})

	if missionRun.QuotaReason != "session quota within threshold for provider codex: 55% remaining" {
		t.Fatalf("QuotaReason = %q", missionRun.QuotaReason)
	}
	if len(missionRun.QuotaSnapshots) != 1 {
		t.Fatalf("QuotaSnapshots = %#v", missionRun.QuotaSnapshots)
	}
}

func TestClearMissionRun(t *testing.T) {
	missionRun := &schema.MissionRun{
		QuotaSnapshots:        []schema.QuotaSnapshot{{Provider: schema.ProviderCodex, Window: schema.QuotaWindowSession}},
		QuotaStatus:           schema.QuotaStatusWithin,
		QuotaReason:           "within limit",
		QuotaAction:           schema.QuotaThresholdActionPauseAtBoundary,
		QuotaProvider:         schema.ProviderCodex,
		QuotaWindow:           schema.QuotaWindowSession,
		QuotaRemainingPercent: 55,
		QuotaThresholdPercent: 20,
	}
	ClearMissionRun(missionRun)
	if missionRun.QuotaSnapshots != nil || missionRun.QuotaStatus != "" || missionRun.QuotaReason != "" || missionRun.QuotaAction != "" || missionRun.QuotaProvider != "" || missionRun.QuotaWindow != "" || missionRun.QuotaRemainingPercent != 0 || missionRun.QuotaThresholdPercent != 0 {
		t.Fatalf("ClearMissionRun() = %+v", missionRun)
	}
}

func TestUnknownSnapshots(t *testing.T) {
	mission := &schema.Mission{
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Windows: schema.QuotaWindows{
				Session: schema.QuotaWindow{Enabled: true},
				Weekly:  schema.QuotaWindow{Enabled: true},
			},
		},
	}
	if got := UnknownSnapshots(nil, schema.ProviderCodex, "2026-04-05T00:00:00Z"); got != nil {
		t.Fatalf("UnknownSnapshots(nil mission) = %#v, want nil", got)
	}
	if got := UnknownSnapshots(mission, " ", "2026-04-05T00:00:00Z"); got != nil {
		t.Fatalf("UnknownSnapshots(blank provider) = %#v, want nil", got)
	}

	sessionOnly := &schema.Mission{
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Windows: schema.QuotaWindows{
				Session: schema.QuotaWindow{Enabled: true},
			},
		},
	}
	got := UnknownSnapshots(sessionOnly, schema.ProviderCodex, "2026-04-05T00:00:00Z")
	if len(got) != 1 || got[0].Window != schema.QuotaWindowSession || got[0].Reliable {
		t.Fatalf("UnknownSnapshots(session only) = %#v", got)
	}

	weeklyOnly := &schema.Mission{
		Quota: &schema.QuotaPolicy{
			Enabled: true,
			Windows: schema.QuotaWindows{
				Weekly: schema.QuotaWindow{Enabled: true},
			},
		},
	}
	got = UnknownSnapshots(weeklyOnly, schema.ProviderClaude, "2026-04-05T00:00:00Z")
	if len(got) != 1 || got[0].Window != schema.QuotaWindowWeekly || got[0].Provider != schema.ProviderClaude {
		t.Fatalf("UnknownSnapshots(weekly only) = %#v", got)
	}

	got = UnknownSnapshots(mission, schema.ProviderCodex, "2026-04-05T00:00:00Z")
	if len(got) != 2 || got[0].Window != schema.QuotaWindowSession || got[1].Window != schema.QuotaWindowWeekly {
		t.Fatalf("UnknownSnapshots(both) = %#v", got)
	}
}
