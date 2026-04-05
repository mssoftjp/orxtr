package orxtr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	live "github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
)

type detachedNotificationPlan struct {
	Kind    string
	Title   string
	Message string
	Latest  *SupervisoryDecision
}

type notificationCommandRequest struct {
	Command string
	Dir     string
	Env     []string
	Context string
}

func notifyDetachedRun(ctx context.Context, store *Store, run *RunRecord) error {
	if store == nil || run == nil {
		return nil
	}
	refreshed, err := store.GetRun(ctx, run.RunID)
	if err == nil && refreshed != nil {
		run = refreshed
	}
	cfg, err := loadRunConfig(run)
	if err != nil {
		appendNotificationEvent(ctx, store, run, "run.notification.failed", map[string]any{
			"stage": "load_config",
			"error": summarizeInline(err.Error(), 240),
		})
		return err
	}
	plan, err := detachedNotificationPlanForRun(ctx, store, run, cfg)
	if err != nil {
		appendNotificationEvent(ctx, store, run, "run.notification.failed", map[string]any{
			"stage": "build_plan",
			"error": summarizeInline(err.Error(), 240),
		})
		return err
	}
	if plan == nil {
		return nil
	}

	if err := executeNotificationCommand(ctx, notificationCommandRequest{
		Command: cfg.UI.NotifyCommand,
		Dir:     run.WorkspaceRoot,
		Env:     detachedNotificationEnv(run, plan),
		Context: "run notification command",
	}); err != nil {
		appendNotificationEvent(ctx, store, run, "run.notification.failed", map[string]any{
			"kind":  plan.Kind,
			"error": summarizeInline(err.Error(), 240),
		})
		return err
	}

	payload := map[string]any{
		"kind":  plan.Kind,
		"title": plan.Title,
	}
	if plan.Latest != nil {
		payload["response"] = plan.Latest.Response
		payload["policy"] = plan.Latest.PolicyRef
	}
	appendNotificationEvent(ctx, store, run, "run.notification.sent", payload)
	return nil
}

func notifyDetachedMissionRun(ctx context.Context, missionRun *MissionRun) error {
	if missionRun == nil {
		return nil
	}
	cfg, err := LoadConfig(missionRunConfigRoot(missionRun), ConfigOverrides{})
	if err != nil {
		return err
	}
	plan := detachedNotificationPlanForMissionRun(missionRun, cfg)
	if plan == nil {
		return nil
	}
	return executeNotificationCommand(ctx, notificationCommandRequest{
		Command: cfg.UI.NotifyCommand,
		Dir:     missionRunExecutionRoot(missionRun),
		Env:     detachedMissionNotificationEnv(missionRun, plan),
		Context: "mission notification command",
	})
}

func notifyMissionCheckpoint(ctx context.Context, missionRun *MissionRun, checkpoint CheckpointRecord) error {
	if missionRun == nil {
		return nil
	}
	cfg, err := LoadConfig(missionRunConfigRoot(missionRun), ConfigOverrides{})
	if err != nil {
		return err
	}
	command := strings.TrimSpace(cfg.UI.NotifyCommand)
	if notificationLevel(cfg) != "verbose" {
		return nil
	}
	if command == "" {
		return nil
	}

	plan := &detachedNotificationPlan{
		Kind:    "info",
		Title:   fmt.Sprintf("orxtr: checkpoint — phase %q", checkpoint.PhaseName),
		Message: missionCheckpointNotificationMessage(missionRun, checkpoint),
	}
	return executeNotificationCommand(ctx, notificationCommandRequest{
		Command: command,
		Dir:     missionRunExecutionRoot(missionRun),
		Env:     missionCheckpointNotificationEnv(missionRun, checkpoint, plan),
		Context: "mission checkpoint notification command",
	})
}

func notifyMissionDrift(ctx context.Context, missionRun *MissionRun, drift DriftRecord) error {
	if missionRun == nil {
		return nil
	}
	cfg, err := LoadConfig(missionRunConfigRoot(missionRun), ConfigOverrides{})
	if err != nil {
		return err
	}
	command := strings.TrimSpace(cfg.UI.NotifyCommand)
	if notificationLevel(cfg) != "verbose" {
		return nil
	}
	if command == "" {
		return nil
	}

	plan := &detachedNotificationPlan{
		Kind:    "info",
		Title:   fmt.Sprintf("orxtr: drift detected — phase %q", drift.PhaseName),
		Message: missionDriftNotificationMessage(missionRun, drift),
	}
	return executeNotificationCommand(ctx, notificationCommandRequest{
		Command: command,
		Dir:     missionRunExecutionRoot(missionRun),
		Env:     missionDriftNotificationEnv(missionRun, drift, plan),
		Context: "mission drift notification command",
	})
}

