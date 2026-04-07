package rule

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
)

type failAfterFirstMarshal struct {
	calls int
}

func (m *failAfterFirstMarshal) MarshalJSON() ([]byte, error) {
	m.calls++
	if m.calls == 1 {
		return json.Marshal("ok")
	}
	return nil, errors.New("marshal failed")
}

func toAnySlice(values []string) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

func makeRepeated(prefix string, count int) []string {
	values := make([]string, count)
	for i := range values {
		values[i] = prefix + strings.Repeat("x", 64)
	}
	return values
}

func promptBudget(rulesText string, contextJSON []byte) int {
	return CompiledPromptLimit - len(BuildCompiledPrompt(rulesText, contextJSON, ""))
}

func TestResolveRulesAndCompileSuccess(t *testing.T) {
	globalRoot := t.TempDir()
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalRoot, "base.md"), []byte(strings.Repeat("global ", 5000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalRoot, "extra.md"), []byte("extra global"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "ignore.md"), []byte("   "), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("workspace base"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "extra.md"), []byte("workspace extra"), 0o600); err != nil {
		t.Fatal(err)
	}

	fragments, err := ResolveRules(globalRoot, workspaceRoot, "extra", []string{"cli rule", "   "})
	if err != nil {
		t.Fatalf("ResolveRules(): %v", err)
	}
	if len(fragments) != 5 {
		t.Fatalf("ResolveRules() len = %d", len(fragments))
	}

	compiled, err := Compile(CompileInput{
		GlobalRuleRoot: globalRoot,
		WorkspaceRoot:  workspaceRoot,
		RuleSet:        "extra",
		CLIRules:       []string{"cli rule"},
		Context: map[string]any{
			"provider":      "codex",
			"mode":          "inspect",
			"shell_context": strings.Repeat("s", ContextSectionLimit*2),
			"git_context": map[string]any{
				"modified": toAnySlice(makeRepeated("mod", 2000)),
			},
		},
		UserPrompt: strings.Repeat("p", CompiledPromptLimit/2),
	})
	if err != nil {
		t.Fatalf("Compile(): %v", err)
	}
	if len(compiled.Prompt) > CompiledPromptLimit || len(compiled.ContextJSON) > ContextSectionLimit || len(compiled.RulesText) > RuleSectionLimit {
		t.Fatalf("Compile sizes = %d %d %d", len(compiled.Prompt), len(compiled.ContextJSON), len(compiled.RulesText))
	}
	if !strings.Contains(string(compiled.Prompt), "User request") || compiled.PromptHash == "" {
		t.Fatalf("Compile prompt/hash = %#v", compiled)
	}
	for _, needle := range []string{
		"## Final response format",
		"Return exactly one raw JSON object.",
		"Do not use `summary`; use `summary_md`.",
		"Optional top-level keys when requested by the task: artifacts.",
		"\"task_state\": \"done\"",
		"\"summary_md\": \"Concise Markdown summary of the result.\"",
	} {
		if !strings.Contains(string(compiled.Prompt), needle) {
			t.Fatalf("compiled prompt missing %q:\n%s", needle, compiled.Prompt)
		}
	}
	for _, needle := range []string{
		"trimmed shell context to fit the prompt budget",
		"trimmed git paths from context to fit the prompt budget",
		"trimmed global rules to fit the prompt budget",
	} {
		if !strings.Contains(strings.Join(compiled.TrimWarnings, "\n"), needle) {
			t.Fatalf("TrimWarnings = %#v, want %q", compiled.TrimWarnings, needle)
		}
	}

	schemaText := string(StructuredResultSchema())
	if !strings.Contains(schemaText, `"task_state"`) || !strings.Contains(schemaText, `"retryable_error"`) || !strings.Contains(schemaText, `"artifacts"`) {
		t.Fatalf("StructuredResultSchema() = %q", schemaText)
	}

	evaluatorSchemaText := string(EvaluatorStructuredResultSchema())
	for _, needle := range []string{`"evaluator_payload"`, `"required": ["task_state", "summary_md", "next_action", "questions", "warnings", "evaluator_payload"]`} {
		if !strings.Contains(evaluatorSchemaText, needle) {
			t.Fatalf("EvaluatorStructuredResultSchema() missing %q:\n%s", needle, evaluatorSchemaText)
		}
	}
}

