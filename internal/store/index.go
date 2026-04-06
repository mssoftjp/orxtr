package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type RunRef struct {
	RunID       string
	WorkspaceID string
}

type MissionRunRef struct {
	MissionRunID           string
	WorkspaceID            string
	ExecutionWorkspaceRoot string
	UpdatedAt              string
}

type MissionRunLocator struct {
	WorkspaceID            string
	ExecutionWorkspaceRoot string
	UpdatedAt              string
}

type GCRunRow struct {
	RunRef
	RuntimeState  string
	EndedAt       string
	SupervisorPID *int
	ProviderPID   *int
}

type Index struct {
	Layout Layout
}

func (i Index) RunWorkspaceID(ctx context.Context, runID string) (string, error) {
	workspaceIDs, err := i.workspaceIDs()
	if err != nil {
		return "", errs.Wrap(errs.CodeInternal, "list workspaces for run lookup", err)
	}
	for _, workspaceID := range workspaceIDs {
		if err := ctx.Err(); err != nil {
			return "", errs.Wrap(errs.CodeInternal, "query run by id", err)
		}
		if i.fileExists(rundir.RunJSONPath(i.Layout.RunDir(workspaceID, runID))) {
			return workspaceID, nil
		}
	}
	return "", errs.Wrap(errs.CodeRunNotFound, "run not found", nil)
}

func (i Index) MissionRunWorkspaceID(ctx context.Context, missionRunID string) (string, error) {
	locator, err := i.MissionRunLocator(ctx, missionRunID)
	if err != nil {
		return "", err
	}
	return locator.WorkspaceID, nil
}

func (i Index) MissionRunLocator(ctx context.Context, missionRunID string) (MissionRunLocator, error) {
	workspaceIDs, err := i.workspaceIDs()
	if err != nil {
		return MissionRunLocator{}, errs.Wrap(errs.CodeInternal, "list workspaces for mission run lookup", err)
	}
	for _, workspaceID := range workspaceIDs {
		if err := ctx.Err(); err != nil {
			return MissionRunLocator{}, errs.Wrap(errs.CodeInternal, "query mission run locator", err)
		}
		ref, _, found, err := i.readMissionRunRef(workspaceID, missionRunID)
		if err != nil {
			return MissionRunLocator{}, errs.Wrap(errs.CodeInternal, "read mission run locator", err)
		}
		if !found {
			continue
		}
		return MissionRunLocator{
			WorkspaceID:            ref.WorkspaceID,
			ExecutionWorkspaceRoot: ref.ExecutionWorkspaceRoot,
			UpdatedAt:              ref.UpdatedAt,
		}, nil
	}
	return MissionRunLocator{}, errs.Wrap(errs.CodeRunNotFound, "mission run not found", nil)
}

func (i Index) LatestRunID(ctx context.Context, workspaceID string, terminalOnly bool, activeOnly bool) (string, error) {
	runRows, err := i.runRows(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	filtered := make([]runRow, 0, len(runRows))
	for _, row := range runRows {
		if terminalOnly && !isTerminalRunState(row.Run.RuntimeState) {
			continue
		}
		if activeOnly && !isActiveRunState(row.Run.RuntimeState) {
			continue
		}
		filtered = append(filtered, row)
	}
	if len(filtered) == 0 {
		return "", errs.Wrap(errs.CodeRunNotFound, "run not found", nil)
	}
	sortRunRows(filtered)
	return filtered[0].Run.RunID, nil
}

func (i Index) GCRows(ctx context.Context) ([]GCRunRow, error) {
	rows, err := i.runRows(ctx, "")
	if err != nil {
		return nil, err
	}
	refs := make([]GCRunRow, 0, len(rows))
	for _, row := range rows {
		run := row.Run
		refs = append(refs, GCRunRow{
			RunRef: RunRef{
				RunID:       run.RunID,
				WorkspaceID: row.WorkspaceID,
			},
			RuntimeState:  run.RuntimeState,
			EndedAt:       strings.TrimSpace(run.EndedAt),
			SupervisorPID: optionalInt(run.SupervisorPID),
			ProviderPID:   optionalInt(run.ProviderPID),
		})
	}
	return refs, nil
}

func (i Index) RunRefs(ctx context.Context) ([]RunRef, error) {
	rows, err := i.runRows(ctx, "")
	if err != nil {
		return nil, err
	}
	refs := make([]RunRef, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, RunRef{
			RunID:       row.Run.RunID,
			WorkspaceID: row.WorkspaceID,
		})
	}
	return refs, nil
}

