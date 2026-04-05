package orxtr

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppRunDispatchesAdditionalCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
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

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()
	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_dispatch",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "dispatchhash",
	}
	createPreparedRunForTest(t, store, run, run.RunID)
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Dispatch mission"
tasks = ["verify dispatch"]
done_criteria = ["validated"]

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return &mockAppServerClient{
			readThreadFn: func(ctx context.Context, threadID string) (*AppServerThread, error) {
				return &AppServerThread{
					ID:            threadID,
					CWD:           workspaceRoot,
					Name:          "attached",
					Preview:       "preview",
					ModelProvider: ProviderCodex,
					StatusType:    "completed",
				}, nil
			},
			listThreadsFn: func(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error) {
				return []AppServerThread{{
					ID:            "thread-1",
					CWD:           workspaceRoot,
					Name:          "thread one",
					Preview:       "preview",
					ModelProvider: ProviderCodex,
					StatusType:    "completed",
				}}, "", nil
			},
		}, nil
	}

	if code := app.Run(context.Background(), []string{"status", run.RunID}); code != 40 {
		t.Fatalf("Run(status) = %d, want 40", code)
	}
	if code := app.Run(context.Background(), []string{"show", "--events", run.RunID}); code != 40 {
		t.Fatalf("Run(show) = %d, want 40", code)
	}
	if code := app.Run(context.Background(), []string{"cancel", run.RunID}); code != 1 {
		t.Fatalf("Run(cancel) = %d, want 1 for inactive run", code)
	}
	if code := app.Run(context.Background(), []string{"threads", "--json", "--provider", "codex"}); code != 40 {
		t.Fatalf("Run(threads) = %d, want 40", code)
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) = %d", code)
	}

	var stdout bytes.Buffer
	app.stdout = &stdout
	if code := app.Run(context.Background(), []string{"attach", "--allow-outside-git", "--mode", "inspect", "--session-id", "session-dispatch", "--json"}); code != 40 {
		t.Fatalf("Run(attach) = %d, want 40", code)
	}
	if code := app.Run(context.Background(), []string{"doctor", "--json"}); code == 0 || code == 40 {
		// Any parsed doctor exit still exercises the dispatch path.
	} else {
		t.Fatalf("Run(doctor) = %d, want doctor exit code", code)
	}
	if code := app.Run(context.Background(), []string{"internal", "shell-record", "--phase", "bogus"}); code != 1 {
		t.Fatalf("Run(internal) = %d, want 1", code)
	}
}
