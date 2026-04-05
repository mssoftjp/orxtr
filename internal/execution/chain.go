package execution

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/autoiteration"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/filewatch"
	"github.com/mssoftjp/orxtr/internal/live"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/missionrun"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	"github.com/mssoftjp/orxtr/internal/tokenbudget"
)

// ChainDeps contains collaborators for chaining prepared runs together.
type ChainDeps struct {
	LoadConfig                         func(*schema.RunRecord) (schema.Config, error)
	ExecutePreparedRun                 func(context.Context, *storepkg.Store, schema.Config, *schema.RunRecord) error
	PrepareAutoContinue                func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error)
	LoadMissionSnapshot                func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error)
	RunVerificationGates               func(ctx context.Context, m *schema.Mission, workspaceRoot string, gateDeps missionpkg.GateDeps) ([]missionpkg.GateResult, error)
	PrepareGateRetryContinue           func(context.Context, *storepkg.Store, *schema.RunRecord, []missionpkg.GateResult) (*schema.RunRecord, []string, error)
	PrepareGateRetryContinueWithTriage func(context.Context, *storepkg.Store, *schema.RunRecord, []missionpkg.GateResult, []evaluator.GateTriageAssessment) (*schema.RunRecord, []string, error)
	NewEvaluator                       func(schema.Config) (gateTriageAssessor, error)
	OnRunCompleted                     func(context.Context, *storepkg.Store, *schema.RunRecord) (bool, error)
	AppendDecision                     func(*storepkg.Store, *schema.RunRecord, schema.SupervisoryDecision) error
	Warn                               func(string)
}

// PrepareAutoContinueDeps contains collaborators for scheduling a follow-up run.
type PrepareAutoContinueDeps struct {
	LoadConfig            func(*schema.RunRecord) (schema.Config, error)
	ContinueWorkspaceInfo func(*schema.RunRecord) schema.WorkspaceInfo
	ProviderModel         func(schema.Config, string) string
	ProviderEffort        func(schema.Config, string) string
	NewEvaluator          func(schema.Config) (postRunAssessor, error)
	PrepareRun            func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, PrepareInput) (*schema.RunRecord, []string, error)
	AppendLifecycleEvent  func(*storepkg.Store, *schema.RunRecord, string, map[string]any) error
	UpsertRun             func(context.Context, *storepkg.Store, *schema.RunRecord) error
	LoadMissionSnapshot   func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error)
	AppendDecision        func(*storepkg.Store, *schema.RunRecord, schema.SupervisoryDecision) error
	Now                   func() time.Time
}

// ExecuteRunChain runs a prepared run and any automatically scheduled
// follow-up runs until the chain terminates.
func ExecuteRunChain(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, deps ChainDeps) (*schema.RunRecord, error) {
	if deps.LoadConfig == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing execution config loader", nil)
	}
	if deps.ExecutePreparedRun == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing prepared run executor", nil)
	}
	if deps.PrepareAutoContinue == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing auto-continue planner", nil)
	}

	current := run
	for {
		cfg, err := deps.LoadConfig(current)
		if err != nil {
			return nil, err
		}
		if err := deps.ExecutePreparedRun(ctx, store, cfg, current); err != nil {
			return nil, err
		}
		current, err = store.GetRun(ctx, current.RunID)
		if err != nil {
			return nil, err
		}
		current, err = waitForTerminalRun(ctx, store, current, cfg, deps)
		if err != nil {
			return nil, err
		}

		// Run verification gates when the task is done and a mission is present.
		if current.TaskState == schema.TaskDone && current.MissionPath != "" && !current.SkipVerificationGates {
			gateResult, shouldContinue, err := runChainGates(ctx, store, current, cfg, deps)
			if err != nil {
				return nil, err
			}
			if gateResult != nil {
				return gateResult, nil
			}
			if shouldContinue {
				// Gate retry scheduled a new run; it's now the current run.
				// We need to get the continuation run.
				current, err = store.GetRun(ctx, current.RunID)
				if err != nil {
					return nil, err
				}
				if current.ContinuedByRunID == "" {
					return current, nil
				}
				current, err = store.GetRun(ctx, current.ContinuedByRunID)
				if err != nil {
					return nil, err
				}
				continue
			}
		}
		if deps.OnRunCompleted != nil {
			pause, err := deps.OnRunCompleted(ctx, store, current)
			if err != nil {
				return nil, err
			}
			if pause {
				return current, nil
			}
		}

		next, warningLines, err := deps.PrepareAutoContinue(ctx, store, current)
		if err != nil {
			return nil, err
		}
		if next == nil {
			return current, nil
		}
		for _, line := range warningLines {
			if deps.Warn != nil {
				deps.Warn(line)
			}
		}
		current = next
	}
}

