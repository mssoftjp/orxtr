package codex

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

type codexFailingReader struct {
	data []byte
	err  error
	done bool
}

func (r *codexFailingReader) Read(p []byte) (int, error) {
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
		cfg.Providers.Codex.Command = filepath.Join(t.TempDir(), "missing-codex")
		runtime := NewRuntime(cfg, providerapi.ProcessDeps{
			ExecLookPath:       exec.LookPath,
			ExecCommandContext: exec.CommandContext,
		})

		if _, err := runtime.StartWithArgs(context.Background(), providerapi.RunSpec{
			CompiledPromptPath: filepath.Join(t.TempDir(), "missing.md"),
		}, []string{"exec"}, func(schema.ProviderEvent) error { return nil }); err == nil {
			t.Fatal("StartWithArgs(missing prompt) error = nil, want failure")
		}

		spec := newRuntimeRunSpec(t, "run_codex_bad_paths", schema.ModeInspect)
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(blocker): %v", err)
		}
		spec.RawEventsPath = filepath.Join(blocker, "raw.jsonl")
		if _, err := runtime.StartWithArgs(context.Background(), spec, []string{"exec"}, func(schema.ProviderEvent) error { return nil }); err == nil {
			t.Fatal("StartWithArgs(bad raw path) error = nil, want failure")
		}

		spec = newRuntimeRunSpec(t, "run_codex_bad_stderr", schema.ModeInspect)
		spec.StderrPath = filepath.Join(blocker, "stderr.log")
		if _, err := runtime.StartWithArgs(context.Background(), spec, []string{"exec"}, func(schema.ProviderEvent) error { return nil }); err == nil {
			t.Fatal("StartWithArgs(bad stderr path) error = nil, want failure")
		}

		var handle *CodexHandle
		if supervisorPID, providerPID := handle.PIDs(); supervisorPID != os.Getpid() || providerPID != 0 {
			t.Fatalf("nil PIDs() = %d/%d", supervisorPID, providerPID)
		}
		if err := handle.Interrupt(time.Millisecond); err != nil {
			t.Fatalf("nil Interrupt(): %v", err)
		}
	})

	t.Run("stdout scanner and stderr branches", func(t *testing.T) {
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

		events := make([]schema.ProviderEvent, 0, 2)
		handle := &CodexHandle{RawFile: rawFile, StderrFile: stderrFile, Done: make(chan struct{})}
		handle.Wg.Add(1)
		go handle.ReadStdout(&codexFailingReader{
			data: []byte("{\"type\":\"thread.started\",\"thread_id\":\"thread-1\"}\n"),
			err:  errors.New("boom"),
		}, "run-codex", func(event schema.ProviderEvent) error {
			events = append(events, event)
			return nil
		})
		handle.Wg.Wait()
		if len(events) != 2 || events[0].Type != "provider.thread.started" || events[1].Type != "provider.error" {
			t.Fatalf("events = %#v", events)
		}

		handle = &CodexHandle{RawFile: rawFile, StderrFile: stderrFile, Verbose: true, Done: make(chan struct{})}
		handle.Wg.Add(1)
		go handle.ReadStderr(&codexFailingReader{data: []byte("stderr output"), err: io.EOF, done: true})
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
