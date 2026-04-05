package supervision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mssoftjp/orxtr/internal/autoiteration"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/pathpolicy"
	providercore "github.com/mssoftjp/orxtr/internal/provider"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
	"github.com/mssoftjp/orxtr/internal/tokenbudget"
)

const detachedStartupAckFDEnv = "ORXTR_SUPERVISE_ACK_FD"

type ExecuteDeps struct {
	ProviderFor              func(schema.Config, string) (providerapi.Provider, error)
	Now                      func() time.Time
	PID                      func() int
	WriteFileAtomic          func(string, []byte, os.FileMode) error
	LoadAndValidateResult    func(string) (*schema.ProviderResult, error)
	ApplyProviderEvent       func(*schema.RunRecord, schema.ProviderEvent, time.Duration)
	MarkStalled              func(*schema.RunRecord, time.Time, time.Duration)
	FinalizeRun              func(*schema.RunRecord, schema.ExitStatus, *schema.ProviderResult, error, bool, bool, bool)
	ChangedPaths             func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string
	ActuallyChangedPaths     func(string, *schema.GitSnapshot, *schema.GitSnapshot) []string
	CaptureGitSnapshot       func(string, int) (*schema.GitSnapshot, error)
	WriteGitSnapshot         func(string, *schema.GitSnapshot) error
	ReadJSON                 func(string, any) error
	FileExists               func(string) bool
	NewStallRecoveryAssessor func(schema.Config) (StallRecoveryAssessor, error)
	LoadMissionSnapshot      func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error)
	AppendDecision           func(*storepkg.Store, *schema.RunRecord, schema.SupervisoryDecision) error
	Progress                 func(ProgressUpdate)
}

type SpawnDeps struct {
	Executable func() (string, error)
	OpenFile   func(string, int, os.FileMode) (*os.File, error)
	Pipe       func() (*os.File, *os.File, error)
	Command    func(string, ...string) *exec.Cmd
	LoadRun    func(context.Context, string) (*schema.RunRecord, error)
	Sleep      func(time.Duration)
}

type SuperviseDeps struct {
	OpenStore         func() (*storepkg.Store, error)
	ExecuteRunChain   func(context.Context, *storepkg.Store, *schema.RunRecord) (*schema.RunRecord, error)
	NotifyDetachedRun func(context.Context, *storepkg.Store, *schema.RunRecord) error
	Now               func() time.Time
	PID               func() int
}

