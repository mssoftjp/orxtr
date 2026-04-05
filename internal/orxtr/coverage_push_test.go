package orxtr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/execution"
	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
	"github.com/mssoftjp/orxtr/internal/rundir"
)

func TestAutoContinueAndErrorHelperBranches(t *testing.T) {
	trueValue := true
	falseValue := false

	if enabled, limit, err := resolveAskAutoContinue(nil, 0); err != nil || enabled || limit != 0 {
		t.Fatalf("resolveAskAutoContinue(nil,0) = %v/%d/%v", enabled, limit, err)
	}
	if enabled, limit, err := resolveAskAutoContinue(nil, 2); err != nil || !enabled || limit != 2 {
		t.Fatalf("resolveAskAutoContinue(nil,2) = %v/%d/%v", enabled, limit, err)
	}
	if enabled, limit, err := resolveAskAutoContinue(&trueValue, 0); err != nil || !enabled || limit != defaultAutoContinueLimit {
		t.Fatalf("resolveAskAutoContinue(true,0) = %v/%d/%v", enabled, limit, err)
	}
	if enabled, limit, err := resolveAskAutoContinue(&falseValue, 4); err != nil || enabled || limit != 0 {
		t.Fatalf("resolveAskAutoContinue(false,4) = %v/%d/%v", enabled, limit, err)
	}
	if _, _, err := resolveAskAutoContinue(nil, -1); ErrorCode(err) != CodeConfigInvalid {
		t.Fatalf("resolveAskAutoContinue(-1) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
	}

	if enabled, limit, err := resolveContinueAutoContinue(nil, nil, 0); err != nil || enabled || limit != 0 {
		t.Fatalf("resolveContinueAutoContinue(nil,nil,0) = %v/%d/%v", enabled, limit, err)
	}
	if enabled, limit, err := resolveContinueAutoContinue(nil, &trueValue, 0); err != nil || !enabled || limit != defaultAutoContinueLimit {
		t.Fatalf("resolveContinueAutoContinue(nil,true,0) = %v/%d/%v", enabled, limit, err)
	}
	target := &RunRecord{AutoContinue: true, AutoContinueLimit: 5}
	if enabled, limit, err := resolveContinueAutoContinue(target, nil, 0); err != nil || !enabled || limit != 5 {
		t.Fatalf("resolveContinueAutoContinue(target,nil,0) = %v/%d/%v", enabled, limit, err)
	}
	if enabled, limit, err := resolveContinueAutoContinue(target, nil, 2); err != nil || !enabled || limit != 2 {
		t.Fatalf("resolveContinueAutoContinue(target,nil,2) = %v/%d/%v", enabled, limit, err)
	}

	cases := []struct {
		name   string
		run    *RunRecord
		ok     bool
		reason string
	}{
		{name: "nil", run: nil, reason: "missing_run"},
		{name: "disabled", run: &RunRecord{}, reason: "disabled"},
		{name: "not terminal", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeRunning}, reason: "not_terminal"},
		{name: "failed runtime", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeFailed, TaskState: TaskRetryable, ProviderSessionID: "s"}, reason: "runtime_state_failed"},
		{name: "interrupted retryable runtime", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeInterrupted, TaskState: TaskRetryable, ProviderSessionID: "s"}, ok: true},
		{name: "interrupted non-retryable runtime", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeInterrupted, TaskState: TaskBlocked, ProviderSessionID: "s"}, reason: "runtime_state_interrupted"},
		{name: "already scheduled", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeCompleted, TaskState: TaskRetryable, ProviderSessionID: "s", ContinuedByRunID: "run_2"}, reason: "already_scheduled"},
		{name: "wrong task", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeCompleted, TaskState: TaskDone, ProviderSessionID: "s"}, reason: "task_state_" + TaskDone},
		{name: "missing session", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeCompleted, TaskState: TaskRetryable}, reason: "missing_session_id"},
		{name: "limit reached", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeCompleted, TaskState: TaskRetryable, ProviderSessionID: "s", AutoContinueLimit: 1, AutoContinueAttempt: 1}, reason: "limit_reached"},
		{name: "needs input", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeCompleted, TaskState: TaskNeedsInput, ProviderSessionID: "s"}, ok: true},
		{name: "ok", run: &RunRecord{AutoContinue: true, RuntimeState: RuntimeCompleted, TaskState: TaskRetryable, ProviderSessionID: "s"}, ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := shouldAutoContinue(tc.run)
			if ok != tc.ok || reason != tc.reason {
				t.Fatalf("shouldAutoContinue() = %v/%q, want %v/%q", ok, reason, tc.ok, tc.reason)
			}
		})
	}

	var nilErr *Error
	if nilErr.Error() != "" {
		t.Fatalf("nil Error() = %q, want empty", nilErr.Error())
	}
	if nilErr.Unwrap() != nil {
		t.Fatal("nil Unwrap() != nil")
	}
	if SummaryStatus(nil) != "unknown" {
		t.Fatalf("SummaryStatus(nil) = %q, want unknown", SummaryStatus(nil))
	}
	baseErr := errors.New("boom")
	if got := (&Error{Code: CodeInternal, Message: "plain"}).Error(); got != CodeInternal+": plain" {
		t.Fatalf("Error() = %q", got)
	}
	if got := (&Error{Code: CodeInternal, Message: "wrapped", Err: baseErr}).Error(); !strings.Contains(got, "wrapped: boom") {
		t.Fatalf("Error(wrapped) = %q", got)
	}
	if (&Error{Err: baseErr}).Unwrap() != baseErr {
		t.Fatal("Unwrap() did not return nested error")
	}
	if err := Wrap(CodeInternal, "message", nil); ErrorCode(err) != CodeInternal {
		t.Fatalf("Wrap(nil) code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	coded := &Error{Code: CodeProviderUnsupported, Message: "keep"}
	if got := Wrap(CodeInternal, "outer", coded); got != coded {
		t.Fatalf("Wrap(coded) returned %T, want original coded error", got)
	}
	if ErrorCode(errors.New("plain")) != "" {
		t.Fatalf("ErrorCode(plain) = %q, want empty", ErrorCode(errors.New("plain")))
	}
}

func TestRuntimeAndWorkspaceHelperBranches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "workspace")
	nested := filepath.Join(root, "nested")
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.git): %v", err)
	}
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatalf("MkdirAll(nested): %v", err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatalf("MkdirAll(outside): %v", err)
	}
	resolvedRoot, err := RealPath(root)
	if err != nil {
		t.Fatalf("RealPath(root): %v", err)
	}
	resolvedNested, err := RealPath(nested)
	if err != nil {
		t.Fatalf("RealPath(nested): %v", err)
	}
	root = resolvedRoot
	nested = resolvedNested

	if !pathWithinRoot(root, nested) {
		t.Fatal("pathWithinRoot() = false, want true")
	}
	if pathWithinRoot(root, outside) {
		t.Fatal("pathWithinRoot(outside) = true, want false")
	}
	if err := execution.ValidateModeForWorkspace(ModeInspect, WorkspaceInfo{}); err != nil {
		t.Fatalf("validateModeForWorkspace(inspect): %v", err)
	}
	if err := execution.ValidateModeForWorkspace(ModeMutate, WorkspaceInfo{}); ErrorCode(err) != CodeGitRequired {
		t.Fatalf("validateModeForWorkspace(mutate non-git) code = %q, want %q", ErrorCode(err), CodeGitRequired)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()

	target := &RunRecord{WorkspaceRoot: root, WorkspaceID: "ws_1"}
	if err := os.Chdir(nested); err != nil {
		t.Fatalf("Chdir(nested): %v", err)
	}
	info := continueWorkspaceInfo(target)
	if info.InvocationCWD != nested || info.RelativeCWD != "nested" || !info.IsGitRepo {
		t.Fatalf("continueWorkspaceInfo(inside) = %+v", info)
	}

	if err := os.Chdir(outside); err != nil {
		t.Fatalf("Chdir(outside): %v", err)
	}
	info = continueWorkspaceInfo(target)
	if info.InvocationCWD != root || info.RelativeCWD != "" || !info.IsGitRepo {
		t.Fatalf("continueWorkspaceInfo(outside) = %+v", info)
	}

	if _, _, err := contextCollector().EnsureWorkspaceRuntimeDirs("ws_runtime"); err != nil {
		t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("repo instructions\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(AGENTS.md): %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("claude instructions\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(CLAUDE.md): %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "settings.json"), []byte("{}\n"), 0o600); err == nil {
		t.Fatal("WriteFile(.claude/settings.json) succeeded before directory exists")
	}
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.claude): %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "settings.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(.claude/settings.json): %v", err)
	}
	allPaths, err := contextCollector().DetectAllNativeInstructionPaths(root)
	if err != nil {
		t.Fatalf("contextCollector().DetectAllNativeInstructionPaths(): %v", err)
	}
	if len(allPaths) < 3 {
		t.Fatalf("contextCollector().DetectAllNativeInstructionPaths() = %v, want codex + claude paths", allPaths)
	}
}

