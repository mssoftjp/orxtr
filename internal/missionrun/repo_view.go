package missionrun

import (
	"context"
	"sort"
	"strings"
	"time"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type RepoRootResolver func(root string) (string, error)

type RepoView struct {
	RepoID         string                  `json:"repo_id,omitempty"`
	Runs           []RepoMissionRunView    `json:"runs,omitempty"`
	TargetBranches []RepoTargetBranchGroup `json:"target_branches,omitempty"`
}

type RepoTargetBranchGroup struct {
	TargetBranch string               `json:"target_branch,omitempty"`
	Runs         []RepoMissionRunView `json:"runs,omitempty"`
}

type RepoMissionRunView struct {
	MissionRunID           string                   `json:"mission_run_id"`
	MissionPath            string                   `json:"mission_path,omitempty"`
	Status                 string                   `json:"status,omitempty"`
	UpdatedAt              string                   `json:"updated_at,omitempty"`
	IsolationMode          string                   `json:"isolation_mode,omitempty"`
	TargetBranch           string                   `json:"target_branch,omitempty"`
	CandidateBranch        string                   `json:"candidate_branch,omitempty"`
	PromotionStatus        string                   `json:"promotion_status,omitempty"`
	PromotionBlockedCode   string                   `json:"promotion_blocked_code,omitempty"`
	PromotionBlockedReason string                   `json:"promotion_blocked_reason,omitempty"`
	SourceWorkspaceRoot    string                   `json:"source_workspace_root,omitempty"`
	ExecutionWorkspaceRoot string                   `json:"execution_workspace_root,omitempty"`
	ExecutionWorktreeState string                   `json:"execution_worktree_state,omitempty"`
	ManagedWorktrees       []RepoManagedWorktree    `json:"managed_worktrees,omitempty"`
	LatestPromotionAttempt *schema.PromotionAttempt `json:"latest_promotion_attempt,omitempty"`
}

type RepoManagedWorktree struct {
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	State string `json:"state"`
}

func ListMissionRunsForRepo(ctx context.Context, store *storepkg.Store, workspace schema.WorkspaceInfo, limit int, resolveRepo RepoRootResolver) ([]*schema.MissionRun, error) {
	if store == nil {
		return nil, nil
	}
	repoID := strings.TrimSpace(workspace.RepoID)
	if repoID == "" {
		return store.ListMissionRuns(ctx, workspace.WorkspaceID, limit)
	}

	indexed, err := store.ListMissionRunsByRepo(ctx, repoID, 0)
	if err != nil {
		return nil, err
	}
	all, err := store.ListMissionRuns(ctx, "", 0)
	if err != nil {
		return nil, err
	}

	combined := make([]*schema.MissionRun, 0, len(indexed))
	seen := make(map[string]struct{}, len(indexed))
	for _, run := range indexed {
		if run == nil {
			continue
		}
		combined = append(combined, run)
		seen[strings.TrimSpace(run.MissionRunID)] = struct{}{}
	}
	for _, run := range all {
		if run == nil {
			continue
		}
		runID := strings.TrimSpace(run.MissionRunID)
		if _, ok := seen[runID]; ok {
			continue
		}
		matched, inferredRepoID, err := MissionRunMatchesRepo(repoID, run, resolveRepo)
		if err != nil || !matched {
			continue
		}
		if strings.TrimSpace(run.RepoID) == "" && inferredRepoID != "" {
			run, err = backfillMissionRunRepoID(ctx, store, run, inferredRepoID)
			if err != nil {
				return nil, err
			}
		}
		combined = append(combined, run)
		seen[runID] = struct{}{}
	}
	if len(combined) == 0 {
		return store.ListMissionRuns(ctx, workspace.WorkspaceID, limit)
	}
	sort.SliceStable(combined, func(i, j int) bool {
		return missionRunUpdatedAt(combined[i]).After(missionRunUpdatedAt(combined[j]))
	})
	if limit > 0 && len(combined) > limit {
		combined = combined[:limit]
	}
	return combined, nil
}

func backfillMissionRunRepoID(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, repoID string) (*schema.MissionRun, error) {
	if store == nil || missionRun == nil || strings.TrimSpace(repoID) == "" {
		return missionRun, nil
	}
	var current *schema.MissionRun
	err := store.WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		loaded, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(loaded.RepoID) == "" {
			loaded.RepoID = strings.TrimSpace(repoID)
			if err := missionpkg.PersistMissionRunLocalFirstUnlocked(ctx, store, loaded, nil, missionpkg.ArtifactDeps{}); err != nil {
				return err
			}
		}
		current = loaded
		return nil
	})
	if err != nil {
		return nil, err
	}
	if current != nil {
		return current, nil
	}
	return missionRun, nil
}

