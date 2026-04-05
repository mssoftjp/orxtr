package orxtr

import (
	"context"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestPrepareRunBranchCoverage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	app := NewApp(io.Discard, io.Discard)
	cfg := DefaultConfig()
	cfg.ExecutionPolicy.AllowOutsideGit = true
	cfg.Context.IncludeGit = false
	cfg.Context.IncludeShell = false

	if _, _, err := app.prepareRun(context.Background(), store, cfg, workspace, prepareRunInput{
		Prompt:          "   ",
		ProviderName:    ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		ContextMode:     "minimal",
		AllowOutsideGit: true,
	}); ErrorCode(err) != CodePromptEmpty {
		t.Fatalf("prepareRun(empty prompt) code = %q, want %q", ErrorCode(err), CodePromptEmpty)
	}

	if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.md"), []byte("native instructions\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(AGENTS.md): %v", err)
	}
	cfg.AllowNativeProjectInstructions = "error"
	if _, _, err := app.prepareRun(context.Background(), store, cfg, workspace, prepareRunInput{
		Prompt:          "prompt",
		ProviderName:    ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		ContextMode:     "auto",
		AllowOutsideGit: true,
	}); ErrorCode(err) != CodeConfigInvalid {
		t.Fatalf("prepareRun(native instruction error) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
	}

	cfg.AllowNativeProjectInstructions = "warn"
	closedStore, err := openStore()
	if err != nil {
		t.Fatalf("OpenStore(closedStore): %v", err)
	}
	if err := closedStore.Close(); err != nil {
		t.Fatalf("Close(closedStore): %v", err)
	}
	if _, _, err := app.prepareRun(context.Background(), closedStore, cfg, workspace, prepareRunInput{
		Prompt:          "prompt",
		ProviderName:    ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		ContextMode:     "minimal",
		AllowOutsideGit: true,
	}); ErrorCode(err) != CodeInternal {
		t.Fatalf("prepareRun(closed store) code = %q, want %q", ErrorCode(err), CodeInternal)
	}

	workspaceDir, _, err := contextCollector().EnsureWorkspaceRuntimeDirs(workspace.WorkspaceID)
	if err != nil {
		t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(): %v", err)
	}
	cfg.Context.IncludeShell = true
	if err := os.WriteFile(rundir.WorkspaceShellPath(workspaceDir), []byte("{bad json"), 0o600); err != nil {
		t.Fatalf("WriteFile(shell.json): %v", err)
	}
	if _, _, err := app.prepareRun(context.Background(), store, cfg, workspace, prepareRunInput{
		Prompt:          "prompt",
		ProviderName:    ProviderCodex,
		Mode:            ModeInspect,
		RuleSet:         "base",
		ContextMode:     "auto",
		AllowOutsideGit: true,
	}); ErrorCode(err) != CodeInternal {
		t.Fatalf("prepareRun(invalid shell snapshot) code = %q, want %q", ErrorCode(err), CodeInternal)
	}
}

func TestFileStoreAndLookupCoverage(t *testing.T) {
	t.Run("write file atomic fails when parent is file", func(t *testing.T) {
		parent := filepath.Join(t.TempDir(), "parent")
		if err := os.WriteFile(parent, []byte("blocker"), 0o600); err != nil {
			t.Fatalf("WriteFile(parent): %v", err)
		}
		if err := WriteFileAtomic(filepath.Join(parent, "child.txt"), []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(blocked) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("open store fails when home points to file", func(t *testing.T) {
		homeFile := filepath.Join(t.TempDir(), "home-file")
		if err := os.WriteFile(homeFile, []byte("not a dir"), 0o600); err != nil {
			t.Fatalf("WriteFile(home-file): %v", err)
		}
		t.Setenv("HOME", homeFile)
		if _, err := openStore(); ErrorCode(err) != CodeInternal {
			t.Fatalf("OpenStore(home file) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("create prepared run fails when run dir is blocked", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		run := &RunRecord{
			RunID:         "run_blocked_dir",
			WorkspaceID:   "ws_blocked_dir",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeQueued,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(time.Now()),
			UpdatedAt:     nowRFC3339(time.Now()),
			PromptHash:    "blockedhash",
		}
		runDir := store.RunDir(run.WorkspaceID, run.RunID)
		if err := os.MkdirAll(filepath.Dir(runDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(parent): %v", err)
		}
		if err := os.WriteFile(runDir, []byte("blocker"), 0o600); err != nil {
			t.Fatalf("WriteFile(runDir): %v", err)
		}
		if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{}`),
			PromptHash:  run.PromptHash,
		}, nil, nil); ErrorCode(err) != CodeInternal {
			t.Fatalf("CreatePreparedRun(blocked dir) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("lookup uses git workspace when available", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		if out, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, string(out))
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(repo); err != nil {
			t.Fatalf("Chdir(repo): %v", err)
		}
		workspace, err := currentWorkspaceForLookupForTest()
		if err != nil {
			t.Fatalf("resolveCurrentWorkspaceForLookup(): %v", err)
		}
		if !workspace.IsGitRepo || workspace.WorkspaceRoot == "" {
			t.Fatalf("workspace = %+v", workspace)
		}
	})

	t.Run("providerFor custom factory and state transition single branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		run := &RunRecord{
			RunID:         "run_state_single",
			WorkspaceID:   "ws_state_single",
			WorkspaceRoot: t.TempDir(),
			InvocationCWD: t.TempDir(),
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeQueued,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(time.Now()),
			UpdatedAt:     nowRFC3339(time.Now()),
			PromptHash:    "singlehash",
		}
		if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		createPreparedRunForTest(t, store, run, "")
		app := NewApp(io.Discard, io.Discard)
		mock := &mockProvider{}
		app.providerFactory = func(Config, string) (Provider, error) {
			return mock, nil
		}
		got, err := app.providerFor(DefaultConfig(), ProviderCodex)
		if err != nil || got != mock {
			t.Fatalf("providerFor(custom) = %v/%v", got, err)
		}

	})
}
