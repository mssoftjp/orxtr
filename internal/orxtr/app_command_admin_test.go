package orxtr

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunInitInteractivePreservesExistingWorkspaceConfigKeys(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	original := `# keep this comment
default_provider = "codex"
future_key = "keep-me"

[evaluator]
enabled = false
model = "persist-me"
`
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(original), 0o600); err != nil {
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
	app.stdin = strings.NewReader("2\n1\n2\ny\n")
	app.missionReviewTTY = func() bool { return true }

	if code := app.Run(context.Background(), []string{"init"}); code != 0 {
		t.Fatalf("Run(init) code = %d", code)
	}

	data, err := os.ReadFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	if err != nil {
		t.Fatalf("ReadFile(config): %v", err)
	}
	text := string(data)
	for _, want := range []string{
		`# keep this comment`,
		`future_key = "keep-me"`,
		`model = "persist-me"`,
		`default_provider = "claude"`,
		`enabled = true`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("config missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, `default_mode = `) {
		t.Fatalf("config unexpectedly retained default_mode:\n%s", text)
	}
}
