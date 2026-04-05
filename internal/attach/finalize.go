package attach

import (
	"context"
	"os"
	"time"

	"github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
	"github.com/mssoftjp/orxtr/internal/store"
)

// FinalizeDeps provides injectable functions for the finalize step.
type FinalizeDeps struct {
	ValidateResult  func(schema.ProviderResult) error
	WriteJSONAtomic func(string, any, os.FileMode) error
	NowRFC3339      func(time.Time) string
	Now             func() time.Time
}

// Finalize persists an attached run with lifecycle events and result.
func Finalize(ctx context.Context, deps FinalizeDeps, s *store.Store, run *schema.RunRecord, thread *appserver.Thread) error {
	paths := s.PathsForRun(run)
	result := Result(run.RunID, run.Provider, thread)
	if err := deps.ValidateResult(result); err != nil {
		return err
	}
	if err := deps.WriteJSONAtomic(paths.ResultJSON, result, 0o600); err != nil {
		return errs.Wrap(errs.CodeInternal, "write attached result", err)
	}

	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := deps.NowRFC3339(nowFn())
	previousRuntime := run.RuntimeState
	previousTask := run.TaskState
	if err := appendEvent(s, run, "run.attached", map[string]any{
		"provider":             run.Provider,
		"provider_session_id":  run.ProviderSessionID,
		"app_server_validated": thread != nil,
	}); err != nil {
		return err
	}

	run.StartedAt = run.CreatedAt
	run.RuntimeState = schema.RuntimeCompleted
	run.TaskState = schema.TaskRetryable
	run.UpdatedAt = now
	run.EndedAt = now
	run.LastEventAt = now
	run.ResultPath = paths.ResultJSON
	run.Result = &result
	run.ChangedPaths = []string{}

	if err := emitStateTransitions(s, run, previousRuntime, previousTask); err != nil {
		return err
	}
	if err := appendEvent(s, run, "result.written", map[string]any{
		"path": paths.ResultJSON,
	}); err != nil {
		return err
	}
	if err := appendEvent(s, run, "run.completed", map[string]any{
		"runtime_state": run.RuntimeState,
		"task_state":    run.TaskState,
		"attached":      true,
	}); err != nil {
		return err
	}
	return s.UpsertRun(ctx, run)
}

func appendEvent(s *store.Store, run *schema.RunRecord, eventType string, payload map[string]any) error {
	return s.AppendEvent(run, schema.ProviderEvent{
		Source:  "orxtr",
		Type:    eventType,
		Payload: payload,
	})
}

func emitStateTransitions(s *store.Store, run *schema.RunRecord, previousRuntime, previousTask string) error {
	if previousRuntime != run.RuntimeState {
		if err := appendEvent(s, run, "runtime.state.changed", map[string]any{
			"from": previousRuntime,
			"to":   run.RuntimeState,
		}); err != nil {
			return err
		}
	}
	if previousTask != run.TaskState {
		if err := appendEvent(s, run, "task.state.changed", map[string]any{
			"from": previousTask,
			"to":   run.TaskState,
		}); err != nil {
			return err
		}
	}
	return nil
}
