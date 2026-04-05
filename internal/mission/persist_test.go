package mission

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestWriteAndReadMissionSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "mission.json")
	m := &schema.Mission{
		Goal:  "Test goal",
		Tasks: []string{"task1", "task2"},
		VerificationGates: []schema.VerificationGate{
			{Name: "test", Command: "go test", FailureAction: "retry"},
		},
		EscalationTriggers: []string{"schema migration"},
	}
	if err := WriteMissionSnapshot(path, m); err != nil {
		t.Fatalf("WriteMissionSnapshot: %v", err)
	}
	loaded, err := ReadMissionSnapshot(path)
	if err != nil {
		t.Fatalf("ReadMissionSnapshot: %v", err)
	}
	if loaded == nil {
		t.Fatal("loaded mission should not be nil")
	}
	if loaded.Goal != "Test goal" {
		t.Errorf("goal = %q", loaded.Goal)
	}
	if len(loaded.Tasks) != 2 {
		t.Errorf("tasks len = %d", len(loaded.Tasks))
	}
	if len(loaded.VerificationGates) != 1 {
		t.Errorf("gates len = %d", len(loaded.VerificationGates))
	}
}

func TestReadMissionSnapshotMissing(t *testing.T) {
	m, err := ReadMissionSnapshot("/nonexistent/mission.json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m != nil {
		t.Error("should return nil for missing file")
	}
}

func TestWriteAndReadArtifactManifest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "artifact-manifest.json")
	manifest := NewArtifactManifest("mr_001")
	manifest.Set("plan.md", "run_plan")
	manifest.Set("notes.md", "run_impl")

	if err := WriteArtifactManifest(path, manifest); err != nil {
		t.Fatalf("WriteArtifactManifest(): %v", err)
	}

	loaded, err := ReadArtifactManifest(path)
	if err != nil {
		t.Fatalf("ReadArtifactManifest(): %v", err)
	}
	if loaded == nil || loaded.MissionRunID != "mr_001" {
		t.Fatalf("loaded manifest = %+v", loaded)
	}
	if got := loaded.RunIDFor("plan.md"); got != "run_plan" {
		t.Fatalf("RunIDFor(plan.md) = %q", got)
	}
	if got := loaded.Names(); len(got) != 2 || got[0] != "notes.md" || got[1] != "plan.md" {
		t.Fatalf("Names() = %#v", got)
	}
}

func TestReadArtifactManifestMissing(t *testing.T) {
	manifest, err := ReadArtifactManifest("/nonexistent/artifact-manifest.json")
	if err != nil {
		t.Fatalf("ReadArtifactManifest(): %v", err)
	}
	if manifest != nil {
		t.Fatalf("manifest = %+v, want nil", manifest)
	}
}

func TestAppendAndReadDecisions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "decisions.jsonl")

	d1 := schema.SupervisoryDecision{
		Seq:           1,
		TS:            "2026-01-01T00:00:00Z",
		RunID:         "run_001",
		AgentQuestion: "Should I add a dependency?",
		Response:      "No, use the existing stdlib packages",
		Justification: "Mission forbids new dependencies",
		PolicyRef:     "forbidden_actions[0]",
	}
	d2 := schema.SupervisoryDecision{
		Seq:           2,
		TS:            "2026-01-01T00:01:00Z",
		RunID:         "run_001",
		AgentQuestion: "Which test framework?",
		Response:      "Use stdlib testing",
		Justification: "Mission prefers minimal diffs",
		PolicyRef:     "auto_response_policy[1]",
	}

	if err := AppendDecision(path, d1); err != nil {
		t.Fatalf("AppendDecision d1: %v", err)
	}
	if err := AppendDecision(path, d2); err != nil {
		t.Fatalf("AppendDecision d2: %v", err)
	}

	decisions, err := ReadDecisions(path)
	if err != nil {
		t.Fatalf("ReadDecisions: %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("decisions len = %d, want 2", len(decisions))
	}
	if decisions[0].AgentQuestion != "Should I add a dependency?" {
		t.Errorf("d[0].AgentQuestion = %q", decisions[0].AgentQuestion)
	}
	if decisions[1].Response != "Use stdlib testing" {
		t.Errorf("d[1].Response = %q", decisions[1].Response)
	}
}

