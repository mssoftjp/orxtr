package orxtr

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	missionrun "github.com/mssoftjp/orxtr/internal/missionrun"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestMissionGitPathsByRelevanceUsesSharedPolicy(t *testing.T) {
	workspaceRoot := t.TempDir()
	missionPath := workspaceRoot + "/mission.toml"
	entries := []missionGitStatusEntry{
		{Paths: []string{"main.go"}},
		{Paths: []string{".orxtr/artifacts/plan.md"}},
		{Paths: []string{".orxtr/runtime/missions/mr_1/artifacts/plan.md"}},
		{Paths: []string{".orxtr/local.toml"}},
		{Paths: []string{".orxtr/provider-results/run_1.json"}},
		{Paths: []string{"mission.toml"}},
	}

	included, excluded := missionGitPathsByRelevance(workspaceRoot, missionPath, entries)
	if !reflect.DeepEqual(included, []string{"main.go"}) {
		t.Fatalf("included = %#v, want only user paths", included)
	}
	wantExcluded := []string{
		".orxtr/artifacts/plan.md",
		".orxtr/local.toml",
		".orxtr/provider-results/run_1.json",
		".orxtr/runtime/missions/mr_1/artifacts/plan.md",
		"mission.toml",
	}
	if !reflect.DeepEqual(excluded, wantExcluded) {
		t.Fatalf("excluded = %#v, want %#v", excluded, wantExcluded)
	}
}

func TestSweepMissionRepoWorktreesCleansOrphanTrialWorktrees(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	cfg := DefaultConfig()
	trialRoot := isolatedTrialMergeRoot(store, workspace.RepoID, "mr_trial", 1)
	if err := os.MkdirAll(filepath.Dir(trialRoot), 0o700); err != nil {
		t.Fatalf("MkdirAll(trial parent): %v", err)
	}
	if err := missionGitRun(context.Background(), sourceRoot, "worktree", "add", "--detach", "-q", trialRoot, "main"); err != nil {
		t.Fatalf("git worktree add: %v", err)
	}

	inventory, err := sweepMissionRepoWorktrees(context.Background(), store, workspace, sourceRoot, cfg)
	if err != nil {
		t.Fatalf("sweepMissionRepoWorktrees(): %v", err)
	}
	if inventory.ExecutionWorktreeCount != 0 {
		t.Fatalf("ExecutionWorktreeCount = %d, want 0", inventory.ExecutionWorktreeCount)
	}
	if _, err := os.Stat(trialRoot); !os.IsNotExist(err) {
		t.Fatalf("trial worktree should be removed, err=%v", err)
	}
	post, err := missionrun.BuildRepoWorktreeInventory(store.Root(), workspace.RepoID, nil, missionrun.DefaultWorktreeLifecyclePolicy(timeNow(), cfg.RetentionDays))
	if err != nil {
		t.Fatalf("BuildRepoWorktreeInventory(): %v", err)
	}
	if len(post.TrialWorktrees) != 0 {
		t.Fatalf("post-clean trial worktrees = %+v", post.TrialWorktrees)
	}
}

func TestIsolatedManagedPathsUseWorkspaceSegmentFallback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	if got := isolatedMissionExecutionRoot(store, "", "mr_test"); got != filepath.Join(store.Root(), "worktrees", "workspace", "mr_test") {
		t.Fatalf("isolatedMissionExecutionRoot() = %q", got)
	}
	if got := isolatedTrialMergeRoot(store, "", "mr_test", 2); got != filepath.Join(store.Root(), "trial-worktrees", "workspace", "mr_test-002") {
		t.Fatalf("isolatedTrialMergeRoot() = %q", got)
	}
	lockPath := promotionLockPath(store, "", "main")
	if filepath.Dir(filepath.Dir(lockPath)) != filepath.Join(store.Root(), "locks", "promotion", "workspace") {
		t.Fatalf("promotionLockPath() = %q", lockPath)
	}
}

func TestRemoveMissionTrialWorktreeUsesWorkspaceSegmentFallback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	trialRoot := filepath.Join(store.Root(), "trial-worktrees", "workspace", "mr_trial-001")
	if err := os.MkdirAll(filepath.Dir(trialRoot), 0o700); err != nil {
		t.Fatalf("MkdirAll(trial parent): %v", err)
	}
	if err := missionGitRun(context.Background(), sourceRoot, "worktree", "add", "--detach", "-q", trialRoot, "main"); err != nil {
		t.Fatalf("git worktree add: %v", err)
	}
	if err := missionrun.WriteTrialWorktreeLease(trialRoot, missionrun.TrialWorktreeLease{
		MissionRunID: "mr_trial",
		Seq:          1,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(): %v", err)
	}

	removed, err := removeMissionTrialWorktree(context.Background(), trialRoot, sourceRoot, store.Root(), "")
	if err != nil {
		t.Fatalf("removeMissionTrialWorktree(): %v", err)
	}
	if !removed {
		t.Fatal("removeMissionTrialWorktree() reported no removal")
	}
	if _, err := os.Stat(trialRoot); !os.IsNotExist(err) {
		t.Fatalf("trial root should be removed, err=%v", err)
	}
}

