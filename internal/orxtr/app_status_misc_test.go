package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/ids"
	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRunCancelSucceedsWhenRunTransitionsToInterrupted(t *testing.T) {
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
	sleepCmd := exec.Command("sleep", "30")
	if err := sleepCmd.Start(); err != nil {
		t.Fatalf("sleepCmd.Start(): %v", err)
	}
	defer func() {
		_ = sleepCmd.Process.Kill()
		_, _ = sleepCmd.Process.Wait()
	}()

	run := &RunRecord{
		RunID:         "run_cancel_success",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		SupervisorPID: sleepCmd.Process.Pid,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "cancel-success-hash",
	}
	createPreparedRunWithPrompt(t, store, run, "cancel me")

	go func() {
		time.Sleep(150 * time.Millisecond)
		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			return
		}
		current.RuntimeState = RuntimeInterrupted
		current.TaskState = TaskRetryable
		current.UpdatedAt = nowRFC3339(time.Now())
		current.EndedAt = current.UpdatedAt
		_ = store.UpsertRun(context.Background(), current)
	}()

	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	if code := app.runCancel(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runCancel() code = %d, want 0", code)
	}
}

func TestRunStatusUsesCurrentWorkspaceTextOutput(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_status_default",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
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
		PromptHash:    "statushash",
	}
	createPreparedRunWithPrompt(t, store, run, "status")

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runStatus(context.Background(), nil); code != 0 {
		t.Fatalf("runStatus() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{run.RunID, "done", RuntimeCompleted, TaskDone} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runStatus() output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunShowReadsEventsAndStderrFromCurrentWorkspace(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_show_default",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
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
		PromptHash:    "showhash",
	}
	createPreparedRunWithPrompt(t, store, run, "show")
	paths := store.PathsForRun(run)
	if err := os.WriteFile(paths.NormalizedEvent, []byte("{\"type\":\"custom\"}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(events): %v", err)
	}
	if err := os.WriteFile(paths.StderrLog, []byte("stderr output\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stderr): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{"--events"}); code != 0 {
		t.Fatalf("runShow(--events) code = %d, want 0", code)
	}
	if strings.TrimSpace(stdout.String()) != `{"type":"custom"}` {
		t.Fatalf("runShow(--events) = %q", stdout.String())
	}

	stdout.Reset()
	if code := app.runShow(context.Background(), []string{"--stderr"}); code != 0 {
		t.Fatalf("runShow(--stderr) code = %d, want 0", code)
	}
	if strings.TrimSpace(stdout.String()) != "stderr output" {
		t.Fatalf("runShow(--stderr) = %q", stdout.String())
	}
}

func TestRunShowEventsWatchTailsUntilRunBecomesTerminal(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_show_watch",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "show-watch-hash",
		SupervisorPID: os.Getpid(),
	}
	createPreparedRunWithPrompt(t, store, run, "show watch")
	paths := store.PathsForRun(run)

	go func() {
		time.Sleep(40 * time.Millisecond)
		file, err := os.OpenFile(paths.NormalizedEvent, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = file.WriteString("{\"type\":\"run.created\"}\n")
		time.Sleep(40 * time.Millisecond)
		_, _ = file.WriteString("{\"type\":\"provider.turn.completed\"}\n")
		_ = file.Close()
		current, err := store.GetRun(context.Background(), run.RunID)
		if err != nil {
			return
		}
		current.RuntimeState = RuntimeCompleted
		current.TaskState = TaskDone
		current.UpdatedAt = nowRFC3339(time.Now())
		current.EndedAt = current.UpdatedAt
		_ = store.UpsertRun(context.Background(), current)
	}()

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{"--events", "--watch", run.RunID}); code != 0 {
		t.Fatalf("runShow(--events --watch) code = %d", code)
	}
	text := stdout.String()
	if !strings.Contains(text, `"type":"run.created"`) || !strings.Contains(text, `"type":"provider.turn.completed"`) {
		t.Fatalf("watch output = %q", text)
	}
}

