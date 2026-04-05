package orxtr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestDetachedNotificationPlanForEscalation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"required\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run := &RunRecord{
		RunID:         "run_notify_escalated",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeMutate,
		RuleSet:       "base",
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskNeedsInput,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-30 * time.Second)),
		EndedAt:       nowRFC3339(time.Now().Add(-30 * time.Second)),
		PromptHash:    "notify-escalated",
	}
	createPreparedRunWithPrompt(t, store, run, "notify prompt")
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now().Add(-20 * time.Second)),
		RunID:         run.RunID,
		AgentQuestion: "Should I proceed with the schema migration?",
		Response:      "escalated_to_user",
		Justification: "escalation trigger matched: schema migration",
		PolicyRef:     "escalation_triggers",
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	cfg, err := loadRunConfig(run)
	if err != nil {
		t.Fatalf("loadRunConfig(): %v", err)
	}
	plan, err := detachedNotificationPlanForRun(context.Background(), store, run, cfg)
	if err != nil {
		t.Fatalf("detachedNotificationPlanForRun(): %v", err)
	}
	if plan == nil {
		t.Fatal("plan = nil, want action-required notification")
	}
	if plan.Kind != "action_required" {
		t.Fatalf("plan.Kind = %q, want action_required", plan.Kind)
	}
	if plan.Title != "orxtr: action required — user decision" {
		t.Fatalf("plan.Title = %q", plan.Title)
	}
	if !strings.Contains(plan.Message, "schema migration") {
		t.Fatalf("plan.Message = %q", plan.Message)
	}
}

func TestNotifyDetachedRunExecutesHookAndWritesEvent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"required\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run := &RunRecord{
		RunID:         "run_notify_success",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskNeedsInput,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-30 * time.Second)),
		EndedAt:       nowRFC3339(time.Now().Add(-30 * time.Second)),
		PromptHash:    "notify-success",
		Result: &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "need input",
			NextAction: "wait for user",
			Questions:  []string{"Should I update the changelog too?"},
		},
	}
	createPreparedRunWithPrompt(t, store, run, "notify prompt")

	envPath := filepath.Join(t.TempDir(), "notify.env")
	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "env > '"+envPath+"'")
	}

	if err := notifyDetachedRun(context.Background(), store, run); err != nil {
		t.Fatalf("notifyDetachedRun(): %v", err)
	}

	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	envText := string(envData)
	for _, needle := range []string{
		"ORXTR_NOTIFY_KIND=action_required",
		"ORXTR_NOTIFY_TITLE=orxtr: action required — input needed",
		"ORXTR_NOTIFY_MESSAGE=Should I update the changelog too?",
		"ORXTR_RUN_ID=run_notify_success",
	} {
		if !strings.Contains(envText, needle) {
			t.Fatalf("notification env missing %q:\n%s", needle, envText)
		}
	}

	events, err := os.ReadFile(store.PathsForRun(run).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	if !strings.Contains(string(events), `"type":"run.notification.sent"`) {
		t.Fatalf("events missing notification sent:\n%s", string(events))
	}
}

func TestNotifyDetachedRunFailureWritesEvent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"default\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run := &RunRecord{
		RunID:         "run_notify_failure",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-30 * time.Second)),
		EndedAt:       nowRFC3339(time.Now().Add(-30 * time.Second)),
		PromptHash:    "notify-failure",
	}
	createPreparedRunWithPrompt(t, store, run, "notify prompt")

	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "exit 7")
	}

	if err := notifyDetachedRun(context.Background(), store, run); err == nil {
		t.Fatal("notifyDetachedRun() error = nil, want failure")
	}

	events, err := os.ReadFile(store.PathsForRun(run).NormalizedEvent)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	if !strings.Contains(string(events), `"type":"run.notification.failed"`) {
		t.Fatalf("events missing notification failed:\n%s", string(events))
	}
}

func TestDetachedNotificationPlanForRunSkipsWhenNotifyLevelNone(t *testing.T) {
	run := &RunRecord{
		RunID:        "run_notify_none",
		RuntimeState: RuntimeCompleted,
		TaskState:    TaskNeedsInput,
		Result: &ProviderResult{
			TaskState: TaskNeedsInput,
			Questions: []string{"Should I proceed?"},
		},
	}
	plan, err := detachedNotificationPlanForRun(context.Background(), nil, run, Config{
		UI: UIConfig{
			NotifyLevel:   "none",
			NotifyCommand: "echo notify",
		},
	})
	if err != nil {
		t.Fatalf("detachedNotificationPlanForRun(): %v", err)
	}
	if plan != nil {
		t.Fatalf("plan = %#v, want nil", plan)
	}
}

