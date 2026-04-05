package orxtr

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestFSHelpersErrorBranches(t *testing.T) {
	if err := (*FileLock)(nil).WritePID(1); err != nil {
		t.Fatalf("nil WritePID(): %v", err)
	}
	if err := (*FileLock)(nil).Close(); err != nil {
		t.Fatalf("nil Close(): %v", err)
	}

	root := t.TempDir()
	parentFile := filepath.Join(root, "parent")
	if err := os.WriteFile(parentFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(parent): %v", err)
	}
	if err := EnsureDir(filepath.Join(parentFile, "child"), 0o700); ErrorCode(err) != CodeInternal {
		t.Fatalf("EnsureDir(file child) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	if err := WriteFileAtomic(filepath.Join(parentFile, "child.txt"), []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
		t.Fatalf("WriteFileAtomic(bad parent) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	if err := WriteJSONAtomic(filepath.Join(root, "bad.json"), func() {}, 0o600); ErrorCode(err) != CodeInternal {
		t.Fatalf("WriteJSONAtomic(unmarshalable) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	var target map[string]any
	if err := ReadJSON(filepath.Join(root, "missing.json"), &target); ErrorCode(err) != CodeInternal {
		t.Fatalf("ReadJSON(missing) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	if err := os.WriteFile(filepath.Join(root, "invalid.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("WriteFile(invalid): %v", err)
	}
	if err := ReadJSON(filepath.Join(root, "invalid.json"), &target); ErrorCode(err) != CodeInternal {
		t.Fatalf("ReadJSON(invalid) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	lockPath := filepath.Join(root, "lock")
	lock, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock(): %v", err)
	}
	if err := lock.CloseUnderlying(); err != nil {
		t.Fatalf("close underlying lock file: %v", err)
	}
	lock.ClearFile()
	if err := lock.Close(); err != nil {
		t.Fatalf("Close(nilled lock) = %v", err)
	}

	runLockPath := filepath.Join(root, "run.lock")
	runLock, err := AcquireLockBlocking(runLockPath)
	if err != nil {
		t.Fatalf("AcquireLockBlocking(): %v", err)
	}
	defer func() { _ = runLock.Close() }()
	if _, err := acquireLock(runLockPath, syscall.LOCK_EX|syscall.LOCK_NB, false); ErrorCode(err) != CodeInternal {
		t.Fatalf("acquireLock(run lock failure) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
}

func TestOpenStoreFailureAndWorkspaceLockContention(t *testing.T) {
	homeRoot := t.TempDir()
	t.Setenv("HOME", homeRoot)
	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(stateRoot), 0o700); err != nil {
		t.Fatalf("mkdir state parent: %v", err)
	}
	if err := os.WriteFile(stateRoot, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatalf("WriteFile(state root): %v", err)
	}
	if _, err := openStore(); ErrorCode(err) != CodeInternal {
		t.Fatalf("OpenStore(bad root) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	t.Setenv("HOME", t.TempDir())
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()
	lock, err := store.WorkspaceLock("ws_lock")
	if err != nil {
		t.Fatalf("WorkspaceLock(): %v", err)
	}
	defer func() { _ = lock.Close() }()
	if _, err := store.WorkspaceLock("ws_lock"); ErrorCode(err) != CodeWorkspaceLocked {
		t.Fatalf("WorkspaceLock(contention) error code = %q, want %q", ErrorCode(err), CodeWorkspaceLocked)
	}

	run := &RunRecord{
		RunID:         "run_more_create",
		WorkspaceID:   "ws_lock",
		WorkspaceRoot: t.TempDir(),
		InvocationCWD: t.TempDir(),
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "morehash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
	if !isExpiredTerminalRun(run, time.Now().AddDate(0, 0, 1)) {
		t.Fatal("isExpiredTerminalRun() = false, want true")
	}
}
