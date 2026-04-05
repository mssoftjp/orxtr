package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestStoreMaintenanceDependencyFallbacks(t *testing.T) {
	s := openTestStore(t)

	dir := filepath.Join(t.TempDir(), "dir")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll(dir): %v", err)
	}
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(file): %v", err)
	}

	origNow := s.deps.Now
	origReadDir := s.deps.ReadDir
	origRemoveAll := s.deps.RemoveAll
	s.deps.Now = nil
	s.deps.ReadDir = nil
	s.deps.RemoveAll = nil
	defer func() {
		s.deps.Now = origNow
		s.deps.ReadDir = origReadDir
		s.deps.RemoveAll = origRemoveAll
	}()

	before := time.Now().Add(-time.Second)
	gotNow := s.now()
	after := time.Now().Add(time.Second)
	if gotNow.Before(before) || gotNow.After(after) {
		t.Fatalf("now() = %v, want current time window", gotNow)
	}

	entries, err := s.readDir(dir)
	if err != nil {
		t.Fatalf("readDir(fallback): %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "file.txt" {
		t.Fatalf("readDir(fallback) = %v", entries)
	}

	removeDir := filepath.Join(t.TempDir(), "remove-me")
	if err := os.MkdirAll(filepath.Join(removeDir, "child"), 0o700); err != nil {
		t.Fatalf("MkdirAll(removeDir): %v", err)
	}
	if err := s.removeAll(removeDir); err != nil {
		t.Fatalf("removeAll(fallback): %v", err)
	}
	if _, err := os.Stat(removeDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removeAll(fallback) stat err = %v, want not exist", err)
	}
}

func TestStoreResyncRunsReadDirErrors(t *testing.T) {
	t.Run("workspace root read error", func(t *testing.T) {
		s := openTestStore(t)
		s.deps.ReadDir = func(path string) ([]os.DirEntry, error) {
			return nil, errors.New("read workspace root failed")
		}
		err := s.ResyncRuns(context.Background(), time.Now())
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(workspace root read fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("run dir read error", func(t *testing.T) {
		s := openTestStore(t)
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspaceRoot): %v", err)
		}
		run := &schema.RunRecord{
			RunID:         "run_resync_readdir_fail",
			WorkspaceID:   "ws_resync_readdir_fail",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      "codex",
			Mode:          "inspect",
			RuleSet:       "base",
			RuntimeState:  "queued",
			TaskState:     "in_progress",
			CreatedAt:     time.Now().UTC().Format(time.RFC3339),
			UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
			PromptHash:    "resync-read-dir-hash",
		}
		createTestRun(t, s, run, "")

		workspacesRoot := filepath.Join(s.stateRoot, "state", "workspaces")
		runsDir := filepath.Join(workspacesRoot, run.WorkspaceID, "runs")
		s.deps.ReadDir = func(path string) ([]os.DirEntry, error) {
			switch path {
			case workspacesRoot:
				return os.ReadDir(path)
			case runsDir:
				return nil, errors.New("read runs failed")
			default:
				return os.ReadDir(path)
			}
		}

		err := s.ResyncRuns(context.Background(), time.Now())
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResyncRuns(run dir read fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})
}
