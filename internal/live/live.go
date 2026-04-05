package live

import (
	"sort"
	"strings"
	"time"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	"github.com/mssoftjp/orxtr/internal/tokenbudget"
)

func ApplyProviderEvent(run *schema.RunRecord, event schema.ProviderEvent, stallTimeout time.Duration) {
	run.UpdatedAt = event.TS
	run.LastEventAt = event.TS
	if model := observedProviderModel(event.Payload); model != "" {
		run.ObservedModel = model
	}
	if effort := observedProviderEffort(event.Payload); effort != "" {
		run.ObservedEffort = effort
	}
	if usage, ok := tokenbudget.Observe(event.Payload, event.Type); ok {
		tokenbudget.ApplyRunUsage(run, usage)
	}
	switch event.Type {
	case "provider.thread.started":
		if event.SessionID != "" {
			run.ProviderSessionID = event.SessionID
		}
	case "provider.turn.started", "provider.item.started", "provider.item.completed":
		run.RuntimeState = schema.RuntimeRunning
	case "provider.turn.completed":
		run.RuntimeState = schema.RuntimeRunning
		run.TurnCount++
	case "provider.turn.failed", "provider.error":
		run.RuntimeState = schema.RuntimeFailed
	}
	_ = stallTimeout
}

func RecoverActiveRun(run *schema.RunRecord, now time.Time, heartbeatInterval time.Duration) bool {
	if !IsActive(run.RuntimeState) {
		return false
	}
	if fsutil.PIDAlive(run.SupervisorPID) || fsutil.PIDAlive(run.ProviderPID) {
		return false
	}
	run.RuntimeState = schema.RuntimeInterrupted
	if run.TaskState == schema.TaskInProgress {
		run.TaskState = schema.TaskRetryable
	}
	run.UpdatedAt = schema.NowRFC3339(now)
	if run.EndedAt == "" {
		run.EndedAt = run.UpdatedAt
	}
	if run.ErrorCode == "" {
		run.ErrorCode = "E_INTERNAL"
	}
	if run.ErrorMessage == "" {
		if heartbeatInterval > 0 {
			run.ErrorMessage = "active process disappeared during recovery"
		} else {
			run.ErrorMessage = "run was marked interrupted during recovery"
		}
	}
	return true
}

func MarkStalled(run *schema.RunRecord, now time.Time, stallTimeout time.Duration) {
	if run.RuntimeState != schema.RuntimeStarting && run.RuntimeState != schema.RuntimeRunning {
		return
	}
	if run.LastEventAt == "" {
		return
	}
	ts, err := time.Parse(time.RFC3339, run.LastEventAt)
	if err != nil {
		return
	}
	if now.Sub(ts) > stallTimeout {
		run.RuntimeState = schema.RuntimeStalled
		run.UpdatedAt = schema.NowRFC3339(now)
	}
}

func FinalizeRun(run *schema.RunRecord, exit schema.ExitStatus, result *schema.ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool, resultInvalidCode string, resultErrCode func(error) string) {
	now := schema.NowRFC3339(time.Now())
	run.UpdatedAt = now
	run.EndedAt = now
	run.Signal = exit.Signal
	run.ExitCode = &exit.ExitCode
	switch {
	case interrupted:
		run.RuntimeState = schema.RuntimeInterrupted
	case turnCompleted && exit.ExitCode == 0:
		run.RuntimeState = schema.RuntimeCompleted
	case turnFailed || exit.ExitCode != 0:
		run.RuntimeState = schema.RuntimeFailed
	default:
		run.RuntimeState = schema.RuntimeFailed
	}
	switch {
	case result != nil && resultErr == nil:
		run.TaskState = result.TaskState
		run.Result = result
	case run.RuntimeState == schema.RuntimeCompleted && resultErr != nil:
		if hasObservedWorkProduct(run) {
			run.TaskState = schema.TaskPartial
		} else {
			run.TaskState = schema.TaskRetryable
		}
		run.ErrorCode = resultInvalidCode
		run.ErrorMessage = resultErr.Error()
	default:
		run.TaskState = schema.TaskRetryable
		if resultErr != nil {
			run.ErrorCode = resultErrCode(resultErr)
			run.ErrorMessage = resultErr.Error()
		}
	}
	tokenbudget.UpdateRunBudget(run)
}

func IsActive(runtimeState string) bool {
	switch runtimeState {
	case schema.RuntimeStarting, schema.RuntimeRunning, schema.RuntimeStalled:
		return true
	default:
		return false
	}
}

func IsTerminal(runtimeState string) bool {
	switch runtimeState {
	case schema.RuntimeCompleted, schema.RuntimeFailed, schema.RuntimeInterrupted:
		return true
	default:
		return false
	}
}

func IsDone(run *schema.RunRecord) bool {
	return run.RuntimeState == schema.RuntimeCompleted && run.TaskState == schema.TaskDone
}

