package rule

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const (
	CompiledPromptLimit = 64 * 1024
	RuleSectionLimit    = 24 * 1024
	ContextSectionLimit = 16 * 1024
)

type Fragment struct {
	Content string
	Global  bool
}

type CompileInput struct {
	GlobalRuleRoot string
	WorkspaceRoot  string
	RuleSet        string
	CLIRules       []string
	Context        map[string]any
	UserPrompt     string
}

func ResolveRules(globalRuleRoot, workspaceRoot, ruleSet string, cliRules []string) ([]Fragment, error) {
	candidates := []struct {
		Path   string
		Global bool
	}{
		{Path: filepath.Join(globalRuleRoot, "base.md"), Global: true},
		{Path: filepath.Join(globalRuleRoot, ruleSet+".md"), Global: true},
		{Path: filepath.Join(workspaceRoot, ".orxtr", "rules", "base.md"), Global: false},
		{Path: filepath.Join(workspaceRoot, ".orxtr", "rules", ruleSet+".md"), Global: false},
	}
	fragments := make([]Fragment, 0, len(candidates)+len(cliRules))
	for _, candidate := range candidates {
		if candidate.Path == "" || !fileExists(candidate.Path) {
			continue
		}
		data, err := os.ReadFile(candidate.Path)
		if err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "read rule file", err)
		}
		text := strings.TrimSpace(string(data))
		if text == "" {
			continue
		}
		fragments = append(fragments, Fragment{Content: text, Global: candidate.Global})
	}
	for _, rule := range cliRules {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}
		fragments = append(fragments, Fragment{Content: rule, Global: false})
	}
	return fragments, nil
}

func Compile(input CompileInput) (schema.CompileResult, error) {
	rules, err := ResolveRules(input.GlobalRuleRoot, input.WorkspaceRoot, input.RuleSet, input.CLIRules)
	if err != nil {
		return schema.CompileResult{}, err
	}
	trimWarnings := []string{}
	addTrimWarning := func(message string) {
		if message == "" || slices.Contains(trimWarnings, message) {
			return
		}
		trimWarnings = append(trimWarnings, message)
	}
	contextCopy := CloneMap(input.Context)
	contextJSON, err := json.Marshal(contextCopy)
	if err != nil {
		return schema.CompileResult{}, errs.Wrap(errs.CodeInternal, "marshal context json", err)
	}
	if len(contextJSON) > ContextSectionLimit {
		if _, ok := contextCopy["shell_context"]; ok {
			delete(contextCopy, "shell_context")
			addTrimWarning("trimmed shell context to fit the prompt budget")
			contextJSON, err = json.Marshal(contextCopy)
			if err != nil {
				return schema.CompileResult{}, errs.Wrap(errs.CodeInternal, "remarshal context json", err)
			}
		}
	}
	for len(contextJSON) > ContextSectionLimit {
		TrimGitPaths(contextCopy)
		addTrimWarning("trimmed git paths from context to fit the prompt budget")
		next, err := json.Marshal(contextCopy)
		if err != nil {
			return schema.CompileResult{}, errs.Wrap(errs.CodeInternal, "remarshal trimmed context", err)
		}
		if bytes.Equal(next, contextJSON) {
			break
		}
		contextJSON = next
	}

	rulesText := renderRules(rules)
	if len(rulesText) > RuleSectionLimit {
		rules = trimGlobalRules(rules)
		rulesText = renderRules(rules)
		addTrimWarning("trimmed global rules to fit the prompt budget")
	}
	if len(rulesText) > RuleSectionLimit {
		rulesText = rulesText[len(rulesText)-RuleSectionLimit:]
		addTrimWarning("trimmed the rules section tail to fit the prompt budget")
	}

	prompt := BuildCompiledPrompt(rulesText, contextJSON, input.UserPrompt)
	for len(prompt) > CompiledPromptLimit {
		changed := false
		if _, ok := contextCopy["shell_context"]; ok {
			delete(contextCopy, "shell_context")
			addTrimWarning("trimmed shell context to fit the prompt budget")
			contextJSON, err = json.Marshal(contextCopy)
			if err != nil {
				return schema.CompileResult{}, errs.Wrap(errs.CodeInternal, "remarshal prompt context", err)
			}
			changed = true
		} else {
			before := string(contextJSON)
			TrimGitPaths(contextCopy)
			addTrimWarning("trimmed git paths from context to fit the prompt budget")
			contextJSON, err = json.Marshal(contextCopy)
			if err != nil {
				return schema.CompileResult{}, errs.Wrap(errs.CodeInternal, "remarshal prompt context", err)
			}
			changed = before != string(contextJSON)
			if !changed {
				nextRules := trimGlobalRules(rules)
				nextRulesText := renderRules(nextRules)
				if nextRulesText != rulesText {
					rules = nextRules
					rulesText = nextRulesText
					addTrimWarning("trimmed global rules to fit the prompt budget")
					changed = true
				}
			}
		}
		prompt = BuildCompiledPrompt(rulesText, contextJSON, input.UserPrompt)
		if !changed {
			return schema.CompileResult{}, errs.Wrap(errs.CodeConfigInvalid, "compiled prompt exceeds 64 KiB after allowed trimming", nil)
		}
	}
	return schema.CompileResult{
		Prompt:       prompt,
		ContextJSON:  contextJSON,
		RulesText:    []byte(rulesText),
		PromptHash:   hashBytes(prompt),
		TrimWarnings: trimWarnings,
	}, nil
}

func RenderRules(fragments []Fragment) string {
	return renderRules(fragments)
}

