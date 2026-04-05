package hook

import (
	"os"

	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

// ShellPendingSnapshot records the state of a shell command during preexec.
type ShellPendingSnapshot struct {
	WorkspaceRoot string `json:"workspace_root"`
	CWD           string `json:"cwd"`
	Command       string `json:"command"`
	StartedAt     string `json:"started_at"`
	ShellPID      int    `json:"shell_pid"`
	TTY           string `json:"tty"`
}

// RecordShellPreexec records the start of a shell command.
func (m *Manager) RecordShellPreexec(cwd, command, startedAt string, shellPID int, tty string) error {
	workspace, err := m.deps.ResolveWorkspace(cwd, true)
	if err != nil {
		return err
	}
	workspaceDir, _, err := m.deps.EnsureWorkspaceRuntimeDirs(workspace.WorkspaceID)
	if err != nil {
		return err
	}
	pending := ShellPendingSnapshot{
		WorkspaceRoot: workspace.WorkspaceRoot,
		CWD:           cwd,
		Command:       command,
		StartedAt:     startedAt,
		ShellPID:      shellPID,
		TTY:           tty,
	}
	return m.deps.WriteJSONAtomic(rundir.WorkspacePendingShellPath(workspaceDir), pending, 0o600)
}

// RecordShellPrecmd records the completion of a shell command.
func (m *Manager) RecordShellPrecmd(cwd, command, startedAt, endedAt string, exitCode, shellPID int, tty string) error {
	workspace, err := m.deps.ResolveWorkspace(cwd, true)
	if err != nil {
		return err
	}
	workspaceDir, _, err := m.deps.EnsureWorkspaceRuntimeDirs(workspace.WorkspaceID)
	if err != nil {
		return err
	}
	var pending ShellPendingSnapshot
	if m.deps.FileExists(rundir.WorkspacePendingShellPath(workspaceDir)) {
		_ = m.deps.ReadJSON(rundir.WorkspacePendingShellPath(workspaceDir), &pending)
	}
	if command == "" {
		command = pending.Command
	}
	if startedAt == "" {
		startedAt = pending.StartedAt
	}
	if shellPID == 0 {
		shellPID = pending.ShellPID
	}
	if tty == "" {
		tty = pending.TTY
	}
	snapshot := schema.ShellSnapshot{
		WorkspaceRoot: workspace.WorkspaceRoot,
		CWD:           cwd,
		Command:       command,
		ExitCode:      exitCode,
		StartedAt:     startedAt,
		EndedAt:       endedAt,
		ShellPID:      shellPID,
		TTY:           tty,
	}
	if err := m.deps.WriteJSONAtomic(rundir.WorkspaceShellPath(workspaceDir), snapshot, 0o600); err != nil {
		return err
	}
	remove := m.deps.OsRemove
	if remove == nil {
		remove = os.Remove
	}
	_ = remove(rundir.WorkspacePendingShellPath(workspaceDir))
	return nil
}
