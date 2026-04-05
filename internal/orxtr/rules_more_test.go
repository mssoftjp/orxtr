package orxtr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveRulesIncludesGlobalWorkspaceAndCLIFragments(t *testing.T) {
	globalRoot := filepath.Join(t.TempDir(), "global")
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(globalRoot), 0o700); err != nil {
		t.Fatalf("MkdirAll(global): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace rules): %v", err)
	}
	files := map[string]string{
		filepath.Join(globalRoot, "base.md"):                      "global base",
		filepath.Join(globalRoot, "extra.md"):                     "global extra",
		filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"):  "workspace base",
		filepath.Join(workspaceRoot, ".orxtr", "rules", "extra.md"): "workspace extra",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	fragments, err := ResolveRules(globalRoot, workspaceRoot, "extra", []string{"cli rule", "   "})
	if err != nil {
		t.Fatalf("ResolveRules(): %v", err)
	}
	if len(fragments) != 5 {
		t.Fatalf("len(fragments) = %d, want 5", len(fragments))
	}
	if !fragments[0].Global || !fragments[1].Global {
		t.Fatalf("global fragments = %+v", fragments[:2])
	}
	if fragments[2].Global || fragments[3].Global || fragments[4].Global {
		t.Fatalf("workspace/cli fragments unexpectedly marked global: %+v", fragments)
	}
	if renderRules(fragments) != "global base\n\nglobal extra\n\nworkspace base\n\nworkspace extra\n\ncli rule" {
		t.Fatalf("renderRules() = %q", renderRules(fragments))
	}
}

func TestCompilePromptFailsWhenPromptCannotBeTrimmedEnough(t *testing.T) {
	globalRoot := t.TempDir()
	workspaceRoot := t.TempDir()
	compiled, err := CompilePrompt(CompileInput{
		GlobalRuleRoot: globalRoot,
		WorkspaceRoot:  workspaceRoot,
		RuleSet:        "base",
		Context: map[string]any{
			"provider": ProviderCodex,
			"mode":     ModeInspect,
		},
		UserPrompt: strings.Repeat("x", compiledPromptLimit*2),
	})
	if err == nil {
		t.Fatalf("CompilePrompt() = %+v, want error", compiled)
	}
	if ErrorCode(err) != CodeConfigInvalid {
		t.Fatalf("CompilePrompt() error code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
	}
}
