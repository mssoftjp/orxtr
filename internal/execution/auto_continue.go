package execution

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
	providercore "github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

// DefaultAutoContinueLimit is the default maximum number of automatic
// continuation attempts when no explicit limit is given.
const DefaultAutoContinueLimit = 3

type resolvedQuestion struct {
	Question        string
	SuggestedAnswer string
	Reason          string
	PolicyRef       string
	Source          string
}

const (
	continuationPromptProfileFull  = "full"
	continuationPromptProfileDelta = "delta"
)

type continuationPromptResult struct {
	Text                string
	Profile             string
	MissionSectionBytes int
}

// ResolveAskAutoContinue resolves auto-continue settings for a new run.
func ResolveAskAutoContinue(requested *bool, limit int) (bool, int, error) {
	return ResolveAskAutoContinueWithDefault(requested, limit, DefaultAutoContinueLimit)
}

// ResolveAskAutoContinueWithDefault resolves auto-continue settings for a new
// run while allowing callers to provide a non-CLI default limit.
func ResolveAskAutoContinueWithDefault(requested *bool, limit int, defaultLimit int) (bool, int, error) {
	if limit < 0 {
		return false, 0, errs.Wrap(errs.CodeConfigInvalid, "max-auto-continue must be >= 0", nil)
	}
	if defaultLimit <= 0 {
		defaultLimit = DefaultAutoContinueLimit
	}
	enabled := false
	if requested != nil {
		enabled = *requested
	} else if limit > 0 {
		enabled = true
	}
	if !enabled {
		return false, 0, nil
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	return true, limit, nil
}

// ResolveContinueAutoContinue resolves auto-continue for a continuation run,
// inheriting from the target run when applicable.
func ResolveContinueAutoContinue(target *schema.RunRecord, requested *bool, limit int) (bool, int, error) {
	if limit < 0 {
		return false, 0, errs.Wrap(errs.CodeConfigInvalid, "max-auto-continue must be >= 0", nil)
	}
	enabled := limit > 0
	if target != nil && target.AutoContinue {
		enabled = true
	}
	if requested != nil {
		enabled = *requested
	}
	if !enabled {
		return false, 0, nil
	}
	switch {
	case limit > 0:
		return true, limit, nil
	case target != nil && target.AutoContinueLimit > 0:
		return true, target.AutoContinueLimit, nil
	default:
		return true, DefaultAutoContinueLimit, nil
	}
}

// ShouldAutoContinue determines whether a completed run should be
// automatically continued. Returns the decision and a reason string.
func ShouldAutoContinue(run *schema.RunRecord) (bool, string) {
	switch {
	case run == nil:
		return false, "missing_run"
	case !run.AutoContinue:
		return false, "disabled"
	case !live.IsTerminal(run.RuntimeState):
		return false, "not_terminal"
	case run.RuntimeState == schema.RuntimeFailed:
		return false, "runtime_state_" + run.RuntimeState
	case run.RuntimeState == schema.RuntimeInterrupted && run.TaskState != schema.TaskRetryable:
		return false, "runtime_state_" + run.RuntimeState
	case run.RuntimeState != schema.RuntimeCompleted && run.RuntimeState != schema.RuntimeInterrupted:
		return false, "runtime_state_" + run.RuntimeState
	case run.TaskState != schema.TaskNeedsInput && run.TaskState != schema.TaskRetryable && run.TaskState != schema.TaskPartial:
		return false, "task_state_" + run.TaskState
	default:
		return CanScheduleAutomaticContinuation(run)
	}
}

// CanScheduleAutomaticContinuation checks the shared safety contract for
// orchestrator-driven retries/continuations that reuse a provider session.
func CanScheduleAutomaticContinuation(run *schema.RunRecord) (bool, string) {
	switch {
	case run == nil:
		return false, "missing_run"
	case !run.AutoContinue:
		return false, "disabled"
	case run.ContinuedByRunID != "":
		return false, "already_scheduled"
	case run.ProviderSessionID == "":
		return false, "missing_session_id"
	case run.AutoContinueLimit > 0 && run.AutoContinueAttempt >= run.AutoContinueLimit:
		return false, "limit_reached"
	case strings.TrimSpace(run.TokenBudgetReason) != "" && run.TokenBudgetStatus == schema.TokenBudgetStatusExhausted:
		return false, run.TokenBudgetReason
	case strings.TrimSpace(run.TokenBudgetReason) != "" && run.TokenBudgetStatus == schema.TokenBudgetStatusUsageUnavailable:
		return false, run.TokenBudgetReason
	default:
		return true, ""
	}
}

// ShouldAutoContinueWithMission extends ShouldAutoContinue with mission-aware
// escalation classification. If the agent's output matches an escalation
// trigger, the auto-continue is blocked.
func ShouldAutoContinueWithMission(run *schema.RunRecord, m *schema.Mission) (bool, string) {
	ok, reason := ShouldAutoContinue(run)
	if !ok {
		return false, reason
	}
	if m == nil || run.Result == nil {
		return true, ""
	}
	result, trigger := mission.ClassifyQuestions(m, run.Result.Questions, run.Result.SummaryMD)
	if result == mission.ClassifyEscalate {
		return false, "escalation_trigger:" + trigger
	}
	return true, ""
}

// AutoContinuePrompt builds a synthetic prompt for an automatic continuation.
func AutoContinuePrompt(run *schema.RunRecord) string {
	return autoContinuePromptResult(run, nil, nil).Text
}

// AutoContinuePromptWithMission builds a mission-aware continuation prompt.
func AutoContinuePromptWithMission(run *schema.RunRecord, m *schema.Mission) string {
	return autoContinuePromptResult(run, m, nil).Text
}

func autoContinuePromptWithMission(run *schema.RunRecord, m *schema.Mission) string {
	return autoContinuePromptResult(run, m, nil).Text
}

func autoContinuePromptWithMissionResolved(run *schema.RunRecord, m *schema.Mission, resolved []resolvedQuestion) string {
	return autoContinuePromptResult(run, m, resolved).Text
}

func autoContinuePromptResult(run *schema.RunRecord, m *schema.Mission, resolved []resolvedQuestion) continuationPromptResult {
	profile := chooseContinuationPromptProfile(run, m)
	if profile == continuationPromptProfileDelta {
		return buildDeltaContinuationPrompt(run, m, resolved)
	}
	return buildFullContinuationPrompt(run, m, resolved)
}

func buildFullContinuationPrompt(run *schema.RunRecord, m *schema.Mission, resolved []resolvedQuestion) continuationPromptResult {
	var b strings.Builder
	b.WriteString("Continue the existing orxtr-managed thread.\n\n")
	recoveryClass := continuationRecoveryClass(run)
	result := continuationPromptResult{Profile: continuationPromptProfileFull}

	if section := mission.PromptSection(m); section != "" {
		b.WriteString(section)
		b.WriteString("\n")
		result.MissionSectionBytes = len(section) + 1
	}
	if section := originalRequestSection(run); section != "" {
		b.WriteString(section)
		b.WriteString("\n")
	}
	if section := currentPhaseContinuationSection(run, m); section != "" {
		b.WriteString(section)
		b.WriteString("\n")
	}

	b.WriteString(fmt.Sprintf("Previous run id: %s\n", run.RunID))
	b.WriteString(fmt.Sprintf("Previous state: %s / %s\n", run.RuntimeState, run.TaskState))
	if section := recoveryContextSection(run, recoveryClass); section != "" {
		b.WriteString("\n")
		b.WriteString(section)
		b.WriteByte('\n')
	}
	warnings, driftCorrection := splitContinuationWarnings(run)
	resolvedSet := make(map[string]resolvedQuestion, len(resolved))
	for _, item := range resolved {
		trimmed := strings.TrimSpace(item.Question)
		if trimmed == "" {
			continue
		}
		item.Question = trimmed
		item.SuggestedAnswer = strings.TrimSpace(item.SuggestedAnswer)
		item.Reason = strings.TrimSpace(item.Reason)
		resolvedSet[trimmed] = item
	}
	if run.Result != nil {
		b.WriteString("\nPrevious summary:\n")
		b.WriteString(strings.TrimSpace(run.Result.SummaryMD))
		b.WriteString("\n")
		b.WriteString("\nPrevious next_action:\n")
		b.WriteString(strings.TrimSpace(run.Result.NextAction))
		b.WriteString("\n")
		if len(resolved) > 0 {
			b.WriteString("\n## Auto-Resolved Questions\n")
			b.WriteString("The following questions from the previous run have been resolved by orxtr:\n")
			for _, item := range resolved {
				if strings.TrimSpace(item.Question) == "" || strings.TrimSpace(item.SuggestedAnswer) == "" {
					continue
				}
				b.WriteString("\nQ: ")
				b.WriteString(strings.TrimSpace(item.Question))
				b.WriteString("\nA: ")
				b.WriteString(strings.TrimSpace(item.SuggestedAnswer))
				if strings.TrimSpace(item.Reason) != "" {
					b.WriteString("\nBasis: ")
					b.WriteString(strings.TrimSpace(item.Reason))
				}
				if strings.TrimSpace(item.PolicyRef) != "" {
					b.WriteString("\nPolicy: ")
					b.WriteString(strings.TrimSpace(item.PolicyRef))
				}
				b.WriteByte('\n')
			}
			b.WriteString("\nUse these answers unless you can clearly explain why they are insufficient.\n")
		}
		unresolvedQuestions := make([]string, 0, len(run.Result.Questions))
		for _, question := range run.Result.Questions {
			trimmed := strings.TrimSpace(question)
			if trimmed == "" {
				continue
			}
			if _, ok := resolvedSet[trimmed]; ok {
				continue
			}
			unresolvedQuestions = append(unresolvedQuestions, trimmed)
		}
		if len(unresolvedQuestions) > 0 {
			b.WriteString("\nOutstanding questions from the previous run:\n")
			for _, question := range unresolvedQuestions {
				b.WriteString("- ")
				b.WriteString(strings.TrimSpace(question))
				b.WriteByte('\n')
			}
		}
	}
	if driftCorrection != nil {
		b.WriteString("\n## Drift Correction\n")
		if driftCorrection.DriftScore > 0 || driftCorrection.Classification != "" {
			b.WriteString("\n")
			if driftCorrection.Classification != "" {
				b.WriteString("Classification: ")
				b.WriteString(strings.TrimSpace(driftCorrection.Classification))
				if driftCorrection.DriftScore > 0 {
					b.WriteString(fmt.Sprintf(" (%d/5)", driftCorrection.DriftScore))
				}
				b.WriteByte('\n')
			} else if driftCorrection.DriftScore > 0 {
				b.WriteString(fmt.Sprintf("Score: %d/5\n", driftCorrection.DriftScore))
			}
		}
		if explanation := strings.TrimSpace(driftCorrection.Explanation); explanation != "" {
			b.WriteString("\nExplanation:\n")
			b.WriteString(explanation)
			b.WriteByte('\n')
		}
		if len(driftCorrection.Concerns) > 0 {
			b.WriteString("\nConcerns:\n")
			for _, concern := range driftCorrection.Concerns {
				b.WriteString("- ")
				b.WriteString(strings.TrimSpace(concern))
				b.WriteByte('\n')
			}
		}
		if action := strings.TrimSpace(driftCorrection.RecommendedAction); action != "" {
			b.WriteString("\nRecommended action:\n")
			b.WriteString(action)
			b.WriteByte('\n')
		}
		if suggestion := strings.TrimSpace(driftCorrection.Suggestion); suggestion != "" {
			b.WriteString("\nSuggested correction:\n")
			b.WriteString(suggestion)
			b.WriteByte('\n')
		}
	}
	if len(warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, warning := range warnings {
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(warning))
			b.WriteByte('\n')
		}
	}
	if run.ErrorMessage != "" {
		b.WriteString("\nPrevious error:\n")
		b.WriteString(strings.TrimSpace(run.ErrorMessage))
		b.WriteByte('\n')
	}
	if needsCompletenessReview(run) {
		appendCompletenessReviewSection(&b, run, m)
	}
	if needsWorkspaceResultRecovery(run) {
		b.WriteString("\nResult recovery:\n")
		b.WriteString("The previous run appears complete but failed to persist structured output.\n")
		b.WriteString("If the work is already done, write a JSON completion record for this run only to:\n")
		b.WriteString(workspaceResultPath(run))
		b.WriteByte('\n')
		b.WriteString("Create parent directories if needed. Do not reuse another run's recovery file.\n")
		phase := currentPhaseDef(run, m)
		if phase != nil && strings.TrimSpace(phase.Mode) == schema.ModeInspect && len(currentPhaseOutputs(run, m)) > 0 {
			b.WriteString("Use these fields: task_state, summary_md, next_action, questions, warnings, artifacts, artifact_verdicts.\n")
			b.WriteString("Restore each declared inspect output in `artifacts`.\n")
			b.WriteString("Return `artifact_verdicts` for each declared output using `sufficient|insufficient|blocked`.\n")
			if strings.TrimSpace(phase.OnInsufficient) != "" {
				b.WriteString("Because this inspect phase routes on insufficiency, `artifact_verdicts` are required for every declared output.\n")
				b.WriteString("If the recovered audit reports any substantive item as partially_done or not_done, mark the relevant output verdict insufficient unless that work is explicitly deferred to a later phase.\n")
			}
		} else {
			b.WriteString("Use exactly these fields: task_state, summary_md, next_action, questions, warnings.\n")
		}
		b.WriteString("Do not use `summary`; use `summary_md`.\n")
		b.WriteString("orxtr will rerun deterministic verification gates after you return task_state=done.\n")
		b.WriteString("Do not rerun the mission gate command just to recover structured output; inspect the files, fix missing work if needed, and then finish.\n")
	}
	if guidance := continuationGuidance(recoveryClass, len(resolvedSet) > 0); guidance != "" {
		b.WriteString("\n")
		b.WriteString(guidance)
		b.WriteByte('\n')
	}
	result.Text = b.String()
	return result
}