func TestRunShowEventsWatchFollowTransitionsToContinuedRun(t *testing.T) {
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

	parent := &RunRecord{
		RunID:         "run_watch_follow_parent",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "watch-follow-parent",
		SupervisorPID: os.Getpid(),
	}
	createPreparedRunWithPrompt(t, store, parent, "watch follow parent")
	if err := store.UpsertRun(context.Background(), parent); err != nil {
		t.Fatalf("UpsertRun(parent): %v", err)
	}
	parentPaths := store.PathsForRun(parent)

	go func() {
		time.Sleep(40 * time.Millisecond)
		file, err := os.OpenFile(parentPaths.NormalizedEvent, os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = file.WriteString("{\"type\":\"parent.event\"}\n")
			_ = file.Close()
		}

		child := &RunRecord{
			RunID:           "run_watch_follow_child",
			WorkspaceID:     parent.WorkspaceID,
			WorkspaceRoot:   workspaceRoot,
			InvocationCWD:   workspaceRoot,
			Provider:        ProviderCodex,
			Mode:            ModeInspect,
			RuleSet:         "base",
			RuntimeState:    RuntimeRunning,
			TaskState:       TaskInProgress,
			ContinueOfRunID: parent.RunID,
			CreatedAt:       nowRFC3339(time.Now()),
			UpdatedAt:       nowRFC3339(time.Now()),
			PromptHash:      "watch-follow-child",
			SupervisorPID:   os.Getpid(),
		}
		createPreparedRunWithPrompt(t, store, child, "watch follow child")
		if err := store.UpsertRun(context.Background(), child); err != nil {
			return
		}

		currentParent, err := store.GetRun(context.Background(), parent.RunID)
		if err != nil {
			return
		}
		currentParent.ContinuedByRunID = child.RunID
		currentParent.RuntimeState = RuntimeCompleted
		currentParent.TaskState = TaskDone
		currentParent.UpdatedAt = nowRFC3339(time.Now())
		currentParent.EndedAt = currentParent.UpdatedAt
		if err := store.UpsertRun(context.Background(), currentParent); err != nil {
			return
		}

		childPaths := store.PathsForRun(child)
		file, err = os.OpenFile(childPaths.NormalizedEvent, os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = file.WriteString("{\"type\":\"child.event\"}\n")
			_ = file.Close()
		}

		currentChild, err := store.GetRun(context.Background(), child.RunID)
		if err != nil {
			return
		}
		currentChild.RuntimeState = RuntimeCompleted
		currentChild.TaskState = TaskDone
		currentChild.UpdatedAt = nowRFC3339(time.Now())
		currentChild.EndedAt = currentChild.UpdatedAt
		_ = store.UpsertRun(context.Background(), currentChild)
	}()

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if code := app.runShow(ctx, []string{"--events", "--watch", "--follow", parent.RunID}); code != 0 {
		t.Fatalf("runShow(--events --watch --follow) code = %d", code)
	}
	text := stdout.String()
	for _, needle := range []string{`"type":"parent.event"`, `"type":"child.event"`} {
		if !strings.Contains(text, needle) {
			t.Fatalf("watch follow output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunRunsActiveFiltersTerminalRuns(t *testing.T) {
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

	active := &RunRecord{
		RunID:         "run_active_only",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "active-only",
		SupervisorPID: os.Getpid(),
	}
	terminal := &RunRecord{
		RunID:         "run_terminal_hidden",
		WorkspaceID:   active.WorkspaceID,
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
		PromptHash:    "terminal-hidden",
	}
	createPreparedRunWithPrompt(t, store, active, "active")
	createPreparedRunWithPrompt(t, store, terminal, "terminal")
	if err := store.UpsertRun(context.Background(), active); err != nil {
		t.Fatalf("UpsertRun(active): %v", err)
	}
	if err := store.UpsertRun(context.Background(), terminal); err != nil {
		t.Fatalf("UpsertRun(terminal): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runRuns(context.Background(), []string{"--active", "--json"}); code != 0 {
		t.Fatalf("runRuns(--active) code = %d", code)
	}
	var envelopes []RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelopes); err != nil {
		t.Fatalf("json.Unmarshal(envelopes): %v", err)
	}
	if len(envelopes) != 1 || envelopes[0].RunID != active.RunID {
		t.Fatalf("envelopes = %+v", envelopes)
	}
}

func TestRunRunsActiveSkipsRecoveredTerminalRowsAndStillFillsLimit(t *testing.T) {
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

	workspaceID := mustWorkspaceID(t, workspaceRoot)
	now := time.Now().UTC()
	runs := []*RunRecord{
		{
			RunID:         "run_stale_active_newest",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeRunning,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(now.Add(-3 * time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(3 * time.Minute)),
			PromptHash:    "stale-active-newest",
		},
		{
			RunID:         "run_real_active_middle",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeRunning,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(2 * time.Minute)),
			PromptHash:    "real-active-middle",
			SupervisorPID: os.Getpid(),
		},
		{
			RunID:         "run_real_active_oldest",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeStalled,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(time.Minute)),
			PromptHash:    "real-active-oldest",
			SupervisorPID: os.Getpid(),
		},
	}
	for _, run := range runs {
		createPreparedRunWithPrompt(t, store, run, run.RunID)
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(%s): %v", run.RunID, err)
		}
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runRuns(context.Background(), []string{"--active", "--limit", "2", "--json"}); code != 0 {
		t.Fatalf("runRuns(--active --limit 2) code = %d", code)
	}
	var envelopes []RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelopes); err != nil {
		t.Fatalf("json.Unmarshal(envelopes): %v", err)
	}
	if len(envelopes) != 2 {
		t.Fatalf("len(envelopes) = %d, want 2: %+v", len(envelopes), envelopes)
	}
	if envelopes[0].RunID != "run_real_active_middle" || envelopes[1].RunID != "run_real_active_oldest" {
		t.Fatalf("envelopes = %+v", envelopes)
	}
}

func TestRunRunsActiveHonorsLimitAfterFiltering(t *testing.T) {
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

	workspaceID := mustWorkspaceID(t, workspaceRoot)
	now := time.Now().UTC()
	runs := []*RunRecord{
		{
			RunID:         "run_limit_terminal_newest",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeCompleted,
			TaskState:     TaskDone,
			CreatedAt:     nowRFC3339(now.Add(-4 * time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(4 * time.Minute)),
			EndedAt:       nowRFC3339(now.Add(4 * time.Minute)),
			PromptHash:    "limit-terminal-newest",
		},
		{
			RunID:         "run_limit_active_newer",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeRunning,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(now.Add(-3 * time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(3 * time.Minute)),
			PromptHash:    "limit-active-newer",
			SupervisorPID: os.Getpid(),
		},
		{
			RunID:         "run_limit_terminal_middle",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeFailed,
			TaskState:     TaskRetryable,
			CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(2 * time.Minute)),
			EndedAt:       nowRFC3339(now.Add(2 * time.Minute)),
			PromptHash:    "limit-terminal-middle",
		},
		{
			RunID:         "run_limit_active_older",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeStalled,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(now.Add(-time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(time.Minute)),
			PromptHash:    "limit-active-older",
			SupervisorPID: os.Getpid(),
		},
	}
	for _, run := range runs {
		createPreparedRunWithPrompt(t, store, run, run.RunID)
		if err := store.UpsertRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertRun(%s): %v", run.RunID, err)
		}
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runRuns(context.Background(), []string{"--active", "--limit", "2", "--json"}); code != 0 {
		t.Fatalf("runRuns(--active --limit 2) code = %d", code)
	}
	var envelopes []RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelopes); err != nil {
		t.Fatalf("json.Unmarshal(envelopes): %v", err)
	}
	if len(envelopes) != 2 {
		t.Fatalf("len(envelopes) = %d, want 2: %+v", len(envelopes), envelopes)
	}
	if envelopes[0].RunID != "run_limit_active_newer" || envelopes[1].RunID != "run_limit_active_older" {
		t.Fatalf("envelopes = %+v", envelopes)
	}
}

func TestRunShowDisplaysObservedAndUnreportedProviderSettings(t *testing.T) {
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

	codexRun := &RunRecord{
		RunID:         "run_show_codex_defaults",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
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
		PromptHash:    "show-codex-defaults",
	}
	createPreparedRunWithPrompt(t, store, codexRun, "show codex defaults")

	claudeRun := &RunRecord{
		RunID:         "run_show_claude_observed",
		WorkspaceID:   codexRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderClaude,
		Mode:          ModeInspect,
		RuleSet:       "base",
		ObservedModel: "claude-opus-4-6",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "show-claude-observed",
	}
	createPreparedRunWithPrompt(t, store, claudeRun, "show claude observed")

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{codexRun.RunID}); code != 0 {
		t.Fatalf("runShow(codex) code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"model:  provider default (unreported by codex)",
		"effort:  provider default (unreported by codex)",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow(codex) missing %q:\n%s", needle, text)
		}
	}

	stdout.Reset()
	if code := app.runShow(context.Background(), []string{"--json", claudeRun.RunID}); code != 0 {
		t.Fatalf("runShow(claude --json) code = %d, want 0", code)
	}
	var envelope RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(envelope): %v", err)
	}
	if envelope.Model != "claude-opus-4-6" || envelope.ModelSource != "observed" {
		t.Fatalf("envelope model = %+v, want observed claude model", envelope)
	}
	if envelope.Effort != "" || envelope.EffortSource != "provider_default_unreported" {
		t.Fatalf("envelope effort = %+v, want unreported provider default", envelope)
	}
}

