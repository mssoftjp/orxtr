package orxtr

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
)

func TestResolveContinueAutoContinueAndShouldAutoContinue(t *testing.T) {
	target := &RunRecord{
		AutoContinue:        true,
		AutoContinueLimit:   5,
		AutoContinueAttempt: 1,
		RuntimeState:        RuntimeCompleted,
		TaskState:           TaskRetryable,
		ProviderSessionID:   "session-1",
	}

	enabled, limit, err := resolveContinueAutoContinue(target, nil, 0)
	if err != nil || !enabled || limit != 5 {
		t.Fatalf("resolveContinueAutoContinue(inherit) = %v/%d/%v", enabled, limit, err)
	}
	falseValue := false
	enabled, limit, err = resolveContinueAutoContinue(target, &falseValue, 0)
	if err != nil || enabled || limit != 0 {
		t.Fatalf("resolveContinueAutoContinue(disable) = %v/%d/%v", enabled, limit, err)
	}
	if _, _, err := resolveContinueAutoContinue(target, nil, -1); ErrorCode(err) != CodeConfigInvalid {
		t.Fatalf("resolveContinueAutoContinue(-1) error code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
	}

	ok, reason := shouldAutoContinue(target)
	if !ok || reason != "" {
		t.Fatalf("shouldAutoContinue(target) = %v/%q, want true/empty", ok, reason)
	}
	target.TaskState = TaskNeedsInput
	if ok, reason = shouldAutoContinue(target); !ok || reason != "" {
		t.Fatalf("shouldAutoContinue(needs input) = %v/%q, want true/empty", ok, reason)
	}
	target.TaskState = TaskPartial
	if ok, reason = shouldAutoContinue(target); !ok || reason != "" {
		t.Fatalf("shouldAutoContinue(partial output) = %v/%q, want true/empty", ok, reason)
	}
	target.TaskState = TaskRetryable
	target.ProviderSessionID = ""
	if ok, reason = shouldAutoContinue(target); ok || reason != "missing_session_id" {
		t.Fatalf("shouldAutoContinue(missing session) = %v/%q", ok, reason)
	}
}

func TestAutoContinuePromptIncludesPriorContext(t *testing.T) {
	run := &RunRecord{
		RunID:             "run_prompt",
		RuntimeState:      RuntimeCompleted,
		TaskState:         TaskRetryable,
		ErrorMessage:      "network hiccup",
		Result:            &ProviderResult{SummaryMD: "done part 1", NextAction: "resume", Questions: []string{"question?"}, Warnings: []string{"warning!"}},
		AutoContinue:      true,
		Provider:          ProviderCodex,
		ProviderSessionID: "session",
	}

	text := autoContinuePrompt(run)
	for _, needle := range []string{"run_prompt", "done part 1", "resume", "question?", "warning!", "network hiccup"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("autoContinuePrompt() missing %q in %q", needle, text)
		}
	}
}

func TestSummaryStatusExitCodeAndProviderHelpers(t *testing.T) {
	run := &RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskDone}
	if got := SummaryStatus(run); got != "done" {
		t.Fatalf("SummaryStatus(done) = %q, want done", got)
	}
	run.TaskState = TaskRetryable
	if got := SummaryStatus(run); got != "needs_follow_up" {
		t.Fatalf("SummaryStatus(retryable) = %q, want needs_follow_up", got)
	}
	run.TaskState = TaskPartial
	if got := SummaryStatus(run); got != "needs_follow_up" {
		t.Fatalf("SummaryStatus(partial) = %q, want needs_follow_up", got)
	}
	run.RuntimeState = RuntimeInterrupted
	if got := ExitCodeForRun(run); got != 30 {
		t.Fatalf("ExitCodeForRun(interrupted) = %d, want 30", got)
	}
	if got := ExitCodeForRun(&RunRecord{RuntimeState: RuntimeCompleted, TaskState: TaskPartial}); got != 23 {
		t.Fatalf("ExitCodeForRun(partial) = %d, want 23", got)
	}
	if got := ExitCodeForRun(&RunRecord{RuntimeState: RuntimeQueued, TaskState: TaskInProgress}); got != 40 {
		t.Fatalf("ExitCodeForRun(queued) = %d, want 40", got)
	}

	cfg := DefaultConfig()
	cfg.Providers.Claude.Model = "claude-model"
	cfg.Providers.Claude.Effort = "xhigh"
	cfg.ExecutionPolicy.AllowOutsideGit = true
	if ProviderModel(cfg, ProviderClaude) != "claude-model" {
		t.Fatalf("ProviderModel(claude) = %q", ProviderModel(cfg, ProviderClaude))
	}
	if ProviderEffort(cfg, ProviderClaude) != "max" {
		t.Fatalf("ProviderEffort(claude) = %q", ProviderEffort(cfg, ProviderClaude))
	}
	if !AllowOutsideGit(cfg) {
		t.Fatal("AllowOutsideGit() = false, want true")
	}
	env := providerapi.FilteredEnv([]string{"PATH=/tmp/bin", "ORXTR_SECRET=1", "HOME=/tmp/home"})
	if len(env) != 2 || strings.Join(env, ",") != "PATH=/tmp/bin,HOME=/tmp/home" {
		t.Fatalf("providerapi.FilteredEnv() = %v", env)
	}
	if got := providerapi.ExtractString(map[string]any{"message": "ok"}, "summary", "message"); got != "ok" {
		t.Fatalf("providerapi.ExtractString() = %q, want ok", got)
	}
}

func TestConfigRenderingValidationAndMissingCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "local.toml"), RenderDefaultWorkspaceLocalConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(local): %v", err)
	}
	if _, err := LoadConfig(workspaceRoot, ConfigOverrides{}); err != nil {
		t.Fatalf("LoadConfig(default rendered files): %v", err)
	}

	cfg := DefaultConfig()
	cfg.DefaultProvider = "bogus"
	if ErrorCode(validateConfig(cfg)) != CodeConfigInvalid {
		t.Fatalf("validateConfig(bad provider) error code = %q, want %q", ErrorCode(validateConfig(cfg)), CodeConfigInvalid)
	}

	if !IsMissingCommand(&os.PathError{Op: "exec", Path: "/tmp/missing", Err: os.ErrNotExist}) {
		t.Fatal("IsMissingCommand(path error) = false, want true")
	}
	if IsMissingCommand(errors.New("plain")) {
		t.Fatal("IsMissingCommand(plain error) = true, want false")
	}
}

func TestFilesystemHelpersAndLocks(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("target"), 0o600); err != nil {
		t.Fatalf("WriteFile(target): %v", err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink(): %v", err)
	}
	resolved, err := RealPath(link)
	resolvedTarget, targetErr := RealPath(target)
	if targetErr != nil {
		t.Fatalf("RealPath(target): %v", targetErr)
	}
	if err != nil || resolved != resolvedTarget {
		t.Fatalf("RealPath(link) = %q, %v; want %q", resolved, err, resolvedTarget)
	}
	missing := filepath.Join(root, "missing.txt")
	resolved, err = RealPath(missing)
	resolvedRoot, rootErr := RealPath(root)
	if rootErr != nil {
		t.Fatalf("RealPath(root): %v", rootErr)
	}
	wantMissing := filepath.Join(resolvedRoot, "missing.txt")
	if err != nil || resolved != wantMissing {
		t.Fatalf("RealPath(missing) = %q, %v; want %q", resolved, err, wantMissing)
	}

	file := filepath.Join(root, "atomic.txt")
	if err := WriteFileAtomic(file, []byte("first"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic(first): %v", err)
	}
	if err := WriteFileAtomic(file, []byte("second"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic(second): %v", err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "second" {
		t.Fatalf("ReadFile(atomic) = %q, %v; want second", string(data), err)
	}

	lockPath := filepath.Join(root, "active.lock")
	lock, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock(): %v", err)
	}
	if err := lock.WritePID(4321); err != nil {
		t.Fatalf("WritePID(): %v", err)
	}
	lockData, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("ReadFile(lock): %v", err)
	}
	if string(lockData) != "4321" {
		t.Fatalf("lock file = %q, want 4321", string(lockData))
	}
	if _, err := AcquireLock(lockPath); ErrorCode(err) != CodeWorkspaceLocked {
		t.Fatalf("AcquireLock(contention) error code = %q, want %q", ErrorCode(err), CodeWorkspaceLocked)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("lock.Close(): %v", err)
	}
}

