package orxtr

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type errorReader struct{}

func (errorReader) Read(_ []byte) (int, error) {
	return 0, errors.New("boom")
}

func TestCodexProviderStartErrorPathsAndHelpers(t *testing.T) {
	provider := NewCodexProvider(DefaultConfig())
	spec, _ := prepareProviderSpec(t, ModeInspect)

	if _, err := provider.StartWithArgs(context.Background(), RunSpec{CompiledPromptPath: filepath.Join(t.TempDir(), "missing")}, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(missing prompt) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocker): %v", err)
	}
	spec.RawEventsPath = filepath.Join(blocker, "raw.jsonl")
	if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(bad raw path) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	spec, _ = prepareProviderSpec(t, ModeInspect)
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocker): %v", err)
	}
	spec.StderrPath = filepath.Join(blocker, "stderr.log")
	if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(bad stderr path) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	spec, _ = prepareProviderSpec(t, ModeInspect)
	provider.Cfg.Providers.Codex.Command = filepath.Join(t.TempDir(), "missing-codex")
	if _, err := provider.StartWithArgs(context.Background(), spec, []string{"exec"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(command missing) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	var nilHandle *codexHandle
	if supervisorPID, providerPID := nilHandle.PIDs(); supervisorPID != os.Getpid() || providerPID != 0 {
		t.Fatalf("nil PIDs() = %d/%d", supervisorPID, providerPID)
	}
	if err := nilHandle.Interrupt(10 * time.Millisecond); err != nil {
		t.Fatalf("nil Interrupt(): %v", err)
	}
}

func TestClaudeProviderStartErrorPathsAndHelpers(t *testing.T) {
	provider := NewClaudeProvider(DefaultConfig())
	spec, _ := prepareProviderSpec(t, ModeInspect)

	if _, err := provider.StartWithArgs(context.Background(), RunSpec{CompiledPromptPath: filepath.Join(t.TempDir(), "missing")}, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(missing prompt) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocker): %v", err)
	}
	spec.RawEventsPath = filepath.Join(blocker, "raw.jsonl")
	if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(bad raw path) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	spec, _ = prepareProviderSpec(t, ModeInspect)
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocker): %v", err)
	}
	spec.StderrPath = filepath.Join(blocker, "stderr.log")
	if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(bad stderr path) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	spec, _ = prepareProviderSpec(t, ModeInspect)
	provider.Cfg.Providers.Claude.Command = filepath.Join(t.TempDir(), "missing-claude")
	if _, err := provider.StartWithArgs(context.Background(), spec, []string{"-p"}, func(ProviderEvent) error { return nil }); ErrorCode(err) != CodeInternal {
		t.Fatalf("start(command missing) error code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	var nilHandle *claudeHandle
	if supervisorPID, providerPID := nilHandle.PIDs(); supervisorPID != os.Getpid() || providerPID != 0 {
		t.Fatalf("nil PIDs() = %d/%d", supervisorPID, providerPID)
	}
	if err := nilHandle.Interrupt(10 * time.Millisecond); err != nil {
		t.Fatalf("nil Interrupt(): %v", err)
	}
}

func TestProviderStdoutScannerErrorPaths(t *testing.T) {
	codexRaw := filepath.Join(t.TempDir(), "codex.raw")
	codexStderr := filepath.Join(t.TempDir(), "codex.stderr")
	rawFile, err := os.OpenFile(codexRaw, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(codex raw): %v", err)
	}
	defer func() { _ = rawFile.Close() }()
	stderrFile, err := os.OpenFile(codexStderr, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(codex stderr): %v", err)
	}
	defer func() { _ = stderrFile.Close() }()

	codexEvents := make([]ProviderEvent, 0, 1)
	codex := &codexHandle{RawFile: rawFile, StderrFile: stderrFile, Done: make(chan struct{})}
	codex.Wg.Add(1)
	codex.ReadStdout(errorReader{}, "run-codex", func(event ProviderEvent) error {
		codexEvents = append(codexEvents, event)
		return nil
	})
	if len(codexEvents) != 1 || codexEvents[0].Type != "provider.error" {
		t.Fatalf("codex events = %+v", codexEvents)
	}

	claudeRaw := filepath.Join(t.TempDir(), "claude.raw")
	claudeStderr := filepath.Join(t.TempDir(), "claude.stderr")
	claudeRawFile, err := os.OpenFile(claudeRaw, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(claude raw): %v", err)
	}
	defer func() { _ = claudeRawFile.Close() }()
	claudeStderrFile, err := os.OpenFile(claudeStderr, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(claude stderr): %v", err)
	}
	defer func() { _ = claudeStderrFile.Close() }()

	claudeEvents := make([]ProviderEvent, 0, 1)
	claude := &claudeHandle{RawFile: claudeRawFile, StderrFile: claudeStderrFile, ResultPath: filepath.Join(t.TempDir(), "result.json"), Done: make(chan struct{})}
	claude.Wg.Add(1)
	claude.ReadStdout(errorReader{}, "run-claude", func(event ProviderEvent) error {
		claudeEvents = append(claudeEvents, event)
		return nil
	})
	if len(claudeEvents) != 1 || claudeEvents[0].Type != "provider.error" {
		t.Fatalf("claude events = %+v", claudeEvents)
	}
}

func TestCodexReadStderrVerboseAndFileLockNoops(t *testing.T) {
	stderrPath := filepath.Join(t.TempDir(), "stderr.log")
	stderrFile, err := os.OpenFile(stderrPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(stderr): %v", err)
	}
	defer func() { _ = stderrFile.Close() }()

	handle := &codexHandle{StderrFile: stderrFile, Verbose: true}
	handle.Wg.Add(1)
	handle.ReadStderr(strings.NewReader("warning output"))
	data, err := os.ReadFile(stderrPath)
	if err != nil {
		t.Fatalf("ReadFile(stderr): %v", err)
	}
	if string(data) != "warning output" {
		t.Fatalf("stderr file = %q", string(data))
	}

	var lock *FileLock
	if err := lock.WritePID(123); err != nil {
		t.Fatalf("nil WritePID(): %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("nil Close(): %v", err)
	}

	reader, writer := io.Pipe()
	go func() {
		_, _ = writer.Write([]byte("claude stderr"))
		_ = writer.Close()
	}()
	claudeStderrPath := filepath.Join(t.TempDir(), "claude-stderr.log")
	claudeFile, err := os.OpenFile(claudeStderrPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(claude stderr): %v", err)
	}
	defer func() { _ = claudeFile.Close() }()
	claude := &claudeHandle{StderrFile: claudeFile}
	claude.Wg.Add(1)
	claude.ReadStderr(reader)
	claudeData, err := os.ReadFile(claudeStderrPath)
	if err != nil {
		t.Fatalf("ReadFile(claude stderr): %v", err)
	}
	if string(claudeData) != "claude stderr" {
		t.Fatalf("claude stderr file = %q", string(claudeData))
	}
}
