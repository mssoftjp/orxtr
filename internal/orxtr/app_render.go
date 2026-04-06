package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/mission"
	missionrun "github.com/mssoftjp/orxtr/internal/missionrun"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	"github.com/mssoftjp/orxtr/internal/termstyle"
)

type boldStyler interface {
	Bold(string) string
}

type missionRunRenderPayload struct {
	*MissionRun
	Label                         string                            `json:"label,omitempty"`
	Mission                       *Mission                          `json:"mission,omitempty"`
	ReadRecoveryApplied           bool                              `json:"read_recovery_applied,omitempty"`
	ReconciliationSummary         string                            `json:"reconciliation_summary,omitempty"`
	ActionHint                    string                            `json:"action_hint,omitempty"`
	NextActions                   []string                          `json:"next_actions,omitempty"`
	CurrentProvider               string                            `json:"current_provider,omitempty"`
	CurrentModel                  string                            `json:"current_model,omitempty"`
	CurrentErrorCode              string                            `json:"current_error_code,omitempty"`
	CurrentErrorMessage           string                            `json:"current_error_message,omitempty"`
	CurrentStderrTail             string                            `json:"current_stderr_tail,omitempty"`
	Verification                  *missionVerificationView          `json:"verification,omitempty"`
	LatestPromotionAttempt        *PromotionAttempt                 `json:"latest_promotion_attempt,omitempty"`
	LatestSavepoint               *SavepointRecord                  `json:"latest_savepoint,omitempty"`
	PhaseEvaluators               []missionPhaseEvaluatorSummary    `json:"phase_evaluators,omitempty"`
	MissionAutoContinue           int                               `json:"mission_auto_continue"`
	MissionAutoContinueConfigured bool                              `json:"mission_auto_continue_configured"`
	MissionAutoContinueSource     string                            `json:"mission_auto_continue_source,omitempty"`
	MissionTokenBudgetTotal       int                               `json:"mission_token_budget_total"`
	MissionTokenBudgetConfigured  bool                              `json:"mission_token_budget_total_configured"`
	MissionTokenBudgetSource      string                            `json:"mission_token_budget_source,omitempty"`
	PhaseAutoContinue             []missionPhaseAutoContinueSummary `json:"phase_auto_continue,omitempty"`
	RepoView                      *missionrun.RepoView              `json:"repo_view,omitempty"`
}

type missionRunListItem struct {
	*MissionRun
	ExecutionWorktreeState string                           `json:"execution_worktree_state,omitempty"`
	ManagedWorktrees       []missionrun.RepoManagedWorktree `json:"managed_worktrees,omitempty"`
	LatestPromotionAttempt *PromotionAttempt                `json:"latest_promotion_attempt,omitempty"`
	ExecutionProvider      string                           `json:"execution_provider,omitempty"`
	ExecutionModel         string                           `json:"execution_model,omitempty"`
	ExecutionEffort        string                           `json:"execution_effort,omitempty"`
	ExecutionSource        string                           `json:"execution_source,omitempty"`
}

type missionRunListTextRow struct {
	Label    string
	Status   string
	Phase    string
	Elapsed  string
	Provider string
	Meta     []string
}

type missionRunListTextView struct {
	Empty bool
	Rows  []missionRunListTextRow
}

type runListTextRow struct {
	Group    string
	Age      string
	ID       string
	Status   string
	State    string
	Provider string
	Mode     string
	Meta     []string
}

type runListTextView struct {
	Empty bool
	Rows  []runListTextRow
}

type missionRenderOptions struct {
	ReadRecoveryApplied bool
	Compact             bool
}

func runOutcomeReason(run *RunRecord) string {
	if run == nil {
		return ""
	}
	if message := strings.TrimSpace(run.ErrorMessage); message != "" {
		return message
	}
	if run.Result == nil {
		return ""
	}
	taskState := strings.TrimSpace(run.TaskState)
	if taskState == "" {
		taskState = strings.TrimSpace(run.Result.TaskState)
	}
	if taskState == "" || taskState == schema.TaskDone || taskState == schema.TaskInProgress {
		return ""
	}
	return strings.TrimSpace(run.Result.SummaryMD)
}

func runOutcomeReasonDisplay(run *RunRecord) string {
	reason := strings.TrimSpace(runOutcomeReason(run))
	if reason == "" {
		return ""
	}
	text := summarizeInline(summaryForDisplay(reason), 160)
	taskState := strings.TrimSpace(run.TaskState)
	if taskState == "" && run.Result != nil {
		taskState = strings.TrimSpace(run.Result.TaskState)
	}
	if taskState == "" || taskState == schema.TaskDone || taskState == schema.TaskInProgress {
		return text
	}
	return taskState + " - " + text
}

type missionPhaseEvaluatorSummary struct {
	PhaseName              string                `json:"phase_name"`
	ConfiguredSummary      string                `json:"configured_summary,omitempty"`
	Resolution             *missionEvaluatorView `json:"resolution,omitempty"`
	Summary                string                `json:"summary,omitempty"`
	LatestType             string                `json:"latest_type,omitempty"`
	LatestResponse         string                `json:"latest_response,omitempty"`
	LatestModel            string                `json:"latest_model,omitempty"`
	LatestConfidence       float64               `json:"latest_confidence,omitempty"`
	PostRunAssessments     int                   `json:"post_run_assessments,omitempty"`
	AutoResolvedQuestions  int                   `json:"auto_resolved_questions,omitempty"`
	GateTriages            int                   `json:"gate_triages,omitempty"`
	FailureTriages         int                   `json:"failure_triages,omitempty"`
	PhaseCompletionChecked bool                  `json:"phase_completion_checked,omitempty"`
	PhaseCompletionProceed *bool                 `json:"phase_completion_proceed,omitempty"`
}

func (a *App) renderEnvelope(envelope RunEnvelope, jsonOut bool) {
	if jsonOut {
		_ = json.NewEncoder(a.stdout).Encode(envelope)
		return
	}
	s := a.style
	_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Run"))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("id:"), s.Info(envelope.RunID))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("status:"), a.coloredStatus(SummaryStatus(&RunRecord{RuntimeState: envelope.RuntimeState, TaskState: envelope.TaskState})))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("provider:"), envelope.Provider)
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("model:"), runSettingDisplay(envelope.Provider, envelope.Model, envelope.ModelSource))
	if envelope.RequestedModel != "" && envelope.ModelSource == "observed" && envelope.RequestedModel != envelope.Model {
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("requested model:"), envelope.RequestedModel)
	}
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("effort:"), runSettingDisplay(envelope.Provider, envelope.Effort, envelope.EffortSource))
	if envelope.RequestedEffort != "" && envelope.EffortSource == "observed" && envelope.RequestedEffort != envelope.Effort {
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("requested effort:"), envelope.RequestedEffort)
	}
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("mode:"), envelope.Mode)
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("runtime:"), envelope.RuntimeState)
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("task:"), envelope.TaskState)
	if envelope.RunTimeoutSeconds > 0 {
		timeoutText := fmt.Sprintf("%ds", envelope.RunTimeoutSeconds)
		if envelope.DeadlineAt != "" {
			timeoutText = fmt.Sprintf("%s (deadline %s)", timeoutText, envelope.DeadlineAt)
		}
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("timeout:"), timeoutText)
	}
	if envelope.AutoContinue {
		text := "enabled"
		if envelope.AutoContinueLimit > 0 {
			text = fmt.Sprintf("enabled (%d/%d)", envelope.AutoContinueAttempt, envelope.AutoContinueLimit)
		}
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("auto-continue:"), text)
	}
	if usageLine := renderTokenUsageLine(envelope.InputTokens, envelope.OutputTokens, envelope.TotalTokens, envelope.TokenUsageReliable); usageLine != "" {
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("tokens:"), usageLine)
	}
	if budgetLine := renderTokenBudgetLine(envelope.TokenBudgetTotal, envelope.TokenBudgetRemaining, envelope.TokenBudgetStatus, envelope.TokenBudgetReason); budgetLine != "" {
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("token budget:"), budgetLine)
	}
	if envelope.ContinueOfRunID != "" {
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("continue of:"), s.Dim(envelope.ContinueOfRunID))
	}
	if envelope.MissionPath != "" {
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("mission:"), s.Dim(displayPath(envelope.MissionPath)))
	}
	if envelope.ContinuedByRunID != "" {
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("continued by:"), s.Dim(envelope.ContinuedByRunID))
	}
	if envelope.ErrorCode != "" || envelope.ErrorMessage != "" {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Error"))
		if envelope.ErrorCode != "" {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("code:"), envelope.ErrorCode)
		}
		if envelope.ErrorMessage != "" {
			_, _ = fmt.Fprintln(a.stdout, envelope.ErrorMessage)
		}
	}
	if envelope.Result != nil {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Result"))
		if envelope.Result.SummaryMD != "" {
			_, _ = fmt.Fprintln(a.stdout, summaryForDisplay(envelope.Result.SummaryMD))
		}
		if len(envelope.Result.Warnings) > 0 {
			for _, warning := range envelope.Result.Warnings {
				_, _ = fmt.Fprintf(a.stdout, "  %s %s\n", s.Warning("⚠"), warning)
			}
		}
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("next action:"), envelope.Result.NextAction)
	}
}

func (a *App) renderShowWithDetails(envelope RunEnvelope, lineage []*RunRecord, missionRun *MissionRun, m *Mission, decisions []SupervisoryDecision, stderrTail string, jsonOut bool) {
	if jsonOut {
		_ = json.NewEncoder(a.stdout).Encode(envelope)
		return
	}
	if presented, err := a.presentScreenPage(buildRunShowScreenPage(envelope, lineage, missionRun, m, decisions, stderrTail)); presented {
		if err != nil {
			_, _ = fmt.Fprintln(a.stderr, a.errStyle.Error(err.Error()))
		}
		return
	}
	a.renderEnvelope(envelope, false)
	s := a.style
	if len(lineage) > 0 {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Chain"))
		if len(lineage) == 1 {
			_, _ = fmt.Fprintln(a.stdout, "  1 run (standalone)")
		} else {
			_, _ = fmt.Fprintf(a.stdout, "  %d runs\n", len(lineage))
		}
		for i, run := range lineage {
			_, _ = fmt.Fprintf(a.stdout, "  %d. %s %s %s %s\n", i+1, run.RunID, runSummaryStatusDisplay(SummaryStatus(run)), run.RuntimeState, run.TaskState)
		}
	}
	if m != nil {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Mission"))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("goal:"), summarizeInline(m.Goal, 120))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %d\n", s.Bold("tasks:"), len(m.Tasks))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %d\n", s.Bold("done criteria:"), len(m.DoneCriteria))
		if len(m.VerificationGates) > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("gates:"), summarizeGates(m.VerificationGates))
		}
		if len(m.EscalationTriggers) > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %d\n", s.Bold("escalation triggers:"), len(m.EscalationTriggers))
		}
	}
	if shouldRenderMissionVerificationForRun(envelope, missionRun) {
		_, _ = fmt.Fprintln(a.stdout)
		renderMissionVerificationSection(a.stdout, s, missionRun.VerificationSummary, missionRun.VerificationResults, buildMissionVerificationView(missionRun.VerificationSummary, missionRun.VerificationResults, decisions))
	} else if verification := summarizeVerification(m, decisions); verification != nil {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Verification"))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("status:"), verification.Status)
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("gates:"), summarizeGates(verification.Gates))
		for _, gate := range verification.Gates {
			state := verification.States[gate.Name]
			if state == "" {
				state = "pending"
			}
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s [%s]\n", s.Bold(gate.Name+":"), state, gate.FailureAction)
		}
		if verification.Latest != nil {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("latest_response:"), verification.Latest.Response)
			writeLabeledBlock(a.stdout, s, "latest_summary:", verification.Latest.Justification)
		}
	}
	if len(decisions) > 0 {
		latest := decisions[len(decisions)-1]
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Supervision"))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %d\n", s.Bold("decisions:"), len(decisions))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("responses:"), summarizeResponses(decisions))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("latest_response:"), latest.Response)
		if latest.PolicyRef != "" {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("latest_policy:"), latest.PolicyRef)
		}
		writeLabeledBlock(a.stdout, s, "latest_question:", latest.AgentQuestion)
		writeLabeledBlock(a.stdout, s, "latest_justification:", latest.Justification)
	}
	if latestEval := latestEvaluatorDecision(decisions); latestEval != nil {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Evaluator"))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("latest_type:"), summarizeInline(evaluatorDecisionType(*latestEval), 64))
		if latestEval.PolicyRef != "" {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("policy:"), latestEval.PolicyRef)
		}
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("response:"), latestEval.Response)
		if latestEval.EvaluatorRunID != "" {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("run_id:"), latestEval.EvaluatorRunID)
		}
		if latestEval.EvaluatorModel != "" {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("model:"), latestEval.EvaluatorModel)
		}
		if latestEval.Confidence > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %.2f\n", s.Bold("confidence:"), latestEval.Confidence)
		}
		if latestEval.LatencyMS > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %d\n", s.Bold("latency_ms:"), latestEval.LatencyMS)
		}
		if latestEval.InputTokens > 0 || latestEval.OutputTokens > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %s  in=%d out=%d\n", s.Bold("tokens:"), latestEval.InputTokens, latestEval.OutputTokens)
		}
		if latestEval.FallbackUsed {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %t\n", s.Bold("fallback_used:"), latestEval.FallbackUsed)
			writeLabeledBlock(a.stdout, s, "fallback_reason:", latestEval.FallbackReason)
		}
		writeLabeledBlock(a.stdout, s, "detail:", latestEval.Detail)
		writeLabeledBlock(a.stdout, s, "assessment:", formatDecisionAssessment(latestEval.Assessment))
	}
	if stderrTail != "" {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Stderr Tail"))
		writeLabeledBlock(a.stdout, s, "stderr:", stderrTail)
	}
	if action := summarizeActionRequired(envelope, decisions); action != nil {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Action Required"))
		_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("reason:"), action.Reason)
		writeLabeledBlock(a.stdout, s, "question:", action.Question)
		if action.NextStep != "" {
			_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("next_step:"), action.NextStep)
		}
	}
	_, _ = fmt.Fprintln(a.stdout)
	_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Artifacts"))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("run_dir:"), s.Dim(displayPath(envelope.Paths.RunDir)))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("raw_events:"), s.Dim(displayPath(envelope.Paths.RawEvents)))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("events:"), s.Dim(displayPath(envelope.Paths.NormalizedEvent)))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("stderr_log:"), s.Dim(displayPath(envelope.Paths.StderrLog)))
	_, _ = fmt.Fprintf(a.stdout, "  %s  %s\n", s.Bold("result_json:"), s.Dim(displayPath(envelope.Paths.ResultJSON)))
}

