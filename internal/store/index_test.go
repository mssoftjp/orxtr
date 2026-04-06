package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestIndexRunQueries(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}

	for _, run := range []*schema.RunRecord{
		{
			RunID:         "run-old",
			WorkspaceID:   "ws-index",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeCompleted,
			TaskState:     schema.TaskDone,
			CreatedAt:     "2026-04-01T00:00:00Z",
			UpdatedAt:     "2026-04-01T00:00:01Z",
			EndedAt:       "2026-04-01T00:00:01Z",
			PromptHash:    "hash-old",
		},
		{
			RunID:         "run-active",
			WorkspaceID:   "ws-index",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeRunning,
			TaskState:     schema.TaskInProgress,
			CreatedAt:     "2026-04-01T00:00:00Z",
			UpdatedAt:     "2026-04-01T00:00:02Z",
			PromptHash:    "hash-active",
		},
		{
			RunID:         "run-new",
			WorkspaceID:   "ws-index",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      schema.ProviderCodex,
			Mode:          schema.ModeInspect,
			RuleSet:       "base",
			RuntimeState:  schema.RuntimeFailed,
			TaskState:     schema.TaskRetryable,
			CreatedAt:     "2026-04-01T00:00:00Z",
			UpdatedAt:     "2026-04-01T00:00:03Z",
			EndedAt:       "2026-04-01T00:00:03Z",
			PromptHash:    "hash-new",
		},
	} {
		if err := s.UpsertRunUnlocked(ctx, run); err != nil {
			t.Fatalf("UpsertRunUnlocked(%s): %v", run.RunID, err)
		}
	}

	index := s.index()
	workspaceID, err := index.RunWorkspaceID(ctx, "run-new")
	if err != nil {
		t.Fatalf("RunWorkspaceID(): %v", err)
	}
	if workspaceID != "ws-index" {
		t.Fatalf("RunWorkspaceID() = %q", workspaceID)
	}
	if _, err := index.RunWorkspaceID(ctx, "missing"); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("RunWorkspaceID(missing) code = %q", errs.Code(err))
	}

	latestAll, err := index.LatestRunID(ctx, "ws-index", false, false)
	if err != nil || latestAll != "run-new" {
		t.Fatalf("LatestRunID(all) = %q, %v", latestAll, err)
	}
	latestTerminal, err := index.LatestRunID(ctx, "ws-index", true, false)
	if err != nil || latestTerminal != "run-new" {
		t.Fatalf("LatestRunID(terminal) = %q, %v", latestTerminal, err)
	}
	latestActive, err := index.LatestRunID(ctx, "ws-index", false, true)
	if err != nil || latestActive != "run-active" {
		t.Fatalf("LatestRunID(active) = %q, %v", latestActive, err)
	}

	refs, err := index.ListRunRefs(ctx, "ws-index", 10, false)
	if err != nil {
		t.Fatalf("ListRunRefs(workspace): %v", err)
	}
	if len(refs) != 3 || refs[0].RunID != "run-new" || refs[2].RunID != "run-old" {
		t.Fatalf("ListRunRefs(workspace) = %+v", refs)
	}

	activeRefs, err := index.ListRunRefs(ctx, "ws-index", 10, true)
	if err != nil {
		t.Fatalf("ListRunRefs(active): %v", err)
	}
	if len(activeRefs) != 1 || activeRefs[0].RunID != "run-active" {
		t.Fatalf("ListRunRefs(active) = %+v", activeRefs)
	}
}

