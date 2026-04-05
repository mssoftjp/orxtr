package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigShowJSONReportsPrecedenceAndEnvSources(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ORXTR_PROVIDER", "claude")

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`default_rule_set = "workspace"`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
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
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{"config", "show", "--json"}); code != 0 {
		t.Fatalf("Run(config show --json) code = %d, want 0", code)
	}
	var payload ResolvedConfig
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if payload.Config.DefaultProvider != ProviderClaude {
		t.Fatalf("DefaultProvider = %q, want claude", payload.Config.DefaultProvider)
	}
	if got := payload.ValueSource["default_provider"]; got.Layer != "env" || got.Detail != "ORXTR_PROVIDER" {
		t.Fatalf("default_provider source = %#v", got)
	}
	if len(payload.Precedence) < 3 {
		t.Fatalf("precedence = %#v", payload.Precedence)
	}
}

func TestRenderResolvedConfigUsesSourcesAndEffectiveConfig(t *testing.T) {
	resolved := ResolvedConfig{
		Config: DefaultConfig(),
		Precedence: []ConfigLayer{
			{Name: "default", Applied: true},
			{Name: "global", Path: "/tmp/.orxtr/config.toml"},
			{Name: "env"},
		},
		ValueSource: map[string]ConfigValueSource{
			"default_provider":                  {Layer: "default"},
			"default_rule_set":                  {Layer: "global", Path: "/tmp/.orxtr/config.toml"},
			"context_mode":                      {Layer: "env", Detail: "ORXTR_CONTEXT_MODE"},
			"allow_native_project_instructions": {Layer: "default"},
		},
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.renderResolvedConfig(resolved)

	text := stdout.String()
	for _, want := range []string{
		"Sources",
		"default built-in defaults",
		"global /tmp/.orxtr/config.toml (inactive)",
		"env ORXTR_* environment overrides (inactive)",
		"Effective Config",
		"default_provider = \"codex\" (default)",
		"default_rule_set = \"base\" (global)",
		"context_mode = \"auto\" (env)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("renderResolvedConfig() missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, `context_mode = "auto" (env ORXTR_CONTEXT_MODE)`) || strings.Contains(text, `default_rule_set = "base" (global /tmp/.orxtr/config.toml)`) {
		t.Fatalf("renderResolvedConfig() should not include source detail/path in entry lines:\n%s", text)
	}
}

func TestConfigWhereJSONKeepsPrecedencePayload(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`default_rule_set = "workspace"`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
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
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{"config", "where", "--json"}); code != 0 {
		t.Fatalf("Run(config where --json) code = %d, want 0", code)
	}
	var payload struct {
		WorkspaceRoot string        `json:"workspace_root"`
		Precedence    []ConfigLayer `json:"precedence"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	wantWorkspaceRoot, err := RealPath(workspaceRoot)
	if err != nil {
		t.Fatalf("RealPath(workspaceRoot): %v", err)
	}
	if payload.WorkspaceRoot != wantWorkspaceRoot {
		t.Fatalf("workspace_root = %q, want %q", payload.WorkspaceRoot, wantWorkspaceRoot)
	}
	if len(payload.Precedence) < 3 {
		t.Fatalf("precedence = %#v", payload.Precedence)
	}
}

func TestRenderConfigPathsActiveOnlyAndAll(t *testing.T) {
	precedence := []ConfigLayer{
		{Name: "default", Applied: true},
		{Name: "global", Path: "/tmp/global.toml"},
		{Name: "workspace", Path: "/tmp/workspace.toml", Applied: true},
		{Name: "local", Path: "/tmp/local.toml"},
		{Name: "env", Applied: true},
	}

	if got := configFilePaths(precedence, false); strings.Join(got, "\n") != "/tmp/workspace.toml" {
		t.Fatalf("configFilePaths(active) = %#v", got)
	}
	if got := configFilePaths(precedence, true); strings.Join(got, "\n") != "/tmp/global.toml\n/tmp/workspace.toml\n/tmp/local.toml" {
		t.Fatalf("configFilePaths(all) = %#v", got)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.renderConfigPaths([]string{"/tmp/workspace.toml", "/tmp/local.toml"})
	if got := stdout.String(); got != "/tmp/workspace.toml\n/tmp/local.toml\n" {
		t.Fatalf("renderConfigPaths() = %q", got)
	}
}

func TestConfigWhereTextOutputsPathsOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	home := os.Getenv("HOME")
	if err := os.MkdirAll(filepath.Join(home, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(home .orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, ".orxtr", "config.toml"), []byte(`# inactive global`), 0o600); err != nil {
		t.Fatalf("WriteFile(global config): %v", err)
	}

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`default_rule_set = "workspace"`), 0o600); err != nil {
		t.Fatalf("WriteFile(workspace config): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "local.toml"), []byte(`# inactive local`), 0o600); err != nil {
		t.Fatalf("WriteFile(local config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
	realWorkspaceRoot, err := RealPath(workspaceRoot)
	if err != nil {
		t.Fatalf("RealPath(workspaceRoot): %v", err)
	}

	t.Run("active only", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, &bytes.Buffer{})
		if code := app.Run(context.Background(), []string{"config", "where"}); code != 0 {
			t.Fatalf("Run(config where) code = %d, want 0", code)
		}
		got := strings.TrimSpace(stdout.String())
		want := filepath.Join(realWorkspaceRoot, ".orxtr", "config.toml")
		if got != want {
			t.Fatalf("config where = %q, want %q", got, want)
		}
		if strings.Contains(got, "inactive") || strings.Contains(got, "workspace_root") {
			t.Fatalf("config where should be plain paths only: %q", got)
		}
	})

	t.Run("all", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, &bytes.Buffer{})
		if code := app.Run(context.Background(), []string{"config", "where", "--all"}); code != 0 {
			t.Fatalf("Run(config where --all) code = %d, want 0", code)
		}
		got := strings.Split(strings.TrimSpace(stdout.String()), "\n")
		want := []string{
			filepath.Join(home, ".orxtr", "config.toml"),
			filepath.Join(realWorkspaceRoot, ".orxtr", "config.toml"),
			filepath.Join(realWorkspaceRoot, ".orxtr", "local.toml"),
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("config where --all = %#v, want %#v", got, want)
		}
	})
}

func TestAskDryRunJSONShowsResolvedPreview(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
context_mode = "minimal"
[execution_policy]
allow_outside_git = true

[providers.codex]
model = "gpt-preview"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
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
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.runAsk(context.Background(), []string{"--dry-run", "--json", "--mode", "inspect", "--allow-outside-git", "preview this prompt"}); code != 0 {
		t.Fatalf("runAsk(--dry-run --json) code = %d, want 0; stderr=%q", code, stderr.String())
	}
	var preview AskPreview
	if err := json.Unmarshal(stdout.Bytes(), &preview); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if preview.Provider != ProviderCodex || preview.Mode != ModeInspect {
		t.Fatalf("preview = %#v", preview)
	}
	if preview.ContextMode != "minimal" || preview.Model != "gpt-preview" {
		t.Fatalf("preview context/model = %#v", preview)
	}
	if preview.CompiledBytes == 0 || !strings.Contains(preview.CompiledPrompt, "preview this prompt") {
		t.Fatalf("compiled prompt missing user prompt: %#v", preview)
	}
}
