package orxtr

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	supervision "github.com/mssoftjp/orxtr/internal/supervision"
)

func TestAppRunWithoutArgsPrintsUsage(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)

	if code := app.Run(context.Background(), nil); code != 40 {
		t.Fatalf("Run() code = %d, want 40", code)
	}
	if !strings.Contains(stderr.String(), "usage: orxtr <command> [flags]") {
		t.Fatalf("stderr = %q, want usage", stderr.String())
	}
}

func TestAppRunUnknownCommandPrintsUsage(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)

	if code := app.Run(context.Background(), []string{"wat"}); code != 40 {
		t.Fatalf("Run() code = %d, want 40", code)
	}
	if !strings.Contains(stderr.String(), "unknown command: wat") {
		t.Fatalf("stderr = %q, want unknown command", stderr.String())
	}
}

func TestRunInitCreatesWorkspaceFiles(t *testing.T) {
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

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runInit(context.Background(), nil); code != 0 {
		t.Fatalf("runInit() code = %d, stderr = %q", code, stderr.String())
	}

	orxDir := filepath.Join(workspaceRoot, ".orxtr")
	resolvedOrxDir, err := RealPath(orxDir)
	if err != nil {
		t.Fatalf("RealPath(.orxtr): %v", err)
	}
	for _, path := range []string{
		filepath.Join(orxDir, "config.toml"),
		filepath.Join(orxDir, "inputs"),
		filepath.Join(orxDir, "local.toml"),
		filepath.Join(orxDir, "rules", "base.md"),
		filepath.Join(workspaceRoot, ".gitignore"),
	} {
		if !FileExists(path) {
			t.Fatalf("expected %s to exist", path)
		}
	}
	data, err := os.ReadFile(filepath.Join(workspaceRoot, ".gitignore"))
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	for _, path := range []string{".orxtr/local.toml", ".orxtr/runtime/", ".orxtr/provider-results/"} {
		if !strings.Contains(string(data), path) {
			t.Fatalf(".gitignore = %q, want %q", string(data), path)
		}
	}
	if strings.Contains(string(data), ".orxtr/result.json") {
		t.Fatalf(".gitignore = %q, should not add legacy .orxtr/result.json ignore entry", string(data))
	}
	if strings.Contains(string(data), ".orxtr/artifacts/") {
		t.Fatalf(".gitignore = %q, should not add legacy .orxtr/artifacts ignore entry", string(data))
	}
	if strings.TrimSpace(stdout.String()) != resolvedOrxDir {
		t.Fatalf("stdout = %q, want %q", strings.TrimSpace(stdout.String()), resolvedOrxDir)
	}
}

func TestRunHookInstallZshWritesHookAndZshrc(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runHook(context.Background(), []string{"install", "zsh"}); code != 0 {
		t.Fatalf("runHook() code = %d, stderr = %q", code, stderr.String())
	}

	scriptPath := strings.TrimSpace(stdout.String())
	if !FileExists(scriptPath) {
		t.Fatalf("hook script %q not created", scriptPath)
	}
	zshrcPath := filepath.Join(home, ".zshrc")
	data, err := os.ReadFile(zshrcPath)
	if err != nil {
		t.Fatalf("ReadFile(.zshrc): %v", err)
	}
	if !strings.Contains(string(data), `source "`+scriptPath+`"`) {
		t.Fatalf(".zshrc = %q, want source line for %s", string(data), scriptPath)
	}
}