func runSettingDisplay(provider, value, source string) string {
	switch {
	case strings.TrimSpace(value) != "":
		return value
	case source == "provider_default_unreported" && strings.TrimSpace(provider) != "":
		return fmt.Sprintf("provider default (unreported by %s)", provider)
	default:
		return "unknown"
	}
}

func displayProviderName(provider string) string {
	switch strings.TrimSpace(provider) {
	case schema.ProviderCodex:
		return "Codex"
	case schema.ProviderClaude:
		return "Claude"
	case schema.ProviderCopilot:
		return "Copilot"
	default:
		return humanizeDisplayCode(provider)
	}
}

func humanizeDisplayCode(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == '_' || r == '-'
	})
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		lower := strings.ToLower(part)
		switch lower {
		case "id":
			parts[i] = "ID"
		case "ui":
			parts[i] = "UI"
		default:
			parts[i] = strings.ToUpper(lower[:1]) + lower[1:]
		}
	}
	return strings.Join(parts, " ")
}

func missionRunStatusDisplay(status string) string {
	switch strings.TrimSpace(status) {
	case schema.MissionRunRunning:
		return "Running"
	case schema.MissionRunPausedApproval:
		return "Paused - Awaiting Approval"
	case schema.MissionRunPausedFindingsRouting:
		return "Paused - Review Findings"
	case schema.MissionRunPausedFailure:
		return "Paused - Failure"
	case schema.MissionRunPausedQuota:
		return "Paused - Quota Limit"
	case schema.MissionRunPausedCheckpoint:
		return "Paused - Checkpoint"
	case schema.MissionRunPausedDrift:
		return "Paused - Drift Detected"
	case schema.MissionRunPausedSavepoint:
		return "Paused - Savepoint"
	case schema.MissionRunCompleted:
		return "Completed"
	case schema.MissionRunFailed:
		return "Failed"
	default:
		return humanizeDisplayCode(status)
	}
}

func phaseStatusDisplay(status string) string {
	switch strings.TrimSpace(status) {
	case PhaseStatusPending:
		return "Pending"
	case PhaseStatusRunning:
		return "Running"
	case PhaseStatusCompleted:
		return "Completed"
	case PhaseStatusSkipped:
		return "Skipped"
	case PhaseStatusFailed:
		return "Failed"
	default:
		return humanizeDisplayCode(status)
	}
}

func runSummaryStatusDisplay(status string) string {
	switch strings.TrimSpace(status) {
	case "done":
		return "Done"
	case "ongoing":
		return "Ongoing"
	case "needs_follow_up":
		return "Needs Follow-up"
	default:
		return humanizeDisplayCode(status)
	}
}

func promotionStatusDisplay(status string) string {
	switch strings.TrimSpace(status) {
	case schema.PromotionPending:
		return "Pending"
	case schema.PromotionReady:
		return "Ready"
	case schema.PromotionBlocked:
		return "Blocked"
	case schema.PromotionPromoted:
		return "Promoted"
	case schema.PromotionDiscarded:
		return "Discarded"
	default:
		return humanizeDisplayCode(status)
	}
}

func promotionStrategyDisplay(strategy string) string {
	switch strings.TrimSpace(strategy) {
	case schema.PromotionStrategyFFOnly:
		return "ff-only"
	default:
		return strings.TrimSpace(strategy)
	}
}

func formatCount(value int) string {
	sign := ""
	if value < 0 {
		sign = "-"
		value = -value
	}
	text := strconv.Itoa(value)
	if len(text) <= 3 {
		return sign + text
	}
	parts := make([]string, 0, (len(text)+2)/3)
	for len(text) > 3 {
		parts = append([]string{text[len(text)-3:]}, parts...)
		text = text[:len(text)-3]
	}
	parts = append([]string{text}, parts...)
	return sign + strings.Join(parts, ",")
}

func tokenBudgetDisplayNote(status, reason string) string {
	switch strings.TrimSpace(status) {
	case schema.TokenBudgetStatusExhausted:
		return "budget exhausted"
	case schema.TokenBudgetStatusPendingUsage:
		return "usage pending"
	case schema.TokenBudgetStatusUsageUnavailable:
		return "usage unavailable"
	case "", schema.TokenBudgetStatusWithin:
		return ""
	}
	lowerReason := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case strings.Contains(lowerReason, "pending_usage"):
		return "usage pending"
	case strings.Contains(lowerReason, "budget_exhausted"):
		return "budget exhausted"
	default:
		return ""
	}
}

func tokenBudgetRemainingText(remaining int, status string) string {
	switch strings.TrimSpace(status) {
	case schema.TokenBudgetStatusPendingUsage, schema.TokenBudgetStatusUsageUnavailable:
		return "unknown"
	case schema.TokenBudgetStatusExhausted:
		if remaining < 0 {
			return "0"
		}
		return formatCount(remaining)
	}
	if remaining < 0 {
		return "unknown"
	}
	return formatCount(remaining)
}

func renderErrorMessage(err error) string {
	var coded *Error
	if !errors.As(err, &coded) {
		return "Error: " + strings.TrimSpace(err.Error())
	}
	message := strings.TrimSpace(coded.Message)
	if detail := strings.TrimSpace(renderErrorDetail(coded)); detail != "" {
		message += ": " + detail
	}
	if message == "" {
		return fmt.Sprintf("Error [%s]", coded.Code)
	}
	return fmt.Sprintf("Error: %s [%s]", message, coded.Code)
}

func renderErrorDetail(err *Error) string {
	if err == nil || err.Err == nil {
		return ""
	}
	detail := strings.TrimSpace(err.Err.Error())
	if detail == "" {
		return ""
	}
	if err.Code == CodeRunNotFound && strings.Contains(strings.ToLower(detail), "no rows in result set") {
		return "no matching run exists with this ID"
	}
	return detail
}

func (a *App) renderError(err error) int {
	if err == nil {
		return 0
	}
	s := a.errStyle
	_, _ = fmt.Fprintln(a.stderr, s.Error(renderErrorMessage(err)))
	code := ErrorCode(err)
	if hint := renderHint(err); hint != "" {
		_, _ = fmt.Fprintf(a.stderr, "  %s %s\n", s.Dim("hint:"), hint)
	}
	switch code {
	case CodeResultInvalid, CodeProviderRuntime, CodeRunTimeout:
		return 22
	case CodeProviderNotFound, CodeProviderAuthRequired, CodeProviderUnsupported, CodeConfigInvalid, CodeGitRequired, CodeGitTimeout, CodeWorkspaceLocked, CodePromptEmpty:
		return 40
	case CodeRunNotFound, CodeRunNotResumable, CodeCancelFailed:
		return 1
	default:
		var coded *Error
		if errors.As(err, &coded) {
			return 1
		}
		return 1
	}
}

func (a *App) coloredStatus(status string) string {
	s := a.style
	display := runSummaryStatusDisplay(status)
	switch status {
	case "done":
		return s.Success(display)
	case "ongoing":
		return s.Info(display)
	case "needs_follow_up":
		return s.Warning(display)
	default:
		return s.Error(display)
	}
}

func (a *App) printUsage() {
	a.printUsageTo(a.stderr)
}

func (a *App) printHelp() {
	a.printUsageTo(a.stdout)
}

func (a *App) printUsageTo(w io.Writer) {
	s := a.style
	if w == a.stderr {
		s = a.errStyle
	}
	_, _ = fmt.Fprintf(w, "%s\n\n", s.Bold("usage: orxtr <command> [flags]"))

	printCmd := func(name, desc string) {
		padded := fmt.Sprintf("%-14s", name)
		_, _ = fmt.Fprintf(w, "  %s %s\n", s.Info(padded), desc)
	}

	_, _ = fmt.Fprintln(w, s.Bold("Commands:"))
	printCmd("mission", "Manage missions (create, run, and monitor AI tasks)")
	printCmd("config", "View and edit settings")
	printCmd("init", "Set up workspace (.orxtr/ directory)")
	printCmd("doctor", "Check environment health")
	printCmd("notify", "Test notification delivery")
	printCmd("sync-native", "Sync rules to provider instruction files")
	printCmd("hook", "Install shell hooks")
	printCmd("completion", "Generate shell completions")
	printCmd("reference", "Show the embedded operational reference")
	printCmd("version", "Show version")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, s.Bold("Deprecated:"))
	printCmd("cancel", "Cancel a legacy run (use `mission abort` for missions)")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintf(w, "%s\n", s.Dim("On a TTY, bare `orxtr` and `orxtr mission` open the mission dashboard; `orxtr config` opens the config hub. Use `--non-interactive` before or after the subcommand to suppress prompts."))
	_, _ = fmt.Fprintf(w, "%s\n", s.Dim("Run 'orxtr <command> --help' for command-specific flags and examples."))
	_, _ = fmt.Fprintf(w, "%s\n", s.Dim(referenceHelpHint))
}

func renderHint(err error) string {
	code := ErrorCode(err)
	message := strings.ToLower(strings.TrimSpace(err.Error()))
	hint := ""
	switch {
	case strings.Contains(message, "has been retired") && strings.Contains(message, "mission-only execution"):
		hint = "Use `orxtr mission init`, `orxtr mission validate`, and `orxtr mission start` instead of the retired single-run commands."
	case strings.Contains(message, "unknown reference section") || strings.Contains(message, "reference accepts at most one section argument"):
		hint = "Run `orxtr reference --help`, or use `orxtr reference toml` or `orxtr reference exits`."
	case strings.Contains(message, "does not define [[phases]]"):
		hint = "Add at least one `[[phases]]` entry, or scaffold a new phased mission with `orxtr mission init`."
	case strings.Contains(message, "feedback is required"):
		hint = "Provide feedback as an argument, or pass `--file` with the feedback text."
	case code == CodeRunNotFound && strings.Contains(message, "no mission runs found"):
		hint = "Use `orxtr mission list` to find available mission runs, then retry with a valid ID."
	case strings.Contains(message, "mission run not found"):
		hint = "Use `orxtr mission list` to find the mission run ID, then retry `orxtr mission status`, `orxtr mission show`, or the intended mission action."
	case strings.Contains(message, "unsupported hook shell"):
		hint = "Currently only `zsh` is supported. Run `orxtr hook install zsh`."
	case code == CodeRunNotFound && strings.Contains(message, "no rows in result set"):
		hint = "Use `orxtr mission list` to find available mission runs, then retry with a valid ID."
	case code == CodeRunNotResumable && strings.Contains(message, "mission "):
		hint = "Check `orxtr mission status` for the mission's current pause state, then use the mission action allowed for that status."
	}
	if code == CodeConfigInvalid && isMissionConfigError(err) {
		hint = "Check the --mission path and validate the mission TOML contents."
	}
	if hint == "" {
		hint = errs.DiagnosticHint(code, err.Error())
	}
	if hint == "" {
		hint = errs.Hint(code)
	}
	if hint == "" {
		return ""
	}
	if strings.HasSuffix(hint, ".") {
		return hint
	}
	return hint + "."
}

func (a *App) renderRuns(envelopes []RunEnvelope, allWorkspaces bool, jsonOut bool) {
	if jsonOut {
		_ = json.NewEncoder(a.stdout).Encode(envelopes)
		return
	}
	view := buildRunListTextView(envelopes, allWorkspaces)
	if view.Empty {
		_, _ = fmt.Fprintln(a.stdout, "no runs found")
		return
	}
	if presented, err := a.presentScreenPage(buildRunListScreenPage(view)); presented {
		if err != nil {
			_, _ = fmt.Fprintln(a.stderr, a.errStyle.Error(err.Error()))
		}
		return
	}
	s := a.style
	_, _ = fmt.Fprintln(a.stdout, s.SectionHeader("Runs"))
	_, _ = fmt.Fprintf(a.stdout, "  %-7s  %-8s  %-15s  %-21s  %-14s  %-12s\n", "AGE", "RUN", "STATUS", "STATE", "PROVIDER", "MODE")
	for i, row := range view.Rows {
		if i > 0 && row.Group != view.Rows[i-1].Group {
			_, _ = fmt.Fprintln(a.stdout)
		}
		_, _ = fmt.Fprintf(a.stdout, "  %-7s  %-8s  %-15s  %-21s  %-14s  %-12s\n", row.Age, row.ID, row.Status, summarizeInline(row.State, 21), summarizeInline(row.Provider, 14), summarizeInline(row.Mode, 12))
		if len(row.Meta) > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %s\n", s.Dim("         "+strings.Join(row.Meta, "   ")))
		}
	}
}

