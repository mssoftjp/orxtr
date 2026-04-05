package missionrun

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestListMissionRunsForRepoIncludesLegacyBackfill(t *testing.T) {
	ctx := context.Background()
	store := openRepoViewTestStore(t)

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	execRoot := filepath.Join(t.TempDir(), "exec")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	if err := os.MkdirAll(execRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(execRoot): %v", err)
	}

	now := schema.NowRFC3339(time.Date(2026, 3, 23, 3, 0, 0, 0, time.UTC))
	current := &schema.MissionRun{
		MissionRunID:           "mr_current",
		WorkspaceID:            "ws_exec",
		WorkspaceRoot:          execRoot,
		RepoID:                 "repo_123",
		SourceWorkspaceRoot:    sourceRoot,
		ExecutionWorkspaceRoot: execRoot,
		IsolationMode:          schema.IsolationWorktree,
		MissionPath:            filepath.Join(execRoot, "mission.toml"),
		MissionHash:            "hash_current",
		Status:                 schema.MissionRunCompleted,
		UpdatedAt:              now,
		CreatedAt:              now,
	}
	legacy := &schema.MissionRun{
		MissionRunID:           "mr_legacy",
		WorkspaceID:            "ws_legacy",
		WorkspaceRoot:          execRoot,
		SourceWorkspaceRoot:    sourceRoot,
		ExecutionWorkspaceRoot: execRoot,
		IsolationMode:          schema.IsolationWorktree,
		MissionPath:            filepath.Join(execRoot, "legacy.toml"),
		MissionHash:            "hash_legacy",
		Status:                 schema.MissionRunCompleted,
		UpdatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 4, 0, 0, 0, time.UTC)),
		CreatedAt:              now,
	}
	other := &schema.MissionRun{
		MissionRunID:  "mr_other",
		WorkspaceID:   "ws_other",
		WorkspaceRoot: filepath.Join(t.TempDir(), "other"),
		RepoID:        "repo_other",
		MissionPath:   filepath.Join(t.TempDir(), "other", "mission.toml"),
		MissionHash:   "hash_other",
		Status:        schema.MissionRunCompleted,
		UpdatedAt:     schema.NowRFC3339(time.Date(2026, 3, 23, 5, 0, 0, 0, time.UTC)),
		CreatedAt:     now,
	}
	for _, run := range []*schema.MissionRun{current, legacy, other} {
		if err := store.UpsertMissionRun(ctx, run); err != nil {
			t.Fatalf("UpsertMissionRun(%s): %v", run.MissionRunID, err)
		}
	}

	lookup := schema.WorkspaceInfo{
		WorkspaceID:   current.WorkspaceID,
		WorkspaceRoot: execRoot,
		RepoID:        "repo_123",
	}
	resolveRepo := func(root string) (string, error) {
		switch filepath.Clean(root) {
		case filepath.Clean(sourceRoot), filepath.Clean(execRoot):
			return "repo_123", nil
		default:
			return "", nil
		}
	}

	runs, err := ListMissionRunsForRepo(ctx, store, lookup, 0, resolveRepo)
	if err != nil {
		t.Fatalf("ListMissionRunsForRepo(): %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("len(runs) = %d, want 2", len(runs))
	}
	if runs[0].MissionRunID != legacy.MissionRunID || runs[1].MissionRunID != current.MissionRunID {
		t.Fatalf("runs order = [%s %s]", runs[0].MissionRunID, runs[1].MissionRunID)
	}
	loaded, err := store.GetMissionRun(ctx, legacy.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(legacy): %v", err)
	}
	if loaded.RepoID != "repo_123" {
		t.Fatalf("legacy repo_id = %q, want repo_123", loaded.RepoID)
	}
}

