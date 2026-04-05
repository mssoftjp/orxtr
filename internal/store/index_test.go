package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"

	_ "modernc.org/sqlite"
)

func openIndexDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open(): %v", err)
	}
	index := Index{DB: db}
	if err := index.ConfigureDB(); err != nil {
		t.Fatalf("ConfigureDB(): %v", err)
	}
	if err := index.InitSchema(); err != nil {
		t.Fatalf("InitSchema(): %v", err)
	}
	return db
}

func TestIndexConfigureDBAndInitSchema(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()

	var busyTimeout int
	if err := db.QueryRow(`pragma busy_timeout;`).Scan(&busyTimeout); err != nil {
		t.Fatalf("pragma busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout = %d", busyTimeout)
	}
	var foreignKeys int
	if err := db.QueryRow(`pragma foreign_keys;`).Scan(&foreignKeys); err != nil {
		t.Fatalf("pragma foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d", foreignKeys)
	}
	var count int
	if err := db.QueryRow(`select count(*) from sqlite_master where type='table' and name='runs'`).Scan(&count); err != nil {
		t.Fatalf("sqlite_master runs: %v", err)
	}
	if count != 1 {
		t.Fatalf("runs table count = %d", count)
	}
	if err := db.QueryRow(`select count(*) from sqlite_master where type='table' and name='mission_runs'`).Scan(&count); err != nil {
		t.Fatalf("sqlite_master mission_runs: %v", err)
	}
	if count != 1 {
		t.Fatalf("mission_runs table count = %d", count)
	}
	for _, column := range []string{"repo_id", "mission_path", "mission_hash", "mission_run_id", "phase_index", "phase_name", "turn_count", "is_drift_evaluation", "drift_for_run_id"} {
		var columnCount int
		if err := db.QueryRow(`select count(*) from pragma_table_info('runs') where name = ?`, column).Scan(&columnCount); err != nil {
			t.Fatalf("pragma_table_info(%s): %v", column, err)
		}
		if columnCount != 1 {
			t.Fatalf("runs column %q count = %d, want 1", column, columnCount)
		}
	}
	for _, tc := range []struct {
		table  string
		column string
	}{
		{table: "workspaces", column: "repo_id"},
		{table: "mission_runs", column: "repo_id"},
	} {
		var columnCount int
		if err := db.QueryRow(`select count(*) from pragma_table_info('`+tc.table+`') where name = ?`, tc.column).Scan(&columnCount); err != nil {
			t.Fatalf("pragma_table_info(%s.%s): %v", tc.table, tc.column, err)
		}
		if columnCount != 1 {
			t.Fatalf("%s column %q count = %d, want 1", tc.table, tc.column, columnCount)
		}
	}
}

func TestIndexConfigureAndInitErrors(t *testing.T) {
	db := openIndexDB(t)
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close(): %v", err)
	}
	index := Index{DB: db}
	if err := index.ConfigureDB(); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ConfigureDB(closed) code = %q", errs.Code(err))
	}
	if err := index.InitSchema(); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("InitSchema(closed) code = %q", errs.Code(err))
	}
}

func TestIndexRunWorkspaceID(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()
	index := Index{DB: db}
	if _, err := db.ExecContext(context.Background(), `
insert into workspaces (workspace_id, workspace_root, created_at, updated_at) values ('ws_1', '/tmp/ws', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z');
insert into runs (run_id, workspace_id, provider, mode, rule_set, runtime_state, task_state, created_at, updated_at, prompt_hash)
values ('run_1', 'ws_1', 'codex', 'inspect', 'base', 'completed', 'done', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z', 'hash');
`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	workspaceID, err := index.RunWorkspaceID(context.Background(), "run_1")
	if err != nil {
		t.Fatalf("RunWorkspaceID(): %v", err)
	}
	if workspaceID != "ws_1" {
		t.Fatalf("RunWorkspaceID() = %q", workspaceID)
	}
	if _, err := index.RunWorkspaceID(context.Background(), "missing"); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("RunWorkspaceID(missing) code = %q", errs.Code(err))
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close(): %v", err)
	}
	if _, err := index.RunWorkspaceID(context.Background(), "run_1"); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("RunWorkspaceID(closed) code = %q", errs.Code(err))
	}
}

