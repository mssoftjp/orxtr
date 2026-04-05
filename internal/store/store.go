package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	live "github.com/mssoftjp/orxtr/internal/live"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

// Store provides persistence for orxtr runs.
// It combines a SQLite index for fast queries with JSON/JSONL files
// for human-readable inspection and recovery.
type Store struct {
	stateRoot string
	db        *sql.DB
	deps      Dependencies
}

// Open creates and initialises a Store rooted at stateRoot.
// The caller must call Close when done.
func Open(stateRoot string, deps Dependencies) (*Store, error) {
	if err := deps.EnsureDir(stateRoot, 0o700); err != nil {
		return nil, err
	}
	if err := deps.EnsureDir(filepath.Join(stateRoot, "rules"), 0o700); err != nil {
		return nil, err
	}
	if err := deps.EnsureDir(filepath.Join(stateRoot, "state", "workspaces"), 0o700); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(stateRoot, "state", "index.sqlite")
	openDB := deps.OpenDB
	if openDB == nil {
		openDB = sql.Open
	}
	db, err := openDB("sqlite", dbPath)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "open sqlite database", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{stateRoot: stateRoot, db: db, deps: deps}
	if err := s.index().ConfigureDB(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.index().InitSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// DB returns the underlying database connection (for testing).
func (s *Store) DB() *sql.DB { return s.db }

// Root returns the state root path.
func (s *Store) Root() string { return s.stateRoot }

// OpenWithDB creates a Store with a pre-opened database.
// No schema initialization or directory creation is performed.
// Intended for testing.
func OpenWithDB(stateRoot string, db *sql.DB, deps Dependencies) *Store {
	return &Store{stateRoot: stateRoot, db: db, deps: deps}
}

// ConfigureDB runs SQLite pragmas on the store database.
func (s *Store) ConfigureDB() error {
	return s.index().ConfigureDB()
}

func (s *Store) layout() Layout {
	return Layout{StateRoot: s.stateRoot, Deps: s.deps}
}

func (s *Store) index() Index {
	return Index{
		DB:        s.db,
		RowsClose: s.deps.RowsClose,
		Exec:      s.deps.ExecContext,
	}
}

// --------------- path accessors ---------------

// GlobalRulesRoot returns the path to the global rules directory.
func (s *Store) GlobalRulesRoot() string {
	return s.layout().GlobalRulesRoot()
}

// WorkspaceDir returns the state directory for the given workspace.
func (s *Store) WorkspaceDir(workspaceID string) string {
	return s.layout().WorkspaceDir(workspaceID)
}

// RunDir returns the directory for a specific run.
func (s *Store) RunDir(workspaceID, runID string) string {
	return s.layout().RunDir(workspaceID, runID)
}

// MissionRunDir returns the directory for a specific mission run.
func (s *Store) MissionRunDir(workspaceID, missionRunID string) string {
	return s.layout().MissionRunDir(workspaceID, missionRunID)
}

// PathsForRun returns all relevant file paths for the given run.
func (s *Store) PathsForRun(run *schema.RunRecord) schema.RunPaths {
	return s.layout().PathsForRun(run)
}

// WorkspaceLock acquires an exclusive lock for the workspace.
func (s *Store) WorkspaceLock(workspaceID string) (Lock, error) {
	lock, err := s.layout().WorkspaceLock(workspaceID)
	if err != nil {
		return nil, err
	}
	return lock, nil
}

func (s *Store) withRunLock(workspaceID, runID string, fn func() error) error {
	return s.layout().WithRunLock(workspaceID, runID, fn)
}

// --------------- read operations ---------------

// GetRun retrieves a single run by its ID.
func (s *Store) GetRun(ctx context.Context, runID string) (*schema.RunRecord, error) {
	workspaceID, err := s.index().RunWorkspaceID(ctx, runID)
	if err != nil {
		return nil, s.runNotFoundError(ctx, runID, err)
	}
	var run schema.RunRecord
	if err := s.layout().ReadRunJSON(workspaceID, runID, &run); err != nil {
		return nil, err
	}
	return &run, nil
}

// LatestRun returns the most recently updated run for a workspace.
func (s *Store) LatestRun(ctx context.Context, workspaceID string, terminalOnly bool, activeOnly bool) (*schema.RunRecord, error) {
	runID, err := s.index().LatestRunID(ctx, workspaceID, terminalOnly, activeOnly)
	if err != nil {
		return nil, err
	}
	return s.GetRun(ctx, runID)
}

// ListRuns returns recently updated runs for a workspace or across all workspaces.
func (s *Store) ListRuns(ctx context.Context, workspaceID string, limit int, activeOnly bool) ([]*schema.RunRecord, error) {
	refs, err := s.index().ListRunRefs(ctx, workspaceID, limit, activeOnly)
	if err != nil {
		return nil, err
	}
	runs := make([]*schema.RunRecord, 0, len(refs))
	for _, ref := range refs {
		run, err := s.GetRun(ctx, ref.RunID)
		if err != nil {
			if errs.Code(err) == errs.CodeRunNotFound {
				continue
			}
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// GetMissionRun retrieves a single mission run by its ID.
func (s *Store) GetMissionRun(ctx context.Context, missionRunID string) (*schema.MissionRun, error) {
	locator, err := s.index().MissionRunLocator(ctx, missionRunID)
	if err != nil {
		return nil, err
	}
	var missionRun schema.MissionRun
	if err := s.layout().ReadMissionRunJSON(locator.WorkspaceID, missionRunID, &missionRun); err == nil {
		// Best-effort stale detection: if the index row is newer than the
		// state-root JSON mirror, prefer the workspace-local runtime snapshot.
		if strings.TrimSpace(locator.UpdatedAt) != "" && strings.TrimSpace(missionRun.UpdatedAt) != "" && strings.TrimSpace(missionRun.UpdatedAt) != strings.TrimSpace(locator.UpdatedAt) {
			if fallback, fallbackErr := s.readRuntimeMissionRunSnapshot(locator.ExecutionWorkspaceRoot, missionRunID); fallbackErr == nil && fallback != nil {
				return fallback, nil
			}
		}
		return &missionRun, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	fallback, err := s.readRuntimeMissionRunSnapshot(locator.ExecutionWorkspaceRoot, missionRunID)
	if err != nil {
		return nil, err
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, s.layout().ReadMissionRunJSON(locator.WorkspaceID, missionRunID, &missionRun)
}

// ListMissionRuns returns recently updated mission runs for a workspace or across all workspaces.
func (s *Store) ListMissionRuns(ctx context.Context, workspaceID string, limit int) ([]*schema.MissionRun, error) {
	refs, err := s.index().ListMissionRunRefs(ctx, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	runs := make([]*schema.MissionRun, 0, len(refs))
	for _, ref := range refs {
		run, err := s.GetMissionRun(ctx, ref.MissionRunID)
		if err != nil {
			if errs.Code(err) == errs.CodeRunNotFound {
				continue
			}
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// ListMissionRunsByRepo returns recently updated mission runs for a repository.
func (s *Store) ListMissionRunsByRepo(ctx context.Context, repoID string, limit int) ([]*schema.MissionRun, error) {
	refs, err := s.index().ListMissionRunRefsByRepoID(ctx, repoID, limit)
	if err != nil {
		return nil, err
	}
	runs := make([]*schema.MissionRun, 0, len(refs))
	for _, ref := range refs {
		run, err := s.GetMissionRun(ctx, ref.MissionRunID)
		if err != nil {
			if errs.Code(err) == errs.CodeRunNotFound {
				continue
			}
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

func (s *Store) gcRows(ctx context.Context) ([]GCRunRow, error) {
	return s.index().GCRows(ctx)
}

func (s *Store) runRefs(ctx context.Context) ([]RunRef, error) {
	return s.index().RunRefs(ctx)
}

func (s *Store) pidAliveNullable(value sql.NullInt64) bool {
	pidAlive := s.deps.PIDAlive
	if pidAlive == nil {
		pidAlive = func(int) bool { return false }
	}
	return PIDAliveNullable(value, pidAlive)
}

// --------------- write operations ---------------

// EnsureWorkspace creates or updates a workspace record.
func (s *Store) EnsureWorkspace(ctx context.Context, workspace schema.WorkspaceInfo) error {
	return s.index().EnsureWorkspace(ctx, workspace, schema.NowRFC3339(s.now()))
}

// CreatePreparedRun writes a fully prepared run to both the filesystem and database.
func (s *Store) CreatePreparedRun(ctx context.Context, run *schema.RunRecord, compiled schema.CompileResult, contextData map[string]any, gitBefore *schema.GitSnapshot) error {
	_ = contextData
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   run.WorkspaceID,
		WorkspaceRoot: run.WorkspaceRoot,
		RepoID:        run.RepoID,
	}); err != nil {
		return err
	}
	return s.withRunLock(run.WorkspaceID, run.RunID, func() error {
		if err := s.layout().WritePreparedRunFiles(run, compiled, gitBefore); err != nil {
			return err
		}
		if err := s.appendEventUnlocked(run, schema.ProviderEvent{
			TS:     run.CreatedAt,
			Source: "orxtr",
			Type:   "run.created",
			Payload: map[string]any{
				"provider": run.Provider,
				"mode":     run.Mode,
				"rule_set": run.RuleSet,
			},
		}); err != nil {
			return err
		}
		if run.PromptMetrics != nil {
			payload := map[string]any{
				"prompt_bytes":          run.PromptMetrics.PromptBytes,
				"rules_bytes":           run.PromptMetrics.RulesBytes,
				"context_bytes":         run.PromptMetrics.ContextBytes,
				"compiled_bytes":        run.PromptMetrics.CompiledBytes,
				"mission_section_bytes": run.PromptMetrics.MissionSectionBytes,
				"artifact_inline_bytes": run.PromptMetrics.ArtifactInlineBytes,
			}
			if profile := run.ContinuationPromptProfile; profile != "" {
				payload["continuation_prompt_profile"] = profile
			}
			if err := s.appendEventUnlocked(run, schema.ProviderEvent{
				TS:      run.CreatedAt,
				Source:  "orxtr",
				Type:    "run.prompt.prepared",
				Payload: payload,
			}); err != nil {
				return err
			}
		}
		return s.upsertRunUnlocked(ctx, run)
	})
}

// UpsertRun updates or inserts a run record (both DB and JSON file).
func (s *Store) UpsertRun(ctx context.Context, run *schema.RunRecord) error {
	return s.withRunLock(run.WorkspaceID, run.RunID, func() error {
		return s.upsertRunUnlocked(ctx, run)
	})
}

// UpsertRunUnlocked performs an upsert without acquiring a run lock.
func (s *Store) UpsertRunUnlocked(ctx context.Context, run *schema.RunRecord) error {
	return s.upsertRunUnlocked(ctx, run)
}

func (s *Store) upsertRunUnlocked(ctx context.Context, run *schema.RunRecord) error {
	if err := s.index().UpsertRunRow(ctx, run); err != nil {
		return err
	}
	return s.layout().WriteRunJSON(run)
}

// UpsertMissionRun updates or inserts a mission run record (both DB and JSON file).
func (s *Store) UpsertMissionRun(ctx context.Context, missionRun *schema.MissionRun) error {
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: missionRun.WorkspaceRoot,
		RepoID:        missionRun.RepoID,
	}); err != nil {
		return err
	}
	return s.layout().WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		if err := s.index().UpsertMissionRunRow(ctx, missionRun); err != nil {
			return err
		}
		return s.layout().WriteMissionRunJSON(missionRun)
	})
}

// UpsertMissionRunUnlocked performs an upsert without acquiring a mission-run lock.
func (s *Store) UpsertMissionRunUnlocked(ctx context.Context, missionRun *schema.MissionRun) error {
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: missionRun.WorkspaceRoot,
		RepoID:        missionRun.RepoID,
	}); err != nil {
		return err
	}
	if err := s.index().UpsertMissionRunRow(ctx, missionRun); err != nil {
		return err
	}
	return s.layout().WriteMissionRunJSON(missionRun)
}

// UpsertMissionRunIndex updates the mission-run SQLite row without touching the
// on-disk mission-run JSON snapshot.
func (s *Store) UpsertMissionRunIndex(ctx context.Context, missionRun *schema.MissionRun) error {
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: missionRun.WorkspaceRoot,
		RepoID:        missionRun.RepoID,
	}); err != nil {
		return err
	}
	return s.layout().WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		return s.index().UpsertMissionRunRow(ctx, missionRun)
	})
}

// UpsertMissionRunIndexUnlocked updates the mission-run SQLite row without
// touching the on-disk mission-run JSON snapshot.
func (s *Store) UpsertMissionRunIndexUnlocked(ctx context.Context, missionRun *schema.MissionRun) error {
	if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: missionRun.WorkspaceRoot,
		RepoID:        missionRun.RepoID,
	}); err != nil {
		return err
	}
	return s.index().UpsertMissionRunRow(ctx, missionRun)
}

