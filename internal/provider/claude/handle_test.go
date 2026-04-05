package claude

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	configx "github.com/mssoftjp/orxtr/internal/configx"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type claudeFailingReader struct {
	data []byte
	err  error
	done bool
}

func (r *claudeFailingReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	return 0, r.err
}

func TestRuntimeHandleBranches(t *testing.T) {
	t.Run("start early failures and nil handle", func(t *testing.T) {
		cfg := configx.Default()
		cfg.Providers.Claude.Command = filepath.Join(t.TempDir(), "missing-claude")
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})

		if _, err := runtime.StartWithArgs(context.Background(), providerapi.RunSpec{
			CompiledPromptPath: filepath.Join(t.TempDir(), "missing.md"),
		}, []string{"-p"}, func(schema.ProviderEvent) error { return nil }); err == nil {
			t.Fatal("StartWithArgs(missing prompt) error = nil, want failure")
		}

		spec := newClaudeRuntimeRunSpec(t, "run_claude_bad_paths", schema.ModeInspect)
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(blocker): %v", err)
		}
		spec.RawEventsPath = filepath.Join(blocker, "raw.jsonl")
		if _, err := runtime.StartWithArgs(context.Background(), spec, []string{"-p"}, func(schema.ProviderEvent) error { return nil }); err == nil {
			t.Fatal("StartWithArgs(bad raw path) error = nil, want failure")
		}

		spec = newClaudeRuntimeRunSpec(t, "run_claude_bad_stderr", schema.ModeInspect)
		spec.StderrPath = filepath.Join(blocker, "stderr.log")
		if _, err := runtime.StartWithArgs(context.Background(), spec, []string{"-p"}, func(schema.ProviderEvent) error { return nil }); err == nil {
			t.Fatal("StartWithArgs(bad stderr path) error = nil, want failure")
		}

		var handle *ClaudeHandle
		if supervisorPID, providerPID := handle.PIDs(); supervisorPID != os.Getpid() || providerPID != 0 {
			t.Fatalf("nil PIDs() = %d/%d", supervisorPID, providerPID)
		}
		if err := handle.Interrupt(time.Millisecond); err != nil {
			t.Fatalf("nil Interrupt(): %v", err)
		}
	})

	t.Run("stdout scanner, result write, and stderr branches", func(t *testing.T) {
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

		events := make([]schema.ProviderEvent, 0, 3)
		handle := &ClaudeHandle{
			RawFile:         rawFile,
			StderrFile:      stderrFile,
			ResultPath:      filepath.Join(t.TempDir(), "missing-dir", "result.json"),
			WriteJSONAtomic: providerapi.DefaultWriteJSONAtomic,
			Done:            make(chan struct{}),
		}
		handle.Wg.Add(1)
		go handle.ReadStdout(&claudeFailingReader{
			data: []byte("{\"type\":\"result\",\"session_id\":\"session-1\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}}\n"),
			err:  errors.New("boom"),
		}, "run-claude", func(event schema.ProviderEvent) error {
			events = append(events, event)
			return nil
		})
		handle.Wg.Wait()
		if len(events) < 2 || events[len(events)-1].Type != "provider.error" {
			t.Fatalf("events = %#v", events)
		}

		handle = &ClaudeHandle{StderrFile: stderrFile, Done: make(chan struct{})}
		handle.Wg.Add(1)
		go handle.ReadStderr(&claudeFailingReader{data: []byte("claude stderr"), err: io.EOF, done: true})
		handle.Wg.Wait()
		data, err := os.ReadFile(stderrFile.Name())
		if err != nil {
			t.Fatalf("ReadFile(stderr): %v", err)
		}
		if string(data) == "" {
			t.Fatal("stderr log is empty")
		}
	})
}
