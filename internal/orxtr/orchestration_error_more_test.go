package orxtr

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func boolPtr(value bool) *bool { return &value }

func TestOrchestrationErrorMoreBranches(t *testing.T) {
	t.Run("run init and attach hit config and ignore failures", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".gitignore"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.gitignore dir): %v", err)
		}

		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
		}

		app := NewApp(io.Discard, io.Discard)
		if code := app.runInit(context.Background(), nil); code != 1 {
			t.Fatalf("runInit(ignore failure) code = %d, want 1", code)
		}

		if err := os.RemoveAll(filepath.Join(workspaceRoot, ".gitignore")); err != nil {
			t.Fatalf("RemoveAll(.gitignore dir): %v", err)
		}
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}
	})

	t.Run("ensure workspace runtime dirs state failure", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		stateRoot, err := StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(): %v", err)
		}
		if err := os.MkdirAll(stateRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(stateRoot): %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateRoot, "state"), []byte("blocked"), 0o600); err != nil {
			t.Fatalf("WriteFile(state blocker): %v", err)
		}
		if _, _, err := contextCollector().EnsureWorkspaceRuntimeDirs("ws_blocked"); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(blocked) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}
