package attach

import (
	"context"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestPrompt(t *testing.T) {
	text := Prompt("codex", "session-1", nil)
	if !strings.Contains(text, "codex") || !strings.Contains(text, "session-1") {
		t.Fatalf("Prompt(nil thread) = %q", text)
	}

	thread := &appserver.Thread{
		CWD:     "/tmp/work",
		Name:    "my-thread",
		Preview: "did stuff",
	}
	text = Prompt("codex", "session-1", thread)
	for _, needle := range []string{"codex", "session-1", "/tmp/work", "my-thread", "did stuff"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("Prompt(thread) missing %q in %q", needle, text)
		}
	}
}

func TestResult(t *testing.T) {
	r := Result("run_1", "codex", nil)
	if r.TaskState != schema.TaskRetryable {
		t.Fatalf("TaskState = %q", r.TaskState)
	}
	if !strings.Contains(r.SummaryMD, "codex") {
		t.Fatalf("SummaryMD = %q", r.SummaryMD)
	}
	if !strings.Contains(r.NextAction, "run_1") {
		t.Fatalf("NextAction = %q", r.NextAction)
	}

	thread := &appserver.Thread{Name: "test-thread", CWD: "/work"}
	r = Result("run_2", "codex", thread)
	if !strings.Contains(r.SummaryMD, "test-thread") {
		t.Fatalf("SummaryMD(thread) = %q", r.SummaryMD)
	}
	if len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "/work") {
		t.Fatalf("Warnings = %v", r.Warnings)
	}
}

type mockClient struct {
	thread *appserver.Thread
	err    error
}

func (m *mockClient) ReadThread(_ context.Context, _ string) (*appserver.Thread, error) {
	return m.thread, m.err
}

func (m *mockClient) ListThreads(_ context.Context, _ appserver.ThreadListParams) ([]appserver.Thread, string, error) {
	return nil, "", nil
}

func (m *mockClient) Close() error { return nil }

func TestResolveSessionNonCodex(t *testing.T) {
	fallback := schema.WorkspaceInfo{WorkspaceRoot: "/fallback"}
	info, err := ResolveSession(context.Background(), schema.Config{}, "claude", "session-1", true, fallback, nil)
	if err != nil {
		t.Fatalf("ResolveSession(claude): %v", err)
	}
	if info.Workspace.WorkspaceRoot != "/fallback" {
		t.Fatalf("workspace = %+v, want fallback", info.Workspace)
	}
	if len(info.Warnings) == 0 || info.Warnings[0] != sessionLookupFallbackWarning("claude") {
		t.Fatalf("warnings = %v", info.Warnings)
	}
}

func TestResolveSessionNilFactory(t *testing.T) {
	fallback := schema.WorkspaceInfo{WorkspaceRoot: "/fallback"}
	info, err := ResolveSession(context.Background(), schema.Config{}, "codex", "session-1", true, fallback, nil)
	if err != nil {
		t.Fatalf("ResolveSession(nil factory): %v", err)
	}
	if info.Workspace.WorkspaceRoot != "/fallback" {
		t.Fatalf("workspace = %+v, want fallback", info.Workspace)
	}
	if len(info.Warnings) == 0 || info.Warnings[0] != sessionLookupFallbackWarning("codex") {
		t.Fatalf("warnings = %v", info.Warnings)
	}
}

func TestResolveSessionFactoryError(t *testing.T) {
	fallback := schema.WorkspaceInfo{WorkspaceRoot: "/fallback"}
	factoryErr := func(cfg schema.Config, name string) (appserver.Client, error) {
		return nil, context.DeadlineExceeded
	}
	info, err := ResolveSession(context.Background(), schema.Config{}, "codex", "session-1", true, fallback, factoryErr)
	if err != nil {
		t.Fatalf("ResolveSession(factory error): %v", err)
	}
	if len(info.Warnings) == 0 {
		t.Fatal("expected warning for factory error")
	}
}

func TestResolveSessionEmptyCWD(t *testing.T) {
	fallback := schema.WorkspaceInfo{WorkspaceRoot: "/fallback"}
	factory := func(schema.Config, string) (appserver.Client, error) {
		return &mockClient{thread: &appserver.Thread{Name: "test"}}, nil
	}
	info, err := ResolveSession(context.Background(), schema.Config{}, "codex", "session-1", true, fallback, factory)
	if err != nil {
		t.Fatalf("ResolveSession(empty cwd): %v", err)
	}
	if info.Thread == nil || info.Thread.Name != "test" {
		t.Fatalf("thread = %+v", info.Thread)
	}
	if info.Workspace.WorkspaceRoot != "/fallback" {
		t.Fatalf("workspace should be fallback when thread.CWD is empty")
	}
}
