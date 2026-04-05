package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunContinueUsesLatestTerminalRunAndRendersModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	resolvedWorkspaceRoot, err := RealPath(workspaceRoot)
	if err != nil {
		t.Fatalf("RealPath(): %v", err)
	}
	workspaceRoot = resolvedWorkspaceRoot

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

	active := &RunRecord{
		RunID:             "run_active_newer",
		WorkspaceID:       workspace.WorkspaceID,
		WorkspaceRoot:     workspaceRoot,
		InvocationCWD:     workspaceRoot,
		Provider:          ProviderCodex,
		ProviderSessionID: "active-session",
		Mode:              ModeInspect,
		RuleSet:           "base",
		RuntimeState:      RuntimeRunning,
		TaskState:         TaskInProgress,
		SupervisorPID:     os.Getpid(),
		CreatedAt:         "2026-03-17T00:00:00Z",
		UpdatedAt:         "2026-03-17T00:00:10Z",
		PromptHash:        "activehash",
	}
	if err := store.CreatePreparedRun(context.Background(), active, CompileResult{
		Prompt:      []byte("active"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  active.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(active): %v", err)
	}

	target := &RunRecord{
		RunID:               "run_terminal_resumable",
		WorkspaceID:         workspace.WorkspaceID,
		WorkspaceRoot:       workspaceRoot,
		InvocationCWD:       workspaceRoot,
		Provider:            ProviderCodex,
		ProviderSessionID:   "resume-session",
		Mode:                ModeInspect,
		RuleSet:             "base",
		RuntimeState:        RuntimeCompleted,
		TaskState:           TaskRetryable,
		AutoContinue:        true,
		AutoContinueLimit:   4,
		AutoContinueAttempt: 1,
		CreatedAt:           "2026-03-17T00:00:00Z",
		UpdatedAt:           "2026-03-17T00:00:05Z",
		EndedAt:             "2026-03-17T00:00:05Z",
		PromptHash:          "terminalhash",
	}
	if err := store.CreatePreparedRun(context.Background(), target, CompileResult{
		Prompt:      []byte("terminal"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  target.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(target): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				t.Fatalf("unexpected Start() call")
				return nil, nil
			},
			resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
				if sessionID != "resume-session" {
					t.Fatalf("Resume() sessionID = %q, want resume-session", sessionID)
				}
				if spec.Model != "flag-model" {
					t.Fatalf("Resume() model = %q, want flag-model", spec.Model)
				}
				if spec.Effort != "max" {
					t.Fatalf("Resume() effort = %q, want max", spec.Effort)
				}
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed", Payload: map[string]any{}})
				if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
					TaskState:  TaskDone,
					SummaryMD:  "continued",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				}, 0o600); err != nil {
					t.Fatalf("WriteJSONAtomic(): %v", err)
				}
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
		}, nil
	}

	code := app.runContinue(context.Background(), []string{"--json", "--model", "flag-model", "--effort", "max", target.RunID, "resume"})
	if code != 0 {
		t.Fatalf("runContinue() code = %d, want 0, stderr = %q", code, stderr.String())
	}

	var envelope RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if envelope.Model != "flag-model" {
		t.Fatalf("Model = %q, want flag-model", envelope.Model)
	}
	if envelope.Effort != "max" {
		t.Fatalf("Effort = %q, want max", envelope.Effort)
	}
	if envelope.ContinueOfRunID != target.RunID {
		t.Fatalf("ContinueOfRunID = %q, want %q", envelope.ContinueOfRunID, target.RunID)
	}
	if !envelope.AutoContinue || envelope.AutoContinueLimit != 4 || envelope.AutoContinueAttempt != 1 {
		t.Fatalf("auto-continue = %v/%d/%d, want true/4/1", envelope.AutoContinue, envelope.AutoContinueLimit, envelope.AutoContinueAttempt)
	}
}

func TestRunContinueRejectsNonResumableRun(t *testing.T) {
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

	target := &RunRecord{
		RunID:         "run_non_resumable",
		WorkspaceID:   "ws_continue_err",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskRetryable,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "nonresumablehash",
	}
	if err := store.CreatePreparedRun(context.Background(), target, CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  target.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)
	if code := app.runContinue(context.Background(), []string{target.RunID, "resume"}); code != 1 {
		t.Fatalf("runContinue() code = %d, want 1", code)
	}
	if got := stderr.String(); !strings.Contains(got, "resumable provider session id") {
		t.Fatalf("stderr = %q, want resumable session message", got)
	}
}

func TestRunInternalSuperviseExecutesPreparedRun(t *testing.T) {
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
		RunID:         "run_supervise",
		WorkspaceID:   "ws_supervise",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeQueued,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "supervisehash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed", Payload: map[string]any{}})
				if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
					TaskState:  TaskDone,
					SummaryMD:  "supervised",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				}, 0o600); err != nil {
					t.Fatalf("WriteJSONAtomic(): %v", err)
				}
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
				t.Fatalf("unexpected Resume() call")
				return nil, nil
			},
		}, nil
	}

	if code := app.runInternal(context.Background(), []string{"supervise", run.RunID}); code != 0 {
		t.Fatalf("runInternal(supervise) code = %d, want 0", code)
	}

	refreshed, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if refreshed.RuntimeState != RuntimeCompleted || refreshed.TaskState != TaskDone {
		t.Fatalf("run state = %s/%s, want completed/done", refreshed.RuntimeState, refreshed.TaskState)
	}
}

func TestRunInternalRejectsMissingAndUnsupportedCommands(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)

	if code := app.runInternal(context.Background(), nil); code != 1 {
		t.Fatalf("runInternal(nil) code = %d, want 1", code)
	}
	if code := app.runInternal(context.Background(), []string{"supervise"}); code != 1 {
		t.Fatalf("runInternal(supervise missing id) code = %d, want 1", code)
	}
	if code := app.runInternal(context.Background(), []string{"bogus"}); code != 1 {
		t.Fatalf("runInternal(bogus) code = %d, want 1", code)
	}
}

func TestRunInitCreatesWorkspaceSkeleton(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".git", "info"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	resolvedWorkspaceRoot, err := RealPath(workspaceRoot)
	if err != nil {
		t.Fatalf("RealPath(): %v", err)
	}
	workspaceRoot = resolvedWorkspaceRoot
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".git", "info", "exclude"), []byte(""), 0o600); err != nil {
		t.Fatalf("WriteFile(exclude): %v", err)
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
	app := NewApp(&stdout, io.Discard)
	if code := app.Run(context.Background(), []string{"init"}); code != 0 {
		t.Fatalf("Run(init) code = %d, want 0", code)
	}

	orxDir := filepath.Join(workspaceRoot, ".orxtr")
	for _, path := range []string{
		filepath.Join(orxDir, "config.toml"),
		filepath.Join(orxDir, "local.toml"),
		filepath.Join(orxDir, "rules", "base.md"),
	} {
		if !FileExists(path) {
			t.Fatalf("expected file %s to exist", path)
		}
	}
	excludeData, err := os.ReadFile(filepath.Join(workspaceRoot, ".git", "info", "exclude"))
	if err != nil {
		t.Fatalf("ReadFile(exclude): %v", err)
	}
	if strings.Count(string(excludeData), ".orxtr/local.toml") != 1 {
		t.Fatalf("exclude = %q, want single .orxtr/local.toml entry", string(excludeData))
	}
	resolvedOrxDir, err := RealPath(orxDir)
	if err != nil {
		t.Fatalf("RealPath(orxDir): %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != resolvedOrxDir {
		t.Fatalf("stdout = %q, want %q", got, resolvedOrxDir)
	}
}