func buildDeltaContinuationPrompt(run *schema.RunRecord, m *schema.Mission, resolved []resolvedQuestion) continuationPromptResult {
	var b strings.Builder
	b.WriteString("Continue the existing orxtr-managed thread.\n\n")
	recoveryClass := continuationRecoveryClass(run)

	if section := currentPhaseContinuationSection(run, m); section != "" {
		b.WriteString(section)
		b.WriteString("\n\n")
	}

	b.WriteString("## Continuation Delta\n\n")
	b.WriteString(fmt.Sprintf("Previous run id: %s\n", run.RunID))
	b.WriteString(fmt.Sprintf("Previous state: %s / %s\n", run.RuntimeState, run.TaskState))
	if section := recoveryContextSection(run, recoveryClass); section != "" {
		b.WriteString("\n")
		b.WriteString(section)
		b.WriteByte('\n')
	}

	warnings, driftCorrection := splitContinuationWarnings(run)
	resolvedSet := make(map[string]resolvedQuestion, len(resolved))
	for _, item := range resolved {
		trimmed := strings.TrimSpace(item.Question)
		if trimmed == "" {
			continue
		}
		item.Question = trimmed
		item.SuggestedAnswer = strings.TrimSpace(item.SuggestedAnswer)
		item.Reason = strings.TrimSpace(item.Reason)
		resolvedSet[trimmed] = item
	}
	if len(resolved) > 0 {
		b.WriteString("\n## Auto-Resolved Questions\n")
		for _, item := range resolved {
			if strings.TrimSpace(item.Question) == "" || strings.TrimSpace(item.SuggestedAnswer) == "" {
				continue
			}
			b.WriteString("\nQ: ")
			b.WriteString(strings.TrimSpace(item.Question))
			b.WriteString("\nA: ")
			b.WriteString(strings.TrimSpace(item.SuggestedAnswer))
			if strings.TrimSpace(item.Reason) != "" {
				b.WriteString("\nBasis: ")
				b.WriteString(strings.TrimSpace(item.Reason))
			}
			if strings.TrimSpace(item.PolicyRef) != "" {
				b.WriteString("\nPolicy: ")
				b.WriteString(strings.TrimSpace(item.PolicyRef))
			}
			b.WriteByte('\n')
		}
	}
	if run.Result != nil {
		unresolvedQuestions := make([]string, 0, len(run.Result.Questions))
		for _, question := range run.Result.Questions {
			trimmed := strings.TrimSpace(question)
			if trimmed == "" {
				continue
			}
			if _, ok := resolvedSet[trimmed]; ok {
				continue
			}
			unresolvedQuestions = append(unresolvedQuestions, trimmed)
		}
		if len(unresolvedQuestions) > 0 {
			b.WriteString("\nOutstanding questions from the previous run:\n")
			for _, question := range unresolvedQuestions {
				b.WriteString("- ")
				b.WriteString(question)
				b.WriteByte('\n')
			}
		}
	}
	if driftCorrection != nil {
		b.WriteString("\n## Drift Correction\n")
		if driftCorrection.DriftScore > 0 || driftCorrection.Classification != "" {
			b.WriteString("\n")
			if driftCorrection.Classification != "" {
				b.WriteString("Classification: ")
				b.WriteString(strings.TrimSpace(driftCorrection.Classification))
				if driftCorrection.DriftScore > 0 {
					b.WriteString(fmt.Sprintf(" (%d/5)", driftCorrection.DriftScore))
				}
				b.WriteByte('\n')
			} else if driftCorrection.DriftScore > 0 {
				b.WriteString(fmt.Sprintf("Score: %d/5\n", driftCorrection.DriftScore))
			}
		}
		if explanation := strings.TrimSpace(driftCorrection.Explanation); explanation != "" {
			b.WriteString("\nExplanation:\n")
			b.WriteString(explanation)
			b.WriteByte('\n')
		}
		if len(driftCorrection.Concerns) > 0 {
			b.WriteString("\nConcerns:\n")
			for _, concern := range driftCorrection.Concerns {
				b.WriteString("- ")
				b.WriteString(strings.TrimSpace(concern))
				b.WriteByte('\n')
			}
		}
		if action := strings.TrimSpace(driftCorrection.RecommendedAction); action != "" {
			b.WriteString("\nRecommended action:\n")
			b.WriteString(action)
			b.WriteByte('\n')
		}
		if suggestion := strings.TrimSpace(driftCorrection.Suggestion); suggestion != "" {
			b.WriteString("\nSuggested correction:\n")
			b.WriteString(suggestion)
			b.WriteByte('\n')
		}
	}
	if len(warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, warning := range warnings {
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(warning))
			b.WriteByte('\n')
		}
	}
	if run.ErrorMessage != "" {
		b.WriteString("\nPrevious error:\n")
		b.WriteString(strings.TrimSpace(run.ErrorMessage))
		b.WriteByte('\n')
	}
	if needsCompletenessReview(run) {
		appendCompletenessReviewSection(&b, run, m)
	}
	if guidance := continuationGuidance(recoveryClass, len(resolvedSet) > 0); guidance != "" {
		b.WriteString("\n")
		b.WriteString(guidance)
		b.WriteByte('\n')
	}
	return continuationPromptResult{
		Text:    b.String(),
		Profile: continuationPromptProfileDelta,
	}
}