func waitForTerminalRun(ctx context.Context, store *storepkg.Store, observed *schema.RunRecord, cfg schema.Config, deps ChainDeps) (*schema.RunRecord, error) {
	if store == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing store while waiting for run completion", nil)
	}
	if observed == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing run while waiting for completion", nil)
	}
	runJSONPath := rundir.RunJSONPath(store.RunDir(observed.WorkspaceID, observed.RunID))
	watcher, watchErr := filewatch.New(runJSONPath, runJSONPath+".tmp")
	if watchErr == nil {
		defer func() { _ = watcher.Close() }()
	}
	lastObservedUpdate := observed.UpdatedAt + "|" + observed.RuntimeState + "|" + observed.TaskState
	lastObservedEvent := observed.LastEventAt + "|" + fmt.Sprintf("%d", observed.LastEventSeq)
	lastUpdateAt := time.Now()
	stallEvaluationNotBefore := time.Time{}
	run := observed
	for {
		if !live.IsActive(run.RuntimeState) {
			return run, nil
		}

		updateMarker := run.UpdatedAt + "|" + run.RuntimeState + "|" + run.TaskState
		if updateMarker != lastObservedUpdate {
			lastObservedUpdate = updateMarker
			lastUpdateAt = time.Now()
		}
		eventMarker := run.LastEventAt + "|" + fmt.Sprintf("%d", run.LastEventSeq)
		if eventMarker != lastObservedEvent {
			lastObservedEvent = eventMarker
			stallEvaluationNotBefore = time.Time{}
		}
		now := time.Now()
		if time.Since(lastUpdateAt) > time.Second {
			recovered, err := supervision.RecoverRunForRead(ctx, store, run, supervision.ReadDeps{
				LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
					return cfg, nil
				},
			})
			if err != nil {
				return nil, err
			}
			run = recovered
			if !live.IsActive(run.RuntimeState) {
				return run, nil
			}
		}
		prevRuntime := run.RuntimeState
		live.MarkStalled(run, now, time.Duration(cfg.StallTimeoutSeconds)*time.Second)
		if prevRuntime != run.RuntimeState {
			run.UpdatedAt = schema.NowRFC3339(now)
			if err := store.UpsertRun(ctx, run); err != nil {
				return nil, err
			}
		}
		if supervision.ShouldAssessStallRecovery(run, cfg, now) && (stallEvaluationNotBefore.IsZero() || !now.Before(stallEvaluationNotBefore)) {
			decision, err := supervision.AssessStalledRun(ctx, store, run, cfg, supervision.StallRecoveryDeps{
				NewEvaluator: func(cfg schema.Config) (supervision.StallRecoveryAssessor, error) {
					if deps.NewEvaluator == nil {
						return evaluator.New(cfg)
					}
					assessor, err := deps.NewEvaluator(cfg)
					if err != nil {
						return nil, err
					}
					call, ok := assessor.(supervision.StallRecoveryAssessor)
					if !ok {
						return nil, nil
					}
					return call, nil
				},
				LoadMissionSnapshot: deps.LoadMissionSnapshot,
				AppendDecision:      deps.AppendDecision,
			})
			if err != nil {
				return nil, err
			}
			switch decision.Action {
			case "wait":
				stallEvaluationNotBefore = now.Add(supervision.StallAssessmentBackoff(cfg))
			case "continue", "restart", "escalate":
				if _, _, err := supervision.ApplyStallDecision(ctx, store, run, decision, supervision.StallRecoveryDeps{
					AppendDecision: deps.AppendDecision,
				}); err != nil {
					return nil, err
				}
				stallEvaluationNotBefore = now.Add(2 * time.Second)
			}
		}
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		default:
		}
		if watcher != nil {
			if _, err := watcher.WaitOrTimeout(ctx, 250*time.Millisecond); err != nil {
				return run, err
			}
		} else {
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return run, ctx.Err()
			case <-timer.C:
			}
		}
		refreshed, err := store.GetRun(ctx, observed.RunID)
		if err != nil {
			return nil, err
		}
		run = refreshed
	}
}

