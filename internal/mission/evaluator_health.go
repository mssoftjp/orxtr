package mission

import (
	"context"
	"strings"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

const evaluatorHealthDegradedThreshold = 3

type evaluatorHealthObservation struct {
	Type           string
	EvaluatorModel string
	FallbackReason string
	TS             string
}

type evaluatorHealthUpdate struct {
	BecameDegraded bool
	Recovered      bool
}

func TrackEvaluatorHealthFromDecision(store *storepkg.Store, run *schema.RunRecord, decision schema.SupervisoryDecision) error {
	if store == nil || run == nil {
		return nil
	}
	if strings.TrimSpace(run.WorkspaceID) == "" || strings.TrimSpace(run.MissionRunID) == "" {
		return nil
	}
	observation, ok := evaluatorHealthObservationFromDecision(decision)
	if !ok {
		return nil
	}
	ctx := context.Background()
	return store.WithMissionRunLock(run.WorkspaceID, run.MissionRunID, func() error {
		missionRun, err := store.GetMissionRun(ctx, run.MissionRunID)
		if err != nil || missionRun == nil {
			return err
		}
		update := applyEvaluatorHealthObservation(missionRun, observation)
		if err := store.UpsertMissionRunUnlocked(ctx, missionRun); err != nil {
			return err
		}
		return appendEvaluatorHealthTransitionDecision(store, run, observation, update)
	})
}

func evaluatorHealthObservationFromDecision(decision schema.SupervisoryDecision) (evaluatorHealthObservation, bool) {
	observation := evaluatorHealthObservation{
		Type:           strings.TrimSpace(decision.Type),
		EvaluatorModel: strings.TrimSpace(decision.EvaluatorModel),
		FallbackReason: strings.TrimSpace(decision.FallbackReason),
		TS:             strings.TrimSpace(decision.TS),
	}
	switch observation.Type {
	case "post_run_assessment":
		switch strings.TrimSpace(decision.Response) {
		case "evaluator_post_run_assessed", "evaluator_post_run_fallback":
			return observation, true
		}
	case "gate_failure_triage", "failure_triage_assessment", "phase_quality_gate", "phase_completion_assessment", "checkpoint_auto_assessment":
		if observation.FallbackReason != "" || observation.EvaluatorModel != "" || len(decision.Assessment) > 0 {
			return observation, true
		}
	case "token_budget_boundary":
		if observation.EvaluatorModel != "" || len(decision.Assessment) > 0 {
			return observation, true
		}
	}
	return evaluatorHealthObservation{}, false
}

func applyEvaluatorHealthObservation(missionRun *schema.MissionRun, observation evaluatorHealthObservation) evaluatorHealthUpdate {
	update := evaluatorHealthUpdate{}
	if missionRun == nil {
		return update
	}
	if missionRun.EvaluatorHealth == nil {
		missionRun.EvaluatorHealth = &schema.EvaluatorHealthStatus{}
	}
	health := missionRun.EvaluatorHealth
	previousStatus := strings.TrimSpace(health.Status)
	ts := observation.TS
	if ts == "" {
		ts = schema.NowRFC3339(time.Now())
	}
	health.LastEvaluatorType = observation.Type
	if observation.EvaluatorModel != "" {
		health.LastEvaluatorModel = observation.EvaluatorModel
	}
	if observation.FallbackReason == "" {
		health.Status = schema.EvaluatorHealthHealthy
		health.ConsecutiveFallbacks = 0
		health.DegradedAt = ""
		health.LastSuccessAt = ts
		health.LastSuccessType = observation.Type
		missionRun.UpdatedAt = ts
		update.Recovered = previousStatus == schema.EvaluatorHealthDegraded
		return update
	}
	health.ConsecutiveFallbacks++
	health.LastFallbackAt = ts
	health.LastFallbackType = observation.Type
	health.LastFallbackReason = observation.FallbackReason
	if health.ConsecutiveFallbacks >= evaluatorHealthDegradedThreshold {
		health.Status = schema.EvaluatorHealthDegraded
		if health.DegradedAt == "" {
			health.DegradedAt = ts
		}
	} else if health.Status == "" {
		health.Status = schema.EvaluatorHealthHealthy
	}
	missionRun.UpdatedAt = ts
	update.BecameDegraded = previousStatus != schema.EvaluatorHealthDegraded && health.Status == schema.EvaluatorHealthDegraded
	return update
}

func appendEvaluatorHealthTransitionDecision(store *storepkg.Store, run *schema.RunRecord, observation evaluatorHealthObservation, update evaluatorHealthUpdate) error {
	if store == nil || run == nil {
		return nil
	}
	if !update.BecameDegraded && !update.Recovered {
		return nil
	}
	decision := schema.SupervisoryDecision{
		TS:            observation.TS,
		RunID:         run.RunID,
		Type:          "evaluator_health",
		PolicyRef:     "evaluator.health",
		Detail:        strings.TrimSpace(observation.Type),
		Justification: strings.TrimSpace(observation.FallbackReason),
	}
	switch {
	case update.BecameDegraded:
		decision.Response = "degraded"
		if decision.Justification == "" {
			decision.Justification = "evaluator fallback streak reached the degraded threshold"
		}
	case update.Recovered:
		decision.Response = "recovered"
		if decision.Justification == "" {
			decision.Justification = "evaluator returned to a healthy state after a successful assessment"
		}
	}
	if decision.TS == "" {
		decision.TS = schema.NowRFC3339(time.Now())
	}
	return AppendDecision(store.PathsForRun(run).DecisionsJSONL, decision)
}

func EvaluatorHealthDegraded(missionRun *schema.MissionRun) bool {
	if missionRun == nil || missionRun.EvaluatorHealth == nil {
		return false
	}
	return strings.TrimSpace(missionRun.EvaluatorHealth.Status) == schema.EvaluatorHealthDegraded
}

func EvaluatorHealthDetail(missionRun *schema.MissionRun) string {
	if missionRun == nil || missionRun.EvaluatorHealth == nil {
		return ""
	}
	health := missionRun.EvaluatorHealth
	if reason := strings.TrimSpace(health.LastFallbackReason); reason != "" {
		return reason
	}
	if kind := strings.TrimSpace(health.LastFallbackType); kind != "" {
		return kind
	}
	return ""
}