func OriginalPrompt(run *schema.RunRecord) string {
	if run == nil {
		return ""
	}
	return strings.TrimSpace(run.OriginalPrompt)
}

func originalRequestSection(run *schema.RunRecord) string {
	original := OriginalPrompt(run)
	if original == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Original Request\n\n")
	b.WriteString(original)
	b.WriteByte('\n')
	return strings.TrimRight(b.String(), "\n")
}

func ManualContinuePrompt(target *schema.RunRecord, instruction string) string {
	instruction = strings.TrimSpace(instruction)
	original := OriginalPrompt(target)
	if original == "" {
		return instruction
	}
	var b strings.Builder
	b.WriteString("Continue the existing orxtr-managed thread.\n\n")
	b.WriteString("## Original Request\n\n")
	b.WriteString(original)
	b.WriteString("\n\n## New User Instruction\n\n")
	b.WriteString(instruction)
	b.WriteByte('\n')
	return b.String()
}

func recoveryContextSection(run *schema.RunRecord, recoveryClass string) string {
	if run == nil || strings.TrimSpace(recoveryClass) == "" {
		return ""
	}
	var summary string
	switch recoveryClass {
	case "routine_input":
		summary = "The previous run paused for routine input. Reuse prior progress and answer only what is necessary to keep execution moving."
	case "partial_output":
		summary = "The previous run produced partial work. Treat existing files as incomplete until you verify the required outputs and finish the missing work."
	case "stall_continue":
		summary = "The previous run was interrupted after a stall assessment. Reuse the existing provider thread context, preserve valid progress, and continue from the last confirmed point."
	case "stall_restart":
		summary = "The previous run was interrupted after a stall assessment and should restart without relying on the old provider thread. Reuse validated workspace progress, but rebuild the provider context from this prompt."
	case "transient_provider_failure":
		summary = "The previous run appears to have failed for a transient execution reason. Resume from the last confirmed progress point instead of restarting the task."
	case "verification_retry":
		summary = "The previous run completed the task work, but orxtr scheduled a retry to address verification failures."
	case "drift_correction":
		summary = "The previous run drifted away from the intended scope. Realign with the original request, mission, and current phase before continuing."
	case "result_recovery":
		summary = "The previous run appears to have finished the work but failed to persist structured output for orxtr."
	case "retryable_failure":
		summary = "The previous run ended in a retryable failure. Preserve valid progress, diagnose the failure, and continue from the last good state."
	case "interrupted_missing_result":
		summary = "The previous run was interrupted before it wrote a valid structured result. Preserve any valid workspace progress, verify actual completion, and finish with a clean structured result."
	default:
		summary = "Continue the existing orxtr-managed thread from the last confirmed progress point."
	}

	var b strings.Builder
	b.WriteString("## Recovery Context\n\n")
	b.WriteString("Class: ")
	b.WriteString(strings.TrimSpace(recoveryClass))
	b.WriteByte('\n')
	b.WriteString(summary)
	b.WriteByte('\n')
	if code := strings.TrimSpace(run.ErrorCode); code != "" {
		b.WriteString("- error_code: ")
		b.WriteString(code)
		b.WriteByte('\n')
	}
	if msg := strings.TrimSpace(run.ErrorMessage); msg != "" {
		b.WriteString("- error_message: ")
		b.WriteString(msg)
		b.WriteByte('\n')
	}
	if run.Result != nil && len(run.Result.Questions) > 0 {
		b.WriteString(fmt.Sprintf("- outstanding_questions: %d\n", len(run.Result.Questions)))
	}
	if len(observedPaths(run)) > 0 {
		b.WriteString(fmt.Sprintf("- observed_changed_paths: %d\n", len(observedPaths(run))))
	}
	return strings.TrimRight(b.String(), "\n")
}

