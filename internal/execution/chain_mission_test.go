package execution

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/autoiteration"
	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestPrepareAutoContinueWithMission(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	target := &schema.RunRecord{
		RunID:               "run_prev",
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		AutoContinue:        true,
		AutoContinueLimit:   3,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskNeedsInput,
		ProviderSessionID:   "session_1",
		MissionPath:         "/tmp/mission.toml",
		OriginalPrompt:      "Build the API endpoint and ship the tests",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "need clarification",
			Questions: []string{"Should I use the existing API?"},
		},
	}

	m := &schema.Mission{
		Goal:         "Build API endpoint",
		Tasks:        []string{"Create handler", "Add tests"},
		DoneCriteria: []string{"All tests pass"},
		AutoResponsePolicy: []string{
			"Prefer existing patterns",
		},
		AutoResponseAnswers: []schema.AutoResponseAnswer{{
			QuestionMatch: []string{"existing api"},
			Answer:        "Yes. Follow the existing pattern unless it conflicts with explicit mission requirements.",
			Basis:         "Prefer existing patterns.",
		}},
		EscalationTriggers: []string{},
	}

	var gotPrompt string
	var decisions []schema.SupervisoryDecision

	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotPrompt = input.Prompt
			return &schema.RunRecord{
				RunID:               "run_next",
				AutoContinueAttempt: 1,
			}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error {
			return nil
		},
		UpsertRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, run *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		AppendDecision: func(_ *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}

	// Verify the prompt includes mission context.
	if !strings.Contains(gotPrompt, "Build API endpoint") {
		t.Error("prompt does not contain mission goal")
	}
	if !strings.Contains(gotPrompt, "## Original Request") || !strings.Contains(gotPrompt, "Build the API endpoint and ship the tests") {
		t.Error("prompt does not preserve the original request")
	}
	if !strings.Contains(gotPrompt, "Create handler") {
		t.Error("prompt does not contain mission tasks")
	}
	if !strings.Contains(gotPrompt, "Prefer existing patterns") {
		t.Error("prompt does not contain auto-response policy")
	}
	if !strings.Contains(gotPrompt, "paused for routine input") {
		t.Error("prompt does not contain needs_input continuation guidance")
	}

	// Verify a persisted answer decision plus the chain-level continuation decision.
	if len(decisions) != 2 {
		t.Fatalf("expected 2 decisions, got %d", len(decisions))
	}
	resolved := decisions[0]
	if resolved.Type != "auto_response_resolution" {
		t.Fatalf("resolved.Type = %q", resolved.Type)
	}
	if resolved.Response != "Yes. Follow the existing pattern unless it conflicts with explicit mission requirements." {
		t.Fatalf("resolved.Response = %q", resolved.Response)
	}
	if resolved.PolicyRef != "auto_response_answers[0]" {
		t.Fatalf("resolved.PolicyRef = %q", resolved.PolicyRef)
	}
	d := decisions[1]
	if d.Response != "auto_continued" {
		t.Errorf("decision.Response = %q, want %q", d.Response, "auto_continued")
	}
	if d.PolicyRef != "auto_response_answers" {
		t.Errorf("decision.PolicyRef = %q", d.PolicyRef)
	}
	if !strings.Contains(d.AgentQuestion, "Should I use the existing API?") {
		t.Errorf("decision.AgentQuestion = %q", d.AgentQuestion)
	}
}

func TestPrepareAutoContinueAdvancesMissionPhaseRun(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 30, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_phase_continue", WorkspaceRoot: "/tmp/ws_phase_continue"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:               "run_prev",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		AutoContinue:        true,
		AutoContinueLimit:   1,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskNeedsInput,
		ProviderSessionID:   "session_1",
		MissionRunID:        "mr_phase_continue",
		PhaseIndex:          0,
		PhaseName:           "theme",
		CreatedAt:           schema.NowRFC3339(now),
		UpdatedAt:           schema.NowRFC3339(now),
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "need theme choice",
			Questions: []string{"Which theme should I use?"},
		},
	}
	if err := store.UpsertRun(ctx, target); err != nil {
		t.Fatalf("UpsertRun(target): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_phase_continue",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "theme",
			RunID:  target.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	next, _, err := PrepareAutoContinue(ctx, store, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return workspace
		},
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			next := &schema.RunRecord{
				RunID:               "run_next",
				WorkspaceID:         workspace.WorkspaceID,
				WorkspaceRoot:       workspace.WorkspaceRoot,
				Provider:            schema.ProviderCodex,
				Mode:                schema.ModeInspect,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				AutoContinue:        true,
				AutoContinueLimit:   1,
				AutoContinueAttempt: 1,
				MissionRunID:        "mr_phase_continue",
				PhaseIndex:          0,
				PhaseName:           "theme",
				CreatedAt:           schema.NowRFC3339(now),
				UpdatedAt:           schema.NowRFC3339(now),
			}
			if err := s.UpsertRun(ctx, next); err != nil {
				return nil, nil, err
			}
			return next, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error {
			return nil
		},
		UpsertRun: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord) error {
			return s.UpsertRun(ctx, run)
		},
		Now: func() time.Time { return now.Add(5 * time.Second) },
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}

	reloadedMissionRun, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if reloadedMissionRun.Phases[0].RunID != next.RunID {
		t.Fatalf("phase run id = %q, want %q", reloadedMissionRun.Phases[0].RunID, next.RunID)
	}
	if reloadedMissionRun.Status != schema.MissionRunRunning {
		t.Fatalf("mission status = %q, want %q", reloadedMissionRun.Status, schema.MissionRunRunning)
	}
	reloadedTarget, err := store.GetRun(ctx, target.RunID)
	if err != nil {
		t.Fatalf("GetRun(target): %v", err)
	}
	if reloadedTarget.RecoveryClass != "routine_input" {
		t.Fatalf("RecoveryClass = %q, want %q", reloadedTarget.RecoveryClass, "routine_input")
	}
}

