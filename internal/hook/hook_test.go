package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestRenderZshHook(t *testing.T) {
	script := RenderZshHook("/usr/local/bin/orxtr")
	for _, needle := range []string{
		"ORXTR_ZSH_HOOK_LOADED",
		"'/usr/local/bin/orxtr'",
		"orxtr_hook_preexec",
		"orxtr_hook_precmd",
		"add-zsh-hook preexec",
		"add-zsh-hook precmd",
	} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %q in rendered hook", needle)
		}
	}
}

func TestZshHookScriptPath(t *testing.T) {
	got := ZshHookScriptPath("/tmp/orxtr-state")
	want := filepath.Join("/tmp/orxtr-state", "hooks", "orxtr.zsh")
	if got != want {
		t.Fatalf("ZshHookScriptPath() = %q, want %q", got, want)
	}
}

func TestZshHookSourceLine(t *testing.T) {
	got := ZshHookSourceLine("/tmp/orxtr-state/hooks/orxtr.zsh")
	want := `source "/tmp/orxtr-state/hooks/orxtr.zsh"`
	if got != want {
		t.Fatalf("ZshHookSourceLine() = %q, want %q", got, want)
	}
}

func TestParseRenderedZshHookBinary(t *testing.T) {
	path := `/tmp/it's-orxtr/bin/orxtr`
	script := RenderZshHook(path)
	got, ok := ParseRenderedZshHookBinary(script)
	if !ok {
		t.Fatal("ParseRenderedZshHookBinary() = not found, want success")
	}
	if got != path {
		t.Fatalf("ParseRenderedZshHookBinary() = %q, want %q", got, path)
	}
}

func TestParseRenderedZshHookBinaryReturnsFalseWhenMissing(t *testing.T) {
	if got, ok := ParseRenderedZshHookBinary("typeset -g OTHER=value\n"); ok || got != "" {
		t.Fatalf("ParseRenderedZshHookBinary() = (%q, %t), want empty/false", got, ok)
	}
}

