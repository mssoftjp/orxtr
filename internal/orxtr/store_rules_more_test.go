package orxtr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/contextx"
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

func TestCompilePromptMoreFailureBranches(t *testing.T) {
	t.Run("resolve rules error", func(t *testing.T) {
		workspaceRoot := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), 0o700); err != nil {
			t.Fatalf("MkdirAll(blocked rule): %v", err)
		}
		if _, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  workspaceRoot,
			RuleSet:        "base",
			Context:        map[string]any{"provider": "codex", "mode": "inspect"},
			UserPrompt:     "prompt",
		}); ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(resolve rules error) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("context remarshal failure after shell removal", func(t *testing.T) {
		if _, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider":      "codex",
				"mode":          "inspect",
				"bad":           &failAfterFirstMarshal{},
				"shell_context": strings.Repeat("x", contextSectionLimit*2),
			},
			UserPrompt: "prompt",
		}); ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(remarshal context json) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("trimmed context remarshal failure", func(t *testing.T) {
		if _, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"bad":      &failAfterFirstMarshal{},
				"git_context": map[string]any{
					"staged": contextx.ToAnySlice(makeRepeatedPaths("stage", 2000)),
				},
			},
			UserPrompt: "prompt",
		}); ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(remarshal trimmed context) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("prompt remarshal failure after shell removal", func(t *testing.T) {
		if _, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider":      "codex",
				"mode":          "inspect",
				"bad":           &failAfterFirstMarshal{},
				"shell_context": "small",
			},
			UserPrompt: strings.Repeat("p", compiledPromptLimit),
		}); ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(remarshal prompt context shell) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("prompt remarshal failure after git trimming and unchanged overflow", func(t *testing.T) {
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
			UserPrompt: strings.Repeat("p", compiledPromptLimit),
		}); ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(remarshal prompt context git) code = %q, want %q", ErrorCode(err), CodeInternal)
		}

		if _, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
			},
			UserPrompt: strings.Repeat("p", compiledPromptLimit),
		}); ErrorCode(err) != CodeConfigInvalid {
			t.Fatalf("CompilePrompt(unchanged overflow) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
		}
	})

	t.Run("prompt remarshal failure after prompt-loop git trim", func(t *testing.T) {
		if _, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: t.TempDir(),
			WorkspaceRoot:  t.TempDir(),
			RuleSet:        "base",
			Context: map[string]any{
				"provider": "codex",
				"mode":     "inspect",
				"git_context": map[string]any{
					"modified": []any{&failAfterFirstMarshal{}, "tail"},
				},
			},
			UserPrompt: strings.Repeat("p", compiledPromptLimit),
		}); ErrorCode(err) != CodeInternal {
			t.Fatalf("CompilePrompt(prompt-loop git remarshal) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})
}