func TestPrepareAutoContinueAdvancesMissionPhaseRunForInterruptedRetryableRun(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 45, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_phase_interrupted", WorkspaceRoot: "/tmp/ws_phase_interrupted"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:               "run_interrupted",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspace.WorkspaceRoot,
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeInterrupted,
		TaskState:           schema.TaskRetryable,
		ProviderSessionID:   "session_interrupted",
		ErrorMessage:        "provider process disappeared after partial progress",
		MissionRunID:        "mr_phase_interrupted",
		PhaseIndex:          0,
		PhaseName:           "implement",
		CreatedAt:           schema.NowRFC3339(now),
		UpdatedAt:           schema.NowRFC3339(now),
		Result: &schema.ProviderResult{
			TaskState:  schema.TaskRetryable,
			SummaryMD:  "the provider stopped after updating files",
			NextAction: "resume from current workspace state",
		},
	}
	if err := store.UpsertRun(ctx, target); err != nil {
		t.Fatalf("UpsertRun(target): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  target.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "implement",
			RunID:  target.RunID,
			Status: schema.PhaseStatusRunning,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	next, _, err := PrepareAutoContinue(ctx, store, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return workspace
		},
		PrepareRun: func(_ context.Context, s *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			next := &schema.RunRecord{
				RunID:               "run_interrupted_retry",
				WorkspaceID:         workspace.WorkspaceID,
				WorkspaceRoot:       workspace.WorkspaceRoot,
				Provider:            schema.ProviderCodex,
				Mode:                schema.ModeInspect,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				AutoContinue:        true,
				AutoContinueLimit:   2,
				AutoContinueAttempt: 1,
				MissionRunID:        target.MissionRunID,
				PhaseIndex:          0,
				PhaseName:           target.PhaseName,
				CreatedAt:           schema.NowRFC3339(now),
				UpdatedAt:           schema.NowRFC3339(now),
			}
			if err := s.UpsertRun(ctx, next); err != nil {
				return nil, nil, err
			}
			return next, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error {
			return nil
		},
		UpsertRun: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord) error {
			return s.UpsertRun(ctx, run)
		},
		Now: func() time.Time { return now.Add(5 * time.Second) },
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}
	if next.RunID != "run_interrupted_retry" {
		t.Fatalf("next.RunID = %q, want run_interrupted_retry", next.RunID)
	}

	reloadedMissionRun, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if reloadedMissionRun.Phases[0].RunID != next.RunID {
		t.Fatalf("phase run id = %q, want %q", reloadedMissionRun.Phases[0].RunID, next.RunID)
	}
	if reloadedMissionRun.Status != schema.MissionRunRunning {
		t.Fatalf("mission status = %q, want %q", reloadedMissionRun.Status, schema.MissionRunRunning)
	}

	reloadedTarget, err := store.GetRun(ctx, target.RunID)
	if err != nil {
		t.Fatalf("GetRun(target): %v", err)
	}
	if reloadedTarget.ContinuedByRunID != next.RunID {
		t.Fatalf("ContinuedByRunID = %q, want %q", reloadedTarget.ContinuedByRunID, next.RunID)
	}
	if reloadedTarget.RecoveryClass != "retryable_failure" {
		t.Fatalf("RecoveryClass = %q, want %q", reloadedTarget.RecoveryClass, "retryable_failure")
	}
}

func TestPrepareAutoContinueEscalation(t *testing.T) {
	target := &schema.RunRecord{
		RunID:               "run_prev",
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		AutoContinue:        true,
		AutoContinueLimit:   3,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskRetryable,
		ProviderSessionID:   "session_1",
		MissionPath:         "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskRetryable,
			SummaryMD: "Need to perform a database schema migration",
			Questions: []string{"Should I proceed with the schema migration?"},
		},
	}

	m := &schema.Mission{
		Goal:               "Build API endpoint",
		EscalationTriggers: []string{"schema migration"},
	}

	var decisions []schema.SupervisoryDecision

	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{
				Evaluator: schema.EvaluatorConfig{
					Enabled: true,
					PostRun: schema.EvaluatorToggle{Enabled: true},
				},
			}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{}
		},
		NewEvaluator: func(schema.Config) (postRunAssessor, error) {
			return fakePostRunAssessor{result: &evaluator.PostRunResult{
				Assessment: &evaluator.PostRunAssessment{
					ShouldContinue: false,
					Escalation: evaluator.EscalationAssessment{
						Needed:  true,
						Trigger: "schema migration",
						Reason:  "Requires operator approval.",
					},
					Questions:   []evaluator.QuestionAssessment{},
					Constraints: evaluator.ConstraintAssessment{},
					Confidence:  0.92,
				},
			}}, nil
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called on evaluator escalation")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error {
			return nil
		},
		UpsertRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		AppendDecision: func(_ *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil (escalation should stop chain), got non-nil")
	}

	// Verify an escalation decision was emitted.
	if len(decisions) < 1 {
		t.Fatalf("expected at least 1 escalation-related decision, got %d", len(decisions))
	}
	var escalated *schema.SupervisoryDecision
	for i := range decisions {
		if decisions[i].Response == "escalated_to_user" {
			escalated = &decisions[i]
			break
		}
	}
	if escalated == nil {
		t.Fatalf("decisions = %+v, want escalated_to_user", decisions)
	}
	if !strings.Contains(escalated.Justification, "schema migration") {
		t.Errorf("decision.Justification = %q", escalated.Justification)
	}
}

func TestPrepareAutoContinueNoMission(t *testing.T) {
	// Verify that PrepareAutoContinue still works without a mission.
	target := &schema.RunRecord{
		RunID:               "run_prev",
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		AutoContinue:        true,
		AutoContinueLimit:   3,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskRetryable,
		ProviderSessionID:   "session_1",
	}

	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{}
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			if strings.Contains(input.Prompt, "## Mission") {
				t.Error("prompt should not contain mission section when no mission")
			}
			return &schema.RunRecord{RunID: "run_next"}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error {
			return nil
		},
		UpsertRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation, got nil")
	}
}

func TestPrepareAutoContinueUsesEvaluatorResolvedAnswers(t *testing.T) {
	target := &schema.RunRecord{
		RunID:               "run_prev",
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		AutoContinue:        true,
		AutoContinueLimit:   3,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskNeedsInput,
		ProviderSessionID:   "session_1",
		MissionPath:         "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "need clarification",
			Questions: []string{"Should I keep the generated OpenAPI field names exactly as-is?"},
		},
	}
	m := &schema.Mission{
		Goal:               "Build API endpoint",
		Tasks:              []string{"Create handler"},
		AutoResponsePolicy: []string{"Prefer existing patterns"},
	}

	var gotPrompt string
	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{
				ContextMode: "full",
				Evaluator: schema.EvaluatorConfig{
					Enabled: true,
					PostRun: schema.EvaluatorToggle{Enabled: true},
				},
			}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		NewEvaluator: func(schema.Config) (postRunAssessor, error) {
			return fakePostRunAssessor{result: &evaluator.PostRunResult{
				Assessment: &evaluator.PostRunAssessment{
					ShouldContinue: true,
					Questions: []evaluator.QuestionAssessment{{
						Question:        "Should I keep the generated OpenAPI field names exactly as-is?",
						AutoAnswerable:  true,
						SuggestedAnswer: "Yes. Follow the existing API and service-layer pattern.",
						Reason:          "Mission policy prefers existing patterns.",
					}},
					Constraints: evaluator.ConstraintAssessment{},
					Confidence:  0.93,
				},
				Meta: evaluator.EvalMeta{Model: "gpt-5.4-medium"},
			}}, nil
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotPrompt = input.Prompt
			return &schema.RunRecord{RunID: "run_next", AutoContinueAttempt: 1}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error {
			return nil
		},
		UpsertRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}
	for _, needle := range []string{
		"## Auto-Resolved Questions",
		"Yes. Follow the existing API and service-layer pattern.",
		"Mission policy prefers existing patterns.",
	} {
		if !strings.Contains(gotPrompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, gotPrompt)
		}
	}
	if strings.Contains(gotPrompt, "Outstanding questions from the previous run") {
		t.Fatalf("resolved question should not remain outstanding:\n%s", gotPrompt)
	}
	if len(decisions) < 2 {
		t.Fatalf("expected evaluator and auto-continue decisions, got %d", len(decisions))
	}
	var sawResolved bool
	var sawPostRun bool
	for _, decision := range decisions {
		if decision.Type == "auto_response_resolution" {
			sawResolved = true
			if decision.PolicyRef != "evaluator.post_run" {
				t.Fatalf("resolved decision policy = %q", decision.PolicyRef)
			}
			if decision.Response != "Yes. Follow the existing API and service-layer pattern." {
				t.Fatalf("resolved decision response = %q", decision.Response)
			}
		}
		if decision.Response != "evaluator_post_run_assessed" {
			continue
		}
		sawPostRun = true
		if decision.Type != "post_run_assessment" {
			t.Fatalf("decision.Type = %q, want post_run_assessment", decision.Type)
		}
		if decision.EvaluatorModel != "gpt-5.4-medium" {
			t.Fatalf("decision.EvaluatorModel = %q", decision.EvaluatorModel)
		}
		if decision.Confidence != 0.93 {
			t.Fatalf("decision.Confidence = %v", decision.Confidence)
		}
		if !strings.Contains(string(decision.Assessment), `"should_continue":true`) {
			t.Fatalf("decision.Assessment = %s", string(decision.Assessment))
		}
	}
	if !sawPostRun {
		t.Fatalf("decisions missing evaluator_post_run_assessed: %+v", decisions)
	}
	if !sawResolved {
		t.Fatalf("decisions missing auto_response_resolution: %+v", decisions)
	}
}

