package orxtr

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSpawnDetachedSupervisorCompletesRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}

	commandPath := writeFakeCodexScript(t, t.TempDir())
	config := fmt.Sprintf(`default_provider = "codex"
default_rule_set = "base"
context_mode = "minimal"

[execution_policy]
allow_outside_git = true

[providers.codex]
command = %q
approval = "never"
sandbox_inspect = "read-only"
sandbox_mutate = "workspace-write"

[providers.claude]
command = "claude"
permission_inspect = "dontAsk"
permission_mutate = "dontAsk"
allowed_tools_inspect = ["Read", "Grep", "Glob"]

[context]
include_git = false
include_shell = false
max_git_paths = 10
`, commandPath)
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(config), 0o600); err != nil {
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

	allowOutside := true
	app := NewApp(io.Discard, io.Discard)
	run, _, err := app.prepareAndRun(context.Background(), prepareOptions{
		Prompt:          "detached execution prompt",
		ProviderName:    ProviderCodex,
		Mode:            ModeInspect,
		ContextMode:     "minimal",
		Detach:          true,
		AllowOutsideGit: &allowOutside,
	})
	if err != nil {
		t.Fatalf("prepareAndRun(detach): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	deadline := time.Now().Add(10 * time.Second)
	var last *RunRecord
	for time.Now().Before(deadline) {
		current, err := store.GetRun(context.Background(), run.RunID)
		if err == nil {
			last = current
		}
		if err == nil && current.RuntimeState == RuntimeCompleted && current.TaskState == TaskDone {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	if last != nil {
		t.Fatalf("detached run %s did not reach completed/done within deadline; last state = %s/%s", run.RunID, last.RuntimeState, last.TaskState)
	}
	t.Fatalf("detached run %s did not complete within deadline", run.RunID)
}