// WithMissionRunLock runs fn while holding the mission-run lock.
func (s *Store) WithMissionRunLock(workspaceID, missionRunID string, fn func() error) error {
	return s.layout().WithMissionRunLock(workspaceID, missionRunID, fn)
}

func (s *Store) deleteRunRow(ctx context.Context, runID string) error {
	return s.index().DeleteRunRow(ctx, runID)
}

// AppendEvent appends a normalised event to a run's event log.
func (s *Store) AppendEvent(run *schema.RunRecord, event schema.ProviderEvent) error {
	return s.withRunLock(run.WorkspaceID, run.RunID, func() error {
		return s.appendEventUnlocked(run, event)
	})
}

func (s *Store) appendEventUnlocked(run *schema.RunRecord, event schema.ProviderEvent) error {
	if event.TS == "" {
		event.TS = schema.NowRFC3339(s.now())
	}
	if event.RunID == "" {
		event.RunID = run.RunID
	}
	run.LastEventSeq++
	event.Seq = run.LastEventSeq
	return s.AppendNormalizedEvent(run, event)
}

// AppendNormalizedEvent writes a pre-numbered event to the run's event log.
func (s *Store) AppendNormalizedEvent(run *schema.RunRecord, event schema.ProviderEvent) error {
	if err := s.layout().AppendNormalizedEvent(run, event); err != nil {
		return errs.Wrap(errs.CodeInternal, "append normalized event", err)
	}
	return nil
}