func TestPrepareAutoContinueUsesStructuredMissionAutoResponseAnswers(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_structured_policy_prev",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "need one routine answer",
			Questions: []string{"Should I keep the existing API shape?"},
		},
	}
	m := &schema.Mission{
		Goal: "Build API endpoint",
		AutoResponseAnswers: []schema.AutoResponseAnswer{{
			QuestionMatch: []string{"existing api shape", "existing api"},
			Answer:        "Yes. Keep the existing API shape unless a mission constraint requires a breaking change.",
			Basis:         "The mission prefers compatibility-preserving routine choices.",
		}},
	}

	var gotPrompt string
	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotPrompt = input.Prompt
			return &schema.RunRecord{RunID: "run_structured_policy_next", AutoContinueAttempt: 1}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}
	for _, needle := range []string{
		"Yes. Keep the existing API shape unless a mission constraint requires a breaking change.",
		"Policy: auto_response_answers[0]",
		"The mission prefers compatibility-preserving routine choices.",
	} {
		if !strings.Contains(gotPrompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, gotPrompt)
		}
	}
	if len(decisions) < 2 || decisions[0].PolicyRef != "auto_response_answers[0]" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestPrepareAutoContinueUsesDeterministicAutoResponseAnswer(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_policy_rule_prev",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "need one routine answer",
			Questions: []string{"Should I keep the existing API shape?"},
		},
	}
	m := &schema.Mission{
		Goal:               "Build API endpoint",
		AutoResponsePolicy: []string{"Prefer existing patterns"},
		AutoResponseAnswers: []schema.AutoResponseAnswer{{
			QuestionMatch: []string{"existing api shape", "existing api"},
			Answer:        "Yes. Keep the existing API shape unless a mission constraint requires a breaking change.",
		}},
	}

	var gotPrompt string
	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotPrompt = input.Prompt
			return &schema.RunRecord{RunID: "run_policy_rule_next", AutoContinueAttempt: 1}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}
	for _, needle := range []string{
		"## Recovery Context",
		"Class: routine_input",
		"Yes. Keep the existing API shape unless a mission constraint requires a breaking change.",
		"Policy: auto_response_answers[0]",
	} {
		if !strings.Contains(gotPrompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, gotPrompt)
		}
	}
	if len(decisions) < 2 || decisions[0].PolicyRef != "auto_response_answers[0]" || decisions[0].Detail != "deterministic" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestPrepareAutoContinueEscalatesWhenRoutineInputHasNoDeterministicAnswer(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_unresolved_policy_prev",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "need a real decision",
			Questions: []string{"Which unsupported database vendor should I target?"},
		},
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called when no deterministic answer exists")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{Goal: "Build API endpoint", AutoResponsePolicy: []string{"Prefer existing patterns"}}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when no deterministic answer exists")
	}
	if len(decisions) != 1 || decisions[0].Response != "escalated_to_user" {
		t.Fatalf("decisions = %+v", decisions)
	}
	if !strings.Contains(decisions[0].Justification, "no deterministic auto-response matched") {
		t.Fatalf("decision justification = %q", decisions[0].Justification)
	}
}

func TestPrepareAutoContinueBlocksWhenMissionSnapshotUnavailable(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_missing_mission",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called when the mission snapshot is unavailable")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return nil, errors.New("snapshot missing")
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when mission snapshot load fails")
	}
	if len(decisions) != 1 {
		t.Fatalf("decisions = %+v", decisions)
	}
	if decisions[0].Response != "mission_snapshot_unavailable" {
		t.Fatalf("decision response = %q", decisions[0].Response)
	}
	if decisions[0].Type != "auto_continue_blocked" {
		t.Fatalf("decision type = %q", decisions[0].Type)
	}
	if !strings.Contains(decisions[0].Justification, "snapshot missing") {
		t.Fatalf("decision justification = %q", decisions[0].Justification)
	}
}

func TestPrepareAutoContinueEscalatesNeedsInputWithoutQuestions(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_empty_questions",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "I need input before continuing.",
			Questions: []string{" ", "\n\t"},
		},
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called when needs_input has no actionable questions")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{Goal: "Build API endpoint"}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when no actionable questions are present")
	}
	if len(decisions) != 1 || decisions[0].Response != "escalated_to_user" {
		t.Fatalf("decisions = %+v", decisions)
	}
	if !strings.Contains(decisions[0].Justification, "supplied no actionable questions") {
		t.Fatalf("decision justification = %q", decisions[0].Justification)
	}
}