func detachedNotificationPlanForRun(ctx context.Context, store *Store, run *RunRecord, cfg Config) (*detachedNotificationPlan, error) {
	command := strings.TrimSpace(cfg.UI.NotifyCommand)
	level := notificationLevel(cfg)
	switch level {
	case "", "none":
		return nil, nil
	}
	if command == "" {
		return nil, nil
	}

	decisions, err := detachedNotificationDecisions(ctx, store, run)
	if err != nil {
		return nil, err
	}
	latest := latestDecision(decisions)

	if shouldNotifyAttention(run, latest) {
		return attentionNotificationPlan(run, latest), nil
	}
	if !notifyLevelIncludesTerminal(level) {
		return nil, nil
	}

	status := SummaryStatus(run)
	kind := "failed"
	title := "orxtr: run failed"
	message := runFailureNotificationMessage(run, status)
	if status == "done" {
		kind = "completed"
		title = "orxtr: run completed"
		message = runCompletionNotificationMessage(run)
	}
	return &detachedNotificationPlan{
		Kind:    kind,
		Title:   title,
		Message: message,
		Latest:  latest,
	}, nil
}

func detachedNotificationPlanForMissionRun(missionRun *MissionRun, cfg Config) *detachedNotificationPlan {
	command := strings.TrimSpace(cfg.UI.NotifyCommand)
	level := notificationLevel(cfg)
	switch level {
	case "", "none":
		return nil
	}
	if command == "" {
		return nil
	}
	if missionRun != nil && missionRun.Status == MissionRunRunning && mission.EvaluatorHealthDegraded(missionRun) {
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — evaluator health degraded",
			Message: missionEvaluatorHealthNotificationMessage(missionRun),
		}
	}

	switch missionRun.Status {
	case MissionRunPausedApproval:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — mission review",
			Message: missionPausedNotificationMessage(missionRun, "paused for review"),
		}
	case MissionRunPausedFindingsRouting:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — route findings",
			Message: missionPausedNotificationMessage(missionRun, "paused to route review findings"),
		}
	case MissionRunPausedCheckpoint:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — checkpoint review",
			Message: missionPausedNotificationMessage(missionRun, "paused at a checkpoint"),
		}
	case MissionRunPausedDrift:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — drift review",
			Message: missionPausedNotificationMessage(missionRun, "paused for drift review"),
		}
	case MissionRunPausedSavepoint:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — savepoint recovery",
			Message: missionPausedNotificationMessage(missionRun, "paused for savepoint recovery"),
		}
	case MissionRunPausedFailure:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — mission paused",
			Message: missionPausedNotificationMessage(missionRun, "paused after a failed phase"),
		}
	case MissionRunCompleted:
		if !notifyLevelIncludesTerminal(level) {
			return nil
		}
		return &detachedNotificationPlan{
			Kind:    "completed",
			Title:   "orxtr: mission completed",
			Message: missionCompletedNotificationMessage(missionRun),
		}
	case MissionRunFailed:
		if !notifyLevelIncludesTerminal(level) {
			return nil
		}
		return &detachedNotificationPlan{
			Kind:    "failed",
			Title:   "orxtr: mission failed",
			Message: missionFailedNotificationMessage(missionRun),
		}
	default:
		return nil
	}
}

func detachedNotificationDecisions(ctx context.Context, store *Store, run *RunRecord) ([]SupervisoryDecision, error) {
	if store == nil || run == nil || run.MissionPath == "" {
		return nil, nil
	}
	lineage, err := decisionLineage(ctx, store, run)
	if err != nil {
		return nil, err
	}
	var all []SupervisoryDecision
	for _, chainRun := range lineage {
		decisions, err := mission.ReadDecisions(store.PathsForRun(chainRun).DecisionsJSONL)
		if err != nil {
			return nil, err
		}
		all = append(all, decisions...)
	}
	return all, nil
}

