package orxtr

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
)

func TestDetectNativeInstructionPathsProviderAware(t *testing.T) {
	root := t.TempDir()
	paths := []string{
		filepath.Join(root, "AGENTS.md"),
		filepath.Join(root, "AGENTS.override.md"),
		filepath.Join(root, "CLAUDE.md"),
		filepath.Join(root, ".claude", "CLAUDE.md"),
		filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.local.json"),
	}
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		data := []byte("x")
		switch path {
		case filepath.Join(root, "AGENTS.override.md"), filepath.Join(root, ".claude", "CLAUDE.md"):
			data = []byte(hookpkg.GeneratedNativeInstructionHeader() + "\n# generated\n")
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	codexPaths, err := contextCollector().DetectNativeInstructionPaths(root, ProviderCodex)
	if err != nil {
		t.Fatalf("contextCollector().DetectNativeInstructionPaths(codex): %v", err)
	}
	if len(codexPaths) != 1 {
		t.Fatalf("contextCollector().DetectNativeInstructionPaths(codex) len = %d, want 1 (%v)", len(codexPaths), codexPaths)
	}

	claudePaths, err := contextCollector().DetectNativeInstructionPaths(root, ProviderClaude)
	if err != nil {
		t.Fatalf("contextCollector().DetectNativeInstructionPaths(claude): %v", err)
	}
	if len(claudePaths) != 3 {
		t.Fatalf("contextCollector().DetectNativeInstructionPaths(claude) len = %d, want 3 (%v)", len(claudePaths), claudePaths)
	}

	allPaths, err := contextCollector().DetectAllNativeInstructionPaths(root)
	if err != nil {
		t.Fatalf("contextCollector().DetectAllNativeInstructionPaths(): %v", err)
	}
	if len(allPaths) != 4 {
		t.Fatalf("contextCollector().DetectAllNativeInstructionPaths() len = %d, want 4 (%v)", len(allPaths), allPaths)
	}
}

func TestCaptureGitSnapshotPreservesFirstModifiedPath(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "orxtr Test")

	trackedPath := filepath.Join(root, "internal", "orxtr", "native_sync_test.go")
	if err := os.MkdirAll(filepath.Dir(trackedPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(trackedPath, []byte("before\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(before): %v", err)
	}
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "baseline")

	if err := os.WriteFile(trackedPath, []byte("after\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(after): %v", err)
	}

	snapshot, err := contextCollector().CaptureGitSnapshot(root, 10)
	if err != nil {
		t.Fatalf("contextCollector().CaptureGitSnapshot(): %v", err)
	}
	if snapshot == nil {
		t.Fatal("contextCollector().CaptureGitSnapshot() = nil, want snapshot")
	}
	if len(snapshot.Staged) != 0 {
		t.Fatalf("snapshot.Staged = %v, want empty", snapshot.Staged)
	}
	if len(snapshot.Modified) != 1 || snapshot.Modified[0] != "internal/orxtr/native_sync_test.go" {
		t.Fatalf("snapshot.Modified = %v, want internal/orxtr/native_sync_test.go", snapshot.Modified)
	}
	if snapshot.FileHashes["internal/orxtr/native_sync_test.go"] == "" {
		t.Fatalf("snapshot.FileHashes = %#v", snapshot.FileHashes)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