func TestPrepareAutoContinueBlocksWhenMissionBudgetIsExhausted(t *testing.T) {
	store := openTestStore(t, time.Date(2026, 3, 24, 0, 0, 0, 0, time.UTC))
	defer func() { _ = store.Close() }()

	missionRun := &schema.MissionRun{
		MissionRunID:      "mr_budget",
		WorkspaceID:       "ws_budget",
		MissionPath:       "/tmp/mission.toml",
		Status:            schema.MissionRunRunning,
		TokenBudgetTotal:  300,
		TokenBudgetStatus: schema.TokenBudgetStatusExhausted,
		TokenBudgetReason: "budget_exhausted_mission",
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:             "run_budget",
		WorkspaceID:       missionRun.WorkspaceID,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		ProviderSessionID: "session_1",
		MissionRunID:      missionRun.MissionRunID,
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), store, target, PrepareAutoContinueDeps{
		LoadConfig:            func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called when the mission token budget is exhausted")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when mission budget is exhausted")
	}
	if len(decisions) != 1 || decisions[0].Response != "budget_exhausted_mission" || decisions[0].PolicyRef != "token_budget" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestPrepareAutoContinueBlocksWhenPhaseBudgetIsExhausted(t *testing.T) {
	store := openTestStore(t, time.Date(2026, 3, 24, 0, 0, 0, 0, time.UTC))
	defer func() { _ = store.Close() }()

	missionRun := &schema.MissionRun{
		MissionRunID: "mr_phase_budget",
		WorkspaceID:  "ws_phase_budget",
		Status:       schema.MissionRunRunning,
		Phases: []schema.PhaseStatus{{
			Name:              "implement",
			Status:            schema.PhaseStatusRunning,
			TokenBudgetTotal:  120,
			TokenBudgetStatus: schema.TokenBudgetStatusExhausted,
			TokenBudgetReason: "budget_exhausted_phase",
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:             "run_phase_budget",
		WorkspaceID:       missionRun.WorkspaceID,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		ProviderSessionID: "session_1",
		MissionRunID:      missionRun.MissionRunID,
		PhaseIndex:        0,
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), store, target, PrepareAutoContinueDeps{
		LoadConfig:            func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called when the phase token budget is exhausted")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when phase budget is exhausted")
	}
	if len(decisions) != 1 || decisions[0].Response != "budget_exhausted_phase" || decisions[0].PolicyRef != "token_budget" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestPrepareAutoContinueBlocksWhenAutoIterationBudgetIsExhausted(t *testing.T) {
	store := openTestStore(t, time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC))
	defer func() { _ = store.Close() }()

	missionRun := &schema.MissionRun{
		MissionRunID: "mr_auto_iteration_budget",
		WorkspaceID:  "ws_auto_iteration_budget",
		Status:       schema.MissionRunRunning,
		AutoIteration: &schema.AutoIterationState{
			EventCount: 3,
			EventLimit: 3,
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	target := &schema.RunRecord{
		RunID:             "run_auto_iteration_budget",
		WorkspaceID:       missionRun.WorkspaceID,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		ProviderSessionID: "session_1",
		MissionRunID:      missionRun.MissionRunID,
		MissionPath:       "mission.toml",
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), store, target, PrepareAutoContinueDeps{
		LoadConfig:            func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		LoadMissionSnapshot: func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{Phases: []schema.Phase{{Name: "implement"}}}, nil
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called when the auto-iteration budget is exhausted")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when auto-iteration budget is exhausted")
	}
	if len(decisions) != 1 || decisions[0].Response != schema.AutoIterationStopReasonIterationBudgetExhausted || decisions[0].PolicyRef != "auto_iteration" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestPrepareAutoContinueMissionPromptStaysWithinCurrentPhase(t *testing.T) {
	target := &schema.RunRecord{
		RunID:               "run_theme_prev",
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		AutoContinue:        true,
		AutoContinueLimit:   1,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskNeedsInput,
		ProviderSessionID:   "session_1",
		MissionPath:         "/tmp/mission.toml",
		PhaseIndex:          1,
		PhaseName:           "theme",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "Theme selection is required before creating theme.md.",
			Questions: []string{"Which visual direction should I use?"},
		},
	}
	m := &schema.Mission{
		Goal: "Build Aurora Ledger",
		AutoResponseAnswers: []schema.AutoResponseAnswer{{
			QuestionMatch: []string{"visual direction"},
			Answer:        "Use the bold editorial ledger direction documented for this mission and continue to theme.md.",
			Basis:         "The mission already owns the visual direction for this routine continuation.",
		}},
		Phases: []schema.Phase{
			{Name: "plan", Mode: schema.ModeInspect, Outputs: []string{"plan.md"}, Prompt: "write the plan"},
			{
				Name:    "theme",
				Mode:    schema.ModeInspect,
				Outputs: []string{"theme.md"},
				Prompt:  "Ask once, then after the answer create theme.md only.",
			},
			{Name: "build", Mode: schema.ModeMutate, Outputs: []string{"index.html", "styles.css", "app.js", "README.md"}, Prompt: "build the app"},
		},
	}

	var gotPrompt string
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{}
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotPrompt = input.Prompt
			return &schema.RunRecord{RunID: "run_theme_next", AutoContinueAttempt: 1}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error {
			return nil
		},
		UpsertRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}
	for _, needle := range []string{
		"## Current Phase",
		`You are continuing phase 2/3: "theme".`,
		"Only complete this phase. Do not start later phases or mission-level verification in this continuation.",
		"Required outputs for this phase only:",
		"- theme.md",
		"Phase prompt:",
		"Ask once, then after the answer create theme.md only.",
		"Later phases owned by orxtr after this one:",
		"- build -> index.html, styles.css, app.js, README.md",
	} {
		if !strings.Contains(gotPrompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, gotPrompt)
		}
	}
}

func TestPrepareAutoContinueEvaluatorBuildFailureStillEscalatesExplicitMissionTrigger(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_prev",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		AutoContinue:      true,
		AutoContinueLimit: 3,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			SummaryMD: "Need to perform a database schema migration",
			Questions: []string{"Should I proceed with the schema migration?"},
		},
	}
	m := &schema.Mission{
		EscalationTriggers: []string{"schema migration"},
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{
				Evaluator: schema.EvaluatorConfig{
					Enabled: true,
					PostRun: schema.EvaluatorToggle{Enabled: true},
				},
			}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		NewEvaluator: func(schema.Config) (postRunAssessor, error) {
			return fakePostRunAssessor{err: errors.New("boom")}, nil
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			return &schema.RunRecord{RunID: "run_post_run_fallback_no_legacy", AutoContinueAttempt: 1}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected escalation when evaluator build fails and an explicit mission trigger matched")
	}
	sawEscalation := false
	for _, decision := range decisions {
		if decision.Response != "escalated_to_user" {
			continue
		}
		sawEscalation = true
		if !strings.Contains(decision.Justification, "schema migration") {
			t.Fatalf("decision = %#v", decision)
		}
	}
	if !sawEscalation {
		t.Fatalf("decisions = %#v", decisions)
	}
}

