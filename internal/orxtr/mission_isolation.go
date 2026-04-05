package orxtr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	missionrun "github.com/mssoftjp/orxtr/internal/missionrun"
	"github.com/mssoftjp/orxtr/internal/pathpolicy"
	"github.com/mssoftjp/orxtr/internal/repopath"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type missionDiscardResult struct {
	MissionRun      *MissionRun `json:"mission_run"`
	WorktreeRemoved bool        `json:"worktree_removed"`
	BranchDeleted   bool        `json:"branch_deleted"`
}

type missionPromoteResult struct {
	MissionRun           *MissionRun       `json:"mission_run"`
	Attempt              *PromotionAttempt `json:"attempt,omitempty"`
	TrialWorktreeRemoved bool              `json:"trial_worktree_removed"`
}

type missionStartExecutionPlan struct {
	Workspace         WorkspaceInfo
	SourceWorkspace   WorkspaceInfo
	MissionRunID      string
	IsolationMode     string
	TargetBranch      string
	CandidateBranch   string
	BaseHead          string
	PromotionStrategy string
	Warnings          []string
}

type missionGitStatusEntry struct {
	Paths []string
}

var isolatedDependencyProjectionPaths = []string{
	"node_modules",
}

func missionRunConfigRoot(missionRun *MissionRun) string {
	if missionRun == nil {
		return ""
	}
	if root := strings.TrimSpace(missionRun.SourceWorkspaceRoot); root != "" {
		return root
	}
	return strings.TrimSpace(missionRun.WorkspaceRoot)
}

func missionRunExecutionRoot(missionRun *MissionRun) string {
	if missionRun == nil {
		return ""
	}
	if root := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot); root != "" {
		return root
	}
	return strings.TrimSpace(missionRun.WorkspaceRoot)
}

func runConfigRoot(run *RunRecord) string {
	if run == nil {
		return ""
	}
	if root := strings.TrimSpace(run.SourceWorkspaceRoot); root != "" {
		return root
	}
	return strings.TrimSpace(run.WorkspaceRoot)
}

func loadMissionRuntimeConfigAndWorkspace(missionRun *MissionRun) (Config, WorkspaceInfo, error) {
	cfg, err := LoadConfig(missionRunConfigRoot(missionRun), ConfigOverrides{})
	if err != nil {
		return Config{}, WorkspaceInfo{}, err
	}
	workspace, err := ResolveInitWorkspace(missionRunExecutionRoot(missionRun))
	if err != nil {
		return Config{}, WorkspaceInfo{}, err
	}
	return cfg, workspace, nil
}

func cleanupAbandonedMissionExecutionPlan(ctx context.Context, plan *missionStartExecutionPlan) {
	if plan == nil || plan.IsolationMode != schema.IsolationWorktree {
		return
	}
	_, _ = removeMissionExecutionWorktree(ctx, missionRunExecutionRootFromPlan(plan), missionRunConfigRootFromPlan(plan))
	if strings.TrimSpace(plan.CandidateBranch) != "" {
		_, _ = deleteMissionCandidateBranch(ctx, missionRunConfigRootFromPlan(plan), plan.CandidateBranch)
	}
}

func cleanupMissionStartSetupFailure(ctx context.Context, configRoot, executionRoot, candidateBranch string) {
	_, _ = removeMissionExecutionWorktree(ctx, executionRoot, configRoot)
	if strings.TrimSpace(candidateBranch) != "" {
		_, _ = deleteMissionCandidateBranch(ctx, configRoot, candidateBranch)
	}
}

func projectIsolatedDependencyPaths(sourceRoot, destRoot string) error {
	sourceRoot = strings.TrimSpace(sourceRoot)
	destRoot = strings.TrimSpace(destRoot)
	if sourceRoot == "" || destRoot == "" {
		return nil
	}
	for _, relPath := range isolatedDependencyProjectionPaths {
		if err := projectIsolatedDependencyPath(sourceRoot, destRoot, relPath); err != nil {
			return err
		}
	}
	return nil
}

func projectIsolatedDependencyPath(sourceRoot, destRoot, relPath string) error {
	relPath = filepath.Clean(strings.TrimSpace(relPath))
	if relPath == "" || relPath == "." {
		return nil
	}
	sourcePath := filepath.Join(sourceRoot, relPath)
	if _, err := os.Stat(sourcePath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("stat isolated dependency %q: %w", relPath, err)
	}
	destPath := filepath.Join(destRoot, relPath)
	if _, err := os.Lstat(destPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect isolated dependency destination %q: %w", relPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return fmt.Errorf("prepare isolated dependency destination %q: %w", relPath, err)
	}
	if err := os.Symlink(sourcePath, destPath); err != nil {
		return fmt.Errorf("project isolated dependency %q: %w", relPath, err)
	}
	return nil
}

func sweepMissionRepoWorktrees(ctx context.Context, store *Store, workspace WorkspaceInfo, configRoot string, cfg Config) (missionrun.RepoWorktreeInventory, error) {
	if store == nil || strings.TrimSpace(workspace.RepoID) == "" {
		return missionrun.RepoWorktreeInventory{}, nil
	}
	repoRuns, err := missionrun.ListMissionRunsForRepo(ctx, store, workspace, 0, resolveRepoIDForRoot)
	if err != nil {
		return missionrun.RepoWorktreeInventory{}, err
	}
	plan, err := missionrun.PlanRepoWorktreeSweep(store.Root(), workspace.RepoID, repoRuns, missionrun.DefaultWorktreeLifecyclePolicy(timeNow(), cfg.RetentionDays))
	if err != nil {
		return missionrun.RepoWorktreeInventory{}, err
	}
	runsByExecutionRoot := make(map[string]*MissionRun, len(repoRuns))
	for _, missionRun := range repoRuns {
		if missionRun == nil {
			continue
		}
		root := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
		if root == "" {
			continue
		}
		runsByExecutionRoot[filepath.Clean(root)] = missionRun
	}
	for _, path := range plan.ExecutionCleanupPaths {
		missionRun := runsByExecutionRoot[filepath.Clean(path)]
		if missionRun == nil {
			continue
		}
		if _, err := removeMissionExecutionWorktree(ctx, missionRunExecutionRoot(missionRun), missionRunConfigRoot(missionRun)); err != nil {
			return missionrun.RepoWorktreeInventory{}, err
		}
	}
	for _, path := range plan.TrialCleanupPaths {
		if _, err := removeMissionTrialWorktree(ctx, path, configRoot, store.Root(), workspace.RepoID); err != nil {
			return missionrun.RepoWorktreeInventory{}, err
		}
	}
	return missionrun.BuildRepoWorktreeInventory(store.Root(), workspace.RepoID, repoRuns, missionrun.DefaultWorktreeLifecyclePolicy(timeNow(), cfg.RetentionDays))
}