func ExecutePreparedRun(ctx context.Context, store *storepkg.Store, cfg schema.Config, run *schema.RunRecord, deps ExecuteDeps) error {
	if deps.ProviderFor == nil {
		return errs.Wrap(errs.CodeInternal, "missing provider factory", nil)
	}
	if deps.WriteFileAtomic == nil {
		return errs.Wrap(errs.CodeInternal, "missing atomic file writer", nil)
	}
	if deps.LoadAndValidateResult == nil {
		return errs.Wrap(errs.CodeInternal, "missing result loader", nil)
	}
	if deps.ApplyProviderEvent == nil {
		return errs.Wrap(errs.CodeInternal, "missing provider event applier", nil)
	}
	if deps.MarkStalled == nil {
		return errs.Wrap(errs.CodeInternal, "missing stall marker", nil)
	}
	if deps.FinalizeRun == nil {
		return errs.Wrap(errs.CodeInternal, "missing run finalizer", nil)
	}
	if deps.ChangedPaths == nil {
		return errs.Wrap(errs.CodeInternal, "missing changed paths calculator", nil)
	}
	if deps.ReadJSON == nil {
		return errs.Wrap(errs.CodeInternal, "missing json reader", nil)
	}
	if deps.FileExists == nil {
		return errs.Wrap(errs.CodeInternal, "missing file existence checker", nil)
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	pidFn := deps.PID
	if pidFn == nil {
		pidFn = os.Getpid
	}
	progress := deps.Progress
	if progress == nil {
		progress = func(ProgressUpdate) {}
	}

	lock, err := store.WorkspaceLock(run.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	provider, err := deps.ProviderFor(cfg, run.Provider)
	if err != nil {
		return err
	}

	stallTimeout := time.Duration(cfg.StallTimeoutSeconds) * time.Second
	runTimeout := time.Duration(run.RunTimeoutSeconds) * time.Second
	heartbeatInterval := time.Duration(cfg.HeartbeatIntervalSeconds) * time.Second
	if heartbeatInterval <= 0 {
		heartbeatInterval = time.Second
	}
	runCtx := ctx
	cancelRunCtx := func() {}
	if runTimeout > 0 {
		runCtx, cancelRunCtx = context.WithTimeout(ctx, runTimeout)
	}
	defer cancelRunCtx()
	supervisorPID := pidFn()
	startedAt := nowFn()
	previousRuntime := run.RuntimeState
	previousTask := run.TaskState
	run.SupervisorPID = supervisorPID
	run.RuntimeState = schema.RuntimeStarting
	run.StartedAt = schema.NowRFC3339(startedAt)
	if runTimeout > 0 {
		run.DeadlineAt = schema.NowRFC3339(startedAt.Add(runTimeout))
	} else {
		run.DeadlineAt = ""
	}
	run.UpdatedAt = run.StartedAt
	runDir := store.RunDir(run.WorkspaceID, run.RunID)
	if err := deps.WriteFileAtomic(rundir.SupervisorPIDPath(runDir), []byte(fmt.Sprintf("%d\n", supervisorPID)), 0o600); err != nil {
		return err
	}
	if err := appendLifecycleEvent(store, run, "run.supervisor.started", map[string]any{
		"supervisor_pid": supervisorPID,
	}); err != nil {
		return err
	}
	if err := emitStateTransitionEvents(store, run, previousRuntime, previousTask); err != nil {
		return err
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		return err
	}
	progress(progressUpdateFromRun(run, ProgressRunStarted))

	spec := providerapi.RunSpec{
		RunID:              run.RunID,
		WorkspaceRoot:      run.WorkspaceRoot,
		InvocationCWD:      run.InvocationCWD,
		CompiledPromptPath: rundir.PromptCompiledPath(runDir),
		SchemaPath:         rundir.SchemaJSONPath(runDir),
		ResultPath:         rundir.ResultJSONPath(runDir),
		RawEventsPath:      rundir.RawEventsPath(runDir),
		StderrPath:         rundir.StderrLogPath(runDir),
		StartedAt:          startedAt,
		Mode:               run.Mode,
		RuleSet:            run.RuleSet,
		AllowOutsideGit:    run.AllowOutsideGit,
		Model:              run.Model,
		Effort:             run.Effort,
	}

	runMu := sync.Mutex{}
	var turnCompleted atomic.Bool
	var turnFailed atomic.Bool
	lastProviderFailure := providerFailure{}
	lastActivityAt := nowFn()
	var deadlineExceeded atomic.Bool
	var requestInlineInterrupt func()
	inlineDeniedTools := make([]string, 0, 4)
	inlineDeniedCount := 0
	inlineInterventionTriggered := false
	inlineRequiredCaps := requiredCapabilitiesForInlineIntervention(store, run, deps.LoadMissionSnapshot)
	eventSink := func(event schema.ProviderEvent) error {
		runMu.Lock()
		prevRuntime := run.RuntimeState
		prevTask := run.TaskState
		if err := store.AppendEvent(run, event); err != nil {
			runMu.Unlock()
			return err
		}
		deps.ApplyProviderEvent(run, event, stallTimeout)
		if event.Type == "provider.turn.completed" {
			turnCompleted.Store(true)
		}
		if event.Type == "provider.turn.failed" || event.Type == "provider.error" {
			turnFailed.Store(true)
			if failure := providerFailureDetails(run.Provider, event); failure.Detail != "" || failure.Code != "" {
				lastProviderFailure = failure
			}
		}
		if err := emitStateTransitionEvents(store, run, prevRuntime, prevTask); err != nil {
			runMu.Unlock()
			return err
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			runMu.Unlock()
			return err
		}
		lastActivityAt = nowFn()
		update := progressUpdateFromRun(run, ProgressProviderEvent)
		update.EventType = event.Type
		update.SessionID = event.SessionID
		update.Payload = event.Payload
		var inlineSummary *schema.InlineInterventionSummary
		if deniedTool, denied := detectDeniedTool(event); denied {
			inlineDeniedCount++
			found := false
			for _, existing := range inlineDeniedTools {
				if existing == deniedTool {
					found = true
					break
				}
			}
			if !found {
				inlineDeniedTools = append(inlineDeniedTools, deniedTool)
			}
			if !inlineInterventionTriggered && inlineDeniedCount >= inlineToolDenialThreshold && deniedToolsBlockRequirements(inlineRequiredCaps, inlineDeniedTools) {
				inlineInterventionTriggered = true
				inlineSummary = &schema.InlineInterventionSummary{
					Trigger:     "tool_denial_consecutive",
					DeniedTools: append([]string(nil), inlineDeniedTools...),
					ActionTaken: "run_aborted",
					Detail:      "provider repeatedly denied required mutation tools; interrupting before further fallback churn",
				}
			}
		}
		runMu.Unlock()
		progress(update)
		if inlineSummary != nil {
			_ = persistInlineInterventionSummary(context.Background(), store, run, *inlineSummary)
			_ = appendInlineInterventionDecision(store, run, *inlineSummary, deps.AppendDecision, nowFn)
			if requestInlineInterrupt != nil {
				requestInlineInterrupt()
			}
		}
		return nil
	}

	var handle providerapi.Handle
	if run.ContinueOfRunID == "" {
		if preflight, ok := provider.(providerapi.PreflightCapable); ok {
			if err := preflight.Preflight(runCtx); err != nil {
				runMu.Lock()
				prevRuntime := run.RuntimeState
				prevTask := run.TaskState
				run.RuntimeState = schema.RuntimeFailed
				run.TaskState = schema.TaskRetryable
				run.ErrorCode = errs.Code(err)
				run.ErrorMessage = err.Error()
				run.UpdatedAt = schema.NowRFC3339(nowFn())
				run.EndedAt = run.UpdatedAt
				_ = emitStateTransitionEvents(store, run, prevRuntime, prevTask)
				completedPayload := map[string]any{
					"runtime_state": run.RuntimeState,
					"task_state":    run.TaskState,
					"error":         run.ErrorMessage,
				}
				if run.ErrorCode != "" {
					completedPayload["error_code"] = run.ErrorCode
				}
				_ = appendLifecycleEvent(store, run, "run.completed", completedPayload)
				runMu.Unlock()
				_ = store.UpsertRun(ctx, run)
				return err
			}
		}
		handle, err = provider.Start(runCtx, spec, eventSink)
	} else {
		handle, err = provider.Resume(runCtx, spec, run.ProviderSessionID, eventSink)
	}
	if err != nil {
		runMu.Lock()
		prevRuntime := run.RuntimeState
		prevTask := run.TaskState
		run.RuntimeState = schema.RuntimeFailed
		run.TaskState = schema.TaskRetryable
		if isRunTimeoutError(runCtx, err) {
			markRunTimeout(store, run)
		} else {
			run.ErrorCode = errs.Code(err)
			run.ErrorMessage = err.Error()
		}
		run.UpdatedAt = schema.NowRFC3339(nowFn())
		run.EndedAt = run.UpdatedAt
		_ = emitStateTransitionEvents(store, run, prevRuntime, prevTask)
		completedPayload := map[string]any{
			"runtime_state": run.RuntimeState,
			"task_state":    run.TaskState,
			"error":         run.ErrorMessage,
		}
		if run.ErrorCode != "" {
			completedPayload["error_code"] = run.ErrorCode
		}
		_ = appendLifecycleEvent(store, run, "run.completed", completedPayload)
		runMu.Unlock()
		_ = store.UpsertRun(ctx, run)
		if isRunTimeoutError(runCtx, err) {
			return errs.Recode(errs.CodeRunTimeout, run.ErrorMessage, err)
		}
		return err
	}
	run.SupervisorPID, run.ProviderPID = handle.PIDs()
	run.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := store.UpsertRun(ctx, run); err != nil {
		return err
	}
	cancelRequestedPath := rundir.CancelRequestedPath(runDir)

	interruptCh := make(chan os.Signal, 1)
	signal.Notify(interruptCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interruptCh)
	var interrupted atomic.Bool
	var interruptOnce sync.Once
	requestInterrupt := func() {
		interruptOnce.Do(func() {
			interrupted.Store(true)
			go func() {
				_ = handle.Interrupt(5 * time.Second)
			}()
		})
	}
	requestTimeoutInterrupt := func() {
		interruptOnce.Do(func() {
			deadlineExceeded.Store(true)
			go func() {
				_ = handle.Interrupt(5 * time.Second)
			}()
		})
	}
	requestInlineInterrupt = requestInterrupt
	if deps.FileExists(cancelRequestedPath) {
		requestInterrupt()
	}
	stopHeartbeat := make(chan struct{})
	stallEvaluationNotBefore := time.Time{}
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				var updates []ProgressUpdate
				if deps.FileExists(cancelRequestedPath) {
					requestInterrupt()
				}
				runMu.Lock()
				prevRuntime := run.RuntimeState
				prevTask := run.TaskState
				now := nowFn()
				deps.MarkStalled(run, now, stallTimeout)
				run.UpdatedAt = schema.NowRFC3339(now)
				_ = emitStateTransitionEvents(store, run, prevRuntime, prevTask)
				_ = store.UpsertRun(context.Background(), run)
				quietFor := now.Sub(lastActivityAt)
				stateChanged := prevRuntime != run.RuntimeState || prevTask != run.TaskState
				if run.RuntimeState != schema.RuntimeStalled {
					stallEvaluationNotBefore = time.Time{}
				}
				var stalledSnapshot *schema.RunRecord
				if ShouldAssessStallRecovery(run, cfg, now) && (stallEvaluationNotBefore.IsZero() || !now.Before(stallEvaluationNotBefore)) {
					snapshot := *run
					stalledSnapshot = &snapshot
				}
				if stateChanged {
					update := progressUpdateFromRun(run, ProgressStateChanged)
					update.QuietFor = quietFor
					updates = append(updates, update)
				}
				if quietFor >= heartbeatInterval && shouldEmitWaitingProgress(run.RuntimeState) && (!stateChanged || run.RuntimeState != schema.RuntimeStalled) {
					update := progressUpdateFromRun(run, ProgressWaiting)
					update.QuietFor = quietFor
					updates = append(updates, update)
				}
				runMu.Unlock()
				if stalledSnapshot != nil {
					decision, err := AssessStalledRun(context.Background(), store, stalledSnapshot, cfg, StallRecoveryDeps{
						NewEvaluator:        deps.NewStallRecoveryAssessor,
						LoadMissionSnapshot: deps.LoadMissionSnapshot,
						AppendDecision:      deps.AppendDecision,
						Now:                 nowFn,
					})
					if err == nil {
						switch decision.Action {
						case "wait":
							stallEvaluationNotBefore = nowFn().Add(StallAssessmentBackoff(cfg))
						case "continue", "restart", "escalate":
							if current, applied, err := ApplyStallDecision(context.Background(), store, stalledSnapshot, decision, StallRecoveryDeps{
								AppendDecision: deps.AppendDecision,
								Now:            nowFn,
							}); err == nil && applied {
								runMu.Lock()
								run.RecoveryClass = current.RecoveryClass
								run.ErrorCode = current.ErrorCode
								run.ErrorMessage = current.ErrorMessage
								run.AutoContinue = current.AutoContinue
								run.UpdatedAt = current.UpdatedAt
								runMu.Unlock()
								requestInterrupt()
							}
							stallEvaluationNotBefore = nowFn().Add(2 * time.Second)
						}
					}
				}
				for _, update := range updates {
					progress(update)
				}
			case <-stopHeartbeat:
				return
			}
		}
	}()
	go func() {
		<-interruptCh
		requestInterrupt()
	}()
	if runTimeout > 0 {
		go func() {
			<-runCtx.Done()
			if runCtx.Err() == context.DeadlineExceeded {
				requestTimeoutInterrupt()
			}
		}()
	}

	exit := handle.Wait()
	close(stopHeartbeat)

	var gitAfter *schema.GitSnapshot
	pathPolicy := pathpolicy.Policy{
		WorkspaceRoot: run.WorkspaceRoot,
		MissionPath:   run.MissionPath,
	}
	if deps.CaptureGitSnapshot != nil {
		gitAfter, _ = deps.CaptureGitSnapshot(run.WorkspaceRoot, cfg.Context.MaxGitPaths)
		gitAfter = pathPolicy.FilterGitSnapshot(gitAfter)
		if deps.WriteGitSnapshot != nil {
			_ = deps.WriteGitSnapshot(rundir.GitAfterPath(runDir), gitAfter)
		}
	}
	var gitBefore *schema.GitSnapshot
	_ = deps.ReadJSON(rundir.GitBeforePath(runDir), &gitBefore)
	gitBefore = pathPolicy.FilterGitSnapshot(gitBefore)
	resultPath := rundir.ResultJSONPath(runDir)
	result, resultErr := deps.LoadAndValidateResult(resultPath)
	runMu.Lock()
	prevRuntime := run.RuntimeState
	prevTask := run.TaskState
	if deps.FileExists(resultPath) {
		_ = appendLifecycleEvent(store, run, "result.written", map[string]any{
			"path": resultPath,
		})
	}
	_ = appendLifecycleEvent(store, run, "process.exited", map[string]any{
		"exit_code": exit.ExitCode,
		"signal":    exit.Signal,
	})
	run.ChangedPaths = pathPolicy.FilterRunChangePaths(deps.ChangedPaths(run.Mode, gitBefore, gitAfter))
	if deps.ActuallyChangedPaths != nil {
		run.ModifiedByRun = pathPolicy.FilterRunChangePaths(deps.ActuallyChangedPaths(run.Mode, gitBefore, gitAfter))
	}
	deps.FinalizeRun(run, exit, result, resultErr, turnCompleted.Load(), turnFailed.Load(), interrupted.Load())
	if inlineInterventionTriggered {
		run.TaskState = schema.TaskBlocked
		run.ErrorCode = errs.CodeProviderRuntime
		run.ErrorMessage = "provider repeatedly denied required tools during inline supervision"
	}
	if deadlineExceeded.Load() || runCtx.Err() == context.DeadlineExceeded {
		markRunTimeout(store, run)
	}
	promoteProviderFailure(run, resultErr, lastProviderFailure)
	run.ResultPath = resultPath
	if err := accountMissionTokenUsage(ctx, store, run); err != nil {
		runMu.Unlock()
		return err
	}
	if err := emitStateTransitionEvents(store, run, prevRuntime, prevTask); err != nil {
		runMu.Unlock()
		return err
	}
	if err := appendLifecycleEvent(store, run, "run.completed", map[string]any{
		"runtime_state": run.RuntimeState,
		"task_state":    run.TaskState,
	}); err != nil {
		runMu.Unlock()
		return err
	}
	runMu.Unlock()
	return store.UpsertRun(ctx, run)
}