func TestPrepareAutoContinueReconcilesEvaluatorParaphraseToOriginalQuestion(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_paraphrase_prev",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "Need one routine confirmation.",
			Questions: []string{"Should I keep the generated OpenAPI field names exactly as-is?"},
		},
	}

	var gotPrompt string
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{
				Evaluator: schema.EvaluatorConfig{
					Enabled: true,
					PostRun: schema.EvaluatorToggle{Enabled: true},
				},
			}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceRoot: "/tmp/work"}
		},
		NewEvaluator: func(schema.Config) (postRunAssessor, error) {
			return fakePostRunAssessor{result: &evaluator.PostRunResult{
				Assessment: &evaluator.PostRunAssessment{
					ShouldContinue: true,
					Questions: []evaluator.QuestionAssessment{{
						Question:        "Keep the generated OpenAPI field names exactly as-is for this change?",
						AutoAnswerable:  true,
						SuggestedAnswer: "Yes. Keep them as-is and follow the current API contract.",
						Reason:          "This is a routine compatibility-preserving choice.",
					}},
					Constraints: evaluator.ConstraintAssessment{},
					Confidence:  0.95,
				},
			}}, nil
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotPrompt = input.Prompt
			return &schema.RunRecord{RunID: "run_paraphrase_next", AutoContinueAttempt: 1}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{Goal: "Build API endpoint"}, nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil {
		t.Fatal("expected continuation run, got nil")
	}
	if !strings.Contains(gotPrompt, "Q: Should I keep the generated OpenAPI field names exactly as-is?") {
		t.Fatalf("prompt did not reconcile to the original question:\n%s", gotPrompt)
	}
	if strings.Contains(gotPrompt, "Outstanding questions from the previous run") {
		t.Fatalf("prompt should not leave the original question outstanding:\n%s", gotPrompt)
	}
}

func TestPrepareAutoContinueRecordsPostRunFallbackMetadata(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_post_run_fallback_meta",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "Need a routine answer.",
			Questions: []string{"Should I preserve the current API shape?"},
		},
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{
				Evaluator: schema.EvaluatorConfig{
					Enabled: true,
					PostRun: schema.EvaluatorToggle{Enabled: true},
				},
			}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceRoot: "/tmp/work"}
		},
		NewEvaluator: func(schema.Config) (postRunAssessor, error) {
			return fakePostRunAssessor{result: &evaluator.PostRunResult{
				Assessment: &evaluator.PostRunAssessment{
					ShouldContinue: true,
					Questions: []evaluator.QuestionAssessment{{
						Question:        "Should I preserve the current API shape?",
						AutoAnswerable:  true,
						SuggestedAnswer: "Yes.",
						Reason:          "Routine compatibility choice.",
					}},
					Constraints: evaluator.ConstraintAssessment{},
					Confidence:  0.2,
				},
				Meta: evaluator.EvalMeta{
					Model:        "gpt-5.4",
					Latency:      350 * time.Millisecond,
					InputTokens:  210,
					OutputTokens: 44,
				},
			}}, nil
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			return &schema.RunRecord{RunID: "run_post_run_fallback_next", AutoContinueAttempt: 1}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{Goal: "Build API endpoint"}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when low-confidence evaluator fallback cannot resolve user input")
	}
	var fallback *schema.SupervisoryDecision
	for i := range decisions {
		if decisions[i].Response == "evaluator_post_run_fallback" {
			fallback = &decisions[i]
			break
		}
	}
	if fallback == nil {
		t.Fatalf("decisions missing evaluator_post_run_fallback: %+v", decisions)
	}
	if fallback.EvaluatorModel != "gpt-5.4" || fallback.LatencyMS != 350 {
		t.Fatalf("fallback evaluator metadata = %+v", fallback)
	}
	if fallback.InputTokens != 210 || fallback.OutputTokens != 44 {
		t.Fatalf("fallback token metadata = %+v", fallback)
	}
	if fallback.Confidence != 0.2 || !strings.Contains(string(fallback.Assessment), `"confidence":0.2`) {
		t.Fatalf("fallback assessment metadata = %+v", fallback)
	}
	var sawEscalation bool
	for i := range decisions {
		if decisions[i].Response == "escalated_to_user" && decisions[i].PolicyRef == "auto_response_answers" {
			sawEscalation = true
			break
		}
	}
	if !sawEscalation {
		t.Fatalf("decisions missing unresolved-user-input escalation: %+v", decisions)
	}
}

func TestPrepareAutoContinueEscalatesWhenEvaluatorMissesOriginalQuestionCoverage(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_duplicate_eval_prev",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskNeedsInput,
		ProviderSessionID: "session_1",
		MissionPath:       "/tmp/mission.toml",
		Result: &schema.ProviderResult{
			TaskState: schema.TaskNeedsInput,
			SummaryMD: "Need two routine confirmations.",
			Questions: []string{
				"Should I keep the generated OpenAPI field names exactly as-is?",
				"Should I keep the existing JSON field order?",
			},
		},
	}

	var decisions []schema.SupervisoryDecision
	next, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{
				Evaluator: schema.EvaluatorConfig{
					Enabled: true,
					PostRun: schema.EvaluatorToggle{Enabled: true},
				},
			}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo { return schema.WorkspaceInfo{} },
		NewEvaluator: func(schema.Config) (postRunAssessor, error) {
			return fakePostRunAssessor{result: &evaluator.PostRunResult{
				Assessment: &evaluator.PostRunAssessment{
					ShouldContinue: true,
					Questions: []evaluator.QuestionAssessment{
						{
							Question:        "Should I keep the generated OpenAPI field names exactly as-is?",
							AutoAnswerable:  true,
							SuggestedAnswer: "Yes. Keep them as-is.",
							Reason:          "Routine compatibility choice.",
						},
						{
							Question:        "Should I keep the generated OpenAPI field names exactly as-is?",
							AutoAnswerable:  true,
							SuggestedAnswer: "Yes. Keep them as-is.",
							Reason:          "Repeated answer.",
						},
					},
					Constraints: evaluator.ConstraintAssessment{},
					Confidence:  0.94,
				},
			}}, nil
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, _ PrepareInput) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareRun should not be called when evaluator coverage misses an original question")
			return nil, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{Goal: "Build API endpoint"}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next != nil {
		t.Fatal("expected nil continuation when evaluator coverage is incomplete")
	}
	var sawEscalation bool
	for _, decision := range decisions {
		if decision.Response == "escalated_to_user" && strings.Contains(decision.Justification, "requires human input") {
			sawEscalation = true
		}
	}
	if !sawEscalation {
		t.Fatalf("decisions = %+v", decisions)
	}
}

type fakePostRunAssessor struct {
	result *evaluator.PostRunResult
	err    error
}

func (f fakePostRunAssessor) PostRunAssessment(context.Context, evaluator.PostRunInput) (*evaluator.PostRunResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}