func resolveMissionStartExecutionPlan(ctx context.Context, store *Store, sourceWorkspace WorkspaceInfo, isolationMode, targetBranch, promotionStrategy, missionPath string) (*missionStartExecutionPlan, error) {
	isolationMode = strings.TrimSpace(isolationMode)
	if isolationMode == "" || isolationMode == schema.IsolationInPlace {
		return &missionStartExecutionPlan{
			Workspace:       sourceWorkspace,
			SourceWorkspace: sourceWorkspace,
			IsolationMode:   schema.IsolationInPlace,
		}, nil
	}
	if isolationMode != schema.IsolationWorktree {
		return nil, Wrap(CodeConfigInvalid, fmt.Sprintf("unsupported isolation mode %q", isolationMode), nil)
	}
	if store == nil {
		return nil, Wrap(CodeInternal, "missing store for isolated mission start", nil)
	}
	if !sourceWorkspace.IsGitRepo {
		return nil, Wrap(CodeGitRequired, "worktree isolation requires a git repository", nil)
	}

	targetBranch, err := resolveMissionTargetBranch(ctx, sourceWorkspace.WorkspaceRoot, targetBranch)
	if err != nil {
		return nil, err
	}
	baseHead, err := missionGitOutput(ctx, sourceWorkspace.WorkspaceRoot, "rev-parse", targetBranch)
	if err != nil {
		return nil, Wrap(CodeInternal, fmt.Sprintf("resolve head for target branch %q", targetBranch), err)
	}
	promotionStrategy, err = normalizePromotionStrategy(promotionStrategy)
	if err != nil {
		return nil, err
	}
	missionRunID := NewMissionRunID(timeNow())
	candidateBranch := isolatedCandidateBranchName(sourceWorkspace.RepoID, missionRunID)
	executionRoot := isolatedMissionExecutionRoot(store, sourceWorkspace.RepoID, missionRunID)
	if err := EnsureDir(filepath.Dir(executionRoot), 0o700); err != nil {
		return nil, err
	}
	if err := missionGitRun(ctx, sourceWorkspace.WorkspaceRoot, "worktree", "add", "-q", "-b", candidateBranch, executionRoot, targetBranch); err != nil {
		return nil, Wrap(CodeInternal, "create isolated mission worktree", err)
	}
	if err := projectIsolatedDependencyPaths(sourceWorkspace.WorkspaceRoot, executionRoot); err != nil {
		cleanupMissionStartSetupFailure(ctx, sourceWorkspace.WorkspaceRoot, executionRoot, candidateBranch)
		return nil, Wrap(CodeInternal, "project isolated dependencies into execution worktree", err)
	}
	executionWorkspace, err := ResolveWorkspace(executionRoot, false)
	if err != nil {
		cleanupMissionStartSetupFailure(ctx, sourceWorkspace.WorkspaceRoot, executionRoot, candidateBranch)
		return nil, err
	}
	warnings, err := missionStartWarnings(ctx, store, sourceWorkspace, targetBranch, missionRunID, missionPath)
	if err != nil {
		cleanupMissionStartSetupFailure(ctx, sourceWorkspace.WorkspaceRoot, executionRoot, candidateBranch)
		return nil, err
	}
	return &missionStartExecutionPlan{
		Workspace:         executionWorkspace,
		SourceWorkspace:   sourceWorkspace,
		MissionRunID:      missionRunID,
		IsolationMode:     schema.IsolationWorktree,
		TargetBranch:      targetBranch,
		CandidateBranch:   candidateBranch,
		BaseHead:          strings.TrimSpace(baseHead),
		PromotionStrategy: promotionStrategy,
		Warnings:          warnings,
	}, nil
}

func missionStartWarnings(ctx context.Context, store *Store, sourceWorkspace WorkspaceInfo, targetBranch, pendingMissionRunID, missionPath string) ([]string, error) {
	warnings, err := missionStartSourceWorkspaceWarnings(ctx, sourceWorkspace, targetBranch, missionPath)
	if err != nil {
		return nil, err
	}
	if store == nil || strings.TrimSpace(sourceWorkspace.RepoID) == "" || strings.TrimSpace(targetBranch) == "" {
		return warnings, nil
	}
	repoRuns, err := missionrun.ListMissionRunsForRepo(ctx, store, sourceWorkspace, 0, resolveRepoIDForRoot)
	if err != nil {
		return nil, err
	}
	active := make([]*MissionRun, 0, len(repoRuns))
	for _, run := range repoRuns {
		if run == nil || strings.TrimSpace(run.MissionRunID) == strings.TrimSpace(pendingMissionRunID) {
			continue
		}
		if strings.TrimSpace(run.TargetBranch) != strings.TrimSpace(targetBranch) {
			continue
		}
		if !missionRunIsActiveForCoTargetWarning(run) {
			continue
		}
		active = append(active, run)
	}
	if len(active) == 0 {
		return warnings, nil
	}
	ids := make([]string, 0, len(active))
	touched := make([]string, 0, 8)
	seen := map[string]struct{}{}
	for _, run := range active {
		ids = append(ids, run.MissionRunID)
		for _, path := range missionRunChangedPaths(ctx, store, run) {
			if _, ok := seen[path]; ok {
				continue
			}
			seen[path] = struct{}{}
			touched = append(touched, path)
		}
	}
	sort.Strings(ids)
	sort.Strings(touched)
	warnings = append(warnings,
		fmt.Sprintf("%d other active mission(s) already target branch %q: %s", len(active), targetBranch, strings.Join(ids, ", ")),
	)
	if len(touched) > 0 {
		if len(touched) > 6 {
			touched = append(touched[:6], "...")
		}
		warnings = append(warnings, "those missions have already touched: "+strings.Join(touched, ", "))
	}
	return warnings, nil
}