func TestResolveMissionCLIPathCanonicalizesExistingParent(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	linkDir := filepath.Join(root, "link")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(realDir): %v", err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("Symlink(linkDir): %v", err)
	}

	origAbs := filepathAbs
	defer func() { filepathAbs = origAbs }()
	filepathAbs = func(string) (string, error) {
		return filepath.Join(linkDir, "mission.toml"), nil
	}

	resolved, err := resolveMissionCLIPath("mission.toml")
	if err != nil {
		t.Fatalf("resolveMissionCLIPath(): %v", err)
	}
	resolvedRealDir, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatalf("EvalSymlinks(realDir): %v", err)
	}
	want := filepath.Join(resolvedRealDir, "mission.toml")
	if resolved != want {
		t.Fatalf("resolveMissionCLIPath() = %q, want %q", resolved, want)
	}
}

func TestCanonicalizePathCasePreservesFilesystemCase(t *testing.T) {
	root := t.TempDir()
	actualDir := filepath.Join(root, "MixedCase")
	if err := os.MkdirAll(actualDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(actualDir): %v", err)
	}
	actualFile := filepath.Join(actualDir, "Mission.toml")
	if err := os.WriteFile(actualFile, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(actualFile): %v", err)
	}

	input := filepath.Join(root, "mixedcase", "mission.toml")
	got, err := canonicalizePathCase(input)
	if err != nil {
		t.Fatalf("canonicalizePathCase(): %v", err)
	}
	if got != actualFile {
		t.Fatalf("canonicalizePathCase() = %q, want %q", got, actualFile)
	}
}

func TestStoreLatestRunWorkspaceLockAndPIDHelpers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	runs := []*RunRecord{
		{
			RunID:         "run_done",
			WorkspaceID:   "ws_latest",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeCompleted,
			TaskState:     TaskDone,
			CreatedAt:     "2026-03-17T00:00:00Z",
			UpdatedAt:     "2026-03-17T00:00:01Z",
			EndedAt:       "2026-03-17T00:00:01Z",
			PromptHash:    "hash1",
		},
		{
			RunID:         "run_active",
			WorkspaceID:   "ws_latest",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeRunning,
			TaskState:     TaskInProgress,
			CreatedAt:     "2026-03-17T00:00:00Z",
			UpdatedAt:     "2026-03-17T00:00:03Z",
			PromptHash:    "hash2",
		},
		{
			RunID:         "run_retryable",
			WorkspaceID:   "ws_latest",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeCompleted,
			TaskState:     TaskRetryable,
			CreatedAt:     "2026-03-17T00:00:00Z",
			UpdatedAt:     "2026-03-17T00:00:02Z",
			EndedAt:       "2026-03-17T00:00:02Z",
			PromptHash:    "hash3",
		},
	}
	for _, run := range runs {
		createPreparedRunForTest(t, store, run, run.RunID)
	}

	latest, err := store.LatestRun(context.Background(), "ws_latest", false, false)
	if err != nil || latest.RunID != "run_active" {
		t.Fatalf("LatestRun(all) = %v, %v; want run_active", latest, err)
	}
	latest, err = store.LatestRun(context.Background(), "ws_latest", true, false)
	if err != nil || latest.RunID != "run_retryable" {
		t.Fatalf("LatestRun(terminal) = %v, %v; want run_retryable", latest, err)
	}
	latest, err = store.LatestRun(context.Background(), "ws_latest", false, true)
	if err != nil || latest.RunID != "run_active" {
		t.Fatalf("LatestRun(active) = %v, %v; want run_active", latest, err)
	}

	lock, err := store.WorkspaceLock("ws_latest")
	if err != nil {
		t.Fatalf("WorkspaceLock(): %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("WorkspaceLock.Close(): %v", err)
	}

	if pidAliveNullable(sql.NullInt64{}) {
		t.Fatal("pidAliveNullable(null) = true, want false")
	}
	if !pidAliveNullable(sql.NullInt64{Valid: true, Int64: int64(os.Getpid())}) {
		t.Fatal("pidAliveNullable(self) = false, want true")
	}
}

func TestRunEventErrorfWrapsInternalCode(t *testing.T) {
	err := RunEventErrorf("event %s failed", "write")
	if ErrorCode(err) != CodeInternal {
		t.Fatalf("RunEventErrorf() code = %q, want %q", ErrorCode(err), CodeInternal)
	}
}