func TestExecuteRunChainWithGates(t *testing.T) {
	now := time.Date(2026, 4, 1, 14, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_gate", WorkspaceRoot: "/tmp/ws_gate"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_gate",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash1",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	m := &schema.Mission{
		Goal: "Build feature",
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test ./...", FailureAction: "retry"},
		},
	}
	var gatesCalled bool
	var decisions []schema.SupervisoryDecision
	var warnings []string

	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			r.UpdatedAt = schema.NowRFC3339(now)
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(ctx context.Context, s *storepkg.Store, target *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, run *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		RunVerificationGates: func(ctx context.Context, m *schema.Mission, workspaceRoot string, _ mission.GateDeps) ([]mission.GateResult, error) {
			gatesCalled = true
			return []mission.GateResult{
				{Name: "test", Command: "go test ./...", Passed: true, ExitCode: 0, FailureAction: "retry"},
			}, nil
		},
		AppendDecision: func(_ *storepkg.Store, run *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if !gatesCalled {
		t.Fatal("verification gates were not called")
	}
	if finalRun.RunID != "run_gate" {
		t.Errorf("finalRun.RunID = %q, want %q", finalRun.RunID, "run_gate")
	}
	// All gates passed — expect a decision record for it.
	if len(decisions) != 1 || decisions[0].Response != "all_gates_passed" {
		t.Errorf("decisions = %+v", decisions)
	}
}

func TestExecuteRunChainPassesMissionRunArtifactsToVerificationGates(t *testing.T) {
	now := time.Date(2026, 4, 1, 14, 45, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_gate_artifacts", WorkspaceRoot: t.TempDir()}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_gate_artifacts",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		MissionRunID:  "mr_gate_artifacts",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_gate_artifacts",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:      "plan",
			RunID:     run.RunID,
			Status:    schema.PhaseStatusCompleted,
			Artifacts: []string{"plan.md"},
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun: %v", err)
	}

	m := &schema.Mission{
		Goal: "Build feature",
		VerificationGates: []schema.VerificationGate{
			{Name: "artifact-check", Command: "test -s '{{artifact_path:plan.md}}'", FailureAction: "retry"},
		},
	}

	var captured mission.GateDeps
	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			r.UpdatedAt = schema.NowRFC3339(now)
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		RunVerificationGates: func(_ context.Context, _ *schema.Mission, workspaceRoot string, gateDeps mission.GateDeps) ([]mission.GateResult, error) {
			captured = gateDeps
			wantPath := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "artifacts", "plan.md")
			if got := gateDeps.Artifacts["plan.md"].Path; got != wantPath {
				t.Fatalf("gateDeps.Artifacts[plan.md] = %q, want %q", got, wantPath)
			}
			return []mission.GateResult{
				{Name: "artifact-check", Command: "test -s '" + wantPath + "'", Passed: true, ExitCode: 0, FailureAction: "retry"},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
	if len(captured.Artifacts) != 1 {
		t.Fatalf("captured.Artifacts = %#v", captured.Artifacts)
	}
}

func TestExecuteRunChainProvidesGatePreconditionEvaluator(t *testing.T) {
	now := time.Date(2026, 4, 1, 14, 45, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_gate_precondition", WorkspaceRoot: t.TempDir()}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_gate_precondition",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		MissionRunID:  "mr_gate_precondition",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_gate_precondition",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun: %v", err)
	}
	m := &schema.Mission{
		Goal: "Check gate preconditions",
		VerificationGates: []schema.VerificationGate{{
			Name:         "env-gate",
			Command:      "go test ./...",
			Precondition: "provider_auth:claude",
		}},
	}

	var captured mission.GateDeps
	_, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			r.UpdatedAt = schema.NowRFC3339(now)
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		RunVerificationGates: func(_ context.Context, _ *schema.Mission, _ string, gateDeps mission.GateDeps) ([]mission.GateResult, error) {
			captured = gateDeps
			return []mission.GateResult{{Name: "env-gate", Passed: true, ExitCode: 0, FailureAction: schema.GateFailureRetry}}, nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if captured.EvaluatePrecondition == nil {
		t.Fatal("gate precondition evaluator was not provided to verification gates")
	}
}

func TestRecordMissionAutoIterationEventPersistsWorkspaceRuntimeStateWhenStateRootMirrorFails(t *testing.T) {
	now := time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_auto_iteration_local",
		WorkspaceID:            "ws_auto_iteration_local",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		Status:                 schema.MissionRunRunning,
		AutoIteration:          &schema.AutoIterationState{EventLimit: 4},
		CreatedAt:              schema.NowRFC3339(now),
		UpdatedAt:              schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	missionRunDir := store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)
	if err := os.Chmod(missionRunDir, 0o500); err != nil {
		t.Fatalf("Chmod(missionRunDir): %v", err)
	}
	defer func() { _ = os.Chmod(missionRunDir, 0o700) }()

	event := autoiteration.Event{
		Mechanism:        schema.AutoIterationMechanismProviderContinuation,
		SourcePhase:      "implement",
		SourcePhaseIndex: 1,
		TargetPhase:      "implement",
		TargetPhaseIndex: 1,
		TriggeredAt:      schema.NowRFC3339(now.Add(time.Second)),
	}
	if err := recordMissionAutoIterationEvent(ctx, store, missionRun.MissionRunID, event); err != nil {
		t.Fatalf("recordMissionAutoIterationEvent(): %v", err)
	}

	snapshot, err := mission.ReadMissionRunSnapshot(mission.WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID))
	if err != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", err)
	}
	if snapshot == nil || snapshot.AutoIteration == nil {
		t.Fatalf("runtime snapshot = %+v", snapshot)
	}
	if snapshot.AutoIteration.EventCount != 1 {
		t.Fatalf("runtime snapshot EventCount = %d, want 1", snapshot.AutoIteration.EventCount)
	}
	if !executionWarningsContain(snapshot.Warnings, "failed to mirror to state root") {
		t.Fatalf("runtime warnings = %+v", snapshot.Warnings)
	}
}

func TestAutomaticIterationBudgetDecisionPersistsWorkspaceRuntimeStateWhenStateRootMirrorFails(t *testing.T) {
	now := time.Date(2026, 4, 2, 9, 30, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_auto_iteration_budget_local",
		WorkspaceID:            "ws_auto_iteration_budget_local",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		Status:                 schema.MissionRunRunning,
		AutoIteration: &schema.AutoIterationState{
			EventLimit: 1,
			EventCount: 1,
		},
		CreatedAt: schema.NowRFC3339(now),
		UpdatedAt: schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	missionRunDir := store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)
	if err := os.Chmod(missionRunDir, 0o500); err != nil {
		t.Fatalf("Chmod(missionRunDir): %v", err)
	}
	defer func() { _ = os.Chmod(missionRunDir, 0o700) }()

	blocked, decision, err := automaticIterationBudgetDecision(ctx, store, &schema.RunRecord{
		RunID:        "run_auto_iteration_budget",
		MissionRunID: missionRun.MissionRunID,
	}, &schema.Mission{Goal: "budget"}, func() time.Time { return now.Add(2 * time.Second) })
	if err != nil {
		t.Fatalf("automaticIterationBudgetDecision(): %v", err)
	}
	if !blocked {
		t.Fatal("automaticIterationBudgetDecision() blocked = false, want true")
	}
	if decision.Response != schema.AutoIterationStopReasonIterationBudgetExhausted {
		t.Fatalf("decision.Response = %q", decision.Response)
	}

	snapshot, err := mission.ReadMissionRunSnapshot(mission.WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID))
	if err != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", err)
	}
	if snapshot == nil || snapshot.AutoIteration == nil {
		t.Fatalf("runtime snapshot = %+v", snapshot)
	}
	if snapshot.AutoIteration.LastStopReason != schema.AutoIterationStopReasonIterationBudgetExhausted {
		t.Fatalf("runtime LastStopReason = %q", snapshot.AutoIteration.LastStopReason)
	}
	if !executionWarningsContain(snapshot.Warnings, "failed to mirror to state root") {
		t.Fatalf("runtime warnings = %+v", snapshot.Warnings)
	}
}