func TestIndexMissionRunQueries(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}

	for _, missionRun := range []*schema.MissionRun{
		{
			MissionRunID:           "mr-old",
			WorkspaceID:            "ws-mission",
			WorkspaceRoot:          workspaceRoot,
			ExecutionWorkspaceRoot: filepath.Join(workspaceRoot, "exec-old"),
			RepoID:                 "repo-shared",
			MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
			MissionHash:            "hash-old",
			Status:                 schema.MissionRunRunning,
			CreatedAt:              "2026-04-01T00:00:00Z",
			UpdatedAt:              "2026-04-01T00:00:01Z",
		},
		{
			MissionRunID:           "mr-new",
			WorkspaceID:            "ws-mission",
			WorkspaceRoot:          workspaceRoot,
			ExecutionWorkspaceRoot: filepath.Join(workspaceRoot, "exec-new"),
			RepoID:                 "repo-shared",
			MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
			MissionHash:            "hash-new",
			Status:                 schema.MissionRunCompleted,
			CreatedAt:              "2026-04-01T00:00:00Z",
			UpdatedAt:              "2026-04-01T00:00:02Z",
			CompletedAt:            "2026-04-01T00:00:02Z",
		},
	} {
		if err := s.UpsertMissionRun(ctx, missionRun); err != nil {
			t.Fatalf("UpsertMissionRun(%s): %v", missionRun.MissionRunID, err)
		}
	}

	index := s.index()
	workspaceID, err := index.MissionRunWorkspaceID(ctx, "mr-new")
	if err != nil {
		t.Fatalf("MissionRunWorkspaceID(): %v", err)
	}
	if workspaceID != "ws-mission" {
		t.Fatalf("MissionRunWorkspaceID() = %q", workspaceID)
	}

	locator, err := index.MissionRunLocator(ctx, "mr-new")
	if err != nil {
		t.Fatalf("MissionRunLocator(): %v", err)
	}
	if locator.ExecutionWorkspaceRoot != filepath.Join(workspaceRoot, "exec-new") {
		t.Fatalf("MissionRunLocator() = %+v", locator)
	}

	refs, err := index.ListMissionRunRefs(ctx, "ws-mission", 10)
	if err != nil {
		t.Fatalf("ListMissionRunRefs(): %v", err)
	}
	if len(refs) != 2 || refs[0].MissionRunID != "mr-new" {
		t.Fatalf("ListMissionRunRefs() = %+v", refs)
	}
	if refs[0].ExecutionWorkspaceRoot != filepath.Join(workspaceRoot, "exec-new") || refs[0].UpdatedAt != "2026-04-01T00:00:02Z" {
		t.Fatalf("ListMissionRunRefs()[0] = %+v", refs[0])
	}

	repoRefs, err := index.ListMissionRunRefsByRepoID(ctx, "repo-shared", 10)
	if err != nil {
		t.Fatalf("ListMissionRunRefsByRepoID(): %v", err)
	}
	if len(repoRefs) != 2 || repoRefs[0].MissionRunID != "mr-new" {
		t.Fatalf("ListMissionRunRefsByRepoID() = %+v", repoRefs)
	}
	if repoRefs[0].ExecutionWorkspaceRoot != filepath.Join(workspaceRoot, "exec-new") || repoRefs[0].UpdatedAt != "2026-04-01T00:00:02Z" {
		t.Fatalf("ListMissionRunRefsByRepoID()[0] = %+v", repoRefs[0])
	}
}

