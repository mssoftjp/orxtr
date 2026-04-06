package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type fakeLock struct {
	pid      int
	writeErr error
	closed   bool
}

func (l *fakeLock) WritePID(pid int) error {
	if l.writeErr != nil {
		return l.writeErr
	}
	l.pid = pid
	return nil
}

func (l *fakeLock) Close() error {
	l.closed = true
	return nil
}

type fakeWriter struct {
	writes []any
	err    error
	closed bool
}

func (w *fakeWriter) Write(_ context.Context, event any) error {
	if w.err != nil {
		return w.err
	}
	w.writes = append(w.writes, event)
	return nil
}

func (w *fakeWriter) Flush() error { return nil }

func (w *fakeWriter) Close() error {
	w.closed = true
	return nil
}

func testDeps(root string) Dependencies {
	return Dependencies{
		EnsureDir:       func(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) },
		FileExists:      func(path string) bool { _, err := os.Stat(path); return err == nil },
		WriteFileAtomic: writeFileAtomicTest,
		WriteJSONAtomic: writeJSONAtomicTest,
		ReadJSON:        readJSONTest,
		WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
			return writeJSONAtomicTest(path, snapshot, 0o600)
		},
		AcquireLock: func(string) (Lock, error) {
			return &fakeLock{}, nil
		},
		AcquireLockBlocking: func(string) (Lock, error) {
			return &fakeLock{}, nil
		},
		PID:                    func() int { return 1234 },
		Now:                    func() time.Time { return time.Unix(0, 0) },
		StructuredResultSchema: func() []byte { return []byte(`{"type":"object"}`) },
		OpenEventWriter: func(path string, perm os.FileMode) eventlog.Writer {
			return eventlog.NewJSONLFileWriter(path, perm)
		},
	}
}