func missionStartSourceWorkspaceWarnings(ctx context.Context, sourceWorkspace WorkspaceInfo, targetBranch, missionPath string) ([]string, error) {
	if strings.TrimSpace(sourceWorkspace.WorkspaceRoot) == "" || strings.TrimSpace(targetBranch) == "" {
		return nil, nil
	}
	warnings := []string{}
	currentBranch, err := missionGitOutput(ctx, sourceWorkspace.WorkspaceRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err == nil && strings.TrimSpace(currentBranch) != "" && strings.TrimSpace(currentBranch) != strings.TrimSpace(targetBranch) {
		warnings = append(warnings, fmt.Sprintf("source workspace is on %q instead of target branch %q; integrate promotion will pause until the source workspace is switched back", strings.TrimSpace(currentBranch), targetBranch))
	}
	entries, err := missionGitStatusEntries(ctx, sourceWorkspace.WorkspaceRoot)
	if err != nil {
		return nil, err
	}
	included, _ := missionGitPathsByRelevance(sourceWorkspace.WorkspaceRoot, missionPath, entries)
	if len(included) > 0 {
		warnings = append(warnings, fmt.Sprintf("source workspace has promotion-relevant local changes (%s); integrate promotion will pause until the source workspace is clean", strings.Join(included, ", ")))
	}
	if len(warnings) == 0 {
		return nil, nil
	}
	return warnings, nil
}

func missionRunIsActiveForCoTargetWarning(run *MissionRun) bool {
	if run == nil {
		return false
	}
	if strings.TrimSpace(run.Status) == schema.MissionRunRunning {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(run.Status), "paused_")
}

func missionRunChangedPaths(ctx context.Context, store *Store, run *MissionRun) []string {
	if run == nil {
		return nil
	}
	seen := map[string]struct{}{}
	paths := make([]string, 0, 8)
	for _, phase := range run.Phases {
		for _, path := range phase.ChangedPaths {
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			if _, ok := seen[path]; ok {
				continue
			}
			seen[path] = struct{}{}
			paths = append(paths, path)
		}
		if store == nil || strings.TrimSpace(phase.RunID) == "" {
			continue
		}
		loaded, err := store.GetRun(ctx, phase.RunID)
		if err != nil {
			continue
		}
		if leaf, err := missionrun.ResolveLeafRun(ctx, store, loaded); err == nil && leaf != nil {
			loaded = leaf
		}
		for _, path := range loaded.ChangedPaths {
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			if _, ok := seen[path]; ok {
				continue
			}
			seen[path] = struct{}{}
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return paths
}

func promotionConflictSiblings(ctx context.Context, store *Store, missionRun *MissionRun, conflictPaths []string) ([]schema.PromotionConflictSibling, error) {
	if store == nil || missionRun == nil || strings.TrimSpace(missionRun.RepoID) == "" || strings.TrimSpace(missionRun.TargetBranch) == "" || len(conflictPaths) == 0 {
		return nil, nil
	}
	repoRuns, err := missionrun.ListMissionRunsForRepo(ctx, store, WorkspaceInfo{RepoID: missionRun.RepoID}, 0, resolveRepoIDForRoot)
	if err != nil {
		return nil, err
	}
	conflictSet := make(map[string]struct{}, len(conflictPaths))
	for _, path := range conflictPaths {
		path = strings.TrimSpace(path)
		if path != "" {
			conflictSet[path] = struct{}{}
		}
	}
	siblings := make([]schema.PromotionConflictSibling, 0, 4)
	for _, run := range repoRuns {
		if run == nil || strings.TrimSpace(run.MissionRunID) == strings.TrimSpace(missionRun.MissionRunID) {
			continue
		}
		if strings.TrimSpace(run.TargetBranch) != strings.TrimSpace(missionRun.TargetBranch) || strings.TrimSpace(run.PromotedAt) == "" {
			continue
		}
		matches := make([]string, 0, len(conflictPaths))
		for _, path := range missionRunChangedPaths(ctx, store, run) {
			if _, ok := conflictSet[path]; ok {
				matches = append(matches, path)
			}
		}
		if len(matches) == 0 {
			continue
		}
		siblings = append(siblings, schema.PromotionConflictSibling{
			MissionRunID: run.MissionRunID,
			PromotedAt:   run.PromotedAt,
			MatchedPaths: matches,
		})
	}
	sort.Slice(siblings, func(i, j int) bool {
		return siblings[i].PromotedAt > siblings[j].PromotedAt
	})
	return siblings, nil
}

func shouldAttachPromotionConflictSiblings(blockedCode string) bool {
	switch strings.TrimSpace(blockedCode) {
	case schema.PromotionBlockedCodeRebaseConflict, schema.PromotionBlockedCodeMergeConflict:
		return true
	default:
		return false
	}
}

func resolveMissionTargetBranch(ctx context.Context, workspaceRoot, targetBranch string) (string, error) {
	targetBranch = strings.TrimSpace(targetBranch)
	if targetBranch == "" {
		branch, err := missionGitOutput(ctx, workspaceRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
		if err != nil {
			return "", Wrap(CodeConfigInvalid, "worktree isolation requires --target-branch when the source workspace is not on a local branch", err)
		}
		targetBranch = strings.TrimSpace(branch)
	}
	if targetBranch == "" {
		return "", Wrap(CodeConfigInvalid, "target branch is required for worktree isolation", nil)
	}
	if err := missionGitRun(ctx, workspaceRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+targetBranch); err != nil {
		return "", Wrap(CodeConfigInvalid, fmt.Sprintf("target branch %q does not exist locally", targetBranch), err)
	}
	return targetBranch, nil
}

func normalizePromotionStrategy(strategy string) (string, error) {
	strategy = strings.TrimSpace(strategy)
	if strategy == "" {
		return schema.PromotionStrategyMerge, nil
	}
	switch strategy {
	case schema.PromotionStrategyMerge, schema.PromotionStrategySquash, schema.PromotionStrategyFFOnly:
		return strategy, nil
	default:
		return "", Wrap(CodeConfigInvalid, fmt.Sprintf("unsupported promotion strategy %q", strategy), nil)
	}
}

func isolatedCandidateBranchName(repoID, missionRunID string) string {
	return path.Join("orxtr", repopath.Segment(repoID), missionRunID)
}

func isolatedMissionExecutionRoot(store *Store, repoID, missionRunID string) string {
	return filepath.Join(store.Root(), "worktrees", repopath.Segment(repoID), missionRunID)
}

func isolatedTrialMergeRoot(store *Store, repoID, missionRunID string, seq int) string {
	return filepath.Join(store.Root(), "trial-worktrees", repopath.Segment(repoID), fmt.Sprintf("%s-%03d", missionRunID, seq))
}

func promotionLockPath(store *Store, repoID, targetBranch string) string {
	branchHash := HashBytes([]byte(strings.TrimSpace(targetBranch)))
	return filepath.Join(store.Root(), "locks", "promotion", repopath.Segment(repoID), branchHash, "lock")
}

func missionRunExecutionRootFromPlan(plan *missionStartExecutionPlan) string {
	if plan == nil {
		return ""
	}
	return strings.TrimSpace(plan.Workspace.WorkspaceRoot)
}

func missionRunConfigRootFromPlan(plan *missionStartExecutionPlan) string {
	if plan == nil {
		return ""
	}
	return strings.TrimSpace(plan.SourceWorkspace.WorkspaceRoot)
}

func materializeTrialMissionRuntimeProjection(ctx context.Context, store *Store, missionRun *MissionRun, trialRoot string) error {
	if err := missionrun.MaterializeTrialRuntimeProjection(ctx, store, missionRun, trialRoot); err != nil {
		return Wrap(CodeInternal, "materialize trial mission runtime projection", err)
	}
	return nil
}

func missionGitOutputWithExitCode(ctx context.Context, workspaceRoot string, args ...string) (string, int, error) {
	cmd := execCommandContext(ctx, "git", args...)
	cmd.Dir = workspaceRoot
	output, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(output))
	if err == nil {
		return trimmed, 0, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return trimmed, -1, err
	}
	return trimmed, exitErr.ExitCode(), nil
}

func missionGitOutput(ctx context.Context, workspaceRoot string, args ...string) (string, error) {
	cmd := execCommandContext(ctx, "git", args...)
	cmd.Dir = workspaceRoot
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func missionGitRun(ctx context.Context, workspaceRoot string, args ...string) error {
	cmd := execCommandContext(ctx, "git", args...)
	cmd.Dir = workspaceRoot
	if output, err := cmd.CombinedOutput(); err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, message)
	}
	return nil
}

func missionGitStatusEntries(ctx context.Context, workspaceRoot string) ([]missionGitStatusEntry, error) {
	cmd := execCommandContext(ctx, "git", "status", "--porcelain", "--untracked-files=normal")
	cmd.Dir = workspaceRoot
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	output := string(raw)
	if strings.TrimSpace(output) == "" {
		return nil, nil
	}
	lines := strings.Split(output, "\n")
	entries := make([]missionGitStatusEntry, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" || len(line) < 4 {
			continue
		}
		paths := strings.Split(strings.TrimSpace(line[3:]), " -> ")
		normalized := make([]string, 0, len(paths))
		for _, candidate := range paths {
			candidate = filepath.ToSlash(strings.Trim(strings.TrimSpace(candidate), `"`))
			if candidate == "" {
				continue
			}
			normalized = append(normalized, candidate)
		}
		if len(normalized) == 0 {
			continue
		}
		entries = append(entries, missionGitStatusEntry{Paths: normalized})
	}
	return entries, nil
}

func missionGitPromotionPolicy(workspaceRoot, missionPath string) pathpolicy.Policy {
	return pathpolicy.Policy{
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
	}
}

func missionGitPathExcluded(policy pathpolicy.Policy, path string) bool {
	path = filepath.ToSlash(strings.TrimSpace(path))
	if path == "" {
		return false
	}
	return !policy.IncludeInMissionPromotion(path)
}

func missionGitPathExcludedInWorkspace(workspaceRoot string, policy pathpolicy.Policy, relPath string) bool {
	relPath = filepath.ToSlash(strings.TrimSpace(relPath))
	_ = workspaceRoot
	return !policy.IncludeInMissionPromotionInWorkspace(relPath)
}

func missionGitPathsByRelevance(workspaceRoot, missionPath string, entries []missionGitStatusEntry) (included []string, excluded []string) {
	policy := missionGitPromotionPolicy(workspaceRoot, missionPath)
	seenIncluded := make(map[string]struct{})
	seenExcluded := make(map[string]struct{})
	for _, entry := range entries {
		allExcluded := true
		for _, candidate := range entry.Paths {
			if !missionGitPathExcludedInWorkspace(workspaceRoot, policy, candidate) {
				allExcluded = false
				break
			}
		}
		target := &included
		seen := seenIncluded
		if allExcluded {
			target = &excluded
			seen = seenExcluded
		}
		for _, candidate := range entry.Paths {
			if _, ok := seen[candidate]; ok {
				continue
			}
			seen[candidate] = struct{}{}
			*target = append(*target, candidate)
		}
	}
	sort.Strings(included)
	sort.Strings(excluded)
	return included, excluded
}

func prepareCandidateBranchForPromotion(ctx context.Context, missionRun *MissionRun) error {
	if missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	executionRoot := missionRunExecutionRoot(missionRun)
	if executionRoot == "" {
		return Wrap(CodeConfigInvalid, "execution worktree root is required for promotion", nil)
	}
	currentBranch, err := missionGitOutput(ctx, executionRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return Wrap(CodeConfigInvalid, "execution worktree must be on the candidate branch before promotion", err)
	}
	if strings.TrimSpace(currentBranch) != strings.TrimSpace(missionRun.CandidateBranch) {
		return Wrap(CodeConfigInvalid, fmt.Sprintf("execution worktree is on %q, expected candidate branch %q", strings.TrimSpace(currentBranch), strings.TrimSpace(missionRun.CandidateBranch)), nil)
	}
	entries, err := missionGitStatusEntries(ctx, executionRoot)
	if err != nil {
		return Wrap(CodeInternal, "inspect candidate worktree status", err)
	}
	included, excluded := missionGitPathsByRelevance(executionRoot, missionRun.MissionPath, entries)
	if len(included) > 0 {
		args := append([]string{"add", "-A", "--"}, included...)
		if err := missionGitRun(ctx, executionRoot, args...); err != nil {
			return Wrap(CodeInternal, "stage candidate changes for promotion", err)
		}
	}
	if len(excluded) > 0 {
		args := append([]string{"reset", "-q", "HEAD", "--"}, excluded...)
		if err := missionGitRun(ctx, executionRoot, args...); err != nil {
			return Wrap(CodeInternal, "unstage local mission artifacts before promotion", err)
		}
	}
	_, exitCode, err := missionGitOutputWithExitCode(ctx, executionRoot, "diff", "--cached", "--quiet")
	if err != nil {
		return Wrap(CodeInternal, "inspect staged candidate changes", err)
	}
	if exitCode == 0 {
		return nil
	}
	message := fmt.Sprintf("orxtr mission %s: candidate snapshot", missionRun.MissionRunID)
	if err := missionGitRun(ctx, executionRoot, "commit", "-q", "-m", message); err != nil {
		return Wrap(CodeInternal, "commit candidate snapshot for promotion", err)
	}
	return nil
}

func sourceWorkspaceReadyForPromotion(ctx context.Context, sourceRoot, targetBranch, missionPath string) (bool, string, string, error) {
	currentBranch, err := missionGitOutput(ctx, sourceRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return false, "", "source workspace must be on the target branch before promotion", nil
	}
	if strings.TrimSpace(currentBranch) != strings.TrimSpace(targetBranch) {
		return false, schema.PromotionBlockedCodeSourceWorkspaceBranchMismatch, fmt.Sprintf("source workspace must be on target branch %q before promotion", targetBranch), nil
	}
	entries, err := missionGitStatusEntries(ctx, sourceRoot)
	if err != nil {
		return false, "", "", err
	}
	included, _ := missionGitPathsByRelevance(sourceRoot, missionPath, entries)
	if len(included) > 0 {
		return false, schema.PromotionBlockedCodeSourceWorkspaceDirty, "source workspace must be clean before promotion finalization", nil
	}
	return true, "", "", nil
}

func nextMissionPromotionAttemptSeq(missionRunDir string) (int, error) {
	attempts, err := missionpkg.ReadPromotionAttempts(rundir.PromotionJSONLPath(missionRunDir))
	if err != nil {
		return 0, err
	}
	return len(attempts) + 1, nil
}

func promotionVerificationNotes(results []missionpkg.GateResult) []string {
	if len(results) == 0 {
		return []string{"no verification gates configured"}
	}
	notes := make([]string, 0, len(results))
	for _, result := range results {
		status := "PASS"
		if result.Skipped {
			status = "SKIP"
		} else if !result.Passed {
			status = "FAIL"
		}
		if result.Skipped {
			note := fmt.Sprintf("%s: %s", result.Name, status)
			if strings.TrimSpace(result.SkipReason) != "" {
				note += " (" + strings.TrimSpace(result.SkipReason) + ")"
			}
			notes = append(notes, note)
			continue
		}
		notes = append(notes, fmt.Sprintf("%s: %s (exit %d)", result.Name, status, result.ExitCode))
	}
	return notes
}

func promotionVerificationBlockedReason(results []missionpkg.GateResult) string {
	for _, result := range results {
		if result.Passed || result.Skipped || result.FailureAction == schema.GateFailureIgnore {
			continue
		}
		return fmt.Sprintf("integrated verification failed: %s (exit %d)", result.Name, result.ExitCode)
	}
	return "integrated verification failed"
}

func promotionReason(err error) string {
	if err == nil {
		return ""
	}
	var coded *Error
	if errors.As(err, &coded) && strings.TrimSpace(coded.Message) != "" {
		if coded.Code == CodeInternal && coded.Err != nil {
			return strings.TrimSpace(coded.Message + ": " + coded.Err.Error())
		}
		return strings.TrimSpace(coded.Message)
	}
	return strings.TrimSpace(err.Error())
}

func promotionMergeBlockedReason(strategy, targetBranch, output string) string {
	message := strings.TrimSpace(output)
	switch strategy {
	case schema.PromotionStrategyFFOnly:
		if message == "" {
			return fmt.Sprintf("candidate branch cannot be fast-forwarded onto %q", targetBranch)
		}
		return fmt.Sprintf("candidate branch cannot be fast-forwarded onto %q: %s", targetBranch, summarizeInline(message, 160))
	default:
		if message == "" {
			return fmt.Sprintf("trial merge into %q produced conflicts", targetBranch)
		}
		return fmt.Sprintf("trial merge into %q failed: %s", targetBranch, summarizeInline(message, 160))
	}
}

func finalizePromotion(ctx context.Context, sourceRoot string, missionRun *MissionRun, strategy string) (string, error) {
	if missionRun == nil {
		return "", Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	message := fmt.Sprintf("orxtr mission %s: promote %s into %s", missionRun.MissionRunID, missionRun.CandidateBranch, missionRun.TargetBranch)
	switch strategy {
	case schema.PromotionStrategyMerge:
		output, exitCode, err := missionGitOutputWithExitCode(ctx, sourceRoot, "merge", "--no-ff", "-m", message, missionRun.CandidateBranch)
		if err != nil {
			return "", Wrap(CodeInternal, "finalize merge promotion", err)
		}
		if exitCode != 0 {
			_ = missionGitRun(ctx, sourceRoot, "merge", "--abort")
			return "", Wrap(CodeConfigInvalid, promotionMergeBlockedReason(strategy, missionRun.TargetBranch, output), nil)
		}
	case schema.PromotionStrategySquash:
		output, exitCode, err := missionGitOutputWithExitCode(ctx, sourceRoot, "merge", "--squash", missionRun.CandidateBranch)
		if err != nil {
			return "", Wrap(CodeInternal, "finalize squash merge", err)
		}
		if exitCode != 0 {
			_ = missionGitRun(ctx, sourceRoot, "merge", "--abort")
			return "", Wrap(CodeConfigInvalid, promotionMergeBlockedReason(strategy, missionRun.TargetBranch, output), nil)
		}
		if err := missionGitRun(ctx, sourceRoot, "commit", "-q", "-m", message); err != nil {
			return "", Wrap(CodeInternal, "commit squashed promotion", err)
		}
	case schema.PromotionStrategyFFOnly:
		output, exitCode, err := missionGitOutputWithExitCode(ctx, sourceRoot, "merge", "--ff-only", missionRun.CandidateBranch)
		if err != nil {
			return "", Wrap(CodeInternal, "finalize fast-forward promotion", err)
		}
		if exitCode != 0 {
			return "", Wrap(CodeConfigInvalid, promotionMergeBlockedReason(strategy, missionRun.TargetBranch, output), nil)
		}
	default:
		return "", Wrap(CodeConfigInvalid, fmt.Sprintf("unsupported promotion strategy %q", strategy), nil)
	}
	finalCommit, err := missionGitOutput(ctx, sourceRoot, "rev-parse", "HEAD")
	if err != nil {
		return "", Wrap(CodeInternal, "resolve promoted target head", err)
	}
	return strings.TrimSpace(finalCommit), nil
}

func promotionHasBlockingGateFailure(results []missionpkg.GateResult) bool {
	for _, result := range results {
		if result.Passed || result.Skipped {
			continue
		}
		if result.FailureAction != schema.GateFailureIgnore {
			return true
		}
	}
	return false
}

func updateMissionRunPromotionState(ctx context.Context, store *Store, missionRun *MissionRun, attempt *PromotionAttempt) error {
	if store == nil || missionRun == nil {
		return Wrap(CodeRunNotFound, "mission run not found", nil)
	}
	if err := missionpkg.PersistMissionRunLocalFirstUnlocked(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		return err
	}
	if attempt == nil {
		return nil
	}
	return missionpkg.AppendPromotionAttempt(
		rundir.PromotionJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)),
		*attempt,
	)
}