func accountMissionTokenUsage(ctx context.Context, store *storepkg.Store, run *schema.RunRecord) error {
	if store == nil || run == nil || strings.TrimSpace(run.MissionRunID) == "" {
		return nil
	}
	workspaceID := strings.TrimSpace(run.WorkspaceID)
	if workspaceID == "" {
		missionRun, err := store.GetMissionRun(ctx, run.MissionRunID)
		if err != nil {
			return err
		}
		workspaceID = strings.TrimSpace(missionRun.WorkspaceID)
	}
	return store.WithMissionRunLock(workspaceID, run.MissionRunID, func() error {
		missionRun, err := store.GetMissionRun(ctx, run.MissionRunID)
		if err != nil {
			return err
		}
		tokenbudget.ApplyMissionRunUsage(missionRun, run)
		autoiteration.ApplyRunUsage(missionRun, run)
		return mission.PersistMissionRunLocalFirstUnlocked(ctx, store, missionRun, nil, mission.ArtifactDeps{})
	})
}

func isRunTimeoutError(runCtx context.Context, err error) bool {
	return runCtx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded)
}

func markRunTimeout(store *storepkg.Store, run *schema.RunRecord) {
	run.RuntimeState = schema.RuntimeFailed
	run.TaskState = schema.TaskRetryable
	run.ErrorCode = errs.CodeRunTimeout
	run.ErrorMessage = fmt.Sprintf("run exceeded the absolute timeout after %ds", run.RunTimeoutSeconds)
	_ = appendLifecycleEvent(store, run, "run.timeout", map[string]any{
		"timeout_seconds": run.RunTimeoutSeconds,
		"deadline_at":     run.DeadlineAt,
	})
}