func TestStateRootAndNativeSyncErrorBranches(t *testing.T) {
	t.Setenv("HOME", "")
	if _, err := StateRoot(); err == nil {
		t.Fatal("StateRoot() error = nil, want failure with empty HOME")
	}
	if _, err := openStore(); err == nil {
		t.Fatal("openStore() error = nil, want failure with empty HOME")
	}
	if _, _, err := contextCollector().EnsureWorkspaceRuntimeDirs("ws_fail"); err == nil {
		t.Fatal("contextCollector().EnsureWorkspaceRuntimeDirs() error = nil, want failure with empty HOME")
	}

	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	if _, err := hookManager().BuildNativeInstruction("", root, "unknown", "base", nil); ErrorCode(err) != CodeProviderNotFound {
		t.Fatalf("BuildNativeInstruction(unknown) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
	}

	result := hookpkg.NativeSyncResult{
		Provider: ProviderCodex,
		Path:     filepath.Join(root, "AGENTS.override.md"),
		Content:  []byte(hookpkg.RenderNativeInstruction(ProviderCodex, "base", "")),
	}
	if err := hookManager().WriteNativeInstruction(result, false); err != nil {
		t.Fatalf("hookManager().WriteNativeInstruction(new): %v", err)
	}
	if err := hookManager().WriteNativeInstruction(result, false); err != nil {
		t.Fatalf("hookManager().WriteNativeInstruction(generated): %v", err)
	}
	manual := hookpkg.NativeSyncResult{
		Provider: ProviderCodex,
		Path:     filepath.Join(root, "manual.md"),
		Content:  []byte("manual\n"),
	}
	if err := os.WriteFile(manual.Path, []byte("hand written\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(manual): %v", err)
	}
	if err := hookManager().WriteNativeInstruction(manual, false); ErrorCode(err) != CodeConfigInvalid {
		t.Fatalf("hookManager().WriteNativeInstruction(manual,false) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
	}
	if err := hookManager().WriteNativeInstruction(manual, true); err != nil {
		t.Fatalf("hookManager().WriteNativeInstruction(manual,true): %v", err)
	}
}

func TestFileLockAndStoreHelperBranches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()
	if err := new(Store).Close(); err != nil {
		t.Fatalf("zero Store.Close(): %v", err)
	}

	lockPath := filepath.Join(t.TempDir(), "lock", "run.lock")
	lock, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock(): %v", err)
	}
	if err := lock.CloseUnderlying(); err != nil {
		t.Fatalf("close lock file: %v", err)
	}
	if err := lock.WritePID(7); err == nil {
		t.Fatal("WritePID(closed) expected error")
	}

	lock2, err := AcquireLock(filepath.Join(t.TempDir(), "lock2", "run.lock"))
	if err != nil {
		t.Fatalf("AcquireLock(lock2): %v", err)
	}
	if err := lock2.CloseUnderlying(); err != nil {
		t.Fatalf("close lock2 file: %v", err)
	}
	if err := lock2.Close(); err == nil {
		t.Fatal("Close(closed) expected error")
	}

	if !isExpiredTerminalRun(&RunRecord{RuntimeState: RuntimeCompleted, EndedAt: "2026-01-01T00:00:00Z"}, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("isExpiredTerminalRun(old completed) = false, want true")
	}
	if isExpiredTerminalRun(&RunRecord{RuntimeState: RuntimeRunning, EndedAt: "2026-01-01T00:00:00Z"}, time.Now()) {
		t.Fatal("isExpiredTerminalRun(active) = true, want false")
	}
	if isExpiredTerminalRun(&RunRecord{RuntimeState: RuntimeCompleted, EndedAt: "bad-time"}, time.Now()) {
		t.Fatal("isExpiredTerminalRun(bad time) = true, want false")
	}
	if isExpiredTerminalRun(nil, time.Now()) {
		t.Fatal("isExpiredTerminalRun(nil) = true, want false")
	}
}