func buildRunListTextView(envelopes []RunEnvelope, allWorkspaces bool) runListTextView {
	if len(envelopes) == 0 {
		return runListTextView{Empty: true}
	}
	byID := make(map[string]RunEnvelope, len(envelopes))
	for _, envelope := range envelopes {
		byID[envelope.RunID] = envelope
	}
	rows := make([]runListTextRow, 0, len(envelopes))
	now := timeNow()
	for _, envelope := range envelopes {
		meta := make([]string, 0, 4)
		if envelope.IsDriftEvaluation {
			meta = append(meta, "[drift-eval]")
			if envelope.DriftForRunID != "" {
				meta = append(meta, "for: "+envelope.DriftForRunID)
			}
		}
		if allWorkspaces {
			meta = append(meta, "workspace: "+envelope.WorkspaceID)
		}
		if envelope.MissionPath != "" {
			meta = append(meta, "mission: "+displayPath(envelope.MissionPath))
		}
		if envelope.ContinueOfRunID != "" {
			meta = append(meta, "continue of: "+envelope.ContinueOfRunID)
		}
		if envelope.ContinuedByRunID != "" {
			meta = append(meta, "continued by: "+envelope.ContinuedByRunID)
		}
		rows = append(rows, runListTextRow{
			Group:    runListGroup(envelope, byID),
			Age:      relativeAge(envelope.UpdatedAt, now),
			ID:       shortRunID(envelope.RunID),
			Status:   runSummaryStatusDisplay(SummaryStatus(&RunRecord{RuntimeState: envelope.RuntimeState, TaskState: envelope.TaskState})),
			State:    envelope.RuntimeState + "/" + envelope.TaskState,
			Provider: runListProviderValue(envelope),
			Mode:     runListModeValue(envelope),
			Meta:     meta,
		})
	}
	return runListTextView{Rows: rows}
}

func buildRunListScreenPage(view runListTextView) screenInteractivePage {
	if view.Empty {
		return screenInteractivePage{
			Title:       "Runs",
			BodyTitle:   "Runs",
			BodyLines:   []string{"no runs found"},
			FooterTitle: "Close",
			FooterLines: screenDismissFooter(true),
		}
	}
	body := make([]string, 0, len(view.Rows)*2)
	for _, row := range view.Rows {
		body = append(body, fmt.Sprintf("%-7s  %-8s  %-15s  %-21s  %-14s  %-12s", row.Age, row.ID, row.Status, summarizeInline(row.State, 21), summarizeInline(row.Provider, 14), summarizeInline(row.Mode, 12)))
		if len(row.Meta) > 0 {
			body = append(body, "  "+strings.Join(row.Meta, "   "))
		}
	}
	return screenInteractivePage{
		Title:        "Runs",
		SummaryTitle: "Overview",
		SummaryLines: []string{fmt.Sprintf("count: %d", len(view.Rows))},
		BodyTitle:    "Run list",
		BodyLines:    body,
		FooterTitle:  "Close",
		FooterLines:  screenDismissFooter(true),
	}
}

func runListProviderValue(envelope RunEnvelope) string {
	if strings.TrimSpace(envelope.Model) == "" {
		return envelope.Provider
	}
	return envelope.Provider + "/" + envelope.Model
}

func runListModeValue(envelope RunEnvelope) string {
	if strings.TrimSpace(envelope.Effort) == "" {
		return envelope.Mode
	}
	return envelope.Mode + ":" + envelope.Effort
}

func buildRunStatusScreenPage(envelope RunEnvelope, lineageCount, decisionCount int) screenInteractivePage {
	summary := buildRunEnvelopeSummaryLines(envelope)
	body := []string{
		fmt.Sprintf("updated: %s", envelope.UpdatedAt),
		fmt.Sprintf("workspace: %s", envelope.WorkspaceID),
	}
	if lineageCount > 1 {
		body = append(body, fmt.Sprintf("chain_runs: %d", lineageCount))
	}
	if decisionCount > 0 {
		body = append(body, fmt.Sprintf("decisions: %d", decisionCount))
	}
	return screenInteractivePage{
		Title:        "Run status",
		SummaryTitle: "Run",
		SummaryLines: summary,
		BodyTitle:    "Details",
		BodyLines:    body,
		FooterTitle:  "Close",
		FooterLines:  screenDismissFooter(true),
	}
}

func buildRunShowScreenPage(envelope RunEnvelope, lineage []*RunRecord, missionRun *MissionRun, m *Mission, decisions []SupervisoryDecision, stderrTail string) screenInteractivePage {
	summary := buildRunEnvelopeSummaryLines(envelope)
	body := make([]string, 0, 24)
	if len(lineage) > 0 {
		body = append(body, fmt.Sprintf("chain_runs: %d", len(lineage)))
		for i, run := range lineage {
			body = append(body, fmt.Sprintf("%d. %s %s %s/%s", i+1, run.RunID, SummaryStatus(run), run.RuntimeState, run.TaskState))
		}
	}
	if m != nil {
		body = append(body, "mission_goal: "+summarizeInline(m.Goal, 120))
		body = append(body, fmt.Sprintf("mission_tasks: %d", len(m.Tasks)))
		body = append(body, fmt.Sprintf("mission_done_criteria: %d", len(m.DoneCriteria)))
	}
	if missionRun != nil {
		body = append(body, "mission_status: "+missionRunStatusSummary(missionRun))
		if hint := missionShowActionHint(missionRun, nil); strings.TrimSpace(hint) != "" {
			body = append(body, "mission_action: "+hint)
		}
	}
	if len(decisions) > 0 {
		latest := decisions[len(decisions)-1]
		body = append(body, fmt.Sprintf("decisions: %d", len(decisions)))
		body = append(body, "latest_response: "+latest.Response)
		if latest.PolicyRef != "" {
			body = append(body, "latest_policy: "+latest.PolicyRef)
		}
	}
	if stderrTail != "" {
		body = append(body, "stderr_tail:")
		body = append(body, wrapScreenLine(stderrTail, 80)...)
	}
	body = append(body,
		"run_dir: "+displayPath(envelope.Paths.RunDir),
		"events: "+displayPath(envelope.Paths.NormalizedEvent),
		"stderr_log: "+displayPath(envelope.Paths.StderrLog),
		"result_json: "+displayPath(envelope.Paths.ResultJSON),
	)
	return screenInteractivePage{
		Title:        "Run details",
		SummaryTitle: "Run",
		SummaryLines: summary,
		BodyTitle:    "Details",
		BodyLines:    body,
		FooterTitle:  "Close",
		FooterLines:  screenDismissFooter(true),
	}
}

func buildRunEnvelopeSummaryLines(envelope RunEnvelope) []string {
	lines := []string{
		"run: " + envelope.RunID,
		"status: " + runSummaryStatusDisplay(SummaryStatus(&RunRecord{RuntimeState: envelope.RuntimeState, TaskState: envelope.TaskState})),
		"provider: " + envelope.Provider,
		"mode: " + envelope.Mode,
		"runtime: " + envelope.RuntimeState + "/" + envelope.TaskState,
	}
	if model := runSettingDisplay(envelope.Provider, envelope.Model, envelope.ModelSource); strings.TrimSpace(model) != "" {
		lines = append(lines, "model: "+model)
	}
	if effort := runSettingDisplay(envelope.Provider, envelope.Effort, envelope.EffortSource); strings.TrimSpace(effort) != "" {
		lines = append(lines, "effort: "+effort)
	}
	if budget := renderTokenBudgetLine(envelope.TokenBudgetTotal, envelope.TokenBudgetRemaining, envelope.TokenBudgetStatus, envelope.TokenBudgetReason); budget != "" {
		lines = append(lines, "token budget: "+budget)
	}
	if envelope.MissionPath != "" {
		lines = append(lines, "mission: "+displayPath(envelope.MissionPath))
	}
	return lines
}

func (a *App) renderMissionRun(store *Store, missionRun *MissionRun, jsonOut bool) error {
	return a.renderMissionRunWithOptions(store, missionRun, jsonOut, missionRenderOptions{})
}

func (a *App) renderMissionRunWithOptions(store *Store, missionRun *MissionRun, jsonOut bool, opts missionRenderOptions) error {
	if missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	payload := missionRunRenderPayloadForDisplay(store, missionRun, opts)
	if jsonOut {
		return a.writeJSON(payload)
	}
	if presented, err := a.presentScreenPage(buildMissionRunScreenPage(store, payload, opts.Compact)); presented {
		return err
	}
	if opts.Compact {
		renderMissionRunCompactText(a.stdout, payload)
		return nil
	}
	renderMissionRunText(a.stdout, store, payload, a.style)
	return nil
}

func renderMissionRunText(w io.Writer, store *Store, payload missionRunRenderPayload, s termstyle.Styler) {
	missionRun := payload.MissionRun
	if missionRun == nil {
		return
	}
	if payload.Label != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Label"), payload.Label)
	}
	_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Mission"), displayPath(missionRun.MissionPath))
	_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Status"), missionRunStatusSummary(missionRun))
	if payload.ReadRecoveryApplied {
		_, _ = fmt.Fprintf(w, "%s: repaired mission state during this read\n", s.Bold("Read recovery"))
	}
	_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Mission run"), missionRun.MissionRunID)
	if missionRun.RepoID != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Repository"), missionRun.RepoID)
	}
	if missionRun.IsolationMode != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Isolation"), missionRun.IsolationMode)
	}
	if missionRun.SourceWorkspaceRoot != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Source workspace"), displayPath(missionRun.SourceWorkspaceRoot))
	}
	if missionRun.ExecutionWorkspaceRoot != "" && missionRun.ExecutionWorkspaceRoot != missionRun.SourceWorkspaceRoot {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Execution workspace"), displayPath(missionRun.ExecutionWorkspaceRoot))
	}
	if missionRun.TargetBranch != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Target branch"), missionRun.TargetBranch)
	}
	if missionRun.CandidateBranch != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Candidate branch"), missionRun.CandidateBranch)
	}
	if missionRun.PromotionStatus != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Promotion"), missionPromotionSummary(missionRun))
	}
	for _, warning := range missionRun.Warnings {
		warning = strings.TrimSpace(warning)
		if warning == "" {
			continue
		}
		_, _ = fmt.Fprintf(w, "%s %s\n", s.Warning("Warning:"), warning)
	}
	if reason := strings.TrimSpace(missionRun.RecoveryReason); reason != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Recovery"), missionRecoveryReasonSummary(reason))
	}
	if state := strings.TrimSpace(missionRun.TransitionState); state != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Transition"), missionTransitionStateSummary(state, missionRun.TransitionUpdatedAt))
	}
	if payload.LatestPromotionAttempt != nil {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Promotion attempt"), promotionAttemptSummary(payload.LatestPromotionAttempt))
		for _, detail := range promotionAttemptDetailLines(payload.LatestPromotionAttempt) {
			_, _ = fmt.Fprintf(w, "  %s\n", detail)
		}
	}
	renderRepoViewSection(w, s, payload.RepoView, missionRun.MissionRunID)
	if missionRun.Detached {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Detached"), missionRunDetachedSummary(missionRun))
	}
	if payload.ReconciliationSummary != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Reconciliation"), payload.ReconciliationSummary)
	}
	if payload.ActionHint != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Action"), payload.ActionHint)
	}
	if payload.MissionAutoContinueConfigured {
		_, _ = fmt.Fprintf(w, "%s: %d provider continuation attempts by default", s.Bold("Auto-continue"), payload.MissionAutoContinue)
		if strings.TrimSpace(payload.MissionAutoContinueSource) != "" {
			_, _ = fmt.Fprintf(w, " (%s)", payload.MissionAutoContinueSource)
		}
		_, _ = fmt.Fprintln(w)
	}
	if payload.MissionTokenBudgetConfigured {
		_, _ = fmt.Fprintf(w, "%s: limit=%d", s.Bold("Mission budget"), payload.MissionTokenBudgetTotal)
		if strings.TrimSpace(payload.MissionTokenBudgetSource) != "" {
			_, _ = fmt.Fprintf(w, " (%s)", payload.MissionTokenBudgetSource)
		}
		_, _ = fmt.Fprintln(w)
	}
	if summary := renderAutoIterationSummary(missionRun.AutoIteration); summary != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Auto-iteration"), summary)
	}
	if usage := renderAutoIterationTokens(missionRun.AutoIteration); usage != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Auto-iteration tokens"), usage)
	}
	if usageLine := renderTokenUsageLine(missionRun.InputTokens, missionRun.OutputTokens, missionRun.TotalTokens, missionRun.TokenUsageReliable); usageLine != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Tokens"), usageLine)
	}
	if budgetLine := renderTokenBudgetLine(missionRun.TokenBudgetTotal, missionRun.TokenBudgetRemaining, missionRun.TokenBudgetStatus, missionRun.TokenBudgetReason); budgetLine != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Token budget"), budgetLine)
	}
	if quotaLine := renderMissionQuotaLine(missionRun); quotaLine != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Quota"), quotaLine)
	}
	if healthLine := renderEvaluatorHealthLine(missionRun.EvaluatorHealth); healthLine != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Evaluator health"), healthLine)
	}
	if store != nil {
		checkpoints, err := mission.ReadCheckpoints(rundir.CheckpointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
		if err == nil && len(checkpoints) > 0 {
			latest := checkpoints[len(checkpoints)-1]
			reason, includesTurnCount := missionShowCheckpointReason(latest.Reason)
			_, _ = fmt.Fprintf(w, "%s: #%d %s", s.Bold("Checkpoint"), latest.Seq, reason)
			if latest.TurnCount > 0 && !includesTurnCount {
				_, _ = fmt.Fprintf(w, " (turns=%d)", latest.TurnCount)
			}
			_, _ = fmt.Fprintln(w)
		}
		drifts, err := mission.ReadDriftRecords(rundir.DriftJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
		if err == nil && len(drifts) > 0 {
			latest := drifts[len(drifts)-1]
			_, _ = fmt.Fprintf(w, "%s: #%d %s", s.Bold("Drift"), latest.Seq, latest.ActionTaken)
			if latest.Result != nil {
				_, _ = fmt.Fprintf(w, " [%s %d/5]", latest.Result.Classification, latest.Result.DriftScore)
			}
			if latest.TurnCount > 0 {
				_, _ = fmt.Fprintf(w, " (turns=%d)", latest.TurnCount)
			}
			if latest.EvaluatorProvider != "" {
				_, _ = fmt.Fprintf(w, " via %s", latest.EvaluatorProvider)
			}
			_, _ = fmt.Fprintln(w)
		}
		savepointPath := rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
		if latest, err := mission.LatestSavepoint(savepointPath); err == nil && latest != nil {
			_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Savepoint"), missionShowSavepointSummary(latest))
		}
	}
	if missionRun.PendingAction != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Pending action"), missionRun.PendingAction)
	}
	if missionRun.PendingSavepoint != nil {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Pending savepoint"), missionShowPendingSavepointSummary(missionRun.PendingSavepoint))
	}
	if current := currentMissionPhase(missionRun); current != nil && current.RunID != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Phase run"), current.RunID)
	}
	if payload.CurrentErrorCode != "" || payload.CurrentErrorMessage != "" || payload.CurrentStderrTail != "" {
		if payload.CurrentErrorCode != "" {
			_, _ = fmt.Fprintf(w, "%s: %s\n", s.Bold("Current error code"), payload.CurrentErrorCode)
		}
		if payload.CurrentErrorMessage != "" {
			writeLabeledBlock(w, s, "current_error:", payload.CurrentErrorMessage)
		}
		if payload.CurrentStderrTail != "" {
			writeLabeledBlock(w, s, "current_stderr:", payload.CurrentStderrTail)
		}
	}

	if len(missionRun.Phases) > 0 {
		_, _ = fmt.Fprintln(w)
		_, _ = fmt.Fprintln(w, s.SectionHeader("Phases"))
		for i, phase := range missionRun.Phases {
			line := fmt.Sprintf("  %d. %s [%s]", i+1, phase.Name, phaseStatusDisplay(phase.Status))
			if phase.RunID != "" {
				line += " run=" + phase.RunID
			}
			_, _ = fmt.Fprintln(w, line)
			if store != nil && strings.TrimSpace(phase.RunID) != "" {
				run, err := store.GetRun(context.Background(), phase.RunID)
				if err == nil {
					if recovered, recoverErr := supervision.RecoverRunForRead(context.Background(), store, run, readDeps()); recoverErr == nil && recovered != nil {
						run = recovered
					}
					if reason := runOutcomeReasonDisplay(run); reason != "" {
						_, _ = fmt.Fprintf(w, "     Reason: %s\n", reason)
					}
				}
			}
			if i < len(payload.PhaseEvaluators) {
				if configured := strings.TrimSpace(payload.PhaseEvaluators[i].ConfiguredSummary); configured != "" {
					_, _ = fmt.Fprintf(w, "     Evaluator config: %s\n", configured)
				}
				if summary := strings.TrimSpace(payload.PhaseEvaluators[i].Summary); summary != "" {
					_, _ = fmt.Fprintf(w, "     Evaluator: %s\n", summary)
				}
			}
			if i < len(payload.PhaseAutoContinue) && payload.PhaseAutoContinue[i].Enabled {
				_, _ = fmt.Fprintf(w, "     Auto-continue: %s\n", missionPhaseAutoContinueText(payload.PhaseAutoContinue[i]))
			}
			if summary := summarizePhaseProviderVerdicts(phase.ProviderVerdicts); summary != "" {
				_, _ = fmt.Fprintf(w, "     Provider verdict: %s\n", summary)
			}
			if summary := summarizePhaseRoutingOutcome(phase.RoutingOutcome); summary != "" {
				_, _ = fmt.Fprintf(w, "     Routing: %s\n", summary)
			}
			if verification := missionVerificationViewForPhase(context.Background(), store, phase); verification != nil {
				status := missionShowValue(verification.EffectiveStatus, verification.RawStatus)
				summary := strings.TrimSpace(verification.EffectiveSummary)
				if summary == "" {
					summary = strings.TrimSpace(phase.VerificationSummary)
				}
				if summary != "" {
					_, _ = fmt.Fprintf(w, "     Verification: %s - %s\n", status, summarizeInline(summaryForDisplay(summary), 160))
				} else if status != "" {
					_, _ = fmt.Fprintf(w, "     Verification: %s\n", status)
				}
			}
		}
	}

	if store != nil {
		artifactLines := missionArtifactLines(store, missionRun)
		if len(artifactLines) > 0 {
			_, _ = fmt.Fprintln(w)
			_, _ = fmt.Fprintln(w, s.SectionHeader("Artifacts"))
			for _, line := range artifactLines {
				_, _ = fmt.Fprintf(w, "  %s\n", line)
			}
		}
	}
	if len(missionRun.VerificationResults) > 0 {
		_, _ = fmt.Fprintln(w)
		renderMissionVerificationSection(w, s, missionRun.VerificationSummary, missionRun.VerificationResults, payload.Verification)
	}
}

