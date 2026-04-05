package orxtr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidateResultRequiresQuestionsForNeedsInput(t *testing.T) {
	err := ValidateResult(ProviderResult{
		TaskState:  TaskNeedsInput,
		SummaryMD:  "need more input",
		NextAction: "ask a question",
		Questions:  nil,
		Warnings:   []string{},
	})
	if err == nil {
		t.Fatal("ValidateResult() returned nil, want error")
	}
}

func TestValidateResultAcceptsDoneResult(t *testing.T) {
	err := ValidateResult(ProviderResult{
		TaskState:  TaskDone,
		SummaryMD:  "done",
		NextAction: "none",
		Questions:  []string{},
		Warnings:   []string{},
	})
	if err != nil {
		t.Fatalf("ValidateResult() error = %v, want nil", err)
	}
}

func TestValidateResultNormalizesDoneDefaults(t *testing.T) {
	err := ValidateResult(ProviderResult{
		TaskState: TaskDone,
		SummaryMD: "done",
	})
	if err != nil {
		t.Fatalf("ValidateResult() error = %v, want nil", err)
	}
}

func TestLoadAndValidateResultNormalizesDoneDefaults(t *testing.T) {
	resultPath := filepath.Join(t.TempDir(), "result.json")
	data, err := json.Marshal(ProviderResult{
		TaskState: TaskDone,
		SummaryMD: "done",
	})
	if err != nil {
		t.Fatalf("json.Marshal(): %v", err)
	}
	if err := os.WriteFile(resultPath, data, 0o600); err != nil {
		t.Fatalf("WriteFile(result.json): %v", err)
	}
	result, err := LoadAndValidateResult(resultPath)
	if err != nil {
		t.Fatalf("LoadAndValidateResult(): %v", err)
	}
	if result.NextAction != "none" {
		t.Fatalf("NextAction = %q, want none", result.NextAction)
	}
	if result.Questions == nil || len(result.Questions) != 0 {
		t.Fatalf("Questions = %#v, want empty slice", result.Questions)
	}
	if result.Warnings == nil || len(result.Warnings) != 0 {
		t.Fatalf("Warnings = %#v, want empty slice", result.Warnings)
	}
}

func TestLoadAndValidateResultFiltersInvalidArtifacts(t *testing.T) {
	resultPath := filepath.Join(t.TempDir(), "result.json")
	data, err := json.Marshal(ProviderResult{
		TaskState:  TaskDone,
		SummaryMD:  "done",
		NextAction: "none",
		Questions:  []string{},
		Warnings:   []string{},
		Artifacts: map[string]string{
			"plan.md":                    "# Plan\n",
			"files_created_or_updated:[": "invalid",
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal(): %v", err)
	}
	if err := os.WriteFile(resultPath, data, 0o600); err != nil {
		t.Fatalf("WriteFile(result.json): %v", err)
	}
	result, err := LoadAndValidateResult(resultPath)
	if err != nil {
		t.Fatalf("LoadAndValidateResult(): %v", err)
	}
	if len(result.Artifacts) != 1 || result.Artifacts["plan.md"] == "" {
		t.Fatalf("Artifacts = %+v", result.Artifacts)
	}
}

func TestLoadAndValidateResultIgnoresNonStringArtifactValues(t *testing.T) {
	resultPath := filepath.Join(t.TempDir(), "result.json")
	data := []byte(`{
		"task_state":"done",
		"summary_md":"done",
		"next_action":"none",
		"questions":[],
		"warnings":[],
		"artifacts":{
			"parallel_worktree_operations_visibility.md":"/tmp/parallel_worktree_operations_visibility.md",
			"focused_verification":["go test ./internal/orxtr","go test ./internal/store"]
		}
	}`)
	if err := os.WriteFile(resultPath, data, 0o600); err != nil {
		t.Fatalf("WriteFile(result.json): %v", err)
	}
	result, err := LoadAndValidateResult(resultPath)
	if err != nil {
		t.Fatalf("LoadAndValidateResult(): %v", err)
	}
	if len(result.Artifacts) != 1 {
		t.Fatalf("len(Artifacts) = %d, want 1 (%#v)", len(result.Artifacts), result.Artifacts)
	}
	if got := result.Artifacts["parallel_worktree_operations_visibility.md"]; got != "/tmp/parallel_worktree_operations_visibility.md" {
		t.Fatalf("Artifacts[parallel_worktree_operations_visibility.md] = %q", got)
	}
	if _, ok := result.Artifacts["focused_verification"]; ok {
		t.Fatalf("Artifacts should ignore non-string entries: %#v", result.Artifacts)
	}
}

func TestChangedPathsReturnsSortedUnionInMutateMode(t *testing.T) {
	before := &GitSnapshot{
		Modified:  []string{"b.go"},
		Untracked: []string{"z.txt"},
	}
	after := &GitSnapshot{
		Staged:    []string{"a.go"},
		Modified:  []string{"b.go", "c.go"},
		Untracked: []string{"z.txt"},
	}
	got := ChangedPaths(ModeMutate, before, after)
	want := []string{"a.go", "b.go", "c.go", "z.txt"}
	if len(got) != len(want) {
		t.Fatalf("len(ChangedPaths()) = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ChangedPaths()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestChangedPathsEmptyForInspectMode(t *testing.T) {
	got := ChangedPaths(ModeInspect, &GitSnapshot{Modified: []string{"a.go"}}, &GitSnapshot{Modified: []string{"b.go"}})
	if len(got) != 0 {
		t.Fatalf("ChangedPaths() = %v, want empty slice", got)
	}
}

func TestRecoverActiveRunMarksInterruptedWhenPIDsDisappear(t *testing.T) {
	run := &RunRecord{
		RuntimeState: RuntimeRunning,
		TaskState:    TaskInProgress,
		UpdatedAt:    "2026-03-16T00:00:00Z",
	}
	if !RecoverActiveRun(run, time.Date(2026, 3, 16, 0, 1, 0, 0, time.UTC), 2*time.Second) {
		t.Fatal("RecoverActiveRun() = false, want true")
	}
	if run.RuntimeState != RuntimeInterrupted {
		t.Fatalf("RuntimeState = %q, want interrupted", run.RuntimeState)
	}
	if run.TaskState != TaskRetryable {
		t.Fatalf("TaskState = %q, want retryable_error", run.TaskState)
	}
	if run.EndedAt == "" {
		t.Fatal("EndedAt should be set during recovery")
	}
}
