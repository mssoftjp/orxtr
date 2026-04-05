package missionrun

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestDeriveExecutionWorktreeState(t *testing.T) {
	policy := WorktreeLifecyclePolicy{
		Now:       time.Date(2026, 3, 23, 12, 0, 0, 0, time.UTC),
		Retention: 24 * time.Hour,
	}
	testCases := []struct {
		name       string
		missionRun *schema.MissionRun
		present    bool
		want       string
	}{
		{
			name: "running present is active",
			missionRun: &schema.MissionRun{
				Status: schema.MissionRunRunning,
			},
			present: true,
			want:    WorktreeStateActive,
		},
		{
			name: "paused missing is missing",
			missionRun: &schema.MissionRun{
				Status: schema.MissionRunPausedApproval,
			},
			present: false,
			want:    WorktreeStateMissing,
		},
		{
			name: "completed ready present is retained",
			missionRun: &schema.MissionRun{
				Status:          schema.MissionRunCompleted,
				PromotionStatus: schema.PromotionReady,
				UpdatedAt:       schema.NowRFC3339(policy.Now.Add(-2 * time.Hour)),
			},
			present: true,
			want:    WorktreeStateRetained,
		},
		{
			name: "promoted after retention is cleanup eligible",
			missionRun: &schema.MissionRun{
				Status:          schema.MissionRunCompleted,
				PromotionStatus: schema.PromotionPromoted,
				PromotedAt:      schema.NowRFC3339(policy.Now.Add(-48 * time.Hour)),
				UpdatedAt:       schema.NowRFC3339(policy.Now.Add(-48 * time.Hour)),
			},
			present: true,
			want:    WorktreeStateCleanupEligible,
		},
		{
			name: "promoted before retention stays retained",
			missionRun: &schema.MissionRun{
				Status:          schema.MissionRunCompleted,
				PromotionStatus: schema.PromotionPromoted,
				PromotedAt:      schema.NowRFC3339(policy.Now.Add(-12 * time.Hour)),
				UpdatedAt:       schema.NowRFC3339(policy.Now.Add(-12 * time.Hour)),
			},
			present: true,
			want:    WorktreeStateRetained,
		},
		{
			name: "discarded and already cleaned becomes missing",
			missionRun: &schema.MissionRun{
				Status:          schema.MissionRunCompleted,
				PromotionStatus: schema.PromotionDiscarded,
				CompletedAt:     schema.NowRFC3339(policy.Now.Add(-72 * time.Hour)),
				UpdatedAt:       schema.NowRFC3339(policy.Now.Add(-72 * time.Hour)),
			},
			present: false,
			want:    WorktreeStateMissing,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveExecutionWorktreeState(tc.missionRun, tc.present, policy); got != tc.want {
				t.Fatalf("DeriveExecutionWorktreeState() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDeriveTrialWorktreeState(t *testing.T) {
	policy := WorktreeLifecyclePolicy{
		Now:           time.Date(2026, 3, 23, 12, 0, 0, 0, time.UTC),
		TrialLeaseTTL: 2 * time.Hour,
	}
	testCases := []struct {
		name    string
		present bool
		lease   *TrialWorktreeLease
		want    string
	}{
		{
			name:    "missing trial is missing",
			present: false,
			want:    WorktreeStateMissing,
		},
		{
			name:    "unowned trial is orphan",
			present: true,
			want:    WorktreeStateOrphan,
		},
		{
			name:    "fresh lease is active",
			present: true,
			lease: &TrialWorktreeLease{
				MissionRunID: "mr_active",
				CreatedAt:    schema.NowRFC3339(policy.Now.Add(-30 * time.Minute)),
			},
			want: WorktreeStateActive,
		},
		{
			name:    "stale lease is cleanup eligible",
			present: true,
			lease: &TrialWorktreeLease{
				MissionRunID: "mr_stale",
				CreatedAt:    schema.NowRFC3339(policy.Now.Add(-4 * time.Hour)),
			},
			want: WorktreeStateCleanupEligible,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveTrialWorktreeState(tc.present, tc.lease, policy); got != tc.want {
				t.Fatalf("DeriveTrialWorktreeState() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPlanRepoWorktreeSweep(t *testing.T) {
	storeRoot := t.TempDir()
	repoID := "repo_demo"
	sourceRoot := filepath.Join(t.TempDir(), "source")
	activeRoot := filepath.Join(storeRoot, "worktrees", "demo", "mr_active")
	retainedRoot := filepath.Join(storeRoot, "worktrees", "demo", "mr_retained")
	cleanupRoot := filepath.Join(storeRoot, "worktrees", "demo", "mr_cleanup")
	orphanExecRoot := filepath.Join(storeRoot, "worktrees", "demo", "mr_orphan")
	activeTrialRoot := filepath.Join(storeRoot, "trial-worktrees", "demo", "mr_retained-001")
	staleTrialRoot := filepath.Join(storeRoot, "trial-worktrees", "demo", "mr_cleanup-002")
	for _, path := range []string{sourceRoot, activeRoot, retainedRoot, cleanupRoot, orphanExecRoot, activeTrialRoot, staleTrialRoot} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatalf("MkdirAll(%q): %v", path, err)
		}
	}
	now := time.Date(2026, 3, 23, 12, 0, 0, 0, time.UTC)
	if err := WriteTrialWorktreeLease(activeTrialRoot, TrialWorktreeLease{
		MissionRunID: "mr_retained",
		Seq:          1,
		CreatedAt:    schema.NowRFC3339(now.Add(-30 * time.Minute)),
	}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(active): %v", err)
	}
	if err := WriteTrialWorktreeLease(staleTrialRoot, TrialWorktreeLease{
		MissionRunID: "mr_cleanup",
		Seq:          2,
		CreatedAt:    schema.NowRFC3339(now.Add(-4 * time.Hour)),
	}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(stale): %v", err)
	}
	policy := WorktreeLifecyclePolicy{
		Now:                   now,
		Retention:             24 * time.Hour,
		TrialLeaseTTL:         2 * time.Hour,
		MaxExecutionWorktrees: DefaultMaxExecutionWorktreesPerRepo,
	}
	missionRuns := []*schema.MissionRun{
		{
			MissionRunID:           "mr_active",
			RepoID:                 repoID,
			SourceWorkspaceRoot:    sourceRoot,
			ExecutionWorkspaceRoot: activeRoot,
			Status:                 schema.MissionRunPausedApproval,
			UpdatedAt:              schema.NowRFC3339(now.Add(-1 * time.Hour)),
		},
		{
			MissionRunID:           "mr_retained",
			RepoID:                 repoID,
			SourceWorkspaceRoot:    sourceRoot,
			ExecutionWorkspaceRoot: retainedRoot,
			Status:                 schema.MissionRunCompleted,
			PromotionStatus:        schema.PromotionBlocked,
			CompletedAt:            schema.NowRFC3339(now.Add(-2 * time.Hour)),
			UpdatedAt:              schema.NowRFC3339(now.Add(-2 * time.Hour)),
		},
		{
			MissionRunID:           "mr_cleanup",
			RepoID:                 repoID,
			SourceWorkspaceRoot:    sourceRoot,
			ExecutionWorkspaceRoot: cleanupRoot,
			Status:                 schema.MissionRunCompleted,
			PromotionStatus:        schema.PromotionPromoted,
			PromotedAt:             schema.NowRFC3339(now.Add(-48 * time.Hour)),
			CompletedAt:            schema.NowRFC3339(now.Add(-48 * time.Hour)),
			UpdatedAt:              schema.NowRFC3339(now.Add(-48 * time.Hour)),
		},
		{
			MissionRunID:           "mr_missing",
			RepoID:                 repoID,
			SourceWorkspaceRoot:    sourceRoot,
			ExecutionWorkspaceRoot: filepath.Join(storeRoot, "worktrees", "demo", "mr_missing"),
			Status:                 schema.MissionRunRunning,
			UpdatedAt:              schema.NowRFC3339(now.Add(-10 * time.Minute)),
		},
	}

	plan, err := PlanRepoWorktreeSweep(storeRoot, repoID, missionRuns, policy)
	if err != nil {
		t.Fatalf("PlanRepoWorktreeSweep(): %v", err)
	}
	if plan.Inventory.ExecutionWorktreeCount != 2 {
		t.Fatalf("ExecutionWorktreeCount = %d, want 2", plan.Inventory.ExecutionWorktreeCount)
	}
	if len(plan.ExecutionCleanupPaths) != 1 || plan.ExecutionCleanupPaths[0] != cleanupRoot {
		t.Fatalf("ExecutionCleanupPaths = %#v", plan.ExecutionCleanupPaths)
	}
	if len(plan.TrialCleanupPaths) != 1 || plan.TrialCleanupPaths[0] != staleTrialRoot {
		t.Fatalf("TrialCleanupPaths = %#v", plan.TrialCleanupPaths)
	}

	states := map[string]string{}
	for _, worktree := range plan.Inventory.ExecutionWorktrees {
		states[filepath.Base(worktree.Path)] = worktree.State
	}
	if states["mr_active"] != WorktreeStateActive {
		t.Fatalf("active state = %q", states["mr_active"])
	}
	if states["mr_retained"] != WorktreeStateRetained {
		t.Fatalf("retained state = %q", states["mr_retained"])
	}
	if states["mr_cleanup"] != WorktreeStateCleanupEligible {
		t.Fatalf("cleanup state = %q", states["mr_cleanup"])
	}
	if states["mr_missing"] != WorktreeStateMissing {
		t.Fatalf("missing state = %q", states["mr_missing"])
	}
	if states["mr_orphan"] != WorktreeStateOrphan {
		t.Fatalf("orphan state = %q", states["mr_orphan"])
	}
	trialStates := map[string]string{}
	for _, worktree := range plan.Inventory.TrialWorktrees {
		trialStates[filepath.Base(worktree.Path)] = worktree.State
	}
	if trialStates["mr_retained-001"] != WorktreeStateActive {
		t.Fatalf("active trial state = %q", trialStates["mr_retained-001"])
	}
	if trialStates["mr_cleanup-002"] != WorktreeStateCleanupEligible {
		t.Fatalf("stale trial state = %q", trialStates["mr_cleanup-002"])
	}
	if filepath.Clean(sourceRoot) == filepath.Clean(plan.ExecutionCleanupPaths[0]) {
		t.Fatal("sweep should never target the source workspace")
	}
}

func TestBuildRepoWorktreeInventoryUsesWorkspaceRepoSegmentFallback(t *testing.T) {
	storeRoot := t.TempDir()
	execRoot := filepath.Join(storeRoot, "worktrees", "workspace", "mr_exec")
	trialRoot := filepath.Join(storeRoot, "trial-worktrees", "workspace", "mr_exec-001")
	for _, path := range []string{execRoot, trialRoot} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatalf("MkdirAll(%q): %v", path, err)
		}
	}
	if err := WriteTrialWorktreeLease(trialRoot, TrialWorktreeLease{
		MissionRunID: "mr_exec",
		Seq:          1,
		CreatedAt:    schema.NowRFC3339(time.Now().UTC()),
	}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(): %v", err)
	}

	policy := DefaultWorktreeLifecyclePolicy(time.Now().UTC(), 30)
	missionRuns := []*schema.MissionRun{{
		MissionRunID:           "mr_exec",
		RepoID:                 "repo_",
		SourceWorkspaceRoot:    filepath.Join(t.TempDir(), "source"),
		ExecutionWorkspaceRoot: execRoot,
		Status:                 schema.MissionRunPausedApproval,
		UpdatedAt:              schema.NowRFC3339(time.Now().UTC()),
	}}

	inventory, err := BuildRepoWorktreeInventory(storeRoot, "repo_", missionRuns, policy)
	if err != nil {
		t.Fatalf("BuildRepoWorktreeInventory(): %v", err)
	}
	if len(inventory.ExecutionWorktrees) != 1 || inventory.ExecutionWorktrees[0].Path != execRoot {
		t.Fatalf("execution inventory = %+v", inventory.ExecutionWorktrees)
	}
	if len(inventory.TrialWorktrees) != 1 || inventory.TrialWorktrees[0].Path != trialRoot {
		t.Fatalf("trial inventory = %+v", inventory.TrialWorktrees)
	}
}

func TestInferTrialMissionRunID(t *testing.T) {
	known := map[string]struct{}{
		"mr_known": {},
	}

	if got := inferTrialMissionRunID("mr_known-002", known, &TrialWorktreeLease{MissionRunID: "mr_lease"}); got != "mr_lease" {
		t.Fatalf("inferTrialMissionRunID(lease) = %q, want mr_lease", got)
	}
	if got := inferTrialMissionRunID("mr_known-002", known, nil); got != "mr_known" {
		t.Fatalf("inferTrialMissionRunID(prefix) = %q, want mr_known", got)
	}
	if got := inferTrialMissionRunID("unknown-002", known, nil); got != "" {
		t.Fatalf("inferTrialMissionRunID(unknown) = %q, want empty", got)
	}
}

func TestRemoveTrialWorktreeLease(t *testing.T) {
	trialRoot := filepath.Join(t.TempDir(), "trial", "mr_1")
	if err := os.MkdirAll(filepath.Dir(trialRoot), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := WriteTrialWorktreeLease(trialRoot, TrialWorktreeLease{MissionRunID: "mr_1"}); err != nil {
		t.Fatalf("WriteTrialWorktreeLease(): %v", err)
	}

	removed, err := RemoveTrialWorktreeLease(trialRoot)
	if err != nil || !removed {
		t.Fatalf("RemoveTrialWorktreeLease(existing) = (%v, %v), want (true, nil)", removed, err)
	}
	removed, err = RemoveTrialWorktreeLease(trialRoot)
	if err != nil || removed {
		t.Fatalf("RemoveTrialWorktreeLease(missing) = (%v, %v), want (false, nil)", removed, err)
	}
	removed, err = RemoveTrialWorktreeLease("   ")
	if err != nil || removed {
		t.Fatalf("RemoveTrialWorktreeLease(blank) = (%v, %v), want (false, nil)", removed, err)
	}
}