func SpawnDetachedSupervisor(runID string, deps SpawnDeps) error {
	if deps.Executable == nil {
		return errs.Wrap(errs.CodeInternal, "missing executable resolver", nil)
	}
	if deps.OpenFile == nil {
		deps.OpenFile = os.OpenFile
	}
	if deps.Pipe == nil {
		deps.Pipe = os.Pipe
	}
	if deps.Command == nil {
		deps.Command = exec.Command
	}
	if deps.LoadRun == nil {
		return errs.Wrap(errs.CodeInternal, "missing run loader", nil)
	}

	exe, err := deps.Executable()
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "resolve orxtr executable", err)
	}
	devNull, err := deps.OpenFile(os.DevNull, os.O_RDWR, 0o600)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open /dev/null", err)
	}
	defer func() { _ = devNull.Close() }()
	ackReader, ackWriter, err := deps.Pipe()
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open detached supervisor startup ack pipe", err)
	}
	defer func() { _ = ackReader.Close() }()
	cmd := deps.Command(exe, "internal", "supervise", runID)
	cmd.Stdout = devNull
	cmd.Stderr = devNull
	cmd.Stdin = devNull
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = append(cmd.ExtraFiles, ackWriter)
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d", detachedStartupAckFDEnv, 3+len(cmd.ExtraFiles)-1))
	if err := cmd.Start(); err != nil {
		_ = ackWriter.Close()
		return errs.Wrap(errs.CodeInternal, "start detached supervisor", err)
	}
	_ = ackWriter.Close()

	ackCh := make(chan error, 1)
	go func() {
		var buf [1]byte
		_, err := ackReader.Read(buf[:])
		if err != nil {
			ackCh <- err
			return
		}
		ackCh <- nil
	}()
	exitCh := make(chan error, 1)
	go func() {
		exitCh <- cmd.Wait()
	}()

	select {
	case ackErr := <-ackCh:
		if ackErr == nil {
			return nil
		}
		<-exitCh
	case <-exitCh:
		if ackErr := <-ackCh; ackErr == nil {
			return nil
		}
	}

	run, runErr := deps.LoadRun(context.Background(), runID)
	if runErr == nil && detachedRunStarted(run) {
		return nil
	}
	return errs.Wrap(errs.CodeInternal, "detached supervisor exited before reporting startup", nil)
}