func TestDetachedNotificationPlanForRunRequiredSkipsCompletion(t *testing.T) {
	run := &RunRecord{
		RunID:        "run_notify_required_done",
		RuntimeState: RuntimeCompleted,
		TaskState:    TaskDone,
		Result: &ProviderResult{
			TaskState: TaskDone,
			SummaryMD: "all good",
		},
	}
	plan, err := detachedNotificationPlanForRun(context.Background(), nil, run, Config{
		UI: UIConfig{
			NotifyLevel:   "required",
			NotifyCommand: "echo notify",
		},
	})
	if err != nil {
		t.Fatalf("detachedNotificationPlanForRun(): %v", err)
	}
	if plan != nil {
		t.Fatalf("plan = %#v, want nil", plan)
	}
}

func TestNotifyDetachedMissionRunExecutesHook(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"required\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_notify_success",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		Status:        MissionRunPausedApproval,
		CurrentPhase:  0,
		Phases: []PhaseStatus{
			{Name: "plan", RunID: "run_plan", Status: PhaseStatusCompleted},
		},
	}

	envPath := filepath.Join(t.TempDir(), "mission-notify.env")
	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "env > '"+envPath+"'")
	}

	if err := notifyDetachedMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("notifyDetachedMissionRun(): %v", err)
	}

	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	envText := string(envData)
	for _, needle := range []string{
		"ORXTR_NOTIFY_KIND=action_required",
		"ORXTR_NOTIFY_TITLE=orxtr: action required — mission review",
		"ORXTR_MISSION_RUN_ID=mr_notify_success",
		"ORXTR_MISSION_PHASE_NAME=plan",
	} {
		if !strings.Contains(envText, needle) {
			t.Fatalf("mission notification env missing %q:\n%s", needle, envText)
		}
	}
}

func TestNotifyMissionCheckpointExecutesHook(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"verbose\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_checkpoint_notify",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		CurrentPhase:  0,
		Phases: []PhaseStatus{
			{Name: "plan", RunID: "run_plan", Status: PhaseStatusCompleted},
		},
	}
	checkpoint := CheckpointRecord{
		Seq:        2,
		PhaseIndex: 0,
		PhaseName:  "plan",
		Reason:     "turn_interval:2",
		Action:     "notify",
		TurnCount:  2,
	}

	envPath := filepath.Join(t.TempDir(), "checkpoint-notify.env")
	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "env > '"+envPath+"'")
	}

	if err := notifyMissionCheckpoint(context.Background(), missionRun, checkpoint); err != nil {
		t.Fatalf("notifyMissionCheckpoint(): %v", err)
	}

	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	envText := string(envData)
	for _, needle := range []string{
		"ORXTR_NOTIFY_KIND=info",
		"ORXTR_NOTIFY_TITLE=orxtr: checkpoint — phase \"plan\"",
		"ORXTR_CHECKPOINT_SEQ=2",
		"ORXTR_CHECKPOINT_ACTION=notify",
		"ORXTR_MISSION_PHASE_NAME=plan",
	} {
		if !strings.Contains(envText, needle) {
			t.Fatalf("checkpoint notification env missing %q:\n%s", needle, envText)
		}
	}
}

func TestNotifyMissionCheckpointSkipsWhenNotifyLevelBelowVerbose(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"default\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_checkpoint_suppressed",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		CurrentPhase:  0,
		Phases:        []PhaseStatus{{Name: "plan", RunID: "run_plan", Status: PhaseStatusCompleted}},
	}
	checkpoint := CheckpointRecord{
		Seq:        1,
		PhaseIndex: 0,
		PhaseName:  "plan",
		Reason:     "turn_interval:1",
		Action:     "notify",
		TurnCount:  1,
	}

	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		t.Fatal("notifyMissionCheckpoint should not execute notification command below verbose")
		return nil
	}

	if err := notifyMissionCheckpoint(context.Background(), missionRun, checkpoint); err != nil {
		t.Fatalf("notifyMissionCheckpoint(): %v", err)
	}
}

