package appserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
)

type failingWriteCloser struct{}

func (failingWriteCloser) Write([]byte) (int, error) { return 0, errors.New("write failed") }
func (failingWriteCloser) Close() error              { return nil }

type scannerErrReader struct{}

func (scannerErrReader) Read([]byte) (int, error) { return 0, errors.New("scan failed") }

type nopWriteCloser struct{ io.Writer }

func (n nopWriteCloser) Close() error { return nil }

func requirePython3(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required for fake appserver tests")
	}
}

func writeExecutableScript(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	return path
}

func writeFakeCodexScript(t *testing.T, dir string) string {
	t.Helper()
	requirePython3(t)
	return writeExecutableScript(t, dir, "codex", `#!/usr/bin/env python3
import json
import os
import sys

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def run_app_server():
    while True:
        line = sys.stdin.readline()
        if not line:
            return 0
        request = json.loads(line)
        method = request.get("method")
        if method == "initialized":
            continue
        if method == "initialize":
            if os.environ.get("FAKE_APPSERVER_BAD_INIT") == "1":
                sys.stdout.write("{bad json}\n")
                sys.stdout.flush()
                return 0
            emit({"id": request.get("id"), "result": {"userAgent": "fake-codex"}})
            continue
        if method == "thread/read":
            thread_id = request.get("params", {}).get("threadId")
            if thread_id == "missing":
                emit({"id": request.get("id"), "error": {"code": -32004, "message": "thread not found"}})
                continue
            emit({"id": request.get("id"), "result": {"thread": {
                "id": thread_id,
                "cwd": "/tmp/workspace",
                "name": "Demo thread",
                "preview": "Preview text",
                "path": "/tmp/workspace",
                "modelProvider": "codex",
                "createdAt": 10,
                "updatedAt": 20,
                "status": {"type": "active"}
            }}})
            continue
        if method == "thread/list":
            emit({"id": request.get("id"), "result": {"data": [{
                "id": "thread-1",
                "cwd": "/tmp/workspace",
                "name": "Listed thread",
                "preview": "Listed preview",
                "path": "/tmp/workspace",
                "modelProvider": "codex",
                "createdAt": 11,
                "updatedAt": 21,
                "status": {"type": "completed"}
            }], "nextCursor": "cursor-2"}})
            continue

if len(sys.argv) > 1 and sys.argv[1] == "app-server":
    sys.exit(run_app_server())
sys.exit(1)
`)
}

func TestCodexClientLifecycleAndFactory(t *testing.T) {
	tmp := t.TempDir()
	cfg := Config{}
	cfg.Providers.Codex.Command = writeFakeCodexScript(t, tmp)

	client, err := NewCodexClient(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("NewCodexClient(): %v", err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("client.Close(): %v", err)
		}
	})

	thread, err := client.ReadThread(context.Background(), "thread-123")
	if err != nil {
		t.Fatalf("ReadThread(): %v", err)
	}
	if thread.ID != "thread-123" || thread.Name != "Demo thread" || thread.StatusType != "active" {
		t.Fatalf("thread = %+v", thread)
	}

	threads, nextCursor, err := client.ListThreads(context.Background(), ThreadListParams{
		Limit:      1,
		CWD:        "/tmp/workspace",
		SearchTerm: "demo",
		Cursor:     "cursor-1",
	})
	if err != nil {
		t.Fatalf("ListThreads(): %v", err)
	}
	if len(threads) != 1 || threads[0].ID != "thread-1" || nextCursor != "cursor-2" {
		t.Fatalf("threads = %+v, nextCursor = %q", threads, nextCursor)
	}

	if err := client.Request("thread/list", map[string]any{"limit": 1}, nil); err != nil {
		t.Fatalf("Request(nil out): %v", err)
	}
	if err := client.Notify("initialized", nil); err != nil {
		t.Fatalf("Notify(): %v", err)
	}
	if !ContainsFold("Unknown Thread", "thread") {
		t.Fatal("ContainsFold() = false, want true")
	}

	if err := client.Close(); err != nil {
		t.Fatalf("Close(first): %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close(second): %v", err)
	}
	var nilClient *CodexClient
	if err := nilClient.Close(); err != nil {
		t.Fatalf("Close(nil) = %v, want nil", err)
	}
}