func promoteMissionRun(ctx context.Context, store *Store, missionRun *MissionRun, snapshot *Mission) (*missionPromoteResult, error) {
	return promoteMissionRunWithMode(ctx, store, missionRun, snapshot, false)
}

func promoteMissionRunWithMode(ctx context.Context, store *Store, missionRun *MissionRun, snapshot *Mission, allowRunning bool) (*missionPromoteResult, error) {
	if err := missionPromoteAllowedWithMode(missionRun, allowRunning); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, Wrap(CodeInternal, "missing store for mission promote", nil)
	}
	if snapshot == nil {
		return nil, Wrap(CodeConfigInvalid, "mission snapshot is required for promotion", nil)
	}

	result := &missionPromoteResult{}
	err := store.WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		current, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
		if err != nil {
			return err
		}
		if err := missionPromoteAllowedWithMode(current, allowRunning); err != nil {
			return err
		}
		if strings.TrimSpace(current.TargetBranch) == "" || strings.TrimSpace(current.CandidateBranch) == "" {
			return Wrap(CodeConfigInvalid, "isolated mission is missing target or candidate branch metadata", nil)
		}
		strategy, err := normalizePromotionStrategy(current.PromotionStrategy)
		if err != nil {
			return err
		}
		current.PromotionStrategy = strategy
		configRoot := missionRunConfigRoot(current)
		executionRoot := missionRunExecutionRoot(current)
		if configRoot == "" || executionRoot == "" {
			return Wrap(CodeConfigInvalid, "isolated mission is missing source or execution workspace roots", nil)
		}
		cfg, err := LoadConfig(configRoot, ConfigOverrides{})
		if err != nil {
			return err
		}
		if _, err := sweepMissionRepoWorktrees(ctx, store, WorkspaceInfo{
			WorkspaceID:   current.WorkspaceID,
			WorkspaceRoot: configRoot,
			RepoID:        current.RepoID,
		}, configRoot, cfg); err != nil {
			return err
		}
		if err := missionGitRun(ctx, configRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+current.TargetBranch); err != nil {
			return Wrap(CodeConfigInvalid, fmt.Sprintf("target branch %q does not exist locally", current.TargetBranch), err)
		}
		if err := missionGitRun(ctx, configRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+current.CandidateBranch); err != nil {
			return Wrap(CodeConfigInvalid, fmt.Sprintf("candidate branch %q does not exist locally", current.CandidateBranch), err)
		}

		lock, err := AcquireLockBlocking(promotionLockPath(store, current.RepoID, current.TargetBranch))
		if err != nil {
			return Wrap(CodeWorkspaceLocked, fmt.Sprintf("promotion is already in progress for target branch %q", current.TargetBranch), err)
		}
		defer lock.Close()

		attemptSeq, err := nextMissionPromotionAttemptSeq(store.MissionRunDir(current.WorkspaceID, current.MissionRunID))
		if err != nil {
			return err
		}
		var lastRetryReason string
		blocked := func(reason string, blockedCode string) error {
			attempt := result.Attempt
			if attempt == nil {
				attempt = &PromotionAttempt{
					Seq:             attemptSeq,
					TS:              nowRFC3339(timeNow()),
					MissionRunID:    current.MissionRunID,
					TargetBranch:    current.TargetBranch,
					CandidateBranch: current.CandidateBranch,
					Strategy:        strategy,
				}
			}
			attempt.BlockingReason = strings.TrimSpace(reason)
			if shouldAttachPromotionConflictSiblings(blockedCode) && len(attempt.ConflictPaths) > 0 {
				if siblings, err := promotionConflictSiblings(ctx, store, current, attempt.ConflictPaths); err == nil {
					attempt.ConflictSiblings = siblings
				}
			} else {
				attempt.ConflictSiblings = nil
			}
			current.PromotionStatus = schema.PromotionBlocked
			current.PromotionBlockedCode = strings.TrimSpace(blockedCode)
			current.PromotionBlockedReason = attempt.BlockingReason
			current.UpdatedAt = nowRFC3339(timeNow())
			if err := updateMissionRunPromotionState(ctx, store, current, attempt); err != nil {
				return err
			}
			result.MissionRun = current
			result.Attempt = attempt
			return nil
		}

		if err := prepareCandidateBranchForPromotion(ctx, current); err != nil {
			result.Attempt = &PromotionAttempt{
				Seq:             attemptSeq,
				TS:              nowRFC3339(timeNow()),
				MissionRunID:    current.MissionRunID,
				TargetBranch:    current.TargetBranch,
				CandidateBranch: current.CandidateBranch,
				Strategy:        strategy,
			}
			return blocked(promotionReason(err), "")
		}

		for recoveryAttempt := 1; recoveryAttempt <= promotionRecoveryAttemptLimit; recoveryAttempt++ {
			current.PromotionBlockedCode = ""
			targetHead, err := missionGitOutput(ctx, configRoot, "rev-parse", current.TargetBranch)
			if err != nil {
				return Wrap(CodeInternal, fmt.Sprintf("resolve head for target branch %q", current.TargetBranch), err)
			}
			attempt := &PromotionAttempt{
				Seq:             attemptSeq + recoveryAttempt - 1,
				TS:              nowRFC3339(timeNow()),
				MissionRunID:    current.MissionRunID,
				TargetBranch:    current.TargetBranch,
				CandidateBranch: current.CandidateBranch,
				TargetHead:      strings.TrimSpace(targetHead),
				Strategy:        strategy,
				RecoveryAttempt: recoveryAttempt,
				RecoveryReason:  lastRetryReason,
			}
			result.Attempt = attempt
			if strings.TrimSpace(current.BaseHead) != attempt.TargetHead {
				attempt.BaseHeadBefore = strings.TrimSpace(current.BaseHead)
				reason, err := rebaseCandidateOntoTargetHead(ctx, cfg, snapshot, current, executionRoot, attempt.TargetHead, attempt)
				if err != nil {
					return Wrap(CodeInternal, "recover promotion rebase conflict", err)
				}
				if strings.TrimSpace(reason) != "" {
					return blocked(reason, schema.PromotionBlockedCodeRebaseConflict)
				}
				attempt.RebasedTargetHead = attempt.TargetHead
				executionVerification, err := missionpkg.RunGates(ctx, snapshot, executionRoot, missionpkg.GateDeps{
					Artifacts:            missionpkg.MissionRunGateArtifacts(executionRoot, current.MissionRunID, current.Phases, snapshot),
					EvaluatePrecondition: gatePreconditionEvaluator(cfg),
				})
				if err != nil {
					return blocked(fmt.Sprintf("post-rebase verification failed to execute: %v", err), schema.PromotionBlockedCodeVerificationFailure)
				}
				attempt.VerificationNotes = append(attempt.VerificationNotes, "execution re-verification after rebase")
				attempt.VerificationNotes = append(attempt.VerificationNotes, promotionVerificationNotes(executionVerification)...)
				if promotionHasBlockingGateFailure(executionVerification) {
					return blocked("post-rebase "+promotionVerificationBlockedReason(executionVerification), schema.PromotionBlockedCodeVerificationFailure)
				}
				current.BaseHead = attempt.TargetHead
				current.UpdatedAt = nowRFC3339(timeNow())
				if err := missionpkg.PersistMissionRunLocalFirstUnlocked(ctx, store, current, nil, missionpkg.ArtifactDeps{}); err != nil {
					return err
				}
				attempt.RecoveryAction = "rebase_and_reverify"
			}

			trialRoot := isolatedTrialMergeRoot(store, current.RepoID, current.MissionRunID, attempt.Seq)
			if err := EnsureDir(filepath.Dir(trialRoot), 0o700); err != nil {
				return err
			}
			if err := missionrun.WriteTrialWorktreeLease(trialRoot, missionrun.TrialWorktreeLease{
				MissionRunID: current.MissionRunID,
				Seq:          attempt.Seq,
				CreatedAt:    attempt.TS,
			}); err != nil {
				return err
			}
			if err := missionGitRun(ctx, configRoot, "worktree", "add", "--detach", "-q", trialRoot, attempt.TargetHead); err != nil {
				_, _ = missionrun.RemoveTrialWorktreeLease(trialRoot)
				return Wrap(CodeInternal, "create trial merge worktree", err)
			}
			if err := projectIsolatedDependencyPaths(executionRoot, trialRoot); err != nil {
				_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
				return Wrap(CodeInternal, "project isolated dependencies into trial worktree", err)
			}
			if err := materializeTrialMissionRuntimeProjection(ctx, store, current, trialRoot); err != nil {
				_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
				return err
			}

			var mergeArgs []string
			switch strategy {
			case schema.PromotionStrategyMerge:
				mergeArgs = []string{"merge", "--no-ff", "--no-commit", current.CandidateBranch}
			case schema.PromotionStrategySquash:
				mergeArgs = []string{"merge", "--squash", "--no-commit", current.CandidateBranch}
			case schema.PromotionStrategyFFOnly:
				mergeArgs = []string{"merge", "--ff-only", current.CandidateBranch}
			default:
				_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
				return Wrap(CodeConfigInvalid, fmt.Sprintf("unsupported promotion strategy %q", strategy), nil)
			}
			output, exitCode, err := missionGitOutputWithExitCode(ctx, trialRoot, mergeArgs...)
			if err != nil {
				_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
				return Wrap(CodeInternal, "run trial merge", err)
			}
			if exitCode != 0 {
				attempt.MergeSucceeded = false
				paths, pathErr := missionGitConflictPaths(ctx, trialRoot)
				if pathErr != nil {
					_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
					return Wrap(CodeInternal, "inspect promotion merge conflict", pathErr)
				}
				if len(paths) == 0 {
					_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
					return blocked(buildPromotionRawConflictReason("merge", current, output), schema.PromotionBlockedCodeMergeConflict)
				}
				resolved, reason, resolveErr := resolvePromotionConflictWithEvaluator(ctx, cfg, snapshot, current, trialRoot, "merge", output, paths, attempt)
				if resolveErr != nil {
					_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
					return Wrap(CodeInternal, "recover promotion merge conflict", resolveErr)
				}
				if !resolved {
					_, _ = removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
					return blocked(reason, schema.PromotionBlockedCodeMergeConflict)
				}
			}
			attempt.MergeSucceeded = true

			verificationResults, err := missionpkg.RunGates(ctx, snapshot, trialRoot, missionpkg.GateDeps{
				Artifacts:            missionpkg.MissionRunGateArtifacts(trialRoot, current.MissionRunID, current.Phases, snapshot),
				EvaluatePrecondition: gatePreconditionEvaluator(cfg),
			})
			removed, removeErr := removeMissionTrialWorktree(ctx, trialRoot, configRoot, store.Root(), current.RepoID)
			if removeErr == nil {
				result.TrialWorktreeRemoved = result.TrialWorktreeRemoved || removed
			}
			if err != nil {
				return blocked(fmt.Sprintf("integrated verification failed to execute: %v", err), schema.PromotionBlockedCodeVerificationFailure)
			}
			attempt.VerificationNotes = append(attempt.VerificationNotes, promotionVerificationNotes(verificationResults)...)
			_, verificationPassed := missionpkg.GatesSummary(verificationResults)
			attempt.VerificationPassed = verificationPassed
			if !verificationPassed && promotionHasBlockingGateFailure(verificationResults) {
				staticAction := staticPromotionGateFailureAction(verificationResults)
				if staticAction == schema.GateFailureRetry && recoveryAttempt < promotionRecoveryAttemptLimit {
					attempt.RecoveryAction = "retry_integrated_verification"
					attempt.RecoveryReason = "integrated_verification_retry"
					if err := appendMissionPromotionAttempt(store, current, attempt); err != nil {
						return err
					}
					lastRetryReason = attempt.RecoveryReason
					continue
				}
				reason := promotionVerificationBlockedReason(verificationResults)
				if staticAction == schema.GateFailureRetry {
					reason = evaluatePromotionVerificationFailure(ctx, cfg, snapshot, current, verificationResults, attempt)
					if strings.TrimSpace(reason) == "" && recoveryAttempt < promotionRecoveryAttemptLimit {
						attempt.RecoveryAction = "retry_integrated_verification"
						attempt.RecoveryReason = "integrated_verification_retry"
						if err := appendMissionPromotionAttempt(store, current, attempt); err != nil {
							return err
						}
						lastRetryReason = attempt.RecoveryReason
						continue
					}
				}
				if recoveryAttempt >= promotionRecoveryAttemptLimit && staticAction == schema.GateFailureRetry {
					reason = fmt.Sprintf("promotion recovery exhausted after %d attempts: %s", promotionRecoveryAttemptLimit, reason)
				}
				return blocked(reason, schema.PromotionBlockedCodeVerificationFailure)
			}

			ready, blockedCode, reason, err := sourceWorkspaceReadyForPromotion(ctx, configRoot, current.TargetBranch, current.MissionPath)
			if err != nil {
				return err
			}
			if !ready {
				current.PromotionBlockedCode = blockedCode
				return blocked(reason, blockedCode)
			}
			currentTargetHead, err := missionGitOutput(ctx, configRoot, "rev-parse", current.TargetBranch)
			if err != nil {
				return Wrap(CodeInternal, fmt.Sprintf("resolve latest head for target branch %q", current.TargetBranch), err)
			}
			if strings.TrimSpace(currentTargetHead) != attempt.TargetHead {
				attempt.RecoveryAction = "retry_target_head_drift"
				attempt.RecoveryReason = "target_head_drift"
				if recoveryAttempt >= promotionRecoveryAttemptLimit {
					return blocked(fmt.Sprintf("promotion recovery exhausted after %d attempts: target branch %q kept moving during promotion", promotionRecoveryAttemptLimit, current.TargetBranch), schema.PromotionBlockedCodeTargetHeadDrift)
				}
				if err := appendMissionPromotionAttempt(store, current, attempt); err != nil {
					return err
				}
				lastRetryReason = attempt.RecoveryReason
				continue
			}

			finalCommit, err := finalizePromotion(ctx, configRoot, current, strategy)
			if err != nil {
				return blocked(promotionReason(err), "")
			}
			attempt.FinalCommit = strings.TrimSpace(finalCommit)
			current.PromotionStatus = schema.PromotionPromoted
			current.PromotionBlockedCode = ""
			current.PromotionBlockedReason = ""
			current.PromotedAt = nowRFC3339(timeNow())
			current.UpdatedAt = current.PromotedAt
			if err := updateMissionRunPromotionState(ctx, store, current, attempt); err != nil {
				return err
			}
			result.MissionRun = current
			result.Attempt = attempt
			return nil
		}
		return blocked(fmt.Sprintf("promotion recovery exhausted after %d attempts", promotionRecoveryAttemptLimit), "")
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func missionWorktreeListed(ctx context.Context, workspaceRoot, targetRoot string) (bool, error) {
	targetRoot = strings.TrimSpace(targetRoot)
	if targetRoot == "" {
		return false, nil
	}
	targetResolved, err := RealPath(targetRoot)
	if err != nil {
		targetResolved = filepath.Clean(targetRoot)
	}
	output, err := missionGitOutput(ctx, workspaceRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "worktree ") {
			continue
		}
		candidate := strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
		if candidate == "" {
			continue
		}
		candidateResolved, err := RealPath(candidate)
		if err != nil {
			candidateResolved = filepath.Clean(candidate)
		}
		if candidateResolved == targetResolved {
			return true, nil
		}
	}
	return false, nil
}

