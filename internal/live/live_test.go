package live

import (
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestApplyProviderEvent(t *testing.T) {
	run := &schema.RunRecord{RuntimeState: schema.RuntimeQueued}
	ApplyProviderEvent(run, schema.ProviderEvent{
		TS:        "2026-03-18T00:00:00Z",
		Type:      "provider.thread.started",
		SessionID: "session-1",
		Payload: map[string]any{
			"model": "claude-opus-4-6",
			"usage": map[string]any{
				"input_tokens": 40,
			},
		},
	}, time.Second)
	if run.UpdatedAt != "2026-03-18T00:00:00Z" || run.LastEventAt != "2026-03-18T00:00:00Z" || run.ProviderSessionID != "session-1" || run.ObservedModel != "claude-opus-4-6" || run.InputTokens != 40 {
		t.Fatalf("ApplyProviderEvent(thread.started) = %#v", run)
	}

	ApplyProviderEvent(run, schema.ProviderEvent{
		TS:   "2026-03-18T00:00:01Z",
		Type: "provider.item.started",
		Payload: map[string]any{
			"item": map[string]any{
				"message": map[string]any{
					"model": "claude-opus-4-6",
				},
			},
			"usage": map[string]any{
				"output_tokens": 15,
				"total_tokens":  55,
			},
		},
	}, time.Second)
	if run.RuntimeState != schema.RuntimeRunning {
		t.Fatalf("runtime after item.started = %q", run.RuntimeState)
	}
	if run.OutputTokens != 15 || run.TotalTokens != 55 || !run.TokenUsageReliable {
		t.Fatalf("usage after item.started = %#v", run)
	}
	ApplyProviderEvent(run, schema.ProviderEvent{TS: "2026-03-18T00:00:01Z", Type: "provider.turn.completed"}, time.Second)
	if run.RuntimeState != schema.RuntimeRunning || run.TurnCount != 1 {
		t.Fatalf("state after turn.completed = %#v", run)
	}
	ApplyProviderEvent(run, schema.ProviderEvent{TS: "2026-03-18T00:00:02Z", Type: "provider.error"}, time.Second)
	if run.RuntimeState != schema.RuntimeFailed {
		t.Fatalf("runtime after provider.error = %q", run.RuntimeState)
	}
}

func TestRecoverActiveRun(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)

	if RecoverActiveRun(&schema.RunRecord{RuntimeState: schema.RuntimeQueued}, now, time.Second) {
		t.Fatal("RecoverActiveRun(non-active) = true")
	}

	if RecoverActiveRun(&schema.RunRecord{RuntimeState: schema.RuntimeRunning, SupervisorPID: os.Getpid()}, now, time.Second) {
		t.Fatal("RecoverActiveRun(alive pid) = true")
	}

	run := &schema.RunRecord{RuntimeState: schema.RuntimeRunning, TaskState: schema.TaskInProgress}
	if !RecoverActiveRun(run, now, time.Second) {
		t.Fatal("RecoverActiveRun(disappeared) = false")
	}
	if run.RuntimeState != schema.RuntimeInterrupted || run.TaskState != schema.TaskRetryable {
		t.Fatalf("recovered run = %#v", run)
	}
	if run.ErrorCode != "E_INTERNAL" || run.ErrorMessage != "active process disappeared during recovery" {
		t.Fatalf("recovered error fields = %#v", run)
	}

	run2 := &schema.RunRecord{
		RuntimeState: schema.RuntimeStarting,
		TaskState:    schema.TaskBlocked,
		ErrorCode:    "E_KEEP",
		ErrorMessage: "keep",
	}
	if !RecoverActiveRun(run2, now, 0) {
		t.Fatal("RecoverActiveRun(zero heartbeat) = false")
	}
	if run2.TaskState != schema.TaskBlocked || run2.ErrorCode != "E_KEEP" || run2.ErrorMessage != "keep" {
		t.Fatalf("recovered preserved fields = %#v", run2)
	}

	run3 := &schema.RunRecord{RuntimeState: schema.RuntimeRunning}
	if !RecoverActiveRun(run3, now, 0) {
		t.Fatal("RecoverActiveRun(zero heartbeat empty message) = false")
	}
	if run3.ErrorMessage != "run was marked interrupted during recovery" {
		t.Fatalf("zero heartbeat message = %#v", run3)
	}
}

