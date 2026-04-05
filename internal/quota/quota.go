package quota

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/schema"
)

type Evaluation struct {
	Status                string
	Action                string
	Blocked               bool
	Provider              string
	Window                string
	RemainingPercent      int
	ThresholdPercent      int
	Detail                string
	UnknownWindows        []string
	EffectiveWindow       string
	EffectiveRemaining    int
	HasEffectiveRemaining bool
}

func Enabled(m *schema.Mission) bool {
	return m != nil && m.Quota != nil && m.Quota.Enabled
}

func ResolvedAction(m *schema.Mission) string {
	if m != nil && m.Quota != nil {
		if action := strings.TrimSpace(m.Quota.Defaults.OnThreshold); action != "" {
			return action
		}
	}
	return schema.QuotaThresholdActionPauseAtBoundary
}

func EvaluateMission(m *schema.Mission, provider string, snapshots []schema.QuotaSnapshot) Evaluation {
	result := Evaluation{Status: schema.QuotaStatusUnknown, Action: ResolvedAction(m), Provider: strings.TrimSpace(provider)}
	if !Enabled(m) || strings.TrimSpace(provider) == "" {
		return result
	}
	windows := []struct {
		Name   string
		Config schema.QuotaWindow
	}{
		{Name: schema.QuotaWindowSession, Config: m.Quota.Windows.Session},
		{Name: schema.QuotaWindowWeekly, Config: m.Quota.Windows.Weekly},
	}
	snapshotByWindow := make(map[string]schema.QuotaSnapshot, len(snapshots))
	for _, snapshot := range snapshots {
		if strings.TrimSpace(snapshot.Provider) != strings.TrimSpace(provider) {
			continue
		}
		snapshotByWindow[strings.TrimSpace(snapshot.Window)] = snapshot
	}
	known := 0
	for _, item := range windows {
		if !item.Config.Enabled {
			continue
		}
		snapshot, ok := snapshotByWindow[item.Name]
		if !ok || !snapshot.Reliable {
			result.UnknownWindows = append(result.UnknownWindows, item.Name)
			continue
		}
		known++
		if !result.HasEffectiveRemaining || snapshot.RemainingPercent < result.EffectiveRemaining {
			result.HasEffectiveRemaining = true
			result.EffectiveRemaining = snapshot.RemainingPercent
			result.EffectiveWindow = item.Name
		}
		if snapshot.RemainingPercent <= item.Config.ThresholdPercent && (!result.Blocked || snapshot.RemainingPercent < result.RemainingPercent) {
			result.Blocked = true
			result.Status = schema.QuotaStatusThresholdReached
			result.Window = item.Name
			result.RemainingPercent = snapshot.RemainingPercent
			result.ThresholdPercent = item.Config.ThresholdPercent
			result.Detail = fmt.Sprintf("%s quota threshold reached for provider %s: %d%% remaining <= %d%%", item.Name, provider, snapshot.RemainingPercent, item.Config.ThresholdPercent)
		}
	}
	if result.Blocked {
		return result
	}
	if known > 0 {
		result.Status = schema.QuotaStatusWithin
	}
	return result
}

func MergeSnapshots(existing []schema.QuotaSnapshot, snapshots []schema.QuotaSnapshot) []schema.QuotaSnapshot {
	if len(existing) == 0 {
		return append([]schema.QuotaSnapshot(nil), snapshots...)
	}
	if len(snapshots) == 0 {
		return append([]schema.QuotaSnapshot(nil), existing...)
	}
	index := make(map[string]int, len(existing))
	merged := append([]schema.QuotaSnapshot(nil), existing...)
	for i, snapshot := range merged {
		index[snapshotKey(snapshot.Provider, snapshot.Window)] = i
	}
	for _, snapshot := range snapshots {
		key := snapshotKey(snapshot.Provider, snapshot.Window)
		if i, ok := index[key]; ok {
			merged[i] = snapshot
			continue
		}
		index[key] = len(merged)
		merged = append(merged, snapshot)
	}
	return merged
}

func ApplyMissionRun(missionRun *schema.MissionRun, snapshots []schema.QuotaSnapshot, result Evaluation) {
	if missionRun == nil {
		return
	}
	missionRun.QuotaSnapshots = MergeSnapshots(missionRun.QuotaSnapshots, snapshots)
	missionRun.QuotaStatus = result.Status
	missionRun.QuotaReason = strings.TrimSpace(result.Detail)
	missionRun.QuotaAction = result.Action
	missionRun.QuotaProvider = strings.TrimSpace(result.Provider)
	missionRun.QuotaWindow = strings.TrimSpace(result.Window)
	missionRun.QuotaRemainingPercent = result.RemainingPercent
	missionRun.QuotaThresholdPercent = result.ThresholdPercent
	if !result.Blocked && strings.TrimSpace(result.Detail) == "" && result.Status == schema.QuotaStatusWithin && result.HasEffectiveRemaining {
		missionRun.QuotaReason = fmt.Sprintf("%s quota within threshold for provider %s: %d%% remaining", result.EffectiveWindow, result.Provider, result.EffectiveRemaining)
	}
}

func ClearMissionRun(missionRun *schema.MissionRun) {
	if missionRun == nil {
		return
	}
	missionRun.QuotaSnapshots = nil
	missionRun.QuotaStatus = ""
	missionRun.QuotaReason = ""
	missionRun.QuotaAction = ""
	missionRun.QuotaProvider = ""
	missionRun.QuotaWindow = ""
	missionRun.QuotaRemainingPercent = 0
	missionRun.QuotaThresholdPercent = 0
}

func UnknownSnapshots(m *schema.Mission, provider, fetchedAt string) []schema.QuotaSnapshot {
	if !Enabled(m) || strings.TrimSpace(provider) == "" {
		return nil
	}
	snapshots := make([]schema.QuotaSnapshot, 0, 2)
	if m.Quota.Windows.Session.Enabled {
		snapshots = append(snapshots, schema.QuotaSnapshot{
			Provider:  provider,
			Window:    schema.QuotaWindowSession,
			FetchedAt: fetchedAt,
			Reliable:  false,
		})
	}
	if m.Quota.Windows.Weekly.Enabled {
		snapshots = append(snapshots, schema.QuotaSnapshot{
			Provider:  provider,
			Window:    schema.QuotaWindowWeekly,
			FetchedAt: fetchedAt,
			Reliable:  false,
		})
	}
	return snapshots
}

func snapshotKey(provider, window string) string {
	return strings.TrimSpace(provider) + ":" + strings.TrimSpace(window)
}
