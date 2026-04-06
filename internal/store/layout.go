package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type Lock interface {
	WritePID(pid int) error
	Close() error
}

type Dependencies struct {
	EnsureDir              func(string, os.FileMode) error
	FileExists             func(string) bool
	WriteFileAtomic        func(string, []byte, os.FileMode) error
	WriteJSONAtomic        func(string, any, os.FileMode) error
	ReadJSON               func(string, any) error
	ReadDir                func(string) ([]os.DirEntry, error)
	RemoveAll              func(string) error
	WriteGitSnapshot       func(string, *schema.GitSnapshot) error
	AcquireLock            func(string) (Lock, error)
	AcquireLockBlocking    func(string) (Lock, error)
	PID                    func() int
	Now                    func() time.Time
	StructuredResultSchema func() []byte
	OpenEventWriter        func(path string, perm os.FileMode) eventlog.Writer

	// Process checking (for GC)
	PIDAlive func(int) bool
}

// DefaultDependencies returns a Dependencies using fsutil for file operations
// and standard library defaults for everything else.
// Only domain-specific fields (WriteGitSnapshot, StructuredResultSchema, OpenEventWriter)
// are left nil and should be set by the caller if needed.
func DefaultDependencies() Dependencies {
	return Dependencies{
		EnsureDir:           func(p string, m os.FileMode) error { return fsutil.EnsureDir(p, m) },
		FileExists:          fsutil.FileExists,
		WriteFileAtomic:     fsutil.WriteFileAtomic,
		WriteJSONAtomic:     fsutil.WriteJSONAtomic,
		ReadJSON:            fsutil.ReadJSON,
		ReadDir:             os.ReadDir,
		RemoveAll:           os.RemoveAll,
		AcquireLock:         func(p string) (Lock, error) { return fsutil.AcquireLock(p) },
		AcquireLockBlocking: func(p string) (Lock, error) { return fsutil.AcquireLockBlocking(p) },
		PID:                 os.Getpid,
		Now:                 time.Now,
		PIDAlive:            fsutil.PIDAlive,
	}
}

type Layout struct {
	StateRoot string
	Deps      Dependencies
}

