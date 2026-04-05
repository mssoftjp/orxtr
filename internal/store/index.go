package store

import (
	"context"
	"database/sql"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type RunRef struct {
	RunID       string
	WorkspaceID string
}

type MissionRunRef struct {
	MissionRunID string
	WorkspaceID  string
}

type MissionRunLocator struct {
	WorkspaceID            string
	ExecutionWorkspaceRoot string
	UpdatedAt              string
}

type GCRunRow struct {
	RunRef
	RuntimeState  string
	EndedAt       sql.NullString
	SupervisorPID sql.NullInt64
	ProviderPID   sql.NullInt64
}

type Index struct {
	DB        *sql.DB
	RowsClose func(*sql.Rows) error
	Exec      func(*sql.DB, context.Context, string, ...any) (sql.Result, error)
}

func (i Index) ConfigureDB() error {
	for _, pragma := range []string{
		`pragma busy_timeout = 5000;`,
		`pragma journal_mode = wal;`,
		`pragma foreign_keys = on;`,
	} {
		if _, err := i.DB.Exec(pragma); err != nil {
			return errs.Wrap(errs.CodeInternal, "configure sqlite database", err)
		}
	}
	return nil
}

func (i Index) InitSchema() error {
	ddl := `
create table if not exists workspaces (
  workspace_id text primary key,
  workspace_root text not null,
  repo_id text,
  created_at text not null,
  updated_at text not null
);

create table if not exists runs (
  run_id text primary key,
  workspace_id text not null,
  repo_id text,
  provider text not null,
  provider_session_id text,
  mode text not null,
  rule_set text not null,
  runtime_state text not null,
  task_state text not null,
  supervisor_pid integer,
  provider_pid integer,
  continue_of_run_id text,
  created_at text not null,
  started_at text,
  updated_at text not null,
  ended_at text,
  exit_code integer,
  signal text,
  prompt_hash text not null,
  turn_count integer not null default 0,
  result_path text,
  error_code text,
  error_message text,
  mission_run_id text,
  phase_index integer not null default 0,
  phase_name text,
  is_drift_evaluation integer not null default 0,
  drift_for_run_id text,
  mission_path text,
  mission_hash text,
  foreign key(workspace_id) references workspaces(workspace_id)
);

create index if not exists idx_runs_workspace_updated
  on runs(workspace_id, updated_at desc);

create index if not exists idx_runs_runtime_state
  on runs(runtime_state);

create table if not exists mission_runs (
  mission_run_id text primary key,
  label text,
  label_key text,
  workspace_id text not null,
  repo_id text,
  execution_workspace_root text,
  mission_path text not null,
  mission_hash text not null,
  current_phase integer not null default 0,
  status text not null,
  created_at text not null,
  updated_at text not null,
  completed_at text,
  foreign key(workspace_id) references workspaces(workspace_id)
);

create index if not exists idx_mission_runs_workspace_updated
  on mission_runs(workspace_id, updated_at desc);

create index if not exists idx_mission_runs_repo_updated
  on mission_runs(repo_id, updated_at desc);

create index if not exists idx_mission_runs_label_key
  on mission_runs(label_key);
`
	if _, err := i.DB.Exec(ddl); err != nil {
		return errs.Wrap(errs.CodeInternal, "initialize sqlite schema", err)
	}
	if err := i.ensureWorkspaceColumn("repo_id", `alter table workspaces add column repo_id text`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("repo_id", `alter table runs add column repo_id text`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("mission_path", `alter table runs add column mission_path text`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("mission_hash", `alter table runs add column mission_hash text`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("mission_run_id", `alter table runs add column mission_run_id text`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("phase_index", `alter table runs add column phase_index integer not null default 0`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("phase_name", `alter table runs add column phase_name text`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("is_drift_evaluation", `alter table runs add column is_drift_evaluation integer not null default 0`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("drift_for_run_id", `alter table runs add column drift_for_run_id text`); err != nil {
		return err
	}
	if err := i.ensureRunColumn("turn_count", `alter table runs add column turn_count integer not null default 0`); err != nil {
		return err
	}
	if err := i.ensureMissionRunColumn("repo_id", `alter table mission_runs add column repo_id text`); err != nil {
		return err
	}
	if err := i.ensureMissionRunColumn("label", `alter table mission_runs add column label text`); err != nil {
		return err
	}
	if err := i.ensureMissionRunColumn("label_key", `alter table mission_runs add column label_key text`); err != nil {
		return err
	}
	if err := i.ensureMissionRunColumn("execution_workspace_root", `alter table mission_runs add column execution_workspace_root text`); err != nil {
		return err
	}
	if _, err := i.DB.Exec(`create index if not exists idx_runs_mission_run_id on runs(mission_run_id)`); err != nil {
		return errs.Wrap(errs.CodeInternal, "initialize sqlite schema", err)
	}
	if _, err := i.DB.Exec(`create index if not exists idx_mission_runs_repo_updated on mission_runs(repo_id, updated_at desc)`); err != nil {
		return errs.Wrap(errs.CodeInternal, "initialize sqlite schema", err)
	}
	if _, err := i.DB.Exec(`create index if not exists idx_mission_runs_label_key on mission_runs(label_key)`); err != nil {
		return errs.Wrap(errs.CodeInternal, "initialize sqlite schema", err)
	}
	return nil
}

func (i Index) RunWorkspaceID(ctx context.Context, runID string) (string, error) {
	var workspaceID string
	err := i.DB.QueryRowContext(ctx, `select workspace_id from runs where run_id = ?`, runID).Scan(&workspaceID)
	if err == sql.ErrNoRows {
		return "", errs.Wrap(errs.CodeRunNotFound, "run not found", err)
	}
	if err != nil {
		return "", errs.Wrap(errs.CodeInternal, "query run by id", err)
	}
	return workspaceID, nil
}

func (i Index) MissionRunWorkspaceID(ctx context.Context, missionRunID string) (string, error) {
	var workspaceID string
	err := i.DB.QueryRowContext(ctx, `select workspace_id from mission_runs where mission_run_id = ?`, missionRunID).Scan(&workspaceID)
	if err == sql.ErrNoRows {
		return "", errs.Wrap(errs.CodeRunNotFound, "mission run not found", err)
	}
	if err != nil {
		return "", errs.Wrap(errs.CodeInternal, "query mission run by id", err)
	}
	return workspaceID, nil
}

func (i Index) MissionRunLocator(ctx context.Context, missionRunID string) (MissionRunLocator, error) {
	var locator MissionRunLocator
	var executionWorkspaceRoot sql.NullString
	err := i.DB.QueryRowContext(ctx, `select workspace_id, execution_workspace_root, updated_at from mission_runs where mission_run_id = ?`, missionRunID).Scan(&locator.WorkspaceID, &executionWorkspaceRoot, &locator.UpdatedAt)
	if err == sql.ErrNoRows {
		return MissionRunLocator{}, errs.Wrap(errs.CodeRunNotFound, "mission run not found", err)
	}
	if err != nil {
		return MissionRunLocator{}, errs.Wrap(errs.CodeInternal, "query mission run locator", err)
	}
	locator.ExecutionWorkspaceRoot = strings.TrimSpace(executionWorkspaceRoot.String)
	return locator, nil
}

func (i Index) LatestRunID(ctx context.Context, workspaceID string, terminalOnly bool, activeOnly bool) (string, error) {
	query := `select run_id from runs where workspace_id = ?`
	args := []any{workspaceID}
	if terminalOnly {
		query += ` and runtime_state in ('completed', 'failed', 'interrupted')`
	}
	if activeOnly {
		query += ` and runtime_state in ('starting', 'running', 'stalled')`
	}
	query += ` order by updated_at desc limit 1`
	var runID string
	err := i.DB.QueryRowContext(ctx, query, args...).Scan(&runID)
	if err == sql.ErrNoRows {
		return "", errs.Wrap(errs.CodeRunNotFound, "run not found", err)
	}
	if err != nil {
		return "", errs.Wrap(errs.CodeInternal, "query latest run", err)
	}
	return runID, nil
}

func (i Index) GCRows(ctx context.Context) (refs []GCRunRow, err error) {
	rows, err := i.DB.QueryContext(ctx, `select run_id, workspace_id, runtime_state, ended_at, supervisor_pid, provider_pid from runs`)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "query runs for gc", err)
	}
	defer func() {
		if closeErr := i.rowsClose(rows); err == nil && closeErr != nil {
			err = errs.Wrap(errs.CodeInternal, "close gc rows", closeErr)
		}
	}()
	for rows.Next() {
		var ref GCRunRow
		if err := rows.Scan(&ref.RunID, &ref.WorkspaceID, &ref.RuntimeState, &ref.EndedAt, &ref.SupervisorPID, &ref.ProviderPID); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "scan gc row", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return refs, nil
}

func (i Index) RunRefs(ctx context.Context) (refs []RunRef, err error) {
	rows, err := i.DB.QueryContext(ctx, `select run_id, workspace_id from runs`)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "query runs for resync", err)
	}
	defer func() {
		if closeErr := i.rowsClose(rows); err == nil && closeErr != nil {
			err = errs.Wrap(errs.CodeInternal, "close resync rows", closeErr)
		}
	}()
	for rows.Next() {
		var ref RunRef
		if err := rows.Scan(&ref.RunID, &ref.WorkspaceID); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "scan resync row", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return refs, nil
}

func (i Index) ListRunRefs(ctx context.Context, workspaceID string, limit int, activeOnly bool) (refs []RunRef, err error) {
	query := `select run_id, workspace_id from runs`
	args := make([]any, 0, 2)
	if workspaceID != "" {
		query += ` where workspace_id = ?`
		args = append(args, workspaceID)
	}
	if activeOnly {
		if workspaceID != "" {
			query += ` and`
		} else {
			query += ` where`
		}
		query += ` runtime_state in ('starting', 'running', 'stalled')`
	}
	query += ` order by updated_at desc, run_id desc`
	if limit > 0 {
		query += ` limit ?`
		args = append(args, limit)
	}
	rows, err := i.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "query runs list", err)
	}
	defer func() {
		if closeErr := i.rowsClose(rows); err == nil && closeErr != nil {
			err = errs.Wrap(errs.CodeInternal, "close runs list rows", closeErr)
		}
	}()
	for rows.Next() {
		var ref RunRef
		if err := rows.Scan(&ref.RunID, &ref.WorkspaceID); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "scan runs list row", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "iterate runs list rows", err)
	}
	return refs, nil
}

func (i Index) ListMissionRunRefs(ctx context.Context, workspaceID string, limit int) (refs []MissionRunRef, err error) {
	query := `select mission_run_id, workspace_id from mission_runs`
	args := make([]any, 0, 2)
	if workspaceID != "" {
		query += ` where workspace_id = ?`
		args = append(args, workspaceID)
	}
	query += ` order by updated_at desc, mission_run_id desc`
	if limit > 0 {
		query += ` limit ?`
		args = append(args, limit)
	}
	rows, err := i.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "query mission runs list", err)
	}
	defer func() {
		if closeErr := i.rowsClose(rows); err == nil && closeErr != nil {
			err = errs.Wrap(errs.CodeInternal, "close mission runs list rows", closeErr)
		}
	}()
	for rows.Next() {
		var ref MissionRunRef
		if err := rows.Scan(&ref.MissionRunID, &ref.WorkspaceID); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "scan mission runs list row", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "iterate mission runs list rows", err)
	}
	return refs, nil
}

func (i Index) ListMissionRunRefsByRepoID(ctx context.Context, repoID string, limit int) (refs []MissionRunRef, err error) {
	query := `select mission_run_id, workspace_id from mission_runs where repo_id = ? order by updated_at desc, mission_run_id desc`
	args := []any{repoID}
	if limit > 0 {
		query += ` limit ?`
		args = append(args, limit)
	}
	rows, err := i.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "query mission runs by repo", err)
	}
	defer func() {
		if closeErr := i.rowsClose(rows); err == nil && closeErr != nil {
			err = errs.Wrap(errs.CodeInternal, "close mission runs by repo rows", closeErr)
		}
	}()
	for rows.Next() {
		var ref MissionRunRef
		if err := rows.Scan(&ref.MissionRunID, &ref.WorkspaceID); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "scan mission runs by repo row", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "iterate mission runs by repo rows", err)
	}
	return refs, nil
}

