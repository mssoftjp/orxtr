package tokenbudget

import (
	"fmt"
	"math"
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type Usage struct {
	InputTokens  int
	OutputTokens int
	TotalTokens  int
	Reliable     bool
	Source       string
}

func Observe(payload map[string]any, source string) (Usage, bool) {
	for _, candidate := range usageCandidates(payload) {
		if usage, ok := usageFromMap(candidate, source); ok {
			return usage, true
		}
	}
	return Usage{}, false
}

func ApplyRunUsage(run *schema.RunRecord, usage Usage) {
	if run == nil || !usage.Reliable {
		return
	}
	if usage.InputTokens > run.InputTokens {
		run.InputTokens = usage.InputTokens
	}
	if usage.OutputTokens > run.OutputTokens {
		run.OutputTokens = usage.OutputTokens
	}
	if usage.TotalTokens > run.TotalTokens {
		run.TotalTokens = usage.TotalTokens
	}
	if run.TotalTokens <= 0 && (run.InputTokens > 0 || run.OutputTokens > 0) {
		run.TotalTokens = run.InputTokens + run.OutputTokens
	}
	run.TokenUsageReliable = true
	if usage.Source != "" {
		run.TokenUsageSource = usage.Source
	}
}

func UpdateRunBudget(run *schema.RunRecord) {
	if run == nil {
		return
	}
	updateBudgetState(run.TokenBudgetTotal, run.TokenUsageReliable, run.TotalTokens, isRunBudgetPending(run), &run.TokenBudgetRemaining, &run.TokenBudgetStatus, &run.TokenBudgetReason, "run")
}

func ApplyMissionRunUsage(missionRun *schema.MissionRun, run *schema.RunRecord) {
	if missionRun == nil || run == nil || strings.TrimSpace(run.RunID) == "" {
		return
	}
	for _, existing := range missionRun.TokenBudgetAccountedRuns {
		if existing == run.RunID {
			return
		}
	}
	missionRun.TokenBudgetAccountedRuns = append(missionRun.TokenBudgetAccountedRuns, run.RunID)
	missionRun.InputTokens += run.InputTokens
	missionRun.OutputTokens += run.OutputTokens
	missionRun.TotalTokens += effectiveTotal(run.InputTokens, run.OutputTokens, run.TotalTokens)
	missionRun.TokenUsageSource = "accounted_runs"
	applyPhaseRunUsage(missionRun, run)
	if !run.TokenUsageReliable {
		missionRun.TokenUsageReliable = false
		UpdateMissionBudget(missionRun)
		return
	}
	if !missionRun.TokenUsageReliable && len(missionRun.TokenBudgetAccountedRuns) == 1 {
		missionRun.TokenUsageReliable = true
	} else if missionRun.TokenUsageReliable || len(missionRun.TokenBudgetAccountedRuns) == 1 {
		missionRun.TokenUsageReliable = true
	}
	UpdateMissionBudget(missionRun)
}

func UpdateMissionBudget(missionRun *schema.MissionRun) {
	if missionRun == nil {
		return
	}
	updateBudgetState(missionRun.TokenBudgetTotal, missionRun.TokenUsageReliable, missionRun.TotalTokens, len(missionRun.TokenBudgetAccountedRuns) == 0, &missionRun.TokenBudgetRemaining, &missionRun.TokenBudgetStatus, &missionRun.TokenBudgetReason, "mission")
}

func InitializeRunBudget(run *schema.RunRecord) {
	if run == nil {
		return
	}
	UpdateRunBudget(run)
}

func InitializeMissionBudget(missionRun *schema.MissionRun) {
	if missionRun == nil {
		return
	}
	UpdateMissionBudget(missionRun)
}

func InitializePhaseBudget(phase *schema.PhaseStatus) {
	if phase == nil {
		return
	}
	UpdatePhaseBudget(phase)
}

func UpdatePhaseBudget(phase *schema.PhaseStatus) {
	if phase == nil {
		return
	}
	updateBudgetState(phase.TokenBudgetTotal, phase.TokenUsageReliable, phase.TotalTokens, len(phase.TokenBudgetAccountedRuns) == 0, &phase.TokenBudgetRemaining, &phase.TokenBudgetStatus, &phase.TokenBudgetReason, "phase")
}

func BlocksAutomation(status string) bool {
	switch strings.TrimSpace(status) {
	case schema.TokenBudgetStatusExhausted, schema.TokenBudgetStatusUsageUnavailable:
		return true
	default:
		return false
	}
}

func updateBudgetState(limit int, reliable bool, total int, pending bool, remaining *int, status *string, reason *string, scope string) {
	if remaining == nil || status == nil || reason == nil {
		return
	}
	*remaining = 0
	*status = ""
	*reason = ""
	if limit <= 0 {
		return
	}
	if pending {
		*remaining = limit
		*status = schema.TokenBudgetStatusPendingUsage
		*reason = fmt.Sprintf("budget_pending_usage_%s", scope)
		return
	}
	if !reliable {
		*status = schema.TokenBudgetStatusUsageUnavailable
		*reason = fmt.Sprintf("budget_usage_unavailable_%s", scope)
		return
	}
	*remaining = int(math.Max(float64(limit-total), 0))
	if total >= limit {
		*status = schema.TokenBudgetStatusExhausted
		*reason = fmt.Sprintf("budget_exhausted_%s", scope)
		return
	}
	*status = schema.TokenBudgetStatusWithin
}

func effectiveTotal(input, output, total int) int {
	if total > 0 {
		return total
	}
	return input + output
}

func usageCandidates(payload map[string]any) []map[string]any {
	if payload == nil {
		return nil
	}
	return []map[string]any{
		nestedMap(payload, "usage"),
		nestedMap(payload, "response", "usage"),
		nestedMap(payload, "item", "usage"),
		nestedMap(payload, "result", "usage"),
		nestedMap(payload, "message", "usage"),
		payload,
	}
}

func usageFromMap(payload map[string]any, source string) (Usage, bool) {
	if payload == nil {
		return Usage{}, false
	}
	input := mapInt(payload, "input_tokens", "inputTokens", "prompt_tokens", "promptTokens")
	output := mapInt(payload, "output_tokens", "outputTokens", "completion_tokens", "completionTokens")
	total := mapInt(payload, "total_tokens", "totalTokens")
	if total <= 0 && (input > 0 || output > 0) {
		total = input + output
	}
	if input <= 0 && output <= 0 && total <= 0 {
		return Usage{}, false
	}
	return Usage{
		InputTokens:  input,
		OutputTokens: output,
		TotalTokens:  total,
		Reliable:     true,
		Source:       strings.TrimSpace(source),
	}, true
}

func applyPhaseRunUsage(missionRun *schema.MissionRun, run *schema.RunRecord) {
	if missionRun == nil || run == nil || run.PhaseIndex < 0 || run.PhaseIndex >= len(missionRun.Phases) {
		return
	}
	phase := &missionRun.Phases[run.PhaseIndex]
	for _, existing := range phase.TokenBudgetAccountedRuns {
		if existing == run.RunID {
			return
		}
	}
	phase.TokenBudgetAccountedRuns = append(phase.TokenBudgetAccountedRuns, run.RunID)
	phase.InputTokens += run.InputTokens
	phase.OutputTokens += run.OutputTokens
	phase.TotalTokens += effectiveTotal(run.InputTokens, run.OutputTokens, run.TotalTokens)
	phase.TokenUsageSource = "accounted_runs"
	if !run.TokenUsageReliable {
		phase.TokenUsageReliable = false
		UpdatePhaseBudget(phase)
		return
	}
	if !phase.TokenUsageReliable && len(phase.TokenBudgetAccountedRuns) == 1 {
		phase.TokenUsageReliable = true
	} else if phase.TokenUsageReliable || len(phase.TokenBudgetAccountedRuns) == 1 {
		phase.TokenUsageReliable = true
	}
	UpdatePhaseBudget(phase)
}

func mapInt(m map[string]any, keys ...string) int {
	for _, key := range keys {
		if value, ok := m[key]; ok {
			if number, ok := asInt(value); ok && number > 0 {
				return number
			}
		}
	}
	return 0
}

func nestedMap(m map[string]any, keys ...string) map[string]any {
	current := m
	for _, key := range keys {
		if current == nil {
			return nil
		}
		value, ok := current[key]
		if !ok {
			return nil
		}
		next, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		current = next
	}
	return current
}

func isRunBudgetPending(run *schema.RunRecord) bool {
	if run == nil || run.TokenBudgetTotal <= 0 || run.TokenUsageReliable || run.TotalTokens > 0 {
		return false
	}
	switch strings.TrimSpace(run.RuntimeState) {
	case schema.RuntimeCompleted, schema.RuntimeFailed, schema.RuntimeInterrupted:
		return false
	default:
		return true
	}
}

func asInt(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		return int(typed), true
	case float32:
		return int(typed), true
	}
	return 0, false
}