func TestIndexLatestRunID(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()
	index := Index{DB: db}
	if _, err := db.ExecContext(context.Background(), `
insert into workspaces (workspace_id, workspace_root, created_at, updated_at) values ('ws_2', '/tmp/ws', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z');
insert into runs (run_id, workspace_id, provider, mode, rule_set, runtime_state, task_state, created_at, updated_at, prompt_hash)
values
('run_terminal', 'ws_2', 'codex', 'inspect', 'base', 'completed', 'done', '2026-03-18T00:00:00Z', '2026-03-18T00:00:01Z', 'a'),
('run_active', 'ws_2', 'codex', 'inspect', 'base', 'running', 'in_progress', '2026-03-18T00:00:00Z', '2026-03-18T00:00:02Z', 'b'),
('run_latest', 'ws_2', 'codex', 'inspect', 'base', 'failed', 'retryable_error', '2026-03-18T00:00:00Z', '2026-03-18T00:00:03Z', 'c');
`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	runID, err := index.LatestRunID(context.Background(), "ws_2", false, false)
	if err != nil || runID != "run_latest" {
		t.Fatalf("LatestRunID(all) = %q, %v", runID, err)
	}
	runID, err = index.LatestRunID(context.Background(), "ws_2", true, false)
	if err != nil || runID != "run_latest" {
		t.Fatalf("LatestRunID(terminal) = %q, %v", runID, err)
	}
	runID, err = index.LatestRunID(context.Background(), "ws_2", false, true)
	if err != nil || runID != "run_active" {
		t.Fatalf("LatestRunID(active) = %q, %v", runID, err)
	}
	if _, err := index.LatestRunID(context.Background(), "missing", false, false); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("LatestRunID(missing) code = %q", errs.Code(err))
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close(): %v", err)
	}
	if _, err := index.LatestRunID(context.Background(), "ws_2", false, false); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("LatestRunID(closed) code = %q", errs.Code(err))
	}
}

func TestIndexGCRowsRunRefsAndPIDAliveNullable(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()
	index := Index{DB: db}
	if _, err := db.ExecContext(context.Background(), `
insert into workspaces (workspace_id, workspace_root, created_at, updated_at) values ('ws_3', '/tmp/ws', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z');
insert into runs (run_id, workspace_id, provider, mode, rule_set, runtime_state, task_state, created_at, updated_at, prompt_hash)
values ('run_gc', 'ws_3', 'codex', 'inspect', 'base', 'running', 'in_progress', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z', 'hash');
`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	rows, err := index.GCRows(context.Background())
	if err != nil || len(rows) != 1 || rows[0].RunID != "run_gc" {
		t.Fatalf("GCRows() = %+v, %v", rows, err)
	}
	refs, err := index.RunRefs(context.Background())
	if err != nil || len(refs) != 1 || refs[0].RunID != "run_gc" {
		t.Fatalf("RunRefs() = %+v, %v", refs, err)
	}
	if !PIDAliveNullable(sql.NullInt64{Int64: 1, Valid: true}, func(pid int) bool { return pid == 1 }) {
		t.Fatal("PIDAliveNullable(valid) = false")
	}
	if PIDAliveNullable(sql.NullInt64{}, func(int) bool { return true }) {
		t.Fatal("PIDAliveNullable(invalid) = true")
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close(): %v", err)
	}
	if _, err := index.GCRows(context.Background()); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("GCRows(closed) code = %q", errs.Code(err))
	}
	if _, err := index.RunRefs(context.Background()); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("RunRefs(closed) code = %q", errs.Code(err))
	}
}

