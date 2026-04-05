package filewatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func TestNewRejectsBlankPaths(t *testing.T) {
	watcher, err := New("", "   ")
	if err == nil {
		t.Fatal("New(blank paths) error = nil, want failure")
	}
	if watcher != nil {
		t.Fatalf("watcher = %+v, want nil", watcher)
	}
}

func TestPathWatcherNilWaitOrTimeoutUsesContext(t *testing.T) {
	var watcher *PathWatcher
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	triggered, err := watcher.WaitOrTimeout(ctx, time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitOrTimeout(nil) = %v, want %v", err, context.Canceled)
	}
	if triggered {
		t.Fatal("triggered = true, want false")
	}

	if err := watcher.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait(nil) = %v, want %v", err, context.Canceled)
	}
}

func TestPathWatcherWaitOrTimeoutDetectsTargetWrites(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	watcher, err := New(target)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	t.Cleanup(func() { _ = watcher.Close() })

	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = os.WriteFile(target, []byte("updated"), 0o600)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	triggered, err := watcher.WaitOrTimeout(ctx, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("WaitOrTimeout(): %v", err)
	}
	if !triggered {
		t.Fatal("triggered = false, want true")
	}
}

func TestPathWatcherWaitOrTimeoutIgnoresOtherPaths(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	other := filepath.Join(dir, "other.txt")
	watcher, err := New(target)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	t.Cleanup(func() { _ = watcher.Close() })

	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = os.WriteFile(other, []byte("noise"), 0o600)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	triggered, err := watcher.WaitOrTimeout(ctx, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("WaitOrTimeout(): %v", err)
	}
	if triggered {
		t.Fatal("triggered = true, want false")
	}
}

func TestPathWatcherWaitOrTimeoutHandlesWatcherErrorsAndClosedChannels(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	watcher, err := New(target)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	injected := errors.New("watch failed")
	go func() {
		watcher.watcher.Errors <- injected
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	triggered, err := watcher.WaitOrTimeout(ctx, time.Second)
	if !errors.Is(err, injected) {
		t.Fatalf("WaitOrTimeout(error) = %v, want %v", err, injected)
	}
	if triggered {
		t.Fatal("triggered = true, want false")
	}
	_ = watcher.Close()

	closedWatcher := &PathWatcher{
		watcher: &fsnotify.Watcher{
			Events: make(chan fsnotify.Event),
			Errors: make(chan error),
		},
		targets: map[string]struct{}{filepath.Clean(target): {}},
	}
	close(closedWatcher.watcher.Events)
	close(closedWatcher.watcher.Errors)

	triggered, err = closedWatcher.WaitOrTimeout(ctx, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("WaitOrTimeout(closed channels): %v", err)
	}
	if triggered {
		t.Fatal("triggered = true, want false")
	}
}
