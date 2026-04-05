package orxtr

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
)

type stubTempFile struct {
	name     string
	writeErr error
	chmodErr error
	closeErr error
}

func (s *stubTempFile) Name() string { return s.name }

func (s *stubTempFile) Write(data []byte) (int, error) {
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	return len(data), nil
}

func (s *stubTempFile) Chmod(os.FileMode) error {
	return s.chmodErr
}

func (s *stubTempFile) Close() error {
	return s.closeErr
}

func TestWriteFileAtomicAndHookShimBranches(t *testing.T) {
	t.Run("write file atomic shim failures", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "target.txt")

		origCreateTemp := osCreateTemp
		defer func() { osCreateTemp = origCreateTemp }()

		osCreateTemp = func(dir, pattern string) (tempFile, error) {
			return nil, errors.New("create temp failed")
		}
		if err := WriteFileAtomic(target, []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(create temp) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		osCreateTemp = func(dir, pattern string) (tempFile, error) {
			return &stubTempFile{name: filepath.Join(dir, "write-fail"), writeErr: errors.New("write failed")}, nil
		}
		if err := WriteFileAtomic(target, []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(write) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		osCreateTemp = func(dir, pattern string) (tempFile, error) {
			return &stubTempFile{name: filepath.Join(dir, "chmod-fail"), chmodErr: errors.New("chmod failed")}, nil
		}
		if err := WriteFileAtomic(target, []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(chmod) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		osCreateTemp = func(dir, pattern string) (tempFile, error) {
			return &stubTempFile{name: filepath.Join(dir, "close-fail"), closeErr: errors.New("close failed")}, nil
		}
		if err := WriteFileAtomic(target, []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(close) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("real path and lock pid failures", func(t *testing.T) {
		loop := filepath.Join(t.TempDir(), "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Fatalf("Symlink(loop): %v", err)
		}
		if _, err := RealPath(loop); ErrorCode(err) != CodeInternal {
			t.Fatalf("RealPath(loop) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		if err := (*FileLock)(nil).WritePID(1); err != nil {
			t.Fatalf("(*FileLock)(nil).WritePID() = %v, want nil", err)
		}

		file, err := os.CreateTemp(t.TempDir(), "lock-*")
		if err != nil {
			t.Fatalf("CreateTemp(lock): %v", err)
		}
		lock, _ := fsutil.NewFileLock(file)
		if err := file.Close(); err != nil {
			t.Fatalf("Close(file): %v", err)
		}
		if err := lock.WritePID(1); err == nil {
			t.Fatal("WritePID(closed) expected error")
		}
	})

	t.Run("install zsh hook shim failures", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())

		origExecutable := osExecutable
		origHomeDir := osUserHomeDir
		origReadFile := osReadFile
		origOpenFile := osOpenFile
		defer func() {
			osExecutable = origExecutable
			osUserHomeDir = origHomeDir
			osReadFile = origReadFile
			osOpenFile = origOpenFile
		}()

		osExecutable = func() (string, error) { return "", errors.New("missing exe") }
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(executable) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		osExecutable = origExecutable
		osUserHomeDir = func() (string, error) { return "", errors.New("missing home dir") }
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(home) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		home := t.TempDir()
		t.Setenv("HOME", home)
		zshrc := filepath.Join(home, ".zshrc")
		if err := os.WriteFile(zshrc, []byte("existing"), 0o600); err != nil {
			t.Fatalf("WriteFile(.zshrc): %v", err)
		}

		osUserHomeDir = origHomeDir
		osReadFile = func(path string) ([]byte, error) {
			if path == zshrc {
				return nil, errors.New("read fail")
			}
			return os.ReadFile(path)
		}
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(read .zshrc) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		osReadFile = origReadFile
		osOpenFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
			if name == zshrc {
				return nil, errors.New("open fail")
			}
			return os.OpenFile(name, flag, perm)
		}
		if _, err := hookManager().InstallZshHook(); ErrorCode(err) != CodeInternal {
			t.Fatalf("InstallZshHook(open .zshrc) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestStoreAndRuntimeCoverageBranches(t *testing.T) {
	t.Run("store shim and marshal failures", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())

		origOpenDB := sqlOpenDB
		defer func() { sqlOpenDB = origOpenDB }()
		sqlOpenDB = func(driverName, dataSourceName string) (*sql.DB, error) {
			return nil, errors.New("open db failed")
		}
		if _, err := openStore(); ErrorCode(err) != CodeInternal {
			t.Fatalf("OpenStore(sqlOpenDB) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		sqlOpenDB = origOpenDB
	})

	t.Run("recover and follow run chain branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()

		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}

		runA := &RunRecord{
			RunID:             "run_chain_a",
			WorkspaceID:       "ws_chain",
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session-a",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeRunning,
			TaskState:         TaskInProgress,
			LastEventAt:       nowRFC3339(time.Now().Add(-10 * time.Minute)),
			CreatedAt:         nowRFC3339(time.Now().Add(-20 * time.Minute)),
			UpdatedAt:         nowRFC3339(time.Now().Add(-10 * time.Minute)),
			PromptHash:        "chain-a",
		}
		runB := &RunRecord{
			RunID:             "run_chain_b",
			WorkspaceID:       runA.WorkspaceID,
			WorkspaceRoot:     runA.WorkspaceRoot,
			InvocationCWD:     runA.InvocationCWD,
			Provider:          ProviderCodex,
			ProviderSessionID: "session-b",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskDone,
			CreatedAt:         nowRFC3339(time.Now().Add(-5 * time.Minute)),
			UpdatedAt:         nowRFC3339(time.Now().Add(-4 * time.Minute)),
			EndedAt:           nowRFC3339(time.Now().Add(-4 * time.Minute)),
			PromptHash:        "chain-b",
			ContinueOfRunID:   runA.RunID,
		}
		runA.ContinuedByRunID = runB.RunID
		createPreparedRunForTest(t, store, runA, "")
		createPreparedRunForTest(t, store, runB, "")
		if err := store.UpsertRun(context.Background(), runA); err != nil {
			t.Fatalf("UpsertRun(runA): %v", err)
		}
		if err := store.UpsertRun(context.Background(), runB); err != nil {
			t.Fatalf("UpsertRun(runB): %v", err)
		}

	})
}

func TestCLIWrapperCoverageBranches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}

	codexPath := writeFakeCodexScript(t, t.TempDir())
	claudePath := writeFakeClaudeScript(t, t.TempDir())
	config := []byte("default_provider = \"codex\"\ndefault_rule_set = \"base\"\ncontext_mode = \"minimal\"\n\n[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"" + codexPath + "\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n\n[providers.claude]\ncommand = \"" + claudePath + "\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n\n[context]\ninclude_git = false\ninclude_shell = false\nmax_git_paths = 5\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), config, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(workspace): %v", err)
	}

	waitForRun := func(t *testing.T, runID string) *RunRecord {
		t.Helper()
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			run, err := store.GetRun(context.Background(), runID)
			if err == nil && IsTerminal(run.RuntimeState) {
				return run
			}
			time.Sleep(100 * time.Millisecond)
		}
		run, err := store.GetRun(context.Background(), runID)
		if err != nil {
			t.Fatalf("GetRun(%s): %v", runID, err)
		}
		t.Fatalf("run %s did not complete; last state = %s/%s", runID, run.RuntimeState, run.TaskState)
		return nil
	}

	t.Run("run ask and continue detach branches", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)

		if code := app.runAsk(context.Background(), []string{"--detach", "--json", "--mode", "inspect", "--allow-outside-git", "detached prompt"}); code != 0 {
			t.Fatalf("runAsk(detach) code = %d, want 0, stderr = %q", code, stderr.String())
		}
		var askResult map[string]string
		if err := json.Unmarshal(stdout.Bytes(), &askResult); err != nil {
			t.Fatalf("json.Unmarshal(runAsk): %v", err)
		}
		runID := askResult["run_id"]
		if runID == "" {
			t.Fatalf("runAsk(detach) output = %q, want run_id", stdout.String())
		}
		firstRun := waitForRun(t, runID)
		if firstRun.ProviderSessionID == "" {
			t.Fatalf("ProviderSessionID = %q, want resumable session id", firstRun.ProviderSessionID)
		}

		stdout.Reset()
		stderr.Reset()
		if code := app.runContinue(context.Background(), []string{"--detach", runID, "resume detached prompt"}); code != 0 {
			t.Fatalf("runContinue(detach) code = %d, want 0, stderr = %q", code, stderr.String())
		}
		nextRunID := strings.TrimSpace(stdout.String())
		if nextRunID == "" || !strings.HasPrefix(nextRunID, "run_") {
			t.Fatalf("runContinue(detach) output = %q, want run id", stdout.String())
		}
		waitForRun(t, nextRunID)
	})

	t.Run("run threads plain output with truncation", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
			return &mockAppServerClient{
				listThreadsFn: func(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error) {
					if params.CWD == "" {
						t.Fatal("ListThreads() CWD = empty, want resolved cwd")
					}
					return []AppServerThread{{
						ID:         "thread-plain",
						CWD:        params.CWD,
						Preview:    strings.Repeat("preview ", 30),
						StatusType: "completed",
					}}, "cursor-next", nil
				},
			}, nil
		}
		if code := app.runThreads(context.Background(), []string{"--provider", "codex", "--cwd", workspaceRoot, "--limit", "1"}); code != 0 {
			t.Fatalf("runThreads(plain) code = %d, want 0", code)
		}
		text := stdout.String()
		if !strings.Contains(text, "thread-plain completed") || !strings.Contains(text, "next_cursor: cursor-next") {
			t.Fatalf("runThreads() output = %q", text)
		}
		if strings.Count(text, "\n") < 2 {
			t.Fatalf("runThreads() output = %q, want thread line and next_cursor line", text)
		}
	})

	t.Run("run status and show follow branches", func(t *testing.T) {
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()

		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		parent := &RunRecord{
			RunID:             "run_follow_parent",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session-parent",
			Mode:              ModeInspect,
			RuleSet:           "base",
			Model:             "model-a",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskRetryable,
			CreatedAt:         nowRFC3339(time.Now().Add(-2 * time.Minute)),
			UpdatedAt:         nowRFC3339(time.Now().Add(-2 * time.Minute)),
			EndedAt:           nowRFC3339(time.Now().Add(-2 * time.Minute)),
			PromptHash:        "follow-parent",
			ContinuedByRunID:  "run_follow_child",
			AutoContinue:      true,
			AutoContinueLimit: 2,
		}
		child := &RunRecord{
			RunID:             "run_follow_child",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session-child",
			Mode:              ModeInspect,
			RuleSet:           "base",
			Model:             "model-b",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskDone,
			CreatedAt:         nowRFC3339(time.Now().Add(-1 * time.Minute)),
			UpdatedAt:         nowRFC3339(time.Now().Add(-1 * time.Minute)),
			EndedAt:           nowRFC3339(time.Now().Add(-1 * time.Minute)),
			PromptHash:        "follow-child",
			ContinueOfRunID:   parent.RunID,
		}
		createPreparedRunForTest(t, store, parent, "")
		createPreparedRunForTest(t, store, child, "")
		if err := store.UpsertRun(context.Background(), parent); err != nil {
			t.Fatalf("UpsertRun(parent): %v", err)
		}
		if err := store.UpsertRun(context.Background(), child); err != nil {
			t.Fatalf("UpsertRun(child): %v", err)
		}

		var stdout bytes.Buffer
		app := NewApp(&stdout, io.Discard)
		if code := app.runStatus(context.Background(), []string{"--json", "--follow", parent.RunID}); code != 0 {
			t.Fatalf("runStatus(--follow) code = %d, want 0", code)
		}
		var envelope RunEnvelope
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatalf("json.Unmarshal(status): %v", err)
		}
		if envelope.RunID != child.RunID || envelope.Model != child.Model {
			t.Fatalf("status envelope = %+v, want child run/model", envelope)
		}

		stdout.Reset()
		app = NewApp(&stdout, io.Discard)
		if code := app.runShow(context.Background(), []string{"--follow", parent.RunID}); code != 0 {
			t.Fatalf("runShow(--follow) code = %d, want 0", code)
		}
		text := stdout.String()
		if !strings.Contains(text, child.RunID) || !strings.Contains(text, "model:  model-b") {
			t.Fatalf("runShow(--follow) output = %q", text)
		}
	})
}