func buildMissionRunScreenPage(store *Store, payload missionRunRenderPayload, compact bool) screenInteractivePage {
	if payload.MissionRun == nil {
		return screenInteractivePage{
			Title:       "Mission status",
			BodyTitle:   "Mission",
			BodyLines:   []string{"mission run not found"},
			FooterTitle: "Close",
			FooterLines: screenDismissFooter(true),
		}
	}
	var buf bytes.Buffer
	if compact {
		renderMissionRunCompactText(&buf, payload)
	} else {
		renderMissionRunText(&buf, store, payload, termstyle.New(&buf, "never"))
	}
	text := strings.TrimRight(buf.String(), "\n")
	body := []string{}
	if text != "" {
		body = strings.Split(text, "\n")
	}
	return screenInteractivePage{
		Title:       "Mission status",
		BodyTitle:   "Mission",
		BodyLines:   body,
		FooterTitle: "Close",
		FooterLines: screenDismissFooter(true),
	}
}

func missionRunRenderPayloadForDisplay(store *Store, missionRun *MissionRun, opts missionRenderOptions) missionRunRenderPayload {
	payload := missionRunRenderPayload{MissionRun: missionRun, ReadRecoveryApplied: opts.ReadRecoveryApplied}
	if missionRun == nil {
		return payload
	}
	payload.Label = strings.TrimSpace(missionRun.Label)
	payload.Verification = buildMissionVerificationView(missionRun.VerificationSummary, missionRun.VerificationResults, nil)
	var missionSnapshot *Mission
	var cfg Config
	var haveMissionConfig bool
	if store != nil {
		if snapshot, err := loadMissionSnapshotForMissionRun(store, missionRun); err == nil {
			missionSnapshot = snapshot
			payload.MissionAutoContinue = mission.ResolveMissionMaxAutoContinue(missionSnapshot, nil)
			payload.MissionAutoContinueSource = mission.MissionMaxAutoContinueSource(missionSnapshot, nil)
			payload.MissionAutoContinueConfigured = strings.TrimSpace(payload.MissionAutoContinueSource) != ""
			payload.MissionTokenBudgetTotal = mission.ResolveMissionTokenBudgetTotal(missionSnapshot, nil)
			payload.MissionTokenBudgetSource = mission.MissionTokenBudgetSource(missionSnapshot, nil)
			payload.MissionTokenBudgetConfigured = strings.TrimSpace(payload.MissionTokenBudgetSource) != ""
		}
		if loadedCfg, err := LoadConfig(missionRunConfigRoot(missionRun), ConfigOverrides{}); err == nil {
			cfg = loadedCfg
			haveMissionConfig = true
		}
	}
	if store != nil {
		if latest, err := mission.LatestPromotionAttempt(rundir.PromotionJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err == nil {
			payload.LatestPromotionAttempt = latest
		}
		if latest, err := mission.LatestSavepoint(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err == nil {
			payload.LatestSavepoint = latest
		}
		if repoView, err := buildMissionRepoView(context.Background(), store, WorkspaceInfo{
			WorkspaceID: missionRun.WorkspaceID,
			RepoID:      strings.TrimSpace(missionRun.RepoID),
		}, []*MissionRun{missionRun}); err == nil {
			payload.RepoView = repoView
		}
		payload.PhaseEvaluators = missionRunPhaseEvaluatorSummaries(context.Background(), store, missionRun, missionSnapshot, cfg, haveMissionConfig && missionSnapshot != nil)
		payload.PhaseAutoContinue = missionRunPhaseAutoContinueSummaries(context.Background(), store, missionRun, missionSnapshot)
		payload.Verification = missionVerificationViewForMissionRun(context.Background(), store, missionRun)
	}
	payload.Mission = missionSnapshot
	var phases []missionShowPhase
	if store != nil {
		if current := currentMissionPhase(missionRun); current != nil && strings.TrimSpace(current.RunID) != "" {
			run, err := store.GetRun(context.Background(), current.RunID)
			if err == nil {
				if recovered, recoverErr := supervision.RecoverRunForRead(context.Background(), store, run, readDeps()); recoverErr == nil && recovered != nil {
					run = recovered
				}
				paths := store.PathsForRun(run)
				payload.CurrentProvider = strings.TrimSpace(run.Provider)
				payload.CurrentModel = strings.TrimSpace(run.Model)
				payload.CurrentErrorCode = strings.TrimSpace(run.ErrorCode)
				payload.CurrentErrorMessage = runOutcomeReason(run)
				if stderrTail := readStderrTail(paths.StderrLog, 8); stderrTail != "" && shouldShowStderrTail(BuildEnvelope(run, paths)) {
					payload.CurrentStderrTail = stderrTail
				}
				phases = []missionShowPhase{{
					Name:         current.Name,
					Status:       current.Status,
					RunID:        current.RunID,
					Provider:     strings.TrimSpace(run.Provider),
					Mode:         strings.TrimSpace(run.Mode),
					RuntimeState: strings.TrimSpace(run.RuntimeState),
					TaskState:    strings.TrimSpace(run.TaskState),
					ErrorCode:    payload.CurrentErrorCode,
					ErrorMessage: payload.CurrentErrorMessage,
				}}
			}
		}
	}
	payload.ActionHint = missionShowActionHint(missionRun, phases)
	payload.NextActions = missionNextActions(missionRun)
	payload.ReconciliationSummary = missionRunReconciliationSummary(missionRun, phases)
	return payload
}

func missionRunReconciliationSummary(missionRun *MissionRun, phases []missionShowPhase) string {
	if missionRun == nil || missionRun.Status != schema.MissionRunRunning {
		return ""
	}
	if missionRunFinalizationPending(missionRun) {
		if missionRun.Detached && missionRun.SupervisorPID > 0 {
			return "detached supervisor is reconciling final mission completion"
		}
		return "mission completion is still being reconciled"
	}
	if !missionRun.Detached || missionRun.SupervisorPID <= 0 {
		return ""
	}
	if strings.TrimSpace(missionRun.TransitionState) == schema.MissionTransitionPhaseHandoffPending {
		return "detached supervisor is reconciling phase handoff"
	}
	currentIndex := missionRun.CurrentPhase
	if currentIndex < 0 || currentIndex >= len(phases) {
		return ""
	}
	current := phases[currentIndex]
	if current.Status != schema.PhaseStatusRunning {
		return ""
	}
	switch strings.TrimSpace(current.RuntimeState) {
	case schema.RuntimeInterrupted:
		return "detached supervisor is reconciling the current phase after an interrupted run"
	case schema.RuntimeCompleted:
		if taskState := strings.TrimSpace(current.TaskState); taskState != "" && taskState != schema.TaskDone {
			return "detached supervisor is reconciling the current phase after a terminal follow-up state"
		}
	}
	return ""
}

func missionNextActions(missionRun *MissionRun) []string {
	if missionRun == nil {
		return nil
	}
	id := missionLabelDisplay(missionRun)
	switch missionRun.Status {
	case MissionRunPausedApproval:
		return []string{"orxtr mission approve " + id, `orxtr mission reject ` + id + ` "feedback"`, "orxtr mission abort " + id}
	case MissionRunPausedFindingsRouting:
		return []string{"orxtr mission continue " + id, `orxtr mission reject ` + id + ` "feedback"`, "orxtr mission abort " + id}
	case MissionRunPausedCheckpoint:
		return []string{"orxtr mission continue " + id, "orxtr mission abort " + id}
	case MissionRunPausedDrift:
		return []string{"orxtr mission continue --accept-suggestion " + id, "orxtr mission continue --ignore-drift " + id, "orxtr mission abort " + id}
	case MissionRunPausedSavepoint:
		return []string{"orxtr mission continue " + id, "orxtr mission abort " + id}
	case MissionRunPausedFailure:
		return []string{"orxtr mission continue " + id, "orxtr mission skip " + id, "orxtr mission abort " + id}
	case MissionRunPausedQuota:
		return []string{"orxtr mission continue " + id, "orxtr mission abort " + id}
	case MissionRunRunning:
		if missionRun.Detached && missionRun.SupervisorPID == 0 {
			return []string{"orxtr mission continue " + id}
		}
	case MissionRunCompleted, MissionRunFailed:
		if missionRun.IsolationMode == schema.IsolationWorktree && missionRun.PromotionStatus != schema.PromotionDiscarded && missionRun.PromotionStatus != schema.PromotionPromoted {
			return []string{"orxtr mission stop --cleanup " + id}
		}
	}
	return nil
}

func missionPhaseProgressLine(missionRun *MissionRun) string {
	if missionRun == nil || len(missionRun.Phases) == 0 {
		return ""
	}
	parts := make([]string, 0, len(missionRun.Phases))
	for _, phase := range missionRun.Phases {
		marker := "·"
		switch phase.Status {
		case PhaseStatusCompleted:
			marker = "✔"
		case PhaseStatusFailed:
			marker = "✘"
		case PhaseStatusRunning:
			marker = "▶"
		case PhaseStatusSkipped:
			marker = "↷"
		}
		parts = append(parts, marker+" "+phase.Name)
	}
	return strings.Join(parts, " -> ")
}

func missionWarningHint(warning string) string {
	text := strings.ToLower(strings.TrimSpace(warning))
	switch {
	case strings.Contains(text, "promotion-relevant local changes"):
		return "`git stash` or commit before promoting."
	case strings.Contains(text, "already target branch"):
		return "Use `orxtr mission list` to review."
	case strings.Contains(text, "source workspace is on"):
		return "Switch the source workspace back to the target branch before promoting."
	default:
		return ""
	}
}

func renderMissionRunCompactText(w io.Writer, payload missionRunRenderPayload) {
	missionRun := payload.MissionRun
	if missionRun == nil {
		return
	}
	title := missionLabelDisplay(missionRun)
	if title == "" {
		title = displayPath(missionRun.MissionPath)
	}
	_, _ = fmt.Fprintf(w, "%s - %s\n\n", title, missionRunStatusDisplay(missionRun.Status))
	if payload.ActionHint != "" {
		_, _ = fmt.Fprintf(w, "  -> Next: %s\n", payload.ActionHint)
		for _, action := range payload.NextActions {
			_, _ = fmt.Fprintf(w, "     %s\n", action)
		}
		_, _ = fmt.Fprintln(w)
	}
	current := currentMissionPhase(missionRun)
	phaseText := "-"
	runID := ""
	errCode := payload.CurrentErrorCode
	if current != nil {
		phaseText = fmt.Sprintf("%s (%d/%d)", current.Name, missionRun.CurrentPhase+1, len(missionRun.Phases))
		runID = strings.TrimSpace(current.RunID)
		if errCode == "" {
			errCode = strings.TrimSpace(current.ErrorCode)
		}
	}
	_, _ = fmt.Fprintf(w, "  Phase:    %-24s", phaseText)
	if errCode != "" {
		_, _ = fmt.Fprintf(w, " Error:  %s", errCode)
	}
	_, _ = fmt.Fprintln(w)
	provider := missionShowValue(payload.CurrentProvider, "-")
	if payload.CurrentModel != "" {
		provider += "/" + payload.CurrentModel
	}
	_, _ = fmt.Fprintf(w, "  Provider: %-24s Tokens: %s\n", provider, missionShowValue(renderTokenUsageLine(missionRun.InputTokens, missionRun.OutputTokens, missionRun.TotalTokens, missionRun.TokenUsageReliable), "-"))
	_, _ = fmt.Fprintf(w, "  Elapsed:  %-24s", relativeAge(missionRun.UpdatedAt, timeNow()))
	if runID != "" {
		_, _ = fmt.Fprintf(w, " Run:    %s", runID)
	}
	_, _ = fmt.Fprintln(w)
	if current != nil && current.MaxRuns > 0 {
		_, _ = fmt.Fprintf(w, "  Retry:    %d/%d\n", current.RunCount, current.MaxRuns)
	}
	if payload.LatestSavepoint != nil {
		_, _ = fmt.Fprintf(w, "  Savepoint: %s\n", missionShowSavepointCompactSummary(payload.LatestSavepoint))
	}
	if missionRun.PendingSavepoint != nil {
		_, _ = fmt.Fprintf(w, "  Pending savepoint: %s\n", missionShowPendingSavepointSummary(missionRun.PendingSavepoint))
	}
	for _, warning := range missionRun.Warnings {
		_, _ = fmt.Fprintf(w, "\n  Warning: %s\n", warning)
		if hint := missionWarningHint(warning); hint != "" {
			_, _ = fmt.Fprintf(w, "    -> %s\n", hint)
		}
	}
	if progress := missionPhaseProgressLine(missionRun); progress != "" {
		_, _ = fmt.Fprintf(w, "\n  Phases: %s\n", progress)
	}
}

func missionRunPhaseAutoContinueSummaries(ctx context.Context, store *Store, missionRun *MissionRun, missionSnapshot *Mission) []missionPhaseAutoContinueSummary {
	if missionRun == nil || len(missionRun.Phases) == 0 {
		return nil
	}
	summaries := make([]missionPhaseAutoContinueSummary, 0, len(missionRun.Phases))
	nonEmpty := false
	for i, phase := range missionRun.Phases {
		var phaseDef Phase
		if missionSnapshot != nil && i < len(missionSnapshot.Phases) {
			phaseDef = missionSnapshot.Phases[i]
		}
		var run *RunRecord
		if store != nil && strings.TrimSpace(phase.RunID) != "" {
			loaded, err := store.GetRun(ctx, phase.RunID)
			if err == nil {
				run = loaded
			}
		}
		summary := buildMissionPhaseAutoContinueSummary(missionSnapshot, phaseDef, run)
		if summary.PhaseName == "" {
			summary.PhaseName = phase.Name
		}
		if summary.Enabled {
			nonEmpty = true
		}
		summaries = append(summaries, summary)
	}
	if !nonEmpty && missionSnapshot != nil && missionSnapshot.MaxAutoContinue > 0 {
		return summaries
	}
	if !nonEmpty {
		return nil
	}
	return summaries
}

func missionRunPhaseEvaluatorSummaries(ctx context.Context, store *Store, missionRun *MissionRun, missionSnapshot *Mission, cfg Config, haveConfig bool) []missionPhaseEvaluatorSummary {
	if store == nil || missionRun == nil || len(missionRun.Phases) == 0 {
		return nil
	}
	summaries := make([]missionPhaseEvaluatorSummary, 0, len(missionRun.Phases))
	nonEmpty := false
	for i, phase := range missionRun.Phases {
		var phaseDef Phase
		if missionSnapshot != nil && i < len(missionSnapshot.Phases) {
			phaseDef = missionSnapshot.Phases[i]
		}
		summary := missionRunPhaseEvaluatorSummary(ctx, store, phase, phaseDef, missionSnapshot, cfg, haveConfig)
		if strings.TrimSpace(summary.Summary) != "" || strings.TrimSpace(summary.ConfiguredSummary) != "" {
			nonEmpty = true
		}
		summaries = append(summaries, summary)
	}
	if !nonEmpty {
		return nil
	}
	return summaries
}

func missionRunPhaseEvaluatorSummary(ctx context.Context, store *Store, phase PhaseStatus, phaseDef Phase, missionSnapshot *Mission, cfg Config, haveConfig bool) missionPhaseEvaluatorSummary {
	summary := missionPhaseEvaluatorSummary{PhaseName: phase.Name}
	storedResolution := false
	if resolution := missionEvaluatorViewForStoredPhase(phase); resolution != nil {
		summary.Resolution = resolution
		summary.ConfiguredSummary = resolution.Summary
		storedResolution = true
	} else if haveConfig {
		resolution := missionEvaluatorViewForPhase(cfg, missionSnapshot, phaseDef, nil)
		summary.Resolution = &resolution
		summary.ConfiguredSummary = resolution.Summary
	}
	if phase.HasDiagnosticSummary() {
		summary.Summary = summarizePhaseDiagnosticSummary(phase)
		if phase.FailureTriage != nil {
			summary.LatestType = "failure_triage_assessment"
			summary.LatestResponse = strings.TrimSpace(phase.FailureTriage.Response)
			summary.LatestConfidence = phase.FailureTriage.Confidence
			summary.FailureTriages = 1
		} else if phase.StallRecovery != nil {
			summary.LatestType = "stall_recovery_assessment"
			summary.LatestResponse = strings.TrimSpace(phase.StallRecovery.Response)
			summary.LatestConfidence = phase.StallRecovery.Confidence
		} else if phase.InlineIntervention != nil {
			summary.LatestType = "inline_intervention"
			summary.LatestResponse = strings.TrimSpace(phase.InlineIntervention.ActionTaken)
		}
		return summary
	}
	if store == nil || strings.TrimSpace(phase.RunID) == "" {
		return summary
	}
	run, err := store.GetRun(ctx, phase.RunID)
	if err != nil {
		return summary
	}
	if !storedResolution && haveConfig {
		resolution := missionEvaluatorViewForPhase(cfg, missionSnapshot, phaseDef, run)
		summary.Resolution = &resolution
		summary.ConfiguredSummary = resolution.Summary
	}
	lineage, err := decisionLineage(ctx, store, run)
	if err != nil || len(lineage) == 0 {
		lineage = []*RunRecord{run}
	}

	var latestPhaseCompletion *SupervisoryDecision
	var latestQualityGate *SupervisoryDecision
	var latestReviewFindingsRouting *SupervisoryDecision
	var latestPostRun *SupervisoryDecision
	var latestGateTriage *SupervisoryDecision
	var latestFailureTriage *SupervisoryDecision

	for _, chainRun := range lineage {
		decisions, err := mission.ReadDecisions(store.PathsForRun(chainRun).DecisionsJSONL)
		if err != nil {
			continue
		}
		for i := range decisions {
			decision := decisions[i]
			switch {
			case decision.Type == "phase_completion_assessment":
				decisionCopy := decision
				latestPhaseCompletion = &decisionCopy
				summary.PhaseCompletionChecked = true
			case decision.Type == "phase_quality_gate":
				decisionCopy := decision
				latestQualityGate = &decisionCopy
			case decision.Type == "review_findings_routing":
				decisionCopy := decision
				latestReviewFindingsRouting = &decisionCopy
			case decision.Type == "post_run_assessment" && decision.Response == "evaluator_post_run_assessed":
				decisionCopy := decision
				latestPostRun = &decisionCopy
				summary.PostRunAssessments++
			case decision.Type == "gate_failure_triage":
				decisionCopy := decision
				latestGateTriage = &decisionCopy
				summary.GateTriages++
			case decision.Type == "failure_triage_assessment" && decision.PolicyRef == "evaluator.failure_triage":
				decisionCopy := decision
				latestFailureTriage = &decisionCopy
				summary.FailureTriages++
			}
			if decision.Response == "auto_continued" && decision.PolicyRef == "evaluator.post_run" && chainRun.Result != nil {
				summary.AutoResolvedQuestions += len(chainRun.Result.Questions)
			}
		}
	}

	switch {
	case latestReviewFindingsRouting != nil:
		summary.LatestType = latestReviewFindingsRouting.Type
		summary.LatestResponse = latestReviewFindingsRouting.Response
		summary.LatestModel = latestReviewFindingsRouting.EvaluatorModel
		summary.LatestConfidence = latestReviewFindingsRouting.Confidence
		if latestPhaseCompletion != nil {
			summary.PhaseCompletionProceed = parsePhaseCompletionProceed(latestPhaseCompletion.Assessment)
			summary.Summary = summarizePhaseCompletionEvaluator(*latestPhaseCompletion, summary.PhaseCompletionProceed, latestReviewFindingsRouting)
		} else {
			summary.Summary = summarizeReviewFindingsRouting(*latestReviewFindingsRouting)
		}
	case latestPhaseCompletion != nil:
		latest := latestPhaseCompletion
		if latestQualityGate != nil {
			latest = latestQualityGate
		}
		summary.LatestType = latest.Type
		summary.LatestResponse = latest.Response
		summary.LatestModel = latest.EvaluatorModel
		summary.LatestConfidence = latest.Confidence
		summary.PhaseCompletionProceed = parsePhaseCompletionProceed(latestPhaseCompletion.Assessment)
		summary.Summary = summarizePhaseCompletionEvaluator(*latestPhaseCompletion, summary.PhaseCompletionProceed, nil)
		if latestQualityGate != nil {
			summary.Summary = summary.Summary + "; " + summarizeQualityGate(*latestQualityGate)
		}
	case latestFailureTriage != nil:
		summary.LatestType = latestFailureTriage.Type
		summary.LatestResponse = latestFailureTriage.Response
		summary.LatestModel = latestFailureTriage.EvaluatorModel
		summary.LatestConfidence = latestFailureTriage.Confidence
		summary.Summary = summarizeFailureTriageEvaluator(*latestFailureTriage)
	case summary.PostRunAssessments > 0:
		if latestPostRun != nil {
			summary.LatestType = latestPostRun.Type
			summary.LatestResponse = latestPostRun.Response
			summary.LatestModel = latestPostRun.EvaluatorModel
			summary.LatestConfidence = latestPostRun.Confidence
		}
		summary.Summary = summarizePostRunEvaluator(summary.PostRunAssessments, summary.AutoResolvedQuestions, summary.GateTriages)
	case summary.GateTriages > 0:
		if latestGateTriage != nil {
			summary.LatestType = latestGateTriage.Type
			summary.LatestResponse = latestGateTriage.Response
			summary.LatestModel = latestGateTriage.EvaluatorModel
			summary.LatestConfidence = latestGateTriage.Confidence
		}
		summary.Summary = pluralize(summary.GateTriages, "gate triage", "gate triages")
	}
	return summary
}

func summarizeFailureTriageEvaluator(decision SupervisoryDecision) string {
	response := strings.TrimSpace(decision.Response)
	if response == "" {
		response = "pause"
	}
	parts := []string{"failure triage recommended " + response}
	if decision.Confidence > 0 {
		parts = append(parts, fmt.Sprintf("confidence: %.2f", decision.Confidence))
	}
	if detail := strings.TrimSpace(decision.Detail); detail != "" {
		parts = append(parts, detail)
	}
	if decision.FallbackUsed {
		parts = append(parts, "fallback")
	}
	return strings.Join(parts, ", ")
}

func summarizePhaseDiagnosticSummary(phase PhaseStatus) string {
	parts := make([]string, 0, 3)
	if phase.FailureTriage != nil {
		parts = append(parts, "failure triage: "+strings.TrimSpace(phase.FailureTriage.Response))
	}
	if phase.StallRecovery != nil {
		parts = append(parts, "stall recovery: "+strings.TrimSpace(phase.StallRecovery.Response))
	}
	if phase.InlineIntervention != nil {
		parts = append(parts, "inline intervention: "+strings.TrimSpace(phase.InlineIntervention.ActionTaken))
	}
	if len(parts) == 0 && strings.TrimSpace(phase.FailureSummary) != "" {
		return strings.TrimSpace(phase.FailureSummary)
	}
	return strings.Join(parts, "; ")
}

func summarizePhaseCompletionEvaluator(decision SupervisoryDecision, proceed *bool, routing *SupervisoryDecision) string {
	parts := make([]string, 0, 2)
	if decision.Confidence > 0 {
		parts = append(parts, fmt.Sprintf("confidence: %.2f", decision.Confidence))
	}
	if proceed != nil {
		parts = append(parts, fmt.Sprintf("proceed: %s", yesNo(*proceed)))
	}
	if len(parts) == 0 {
		if routing == nil {
			return "phase completion assessed"
		}
		return "phase completion assessed; " + summarizeReviewFindingsRouting(*routing)
	}
	summary := "phase completion assessed (" + strings.Join(parts, ", ") + ")"
	if routing == nil {
		return summary
	}
	return summary + "; " + summarizeReviewFindingsRouting(*routing)
}

func summarizeReviewFindingsRouting(decision SupervisoryDecision) string {
	switch decision.Response {
	case "auto_advance":
		return "review findings auto-advanced"
	case "manual_routing_required":
		return "review findings require manual routing"
	default:
		return "review findings routed"
	}
}

func summarizeQualityGate(decision SupervisoryDecision) string {
	switch decision.Response {
	case "auto_approve":
		return "quality gate auto-approved"
	case "auto_recover":
		return "quality gate auto-recovered into fix"
	case "human_approval":
		return "quality gate requires human approval"
	case "fallback_human_approval":
		return "quality gate fell back to human approval"
	default:
		return "quality gate evaluated"
	}
}

func summarizePhaseProviderVerdicts(verdicts []PhaseArtifactVerdictStatus) string {
	if len(verdicts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(verdicts))
	for i, verdict := range verdicts {
		if i == 2 {
			parts = append(parts, fmt.Sprintf("+%d more", len(verdicts)-i))
			break
		}
		label := strings.TrimSpace(verdict.Artifact)
		if label == "" {
			label = "artifact"
		}
		part := label + " " + strings.TrimSpace(verdict.Status)
		if summary := strings.TrimSpace(verdict.Summary); summary != "" {
			part += " (" + summarizeInline(summary, 60) + ")"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func summarizePhaseRoutingOutcome(outcome *PhaseRoutingOutcome) string {
	if outcome == nil {
		return ""
	}
	action := strings.TrimSpace(outcome.Action)
	if action == "" {
		return ""
	}
	switch action {
	case schema.PhaseOnInsufficientRework:
		action = "rework"
		if target := strings.TrimSpace(outcome.TargetPhase); target != "" {
			action += " -> " + target
		}
	case schema.PhaseRoutingActionPause:
		action = "pause"
	case schema.PhaseOnInsufficientAccept:
		action = "accept_with_warning"
	case schema.PhaseOnInsufficientDiscard:
		action = "discard"
	case schema.PhaseOnInsufficientStop:
		action = "stop"
	}
	if source := strings.TrimSpace(outcome.Source); source != "" {
		action += " via " + source
	}
	if artifact := strings.TrimSpace(outcome.ProviderVerdictArtifact); artifact != "" {
		status := strings.TrimSpace(outcome.ProviderVerdictStatus)
		if status == "" {
			action += " [" + artifact + "]"
		} else {
			action += " [" + artifact + " " + status + "]"
		}
	}
	if blockedCode := strings.TrimSpace(outcome.BlockedCode); blockedCode != "" {
		action += " {" + blockedCode + "}"
	}
	if outcome.AutoRerouteLimit > 0 {
		count := outcome.AutoRerouteCount
		if count < 0 {
			count = 0
		}
		action += fmt.Sprintf(" [auto-reroute %d/%d]", count, outcome.AutoRerouteLimit)
	}
	if reason := strings.TrimSpace(outcome.AutomationBlockedReason); reason != "" {
		action += " (" + summarizeInline(reason, 80) + ")"
	}
	return action
}

func summarizePostRunEvaluator(assessments, autoResolvedQuestions, gateTriages int) string {
	parts := []string{pluralize(assessments, "post-run assessment", "post-run assessments")}
	if autoResolvedQuestions > 0 {
		parts = append(parts, pluralize(autoResolvedQuestions, "auto-answered question", "auto-answered questions"))
	}
	if gateTriages > 0 {
		parts = append(parts, pluralize(gateTriages, "gate triage", "gate triages"))
	}
	return strings.Join(parts, ", ")
}

func parsePhaseCompletionProceed(raw json.RawMessage) *bool {
	if len(raw) == 0 {
		return nil
	}
	var payload struct {
		Proceed *bool `json:"proceed"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	return payload.Proceed
}

func pluralize(count int, singular, plural string) string {
	if count == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", count, plural)
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func promotionAttemptSummary(attempt *PromotionAttempt) string {
	if attempt == nil {
		return ""
	}
	parts := []string{fmt.Sprintf("#%d", attempt.Seq)}
	if strategy := strings.TrimSpace(attempt.Strategy); strategy != "" {
		parts = append(parts, promotionStrategyDisplay(strategy))
	}
	switch {
	case strings.TrimSpace(attempt.FinalCommit) != "":
		parts = append(parts, "promoted "+shortCommitID(attempt.FinalCommit))
	case !attempt.MergeSucceeded || !attempt.VerificationPassed:
		parts = append(parts, "blocked")
	default:
		parts = append(parts, "verified")
	}
	if reason := strings.TrimSpace(attempt.BlockingReason); reason != "" {
		parts = append(parts, "("+summarizeInline(reason, 80)+")")
	}
	return strings.Join(parts, " ")
}

func promotionAttemptDetailLines(attempt *PromotionAttempt) []string {
	if attempt == nil {
		return nil
	}
	lines := make([]string, 0, 4)
	if summary := strings.TrimSpace(attempt.ConflictSummary); summary != "" {
		lines = append(lines, "conflict summary: "+summary)
	}
	if len(attempt.ConflictPaths) > 0 {
		lines = append(lines, "conflict paths: "+strings.Join(attempt.ConflictPaths, ", "))
	}
	for _, sibling := range attempt.ConflictSiblings {
		if strings.TrimSpace(sibling.MissionRunID) == "" {
			continue
		}
		line := "likely sibling mission: " + sibling.MissionRunID
		if strings.TrimSpace(sibling.PromotedAt) != "" {
			line += " promoted " + relativeAge(sibling.PromotedAt, timeNow())
		}
		if len(sibling.MatchedPaths) > 0 {
			line += " touched " + strings.Join(sibling.MatchedPaths, ", ")
		}
		lines = append(lines, line)
	}
	return lines
}

func shortCommitID(commit string) string {
	commit = strings.TrimSpace(commit)
	if len(commit) <= 12 {
		return commit
	}
	return commit[:12]
}

func (a *App) renderMissionRuns(items []missionRunListItem, jsonOut bool, verbose bool) {
	if jsonOut {
		_ = json.NewEncoder(a.stdout).Encode(items)
		return
	}
	view := buildMissionRunListTextView(items, verbose)
	if view.Empty {
		_, _ = fmt.Fprintln(a.stdout, "no mission runs found")
		return
	}
	_, _ = fmt.Fprintf(a.stdout, "  %-20s  %-16s  %-20s  %-8s  %s\n", "LABEL", "STATUS", "PHASE", "ELAPSED", "PROVIDER")
	for _, row := range view.Rows {
		_, _ = fmt.Fprintf(a.stdout, "  %-20s  %-16s  %-20s  %-8s  %s\n", row.Label, row.Status, row.Phase, row.Elapsed, row.Provider)
		if verbose && len(row.Meta) > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  %s\n", a.style.Dim("         "+strings.Join(row.Meta, "   ")))
		}
	}
}

func buildMissionRunListTextView(items []missionRunListItem, verbose bool) missionRunListTextView {
	if len(items) == 0 {
		return missionRunListTextView{Empty: true}
	}
	rows := make([]missionRunListTextRow, 0, len(items))
	for _, item := range items {
		run := item.MissionRun
		if run == nil {
			continue
		}
		phase := "-"
		if current := currentMissionPhase(run); current != nil {
			phase = fmt.Sprintf("%d/%d %s", run.CurrentPhase+1, len(run.Phases), current.Name)
		}
		provider := "-"
		if strings.TrimSpace(item.ExecutionProvider) != "" {
			provider = item.ExecutionProvider
			if strings.TrimSpace(item.ExecutionModel) != "" {
				provider += "/" + item.ExecutionModel
			}
		}
		rows = append(rows, missionRunListTextRow{
			Label:    summarizeInline(missionLabelDisplay(run), 20),
			Status:   summarizeInline(missionRunStatusDisplay(run.Status), 16),
			Phase:    summarizeInline(phase, 20),
			Elapsed:  relativeAge(run.UpdatedAt, timeNow()),
			Provider: summarizeInline(provider, 20),
			Meta:     missionRunListMeta(item, verbose),
		})
	}
	if len(rows) == 0 {
		return missionRunListTextView{Empty: true}
	}
	return missionRunListTextView{Rows: rows}
}

func buildMissionRunListScreenPage(view missionRunListTextView, verbose bool) screenInteractivePage {
	if view.Empty {
		return screenInteractivePage{
			Title:       "Mission list",
			BodyTitle:   "Mission runs",
			BodyLines:   []string{"no mission runs found"},
			FooterTitle: "Close",
			FooterLines: screenDismissFooter(true),
		}
	}
	body := make([]string, 0, len(view.Rows)*2)
	for _, row := range view.Rows {
		body = append(body, fmt.Sprintf("%-20s  %-16s  %-20s  %-8s  %s", row.Label, row.Status, row.Phase, row.Elapsed, row.Provider))
		if verbose && len(row.Meta) > 0 {
			body = append(body, "  "+strings.Join(row.Meta, "   "))
		}
	}
	return screenInteractivePage{
		Title:        "Mission list",
		SummaryTitle: "Overview",
		SummaryLines: []string{fmt.Sprintf("count: %d", len(view.Rows))},
		BodyTitle:    "Mission runs",
		BodyLines:    body,
		FooterTitle:  "Close",
		FooterLines:  screenDismissFooter(true),
	}
}

func missionRunListItems(repoView *missionrun.RepoView, runs []*MissionRun) []missionRunListItem {
	if repoView == nil || len(repoView.Runs) == 0 {
		items := make([]missionRunListItem, 0, len(runs))
		for _, run := range runs {
			if run == nil {
				continue
			}
			items = append(items, missionRunListItem{MissionRun: run})
		}
		return items
	}
	byID := make(map[string]missionrun.RepoMissionRunView, len(repoView.Runs))
	for _, run := range repoView.Runs {
		byID[strings.TrimSpace(run.MissionRunID)] = run
	}
	items := make([]missionRunListItem, 0, len(runs))
	for _, run := range runs {
		if run == nil {
			continue
		}
		item := missionRunListItem{MissionRun: run}
		if repoRun, ok := byID[strings.TrimSpace(run.MissionRunID)]; ok {
			item.ExecutionWorktreeState = repoRun.ExecutionWorktreeState
			item.ManagedWorktrees = repoRun.ManagedWorktrees
			item.LatestPromotionAttempt = repoRun.LatestPromotionAttempt
		}
		items = append(items, item)
	}
	return items
}

func missionRunListMeta(item missionRunListItem, verbose bool) []string {
	run := item.MissionRun
	if run == nil {
		return nil
	}
	if !verbose {
		return nil
	}
	meta := make([]string, 0, 7)
	if strings.TrimSpace(item.ExecutionProvider) != "" {
		execution := "provider: " + item.ExecutionProvider
		if strings.TrimSpace(item.ExecutionModel) != "" {
			execution += "   model: " + item.ExecutionModel
		}
		if strings.TrimSpace(item.ExecutionEffort) != "" {
			execution += "   effort: " + item.ExecutionEffort
		}
		meta = append(meta, execution)
	}
	if run.IsolationMode != "" && run.IsolationMode != schema.IsolationInPlace {
		meta = append(meta, "isolation: "+run.IsolationMode)
	}
	if run.TargetBranch != "" {
		meta = append(meta, "target: "+run.TargetBranch)
	}
	if run.CandidateBranch != "" {
		meta = append(meta, "candidate: "+run.CandidateBranch)
	}
	if run.ExecutionWorkspaceRoot != "" && run.ExecutionWorkspaceRoot != run.SourceWorkspaceRoot {
		meta = append(meta, "exec: "+displayPath(run.ExecutionWorkspaceRoot))
	}
	if item.ExecutionWorktreeState != "" {
		meta = append(meta, "worktree: "+item.ExecutionWorktreeState)
	}
	if run.PromotionStatus != "" {
		meta = append(meta, "promotion: "+promotionStatusDisplay(run.PromotionStatus))
	}
	if item.LatestPromotionAttempt != nil {
		meta = append(meta, "attempt: "+promotionAttemptSummary(item.LatestPromotionAttempt))
	}
	for _, worktree := range item.ManagedWorktrees {
		if worktree.Kind != "trial" {
			continue
		}
		meta = append(meta, "trial: "+worktree.State)
		break
	}
	return meta
}

func renderRepoViewSection(w io.Writer, s boldStyler, repoView *missionrun.RepoView, currentMissionRunID string) {
	if repoView == nil || len(repoView.TargetBranches) == 0 {
		return
	}
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Related Missions")
	for _, group := range repoView.TargetBranches {
		target := strings.TrimSpace(group.TargetBranch)
		if target == "" {
			target = "(no target branch)"
		}
		_, _ = fmt.Fprintf(w, "  %s  %s\n", s.Bold("target:"), target)
		for _, run := range group.Runs {
			line := "  - " + run.MissionRunID + " " + missionRunStatusDisplay(run.Status)
			if run.MissionRunID == strings.TrimSpace(currentMissionRunID) {
				line += " [current]"
			}
			if run.PromotionStatus != "" {
				line += " promotion=" + promotionStatusDisplay(run.PromotionStatus)
			}
			if run.ExecutionWorktreeState != "" {
				line += " worktree=" + run.ExecutionWorktreeState
			}
			_, _ = fmt.Fprintln(w, line)
			meta := make([]string, 0, 3)
			if run.CandidateBranch != "" {
				meta = append(meta, "candidate="+run.CandidateBranch)
			}
			if run.ExecutionWorkspaceRoot != "" {
				meta = append(meta, "exec="+displayPath(run.ExecutionWorkspaceRoot))
			}
			if run.LatestPromotionAttempt != nil {
				meta = append(meta, "attempt="+promotionAttemptSummary(run.LatestPromotionAttempt))
			}
			for _, worktree := range run.ManagedWorktrees {
				if worktree.Kind == "trial" {
					meta = append(meta, "trial="+worktree.State+" "+displayPath(worktree.Path))
				}
			}
			if len(meta) > 0 {
				_, _ = fmt.Fprintf(w, "    %s\n", strings.Join(meta, "   "))
			}
		}
	}
}

func missionPromotionSummary(run *MissionRun) string {
	if run == nil {
		return ""
	}
	summary := promotionStatusDisplay(run.PromotionStatus)
	if summary == "" {
		return ""
	}
	if reason := strings.TrimSpace(run.PromotionBlockedReason); reason != "" {
		if strings.TrimSpace(run.PromotionStatus) == schema.PromotionBlocked {
			summary += " - " + summarizeInline(reason, 80)
		} else {
			summary += " (" + summarizeInline(reason, 80) + ")"
		}
	}
	switch strings.TrimSpace(run.PromotionBlockedCode) {
	case schema.PromotionBlockedCodeSourceWorkspaceDirty:
		summary += " [clean the source workspace and retry integration]"
	case schema.PromotionBlockedCodeSourceWorkspaceBranchMismatch:
		summary += " [switch the source workspace back to the target branch and retry integration]"
	case schema.PromotionBlockedCodeRebaseConflict:
		summary += " [the candidate worktree is clean; the conflict happened while rebasing onto an updated target branch]"
	case schema.PromotionBlockedCodeVerificationFailure:
		summary += " [integrated verification failed after merge or rebase; inspect the gate output before retrying]"
	case schema.PromotionBlockedCodeTargetHeadDrift:
		summary += " [the target branch moved during promotion; retry once the branch stabilizes]"
	case schema.PromotionBlockedCodeMergeConflict:
		summary += " [the trial merge hit conflicts; resolve them manually or rerun after narrowing the overlap]"
	}
	return summary
}

func missionRecoveryReasonSummary(reason string) string {
	switch strings.TrimSpace(reason) {
	case schema.MissionRecoveryReasonStaleSupervisorHandoff:
		return "stale detached supervisor handoff was recovered"
	case schema.MissionRecoveryReasonFailedPhaseRun:
		return "current phase run reached a terminal failure during read recovery"
	case schema.MissionRecoveryReasonInterruptedPhaseRun:
		return "current phase run was recovered from an interrupted or inactive state"
	case schema.MissionRecoveryReasonMissingPhaseRunRecord:
		return "current phase run record was missing during read recovery"
	case schema.MissionRecoveryReasonRecoveryMissionAdopted:
		return "parent mission absorbed a completed recovery mission result"
	default:
		return strings.TrimSpace(reason)
	}
}

func missionTransitionStateSummary(state string, updatedAt string) string {
	switch strings.TrimSpace(state) {
	case schema.MissionTransitionPhaseHandoffPending:
		if strings.TrimSpace(updatedAt) != "" {
			return fmt.Sprintf("phase handoff pending since %s", updatedAt)
		}
		return "phase handoff pending"
	default:
		return strings.TrimSpace(state)
	}
}

func currentMissionPhase(missionRun *MissionRun) *PhaseStatus {
	if missionRun == nil || missionRun.CurrentPhase < 0 || missionRun.CurrentPhase >= len(missionRun.Phases) {
		return nil
	}
	return &missionRun.Phases[missionRun.CurrentPhase]
}

func missionRunStatusSummary(missionRun *MissionRun) string {
	if missionRun == nil {
		return ""
	}
	summary := missionRunStatusDisplay(missionRun.Status)
	current := currentMissionPhase(missionRun)
	if current == nil {
		return summary
	}
	if strings.TrimSpace(missionRun.TransitionState) == schema.MissionTransitionPhaseHandoffPending && phaseStatusCompletedOrSkipped(current) {
		nextIndex := runningMissionResumeIndexForRead(missionRun)
		if nextIndex > missionRun.CurrentPhase && nextIndex < len(missionRun.Phases) {
			next := missionRun.Phases[nextIndex]
			return fmt.Sprintf("%s (phase %d/%d %q completed, handoff to %q pending)", summary, missionRun.CurrentPhase+1, len(missionRun.Phases), current.Name, next.Name)
		}
		return fmt.Sprintf("%s (phase %d/%d %q completed, handoff pending)", summary, missionRun.CurrentPhase+1, len(missionRun.Phases), current.Name)
	}
	if missionRunFinalizationPending(missionRun) {
		return fmt.Sprintf("%s (phase %d/%d %q completed, finalization pending)", summary, missionRun.CurrentPhase+1, len(missionRun.Phases), current.Name)
	}
	return fmt.Sprintf("%s (phase %d/%d %q)", summary, missionRun.CurrentPhase+1, len(missionRun.Phases), current.Name)
}

func missionRunFinalizationPending(missionRun *MissionRun) bool {
	if missionRun == nil || missionRun.Status != schema.MissionRunRunning || len(missionRun.Phases) == 0 {
		return false
	}
	if runningMissionResumeIndexForRead(missionRun) != len(missionRun.Phases) {
		return false
	}
	return phaseStatusCompletedOrSkipped(currentMissionPhase(missionRun))
}

func renderTokenUsageLine(input, output, total int, reliable bool) string {
	if input <= 0 && output <= 0 && total <= 0 {
		return ""
	}
	line := fmt.Sprintf("in=%d out=%d", input, output)
	if total > 0 {
		line += fmt.Sprintf(" total=%d", total)
	}
	if !reliable {
		line += " partial"
	}
	return line
}

func renderTokenBudgetLine(limit, remaining int, status, reason string) string {
	if limit <= 0 {
		return ""
	}
	line := fmt.Sprintf("%s limit · %s remaining", formatCount(limit), tokenBudgetRemainingText(remaining, status))
	if note := tokenBudgetDisplayNote(status, reason); note != "" {
		line += " (" + note + ")"
	}
	return line
}

func renderMissionQuotaLine(missionRun *schema.MissionRun) string {
	if missionRun == nil || len(missionRun.QuotaSnapshots) == 0 {
		return ""
	}
	parts := make([]string, 0, len(missionRun.QuotaSnapshots)+3)
	if providerName := strings.TrimSpace(missionRun.QuotaProvider); providerName != "" {
		parts = append(parts, providerName)
	}
	for _, windowName := range []string{schema.QuotaWindowSession, schema.QuotaWindowWeekly} {
		label := windowName + "=---"
		for _, snapshot := range missionRun.QuotaSnapshots {
			if strings.TrimSpace(snapshot.Window) != windowName {
				continue
			}
			if snapshot.Reliable {
				label = fmt.Sprintf("%s=%d%%", windowName, snapshot.RemainingPercent)
			}
			if reset := strings.TrimSpace(snapshot.ResetsAt); reset != "" {
				label += " reset=" + reset
			}
			break
		}
		parts = append(parts, label)
	}
	if status := strings.TrimSpace(missionRun.QuotaStatus); status != "" && status != schema.QuotaStatusWithin {
		parts = append(parts, status)
	}
	if action := strings.TrimSpace(missionRun.QuotaAction); action != "" {
		parts = append(parts, "action="+action)
	}
	return strings.Join(parts, " ")
}

func renderAutoIterationSummary(state *schema.AutoIterationState) string {
	if state == nil {
		return ""
	}
	if state.EventCount <= 0 && state.EventLimit <= 0 && strings.TrimSpace(state.LastStopReason) == "" {
		return ""
	}
	line := fmt.Sprintf("%d events", state.EventCount)
	if state.EventLimit > 0 {
		line = fmt.Sprintf("%d/%d events", state.EventCount, state.EventLimit)
	}
	if breakdown := autoIterationBreakdownSummary(state); breakdown != "" {
		line += " (" + breakdown + ")"
	}
	if reason := strings.TrimSpace(state.LastStopReason); reason != "" {
		line += " [" + reason + "]"
	}
	return line
}

func renderAutoIterationTokens(state *schema.AutoIterationState) string {
	if state == nil {
		return ""
	}
	usage := renderTokenUsageLine(state.InputTokens, state.OutputTokens, state.TotalTokens, state.TokenUsageReliable)
	if usage == "" {
		if state.TokenCeiling <= 0 {
			return ""
		}
		usage = "total=0"
	}
	if state.TokenCeiling > 0 {
		usage += fmt.Sprintf(" ceiling=%d", state.TokenCeiling)
	}
	return usage
}

func autoIterationBreakdownSummary(state *schema.AutoIterationState) string {
	if state == nil || len(state.Breakdown) == 0 {
		return ""
	}
	totals := map[string]int{}
	for _, item := range state.Breakdown {
		if item.Count <= 0 {
			continue
		}
		totals[item.Mechanism] += item.Count
	}
	parts := make([]string, 0, 3)
	for _, mechanism := range []string{
		schema.AutoIterationMechanismProviderContinuation,
		schema.AutoIterationMechanismGateRetry,
		schema.AutoIterationMechanismPhaseReroute,
	} {
		if totals[mechanism] <= 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %d", autoIterationMechanismLabel(mechanism), totals[mechanism]))
	}
	return strings.Join(parts, ", ")
}

func autoIterationMechanismLabel(mechanism string) string {
	switch strings.TrimSpace(mechanism) {
	case schema.AutoIterationMechanismProviderContinuation:
		return "provider continuation"
	case schema.AutoIterationMechanismGateRetry:
		return "gate retry"
	case schema.AutoIterationMechanismPhaseReroute:
		return "phase reroute"
	default:
		return strings.TrimSpace(mechanism)
	}
}

func renderEvaluatorHealthLine(health *schema.EvaluatorHealthStatus) string {
	if health == nil {
		return ""
	}
	status := strings.TrimSpace(health.Status)
	if status == "" {
		status = schema.EvaluatorHealthHealthy
	}
	line := status
	if health.ConsecutiveFallbacks > 0 {
		line += fmt.Sprintf(" fallback_streak=%d", health.ConsecutiveFallbacks)
	}
	if reason := strings.TrimSpace(health.LastFallbackReason); reason != "" {
		line += " (" + reason + ")"
	} else if kind := strings.TrimSpace(health.LastFallbackType); kind != "" {
		line += " (" + kind + ")"
	}
	return line
}

func missionRunDetachedSummary(missionRun *MissionRun) string {
	if missionRun == nil || !missionRun.Detached {
		return "no"
	}
	if missionRun.SupervisorPID > 0 {
		return fmt.Sprintf("yes (supervisor pid %d)", missionRun.SupervisorPID)
	}
	if missionRun.Status == MissionRunRunning {
		return "yes (supervisor not running; use `orxtr mission continue` to restart)"
	}
	return "yes (idle)"
}

func missionArtifactLines(store *Store, missionRun *MissionRun) []string {
	if store == nil || missionRun == nil {
		return nil
	}
	lines := make([]string, 0)
	snapshot, _ := loadMissionSnapshotForMissionRun(store, missionRun)
	for _, artifact := range missionArtifactsForRun(context.Background(), store, missionRun, snapshot) {
		lines = append(lines, fmt.Sprintf("%s - %s", artifact.Name, displayPath(artifact.Path)))
	}
	return lines
}

func renderMissionVerificationSection(w io.Writer, s boldStyler, summary string, results []VerificationGateResult, view *missionVerificationView) {
	if len(results) == 0 {
		return
	}
	_, _ = fmt.Fprintln(w, "Verification")
	rawStatus := missionVerificationStatus(results)
	_, _ = fmt.Fprintf(w, "  %s  %s\n", s.Bold("status:"), rawStatus)
	showEffective := false
	if view != nil {
		showEffective = strings.TrimSpace(view.EffectiveStatus) != "" && strings.TrimSpace(view.EffectiveStatus) != rawStatus
		if showEffective {
			_, _ = fmt.Fprintf(w, "  %s  %s\n", s.Bold("effective_status:"), view.EffectiveStatus)
		}
		if showEffective || len(view.Triage) > 0 {
			if strings.TrimSpace(view.LatestResponse) != "" {
				_, _ = fmt.Fprintf(w, "  %s  %s\n", s.Bold("latest_response:"), view.LatestResponse)
			}
			if strings.TrimSpace(view.EffectiveSummary) != "" {
				writeLabeledBlock(w, s, "effective_summary:", view.EffectiveSummary)
			}
			for _, triage := range view.Triage {
				line := fmt.Sprintf("  %s  %s", s.Bold("triage:"), triage.Name)
				if triage.FailureType != "" {
					line += " [" + triage.FailureType + "]"
				}
				if triage.RecommendedAction != "" {
					line += " action=" + triage.RecommendedAction
				}
				if triage.Confidence > 0 {
					line += fmt.Sprintf(" confidence=%.2f", triage.Confidence)
				}
				_, _ = fmt.Fprintln(w, line)
				if triage.Diagnosis != "" {
					writeLabeledBlock(w, s, "diagnosis:", triage.Diagnosis)
				}
			}
		}
	}
	if strings.TrimSpace(summary) != "" {
		label := "summary:"
		if showEffective || (view != nil && len(view.Triage) > 0) {
			label = "raw_summary:"
		}
		writeLabeledBlock(w, s, label, summary)
	}
	for _, result := range results {
		state := "PASS"
		if result.Skipped {
			state = "SKIP"
		} else if !result.Passed {
			state = "FAIL"
		}
		line := fmt.Sprintf("  %s  %s [%s]", s.Bold("gate:"), result.Name, state)
		if !result.Skipped {
			line += fmt.Sprintf(" exit=%d", result.ExitCode)
		}
		if result.FailureAction != "" {
			line += " action=" + result.FailureAction
		}
		if result.Class != "" {
			line += " class=" + result.Class
		}
		if strings.TrimSpace(result.Precondition) != "" {
			line += " precondition=" + strings.TrimSpace(result.Precondition)
		}
		_, _ = fmt.Fprintln(w, line)
		if strings.TrimSpace(result.SkipReason) != "" {
			writeLabeledBlock(w, s, "skip_reason:", result.SkipReason)
		}
		if strings.TrimSpace(result.Output) != "" {
			writeLabeledBlock(w, s, "output:", result.Output)
		}
	}
}

func shouldRenderMissionVerificationForRun(envelope RunEnvelope, missionRun *MissionRun) bool {
	if missionRun == nil || len(missionRun.VerificationResults) == 0 {
		return false
	}
	if strings.TrimSpace(envelope.MissionRunID) == "" || strings.TrimSpace(envelope.MissionRunID) != strings.TrimSpace(missionRun.MissionRunID) {
		return false
	}
	if envelope.PhaseIndex != missionRun.CurrentPhase {
		return false
	}
	phase := currentMissionPhase(missionRun)
	if phase == nil {
		return false
	}
	return strings.TrimSpace(phase.RunID) == strings.TrimSpace(envelope.RunID)
}

func missionVerificationStatus(results []VerificationGateResult) string {
	if len(results) == 0 {
		return "not_run"
	}
	passed := 0
	skipped := 0
	for _, result := range results {
		if result.Skipped {
			skipped++
			continue
		}
		if !result.Passed {
			return "failed"
		}
		passed++
	}
	if skipped == len(results) {
		return "skipped"
	}
	if skipped > 0 && passed > 0 {
		return "partial"
	}
	return "passed"
}

func isMissionConfigError(err error) bool {
	var coded *Error
	if !errors.As(err, &coded) || coded == nil {
		return false
	}
	switch {
	case coded.Message == "read mission file":
		return true
	case coded.Message == "parse mission file":
		return true
	case coded.Message == "mission is nil":
		return true
	case coded.Message == "mission goal is required":
		return true
	case strings.HasPrefix(coded.Message, "verification_gates["):
		return true
	case strings.HasPrefix(coded.Message, "phases["):
		return true
	default:
		return false
	}
}

func summarizeInline(text string, limit int) string {
	text = strings.TrimSpace(strings.Join(strings.Fields(summaryForDisplay(text)), " "))
	if text == "" || limit <= 0 || len(text) <= limit {
		return text
	}
	if limit <= 3 {
		return text[:limit]
	}
	return text[:limit-3] + "..."
}

func summaryForDisplay(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	beginIdx := strings.Index(text, "--- BEGIN ")
	if beginIdx < 0 {
		return text
	}
	beginLineEnd := strings.Index(text[beginIdx:], "\n")
	if beginLineEnd < 0 {
		return text
	}
	beginLineEnd += beginIdx
	endIdx := strings.LastIndex(text, "\n--- END ")
	if endIdx < 0 || endIdx <= beginLineEnd {
		return text
	}
	endLineStart := endIdx + 1
	endLineEnd := strings.Index(text[endLineStart:], "\n")
	if endLineEnd >= 0 {
		endLineEnd += endLineStart
	} else {
		endLineEnd = len(text)
	}
	body := strings.TrimSpace(text[beginLineEnd+1 : endIdx])
	if body == "" {
		return text
	}
	parts := make([]string, 0, 3)
	if prefix := strings.TrimSpace(text[:beginIdx]); prefix != "" {
		parts = append(parts, prefix)
	}
	parts = append(parts, body)
	if suffix := strings.TrimSpace(text[endLineEnd:]); suffix != "" {
		parts = append(parts, suffix)
	}
	return strings.Join(parts, "\n\n")
}

func shortRunID(runID string) string {
	part := runID
	if idx := strings.LastIndex(part, "_"); idx >= 0 && idx+1 < len(part) {
		part = part[idx+1:]
	}
	if len(part) > 8 {
		return part[:8]
	}
	return part
}

func relativeAge(ts string, now time.Time) string {
	if ts == "" {
		return "-"
	}
	parsed, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return summarizeInline(ts, 7)
	}
	if parsed.After(now) {
		parsed = now
	}
	d := now.Sub(parsed)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func runListGroup(envelope RunEnvelope, byID map[string]RunEnvelope) string {
	currentID := envelope.RunID
	seen := map[string]struct{}{}
	for {
		if _, ok := seen[currentID]; ok {
			return currentID
		}
		seen[currentID] = struct{}{}
		current, ok := byID[currentID]
		if !ok {
			return currentID
		}
		if current.ContinueOfRunID == "" {
			return currentID
		}
		if _, ok := byID[current.ContinueOfRunID]; !ok {
			return current.ContinueOfRunID
		}
		currentID = current.ContinueOfRunID
	}
}

func displayPath(path string) string {
	if path == "" {
		return ""
	}
	display := filepath.Clean(path)
	if home, err := osUserHomeDir(); err == nil && home != "" {
		home = filepath.Clean(home)
		switch {
		case display == home:
			display = "~"
		case strings.HasPrefix(display, home+string(filepath.Separator)):
			display = "~" + display[len(home):]
		}
	}
	if len(display) <= 72 {
		return display
	}
	parts := strings.Split(display, string(filepath.Separator))
	if len(parts) < 5 {
		return summarizeInline(display, 72)
	}
	head := parts[0]
	if head == "" {
		head = string(filepath.Separator)
	}
	tail := strings.Join(parts[len(parts)-3:], string(filepath.Separator))
	if head == "~" {
		return head + string(filepath.Separator) + "..." + string(filepath.Separator) + tail
	}
	if head == string(filepath.Separator) {
		return head + "..." + string(filepath.Separator) + tail
	}
	return head + string(filepath.Separator) + "..." + string(filepath.Separator) + tail
}

func summarizeGates(gates []VerificationGate) string {
	if len(gates) == 0 {
		return ""
	}
	parts := make([]string, 0, min(len(gates), 3))
	for i, gate := range gates {
		if i == 3 {
			break
		}
		name := gate.Name
		if name == "" {
			name = summarizeInline(gate.Command, 32)
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", name, gate.FailureAction))
	}
	if len(gates) > len(parts) {
		parts = append(parts, fmt.Sprintf("+%d more", len(gates)-len(parts)))
	}
	return strings.Join(parts, ", ")
}

func summarizeResponses(decisions []SupervisoryDecision) string {
	if len(decisions) == 0 {
		return ""
	}
	parts := make([]string, 0, min(len(decisions), 4))
	for i, decision := range decisions {
		if i == 4 {
			break
		}
		parts = append(parts, decision.Response)
	}
	if len(decisions) > len(parts) {
		parts = append(parts, fmt.Sprintf("+%d more", len(decisions)-len(parts)))
	}
	return strings.Join(parts, " -> ")
}

type verificationSummary struct {
	Status string
	Gates  []VerificationGate
	Latest *SupervisoryDecision
	States map[string]string
}

type actionRequiredSummary struct {
	Reason   string
	Question string
	NextStep string
}

func summarizeVerification(m *Mission, decisions []SupervisoryDecision) *verificationSummary {
	if m == nil || len(m.VerificationGates) == 0 {
		return nil
	}
	summary := &verificationSummary{
		Status: "pending",
		Gates:  m.VerificationGates,
		States: make(map[string]string, len(m.VerificationGates)),
	}
	latest := latestDecisionWithPolicy(decisions, "verification_gates")
	if latest == nil {
		return summary
	}
	summary.Latest = latest
	summary.States = parseVerificationGateStates(latest.Justification)
	switch {
	case latest.Response == "all_gates_passed":
		summary.Status = "passed"
	case latest.Response == "gate_retry":
		summary.Status = "retry_scheduled"
	case latest.Response == "gate_escalation":
		summary.Status = "escalated"
	case latest.Response == "gate_failures_ignored":
		summary.Status = "ignored_failures"
	case strings.HasPrefix(latest.Response, "verification_"):
		summary.Status = "blocked"
	default:
		summary.Status = latest.Response
	}
	return summary
}

func parseVerificationGateStates(summary string) map[string]string {
	states := map[string]string{}
	for _, line := range strings.Split(summary, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Verification gates:") {
			continue
		}
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		states[strings.TrimSpace(name)] = strings.TrimSpace(rest)
	}
	return states
}

func summarizeActionRequired(envelope RunEnvelope, decisions []SupervisoryDecision) *actionRequiredSummary {
	legacyMissionRestartStep := "public single-run commands are retired; restage this work as a phased mission if follow-up is still needed"
	legacyMissionInspectStep := "inspect stored run artifacts directly if needed; public single-run commands are retired, so use a phased mission for supported recovery"
	latest := latestDecision(decisions)
	if latest != nil {
		switch latest.Response {
		case "escalated_to_user":
			return &actionRequiredSummary{
				Reason:   pickActionReason(latest.Justification, "mission escalation trigger matched"),
				Question: latest.AgentQuestion,
				NextStep: legacyMissionRestartStep,
			}
		case "gate_escalation":
			return &actionRequiredSummary{
				Reason:   pickActionReason(latest.Justification, "a verification gate requires a human decision"),
				NextStep: legacyMissionRestartStep,
			}
		}
		if strings.HasPrefix(latest.Response, "verification_") {
			return &actionRequiredSummary{
				Reason:   pickActionReason(latest.Justification, envelope.ErrorMessage),
				NextStep: legacyMissionInspectStep,
			}
		}
	}
	if isObservedPartialOutput(envelope) {
		reason := "the run wrote files but orxtr never received a valid final structured result"
		if envelope.TaskState == TaskPartial {
			reason = "the run produced partial output that still needs a completeness review"
		}
		return &actionRequiredSummary{
			Reason:   pickActionReason(envelope.ErrorMessage, reason) + observedWorkProductSuffix(envelope),
			NextStep: "inspect the changed files and stored stderr directly if needed; public single-run commands are retired, so restage the work as a phased mission for supported recovery",
		}
	}
	switch envelope.TaskState {
	case TaskNeedsInput:
		question := ""
		if envelope.Result != nil {
			question = strings.Join(envelope.Result.Questions, "\n")
		}
		return &actionRequiredSummary{
			Reason:   "the run paused for input that still needs a human answer",
			Question: question,
			NextStep: legacyMissionRestartStep,
		}
	case TaskBlocked:
		return &actionRequiredSummary{
			Reason:   pickActionReason(envelope.ErrorMessage, "the run is blocked and needs user intervention"),
			NextStep: legacyMissionInspectStep,
		}
	case TaskRetryable:
		if envelope.RuntimeState == RuntimeCompleted {
			return &actionRequiredSummary{
				Reason:   pickActionReason(envelope.ErrorMessage, "the run stopped with a retryable issue"),
				NextStep: legacyMissionInspectStep,
			}
		}
		if envelope.RuntimeState == RuntimeFailed || envelope.RuntimeState == RuntimeInterrupted {
			return &actionRequiredSummary{
				Reason:   pickActionReason(envelope.ErrorMessage, "the run stopped with a retryable issue"),
				NextStep: legacyMissionInspectStep,
			}
		}
	}
	return nil
}

func hasObservedWorkProduct(envelope RunEnvelope) bool {
	return len(observedEnvelopePaths(envelope)) > 0
}

func isObservedPartialOutput(envelope RunEnvelope) bool {
	if envelope.TaskState == TaskPartial {
		return true
	}
	return envelope.TaskState == TaskRetryable && strings.TrimSpace(envelope.ErrorCode) == CodeResultInvalid && hasObservedWorkProduct(envelope)
}

func observedEnvelopePaths(envelope RunEnvelope) []string {
	if len(envelope.ModifiedByRun) > 0 {
		return envelope.ModifiedByRun
	}
	return envelope.ChangedPaths
}

func observedWorkProductSuffix(envelope RunEnvelope) string {
	paths := observedEnvelopePaths(envelope)
	if len(paths) == 0 {
		return ""
	}
	return " Changed files: " + missionShowPathSummary(paths) + "."
}

func latestDecision(decisions []SupervisoryDecision) *SupervisoryDecision {
	if len(decisions) == 0 {
		return nil
	}
	return &decisions[len(decisions)-1]
}

func latestDecisionWithPolicy(decisions []SupervisoryDecision, policy string) *SupervisoryDecision {
	for i := len(decisions) - 1; i >= 0; i-- {
		if decisions[i].PolicyRef == policy {
			return &decisions[i]
		}
	}
	return nil
}

func latestEvaluatorDecision(decisions []SupervisoryDecision) *SupervisoryDecision {
	for i := len(decisions) - 1; i >= 0; i-- {
		if decisions[i].Type != "" || strings.HasPrefix(decisions[i].PolicyRef, "evaluator.") {
			return &decisions[i]
		}
	}
	return nil
}

func evaluatorDecisionType(decision SupervisoryDecision) string {
	if text := strings.TrimSpace(decision.Type); text != "" {
		return text
	}
	return strings.TrimSpace(decision.PolicyRef)
}

func formatDecisionAssessment(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var compacted bytes.Buffer
	if err := json.Compact(&compacted, raw); err != nil {
		return summarizeInline(strings.TrimSpace(string(raw)), 240)
	}
	return summarizeInline(compacted.String(), 240)
}

func pickActionReason(reason string, fallback string) string {
	reason = strings.TrimSpace(reason)
	if reason != "" {
		return summarizeInline(reason, 160)
	}
	return fallback
}

func writeLabeledBlock(w io.Writer, s boldStyler, label string, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	_, _ = fmt.Fprintf(w, "  %s\n", s.Bold(label))
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		_, _ = fmt.Fprintf(w, "    %s\n", strings.TrimRight(line, " \t"))
	}
}