func continuationRecoveryClass(run *schema.RunRecord) string {
	if run == nil {
		return ""
	}
	if strings.TrimSpace(run.RecoveryClass) != "" {
		return strings.TrimSpace(run.RecoveryClass)
	}
	switch {
	case needsWorkspaceResultRecovery(run):
		return "result_recovery"
	case hasDriftCorrection(run):
		return "drift_correction"
	case run.RuntimeState == schema.RuntimeInterrupted && run.TaskState == schema.TaskRetryable && strings.TrimSpace(run.ErrorCode) == errs.CodeResultInvalid && strings.Contains(strings.ToLower(strings.TrimSpace(run.ErrorMessage)), "result.json") && strings.Contains(strings.ToLower(strings.TrimSpace(run.ErrorMessage)), "missing"):
		return "interrupted_missing_result"
	case run.TaskState == schema.TaskNeedsInput:
		return "routine_input"
	case run.TaskState == schema.TaskPartial:
		return "partial_output"
	case run.TaskState == schema.TaskBlocked:
		return "blocked_review"
	case isTransientRetryableFailure(run):
		return "transient_provider_failure"
	case run.TaskState == schema.TaskRetryable:
		return "retryable_failure"
	default:
		return "resume"
	}
}

func chooseContinuationPromptProfile(run *schema.RunRecord, m *schema.Mission) string {
	if run == nil {
		return continuationPromptProfileFull
	}
	if strings.TrimSpace(run.ProviderSessionID) == "" {
		return continuationPromptProfileFull
	}
	if currentPhaseDef(run, m) == nil {
		return continuationPromptProfileFull
	}
	if strings.TrimSpace(run.ContinuationPromptProfile) == continuationPromptProfileDelta && strings.TrimSpace(run.ContinueOfRunID) != "" {
		return continuationPromptProfileFull
	}
	switch continuationRecoveryClass(run) {
	case "routine_input", "partial_output", "stall_continue", "retryable_failure", "transient_provider_failure", "drift_correction", "interrupted_missing_result":
		return continuationPromptProfileDelta
	default:
		return continuationPromptProfileFull
	}
}

