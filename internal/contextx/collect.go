package contextx

import (
	"os"
	"os/exec"
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

// Dependencies holds the external functions needed by the context collector.
type Dependencies struct {
	FileExists      func(string) bool
	RealPath        func(string) (string, error)
	ReadFile        func(string) ([]byte, error)
	ReadJSON        func(string, any) error
	WriteJSONAtomic func(string, any, os.FileMode) error
	ExecCommand     func(string, ...string) *exec.Cmd
	StateRoot       func() (string, error)
	EnsureDir       func(string, os.FileMode) error
	GitRoot         func(string) (string, error)
}

// Collector gathers workspace context for orxtr runs.
type Collector struct {
	deps Dependencies
}

// New creates a Collector with the given dependencies.
func New(deps Dependencies) *Collector {
	return &Collector{deps: deps}
}

// Collect gathers workspace context data, native instruction paths,
// and an optional git snapshot.
func (c *Collector) Collect(cfg schema.Config, workspace schema.WorkspaceInfo, providerName, mode, contextMode string) (map[string]any, []string, *schema.GitSnapshot, error) {
	contextData := map[string]any{
		"provider": providerName,
		"mode":     mode,
	}
	nativePaths, err := c.DetectNativeInstructionPaths(workspace.WorkspaceRoot, providerName)
	if err != nil {
		return nil, nil, nil, err
	}
	switch contextMode {
	case "none":
		return contextData, nativePaths, nil, nil
	case "minimal":
		contextData["workspace_root"] = workspace.WorkspaceRoot
		contextData["invocation_cwd"] = workspace.InvocationCWD
		contextData["relative_cwd"] = workspace.RelativeCWD
		return contextData, nativePaths, nil, nil
	default:
		contextData["workspace_root"] = workspace.WorkspaceRoot
		contextData["invocation_cwd"] = workspace.InvocationCWD
		contextData["relative_cwd"] = workspace.RelativeCWD
		contextData["native_instruction_paths"] = nativePaths
		includeGitPaths := includeGitPathLists(mode, contextMode)
		includeShell := includeShellContext(mode, contextMode)
		var gitSnapshot *schema.GitSnapshot
		if cfg.Context.IncludeGit && workspace.IsGitRepo {
			gitSnapshot, err = c.CaptureGitSnapshot(workspace.WorkspaceRoot, cfg.Context.MaxGitPaths)
			if err != nil {
				return nil, nil, nil, err
			}
			if gitSnapshot != nil {
				gitContext := map[string]any{
					"branch": gitSnapshot.Branch,
					"head":   gitSnapshot.Head,
					"dirty":  gitSnapshot.Dirty,
				}
				if includeGitPaths {
					gitContext["staged"] = ToAnySlice(gitSnapshot.Staged)
					gitContext["modified"] = ToAnySlice(gitSnapshot.Modified)
					gitContext["untracked"] = ToAnySlice(gitSnapshot.Untracked)
				}
				contextData["git_context"] = gitContext
			}
		}
		if cfg.Context.IncludeShell && includeShell {
			shell, err := c.LoadShellSnapshot(workspace.WorkspaceID)
			if err != nil {
				return nil, nil, nil, err
			}
			if shell != nil {
				contextData["shell_context"] = shell
			}
		}
		return contextData, nativePaths, gitSnapshot, nil
	}
}

func includeGitPathLists(mode, contextMode string) bool {
	if strings.EqualFold(strings.TrimSpace(contextMode), "full") {
		return true
	}
	return strings.TrimSpace(mode) != schema.ModeInspect
}

func includeShellContext(mode, contextMode string) bool {
	if strings.EqualFold(strings.TrimSpace(contextMode), "full") {
		return true
	}
	return strings.TrimSpace(contextMode) != "minimal" && strings.TrimSpace(contextMode) != "none"
}
