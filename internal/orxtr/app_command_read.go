package orxtr

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mssoftjp/orxtr/internal/eventlog"
	"github.com/mssoftjp/orxtr/internal/filewatch"
	"github.com/mssoftjp/orxtr/internal/mission"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

func (a *App) runStatus(ctx context.Context, args []string) int {
	fs := a.newFlagSet("status")
	var jsonOut, watch, follow bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&watch, "watch", false, "Watch status continuously")
	fs.BoolVar(&follow, "follow", false, "Follow the auto-continue run chain")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()
	resolve := func() (*RunRecord, error) {
		runID := ""
		if len(fs.Args()) > 0 {
			runID = fs.Args()[0]
		}
		return a.loadReadableRun(ctx, store, runID, false, follow)
	}
	if !watch {
		run, err := resolve()
		if err != nil {
			return a.renderError(err)
		}
		if err := renderStatusEnvelope(a, ctx, store, run, follow, jsonOut); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	for {
		run, err := resolve()
		if err != nil {
			return a.renderError(err)
		}
		if err := renderStatusEnvelope(a, ctx, store, run, follow, jsonOut); err != nil {
			return a.renderError(err)
		}
		if err := waitForRunSnapshotChange(ctx, store, run, 0); err != nil {
			return a.renderError(err)
		}
	}
}

func (a *App) runRuns(ctx context.Context, args []string) int {
	fs := a.newFlagSet("runs")
	var jsonOut, all, activeOnly bool
	limit := 20
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&all, "all", false, "List runs across all workspaces")
	fs.BoolVar(&activeOnly, "active", false, "Only show active runs")
	fs.IntVar(&limit, "limit", limit, "Maximum number of runs to show")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if len(fs.Args()) > 0 {
		a.printCommandHelp("runs", fs)
		return 40
	}
	if limit <= 0 {
		return a.renderError(Wrap(CodeConfigInvalid, "limit must be >= 1", nil))
	}
	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()

	workspaceID := ""
	if !all {
		workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
		if err != nil {
			return a.renderError(err)
		}
		workspaceID = workspace.WorkspaceID
	}
	storeLimit := limit
	if activeOnly {
		storeLimit = 0
	}
	runs, err := store.ListRuns(ctx, workspaceID, storeLimit, activeOnly)
	if err != nil {
		return a.renderError(err)
	}
	envelopes := make([]RunEnvelope, 0, len(runs))
	for _, run := range runs {
		recovered, err := supervision.RecoverRunForRead(ctx, store, run, readDeps())
		if err != nil {
			return a.renderError(err)
		}
		if activeOnly && !IsActive(recovered.RuntimeState) {
			continue
		}
		envelope := BuildEnvelope(recovered, store.PathsForRun(recovered))
		envelopes = append(envelopes, envelope)
	}
	sort.Slice(envelopes, func(i, j int) bool {
		if envelopes[i].UpdatedAt == envelopes[j].UpdatedAt {
			return envelopes[i].RunID > envelopes[j].RunID
		}
		return envelopes[i].UpdatedAt > envelopes[j].UpdatedAt
	})
	if limit > 0 && len(envelopes) > limit {
		envelopes = envelopes[:limit]
	}
	a.renderRuns(envelopes, all, jsonOut)
	return 0
}