func TestIndexListRunRefs(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()
	index := Index{DB: db}
	if _, err := db.ExecContext(context.Background(), `
insert into workspaces (workspace_id, workspace_root, created_at, updated_at) values
('ws_list_a', '/tmp/ws-a', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z'),
('ws_list_b', '/tmp/ws-b', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z');
insert into runs (run_id, workspace_id, provider, mode, rule_set, runtime_state, task_state, created_at, updated_at, prompt_hash)
values
('run_list_old', 'ws_list_a', 'codex', 'inspect', 'base', 'completed', 'done', '2026-03-18T00:00:00Z', '2026-03-18T00:00:01Z', 'a'),
('run_list_new', 'ws_list_a', 'codex', 'inspect', 'base', 'completed', 'done', '2026-03-18T00:00:00Z', '2026-03-18T00:00:03Z', 'b'),
('run_list_other', 'ws_list_b', 'claude', 'mutate', 'base', 'failed', 'retryable_error', '2026-03-18T00:00:00Z', '2026-03-18T00:00:02Z', 'c');
`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	refs, err := index.ListRunRefs(context.Background(), "ws_list_a", 10, false)
	if err != nil {
		t.Fatalf("ListRunRefs(workspace): %v", err)
	}
	if len(refs) != 2 || refs[0].RunID != "run_list_new" || refs[1].RunID != "run_list_old" {
		t.Fatalf("ListRunRefs(workspace) = %+v", refs)
	}

	refs, err = index.ListRunRefs(context.Background(), "", 2, false)
	if err != nil {
		t.Fatalf("ListRunRefs(all): %v", err)
	}
	if len(refs) != 2 || refs[0].RunID != "run_list_new" || refs[1].RunID != "run_list_other" {
		t.Fatalf("ListRunRefs(all) = %+v", refs)
	}

	refs, err = index.ListRunRefs(context.Background(), "", 10, true)
	if err != nil {
		t.Fatalf("ListRunRefs(active): %v", err)
	}
	if len(refs) != 0 {
		t.Fatalf("ListRunRefs(active) = %+v, want none", refs)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("db.Close(): %v", err)
	}
	if _, err := index.ListRunRefs(context.Background(), "", 1, false); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ListRunRefs(closed) code = %q", errs.Code(err))
	}
}

func TestIndexMissionRunRowsAndRefs(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()
	index := Index{DB: db}
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `
insert into workspaces (workspace_id, workspace_root, created_at, updated_at) values
('ws_mr_a', '/tmp/ws-a', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z'),
('ws_mr_b', '/tmp/ws-b', '2026-03-18T00:00:00Z', '2026-03-18T00:00:00Z');
`); err != nil {
		t.Fatalf("insert workspaces: %v", err)
	}

	missionRun := &schema.MissionRun{
		MissionRunID:  "mr_1",
		WorkspaceID:   "ws_mr_a",
		WorkspaceRoot: "/tmp/ws-a",
		RepoID:        "repo_shared",
		MissionPath:   "/tmp/ws-a/mission.toml",
		MissionHash:   "hash-1",
		CurrentPhase:  1,
		Status:        "running",
		CreatedAt:     "2026-03-18T00:00:00Z",
		UpdatedAt:     "2026-03-18T00:00:01Z",
	}
	if err := index.UpsertMissionRunRow(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRunRow(insert): %v", err)
	}
	missionRun.Status = "completed"
	missionRun.UpdatedAt = "2026-03-18T00:00:02Z"
	missionRun.CompletedAt = "2026-03-18T00:00:02Z"
	if err := index.UpsertMissionRunRow(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRunRow(update): %v", err)
	}

	if _, err := db.ExecContext(ctx, `
insert into mission_runs (mission_run_id, workspace_id, repo_id, mission_path, mission_hash, current_phase, status, created_at, updated_at)
values ('mr_2', 'ws_mr_b', 'repo_shared', '/tmp/ws-b/mission.toml', 'hash-2', 0, 'paused_approval', '2026-03-18T00:00:00Z', '2026-03-18T00:00:01Z');
`); err != nil {
		t.Fatalf("insert mission run row: %v", err)
	}

	workspaceID, err := index.MissionRunWorkspaceID(ctx, "mr_1")
	if err != nil || workspaceID != "ws_mr_a" {
		t.Fatalf("MissionRunWorkspaceID() = %q, %v", workspaceID, err)
	}
	if _, err := index.MissionRunWorkspaceID(ctx, "missing"); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("MissionRunWorkspaceID(missing) code = %q", errs.Code(err))
	}

	refs, err := index.ListMissionRunRefs(ctx, "ws_mr_a", 10)
	if err != nil {
		t.Fatalf("ListMissionRunRefs(workspace): %v", err)
	}
	if len(refs) != 1 || refs[0].MissionRunID != "mr_1" {
		t.Fatalf("ListMissionRunRefs(workspace) = %+v", refs)
	}

	refs, err = index.ListMissionRunRefs(ctx, "", 2)
	if err != nil {
		t.Fatalf("ListMissionRunRefs(all): %v", err)
	}
	if len(refs) != 2 || refs[0].MissionRunID != "mr_1" || refs[1].MissionRunID != "mr_2" {
		t.Fatalf("ListMissionRunRefs(all) = %+v", refs)
	}

	refs, err = index.ListMissionRunRefsByRepoID(ctx, "repo_shared", 10)
	if err != nil {
		t.Fatalf("ListMissionRunRefsByRepoID(): %v", err)
	}
	if len(refs) != 2 || refs[0].MissionRunID != "mr_1" || refs[1].MissionRunID != "mr_2" {
		t.Fatalf("ListMissionRunRefsByRepoID() = %+v", refs)
	}
}