func TestRunShowEnrichesCodexObservedMetadataFromSessionLog(t *testing.T) {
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

	run := &RunRecord{
		RunID:             "run_show_codex_enriched",
		WorkspaceID:       mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot:     workspaceRoot,
		InvocationCWD:     workspaceRoot,
		Provider:          ProviderCodex,
		ProviderSessionID: "session-codex-enriched",
		Mode:              ModeInspect,
		RuleSet:           "base",
		RuntimeState:      RuntimeCompleted,
		TaskState:         TaskDone,
		CreatedAt:         "2026-03-22T12:45:04Z",
		StartedAt:         "2026-03-22T12:45:05Z",
		UpdatedAt:         "2026-03-22T12:45:08Z",
		EndedAt:           "2026-03-22T12:45:08Z",
		PromptHash:        "show-codex-enriched",
	}
	createPreparedRunWithPrompt(t, store, run, "show codex enriched")

	sessionPath := filepath.Join(t.TempDir(), "codex-session.jsonl")
	sessionData := "" +
		"{\"timestamp\":\"2026-03-22T12:40:00Z\",\"type\":\"turn_context\",\"payload\":{\"model\":\"gpt-5.4\",\"effort\":\"medium\"}}\n" +
		"{\"timestamp\":\"2026-03-22T12:45:05.759Z\",\"type\":\"turn_context\",\"payload\":{\"model\":\"gpt-5.4-mini\",\"effort\":\"xhigh\",\"collaboration_mode\":{\"settings\":{\"model\":\"gpt-5.4-mini\",\"reasoning_effort\":\"xhigh\"}}}}\n"
	if err := os.WriteFile(sessionPath, []byte(sessionData), 0o600); err != nil {
		t.Fatalf("WriteFile(session): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return &mockAppServerClient{
			readThreadFn: func(ctx context.Context, threadID string) (*AppServerThread, error) {
				if threadID != run.ProviderSessionID {
					t.Fatalf("ReadThread() threadID = %q, want %q", threadID, run.ProviderSessionID)
				}
				return &AppServerThread{
					ID:   threadID,
					CWD:  workspaceRoot,
					Path: sessionPath,
				}, nil
			},
		}, nil
	}
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"model:  gpt-5.4-mini",
		"effort:  xhigh",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}

	refreshed, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if refreshed.ObservedModel != "gpt-5.4-mini" || refreshed.ObservedEffort != "xhigh" {
		t.Fatalf("persisted observed settings = %+v, want gpt-5.4-mini/xhigh", refreshed)
	}
}