func (a *App) runShow(ctx context.Context, args []string) int {
	fs := a.newFlagSet("show")
	var jsonOut, eventsOut, stderrOut, decisionsOut, follow, watch bool
	fs.BoolVar(&jsonOut, "json", false, "Output result as JSON")
	fs.BoolVar(&eventsOut, "events", false, "Show normalized events (JSONL)")
	fs.BoolVar(&stderrOut, "stderr", false, "Show provider stderr log")
	fs.BoolVar(&decisionsOut, "decisions", false, "Show supervisory decisions")
	fs.BoolVar(&follow, "follow", false, "Follow the auto-continue run chain")
	fs.BoolVar(&watch, "watch", false, "Follow live event output until the run becomes terminal")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	if watch && !eventsOut {
		return a.renderError(Wrap(CodeConfigInvalid, "--watch currently requires --events", nil))
	}
	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()
	runID := ""
	if len(fs.Args()) > 0 {
		runID = fs.Args()[0]
	}
	run, err := a.loadReadableRun(ctx, store, runID, false, follow)
	if err != nil {
		return a.renderError(err)
	}
	paths := store.PathsForRun(run)
	if eventsOut {
		if watch {
			if err := a.watchRunEvents(ctx, store, run.RunID, follow); err != nil {
				return a.renderError(err)
			}
			return 0
		}
		if err := a.streamFile(paths.NormalizedEvent); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if stderrOut {
		if err := a.streamFile(paths.StderrLog); err != nil {
			return a.renderError(err)
		}
		return 0
	}
	if decisionsOut {
		return a.renderDecisions(ctx, store, run, follow)
	}
	var lineage []*RunRecord
	if follow {
		lineage, err = decisionLineage(ctx, store, run)
		if err != nil {
			return a.renderError(err)
		}
	}
	var missionSnapshot *Mission
	var missionRun *MissionRun
	if run.MissionPath != "" {
		missionSnapshot, _ = loadMissionSnapshot(store, run)
		if strings.TrimSpace(run.MissionRunID) != "" {
			missionRun, _ = store.GetMissionRun(ctx, run.MissionRunID)
		}
	}
	envelope := BuildEnvelope(run, paths)
	var decisions []SupervisoryDecision
	if run.MissionPath != "" {
		decisions, _ = a.readDecisions(ctx, store, run, follow)
	}
	stderrTail := ""
	if shouldShowStderrTail(envelope) {
		stderrTail = readStderrTail(paths.StderrLog, 8)
	}
	a.renderShowWithDetails(envelope, lineage, missionRun, missionSnapshot, decisions, stderrTail, jsonOut)
	return 0
}

func (a *App) watchRunEvents(ctx context.Context, store *Store, anchorRunID string, follow bool) error {
	if store == nil {
		return Wrap(CodeInternal, "missing store", nil)
	}
	resolve := func() (*RunRecord, error) {
		return a.loadReadableRun(ctx, store, anchorRunID, false, follow)
	}
	current, err := resolve()
	if err != nil {
		return err
	}
	for {
		currentID := current.RunID
		paths := store.PathsForRun(current)
		runJSONPath := rundir.RunJSONPath(paths.RunDir)
		if err := eventlog.TailFile(ctx, paths.NormalizedEvent, a.stdout, eventlog.TailOptions{
			PollInterval: 100 * time.Millisecond,
			WakePaths:    []string{runJSONPath},
			StopWhen: func() bool {
				latest, err := resolve()
				if err != nil {
					return true
				}
				return latest.RunID != currentID || !IsActive(latest.RuntimeState)
			},
		}); err != nil {
			return err
		}
		latest, err := resolve()
		if err != nil {
			return err
		}
		if latest.RunID == currentID {
			return nil
		}
		current = latest
	}
}

func (a *App) runCancel(ctx context.Context, args []string) int {
	fs := a.newFlagSet("cancel")
	var follow bool
	fs.BoolVar(&follow, "follow", false, "Follow the auto-continue run chain")
	if code, handled := a.parseFlagSet(fs, args); handled {
		return code
	}
	store, err := openStore()
	if err != nil {
		return a.renderError(err)
	}
	defer func() { _ = store.Close() }()
	runID := ""
	if len(fs.Args()) > 0 {
		runID = fs.Args()[0]
	}
	run, err := a.loadReadableRun(ctx, store, runID, true, follow)
	if err != nil {
		return a.renderError(err)
	}
	if _, err := cancelActiveRunAndWait(ctx, store, run, 0); err != nil {
		return a.renderError(err)
	}
	return 0
}

func cancelActiveRunAndWait(ctx context.Context, store *Store, run *RunRecord, timeout time.Duration) (*RunRecord, error) {
	if run == nil || !IsActive(run.RuntimeState) {
		return nil, Wrap(CodeRunNotFound, "no active run to cancel", nil)
	}
	cancelPath := rundir.CancelRequestedPath(store.PathsForRun(run).RunDir)
	if err := WriteFileAtomic(cancelPath, []byte(nowRFC3339(timeNow())+"\n"), 0o600); err != nil {
		return nil, Wrap(CodeInternal, "write cancel request", err)
	}
	if run.SupervisorPID > 0 {
		_ = syscall.Kill(run.SupervisorPID, syscall.SIGINT)
	}
	if run.ProviderPID > 0 {
		_ = syscall.Kill(-run.ProviderPID, syscall.SIGINT)
	}
	waitCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	for {
		current, currentErr := store.GetRun(waitCtx, run.RunID)
		if currentErr != nil {
			return nil, currentErr
		}
		current, currentErr = supervision.RecoverRunForRead(waitCtx, store, current, readDeps())
		if currentErr != nil {
			return nil, currentErr
		}
		if !IsActive(current.RuntimeState) {
			if cancelRecoveryState(current) {
				current.ErrorCode = ""
				current.ErrorMessage = "run canceled"
				current.UpdatedAt = nowRFC3339(timeNow())
				if current.EndedAt == "" {
					current.EndedAt = current.UpdatedAt
				}
				if err := store.UpsertRun(waitCtx, current); err != nil {
					return nil, err
				}
			}
			return current, nil
		}
		if err := waitForRunSnapshotChange(waitCtx, store, current, 250*time.Millisecond); err != nil {
			return current, err
		}
	}
}

func renderStatusEnvelope(a *App, ctx context.Context, store *Store, run *RunRecord, follow bool, jsonOut bool) error {
	if a == nil || run == nil {
		return nil
	}
	var (
		lineage []*RunRecord
		err     error
	)
	if follow {
		lineage, err = decisionLineage(ctx, store, run)
		if err != nil {
			return err
		}
	}
	paths := store.PathsForRun(run)
	envelope := BuildEnvelope(run, paths)
	if jsonOut {
		return a.writeJSON(envelope)
	}
	decisionCount := 0
	if run.MissionPath != "" {
		decisions, err := a.readDecisions(ctx, store, run, follow)
		if err != nil {
			return err
		}
		decisionCount = len(decisions)
		if presented, err := a.presentScreenPage(buildRunStatusScreenPage(envelope, len(lineage), decisionCount)); presented {
			return err
		}
	} else if presented, err := a.presentScreenPage(buildRunStatusScreenPage(envelope, len(lineage), 0)); presented {
		return err
	}
	line := fmt.Sprintf("%s %s %s %s", run.RunID, SummaryStatus(run), run.RuntimeState, run.TaskState)
	if len(lineage) > 1 {
		line += fmt.Sprintf(" chain=%d", len(lineage))
	}
	if run.MissionPath != "" {
		line += fmt.Sprintf(" mission=%s", run.MissionPath)
		if decisionCount > 0 {
			line += fmt.Sprintf(" decisions=%d", decisionCount)
		}
	}
	_, _ = fmt.Fprintln(a.stdout, line)
	return nil
}

func waitForRunSnapshotChange(ctx context.Context, store *Store, run *RunRecord, fallback time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store == nil || run == nil {
		return nil
	}
	runPath := rundir.RunJSONPath(store.PathsForRun(run).RunDir)
	watcher, err := filewatch.New(runPath, runPath+".tmp")
	if err == nil {
		defer func() { _ = watcher.Close() }()
		if fallback > 0 {
			_, err = watcher.WaitOrTimeout(ctx, fallback)
			return err
		}
		return watcher.Wait(ctx)
	}
	if fallback <= 0 {
		fallback = 250 * time.Millisecond
	}
	timer := time.NewTimer(fallback)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func cancelRecoveryState(run *RunRecord) bool {
	if run == nil || run.RuntimeState != RuntimeInterrupted {
		return false
	}
	if run.ErrorCode != CodeInternal {
		return false
	}
	switch run.ErrorMessage {
	case "active process disappeared during recovery", "run was marked interrupted during recovery":
		return true
	default:
		return false
	}
}

func (a *App) renderDecisions(ctx context.Context, store *Store, run *RunRecord, follow bool) int {
	decisions, err := a.readDecisions(ctx, store, run, follow)
	if err != nil {
		return a.renderError(err)
	}
	if len(decisions) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "no supervisory decisions recorded")
		return 0
	}
	for i, d := range decisions {
		if i > 0 {
			_, _ = fmt.Fprintln(a.stdout)
		}
		_, _ = fmt.Fprintf(a.stdout, "Decision %d\n", i+1)
		_, _ = fmt.Fprintf(a.stdout, "  run:           %s\n", d.RunID)
		_, _ = fmt.Fprintf(a.stdout, "  time:          %s\n", d.TS)
		if d.Type != "" {
			_, _ = fmt.Fprintf(a.stdout, "  type:          %s\n", d.Type)
		}
		_, _ = fmt.Fprintf(a.stdout, "  response:      %s\n", d.Response)
		_, _ = fmt.Fprintf(a.stdout, "  policy:        %s\n", d.PolicyRef)
		if d.EvaluatorRunID != "" {
			_, _ = fmt.Fprintf(a.stdout, "  evaluator_run: %s\n", d.EvaluatorRunID)
		}
		if d.EvaluatorModel != "" {
			_, _ = fmt.Fprintf(a.stdout, "  model:         %s\n", d.EvaluatorModel)
		}
		if d.Confidence > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  confidence:    %.2f\n", d.Confidence)
		}
		if d.LatencyMS > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  latency_ms:    %d\n", d.LatencyMS)
		}
		if d.InputTokens > 0 || d.OutputTokens > 0 {
			_, _ = fmt.Fprintf(a.stdout, "  tokens:        in=%d out=%d\n", d.InputTokens, d.OutputTokens)
		}
		if d.FallbackUsed {
			_, _ = fmt.Fprintf(a.stdout, "  fallback:      true\n")
		}
		writeLabeledBlock(a.stdout, a.style, "question:", d.AgentQuestion)
		writeLabeledBlock(a.stdout, a.style, "justification:", d.Justification)
		writeLabeledBlock(a.stdout, a.style, "detail:", d.Detail)
		writeLabeledBlock(a.stdout, a.style, "fallback_reason:", d.FallbackReason)
		writeLabeledBlock(a.stdout, a.style, "assessment:", formatDecisionAssessment(d.Assessment))
	}
	return 0
}

