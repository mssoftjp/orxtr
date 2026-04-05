package autoiteration

import (
	"fmt"
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type Event struct {
	Mechanism        string
	SourcePhase      string
	SourcePhaseIndex int
	TargetPhase      string
	TargetPhaseIndex int
	BlockedCode      string
	TriggeredAt      string
}

type BudgetDecision struct {
	Blocked        bool
	Reason         string
	Detail         string
	NextEventCount int
}

type BudgetBlockedError struct {
	Reason string
	Detail string
}

func (e *BudgetBlockedError) Error() string {
	if e == nil {
		return ""
	}
	if detail := strings.TrimSpace(e.Detail); detail != "" {
		return detail
	}
	return strings.TrimSpace(e.Reason)
}

func Initialize(missionRun *schema.MissionRun, mission *schema.Mission) {
	if missionRun == nil || mission == nil {
		return
	}
	state := ensureState(missionRun)
	state.EventLimit = derivedEventLimit(mission)
	if mission.TokenBudgetTotal > 0 {
		state.TokenCeiling = mission.TokenBudgetTotal
	}
}

func RecordEvent(missionRun *schema.MissionRun, event Event) {
	if missionRun == nil {
		return
	}
	mechanism := strings.TrimSpace(event.Mechanism)
	if mechanism == "" {
		return
	}
	state := ensureState(missionRun)
	state.EventCount++
	if ts := strings.TrimSpace(event.TriggeredAt); ts != "" {
		state.LastTriggeredAt = ts
	}
	breakdown := ensureBreakdown(state, event)
	breakdown.Count++
	if ts := strings.TrimSpace(event.TriggeredAt); ts != "" {
		breakdown.LastTriggeredAt = ts
	}
}

func BudgetBeforeEvent(missionRun *schema.MissionRun) BudgetDecision {
	if missionRun == nil || missionRun.AutoIteration == nil {
		return BudgetDecision{}
	}
	state := missionRun.AutoIteration
	nextEventCount := state.EventCount + 1
	if state.EventLimit > 0 && nextEventCount > state.EventLimit {
		return BudgetDecision{
			Blocked:        true,
			Reason:         schema.AutoIterationStopReasonIterationBudgetExhausted,
			Detail:         fmt.Sprintf("auto-iteration event budget exhausted (%d/%d)", state.EventCount, state.EventLimit),
			NextEventCount: nextEventCount,
		}
	}
	if state.TokenCeiling > 0 && state.TokenUsageReliable && state.TotalTokens >= state.TokenCeiling {
		return BudgetDecision{
			Blocked:        true,
			Reason:         schema.AutoIterationStopReasonTokenCeilingExhausted,
			Detail:         fmt.Sprintf("auto-iteration token ceiling exhausted (%d/%d)", state.TotalTokens, state.TokenCeiling),
			NextEventCount: nextEventCount,
		}
	}
	return BudgetDecision{NextEventCount: nextEventCount}
}

func RecordStop(missionRun *schema.MissionRun, reason, detail, at string) {
	if missionRun == nil {
		return
	}
	state := ensureState(missionRun)
	state.LastStopReason = strings.TrimSpace(reason)
	state.LastStopDetail = strings.TrimSpace(detail)
	state.LastStopAt = strings.TrimSpace(at)
}

func TagRun(run *schema.RunRecord, event Event) {
	if run == nil {
		return
	}
	run.AutoIterationMechanism = strings.TrimSpace(event.Mechanism)
	run.AutoIterationSourcePhase = strings.TrimSpace(event.SourcePhase)
	run.AutoIterationSourceIndex = event.SourcePhaseIndex
	run.AutoIterationTargetPhase = strings.TrimSpace(event.TargetPhase)
	run.AutoIterationTargetIndex = event.TargetPhaseIndex
	run.AutoIterationBlockedCode = strings.TrimSpace(event.BlockedCode)
}

func ApplyRunUsage(missionRun *schema.MissionRun, run *schema.RunRecord) {
	if missionRun == nil || run == nil || strings.TrimSpace(run.RunID) == "" {
		return
	}
	event := eventFromRun(run)
	if strings.TrimSpace(event.Mechanism) == "" {
		return
	}
	state := ensureState(missionRun)
	for _, existing := range state.AccountedRuns {
		if existing == run.RunID {
			return
		}
	}
	state.AccountedRuns = append(state.AccountedRuns, run.RunID)
	state.InputTokens += run.InputTokens
	state.OutputTokens += run.OutputTokens
	state.TotalTokens += effectiveTotal(run.InputTokens, run.OutputTokens, run.TotalTokens)
	firstAccountedRun := len(state.AccountedRuns) == 1
	if !run.TokenUsageReliable {
		state.TokenUsageReliable = false
	} else if state.TokenUsageReliable || firstAccountedRun {
		state.TokenUsageReliable = true
	}
	breakdown := ensureBreakdown(state, event)
	firstBreakdownRun := breakdown.TotalTokens == 0 && breakdown.InputTokens == 0 && breakdown.OutputTokens == 0
	breakdown.InputTokens += run.InputTokens
	breakdown.OutputTokens += run.OutputTokens
	breakdown.TotalTokens += effectiveTotal(run.InputTokens, run.OutputTokens, run.TotalTokens)
	if !run.TokenUsageReliable {
		breakdown.TokenUsageReliable = false
	} else if breakdown.TokenUsageReliable || firstBreakdownRun {
		breakdown.TokenUsageReliable = true
	}
}

func ensureState(missionRun *schema.MissionRun) *schema.AutoIterationState {
	if missionRun.AutoIteration == nil {
		missionRun.AutoIteration = &schema.AutoIterationState{}
	}
	return missionRun.AutoIteration
}

func derivedEventLimit(mission *schema.Mission) int {
	if mission == nil {
		return 0
	}
	phaseAllowance := len(mission.Phases) * 3
	if phaseAllowance < 0 {
		phaseAllowance = 0
	}
	return phaseAllowance + mission.MaxAutoContinue
}

func ensureBreakdown(state *schema.AutoIterationState, event Event) *schema.AutoIterationBreakdown {
	for i := range state.Breakdown {
		item := &state.Breakdown[i]
		if item.Mechanism == strings.TrimSpace(event.Mechanism) &&
			item.SourcePhase == strings.TrimSpace(event.SourcePhase) &&
			item.SourcePhaseIndex == event.SourcePhaseIndex &&
			item.TargetPhase == strings.TrimSpace(event.TargetPhase) &&
			item.TargetPhaseIndex == event.TargetPhaseIndex &&
			item.BlockedCode == strings.TrimSpace(event.BlockedCode) {
			return item
		}
	}
	state.Breakdown = append(state.Breakdown, schema.AutoIterationBreakdown{
		Mechanism:        strings.TrimSpace(event.Mechanism),
		SourcePhase:      strings.TrimSpace(event.SourcePhase),
		SourcePhaseIndex: event.SourcePhaseIndex,
		TargetPhase:      strings.TrimSpace(event.TargetPhase),
		TargetPhaseIndex: event.TargetPhaseIndex,
		BlockedCode:      strings.TrimSpace(event.BlockedCode),
		LastTriggeredAt:  strings.TrimSpace(event.TriggeredAt),
	})
	return &state.Breakdown[len(state.Breakdown)-1]
}

func eventFromRun(run *schema.RunRecord) Event {
	if run == nil {
		return Event{}
	}
	return Event{
		Mechanism:        strings.TrimSpace(run.AutoIterationMechanism),
		SourcePhase:      strings.TrimSpace(run.AutoIterationSourcePhase),
		SourcePhaseIndex: run.AutoIterationSourceIndex,
		TargetPhase:      strings.TrimSpace(run.AutoIterationTargetPhase),
		TargetPhaseIndex: run.AutoIterationTargetIndex,
		BlockedCode:      strings.TrimSpace(run.AutoIterationBlockedCode),
	}
}

func effectiveTotal(input, output, total int) int {
	if total > 0 {
		return total
	}
	return input + output
}
