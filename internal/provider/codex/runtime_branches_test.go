package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRuntimeStartWithArgsPipeAndStartFailures(t *testing.T) {
	cfg := configx.Default()
	cfg.Providers.Codex.Command = "codex"
	spec := newRuntimeRunSpec(t, "run_codex_pipe_failures", schema.ModeInspect)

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
				return exec.Command("/definitely/missing/codex")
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
			if _, err := runtime.StartWithArgs(context.Background(), spec, []string{"exec"}, func(schema.ProviderEvent) error { return nil }); err == nil {
				t.Fatalf("StartWithArgs(%s) error = nil, want failure", tc.name)
			}
		})
	}
}

func TestCodexHandleWaitFallbackAndSinkError(t *testing.T) {
	t.Run("wait uses cmd wait fallback", func(t *testing.T) {
		rawFile, err := os.OpenFile(filepath.Join(t.TempDir(), "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		cmd := exec.Command("/bin/sh", "-c", "exit 7")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}
		handle := &CodexHandle{Cmd: cmd, RawFile: rawFile, StderrFile: stderrFile, Done: make(chan struct{})}
		if status := handle.Wait(); status.ExitCode != 7 {
			t.Fatalf("Wait() = %+v, want exit 7", status)
		}
		select {
		case <-handle.Done:
		default:
			t.Fatal("Done channel was not closed")
		}
		if handle.Exit.ExitCode != 7 {
			t.Fatalf("Exit = %+v, want exit 7", handle.Exit)
		}
	})

	t.Run("stdout continues after sink error after ignored event", func(t *testing.T) {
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

		handle := &CodexHandle{RawFile: rawFile, StderrFile: stderrFile, Done: make(chan struct{})}
		handle.Wg.Add(1)
		calls := 0
		go handle.ReadStdout(strings.NewReader(
			"{\"type\":\"item.updated\"}\n"+
				"{\"type\":\"thread.started\",\"thread_id\":\"thread-1\"}\n"+
				"{\"type\":\"turn.started\"}\n",
		), "run_codex_sink", func(schema.ProviderEvent) error {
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
		data, err := os.ReadFile(rawFile.Name())
		if err != nil {
			t.Fatalf("ReadFile(raw): %v", err)
		}
		if !strings.Contains(string(data), "\"item.updated\"") || !strings.Contains(string(data), "\"thread.started\"") || !strings.Contains(string(data), "\"turn.started\"") {
			t.Fatalf("raw log = %q, want ignored and handled lines", string(data))
		}
	})

	t.Run("stderr fatal auth emits error and terminates process", func(t *testing.T) {
		stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()

		cmd := exec.Command("/bin/sh", "-c", "sleep 30")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}

		events := make([]schema.ProviderEvent, 0, 1)
		handle := &CodexHandle{
			Cmd:        cmd,
			StderrFile: stderrFile,
			Done:       make(chan struct{}),
			RunID:      "run_codex_auth",
			Sink: func(event schema.ProviderEvent) error {
				events = append(events, event)
				return nil
			},
		}
		handle.Wg.Add(1)
		go handle.ReadStderr(strings.NewReader("ERROR codex_core::auth: Failed to refresh token: refresh_token_reused\n"))
		handle.Wg.Wait()

		waitCh := make(chan error, 1)
		go func() { waitCh <- cmd.Wait() }()
		select {
		case err := <-waitCh:
			if err == nil {
				t.Fatal("cmd.Wait() = nil, want signal exit")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for fatal auth termination")
		}
		if len(events) != 1 || events[0].Type != "provider.error" {
			t.Fatalf("events = %#v", events)
		}
		got, _ := events[0].Payload["message"].(string)
		if got == "" || !strings.Contains(got, "codex auth") {
			t.Fatalf("event payload = %#v", events[0].Payload)
		}
	})

	t.Run("wait recovers missing result from raw agent message", func(t *testing.T) {
		dir := t.TempDir()
		rawFile, err := os.OpenFile(filepath.Join(dir, "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(dir, "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()
		resultPath := filepath.Join(dir, "result.json")
		lines := []string{
			"{\"type\":\"thread.started\",\"thread_id\":\"thread-1\"}",
			"{\"type\":\"turn.started\"}",
			"{\"type\":\"item.completed\",\"item\":{\"id\":\"item_0\",\"type\":\"agent_message\",\"text\":\"{\\\"task_state\\\":\\\"done\\\",\\\"summary_md\\\":\\\"recovered\\\",\\\"next_action\\\":\\\"none\\\",\\\"questions\\\":[],\\\"warnings\\\":[]}\"}}",
			"{\"type\":\"turn.completed\"}",
		}
		if _, err := rawFile.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			t.Fatalf("WriteString(raw): %v", err)
		}
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}
		handle := &CodexHandle{
			Cmd:             cmd,
			RawFile:         rawFile,
			StderrFile:      stderrFile,
			ResultPath:      resultPath,
			WriteJSONAtomic: providerapi.DefaultWriteJSONAtomic,
			Done:            make(chan struct{}),
		}
		if status := handle.Wait(); status.ExitCode != 0 || status.Signal != "" {
			t.Fatalf("Wait() = %+v", status)
		}
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("ReadFile(result): %v", err)
		}
		var result schema.ProviderResult
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatalf("json.Unmarshal(result): %v", err)
		}
		if result.SummaryMD != "recovered" {
			t.Fatalf("SummaryMD = %q, want recovered", result.SummaryMD)
		}
		if len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0], "Recovered Codex structured result") {
			t.Fatalf("Warnings = %#v", result.Warnings)
		}
	})

	t.Run("wait does not recover without turn completed", func(t *testing.T) {
		dir := t.TempDir()
		rawFile, err := os.OpenFile(filepath.Join(dir, "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(raw): %v", err)
		}
		defer func() { _ = rawFile.Close() }()
		stderrFile, err := os.OpenFile(filepath.Join(dir, "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("OpenFile(stderr): %v", err)
		}
		defer func() { _ = stderrFile.Close() }()
		resultPath := filepath.Join(dir, "result.json")
		line := "{\"type\":\"item.completed\",\"item\":{\"id\":\"item_0\",\"type\":\"agent_message\",\"text\":\"{\\\"task_state\\\":\\\"done\\\",\\\"summary_md\\\":\\\"partial\\\",\\\"next_action\\\":\\\"none\\\",\\\"questions\\\":[],\\\"warnings\\\":[]}\"}}\n"
		if _, err := rawFile.WriteString(line); err != nil {
			t.Fatalf("WriteString(raw): %v", err)
		}
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}
		handle := &CodexHandle{
			Cmd:             cmd,
			RawFile:         rawFile,
			StderrFile:      stderrFile,
			ResultPath:      resultPath,
			WriteJSONAtomic: providerapi.DefaultWriteJSONAtomic,
			Done:            make(chan struct{}),
		}
		_ = handle.Wait()
		if _, err := os.Stat(resultPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Stat(result) err = %v, want not exists", err)
		}
	})
}
