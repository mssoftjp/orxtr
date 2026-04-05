package supervision

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type StallRecoveryAssessor interface {
	StallRecovery(context.Context, evaluator.StallRecoveryInput) (*evaluator.StallRecoveryCallResult, error)
}

type StallRecoveryDeps struct {
	NewEvaluator        func(schema.Config) (StallRecoveryAssessor, error)
	LoadMissionSnapshot func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error)
	AppendDecision      func(*storepkg.Store, *schema.RunRecord, schema.SupervisoryDecision) error
	Now                 func() time.Time
}

type StallAssessmentDecision struct {
	Action         string
	Diagnosis      string
	Confidence     float64
	UsedEvaluator  bool
	Meta           evaluator.EvalMeta
	FallbackReason string
}

const stallRecoveryConfidenceThreshold = 0.5

func ShouldAssessStallRecovery(run *schema.RunRecord, cfg schema.Config, now time.Time) bool {
	if run == nil {
		return false
	}
	if run.RuntimeState != schema.RuntimeStalled {
		return false
	}
	_, quietFor, ok := StallQuietDuration(run, now)
	if !ok {
		return false
	}
	return quietFor >= StallAssessmentThreshold(cfg)
}

func StallAssessmentThreshold(cfg schema.Config) time.Duration {
	return time.Duration(cfg.StallTimeoutSeconds+cfg.StallRecoveryGraceSeconds) * time.Second
}

func StallAssessmentBackoff(cfg schema.Config) time.Duration {
	backoff := time.Duration(cfg.StallRecoveryGraceSeconds) * time.Second
	if backoff <= 0 {
		return 5 * time.Second
	}
	return backoff
}

func StallQuietDuration(run *schema.RunRecord, now time.Time) (time.Time, time.Duration, bool) {
	if run == nil || strings.TrimSpace(run.LastEventAt) == "" {
		return time.Time{}, 0, false
	}
	lastEventAt, err := time.Parse(time.RFC3339, run.LastEventAt)
	if err != nil {
		return time.Time{}, 0, false
	}
	return lastEventAt, now.Sub(lastEventAt), true
}

func AssessStalledRun(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, cfg schema.Config, deps StallRecoveryDeps) (StallAssessmentDecision, error) {
	if run == nil {
		return StallAssessmentDecision{Action: "wait"}, nil
	}
	if !cfg.Evaluator.StallRecovery.Enabled {
		return StallAssessmentDecision{
			Action:         "wait",
			Diagnosis:      "stall recovery evaluator is disabled; leaving the run stalled until an explicit recovery signal is available",
			FallbackReason: "stall_recovery_disabled",
		}, nil
	}
	newEvaluator := deps.NewEvaluator
	if newEvaluator == nil {
		newEvaluator = func(cfg schema.Config) (StallRecoveryAssessor, error) {
			return evaluator.New(cfg)
		}
	}
	assessor, err := newEvaluator(cfg)
	if err != nil {
		return StallAssessmentDecision{
			Action:         "wait",
			Diagnosis:      "stall recovery evaluator failed to initialize; leaving the run stalled until assessment is available",
			FallbackReason: fmt.Sprintf("build_evaluator: %v", err),
		}, nil
	}
	if assessor == nil {
		return StallAssessmentDecision{
			Action:         "wait",
			Diagnosis:      "stall recovery evaluator is unavailable for this provider; leaving the run stalled until assessment is available",
			FallbackReason: "missing_stall_recovery_assessor",
		}, nil
	}

	var missionGoal string
	if deps.LoadMissionSnapshot != nil {
		missionSnapshot, err := deps.LoadMissionSnapshot(store, run)
		if err == nil && missionSnapshot != nil {
			missionGoal = missionSnapshot.Goal
		}
	}
	lastEvent, _ := lastProviderEvent(store, run)
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	_, quietFor, _ := StallQuietDuration(run, nowFn())
	input := evaluator.StallRecoveryInput{
		MissionGoal:         missionGoal,
		PhaseName:           run.PhaseName,
		Provider:            run.Provider,
		ProviderSessionID:   run.ProviderSessionID,
		RuntimeState:        run.RuntimeState,
		TurnCount:           run.TurnCount,
		LastEventAt:         run.LastEventAt,
		LastEventType:       lastEvent.Type,
		LastEventPayload:    marshalStallPayload(lastEvent.Payload),
		ElapsedStallSeconds: int(quietFor / time.Second),
		ChangedPaths:        append([]string(nil), run.ChangedPaths...),
		StallTimeoutSeconds: cfg.StallTimeoutSeconds,
		GraceSeconds:        cfg.StallRecoveryGraceSeconds,
	}
	if run.Result != nil {
		input.SummaryMD = run.Result.SummaryMD
		input.NextAction = run.Result.NextAction
		input.Warnings = append([]string(nil), run.Result.Warnings...)
	}
	result, err := assessor.StallRecovery(ctx, input)
	if err != nil {
		return StallAssessmentDecision{
			Action:         "wait",
			Diagnosis:      "stall recovery evaluator failed; leaving the run stalled until assessment is available",
			FallbackReason: err.Error(),
		}, nil
	}
	if result.Assessment.Confidence < stallRecoveryConfidenceThreshold {
		return StallAssessmentDecision{
			Action:         "wait",
			Diagnosis:      "stall recovery evaluator returned low confidence; leaving the run stalled until a stronger signal is available",
			Confidence:     result.Assessment.Confidence,
			UsedEvaluator:  true,
			Meta:           result.Meta,
			FallbackReason: fmt.Sprintf("low_confidence_stall_recovery:%.2f", result.Assessment.Confidence),
		}, nil
	}
	return StallAssessmentDecision{
		Action:        result.Assessment.Action,
		Diagnosis:     result.Assessment.Diagnosis,
		Confidence:    result.Assessment.Confidence,
		UsedEvaluator: true,
		Meta:          result.Meta,
	}, nil
}

