package eventlog

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJSONLFileWriterWriteFlushAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	writer := NewJSONLFileWriterWithOpener(path, 0o600, nil)
	if err := writer.Write(context.TODO(), map[string]any{"type": "run.created"}); err != nil {
		t.Fatalf("Write(): %v", err)
	}
	if err := writer.Write(context.Background(), map[string]any{"type": "run.updated"}); err != nil {
		t.Fatalf("Write(second): %v", err)
	}
	if err := writer.Flush(); err != nil {
		t.Fatalf("Flush(): %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(): %v", err)
	}
	if !strings.Contains(string(data), `"type":"run.created"`) || !strings.Contains(string(data), `"type":"run.updated"`) {
		t.Fatalf("event log = %q", string(data))
	}
}

func TestJSONLFileWriterErrorsAndNoops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	writer := NewJSONLFileWriter(filepath.Join(t.TempDir(), "events.jsonl"), 0o600)
	if err := writer.Write(ctx, map[string]any{"type": "ignored"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Write(canceled) = %v", err)
	}
	if err := writer.Flush(); err != nil {
		t.Fatalf("Flush(nil) = %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(nil) = %v", err)
	}

	openErr := errors.New("open failed")
	writer = NewJSONLFileWriterWithOpener(filepath.Join(t.TempDir(), "events.jsonl"), 0o600, func(string, int, os.FileMode) (*os.File, error) {
		return nil, openErr
	})
	if err := writer.Write(context.Background(), map[string]any{"type": "open"}); !errors.Is(err, openErr) {
		t.Fatalf("Write(open failure) = %v", err)
	}

	writer = NewJSONLFileWriter(filepath.Join(t.TempDir(), "events.jsonl"), 0o600)
	if err := writer.Write(context.Background(), map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("Write(marshal failure) returned nil error")
	}

	readOnlyPath := filepath.Join(t.TempDir(), "readonly.jsonl")
	if err := os.WriteFile(readOnlyPath, []byte(""), 0o600); err != nil {
		t.Fatalf("WriteFile(readOnly): %v", err)
	}
	writer = NewJSONLFileWriterWithOpener(readOnlyPath, 0o600, func(name string, flag int, perm os.FileMode) (*os.File, error) {
		return os.Open(name)
	})
	if err := writer.Write(context.Background(), map[string]any{"type": "write"}); err == nil {
		t.Fatal("Write(write failure) returned nil error")
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(after write failure) = %v", err)
	}
}

func TestTailFileStreamsAppendedContentUntilStopCondition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out bytes.Buffer
	done := make(chan error, 1)
	stop := false
	go func() {
		done <- TailFile(ctx, path, &out, TailOptions{
			PollInterval: 10 * time.Millisecond,
			StopWhen:     func() bool { return stop },
		})
	}()

	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(path, []byte("{\"type\":\"run.created\"}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(first): %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(append): %v", err)
	}
	if _, err := file.WriteString("{\"type\":\"run.updated\"}\n"); err != nil {
		t.Fatalf("WriteString(second): %v", err)
	}
	_ = file.Close()
	time.Sleep(20 * time.Millisecond)
	stop = true

	if err := <-done; err != nil {
		t.Fatalf("TailFile(): %v", err)
	}
	text := out.String()
	if !strings.Contains(text, `"type":"run.created"`) || !strings.Contains(text, `"type":"run.updated"`) {
		t.Fatalf("tail output = %q", text)
	}
}
