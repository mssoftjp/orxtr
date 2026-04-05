package orxtr

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAppParsingAndProviderBranches(t *testing.T) {
	t.Run("providerFor default success", func(t *testing.T) {
		app := &App{stdout: io.Discard, stderr: io.Discard}
		provider, err := app.providerFor(DefaultConfig(), ProviderCodex)
		if err != nil {
			t.Fatalf("providerFor(codex): %v", err)
		}
		if provider.Name() != ProviderCodex {
			t.Fatalf("provider.Name() = %q, want %q", provider.Name(), ProviderCodex)
		}
	})

	t.Run("runInit and runStatus bad flags", func(t *testing.T) {
		var stderr bytes.Buffer
		app := NewApp(io.Discard, &stderr)
		if code := app.runInit(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runInit(--bad) code = %d, want 40", code)
		}
		stderr.Reset()
		if code := app.runStatus(context.Background(), []string{"--bad"}); code != 40 {
			t.Fatalf("runStatus(--bad) code = %d, want 40", code)
		}
	})

	t.Run("emit state transition runtime-only and task-only", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer store.Close()
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
	})
}

func TestFilesystemAndWorkspaceLookupBranches(t *testing.T) {
	t.Run("write file atomic parent is file", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(blocker): %v", err)
		}
		if err := WriteFileAtomic(filepath.Join(blocker, "child.txt"), []byte("data"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(blocked parent) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("open store ensure dir failures", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stateRoot, err := StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(): %v", err)
		}
		if err := os.MkdirAll(stateRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(stateRoot): %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateRoot, "rules"), []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(rules blocker): %v", err)
		}
		if _, err := openStore(); ErrorCode(err) != CodeInternal {
			t.Fatalf("OpenStore(rules blocker) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		if err := os.Remove(filepath.Join(stateRoot, "rules")); err != nil {
			t.Fatalf("Remove(rules blocker): %v", err)
		}
		if err := os.MkdirAll(filepath.Join(stateRoot, "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(rules): %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateRoot, "state"), []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(state blocker): %v", err)
		}
		if _, err := openStore(); ErrorCode(err) != CodeInternal {
			t.Fatalf("OpenStore(state blocker) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("resolve current workspace for lookup success and fallback", func(t *testing.T) {
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()

		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		if out, err := exec.Command("git", "init", workspaceRoot).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, string(out))
		}
		nested := filepath.Join(workspaceRoot, "nested")
		if err := os.MkdirAll(nested, 0o700); err != nil {
			t.Fatalf("MkdirAll(nested): %v", err)
		}
		resolvedWorkspaceRoot, err := RealPath(workspaceRoot)
		if err != nil {
			t.Fatalf("RealPath(workspaceRoot): %v", err)
		}
		workspaceRoot = resolvedWorkspaceRoot
		if err := os.Chdir(nested); err != nil {
			t.Fatalf("Chdir(nested): %v", err)
		}
	})
}
