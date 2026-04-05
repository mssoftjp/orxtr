package phase

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/live"
	"github.com/mssoftjp/orxtr/internal/mission"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func resolveCheckpointPolicy(m *schema.Mission, phase schema.Phase) *schema.CheckpointPolicy {
	if phase.Checkpoint != nil {
		return phase.Checkpoint
	}
	if m != nil {
		return m.Checkpoint
	}
	return nil
}

func missionHasCheckpointPolicy(m *schema.Mission) bool {
	if m == nil {
		return false
	}
	if m.Checkpoint != nil {
		return true
	}
	for _, phase := range m.Phases {
		if phase.Checkpoint != nil {
			return true
		}
	}
	return false
}

func checkpointLogPath(store *storepkg.Store, missionRun *schema.MissionRun) string {
	if missionRun == nil {
		return ""
	}
	workspaceRoot := strings.TrimSpace(missionRun.ExecutionWorkspaceRoot)
	if workspaceRoot == "" {
		workspaceRoot = strings.TrimSpace(missionRun.WorkspaceRoot)
	}
	if workspaceRoot != "" {
		return mission.WorkspaceMissionCheckpointLogPath(workspaceRoot, missionRun.MissionRunID)
	}
	if store == nil {
		return ""
	}
	return rundir.CheckpointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
}

func countTurnsInPhase(ctx context.Context, store *storepkg.Store, run *schema.RunRecord) (int, error) {
	if run == nil {
		return 0, nil
	}
	total := 0
	for current := run; current != nil; {
		total += current.TurnCount
		parentID := strings.TrimSpace(current.ContinueOfRunID)
		if parentID == "" {
			break
		}
		parent, err := store.GetRun(ctx, parentID)
		if err != nil {
			return 0, err
		}
		if parent.MissionRunID != run.MissionRunID || parent.PhaseIndex != run.PhaseIndex {
			break
		}
		current = parent
	}
	return total, nil
}

func evaluateCheckpoint(run *schema.RunRecord, policy *schema.CheckpointPolicy, turnCount int) (bool, string) {
	if run == nil || policy == nil {
		return false, ""
	}
	if !live.IsDone(run) {
		if policy.OnMaxTurns > 0 && turnCount >= policy.OnMaxTurns {
			return true, fmt.Sprintf("max_turns_reached:%d", turnCount)
		}
		if policy.EveryNTurns > 0 && turnCount > 0 && turnCount%policy.EveryNTurns == 0 {
			return true, fmt.Sprintf("turn_interval:%d", turnCount)
		}
	}
	changedPaths := checkpointCandidatePaths(run)
	for _, pattern := range policy.OnFilePatterns {
		for _, changedPath := range changedPaths {
			if checkpointPathMatches(pattern, changedPath) {
				return true, fmt.Sprintf("file_pattern:%s:%s", pattern, changedPath)
			}
		}
	}
	if policy.OnTaskBoundary {
		if taskName, ok := checkpointCompletedTask(run); ok {
			return true, "task_boundary:" + taskName
		}
	}
	return false, ""
}

func checkpointPathMatches(pattern, changedPath string) bool {
	matched, err := filepath.Match(pattern, changedPath)
	if err == nil && matched {
		return true
	}
	if checkpointPatternHasPathSeparator(pattern) {
		return false
	}
	base := filepath.Base(changedPath)
	if base == "" || base == "." || base == changedPath {
		return false
	}
	matched, err = filepath.Match(pattern, base)
	return err == nil && matched
}

func checkpointPatternHasPathSeparator(pattern string) bool {
	return strings.Contains(pattern, "/") || strings.Contains(pattern, string(filepath.Separator))
}

func checkpointCandidatePaths(run *schema.RunRecord) []string {
	if run == nil {
		return nil
	}
	if run.ModifiedByRun != nil {
		return run.ModifiedByRun
	}
	return run.ChangedPaths
}

func checkpointCompletedTask(run *schema.RunRecord) (string, bool) {
	if run == nil || run.Result == nil {
		return "", false
	}
	lines := strings.Split(run.Result.SummaryMD, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "TASK_COMPLETE:") {
			continue
		}
		taskName := strings.TrimSpace(strings.TrimPrefix(line, "TASK_COMPLETE:"))
		if taskName != "" {
			return taskName, true
		}
	}
	return "", false
}

func appendCheckpointRecord(store *storepkg.Store, missionRun *schema.MissionRun, checkpoint schema.CheckpointRecord) error {
	return mission.AppendCheckpointLocalFirst(store, missionRun, checkpoint, nil, mission.ArtifactDeps{})
}

func latestCheckpointRecord(store *storepkg.Store, missionRun *schema.MissionRun) (*schema.CheckpointRecord, error) {
	return mission.LatestCheckpointLocalFirst(store, missionRun)
}

func updateLatestCheckpointResponse(store *storepkg.Store, missionRun *schema.MissionRun, response string, feedback string) (*schema.CheckpointRecord, error) {
	return mission.UpdateLatestCheckpointResponseLocalFirst(store, missionRun, response, feedback, nil, mission.ArtifactDeps{})
}

func checkpointReasonDeduplicates(reason string) bool {
	return strings.HasPrefix(reason, "file_pattern:") || strings.HasPrefix(reason, "task_boundary:")
}

