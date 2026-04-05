package orxtr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/contextx"
)

func TestCompilePromptTrimsShellContextBeforeLocalRules(t *testing.T) {
	globalRoot := filepath.Join(t.TempDir(), "global-rules")
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
		t.Fatalf("mkdir workspace rules: %v", err)
	}
	if err := os.MkdirAll(globalRoot, 0o700); err != nil {
		t.Fatalf("mkdir global rules: %v", err)
	}

	globalText := strings.Repeat("global-rule-line\n", 2500)
	if err := os.WriteFile(filepath.Join(globalRoot, "base.md"), []byte(globalText), 0o600); err != nil {
		t.Fatalf("write global rule: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("workspace-keep"), 0o600); err != nil {
		t.Fatalf("write workspace rule: %v", err)
	}

	contextData := map[string]any{
		"provider": "codex",
		"mode":     "inspect",
		"shell_context": map[string]any{
			"command": strings.Repeat("x", 20000),
		},
		"git_context": map[string]any{
			"branch":    "main",
			"head":      "abc1234",
			"dirty":     true,
			"staged":    contextx.ToAnySlice(makeRepeatedPaths("staged", 800)),
			"modified":  contextx.ToAnySlice(makeRepeatedPaths("modified", 800)),
			"untracked": contextx.ToAnySlice(makeRepeatedPaths("untracked", 800)),
		},
	}

	compiled, err := CompilePrompt(CompileInput{
		GlobalRuleRoot: globalRoot,
		WorkspaceRoot:  workspaceRoot,
		RuleSet:        "base",
		Context:        contextData,
		UserPrompt:     "inspect current state",
	})
	if err != nil {
		t.Fatalf("CompilePrompt(): %v", err)
	}

	if got := len(compiled.Prompt); got > compiledPromptLimit {
		t.Fatalf("prompt size = %d, want <= %d", got, compiledPromptLimit)
	}
	if got := len(compiled.ContextJSON); got > contextSectionLimit {
		t.Fatalf("context size = %d, want <= %d", got, contextSectionLimit)
	}
	if got := len(compiled.RulesText); got > ruleSectionLimit {
		t.Fatalf("rules size = %d, want <= %d", got, ruleSectionLimit)
	}
	if !strings.Contains(string(compiled.Prompt), "workspace-keep") {
		t.Fatalf("compiled prompt dropped workspace-local rules")
	}
	if !strings.Contains(string(compiled.Prompt), "Return exactly one raw JSON object.") {
		t.Fatalf("compiled prompt missing raw JSON instruction:\n%s", compiled.Prompt)
	}
	if !strings.Contains(string(compiled.Prompt), "\"next_action\": \"none\"") {
		t.Fatalf("compiled prompt missing JSON template:\n%s", compiled.Prompt)
	}

	var trimmed map[string]any
	if err := json.Unmarshal(compiled.ContextJSON, &trimmed); err != nil {
		t.Fatalf("unmarshal context json: %v", err)
	}
	if _, ok := trimmed["shell_context"]; ok {
		t.Fatalf("shell_context should be removed first when trimming context")
	}
}

func TestCompilePromptAdditionalOverflowBranches(t *testing.T) {
	t.Run("prompt overflow removes shell context successfully", func(t *testing.T) {
		var compiled CompileResult
		var err error
		found := false
		for _, shellSize := range []int{2048, 4096, 8192, 12000} {
			compiled, err = CompilePrompt(CompileInput{
				GlobalRuleRoot: t.TempDir(),
				WorkspaceRoot:  t.TempDir(),
				RuleSet:        "base",
				Context: map[string]any{
					"provider": "codex",
					"mode":     "inspect",
					"shell_context": map[string]any{
						"command": strings.Repeat("x", shellSize),
					},
				},
				UserPrompt: strings.Repeat("p", compiledPromptLimit-2048),
			})
			if err == nil {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("CompilePrompt(shell_context trimmed) did not converge: %v", err)
		}
		var contextJSON map[string]any
		if err := json.Unmarshal(compiled.ContextJSON, &contextJSON); err != nil {
			t.Fatalf("Unmarshal(context): %v", err)
		}
		if _, ok := contextJSON["shell_context"]; ok {
			t.Fatalf("shell_context still present after prompt trimming")
		}
	})

	t.Run("prompt overflow git remarshal failure", func(t *testing.T) {
		if _, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"bad":      &failAfterFirstMarshal{},
				"git_context": map[string]any{
					"modified": contextx.ToAnySlice(makeRepeatedPaths("mod", 2000)),
				},
			},
			UserPrompt: strings.Repeat("p", compiledPromptLimit+1024),
		}); ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(prompt git remarshal fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}

func makeRepeatedPaths(prefix string, count int) []string {
	out := make([]string, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, prefix+"/"+strings.Repeat("x", 32)+"/file-"+strings.Repeat("y", 16))
	}
	return out
}
