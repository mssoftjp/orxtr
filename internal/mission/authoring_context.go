package mission

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	contextx "github.com/mssoftjp/orxtr/internal/contextx"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

const (
	draftInstructionLimit = 2
	draftInstructionBytes = 4 * 1024
	draftDocLimit         = 3
	draftDocBytes         = 2 * 1024
	draftSignalPathLimit  = 20
)

func collectAuthoringContext(cfg schema.Config, workspace schema.WorkspaceInfo) (map[string]any, error) {
	collector := contextx.New(contextx.Dependencies{
		FileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		RealPath: func(path string) (string, error) {
			return filepath.EvalSymlinks(path)
		},
		ReadFile:    os.ReadFile,
		ExecCommand: exec.Command,
		GitRoot:     workspacepkg.GitRoot,
	})
	instructionSnippets, err := draftInstructionSnippets(collector, workspace.WorkspaceRoot)
	if err != nil {
		return nil, err
	}
	docSnippets := draftDocumentSnippets(workspace.WorkspaceRoot)
	filesPresent, matchedPaths := draftRepoSignals(workspace.WorkspaceRoot)
	topLevelDirs := draftTopLevelDirs(workspace.WorkspaceRoot)

	contextData := map[string]any{
		"authoring_context": map[string]any{
			"workspace_facts": map[string]any{
				"workspace_root":   workspace.WorkspaceRoot,
				"workspace_name":   filepath.Base(workspace.WorkspaceRoot),
				"is_git_repo":      workspace.IsGitRepo,
				"top_level_dirs":   stringSliceToAny(topLevelDirs),
				"invocation_cwd":   workspace.InvocationCWD,
				"default_rule_set": cfg.DefaultRuleSet,
			},
			"config_defaults": map[string]any{
				"default_provider": cfg.DefaultProvider,
				"default_rule_set": cfg.DefaultRuleSet,
				"context_mode":     cfg.ContextMode,
				"evaluator": map[string]any{
					"enabled":  cfg.Evaluator.Enabled,
					"provider": cfg.Evaluator.Provider,
					"model":    cfg.Evaluator.Model,
					"effort":   cfg.Evaluator.Effort,
				},
			},
			"workspace_instructions": instructionSnippets,
			"docs":                   docSnippets,
			"repo_signals": map[string]any{
				"files_present": stringSliceToAny(filesPresent),
				"matched_paths": stringSliceToAny(matchedPaths),
			},
		},
	}
	return contextData, nil
}

func draftInstructionSnippets(collector *contextx.Collector, workspaceRoot string) ([]any, error) {
	if collector == nil || strings.TrimSpace(workspaceRoot) == "" {
		return nil, nil
	}
	paths, err := collector.DetectAllNativeInstructionPaths(workspaceRoot)
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	if len(paths) > draftInstructionLimit {
		paths = paths[:draftInstructionLimit]
	}
	out := make([]any, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"path":    path,
			"excerpt": truncateDraftText(string(data), draftInstructionBytes),
		})
	}
	return out, nil
}

func draftDocumentSnippets(workspaceRoot string) []any {
	if strings.TrimSpace(workspaceRoot) == "" {
		return nil
	}
	candidates := []string{
		filepath.Join(workspaceRoot, "README.md"),
		filepath.Join(workspaceRoot, "docs", "phased-missions.md"),
		filepath.Join(workspaceRoot, "docs", "architecture.md"),
	}
	out := make([]any, 0, draftDocLimit)
	for _, path := range candidates {
		if len(out) >= draftDocLimit {
			break
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		out = append(out, map[string]any{
			"path":    path,
			"excerpt": truncateDraftText(string(data), draftDocBytes),
		})
	}
	return out
}

func draftRepoSignals(workspaceRoot string) ([]string, []string) {
	if strings.TrimSpace(workspaceRoot) == "" {
		return nil, nil
	}
	presenceCandidates := []string{
		"go.mod",
		"go.sum",
		"package.json",
		"pnpm-lock.yaml",
		"package-lock.json",
		"yarn.lock",
		"tsconfig.json",
		"pyproject.toml",
		"requirements.txt",
		"Cargo.toml",
		"Makefile",
		"justfile",
		"docker-compose.yml",
		"docker-compose.yaml",
	}
	filesPresent := make([]string, 0, len(presenceCandidates))
	for _, rel := range presenceCandidates {
		if _, err := os.Stat(filepath.Join(workspaceRoot, rel)); err == nil {
			filesPresent = append(filesPresent, rel)
		}
	}

	matched := make([]string, 0, draftSignalPathLimit)
	_ = filepath.WalkDir(workspaceRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if len(matched) >= draftSignalPathLimit {
			return filepath.SkipAll
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == ".orxtr" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(workspaceRoot, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, ".github/workflows/") ||
			strings.HasSuffix(rel, "_test.go") ||
			strings.Contains(rel, "/tests/") ||
			strings.Contains(rel, "/test/") ||
			strings.Contains(rel, "/spec/") ||
			strings.HasSuffix(rel, ".spec.ts") ||
			strings.HasSuffix(rel, ".test.ts") ||
			strings.HasSuffix(rel, ".test.js") ||
			strings.EqualFold(rel, "Makefile") ||
			strings.EqualFold(rel, "justfile") {
			matched = append(matched, rel)
		}
		return nil
	})
	sort.Strings(filesPresent)
	sort.Strings(matched)
	return filesPresent, matched
}

func draftTopLevelDirs(workspaceRoot string) []string {
	if strings.TrimSpace(workspaceRoot) == "" {
		return nil
	}
	entries, err := os.ReadDir(workspaceRoot)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			out = append(out, entry.Name())
		}
	}
	sort.Strings(out)
	if len(out) > draftSignalPathLimit {
		out = out[:draftSignalPathLimit]
	}
	return out
}

func truncateDraftText(text string, limit int) string {
	text = strings.TrimSpace(text)
	if limit <= 0 || len(text) <= limit {
		return text
	}
	return strings.TrimSpace(text[:limit]) + "\n... [truncated]"
}

func stringSliceToAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}
