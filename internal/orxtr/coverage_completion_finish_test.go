package orxtr

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/contextx"
)

func TestCompilePromptAndStoreFinishBranches(t *testing.T) {
	t.Run("compile prompt trims git context and global rules", func(t *testing.T) {
		globalRoot := filepath.Join(t.TempDir(), "global")
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace rules): %v", err)
		}
		if err := os.MkdirAll(globalRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(global): %v", err)
		}
		if err := os.WriteFile(filepath.Join(globalRoot, "base.md"), []byte(strings.Repeat("global-base-line\n", 2200)), 0o600); err != nil {
			t.Fatalf("WriteFile(global base): %v", err)
		}
		if err := os.WriteFile(filepath.Join(globalRoot, "extra.md"), []byte(strings.Repeat("global-extra-line\n", 2200)), 0o600); err != nil {
			t.Fatalf("WriteFile(global extra): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("workspace-base"), 0o600); err != nil {
			t.Fatalf("WriteFile(workspace base): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "extra.md"), []byte("workspace-extra"), 0o600); err != nil {
			t.Fatalf("WriteFile(workspace extra): %v", err)
		}

		compiled, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: globalRoot,
			WorkspaceRoot:  workspaceRoot,
			RuleSet:        "extra",
			CLIRules:       []string{"cli-fragment"},
			Context: map[string]any{
				"provider": ProviderCodex,
				"mode":     ModeInspect,
				"git_context": map[string]any{
					"branch":    "main",
					"head":      "abc123",
					"dirty":     true,
					"staged":    contextx.ToAnySlice(makeRepeatedPaths("stage", 1200)),
					"modified":  contextx.ToAnySlice(makeRepeatedPaths("mod", 1200)),
					"untracked": contextx.ToAnySlice(makeRepeatedPaths("untracked", 1200)),
				},
			},
			UserPrompt: "inspect repository state",
		})
		if err != nil {
			t.Fatalf("CompilePrompt(trimmed): %v", err)
		}
		if len(compiled.ContextJSON) > contextSectionLimit {
			t.Fatalf("ContextJSON len = %d, want <= %d", len(compiled.ContextJSON), contextSectionLimit)
		}
		if len(compiled.RulesText) > ruleSectionLimit {
			t.Fatalf("RulesText len = %d, want <= %d", len(compiled.RulesText), ruleSectionLimit)
		}
		promptText := string(compiled.Prompt)
		if !strings.Contains(promptText, "workspace-extra") || !strings.Contains(promptText, "cli-fragment") {
			t.Fatalf("compiled prompt lost workspace/cli rules:\n%s", promptText)
		}
	})

	t.Run("create prepared run write failure and resync directory failure", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()

		run := &RunRecord{
			RunID:         "run_create_fail_prompt",
			WorkspaceID:   "ws_create_fail_prompt",
			WorkspaceRoot: t.TempDir(),
			InvocationCWD: t.TempDir(),
			Provider:      ProviderCodex,
			Mode:          ModeInspect,
			RuleSet:       "base",
			RuntimeState:  RuntimeQueued,
			TaskState:     TaskInProgress,
			CreatedAt:     nowRFC3339(time.Now()),
			UpdatedAt:     nowRFC3339(time.Now()),
			PromptHash:    "create-fail-prompt",
		}

		origCreateTemp := osCreateTemp
		defer func() { osCreateTemp = origCreateTemp }()
		osCreateTemp = func(dir, pattern string) (tempFile, error) {
			return nil, errors.New("forced prompt write failure")
		}
		if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
			Prompt:      []byte("prompt"),
			ContextJSON: []byte(`{"provider":"codex"}`),
			PromptHash:  run.PromptHash,
		}, map[string]any{"provider": "codex"}, nil); ErrorCode(err) != CodeInternal {
			t.Fatalf("CreatePreparedRun(prompt write fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
		osCreateTemp = origCreateTemp

		stateRoot, err := StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(): %v", err)
		}
		workspacesRoot := filepath.Join(stateRoot, "state", "workspaces")
		if err := os.RemoveAll(workspacesRoot); err != nil {
			t.Fatalf("RemoveAll(workspacesRoot): %v", err)
		}
		if err := os.WriteFile(workspacesRoot, []byte("not-a-dir"), 0o600); err != nil {
			t.Fatalf("WriteFile(workspacesRoot): %v", err)
		}
		if err := store.ResyncRuns(context.Background(), time.Now()); ErrorCode(err) != CodeInternal {
			t.Fatalf("resyncRuns(blocked workspaces root) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func TestPromptInitAndAutoContinueFinishBranches(t *testing.T) {
	t.Run("ensure ignored and run init idempotent paths", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(repo); err != nil {
			t.Fatalf("Chdir(repo): %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".orxtr/local.toml\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(.gitignore): %v", err)
		}
		if err := os.MkdirAll(filepath.Join(repo, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr/rules): %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, ".orxtr", "config.toml"), []byte("keep-config"), 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}
		app := NewApp(io.Discard, io.Discard)
		if code := app.runInit(context.Background(), nil); code != 0 {
			t.Fatalf("runInit(idempotent) code = %d, want 0", code)
		}
		data, err := os.ReadFile(filepath.Join(repo, ".orxtr", "config.toml"))
		if err != nil {
			t.Fatalf("ReadFile(config): %v", err)
		}
		if string(data) != "keep-config" {
			t.Fatalf("config.toml overwritten = %q, want original content", string(data))
		}
	})

	t.Run("run sync native refusal and auto-continue config failure", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace rules): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("rule"), 0o600); err != nil {
			t.Fatalf("WriteFile(rule): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.override.md"), []byte("# manual"), 0o600); err != nil {
			t.Fatalf("WriteFile(AGENTS.override.md): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
		}
		app := NewApp(io.Discard, io.Discard)
		if code := app.runSyncNative(context.Background(), []string{"--provider", "codex"}); code != 40 {
			t.Fatalf("runSyncNative(manual file) code = %d, want 40", code)
		}

		store, err := openStore()
		if err != nil {
			t.Fatalf("openStore(): %v", err)
		}
		defer func() { _ = store.Close() }()
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(invalid config): %v", err)
		}
		target := &RunRecord{
			RunID:             "run_auto_continue_bad_cfg",
			WorkspaceID:       "ws_auto_continue_bad_cfg",
			WorkspaceRoot:     workspaceRoot,
			InvocationCWD:     workspaceRoot,
			Provider:          ProviderCodex,
			ProviderSessionID: "session",
			Mode:              ModeInspect,
			RuleSet:           "base",
			RuntimeState:      RuntimeCompleted,
			TaskState:         TaskRetryable,
			AutoContinue:      true,
			CreatedAt:         nowRFC3339(time.Now()),
			UpdatedAt:         nowRFC3339(time.Now()),
			EndedAt:           nowRFC3339(time.Now()),
			PromptHash:        "auto-continue-bad-cfg",
		}
		createPreparedRunForTest(t, store, target, "")
	})

	t.Run("prepare and supervise run error branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(config): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
		}

		allowOutside := true
		app := NewApp(io.Discard, io.Discard)
		if _, _, err := app.prepareAndRun(context.Background(), prepareOptions{
			Prompt:          "mutate outside git",
			Mode:            ModeMutate,
			AllowOutsideGit: &allowOutside,
		}); ErrorCode(err) != CodeGitRequired {
			t.Fatalf("prepareAndRun(mutate non-git) code = %q, want %q", ErrorCode(err), CodeGitRequired)
		}
	})
}
