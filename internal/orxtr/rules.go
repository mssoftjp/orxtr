package orxtr

import (
	"fmt"

	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
)

const (
	compiledPromptLimit = rulepkg.CompiledPromptLimit
	ruleSectionLimit    = rulepkg.RuleSectionLimit
	contextSectionLimit = rulepkg.ContextSectionLimit
)

type ruleFragment = rulepkg.Fragment
type CompileInput = rulepkg.CompileInput

func ResolveRules(globalRuleRoot, workspaceRoot, ruleSet string, cliRules []string) ([]ruleFragment, error) {
	return rulepkg.ResolveRules(globalRuleRoot, workspaceRoot, ruleSet, cliRules)
}

func CompilePrompt(input CompileInput) (CompileResult, error) {
	return rulepkg.Compile(input)
}

func renderRules(fragments []ruleFragment) string {
	return rulepkg.RenderRules(fragments)
}

func trimGlobalRules(fragments []ruleFragment) []ruleFragment {
	return rulepkg.TrimGlobalRules(fragments)
}

func trimGitPaths(ctx map[string]any) {
	rulepkg.TrimGitPaths(ctx)
}

func buildCompiledPrompt(rulesText string, contextJSON []byte, userPrompt string) []byte {
	return rulepkg.BuildCompiledPrompt(rulesText, contextJSON, userPrompt)
}

func cloneMap(in map[string]any) map[string]any {
	return rulepkg.CloneMap(in)
}

func StructuredResultSchema() []byte {
	return rulepkg.StructuredResultSchema()
}

func RunEventErrorf(format string, args ...any) error {
	return Wrap(CodeInternal, fmt.Sprintf(format, args...), nil)
}
