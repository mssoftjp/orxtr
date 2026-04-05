package orxtr

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	contextxpkg "github.com/mssoftjp/orxtr/internal/contextx"
	"github.com/mssoftjp/orxtr/internal/execution"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

var missionValidationTemplatePattern = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

type missionValidationArtifactState struct {
	Path      string
	Content   []byte
	Synthetic bool
}

func estimateMissionPromptBudgets(ctx context.Context, store *Store, cfg Config, workspace WorkspaceInfo, m *Mission) ([]missionValidationPhaseBudget, error) {
	if store == nil || m == nil || len(m.Phases) == 0 {
		return nil, nil
	}

	collector := contextCollector()
	artifactState := make(map[string]missionValidationArtifactState)
	budgets := make([]missionValidationPhaseBudget, 0, len(m.Phases))
	priorMutate := false

	for i, phase := range m.Phases {
		providerName := execution.PickString(phase.Provider, cfg.DefaultProvider)
		if providerName == "" {
			providerName = schema.ProviderCodex
		}
		mode := strings.TrimSpace(phase.Mode)
		if mode == "" {
			return nil, Wrap(CodeConfigInvalid, fmt.Sprintf("phase %q must set mode = \"inspect\" or \"mutate\"", phase.Name), nil)
		}
		ruleSet := execution.PickString(phase.RuleSet, cfg.DefaultRuleSet)

		lowerArtifacts, upperArtifacts, rangeWarnings, hasRange, err := buildMissionValidationArtifacts(workspace.WorkspaceRoot, artifactState, phase.Inputs)
		if err != nil {
			return nil, err
		}
		gitDiff, gitDiffStaged, diffWarnings := missionValidationDiffInputs(ctx, workspace, phase, priorMutate)
		warnings := append(rangeWarnings, diffWarnings...)
		warnings = append(warnings, missionValidationClaudeMutateWarnings(cfg, providerName, mode)...)
		eval, check, err := missionPhasePermissionCheck(cfg, phase)
		if err != nil {
			return nil, err
		}
		switch check.Status {
		case schema.PermissionCheckUnknown, schema.PermissionCheckUnsupported:
			warnings = append(warnings, missionPhasePermissionWarning(phase, eval, check))
		}

		lowerPrompt, err := missionpkg.BuildPhasePrompt(missionpkg.PhasePromptInput{
			Mission:       m,
			Phase:         resolvedMissionValidationPhase(phase, providerName, mode, ruleSet),
			PhaseIndex:    i,
			TotalPhases:   len(m.Phases),
			WorkspaceRoot: workspace.WorkspaceRoot,
			Artifacts:     lowerArtifacts,
			GitDiff:       gitDiff,
			GitDiffStaged: gitDiffStaged,
		})
		if err != nil {
			return nil, err
		}
		contextData, nativePaths, _, err := collector.Collect(cfg, workspace, providerName, mode, cfg.ContextMode)
		if err != nil {
			return nil, err
		}
		nativeWarnings, err := contextxpkg.ApplyNativeInstructionPolicy(cfg, nativePaths)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, nativeWarnings...)

		lowerCompiled, err := CompilePrompt(CompileInput{
			GlobalRuleRoot: store.GlobalRulesRoot(),
			WorkspaceRoot:  workspace.WorkspaceRoot,
			RuleSet:        ruleSet,
			Context:        contextData,
			UserPrompt:     lowerPrompt,
		})
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, lowerCompiled.TrimWarnings...)

		budget := missionValidationPhaseBudget{
			Name:                  phase.Name,
			Provider:              providerName,
			Mode:                  mode,
			RuleSet:               ruleSet,
			OnInsufficient:        strings.TrimSpace(phase.OnInsufficient),
			ReworkTarget:          strings.TrimSpace(phase.ReworkTarget),
			InsufficientRouting:   missionValidationInsufficientRouting(phase),
			BudgetExhaustedPolicy: missionpkg.ConfiguredBudgetExhaustedPolicy(m, phase),
			Evaluator:             missionEvaluatorViewForPhase(cfg, m, phase, nil),
			PromptBytes:           len(lowerPrompt),
			RulesBytes:            len(lowerCompiled.RulesText),
			ContextBytes:          len(lowerCompiled.ContextJSON),
			CompiledBytes:         len(lowerCompiled.Prompt),
		}

		if hasRange {
			upperPrompt, err := missionpkg.BuildPhasePrompt(missionpkg.PhasePromptInput{
				Mission:       m,
				Phase:         resolvedMissionValidationPhase(phase, providerName, mode, ruleSet),
				PhaseIndex:    i,
				TotalPhases:   len(m.Phases),
				WorkspaceRoot: workspace.WorkspaceRoot,
				Artifacts:     upperArtifacts,
				GitDiff:       gitDiff,
				GitDiffStaged: gitDiffStaged,
			})
			if err != nil {
				return nil, err
			}
			budget.MaxPromptBytes = len(upperPrompt)

			upperCompiled, err := CompilePrompt(CompileInput{
				GlobalRuleRoot: store.GlobalRulesRoot(),
				WorkspaceRoot:  workspace.WorkspaceRoot,
				RuleSet:        ruleSet,
				Context:        contextData,
				UserPrompt:     upperPrompt,
			})
			if err != nil {
				if ErrorCode(err) != CodeConfigInvalid {
					return nil, err
				}
				budget.MaxCompiledBytes = len(buildCompiledPrompt(string(lowerCompiled.RulesText), lowerCompiled.ContextJSON, upperPrompt))
				warnings = append(warnings, fmt.Sprintf("phase prompt may exceed the 64 KiB compiled prompt budget when prior artifacts stay under %d bytes", missionpkg.DefaultArtifactInlineLimit))
			} else {
				budget.MaxCompiledBytes = len(upperCompiled.Prompt)
				warnings = append(warnings, upperCompiled.TrimWarnings...)
			}
		}

		if phase.Savepoint && mode == ModeInspect {
			warnings = append(warnings, "savepoint=true on an inspect phase records the accepted HEAD boundary and usually produces a no-op savepoint")
		}

		budget.Warnings = dedupeMissionValidationWarnings(warnings)
		budgets = append(budgets, budget)

		for _, output := range phase.Outputs {
			name := strings.TrimSpace(output)
			if name == "" {
				continue
			}
			artifactState[name] = missionValidationArtifactState{
				Path:      missionpkg.WorkspaceMissionArtifactPath(workspace.WorkspaceRoot, "<mission_run_id>", name),
				Synthetic: true,
			}
		}
		if mode == ModeMutate {
			priorMutate = true
		}
	}

	return budgets, nil
}