func MissionRunMatchesRepo(repoID string, missionRun *schema.MissionRun, resolveRepo RepoRootResolver) (bool, string, error) {
	repoID = strings.TrimSpace(repoID)
	if repoID == "" || missionRun == nil {
		return false, "", nil
	}
	if strings.TrimSpace(missionRun.RepoID) == repoID {
		return true, repoID, nil
	}
	if strings.TrimSpace(missionRun.RepoID) != "" {
		return false, "", nil
	}
	inferredRepoID, err := InferMissionRunRepoID(missionRun, resolveRepo)
	if err != nil || inferredRepoID == "" {
		return false, "", err
	}
	return inferredRepoID == repoID, inferredRepoID, nil
}

func InferMissionRunRepoID(missionRun *schema.MissionRun, resolveRepo RepoRootResolver) (string, error) {
	if missionRun == nil {
		return "", nil
	}
	if repoID := strings.TrimSpace(missionRun.RepoID); repoID != "" {
		return repoID, nil
	}
	if resolveRepo == nil {
		return "", nil
	}
	resolved := make(map[string]struct{}, 1)
	for _, root := range missionRunRepoLookupRoots(missionRun) {
		repoID, err := resolveRepo(root)
		if err != nil {
			continue
		}
		repoID = strings.TrimSpace(repoID)
		if repoID == "" {
			continue
		}
		resolved[repoID] = struct{}{}
		if len(resolved) > 1 {
			return "", nil
		}
	}
	for repoID := range resolved {
		return repoID, nil
	}
	return "", nil
}

func BuildRepoView(store *storepkg.Store, missionRuns []*schema.MissionRun) (RepoView, error) {
	return BuildRepoViewWithPolicy(store, missionRuns, DefaultWorktreeLifecyclePolicy(time.Now().UTC(), 30))
}

func BuildRepoViewWithPolicy(store *storepkg.Store, missionRuns []*schema.MissionRun, policy WorktreeLifecyclePolicy) (RepoView, error) {
	view := RepoView{}
	if store == nil || len(missionRuns) == 0 {
		return view, nil
	}
	inventory, err := BuildRepoWorktreeInventory(store.Root(), firstRepoID(missionRuns), missionRuns, policy)
	if err != nil {
		return RepoView{}, err
	}
	execByMissionRunID := make(map[string]ManagedWorktreeRecord, len(inventory.ExecutionWorktrees))
	trialsByMissionRunID := make(map[string][]ManagedWorktreeRecord)
	for _, worktree := range inventory.ExecutionWorktrees {
		if worktree.MissionRunID != "" && worktree.Owned {
			execByMissionRunID[worktree.MissionRunID] = worktree
		}
	}
	for _, worktree := range inventory.TrialWorktrees {
		if worktree.MissionRunID != "" {
			trialsByMissionRunID[worktree.MissionRunID] = append(trialsByMissionRunID[worktree.MissionRunID], worktree)
		}
	}
	runs := make([]RepoMissionRunView, 0, len(missionRuns))
	for _, missionRun := range missionRuns {
		if missionRun == nil {
			continue
		}
		if view.RepoID == "" {
			view.RepoID = strings.TrimSpace(missionRun.RepoID)
		}
		runView, err := buildRepoMissionRunView(store, missionRun, execByMissionRunID[strings.TrimSpace(missionRun.MissionRunID)], trialsByMissionRunID[strings.TrimSpace(missionRun.MissionRunID)])
		if err != nil {
			return RepoView{}, err
		}
		runs = append(runs, runView)
	}
	sort.SliceStable(runs, func(i, j int) bool {
		return missionRunUpdatedAtString(runs[i].UpdatedAt).After(missionRunUpdatedAtString(runs[j].UpdatedAt))
	})
	view.Runs = runs

	grouped := make(map[string][]RepoMissionRunView)
	for _, run := range runs {
		key := strings.TrimSpace(run.TargetBranch)
		grouped[key] = append(grouped[key], run)
	}
	keys := make([]string, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "" {
			return false
		}
		if keys[j] == "" {
			return true
		}
		return keys[i] < keys[j]
	})
	view.TargetBranches = make([]RepoTargetBranchGroup, 0, len(keys))
	for _, key := range keys {
		view.TargetBranches = append(view.TargetBranches, RepoTargetBranchGroup{
			TargetBranch: key,
			Runs:         grouped[key],
		})
	}
	return view, nil
}