func SuperviseRun(ctx context.Context, runID string, deps SuperviseDeps) error {
	if deps.OpenStore == nil {
		return errs.Wrap(errs.CodeInternal, "missing store opener", nil)
	}
	if deps.ExecuteRunChain == nil {
		return errs.Wrap(errs.CodeInternal, "missing run chain executor", nil)
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	pidFn := deps.PID
	if pidFn == nil {
		pidFn = os.Getpid
	}
	store, err := deps.OpenStore()
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	run, err := store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	run.SupervisorPID = pidFn()
	run.UpdatedAt = schema.NowRFC3339(nowFn())
	if err := store.UpsertRun(ctx, run); err != nil {
		return err
	}
	if err := writeDetachedStartupAck(); err != nil {
		return err
	}
	finalRun, err := deps.ExecuteRunChain(ctx, store, run)
	if err != nil {
		return err
	}
	if finalRun != nil && deps.NotifyDetachedRun != nil {
		_ = deps.NotifyDetachedRun(ctx, store, finalRun)
	}
	return nil
}

func detachedRunStarted(run *schema.RunRecord) bool {
	if run == nil {
		return false
	}
	return run.SupervisorPID > 0 || isTerminal(run.RuntimeState)
}

func writeDetachedStartupAck() error {
	fdText := os.Getenv(detachedStartupAckFDEnv)
	if fdText == "" {
		return nil
	}
	fd, err := strconv.Atoi(fdText)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "parse detached supervisor startup ack fd", err)
	}
	file := os.NewFile(uintptr(fd), "detached-supervisor-startup-ack")
	if file == nil {
		return errs.Wrap(errs.CodeInternal, "open detached supervisor startup ack file", nil)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Write([]byte{1}); err != nil {
		return errs.Wrap(errs.CodeInternal, "write detached supervisor startup ack", err)
	}
	return nil
}