func PIDAliveNullable(value sql.NullInt64, pidAlive func(int) bool) bool {
	if !value.Valid {
		return false
	}
	return pidAlive(int(value.Int64))
}

func (i Index) EnsureWorkspace(ctx context.Context, workspace schema.WorkspaceInfo, now string) error {
	_, err := i.execContext(ctx, `
insert into workspaces (workspace_id, workspace_root, repo_id, created_at, updated_at)
values (?, ?, ?, ?, ?)
on conflict(workspace_id) do update set
  workspace_root = excluded.workspace_root,
  repo_id = excluded.repo_id,
  updated_at = excluded.updated_at
`, workspace.WorkspaceID, workspace.WorkspaceRoot, nullableString(workspace.RepoID), now, now)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "upsert workspace row", err)
	}
	return nil
}

func (i Index) UpsertRunRow(ctx context.Context, run *schema.RunRecord) error {
	_, err := i.execContext(ctx, `
insert into runs (
  run_id, workspace_id, repo_id, provider, provider_session_id, mode, rule_set,
  runtime_state, task_state, supervisor_pid, provider_pid, continue_of_run_id,
  created_at, started_at, updated_at, ended_at, exit_code, signal, prompt_hash, turn_count,
  result_path, error_code, error_message, mission_run_id, phase_index, phase_name,
  is_drift_evaluation, drift_for_run_id,
  mission_path, mission_hash
) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
on conflict(run_id) do update set
  repo_id = excluded.repo_id,
  provider_session_id = excluded.provider_session_id,
  runtime_state = excluded.runtime_state,
  task_state = excluded.task_state,
  supervisor_pid = excluded.supervisor_pid,
  provider_pid = excluded.provider_pid,
  started_at = excluded.started_at,
  updated_at = excluded.updated_at,
  ended_at = excluded.ended_at,
  exit_code = excluded.exit_code,
  signal = excluded.signal,
  turn_count = excluded.turn_count,
  result_path = excluded.result_path,
  error_code = excluded.error_code,
  error_message = excluded.error_message,
  mission_run_id = excluded.mission_run_id,
  phase_index = excluded.phase_index,
  phase_name = excluded.phase_name,
  is_drift_evaluation = excluded.is_drift_evaluation,
  drift_for_run_id = excluded.drift_for_run_id,
  mission_path = excluded.mission_path,
  mission_hash = excluded.mission_hash
`, run.RunID, run.WorkspaceID, nullableString(run.RepoID), run.Provider, nullableString(run.ProviderSessionID), run.Mode, run.RuleSet,
		run.RuntimeState, run.TaskState, nullableInt(run.SupervisorPID), nullableInt(run.ProviderPID), nullableString(run.ContinueOfRunID),
		run.CreatedAt, nullableString(run.StartedAt), run.UpdatedAt, nullableString(run.EndedAt), nullableIntPtr(run.ExitCode),
		nullableString(run.Signal), run.PromptHash, run.TurnCount, nullableString(run.ResultPath), nullableString(run.ErrorCode), nullableString(run.ErrorMessage),
		nullableString(run.MissionRunID), run.PhaseIndex, nullableString(run.PhaseName),
		boolToInt(run.IsDriftEvaluation), nullableString(run.DriftForRunID),
		nullableString(run.MissionPath), nullableString(run.MissionHash))
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "upsert run row", err)
	}
	return nil
}

