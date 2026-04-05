package orxtr

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type failingReader struct {
	data []byte
	err  error
	done bool
}

func (r *failingReader) Read(p []byte) (int, error) {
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

func openLogFiles(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	dir := t.TempDir()
	rawFile, err := os.OpenFile(filepath.Join(dir, "raw.log"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open raw log: %v", err)
	}
	stderrFile, err := os.OpenFile(filepath.Join(dir, "stderr.log"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open stderr log: %v", err)
	}
	return rawFile, stderrFile
}

func TestProviderHandlesCoverNilAndFailureBranches(t *testing.T) {
	rawFile, stderrFile := openLogFiles(t)
	codexNil := (*codexHandle)(nil)
	if _, pid := codexNil.PIDs(); pid != 0 {
		t.Fatalf("nil codex PIDs pid = %d, want 0", pid)
	}
	if err := codexNil.Interrupt(time.Millisecond); err != nil {
		t.Fatalf("nil codex Interrupt(): %v", err)
	}
	claudeNil := (*claudeHandle)(nil)
	if _, pid := claudeNil.PIDs(); pid != 0 {
		t.Fatalf("nil claude PIDs pid = %d, want 0", pid)
	}
	if err := claudeNil.Interrupt(time.Millisecond); err != nil {
		t.Fatalf("nil claude Interrupt(): %v", err)
	}

	exitCmd := exec.Command("sh", "-c", "exit 7")
	if err := exitCmd.Start(); err != nil {
		t.Fatalf("start exitCmd: %v", err)
	}
	handle := &codexHandle{Cmd: exitCmd, RawFile: rawFile, StderrFile: stderrFile, Done: make(chan struct{})}
	status := handle.Wait()
	if status.ExitCode != 7 {
		t.Fatalf("codex Wait() exit = %d, want 7", status.ExitCode)
	}

	rawFile2, stderrFile2 := openLogFiles(t)
	exitCmd2 := exec.Command("sh", "-c", "exit 9")
	if err := exitCmd2.Start(); err != nil {
		t.Fatalf("start exitCmd2: %v", err)
	}
	handle2 := &claudeHandle{Cmd: exitCmd2, RawFile: rawFile2, StderrFile: stderrFile2, Done: make(chan struct{})}
	status = handle2.Wait()
	if status.ExitCode != 9 {
		t.Fatalf("claude Wait() exit = %d, want 9", status.ExitCode)
	}
}

func TestProviderReadersHandleScannerErrors(t *testing.T) {
	rawFile, stderrFile := openLogFiles(t)
	handle := &codexHandle{RawFile: rawFile, StderrFile: stderrFile}
	events := make([]ProviderEvent, 0)
	handle.Wg.Add(1)
	go handle.ReadStdout(&failingReader{
		data: []byte("{\"type\":\"thread.started\",\"thread_id\":\"thread-1\"}\n"),
		err:  errors.New("boom"),
	}, "run_codex", func(event ProviderEvent) error {
		events = append(events, event)
		return nil
	})
	handle.Wg.Wait()
	if len(events) != 2 || events[0].Type != "provider.thread.started" || events[1].Type != "provider.error" {
		t.Fatalf("codex events = %+v", events)
	}

	rawFile2, stderrFile2 := openLogFiles(t)
	handle2 := &claudeHandle{
		RawFile:         rawFile2,
		StderrFile:      stderrFile2,
		ResultPath:      filepath.Join(t.TempDir(), "missing-dir", "result.json"),
		WriteJSONAtomic: func(p string, v any, m os.FileMode) error { return WriteJSONAtomic(p, v, m) },
	}
	events = events[:0]
	handle2.Wg.Add(1)
	go handle2.ReadStdout(&failingReader{
		data: []byte("{\"type\":\"result\",\"session_id\":\"session-1\",\"structured_output\":{\"task_state\":\"done\",\"summary_md\":\"ok\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}}\n"),
		err:  errors.New("boom"),
	}, "run_claude", func(event ProviderEvent) error {
		events = append(events, event)
		return nil
	})
	handle2.Wg.Wait()
	if len(events) < 2 || events[0].Type != "provider.turn.completed" || events[len(events)-1].Type != "provider.error" {
		t.Fatalf("claude events = %+v", events)
	}
}

func TestProviderStartEarlyFailures(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers.Codex.Command = "definitely-not-real"
	cfg.Providers.Claude.Command = "definitely-not-real"
	codex := NewCodexProvider(cfg)
	claude := NewClaudeProvider(cfg)

	spec, _ := prepareProviderSpec(t, ModeInspect)
	_ = os.Remove(spec.CompiledPromptPath)
	if _, err := codex.StartWithArgs(context.Background(), spec, []string{"exec"}, func(event ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("codex.StartWithArgs(missing prompt) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	if _, err := claude.StartWithArgs(context.Background(), spec, []string{"-p"}, func(event ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("claude.StartWithArgs(missing prompt) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	spec, _ = prepareProviderSpec(t, ModeInspect)
	if _, err := codex.StartWithArgs(context.Background(), spec, []string{"exec"}, func(event ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("codex.StartWithArgs(bad command) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	if _, err := claude.StartWithArgs(context.Background(), spec, []string{"-p"}, func(event ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("claude.StartWithArgs(bad command) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}
}
