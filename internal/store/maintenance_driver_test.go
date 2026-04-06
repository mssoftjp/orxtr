package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestStoreFailureBranches(t *testing.T) {
	t.Run("append normalized event marshal failure", func(t *testing.T) {
		s := openTestStore(t)
		run := &schema.RunRecord{
			RunID:         "run-store-marshal-failure",
			WorkspaceID:   "ws-store-marshal-failure",
			WorkspaceRoot: t.TempDir(),
			InvocationCWD: t.TempDir(),
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			EndedAt:       schema.NowRFC3339(time.Now()),
			PromptHash:    "marshal-failure",
		}
		if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		createTestRun(t, s, run, "")
		if err := s.AppendNormalizedEvent(run, schema.ProviderEvent{
			Type:    "runtime.state.changed",
			Payload: map[string]any{"bad": func() {}},
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("AppendNormalizedEvent(marshal) code = %q", errs.Code(err))
		}
	})

	t.Run("append normalized event filesystem failure", func(t *testing.T) {
		s := openTestStore(t)
		run := &schema.RunRecord{RunID: "run-event-open-fail", WorkspaceID: "ws-event-open-fail"}
		runDir := s.RunDir(run.WorkspaceID, run.RunID)
		if err := os.MkdirAll(filepath.Dir(runDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(parent): %v", err)
		}
		if err := os.WriteFile(runDir, []byte("not a dir"), 0o600); err != nil {
			t.Fatalf("WriteFile(runDir blocker): %v", err)
		}
		if err := s.AppendNormalizedEvent(run, schema.ProviderEvent{Type: "runtime.state.changed"}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("AppendNormalizedEvent(open fail) code = %q", errs.Code(err))
		}
	})

	t.Run("create prepared run event writer failure", func(t *testing.T) {
		now := time.Now().UTC()
		deps := testStoreDeps()
		deps.OpenEventWriter = func(string, os.FileMode) eventlog.Writer {
			return &fakeWriter{err: errors.New("event write failed")}
		}
		s, err := Open(t.TempDir(), deps)
		if err != nil {
			t.Fatalf("Open(): %v", err)
		}
		defer func() { _ = s.Close() }()

		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run-created-event-fail",
			WorkspaceID:   "ws-created-event-fail",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(now),
			UpdatedAt:     schema.NowRFC3339(now),
			PromptHash:    "created-event-fail",
		}
		if err := s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("CreatePreparedRun(run.created fail) code = %q", errs.Code(err))
		}
	})

	t.Run("gc read failure", func(t *testing.T) {
		deps := testStoreDeps()
		deps.ReadDir = func(string) ([]os.DirEntry, error) {
			return nil, errors.New("read dir failed")
		}
		s, err := Open(t.TempDir(), deps)
		if err != nil {
			t.Fatalf("Open(): %v", err)
		}
		defer func() { _ = s.Close() }()

		if err := s.GC(context.Background(), 1); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GC(read dir fail) code = %q", errs.Code(err))
		}
	})

	t.Run("resync removes missing run json directories", func(t *testing.T) {
		s := openTestStore(t)
		runDir := s.RunDir("ws-resync", "run-missing-json")
		if err := os.MkdirAll(runDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(run dir): %v", err)
		}
		if err := s.ResyncRuns(context.Background(), time.Now()); err != nil {
			t.Fatalf("ResyncRuns(): %v", err)
		}
		if _, err := os.Stat(runDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("run dir stat = %v, want not exist", err)
		}
	})

	t.Run("blocked run json write preserves early artifacts", func(t *testing.T) {
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		root := t.TempDir()
		run := &schema.RunRecord{
			RunID:         "run-blocked-run-json",
			WorkspaceID:   "ws-blocked-run-json",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeQueued,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     schema.NowRFC3339(time.Now()),
			UpdatedAt:     schema.NowRFC3339(time.Now()),
			PromptHash:    "blocked-run-json-hash",
		}
		var runJSONPath string
		deps := testStoreDeps()
		origWriteJSONAtomic := deps.WriteJSONAtomic
		deps.WriteJSONAtomic = func(path string, value any, perm os.FileMode) error {
			if runJSONPath != "" && path == runJSONPath {
				return errors.New("run json blocked")
			}
			return origWriteJSONAtomic(path, value, perm)
		}
		s, err := Open(root, deps)
		if err != nil {
			t.Fatalf("Open(): %v", err)
		}
		defer func() { _ = s.Close() }()
		runDir := s.RunDir(run.WorkspaceID, run.RunID)
		runJSONPath = rundir.RunJSONPath(runDir)

		err = s.CreatePreparedRun(context.Background(), run, schema.CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, &schema.GitSnapshot{Branch: "main", Head: "abcdef0"})
		if err == nil {
			t.Fatal("CreatePreparedRun(blocked run.json) error = nil")
		}

		for _, path := range []string{
			rundir.PromptCompiledPath(runDir),
			rundir.ContextJSONPath(runDir),
			rundir.PromptHashPath(runDir),
			rundir.SchemaJSONPath(runDir),
			rundir.GitBeforePath(runDir),
			rundir.RawEventsPath(runDir),
			rundir.StderrLogPath(runDir),
			rundir.EventsNormPath(runDir),
		} {
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("expected %s to exist before blocked run.json failure: %v", path, statErr)
			}
		}
	})
}