func (i Index) ListRunRefs(ctx context.Context, workspaceID string, limit int, activeOnly bool) ([]RunRef, error) {
	rows, err := i.runRows(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	filtered := make([]runRow, 0, len(rows))
	for _, row := range rows {
		if activeOnly && !isActiveRunState(row.Run.RuntimeState) {
			continue
		}
		filtered = append(filtered, row)
	}
	sortRunRows(filtered)
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[:limit]
	}
	refs := make([]RunRef, 0, len(filtered))
	for _, row := range filtered {
		refs = append(refs, RunRef{
			RunID:       row.Run.RunID,
			WorkspaceID: row.WorkspaceID,
		})
	}
	return refs, nil
}

func (i Index) ListMissionRunRefs(ctx context.Context, workspaceID string, limit int) ([]MissionRunRef, error) {
	rows, err := i.missionRunRows(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	sortMissionRunRows(rows)
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	refs := make([]MissionRunRef, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, row.Ref)
	}
	return refs, nil
}

func (i Index) ListMissionRunRefsByRepoID(ctx context.Context, repoID string, limit int) ([]MissionRunRef, error) {
	rows, err := i.missionRunRows(ctx, "")
	if err != nil {
		return nil, err
	}
	filtered := make([]missionRunRow, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.RepoID) != repoID {
			continue
		}
		filtered = append(filtered, row)
	}
	sortMissionRunRows(filtered)
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[:limit]
	}
	refs := make([]MissionRunRef, 0, len(filtered))
	for _, row := range filtered {
		refs = append(refs, row.Ref)
	}
	return refs, nil
}

func (i Index) EnsureWorkspace(_ context.Context, workspace schema.WorkspaceInfo, now string) error {
	record := workspaceRecord{
		WorkspaceID:   strings.TrimSpace(workspace.WorkspaceID),
		WorkspaceRoot: strings.TrimSpace(workspace.WorkspaceRoot),
		RepoID:        strings.TrimSpace(workspace.RepoID),
		CreatedAt:     strings.TrimSpace(now),
		UpdatedAt:     strings.TrimSpace(now),
	}
	if record.WorkspaceID == "" {
		return nil
	}
	if err := i.Layout.Deps.EnsureDir(i.Layout.WorkspaceDir(record.WorkspaceID), 0o700); err != nil {
		return errs.Wrap(errs.CodeInternal, "create workspace directory", err)
	}
	var existing workspaceRecord
	if err := i.Layout.ReadWorkspaceJSON(record.WorkspaceID, &existing); err == nil {
		if strings.TrimSpace(existing.CreatedAt) != "" {
			record.CreatedAt = existing.CreatedAt
		}
		if record.WorkspaceRoot == "" {
			record.WorkspaceRoot = strings.TrimSpace(existing.WorkspaceRoot)
		}
		if record.RepoID == "" {
			record.RepoID = strings.TrimSpace(existing.RepoID)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errs.Wrap(errs.CodeInternal, "read workspace record", err)
	}
	if record.CreatedAt == "" {
		record.CreatedAt = record.UpdatedAt
	}
	if err := i.Layout.WriteWorkspaceJSON(record); err != nil {
		return errs.Wrap(errs.CodeInternal, "write workspace record", err)
	}
	return nil
}

func (i Index) UpsertRunRow(context.Context, *schema.RunRecord) error {
	return nil
}

func (i Index) DeleteRunRow(context.Context, string) error {
	return nil
}

func (i Index) UpsertMissionRunRow(_ context.Context, missionRun *schema.MissionRun) error {
	if missionRun == nil {
		return nil
	}
	workspaceID := strings.TrimSpace(missionRun.WorkspaceID)
	missionRunID := strings.TrimSpace(missionRun.MissionRunID)
	if workspaceID == "" || missionRunID == "" {
		return nil
	}
	metaPath := i.Layout.MissionRunMetaPath(workspaceID, missionRunID)
	if err := i.Layout.Deps.EnsureDir(filepath.Dir(metaPath), 0o700); err != nil {
		return errs.Wrap(errs.CodeInternal, "create mission run metadata directory", err)
	}
	meta := missionRunMeta{
		WorkspaceID:            workspaceID,
		RepoID:                 strings.TrimSpace(missionRun.RepoID),
		ExecutionWorkspaceRoot: executionWorkspaceRoot(missionRun),
		UpdatedAt:              strings.TrimSpace(missionRun.UpdatedAt),
	}
	if err := i.Layout.WriteMissionRunMeta(workspaceID, missionRunID, meta); err != nil {
		return errs.Wrap(errs.CodeInternal, "write mission run metadata", err)
	}
	return nil
}

func PIDAliveNullable(value *int, pidAlive func(int) bool) bool {
	if value == nil {
		return false
	}
	return pidAlive(*value)
}

type runRow struct {
	WorkspaceID string
	Run         schema.RunRecord
}

type missionRunRow struct {
	Ref    MissionRunRef
	RepoID string
}

func (i Index) workspaceIDs() ([]string, error) {
	entries, err := i.readDir(i.workspacesRoot())
	if err != nil {
		return nil, err
	}
	workspaceIDs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		workspaceIDs = append(workspaceIDs, entry.Name())
	}
	sort.Strings(workspaceIDs)
	return workspaceIDs, nil
}