func removeMissionExecutionWorktree(ctx context.Context, executionRoot, configRoot string) (bool, error) {
	executionRoot = strings.TrimSpace(executionRoot)
	configRoot = strings.TrimSpace(configRoot)
	if executionRoot == "" || configRoot == "" {
		return false, nil
	}
	if executionRoot == configRoot {
		return false, Wrap(CodeConfigInvalid, "refusing to remove the source workspace as an execution worktree", nil)
	}
	listed, err := missionWorktreeListed(ctx, configRoot, executionRoot)
	if err != nil {
		return false, err
	}
	if listed {
		if err := missionGitRun(ctx, configRoot, "worktree", "remove", "--force", executionRoot); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func removeMissionTrialWorktree(ctx context.Context, trialRoot, configRoot, storeRoot, repoID string) (bool, error) {
	trialRoot = strings.TrimSpace(trialRoot)
	if trialRoot == "" {
		return false, nil
	}
	managedRoot := filepath.Join(strings.TrimSpace(storeRoot), "trial-worktrees", repopath.Segment(repoID))
	if managedRoot == "" {
		return false, Wrap(CodeConfigInvalid, "trial worktree cleanup requires a managed store root", nil)
	}
	rel, err := filepath.Rel(managedRoot, trialRoot)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, Wrap(CodeConfigInvalid, "refusing to remove a trial worktree outside the managed trial-worktrees root", err)
	}
	removed, err := removeMissionExecutionWorktree(ctx, trialRoot, configRoot)
	if err != nil {
		return false, err
	}
	if removed {
		removedLease, err := missionrun.RemoveTrialWorktreeLease(trialRoot)
		if err != nil {
			return false, err
		}
		return removed || removedLease, nil
	}
	if _, err := os.Stat(trialRoot); os.IsNotExist(err) {
		removedLease, leaseErr := missionrun.RemoveTrialWorktreeLease(trialRoot)
		if leaseErr != nil {
			return false, leaseErr
		}
		return removedLease, nil
	} else if err != nil {
		return false, err
	}
	if err := os.RemoveAll(trialRoot); err != nil {
		return false, err
	}
	removedLease, err := missionrun.RemoveTrialWorktreeLease(trialRoot)
	if err != nil {
		return false, err
	}
	if removedLease {
		return true, nil
	}
	return true, nil
}

func deleteMissionCandidateBranch(ctx context.Context, configRoot, branch string) (bool, error) {
	configRoot = strings.TrimSpace(configRoot)
	branch = strings.TrimSpace(branch)
	if configRoot == "" || branch == "" {
		return false, nil
	}
	if err := missionGitRun(ctx, configRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		return false, nil
	}
	if err := missionGitRun(ctx, configRoot, "branch", "-D", branch); err != nil {
		return false, Wrap(CodeInternal, fmt.Sprintf("delete candidate branch %q", branch), err)
	}
	return true, nil
}

func discardMissionRun(ctx context.Context, store *Store, missionRun *MissionRun, deleteBranch bool) (*missionDiscardResult, error) {
	if err := missionDiscardAllowed(missionRun); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, Wrap(CodeInternal, "missing store for mission discard", nil)
	}

	result := &missionDiscardResult{}
	err := store.WithMissionRunLock(missionRun.WorkspaceID, missionRun.MissionRunID, func() error {
		current, err := store.GetMissionRun(ctx, missionRun.MissionRunID)
		if err != nil {
			return err
		}
		if err := missionDiscardAllowed(current); err != nil {
			return err
		}
		worktreeRemoved, err := removeMissionExecutionWorktree(ctx, missionRunExecutionRoot(current), missionRunConfigRoot(current))
		if err != nil {
			return err
		}
		branchDeleted := false
		if deleteBranch && strings.TrimSpace(current.CandidateBranch) != "" {
			branchDeleted, err = deleteMissionCandidateBranch(ctx, missionRunConfigRoot(current), current.CandidateBranch)
			if err != nil {
				return err
			}
		}
		current.PromotionStatus = schema.PromotionDiscarded
		current.PromotionBlockedCode = ""
		current.PromotionBlockedReason = ""
		current.SupervisorPID = 0
		current.PendingAction = ""
		current.PendingFeedback = ""
		current.UpdatedAt = nowRFC3339(timeNow())
		if err := missionpkg.PersistMissionRunLocalFirstUnlocked(ctx, store, current, nil, missionpkg.ArtifactDeps{}); err != nil {
			return err
		}
		result.MissionRun = current
		result.WorktreeRemoved = worktreeRemoved
		result.BranchDeleted = branchDeleted
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
