package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
)

func TestRunStatusUsesLatestWorkspaceRunAndPlainOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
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
		RunID:         "run_status_plain",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "statusplainhash",
	}
	createPreparedRunForTest(t, store, run, "")
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runStatus(context.Background(), nil); code != 0 {
		t.Fatalf("runStatus() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{"run_status_plain", "done", RuntimeCompleted, TaskDone} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runStatus() output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunShowOutputsJSONEventsAndStderr(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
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
		RunID:         "run_show_outputs",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		Model:         "gpt-5-codex",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "showoutputhash",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "summary",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	createPreparedRunForTest(t, store, run, "")
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	paths := store.PathsForRun(run)
	if err := os.WriteFile(paths.NormalizedEvent, []byte("{\"type\":\"run.created\"}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(events): %v", err)
	}
	if err := os.WriteFile(paths.StderrLog, []byte("provider stderr\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stderr): %v", err)
	}

	t.Run("json", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		if code := app.runShow(context.Background(), []string{"--json", run.RunID}); code != 0 {
			t.Fatalf("runShow(--json) code = %d, want 0", code)
		}
		var envelope RunEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatalf("json.Unmarshal(): %v", err)
		}
		if envelope.RunID != run.RunID || envelope.Model != "gpt-5-codex" {
			t.Fatalf("envelope = %+v", envelope)
		}
	})

	t.Run("events", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		if code := app.runShow(context.Background(), []string{"--events", run.RunID}); code != 0 {
			t.Fatalf("runShow(--events) code = %d, want 0", code)
		}
		if got := stdout.String(); !strings.Contains(got, `"type":"run.created"`) {
			t.Fatalf("events output = %q", got)
		}
	})

	t.Run("stderr", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		if code := app.runShow(context.Background(), []string{"--stderr", run.RunID}); code != 0 {
			t.Fatalf("runShow(--stderr) code = %d, want 0", code)
		}
		if got := stdout.String(); !strings.Contains(got, "provider stderr") {
			t.Fatalf("stderr output = %q", got)
		}
	})
}

func TestRunCancelReturnsZeroWhenRunTransitionsInterrupted(t *testing.T) {
	t.Skip("covered by TestRunCancelSucceedsWhenRunTransitionsToInterrupted")
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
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
		RunID:         "run_cancel_success",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "cancelsuccesshash",
	}
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatalf("sleep start: %v", err)
	}
	defer func() {
		if sleeper.Process != nil {
			_ = sleeper.Process.Kill()
			_ = sleeper.Wait()
		}
	}()
	if !PIDAlive(sleeper.Process.Pid) {
		t.Skip("sleep helper process is not alive on this platform")
	}
	run.SupervisorPID = sleeper.Process.Pid
	createPreparedRunForTest(t, store, run, "")
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		refreshed, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			return
		}
		refreshed.RuntimeState = RuntimeInterrupted
		refreshed.TaskState = TaskRetryable
		refreshed.UpdatedAt = nowRFC3339(time.Now())
		refreshed.EndedAt = refreshed.UpdatedAt
		_ = store.UpsertRun(context.Background(), refreshed)
	}()

	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)
	if code := app.runCancel(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runCancel() code = %d, want 0, stderr=%q", code, stderr.String())
	}
}

func TestRunCancelRecoversInterruptedRunAfterSignal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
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
		RunID:         "run_cancel_timeout",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "canceltimeouthash",
	}
	sleeper := exec.Command("sh", "-c", `while :; do sleep 1; done`)
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("sleep start: %v", err)
	}
	defer func() {
		if sleeper.Process != nil {
			_ = syscall.Kill(-sleeper.Process.Pid, syscall.SIGKILL)
			_ = sleeper.Wait()
		}
	}()
	run.ProviderPID = sleeper.Process.Pid
	createPreparedRunForTest(t, store, run, "")
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)
	if code := app.runCancel(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runCancel() code = %d, want 0, stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(rundir.CancelRequestedPath(store.PathsForRun(run).RunDir)); err != nil {
		t.Fatalf("cancel request missing: %v", err)
	}

	refreshed, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if refreshed.RuntimeState != RuntimeInterrupted || refreshed.TaskState != TaskRetryable {
		t.Fatalf("refreshed run = %+v", refreshed)
	}
	if refreshed.ErrorCode == CodeCancelFailed {
		t.Fatalf("ErrorCode = %q, want non-forced cancel path", refreshed.ErrorCode)
	}
}

func TestSpawnDetachedSupervisorExecutesPreparedRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	binDir := t.TempDir()
	_ = writeFakeCodexScript(t, binDir)
	prependTestPath(t, binDir)

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	app := NewApp(io.Discard, io.Discard)
	cfg := DefaultConfig()
	cfg.ExecutionPolicy.AllowOutsideGit = true
	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	run, _, err := app.prepareRun(context.Background(), store, cfg, workspace, prepareRunInput{
		Prompt:          "detached run",
		ProviderName:    ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		ContextMode:     "minimal",
		AllowOutsideGit: true,
	})
	if err != nil {
		t.Fatalf("prepareRun(): %v", err)
	}
	if err := supervision.SpawnDetachedSupervisor(run.RunID, supervisionSpawnDeps()); err != nil {
		t.Fatalf("spawnDetachedSupervisor(): %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		current, err := store.GetRun(context.Background(), run.RunID)
		if err == nil && current.RuntimeState == RuntimeCompleted && current.TaskState == TaskDone {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}

	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	t.Fatalf("detached run final state = %s/%s", current.RuntimeState, current.TaskState)
}