// runChainGates runs verification gates and handles gate failures.
// Returns (finalRun, shouldContinueLoop, error).
// If finalRun != nil, the chain should return it immediately.
// If shouldContinueLoop is true, a retry was scheduled and the loop should continue.
func runChainGates(ctx context.Context, store *storepkg.Store, current *schema.RunRecord, cfg schema.Config, deps ChainDeps) (*schema.RunRecord, bool, error) {
	if deps.LoadMissionSnapshot == nil || deps.RunVerificationGates == nil {
		return nil, false, nil
	}
	m, err := deps.LoadMissionSnapshot(store, current)
	if err != nil {
		return markVerificationBlocked(ctx, store, current, deps, "verification_mission_unavailable", fmt.Sprintf("failed to load mission snapshot: %v", err))
	}
	if m == nil || len(m.VerificationGates) == 0 {
		return nil, false, nil
	}
	gateDeps, err := runChainMissionGateDeps(ctx, store, current, m, cfg)
	if err != nil {
		return markVerificationBlocked(ctx, store, current, deps, "verification_gate_error", fmt.Sprintf("verification gate setup failed: %v", err))
	}
	results, err := deps.RunVerificationGates(ctx, m, current.WorkspaceRoot, gateDeps)
	if err != nil {
		return markVerificationBlocked(ctx, store, current, deps, "verification_gate_error", fmt.Sprintf("verification gate execution failed: %v", err))
	}
	summary, allPassed := missionpkg.GatesSummary(results)
	if deps.Warn != nil {
		deps.Warn(summary)
	}
	if !hasFailedVerificationGates(results) && hasSkippedVerificationGates(results) {
		if deps.AppendDecision != nil {
			_ = deps.AppendDecision(store, current, schema.SupervisoryDecision{
				TS:            schema.NowRFC3339(time.Now()),
				RunID:         current.RunID,
				Response:      "gate_preconditions_unmet",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
		}
		return nil, false, nil
	}
	if allPassed {
		// Log a decision that gates passed.
		if deps.AppendDecision != nil {
			_ = deps.AppendDecision(store, current, schema.SupervisoryDecision{
				TS:            schema.NowRFC3339(time.Now()),
				RunID:         current.RunID,
				Response:      "all_gates_passed",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
		}
		return nil, false, nil
	}
	triageDecision, err := evaluateGateTriage(ctx, cfg, current, m, results, deps.NewEvaluator)
	if err != nil {
		return nil, false, err
	}
	if deps.AppendDecision != nil && triageDecision.UsedEvaluator {
		decision := schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(time.Now()),
			RunID:          current.RunID,
			Type:           "gate_failure_triage",
			Response:       triageDecision.Action,
			Justification:  summary,
			PolicyRef:      "evaluator.gate_triage",
			EvaluatorModel: triageDecision.Meta.Model,
			LatencyMS:      int(triageDecision.Meta.Latency / time.Millisecond),
			InputTokens:    triageDecision.Meta.InputTokens,
			OutputTokens:   triageDecision.Meta.OutputTokens,
			FallbackUsed:   triageDecision.FallbackReason != "",
			FallbackReason: triageDecision.FallbackReason,
			Assessment:     gateTriageAssessmentsJSON(triageDecision.Assessments),
		}
		_ = deps.AppendDecision(store, current, decision)
		_ = missionpkg.TrackEvaluatorHealthFromDecision(store, current, decision)
	}
	switch triageDecision.Action {
	case schema.GateFailureEscalate:
		if deps.AppendDecision != nil {
			_ = deps.AppendDecision(store, current, schema.SupervisoryDecision{
				TS:            schema.NowRFC3339(time.Now()),
				RunID:         current.RunID,
				Response:      "gate_escalation",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
		}
		if deps.Warn != nil {
			deps.Warn("verification gates require human attention")
		}
		return current, false, nil
	case schema.GateFailureRetry:
		if deps.PrepareGateRetryContinue == nil && deps.PrepareGateRetryContinueWithTriage == nil {
			return markVerificationBlocked(ctx, store, current, deps, "verification_retry_unavailable", "verification gate retry required, but no retry planner is configured")
		}
		if deps.AppendDecision != nil {
			_ = deps.AppendDecision(store, current, schema.SupervisoryDecision{
				TS:            schema.NowRFC3339(time.Now()),
				RunID:         current.RunID,
				Response:      "gate_retry",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
		}
		var next *schema.RunRecord
		var warningLines []string
		if deps.PrepareGateRetryContinueWithTriage != nil {
			next, warningLines, err = deps.PrepareGateRetryContinueWithTriage(ctx, store, current, results, triageDecision.Assessments)
		} else {
			next, warningLines, err = deps.PrepareGateRetryContinue(ctx, store, current, results)
		}
		if err != nil {
			var blockedErr *autoiteration.BudgetBlockedError
			if stderrors.As(err, &blockedErr) {
				return markVerificationBlocked(ctx, store, current, deps, blockedErr.Reason, blockedErr.Error())
			}
			return markVerificationBlocked(ctx, store, current, deps, "verification_retry_failed", fmt.Sprintf("verification gate retry preparation failed: %v", err))
		}
		if next == nil {
			return markVerificationBlocked(ctx, store, current, deps, schema.AutoIterationStopReasonIterationBudgetExhausted, "verification gate retry was not scheduled because auto-iteration budget blocked another automatic retry")
		}
		for _, line := range warningLines {
			if deps.Warn != nil {
				deps.Warn(line)
			}
		}
		return nil, true, nil
	default:
		if deps.AppendDecision != nil {
			_ = deps.AppendDecision(store, current, schema.SupervisoryDecision{
				TS:            schema.NowRFC3339(time.Now()),
				RunID:         current.RunID,
				Response:      "gate_failures_ignored",
				Justification: summary,
				PolicyRef:     "verification_gates",
			})
		}
		return nil, false, nil
	}
}

func runChainMissionGateDeps(ctx context.Context, store *storepkg.Store, current *schema.RunRecord, snapshot *schema.Mission, cfg schema.Config) (missionpkg.GateDeps, error) {
	if store == nil || current == nil {
		return missionpkg.GateDeps{}, nil
	}
	missionRunID := strings.TrimSpace(current.MissionRunID)
	if missionRunID == "" {
		return missionpkg.GateDeps{}, nil
	}
	missionRun, err := store.GetMissionRun(ctx, missionRunID)
	if err != nil {
		return missionpkg.GateDeps{}, err
	}
	return missionpkg.GateDeps{
		Artifacts:            missionpkg.MissionRunGateArtifacts(current.WorkspaceRoot, missionRun.MissionRunID, missionRun.Phases, snapshot),
		EvaluatePrecondition: gatePreconditionEvaluator(cfg),
	}, nil
}

// GateRetryPrompt builds a continuation prompt when verification gates fail.
func GateRetryPrompt(run *schema.RunRecord, m *schema.Mission, results []missionpkg.GateResult) string {
	return GateRetryPromptWithTriage(run, m, results, nil)
}

func markVerificationBlocked(ctx context.Context, store *storepkg.Store, current *schema.RunRecord, deps ChainDeps, response, message string) (*schema.RunRecord, bool, error) {
	now := schema.NowRFC3339(time.Now())
	previousTask := current.TaskState
	current.TaskState = schema.TaskBlocked
	current.UpdatedAt = now
	if current.EndedAt == "" {
		current.EndedAt = now
	}
	current.ErrorCode = errs.CodeInternal
	current.ErrorMessage = message
	if previousTask != current.TaskState {
		if err := store.AppendEvent(current, schema.ProviderEvent{
			Source: "orxtr",
			Type:   "task.state.changed",
			Payload: map[string]any{
				"from": previousTask,
				"to":   current.TaskState,
			},
		}); err != nil {
			return nil, false, err
		}
	}
	if err := store.AppendEvent(current, schema.ProviderEvent{
		Source: "orxtr",
		Type:   "run.verification.blocked",
		Payload: map[string]any{
			"response": response,
			"message":  message,
		},
	}); err != nil {
		return nil, false, err
	}
	if deps.AppendDecision != nil {
		_ = deps.AppendDecision(store, current, schema.SupervisoryDecision{
			TS:            now,
			RunID:         current.RunID,
			Response:      response,
			Justification: message,
			PolicyRef:     "verification_gates",
		})
	}
	if deps.Warn != nil {
		deps.Warn(message)
	}
	if err := store.UpsertRun(ctx, current); err != nil {
		return nil, false, err
	}
	return current, false, nil
}

// PrepareAutoContinue builds and persists the next run in an automatic
// continuation chain when policy allows it.
func PrepareAutoContinue(ctx context.Context, store *storepkg.Store, target *schema.RunRecord, deps PrepareAutoContinueDeps) (*schema.RunRecord, []string, error) {
	ok, reason := ShouldAutoContinue(target)
	if !ok {
		if reason == "budget_exhausted_run" || reason == "budget_usage_unavailable_run" {
			appendAutoContinueDecision(store, target, deps.AppendDecision, time.Now, schema.SupervisoryDecision{
				Type:          "auto_continue_blocked",
				Response:      reason,
				Justification: tokenBudgetJustification(reason, target.TokenBudgetStatus, "run"),
				PolicyRef:     "token_budget",
			})
		}
		return nil, nil, nil
	}
	if deps.LoadConfig == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing auto-continue config loader", nil)
	}
	if deps.ContinueWorkspaceInfo == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing auto-continue workspace resolver", nil)
	}
	if deps.PrepareRun == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing auto-continue run preparer", nil)
	}
	if deps.AppendLifecycleEvent == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing lifecycle event sink", nil)
	}
	if deps.UpsertRun == nil {
		return nil, nil, errs.Wrap(errs.CodeInternal, "missing run persistence for auto-continue", nil)
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	// Load mission for mission-aware auto-continue decisions.
	var m *schema.Mission
	if target.MissionPath != "" && deps.LoadMissionSnapshot != nil {
		loaded, err := deps.LoadMissionSnapshot(store, target)
		if err != nil {
			appendAutoContinueDecision(store, target, deps.AppendDecision, nowFn, schema.SupervisoryDecision{
				Type:          "auto_continue_blocked",
				Response:      "mission_snapshot_unavailable",
				Justification: fmt.Sprintf("automatic continuation stopped because the mission snapshot could not be loaded: %v", err),
				PolicyRef:     "mission_snapshot",
			})
			return nil, nil, nil
		}
		m = loaded
	}

	cfg, err := deps.LoadConfig(target)
	if err != nil {
		return nil, nil, err
	}
	if blocked, decision, err := automaticIterationBudgetDecision(ctx, store, target, m, nowFn); err != nil {
		return nil, nil, err
	} else if blocked {
		appendAutoContinueDecision(store, target, deps.AppendDecision, nowFn, decision)
		return nil, nil, nil
	}
	if blocked, decision := AutomaticContinuationBudgetDecision(ctx, store, target, nowFn); blocked {
		appendAutoContinueDecision(store, target, deps.AppendDecision, nowFn, decision)
		return nil, nil, nil
	}

	postRunDecision, err := evaluatePostRunDecision(ctx, cfg, target, m, deps.NewEvaluator)
	if err != nil {
		return nil, nil, err
	}
	if deps.AppendDecision != nil && postRunDecision.UsedEvaluator {
		var assessment json.RawMessage
		confidence := 0.0
		if postRunDecision.Assessment != nil {
			payload, _ := json.Marshal(postRunDecision.Assessment)
			assessment = payload
			confidence = postRunDecision.Assessment.Confidence
		}
		decision := schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(nowFn()),
			RunID:          target.RunID,
			Type:           "post_run_assessment",
			Response:       "evaluator_post_run_assessed",
			Justification:  fmt.Sprintf("continue=%t", postRunDecision.Assessment.ShouldContinue),
			PolicyRef:      "evaluator.post_run",
			Detail:         postRunDecision.Reason,
			EvaluatorModel: postRunDecision.AssessmentMeta.Model,
			LatencyMS:      int(postRunDecision.AssessmentMeta.Latency / time.Millisecond),
			InputTokens:    postRunDecision.AssessmentMeta.InputTokens,
			OutputTokens:   postRunDecision.AssessmentMeta.OutputTokens,
			Confidence:     confidence,
			Assessment:     assessment,
		}
		_ = deps.AppendDecision(store, target, decision)
		_ = missionpkg.TrackEvaluatorHealthFromDecision(store, target, decision)
	}
	if deps.AppendDecision != nil && postRunDecision.FallbackReason != "" {
		var assessment json.RawMessage
		confidence := 0.0
		if postRunDecision.Assessment != nil {
			payload, _ := json.Marshal(postRunDecision.Assessment)
			assessment = payload
			confidence = postRunDecision.Assessment.Confidence
		}
		decision := schema.SupervisoryDecision{
			TS:             schema.NowRFC3339(nowFn()),
			RunID:          target.RunID,
			Type:           "post_run_assessment",
			Response:       "evaluator_post_run_fallback",
			Justification:  postRunDecision.FallbackReason,
			PolicyRef:      "evaluator.post_run",
			EvaluatorModel: postRunDecision.AssessmentMeta.Model,
			LatencyMS:      int(postRunDecision.AssessmentMeta.Latency / time.Millisecond),
			InputTokens:    postRunDecision.AssessmentMeta.InputTokens,
			OutputTokens:   postRunDecision.AssessmentMeta.OutputTokens,
			Confidence:     confidence,
			FallbackUsed:   true,
			FallbackReason: postRunDecision.FallbackReason,
			Assessment:     assessment,
		}
		_ = deps.AppendDecision(store, target, decision)
		_ = missionpkg.TrackEvaluatorHealthFromDecision(store, target, decision)
	}
	if !postRunDecision.ShouldContinue {
		// Emit escalation decision when mission triggers or evaluator findings block auto-continue.
		if deps.AppendDecision != nil {
			questions := ""
			if target.Result != nil {
				questions = strings.Join(target.Result.Questions, "; ")
			}
			switch {
			case strings.HasPrefix(postRunDecision.Reason, "escalation_trigger:"):
				trigger := strings.TrimPrefix(postRunDecision.Reason, "escalation_trigger:")
				_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
					TS:            schema.NowRFC3339(nowFn()),
					RunID:         target.RunID,
					AgentQuestion: questions,
					Response:      "escalated_to_user",
					Justification: fmt.Sprintf("escalation trigger matched: %s", trigger),
					PolicyRef:     "escalation_triggers",
				})
			case strings.HasPrefix(postRunDecision.Reason, "evaluator_escalation:"):
				trigger := strings.TrimPrefix(postRunDecision.Reason, "evaluator_escalation:")
				_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
					TS:            schema.NowRFC3339(nowFn()),
					RunID:         target.RunID,
					AgentQuestion: questions,
					Response:      "escalated_to_user",
					Justification: fmt.Sprintf("evaluator escalation matched: %s", trigger),
					PolicyRef:     "evaluator.post_run",
				})
			case postRunDecision.Reason == "evaluator_requires_user_input":
				_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
					TS:            schema.NowRFC3339(nowFn()),
					RunID:         target.RunID,
					AgentQuestion: questions,
					Response:      "escalated_to_user",
					Justification: "evaluator determined the pending question requires human input",
					PolicyRef:     "evaluator.post_run",
				})
			case postRunDecision.Reason == "unresolved_user_input":
				_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
					TS:            schema.NowRFC3339(nowFn()),
					RunID:         target.RunID,
					AgentQuestion: questions,
					Response:      "escalated_to_user",
					Justification: "no deterministic auto-response matched the pending question and evaluator fallback is unavailable",
					PolicyRef:     "auto_response_answers",
				})
			case postRunDecision.Reason == "missing_user_input_questions":
				_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
					TS:            schema.NowRFC3339(nowFn()),
					RunID:         target.RunID,
					AgentQuestion: questions,
					Response:      "escalated_to_user",
					Justification: "provider requested input but supplied no actionable questions, so orxtr stopped instead of guessing",
					PolicyRef:     "auto_response_answers",
				})
			case strings.HasPrefix(postRunDecision.Reason, "evaluator_forbidden_violation:"):
				constraint := strings.TrimPrefix(postRunDecision.Reason, "evaluator_forbidden_violation:")
				_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
					TS:            schema.NowRFC3339(nowFn()),
					RunID:         target.RunID,
					Response:      "escalated_to_user",
					Justification: fmt.Sprintf("evaluator detected a definite forbidden-action violation: %s", constraint),
					PolicyRef:     "evaluator.post_run",
				})
			}
		}
		return nil, nil, nil
	}
	model := target.Model
	if model == "" && deps.ProviderModel != nil {
		model = deps.ProviderModel(cfg, target.Provider)
	}
	effort := target.Effort
	if effort == "" && deps.ProviderEffort != nil {
		effort = deps.ProviderEffort(cfg, target.Provider)
	}
	target.RecoveryClass = continuationRecoveryClass(target)

	// Use mission-aware prompt when a mission is available.
	promptResult := autoContinuePromptResult(target, m, postRunDecision.Resolved)
	prompt := promptResult.Text

	// Persist chosen answers so status/show can inspect what orxtr answered.
	if deps.AppendDecision != nil {
		for _, resolved := range postRunDecision.Resolved {
			if strings.TrimSpace(resolved.Question) == "" || strings.TrimSpace(resolved.SuggestedAnswer) == "" {
				continue
			}
			_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
				TS:            schema.NowRFC3339(nowFn()),
				RunID:         target.RunID,
				Type:          "auto_response_resolution",
				AgentQuestion: resolved.Question,
				Response:      resolved.SuggestedAnswer,
				Justification: resolved.Reason,
				PolicyRef:     resolved.PolicyRef,
				Detail:        resolved.Source,
			})
		}
	}

	// Emit chain-level auto-continue decision after any per-question resolutions.
	if deps.AppendDecision != nil && target.Result != nil && len(target.Result.Questions) > 0 {
		justification := "routine questions were resolved before continuation"
		policyRef := "auto_response_answers"
		if postRunDecision.UsedEvaluator && len(postRunDecision.Resolved) > 0 {
			justification = "routine questions were resolved with evaluator fallback"
			policyRef = "evaluator.post_run"
		} else if len(postRunDecision.Resolved) > 0 {
			justification = "routine questions were resolved deterministically from mission policy"
		}
		_ = deps.AppendDecision(store, target, schema.SupervisoryDecision{
			TS:            schema.NowRFC3339(nowFn()),
			RunID:         target.RunID,
			AgentQuestion: strings.Join(target.Result.Questions, "; "),
			Response:      "auto_continued",
			Justification: justification,
			PolicyRef:     policyRef,
		})
	}

	next, warningLines, err := deps.PrepareRun(ctx, store, cfg, deps.ContinueWorkspaceInfo(target), PrepareInput{
		Prompt:                prompt,
		OriginalPrompt:        OriginalPrompt(target),
		PromptProfile:         promptResult.Profile,
		ProviderName:          target.Provider,
		Mode:                  target.Mode,
		RuleSet:               target.RuleSet,
		ContextMode:           cfg.ContextMode,
		Model:                 model,
		Effort:                effort,
		AllowOutsideGit:       target.AllowOutsideGit,
		ContinueSessionID:     continuationSessionID(target),
		ContinueOfRunID:       target.RunID,
		AutoContinue:          target.AutoContinue,
		AutoContinueLimit:     target.AutoContinueLimit,
		AutoContinueAttempt:   target.AutoContinueAttempt + 1,
		TokenBudgetTotal:      ResolveContinuationTokenBudget(ctx, store, target),
		RunTimeoutSeconds:     target.RunTimeoutSeconds,
		MissionPath:           target.MissionPath,
		PromptMissionAware:    target.MissionPath != "",
		SkipVerificationGates: target.SkipVerificationGates,
		MissionRunID:          target.MissionRunID,
		PhaseIndex:            target.PhaseIndex,
		PhaseName:             target.PhaseName,
		MissionSectionBytes:   promptResult.MissionSectionBytes,
	})
	if err != nil {
		return nil, nil, err
	}
	autoEvent := autoiteration.Event{
		Mechanism:        schema.AutoIterationMechanismProviderContinuation,
		SourcePhase:      strings.TrimSpace(target.PhaseName),
		SourcePhaseIndex: target.PhaseIndex,
		TargetPhase:      strings.TrimSpace(target.PhaseName),
		TargetPhaseIndex: target.PhaseIndex,
		TriggeredAt:      schema.NowRFC3339(nowFn()),
	}
	autoiteration.TagRun(next, autoEvent)
	if err := deps.UpsertRun(ctx, store, next); err != nil {
		return nil, nil, err
	}
	if err := recordMissionAutoIterationEvent(ctx, store, target.MissionRunID, autoEvent); err != nil {
		return nil, nil, err
	}

	target.ContinuedByRunID = next.RunID
	target.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := deps.AppendLifecycleEvent(store, target, "run.auto_continue.scheduled", map[string]any{
		"next_run_id":                 next.RunID,
		"attempt":                     next.AutoContinueAttempt,
		"limit":                       next.AutoContinueLimit,
		"continuation_prompt_profile": promptResult.Profile,
	}); err != nil {
		return nil, nil, err
	}
	if err := deps.UpsertRun(ctx, store, target); err != nil {
		return nil, nil, err
	}
	if err := missionrun.AdvancePhaseRun(ctx, store, target, next, nowFn()); err != nil {
		return nil, nil, err
	}
	return next, warningLines, nil
}