func TestReadDecisionsMissing(t *testing.T) {
	decisions, err := ReadDecisions("/nonexistent/decisions.jsonl")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if decisions != nil {
		t.Error("should return nil for missing file")
	}
}

func TestAppendDecisionCreatesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new_decisions.jsonl")
	d := schema.SupervisoryDecision{Seq: 1, RunID: "run_x"}
	if err := AppendDecision(path, d); err != nil {
		t.Fatalf("AppendDecision: %v", err)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Error("file should be created")
	}
}

func TestAppendAndReadCheckpoints(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "checkpoints.jsonl")

	cp1 := schema.CheckpointRecord{
		Seq:        1,
		TS:         "2026-01-01T00:00:00Z",
		RunID:      "run_001",
		PhaseIndex: 0,
		PhaseName:  "implement",
		TurnCount:  3,
		Reason:     "turn_interval:3",
		Action:     schema.CheckpointActionReview,
	}
	cp2 := schema.CheckpointRecord{
		Seq:          2,
		TS:           "2026-01-01T00:02:00Z",
		RunID:        "run_002",
		PhaseIndex:   0,
		PhaseName:    "implement",
		TurnCount:    6,
		Reason:       "max_turns_reached:6",
		Action:       schema.CheckpointActionNotify,
		UserResponse: "continue",
	}

	if err := AppendCheckpoint(path, cp1); err != nil {
		t.Fatalf("AppendCheckpoint cp1: %v", err)
	}
	if err := AppendCheckpoint(path, cp2); err != nil {
		t.Fatalf("AppendCheckpoint cp2: %v", err)
	}

	checkpoints, err := ReadCheckpoints(path)
	if err != nil {
		t.Fatalf("ReadCheckpoints: %v", err)
	}
	if len(checkpoints) != 2 {
		t.Fatalf("checkpoints len = %d, want 2", len(checkpoints))
	}
	if checkpoints[0].Reason != "turn_interval:3" {
		t.Fatalf("checkpoints[0].Reason = %q", checkpoints[0].Reason)
	}
	if checkpoints[1].Action != schema.CheckpointActionNotify || checkpoints[1].UserResponse != "continue" {
		t.Fatalf("checkpoints[1] = %+v", checkpoints[1])
	}
}

func TestReadCheckpointsMissing(t *testing.T) {
	checkpoints, err := ReadCheckpoints("/nonexistent/checkpoints.jsonl")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if checkpoints != nil {
		t.Error("should return nil for missing file")
	}
}

func TestCheckpointPersistenceHelpers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "checkpoints.jsonl")

	checkpoints := []schema.CheckpointRecord{
		{
			Seq:        1,
			TS:         "2026-01-01T00:00:00Z",
			RunID:      "run_001",
			PhaseIndex: 0,
			PhaseName:  "plan",
			Reason:     "turn_interval:1",
			Action:     schema.CheckpointActionReview,
		},
		{
			Seq:        2,
			TS:         "2026-01-01T00:05:00Z",
			RunID:      "run_002",
			PhaseIndex: 1,
			PhaseName:  "implement",
			Reason:     "task_boundary",
			Action:     schema.CheckpointActionNotify,
		},
	}
	if err := WriteCheckpoints(path, checkpoints); err != nil {
		t.Fatalf("WriteCheckpoints(): %v", err)
	}

	latest, err := LatestCheckpoint(path)
	if err != nil {
		t.Fatalf("LatestCheckpoint(): %v", err)
	}
	if latest == nil || latest.Seq != 2 || latest.RunID != "run_002" {
		t.Fatalf("LatestCheckpoint() = %+v", latest)
	}

	updated, err := UpdateLatestCheckpointResponse(path, "continue", "Use the shared validator")
	if err != nil {
		t.Fatalf("UpdateLatestCheckpointResponse(): %v", err)
	}
	if updated == nil || updated.UserResponse != "continue" || updated.UserFeedback != "Use the shared validator" {
		t.Fatalf("updated checkpoint = %+v", updated)
	}

	restored, err := ReadCheckpoints(path)
	if err != nil {
		t.Fatalf("ReadCheckpoints(): %v", err)
	}
	if len(restored) != 2 {
		t.Fatalf("len(restored) = %d, want 2", len(restored))
	}
	if restored[0].UserResponse != "" {
		t.Fatalf("restored[0] = %+v, want untouched first record", restored[0])
	}
	if restored[1].UserResponse != "continue" || restored[1].UserFeedback != "Use the shared validator" {
		t.Fatalf("restored[1] = %+v", restored[1])
	}
}