func TrimGlobalRules(fragments []Fragment) []Fragment {
	return trimGlobalRules(fragments)
}

func BuildCompiledPrompt(rulesText string, contextJSON []byte, userPrompt string) []byte {
	var buf bytes.Buffer
	buf.WriteString("# orxtr runtime contract\n\n")
	buf.WriteString("You are running under orxtr, a local CLI orchestrator.\n\n")
	buf.WriteString("## Hard constraints\n")
	buf.WriteString("- Obey the provider sandbox and approval settings.\n")
	buf.WriteString("- The final response must satisfy the JSON schema supplied separately.\n")
	buf.WriteString("- Use task_state exactly as defined below.\n\n")
	buf.WriteString("## task_state semantics\n")
	buf.WriteString("- done: the task can be considered complete for this run.\n")
	buf.WriteString("- needs_input: more user input is required.\n")
	buf.WriteString("- blocked: the request cannot proceed under the current policy or repository state.\n")
	buf.WriteString("- retryable_error: the run encountered a problem that may succeed on retry.\n\n")
	buf.WriteString("## Final response format\n")
	buf.WriteString("- Return exactly one raw JSON object.\n")
	buf.WriteString("- Do not wrap the JSON in markdown fences.\n")
	buf.WriteString("- Do not add prose, explanation, status text, or tool narration before or after the JSON.\n")
	buf.WriteString("- Required top-level keys: task_state, summary_md, next_action, questions, warnings.\n")
	buf.WriteString("- Optional top-level keys when requested by the task: artifacts.\n")
	buf.WriteString("- Do not add other top-level keys.\n")
	buf.WriteString("- Do not use `summary`; use `summary_md`.\n")
	buf.WriteString("- For `done`, `blocked`, and `retryable_error`, set `questions` to [] unless follow-up questions are explicitly required by the schema.\n")
	buf.WriteString("- For `needs_input`, `questions` must contain at least one concrete user question.\n")
	buf.WriteString("- If there are no warnings, set `warnings` to [].\n")
	buf.WriteString("- If there is no follow-up action, set `next_action` to \"none\".\n")
	buf.WriteString("- Base your answer on this template and fill in the values without changing the keys:\n")
	buf.WriteString("```json\n")
	buf.WriteString("{\n")
	buf.WriteString("  \"task_state\": \"done\",\n")
	buf.WriteString("  \"summary_md\": \"Concise Markdown summary of the result.\",\n")
	buf.WriteString("  \"next_action\": \"none\",\n")
	buf.WriteString("  \"questions\": [],\n")
	buf.WriteString("  \"warnings\": []\n")
	buf.WriteString("}\n")
	buf.WriteString("```\n\n")
	buf.WriteString("## Rules\n")
	buf.WriteString(rulesText)
	buf.WriteString("\n\n## Workspace context\n```json\n")
	buf.Write(contextJSON)
	buf.WriteString("\n```\n\n## User request\n")
	buf.WriteString(userPrompt)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func CloneMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		switch typed := value.(type) {
		case map[string]any:
			out[key] = CloneMap(typed)
		case []any:
			cloned := make([]any, len(typed))
			copy(cloned, typed)
			out[key] = cloned
		default:
			out[key] = typed
		}
	}
	return out
}

func TrimGitPaths(ctx map[string]any) {
	value, ok := ctx["git_context"]
	if !ok {
		return
	}
	gitMap, ok := value.(map[string]any)
	if !ok {
		return
	}
	for _, key := range []string{"staged", "modified", "untracked"} {
		list, ok := gitMap[key].([]any)
		if ok && len(list) > 0 {
			gitMap[key] = list[:len(list)-1]
			return
		}
	}
}

func StructuredResultSchema() []byte {
	return []byte(`{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "task_state": {
      "type": "string",
      "enum": ["done", "needs_input", "blocked", "retryable_error"]
    },
    "summary_md": { "type": "string" },
    "next_action": { "type": "string" },
    "questions": {
      "type": "array",
      "items": { "type": "string" }
    },
    "warnings": {
      "type": "array",
      "items": { "type": "string" }
    },
    "artifacts": {
      "type": "object",
      "additionalProperties": { "type": "string" }
    }
  },
  "required": ["task_state", "summary_md", "next_action", "questions", "warnings"],
  "additionalProperties": false
}
`)
}

func EvaluatorStructuredResultSchema() []byte {
	return []byte(`{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "task_state": {
      "type": "string",
      "enum": ["done", "needs_input", "blocked", "retryable_error"]
    },
    "summary_md": { "type": "string" },
    "next_action": { "type": "string" },
    "questions": {
      "type": "array",
      "items": { "type": "string" }
    },
    "warnings": {
      "type": "array",
      "items": { "type": "string" }
    },
    "evaluator_payload": {
      "type": "string"
    }
  },
  "required": ["task_state", "summary_md", "next_action", "questions", "warnings", "evaluator_payload"],
  "additionalProperties": false
}
`)
}

func renderRules(fragments []Fragment) string {
	parts := make([]string, 0, len(fragments))
	for _, fragment := range fragments {
		if strings.TrimSpace(fragment.Content) == "" {
			continue
		}
		parts = append(parts, strings.TrimSpace(fragment.Content))
	}
	return strings.Join(parts, "\n\n")
}

func trimGlobalRules(fragments []Fragment) []Fragment {
	out := append([]Fragment(nil), fragments...)
	for i, fragment := range out {
		if fragment.Global {
			return append(out[:i], out[i+1:]...)
		}
	}
	return out
}

func hashBytes(in []byte) string {
	sum := sha256.Sum256(in)
	return hex.EncodeToString(sum[:])
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