func TestRunInternalShellRecordPhases(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	if code := app.runInternal(context.Background(), []string{"shell-record", "--phase", "preexec", "--cwd", workspaceRoot, "--command", "go test ./...", "--started-at", "2026-03-17T00:00:00Z", "--shell-pid", "123", "--tty", "/dev/ttys001"}); code != 0 {
		t.Fatalf("runInternal(preexec) code = %d", code)
	}
	if code := app.runInternal(context.Background(), []string{"shell-record", "--phase", "precmd", "--cwd", workspaceRoot, "--ended-at", "2026-03-17T00:00:05Z", "--exit-code", "1"}); code != 0 {
		t.Fatalf("runInternal(precmd) code = %d", code)
	}
	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	shell, err := contextCollector().LoadShellSnapshot(workspace.WorkspaceID)
	if err != nil {
		t.Fatalf("contextCollector().LoadShellSnapshot(): %v", err)
	}
	if shell == nil || shell.Command != "go test ./..." || shell.ExitCode != 1 {
		t.Fatalf("shell snapshot = %#v", shell)
	}
	if code := app.runInternal(context.Background(), []string{"shell-record", "--phase", "unknown"}); code != 1 {
		t.Fatalf("runInternal(unknown phase) code = %d, want 1", code)
	}
	if code := app.runInternal(context.Background(), []string{"bogus"}); code != 1 {
		t.Fatalf("runInternal(unsupported) code = %d, want 1", code)
	}
}

func TestRunContinueResumesLatestTerminalRun(t *testing.T) {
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
		RunID:             "run_continue_target",
		WorkspaceID:       mustWorkspaceID(t, workspaceRoot),
		WorkspaceRoot:     workspaceRoot,
		InvocationCWD:     workspaceRoot,
		Provider:          ProviderCodex,
		ProviderSessionID: "session-continue",
		Mode:              ModeInspect,
		RuleSet:           "base",
		RuntimeState:      RuntimeCompleted,
		TaskState:         TaskRetryable,
		CreatedAt:         nowRFC3339(time.Now().Add(-2 * time.Second)),
		UpdatedAt:         nowRFC3339(time.Now().Add(-2 * time.Second)),
		EndedAt:           nowRFC3339(time.Now().Add(-2 * time.Second)),
		PromptHash:        "continuehash",
		AllowOutsideGit:   true,
	}
	createPreparedRunWithPrompt(t, store, run, "previous prompt")

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				t.Fatalf("unexpected start path")
				return nil, nil
			},
			resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
				if sessionID != "session-continue" {
					t.Fatalf("sessionID = %q, want session-continue", sessionID)
				}
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed", Payload: map[string]any{}})
				if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
					TaskState:  TaskDone,
					SummaryMD:  "continued successfully",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				}, 0o600); err != nil {
					t.Fatalf("WriteJSONAtomic(result): %v", err)
				}
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
		}, nil
	}

	if code := app.runContinue(context.Background(), []string{"follow up prompt"}); code != 0 {
		t.Fatalf("runContinue() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "continued successfully") {
		t.Fatalf("stdout = %q, want final summary", stdout.String())
	}

	continued, err := store.LatestRun(context.Background(), run.WorkspaceID, false, false)
	if err != nil {
		t.Fatalf("LatestRun(continued): %v", err)
	}
	if continued.RunID == run.RunID {
		t.Fatalf("LatestRun().RunID = %q, want continuation run id", continued.RunID)
	}
	if continued.ContinueOfRunID != run.RunID {
		t.Fatalf("ContinueOfRunID = %q, want %q", continued.ContinueOfRunID, run.RunID)
	}
	if continued.RuntimeState != RuntimeCompleted || continued.TaskState != TaskDone {
		t.Fatalf("continued state = %s/%s, want completed/done", continued.RuntimeState, continued.TaskState)
	}
}

func TestSuperviseRunExecutesPreparedRun(t *testing.T) {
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

	cfg := DefaultConfig()
	cfg.ExecutionPolicy.AllowOutsideGit = true
	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_supervise",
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
					t.Fatalf("WriteJSONAtomic(result): %v", err)
				}
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
				t.Fatalf("unexpected resume")
				return nil, nil
			},
		}, nil
	}

	run, _, err := app.prepareRun(context.Background(), store, cfg, workspace, prepareRunInput{
		Prompt:          "supervise me",
		ProviderName:    ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		ContextMode:     "minimal",
		AllowOutsideGit: true,
	})
	if err != nil {
		t.Fatalf("prepareRun(): %v", err)
	}
	if err := supervision.SuperviseRun(context.Background(), run.RunID, supervisionRunDeps(app)); err != nil {
		t.Fatalf("superviseRun(): %v", err)
	}
	refreshed, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if refreshed.RuntimeState != RuntimeCompleted || refreshed.TaskState != TaskDone {
		t.Fatalf("run state = %s/%s, want completed/done", refreshed.RuntimeState, refreshed.TaskState)
	}
}

