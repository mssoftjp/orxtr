package filewatch

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

type PathWatcher struct {
	watcher *fsnotify.Watcher
	targets map[string]struct{}
}

func New(paths ...string) (*PathWatcher, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	targets := make(map[string]struct{}, len(paths))
	dirs := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		cleaned := filepath.Clean(path)
		targets[cleaned] = struct{}{}
		dirs[filepath.Dir(cleaned)] = struct{}{}
	}
	if len(targets) == 0 {
		_ = watcher.Close()
		return nil, errors.New("filewatch: no paths to watch")
	}
	for dir := range dirs {
		if err := watcher.Add(dir); err != nil {
			_ = watcher.Close()
			return nil, err
		}
	}
	return &PathWatcher{watcher: watcher, targets: targets}, nil
}

func (w *PathWatcher) Close() error {
	if w == nil || w.watcher == nil {
		return nil
	}
	return w.watcher.Close()
}

func (w *PathWatcher) Wait(ctx context.Context) error {
	_, err := w.WaitOrTimeout(ctx, 0)
	return err
}

func (w *PathWatcher) WaitOrTimeout(ctx context.Context, timeout time.Duration) (bool, error) {
	if w == nil || w.watcher == nil {
		<-ctx.Done()
		return false, ctx.Err()
	}
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-timer:
			return false, nil
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return false, nil
			}
			return false, err
		case event, ok := <-w.watcher.Events:
			if !ok {
				return false, nil
			}
			if event.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename|fsnotify.Chmod) == 0 {
				continue
			}
			if _, ok := w.targets[filepath.Clean(event.Name)]; ok {
				return true, nil
			}
		}
	}
}