func (a *App) readDecisions(ctx context.Context, store *Store, run *RunRecord, follow bool) ([]SupervisoryDecision, error) {
	if run == nil {
		return nil, nil
	}
	runs := []*RunRecord{run}
	if follow {
		lineage, err := decisionLineage(ctx, store, run)
		if err != nil {
			return nil, err
		}
		runs = lineage
	}

	var all []SupervisoryDecision
	for _, chainRun := range runs {
		decisions, err := mission.ReadDecisions(store.PathsForRun(chainRun).DecisionsJSONL)
		if err != nil {
			return nil, err
		}
		all = append(all, decisions...)
	}
	return all, nil
}

func decisionLineage(ctx context.Context, store *Store, run *RunRecord) ([]*RunRecord, error) {
	if run == nil {
		return nil, nil
	}
	seen := map[string]struct{}{}
	var reversed []*RunRecord
	current := run
	for current != nil {
		if _, ok := seen[current.RunID]; ok {
			return nil, Wrap(CodeInternal, "run continuation chain contains a cycle", nil)
		}
		seen[current.RunID] = struct{}{}
		reversed = append(reversed, current)
		if current.ContinueOfRunID == "" {
			break
		}
		parent, err := store.GetRun(ctx, current.ContinueOfRunID)
		if err != nil {
			return nil, err
		}
		current = parent
	}

	lineage := make([]*RunRecord, 0, len(reversed))
	for i := len(reversed) - 1; i >= 0; i-- {
		lineage = append(lineage, reversed[i])
	}
	return lineage, nil
}

func shouldShowStderrTail(envelope RunEnvelope) bool {
	switch {
	case envelope.ErrorCode != "":
		return true
	case envelope.ErrorMessage != "":
		return true
	case envelope.RuntimeState == RuntimeFailed, envelope.RuntimeState == RuntimeInterrupted:
		return true
	case envelope.TaskState == TaskBlocked, envelope.TaskState == TaskRetryable, envelope.TaskState == TaskPartial:
		return true
	default:
		return false
	}
}

func readStderrTail(path string, maxLines int) string {
	if path == "" || maxLines <= 0 {
		return ""
	}
	data, err := osReadFile(path)
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= maxLines {
		return text
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}
