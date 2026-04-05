package fsutil

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestRealPathReadJSONAndPIDAliveEdges(t *testing.T) {
	if _, err := RealPathWith("x", func(string) (string, error) { return "/tmp/x", nil }, func(string) (string, error) {
		return "", errors.New("eval failed")
	}); err == nil {
		t.Fatal("RealPathWith(eval fail) error = nil, want failure")
	}
	var out map[string]any
	if err := ReadJSON("/definitely/missing/orxtr.json", &out); err == nil {
		t.Fatal("ReadJSON(missing) error = nil, want failure")
	}
	if !PIDAlive(os.Getpid()) {
		t.Fatal("PIDAlive(current pid) = false, want true")
	}
	var lock *FileLock
	if err := lock.CloseUnderlying(); err != nil {
		t.Fatalf("nil CloseUnderlying() = %v", err)
	}
}

func TestChildExitedNoHang(t *testing.T) {
	running := exec.Command("/bin/sh", "-c", "sleep 30")
	if err := running.Start(); err != nil {
		t.Fatalf("Start(running): %v", err)
	}
	defer func() {
		if running.Process != nil {
			_ = running.Process.Kill()
		}
		_ = running.Wait()
	}()
	exited, err := ChildExitedNoHang(running.Process.Pid)
	if err != nil {
		t.Fatalf("ChildExitedNoHang(running): %v", err)
	}
	if exited {
		t.Fatal("ChildExitedNoHang(running) = true, want false")
	}

	done := exec.Command("/bin/sh", "-c", "true")
	if err := done.Start(); err != nil {
		t.Fatalf("Start(done): %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		exited, err = ChildExitedNoHang(done.Process.Pid)
		if err != nil {
			t.Fatalf("ChildExitedNoHang(done): %v", err)
		}
		if exited {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("ChildExitedNoHang(done) = false after process exit")
}

func TestPIDAliveReturnsFalseForExitedChild(t *testing.T) {
	done := exec.Command("/bin/sh", "-c", "true")
	if err := done.Start(); err != nil {
		t.Fatalf("Start(done): %v", err)
	}
	defer func() {
		_ = done.Wait()
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !PIDAlive(done.Process.Pid) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("PIDAlive(done) = true after process exit")
}