func shouldNotifyAttention(run *RunRecord, latest *SupervisoryDecision) bool {
	if run == nil {
		return false
	}
	if latest != nil {
		switch {
		case latest.Response == "escalated_to_user":
			return true
		case latest.Response == "gate_escalation":
			return true
		case strings.HasPrefix(latest.Response, "verification_"):
			return true
		}
	}
	return live.NeedsFollowUp(run)
}

func attentionNotificationPlan(run *RunRecord, latest *SupervisoryDecision) *detachedNotificationPlan {
	if run == nil {
		return nil
	}
	if latest != nil {
		switch {
		case latest.Response == "escalated_to_user":
			return &detachedNotificationPlan{
				Kind:    "action_required",
				Title:   "orxtr: action required — user decision",
				Message: pickNotificationMessage(latest.AgentQuestion, latest.Justification, run, "Review the latest run and respond in orxtr."),
				Latest:  latest,
			}
		case latest.Response == "gate_escalation":
			return &detachedNotificationPlan{
				Kind:    "action_required",
				Title:   "orxtr: action required — verification review",
				Message: pickNotificationMessage("", latest.Justification, run, "Review the verification findings in orxtr."),
				Latest:  latest,
			}
		case strings.HasPrefix(latest.Response, "verification_"):
			return &detachedNotificationPlan{
				Kind:    "action_required",
				Title:   "orxtr: action required — verification blocked",
				Message: pickNotificationMessage("", latest.Justification, run, "Review the blocked verification step in orxtr."),
				Latest:  latest,
			}
		}
	}
	switch run.TaskState {
	case TaskNeedsInput:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — input needed",
			Message: pickNotificationMessage(firstQuestion(run), run.ErrorMessage, run, "Open orxtr and answer the pending question."),
			Latest:  latest,
		}
	case TaskBlocked:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required — run blocked",
			Message: pickNotificationMessage("", run.ErrorMessage, run, "Review the blocked run in orxtr."),
			Latest:  latest,
		}
	default:
		return &detachedNotificationPlan{
			Kind:    "action_required",
			Title:   "orxtr: action required",
			Message: pickNotificationMessage("", run.ErrorMessage, run, "Review the latest run in orxtr."),
			Latest:  latest,
		}
	}
}

func pickNotificationMessage(primary string, secondary string, run *RunRecord, fallbackAction string) string {
	if text := summarizeInline(strings.TrimSpace(primary), 180); text != "" {
		return text
	}
	if text := summarizeInline(strings.TrimSpace(secondary), 180); text != "" {
		return text
	}
	if run != nil && run.Result != nil {
		if text := summarizeInline(strings.TrimSpace(run.Result.NextAction), 180); text != "" {
			return text
		}
		if text := summarizeInline(strings.TrimSpace(run.Result.SummaryMD), 180); text != "" {
			return text
		}
	}
	if text := summarizeInline(strings.TrimSpace(fallbackAction), 180); text != "" {
		return text
	}
	if run == nil {
		return ""
	}
	return summarizeInline(fmt.Sprintf("Run %s needs your attention. Review it in orxtr.", run.RunID), 180)
}

func firstQuestion(run *RunRecord) string {
	if run == nil || run.Result == nil || len(run.Result.Questions) == 0 {
		return ""
	}
	return run.Result.Questions[0]
}

func missionEvaluatorHealthNotificationMessage(missionRun *MissionRun) string {
	message := missionPhaseSummary(missionRun, "is still running")
	if detail := strings.TrimSpace(mission.EvaluatorHealthDetail(missionRun)); detail != "" {
		return summarizeInline(message+" Evaluator health is degraded ("+detail+"). Review: orxtr mission status", 180)
	}
	return summarizeInline(message+" Evaluator health is degraded. Review: orxtr mission status", 180)
}

func notificationLevel(cfg Config) string {
	return strings.TrimSpace(cfg.UI.NotifyLevel)
}

func notifyLevelIncludesTerminal(level string) bool {
	switch strings.TrimSpace(level) {
	case "default", "verbose":
		return true
	default:
		return false
	}
}