func TestMarkStalled(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)

	run := &schema.RunRecord{RuntimeState: schema.RuntimeCompleted}
	MarkStalled(run, now, time.Second)
	if run.RuntimeState != schema.RuntimeCompleted {
		t.Fatalf("completed run changed = %#v", run)
	}

	run = &schema.RunRecord{RuntimeState: schema.RuntimeRunning}
	MarkStalled(run, now, time.Second)
	if run.RuntimeState != schema.RuntimeRunning {
		t.Fatalf("running without event changed = %#v", run)
	}

	run = &schema.RunRecord{RuntimeState: schema.RuntimeRunning, LastEventAt: "bad"}
	MarkStalled(run, now, time.Second)
	if run.RuntimeState != schema.RuntimeRunning {
		t.Fatalf("running with bad ts changed = %#v", run)
	}

	run = &schema.RunRecord{
		RuntimeState: schema.RuntimeStarting,
		LastEventAt:  schema.NowRFC3339(now.Add(-2 * time.Second)),
	}
	MarkStalled(run, now, time.Second)
	if run.RuntimeState != schema.RuntimeStalled || run.UpdatedAt == "" {
		t.Fatalf("stalled run = %#v", run)
	}
}

func TestFinalizeRun(t *testing.T) {
	errCode := func(err error) string {
		if err == nil {
			return ""
		}
		return "E_MAPPED"
	}

	run := &schema.RunRecord{TokenBudgetTotal: 120, InputTokens: 70, OutputTokens: 35, TotalTokens: 105, TokenUsageReliable: true}
	result := &schema.ProviderResult{TaskState: schema.TaskDone}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 0}, result, nil, true, false, false, "E_RESULT_INVALID", errCode)
	if run.RuntimeState != schema.RuntimeCompleted || run.TaskState != schema.TaskDone || run.Result != result || run.TokenBudgetRemaining != 15 {
		t.Fatalf("finalize completed = %#v", run)
	}

	run = &schema.RunRecord{}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 0}, nil, errors.New("bad result"), true, false, false, "E_RESULT_INVALID", errCode)
	if run.RuntimeState != schema.RuntimeCompleted || run.TaskState != schema.TaskRetryable || run.ErrorCode != "E_RESULT_INVALID" {
		t.Fatalf("finalize completed invalid result = %#v", run)
	}

	run = &schema.RunRecord{ModifiedByRun: []string{"index.html"}}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 0}, nil, errors.New("bad result"), true, false, false, "E_RESULT_INVALID", errCode)
	if run.RuntimeState != schema.RuntimeCompleted || run.TaskState != schema.TaskPartial || run.ErrorCode != "E_RESULT_INVALID" {
		t.Fatalf("finalize partial output = %#v", run)
	}

	run = &schema.RunRecord{
		ChangedPaths:  []string{"dirty.go"},
		ModifiedByRun: []string{},
	}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 0}, nil, errors.New("bad result"), true, false, false, "E_RESULT_INVALID", errCode)
	if run.RuntimeState != schema.RuntimeCompleted || run.TaskState != schema.TaskRetryable || run.ErrorCode != "E_RESULT_INVALID" {
		t.Fatalf("finalize dirty workspace without edits = %#v", run)
	}

	run = &schema.RunRecord{}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 1, Signal: "TERM"}, nil, errors.New("provider failed"), false, true, false, "E_RESULT_INVALID", errCode)
	if run.RuntimeState != schema.RuntimeFailed || run.TaskState != schema.TaskRetryable || run.ErrorCode != "E_MAPPED" || run.Signal != "TERM" {
		t.Fatalf("finalize failed = %#v", run)
	}

	run = &schema.RunRecord{}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 0}, nil, nil, false, false, true, "E_RESULT_INVALID", errCode)
	if run.RuntimeState != schema.RuntimeInterrupted {
		t.Fatalf("finalize interrupted = %#v", run)
	}

	run = &schema.RunRecord{}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 0}, nil, nil, false, false, false, "E_RESULT_INVALID", errCode)
	if run.RuntimeState != schema.RuntimeFailed || run.TaskState != schema.TaskRetryable {
		t.Fatalf("finalize default = %#v", run)
	}

	run = &schema.RunRecord{TokenBudgetTotal: 120}
	FinalizeRun(run, schema.ExitStatus{ExitCode: 0}, &schema.ProviderResult{TaskState: schema.TaskDone}, nil, true, false, false, "E_RESULT_INVALID", errCode)
	if run.TokenBudgetStatus != schema.TokenBudgetStatusUsageUnavailable || run.TokenBudgetReason != "budget_usage_unavailable_run" {
		t.Fatalf("finalize missing usage budget = %#v", run)
	}
}

