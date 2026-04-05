package eventlog

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/mssoftjp/orxtr/internal/filewatch"
)

type TailOptions struct {
	PollInterval time.Duration
	StopWhen     func() bool
	WakePaths    []string
}

func TailFile(ctx context.Context, path string, dst io.Writer, options TailOptions) error {
	if dst == nil {
		return nil
	}
	poll := options.PollInterval
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	watchPaths := make([]string, 0, 2+len(options.WakePaths)*2)
	watchPaths = append(watchPaths, path, path+".tmp")
	for _, wakePath := range options.WakePaths {
		watchPaths = append(watchPaths, wakePath, wakePath+".tmp")
	}
	watcher, watchErr := filewatch.New(watchPaths...)
	if watchErr == nil {
		defer func() { _ = watcher.Close() }()
	}
	offset := int64(0)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		file, err := os.Open(path)
		if err == nil {
			if info, statErr := file.Stat(); statErr == nil && info.Size() < offset {
				offset = 0
			}
			if _, err := file.Seek(offset, io.SeekStart); err == nil {
				written, copyErr := io.Copy(dst, file)
				offset += written
				_ = file.Close()
				if copyErr != nil {
					return copyErr
				}
			} else {
				_ = file.Close()
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if options.StopWhen != nil && options.StopWhen() {
			return nil
		}
		if watcher != nil {
			_, err := watcher.WaitOrTimeout(ctx, poll)
			if err != nil {
				return err
			}
			continue
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