func TestNotifyMissionDriftExecutesHook(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"verbose\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_drift_notify",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		CurrentPhase:  0,
		Phases: []PhaseStatus{
			{Name: "plan", RunID: "run_plan", Status: PhaseStatusCompleted},
		},
	}
	drift := DriftRecord{
		Seq:         3,
		PhaseIndex:  0,
		PhaseName:   "plan",
		ActionTaken: "notify",
		TurnCount:   3,
		Result: &schema.DriftResult{
			DriftScore:     21,
			Classification: "major_drift",
			Explanation:    "Too many files changed",
		},
	}

	envPath := filepath.Join(t.TempDir(), "drift-notify.env")
	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "env > '"+envPath+"'")
	}

	if err := notifyMissionDrift(context.Background(), missionRun, drift); err != nil {
		t.Fatalf("notifyMissionDrift(): %v", err)
	}

	envData, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("ReadFile(env): %v", err)
	}
	envText := string(envData)
	for _, needle := range []string{
		"ORXTR_NOTIFY_KIND=info",
		"ORXTR_NOTIFY_TITLE=orxtr: drift detected — phase \"plan\"",
		"ORXTR_DRIFT_SEQ=3",
		"ORXTR_DRIFT_ACTION=notify",
		"ORXTR_DRIFT_CLASSIFICATION=major_drift",
	} {
		if !strings.Contains(envText, needle) {
			t.Fatalf("drift notification env missing %q:\n%s", needle, envText)
		}
	}
}

func TestNotifyMissionDriftSkipsWhenNotifyLevelBelowVerbose(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[ui]\nnotify_level = \"default\"\nnotify_command = \"echo notify\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_drift_suppressed",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		CurrentPhase:  0,
		Phases:        []PhaseStatus{{Name: "plan", RunID: "run_plan", Status: PhaseStatusCompleted}},
	}
	drift := DriftRecord{
		Seq:         1,
		PhaseIndex:  0,
		PhaseName:   "plan",
		ActionTaken: "notify",
		TurnCount:   1,
		Result: &schema.DriftResult{
			DriftScore:     12,
			Classification: "major_drift",
			Explanation:    "Drift detected",
		},
	}

	origExec := execCommandContext
	defer func() { execCommandContext = origExec }()
	execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		t.Fatal("notifyMissionDrift should not execute notification command below verbose")
		return nil
	}

	if err := notifyMissionDrift(context.Background(), missionRun, drift); err != nil {
		t.Fatalf("notifyMissionDrift(): %v", err)
	}
}

func TestDetachedNotificationPlanForMissionRunRequiredSkipsCompletion(t *testing.T) {
	plan := detachedNotificationPlanForMissionRun(&MissionRun{
		MissionRunID: "mr_required_completed",
		Status:       MissionRunCompleted,
		MissionPath:  "mission.toml",
		Phases:       []PhaseStatus{{Name: "plan"}},
	}, Config{
		UI: UIConfig{
			NotifyLevel:   "required",
			NotifyCommand: "echo notify",
		},
	})
	if plan != nil {
		t.Fatalf("plan = %#v, want nil", plan)
	}
}

func TestDetachedNotificationPlanForPausedSavepoint(t *testing.T) {
	plan := detachedNotificationPlanForMissionRun(&MissionRun{
		MissionRunID: "mr_savepoint_notice",
		Status:       MissionRunPausedSavepoint,
		MissionPath:  "mission.toml",
		Phases:       []PhaseStatus{{Name: "plan"}},
	}, Config{
		UI: UIConfig{
			NotifyLevel:   "required",
			NotifyCommand: "echo notify",
		},
	})
	if plan == nil {
		t.Fatal("plan = nil, want notification plan")
	}
	if plan.Title != "orxtr: action required — savepoint recovery" {
		t.Fatalf("plan.Title = %q", plan.Title)
	}
}

func TestDetachedNotificationPlanForRunningEvaluatorDegradedMission(t *testing.T) {
	plan := detachedNotificationPlanForMissionRun(&MissionRun{
		MissionRunID: "mr_eval_degraded_notice",
		Status:       MissionRunRunning,
		MissionPath:  "mission.toml",
		CurrentPhase: 0,
		Phases:       []PhaseStatus{{Name: "plan"}},
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:               schema.EvaluatorHealthDegraded,
			ConsecutiveFallbacks: 3,
			LastFallbackReason:   "low_confidence_gate_triage:0.20",
		},
	}, Config{
		UI: UIConfig{
			NotifyLevel:   "required",
			NotifyCommand: "echo notify",
		},
	})
	if plan == nil {
		t.Fatal("plan = nil, want notification plan")
	}
	if plan.Title != "orxtr: action required — evaluator health degraded" {
		t.Fatalf("plan.Title = %q", plan.Title)
	}
	if !strings.Contains(plan.Message, "low_confidence_gate_triage:0.20") {
		t.Fatalf("plan.Message = %q", plan.Message)
	}
}
