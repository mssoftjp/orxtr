package missionrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/repopath"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const DefaultMaxExecutionWorktreesPerRepo = 3
const DefaultTrialWorktreeLeaseTTL = 2 * time.Hour

const (
	WorktreeStateActive          = "active"
	WorktreeStateRetained        = "retained"
	WorktreeStateCleanupEligible = "cleanup_eligible"
	WorktreeStateMissing         = "missing"
	WorktreeStateOrphan          = "orphan"
)

type WorktreeLifecyclePolicy struct {
	Now                   time.Time
	Retention             time.Duration
	TrialLeaseTTL         time.Duration
	MaxExecutionWorktrees int
}

type RepoWorktreeInventory struct {
	RepoID                 string
	ExecutionWorktrees     []ManagedWorktreeRecord
	TrialWorktrees         []ManagedWorktreeRecord
	ExecutionWorktreeCount int
}

type ManagedWorktreeRecord struct {
	Kind         string
	Path         string
	State        string
	MissionRunID string
	Present      bool
	Owned        bool
}

type TrialWorktreeLease struct {
	MissionRunID string `json:"mission_run_id,omitempty"`
	Seq          int    `json:"seq,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
}

type SweepPlan struct {
	Inventory             RepoWorktreeInventory
	ExecutionCleanupPaths []string
	TrialCleanupPaths     []string
}

func DefaultWorktreeLifecyclePolicy(now time.Time, retentionDays int) WorktreeLifecyclePolicy {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if retentionDays < 0 {
		retentionDays = 0
	}
	return WorktreeLifecyclePolicy{
		Now:                   now.UTC(),
		Retention:             time.Duration(retentionDays) * 24 * time.Hour,
		TrialLeaseTTL:         DefaultTrialWorktreeLeaseTTL,
		MaxExecutionWorktrees: DefaultMaxExecutionWorktreesPerRepo,
	}
}

func BuildRepoWorktreeInventory(storeRoot, repoID string, missionRuns []*schema.MissionRun, policy WorktreeLifecyclePolicy) (RepoWorktreeInventory, error) {
	inventory := RepoWorktreeInventory{RepoID: strings.TrimSpace(repoID)}
	if strings.TrimSpace(storeRoot) == "" {
		return inventory, nil
	}
	ownedExecution := make(map[string]*schema.MissionRun)
	knownMissionRuns := make(map[string]struct{}, len(missionRuns))
	for _, missionRun := range missionRuns {
		if missionRun == nil {
			continue
		}
		knownMissionRuns[strings.TrimSpace(missionRun.MissionRunID)] = struct{}{}
		path := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
		if path == "" || path == strings.TrimSpace(missionRun.SourceWorkspaceRoot) {
			continue
		}
		present := pathExists(path)
		state := DeriveExecutionWorktreeState(missionRun, present, policy)
		record := ManagedWorktreeRecord{
			Kind:         "execution",
			Path:         path,
			State:        state,
			MissionRunID: strings.TrimSpace(missionRun.MissionRunID),
			Present:      present,
			Owned:        true,
		}
		inventory.ExecutionWorktrees = append(inventory.ExecutionWorktrees, record)
		ownedExecution[filepath.Clean(path)] = missionRun
		if present && state != WorktreeStateCleanupEligible {
			inventory.ExecutionWorktreeCount++
		}
	}
	execRoot := filepath.Join(storeRoot, "worktrees", repopath.Segment(repoID))
	execEntries, err := os.ReadDir(execRoot)
	if err != nil && !os.IsNotExist(err) {
		return RepoWorktreeInventory{}, err
	}
	for _, entry := range execEntries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(execRoot, entry.Name())
		if _, ok := ownedExecution[filepath.Clean(path)]; ok {
			continue
		}
		inventory.ExecutionWorktrees = append(inventory.ExecutionWorktrees, ManagedWorktreeRecord{
			Kind:    "execution",
			Path:    path,
			State:   WorktreeStateOrphan,
			Present: true,
		})
	}

	trialRoot := filepath.Join(storeRoot, "trial-worktrees", repopath.Segment(repoID))
	trialEntries, err := os.ReadDir(trialRoot)
	if err != nil && !os.IsNotExist(err) {
		return RepoWorktreeInventory{}, err
	}
	for _, entry := range trialEntries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(trialRoot, entry.Name())
		lease, err := ReadTrialWorktreeLease(path)
		if err != nil {
			return RepoWorktreeInventory{}, err
		}
		inventory.TrialWorktrees = append(inventory.TrialWorktrees, ManagedWorktreeRecord{
			Kind:         "trial",
			Path:         path,
			State:        DeriveTrialWorktreeState(true, lease, policy),
			MissionRunID: inferTrialMissionRunID(entry.Name(), knownMissionRuns, lease),
			Present:      true,
			Owned:        lease != nil,
		})
	}

	sortManagedWorktrees(inventory.ExecutionWorktrees)
	sortManagedWorktrees(inventory.TrialWorktrees)
	return inventory, nil
}

func PlanRepoWorktreeSweep(storeRoot, repoID string, missionRuns []*schema.MissionRun, policy WorktreeLifecyclePolicy) (SweepPlan, error) {
	inventory, err := BuildRepoWorktreeInventory(storeRoot, repoID, missionRuns, policy)
	if err != nil {
		return SweepPlan{}, err
	}
	plan := SweepPlan{Inventory: inventory}
	for _, worktree := range inventory.ExecutionWorktrees {
		if worktree.Owned && worktree.Present && worktree.State == WorktreeStateCleanupEligible {
			plan.ExecutionCleanupPaths = append(plan.ExecutionCleanupPaths, worktree.Path)
		}
	}
	for _, worktree := range inventory.TrialWorktrees {
		if worktree.Present && (worktree.State == WorktreeStateOrphan || worktree.State == WorktreeStateCleanupEligible) {
			plan.TrialCleanupPaths = append(plan.TrialCleanupPaths, worktree.Path)
		}
	}
	return plan, nil
}

func DeriveExecutionWorktreeState(missionRun *schema.MissionRun, present bool, policy WorktreeLifecyclePolicy) string {
	if missionRun == nil {
		return ""
	}
	if shouldRetainAsActive(missionRun.Status) {
		if present {
			return WorktreeStateActive
		}
		return WorktreeStateMissing
	}
	if cleanupEligiblePromotionStatus(missionRun.PromotionStatus) && pastRetentionCutoff(missionRun, policy) {
		if !present {
			return WorktreeStateMissing
		}
		return WorktreeStateCleanupEligible
	}
	if present {
		return WorktreeStateRetained
	}
	return WorktreeStateMissing
}

func DeriveTrialWorktreeState(present bool, lease *TrialWorktreeLease, policy WorktreeLifecyclePolicy) string {
	if !present {
		return WorktreeStateMissing
	}
	if lease == nil {
		return WorktreeStateOrphan
	}
	if trialLeaseActive(lease, policy) {
		return WorktreeStateActive
	}
	return WorktreeStateCleanupEligible
}

func shouldRetainAsActive(status string) bool {
	switch strings.TrimSpace(status) {
	case schema.MissionRunRunning,
		schema.MissionRunPausedApproval,
		schema.MissionRunPausedFindingsRouting,
		schema.MissionRunPausedFailure,
		schema.MissionRunPausedCheckpoint,
		schema.MissionRunPausedDrift:
		return true
	default:
		return false
	}
}

func cleanupEligiblePromotionStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case schema.PromotionPromoted, schema.PromotionDiscarded:
		return true
	default:
		return false
	}
}

func pastRetentionCutoff(missionRun *schema.MissionRun, policy WorktreeLifecyclePolicy) bool {
	if missionRun == nil {
		return false
	}
	if policy.Retention <= 0 {
		return true
	}
	if policy.Now.IsZero() {
		return false
	}
	ref := cleanupReferenceTime(missionRun)
	if ref.IsZero() {
		return false
	}
	return !ref.Add(policy.Retention).After(policy.Now)
}

func cleanupReferenceTime(missionRun *schema.MissionRun) time.Time {
	if missionRun == nil {
		return time.Time{}
	}
	switch strings.TrimSpace(missionRun.PromotionStatus) {
	case schema.PromotionPromoted:
		if ts := missionRunUpdatedAtString(missionRun.PromotedAt); !ts.IsZero() {
			return ts
		}
	}
	if ts := missionRunUpdatedAtString(missionRun.CompletedAt); !ts.IsZero() {
		return ts
	}
	return missionRunUpdatedAt(missionRun)
}

func inferTrialMissionRunID(name string, knownMissionRuns map[string]struct{}, lease *TrialWorktreeLease) string {
	if lease != nil && strings.TrimSpace(lease.MissionRunID) != "" {
		return strings.TrimSpace(lease.MissionRunID)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	for missionRunID := range knownMissionRuns {
		if missionRunID != "" && strings.HasPrefix(name, missionRunID+"-") {
			return missionRunID
		}
	}
	return ""
}

func sortManagedWorktrees(worktrees []ManagedWorktreeRecord) {
	sort.SliceStable(worktrees, func(i, j int) bool {
		if worktrees[i].State != worktrees[j].State {
			return worktrees[i].State < worktrees[j].State
		}
		return worktrees[i].Path < worktrees[j].Path
	})
}

func pathExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func TrialWorktreeLeasePath(trialRoot string) string {
	trialRoot = strings.TrimSpace(trialRoot)
	if trialRoot == "" {
		return ""
	}
	return trialRoot + ".lease.json"
}

func ReadTrialWorktreeLease(trialRoot string) (*TrialWorktreeLease, error) {
	leasePath := TrialWorktreeLeasePath(trialRoot)
	if leasePath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(leasePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var lease TrialWorktreeLease
	if err := json.Unmarshal(data, &lease); err != nil {
		return nil, err
	}
	lease.MissionRunID = strings.TrimSpace(lease.MissionRunID)
	lease.CreatedAt = strings.TrimSpace(lease.CreatedAt)
	return &lease, nil
}

func WriteTrialWorktreeLease(trialRoot string, lease TrialWorktreeLease) error {
	leasePath := TrialWorktreeLeasePath(trialRoot)
	if leasePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(leasePath), 0o700); err != nil {
		return err
	}
	lease.MissionRunID = strings.TrimSpace(lease.MissionRunID)
	lease.CreatedAt = strings.TrimSpace(lease.CreatedAt)
	data, err := json.MarshalIndent(lease, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(leasePath, append(data, '\n'), 0o600)
}

func RemoveTrialWorktreeLease(trialRoot string) (bool, error) {
	leasePath := TrialWorktreeLeasePath(trialRoot)
	if leasePath == "" {
		return false, nil
	}
	if err := os.Remove(leasePath); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func trialLeaseActive(lease *TrialWorktreeLease, policy WorktreeLifecyclePolicy) bool {
	if lease == nil {
		return false
	}
	if policy.TrialLeaseTTL <= 0 {
		return true
	}
	createdAt := missionRunUpdatedAtString(lease.CreatedAt)
	if createdAt.IsZero() || policy.Now.IsZero() {
		return false
	}
	return createdAt.Add(policy.TrialLeaseTTL).After(policy.Now)
}