func (i Index) DeleteRunRow(ctx context.Context, runID string) error {
	if _, err := i.execContext(ctx, `delete from runs where run_id = ?`, runID); err != nil {
		return errs.Wrap(errs.CodeInternal, "delete run row", err)
	}
	return nil
}

func (i Index) UpsertMissionRunRow(ctx context.Context, missionRun *schema.MissionRun) error {
	executionWorkspaceRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if executionWorkspaceRoot == "" {
		executionWorkspaceRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	_, err := i.execContext(ctx, `
insert into mission_runs (
  mission_run_id, label, label_key, workspace_id, repo_id, execution_workspace_root, mission_path, mission_hash, current_phase, status, created_at, updated_at, completed_at
) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
on conflict(mission_run_id) do update set
  label = excluded.label,
  label_key = excluded.label_key,
  workspace_id = excluded.workspace_id,
  repo_id = excluded.repo_id,
  execution_workspace_root = excluded.execution_workspace_root,
  mission_path = excluded.mission_path,
  mission_hash = excluded.mission_hash,
  current_phase = excluded.current_phase,
  status = excluded.status,
  updated_at = excluded.updated_at,
  completed_at = excluded.completed_at
`, missionRun.MissionRunID, nullableString(strings.TrimSpace(missionRun.Label)), nullableString(strings.ToLower(strings.TrimSpace(missionRun.Label))), missionRun.WorkspaceID, nullableString(missionRun.RepoID), nullableString(executionWorkspaceRoot), missionRun.MissionPath, missionRun.MissionHash, missionRun.CurrentPhase, missionRun.Status, missionRun.CreatedAt, missionRun.UpdatedAt, nullableString(missionRun.CompletedAt))
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "upsert mission run row", err)
	}
	return nil
}