func recordMissionAutoIterationEvent(ctx context.Context, store *storepkg.Store, missionRunID string, event autoiteration.Event) error {
	if store == nil || strings.TrimSpace(missionRunID) == "" {
		return nil
	}
	missionRun, err := store.GetMissionRun(ctx, missionRunID)
	if err != nil || missionRun == nil {
		return err
	}
	autoiteration.RecordEvent(missionRun, event)
	return missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{})
}

func automaticIterationBudgetDecision(ctx context.Context, store *storepkg.Store, target *schema.RunRecord, mission *schema.Mission, nowFn func() time.Time) (bool, schema.SupervisoryDecision, error) {
	if store == nil || target == nil || strings.TrimSpace(target.MissionRunID) == "" {
		return false, schema.SupervisoryDecision{}, nil
	}
	missionRun, err := store.GetMissionRun(ctx, target.MissionRunID)
	if err != nil || missionRun == nil {
		return false, schema.SupervisoryDecision{}, err
	}
	if mission != nil && missionRun.AutoIteration == nil {
		autoiteration.Initialize(missionRun, mission)
	}
	decision := autoiteration.BudgetBeforeEvent(missionRun)
	if !decision.Blocked {
		return false, schema.SupervisoryDecision{}, nil
	}
	ts := schema.NowRFC3339(nowFn())
	autoiteration.RecordStop(missionRun, decision.Reason, decision.Detail, ts)
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		return false, schema.SupervisoryDecision{}, err
	}
	return true, schema.SupervisoryDecision{
		TS:            ts,
		RunID:         target.RunID,
		Type:          "auto_continue_blocked",
		Response:      decision.Reason,
		Justification: decision.Detail,
		PolicyRef:     "auto_iteration",
		Detail:        decision.Detail,
	}, nil
}