func TestIndexEnsureWorkspaceUpsertRunAndDelete(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()
	index := Index{DB: db}
	ctx := context.Background()
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   "ws_write",
		WorkspaceRoot: "/tmp/ws-write",
		RepoID:        "repo_write",
	}
	if err := index.EnsureWorkspace(ctx, workspace, "2026-03-18T00:00:00Z"); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &schema.RunRecord{
		RunID:             "run_write",
		WorkspaceID:       workspace.WorkspaceID,
		RepoID:            workspace.RepoID,
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		RuntimeState:      schema.RuntimeRunning,
		TaskState:         schema.TaskInProgress,
		SupervisorPID:     42,
		ProviderPID:       43,
		ContinueOfRunID:   "run_prev",
		CreatedAt:         "2026-03-18T00:00:00Z",
		UpdatedAt:         "2026-03-18T00:00:01Z",
		PromptHash:        "hash",
		ResultPath:        "/tmp/result.json",
		Signal:            "SIGINT",
		MissionPath:       "/tmp/mission.toml",
		MissionHash:       "mission-hash",
		MissionRunID:      "mission_run_1",
		PhaseIndex:        2,
		PhaseName:         "review",
		IsDriftEvaluation: true,
		DriftForRunID:     "run_phase_1",
		TurnCount:         4,
	}
	exitCode := 1
	run.ExitCode = &exitCode
	if err := index.UpsertRunRow(ctx, run); err != nil {
		t.Fatalf("UpsertRunRow(insert): %v", err)
	}
	run.TaskState = schema.TaskDone
	run.RuntimeState = schema.RuntimeCompleted
	run.EndedAt = "2026-03-18T00:00:02Z"
	if err := index.UpsertRunRow(ctx, run); err != nil {
		t.Fatalf("UpsertRunRow(update): %v", err)
	}
	runID, err := index.LatestRunID(ctx, workspace.WorkspaceID, false, false)
	if err != nil || runID != run.RunID {
		t.Fatalf("LatestRunID() = %q, %v", runID, err)
	}
	var repoID, missionPath, missionHash, missionRunID, phaseName, driftForRunID sql.NullString
	var phaseIndex, turnCount, isDriftEvaluation int
	if err := db.QueryRowContext(ctx, `select repo_id, mission_path, mission_hash, mission_run_id, phase_index, phase_name, turn_count, is_drift_evaluation, drift_for_run_id from runs where run_id = ?`, run.RunID).Scan(&repoID, &missionPath, &missionHash, &missionRunID, &phaseIndex, &phaseName, &turnCount, &isDriftEvaluation, &driftForRunID); err != nil {
		t.Fatalf("query mission columns: %v", err)
	}
	if !repoID.Valid || repoID.String != run.RepoID {
		t.Fatalf("repo_id = %#v, want %q", repoID, run.RepoID)
	}
	if !missionPath.Valid || missionPath.String != run.MissionPath {
		t.Fatalf("mission_path = %#v, want %q", missionPath, run.MissionPath)
	}
	if !missionHash.Valid || missionHash.String != run.MissionHash {
		t.Fatalf("mission_hash = %#v, want %q", missionHash, run.MissionHash)
	}
	if !missionRunID.Valid || missionRunID.String != run.MissionRunID {
		t.Fatalf("mission_run_id = %#v, want %q", missionRunID, run.MissionRunID)
	}
	if phaseIndex != run.PhaseIndex {
		t.Fatalf("phase_index = %d, want %d", phaseIndex, run.PhaseIndex)
	}
	if !phaseName.Valid || phaseName.String != run.PhaseName {
		t.Fatalf("phase_name = %#v, want %q", phaseName, run.PhaseName)
	}
	if turnCount != run.TurnCount {
		t.Fatalf("turn_count = %d, want %d", turnCount, run.TurnCount)
	}
	if isDriftEvaluation != 1 {
		t.Fatalf("is_drift_evaluation = %d, want 1", isDriftEvaluation)
	}
	if !driftForRunID.Valid || driftForRunID.String != run.DriftForRunID {
		t.Fatalf("drift_for_run_id = %#v, want %q", driftForRunID, run.DriftForRunID)
	}
	if err := index.DeleteRunRow(ctx, run.RunID); err != nil {
		t.Fatalf("DeleteRunRow(): %v", err)
	}
	if _, err := index.RunWorkspaceID(ctx, run.RunID); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("RunWorkspaceID(after delete) code = %q", errs.Code(err))
	}
}