func NeedsFollowUp(run *schema.RunRecord) bool {
	if !IsTerminal(run.RuntimeState) {
		return false
	}
	switch run.TaskState {
	case schema.TaskNeedsInput, schema.TaskBlocked, schema.TaskRetryable, schema.TaskPartial:
		return true
	default:
		return false
	}
}

func ChangedPaths(mode string, before, after *schema.GitSnapshot) []string {
	if mode != schema.ModeMutate || after == nil {
		return []string{}
	}
	return sortedPathsFromSet(snapshotDirtyPathSet(before, after))
}

func ActuallyChangedPaths(mode string, before, after *schema.GitSnapshot) []string {
	if mode != schema.ModeMutate || after == nil {
		return []string{}
	}
	pathSet := snapshotDirtyPathSet(before, after)
	for path := range snapshotHashSet(before, after) {
		pathSet[path] = struct{}{}
	}
	if len(pathSet) == 0 {
		return []string{}
	}
	if !snapshotHasFileHashes(before) && !snapshotHasFileHashes(after) {
		return nil
	}
	paths := make([]string, 0, len(pathSet))
	for path := range pathSet {
		beforeTracked := snapshotContainsPath(before, path)
		afterTracked := snapshotContainsPath(after, path)
		switch {
		case !beforeTracked && afterTracked:
			paths = append(paths, path)
		case beforeTracked && !afterTracked:
			paths = append(paths, path)
		case beforeTracked && afterTracked:
			beforeHash, beforeHasHash := snapshotFileHash(before, path)
			afterHash, afterHasHash := snapshotFileHash(after, path)
			if beforeHasHash && afterHasHash && beforeHash != afterHash {
				paths = append(paths, path)
			}
		}
	}
	sort.Strings(paths)
	return paths
}

func ExitCodeForRun(run *schema.RunRecord) int {
	switch {
	case run.RuntimeState == schema.RuntimeCompleted && run.TaskState == schema.TaskDone:
		return 0
	case run.RuntimeState == schema.RuntimeCompleted && run.TaskState == schema.TaskNeedsInput:
		return 20
	case run.RuntimeState == schema.RuntimeCompleted && run.TaskState == schema.TaskBlocked:
		return 21
	case run.RuntimeState == schema.RuntimeCompleted && run.TaskState == schema.TaskRetryable:
		return 22
	case run.RuntimeState == schema.RuntimeCompleted && run.TaskState == schema.TaskPartial:
		return 23
	case run.RuntimeState == schema.RuntimeFailed || run.RuntimeState == schema.RuntimeInterrupted:
		return 30
	default:
		return 40
	}
}

func hasObservedWorkProduct(run *schema.RunRecord) bool {
	return len(observedWorkProductPaths(run)) > 0
}

func observedWorkProductPaths(run *schema.RunRecord) []string {
	if run == nil {
		return nil
	}
	if run.ModifiedByRun != nil {
		return run.ModifiedByRun
	}
	return run.ChangedPaths
}

func BuildEnvelope(run *schema.RunRecord, paths schema.RunPaths) schema.RunEnvelope {
	model, modelSource := effectiveProviderSetting(run.Provider, run.Model, run.ObservedModel)
	effort, effortSource := effectiveProviderSetting(run.Provider, run.Effort, run.ObservedEffort)
	return schema.RunEnvelope{
		RunID:                run.RunID,
		WorkspaceID:          run.WorkspaceID,
		WorkspaceRoot:        run.WorkspaceRoot,
		InvocationCWD:        run.InvocationCWD,
		Provider:             run.Provider,
		ProviderSessionID:    run.ProviderSessionID,
		Mode:                 run.Mode,
		Model:                model,
		Effort:               effort,
		RequestedModel:       run.Model,
		RequestedEffort:      run.Effort,
		ObservedModel:        run.ObservedModel,
		ObservedEffort:       run.ObservedEffort,
		ModelSource:          modelSource,
		EffortSource:         effortSource,
		ContinueOfRunID:      run.ContinueOfRunID,
		RuntimeState:         run.RuntimeState,
		TaskState:            run.TaskState,
		AutoContinue:         run.AutoContinue,
		AutoContinueLimit:    run.AutoContinueLimit,
		AutoContinueAttempt:  run.AutoContinueAttempt,
		ContinuedByRunID:     run.ContinuedByRunID,
		IsActive:             IsActive(run.RuntimeState),
		IsTerminal:           IsTerminal(run.RuntimeState),
		IsDone:               IsDone(run),
		NeedsFollowUp:        NeedsFollowUp(run),
		CreatedAt:            run.CreatedAt,
		UpdatedAt:            run.UpdatedAt,
		EndedAt:              run.EndedAt,
		DeadlineAt:           run.DeadlineAt,
		ErrorCode:            run.ErrorCode,
		ProviderErrorCode:    run.ProviderErrorCode,
		ErrorMessage:         run.ErrorMessage,
		RunTimeoutSeconds:    run.RunTimeoutSeconds,
		ChangedPaths:         append([]string(nil), run.ChangedPaths...),
		ModifiedByRun:        append([]string(nil), run.ModifiedByRun...),
		TurnCount:            run.TurnCount,
		InputTokens:          run.InputTokens,
		OutputTokens:         run.OutputTokens,
		TotalTokens:          run.TotalTokens,
		TokenUsageReliable:   run.TokenUsageReliable,
		TokenUsageSource:     run.TokenUsageSource,
		TokenBudgetTotal:     run.TokenBudgetTotal,
		TokenBudgetRemaining: run.TokenBudgetRemaining,
		TokenBudgetStatus:    run.TokenBudgetStatus,
		TokenBudgetReason:    run.TokenBudgetReason,
		NativeInstructionals: append([]string(nil), run.NativeInstructionPath...),
		Result:               run.Result,
		DriftCorrection:      run.DriftCorrection,
		MissionPath:          run.MissionPath,
		MissionHash:          run.MissionHash,
		MissionRunID:         run.MissionRunID,
		PhaseIndex:           run.PhaseIndex,
		PhaseName:            run.PhaseName,
		Paths:                paths,
	}
}

