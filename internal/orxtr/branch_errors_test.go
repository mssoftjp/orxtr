package orxtr

import (
	"context"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriteFileAtomicAndCreatePreparedRunFailureBranches(t *testing.T) {
	t.Run("write file atomic create temp failure", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "readonly")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatalf("Chmod(): %v", err)
		}
		defer func() { _ = os.Chmod(dir, 0o700) }()
		if err := WriteFileAtomic(filepath.Join(dir, "blocked.txt"), []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(readonly) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("write file atomic rename failure", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target")
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatalf("MkdirAll(target dir): %v", err)
		}
		if err := WriteFileAtomic(target, []byte("x"), 0o600); ErrorCode(err) != CodeInternal {
			t.Fatalf("WriteFileAtomic(rename fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("create prepared run fails after first artifact", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer store.Close()
		run := &RunRecord{
			RunID:         "run_context_blocked",
			WorkspaceID:   "ws_context_blocked",
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeQueued,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(time.Now()),
			UpdatedAt:     nowRFC3339(time.Now()),
			PromptHash:    "contextblockedhash",
		}
		if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		if err := store.EnsureWorkspace(context.Background(), WorkspaceInfo{WorkspaceID: run.WorkspaceID, WorkspaceRoot: run.WorkspaceRoot}); err != nil {
			t.Fatalf("EnsureWorkspace(): %v", err)
		}
		runDir := store.RunDir(run.WorkspaceID, run.RunID)
		if err := os.MkdirAll(runDir, 0o700); err != nil {
			t.Fatalf("MkdirAll(runDir): %v", err)
		}
		if err := os.MkdirAll(rundir.ContextJSONPath(runDir), 0o700); err != nil {
			t.Fatalf("MkdirAll(context.json dir): %v", err)
		}
		if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); ErrorCode(err) != CodeInternal {
			t.Fatalf("CreatePreparedRun(blocked context path) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestCompilePromptAndWorkspaceLookupErrorBranches(t *testing.T) {
	t.Run("compile prompt context marshal error", func(t *testing.T) {
		_, err := CompilePrompt(CompileInput{
			Context:    map[string]any{"bad": func() {}},
			UserPrompt: "prompt",
		})
		if ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(marshal error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("compile prompt oversized after allowed trimming", func(t *testing.T) {
		_, err := CompilePrompt(CompileInput{
			Context:    map[string]any{},
			UserPrompt: strings.Repeat("x", 70*1024),
		})
		if ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("CompilePrompt(oversized) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}
	})

	t.Run("resolve rules read error", func(t *testing.T) {
		globalRoot := filepath.Join(t.TempDir(), "rules")
		if err := os.MkdirAll(filepath.Join(globalRoot, "base.md"), 0o700); err != nil {
			t.Fatalf("MkdirAll(base.md dir): %v", err)
		}
		if _, err := ResolveRules(globalRoot, t.TempDir(), "base", nil); ErrorCode(err) != CodeInternal {
			t.Fatalf("ResolveRules(read dir) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("resolve current workspace lookup with deleted cwd", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "gone")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(dir); err != nil {
			t.Fatalf("Chdir(): %v", err)
		}
		t.Setenv("PWD", dir)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatalf("RemoveAll(): %v", err)
		}
		workspace, err := currentWorkspaceForLookupForTest()
		if err != nil {
			t.Fatalf("resolveCurrentWorkspaceForLookup(deleted cwd): %v", err)
		}
		if workspace.WorkspaceRoot == "" || workspace.InvocationCWD == "" || workspace.IsGitRepo {
			t.Fatalf("workspace = %+v, want non-git deleted cwd fallback", workspace)
		}
	})
}

func TestEmitStateTransitionSingleBranchAndResolveWorkspaceErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer store.Close()
	run := &RunRecord{
		RunID:         "run_emit_single",
		WorkspaceID:   "ws_emit_single",
		WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
		InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		PromptHash:    "emit-single-hash",
	}
	if err := os.MkdirAll(run.WorkspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	createPreparedRunForTest(t, store, run, "")
	nonGitRoot := filepath.Join(t.TempDir(), "non-git")
	if err := os.MkdirAll(nonGitRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(nonGit): %v", err)
	}
	if _, err := ResolveWorkspace(nonGitRoot, false); ErrorCode(err) != CodeGitRequired {
		t.Fatalf("ResolveWorkspace(non-git,false) code = %q, want %q", ErrorCode(err), CodeGitRequired)
	}
}