func TestShellQuote(t *testing.T) {
	cases := []struct {
		input, want string
	}{
		{"simple", "'simple'"},
		{"it's", `'it'\''s'`},
		{"", "''"},
		{"/path/to/bin", "'/path/to/bin'"},
	}
	for _, tc := range cases {
		if got := ShellQuote(tc.input); got != tc.want {
			t.Errorf("ShellQuote(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestRemoveSourceLine(t *testing.T) {
	content := "export PATH=/tmp/bin\nsource \"/tmp/orxtr-state/hooks/orxtr.zsh\"\nalias ll='ls -la'\n"
	got, changed := removeSourceLine(content, `source "/tmp/orxtr-state/hooks/orxtr.zsh"`)
	if !changed {
		t.Fatal("removeSourceLine() changed = false, want true")
	}
	want := "export PATH=/tmp/bin\nalias ll='ls -la'\n"
	if got != want {
		t.Fatalf("removeSourceLine() = %q, want %q", got, want)
	}
}

func TestRemoveSourceLineReturnsOriginalWhenMissing(t *testing.T) {
	content := "export PATH=/tmp/bin\n"
	got, changed := removeSourceLine(content, `source "/tmp/orxtr-state/hooks/orxtr.zsh"`)
	if changed {
		t.Fatal("removeSourceLine() changed = true, want false")
	}
	if got != content {
		t.Fatalf("removeSourceLine() = %q, want %q", got, content)
	}
}

func TestNativeInstructionSyncPath(t *testing.T) {
	codexPath := NativeInstructionSyncPath("/workspace", schema.ProviderCodex)
	if !strings.HasSuffix(codexPath, "AGENTS.override.md") {
		t.Fatalf("codex path = %q", codexPath)
	}

	claudePath := NativeInstructionSyncPath("/workspace", schema.ProviderClaude)
	if !strings.HasSuffix(claudePath, filepath.Join(".claude", "CLAUDE.md")) {
		t.Fatalf("claude path = %q", claudePath)
	}
}

func TestRenderNativeInstruction(t *testing.T) {
	content := RenderNativeInstruction(schema.ProviderCodex, "base", "rule text")
	if !strings.Contains(content, GeneratedNativeInstructionHeader()) {
		t.Fatal("missing generated header")
	}
	if !strings.Contains(content, "orxtr Synced Instructions") {
		t.Fatal("missing title")
	}
	if !strings.Contains(content, "rule text") {
		t.Fatal("missing rules text")
	}

	// Claude variant
	content = RenderNativeInstruction(schema.ProviderClaude, "base", "")
	if !strings.Contains(content, "orxtr Synced Claude Instructions") {
		t.Fatal("missing claude title")
	}
	if !strings.Contains(content, "_No orxtr rules") {
		t.Fatal("missing empty rules placeholder")
	}
}

func TestBuildNativeInstructionUnknownProvider(t *testing.T) {
	mgr := New(Dependencies{})
	_, err := mgr.BuildNativeInstruction("", "", "unknown", "base", nil)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected provider not found error, got %v", err)
	}
}

func TestBuildNativeInstructionUnsupportedProvider(t *testing.T) {
	mgr := New(Dependencies{})
	_, err := mgr.BuildNativeInstruction("", "/workspace", schema.ProviderCopilot, "base", nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("expected provider unsupported error, got %v", err)
	}
}

func TestBuildNativeInstructionSuccess(t *testing.T) {
	mgr := New(Dependencies{
		ResolveRules: func(g, w, r string, c []string) ([]RuleFragment, error) {
			return []RuleFragment{{Content: "test rule"}}, nil
		},
		RenderRules: func(f []RuleFragment) string {
			return "rendered: " + f[0].Content
		},
	})
	result, err := mgr.BuildNativeInstruction("", "/workspace", schema.ProviderCodex, "base", nil)
	if err != nil {
		t.Fatalf("BuildNativeInstruction: %v", err)
	}
	if result.Provider != schema.ProviderCodex {
		t.Fatalf("Provider = %q", result.Provider)
	}
	if !strings.Contains(string(result.Content), "rendered: test rule") {
		t.Fatalf("Content = %q", string(result.Content))
	}
}

func TestWriteNativeInstructionConflict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.override.md")
	if err := os.WriteFile(path, []byte("user content"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := New(Dependencies{
		FileExists: func(p string) bool { return true },
	})

	err := mgr.WriteNativeInstruction(NativeSyncResult{Path: path, Content: []byte("new")}, false)
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("expected conflict error, got %v", err)
	}

	// With force=true should succeed
	written := false
	mgr2 := New(Dependencies{
		FileExists: func(p string) bool { return true },
		WriteFileAtomic: func(p string, data []byte, mode os.FileMode) error {
			written = true
			return nil
		},
	})
	// File has the generated header
	if err := os.WriteFile(path, []byte(GeneratedNativeInstructionHeader()+"\ncontent"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = mgr2.WriteNativeInstruction(NativeSyncResult{Path: path, Content: []byte("new")}, false)
	if err != nil {
		t.Fatalf("expected success for generated file: %v", err)
	}
	if !written {
		t.Fatal("WriteFileAtomic not called")
	}
}

func TestInstallZshHook(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	stateRoot := filepath.Join(dir, "state")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}

	var writtenFiles []string
	mgr := New(Dependencies{
		StateRoot:     func() (string, error) { return stateRoot, nil },
		OsExecutable:  func() (string, error) { return "/usr/local/bin/orxtr", nil },
		RealPath:      func(p string) (string, error) { return p, nil },
		OsUserHomeDir: func() (string, error) { return home, nil },
		FileExists:    func(p string) bool { _, err := os.Stat(p); return err == nil },
		OsReadFile:    os.ReadFile,
		EnsureDir: func(p string, m os.FileMode) error {
			return os.MkdirAll(p, m)
		},
		WriteFileAtomic: func(p string, data []byte, m os.FileMode) error {
			writtenFiles = append(writtenFiles, p)
			return os.WriteFile(p, data, m)
		},
		OsOpenFile: os.OpenFile,
	})

	result, err := mgr.InstallZshHook()
	if err != nil {
		t.Fatalf("InstallZshHook: %v", err)
	}
	scriptPath := result.Path
	if !strings.HasSuffix(scriptPath, "orxtr.zsh") {
		t.Fatalf("scriptPath = %q", scriptPath)
	}
	if result.Status != HookStatusInstalled {
		t.Fatalf("status = %q, want %q", result.Status, HookStatusInstalled)
	}

	// Check script was written
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	if !strings.Contains(string(data), "ORXTR_ZSH_HOOK_LOADED") {
		t.Fatal("script missing hook loaded guard")
	}

	// Check .zshrc was created with source line
	zshrc := filepath.Join(home, ".zshrc")
	data, err = os.ReadFile(zshrc)
	if err != nil {
		t.Fatalf("read .zshrc: %v", err)
	}
	if !strings.Contains(string(data), "source") {
		t.Fatal(".zshrc missing source line")
	}

	// Second call should be idempotent
	result, err = mgr.InstallZshHook()
	if err != nil {
		t.Fatalf("second InstallZshHook: %v", err)
	}
	if result.Status != HookStatusAlreadyInstalled {
		t.Fatalf("second status = %q, want %q", result.Status, HookStatusAlreadyInstalled)
	}
	data, err = os.ReadFile(zshrc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "source") != 1 {
		t.Fatal("source line duplicated")
	}
}

func TestUninstallZshHook(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	stateRoot := filepath.Join(dir, "state")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}

	mgr := New(Dependencies{
		StateRoot:     func() (string, error) { return stateRoot, nil },
		OsExecutable:  func() (string, error) { return "/usr/local/bin/orxtr", nil },
		RealPath:      func(p string) (string, error) { return p, nil },
		OsUserHomeDir: func() (string, error) { return home, nil },
		FileExists:    func(p string) bool { _, err := os.Stat(p); return err == nil },
		OsReadFile:    os.ReadFile,
		EnsureDir: func(p string, m os.FileMode) error {
			return os.MkdirAll(p, m)
		},
		WriteFileAtomic: func(p string, data []byte, m os.FileMode) error {
			return os.WriteFile(p, data, m)
		},
		OsOpenFile: os.OpenFile,
		OsRemove:   os.Remove,
	})

	installResult, err := mgr.InstallZshHook()
	if err != nil {
		t.Fatalf("InstallZshHook: %v", err)
	}
	scriptPath := installResult.Path
	result, err := mgr.UninstallZshHook()
	if err != nil {
		t.Fatalf("UninstallZshHook: %v", err)
	}
	if result.Status != HookStatusRemoved {
		t.Fatalf("status = %q, want %q", result.Status, HookStatusRemoved)
	}
	if _, err := os.Stat(scriptPath); !os.IsNotExist(err) {
		t.Fatalf("hook script still exists: %v", err)
	}
	zshrc := filepath.Join(home, ".zshrc")
	data, err := os.ReadFile(zshrc)
	if err != nil {
		t.Fatalf("read .zshrc: %v", err)
	}
	if strings.Contains(string(data), `source "`+scriptPath+`"`) {
		t.Fatalf(".zshrc still references hook: %q", string(data))
	}

	result, err = mgr.UninstallZshHook()
	if err != nil {
		t.Fatalf("second UninstallZshHook: %v", err)
	}
	if result.Status != HookStatusAlreadyRemoved {
		t.Fatalf("second status = %q, want %q", result.Status, HookStatusAlreadyRemoved)
	}
}