func TestIndexGCRowsRunRefsAndWorkspaceMetadata(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	run := &schema.RunRecord{
		RunID:         "run-gc",
		WorkspaceID:   "ws-gc",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskInProgress,
		SupervisorPID: 123,
		ProviderPID:   456,
		CreatedAt:     "2026-04-01T00:00:00Z",
		UpdatedAt:     "2026-04-01T00:00:01Z",
		PromptHash:    "hash-gc",
	}
	if err := s.UpsertRunUnlocked(ctx, run); err != nil {
		t.Fatalf("UpsertRunUnlocked(): %v", err)
	}

	rows, err := s.index().GCRows(ctx)
	if err != nil {
		t.Fatalf("GCRows(): %v", err)
	}
	if len(rows) != 1 || rows[0].RunID != run.RunID {
		t.Fatalf("GCRows() = %+v", rows)
	}
	if rows[0].SupervisorPID == nil || *rows[0].SupervisorPID != 123 {
		t.Fatalf("GCRows() supervisor pid = %+v", rows[0].SupervisorPID)
	}

	refs, err := s.index().RunRefs(ctx)
	if err != nil {
		t.Fatalf("RunRefs(): %v", err)
	}
	if len(refs) != 1 || refs[0].RunID != run.RunID {
		t.Fatalf("RunRefs() = %+v", refs)
	}

	var workspaceMeta workspaceRecord
	if err := s.layout().ReadWorkspaceJSON(run.WorkspaceID, &workspaceMeta); err != nil {
		t.Fatalf("ReadWorkspaceJSON(): %v", err)
	}
	if workspaceMeta.WorkspaceRoot != workspaceRoot {
		t.Fatalf("workspace meta = %+v", workspaceMeta)
	}

	currentPID := os.Getpid()
	if !PIDAliveNullable(&currentPID, func(pid int) bool { return pid == currentPID }) {
		t.Fatal("PIDAliveNullable(valid) = false")
	}
	if PIDAliveNullable(nil, func(int) bool { return true }) {
		t.Fatal("PIDAliveNullable(nil) = true")
	}
}

func TestIndexMissionRunIndexWritesLocatorMetadata(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr-index-only",
		WorkspaceID:            "ws-index-only",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: filepath.Join(workspaceRoot, "exec"),
		RepoID:                 "repo-index-only",
		MissionPath:            filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:            "hash-index-only",
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-04-01T00:00:00Z",
		UpdatedAt:              "2026-04-01T00:00:05Z",
	}
	if err := s.UpsertMissionRunIndex(ctx, missionRun); err != nil {
		t.Fatalf("UpsertMissionRunIndex(): %v", err)
	}

	var meta missionRunMeta
	if err := s.layout().ReadMissionRunMeta(missionRun.WorkspaceID, missionRun.MissionRunID, &meta); err != nil {
		t.Fatalf("ReadMissionRunMeta(): %v", err)
	}
	if meta.ExecutionWorkspaceRoot != missionRun.ExecutionWorkspaceRoot || meta.UpdatedAt != missionRun.UpdatedAt {
		t.Fatalf("mission run meta = %+v", meta)
	}

	refs, err := s.index().ListMissionRunRefs(ctx, missionRun.WorkspaceID, 10)
	if err != nil {
		t.Fatalf("ListMissionRunRefs(): %v", err)
	}
	if len(refs) != 1 || refs[0].MissionRunID != missionRun.MissionRunID {
		t.Fatalf("ListMissionRunRefs() = %+v", refs)
	}
	if refs[0].ExecutionWorkspaceRoot != missionRun.ExecutionWorkspaceRoot || refs[0].UpdatedAt != missionRun.UpdatedAt {
		t.Fatalf("ListMissionRunRefs()[0] = %+v", refs[0])
	}
}

func TestIndexFilesystemFailures(t *testing.T) {
	sentinel := errors.New("boom")
	layout := Layout{
		StateRoot: t.TempDir(),
		Deps: Dependencies{
			ReadDir:         func(string) ([]os.DirEntry, error) { return nil, sentinel },
			FileExists:      func(string) bool { return false },
			ReadJSON:        func(string, any) error { return sentinel },
			WriteJSONAtomic: func(string, any, os.FileMode) error { return sentinel },
			EnsureDir:       func(string, os.FileMode) error { return nil },
		},
	}
	index := Index{Layout: layout}

	if _, err := index.RunWorkspaceID(context.Background(), "run-fail"); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("RunWorkspaceID(read dir fail) code = %q", errs.Code(err))
	}
	if err := index.EnsureWorkspace(context.Background(), schema.WorkspaceInfo{
		WorkspaceID:   "ws-fail",
		WorkspaceRoot: "/tmp/ws-fail",
	}, "2026-04-01T00:00:00Z"); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("EnsureWorkspace(write fail) code = %q", errs.Code(err))
	}
}
