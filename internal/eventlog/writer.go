package eventlog

import (
	"context"
	"encoding/json"
	"os"
)

type Writer interface {
	Write(ctx context.Context, event any) error
	Flush() error
	Close() error
}

type OpenFileFunc func(name string, flag int, perm os.FileMode) (*os.File, error)

type JSONLFileWriter struct {
	path string
	perm os.FileMode
	open OpenFileFunc
	file *os.File
}

func NewJSONLFileWriter(path string, perm os.FileMode) *JSONLFileWriter {
	return NewJSONLFileWriterWithOpener(path, perm, os.OpenFile)
}

func NewJSONLFileWriterWithOpener(path string, perm os.FileMode, open OpenFileFunc) *JSONLFileWriter {
	if open == nil {
		open = os.OpenFile
	}
	return &JSONLFileWriter{
		path: path,
		perm: perm,
		open: open,
	}
}

func (w *JSONLFileWriter) Write(ctx context.Context, event any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	if err := w.ensureOpen(); err != nil {
		return err
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = w.file.Write(append(data, '\n'))
	return err
}

func (w *JSONLFileWriter) Flush() error {
	if w == nil || w.file == nil {
		return nil
	}
	return w.file.Sync()
}

func (w *JSONLFileWriter) Close() error {
	if w == nil || w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *JSONLFileWriter) ensureOpen() error {
	if w.file != nil {
		return nil
	}
	file, err := w.open(w.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, w.perm)
	if err != nil {
		return err
	}
	w.file = file
	return nil
}