func missionValidationInsufficientRouting(phase Phase) string {
	action := strings.TrimSpace(phase.OnInsufficient)
	if action == "" {
		return ""
	}
	if action == schema.PhaseOnInsufficientRework {
		target := strings.TrimSpace(phase.ReworkTarget)
		if target == "" {
			return action
		}
		return action + " -> " + target
	}
	return action
}

func resolvedMissionValidationPhase(phase Phase, providerName, mode, ruleSet string) Phase {
	resolved := phase
	resolved.Provider = providerName
	resolved.Mode = mode
	resolved.RuleSet = ruleSet
	return resolved
}

func buildMissionValidationArtifacts(workspaceRoot string, artifactState map[string]missionValidationArtifactState, names []string) ([]missionpkg.ResolvedArtifact, []missionpkg.ResolvedArtifact, []string, bool, error) {
	lower := make([]missionpkg.ResolvedArtifact, 0, len(names))
	upper := make([]missionpkg.ResolvedArtifact, 0, len(names))
	warnings := make([]string, 0, len(names))
	hasRange := false

	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		state, ok := artifactState[name]
		if !ok {
			path := missionpkg.WorkspaceInputPath(workspaceRoot, name)
			data, err := osReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					return nil, nil, nil, false, Wrap(CodeConfigInvalid, fmt.Sprintf("phase input %q could not be estimated because the seed artifact is missing", name), err)
				}
				return nil, nil, nil, false, Wrap(CodeInternal, "read seed artifact for validation", err)
			}
			state = missionValidationArtifactState{
				Path:    path,
				Content: data,
			}
			artifactState[name] = state
		}

		if !state.Synthetic {
			artifact := missionpkg.ResolvedArtifact{Name: name, Path: state.Path, Content: state.Content}
			lower = append(lower, artifact)
			upper = append(upper, artifact)
			continue
		}

		hasRange = true
		warnings = append(warnings, fmt.Sprintf("phase input %q is produced by an earlier phase; budget uses a conservative 0-%d byte estimate", name, missionpkg.DefaultArtifactInlineLimit))
		path := state.Path
		if path == "" {
			path = missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, "<mission_run_id>", name)
		}
		lower = append(lower, missionpkg.ResolvedArtifact{
			Name:    name,
			Path:    path,
			Content: []byte{},
		})
		upper = append(upper, missionpkg.ResolvedArtifact{
			Name:    name,
			Path:    path,
			Content: bytes.Repeat([]byte("x"), missionpkg.DefaultArtifactInlineLimit),
		})
	}

	return lower, upper, warnings, hasRange, nil
}