func checkpointReasonAlreadyRecorded(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, run *schema.RunRecord, phaseIndex int, reason string) (bool, error) {
	if store == nil || missionRun == nil || strings.TrimSpace(reason) == "" || !checkpointReasonDeduplicates(reason) {
		return false, nil
	}
	checkpoints, err := mission.ReadWorkspaceLocalCheckpoints(missionRun)
	if err != nil {
		return false, err
	}
	if len(checkpoints) == 0 && store != nil {
		checkpoints, err = mission.ReadCheckpoints(rundir.CheckpointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
		if err != nil {
			return false, err
		}
	}
	for i := len(checkpoints) - 1; i >= 0; i-- {
		checkpoint := checkpoints[i]
		if checkpoint.PhaseIndex != phaseIndex || checkpoint.Reason != reason {
			continue
		}
		if strings.HasPrefix(reason, "task_boundary:") {
			changed, err := taskBoundaryMeaningfullyChangedSinceCheckpoint(ctx, store, run, checkpoint.RunID, reason)
			if err != nil {
				return false, err
			}
			return !changed, nil
		}
		if strings.HasPrefix(reason, "file_pattern:") {
			_, changedPath, ok := parseFilePatternCheckpointReason(reason)
			if !ok {
				return true, nil
			}
			modified, err := filePatternPathModifiedSinceCheckpoint(ctx, store, run, checkpoint.RunID, changedPath)
			if err != nil {
				return false, err
			}
			return !modified, nil
		}
		return true, nil
	}
	return false, nil
}

func parseFilePatternCheckpointReason(reason string) (string, string, bool) {
	if !strings.HasPrefix(reason, "file_pattern:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(reason, "file_pattern:")
	pattern, path, ok := strings.Cut(rest, ":")
	if !ok || strings.TrimSpace(pattern) == "" || strings.TrimSpace(path) == "" {
		return "", "", false
	}
	return pattern, path, true
}

func filePatternPathModifiedSinceCheckpoint(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, checkpointRunID string, changedPath string) (bool, error) {
	if store == nil || run == nil || strings.TrimSpace(checkpointRunID) == "" || strings.TrimSpace(changedPath) == "" {
		return false, nil
	}
	for current := run; current != nil; {
		if current.RunID == checkpointRunID {
			return false, nil
		}
		if runPathListContains(checkpointCandidatePaths(current), changedPath) {
			return true, nil
		}
		parentID := strings.TrimSpace(current.ContinueOfRunID)
		if parentID == "" {
			break
		}
		parent, err := store.GetRun(ctx, parentID)
		if err != nil {
			return false, err
		}
		if parent.MissionRunID != run.MissionRunID || parent.PhaseIndex != run.PhaseIndex {
			break
		}
		current = parent
	}
	return false, nil
}

func runPathListContains(paths []string, want string) bool {
	for _, path := range paths {
		if path == want {
			return true
		}
	}
	return false
}

func taskBoundaryMeaningfullyChangedSinceCheckpoint(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, checkpointRunID, reason string) (bool, error) {
	if store == nil || run == nil || strings.TrimSpace(checkpointRunID) == "" {
		return false, nil
	}
	taskName := strings.TrimSpace(strings.TrimPrefix(reason, "task_boundary:"))
	for current := run; current != nil; {
		if current.RunID == checkpointRunID {
			return false, nil
		}
		if len(checkpointCandidatePaths(current)) > 0 {
			return true, nil
		}
		if completedTask, ok := checkpointCompletedTask(current); ok && strings.TrimSpace(completedTask) != taskName {
			return true, nil
		}
		parentID := strings.TrimSpace(current.ContinueOfRunID)
		if parentID == "" {
			break
		}
		parent, err := store.GetRun(ctx, parentID)
		if err != nil {
			return false, err
		}
		if parent.MissionRunID != run.MissionRunID || parent.PhaseIndex != run.PhaseIndex {
			break
		}
		current = parent
	}
	return false, nil
}

func pauseMissionCheckpoint(ctx context.Context, store *storepkg.Store, missionRun *schema.MissionRun, phaseIndex int, deps ExecutorDeps, nowFn func() time.Time) (*schema.MissionRun, error) {
	if phaseIndex >= 0 && phaseIndex < len(missionRun.Phases) {
		missionRun.Phases[phaseIndex].Status = schema.PhaseStatusRunning
	}
	missionRun.CurrentPhase = phaseIndex
	missionRun.Status = schema.MissionRunPausedCheckpoint
	missionRun.CompletedAt = ""
	if nowFn == nil {
		nowFn = time.Now
	}
	missionRun.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := persistMissionRunState(ctx, store, missionRun, deps); err != nil {
		return nil, err
	}
	return missionRun, nil
}

func checkpointResumePrompt(checkpoint *schema.CheckpointRecord, feedback string) string {
	var b strings.Builder
	b.WriteString("## Checkpoint Steering\n\n")
	if checkpoint != nil {
		b.WriteString("The supervisor paused this phase at checkpoint")
		if checkpoint.Seq > 0 {
			fmt.Fprintf(&b, " #%d", checkpoint.Seq)
		}
		if checkpoint.TurnCount > 0 {
			fmt.Fprintf(&b, " after %d turns", checkpoint.TurnCount)
		}
		if strings.TrimSpace(checkpoint.Reason) != "" {
			fmt.Fprintf(&b, " (%s)", checkpoint.Reason)
		}
		b.WriteString(".\n")
	} else {
		b.WriteString("The supervisor paused this phase for checkpoint review.\n")
	}
	feedback = strings.TrimSpace(feedback)
	if feedback != "" {
		b.WriteString("\nUser feedback:\n")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	b.WriteString("\nContinue working on the current phase with the above guidance in mind.\n")
	return b.String()
}