func TestStatePredicatesAndEnvelope(t *testing.T) {
	if !IsActive(schema.RuntimeRunning) || IsActive(schema.RuntimeQueued) {
		t.Fatal("IsActive() unexpected result")
	}
	if !IsTerminal(schema.RuntimeCompleted) || IsTerminal(schema.RuntimeRunning) {
		t.Fatal("IsTerminal() unexpected result")
	}

	doneRun := &schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskDone}
	if !IsDone(doneRun) {
		t.Fatal("IsDone(done) = false")
	}
	if NeedsFollowUp(&schema.RunRecord{RuntimeState: schema.RuntimeRunning, TaskState: schema.TaskRetryable}) {
		t.Fatal("NeedsFollowUp(active) = true")
	}
	if !NeedsFollowUp(&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskNeedsInput}) {
		t.Fatal("NeedsFollowUp(needs_input) = false")
	}
	if !NeedsFollowUp(&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskPartial}) {
		t.Fatal("NeedsFollowUp(partial_output) = false")
	}
	if NeedsFollowUp(doneRun) {
		t.Fatal("NeedsFollowUp(done) = true")
	}

	run := &schema.RunRecord{
		RunID:                 "run_1",
		WorkspaceID:           "ws",
		WorkspaceRoot:         "/tmp/ws",
		InvocationCWD:         "/tmp/ws",
		Provider:              schema.ProviderCodex,
		ProviderSessionID:     "s",
		Mode:                  schema.ModeMutate,
		Model:                 "m",
		ObservedModel:         "m-observed",
		ContinueOfRunID:       "run_0",
		RuntimeState:          schema.RuntimeCompleted,
		TaskState:             schema.TaskRetryable,
		AutoContinue:          true,
		AutoContinueLimit:     2,
		AutoContinueAttempt:   1,
		ContinuedByRunID:      "run_2",
		CreatedAt:             "c",
		UpdatedAt:             "u",
		EndedAt:               "e",
		ChangedPaths:          []string{"b", "a"},
		ModifiedByRun:         []string{"a"},
		NativeInstructionPath: []string{"AGENTS.md"},
		Result:                &schema.ProviderResult{TaskState: schema.TaskRetryable},
		DriftCorrection:       &schema.DriftCorrection{Explanation: "Refocus on the requested scope.", Suggestion: "Only edit the handler files."},
		MissionPath:           "/tmp/mission.toml",
		MissionHash:           "mission-hash",
		ErrorCode:             "E_RESULT_INVALID",
		ErrorMessage:          "provider returned invalid json",
		TurnCount:             3,
	}
	paths := schema.RunPaths{RunDir: "/tmp/run"}
	envelope := BuildEnvelope(run, paths)
	if !envelope.IsTerminal || envelope.IsDone || !envelope.NeedsFollowUp {
		t.Fatalf("BuildEnvelope flags = %#v", envelope)
	}
	if !reflect.DeepEqual(envelope.ChangedPaths, []string{"b", "a"}) || envelope.Paths.RunDir != "/tmp/run" {
		t.Fatalf("BuildEnvelope content = %#v", envelope)
	}
	if !reflect.DeepEqual(envelope.ModifiedByRun, []string{"a"}) {
		t.Fatalf("BuildEnvelope modified_by_run = %#v", envelope.ModifiedByRun)
	}
	if envelope.Model != "m-observed" || envelope.RequestedModel != "m" || envelope.ModelSource != "observed" {
		t.Fatalf("BuildEnvelope model fields = %#v", envelope)
	}
	if envelope.TurnCount != run.TurnCount {
		t.Fatalf("BuildEnvelope turn_count = %d, want %d", envelope.TurnCount, run.TurnCount)
	}
	if envelope.MissionPath != run.MissionPath || envelope.MissionHash != run.MissionHash {
		t.Fatalf("BuildEnvelope mission = %q/%q, want %q/%q", envelope.MissionPath, envelope.MissionHash, run.MissionPath, run.MissionHash)
	}
	if envelope.ErrorCode != run.ErrorCode || envelope.ErrorMessage != run.ErrorMessage {
		t.Fatalf("BuildEnvelope error = %q/%q, want %q/%q", envelope.ErrorCode, envelope.ErrorMessage, run.ErrorCode, run.ErrorMessage)
	}
	if envelope.DriftCorrection == nil || envelope.DriftCorrection.Suggestion != run.DriftCorrection.Suggestion {
		t.Fatalf("BuildEnvelope drift correction = %#v", envelope.DriftCorrection)
	}

	if got := SummaryStatus(nil); got != "unknown" {
		t.Fatalf("SummaryStatus(nil) = %q", got)
	}
	if got := SummaryStatus(&schema.RunRecord{RuntimeState: schema.RuntimeRunning}); got != "ongoing" {
		t.Fatalf("SummaryStatus(active) = %q", got)
	}
	if got := SummaryStatus(doneRun); got != "done" {
		t.Fatalf("SummaryStatus(done) = %q", got)
	}
	if got := SummaryStatus(&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskBlocked}); got != "needs_follow_up" {
		t.Fatalf("SummaryStatus(followup) = %q", got)
	}
	if got := SummaryStatus(&schema.RunRecord{RuntimeState: schema.RuntimeQueued}); got != schema.RuntimeQueued {
		t.Fatalf("SummaryStatus(default) = %q", got)
	}
}