func missionValidationDiffInputs(ctx context.Context, workspace WorkspaceInfo, phase Phase, priorMutate bool) (string, string, []string) {
	warnings := []string{}
	hasDiff := missionPromptUsesTemplateVar(phase.Prompt, "git:diff")
	hasStaged := missionPromptUsesTemplateVar(phase.Prompt, "git:diff:staged")
	if !hasDiff && !hasStaged {
		return "", "", nil
	}
	if !workspace.IsGitRepo {
		warnings = append(warnings, "git diff template variables resolve to an empty diff outside a git workspace")
		return "", "", warnings
	}
	if priorMutate {
		warnings = append(warnings, "git diff estimate uses the current workspace state before earlier mutate phases run")
	}

	gitDiff := ""
	if hasDiff {
		value, err := missionGitDiff(ctx, workspace.WorkspaceRoot, false)
		if err != nil {
			warnings = append(warnings, "git diff estimate fell back to an empty diff")
		} else {
			gitDiff = value
		}
	}
	gitDiffStaged := ""
	if hasStaged {
		value, err := missionGitDiff(ctx, workspace.WorkspaceRoot, true)
		if err != nil {
			warnings = append(warnings, "staged git diff estimate fell back to an empty diff")
		} else {
			gitDiffStaged = value
		}
	}
	return gitDiff, gitDiffStaged, warnings
}

func missionPromptUsesTemplateVar(prompt, token string) bool {
	matches := missionValidationTemplatePattern.FindAllStringSubmatch(prompt, -1)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		if strings.TrimSpace(match[1]) == token {
			return true
		}
	}
	return false
}

func dedupeMissionValidationWarnings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, warning := range in {
		warning = strings.TrimSpace(warning)
		if warning == "" {
			continue
		}
		if _, ok := seen[warning]; ok {
			continue
		}
		seen[warning] = struct{}{}
		out = append(out, warning)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func missionValidationClaudeMutateWarnings(cfg Config, providerName, mode string) []string {
	if strings.TrimSpace(providerName) != schema.ProviderClaude || strings.TrimSpace(mode) != ModeMutate {
		return nil
	}
	if strings.TrimSpace(cfg.Providers.Claude.PermissionMutate) != "dontAsk" {
		return nil
	}
	tools := cfg.Providers.Claude.AllowedToolsMutate
	if len(tools) == 0 {
		return []string{
			`Claude mutate runs with permission_mutate="dontAsk" but providers.claude.allowed_tools_mutate is empty; file modification tools will be denied`,
		}
	}
	missing := missingClaudeMutateTools(tools, "Edit", "Write", "Bash")
	if len(missing) == 0 {
		return nil
	}
	return []string{
		fmt.Sprintf("Claude mutate runs only auto-approve %s; missing %s may block file edits or shell-based mutation fallbacks", strings.Join(tools, ", "), strings.Join(missing, ", ")),
	}
}

func missingClaudeMutateTools(have []string, required ...string) []string {
	allowed := make(map[string]struct{}, len(have))
	for _, tool := range have {
		tool = strings.TrimSpace(tool)
		if tool == "" {
			continue
		}
		allowed[tool] = struct{}{}
	}
	missing := make([]string, 0, len(required))
	for _, tool := range required {
		if _, ok := allowed[tool]; ok {
			continue
		}
		missing = append(missing, tool)
	}
	return missing
}