func continuationSessionID(run *schema.RunRecord) string {
	if run == nil {
		return ""
	}
	switch continuationRecoveryClass(run) {
	case "stall_restart":
		return ""
	default:
		return strings.TrimSpace(run.ProviderSessionID)
	}
}

func continuationGuidance(recoveryClass string, hasResolvedAnswers bool) string {
	switch {
	case recoveryClass == "":
		return ""
	case recoveryClass == "result_recovery":
		return "Recovery mode: structured output recovery. Inspect the completed work, persist the missing structured result for this run, and only make code changes if the prior run actually left work incomplete."
	case recoveryClass == "routine_input" && hasResolvedAnswers:
		return "Recovery mode: routine input continuation. The previous run paused for routine input. Use the auto-resolved answers above together with the mission context, then keep going in the same thread. Only stop again if a real human decision is still required."
	case recoveryClass == "routine_input":
		return "Recovery mode: routine input continuation. The previous run paused for routine input. Use the mission, prior context, and the outstanding questions above to answer implicitly and keep going in the same thread. Only stop again if a real human decision is still required."
	case recoveryClass == "partial_output":
		return "Recovery mode: partial-output completion. Treat the existing files as partial progress, complete the missing work, run any remaining verification, and only then return task_state=done."
	case recoveryClass == "stall_continue":
		return "Recovery mode: stalled-run continuation. The previous run was interrupted after orxtr judged the provider thread recoverable. Reuse the existing thread context, avoid repeating finished work, and continue from the last confirmed progress point."
	case recoveryClass == "stall_restart":
		return "Recovery mode: stalled-run restart. The previous run was interrupted because the provider thread appeared unhealthy. Start a fresh provider thread, inspect the existing workspace state before changing anything, and continue from the last validated checkpoint."
	case recoveryClass == "blocked_review":
		return "Recovery mode: blocked task review. Verify whether the blocker is real and unavoidable. If the task can proceed safely, unblock it and continue; otherwise return a structured blocked result with the exact missing dependency or decision."
	case recoveryClass == "transient_provider_failure":
		return "Recovery mode: transient execution retry. Reuse the existing thread context, avoid repeating finished work, recover from the transient failure, and continue from the last confirmed progress point."
	case recoveryClass == "drift_correction":
		return "Recovery mode: drift correction. Realign the work with the stated mission and current phase, address the recorded drift concerns directly, and then continue from the corrected plan."
	case recoveryClass == "retryable_failure":
		return "Recovery mode: retryable task failure. Diagnose the previous failure from the recorded error and current workspace state, preserve any valid progress, and continue. If the task truly needs user input or is blocked, say that explicitly in the structured result."
	case recoveryClass == "interrupted_missing_result":
		return "Recovery mode: interrupted structured-result retry. Reuse valid workspace progress from the interrupted attempt, confirm the actual completion state, and return a clean structured result only after the work is truly complete."
	default:
		return "Resume work in the same thread immediately. Preserve valid prior progress, finish any remaining work, and return the next structured result that matches the actual state."
	}
}

