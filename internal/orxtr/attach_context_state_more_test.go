package orxtr

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	claudecore "github.com/mssoftjp/orxtr/internal/provider/claude"
)

func TestAttachContextStateAndProviderMoreCoverage(t *testing.T) {
	t.Run("context, state, native sync, and provider branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.md"), []byte("agents"), 0o600); err != nil {
			t.Fatalf("WriteFile(AGENTS.md): %v", err)
		}
		origAbs := filepathAbs
		defer func() { filepathAbs = origAbs }()
		filepathAbs = func(string) (string, error) { return "", errors.New("abs failed") }
		if _, err := contextCollector().DetectNativeInstructionPaths(workspaceRoot, ProviderCodex); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().DetectNativeInstructionPaths(abs fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		workspace := WorkspaceInfo{WorkspaceRoot: workspaceRoot, InvocationCWD: workspaceRoot, WorkspaceID: "ws_ctx", IsGitRepo: false}
		if _, _, _, err := contextCollector().Collect(DefaultConfig(), workspace, ProviderCodex, ModeInspect, "auto"); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().Collect(native path fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		filepathAbs = origAbs

		origHomeDir := osUserHomeDir
		defer func() { osUserHomeDir = origHomeDir }()
		osUserHomeDir = func() (string, error) { return "", errors.New("home dir failed") }
		if _, err := contextCollector().LoadShellSnapshot("ws_missing"); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().LoadShellSnapshot(state root fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		osUserHomeDir = origHomeDir

		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		for _, cmd := range [][]string{
			{"git", "init", repo},
			{"git", "-C", repo, "config", "user.name", "orxtr Test"},
			{"git", "-C", repo, "config", "user.email", "orxtr@example.com"},
		} {
			if out, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %v\n%s", cmd, err, string(out))
			}
		}
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(a.txt): %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("b\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(b.txt): %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, "c.txt"), []byte("c\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(c.txt): %v", err)
		}
		if out, err := exec.Command("git", "-C", repo, "add", ".").CombinedOutput(); err != nil {
			t.Fatalf("git add: %v\n%s", err, string(out))
		}
		if out, err := exec.Command("git", "-C", repo, "commit", "-m", "init").CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v\n%s", err, string(out))
		}
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(a.txt changed): %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, "d.txt"), []byte("d\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(d.txt): %v", err)
		}
		if out, err := exec.Command("git", "-C", repo, "add", "d.txt").CombinedOutput(); err != nil {
			t.Fatalf("git add d.txt: %v\n%s", err, string(out))
		}
		if snapshot, err := contextCollector().CaptureGitSnapshot(repo, 1); err != nil || snapshot == nil || len(snapshot.Staged) != 1 {
			t.Fatalf("contextCollector().CaptureGitSnapshot(limit) = %#v/%v", snapshot, err)
		}

		origExec := execCommand
		defer func() { execCommand = origExec }()
		execCommand = func(name string, args ...string) *exec.Cmd {
			switch strings.Join(args, " ") {
			case "status --porcelain --untracked-files=all":
				return exec.Command("sh", "-c", "exit 1")
			default:
				return exec.Command("git", append([]string{"-C", repo}, args...)...)
			}
		}
		if _, err := contextCollector().CaptureGitSnapshot(repo, 5); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().CaptureGitSnapshot(status error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		execCommand = func(name string, args ...string) *exec.Cmd {
			return exec.Command("sh", "-c", "printf 'M  \\n'")
		}
		staged, modified, untracked, err := contextCollector().GitStatusLists(repo)
		if err != nil {
			t.Fatalf("contextCollector().GitStatusLists(blank path): %v", err)
		}
		if len(staged) != 0 || len(modified) != 0 || len(untracked) != 0 {
			t.Fatalf("contextCollector().GitStatusLists(blank path) = %v/%v/%v", staged, modified, untracked)
		}
		execCommand = origExec

		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), 0o700); err != nil {
			t.Fatalf("MkdirAll(blocked rule): %v", err)
		}
		if _, err := hookManager().BuildNativeInstruction(store.GlobalRulesRoot(), workspaceRoot, ProviderCodex, "base", nil); ErrorCode(err) != CodeInternal {
			t.Fatalf("BuildNativeInstruction(resolve rules fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		if err := ValidateResult(ProviderResult{TaskState: TaskDone, SummaryMD: "summary"}); err != nil {
			t.Fatalf("ValidateResult(missing next_action): %v", err)
		}
		resultPath := filepath.Join(t.TempDir(), "result-dir")
		if err := os.MkdirAll(resultPath, 0o700); err != nil {
			t.Fatalf("MkdirAll(result-dir): %v", err)
		}
		if _, err := LoadAndValidateResult(resultPath); ErrorCode(err) != CodeResultInvalid {
			t.Fatalf("LoadAndValidateResult(read dir) code = %q, want %q", ErrorCode(err), CodeResultInvalid)
		}
		run := &RunRecord{RuntimeState: RuntimeRunning, TaskState: TaskInProgress}
		if !RecoverActiveRun(run, time.Now(), 0) || run.ErrorMessage != "run was marked interrupted during recovery" {
			t.Fatalf("RecoverActiveRun(heartbeat=0) = %#v", run)
		}
		stalled := &RunRecord{RuntimeState: RuntimeRunning, LastEventAt: "bad-time"}
		MarkStalled(stalled, time.Now(), time.Second)
		if stalled.RuntimeState != RuntimeRunning {
			t.Fatalf("MarkStalled(invalid time) mutated run = %#v", stalled)
		}
		finalized := &RunRecord{}
		FinalizeRun(finalized, ExitStatus{ExitCode: 0}, nil, nil, false, false, false)
		if finalized.RuntimeState != RuntimeFailed || finalized.TaskState != TaskRetryable {
			t.Fatalf("FinalizeRun(default failure) = %#v", finalized)
		}

		if result, ok := claudecore.ExtractStructuredOutput(map[string]any{"result": `{"task_state":"done","summary_md":"ok","next_action":"none","questions":[],"warnings":[]}`}); !ok || result == nil || result.TaskState != TaskDone {
			t.Fatalf("claudecore.ExtractStructuredOutput(result text) = %#v/%v", result, ok)
		}
		if result, ok := claudecore.ParseResultText("not-json"); ok || result != nil {
			t.Fatalf("claudecore.ParseResultText(invalid) = %#v/%v, want nil/false", result, ok)
		}

		cfg := DefaultConfig()
		cfg.Providers.Codex.Command = "codex"
		origLookPath := execLookPath
		provider := NewCodexProvider(cfg)
		origExecCtx := execCommandContext
		defer func() {
			execLookPath = origLookPath
			execCommandContext = origExecCtx
		}()
		execLookPath = func(string) (string, error) { return "/bin/sh", nil }
		execCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			if len(args) >= 2 && args[0] == "login" && args[1] == "status" {
				return exec.Command("sh", "-c", "exit 0")
			}
			if len(args) >= 2 && args[0] == "exec" && args[1] == "--help" {
				return exec.Command("/definitely/missing-binary")
			}
			return exec.Command("sh", "-c", "exit 0")
		}
		if _, err := provider.Detect(context.Background()); ErrorCode(err) != CodeProviderUnsupported {
			t.Fatalf("CodexProvider.Detect(help fail) code = %q, want %q", ErrorCode(err), CodeProviderUnsupported)
		}
		execLookPath = origLookPath
		execCommandContext = origExecCtx

		requirePython3(t)
		spec, _ := prepareProviderSpec(t, ModeInspect)
		argsFile := filepath.Join(t.TempDir(), "codex-args.json")
		promptFile := filepath.Join(t.TempDir(), "codex-prompt.txt")
		t.Setenv("FAKE_ARGS_FILE", argsFile)
		t.Setenv("FAKE_PROMPT_FILE", promptFile)
		cfg = DefaultConfig()
		cfg.Providers.Codex.Command = writeFakeCodexScript(t, t.TempDir())
		startProvider := NewCodexProvider(cfg)
		spec.Model = "gpt-test"
		handle, err := startProvider.Start(context.Background(), spec, func(ProviderEvent) error { return nil })
		if err != nil {
			t.Fatalf("CodexProvider.Start(): %v", err)
		}
		status := handle.Wait()
		if status.ExitCode != 0 {
			t.Fatalf("Wait() = %+v, want exit code 0", status)
		}
		argsData, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("ReadFile(args): %v", err)
		}
		if !strings.Contains(string(argsData), "--model") || !strings.Contains(string(argsData), "gpt-test") {
			t.Fatalf("codex args = %s", string(argsData))
		}

		exitCmd := exec.Command("sh", "-c", "exit 2")
		if err := exitCmd.Start(); err != nil {
			t.Fatalf("Start(exit 2): %v", err)
		}
		codexHandle := &codexHandle{Cmd: exitCmd, RawFile: mustOpenTempFile(t, "codex.raw"), StderrFile: mustOpenTempFile(t, "codex.stderr"), Done: make(chan struct{})}
		if got := codexHandle.Wait(); got.ExitCode != 2 {
			t.Fatalf("codex Wait(exit 2) = %+v", got)
		}

		signalCmd := exec.Command("sh", "-c", "kill -TERM $$")
		if err := signalCmd.Start(); err != nil {
			t.Fatalf("Start(signal cmd): %v", err)
		}
		claudeHandle := &claudeHandle{Cmd: signalCmd, RawFile: mustOpenTempFile(t, "claude.raw"), StderrFile: mustOpenTempFile(t, "claude.stderr"), Done: make(chan struct{})}
		got := claudeHandle.Wait()
		if got.Signal != syscall.SIGTERM.String() {
			t.Fatalf("claude Wait(signal) = %+v, want signal %q", got, syscall.SIGTERM.String())
		}
	})
}

func mustOpenTempFile(t *testing.T, name string) *os.File {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(t.TempDir(), name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(%s): %v", name, err)
	}
	return file
}
