package orxtr

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/contextx"
	"github.com/mssoftjp/orxtr/internal/rundir"
)

func TestRulesContextAttachMoreBranches(t *testing.T) {
	t.Run("resolve rules and compile prompt edge branches", func(t *testing.T) {
		globalRoot := filepath.Join(t.TempDir(), "global")
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(globalRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(global): %v", err)
		}
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace rules): %v", err)
		}
		if err := os.WriteFile(filepath.Join(globalRoot, "base.md"), []byte("   \n"), 0o600); err != nil {
			t.Fatalf("WriteFile(global base): %v", err)
		}
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), 0o700); err != nil {
			t.Fatalf("MkdirAll(blocked rule file): %v", err)
		}
		if _, err := ResolveRules(globalRoot, workspaceRoot, "base", nil); ErrorCode(err) != CodeInternal {
			t.Fatalf("ResolveRules(read error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		if got := trimGlobalRules([]ruleFragment{{Content: "local", Global: false}}); len(got) != 1 || got[0].Content != "local" {
			t.Fatalf("trimGlobalRules(no globals) = %+v", got)
		}
		ctx := map[string]any{"git_context": "not-a-map"}
		trimGitPaths(ctx)
		if ctx["git_context"] != "not-a-map" {
			t.Fatalf("trimGitPaths(non map) mutated ctx = %#v", ctx)
		}
		if cloned := cloneMap(nil); len(cloned) != 0 {
			t.Fatalf("cloneMap(nil) = %#v, want empty map", cloned)
		}

		compiledNoChange, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"other":    strings.Repeat("x", contextSectionLimit*2),
			},
			UserPrompt: "prompt",
		})
		if err != nil {
			t.Fatalf("CompilePrompt(no-change trim success): %v", err)
		}
		if len(compiledNoChange.ContextJSON) <= contextSectionLimit {
			t.Fatalf("ContextJSON len = %d, want untrimmed context > %d", len(compiledNoChange.ContextJSON), contextSectionLimit)
		}

		longGlobal := filepath.Join(t.TempDir(), "global2")
		longWorkspace := filepath.Join(t.TempDir(), "workspace2")
		if err := os.MkdirAll(filepath.Join(longWorkspace, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatalf("MkdirAll(long workspace rules): %v", err)
		}
		if err := os.MkdirAll(longGlobal, 0o700); err != nil {
			t.Fatalf("MkdirAll(long global): %v", err)
		}
		if err := os.WriteFile(filepath.Join(longGlobal, "base.md"), []byte(strings.Repeat("global-base\n", 3000)), 0o600); err != nil {
			t.Fatalf("WriteFile(long global base): %v", err)
		}
		if err := os.WriteFile(filepath.Join(longGlobal, "extra.md"), []byte(strings.Repeat("global-extra\n", 3000)), 0o600); err != nil {
			t.Fatalf("WriteFile(long global extra): %v", err)
		}
		if err := os.WriteFile(filepath.Join(longWorkspace, ".orxtr", "rules", "base.md"), []byte("workspace-base"), 0o600); err != nil {
			t.Fatalf("WriteFile(long workspace base): %v", err)
		}
		compiled, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: longGlobal,
			WorkspaceRoot:  longWorkspace,
			RuleSet:        "extra",
			Context: map[string]any{
				"provider": ProviderCodex,
				"mode":     ModeInspect,
				"shell_context": map[string]any{
					"command": "pwd",
				},
				"git_context": map[string]any{
					"branch":    "main",
					"head":      "abc123",
					"dirty":     true,
					"staged":    contextx.ToAnySlice(makeRepeatedPaths("stage", 1000)),
					"modified":  contextx.ToAnySlice(makeRepeatedPaths("mod", 1000)),
					"untracked": contextx.ToAnySlice(makeRepeatedPaths("untracked", 1000)),
				},
			},
			UserPrompt: strings.Repeat("user-prompt\n", 5000),
		})
		if err != nil {
			t.Fatalf("CompilePrompt(long trimmed): %v", err)
		}
		if !strings.Contains(string(compiled.RulesText), "workspace-base") {
			t.Fatalf("compiled rules lost workspace rule: %s", string(compiled.RulesText))
		}
	})

	t.Run("context snapshot and shell branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		if paths, err := contextCollector().DetectNativeInstructionPaths(workspaceRoot, ProviderCodex); err != nil || len(paths) != 0 {
			t.Fatalf("contextCollector().DetectNativeInstructionPaths(empty) = %v/%v, want no paths and nil err", paths, err)
		}

		workspace, err := ResolveWorkspace(workspaceRoot, true)
		if err != nil {
			t.Fatalf("ResolveWorkspace(): %v", err)
		}
		cfg := DefaultConfig()
		cfg.Context.IncludeGit = false
		cfg.Context.IncludeShell = true

		workspaceDir, _, err := contextCollector().EnsureWorkspaceRuntimeDirs(workspace.WorkspaceID)
		if err != nil {
			t.Fatalf("contextCollector().EnsureWorkspaceRuntimeDirs(): %v", err)
		}
		if err := os.WriteFile(rundir.WorkspaceShellPath(workspaceDir), []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile(shell json): %v", err)
		}
		if _, _, _, err := contextCollector().Collect(cfg, workspace, ProviderCodex, ModeInspect, "auto"); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().Collect(invalid shell) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatalf("MkdirAll(repo): %v", err)
		}
		if out, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, string(out))
		}
		origExec := execCommand
		defer func() { execCommand = origExec }()
		execCommand = func(name string, args ...string) *exec.Cmd {
			switch strings.Join(args, " ") {
			case "rev-parse --show-toplevel", "symbolic-ref --short HEAD":
				return exec.Command("git", append([]string{"-C", repo}, args...)...)
			case "rev-parse --abbrev-ref HEAD", "rev-parse --short HEAD", "rev-parse --verify --quiet HEAD":
				return exec.Command("/definitely/missing-binary")
			default:
				return exec.Command("git", append([]string{"-C", repo}, args...)...)
			}
		}
		if _, err := contextCollector().CaptureGitSnapshot(repo, 5); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().CaptureGitSnapshot(head error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		execCommand = func(name string, args ...string) *exec.Cmd {
			switch strings.Join(args, " ") {
			case "rev-parse --show-toplevel", "symbolic-ref --short HEAD", "rev-parse --abbrev-ref HEAD", "rev-parse --short HEAD", "rev-parse --verify --quiet HEAD":
				return exec.Command("git", append([]string{"-C", repo}, args...)...)
			default:
				return exec.Command("/definitely/missing-binary")
			}
		}
		if _, err := contextCollector().CaptureGitSnapshot(repo, 5); ErrorCode(err) != CodeInternal {
			t.Fatalf("contextCollector().CaptureGitSnapshot(status error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("attach early return branches", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}
		prevWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd(): %v", err)
		}
		defer func() { _ = os.Chdir(prevWD) }()
		if err := os.Chdir(workspaceRoot); err != nil {
			t.Fatalf("Chdir(workspace): %v", err)
		}

		stateRoot, err := StateRoot()
		if err != nil {
			t.Fatalf("StateRoot(): %v", err)
		}
		if err := os.MkdirAll(stateRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(stateRoot): %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte("["), 0o600); err != nil {
			t.Fatalf("WriteFile(global config): %v", err)
		}
		if err := os.Remove(filepath.Join(stateRoot, "config.toml")); err != nil {
			t.Fatalf("Remove(global config): %v", err)
		}

		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
			t.Fatalf("MkdirAll(.orxtr): %v", err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[execution_policy]\nallow_outside_git = true\n\n[providers.codex]\ncommand = \"codex\"\napproval = \"never\"\nsandbox_inspect = \"read-only\"\nsandbox_mutate = \"workspace-write\"\n[providers.claude]\ncommand = \"claude\"\npermission_inspect = \"dontAsk\"\npermission_mutate = \"dontAsk\"\nallowed_tools_inspect = [\"Read\", \"Grep\", \"Glob\"]\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(workspace config): %v", err)
		}
	})
}
