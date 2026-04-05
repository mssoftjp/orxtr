package supervision

import (
	"context"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	live "github.com/mssoftjp/orxtr/internal/live"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type ReadDeps struct {
	LoadConfig       func(*schema.RunRecord) (schema.Config, error)
	DefaultConfig    func() schema.Config
	Now              func() time.Time
	RecoverActiveRun func(*schema.RunRecord, time.Time, time.Duration) bool
	MarkStalled      func(*schema.RunRecord, time.Time, time.Duration)
}

func RecoverRunForRead(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, deps ReadDeps) (*schema.RunRecord, error) {
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	recoverActiveRun := deps.RecoverActiveRun
	if recoverActiveRun == nil {
		recoverActiveRun = live.RecoverActiveRun
	}
	markStalled := deps.MarkStalled
	if markStalled == nil {
		markStalled = live.MarkStalled
	}

	cfg := schema.Config{}
	if deps.DefaultConfig != nil {
		cfg = deps.DefaultConfig()
	}
	if deps.LoadConfig != nil {
		loadedCfg, err := deps.LoadConfig(run)
		if err == nil {
			cfg = loadedCfg
		}
	}

	now := nowFn()
	stallTimeout := time.Duration(cfg.StallTimeoutSeconds) * time.Second
	heartbeatInterval := time.Duration(cfg.HeartbeatIntervalSeconds) * time.Second
	previousRuntime := run.RuntimeState
	previousTask := run.TaskState
	if recoverActiveRun(run, now, heartbeatInterval) {
		if err := EmitStateTransitionEvents(store, run, previousRuntime, previousTask); err != nil {
			return nil, err
		}
		if err := AppendLifecycleEvent(store, run, "run.completed", map[string]any{
			"runtime_state": run.RuntimeState,
			"task_state":    run.TaskState,
			"recovered":     true,
		}); err != nil {
			return nil, err
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			return nil, err
		}
		return run, nil
	}
	markStalled(run, now, stallTimeout)
	if previousRuntime == run.RuntimeState && previousTask == run.TaskState {
		return run, nil
	}
	if err := EmitStateTransitionEvents(store, run, previousRuntime, previousTask); err != nil {
		return nil, err
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		return nil, err
	}
	return run, nil
}

func FollowRunChain(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, follow bool, deps ReadDeps) (*schema.RunRecord, error) {
	if !follow || run == nil {
		return run, nil
	}
	seen := map[string]struct{}{run.RunID: {}}
	current := run
	for current.ContinuedByRunID != "" {
		nextRunID := current.ContinuedByRunID
		if _, ok := seen[nextRunID]; ok {
			return nil, errs.Wrap(errs.CodeInternal, "run continuation chain contains a cycle", nil)
		}
		next, err := store.GetRun(ctx, nextRunID)
		if err != nil {
			return nil, err
		}
		next, err = RecoverRunForRead(ctx, store, next, deps)
		if err != nil {
			return nil, err
		}
		seen[next.RunID] = struct{}{}
		current = next
	}
	return current, nil
}

func AppendLifecycleEvent(store *storepkg.Store, run *schema.RunRecord, eventType string, payload map[string]any) error {
	return appendLifecycleEvent(store, run, eventType, payload)
}

func EmitStateTransitionEvents(store *storepkg.Store, run *schema.RunRecord, previousRuntime, previousTask string) error {
	return emitStateTransitionEvents(store, run, previousRuntime, previousTask)
}