func shouldEmitWaitingProgress(runtimeState string) bool {
	switch runtimeState {
	case schema.RuntimeStarting, schema.RuntimeRunning, schema.RuntimeStalled:
		return true
	default:
		return false
	}
}

func appendLifecycleEvent(store *storepkg.Store, run *schema.RunRecord, eventType string, payload map[string]any) error {
	return store.AppendEvent(run, schema.ProviderEvent{
		Source:  "orxtr",
		Type:    eventType,
		Payload: payload,
	})
}

func emitStateTransitionEvents(store *storepkg.Store, run *schema.RunRecord, previousRuntime, previousTask string) error {
	if previousRuntime != run.RuntimeState {
		if err := appendLifecycleEvent(store, run, "runtime.state.changed", map[string]any{
			"from": previousRuntime,
			"to":   run.RuntimeState,
		}); err != nil {
			return err
		}
	}
	if previousTask != run.TaskState {
		if err := appendLifecycleEvent(store, run, "task.state.changed", map[string]any{
			"from": previousTask,
			"to":   run.TaskState,
		}); err != nil {
			return err
		}
	}
	return nil
}

func isTerminal(runtimeState string) bool {
	switch runtimeState {
	case schema.RuntimeCompleted, schema.RuntimeFailed, schema.RuntimeInterrupted:
		return true
	default:
		return false
	}
}

