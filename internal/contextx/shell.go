package contextx

import (
	"path/filepath"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

// ApplyNativeInstructionPolicy returns warnings or an error depending on config policy.
func ApplyNativeInstructionPolicy(cfg schema.Config, nativePaths []string) ([]string, error) {
	if len(nativePaths) == 0 {
		return nil, nil
	}
	switch cfg.AllowNativeProjectInstructions {
	case "ignore":
		return nil, nil
	case "error":
		return nil, errs.Wrap(errs.CodeConfigInvalid, "provider-native instruction files are present in the workspace root", nil)
	default:
		warnings := make([]string, 0, len(nativePaths))
		for _, path := range nativePaths {
			warnings = append(warnings, "native project instruction detected: "+path)
		}
		return warnings, nil
	}
}

// LoadShellSnapshot reads the last recorded shell snapshot for a workspace.
func (c *Collector) LoadShellSnapshot(workspaceID string) (*schema.ShellSnapshot, error) {
	stateRoot, err := c.deps.StateRoot()
	if err != nil {
		return nil, err
	}
	path := rundir.WorkspaceShellPath(filepath.Join(stateRoot, "state", "workspaces", workspaceID))
	if !c.deps.FileExists(path) {
		return nil, nil
	}
	var shell schema.ShellSnapshot
	if err := c.deps.ReadJSON(path, &shell); err != nil {
		return nil, err
	}
	return &shell, nil
}

// WriteGitSnapshot serialises a snapshot to disk.
func (c *Collector) WriteGitSnapshot(path string, snapshot *schema.GitSnapshot) error {
	if snapshot == nil {
		return nil
	}
	return c.deps.WriteJSONAtomic(path, snapshot, 0o600)
}

// EnsureWorkspaceRuntimeDirs creates the workspace and runs directories, returning their paths.
func (c *Collector) EnsureWorkspaceRuntimeDirs(workspaceID string) (string, string, error) {
	stateRoot, err := c.deps.StateRoot()
	if err != nil {
		return "", "", err
	}
	workspaceDir := filepath.Join(stateRoot, "state", "workspaces", workspaceID)
	runsDir := rundir.WorkspaceRunsDir(workspaceDir)
	if err := c.deps.EnsureDir(runsDir, 0o700); err != nil {
		return "", "", err
	}
	return workspaceDir, runsDir, nil
}