func TestListMissionRunsForRepoBackfillKeepsNewerMissionRunFields(t *testing.T) {
	ctx := context.Background()
	store := openRepoViewTestStore(t)

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	execRoot := filepath.Join(t.TempDir(), "exec")
	for _, root := range []string{sourceRoot, execRoot} {
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatalf("MkdirAll(%q): %v", root, err)
		}
	}

	legacy := &schema.MissionRun{
		MissionRunID:           "mr_legacy",
		WorkspaceID:            "ws_legacy",
		WorkspaceRoot:          execRoot,
		SourceWorkspaceRoot:    sourceRoot,
		ExecutionWorkspaceRoot: execRoot,
		IsolationMode:          schema.IsolationWorktree,
		MissionPath:            filepath.Join(execRoot, "legacy.toml"),
		MissionHash:            "hash_legacy",
		Status:                 schema.MissionRunCompleted,
		UpdatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 4, 0, 0, 0, time.UTC)),
		CreatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 3, 0, 0, 0, time.UTC)),
	}
	if err := store.UpsertMissionRun(ctx, legacy); err != nil {
		t.Fatalf("UpsertMissionRun(legacy): %v", err)
	}
	updated := *legacy
	updated.Status = schema.MissionRunRunning
	updated.PromotionStatus = schema.PromotionReady
	updated.UpdatedAt = schema.NowRFC3339(time.Date(2026, 3, 23, 5, 0, 0, 0, time.UTC))
	updated.SupervisorPID = 4242
	if err := store.UpsertMissionRun(ctx, &updated); err != nil {
		t.Fatalf("UpsertMissionRun(updated): %v", err)
	}

	runs, err := ListMissionRunsForRepo(ctx, store, schema.WorkspaceInfo{
		WorkspaceID:   updated.WorkspaceID,
		WorkspaceRoot: execRoot,
		RepoID:        "repo_123",
	}, 0, func(root string) (string, error) {
		switch filepath.Clean(root) {
		case filepath.Clean(sourceRoot), filepath.Clean(execRoot):
			return "repo_123", nil
		default:
			return "", nil
		}
	})
	if err != nil {
		t.Fatalf("ListMissionRunsForRepo(): %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("len(runs) = %d, want 1", len(runs))
	}
	if runs[0].Status != schema.MissionRunRunning || runs[0].SupervisorPID != 4242 {
		t.Fatalf("runs[0] = %+v", runs[0])
	}
	loaded, err := store.GetMissionRun(ctx, legacy.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(legacy): %v", err)
	}
	if loaded.RepoID != "repo_123" || loaded.Status != schema.MissionRunRunning || loaded.SupervisorPID != 4242 {
		t.Fatalf("loaded legacy = %+v", loaded)
	}
}

