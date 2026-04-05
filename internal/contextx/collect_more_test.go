package contextx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestCollectAndShellErrorBranches(t *testing.T) {
	t.Run("collect shell snapshot error", func(t *testing.T) {
		collector := New(Dependencies{
			FileExists: func(string) bool { return false },
			RealPath:   func(path string) (string, error) { return path, nil },
			StateRoot:  func() (string, error) { return "", errors.New("state failed") },
		})
		_, _, _, err := collector.Collect(schema.Config{
			Context: schema.ContextConfig{IncludeShell: true},
		}, schema.WorkspaceInfo{
			WorkspaceRoot: "/tmp/ws",
			InvocationCWD: "/tmp/ws",
			WorkspaceID:   "ws_collect_fail",
		}, schema.ProviderCodex, schema.ModeInspect, "full")
		if err == nil {
			t.Fatal("Collect(shell state root fail) error = nil, want failure")
		}
	})

	t.Run("load shell snapshot state root error", func(t *testing.T) {
		collector := New(Dependencies{
			StateRoot: func() (string, error) { return "", errors.New("state failed") },
		})
		if _, err := collector.LoadShellSnapshot("ws_missing"); err == nil {
			t.Fatal("LoadShellSnapshot(state root fail) error = nil, want failure")
		}
	})

	t.Run("ensure runtime dirs state root error", func(t *testing.T) {
		collector := New(Dependencies{
			StateRoot: func() (string, error) { return "", errors.New("state failed") },
		})
		if _, _, err := collector.EnsureWorkspaceRuntimeDirs("ws_missing"); err == nil {
			t.Fatal("EnsureWorkspaceRuntimeDirs(state root fail) error = nil, want failure")
		}
	})

	t.Run("load shell snapshot success", func(t *testing.T) {
		stateRoot := filepath.Join(t.TempDir(), "state")
		collector := New(Dependencies{
			StateRoot: func() (string, error) { return stateRoot, nil },
			FileExists: func(path string) bool {
				_, err := os.Stat(path)
				return err == nil
			},
			ReadJSON: fsutil.ReadJSON,
		})
		workspaceDir := filepath.Join(stateRoot, "state", "workspaces", "ws_shell")
		if err := os.MkdirAll(filepath.Dir(rundir.WorkspaceShellPath(workspaceDir)), 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		if err := fsutil.WriteJSONAtomic(rundir.WorkspaceShellPath(workspaceDir), schema.ShellSnapshot{Command: "pwd"}, 0o600); err != nil {
			t.Fatalf("WriteJSONAtomic(): %v", err)
		}
		shell, err := collector.LoadShellSnapshot("ws_shell")
		if err != nil {
			t.Fatalf("LoadShellSnapshot(): %v", err)
		}
		if shell == nil || shell.Command != "pwd" {
			t.Fatalf("shell = %#v", shell)
		}
	})
}