func ApplyStallDecision(ctx context.Context, store *storepkg.Store, observed *schema.RunRecord, decision StallAssessmentDecision, deps StallRecoveryDeps) (*schema.RunRecord, bool, error) {
	if observed == nil || store == nil {
		return observed, false, nil
	}
	current, err := store.GetRun(ctx, observed.RunID)
	if err != nil {
		return nil, false, err
	}
	if current.RuntimeState != schema.RuntimeStalled {
		return current, false, nil
	}
	if observed.LastEventSeq != 0 && current.LastEventSeq != observed.LastEventSeq {
		return current, false, nil
	}
	if observed.LastEventAt != "" && current.LastEventAt != observed.LastEventAt {
		return current, false, nil
	}

	cancelPath := rundir.CancelRequestedPath(store.RunDir(current.WorkspaceID, current.RunID))
	if decision.Action != "wait" {
		if _, err := os.Stat(cancelPath); err == nil {
			return current, false, nil
		}
	}
	if err := appendStallDecision(store, current, decision, deps); err != nil {
		return nil, false, err
	}
	if err := persistStallRecoverySummary(ctx, store, current, decision, decision.Action != "wait"); err != nil {
		return nil, false, err
	}
	if decision.Action == "wait" {
		return current, true, nil
	}

	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	current.RecoveryClass = stallRecoveryClass(decision.Action)
	current.ErrorCode = errs.CodeProviderRuntime
	if msg := strings.TrimSpace(decision.Diagnosis); msg != "" {
		current.ErrorMessage = msg
	}
	if decision.Action == "escalate" {
		current.AutoContinue = false
	}
	current.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := store.UpsertRun(ctx, current); err != nil {
		return nil, false, err
	}
	if err := os.WriteFile(cancelPath, []byte("stall recovery requested\n"), 0o600); err != nil {
		return nil, false, err
	}
	return current, true, nil
}

func stallRecoveryClass(action string) string {
	switch strings.TrimSpace(action) {
	case "continue":
		return "stall_continue"
	case "restart":
		return "stall_restart"
	case "escalate":
		return "stall_escalated"
	default:
		return "stall_recovery"
	}
}

func appendStallDecision(store *storepkg.Store, run *schema.RunRecord, decision StallAssessmentDecision, deps StallRecoveryDeps) error {
	if deps.AppendDecision == nil {
		return nil
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	supervisory := schema.SupervisoryDecision{
		TS:            schema.NowRFC3339(nowFn()),
		RunID:         run.RunID,
		Type:          "stall_recovery_assessment",
		Response:      strings.TrimSpace(decision.Action),
		Justification: strings.TrimSpace(decision.Diagnosis),
		PolicyRef:     "evaluator.stall_recovery",
		Confidence:    decision.Confidence,
	}
	if decision.UsedEvaluator {
		supervisory.EvaluatorModel = decision.Meta.Model
		supervisory.LatencyMS = int(decision.Meta.Latency / time.Millisecond)
		supervisory.InputTokens = decision.Meta.InputTokens
		supervisory.OutputTokens = decision.Meta.OutputTokens
	}
	if decision.FallbackReason != "" {
		supervisory.FallbackUsed = true
		supervisory.FallbackReason = decision.FallbackReason
	}
	return deps.AppendDecision(store, run, supervisory)
}

func lastProviderEvent(store *storepkg.Store, run *schema.RunRecord) (schema.ProviderEvent, bool) {
	if store == nil || run == nil {
		return schema.ProviderEvent{}, false
	}
	data, err := os.ReadFile(store.PathsForRun(run).NormalizedEvent)
	if err != nil || len(data) == 0 {
		return schema.ProviderEvent{}, false
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		var event schema.ProviderEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if strings.HasPrefix(event.Type, "provider.") {
			return event, true
		}
	}
	return schema.ProviderEvent{}, false
}

func marshalStallPayload(payload map[string]any) string {
	if len(payload) == 0 {
		return ""
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}
