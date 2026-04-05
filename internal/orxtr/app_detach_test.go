package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	phasepkg "github.com/mssoftjp/orxtr/internal/phase"
	"github.com/mssoftjp/orxtr/internal/rundir"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
)

func TestSpawnDetachedSupervisorCompletesPreparedRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	config := []byte("default_provider = \"codex\"\n\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"" + codexPath + "\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n\n[providers.claude]\ncommand = \"" + claudePath + "\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:           "run_detached_supervisor",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspaceRoot,
		InvocationCWD:   workspaceRoot,
		Provider:        ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		RuntimeState:    RuntimeQueued,
		TaskState:       TaskInProgress,
		CreatedAt:       nowRFC3339(time.Now()),
		UpdatedAt:       nowRFC3339(time.Now()),
		PromptHash:      "detachedhash",
		AllowOutsideGit: true,
	}
	createPreparedRunForTest(t, store, run, "")

	if err := supervision.SpawnDetachedSupervisor(run.RunID, supervisionSpawnDeps()); err != nil {
		t.Fatalf("spawnDetachedSupervisor(): %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		current, err := store.GetRun(context.Background(), run.RunID)
		if err == nil && current.RuntimeState == RuntimeCompleted && current.TaskState == TaskDone {
			if current.SupervisorPID <= 0 {
				t.Fatalf("SupervisorPID = %d, want > 0", current.SupervisorPID)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	t.Fatalf("detached run did not complete: %+v", current)
}

func TestMissionStartDetachCompletesMissionRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	config := []byte("default_provider = \"codex\"\n\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"" + codexPath + "\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n\n[providers.claude]\ncommand = \"" + claudePath + "\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Detached mission"
tasks = ["plan"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--detach", missionPath}); code != 0 {
		t.Fatalf("Run(mission start --detach) code = %d, stderr=%q", code, stderr.String())
	}

	var payload struct {
		MissionRunID string `json:"mission_run_id"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if payload.MissionRunID == "" {
		t.Fatal("mission detach output did not include mission_run_id")
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		current, err := store.GetMissionRun(context.Background(), payload.MissionRunID)
		if err == nil && current.Status == MissionRunCompleted {
			if len(current.Phases) != 1 || current.Phases[0].RunID == "" {
				t.Fatalf("completed mission run missing phase run: %+v", current)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	current, err := store.GetMissionRun(context.Background(), payload.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	t.Fatalf("detached mission did not complete: %+v", current)
}

func TestMissionApproveResumesDetachedMissionInBackground(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	config := []byte("default_provider = \"codex\"\n\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"" + codexPath + "\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n\n[providers.claude]\ncommand = \"" + claudePath + "\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Detached review mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
gate = "human_approval"

[[phases]]
name = "implement"
prompt = "Implement the change"
provider = "codex"
mode = "inspect"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--detach", missionPath}); code != 0 {
		t.Fatalf("Run(mission start --detach) code = %d, stderr=%q", code, stderr.String())
	}

	var startPayload struct {
		MissionRunID string `json:"mission_run_id"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &startPayload); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}
	if startPayload.MissionRunID == "" {
		t.Fatal("mission detach output did not include mission_run_id")
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	var paused *MissionRun
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		current, err := store.GetMissionRun(context.Background(), startPayload.MissionRunID)
		if err == nil && current.Status == MissionRunPausedApproval {
			paused = current
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if paused == nil {
		current, err := store.GetMissionRun(context.Background(), startPayload.MissionRunID)
		if err != nil {
			t.Fatalf("GetMissionRun(): %v", err)
		}
		t.Fatalf("detached mission did not pause for review: %+v", current)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "approve", "--json", paused.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission approve) code = %d, stderr=%q", code, stderr.String())
	}
	var approvePayload struct {
		MissionRunID string `json:"mission_run_id"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &approvePayload); err != nil {
		t.Fatalf("json.Unmarshal(approve): %v", err)
	}
	if approvePayload.MissionRunID != paused.MissionRunID {
		t.Fatalf("approve payload = %+v", approvePayload)
	}

	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		current, err := store.GetMissionRun(context.Background(), paused.MissionRunID)
		if err == nil && current.Status == MissionRunCompleted {
			if len(current.Phases) != 2 || current.Phases[1].RunID == "" {
				t.Fatalf("completed mission run missing resumed phase: %+v", current)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	current, err := store.GetMissionRun(context.Background(), paused.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	t.Fatalf("detached mission did not complete after approve: %+v", current)
}

func TestSuperviseMissionRunClearsPendingActionAfterClaim(t *testing.T) {
	workspaceRoot, missionPath, app, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Claim detached approve action"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
gate = "human_approval"

[[phases]]
name = "implement"
prompt = "Implement the change"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := nowRFC3339(time.Now().Add(-time.Minute))
	planRun := &RunRecord{
		RunID:         "run_detached_claim_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     now,
		UpdatedAt:     now,
		EndedAt:       now,
		PromptHash:    "claim-plan",
		MissionPath:   missionPath,
		MissionRunID:  "mr_detached_claim",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "plan done",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(context.Background(), planRun); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:    "mr_detached_claim",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		MissionPath:     missionPath,
		CurrentPhase:    0,
		Status:          MissionRunPausedApproval,
		Detached:        true,
		PendingAction:   "approve",
		PendingFeedback: "queued",
		CreatedAt:       now,
		UpdatedAt:       now,
		Phases: []PhaseStatus{
			{Name: "plan", RunID: planRun.RunID, Status: PhaseStatusCompleted},
			{Name: "implement", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	started := make(chan struct{})
	release := make(chan struct{})
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-release
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.Result = &ProviderResult{TaskState: TaskDone, SummaryMD: "done", NextAction: "none"}
		run.UpdatedAt = now
		run.EndedAt = now
		if err := store.UpsertRun(ctx, run); err != nil {
			return nil, err
		}
		return run, nil
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- app.superviseMissionRun(context.Background(), missionRun.MissionRunID)
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("supervisor did not claim and start the detached action")
	}

	reloaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if reloaded.PendingAction != "" || reloaded.PendingFeedback != "" {
		t.Fatalf("pending action was not cleared after supervisor claim: %+v", reloaded)
	}
	if reloaded.SupervisorPID <= 0 {
		t.Fatalf("SupervisorPID = %d, want > 0", reloaded.SupervisorPID)
	}

	close(release)
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("superviseMissionRun(): %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("superviseMissionRun did not finish")
	}
}

func TestSuperviseMissionRunRecoversAckFailureBeforeDetachedAction(t *testing.T) {
	workspaceRoot, missionPath, app, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Ack recovery for detached approve action"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
gate = "human_approval"

[[phases]]
name = "implement"
prompt = "Implement the change"
provider = "codex"
mode = "inspect"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := nowRFC3339(time.Now().Add(-time.Minute))
	planRun := &RunRecord{
		RunID:         "run_detached_ack_failure_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     now,
		UpdatedAt:     now,
		EndedAt:       now,
		PromptHash:    "ack-failure-plan",
		MissionPath:   missionPath,
		MissionRunID:  "mr_detached_ack_failure",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "plan done",
			NextAction: "continue",
		},
	}
	if err := store.UpsertRun(context.Background(), planRun); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:    "mr_detached_ack_failure",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		MissionPath:     missionPath,
		CurrentPhase:    0,
		Status:          MissionRunPausedApproval,
		Detached:        true,
		PendingAction:   "approve",
		PendingFeedback: "queued",
		CreatedAt:       now,
		UpdatedAt:       now,
		Phases: []PhaseStatus{
			{Name: "plan", RunID: planRun.RunID, Status: PhaseStatusCompleted},
			{Name: "implement", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	t.Setenv(missionDetachStartupAckFDEnv, strconv.Itoa(1<<30))

	if err := app.superviseMissionRun(context.Background(), missionRun.MissionRunID); err == nil {
		t.Fatal("superviseMissionRun() error = nil, want ack failure")
	}

	recovered, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if recovered.Status != MissionRunPausedApproval || recovered.SupervisorPID != 0 {
		t.Fatalf("recovered = %+v", recovered)
	}
	if recovered.PendingAction != "" || recovered.PendingFeedback != "" {
		t.Fatalf("recovered pending action was not cleared: %+v", recovered)
	}
}

func TestMissionContinueAcceptSuggestionResumesDetachedDriftMission(t *testing.T) {
	_, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Detached drift mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]

[phases.drift]
enabled = true
evaluate_every_n_turns = 1
mode = "cross"
action = "pause"
max_drift_score = 4
`)

	const suggestion = "Focus only on the requested endpoint."
	app.missionDetachRunner = func(missionRunID string) error {
		return app.superviseMissionRun(context.Background(), missionRunID)
	}
	app.runChainRunnerWithHook = func(ctx context.Context, store *Store, run *RunRecord, hook func(context.Context, *Store, *RunRecord) (bool, error)) (*RunRecord, error) {
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.UpdatedAt = now
		run.EndedAt = now
		if run.IsDriftEvaluation {
			run.TaskState = TaskDone
			run.Result = &ProviderResult{
				TaskState:  TaskDone,
				SummaryMD:  `{"drift_score":4,"classification":"major_drift","explanation":"The run is broadening scope into auth refactoring.","specific_concerns":["Touches unrelated auth files"],"recommended_action":"steer","steering_suggestion":"` + suggestion + `","confidence":0.91}`,
				NextAction: "none",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(eval): %v", err)
			}
			return run, nil
		}
		if run.ContinueOfRunID == "" {
			run.ProviderSessionID = "session-detached-drift"
			run.TaskState = TaskNeedsInput
			run.TurnCount = 1
			run.Result = &ProviderResult{
				TaskState:  TaskNeedsInput,
				SummaryMD:  "Refactoring auth before endpoint work",
				NextAction: "continue",
			}
			if err := store.UpsertRun(ctx, run); err != nil {
				t.Fatalf("UpsertRun(start): %v", err)
			}
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if !paused {
				t.Fatal("detached drift hook did not pause mission run")
			}
			return run, nil
		}
		run.TaskState = TaskDone
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"notes.md": "finished notes",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(continue): %v", err)
		}
		if hook != nil {
			paused, err := hook(ctx, store, run)
			if err != nil {
				return nil, err
			}
			if paused {
				t.Fatal("completed detached drift continuation should not pause")
			}
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--detach", missionPath}); code != 0 {
		t.Fatalf("Run(mission start --detach drift) code = %d, stderr=%q", code, stderr.String())
	}
	var startPayload struct {
		MissionRunID string `json:"mission_run_id"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &startPayload); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	paused, err := store.GetMissionRun(context.Background(), startPayload.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(paused): %v", err)
	}
	if paused.Status != MissionRunPausedDrift {
		t.Fatalf("paused = %+v", paused)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", "--accept-suggestion", paused.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission continue --accept-suggestion detached) code = %d, stderr=%q", code, stderr.String())
	}
	var continuePayload struct {
		MissionRunID string `json:"mission_run_id"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &continuePayload); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if continuePayload.MissionRunID != paused.MissionRunID {
		t.Fatalf("continue payload = %+v", continuePayload)
	}

	completed, err := store.GetMissionRun(context.Background(), paused.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(completed): %v", err)
	}
	if completed.Status != MissionRunCompleted {
		t.Fatalf("completed = %+v", completed)
	}

	run, err := store.GetRun(context.Background(), completed.Phases[0].RunID)
	if err != nil {
		t.Fatalf("GetRun(completed phase): %v", err)
	}
	prompt, err := os.ReadFile(rundir.PromptCompiledPath(store.PathsForRun(run).RunDir))
	if err != nil {
		t.Fatalf("ReadFile(prompt): %v", err)
	}
	if !bytes.Contains(prompt, []byte("Suggested correction")) || !bytes.Contains(prompt, []byte(suggestion)) {
		t.Fatalf("detached accepted drift prompt missing suggestion:\n%s", string(prompt))
	}
}

func TestMissionContinueRestartsDetachedMissionAfterCompletedPhase(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	config := []byte("default_provider = \"codex\"\n\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"" + codexPath + "\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n\n[providers.claude]\ncommand = \"" + claudePath + "\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Detached restart mission"
tasks = ["plan", "implement"]
done_criteria = ["completed"]

[evaluator.phase_completion]
enabled = false

[[phases]]
name = "plan"
prompt = "Create a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "implement"
prompt = "Implement {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	t.Setenv("FAKE_CODEX_ARTIFACTS_JSON", `{"plan.md":"# Plan\n\nContinue after crash.\n","notes.md":"finished notes\n"}`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	mission, missionHash, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(): %v", err)
	}
	missionRun, err := phasepkg.PrepareMissionRun(context.Background(), store, phasepkg.ExecuteInput{
		Mission:     mission,
		MissionPath: missionPath,
		MissionHash: missionHash,
		Config:      cfg,
		Workspace:   workspace,
	}, phasepkg.ExecutorDeps{
		NewMissionRunID: NewMissionRunID,
		Now:             timeNow,
	})
	if err != nil {
		t.Fatalf("PrepareMissionRun(): %v", err)
	}

	planRun := &RunRecord{
		RunID:         "run_detached_restart_plan",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "detached-restart-plan",
		MissionPath:   missionPath,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "plan done",
			NextAction: "implement",
			Questions:  []string{},
			Warnings:   []string{},
			Artifacts: map[string]string{
				"plan.md": "# Plan\n\nContinue after crash.\n",
			},
		},
	}
	if err := store.UpsertRun(context.Background(), planRun); err != nil {
		t.Fatalf("UpsertRun(plan): %v", err)
	}
	if _, err := missionpkg.WriteRunArtifact(store, planRun, "plan.md", []byte("# Plan\n\nContinue after crash.\n"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteRunArtifact(plan): %v", err)
	}
	if _, err := missionpkg.WriteMissionRuntimeArtifact(workspaceRoot, missionRun.MissionRunID, "plan.md", []byte("# Plan\n\nContinue after crash.\n"), missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteMissionRuntimeArtifact(plan): %v", err)
	}
	manifest := missionpkg.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", planRun.RunID)
	if err := missionpkg.WriteArtifactManifest(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}

	missionRun.Detached = true
	missionRun.Status = MissionRunRunning
	missionRun.CurrentPhase = 0
	missionRun.Phases[0] = PhaseStatus{
		Name:      "plan",
		RunID:     planRun.RunID,
		Status:    PhaseStatusCompleted,
		Artifacts: []string{"plan.md"},
	}
	missionRun.Phases[1] = PhaseStatus{
		Name:   "implement",
		Status: PhaseStatusPending,
	}
	missionRun.UpdatedAt = nowRFC3339(time.Now())
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "continue", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission continue detached restart) code = %d, stderr=%q", code, stderr.String())
	}

	var payload struct {
		MissionRunID string `json:"mission_run_id"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(continue): %v", err)
	}
	if payload.MissionRunID != missionRun.MissionRunID {
		t.Fatalf("payload = %+v", payload)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		current, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
		if err == nil && current.Status == MissionRunCompleted {
			if current.Phases[0].RunID != planRun.RunID {
				t.Fatalf("plan phase reran unexpectedly: %+v", current.Phases)
			}
			if len(current.Phases) != 2 || current.Phases[1].RunID == "" {
				t.Fatalf("completed mission run missing implement phase: %+v", current)
			}
			run, err := store.GetRun(context.Background(), current.Phases[1].RunID)
			if err != nil {
				t.Fatalf("GetRun(implement): %v", err)
			}
			prompt, err := os.ReadFile(rundir.PromptCompiledPath(store.PathsForRun(run).RunDir))
			if err != nil {
				t.Fatalf("ReadFile(prompt): %v", err)
			}
			if !bytes.Contains(prompt, []byte("Continue after crash.")) {
				t.Fatalf("implement prompt missing recovered artifact:\n%s", string(prompt))
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	current, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	t.Fatalf("detached mission did not complete after restart: %+v", current)
}

func TestSuperviseMissionRunRecoversDetachedFailure(t *testing.T) {
	workspaceRoot, missionPath, app, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Detached recovery mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
outputs = ["notes.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	mission, missionHash, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(): %v", err)
	}
	missionRun, err := phasepkg.PrepareMissionRun(context.Background(), store, phasepkg.ExecuteInput{
		Mission:     mission,
		MissionPath: missionPath,
		MissionHash: missionHash,
		Config:      cfg,
		Workspace:   workspace,
	}, phasepkg.ExecutorDeps{
		NewMissionRunID: NewMissionRunID,
		Now:             timeNow,
	})
	if err != nil {
		t.Fatalf("PrepareMissionRun(): %v", err)
	}
	missionRun.Detached = true
	missionRun.Status = MissionRunRunning
	missionRun.Phases[0].Status = PhaseStatusRunning
	missionRun.UpdatedAt = nowRFC3339(time.Now())
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	app.runChainRunner = func(context.Context, *Store, *RunRecord) (*RunRecord, error) {
		return nil, Wrap(CodeInternal, "synthetic detached failure", nil)
	}
	if err := app.superviseMissionRun(context.Background(), missionRun.MissionRunID); err == nil {
		t.Fatal("superviseMissionRun() error = nil, want failure")
	}

	recovered, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if recovered.Status != MissionRunPausedFailure || recovered.SupervisorPID != 0 {
		t.Fatalf("recovered = %+v", recovered)
	}
	if recovered.Phases[0].Status != PhaseStatusFailed || recovered.Phases[0].RunID == "" {
		t.Fatalf("recovered.Phases = %+v", recovered.Phases)
	}
}
