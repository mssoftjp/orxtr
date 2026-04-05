package providerapi

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestInterruptAndWaitExtraBranches(t *testing.T) {
	if err := InterruptProcessGroup(nil, nil, time.Millisecond); err != nil {
		t.Fatalf("InterruptProcessGroup(nil) = %v", err)
	}

	cmd := exec.Command("sh", "-c", `trap '' INT; while :; do sleep 1; done`)
	cmd.SysProcAttr = providerGroupAttr()
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start(): %v", err)
	}
	done := make(chan struct{})
	if err := InterruptProcessGroup(cmd, done, 10*time.Millisecond); err != nil {
		t.Fatalf("InterruptProcessGroup(timeout) = %v", err)
	}
	_ = cmd.Wait()

	if status := WaitProviderProcess(nil, func(*exec.Cmd) error { return errors.New("boom") }); status.ExitCode != 1 {
		t.Fatalf("WaitProviderProcess(generic error) = %+v", status)
	}

	cmd = exec.Command("sh", "-c", `trap '' TERM; while :; do sleep 1; done`)
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start(signaled): %v", err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("Process.Signal(): %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	_ = cmd.Process.Kill()
	status := WaitProviderProcess(cmd, func(c *exec.Cmd) error { return c.Wait() })
	if status.Signal == "" {
		t.Fatalf("WaitProviderProcess(signaled) = %+v, want signal", status)
	}
}

func TestDefaultWriteJSONAtomicMarshalError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := DefaultWriteJSONAtomic(path, func() {}, 0o600); err == nil {
		t.Fatal("DefaultWriteJSONAtomic(unmarshalable) error = nil, want failure")
	}
}

func TestAttachContextCause(t *testing.T) {
	baseErr := errors.New("base failure")

	if got := AttachContextCause(nil, baseErr); !errors.Is(got, baseErr) { //nolint:staticcheck // testing nil ctx handling
		t.Fatalf("AttachContextCause(nil ctx) = %v, want base error", got)
	}
	if got := AttachContextCause(context.Background(), nil); got != nil {
		t.Fatalf("AttachContextCause(nil err) = %v, want nil", got)
	}
	if got := AttachContextCause(context.Background(), baseErr); !errors.Is(got, baseErr) {
		t.Fatalf("AttachContextCause(background) = %v, want base error", got)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	ctxErr := canceledCtx.Err()
	if got := AttachContextCause(canceledCtx, ctxErr); !errors.Is(got, ctxErr) {
		t.Fatalf("AttachContextCause(existing ctx err) = %v, want context error", got)
	}

	joined := AttachContextCause(canceledCtx, baseErr)
	if !errors.Is(joined, baseErr) {
		t.Fatalf("AttachContextCause(joined) missing base error: %v", joined)
	}
	if !errors.Is(joined, ctxErr) {
		t.Fatalf("AttachContextCause(joined) missing context error: %v", joined)
	}
}