func (i Index) runRows(ctx context.Context, workspaceID string) ([]runRow, error) {
	workspaceIDs, err := i.scopedWorkspaceIDs(workspaceID)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "list runs", err)
	}
	rows := make([]runRow, 0)
	for _, currentWorkspaceID := range workspaceIDs {
		if err := ctx.Err(); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "query runs list", err)
		}
		entries, err := i.readDir(i.Layout.RunsDir(currentWorkspaceID))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, errs.Wrap(errs.CodeInternal, "read run directories", err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			runID := entry.Name()
			var run schema.RunRecord
			if err := i.Layout.ReadRunJSON(currentWorkspaceID, runID, &run); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return nil, errs.Wrap(errs.CodeInternal, "read run snapshot", err)
			}
			if strings.TrimSpace(run.RunID) == "" {
				run.RunID = runID
			}
			if strings.TrimSpace(run.WorkspaceID) == "" {
				run.WorkspaceID = currentWorkspaceID
			}
			rows = append(rows, runRow{
				WorkspaceID: currentWorkspaceID,
				Run:         run,
			})
		}
	}
	return rows, nil
}

func (i Index) missionRunRows(ctx context.Context, workspaceID string) ([]missionRunRow, error) {
	workspaceIDs, err := i.scopedWorkspaceIDs(workspaceID)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "list mission runs", err)
	}
	rows := make([]missionRunRow, 0)
	for _, currentWorkspaceID := range workspaceIDs {
		if err := ctx.Err(); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "query mission runs list", err)
		}
		seen := map[string]struct{}{}
		metaEntries, err := i.readDir(i.Layout.MissionRunIndexDir(currentWorkspaceID))
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, errs.Wrap(errs.CodeInternal, "read mission run metadata directories", err)
			}
		} else {
			for _, entry := range metaEntries {
				if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
					continue
				}
				missionRunID := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
				if strings.TrimSpace(missionRunID) == "" {
					continue
				}
				row, found, err := i.readMissionRunRow(currentWorkspaceID, missionRunID)
				if err != nil {
					return nil, errs.Wrap(errs.CodeInternal, "read mission run metadata", err)
				}
				if !found {
					continue
				}
				rows = append(rows, row)
				seen[missionRunID] = struct{}{}
			}
		}
		entries, err := i.readDir(i.Layout.MissionRunsDir(currentWorkspaceID))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, errs.Wrap(errs.CodeInternal, "read mission run directories", err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			missionRunID := entry.Name()
			if _, ok := seen[missionRunID]; ok {
				continue
			}
			row, found, err := i.readMissionRunRow(currentWorkspaceID, missionRunID)
			if err != nil {
				return nil, errs.Wrap(errs.CodeInternal, "read mission run snapshot", err)
			}
			if !found {
				continue
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func (i Index) readMissionRunRef(workspaceID, missionRunID string) (MissionRunRef, string, bool, error) {
	metaPath := i.Layout.MissionRunMetaPath(workspaceID, missionRunID)
	if i.fileExists(metaPath) {
		var meta missionRunMeta
		if err := i.Layout.ReadMissionRunMeta(workspaceID, missionRunID, &meta); err != nil {
			return MissionRunRef{}, "", false, err
		}
		return MissionRunRef{
			MissionRunID:           missionRunID,
			WorkspaceID:            firstNonEmpty(strings.TrimSpace(meta.WorkspaceID), workspaceID),
			ExecutionWorkspaceRoot: strings.TrimSpace(meta.ExecutionWorkspaceRoot),
			UpdatedAt:              strings.TrimSpace(meta.UpdatedAt),
		}, strings.TrimSpace(meta.RepoID), true, nil
	}

	path := rundir.MissionRunJSONPath(i.Layout.MissionRunDir(workspaceID, missionRunID))
	if !i.fileExists(path) {
		return MissionRunRef{}, "", false, nil
	}
	var missionRun schema.MissionRun
	if err := i.Layout.ReadMissionRunJSON(workspaceID, missionRunID, &missionRun); err != nil {
		return MissionRunRef{}, "", false, err
	}
	return MissionRunRef{
		MissionRunID:           firstNonEmpty(strings.TrimSpace(missionRun.MissionRunID), missionRunID),
		WorkspaceID:            firstNonEmpty(strings.TrimSpace(missionRun.WorkspaceID), workspaceID),
		ExecutionWorkspaceRoot: executionWorkspaceRoot(&missionRun),
		UpdatedAt:              strings.TrimSpace(missionRun.UpdatedAt),
	}, strings.TrimSpace(missionRun.RepoID), true, nil
}

func (i Index) readMissionRunRow(workspaceID, missionRunID string) (missionRunRow, bool, error) {
	ref, repoID, found, err := i.readMissionRunRef(workspaceID, missionRunID)
	if err != nil || !found {
		return missionRunRow{}, found, err
	}
	return missionRunRow{Ref: ref, RepoID: repoID}, true, nil
}

func (i Index) scopedWorkspaceIDs(workspaceID string) ([]string, error) {
	if strings.TrimSpace(workspaceID) != "" {
		return []string{workspaceID}, nil
	}
	return i.workspaceIDs()
}

func (i Index) readDir(path string) ([]os.DirEntry, error) {
	if i.Layout.Deps.ReadDir != nil {
		return i.Layout.Deps.ReadDir(path)
	}
	return os.ReadDir(path)
}

func (i Index) fileExists(path string) bool {
	if i.Layout.Deps.FileExists != nil {
		return i.Layout.Deps.FileExists(path)
	}
	_, err := os.Stat(path)
	return err == nil
}

func (i Index) workspacesRoot() string {
	return i.Layout.WorkspaceDir("")
}

func executionWorkspaceRoot(missionRun *schema.MissionRun) string {
	if missionRun == nil {
		return ""
	}
	return firstNonEmpty(strings.TrimSpace(missionRun.ExecutionWorkspaceRoot), strings.TrimSpace(missionRun.WorkspaceRoot))
}

func sortRunRows(rows []runRow) {
	sort.Slice(rows, func(left, right int) bool {
		if rows[left].Run.UpdatedAt != rows[right].Run.UpdatedAt {
			return rows[left].Run.UpdatedAt > rows[right].Run.UpdatedAt
		}
		return rows[left].Run.RunID > rows[right].Run.RunID
	})
}

func sortMissionRunRows(rows []missionRunRow) {
	sort.Slice(rows, func(left, right int) bool {
		if rows[left].Ref.UpdatedAt != rows[right].Ref.UpdatedAt {
			return rows[left].Ref.UpdatedAt > rows[right].Ref.UpdatedAt
		}
		return rows[left].Ref.MissionRunID > rows[right].Ref.MissionRunID
	})
}

func optionalInt(value int) *int {
	if value == 0 {
		return nil
	}
	copy := value
	return &copy
}

func isActiveRunState(runtimeState string) bool {
	switch runtimeState {
	case schema.RuntimeStarting, schema.RuntimeRunning, schema.RuntimeStalled:
		return true
	default:
		return false
	}
}

func isTerminalRunState(runtimeState string) bool {
	switch runtimeState {
	case schema.RuntimeCompleted, schema.RuntimeFailed, schema.RuntimeInterrupted:
		return true
	default:
		return false
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
