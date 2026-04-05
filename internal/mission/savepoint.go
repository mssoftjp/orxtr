package mission

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/pathpolicy"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

const SavepointReasonAcceptedPhase = "accepted_phase_boundary"

type savepointGitResult struct {
	Commit        string
	CreatedCommit bool
	IncludedPaths []string
	ExcludedPaths []string
}

type savepointStatusEntry struct {
	Paths []string
}

type savepointHistoryEntry struct {
	Commit  string
	Subject string
}

func MissionHasSavepoints(m *schema.Mission) bool {
	if m == nil {
		return false
	}
	for _, phase := range m.Phases {
		if phase.Savepoint {
			return true
		}
	}
	return false
}

func ValidateSavepointPhase(phase schema.Phase, path string) error {
	message := strings.TrimSpace(phase.SavepointMessage)
	if phase.SavepointAutoAccept != nil && !phase.Savepoint {
		return errs.Wrap(errs.CodeConfigInvalid, path+".savepoint_auto_accept is only valid when savepoint=true", nil)
	}
	if message != "" && !phase.Savepoint {
		return errs.Wrap(errs.CodeConfigInvalid, path+".savepoint_message is only valid when savepoint=true", nil)
	}
	if phase.SavepointMessage != "" && message == "" {
		return errs.Wrap(errs.CodeConfigInvalid, path+".savepoint_message must not be blank", nil)
	}
	return nil
}

func ResolveSavepointIdentity(ctx context.Context, workspaceRoot string) (*schema.SavepointIdentity, error) {
	name, err := gitOutput(ctx, workspaceRoot, "config", "--get", "user.name")
	if err != nil || strings.TrimSpace(name) == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "savepoints require git user.name in the execution worktree", err)
	}
	email, err := gitOutput(ctx, workspaceRoot, "config", "--get", "user.email")
	if err != nil || strings.TrimSpace(email) == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "savepoints require git user.email in the execution worktree", err)
	}
	return &schema.SavepointIdentity{
		Name:  strings.TrimSpace(name),
		Email: strings.TrimSpace(email),
	}, nil
}

func PreflightMissionSavepoints(ctx context.Context, m *schema.Mission, workspace schema.WorkspaceInfo, isolationMode, candidateBranch string) (*schema.SavepointIdentity, error) {
	if !MissionHasSavepoints(m) {
		return nil, nil
	}
	if strings.TrimSpace(isolationMode) != schema.IsolationWorktree {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "savepoints require --isolation worktree", nil)
	}
	if !workspace.IsGitRepo {
		return nil, errs.Wrap(errs.CodeGitRequired, "savepoints require a git-backed execution worktree", nil)
	}
	if strings.TrimSpace(candidateBranch) == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "savepoints require a candidate branch", nil)
	}
	currentBranch, err := gitOutput(ctx, workspace.WorkspaceRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "savepoints require the execution worktree to be on the candidate branch", err)
	}
	if strings.TrimSpace(currentBranch) != strings.TrimSpace(candidateBranch) {
		return nil, errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("savepoints require candidate branch %q in the execution worktree", strings.TrimSpace(candidateBranch)), nil)
	}
	return ResolveSavepointIdentity(ctx, workspace.WorkspaceRoot)
}

func MaybeCreatePhaseSavepoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseDef schema.Phase, phaseIndex int, runID string, now time.Time, deps ArtifactDeps) error {
	pending, err := beginPhaseSavepoint(ctx, store, missionRun, phaseDef, phaseIndex, runID, now, deps)
	if err != nil || pending == nil {
		return err
	}
	return resolvePendingSavepoint(ctx, store, missionRun, pending, now, deps)
}

func ResumePendingSavepoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, now time.Time, deps ArtifactDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	pending := missionRun.PendingSavepoint
	if pending == nil {
		loaded, err := ReadPendingSavepointLocalFirst(store, missionRun)
		if err != nil {
			return err
		}
		pending = loaded
	}
	if pending == nil {
		return errs.Wrap(errs.CodeConfigInvalid, "paused savepoint mission is missing pending savepoint state", nil)
	}
	missionRun.PendingSavepoint = pending
	return resolvePendingSavepoint(ctx, store, missionRun, pending, now, deps)
}

func beginPhaseSavepoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseDef schema.Phase, phaseIndex int, runID string, now time.Time, deps ArtifactDeps) (*schema.PendingSavepointRecord, error) {
	if store == nil || missionRun == nil || !phaseDef.Savepoint {
		return nil, nil
	}
	if strings.TrimSpace(missionRun.IsolationMode) != schema.IsolationWorktree {
		return nil, nil
	}
	seq := missionRun.SavepointSeq + 1
	attemptID := savepointAttemptID(missionRun.MissionRunID, seq)
	messageSuffix := strings.TrimSpace(phaseDef.SavepointMessage)
	pending := &schema.PendingSavepointRecord{
		Seq:             seq,
		AttemptID:       attemptID,
		TS:              schema.NowRFC3339(now),
		MissionRunID:    missionRun.MissionRunID,
		PhaseIndex:      phaseIndex,
		PhaseName:       phaseDef.Name,
		RunID:           strings.TrimSpace(runID),
		Reason:          SavepointReasonAcceptedPhase,
		Message:         savepointCommitMessage(missionRun.MissionRunID, seq, attemptID, phaseDef.Name, messageSuffix),
		MessageSuffix:   messageSuffix,
		CandidateBranch: strings.TrimSpace(missionRun.CandidateBranch),
	}
	missionRun.SavepointSeq = seq
	missionRun.PendingSavepoint = pending
	missionRun.UpdatedAt = pending.TS
	if err := PersistMissionRunLocalFirst(ctx, store, missionRun, nil, deps); err != nil {
		return nil, err
	}
	if err := WritePendingSavepointLocalFirst(store, missionRun, pending, nil, deps); err != nil {
		return nil, err
	}
	return pending, nil
}

func resolvePendingSavepoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, pending *schema.PendingSavepointRecord, now time.Time, deps ArtifactDeps) error {
	if store == nil || missionRun == nil || pending == nil {
		return nil
	}
	if !pending.GitResolved {
		message := pendingSavepointMessage(pending)
		pending.Message = message
		result, err := executeSavepointGit(ctx, missionRunExecutionRoot(missionRun), missionRun.MissionPath, missionRun.CandidateBranch, missionRun.SavepointIdentity, message)
		if err != nil {
			return err
		}

		pending.GitResolved = true
		pending.Commit = result.Commit
		pending.CreatedCommit = result.CreatedCommit
		pending.IncludedPaths = append([]string(nil), result.IncludedPaths...)
		pending.ExcludedPaths = append([]string(nil), result.ExcludedPaths...)
		missionRun.PendingSavepoint = pending
		missionRun.UpdatedAt = schema.NowRFC3339(now)
		if err := PersistMissionRunLocalFirst(ctx, store, missionRun, nil, deps); err != nil {
			return err
		}
		if err := WritePendingSavepointLocalFirst(store, missionRun, pending, nil, deps); err != nil {
			return err
		}
	}

	record := schema.SavepointRecord{
		Seq:           pending.Seq,
		AttemptID:     pending.AttemptID,
		TS:            schema.NowRFC3339(now),
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    pending.PhaseIndex,
		PhaseName:     pending.PhaseName,
		RunID:         strings.TrimSpace(pending.RunID),
		Reason:        pending.Reason,
		Message:       pendingSavepointMessage(pending),
		MessageSuffix: pending.MessageSuffix,
		Commit:        pending.Commit,
		CreatedCommit: pending.CreatedCommit,
		IncludedPaths: append([]string(nil), pending.IncludedPaths...),
		ExcludedPaths: append([]string(nil), pending.ExcludedPaths...),
	}
	exists, err := savepointRecordExistsLocalFirst(store, missionRun, pending.AttemptID)
	if err != nil {
		return err
	}
	if !exists {
		if err := AppendSavepointLocalFirst(store, missionRun, record, nil, deps); err != nil {
			return err
		}
	}

	missionRun.PendingSavepoint = nil
	missionRun.UpdatedAt = schema.NowRFC3339(now)
	if err := PersistMissionRunLocalFirst(ctx, store, missionRun, nil, deps); err != nil {
		return err
	}
	return WritePendingSavepointLocalFirst(store, missionRun, nil, nil, deps)
}

func ClearPendingSavepoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, now time.Time, deps ArtifactDeps) error {
	if store == nil || missionRun == nil {
		return nil
	}
	missionRun.PendingSavepoint = nil
	missionRun.UpdatedAt = schema.NowRFC3339(now)
	if err := PersistMissionRunLocalFirst(ctx, store, missionRun, nil, deps); err != nil {
		return err
	}
	return WritePendingSavepointLocalFirst(store, missionRun, nil, nil, deps)
}

func savepointRecordExistsLocalFirst(store *storepkg.Store, missionRun *schema.MissionRun, attemptID string) (bool, error) {
	records, err := ReadWorkspaceLocalSavepoints(missionRun)
	if err != nil {
		return false, err
	}
	if len(records) == 0 && store != nil && missionRun != nil {
		records, err = ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
		if err != nil {
			return false, err
		}
	}
	return savepointRecordExistsInRecords(records, attemptID), nil
}