func TestRuleFailuresAndHelpers(t *testing.T) {
	t.Run("read rule file error", func(t *testing.T) {
		globalRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(globalRoot, "base.md"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := ResolveRules(globalRoot, t.TempDir(), "base", nil); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResolveRules(read error) code = %q", errs.Code(err))
		}
	})

	t.Run("marshal failures and overflow", func(t *testing.T) {
		globalRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(globalRoot, "base.md"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := Compile(CompileInput{
			GlobalRuleRoot: globalRoot,
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context:        map[string]any{"provider": "codex"},
			UserPrompt:     "prompt",
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Compile(resolve rules error) code = %q", errs.Code(err))
		}

		if _, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context:        map[string]any{"bad": func() {}},
			UserPrompt:     "prompt",
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Compile(marshal error) code = %q", errs.Code(err))
		}

		if _, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider":      "codex",
				"mode":          "inspect",
				"bad":           &failAfterFirstMarshal{},
				"shell_context": strings.Repeat("x", ContextSectionLimit*2),
			},
			UserPrompt: "prompt",
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Compile(remarshal context json) code = %q", errs.Code(err))
		}

		if _, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"bad":      &failAfterFirstMarshal{},
				"git_context": map[string]any{
					"staged": toAnySlice(makeRepeated("stage", 2000)),
				},
			},
			UserPrompt: "prompt",
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Compile(remarshal trimmed context) code = %q", errs.Code(err))
		}

		if _, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider":      "codex",
				"mode":          "inspect",
				"bad":           &failAfterFirstMarshal{},
				"shell_context": "small",
			},
			UserPrompt: strings.Repeat("p", CompiledPromptLimit),
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Compile(remarshal prompt context shell) code = %q", errs.Code(err))
		}

		if _, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"bad":      &failAfterFirstMarshal{},
				"git_context": map[string]any{
					"modified": toAnySlice(makeRepeated("mod", 2000)),
				},
			},
			UserPrompt: strings.Repeat("p", CompiledPromptLimit),
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Compile(remarshal prompt context git) code = %q", errs.Code(err))
		}

		if _, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
			},
			UserPrompt: strings.Repeat("p", CompiledPromptLimit),
		}); errs.Code(err) != errs.CodeConfigInvalid {
			t.Fatalf("Compile(overflow) code = %q", errs.Code(err))
		}
	})

	t.Run("helper wrappers", func(t *testing.T) {
		if cloned := CloneMap(nil); len(cloned) != 0 {
			t.Fatalf("CloneMap(nil) = %#v", cloned)
		}
		ctx := map[string]any{"git_context": "bad"}
		TrimGitPaths(ctx)
		if ctx["git_context"] != "bad" {
			t.Fatalf("TrimGitPaths(non-map) = %#v", ctx)
		}

		ctx = map[string]any{
			"git_context": map[string]any{
				"staged":    []any{"a", "b"},
				"modified":  []any{"c"},
				"untracked": []any{"d"},
			},
		}
		TrimGitPaths(ctx)
		if got := len(ctx["git_context"].(map[string]any)["staged"].([]any)); got != 1 {
			t.Fatalf("TrimGitPaths(staged) len = %d", got)
		}
		delete(ctx["git_context"].(map[string]any), "staged")
		TrimGitPaths(ctx)
		if got := len(ctx["git_context"].(map[string]any)["modified"].([]any)); got != 0 {
			t.Fatalf("TrimGitPaths(modified) len = %d", got)
		}
		delete(ctx["git_context"].(map[string]any), "modified")
		TrimGitPaths(ctx)
		if got := len(ctx["git_context"].(map[string]any)["untracked"].([]any)); got != 0 {
			t.Fatalf("TrimGitPaths(untracked) len = %d", got)
		}

		if got := RenderRules([]Fragment{{Content: "  "}, {Content: "rule"}}); got != "rule" {
			t.Fatalf("RenderRules() = %q", got)
		}
		if got := TrimGlobalRules([]Fragment{{Content: "global", Global: true}, {Content: "workspace"}}); len(got) != 1 || got[0].Content != "workspace" {
			t.Fatalf("TrimGlobalRules() = %#v", got)
		}

		prompt := string(BuildCompiledPrompt("rules", []byte(`{"k":"v"}`), "user"))
		if !strings.Contains(prompt, "## Rules") || !strings.Contains(prompt, "## Workspace context") {
			t.Fatalf("BuildCompiledPrompt() = %q", prompt)
		}
	})

	t.Run("resolve rules skips empty candidates", func(t *testing.T) {
		globalRoot := t.TempDir()
		workspaceRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(globalRoot, "base.md"), []byte("global"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(globalRoot, "extra.md"), []byte("   \n"), 0o600); err != nil {
			t.Fatal(err)
		}

		fragments, err := ResolveRules(globalRoot, workspaceRoot, "extra", nil)
		if err != nil {
			t.Fatalf("ResolveRules(empty candidate): %v", err)
		}
		if len(fragments) != 1 || fragments[0].Content != "global" {
			t.Fatalf("ResolveRules(empty candidate) = %#v", fragments)
		}
	})

	t.Run("successful convergence branches", func(t *testing.T) {
		baseContext := map[string]any{
			"provider": "codex",
			"mode":     "inspect",
		}
		baseContextJSON, err := json.Marshal(baseContext)
		if err != nil {
			t.Fatal(err)
		}

		shellContext := CloneMap(baseContext)
		shellContext["shell_context"] = strings.Repeat("s", 4096)
		shellContextJSON, err := json.Marshal(shellContext)
		if err != nil {
			t.Fatal(err)
		}
		if len(shellContextJSON) > ContextSectionLimit {
			t.Fatalf("shell context json len = %d, want <= %d", len(shellContextJSON), ContextSectionLimit)
		}
		shellUserPromptLen := promptBudget("", baseContextJSON)
		if shellUserPromptLen <= 0 {
			t.Fatalf("shell user prompt len = %d", shellUserPromptLen)
		}
		compiled, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context:        shellContext,
			UserPrompt:     strings.Repeat("p", shellUserPromptLen),
		})
		if err != nil {
			t.Fatalf("Compile(shell prompt trim success): %v", err)
		}
		if len(compiled.Prompt) > CompiledPromptLimit {
			t.Fatalf("compiled prompt too large = %d", len(compiled.Prompt))
		}

		compiled, err = Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"other":    strings.Repeat("x", ContextSectionLimit*2),
			},
			UserPrompt: "prompt",
		})
		if err != nil {
			t.Fatalf("Compile(no-change trim success): %v", err)
		}
		if len(compiled.ContextJSON) <= ContextSectionLimit {
			t.Fatalf("ContextJSON len = %d, want > %d", len(compiled.ContextJSON), ContextSectionLimit)
		}

		globalRoot := t.TempDir()
		workspaceRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(globalRoot, "base.md"), []byte(strings.Repeat("global ", 6000)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("workspace"), 0o600); err != nil {
			t.Fatal(err)
		}
		compiled, err = Compile(CompileInput{
			GlobalRuleRoot: globalRoot,
			WorkspaceRoot:  workspaceRoot,
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
			},
			UserPrompt: "prompt",
		})
		if err != nil {
			t.Fatalf("Compile(rule trim success): %v", err)
		}
		if len(compiled.RulesText) > RuleSectionLimit || len(compiled.Prompt) > CompiledPromptLimit {
			t.Fatalf("rule trim sizes = %d %d", len(compiled.RulesText), len(compiled.Prompt))
		}

		workspaceRoot = t.TempDir()
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte(strings.Repeat("workspace ", 6000)), 0o600); err != nil {
			t.Fatal(err)
		}
		compiled, err = Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  workspaceRoot,
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
			},
			UserPrompt: "prompt",
		})
		if err != nil {
			t.Fatalf("Compile(rule truncation success): %v", err)
		}
		if len(compiled.RulesText) > RuleSectionLimit {
			t.Fatalf("truncated rules len = %d", len(compiled.RulesText))
		}

		gitPromptContext := map[string]any{
			"provider": "codex",
			"mode":     "inspect",
			"git_context": map[string]any{
				"modified": toAnySlice(makeRepeated("mod", 1)),
			},
		}
		gitPromptContextJSON, err := json.Marshal(gitPromptContext)
		if err != nil {
			t.Fatal(err)
		}
		gitPromptUserLen := promptBudget("", gitPromptContextJSON) + 1
		if gitPromptUserLen <= 0 {
			t.Fatalf("git prompt user len = %d", gitPromptUserLen)
		}
		if _, err := Compile(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"bad":      &failAfterFirstMarshal{},
				"git_context": map[string]any{
					"modified": toAnySlice(makeRepeated("mod", 1)),
				},
			},
			UserPrompt: strings.Repeat("p", gitPromptUserLen),
		}); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Compile(prompt git remarshal error) code = %q", errs.Code(err))
		}

		globalRoot = t.TempDir()
		workspaceRoot = t.TempDir()
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(globalRoot, "base.md"), []byte(strings.Repeat("global ", 1000)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), []byte("workspace"), 0o600); err != nil {
			t.Fatal(err)
		}
		rules, err := ResolveRules(globalRoot, workspaceRoot, "base", nil)
		if err != nil {
			t.Fatal(err)
		}
		rulesText := RenderRules(rules)
		trimmedRulesText := renderRules(trimGlobalRules(rules))
		if rulesText == trimmedRulesText {
			t.Fatalf("rules text did not shrink after trimming globals")
		}
		ruleTrimUserLen := promptBudget(trimmedRulesText, baseContextJSON)
		if ruleTrimUserLen <= 0 {
			t.Fatalf("rule trim user prompt len = %d", ruleTrimUserLen)
		}
		compiled, err = Compile(CompileInput{
			GlobalRuleRoot: globalRoot,
			WorkspaceRoot:  workspaceRoot,
			RuleSet:        "base",
			Context:        baseContext,
			UserPrompt:     strings.Repeat("p", ruleTrimUserLen),
		})
		if err != nil {
			t.Fatalf("Compile(global rule trim in prompt loop): %v", err)
		}
		if len(compiled.Prompt) > CompiledPromptLimit {
			t.Fatalf("global rule trim prompt too large = %d", len(compiled.Prompt))
		}
	})
}