func TestIndexInitSchemaMigratesExistingRunsTable(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open(): %v", err)
	}
	defer func() { _ = db.Close() }()

	index := Index{DB: db}
	if err := index.ConfigureDB(); err != nil {
		t.Fatalf("ConfigureDB(): %v", err)
	}
	if _, err := db.Exec(`
create table workspaces (
  workspace_id text primary key,
  workspace_root text not null,
  created_at text not null,
  updated_at text not null
);

create table runs (
  run_id text primary key,
  workspace_id text not null,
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
  result_path text,
  error_code text,
  error_message text,
  foreign key(workspace_id) references workspaces(workspace_id)
);
`); err != nil {
		t.Fatalf("seed old schema: %v", err)
	}

	if err := index.InitSchema(); err != nil {
		t.Fatalf("InitSchema(): %v", err)
	}

	for _, column := range []string{"mission_path", "mission_hash", "mission_run_id", "phase_index", "phase_name", "is_drift_evaluation", "drift_for_run_id"} {
		var columnCount int
		if err := db.QueryRow(`select count(*) from pragma_table_info('runs') where name = ?`, column).Scan(&columnCount); err != nil {
			t.Fatalf("pragma_table_info(%s): %v", column, err)
		}
		if columnCount != 1 {
			t.Fatalf("runs column %q count = %d, want 1", column, columnCount)
		}
	}
}

func TestIsDuplicateColumnError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "duplicate column", err: errors.New("SQL logic error: duplicate column name: mission_path (1)"), want: true},
		{name: "other error", err: errors.New("database is locked"), want: false},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := isDuplicateColumnError(tt.err); got != tt.want {
				t.Fatalf("isDuplicateColumnError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestIndexExecFailures(t *testing.T) {
	db := openIndexDB(t)
	defer func() { _ = db.Close() }()
	index := Index{
		DB: db,
		Exec: func(*sql.DB, context.Context, string, ...any) (sql.Result, error) {
			return nil, errors.New("exec failed")
		},
	}
	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_fail", WorkspaceRoot: "/tmp/ws-fail"}
	run := &schema.RunRecord{
		RunID:        "run_fail",
		WorkspaceID:  workspace.WorkspaceID,
		Provider:     schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		RuntimeState: schema.RuntimeRunning,
		TaskState:    schema.TaskInProgress,
		CreatedAt:    "2026-03-18T00:00:00Z",
		UpdatedAt:    "2026-03-18T00:00:00Z",
		PromptHash:   "hash",
	}
	if err := index.EnsureWorkspace(ctx, workspace, "2026-03-18T00:00:00Z"); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("EnsureWorkspace(exec fail) code = %q", errs.Code(err))
	}
	if err := index.UpsertRunRow(ctx, run); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("UpsertRunRow(exec fail) code = %q", errs.Code(err))
	}
	if err := index.UpsertMissionRunRow(ctx, &schema.MissionRun{
		MissionRunID:  "mr_fail",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   "/tmp/ws-fail/mission.toml",
		MissionHash:   "hash",
		Status:        "running",
		CreatedAt:     "2026-03-18T00:00:00Z",
		UpdatedAt:     "2026-03-18T00:00:00Z",
	}); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("UpsertMissionRunRow(exec fail) code = %q", errs.Code(err))
	}
	if err := index.DeleteRunRow(ctx, run.RunID); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("DeleteRunRow(exec fail) code = %q", errs.Code(err))
	}
}