func TestAppendAndReadDriftRecords(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "drift.jsonl")

	dr1 := schema.DriftRecord{
		Seq:               1,
		TS:                "2026-01-01T00:00:00Z",
		RunID:             "run_001",
		PhaseIndex:        0,
		PhaseName:         "implement",
		TurnCount:         3,
		EvaluatorProvider: "claude",
		ActionTaken:       schema.DriftActionPause,
		Result: &schema.DriftResult{
			DriftScore:     4,
			Classification: schema.DriftClassificationMajor,
			Explanation:    "scope drift",
		},
	}
	dr2 := schema.DriftRecord{
		Seq:               2,
		TS:                "2026-01-01T00:05:00Z",
		RunID:             "run_002",
		PhaseIndex:        0,
		PhaseName:         "implement",
		TurnCount:         6,
		EvaluatorProvider: "codex",
		ActionTaken:       schema.DriftActionNotify,
		GateResults: []schema.DriftGateResult{{
			Name:   "scope_check",
			Passed: false,
			Value:  21,
		}},
	}

	if err := AppendDrift(path, dr1); err != nil {
		t.Fatalf("AppendDrift dr1: %v", err)
	}
	if err := AppendDrift(path, dr2); err != nil {
		t.Fatalf("AppendDrift dr2: %v", err)
	}

	drifts, err := ReadDriftRecords(path)
	if err != nil {
		t.Fatalf("ReadDriftRecords: %v", err)
	}
	if len(drifts) != 2 {
		t.Fatalf("drifts len = %d, want 2", len(drifts))
	}
	if drifts[0].Result == nil || drifts[0].Result.Classification != schema.DriftClassificationMajor {
		t.Fatalf("drifts[0] = %+v", drifts[0])
	}
	if len(drifts[1].GateResults) != 1 || drifts[1].GateResults[0].Name != "scope_check" {
		t.Fatalf("drifts[1] = %+v", drifts[1])
	}

	latest, err := LatestDriftRecord(path)
	if err != nil {
		t.Fatalf("LatestDriftRecord: %v", err)
	}
	if latest == nil || latest.Seq != 2 || latest.ActionTaken != schema.DriftActionNotify {
		t.Fatalf("latest = %+v", latest)
	}
}

func TestReadDriftRecordsMissing(t *testing.T) {
	drifts, err := ReadDriftRecords("/nonexistent/drift.jsonl")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drifts != nil {
		t.Error("should return nil for missing file")
	}
}