type workspaceRecord struct {
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceRoot string `json:"workspace_root"`
	RepoID        string `json:"repo_id,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type missionRunMeta struct {
	WorkspaceID            string `json:"workspace_id"`
	RepoID                 string `json:"repo_id,omitempty"`
	ExecutionWorkspaceRoot string `json:"execution_workspace_root,omitempty"`
	UpdatedAt              string `json:"updated_at"`
}

func (l Layout) GlobalRulesRoot() string {
	return filepath.Join(l.StateRoot, "rules")
}

func (l Layout) WorkspaceDir(workspaceID string) string {
	return filepath.Join(l.StateRoot, "state", "workspaces", workspaceID)
}

func (l Layout) WorkspaceJSONPath(workspaceID string) string {
	return filepath.Join(l.WorkspaceDir(workspaceID), "workspace.json")
}

func (l Layout) RunsDir(workspaceID string) string {
	return filepath.Join(l.WorkspaceDir(workspaceID), "runs")
}

func (l Layout) RunDir(workspaceID, runID string) string {
	return filepath.Join(l.RunsDir(workspaceID), runID)
}

func (l Layout) MissionRunsDir(workspaceID string) string {
	return rundir.WorkspaceMissionRunsDir(l.WorkspaceDir(workspaceID))
}

func (l Layout) MissionRunDir(workspaceID, missionRunID string) string {
	return rundir.MissionRunDir(l.WorkspaceDir(workspaceID), missionRunID)
}

func (l Layout) MissionRunIndexDir(workspaceID string) string {
	return filepath.Join(l.WorkspaceDir(workspaceID), "mission-run-index")
}

func (l Layout) MissionRunMetaPath(workspaceID, missionRunID string) string {
	return filepath.Join(l.MissionRunIndexDir(workspaceID), strings.TrimSpace(missionRunID)+".json")
}

func (l Layout) PathsForRun(run *schema.RunRecord) schema.RunPaths {
	runDir := l.RunDir(run.WorkspaceID, run.RunID)
	return schema.RunPaths{
		RunDir:          runDir,
		StderrLog:       rundir.StderrLogPath(runDir),
		RawEvents:       rundir.RawEventsPath(runDir),
		NormalizedEvent: rundir.EventsNormPath(runDir),
		ResultJSON:      rundir.ResultJSONPath(runDir),
		MissionJSON:     rundir.MissionJSONPath(runDir),
		DecisionsJSONL:  rundir.DecisionsJSONLPath(runDir),
		ArtifactsDir:    rundir.ArtifactsDir(runDir),
	}
}

func (l Layout) WithMissionRunLock(workspaceID, missionRunID string, fn func() error) error {
	lock, err := l.Deps.AcquireLockBlocking(rundir.MissionRunLockPath(l.MissionRunDir(workspaceID, missionRunID)))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	return fn()
}

func (l Layout) WorkspaceLock(workspaceID string) (Lock, error) {
	lock, err := l.Deps.AcquireLock(rundir.WorkspaceActiveLock(l.WorkspaceDir(workspaceID)))
	if err != nil {
		return nil, err
	}
	if err := lock.WritePID(l.pid()); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

func (l Layout) WithRunLock(workspaceID, runID string, fn func() error) error {
	lock, err := l.Deps.AcquireLockBlocking(rundir.RunLockPath(l.RunDir(workspaceID, runID)))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	return fn()
}

func (l Layout) WritePreparedRunFiles(run *schema.RunRecord, compiled schema.CompileResult, gitBefore *schema.GitSnapshot) error {
	runDir := l.RunDir(run.WorkspaceID, run.RunID)
	if err := l.Deps.EnsureDir(runDir, 0o700); err != nil {
		return err
	}
	if err := l.Deps.WriteFileAtomic(rundir.PromptCompiledPath(runDir), compiled.Prompt, 0o600); err != nil {
		return err
	}
	if err := l.Deps.WriteFileAtomic(rundir.ContextJSONPath(runDir), compiled.ContextJSON, 0o600); err != nil {
		return err
	}
	if err := l.Deps.WriteFileAtomic(rundir.PromptHashPath(runDir), []byte(compiled.PromptHash+"\n"), 0o600); err != nil {
		return err
	}
	schemaBytes := l.Deps.StructuredResultSchema
	if schemaBytes == nil {
		schemaBytes = rulepkg.StructuredResultSchema
	}
	if err := l.Deps.WriteFileAtomic(rundir.SchemaJSONPath(runDir), schemaBytes(), 0o600); err != nil {
		return err
	}
	if err := l.Deps.WriteGitSnapshot(rundir.GitBeforePath(runDir), gitBefore); err != nil {
		return err
	}
	for _, path := range []string{
		rundir.RawEventsPath(runDir),
		rundir.StderrLogPath(runDir),
		rundir.EventsNormPath(runDir),
	} {
		if err := l.Deps.WriteFileAtomic(path, nil, 0o600); err != nil {
			return err
		}
	}
	return l.WriteRunJSON(run)
}

func (l Layout) WriteRunJSON(run *schema.RunRecord) error {
	return l.Deps.WriteJSONAtomic(rundir.RunJSONPath(l.RunDir(run.WorkspaceID, run.RunID)), run, 0o600)
}

func (l Layout) ReadRunJSON(workspaceID, runID string, out *schema.RunRecord) error {
	return l.Deps.ReadJSON(rundir.RunJSONPath(l.RunDir(workspaceID, runID)), out)
}

func (l Layout) WriteWorkspaceJSON(workspace workspaceRecord) error {
	return l.Deps.WriteJSONAtomic(l.WorkspaceJSONPath(workspace.WorkspaceID), workspace, 0o600)
}

func (l Layout) ReadWorkspaceJSON(workspaceID string, out *workspaceRecord) error {
	return l.Deps.ReadJSON(l.WorkspaceJSONPath(workspaceID), out)
}

func (l Layout) WriteMissionRunJSON(run *schema.MissionRun) error {
	return l.Deps.WriteJSONAtomic(rundir.MissionRunJSONPath(l.MissionRunDir(run.WorkspaceID, run.MissionRunID)), run, 0o600)
}

func (l Layout) ReadMissionRunJSON(workspaceID, missionRunID string, out *schema.MissionRun) error {
	return l.Deps.ReadJSON(rundir.MissionRunJSONPath(l.MissionRunDir(workspaceID, missionRunID)), out)
}

func (l Layout) WriteMissionRunMeta(workspaceID, missionRunID string, meta missionRunMeta) error {
	return l.Deps.WriteJSONAtomic(l.MissionRunMetaPath(workspaceID, missionRunID), meta, 0o600)
}

func (l Layout) ReadMissionRunMeta(workspaceID, missionRunID string, out *missionRunMeta) error {
	return l.Deps.ReadJSON(l.MissionRunMetaPath(workspaceID, missionRunID), out)
}

func (l Layout) AppendNormalizedEvent(run *schema.RunRecord, event schema.ProviderEvent) error {
	writer := l.openEventWriter(rundir.EventsNormPath(l.RunDir(run.WorkspaceID, run.RunID)), 0o600)
	defer func() { _ = writer.Close() }()
	return writer.Write(context.Background(), event)
}

func (l Layout) openEventWriter(path string, perm os.FileMode) eventlog.Writer {
	if l.Deps.OpenEventWriter != nil {
		return l.Deps.OpenEventWriter(path, perm)
	}
	return eventlog.NewJSONLFileWriter(path, perm)
}

func (l Layout) pid() int {
	if l.Deps.PID != nil {
		return l.Deps.PID()
	}
	return os.Getpid()
}