func appendCompletenessReviewSection(b *strings.Builder, run *schema.RunRecord, m *schema.Mission) {
	if b == nil {
		return
	}
	b.WriteString("\nObserved file changes from the previous run:\n")
	for _, path := range summarizeObservedPaths(run, 8) {
		b.WriteString("- ")
		b.WriteString(path)
		b.WriteByte('\n')
	}
	b.WriteString("\nDo not treat existing files as proof of completion. Inspect the changed files against the mission and plan, finish any missing work, and only then return the final structured result.\n")
	b.WriteString("\n## Self-Review Required\n")
	b.WriteString("Before returning the final structured result:\n")
	b.WriteString("1. List any mission or plan items that are still unfinished.\n")
	b.WriteString("2. List any changed files that still contain placeholder or incomplete work.\n")
	b.WriteString("3. List any verification steps you still have not run.\n")
	b.WriteString("4. Complete the unfinished work first. Only return task_state=done when everything is complete and verified.\n")
	if outputs := currentPhaseOutputs(run, m); len(outputs) > 0 {
		b.WriteString("\nRequired outputs to confirm:\n")
		for _, output := range outputs {
			b.WriteString("- ")
			b.WriteString(output)
			b.WriteByte('\n')
		}
		b.WriteString("Verify that each required output exists and is complete before finishing.\n")
	}
}

