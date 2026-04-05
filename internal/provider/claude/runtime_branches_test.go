package claude

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRuntimeStartAndResumeBuildArgsFailures(t *testing.T) {
	script := writeRuntimeExecutable(t, "fake-claude-detect.sh", `#!/bin/sh
set -eu
if [ "${1:-}" = "auth" ] && [ "${2:-}" = "status" ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit 0
fi
if [ "${1:-}" = "--help" ]; then
  printf '%s\n' '--print --output-format --json-schema --permission-mode --resume --verbose'
  exit 0
fi
exit 1
`)
	cfg := configx.Default()
	cfg.Providers.Claude.Command = script
	runtime := NewRuntime(cfg, providerapi.ProcessDeps{
		ExecLookPath:       exec.LookPath,
		ExecCommandContext: exec.CommandContext,
	})
	spec := newClaudeRuntimeRunSpec(t, "run_claude_build_fail", schema.ModeInspect)
	spec.SchemaPath = filepath.Join(t.TempDir(), "missing-schema.json")

	if _, err := runtime.Start(context.Background(), spec, func(schema.ProviderEvent) error { return nil }); err == nil {
		t.Fatal("Start(build args fail) error = nil, want failure")
	}
	if _, err := runtime.Resume(context.Background(), spec, "resume-session", func(schema.ProviderEvent) error { return nil }); err == nil {
		t.Fatal("Resume(build args fail) error = nil, want failure")
	}
}

func TestRuntimeStartWithArgsPipeAndStartFailures(t *testing.T) {
	cfg := configx.Default()
	cfg.Providers.Claude.Command = "claude"
	spec := newClaudeRuntimeRunSpec(t, "run_claude_pipe_failures", schema.ModeInspect)

	cases := []struct {
		name    string
		command func() *exec.Cmd
	}{
		{
			name: "stdout pipe",
			command: func() *exec.Cmd {
				cmd := exec.Command("/bin/sh", "-c", "cat >/dev/null")
				cmd.Stdout = io.Discard
				return cmd
			},
		},
		{
			name: "stderr pipe",
			command: func() *exec.Cmd {
				cmd := exec.Command("/bin/sh", "-c", "cat >/dev/null")
				cmd.Stderr = io.Discard
				return cmd
			},
		},
		{
			name: "stdin pipe",
			command: func() *exec.Cmd {
				cmd := exec.Command("/bin/sh", "-c", "cat >/dev/null")
				cmd.Stdin = strings.NewReader("preset stdin")
				return cmd
			},
		},
		{
			name: "start",
			command: func() *exec.Cmd {
				return exec.Command("/definitely/missing/claude")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runtime := NewRuntime(cfg, providerapi.ProcessDeps{
				ExecCommandContext: func(context.Context, string, ...string) *exec.Cmd {
					return tc.command()
				},
			})
			if _, err := runtime.StartWithArgs(context.Background(), spec, []string{"-p"}, func(schema.ProviderEvent) error { return nil }); err == nil {
				t.Fatalf("StartWithArgs(%s) error = nil, want failure", tc.name)
			}
		})
	}
}

