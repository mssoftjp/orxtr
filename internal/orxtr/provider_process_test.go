package orxtr

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestProviderProcessHelpersDirectBranches(t *testing.T) {
	if parent, child := providerProcessPIDs(nil); parent != os.Getpid() || child != 0 {
		t.Fatalf("providerProcessPIDs(nil) = %d/%d", parent, child)
	}
	if err := interruptProcessGroup(nil, make(chan struct{}), time.Millisecond); err != nil {
		t.Fatalf("interruptProcessGroup(nil) = %v", err)
	}

	cmd := &exec.Cmd{}
	if parent, child := providerProcessPIDs(cmd); parent != os.Getpid() || child != 0 {
		t.Fatalf("providerProcessPIDs(no process) = %d/%d", parent, child)
	}

	done := make(chan struct{})
	close(done)
	if err := interruptProcessGroup(&exec.Cmd{Process: &os.Process{Pid: 0}}, done, time.Millisecond); err != nil {
		t.Fatalf("interruptProcessGroup(zero pid) = %v", err)
	}
}