// --------------- maintenance ---------------

// GC garbage-collects expired runs and recovers stalled ones.
func (s *Store) GC(ctx context.Context, retentionDays int) error {
	cutoff := s.now().AddDate(0, 0, -retentionDays)
	rows, err := s.gcRows(ctx)
	if err != nil {
		return err
	}
	expiredRuns := make([]RunRef, 0)
	recoverRuns := make([]RunRef, 0)
	for _, row := range rows {
		switch row.RuntimeState {
		case schema.RuntimeCompleted, schema.RuntimeFailed, schema.RuntimeInterrupted:
			if !row.EndedAt.Valid {
				continue
			}
			ts, err := time.Parse(time.RFC3339, row.EndedAt.String)
			if err != nil || ts.After(cutoff) {
				continue
			}
			expiredRuns = append(expiredRuns, row.RunRef)
		case schema.RuntimeStarting, schema.RuntimeRunning, schema.RuntimeStalled:
			if s.pidAliveNullable(row.SupervisorPID) || s.pidAliveNullable(row.ProviderPID) {
				continue
			}
			recoverRuns = append(recoverRuns, row.RunRef)
		}
	}
	for _, expired := range expiredRuns {
		runDir := s.RunDir(expired.WorkspaceID, expired.RunID)
		_ = s.removeAll(runDir)
		if err := s.writeRunTombstone(expired.RunID, expired.WorkspaceID, runTombstoneReasonRetentionGC); err != nil {
			return err
		}
		if err := s.deleteRunRow(ctx, expired.RunID); err != nil {
			return err
		}
	}
	for _, candidate := range recoverRuns {
		run, err := s.GetRun(ctx, candidate.RunID)
		if err != nil {
			continue
		}
		run.RuntimeState = schema.RuntimeInterrupted
		run.TaskState = schema.TaskRetryable
		run.UpdatedAt = schema.NowRFC3339(s.now())
		run.EndedAt = run.UpdatedAt
		run.ErrorCode = errs.CodeCancelFailed
		run.ErrorMessage = "active process disappeared during recovery"
		if err := s.UpsertRun(ctx, run); err != nil {
			return err
		}
	}
	return s.resyncRuns(ctx, cutoff)
}