type providerFailure struct {
	Detail string
	Code   string
}

func promoteProviderFailure(run *schema.RunRecord, resultErr error, failure providerFailure) {
	if run == nil || failure.Detail == "" {
		return
	}
	if !shouldPreferProviderFailure(run, resultErr) {
		return
	}
	if failure.Code != "" {
		run.ProviderErrorCode = failure.Code
	}
	code := providerFailureCode(failure.Detail)
	switch {
	case code == errs.CodeProviderAuthRequired:
		run.ErrorCode = code
	case run.ErrorCode == "" || run.ErrorCode == errs.CodeResultInvalid:
		run.ErrorCode = code
	}
	run.ErrorMessage = failure.Detail
}

func shouldPreferProviderFailure(run *schema.RunRecord, resultErr error) bool {
	if run == nil {
		return false
	}
	msg := strings.TrimSpace(run.ErrorMessage)
	if msg == "" {
		return true
	}
	if run.ErrorCode == errs.CodeResultInvalid {
		return true
	}
	if resultErr != nil && msg == strings.TrimSpace(resultErr.Error()) {
		return true
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "result.json") || strings.Contains(lower, "structured output")
}

func providerFailureDetails(providerName string, event schema.ProviderEvent) providerFailure {
	switch event.Type {
	case "provider.turn.failed", "provider.error":
	default:
		return providerFailure{}
	}
	return providerFailure{
		Detail: normalizeProviderFailure(firstNonEmptyString(
			deepPayloadString(event.Payload, "result"),
			deepPayloadString(event.Payload, "message"),
			deepPayloadString(event.Payload, "text"),
		)),
		Code: strings.TrimSpace(providercore.ExtractProviderErrorCode(providerName, event.Payload)),
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func normalizeProviderFailure(text string) string {
	if text == "" {
		return ""
	}
	return strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
}

func providerFailureCode(detail string) string {
	if isProviderAuthFailure(detail) {
		return errs.CodeProviderAuthRequired
	}
	return errs.CodeProviderRuntime
}

func isProviderAuthFailure(detail string) bool {
	lower := strings.ToLower(strings.TrimSpace(detail))
	switch {
	case strings.Contains(lower, "refresh_token_reused"),
		strings.Contains(lower, "access token could not be refreshed"),
		strings.Contains(lower, "please try signing in again"),
		strings.Contains(lower, "please log out and sign in again"),
		strings.Contains(lower, "sign in again with `codex auth`"),
		strings.Contains(lower, "authentication failed during execution"):
		return true
	default:
		return false
	}
}

func deepPayloadString(value any, key string) string {
	switch typed := value.(type) {
	case map[string]any:
		if direct, ok := typed[key]; ok {
			if text := payloadStringValue(direct); text != "" {
				return text
			}
		}
		for _, nested := range typed {
			if text := deepPayloadString(nested, key); text != "" {
				return text
			}
		}
	case []any:
		for _, nested := range typed {
			if text := deepPayloadString(nested, key); text != "" {
				return text
			}
		}
	}
	return ""
}

func payloadStringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []string:
		return strings.TrimSpace(strings.Join(typed, " "))
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := payloadStringValue(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, " "))
	default:
		return ""
	}
}