func hasDriftCorrection(run *schema.RunRecord) bool {
	if run == nil {
		return false
	}
	return run.DriftCorrection != nil
}

func isTransientRetryableFailure(run *schema.RunRecord) bool {
	if run == nil || run.TaskState != schema.TaskRetryable {
		return false
	}
	switch strings.TrimSpace(run.ErrorCode) {
	case errs.CodeRunTimeout, errs.CodeGitTimeout:
		return true
	case errs.CodeProviderAuthRequired, errs.CodeProviderNotFound, errs.CodeProviderUnsupported, errs.CodeConfigInvalid, errs.CodePromptEmpty, errs.CodeRunNotResumable, errs.CodeResultInvalid, errs.CodeContinuationCycle:
		return false
	}
	return providercore.IsTransientProviderError(run.Provider, run.ProviderErrorCode, run.ErrorCode+" "+run.ErrorMessage)
}

func needsCompletenessReview(run *schema.RunRecord) bool {
	if run == nil {
		return false
	}
	if run.TaskState == schema.TaskPartial {
		return true
	}
	if strings.TrimSpace(run.ErrorCode) != errs.CodeResultInvalid {
		return false
	}
	return len(observedPaths(run)) > 0
}

func currentPhaseOutputs(run *schema.RunRecord, m *schema.Mission) []string {
	phase := currentPhaseDef(run, m)
	if phase == nil {
		return nil
	}
	outputs := make([]string, 0, len(phase.Outputs))
	for _, output := range phase.Outputs {
		output = strings.TrimSpace(output)
		if output == "" {
			continue
		}
		outputs = append(outputs, output)
	}
	return outputs
}

