package providerapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func AttachContextCause(ctx context.Context, err error) error {
	if err == nil || ctx == nil {
		return err
	}
	ctxErr := ctx.Err()
	if ctxErr == nil || errors.Is(err, ctxErr) {
		return err
	}
	return errors.Join(err, ctxErr)
}

// ProcessDeps holds injectable dependencies for provider process management.
type ProcessDeps struct {
	ExecLookPath       func(string) (string, error)
	ExecCommandContext func(ctx context.Context, name string, args ...string) *exec.Cmd
	ExecCmdWait        func(cmd *exec.Cmd) error
	WriteJSONAtomic    func(path string, value any, perm os.FileMode) error
}

func ProcessPIDs(cmd *exec.Cmd) (int, int) {
	if cmd == nil || cmd.Process == nil {
		return os.Getpid(), 0
	}
	return os.Getpid(), cmd.Process.Pid
}

func InterruptProcessGroup(cmd *exec.Cmd, done <-chan struct{}, grace time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		return nil
	}
	_ = syscall.Kill(-pid, syscall.SIGINT)
	select {
	case <-done:
		return nil
	case <-time.After(grace):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return nil
	}
}

func WaitProviderProcess(cmd *exec.Cmd, cmdWait func(*exec.Cmd) error) schema.ExitStatus {
	err := cmdWait(cmd)
	status := schema.ExitStatus{}
	if cmd != nil && cmd.ProcessState != nil {
		status.ExitCode = cmd.ProcessState.ExitCode()
		if sys, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && sys.Signaled() {
			status.Signal = sys.Signal().String()
		}
	}
	if err != nil && status.ExitCode == 0 {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			status.ExitCode = exitErr.ExitCode()
		} else {
			status.ExitCode = 1
		}
	}
	return status
}

func WriteProviderPrompt(stdin io.WriteCloser, prompt []byte) {
	defer func() { _ = stdin.Close() }()
	_, _ = stdin.Write(prompt)
}

func CopyProviderStderr(dst io.Writer, stderr io.Reader) {
	_, _ = io.Copy(dst, stderr)
}

// DefaultWriteJSONAtomic is a basic JSON-to-file writer used as fallback
// when no custom implementation is injected.
func DefaultWriteJSONAtomic(path string, value any, perm os.FileMode) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}