func TestRenderErrorMappings(t *testing.T) {
	app := NewApp(io.Discard, io.Discard)

	if code := app.renderError(nil); code != 0 {
		t.Fatalf("renderError(nil) = %d, want 0", code)
	}
	if code := app.renderError(Wrap(CodeResultInvalid, "bad result", nil)); code != 22 {
		t.Fatalf("renderError(result invalid) = %d, want 22", code)
	}
	if code := app.renderError(Wrap(CodeProviderUnsupported, "unsupported", nil)); code != 40 {
		t.Fatalf("renderError(provider unsupported) = %d, want 40", code)
	}
	if code := app.renderError(Wrap(CodeGitTimeout, "git rev-parse timed out", nil)); code != 40 {
		t.Fatalf("renderError(git timeout) = %d, want 40", code)
	}
	if code := app.renderError(Wrap(CodeRunNotFound, "missing run", nil)); code != 1 {
		t.Fatalf("renderError(run missing) = %d, want 1", code)
	}
	if code := app.renderError(errors.New("plain error")); code != 1 {
		t.Fatalf("renderError(plain error) = %d, want 1", code)
	}
}

func mustWorkspaceID(t *testing.T, root string) string {
	t.Helper()
	workspace, err := ResolveWorkspace(root, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	return workspace.WorkspaceID
}

func createPreparedRunWithPrompt(t *testing.T, store *Store, run *RunRecord, prompt string) {
	t.Helper()
	if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
		Prompt:      []byte(prompt),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
}

func TestStoreLatestRunAndPidAliveNullable(t *testing.T) {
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

	workspaceID := mustWorkspaceID(t, workspaceRoot)
	now := time.Now()
	active := &RunRecord{
		RunID:         "run_active",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-time.Minute)),
		PromptHash:    "activehash",
	}
	createPreparedRunWithPrompt(t, store, active, "active prompt")
	terminal := &RunRecord{
		RunID:         "run_terminal",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-30 * time.Second)),
		UpdatedAt:     nowRFC3339(now),
		EndedAt:       nowRFC3339(now),
		PromptHash:    "terminalhash",
	}
	createPreparedRunWithPrompt(t, store, terminal, "terminal prompt")

	got, err := store.LatestRun(context.Background(), workspaceID, false, false)
	if err != nil {
		t.Fatalf("LatestRun(all): %v", err)
	}
	if got.RunID != terminal.RunID {
		t.Fatalf("LatestRun(all) = %q, want %q", got.RunID, terminal.RunID)
	}
	got, err = store.LatestRun(context.Background(), workspaceID, true, false)
	if err != nil {
		t.Fatalf("LatestRun(terminal): %v", err)
	}
	if got.RunID != terminal.RunID {
		t.Fatalf("LatestRun(terminal) = %q, want %q", got.RunID, terminal.RunID)
	}
	got, err = store.LatestRun(context.Background(), workspaceID, false, true)
	if err != nil {
		t.Fatalf("LatestRun(active): %v", err)
	}
	if got.RunID != active.RunID {
		t.Fatalf("LatestRun(active) = %q, want %q", got.RunID, active.RunID)
	}

	if pidAliveNullable(sql.NullInt64{}) {
		t.Fatal("pidAliveNullable(invalid) = true, want false")
	}
	if !pidAliveNullable(sql.NullInt64{Int64: int64(os.Getpid()), Valid: true}) {
		t.Fatal("pidAliveNullable(current pid) = false, want true")
	}
}