func effectiveProviderSetting(provider, requested, observed string) (string, string) {
	switch {
	case strings.TrimSpace(observed) != "":
		return strings.TrimSpace(observed), "observed"
	case strings.TrimSpace(requested) != "":
		return strings.TrimSpace(requested), "requested"
	case strings.TrimSpace(provider) != "":
		return "", "provider_default_unreported"
	default:
		return "", ""
	}
}

func observedProviderModel(payload map[string]any) string {
	return deepFindStringKey(payload, "model")
}

func observedProviderEffort(payload map[string]any) string {
	for _, key := range []string{"effort", "reasoning_effort", "model_reasoning_effort"} {
		if value := deepFindStringKey(payload, key); value != "" {
			return value
		}
	}
	return ""
}

func deepFindStringKey(value any, target string) string {
	switch typed := value.(type) {
	case map[string]any:
		if direct, ok := typed[target]; ok {
			if text, ok := direct.(string); ok {
				return strings.TrimSpace(text)
			}
		}
		for _, nested := range typed {
			if found := deepFindStringKey(nested, target); found != "" {
				return found
			}
		}
	case []any:
		for _, nested := range typed {
			if found := deepFindStringKey(nested, target); found != "" {
				return found
			}
		}
	}
	return ""
}

func SummaryStatus(run *schema.RunRecord) string {
	switch {
	case run == nil:
		return "unknown"
	case IsActive(run.RuntimeState):
		return "ongoing"
	case IsDone(run):
		return "done"
	case NeedsFollowUp(run):
		return "needs_follow_up"
	default:
		return run.RuntimeState
	}
}

func snapshotDirtyPathSet(snapshots ...*schema.GitSnapshot) map[string]struct{} {
	set := map[string]struct{}{}
	for _, snapshot := range snapshots {
		if snapshot == nil {
			continue
		}
		for _, list := range [][]string{snapshot.Staged, snapshot.Modified, snapshot.Untracked} {
			for _, path := range list {
				if path == "" {
					continue
				}
				set[path] = struct{}{}
			}
		}
	}
	return set
}

func snapshotHashSet(snapshots ...*schema.GitSnapshot) map[string]struct{} {
	set := map[string]struct{}{}
	for _, snapshot := range snapshots {
		if snapshot == nil || snapshot.FileHashes == nil {
			continue
		}
		for path := range snapshot.FileHashes {
			if path == "" {
				continue
			}
			set[path] = struct{}{}
		}
	}
	return set
}

func snapshotHasFileHashes(snapshot *schema.GitSnapshot) bool {
	return snapshot != nil && snapshot.FileHashes != nil
}

func snapshotContainsPath(snapshot *schema.GitSnapshot, want string) bool {
	if snapshot == nil || want == "" {
		return false
	}
	if snapshot.FileHashes != nil {
		if _, ok := snapshot.FileHashes[want]; ok {
			return true
		}
	}
	for _, list := range [][]string{snapshot.Staged, snapshot.Modified, snapshot.Untracked} {
		for _, path := range list {
			if path == want {
				return true
			}
		}
	}
	return false
}

func snapshotFileHash(snapshot *schema.GitSnapshot, path string) (string, bool) {
	if snapshot == nil || snapshot.FileHashes == nil {
		return "", false
	}
	hash, ok := snapshot.FileHashes[path]
	return hash, ok
}

func sortedPathsFromSet(set map[string]struct{}) []string {
	paths := make([]string, 0, len(set))
	for path := range set {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}