func TestRunShowDecisionsFollowReadsWholeChain(t *testing.T) {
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

	workspaceID := mustWorkspaceID(t, workspaceRoot)
	parent := &RunRecord{
		RunID:            "run_decision_parent",
		WorkspaceID:      workspaceID,
		WorkspaceRoot:    workspaceRoot,
		InvocationCWD:    workspaceRoot,
		Provider:         ProviderCodex,
		Mode:             ModeInspect,
		RuleSet:          "base",
		RuntimeState:     RuntimeCompleted,
		TaskState:        TaskRetryable,
		MissionPath:      filepath.Join(workspaceRoot, "mission.toml"),
		ContinuedByRunID: "run_decision_child",
		CreatedAt:        nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:        nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:          nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:       "decision-parent",
	}
	child := &RunRecord{
		RunID:           "run_decision_child",
		WorkspaceID:     workspaceID,
		WorkspaceRoot:   workspaceRoot,
		InvocationCWD:   workspaceRoot,
		Provider:        ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		RuntimeState:    RuntimeCompleted,
		TaskState:       TaskDone,
		MissionPath:     parent.MissionPath,
		ContinueOfRunID: parent.RunID,
		CreatedAt:       nowRFC3339(time.Now().Add(-30 * time.Second)),
		UpdatedAt:       nowRFC3339(time.Now().Add(-30 * time.Second)),
		EndedAt:         nowRFC3339(time.Now().Add(-30 * time.Second)),
		PromptHash:      "decision-child",
	}
	createPreparedRunWithPrompt(t, store, parent, "parent prompt")
	createPreparedRunWithPrompt(t, store, child, "child prompt")

	if err := mission.AppendDecision(store.PathsForRun(parent).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now()),
		RunID:         parent.RunID,
		AgentQuestion: "Should I continue?\nCan I proceed with verification?",
		Response:      "auto_continued",
		Justification: "mission allowed routine continuation\nverification gates remain in scope",
		PolicyRef:     "auto_response_policy",
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{"--decisions", "--follow", parent.RunID}); code != 0 {
		t.Fatalf("runShow(--decisions --follow) code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"Decision 1",
		"run_decision_parent",
		"auto_continued",
		"question:",
		"Should I continue?",
		"Can I proceed with verification?",
		"justification:",
		"mission allowed routine continuation",
		"verification gates remain in scope",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow(--decisions --follow) missing %q:\n%s", needle, text)
		}
	}

	stdout.Reset()
	if code := app.runStatus(context.Background(), []string{"--follow", parent.RunID}); code != 0 {
		t.Fatalf("runStatus(--follow) code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "decisions=1") {
		t.Fatalf("runStatus(--follow) = %q, want aggregated decision count", stdout.String())
	}
	if !strings.Contains(stdout.String(), "chain=2") {
		t.Fatalf("runStatus(--follow) = %q, want chain count", stdout.String())
	}
}

