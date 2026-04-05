package hook

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRecordShellPreexecAndPrecmd(t *testing.T) {
	stateRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		WorkspaceID:   "ws_record",
	}
	workspaceDir := filepath.Join(stateRoot, "state", "workspaces", workspace.WorkspaceID)
	manager := New(Dependencies{
		ResolveWorkspace: func(cwd string, allowOutsideGit bool) (schema.WorkspaceInfo, error) {
			return workspace, nil
		},
		EnsureWorkspaceRuntimeDirs: func(workspaceID string) (string, string, error) {
			runsDir := rundir.WorkspaceRunsDir(workspaceDir)
			if err := os.MkdirAll(runsDir, 0o700); err != nil {
				return "", "", err
			}
			return workspaceDir, runsDir, nil
		},
		WriteJSONAtomic: fsutil.WriteJSONAtomic,
		FileExists:      fsutil.FileExists,
		ReadJSON:        fsutil.ReadJSON,
		OsRemove:        os.Remove,
	})

	if err := manager.RecordShellPreexec(workspace.WorkspaceRoot, "go test ./...", "2026-03-19T00:00:00Z", 42, "/dev/ttys001"); err != nil {
		t.Fatalf("RecordShellPreexec(): %v", err)
	}
	pendingPath := rundir.WorkspacePendingShellPath(workspaceDir)
	if !fsutil.FileExists(pendingPath) {
		t.Fatal("pending shell snapshot was not written")
	}

	if err := manager.RecordShellPrecmd(workspace.WorkspaceRoot, "", "", "2026-03-19T00:00:05Z", 1, 0, ""); err != nil {
		t.Fatalf("RecordShellPrecmd(): %v", err)
	}
	if fsutil.FileExists(pendingPath) {
		t.Fatal("pending shell snapshot was not removed")
	}
	var snapshot schema.ShellSnapshot
	if err := fsutil.ReadJSON(rundir.WorkspaceShellPath(workspaceDir), &snapshot); err != nil {
		t.Fatalf("ReadJSON(shell): %v", err)
	}
	if snapshot.Command != "go test ./..." || snapshot.StartedAt != "2026-03-19T00:00:00Z" || snapshot.ShellPID != 42 || snapshot.TTY != "/dev/ttys001" {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}

func TestRecordShellBranches(t *testing.T) {
	t.Run("preexec resolve workspace error", func(t *testing.T) {
		manager := New(Dependencies{
			ResolveWorkspace: func(string, bool) (schema.WorkspaceInfo, error) {
				return schema.WorkspaceInfo{}, errors.New("resolve failed")
			},
		})
		if err := manager.RecordShellPreexec("/tmp", "pwd", "2026-03-19T00:00:00Z", 1, "/dev/null"); err == nil {
			t.Fatal("RecordShellPreexec() error = nil, want failure")
		}
	})

	t.Run("precmd ignores unreadable pending snapshot and uses explicit fields", func(t *testing.T) {
		stateRoot := t.TempDir()
		workspace := schema.WorkspaceInfo{
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			WorkspaceID:   "ws_precmd",
		}
		workspaceDir := filepath.Join(stateRoot, "state", "workspaces", workspace.WorkspaceID)
		manager := New(Dependencies{
			ResolveWorkspace: func(string, bool) (schema.WorkspaceInfo, error) {
				return workspace, nil
			},
			EnsureWorkspaceRuntimeDirs: func(workspaceID string) (string, string, error) {
				runsDir := rundir.WorkspaceRunsDir(workspaceDir)
				if err := os.MkdirAll(runsDir, 0o700); err != nil {
					return "", "", err
				}
				return workspaceDir, runsDir, nil
			},
			WriteJSONAtomic: fsutil.WriteJSONAtomic,
			FileExists:      func(string) bool { return true },
			ReadJSON: func(string, any) error {
				return errors.New("bad pending json")
			},
		})

		if err := manager.RecordShellPrecmd(workspace.WorkspaceRoot, "pwd", "2026-03-19T00:00:00Z", "2026-03-19T00:00:01Z", 0, 99, "/dev/ttys123"); err != nil {
			t.Fatalf("RecordShellPrecmd(): %v", err)
		}
		var snapshot schema.ShellSnapshot
		if err := fsutil.ReadJSON(rundir.WorkspaceShellPath(workspaceDir), &snapshot); err != nil {
			t.Fatalf("ReadJSON(shell): %v", err)
		}
		if snapshot.Command != "pwd" || snapshot.ShellPID != 99 || snapshot.TTY != "/dev/ttys123" {
			t.Fatalf("snapshot = %#v", snapshot)
		}
	})
}