func TestResolveMissionStartExecutionPlanProjectsNodeModulesIntoExecutionWorktree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, ".gitignore"), []byte("node_modules/\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(.gitignore): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "package.json"), []byte("{\"name\":\"fixture\"}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(package.json): %v", err)
	}
	runGit(t, sourceRoot, "add", ".gitignore", "package.json")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")
	if err := os.MkdirAll(filepath.Join(sourceRoot, "node_modules", ".bin"), 0o700); err != nil {
		t.Fatalf("MkdirAll(node_modules/.bin): %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "node_modules", ".bin", "vite"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("WriteFile(node_modules/.bin/vite): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	plan, err := resolveMissionStartExecutionPlan(context.Background(), store, workspace, schema.IsolationWorktree, "main", schema.PromotionStrategyMerge, filepath.Join(sourceRoot, "feature.toml"))
	if err != nil {
		t.Fatalf("resolveMissionStartExecutionPlan(): %v", err)
	}
	defer cleanupAbandonedMissionExecutionPlan(context.Background(), plan)

	linkPath := filepath.Join(plan.Workspace.WorkspaceRoot, "node_modules")
	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatalf("Lstat(node_modules): %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("node_modules mode = %v, want symlink", info.Mode())
	}
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("Readlink(node_modules): %v", err)
	}
	gotTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("EvalSymlinks(projected target): %v", err)
	}
	wantTarget, err := filepath.EvalSymlinks(filepath.Join(sourceRoot, "node_modules"))
	if err != nil {
		t.Fatalf("EvalSymlinks(source node_modules): %v", err)
	}
	if gotTarget != wantTarget {
		t.Fatalf("projected node_modules target = %q, want %q", gotTarget, wantTarget)
	}
	if _, err := os.ReadFile(filepath.Join(linkPath, ".bin", "vite")); err != nil {
		t.Fatalf("ReadFile(projected vite): %v", err)
	}
}

func TestProjectIsolatedDependencyPathsProjectsNodeModulesIntoTrialWorktree(t *testing.T) {
	executionRoot := filepath.Join(t.TempDir(), "execution")
	trialRoot := filepath.Join(t.TempDir(), "trial")
	if err := os.MkdirAll(filepath.Join(executionRoot, "node_modules", ".bin"), 0o700); err != nil {
		t.Fatalf("MkdirAll(execution node_modules): %v", err)
	}
	if err := os.MkdirAll(trialRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(trialRoot): %v", err)
	}
	if err := os.WriteFile(filepath.Join(executionRoot, "node_modules", ".bin", "tsc"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("WriteFile(tsc): %v", err)
	}

	if err := projectIsolatedDependencyPaths(executionRoot, trialRoot); err != nil {
		t.Fatalf("projectIsolatedDependencyPaths(): %v", err)
	}

	linkPath := filepath.Join(trialRoot, "node_modules")
	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatalf("Lstat(projected node_modules): %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("projected node_modules mode = %v, want symlink", info.Mode())
	}
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("Readlink(projected node_modules): %v", err)
	}
	gotTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("EvalSymlinks(projected target): %v", err)
	}
	wantTarget, err := filepath.EvalSymlinks(filepath.Join(executionRoot, "node_modules"))
	if err != nil {
		t.Fatalf("EvalSymlinks(execution node_modules): %v", err)
	}
	if gotTarget != wantTarget {
		t.Fatalf("projected node_modules target = %q, want %q", gotTarget, wantTarget)
	}
	if _, err := os.ReadFile(filepath.Join(linkPath, ".bin", "tsc")); err != nil {
		t.Fatalf("ReadFile(projected tsc): %v", err)
	}
}

func TestSweepMissionRepoWorktreesKeepsActiveLeasedTrialWorktrees(t *testing.T) {
	sourceRoot := t.TempDir()
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README.md): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	store, err := storepkg.Open(t.TempDir(), storepkg.DefaultDependencies())
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	cfg := DefaultConfig()
	trialRoot := isolatedTrialMergeRoot(store, workspace.RepoID, "mr_trial", 1)
	if err := missionrun.WriteTrialWorktreeLease(trialRoot, missionrun.TrialWorktreeLease{
		MissionRunID: "mr_trial",
		Seq:          1,
		CreatedAt:    schema.NowRFC3339(timeNow()),
	}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(): %v", err)
	}
	if err := missionGitRun(context.Background(), sourceRoot, "worktree", "add", "--detach", "-q", trialRoot, "main"); err != nil {
		t.Fatalf("git worktree add: %v", err)
	}

	inventory, err := sweepMissionRepoWorktrees(context.Background(), store, workspace, sourceRoot, cfg)
	if err != nil {
		t.Fatalf("sweepMissionRepoWorktrees(): %v", err)
	}
	if len(inventory.TrialWorktrees) != 1 || inventory.TrialWorktrees[0].State != missionrun.WorktreeStateActive {
		t.Fatalf("inventory.TrialWorktrees = %+v", inventory.TrialWorktrees)
	}
	if _, err := os.Stat(trialRoot); err != nil {
		t.Fatalf("active trial worktree should remain present: %v", err)
	}
	if _, err := os.Stat(missionrun.TrialWorktreeLeasePath(trialRoot)); err != nil {
		t.Fatalf("trial lease should remain present: %v", err)
	}
}