func summarizeObservedPaths(run *schema.RunRecord, limit int) []string {
	paths := observedPaths(run)
	if limit <= 0 || len(paths) <= limit {
		return append([]string(nil), paths...)
	}
	out := make([]string, 0, limit+1)
	out = append(out, paths[:limit]...)
	out = append(out, fmt.Sprintf("... +%d more", len(paths)-limit))
	return out
}

func observedPaths(run *schema.RunRecord) []string {
	if run == nil {
		return nil
	}
	if len(run.ModifiedByRun) > 0 {
		return run.ModifiedByRun
	}
	return run.ChangedPaths
}

func currentPhaseDef(run *schema.RunRecord, m *schema.Mission) *schema.Phase {
	if run == nil || m == nil || run.PhaseIndex < 0 || run.PhaseIndex >= len(m.Phases) {
		return nil
	}
	return &m.Phases[run.PhaseIndex]
}

func currentPhaseContinuationSection(run *schema.RunRecord, m *schema.Mission) string {
	phase := currentPhaseDef(run, m)
	if phase == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Current Phase\n\n")
	b.WriteString(fmt.Sprintf("You are continuing phase %d/%d: %q.\n", run.PhaseIndex+1, len(m.Phases), phase.Name))
	b.WriteString("Only complete this phase. Do not start later phases or mission-level verification in this continuation.\n")
	if mode := strings.TrimSpace(phase.Mode); mode != "" {
		b.WriteString("Phase mode: ")
		b.WriteString(mode)
		b.WriteByte('\n')
	}
	if len(phase.Outputs) > 0 {
		b.WriteString("\nRequired outputs for this phase only:\n")
		for _, output := range phase.Outputs {
			output = strings.TrimSpace(output)
			if output == "" {
				continue
			}
			b.WriteString("- ")
			b.WriteString(output)
			b.WriteByte('\n')
		}
	}
	if prompt := strings.TrimSpace(phase.Prompt); prompt != "" {
		b.WriteString("\nPhase prompt:\n")
		b.WriteString(prompt)
		b.WriteByte('\n')
	}
	if run.PhaseIndex+1 < len(m.Phases) {
		b.WriteString("\nLater phases owned by orxtr after this one:\n")
		for i := run.PhaseIndex + 1; i < len(m.Phases); i++ {
			next := m.Phases[i]
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(next.Name))
			if outputs := joinPhaseOutputs(next.Outputs); outputs != "" {
				b.WriteString(" -> ")
				b.WriteString(outputs)
			}
			b.WriteByte('\n')
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func joinPhaseOutputs(outputs []string) string {
	filtered := make([]string, 0, len(outputs))
	for _, output := range outputs {
		output = strings.TrimSpace(output)
		if output == "" {
			continue
		}
		filtered = append(filtered, output)
	}
	return strings.Join(filtered, ", ")
}

func splitContinuationWarnings(run *schema.RunRecord) ([]string, *schema.DriftCorrection) {
	if run == nil {
		return nil, nil
	}
	var driftCorrection *schema.DriftCorrection
	if run.DriftCorrection != nil {
		driftCorrection = run.DriftCorrection
	}
	if run.Result == nil {
		return nil, driftCorrection
	}
	warnings := make([]string, 0, len(run.Result.Warnings))
	for _, warning := range run.Result.Warnings {
		warnings = append(warnings, warning)
	}
	return warnings, driftCorrection
}

func needsWorkspaceResultRecovery(run *schema.RunRecord) bool {
	if run == nil {
		return false
	}
	mode := strings.TrimSpace(run.Mode)
	switch mode {
	case schema.ModeInspect:
		// Inspect phases can recover a missing structured result by restating
		// the completed audit artifacts and verdicts for the current run.
	case schema.ModeMutate:
		if strings.TrimSpace(run.Provider) != schema.ProviderClaude {
			return false
		}
	default:
		return false
	}
	if run.ErrorCode == errs.CodeResultInvalid {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(run.ErrorMessage))
	return strings.Contains(lower, "result.json") || strings.Contains(lower, "structured output")
}

func workspaceResultPath(run *schema.RunRecord) string {
	return providerapi.ResultRecoveryPathToken
}