func executionWarningsContain(warnings []string, want string) bool {
	want = strings.TrimSpace(want)
	for _, warning := range warnings {
		if strings.Contains(strings.TrimSpace(warning), want) {
			return true
		}
	}
	return false
}

func TestExecuteRunChainRecordsMixedPassAndSkipAsPreconditionsUnmet(t *testing.T) {
	now := time.Date(2026, 4, 1, 14, 45, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_gate_partial", WorkspaceRoot: t.TempDir()}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_gate_partial",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		MissionRunID:  "mr_gate_partial",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash_gate_partial",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  run.MissionRunID,
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		CurrentPhase:  0,
		Status:        schema.MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []schema.PhaseStatus{{
			Name:   "plan",
			RunID:  run.RunID,
			Status: schema.PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRun: %v", err)
	}
	m := &schema.Mission{
		Goal: "Partial verification coverage",
		VerificationGates: []schema.VerificationGate{
			{Name: "deterministic", Command: "go test ./...", FailureAction: schema.GateFailureRetry},
			{Name: "environment", Command: "go test ./...", FailureAction: schema.GateFailureRetry, Precondition: "provider_auth:claude"},
		},
	}

	var decisions []schema.SupervisoryDecision
	_, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			r.UpdatedAt = schema.NowRFC3339(now)
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return m, nil
		},
		RunVerificationGates: func(_ context.Context, _ *schema.Mission, _ string, _ mission.GateDeps) ([]mission.GateResult, error) {
			return []mission.GateResult{
				{Name: "deterministic", Passed: true, ExitCode: 0, FailureAction: schema.GateFailureRetry},
				{Name: "environment", Skipped: true, FailureAction: schema.GateFailureRetry, SkipReason: "claude auth is not ready"},
			}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if len(decisions) != 1 || decisions[0].Response != "gate_preconditions_unmet" {
		t.Fatalf("decisions = %+v", decisions)
	}
}

func TestExecuteRunChainSkipsGatesWhenRequested(t *testing.T) {
	now := time.Date(2026, 4, 1, 14, 30, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_skip_gate", WorkspaceRoot: "/tmp/ws_skip_gate"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:                 "run_skip_gate",
		WorkspaceID:           workspace.WorkspaceID,
		WorkspaceRoot:         workspace.WorkspaceRoot,
		Provider:              schema.ProviderCodex,
		Mode:                  schema.ModeInspect,
		RuntimeState:          schema.RuntimeQueued,
		TaskState:             schema.TaskInProgress,
		MissionPath:           "/tmp/mission.toml",
		SkipVerificationGates: true,
		CreatedAt:             schema.NowRFC3339(now),
		UpdatedAt:             schema.NowRFC3339(now),
		PromptHash:            "hash1",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	gatesCalled := false
	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			r.UpdatedAt = schema.NowRFC3339(now)
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{Goal: "skip gates"}, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			gatesCalled = true
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if gatesCalled {
		t.Fatal("verification gates should be skipped")
	}
	if finalRun.RunID != run.RunID {
		t.Fatalf("finalRun.RunID = %q, want %q", finalRun.RunID, run.RunID)
	}
}

func TestExecuteRunChainGateFailureEscalate(t *testing.T) {
	now := time.Date(2026, 4, 1, 15, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_esc", WorkspaceRoot: "/tmp/ws_esc"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_esc",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash1",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	m := &schema.Mission{
		Goal: "Build feature",
		VerificationGates: []schema.VerificationGate{
			{Name: "lint", Command: "golangci-lint run", FailureAction: "escalate"},
		},
	}
	var decisions []schema.SupervisoryDecision
	var warnings []string

	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(ctx context.Context, s *storepkg.Store, target *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) { return m, nil },
		RunVerificationGates: func(ctx context.Context, _ *schema.Mission, _ string, _ mission.GateDeps) ([]mission.GateResult, error) {
			return []mission.GateResult{
				{Name: "lint", Command: "golangci-lint run", Passed: false, ExitCode: 1, FailureAction: "escalate", Output: "lint errors found"},
			}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		Warn: func(line string) { warnings = append(warnings, line) },
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.RunID != "run_esc" {
		t.Errorf("finalRun.RunID = %q", finalRun.RunID)
	}
	// Expect escalation decision.
	found := false
	for _, d := range decisions {
		if d.Response == "gate_escalation" {
			found = true
		}
	}
	if !found {
		t.Errorf("no gate_escalation decision found in %+v", decisions)
	}
}

func TestExecuteRunChainGateFailureRetry(t *testing.T) {
	now := time.Date(2026, 4, 1, 16, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_retry", WorkspaceRoot: "/tmp/ws_retry"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_retry",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash1",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	runRetry := &schema.RunRecord{
		RunID:         "run_retry_2",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash2",
	}

	m := &schema.Mission{
		Goal: "Build feature",
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test ./...", FailureAction: "retry"},
		},
	}
	var gateCallCount int
	var decisions []schema.SupervisoryDecision

	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(ctx context.Context, s *storepkg.Store, target *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) { return m, nil },
		RunVerificationGates: func(ctx context.Context, _ *schema.Mission, _ string, _ mission.GateDeps) ([]mission.GateResult, error) {
			gateCallCount++
			if gateCallCount == 1 {
				return []mission.GateResult{
					{Name: "test", Passed: false, ExitCode: 1, FailureAction: "retry", Output: "FAIL: TestFoo"},
				}, nil
			}
			// Second time gates pass.
			return []mission.GateResult{
				{Name: "test", Passed: true, ExitCode: 0, FailureAction: "retry"},
			}, nil
		},
		PrepareGateRetryContinue: func(ctx context.Context, s *storepkg.Store, current *schema.RunRecord, results []mission.GateResult) (*schema.RunRecord, []string, error) {
			current.ContinuedByRunID = runRetry.RunID
			if err := s.UpsertRun(ctx, current); err != nil {
				return nil, nil, err
			}
			if err := s.UpsertRun(ctx, runRetry); err != nil {
				return nil, nil, err
			}
			return runRetry, nil, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
		Warn: func(string) {},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.RunID != "run_retry_2" {
		t.Errorf("finalRun.RunID = %q, want %q", finalRun.RunID, "run_retry_2")
	}
	if gateCallCount != 2 {
		t.Errorf("gateCallCount = %d, want 2", gateCallCount)
	}
	// Expect gate_retry and all_gates_passed decisions.
	var foundRetry, foundPass bool
	for _, d := range decisions {
		if d.Response == "gate_retry" {
			foundRetry = true
		}
		if d.Response == "all_gates_passed" {
			foundPass = true
		}
	}
	if !foundRetry {
		t.Error("no gate_retry decision found")
	}
	if !foundPass {
		t.Error("no all_gates_passed decision found")
	}
}

func TestExecuteRunChainGateFailureIgnore(t *testing.T) {
	now := time.Date(2026, 4, 1, 16, 30, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_ignore", WorkspaceRoot: "/tmp/ws_ignore"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_ignore",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash-ignore",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	var decisions []schema.SupervisoryDecision
	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{
				Goal: "Build feature",
				VerificationGates: []schema.VerificationGate{
					{Name: "lint", Command: "golangci-lint run", FailureAction: schema.GateFailureIgnore},
				},
			}, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			return []mission.GateResult{
				{Name: "lint", Passed: false, ExitCode: 1, FailureAction: schema.GateFailureIgnore, Output: "lint warnings"},
			}, nil
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.RunID != "run_ignore" {
		t.Fatalf("finalRun.RunID = %q", finalRun.RunID)
	}
	if finalRun.TaskState != schema.TaskDone {
		t.Fatalf("TaskState = %q, want %q", finalRun.TaskState, schema.TaskDone)
	}
	foundIgnored := false
	for _, d := range decisions {
		if d.Response == "gate_failures_ignored" {
			foundIgnored = true
		}
	}
	if !foundIgnored {
		t.Fatalf("decisions = %+v, want gate_failures_ignored", decisions)
	}
}

func TestExecuteRunChainPausesOnRunCompletedCallback(t *testing.T) {
	now := time.Date(2026, 4, 1, 16, 45, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_checkpoint_hook", WorkspaceRoot: "/tmp/ws_checkpoint_hook"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_checkpoint_hook",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash-checkpoint-hook",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	callbackCalled := false
	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskNeedsInput
			r.TurnCount = 2
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			t.Fatal("PrepareAutoContinue should not run after a checkpoint pause")
			return nil, nil, nil
		},
		OnRunCompleted: func(_ context.Context, _ *storepkg.Store, refreshed *schema.RunRecord) (bool, error) {
			callbackCalled = true
			if refreshed.RunID != run.RunID || refreshed.TaskState != schema.TaskNeedsInput || refreshed.TurnCount != 2 {
				t.Fatalf("callback run = %#v", refreshed)
			}
			return true, nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if !callbackCalled {
		t.Fatal("OnRunCompleted was not called")
	}
	if finalRun.RunID != run.RunID || finalRun.TurnCount != 2 {
		t.Fatalf("finalRun = %#v", finalRun)
	}
}

func TestExecuteRunChainGateExecutionErrorBlocksRun(t *testing.T) {
	now := time.Date(2026, 4, 1, 17, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_gate_error", WorkspaceRoot: "/tmp/ws_gate_error"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &schema.RunRecord{
		RunID:         "run_gate_error",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		MissionPath:   "/tmp/mission.toml",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash-gate-error",
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun: %v", err)
	}

	var decisions []schema.SupervisoryDecision
	finalRun, err := ExecuteRunChain(ctx, store, run, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) { return schema.Config{}, nil },
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, r *schema.RunRecord) error {
			r.RuntimeState = schema.RuntimeCompleted
			r.TaskState = schema.TaskDone
			return s.UpsertRun(ctx, r)
		},
		PrepareAutoContinue: func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, []string, error) {
			return nil, nil, nil
		},
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{
				Goal: "Build feature",
				VerificationGates: []schema.VerificationGate{
					{Name: "test", Command: "go test ./...", FailureAction: schema.GateFailureRetry},
				},
			}, nil
		},
		RunVerificationGates: func(context.Context, *schema.Mission, string, mission.GateDeps) ([]mission.GateResult, error) {
			return nil, errors.New("go test binary not found")
		},
		AppendDecision: func(_ *storepkg.Store, _ *schema.RunRecord, d schema.SupervisoryDecision) error {
			decisions = append(decisions, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.TaskState != schema.TaskBlocked {
		t.Fatalf("TaskState = %q, want %q", finalRun.TaskState, schema.TaskBlocked)
	}
	if !strings.Contains(finalRun.ErrorMessage, "verification gate execution failed") {
		t.Fatalf("ErrorMessage = %q", finalRun.ErrorMessage)
	}
	refreshed, err := store.GetRun(ctx, run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if refreshed.TaskState != schema.TaskBlocked {
		t.Fatalf("persisted TaskState = %q, want %q", refreshed.TaskState, schema.TaskBlocked)
	}
	events, err := os.ReadFile(store.PathsForRun(run).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	for _, needle := range []string{`"type":"task.state.changed"`, `"type":"run.verification.blocked"`} {
		if !strings.Contains(string(events), needle) {
			t.Fatalf("events missing %q:\n%s", needle, string(events))
		}
	}
	foundBlocked := false
	for _, d := range decisions {
		if d.Response == "verification_gate_error" {
			foundBlocked = true
		}
	}
	if !foundBlocked {
		t.Fatalf("decisions = %+v, want verification_gate_error", decisions)
	}
}

func TestGateRetryPrompt(t *testing.T) {
	run := &schema.RunRecord{
		RunID:          "run_test",
		OriginalPrompt: "Add feature X with tests and keep the API stable",
	}
	m := &schema.Mission{
		Goal:         "Add feature X",
		DoneCriteria: []string{"Tests pass", "Lint clean"},
	}
	results := []mission.GateResult{
		{Name: "test", Passed: false, ExitCode: 1, FailureAction: "retry", Output: "FAIL: TestFoo\nExpected 1 got 2"},
		{Name: "lint", Passed: true, ExitCode: 0, FailureAction: "retry"},
	}

	prompt := GateRetryPrompt(run, m, results)

	if !strings.Contains(prompt, "Verification Gate Failures") {
		t.Error("prompt missing gate failures heading")
	}
	if !strings.Contains(prompt, "FAIL: TestFoo") {
		t.Error("prompt missing failure output")
	}
	if !strings.Contains(prompt, "Add feature X") {
		t.Error("prompt missing mission goal")
	}
	if !strings.Contains(prompt, "Tests pass") {
		t.Error("prompt missing done criteria")
	}
	if !strings.Contains(prompt, "## Original Request") || !strings.Contains(prompt, "Add feature X with tests and keep the API stable") {
		t.Error("prompt missing original request")
	}
	// Passing gates should not appear in the failure section.
	if strings.Contains(prompt, "lint") && strings.Contains(prompt, "exit 0") {
		t.Error("prompt should not include passing gate commands")
	}
	if !strings.Contains(prompt, "Fix the failing verification gates") {
		t.Error("prompt missing fix instruction")
	}
}
