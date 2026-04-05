package orxtr

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
)

func TestBuildNativeInstructionForCodex(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
		t.Fatalf("mkdir workspace rules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("workspace rule"), 0o600); err != nil {
		t.Fatalf("write workspace rule: %v", err)
	}

	result, err := hookManager().BuildNativeInstruction(store.GlobalRulesRoot(), workspaceRoot, ProviderCodex, "base", nil)
	if err != nil {
		t.Fatalf("BuildNativeInstruction(): %v", err)
	}
	if !strings.HasSuffix(result.Path, "AGENTS.override.md") {
		t.Fatalf("Path = %q, want AGENTS.override.md", result.Path)
	}
	if !strings.Contains(string(result.Content), "workspace rule") {
		t.Fatalf("Content missing workspace rule: %s", result.Content)
	}
}

func TestWriteNativeInstructionRefusesToOverwriteNonGenerated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.override.md")
	if err := os.WriteFile(path, []byte("# manual"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}
	err := hookManager().WriteNativeInstruction(hookpkg.NativeSyncResult{
		Provider: ProviderCodex,
		Path:     path,
		Content:  []byte(hookpkg.GeneratedNativeInstructionHeader() + "\n# generated\n"),
	}, false)
	if err == nil {
		t.Fatal("hookManager().WriteNativeInstruction() returned nil error, want overwrite refusal")
	}
}

func TestRunSyncNativeWritesClaudeFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
		t.Fatalf("mkdir workspace rules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("claude workspace rule"), 0o600); err != nil {
		t.Fatalf("write workspace rule: %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	if code := app.runSyncNative(context.Background(), []string{"--provider", "claude"}); code != 0 {
		t.Fatalf("runSyncNative() code = %d, want 0", code)
	}
	data, err := os.ReadFile(filepath.Join(workspaceRoot, ".claude", "CLAUDE.md"))
	if err != nil {
		t.Fatalf("ReadFile(): %v", err)
	}
	if !strings.Contains(string(data), "claude workspace rule") {
		t.Fatalf("CLAUDE.md missing rule content: %s", data)
	}
}

func TestRunSyncNativeStdout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
		t.Fatalf("mkdir workspace rules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("codex workspace rule"), 0o600); err != nil {
		t.Fatalf("write workspace rule: %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runSyncNative(context.Background(), []string{"--provider", "codex", "--stdout"}); code != 0 {
		t.Fatalf("runSyncNative() code = %d, want 0", code)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	result, err := hookManager().BuildNativeInstruction(store.GlobalRulesRoot(), workspaceRoot, ProviderCodex, "base", nil)
	if err != nil {
		t.Fatalf("BuildNativeInstruction(): %v", err)
	}
	if stdout.String() != string(result.Content) {
		t.Fatalf("stdout = %q, want %q", stdout.String(), string(result.Content))
	}
	if FileExists(filepath.Join(workspaceRoot, "AGENTS.override.md")) {
		t.Fatal("AGENTS.override.md written to disk in stdout mode")
	}
}
