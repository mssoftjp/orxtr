package orxtr

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/mssoftjp/orxtr/internal/mission"
)

type missionVerificationView struct {
	RawStatus        string                             `json:"raw_status,omitempty"`
	EffectiveStatus  string                             `json:"effective_status,omitempty"`
	EffectiveSummary string                             `json:"effective_summary,omitempty"`
	LatestResponse   string                             `json:"latest_response,omitempty"`
	Triage           []missionVerificationTriageSummary `json:"triage,omitempty"`
}

type missionVerificationTriageSummary struct {
	Name              string  `json:"name"`
	FailureType       string  `json:"failure_type,omitempty"`
	RecommendedAction string  `json:"recommended_action,omitempty"`
	Diagnosis         string  `json:"diagnosis,omitempty"`
	Confidence        float64 `json:"confidence,omitempty"`
}

func missionVerificationViewForMissionRun(ctx context.Context, store *Store, missionRun *MissionRun) *missionVerificationView {
	if missionRun == nil || len(missionRun.VerificationResults) == 0 {
		return nil
	}
	var decisions []SupervisoryDecision
	if store != nil {
		if run := missionVerificationRun(ctx, store, missionRun); run != nil {
			decisions = missionVerificationDecisions(ctx, store, run)
		}
	}
	return buildMissionVerificationView(missionRun.VerificationSummary, missionRun.VerificationResults, decisions)
}

func missionVerificationViewForPhase(ctx context.Context, store *Store, phase PhaseStatus) *missionVerificationView {
	if len(phase.VerificationResults) == 0 && strings.TrimSpace(phase.VerificationStatus) == "" && strings.TrimSpace(phase.VerificationSummary) == "" {
		return nil
	}
	var decisions []SupervisoryDecision
	if store != nil && strings.TrimSpace(phase.RunID) != "" {
		if run, err := store.GetRun(ctx, phase.RunID); err == nil && run != nil {
			decisions = missionVerificationDecisions(ctx, store, run)
		}
	}
	view := buildMissionVerificationView(phase.VerificationSummary, phase.VerificationResults, decisions)
	if view == nil && strings.TrimSpace(phase.VerificationStatus) != "" {
		view = &missionVerificationView{}
	}
	if view != nil && strings.TrimSpace(phase.VerificationStatus) != "" {
		view.EffectiveStatus = strings.TrimSpace(phase.VerificationStatus)
		if view.RawStatus == "" {
			view.RawStatus = view.EffectiveStatus
		}
		if strings.TrimSpace(phase.VerificationReason) != "" {
			view.EffectiveSummary = strings.TrimSpace(phase.VerificationReason)
		}
	}
	return view
}

func buildMissionVerificationView(summary string, results []VerificationGateResult, decisions []SupervisoryDecision) *missionVerificationView {
	if len(results) == 0 && len(decisions) == 0 {
		return nil
	}
	rawStatus := missionVerificationStatus(results)
	view := &missionVerificationView{
		RawStatus:       rawStatus,
		EffectiveStatus: rawStatus,
	}
	latest := latestDecisionWithPolicy(decisions, "verification_gates")
	if triage := latestDecisionWithPolicy(decisions, "evaluator.gate_triage"); triage != nil {
		view.Triage = parseMissionVerificationTriage(triage.Assessment)
	}
	if latest == nil {
		return view
	}
	view.LatestResponse = strings.TrimSpace(latest.Response)
	switch {
	case latest.Response == "all_gates_passed":
		view.EffectiveStatus = "passed"
		view.EffectiveSummary = "all verification gates passed"
	case latest.Response == "gate_preconditions_unmet":
		if view.RawStatus == "partial" || view.RawStatus == "passed" {
			view.EffectiveStatus = "partial"
			view.EffectiveSummary = verificationPreconditionSummary(latest.Justification, "verification completed with environment-gated checks still skipped")
		} else {
			view.EffectiveStatus = "skipped"
			view.EffectiveSummary = verificationPreconditionSummary(latest.Justification, "verification gates were skipped because preconditions were not met")
		}
	case latest.Response == "gate_failures_ignored":
		view.EffectiveStatus = "ignored_failures"
		if len(view.Triage) > 0 {
			view.EffectiveSummary = "failed gates were accepted after gate triage"
		} else {
			view.EffectiveSummary = "failed gates were accepted by gate policy"
		}
	case latest.Response == "gate_retry":
		view.EffectiveStatus = "retry_scheduled"
		if len(view.Triage) > 0 {
			view.EffectiveSummary = "verification retry was scheduled after gate triage"
		} else {
			view.EffectiveSummary = "verification retry was scheduled"
		}
	case latest.Response == "gate_escalation":
		view.EffectiveStatus = "escalated"
		if len(view.Triage) > 0 {
			view.EffectiveSummary = "verification requires human attention after gate triage"
		} else {
			view.EffectiveSummary = "verification requires human attention"
		}
	case strings.HasPrefix(latest.Response, "verification_"):
		view.EffectiveStatus = "blocked"
		view.EffectiveSummary = pickActionReason(latest.Justification, "verification remains blocked")
	default:
		view.EffectiveStatus = strings.TrimSpace(latest.Response)
		view.EffectiveSummary = pickActionReason(latest.Justification, strings.TrimSpace(latest.Response))
	}
	return view
}

func verificationPreconditionSummary(reason string, fallback string) string {
	reason = strings.TrimSpace(reason)
	fallback = strings.TrimSpace(fallback)
	if reason == "" {
		return fallback
	}
	inline := strings.Join(strings.Fields(strings.ReplaceAll(reason, "\n", " ")), " ")
	if inline == "" {
		return fallback
	}
	return fallback + ": " + inline
}

func missionVerificationRun(ctx context.Context, store *Store, missionRun *MissionRun) *RunRecord {
	if store == nil || missionRun == nil {
		return nil
	}
	runID := ""
	for i := len(missionRun.Phases) - 1; i >= 0; i-- {
		if id := strings.TrimSpace(missionRun.Phases[i].RunID); id != "" {
			runID = id
			break
		}
	}
	if runID == "" {
		return nil
	}
	run, err := store.GetRun(ctx, runID)
	if err != nil {
		return nil
	}
	return run
}

func missionVerificationDecisions(ctx context.Context, store *Store, run *RunRecord) []SupervisoryDecision {
	if store == nil || run == nil {
		return nil
	}
	lineage, err := decisionLineage(ctx, store, run)
	if err != nil || len(lineage) == 0 {
		lineage = []*RunRecord{run}
	}
	var all []SupervisoryDecision
	for _, chainRun := range lineage {
		decisions, err := mission.ReadDecisions(store.PathsForRun(chainRun).DecisionsJSONL)
		if err != nil {
			continue
		}
		all = append(all, decisions...)
	}
	if len(all) == 0 {
		return nil
	}
	return all
}

func parseMissionVerificationTriage(raw json.RawMessage) []missionVerificationTriageSummary {
	if len(raw) == 0 {
		return nil
	}
	var payload struct {
		Gates []missionVerificationTriageSummary `json:"gates"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	triage := make([]missionVerificationTriageSummary, 0, len(payload.Gates))
	for _, gate := range payload.Gates {
		name := strings.TrimSpace(gate.Name)
		if name == "" {
			continue
		}
		gate.Name = name
		gate.FailureType = strings.TrimSpace(gate.FailureType)
		gate.RecommendedAction = strings.TrimSpace(gate.RecommendedAction)
		gate.Diagnosis = strings.TrimSpace(gate.Diagnosis)
		triage = append(triage, gate)
	}
	if len(triage) == 0 {
		return nil
	}
	return triage
}