func missionPhaseSummary(missionRun *MissionRun, verb string) string {
	if missionRun == nil {
		return ""
	}
	if current := currentMissionPhase(missionRun); current != nil {
		return summarizeInline(fmt.Sprintf("%s %s at phase %d/%d %q.", missionRun.MissionPath, verb, missionRun.CurrentPhase+1, len(missionRun.Phases), current.Name), 180)
	}
	return summarizeInline(fmt.Sprintf("%s %s.", missionRun.MissionPath, verb), 180)
}

func missionPausedNotificationMessage(missionRun *MissionRun, stateText string) string {
	message := missionPhaseSummary(missionRun, stateText)
	return summarizeInline(message+" Resume with: orxtr mission continue", 180)
}

func missionCompletedNotificationMessage(missionRun *MissionRun) string {
	message := summarizeInline(fmt.Sprintf("%s finished successfully.", missionRun.MissionPath), 180)
	if current := currentMissionPhase(missionRun); current != nil {
		message = summarizeInline(fmt.Sprintf("%s finished successfully after phase %d/%d %q.", missionRun.MissionPath, missionRun.CurrentPhase+1, len(missionRun.Phases), current.Name), 180)
	}
	return summarizeInline(message+" Review: orxtr mission show", 180)
}

func missionFailedNotificationMessage(missionRun *MissionRun) string {
	message := missionPhaseSummary(missionRun, "failed")
	return summarizeInline(message+" Review: orxtr mission show", 180)
}

func missionCheckpointNotificationMessage(missionRun *MissionRun, checkpoint CheckpointRecord) string {
	return summarizeInline(fmt.Sprintf("Phase %d/%d reached a checkpoint (%s). Review: orxtr mission status", checkpoint.PhaseIndex+1, len(missionRun.Phases), checkpoint.Reason), 180)
}

func missionDriftNotificationMessage(missionRun *MissionRun, drift DriftRecord) string {
	if drift.Result != nil && strings.TrimSpace(drift.Result.Explanation) != "" {
		return summarizeInline(strings.TrimSpace(drift.Result.Explanation)+" Review: orxtr mission status", 180)
	}
	return summarizeInline(fmt.Sprintf("Drift was detected in phase %d/%d. Review: orxtr mission status", drift.PhaseIndex+1, len(missionRun.Phases)), 180)
}

func runCompletionNotificationMessage(run *RunRecord) string {
	if run != nil && run.Result != nil && strings.TrimSpace(run.Result.SummaryMD) != "" {
		return summarizeInline(strings.TrimSpace(run.Result.SummaryMD), 180)
	}
	if run == nil {
		return ""
	}
	return summarizeInline(fmt.Sprintf("Run %s finished successfully.", run.RunID), 180)
}

func runFailureNotificationMessage(run *RunRecord, status string) string {
	if run != nil && strings.TrimSpace(run.ErrorMessage) != "" {
		return summarizeInline(strings.TrimSpace(run.ErrorMessage), 180)
	}
	if run != nil && run.Result != nil && strings.TrimSpace(run.Result.SummaryMD) != "" {
		return summarizeInline(strings.TrimSpace(run.Result.SummaryMD), 180)
	}
	if run == nil {
		return ""
	}
	return summarizeInline(fmt.Sprintf("Run %s finished with status %s.", run.RunID, status), 180)
}

func executeNotificationCommand(ctx context.Context, req notificationCommandRequest) error {
	notifyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := execCommandContext(notifyCtx, "sh", "-c", req.Command)
	cmd.Dir = req.Dir
	cmd.Env = append(os.Environ(), req.Env...)
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	return Wrap(CodeInternal, req.Context, notificationCommandDetail(err, output))
}

func notificationCommandDetail(err error, output []byte) error {
	message := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		message = "timed out after 10s"
	}
	if trimmed := strings.TrimSpace(string(output)); trimmed != "" {
		message = summarizeInline(message+": "+trimmed, 240)
	}
	return errors.New(message)
}

func notificationBaseEnv(plan *detachedNotificationPlan) []string {
	return []string{
		"ORXTR_NOTIFY_KIND=" + strings.TrimSpace(plan.Kind),
		"ORXTR_NOTIFY_TITLE=" + strings.TrimSpace(plan.Title),
		"ORXTR_NOTIFY_MESSAGE=" + strings.TrimSpace(plan.Message),
	}
}