func TestRecoverRunForReadAndContinueLookupBranches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	t.Run("prepareAndRunContinue lookup and config validation errors", func(t *testing.T) {
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(): %v", err)
		}
		app := NewApp(io.Discard, io.Discard)
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{Prompt: "resume"}); ErrorCode(err) != CodeRunNotFound {
			t.Fatalf("prepareAndRunContinue(no run) code = %q, want %q", ErrorCode(err), CodeRunNotFound)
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
		target := &RunRecord{
			RunID:             "run_continue_target",
			WorkspaceID:       workspace.WorkspaceID,
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "resume-session",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskRetryable,
			CreatedAt:         nowRFC3339(time.Now()),
			UpdatedAt:         nowRFC3339(time.Now()),
			EndedAt:           nowRFC3339(time.Now()),
			PromptHash:        "continuehash",
		}
		createPreparedRunForTest(t, store, target, "")
		if _, _, err := app.prepareAndRunContinue(context.Background(), continueOptions{RunID: target.RunID, Prompt: "resume", MaxAutoContinue: -1}); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("prepareAndRunContinue(-1) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}
	})
}

func TestAppAndStoreAdditionalBranchCoverageExtra(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	t.Run("providerFor default unsupported provider", func(t *testing.T) {
		app := NewApp(io.Discard, io.Discard)
		if _, err := app.providerFor(DefaultConfig(), "unknown"); ErrorCode(err) != CodeProviderNotFound {
			t.Fatalf("providerFor(unknown) code = %q, want %q", ErrorCode(err), CodeProviderNotFound)
		}
	})

	t.Run("runThreads render parse and lookup errors", func(t *testing.T) {
		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		if code := app.runThreads(context.Background(), []string{"--limit=bad"}); code != 40 {
			t.Fatalf("runThreads(bad flag) code = %d, want 40", code)
		}
		if !strings.Contains(stderr.String(), "invalid value") {
			t.Fatalf("runThreads stderr = %q", stderr.String())
		}

		stderr.Reset()
		app.appServerFactory = nil
		if code := app.runThreads(context.Background(), nil); code != 40 {
			t.Fatalf("runThreads(no app server) code = %d, want 40", code)
		}
		if !strings.Contains(stderr.String(), "app-server client is not configured") {
			t.Fatalf("runThreads stderr = %q", stderr.String())
		}
	})

	t.Run("runStatus reports missing run in empty workspace", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(dir); err != nil {
			t.Fatalf("Chdir(): %v", err)
		}

		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		if code := app.runStatus(context.Background(), nil); code != 1 {
			t.Fatalf("runStatus(no run) code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "run not found") {
			t.Fatalf("runStatus stderr = %q", stderr.String())
		}
	})

	t.Run("runInit fails when .orxtr path blocks directory creation", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".orxtr"), []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(.orxtr blocker): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(dir); err != nil {
			t.Fatalf("Chdir(): %v", err)
		}

		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		if code := app.runInit(context.Background(), nil); code != 1 {
			t.Fatalf("runInit(blocked .orxtr) code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "create directory") {
			t.Fatalf("runInit stderr = %q", stderr.String())
		}
	})

}