func TestIndexRowsIterationAndCloseErrors(t *testing.T) {
	t.Run("gc rows branches", func(t *testing.T) {
		scanIndex := Index{DB: sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id", "runtime_state", "ended_at", "supervisor_pid", "provider_pid"},
				values:  [][]driver.Value{{"run1", nil, "running", nil, nil, nil}},
			},
		}}})}
		defer func() { _ = scanIndex.DB.Close() }()
		if _, err := scanIndex.GCRows(context.Background()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GCRows(scan error) code = %q", errs.Code(err))
		}

		nextIndex := Index{DB: sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id", "runtime_state", "ended_at", "supervisor_pid", "provider_pid"},
				nextErr: errors.New("gc next failed"),
			},
		}}})}
		defer func() { _ = nextIndex.DB.Close() }()
		if _, err := nextIndex.GCRows(context.Background()); err == nil || err.Error() != "gc next failed" {
			t.Fatalf("GCRows(rows.Err) err = %v", err)
		}

		closeIndex := Index{
			DB: sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
				rows: &scriptedRows{columns: []string{"run_id", "workspace_id", "runtime_state", "ended_at", "supervisor_pid", "provider_pid"}},
			}}}),
			RowsClose: func(*sql.Rows) error { return errors.New("gc close failed") },
		}
		defer func() { _ = closeIndex.DB.Close() }()
		if _, err := closeIndex.GCRows(context.Background()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("GCRows(close error) code = %q", errs.Code(err))
		}
	})

	t.Run("run refs branches", func(t *testing.T) {
		scanIndex := Index{DB: sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id"},
				values:  [][]driver.Value{{"run1", nil}},
			},
		}}})}
		defer func() { _ = scanIndex.DB.Close() }()
		if _, err := scanIndex.RunRefs(context.Background()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("RunRefs(scan error) code = %q", errs.Code(err))
		}

		nextIndex := Index{DB: sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
			rows: &scriptedRows{
				columns: []string{"run_id", "workspace_id"},
				nextErr: errors.New("resync next failed"),
			},
		}}})}
		defer func() { _ = nextIndex.DB.Close() }()
		if _, err := nextIndex.RunRefs(context.Background()); err == nil || err.Error() != "resync next failed" {
			t.Fatalf("RunRefs(rows.Err) err = %v", err)
		}

		closeIndex := Index{
			DB: sql.OpenDB(&scriptedConnector{queries: []scriptedQuery{{
				rows: &scriptedRows{columns: []string{"run_id", "workspace_id"}},
			}}}),
			RowsClose: func(*sql.Rows) error { return errors.New("resync close failed") },
		}
		defer func() { _ = closeIndex.DB.Close() }()
		if _, err := closeIndex.RunRefs(context.Background()); errs.Code(err) != errs.CodeInternal {
			t.Fatalf("RunRefs(close error) code = %q", errs.Code(err))
		}
	})
}

type scriptedConnector struct {
	mu      sync.Mutex
	queries []scriptedQuery
}

type scriptedQuery struct {
	rows driver.Rows
	err  error
}

func (c *scriptedConnector) Connect(context.Context) (driver.Conn, error) {
	return &scriptedConn{connector: c}, nil
}

func (c *scriptedConnector) Driver() driver.Driver { return scriptedDriver{connector: c} }

type scriptedDriver struct {
	connector *scriptedConnector
}

func (d scriptedDriver) Open(string) (driver.Conn, error) {
	return &scriptedConn{connector: d.connector}, nil
}

type scriptedConn struct {
	connector *scriptedConnector
}

func (c *scriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare not supported")
}

func (c *scriptedConn) Close() error              { return nil }
func (c *scriptedConn) Begin() (driver.Tx, error) { return nil, errors.New("begin not supported") }

func (c *scriptedConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	c.connector.mu.Lock()
	defer c.connector.mu.Unlock()
	if len(c.connector.queries) == 0 {
		return nil, errors.New("unexpected query")
	}
	query := c.connector.queries[0]
	c.connector.queries = c.connector.queries[1:]
	return query.rows, query.err
}

type scriptedRows struct {
	columns []string
	values  [][]driver.Value
	nextErr error
	index   int
}

func (r *scriptedRows) Columns() []string { return r.columns }

func (r *scriptedRows) Close() error { return nil }

func (r *scriptedRows) Next(dest []driver.Value) error {
	if r.index < len(r.values) {
		copy(dest, r.values[r.index])
		r.index++
		return nil
	}
	if r.nextErr != nil {
		return r.nextErr
	}
	return io.EOF
}