func (i Index) rowsClose(rows *sql.Rows) error {
	if i.RowsClose != nil {
		return i.RowsClose(rows)
	}
	return rows.Close()
}

func (i Index) execContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if i.Exec != nil {
		return i.Exec(i.DB, ctx, query, args...)
	}
	return i.DB.ExecContext(ctx, query, args...)
}

func (i Index) ensureRunColumn(name, alterDDL string) (err error) {
	return i.ensureColumn("runs", name, alterDDL)
}

func (i Index) ensureMissionRunColumn(name, alterDDL string) (err error) {
	return i.ensureColumn("mission_runs", name, alterDDL)
}

func (i Index) ensureWorkspaceColumn(name, alterDDL string) (err error) {
	return i.ensureColumn("workspaces", name, alterDDL)
}

func (i Index) ensureColumn(tableName, name, alterDDL string) (err error) {
	rows, err := i.DB.Query(`pragma table_info(` + tableName + `)`)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "inspect sqlite "+tableName+" columns", err)
	}
	defer func() {
		if closeErr := i.rowsClose(rows); err == nil && closeErr != nil {
			err = errs.Wrap(errs.CodeInternal, "close "+tableName+" column rows", closeErr)
		}
	}()

	for rows.Next() {
		var (
			cid        int
			column     string
			dataType   string
			notNull    int
			defaultV   sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &column, &dataType, &notNull, &defaultV, &primaryKey); err != nil {
			return errs.Wrap(errs.CodeInternal, "scan sqlite "+tableName+" column", err)
		}
		if column == name {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return errs.Wrap(errs.CodeInternal, "iterate sqlite "+tableName+" columns", err)
	}
	if _, err := i.DB.Exec(alterDDL); err != nil {
		if isDuplicateColumnError(err) {
			return nil
		}
		return errs.Wrap(errs.CodeInternal, "migrate sqlite "+tableName+" table", err)
	}
	return nil
}

func isDuplicateColumnError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "duplicate column name")
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}

func nullableIntPtr(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