func savepointRecordExistsInRecords(records []schema.SavepointRecord, attemptID string) bool {
	for _, record := range records {
		if strings.TrimSpace(record.AttemptID) == strings.TrimSpace(attemptID) {
			return true
		}
	}
	return false
}

func savepointAttemptID(missionRunID string, seq int) string {
	missionRunID = strings.TrimSpace(missionRunID)
	if missionRunID == "" {
		return fmt.Sprintf("sp_%03d", seq)
	}
	return fmt.Sprintf("sp_%s_%03d", missionRunID, seq)
}

func missionRunExecutionRoot(missionRun *schema.MissionRun) string {
	if missionRun == nil {
		return ""
	}
	if root := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot); root != "" {
		return root
	}
	return strings.TrimSpace(missionRun.WorkspaceRoot)
}

func savepointCommitMessage(missionRunID string, seq int, attemptID, phaseName, messageSuffix string) string {
	message := fmt.Sprintf("orxtr mission %s: savepoint #%d [%s] after phase %q", strings.TrimSpace(missionRunID), seq, strings.TrimSpace(attemptID), phaseName)
	if extra := strings.TrimSpace(messageSuffix); extra != "" {
		return message + " - " + extra
	}
	return message
}

func pendingSavepointMessage(pending *schema.PendingSavepointRecord) string {
	if pending == nil {
		return ""
	}
	if message := strings.TrimSpace(pending.Message); message != "" {
		return message
	}
	return savepointCommitMessage(pending.MissionRunID, pending.Seq, pending.AttemptID, pending.PhaseName, pending.MessageSuffix)
}

func executeSavepointGit(ctx context.Context, workspaceRoot, missionPath, candidateBranch string, identity *schema.SavepointIdentity, message string) (*savepointGitResult, error) {
	if workspaceRoot == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "savepoints require an execution worktree", nil)
	}
	currentBranch, err := gitOutput(ctx, workspaceRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "savepoint execution requires an attached branch", err)
	}
	if strings.TrimSpace(currentBranch) != strings.TrimSpace(candidateBranch) {
		return nil, errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("savepoint execution requires candidate branch %q", strings.TrimSpace(candidateBranch)), nil)
	}
	if err := ensureSafeGitState(ctx, workspaceRoot); err != nil {
		return nil, err
	}
	if existing, err := existingSavepointCommit(ctx, workspaceRoot, message); err != nil {
		return nil, err
	} else if existing != nil {
		return existing, nil
	}
	entries, err := gitStatusEntries(ctx, workspaceRoot)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "inspect savepoint status", err)
	}
	included, excluded := savepointPathsByRelevance(workspaceRoot, missionPath, entries)
	if err := gitRun(ctx, workspaceRoot, nil, "reset", "-q", "HEAD", "--", "."); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "normalize savepoint index", err)
	}
	if len(included) > 0 {
		args := append([]string{"add", "-A", "--"}, included...)
		if err := gitRun(ctx, workspaceRoot, nil, args...); err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "stage savepoint paths", err)
		}
	}
	_, exitCode, err := gitOutputWithExitCode(ctx, workspaceRoot, "diff", "--cached", "--quiet")
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "inspect staged savepoint diff", err)
	}
	if exitCode == 0 {
		head, err := gitOutput(ctx, workspaceRoot, "rev-parse", "HEAD")
		if err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "resolve savepoint head", err)
		}
		return &savepointGitResult{
			Commit:        strings.TrimSpace(head),
			CreatedCommit: false,
			IncludedPaths: included,
			ExcludedPaths: excluded,
		}, nil
	}
	env := []string(nil)
	if identity != nil {
		env = append(env,
			"GIT_AUTHOR_NAME="+strings.TrimSpace(identity.Name),
			"GIT_AUTHOR_EMAIL="+strings.TrimSpace(identity.Email),
			"GIT_COMMITTER_NAME="+strings.TrimSpace(identity.Name),
			"GIT_COMMITTER_EMAIL="+strings.TrimSpace(identity.Email),
		)
	}
	if err := gitRun(ctx, workspaceRoot, env, "commit", "-q", "-m", message); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "create savepoint commit", err)
	}
	head, err := gitOutput(ctx, workspaceRoot, "rev-parse", "HEAD")
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "resolve savepoint commit", err)
	}
	return &savepointGitResult{
		Commit:        strings.TrimSpace(head),
		CreatedCommit: true,
		IncludedPaths: included,
		ExcludedPaths: excluded,
	}, nil
}