// ResyncRuns reconciles the SQLite index with on-disk run directories.
func (s *Store) ResyncRuns(ctx context.Context, cutoff time.Time) error {
	return s.resyncRuns(ctx, cutoff)
}

func (s *Store) resyncRuns(ctx context.Context, cutoff time.Time) error {
	refs, err := s.runRefs(ctx)
	if err != nil {
		return err
	}
	knownRuns := make(map[string]string)
	missingSnapshots := make([]string, 0)
	for _, ref := range refs {
		if !s.deps.FileExists(rundir.RunJSONPath(s.RunDir(ref.WorkspaceID, ref.RunID))) {
			missingSnapshots = append(missingSnapshots, ref.RunID)
			continue
		}
		knownRuns[ref.RunID] = ref.WorkspaceID
	}
	for _, runID := range missingSnapshots {
		if err := s.deleteRunRow(ctx, runID); err != nil {
			return err
		}
	}
	workspacesRoot := filepath.Join(s.stateRoot, "state", "workspaces")
	workspaceEntries, err := s.readDir(workspacesRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return errs.Wrap(errs.CodeInternal, "read workspace directories for resync", err)
	}
	for _, workspaceEntry := range workspaceEntries {
		if !workspaceEntry.IsDir() {
			continue
		}
		workspaceID := workspaceEntry.Name()
		runsDir := filepath.Join(workspacesRoot, workspaceID, "runs")
		runEntries, err := s.readDir(runsDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return errs.Wrap(errs.CodeInternal, "read run directories for resync", err)
		}
		for _, runEntry := range runEntries {
			if !runEntry.IsDir() {
				continue
			}
			runID := runEntry.Name()
			if _, ok := knownRuns[runID]; ok {
				continue
			}
			runPath := rundir.RunJSONPath(s.RunDir(workspaceID, runID))
			if !s.deps.FileExists(runPath) {
				continue
			}
			var run schema.RunRecord
			if err := s.deps.ReadJSON(runPath, &run); err != nil {
				continue
			}
			if run.RunID == "" {
				run.RunID = runID
			}
			if run.WorkspaceID == "" {
				run.WorkspaceID = workspaceID
			}
			if run.ResultPath == "" {
				run.ResultPath = rundir.ResultJSONPath(s.RunDir(run.WorkspaceID, run.RunID))
			}
			if run.WorkspaceRoot == "" {
				continue
			}
			if isExpiredTerminalRun(&run, cutoff) {
				_ = s.removeAll(s.RunDir(workspaceID, runID))
				continue
			}
			if err := s.EnsureWorkspace(ctx, schema.WorkspaceInfo{
				WorkspaceID:   run.WorkspaceID,
				WorkspaceRoot: run.WorkspaceRoot,
				RepoID:        run.RepoID,
			}); err != nil {
				return err
			}
			if err := s.upsertRunUnlocked(ctx, &run); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsExpiredTerminalRun checks if a completed run has ended before the cutoff.
func IsExpiredTerminalRun(run *schema.RunRecord, cutoff time.Time) bool {
	return isExpiredTerminalRun(run, cutoff)
}

func isExpiredTerminalRun(run *schema.RunRecord, cutoff time.Time) bool {
	if run == nil || !live.IsTerminal(run.RuntimeState) || run.EndedAt == "" {
		return false
	}
	ts, err := time.Parse(time.RFC3339, run.EndedAt)
	if err != nil {
		return false
	}
	return !ts.After(cutoff)
}

func (s *Store) now() time.Time {
	if s.deps.Now != nil {
		return s.deps.Now()
	}
	return time.Now()
}

func (s *Store) readDir(path string) ([]os.DirEntry, error) {
	if s.deps.ReadDir != nil {
		return s.deps.ReadDir(path)
	}
	return os.ReadDir(path)
}

func (s *Store) removeAll(path string) error {
	if s.deps.RemoveAll != nil {
		return s.deps.RemoveAll(path)
	}
	return os.RemoveAll(path)
}

func (s *Store) readRuntimeMissionRunSnapshot(executionWorkspaceRoot, missionRunID string) (*schema.MissionRun, error) {
	executionWorkspaceRoot = strings.TrimSpace(executionWorkspaceRoot)
	missionRunID = strings.TrimSpace(missionRunID)
	if executionWorkspaceRoot == "" || missionRunID == "" {
		return nil, nil
	}
	path := filepath.Join(executionWorkspaceRoot, ".orxtr", "runtime", "missions", missionRunID, "state", "mission-run.json")
	if !s.deps.FileExists(path) {
		return nil, nil
	}
	var missionRun schema.MissionRun
	if err := s.deps.ReadJSON(path, &missionRun); err != nil {
		return nil, err
	}
	return &missionRun, nil
}
