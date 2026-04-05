package contextx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestApplyNativeInstructionPolicyIgnore(t *testing.T) {
	cfg := schema.Config{AllowNativeProjectInstructions: "ignore"}
	warnings, err := ApplyNativeInstructionPolicy(cfg, []string{"/tmp/AGENTS.override.md"})
	if err != nil {
		t.Fatalf("policy=ignore: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings for policy=ignore, got %v", warnings)
	}
}

func TestApplyNativeInstructionPolicyError(t *testing.T) {
	cfg := schema.Config{AllowNativeProjectInstructions: "error"}
	_, err := ApplyNativeInstructionPolicy(cfg, []string{"/tmp/AGENTS.override.md"})
	if err == nil {
		t.Fatal("expected error for policy=error with paths present")
	}
}

func TestApplyNativeInstructionPolicyDefault(t *testing.T) {
	cfg := schema.Config{AllowNativeProjectInstructions: "warn"}
	warnings, err := ApplyNativeInstructionPolicy(cfg, []string{"/tmp/AGENTS.override.md"})
	if err != nil {
		t.Fatalf("policy=warn: %v", err)
	}
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning, got %v", warnings)
	}
	if !strings.Contains(warnings[0], "native") {
		t.Fatalf("warning = %q", warnings[0])
	}
}

func TestApplyNativeInstructionPolicyNoPaths(t *testing.T) {
	cfg := schema.Config{AllowNativeProjectInstructions: "error"}
	warnings, err := ApplyNativeInstructionPolicy(cfg, nil)
	if err != nil {
		t.Fatalf("no paths: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings for empty paths, got %v", warnings)
	}
}

func TestNewCollector(t *testing.T) {
	c := New(Dependencies{})
	if c == nil {
		t.Fatal("New returned nil")
	}
}

func TestDetectNativeInstructionPaths(t *testing.T) {
	existingFiles := map[string]bool{
		"/workspace/AGENTS.md": true,
	}
	c := New(Dependencies{
		FileExists: func(p string) bool { return existingFiles[p] },
		ReadFile:   func(string) ([]byte, error) { return []byte("manual"), nil },
		RealPath:   func(p string) (string, error) { return p, nil },
	})

	paths, err := c.DetectNativeInstructionPaths("/workspace", "codex")
	if err != nil {
		t.Fatalf("DetectNativeInstructionPaths: %v", err)
	}
	if len(paths) != 1 || paths[0] != "/workspace/AGENTS.md" {
		t.Fatalf("paths = %v", paths)
	}
}

func TestDetectNativeInstructionPathsNone(t *testing.T) {
	c := New(Dependencies{
		FileExists: func(p string) bool { return false },
		RealPath:   func(p string) (string, error) { return p, nil },
	})

	paths, err := c.DetectNativeInstructionPaths("/workspace", "codex")
	if err != nil {
		t.Fatalf("DetectNativeInstructionPaths: %v", err)
	}
	if len(paths) != 0 {
		t.Fatalf("expected no paths, got %v", paths)
	}
}

func TestDetectNativeInstructionPathsDedup(t *testing.T) {
	c := New(Dependencies{
		FileExists: func(p string) bool { return true },
		ReadFile:   func(string) ([]byte, error) { return []byte("manual"), nil },
		RealPath:   func(p string) (string, error) { return "/same/resolved", nil },
	})

	paths, err := c.DetectNativeInstructionPaths("/workspace", "codex")
	if err != nil {
		t.Fatalf("DetectNativeInstructionPaths: %v", err)
	}
	if len(paths) != 1 {
		t.Fatalf("expected dedup to 1 path, got %v", paths)
	}
}

func TestDetectNativeInstructionPathsIgnoresGeneratedFiles(t *testing.T) {
	root := t.TempDir()
	generated := filepath.Join(root, "AGENTS.override.md")
	if err := os.WriteFile(generated, []byte(hookpkg.GeneratedNativeInstructionHeader()+"\n# generated\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(generated): %v", err)
	}
	manual := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(manual, []byte("manual instructions\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(manual): %v", err)
	}
	c := New(Dependencies{
		FileExists: func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		},
		ReadFile: os.ReadFile,
		RealPath: func(p string) (string, error) { return p, nil },
	})

	paths, err := c.DetectNativeInstructionPaths(root, schema.ProviderCodex)
	if err != nil {
		t.Fatalf("DetectNativeInstructionPaths(): %v", err)
	}
	if len(paths) != 1 || paths[0] != manual {
		t.Fatalf("paths = %v, want [%s]", paths, manual)
	}
}

func TestCollectNoneMode(t *testing.T) {
	c := New(Dependencies{
		FileExists: func(p string) bool { return false },
		RealPath:   func(p string) (string, error) { return p, nil },
	})
	ws := schema.WorkspaceInfo{WorkspaceRoot: "/tmp/test"}
	cfg := schema.Config{}
	ctx, nativePaths, snap, err := c.Collect(cfg, ws, "codex", "inspect", "none")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if snap != nil {
		t.Fatal("expected nil snapshot for none mode")
	}
	if len(nativePaths) != 0 {
		t.Fatalf("expected no native paths, got %v", nativePaths)
	}
	if ctx["provider"] != "codex" {
		t.Fatalf("context provider = %v", ctx["provider"])
	}
}

func TestCollectMinimalMode(t *testing.T) {
	c := New(Dependencies{
		FileExists: func(p string) bool { return false },
		RealPath:   func(p string) (string, error) { return p, nil },
	})
	ws := schema.WorkspaceInfo{WorkspaceRoot: "/work", InvocationCWD: "/work/sub", RelativeCWD: "sub"}
	cfg := schema.Config{}
	ctx, _, _, err := c.Collect(cfg, ws, "codex", "mutate", "minimal")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if ctx["workspace_root"] != "/work" {
		t.Fatalf("workspace_root = %v", ctx["workspace_root"])
	}
	if ctx["relative_cwd"] != "sub" {
		t.Fatalf("relative_cwd = %v", ctx["relative_cwd"])
	}
}
