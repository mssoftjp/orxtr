package providerapi

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestProcessPIDsAndInterruptProcessGroup(t *testing.T) {
	if parent, child := ProcessPIDs(nil); parent != os.Getpid() || child != 0 {
		t.Fatalf("ProcessPIDs(nil) = %d/%d", parent, child)
	}

	cmd := exec.Command("sh", "-c", `trap 'exit 130' INT TERM; while :; do sleep 1; done`)
	cmd.SysProcAttr = providerGroupAttr()
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start(): %v", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	if parent, child := ProcessPIDs(cmd); parent != os.Getpid() || child <= 0 {
		t.Fatalf("ProcessPIDs(cmd) = %d/%d", parent, child)
	}
	if err := InterruptProcessGroup(cmd, done, 200*time.Millisecond); err != nil {
		t.Fatalf("InterruptProcessGroup(): %v", err)
	}
}

func TestWaitProviderProcessAndIOHelpers(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start(): %v", err)
	}
	if status := WaitProviderProcess(cmd, func(c *exec.Cmd) error { return c.Wait() }); status.ExitCode != 0 || status.Signal != "" {
		t.Fatalf("WaitProviderProcess(success) = %+v", status)
	}

	cmd = exec.Command("sh", "-c", "exit 7")
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start(exit 7): %v", err)
	}
	if status := WaitProviderProcess(cmd, func(c *exec.Cmd) error { return c.Wait() }); status.ExitCode != 7 {
		t.Fatalf("WaitProviderProcess(exit 7) = %+v", status)
	}

	reader, writer := io.Pipe()
	go func() {
		WriteProviderPrompt(writer, []byte("prompt text"))
	}()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll(prompt): %v", err)
	}
	if string(data) != "prompt text" {
		t.Fatalf("prompt data = %q", string(data))
	}

	var stderr bytes.Buffer
	CopyProviderStderr(&stderr, bytes.NewBufferString("stderr text"))
	if stderr.String() != "stderr text" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestDefaultWriteJSONAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := DefaultWriteJSONAtomic(path, map[string]any{"ok": true}, 0o600); err != nil {
		t.Fatalf("DefaultWriteJSONAtomic(): %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(result): %v", err)
	}
	if !bytes.Contains(data, []byte(`"ok":true`)) {
		t.Fatalf("result = %s", string(data))
	}
}