func TestBuildRepoViewGroupsTargetBranchesAndWorktrees(t *testing.T) {
	ctx := context.Background()
	store := openRepoViewTestStore(t)

	root := t.TempDir()
	execReady := filepath.Join(root, "exec-ready")
	execBlocked := filepath.Join(root, "exec-blocked")
	if err := os.MkdirAll(execReady, 0o700); err != nil {
		t.Fatalf("MkdirAll(execReady): %v", err)
	}
	if err := os.MkdirAll(execBlocked, 0o700); err != nil {
		t.Fatalf("MkdirAll(execBlocked): %v", err)
	}

	ready := &schema.MissionRun{
		MissionRunID:           "mr_ready",
		WorkspaceID:            "ws_ready",
		WorkspaceRoot:          execReady,
		RepoID:                 "repo_abc",
		ExecutionWorkspaceRoot: execReady,
		SourceWorkspaceRoot:    filepath.Join(root, "source"),
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "main",
		CandidateBranch:        "github.com/mssoftjp/orxtr/abc/mr_ready",
		PromotionStatus:        schema.PromotionReady,
		MissionPath:            filepath.Join(execReady, "mission.toml"),
		MissionHash:            "hash_ready",
		Status:                 schema.MissionRunCompleted,
		CreatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 2, 0, 0, 0, time.UTC)),
		UpdatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 2, 30, 0, 0, time.UTC)),
	}
	blocked := &schema.MissionRun{
		MissionRunID:           "mr_blocked",
		WorkspaceID:            "ws_blocked",
		WorkspaceRoot:          execBlocked,
		RepoID:                 "repo_abc",
		ExecutionWorkspaceRoot: execBlocked,
		SourceWorkspaceRoot:    filepath.Join(root, "source"),
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "release",
		CandidateBranch:        "github.com/mssoftjp/orxtr/abc/mr_blocked",
		PromotionStatus:        schema.PromotionBlocked,
		PromotionBlockedReason: "merge conflict",
		MissionPath:            filepath.Join(execBlocked, "mission.toml"),
		MissionHash:            "hash_blocked",
		Status:                 schema.MissionRunCompleted,
		CreatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 1, 0, 0, 0, time.UTC)),
		UpdatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 3, 30, 0, 0, time.UTC)),
	}
	for _, run := range []*schema.MissionRun{ready, blocked} {
		if err := store.UpsertMissionRun(ctx, run); err != nil {
			t.Fatalf("UpsertMissionRun(%s): %v", run.MissionRunID, err)
		}
	}
	if err := missionpkg.AppendPromotionAttempt(
		rundir.PromotionJSONLPath(store.MissionRunDir(ready.WorkspaceID, ready.MissionRunID)),
		schema.PromotionAttempt{
			Seq:                1,
			TS:                 ready.UpdatedAt,
			MissionRunID:       ready.MissionRunID,
			TargetBranch:       ready.TargetBranch,
			CandidateBranch:    ready.CandidateBranch,
			TargetHead:         "abc123",
			Strategy:           schema.PromotionStrategyMerge,
			MergeSucceeded:     true,
			VerificationPassed: true,
			FinalCommit:        "deadbeefcafebabe",
		},
	); err != nil {
		t.Fatalf("AppendPromotionAttempt(ready): %v", err)
	}
	if err := missionpkg.AppendPromotionAttempt(
		rundir.PromotionJSONLPath(store.MissionRunDir(blocked.WorkspaceID, blocked.MissionRunID)),
		schema.PromotionAttempt{
			Seq:             2,
			TS:              blocked.UpdatedAt,
			MissionRunID:    blocked.MissionRunID,
			TargetBranch:    blocked.TargetBranch,
			CandidateBranch: blocked.CandidateBranch,
			TargetHead:      "beadfeed",
			Strategy:        schema.PromotionStrategyMerge,
			BlockingReason:  "target moved",
		},
	); err != nil {
		t.Fatalf("AppendPromotionAttempt(blocked): %v", err)
	}
	trialRoot := filepath.Join(store.Root(), "trial-worktrees", "abc", "mr_blocked-002")
	if err := os.MkdirAll(trialRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(trialRoot): %v", err)
	}
	if err := WriteTrialWorktreeLease(trialRoot, TrialWorktreeLease{
		MissionRunID: blocked.MissionRunID,
		Seq:          2,
		CreatedAt:    schema.NowRFC3339(time.Date(2026, 3, 23, 5, 30, 0, 0, time.UTC)),
	}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(trialRoot): %v", err)
	}

	view, err := BuildRepoViewWithPolicy(store, []*schema.MissionRun{ready, blocked}, DefaultWorktreeLifecyclePolicy(time.Date(2026, 3, 23, 6, 0, 0, 0, time.UTC), 30))
	if err != nil {
		t.Fatalf("BuildRepoView(): %v", err)
	}
	if view.RepoID != "repo_abc" {
		t.Fatalf("view.RepoID = %q", view.RepoID)
	}
	if len(view.TargetBranches) != 2 {
		t.Fatalf("len(view.TargetBranches) = %d, want 2", len(view.TargetBranches))
	}
	if view.TargetBranches[0].TargetBranch != "main" || view.TargetBranches[1].TargetBranch != "release" {
		t.Fatalf("target branches = %+v", view.TargetBranches)
	}
	if view.Runs[0].MissionRunID != blocked.MissionRunID || view.Runs[1].MissionRunID != ready.MissionRunID {
		t.Fatalf("view.Runs order = %+v", view.Runs)
	}
	if view.Runs[0].ExecutionWorktreeState != WorktreeStateRetained {
		t.Fatalf("blocked worktree state = %q", view.Runs[0].ExecutionWorktreeState)
	}
	if len(view.Runs[0].ManagedWorktrees) != 2 || view.Runs[0].ManagedWorktrees[1].Kind != "trial" || view.Runs[0].ManagedWorktrees[1].State != WorktreeStateActive {
		t.Fatalf("blocked managed worktrees = %+v", view.Runs[0].ManagedWorktrees)
	}
	if view.Runs[0].LatestPromotionAttempt == nil || view.Runs[0].LatestPromotionAttempt.BlockingReason != "target moved" {
		t.Fatalf("blocked latest attempt = %+v", view.Runs[0].LatestPromotionAttempt)
	}
	if view.Runs[1].ExecutionWorktreeState != WorktreeStateRetained {
		t.Fatalf("ready worktree state = %q", view.Runs[1].ExecutionWorktreeState)
	}
	if view.Runs[1].LatestPromotionAttempt == nil || view.Runs[1].LatestPromotionAttempt.FinalCommit != "deadbeefcafebabe" {
		t.Fatalf("ready latest attempt = %+v", view.Runs[1].LatestPromotionAttempt)
	}
}

func openRepoViewTestStore(t *testing.T) *storepkg.Store {
	t.Helper()
	root := t.TempDir()
	store, err := storepkg.Open(root, storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}