func appendAutoContinueDecision(store *storepkg.Store, target *schema.RunRecord, appendDecision func(*storepkg.Store, *schema.RunRecord, schema.SupervisoryDecision) error, nowFn func() time.Time, decision schema.SupervisoryDecision) {
	if appendDecision == nil || target == nil {
		return
	}
	decision.TS = schema.NowRFC3339(nowFn())
	decision.RunID = target.RunID
	_ = appendDecision(store, target, decision)
}

func AutomaticContinuationBudgetDecision(ctx context.Context, store *storepkg.Store, target *schema.RunRecord, nowFn func() time.Time) (bool, schema.SupervisoryDecision) {
	if target == nil {
		return false, schema.SupervisoryDecision{}
	}
	if tokenbudget.BlocksAutomation(target.TokenBudgetStatus) {
		return true, schema.SupervisoryDecision{
			Type:          "auto_continue_blocked",
			Response:      target.TokenBudgetReason,
			Justification: tokenBudgetJustification(target.TokenBudgetReason, target.TokenBudgetStatus, "run"),
			PolicyRef:     "token_budget",
		}
	}
	if store == nil || strings.TrimSpace(target.MissionRunID) == "" {
		return false, schema.SupervisoryDecision{}
	}
	missionRun, err := store.GetMissionRun(ctx, target.MissionRunID)
	if err != nil || missionRun == nil || !tokenbudget.BlocksAutomation(missionRun.TokenBudgetStatus) {
		if err != nil || missionRun == nil {
			return false, schema.SupervisoryDecision{}
		}
		if target.PhaseIndex >= 0 && target.PhaseIndex < len(missionRun.Phases) {
			phase := missionRun.Phases[target.PhaseIndex]
			if tokenbudget.BlocksAutomation(phase.TokenBudgetStatus) {
				return true, schema.SupervisoryDecision{
					TS:            schema.NowRFC3339(nowFn()),
					RunID:         target.RunID,
					Type:          "auto_continue_blocked",
					Response:      phase.TokenBudgetReason,
					Justification: tokenBudgetJustification(phase.TokenBudgetReason, phase.TokenBudgetStatus, "phase"),
					PolicyRef:     "token_budget",
				}
			}
		}
		return false, schema.SupervisoryDecision{}
	}
	return true, schema.SupervisoryDecision{
		TS:            schema.NowRFC3339(nowFn()),
		RunID:         target.RunID,
		Type:          "auto_continue_blocked",
		Response:      missionRun.TokenBudgetReason,
		Justification: tokenBudgetJustification(missionRun.TokenBudgetReason, missionRun.TokenBudgetStatus, "mission"),
		PolicyRef:     "token_budget",
	}
}

func tokenBudgetJustification(reason, status, scope string) string {
	switch strings.TrimSpace(reason) {
	case "budget_exhausted_run", "budget_exhausted_phase", "budget_exhausted_mission":
		return fmt.Sprintf("automatic continuation stopped because the %s token budget is exhausted", scope)
	case "budget_usage_unavailable_run", "budget_usage_unavailable_phase", "budget_usage_unavailable_mission":
		return fmt.Sprintf("automatic continuation stopped because the %s token budget cannot be enforced without reliable provider usage data", scope)
	default:
		return fmt.Sprintf("automatic continuation stopped because the %s token budget status is %s", scope, strings.TrimSpace(status))
	}
}