func TestClaudeHandleWaitFallbackAndReadStdoutBranches(t *testing.T) {
	t.Run("wait uses cmd wait fallback", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		cmd := exec.Command("/bin/sh", "-c", "exit 9")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}
		handle := &ClaudeHandle{Cmd: cmd, RawFile: rawFile, StderrFile: stderrFile, Done: make(chan struct{})}
		if status := handle.Wait(); status.ExitCode != 9 {
			t.Fatalf("Wait() = %+v, want exit 9", status)
		}
		select {
		case <-handle.Done:
		default:
			t.Fatal("Done channel was not closed")
		}
	})

	t.Run("wait recovers missing result from raw events", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		resultPath := filepath.Join(t.TempDir(), "result.json")
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}

		writeCalls := 0
		handle := &ClaudeHandle{
			Cmd:        cmd,
			RawFile:    rawFile,
			StderrFile: stderrFile,
			ResultPath: resultPath,
			WriteJSONAtomic: func(path string, value any, perm os.FileMode) error {
				writeCalls++
				if writeCalls == 1 {
					return errors.New("transient write failure")
				}
				return providerapi.DefaultWriteJSONAtomic(path, value, perm)
			},
			Done: make(chan struct{}),
		}
		handle.Wg.Add(1)
		go handle.ReadStdout(strings.NewReader(
			"{\"type\":\"assistant\",\"session_id\":\"session-1\"}\n"+
				"{\"type\":\"result\",\"session_id\":\"session-1\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"recovered\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}}\n",
		), "run_claude_recover", func(schema.ProviderEvent) error { return nil })

		if status := handle.Wait(); status.ExitCode != 0 {
			t.Fatalf("Wait() = %+v, want exit 0", status)
		}
		if writeCalls < 2 {
			t.Fatalf("writeCalls = %d, want recovery attempt", writeCalls)
		}
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("ReadFile(result): %v", err)
		}
		if !strings.Contains(string(data), "\"summary_md\":\"recovered\"") {
			t.Fatalf("result = %q, want recovered summary", string(data))
		}
	})

	t.Run("wait recovers missing result from run-scoped workspace recovery file", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		workspaceRoot := t.TempDir()
		recoveryPath := providerapi.WorkspaceResultRecoveryPath(workspaceRoot, "run_claude_workspace_recover")
		if err := os.MkdirAll(filepath.Dir(recoveryPath), 0o700); err != nil {
			t.Fatalf("MkdirAll(recovery): %v", err)
		}
		if err := os.WriteFile(recoveryPath, []byte("{\n  \"task_state\": \"done\",\n  \"summary_md\": \"workspace fallback\",\n  \"artifacts\": {\n    \"plan.md\": \"# Plan\\n\"\n  }\n}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(workspace result): %v", err)
		}
		resultPath := filepath.Join(t.TempDir(), "result.json")
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}

		handle := &ClaudeHandle{
			Cmd:           cmd,
			RawFile:       rawFile,
			StderrFile:    stderrFile,
			RunID:         "run_claude_workspace_recover",
			ResultPath:    resultPath,
			WorkspaceRoot: workspaceRoot,
			Done:          make(chan struct{}),
		}
		if status := handle.Wait(); status.ExitCode != 0 {
			t.Fatalf("Wait() = %+v, want exit 0", status)
		}
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("ReadFile(result): %v", err)
		}
		if !strings.Contains(string(data), "\"summary_md\":\"workspace fallback\"") {
			t.Fatalf("result = %q, want summary fallback", string(data))
		}
		if !strings.Contains(string(data), "\"next_action\":\"none\"") {
			t.Fatalf("result = %q, want next_action none", string(data))
		}
		if _, err := os.Stat(recoveryPath); !os.IsNotExist(err) {
			t.Fatalf("recovery file still exists: %v", err)
		}
	})

	t.Run("wait replaces invalid result file with run-scoped workspace recovery", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		workspaceRoot := t.TempDir()
		recoveryPath := providerapi.WorkspaceResultRecoveryPath(workspaceRoot, "run_claude_workspace_replace")
		if err := os.MkdirAll(filepath.Dir(recoveryPath), 0o700); err != nil {
			t.Fatalf("MkdirAll(recovery): %v", err)
		}
		if err := os.WriteFile(recoveryPath, []byte("{\n  \"task_state\": \"done\",\n  \"summary_md\": \"workspace fallback\",\n  \"warnings\": []\n}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(workspace result): %v", err)
		}
		resultPath := filepath.Join(t.TempDir(), "result.json")
		if err := os.WriteFile(resultPath, []byte(`{"task_state":"","summary_md":"","next_action":"none","questions":[],"warnings":[]}`), 0o600); err != nil {
			t.Fatalf("WriteFile(invalid result): %v", err)
		}
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}

		handle := &ClaudeHandle{
			Cmd:           cmd,
			RawFile:       rawFile,
			StderrFile:    stderrFile,
			RunID:         "run_claude_workspace_replace",
			ResultPath:    resultPath,
			WorkspaceRoot: workspaceRoot,
			Done:          make(chan struct{}),
		}
		if status := handle.Wait(); status.ExitCode != 0 {
			t.Fatalf("Wait() = %+v, want exit 0", status)
		}
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("ReadFile(result): %v", err)
		}
		if !strings.Contains(string(data), "\"summary_md\":\"workspace fallback\"") {
			t.Fatalf("result = %q, want workspace fallback", string(data))
		}
		if _, err := os.Stat(recoveryPath); !os.IsNotExist(err) {
			t.Fatalf("recovery file still exists: %v", err)
		}
	})

	t.Run("wait prefers raw recovery over workspace fallback and cleans recovery file", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		workspaceRoot := t.TempDir()
		recoveryPath := providerapi.WorkspaceResultRecoveryPath(workspaceRoot, "run_claude_prefer_raw")
		if err := os.MkdirAll(filepath.Dir(recoveryPath), 0o700); err != nil {
			t.Fatalf("MkdirAll(recovery): %v", err)
		}
		if err := os.WriteFile(recoveryPath, []byte("{\"task_state\":\"done\",\"summary_md\":\"workspace fallback\"}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(recovery): %v", err)
		}
		resultPath := filepath.Join(t.TempDir(), "result.json")
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}

		handle := &ClaudeHandle{
			Cmd:           cmd,
			RawFile:       rawFile,
			StderrFile:    stderrFile,
			RunID:         "run_claude_prefer_raw",
			ResultPath:    resultPath,
			WorkspaceRoot: workspaceRoot,
			Done:          make(chan struct{}),
		}
		handle.Wg.Add(1)
		go handle.ReadStdout(strings.NewReader(
			"{\"type\":\"result\",\"session_id\":\"session-1\",\"result\":\"```json\\n{\\\"task_state\\\":\\\"done\\\",\\\"summary_md\\\":\\\"raw result wins\\\"}\\n```\"}\n",
		), "run_claude_prefer_raw", func(schema.ProviderEvent) error { return nil })

		if status := handle.Wait(); status.ExitCode != 0 {
			t.Fatalf("Wait() = %+v, want exit 0", status)
		}
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("ReadFile(result): %v", err)
		}
		if !strings.Contains(string(data), "\"summary_md\":\"raw result wins\"") {
			t.Fatalf("result = %q, want raw recovery", string(data))
		}
		if _, err := os.Stat(recoveryPath); !os.IsNotExist(err) {
			t.Fatalf("recovery file still exists: %v", err)
		}
	})

	t.Run("wait does not recover plain text result without structured output", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		resultPath := filepath.Join(t.TempDir(), "result.json")
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}

		handle := &ClaudeHandle{
			Cmd:        cmd,
			RawFile:    rawFile,
			StderrFile: stderrFile,
			ResultPath: resultPath,
			Done:       make(chan struct{}),
		}
		handle.Wg.Add(1)
		go handle.ReadStdout(strings.NewReader(
			"{\"type\":\"assistant\",\"session_id\":\"session-1\"}\n"+
				"{\"type\":\"result\",\"session_id\":\"session-1\",\"result\":\"Plan summary\\n\\n--- BEGIN plan.md ---\\n# Plan\\n\\nRecovered from plain text.\\n--- END plan.md ---\\n\"}\n",
		), "run_claude_summary_fallback", func(schema.ProviderEvent) error { return nil })

		if status := handle.Wait(); status.ExitCode != 0 {
			t.Fatalf("Wait() = %+v, want exit 0", status)
		}
		if _, err := os.Stat(resultPath); !os.IsNotExist(err) {
			t.Fatalf("plain text result should not be recovered, stat err=%v", err)
		}
	})

	t.Run("stdout ignores unrelated events and uses default result writer", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()
		resultPath := filepath.Join(t.TempDir(), "result.json")

		handle := &ClaudeHandle{
			RawFile:    rawFile,
			StderrFile: stderrFile,
			ResultPath: resultPath,
			Done:       make(chan struct{}),
		}
		handle.Wg.Add(1)
		calls := 0
		go handle.ReadStdout(strings.NewReader(
			"{\"type\":\"system\",\"subtype\":\"heartbeat\"}\n"+
				"{\"type\":\"result\",\"session_id\":\"session-1\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}}\n",
		), "run_claude_sink", func(schema.ProviderEvent) error {
			calls++
			return errors.New("stop")
		})
		handle.Wg.Wait()
		if calls != 1 {
			t.Fatalf("sink calls = %d, want 1", calls)
		}
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("ReadFile(result): %v", err)
		}
		if !strings.Contains(string(data), "\"summary_md\":\"ok\"") {
			t.Fatalf("result = %q, want structured output", string(data))
		}
	})

	t.Run("stdout continues after sink error before structured result", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()
		resultPath := filepath.Join(t.TempDir(), "result.json")

		handle := &ClaudeHandle{
			RawFile:    rawFile,
			StderrFile: stderrFile,
			ResultPath: resultPath,
			Done:       make(chan struct{}),
		}
		handle.Wg.Add(1)
		calls := 0
		go handle.ReadStdout(strings.NewReader(
			"{\"type\":\"assistant\",\"session_id\":\"session-1\"}\n"+
				"{\"type\":\"result\",\"session_id\":\"session-1\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"after-error\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[],\"artifacts\":{\"plan.md\":\"# Plan\\n\"}}}\n",
		), "run_claude_continue", func(schema.ProviderEvent) error {
			calls++
			if calls == 1 {
				return errors.New("stop")
			}
			return nil
		})
		handle.Wg.Wait()
		if calls != 2 {
			t.Fatalf("sink calls = %d, want 2", calls)
		}
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("ReadFile(result): %v", err)
		}
		if !strings.Contains(string(data), "\"summary_md\":\"after-error\"") || !strings.Contains(string(data), "\"plan.md\"") {
			t.Fatalf("result = %q, want structured output after sink error", string(data))
		}
		raw, err := os.ReadFile(rawFile.Name())
		if err != nil {
			t.Fatalf("ReadFile(raw): %v", err)
		}
		if !strings.Contains(string(raw), "\"type\":\"assistant\"") || !strings.Contains(string(raw), "\"type\":\"result\"") {
			t.Fatalf("raw log = %q, want assistant and result lines", string(raw))
		}
	})
}