func detachedNotificationEnv(run *RunRecord, plan *detachedNotificationPlan) []string {
	env := append(append([]string(nil), notificationBaseEnv(plan)...),
		"ORXTR_RUN_ID="+run.RunID,
		"ORXTR_WORKSPACE_ID="+run.WorkspaceID,
		"ORXTR_WORKSPACE_ROOT="+run.WorkspaceRoot,
		"ORXTR_PROVIDER="+run.Provider,
		"ORXTR_RUNTIME_STATE="+run.RuntimeState,
		"ORXTR_TASK_STATE="+run.TaskState,
		"ORXTR_STATUS="+SummaryStatus(run),
		"ORXTR_MISSION_PATH="+run.MissionPath,
		"ORXTR_ERROR_CODE="+run.ErrorCode,
		"ORXTR_ERROR_MESSAGE="+run.ErrorMessage,
	)
	if plan.Latest != nil {
		env = append(env,
			"ORXTR_NOTIFY_RESPONSE="+plan.Latest.Response,
			"ORXTR_NOTIFY_POLICY="+plan.Latest.PolicyRef,
			"ORXTR_NOTIFY_QUESTION="+plan.Latest.AgentQuestion,
			"ORXTR_NOTIFY_JUSTIFICATION="+plan.Latest.Justification,
		)
	}
	return env
}

func detachedMissionNotificationEnv(missionRun *MissionRun, plan *detachedNotificationPlan) []string {
	env := append(append([]string(nil), notificationBaseEnv(plan)...),
		"ORXTR_MISSION_RUN_ID="+missionRun.MissionRunID,
		"ORXTR_MISSION_STATUS="+missionRun.Status,
		"ORXTR_MISSION_PATH="+missionRun.MissionPath,
		"ORXTR_WORKSPACE_ID="+missionRun.WorkspaceID,
		"ORXTR_WORKSPACE_ROOT="+missionRunExecutionRoot(missionRun),
	)
	if current := currentMissionPhase(missionRun); current != nil {
		env = append(env,
			"ORXTR_MISSION_PHASE_INDEX="+fmt.Sprintf("%d", missionRun.CurrentPhase),
			"ORXTR_MISSION_PHASE_NAME="+current.Name,
			"ORXTR_MISSION_PHASE_STATUS="+current.Status,
			"ORXTR_MISSION_PHASE_RUN_ID="+current.RunID,
		)
	}
	return env
}

func missionCheckpointNotificationEnv(missionRun *MissionRun, checkpoint CheckpointRecord, plan *detachedNotificationPlan) []string {
	env := detachedMissionNotificationEnv(missionRun, plan)
	env = append(env,
		"ORXTR_CHECKPOINT_SEQ="+fmt.Sprintf("%d", checkpoint.Seq),
		"ORXTR_CHECKPOINT_REASON="+checkpoint.Reason,
		"ORXTR_CHECKPOINT_ACTION="+checkpoint.Action,
		"ORXTR_CHECKPOINT_TURN_COUNT="+fmt.Sprintf("%d", checkpoint.TurnCount),
	)
	return env
}

func missionDriftNotificationEnv(missionRun *MissionRun, drift DriftRecord, plan *detachedNotificationPlan) []string {
	env := detachedMissionNotificationEnv(missionRun, plan)
	env = append(env,
		"ORXTR_DRIFT_SEQ="+fmt.Sprintf("%d", drift.Seq),
		"ORXTR_DRIFT_ACTION="+drift.ActionTaken,
		"ORXTR_DRIFT_TURN_COUNT="+fmt.Sprintf("%d", drift.TurnCount),
	)
	if drift.Result != nil {
		env = append(env,
			"ORXTR_DRIFT_SCORE="+fmt.Sprintf("%d", drift.Result.DriftScore),
			"ORXTR_DRIFT_CLASSIFICATION="+drift.Result.Classification,
			"ORXTR_DRIFT_EXPLANATION="+drift.Result.Explanation,
		)
	}
	return env
}

func appendNotificationEvent(ctx context.Context, store *Store, run *RunRecord, eventType string, payload map[string]any) {
	if store == nil || run == nil {
		return
	}
	if err := store.AppendEvent(run, ProviderEvent{
		Source:  "orxtr",
		Type:    eventType,
		Payload: payload,
	}); err != nil {
		return
	}
	_ = store.UpsertRun(ctx, run)
}