func existingSavepointCommit(ctx context.Context, workspaceRoot, message string) (*savepointGitResult, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return nil, nil
	}
	history, err := gitSavepointHistory(ctx, workspaceRoot)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "inspect existing savepoint commit", err)
	}
	commit := ""
	for _, entry := range history {
		if entry.Subject == message {
			commit = entry.Commit
			break
		}
	}
	if commit == "" {
		return nil, nil
	}
	paths, err := gitOutput(ctx, workspaceRoot, "diff-tree", "--no-commit-id", "--name-only", "-r", commit)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "inspect existing savepoint paths", err)
	}
	return &savepointGitResult{
		Commit:        commit,
		CreatedCommit: true,
		IncludedPaths: splitNonEmptyLines(paths),
	}, nil
}

func splitNonEmptyLines(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	lines := strings.Split(value, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

func savepointPathsByRelevance(workspaceRoot, missionPath string, entries []savepointStatusEntry) (included []string, excluded []string) {
	policy := pathpolicy.Policy{WorkspaceRoot: workspaceRoot, MissionPath: missionPath}
	seenIncluded := map[string]struct{}{}
	seenExcluded := map[string]struct{}{}
	for _, entry := range entries {
		for _, candidate := range entry.Paths {
			candidate = filepath.ToSlash(strings.TrimSpace(candidate))
			if candidate == "" {
				continue
			}
			target := &excluded
			seen := seenExcluded
			if policy.IncludeInMissionPromotionInWorkspace(candidate) {
				target = &included
				seen = seenIncluded
			}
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

func ensureSafeGitState(ctx context.Context, workspaceRoot string) error {
	for _, state := range []struct {
		label string
		path  string
	}{
		{label: "merge", path: "MERGE_HEAD"},
		{label: "cherry-pick", path: "CHERRY_PICK_HEAD"},
		{label: "revert", path: "REVERT_HEAD"},
		{label: "rebase", path: "rebase-merge"},
		{label: "rebase", path: "rebase-apply"},
	} {
		gitPath, err := gitOutput(ctx, workspaceRoot, "rev-parse", "--git-path", state.path)
		if err != nil {
			return errs.Wrap(errs.CodeInternal, "inspect git state", err)
		}
		if _, err := os.Stat(strings.TrimSpace(gitPath)); err == nil {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("savepoints cannot run while a git %s is in progress", state.label), nil)
		} else if !os.IsNotExist(err) {
			return errs.Wrap(errs.CodeInternal, "inspect git state", err)
		}
	}
	unmerged, err := gitOutput(ctx, workspaceRoot, "ls-files", "-u")
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "inspect unmerged git paths", err)
	}
	if strings.TrimSpace(unmerged) != "" {
		return errs.Wrap(errs.CodeConfigInvalid, "savepoints cannot run with unmerged git paths", nil)
	}
	return nil
}

func gitStatusEntries(ctx context.Context, workspaceRoot string) ([]savepointStatusEntry, error) {
	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain", "--untracked-files=normal")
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
	entries := make([]savepointStatusEntry, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" || len(line) < 4 {
			continue
		}
		parts := strings.Split(strings.TrimSpace(line[3:]), " -> ")
		paths := make([]string, 0, len(parts))
		for _, part := range parts {
			part = filepath.ToSlash(strings.Trim(strings.TrimSpace(part), `"`))
			if part == "" {
				continue
			}
			paths = append(paths, part)
		}
		if len(paths) == 0 {
			continue
		}
		entries = append(entries, savepointStatusEntry{Paths: paths})
	}
	return entries, nil
}

func gitSavepointHistory(ctx context.Context, workspaceRoot string) ([]savepointHistoryEntry, error) {
	output, err := gitOutput(ctx, workspaceRoot, "log", "--format=%H%x00%s", "HEAD")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(output) == "" {
		return nil, nil
	}
	lines := strings.Split(output, "\n")
	entries := make([]savepointHistoryEntry, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x00", 2)
		if len(parts) != 2 {
			continue
		}
		commit := strings.TrimSpace(parts[0])
		subject := strings.TrimSpace(parts[1])
		if commit == "" || subject == "" {
			continue
		}
		entries = append(entries, savepointHistoryEntry{Commit: commit, Subject: subject})
	}
	return entries, nil
}

func gitOutputWithExitCode(ctx context.Context, workspaceRoot string, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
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

func gitOutput(ctx context.Context, workspaceRoot string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = workspaceRoot
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gitRun(ctx context.Context, workspaceRoot string, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = workspaceRoot
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, message)
	}
	return nil
}