func TestChangedPathsAndExitCode(t *testing.T) {
	if got := ChangedPaths(schema.ModeInspect, nil, nil); len(got) != 0 {
		t.Fatalf("ChangedPaths(inspect) = %#v", got)
	}
	changed := ChangedPaths(schema.ModeMutate, &schema.GitSnapshot{
		Modified: []string{"a.go"},
	}, &schema.GitSnapshot{
		Staged:    []string{"b.go"},
		Modified:  []string{"a.go"},
		Untracked: []string{"c.go"},
	})
	if !reflect.DeepEqual(changed, []string{"a.go", "b.go", "c.go"}) {
		t.Fatalf("ChangedPaths(mutate) = %#v", changed)
	}

	if got := ActuallyChangedPaths(schema.ModeInspect, nil, nil); len(got) != 0 {
		t.Fatalf("ActuallyChangedPaths(inspect) = %#v", got)
	}
	if got := ActuallyChangedPaths(schema.ModeMutate, &schema.GitSnapshot{
		Modified: []string{"a.go"},
	}, &schema.GitSnapshot{
		Modified: []string{"a.go"},
	}); got != nil {
		t.Fatalf("ActuallyChangedPaths(legacy) = %#v, want nil", got)
	}
	actual := ActuallyChangedPaths(schema.ModeMutate, &schema.GitSnapshot{
		Modified:   []string{"a.go", "b.go", "gone.go"},
		FileHashes: map[string]string{"a.go": "same", "b.go": "before", "gone.go": "gone"},
	}, &schema.GitSnapshot{
		Modified:   []string{"a.go", "b.go"},
		Untracked:  []string{"new.go"},
		FileHashes: map[string]string{"a.go": "same", "b.go": "after", "new.go": "new"},
	})
	if !reflect.DeepEqual(actual, []string{"b.go", "gone.go", "new.go"}) {
		t.Fatalf("ActuallyChangedPaths(mutate) = %#v", actual)
	}

	cases := []struct {
		run  *schema.RunRecord
		want int
	}{
		{&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskDone}, 0},
		{&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskNeedsInput}, 20},
		{&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskBlocked}, 21},
		{&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskRetryable}, 22},
		{&schema.RunRecord{RuntimeState: schema.RuntimeCompleted, TaskState: schema.TaskPartial}, 23},
		{&schema.RunRecord{RuntimeState: schema.RuntimeFailed}, 30},
		{&schema.RunRecord{RuntimeState: schema.RuntimeQueued}, 40},
	}
	for _, tc := range cases {
		if got := ExitCodeForRun(tc.run); got != tc.want {
			t.Fatalf("ExitCodeForRun(%#v) = %d, want %d", tc.run, got, tc.want)
		}
	}
}