func TestCodexClientErrorBranches(t *testing.T) {
	tmp := t.TempDir()
	cfg := Config{}
	cfg.Providers.Codex.Command = writeFakeCodexScript(t, tmp)

	client, err := NewCodexClient(context.Background(), cfg, exec.CommandContext)
	if err != nil {
		t.Fatalf("NewCodexClient(): %v", err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("client.Close(): %v", err)
		}
	})

	if _, err := client.ReadThread(context.Background(), "missing"); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("ReadThread(missing) code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.RequestWithContext(canceledCtx, "thread/list", map[string]any{}, nil); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("RequestWithContext(canceled) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}

	t.Setenv("FAKE_APPSERVER_BAD_INIT", "1")
	if _, err := NewCodexClient(context.Background(), cfg, exec.CommandContext); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("NewCodexClient(bad init) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}

	client = &CodexClient{
		Stdin:   failingWriteCloser{},
		Scanner: bufio.NewScanner(bytes.NewReader(nil)),
	}
	if _, _, err := client.ListThreads(context.Background(), ThreadListParams{Limit: 1}); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("ListThreads(write) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}
	if err := client.RequestWithContext(context.Background(), "thread/list", map[string]any{}, nil); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("RequestWithContext(write) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}
	if err := client.Notify("initialized", nil); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("Notify(write) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}

	client = &CodexClient{
		Stdin:   nopWriteCloser{Writer: bytes.NewBuffer(nil)},
		Scanner: bufio.NewScanner(scannerErrReader{}),
	}
	if err := client.RequestWithContext(context.Background(), "thread/list", map[string]any{}, nil); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("RequestWithContext(scanner) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}

	lines := strings.Join([]string{
		`{"method":"notifications/progress"}`,
		`{"id":"999","result":{}}`,
		`{"id":"1","result":{"thread":{"id":"thread-1","cwd":"/tmp/workspace","name":"demo","preview":"preview","modelProvider":"codex","createdAt":1,"updatedAt":2,"status":{"type":"active"}}}}`,
	}, "\n") + "\n"
	client = &CodexClient{
		Stdin:   nopWriteCloser{Writer: bytes.NewBuffer(nil)},
		Scanner: bufio.NewScanner(strings.NewReader(lines)),
	}
	var response ThreadReadResponse
	if err := client.RequestWithContext(context.Background(), "thread/read", map[string]any{"threadId": "thread-1"}, &response); err != nil {
		t.Fatalf("RequestWithContext(success): %v", err)
	}
	if response.Thread.ID != "thread-1" {
		t.Fatalf("response.Thread.ID = %q, want thread-1", response.Thread.ID)
	}

	client = &CodexClient{
		Stdin:   nopWriteCloser{Writer: bytes.NewBuffer(nil)},
		Scanner: bufio.NewScanner(strings.NewReader("")),
	}
	if err := client.RequestWithContext(context.Background(), "thread/list", map[string]any{}, nil); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("RequestWithContext(closed) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}

	client = &CodexClient{
		Stdin:   nopWriteCloser{Writer: bytes.NewBuffer(nil)},
		Scanner: bufio.NewScanner(strings.NewReader("not-json\n")),
	}
	if err := client.RequestWithContext(context.Background(), "thread/list", map[string]any{}, nil); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("RequestWithContext(parse) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}

	client = &CodexClient{
		Stdin:   nopWriteCloser{Writer: bytes.NewBuffer(nil)},
		Scanner: bufio.NewScanner(strings.NewReader(`{"id":"1","result":"oops"}` + "\n")),
	}
	if err := client.RequestWithContext(context.Background(), "thread/list", map[string]any{}, &ThreadListResponse{}); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("RequestWithContext(result parse) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}

	client = &CodexClient{
		Stdin:   nopWriteCloser{Writer: bytes.NewBuffer(nil)},
		Scanner: bufio.NewScanner(strings.NewReader(`{"id":"1","error":{"message":"permission denied"}}` + "\n")),
	}
	if err := client.RequestWithContext(context.Background(), "thread/read", map[string]any{}, nil); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("RequestWithContext(generic error) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
	}
}

func TestNewCodexClientPipeFailures(t *testing.T) {
	cfg := Config{}

	t.Run("stdin pipe failure", func(t *testing.T) {
		commandContext := func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdin = strings.NewReader("")
			return cmd
		}
		if _, err := NewCodexClient(context.Background(), cfg, commandContext); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("NewCodexClient(stdin) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("stdout pipe failure", func(t *testing.T) {
		commandContext := func(ctx context.Context, name string, args ...string) *exec.Cmd {
			cmd := exec.Command("sh", "-c", "exit 0")
			cmd.Stdout = io.Discard
			return cmd
		}
		if _, err := NewCodexClient(context.Background(), cfg, commandContext); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("NewCodexClient(stdout) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("start failure", func(t *testing.T) {
		commandContext := func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.Command(filepath.Join(t.TempDir(), "missing-binary"))
		}
		if _, err := NewCodexClient(context.Background(), cfg, commandContext); errs.Code(err) != errs.CodeProviderUnsupported {
			t.Fatalf("NewCodexClient(start) code = %q, want %q", errs.Code(err), errs.CodeProviderUnsupported)
		}
	})
}