func buildRepoMissionRunView(store *storepkg.Store, missionRun *schema.MissionRun, executionWorktree ManagedWorktreeRecord, trialWorktrees []ManagedWorktreeRecord) (RepoMissionRunView, error) {
	view := RepoMissionRunView{
		MissionRunID:           missionRun.MissionRunID,
		MissionPath:            missionRun.MissionPath,
		Status:                 missionRun.Status,
		UpdatedAt:              missionRun.UpdatedAt,
		IsolationMode:          missionRun.IsolationMode,
		TargetBranch:           missionRun.TargetBranch,
		CandidateBranch:        missionRun.CandidateBranch,
		PromotionStatus:        missionRun.PromotionStatus,
		PromotionBlockedCode:   missionRun.PromotionBlockedCode,
		PromotionBlockedReason: missionRun.PromotionBlockedReason,
		SourceWorkspaceRoot:    missionRun.SourceWorkspaceRoot,
		ExecutionWorkspaceRoot: missionRun.ExecutionWorkspaceRoot,
	}
	worktrees := make([]RepoManagedWorktree, 0, 2)
	if executionWorktree.Path != "" {
		view.ExecutionWorktreeState = executionWorktree.State
		worktrees = append(worktrees, RepoManagedWorktree{
			Kind:  "execution",
			Path:  executionWorktree.Path,
			State: executionWorktree.State,
		})
	}
	for _, worktree := range trialWorktrees {
		worktrees = append(worktrees, RepoManagedWorktree{
			Kind:  "trial",
			Path:  worktree.Path,
			State: worktree.State,
		})
	}
	if len(worktrees) > 0 {
		view.ManagedWorktrees = worktrees
	}
	latest, err := missionpkg.LatestPromotionAttempt(rundir.PromotionJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		return RepoMissionRunView{}, err
	}
	view.LatestPromotionAttempt = latest
	return view, nil
}

func firstRepoID(missionRuns []*schema.MissionRun) string {
	for _, missionRun := range missionRuns {
		if missionRun == nil {
			continue
		}
		if repoID := strings.TrimSpace(missionRun.RepoID); repoID != "" {
			return repoID
		}
	}
	return ""
}

func missionRunRepoLookupRoots(missionRun *schema.MissionRun) []string {
	if missionRun == nil {
		return nil
	}
	roots := make([]string, 0, 3)
	seen := make(map[string]struct{}, 3)
	for _, root := range []string{
		strings.TrimSpace(missionRun.SourceWorkspaceRoot),
		strings.TrimSpace(missionRun.ExecutionWorkspaceRoot),
		strings.TrimSpace(missionRun.WorkspaceRoot),
	} {
		if root == "" {
			continue
		}
		if _, ok := seen[root]; ok {
			continue
		}
		seen[root] = struct{}{}
		roots = append(roots, root)
	}
	return roots
}

func missionRunUpdatedAt(missionRun *schema.MissionRun) time.Time {
	if missionRun == nil {
		return time.Time{}
	}
	return missionRunUpdatedAtString(missionRun.UpdatedAt)
}

func missionRunUpdatedAtString(ts string) time.Time {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(ts))
	if err != nil {
		return time.Time{}
	}
	return parsed
}