func TestLayoutPathsAndPersistence(t *testing.T) {
	root := t.TempDir()
	layout := Layout{StateRoot: root, Deps: testDeps(root)}
	run := &schema.RunRecord{RunID: "run_1", WorkspaceID: "ws_1", PromptHash: "hash"}
	if got := layout.GlobalRulesRoot(); got != filepath.Join(root, "rules") {
		t.Fatalf("GlobalRulesRoot() = %q", got)
	}
	if got := layout.WorkspaceDir("ws_1"); got != filepath.Join(root, "state", "workspaces", "ws_1") {
		t.Fatalf("WorkspaceDir() = %q", got)
	}
	if got := layout.RunsDir("ws_1"); got != filepath.Join(root, "state", "workspaces", "ws_1", "runs") {
		t.Fatalf("RunsDir() = %q", got)
	}
	if got := layout.RunDir("ws_1", "run_1"); got != filepath.Join(root, "state", "workspaces", "ws_1", "runs", "run_1") {
		t.Fatalf("RunDir() = %q", got)
	}
	if got := layout.MissionRunsDir("ws_1"); got != filepath.Join(root, "state", "workspaces", "ws_1", "mission-runs") {
		t.Fatalf("MissionRunsDir() = %q", got)
	}
	if got := layout.MissionRunIndexDir("ws_1"); got != filepath.Join(root, "state", "workspaces", "ws_1", "mission-run-index") {
		t.Fatalf("MissionRunIndexDir() = %q", got)
	}
	if got := layout.MissionRunDir("ws_1", "mr_1"); got != filepath.Join(root, "state", "workspaces", "ws_1", "mission-runs", "mr_1") {
		t.Fatalf("MissionRunDir() = %q", got)
	}
	paths := layout.PathsForRun(run)
	if paths.ResultJSON == "" || !strings.Contains(paths.ResultJSON, "result.json") {
		t.Fatalf("PathsForRun() = %+v", paths)
	}
	if err := layout.WritePreparedRunFiles(run, schema.CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"ok":true}`),
		PromptHash:  "hash",
	}, &schema.GitSnapshot{Head: "abc"}); err != nil {
		t.Fatalf("WritePreparedRunFiles(): %v", err)
	}
	for _, path := range []string{
		filepath.Join(layout.RunDir("ws_1", "run_1"), "prompt.compiled.md"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "context.json"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "prompt.hash"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "schema.json"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "git.before.json"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "provider.stdout.jsonl"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "provider.stderr.log"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "events.norm.jsonl"),
		filepath.Join(layout.RunDir("ws_1", "run_1"), "run.json"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected file %s: %v", path, err)
		}
	}
	var restored schema.RunRecord
	if err := layout.ReadRunJSON("ws_1", "run_1", &restored); err != nil {
		t.Fatalf("ReadRunJSON(): %v", err)
	}
	if restored.RunID != run.RunID {
		t.Fatalf("restored = %+v", restored)
	}
	if err := layout.AppendNormalizedEvent(run, schema.ProviderEvent{Type: "run.created"}); err != nil {
		t.Fatalf("AppendNormalizedEvent(): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_1",
		WorkspaceID:   "ws_1",
		WorkspaceRoot: "/tmp/ws_1",
		MissionPath:   "/tmp/ws_1/mission.toml",
		MissionHash:   "hash",
		Status:        "running",
		CreatedAt:     "2026-03-18T00:00:00Z",
		UpdatedAt:     "2026-03-18T00:00:01Z",
	}
	if err := layout.WriteMissionRunJSON(missionRun); err != nil {
		t.Fatalf("WriteMissionRunJSON(): %v", err)
	}
	var restoredMissionRun schema.MissionRun
	if err := layout.ReadMissionRunJSON("ws_1", "mr_1", &restoredMissionRun); err != nil {
		t.Fatalf("ReadMissionRunJSON(): %v", err)
	}
	if restoredMissionRun.MissionRunID != missionRun.MissionRunID {
		t.Fatalf("restored mission run = %+v", restoredMissionRun)
	}
	data, err := os.ReadFile(filepath.Join(layout.RunDir("ws_1", "run_1"), "events.norm.jsonl"))
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	if !strings.Contains(string(data), `"type":"run.created"`) {
		t.Fatalf("events = %q", string(data))
	}
}

func TestLayoutLocksAndCustomWriter(t *testing.T) {
	root := t.TempDir()
	lock := &fakeLock{}
	runLock := &fakeLock{}
	writer := &fakeWriter{}
	layout := Layout{
		StateRoot: root,
		Deps: Dependencies{
			AcquireLock:         func(string) (Lock, error) { return lock, nil },
			AcquireLockBlocking: func(string) (Lock, error) { return runLock, nil },
			PID:                 func() int { return 77 },
			OpenEventWriter: func(string, os.FileMode) eventlog.Writer {
				return writer
			},
		},
	}
	gotLock, err := layout.WorkspaceLock("ws")
	if err != nil {
		t.Fatalf("WorkspaceLock(): %v", err)
	}
	if gotLock == nil || lock.pid != 77 {
		t.Fatalf("WorkspaceLock() lock = %#v, pid = %d", gotLock, lock.pid)
	}
	if err := gotLock.Close(); err != nil {
		t.Fatalf("lock.Close(): %v", err)
	}
	if err := layout.WithRunLock("ws", "run", func() error { return nil }); err != nil {
		t.Fatalf("WithRunLock(): %v", err)
	}
	if !runLock.closed {
		t.Fatal("WithRunLock() did not close lock")
	}
	missionRunLock := &fakeLock{}
	layout.Deps.AcquireLockBlocking = func(path string) (Lock, error) {
		if strings.HasSuffix(path, filepath.Join("mission-runs", "mr_1", "lock")) {
			return missionRunLock, nil
		}
		return runLock, nil
	}
	if err := layout.WithMissionRunLock("ws", "mr_1", func() error { return nil }); err != nil {
		t.Fatalf("WithMissionRunLock(): %v", err)
	}
	if !missionRunLock.closed {
		t.Fatal("WithMissionRunLock() did not close lock")
	}
	run := &schema.RunRecord{WorkspaceID: "ws", RunID: "run"}
	if err := layout.AppendNormalizedEvent(run, schema.ProviderEvent{Type: "provider.turn.started"}); err != nil {
		t.Fatalf("AppendNormalizedEvent(custom): %v", err)
	}
	if !writer.closed || len(writer.writes) != 1 {
		t.Fatalf("writer = %#v", writer)
	}
}

func TestLayoutErrorPaths(t *testing.T) {
	root := t.TempDir()
	run := &schema.RunRecord{RunID: "run", WorkspaceID: "ws"}
	sentinel := errors.New("boom")

	layout := Layout{StateRoot: root, Deps: Dependencies{
		AcquireLock: func(string) (Lock, error) { return nil, sentinel },
	}}
	if _, err := layout.WorkspaceLock("ws"); !errors.Is(err, sentinel) {
		t.Fatalf("WorkspaceLock(acquire) = %v", err)
	}

	lock := &fakeLock{writeErr: sentinel}
	layout = Layout{StateRoot: root, Deps: Dependencies{
		AcquireLock: func(string) (Lock, error) { return lock, nil },
		PID:         func() int { return 1 },
	}}
	if _, err := layout.WorkspaceLock("ws"); !errors.Is(err, sentinel) || !lock.closed {
		t.Fatalf("WorkspaceLock(write pid) = %v, closed=%v", err, lock.closed)
	}

	layout = Layout{StateRoot: root, Deps: Dependencies{
		AcquireLockBlocking: func(string) (Lock, error) { return nil, sentinel },
	}}
	if err := layout.WithRunLock("ws", "run", func() error { return nil }); !errors.Is(err, sentinel) {
		t.Fatalf("WithRunLock(acquire) = %v", err)
	}

	runLock := &fakeLock{}
	layout = Layout{StateRoot: root, Deps: Dependencies{
		AcquireLockBlocking: func(string) (Lock, error) { return runLock, nil },
	}}
	if err := layout.WithRunLock("ws", "run", func() error { return sentinel }); !errors.Is(err, sentinel) || !runLock.closed {
		t.Fatalf("WithRunLock(fn) = %v, closed=%v", err, runLock.closed)
	}
	missionRunLock := &fakeLock{}
	layout = Layout{StateRoot: root, Deps: Dependencies{
		AcquireLockBlocking: func(string) (Lock, error) { return missionRunLock, nil },
	}}
	if err := layout.WithMissionRunLock("ws", "mr", func() error { return sentinel }); !errors.Is(err, sentinel) || !missionRunLock.closed {
		t.Fatalf("WithMissionRunLock(fn) = %v, closed=%v", err, missionRunLock.closed)
	}

	layout = Layout{StateRoot: root, Deps: Dependencies{
		EnsureDir:       func(string, os.FileMode) error { return sentinel },
		WriteFileAtomic: writeFileAtomicTest,
		WriteJSONAtomic: writeJSONAtomicTest,
		WriteGitSnapshot: func(string, *schema.GitSnapshot) error {
			return nil
		},
		StructuredResultSchema: func() []byte { return []byte("{}") },
	}}
	if err := layout.WritePreparedRunFiles(run, schema.CompileResult{}, nil); !errors.Is(err, sentinel) {
		t.Fatalf("WritePreparedRunFiles(ensure dir) = %v", err)
	}

	layout = Layout{StateRoot: root, Deps: Dependencies{
		EnsureDir:       func(string, os.FileMode) error { return nil },
		WriteFileAtomic: func(string, []byte, os.FileMode) error { return sentinel },
		WriteJSONAtomic: writeJSONAtomicTest,
		WriteGitSnapshot: func(string, *schema.GitSnapshot) error {
			return nil
		},
		StructuredResultSchema: func() []byte { return []byte("{}") },
	}}
	if err := layout.WritePreparedRunFiles(run, schema.CompileResult{}, nil); !errors.Is(err, sentinel) {
		t.Fatalf("WritePreparedRunFiles(write file) = %v", err)
	}

	for _, failAt := range []int{2, 3, 4} {
		writeCount := 0
		layout = Layout{StateRoot: root, Deps: Dependencies{
			EnsureDir: func(string, os.FileMode) error { return nil },
			WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error {
				writeCount++
				if writeCount == failAt {
					return sentinel
				}
				return writeFileAtomicTest(path, data, perm)
			},
			WriteJSONAtomic: writeJSONAtomicTest,
			WriteGitSnapshot: func(string, *schema.GitSnapshot) error {
				return nil
			},
			StructuredResultSchema: func() []byte { return []byte("{}") },
		}}
		if err := layout.WritePreparedRunFiles(run, schema.CompileResult{}, nil); !errors.Is(err, sentinel) {
			t.Fatalf("WritePreparedRunFiles(write file %d) = %v", failAt, err)
		}
	}

	layout = Layout{StateRoot: root, Deps: Dependencies{
		EnsureDir:       func(string, os.FileMode) error { return nil },
		WriteFileAtomic: writeFileAtomicTest,
		WriteJSONAtomic: writeJSONAtomicTest,
		WriteGitSnapshot: func(string, *schema.GitSnapshot) error {
			return sentinel
		},
		StructuredResultSchema: func() []byte { return []byte("{}") },
	}}
	if err := layout.WritePreparedRunFiles(run, schema.CompileResult{}, nil); !errors.Is(err, sentinel) {
		t.Fatalf("WritePreparedRunFiles(write git) = %v", err)
	}

	layout = Layout{StateRoot: root, Deps: Dependencies{
		EnsureDir:       func(string, os.FileMode) error { return nil },
		WriteFileAtomic: writeFileAtomicTest,
		WriteJSONAtomic: func(string, any, os.FileMode) error { return sentinel },
		WriteGitSnapshot: func(string, *schema.GitSnapshot) error {
			return nil
		},
	}}
	if err := layout.WritePreparedRunFiles(run, schema.CompileResult{}, nil); !errors.Is(err, sentinel) {
		t.Fatalf("WritePreparedRunFiles(write run json) = %v", err)
	}

	writeCount := 0
	layout = Layout{StateRoot: root, Deps: Dependencies{
		EnsureDir: func(string, os.FileMode) error { return nil },
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error {
			writeCount++
			if writeCount >= 5 {
				return sentinel
			}
			return writeFileAtomicTest(path, data, perm)
		},
		WriteJSONAtomic: writeJSONAtomicTest,
		WriteGitSnapshot: func(string, *schema.GitSnapshot) error {
			return nil
		},
	}}
	if err := layout.WritePreparedRunFiles(run, schema.CompileResult{}, nil); !errors.Is(err, sentinel) {
		t.Fatalf("WritePreparedRunFiles(loop write) = %v", err)
	}

	layout = Layout{StateRoot: root, Deps: Dependencies{
		WriteJSONAtomic: func(string, any, os.FileMode) error { return sentinel },
	}}
	if err := layout.WriteRunJSON(run); !errors.Is(err, sentinel) {
		t.Fatalf("WriteRunJSON() = %v", err)
	}

	layout = Layout{StateRoot: root, Deps: Dependencies{
		ReadJSON: func(string, any) error { return sentinel },
	}}
	if err := layout.ReadRunJSON("ws", "run", &schema.RunRecord{}); !errors.Is(err, sentinel) {
		t.Fatalf("ReadRunJSON() = %v", err)
	}
	layout = Layout{StateRoot: root, Deps: Dependencies{
		WriteJSONAtomic: func(string, any, os.FileMode) error { return sentinel },
		ReadJSON:        func(string, any) error { return sentinel },
	}}
	if err := layout.WriteMissionRunJSON(&schema.MissionRun{WorkspaceID: "ws", MissionRunID: "mr"}); !errors.Is(err, sentinel) {
		t.Fatalf("WriteMissionRunJSON() = %v", err)
	}
	if err := layout.ReadMissionRunJSON("ws", "mr", &schema.MissionRun{}); !errors.Is(err, sentinel) {
		t.Fatalf("ReadMissionRunJSON() = %v", err)
	}

	writer := &fakeWriter{err: sentinel}
	layout = Layout{StateRoot: root, Deps: Dependencies{
		OpenEventWriter: func(string, os.FileMode) eventlog.Writer { return writer },
	}}
	if err := layout.AppendNormalizedEvent(run, schema.ProviderEvent{}); !errors.Is(err, sentinel) || !writer.closed {
		t.Fatalf("AppendNormalizedEvent() = %v, closed=%v", err, writer.closed)
	}
}

func TestLayoutDefaultBranches(t *testing.T) {
	root := t.TempDir()
	lock := &fakeLock{}
	layout := Layout{
		StateRoot: root,
		Deps: Dependencies{
			EnsureDir:       func(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) },
			WriteFileAtomic: writeFileAtomicTest,
			WriteJSONAtomic: writeJSONAtomicTest,
			ReadJSON:        readJSONTest,
			WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
				return writeJSONAtomicTest(path, snapshot, 0o600)
			},
			AcquireLock: func(string) (Lock, error) { return lock, nil },
		},
	}
	if _, err := layout.WorkspaceLock("ws_default"); err != nil {
		t.Fatalf("WorkspaceLock(default pid): %v", err)
	}
	if lock.pid == 0 {
		t.Fatal("WorkspaceLock(default pid) did not write pid")
	}
	run := &schema.RunRecord{RunID: "run_default", WorkspaceID: "ws_default"}
	if err := layout.WritePreparedRunFiles(run, schema.CompileResult{}, nil); err != nil {
		t.Fatalf("WritePreparedRunFiles(default schema): %v", err)
	}
	schemaData, err := os.ReadFile(filepath.Join(layout.RunDir(run.WorkspaceID, run.RunID), "schema.json"))
	if err != nil {
		t.Fatalf("ReadFile(schema.json): %v", err)
	}
	if !strings.Contains(string(schemaData), `"type": "object"`) {
		t.Fatalf("schema.json = %q", string(schemaData))
	}
	if err := layout.AppendNormalizedEvent(run, schema.ProviderEvent{Type: "provider.turn.completed"}); err != nil {
		t.Fatalf("AppendNormalizedEvent(default writer): %v", err)
	}
}

func writeFileAtomicTest(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}

func writeJSONAtomicTest(path string, value any, perm os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomicTest(path, data, perm)
}

func readJSONTest(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
