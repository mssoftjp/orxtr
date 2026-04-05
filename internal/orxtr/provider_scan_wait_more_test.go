package orxtr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type scanErrorReader struct {
	data []byte
	err  error
}

func (r *scanErrorReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

func newHandleFiles(t *testing.T, prefix string) (*os.File, *os.File) {
	t.Helper()
	raw, err := os.OpenFile(filepath.Join(t.TempDir(), prefix+".raw"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(raw): %v", err)
	}
	stderrFile, err := os.OpenFile(filepath.Join(t.TempDir(), prefix+".stderr"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(stderr): %v", err)
	}
	return raw, stderrFile
}

func TestProviderWaitAndScanErrorBranches(t *testing.T) {
	t.Run("codex wait reports real exit code", func(t *testing.T) {
		raw, stderrFile := newHandleFiles(t, "codex")
		cmd := exec.Command("sh", "-c", "exit 7")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}
		handle := &codexHandle{
			Cmd:        cmd,
			RawFile:    raw,
			StderrFile: stderrFile,
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != 7 {
			t.Fatalf("codex Wait() = %+v, want exit code 7", status)
		}
	})

	t.Run("claude wait reports real exit code", func(t *testing.T) {
		raw, stderrFile := newHandleFiles(t, "claude")
		cmd := exec.Command("sh", "-c", "exit 9")
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start(): %v", err)
		}
		handle := &claudeHandle{
			Cmd:        cmd,
			RawFile:    raw,
			StderrFile: stderrFile,
			Done:       make(chan struct{}),
		}
		status := handle.Wait()
		if status.ExitCode != 9 {
			t.Fatalf("claude Wait() = %+v, want exit code 9", status)
		}
	})

	t.Run("codex read stdout emits scan error event", func(t *testing.T) {
		raw, stderrFile := newHandleFiles(t, "codex-scan")
		handle := &codexHandle{
			RawFile:    raw,
			StderrFile: stderrFile,
		}
		handle.Wg.Add(1)
		var events []ProviderEvent
		handle.ReadStdout(&scanErrorReader{
			data: []byte("{\"type\":\"turn.started\",\"timestamp\":\"2026-03-17T00:00:00Z\"}\n"),
			err:  errors.New("scan boom"),
		}, "run_codex_scan", func(event ProviderEvent) error {
			events = append(events, event)
			return nil
		})
		if len(events) == 0 || events[len(events)-1].Type != "provider.error" {
			t.Fatalf("codex scan events = %#v, want trailing provider.error", events)
		}
		if got := events[len(events)-1].Payload["message"]; got != "provider stdout scan error" {
			t.Fatalf("codex scan error payload = %#v", events[len(events)-1].Payload)
		}
	})

	t.Run("claude read stdout emits scan error event", func(t *testing.T) {
		raw, stderrFile := newHandleFiles(t, "claude-scan")
		resultPath := filepath.Join(t.TempDir(), "result.json")
		handle := &claudeHandle{
			RawFile:    raw,
			StderrFile: stderrFile,
			ResultPath: resultPath,
		}
		handle.Wg.Add(1)
		var events []ProviderEvent
		handle.ReadStdout(&scanErrorReader{
			data: []byte("{\"type\":\"assistant\",\"session_id\":\"session-1\"}\n"),
			err:  errors.New("scan boom"),
		}, "run_claude_scan", func(event ProviderEvent) error {
			events = append(events, event)
			return nil
		})
		if len(events) == 0 || events[len(events)-1].Type != "provider.error" {
			t.Fatalf("claude scan events = %#v, want trailing provider.error", events)
		}
		if !strings.Contains(events[len(events)-1].Payload["message"].(string), "provider stdout scan error") {
			t.Fatalf("claude scan error payload = %#v", events[len(events)-1].Payload)
		}
	})
}