func TestAppendAndReadPromotionAttempts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "promotion.jsonl")

	attempt1 := schema.PromotionAttempt{
		Seq:                1,
		TS:                 "2026-03-22T00:00:00Z",
		MissionRunID:       "mr_001",
		TargetBranch:       "main",
		CandidateBranch:    "github.com/mssoftjp/orxtr/repo/mr_001",
		TargetHead:         "abc123",
		Strategy:           schema.PromotionStrategyMerge,
		MergeSucceeded:     false,
		VerificationPassed: false,
		BlockingReason:     "trial merge conflicted",
	}
	attempt2 := schema.PromotionAttempt{
		Seq:                2,
		TS:                 "2026-03-22T00:02:00Z",
		MissionRunID:       "mr_001",
		TargetBranch:       "main",
		CandidateBranch:    "github.com/mssoftjp/orxtr/repo/mr_001",
		TargetHead:         "def456",
		Strategy:           schema.PromotionStrategyMerge,
		MergeSucceeded:     true,
		VerificationPassed: true,
		VerificationNotes:  []string{"verify: PASS (exit 0)"},
		FinalCommit:        "fedcba",
	}

	if err := AppendPromotionAttempt(path, attempt1); err != nil {
		t.Fatalf("AppendPromotionAttempt(attempt1): %v", err)
	}
	if err := AppendPromotionAttempt(path, attempt2); err != nil {
		t.Fatalf("AppendPromotionAttempt(attempt2): %v", err)
	}

	attempts, err := ReadPromotionAttempts(path)
	if err != nil {
		t.Fatalf("ReadPromotionAttempts: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempts len = %d, want 2", len(attempts))
	}
	if attempts[0].BlockingReason != "trial merge conflicted" {
		t.Fatalf("attempts[0] = %+v", attempts[0])
	}
	if attempts[1].FinalCommit != "fedcba" || len(attempts[1].VerificationNotes) != 1 {
		t.Fatalf("attempts[1] = %+v", attempts[1])
	}

	latest, err := LatestPromotionAttempt(path)
	if err != nil {
		t.Fatalf("LatestPromotionAttempt: %v", err)
	}
	if latest == nil || latest.Seq != 2 || latest.FinalCommit != "fedcba" {
		t.Fatalf("latest = %+v", latest)
	}
}

func TestReadPromotionAttemptsMissing(t *testing.T) {
	attempts, err := ReadPromotionAttempts("/nonexistent/promotion.jsonl")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if attempts != nil {
		t.Error("should return nil for missing file")
	}
}

func TestAppendAndReadSavepoints(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "savepoints.jsonl")
	record := schema.SavepointRecord{
		Seq:           1,
		AttemptID:     "sp-001",
		TS:            "2026-03-23T00:00:00Z",
		MissionRunID:  "mr_001",
		PhaseIndex:    0,
		PhaseName:     "implement",
		RunID:         "run_001",
		Reason:        SavepointReasonAcceptedPhase,
		Message:       "accepted boundary",
		Commit:        "abc123",
		CreatedCommit: true,
		IncludedPaths: []string{"main.go"},
		ExcludedPaths: []string{"mission.toml"},
	}
	if err := AppendSavepoint(path, record); err != nil {
		t.Fatalf("AppendSavepoint(): %v", err)
	}
	records, err := ReadSavepoints(path)
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].Commit != "abc123" || !records[0].CreatedCommit {
		t.Fatalf("records = %+v", records)
	}
	latest, err := LatestSavepoint(path)
	if err != nil {
		t.Fatalf("LatestSavepoint(): %v", err)
	}
	if latest == nil || latest.AttemptID != "sp-001" {
		t.Fatalf("latest = %+v", latest)
	}
}

func TestWriteAndReadPendingSavepoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pending-savepoint.json")
	pending := &schema.PendingSavepointRecord{
		Seq:             1,
		AttemptID:       "sp-001",
		MissionRunID:    "mr_001",
		PhaseIndex:      0,
		PhaseName:       "implement",
		RunID:           "run_001",
		Reason:          SavepointReasonAcceptedPhase,
		CandidateBranch: "github.com/mssoftjp/orxtr/repo/mr_001",
	}
	if err := WritePendingSavepoint(path, pending); err != nil {
		t.Fatalf("WritePendingSavepoint(): %v", err)
	}
	loaded, err := ReadPendingSavepoint(path)
	if err != nil {
		t.Fatalf("ReadPendingSavepoint(): %v", err)
	}
	if loaded == nil || loaded.AttemptID != "sp-001" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if err := WritePendingSavepoint(path, nil); err != nil {
		t.Fatalf("WritePendingSavepoint(nil): %v", err)
	}
	if loaded, err := ReadPendingSavepoint(path); err != nil || loaded != nil {
		t.Fatalf("ReadPendingSavepoint(after clear) = %+v, %v", loaded, err)
	}
}