func TestAppAndStoreAdditionalBranchCoverageMore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	t.Run("shell snapshot parse errors", func(t *testing.T) {
		workspaceID := "ws_shell_parse"
		workspaceDir, _, err := contextCollector().EnsureWorkspaceRuntimeDirs(workspaceID)
		if err != nil {
			t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(): %v", err)
		}
		if err := os.WriteFile(rundir.WorkspaceShellPath(workspaceDir), []byte("not-json"), 0o600); err != nil {
			t.Fatalf("WriteFile(shell.json): %v", err)
		}
		if _, err := contextCollector().LoadShellSnapshot(workspaceID); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().LoadShellSnapshot(parse) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestProviderStoreAndStateBranchHelpers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	t.Run("recover active run preserves existing error fields", func(t *testing.T) {
		run := &RunRecord{
			RuntimeState: RuntimeRunning,
			TaskState:    TaskInProgress,
			ErrorCode:    CodeCancelFailed,
			ErrorMessage: "keep me",
		}
		if !RecoverActiveRun(run, time.Now(), 0) {
			t.Fatal("RecoverActiveRun() = false, want true")
		}
		if run.ErrorCode != CodeCancelFailed || run.ErrorMessage != "keep me" {
			t.Fatalf("RecoverActiveRun() overwrote existing error fields: %+v", run)
		}
	})
}