func TestRunShowDisplaysEvaluatorSection(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_show_evaluator",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "show-evaluator",
		Result: &ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "Phase finished after evaluator review.",
		},
	}
	createPreparedRunWithPrompt(t, store, run, "show evaluator")
	if err := mission.WriteMissionSnapshot(store.PathsForRun(run).MissionJSON, &Mission{
		Goal:   "Review phase completion",
		Phases: []Phase{{Name: "implement", Prompt: "Implement"}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(time.Now().Add(-30 * time.Second)),
		RunID:          run.RunID,
		Type:           "phase_completion_assessment",
		Response:       "advance_with_warning",
		Justification:  "phase output is acceptable with low confidence",
		PolicyRef:      "evaluator.phase_completion",
		Detail:         "low_confidence_assessment",
		EvaluatorRunID: "run_eval_phase",
		EvaluatorModel: "gpt-5.4-mini",
		Confidence:     0.91,
		LatencyMS:      220,
		InputTokens:    180,
		OutputTokens:   60,
		FallbackUsed:   true,
		FallbackReason: "low_confidence_assessment",
		Assessment:     json.RawMessage(`{"proceed":true,"confidence":0.91}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"Evaluator",
		"latest_type:  phase_completion_assessment",
		"policy:  evaluator.phase_completion",
		"response:  advance_with_warning",
		"run_id:  run_eval_phase",
		"model:  gpt-5.4-mini",
		"confidence:  0.91",
		"latency_ms:  220",
		"tokens:  in=180 out=60",
		"fallback_used:  true",
		"fallback_reason:",
		"low_confidence_assessment",
		"assessment:",
		`{"proceed":true,"confidence":0.91}`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunShowDecisionsDisplaysAutoResponseResolution(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_show_auto_response_resolution",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskNeedsInput,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "show-auto-response-resolution",
	}
	createPreparedRunWithPrompt(t, store, run, "show auto response resolution")
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now().Add(-30 * time.Second)),
		RunID:         run.RunID,
		Type:          "auto_response_resolution",
		AgentQuestion: "Should I keep the existing API shape?",
		Response:      "Yes. Keep the existing API shape unless a mission constraint says otherwise.",
		Justification: "The mission prefers compatibility-preserving routine choices.",
		PolicyRef:     "auto_response_answers[0]",
		Detail:        "deterministic",
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{"--decisions", run.RunID}); code != 0 {
		t.Fatalf("runShow(--decisions) code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"type:          auto_response_resolution",
		"response:      Yes. Keep the existing API shape unless a mission constraint says otherwise.",
		"policy:        auto_response_answers[0]",
		"question:",
		"Should I keep the existing API shape?",
		"justification:",
		"The mission prefers compatibility-preserving routine choices.",
		"detail:",
		"deterministic",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow(--decisions) output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunStatusDisplaysTokenBudget(t *testing.T) {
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

	run := &RunRecord{
		RunID:                "run_token_budget",
		WorkspaceID:          ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot:        workspaceRoot,
		InvocationCWD:        workspaceRoot,
		Provider:             ProviderCodex,
		Mode:                 ModeInspect,
		RuleSet:              "base",
		RuntimeState:         RuntimeCompleted,
		TaskState:            TaskDone,
		CreatedAt:            nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:            nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:              nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:           "token-budget",
		InputTokens:          120,
		OutputTokens:         30,
		TotalTokens:          150,
		TokenUsageReliable:   true,
		TokenBudgetTotal:     200,
		TokenBudgetRemaining: 50,
		TokenBudgetStatus:    schema.TokenBudgetStatusWithin,
		Result: &ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "Finished within budget.",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	createPreparedRunWithPrompt(t, store, run, "token budget")

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"tokens:  in=120 out=30 total=150",
		"token budget:  200 limit · 50 remaining",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunStatusDisplaysPendingTokenBudget(t *testing.T) {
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

	run := &RunRecord{
		RunID:                "run_token_budget_pending",
		WorkspaceID:          ids.WorkspaceID(workspaceRoot),
		WorkspaceRoot:        workspaceRoot,
		InvocationCWD:        workspaceRoot,
		Provider:             ProviderCodex,
		Mode:                 ModeInspect,
		RuleSet:              "base",
		RuntimeState:         RuntimeQueued,
		TaskState:            TaskInProgress,
		CreatedAt:            nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:            nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:           "token-budget-pending",
		TokenBudgetTotal:     200,
		TokenBudgetStatus:    schema.TokenBudgetStatusPendingUsage,
		TokenBudgetReason:    "budget_pending_usage_run",
		TokenBudgetRemaining: 200,
	}
	createPreparedRunWithPrompt(t, store, run, "token budget pending")

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d", code)
	}
	if text := stdout.String(); !strings.Contains(text, "token budget:  200 limit · unknown remaining (usage pending)") {
		t.Fatalf("runShow() output = %s", text)
	}
}

func TestRunShowDecisionsDisplaysEvaluatorMetadata(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_show_decisions_evaluator",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "show-decisions-evaluator",
	}
	createPreparedRunWithPrompt(t, store, run, "show decisions evaluator")
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(time.Now().Add(-15 * time.Second)),
		RunID:          run.RunID,
		Type:           "gate_failure_triage",
		Response:       "retry",
		Justification:  "tests failed in a bounded way",
		PolicyRef:      "evaluator.gate_triage",
		Detail:         "retryable failure",
		EvaluatorRunID: "run_eval_gate",
		EvaluatorModel: "gpt-5.4-mini",
		Confidence:     0.88,
		LatencyMS:      180,
		InputTokens:    90,
		OutputTokens:   30,
		FallbackUsed:   true,
		FallbackReason: "missing_failed_gate_assessment",
		Assessment:     json.RawMessage(`{"gates":[{"name":"test","failure_type":"fixable"}]}`),
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{"--decisions", run.RunID}); code != 0 {
		t.Fatalf("runShow(--decisions) code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"type:          gate_failure_triage",
		"response:      retry",
		"policy:        evaluator.gate_triage",
		"evaluator_run: run_eval_gate",
		"model:         gpt-5.4-mini",
		"confidence:    0.88",
		"latency_ms:    180",
		"tokens:        in=90 out=30",
		"fallback:      true",
		"fallback_reason:",
		"missing_failed_gate_assessment",
		"detail:",
		"retryable failure",
		"assessment:",
		`{"gates":[{"name":"test","failure_type":"fixable"}]}`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow(--decisions) output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunShowUsesMissionVerificationForCurrentPhase(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Verification mission"
tasks = ["ship"]
done_criteria = ["verified"]

[[phases]]
name = "ship"
prompt = "Ship it"
provider = "codex"
mode = "mutate"

[[verification_gates]]
name = "artifact-check"
command = "test -f .orxtr/artifacts/index.html"
failure_action = "retry"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspaceID := mustWorkspaceID(t, workspaceRoot)
	run := &RunRecord{
		RunID:         "run_show_verification",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeMutate,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		MissionPath:   missionPath,
		MissionRunID:  "mr_show_verification",
		PhaseIndex:    0,
		PhaseName:     "ship",
		CreatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "show-verification-hash",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "Shipped the app.",
			NextAction: "none",
		},
	}
	createPreparedRunWithPrompt(t, store, run, "ship prompt")

	missionRun := &MissionRun{
		MissionRunID:        "mr_show_verification",
		WorkspaceID:         workspaceID,
		WorkspaceRoot:       workspaceRoot,
		MissionPath:         missionPath,
		CurrentPhase:        0,
		Status:              MissionRunCompleted,
		CreatedAt:           nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:           nowRFC3339(time.Now()),
		CompletedAt:         nowRFC3339(time.Now()),
		VerificationSummary: "Verification gates:\n  artifact-check: PASS (exit 0)",
		VerificationResults: []VerificationGateResult{{
			Name:          "artifact-check",
			Command:       "test -f .orxtr/artifacts/index.html",
			Passed:        true,
			ExitCode:      0,
			FailureAction: "retry",
		}},
		Phases: []PhaseStatus{{
			Name:   "ship",
			Status: PhaseStatusCompleted,
			RunID:  run.RunID,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	for _, needle := range []string{
		"Verification",
		"status:  passed",
		"artifact-check [PASS] exit=0 action=retry",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "artifact-check:  pending") {
		t.Fatalf("runShow() should not show pending verification:\n%s", text)
	}
}

func TestRunRunsListsCurrentWorkspaceRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	otherRoot := filepath.Join(t.TempDir(), "other")
	for _, root := range []string{workspaceRoot, otherRoot} {
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatalf("MkdirAll(%s): %v", root, err)
		}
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

	workspaceID := mustWorkspaceID(t, workspaceRoot)
	otherID := mustWorkspaceID(t, otherRoot)
	now := time.Now()
	origTimeNow := timeNow
	timeNow = func() time.Time { return now }
	defer func() { timeNow = origTimeNow }()

	oldRun := &RunRecord{
		RunID:         "run_20260320T090000Z_oldrun01",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-3 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		EndedAt:       nowRFC3339(now.Add(-2 * time.Minute)),
		PromptHash:    "runs-old",
	}
	parentRun := &RunRecord{
		RunID:            "run_20260320T090030Z_parent01",
		WorkspaceID:      workspaceID,
		WorkspaceRoot:    workspaceRoot,
		InvocationCWD:    workspaceRoot,
		Provider:         ProviderCodex,
		Mode:             ModeMutate,
		RuleSet:          "base",
		RuntimeState:     RuntimeCompleted,
		TaskState:        TaskRetryable,
		MissionPath:      filepath.Join(workspaceRoot, "mission.toml"),
		ContinuedByRunID: "run_20260320T090100Z_child001",
		CreatedAt:        nowRFC3339(now.Add(-90 * time.Second)),
		UpdatedAt:        nowRFC3339(now.Add(-70 * time.Second)),
		EndedAt:          nowRFC3339(now.Add(-70 * time.Second)),
		PromptHash:       "runs-parent",
	}
	childRun := &RunRecord{
		RunID:           "run_20260320T090100Z_child001",
		WorkspaceID:     workspaceID,
		WorkspaceRoot:   workspaceRoot,
		InvocationCWD:   workspaceRoot,
		Provider:        ProviderCodex,
		Mode:            ModeMutate,
		RuleSet:         "base",
		RuntimeState:    RuntimeCompleted,
		TaskState:       TaskRetryable,
		MissionPath:     filepath.Join(workspaceRoot, "mission.toml"),
		ContinueOfRunID: parentRun.RunID,
		CreatedAt:       nowRFC3339(now.Add(-80 * time.Second)),
		UpdatedAt:       nowRFC3339(now.Add(-time.Minute)),
		EndedAt:         nowRFC3339(now.Add(-time.Minute)),
		PromptHash:      "runs-child",
	}
	otherRun := &RunRecord{
		RunID:         "run_20260320T090130Z_other001",
		WorkspaceID:   otherID,
		WorkspaceRoot: otherRoot,
		InvocationCWD: otherRoot,
		Provider:      ProviderClaude,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-30 * time.Second)),
		UpdatedAt:     nowRFC3339(now.Add(-20 * time.Second)),
		EndedAt:       nowRFC3339(now.Add(-20 * time.Second)),
		PromptHash:    "runs-other",
	}
	createPreparedRunWithPrompt(t, store, oldRun, "old prompt")
	createPreparedRunWithPrompt(t, store, parentRun, "parent prompt")
	createPreparedRunWithPrompt(t, store, childRun, "child prompt")
	createPreparedRunWithPrompt(t, store, otherRun, "other prompt")

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runRuns(context.Background(), nil); code != 0 {
		t.Fatalf("runRuns() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{"Runs", "AGE", "RUN", "STATUS", "STATE", "child001", "parent01", "oldrun01", "1m ago", "2m ago", "mission:", "continue of:"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runRuns() output missing %q:\n%s", needle, text)
		}
	}
	for _, unexpected := range []string{"run_20260320T090130Z_other001", "updated=", "mission="} {
		if strings.Contains(text, unexpected) {
			t.Fatalf("runRuns() output unexpectedly contains %q:\n%s", unexpected, text)
		}
	}
	if !strings.Contains(text, "continue of: "+parentRun.RunID) {
		t.Fatalf("runRuns() output missing continuation metadata:\n%s", text)
	}
	if !strings.Contains(text, "\n\n  2m ago") {
		t.Fatalf("runRuns() output missing group spacing:\n%s", text)
	}
	if strings.Contains(text, "other001") {
		t.Fatalf("runRuns() output should not include other workspace run:\n%s", text)
	}
	if strings.Index(text, "child001") > strings.Index(text, "oldrun01") {
		t.Fatalf("runRuns() output is not newest-first:\n%s", text)
	}
}

func TestRunRunsAllJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	otherRoot := filepath.Join(t.TempDir(), "other")
	for _, root := range []string{workspaceRoot, otherRoot} {
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatalf("MkdirAll(%s): %v", root, err)
		}
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspaceID := mustWorkspaceID(t, workspaceRoot)
	otherID := mustWorkspaceID(t, otherRoot)
	now := time.Now()
	runs := []*RunRecord{
		{
			RunID:         "run_runs_json_a",
			WorkspaceID:   workspaceID,
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeCompleted,
			TaskState:     TaskDone,
			CreatedAt:     nowRFC3339(now.Add(-3 * time.Minute)),
			UpdatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
			EndedAt:       nowRFC3339(now.Add(-2 * time.Minute)),
			PromptHash:    "runs-json-a",
		},
		{
			RunID:         "run_runs_json_b",
			WorkspaceID:   otherID,
			WorkspaceRoot: otherRoot,
			InvocationCWD: otherRoot,
			Provider:      ProviderClaude,
			Mode:          ModeMutate,
			RuleSet:       "base",
			RuntimeState:  RuntimeCompleted,
			TaskState:     TaskRetryable,
			CreatedAt:     nowRFC3339(now.Add(-90 * time.Second)),
			UpdatedAt:     nowRFC3339(now.Add(-time.Minute)),
			EndedAt:       nowRFC3339(now.Add(-time.Minute)),
			PromptHash:    "runs-json-b",
		},
	}
	for _, run := range runs {
		createPreparedRunWithPrompt(t, store, run, run.RunID)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runRuns(context.Background(), []string{"--all", "--json", "--limit", "1"}); code != 0 {
		t.Fatalf("runRuns(--all --json) code = %d, want 0", code)
	}
	var envelopes []RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelopes); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if len(envelopes) != 1 {
		t.Fatalf("len(envelopes) = %d, want 1", len(envelopes))
	}
	if envelopes[0].RunID != "run_runs_json_b" {
		t.Fatalf("RunID = %q, want run_runs_json_b", envelopes[0].RunID)
	}
	if envelopes[0].WorkspaceID != otherID {
		t.Fatalf("WorkspaceID = %q, want %q", envelopes[0].WorkspaceID, otherID)
	}
}

func TestRunShowFollowDisplaysStandaloneChainAndCompactArtifacts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspaceRoot := filepath.Join(home, "workspace")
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

	run := &RunRecord{
		RunID:         "run_show_follow_single",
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
		PromptHash:    "show-follow-single",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "single run",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	createPreparedRunWithPrompt(t, store, run, "show single")

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{"--follow", run.RunID}); code != 0 {
		t.Fatalf("runShow(--follow) code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{"Chain", "1 run (standalone)", "1. run_show_follow_single", "Artifacts", "run_dir:  ~", "..."} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow(--follow) output missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, home) {
		t.Fatalf("runShow(--follow) should compact home paths:\n%s", text)
	}
}

func TestRunShowDisplaysStderrTailForRetryableRun(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_show_retryable",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskRetryable,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "show-retryable",
		ErrorCode:     CodeInternal,
		ErrorMessage:  "provider exited before a valid result was written",
	}
	createPreparedRunWithPrompt(t, store, run, "retryable prompt")
	paths := store.PathsForRun(run)
	if err := os.WriteFile(paths.StderrLog, []byte("line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stderr): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{"Error", "Stderr Tail", "line2", "line9", "Action Required", "public single-run commands are retired", "use a phased mission for supported recovery"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "orxtr show run_show_retryable --stderr") || strings.Contains(text, "orxtr continue run_show_retryable") {
		t.Fatalf("runShow() still references retired run commands:\n%s", text)
	}
	if strings.Contains(text, "line1") {
		t.Fatalf("runShow() output should trim stderr tail:\n%s", text)
	}
}

func TestRunCancelForcesTimeoutWhenRunRemainsActive(t *testing.T) {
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

	sleepCmd := exec.Command("sleep", "30")
	if err := sleepCmd.Start(); err != nil {
		t.Fatalf("sleepCmd.Start(): %v", err)
	}
	defer func() {
		_ = sleepCmd.Process.Kill()
		_, _ = sleepCmd.Process.Wait()
	}()

	run := &RunRecord{
		RunID:         "run_cancel_timeout",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		SupervisorPID: sleepCmd.Process.Pid,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "cancel-timeout-hash",
	}
	createPreparedRunWithPrompt(t, store, run, "stay active")

	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	if code := app.runCancel(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runCancel() code = %d, want 0", code)
	}

	refreshed, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if refreshed.RuntimeState != RuntimeInterrupted || refreshed.TaskState != TaskRetryable {
		t.Fatalf("run state = %s/%s, want interrupted/retryable_error", refreshed.RuntimeState, refreshed.TaskState)
	}
	if refreshed.ErrorCode == CodeCancelFailed {
		t.Fatalf("ErrorCode = %q, want non-forced cancel path", refreshed.ErrorCode)
	}
}

func TestRunShowRetryableWithObservedWorkProductGuidance(t *testing.T) {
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

	run := &RunRecord{
		RunID:         "run_show_partial_retryable",
		WorkspaceID:   mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeMutate,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskRetryable,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "show-partial-retryable",
		ErrorCode:     CodeResultInvalid,
		ErrorMessage:  "result.json is missing",
		ModifiedByRun: []string{".orxtr/artifacts/index.html", ".orxtr/artifacts/app.js"},
	}
	createPreparedRunWithPrompt(t, store, run, "retryable prompt")
	paths := store.PathsForRun(run)
	if err := os.WriteFile(paths.StderrLog, []byte("result missing\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(stderr): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{
		"Action Required",
		"result.json is missing",
		"Changed files: .orxtr/artifacts/index.html, .orxtr/artifacts/app.js.",
		"inspect the changed files and stored stderr directly if needed",
		"public single-run commands are retired",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "orxtr show run_show_partial_retryable --stderr") || strings.Contains(text, "orxtr continue run_show_partial_retryable") {
		t.Fatalf("runShow() still references retired run commands:\n%s", text)
	}
}
