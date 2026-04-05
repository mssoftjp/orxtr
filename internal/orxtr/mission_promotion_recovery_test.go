package orxtr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestPromoteMissionRunRebasesWhenTargetBranchMoves(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, "main.txt"), []byte("main side file\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(source main.txt): %v", err)
	}
	runGit(t, fixture.sourceRoot, "add", "main.txt")
	runGit(t, fixture.sourceRoot, "commit", "-q", "-m", "main moved")
	latestHead := gitRevParse(t, fixture.sourceRoot, "main")

	snapshot := &Mission{
		Goal: "Promote candidate after target drift",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	}

	result, err := promoteMissionRun(context.Background(), fixture.store, fixture.missionRun, snapshot)
	if err != nil {
		t.Fatalf("promoteMissionRun(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionPromoted {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || result.Attempt.RebasedTargetHead != latestHead {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	if result.MissionRun.BaseHead != latestHead {
		t.Fatalf("base head = %q, want %q", result.MissionRun.BaseHead, latestHead)
	}
	data, err := os.ReadFile(filepath.Join(fixture.sourceRoot, "app.txt"))
	if err != nil {
		t.Fatalf("ReadFile(source app): %v", err)
	}
	if string(data) != "candidate line\n" {
		t.Fatalf("source app.txt = %q", string(data))
	}
	if _, err := os.Stat(filepath.Join(fixture.sourceRoot, "main.txt")); err != nil {
		t.Fatalf("Stat(main.txt): %v", err)
	}
}

func TestPromoteMissionRunWithModeAllowsRunningMissionForIntegrate(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	fixture.missionRun.Status = schema.MissionRunRunning
	if err := fixture.store.UpsertMissionRun(context.Background(), fixture.missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(running): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}

	result, err := promoteMissionRunWithMode(context.Background(), fixture.store, fixture.missionRun, &Mission{
		Goal: "Integrate a running isolated mission",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	}, true)
	if err != nil {
		t.Fatalf("promoteMissionRunWithMode(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionPromoted {
		t.Fatalf("promotion result = %+v", result)
	}
}

func TestPromoteMissionRunAutoResolvesMechanicalRebaseConflict(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	origFactory := newPromotionEvaluator
	newPromotionEvaluator = func(Config) (promotionEvaluator, error) {
		return fakePromotionEvaluator{
			conflict: &evaluator.ConflictTriageCallResult{
				Triage: &evaluator.ConflictTriageResult{
					Classification: "mechanical",
					Summary:        "candidate should win generated content conflict",
					Files: []evaluator.ConflictTriageAssessment{{
						Path:           "app.txt",
						Classification: "mechanical",
						Resolution:     "take_candidate",
						Reason:         "candidate owns the generated file",
						Confidence:     0.92,
					}},
				},
			},
		}, nil
	}
	defer func() { newPromotionEvaluator = origFactory }()

	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, "app.txt"), []byte("main line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(source app): %v", err)
	}
	runGit(t, fixture.sourceRoot, "add", "app.txt")
	runGit(t, fixture.sourceRoot, "commit", "-q", "-m", "main update")

	snapshot := &Mission{
		Goal: "Promote candidate with evaluator conflict triage",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	}

	result, err := promoteMissionRun(context.Background(), fixture.store, fixture.missionRun, snapshot)
	if err != nil {
		t.Fatalf("promoteMissionRun(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionPromoted {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || !result.Attempt.EvaluatorUsed || result.Attempt.ConflictSummary == "" {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	data, err := os.ReadFile(filepath.Join(fixture.sourceRoot, "app.txt"))
	if err != nil {
		t.Fatalf("ReadFile(source app): %v", err)
	}
	if string(data) != "candidate line\n" {
		t.Fatalf("source app.txt = %q", string(data))
	}
}

func TestPromoteMissionRunBlocksWhenConflictTriageFallsBack(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	origFactory := newPromotionEvaluator
	newPromotionEvaluator = func(Config) (promotionEvaluator, error) {
		return nil, errors.New("no evaluator configured")
	}
	defer func() { newPromotionEvaluator = origFactory }()

	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, "app.txt"), []byte("main line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(source app): %v", err)
	}
	runGit(t, fixture.sourceRoot, "add", "app.txt")
	runGit(t, fixture.sourceRoot, "commit", "-q", "-m", "main update")

	result, err := promoteMissionRun(context.Background(), fixture.store, fixture.missionRun, &Mission{
		Goal: "Promote candidate with unavailable evaluator",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})
	if err != nil {
		t.Fatalf("promoteMissionRun(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionBlocked {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || !strings.Contains(result.Attempt.EvaluatorFallback, "no evaluator configured") {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	if !strings.Contains(result.MissionRun.PromotionBlockedReason, "evaluator fallback") {
		t.Fatalf("blocked reason = %q", result.MissionRun.PromotionBlockedReason)
	}
}

func TestPromoteMissionRunPersistsSourceWorkspaceDirtyBlockCode(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, "scratch.txt"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(source scratch): %v", err)
	}

	result, err := promoteMissionRun(context.Background(), fixture.store, fixture.missionRun, &Mission{
		Goal: "Promote candidate with dirty source workspace",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})
	if err != nil {
		t.Fatalf("promoteMissionRun(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionBlocked {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.MissionRun.PromotionBlockedCode != schema.PromotionBlockedCodeSourceWorkspaceDirty {
		t.Fatalf("PromotionBlockedCode = %q", result.MissionRun.PromotionBlockedCode)
	}
	if !strings.Contains(result.MissionRun.PromotionBlockedReason, "clean before promotion finalization") {
		t.Fatalf("PromotionBlockedReason = %q", result.MissionRun.PromotionBlockedReason)
	}
}

func TestPromoteMissionRunPersistsSourceWorkspaceBranchMismatchBlockCode(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	runGit(t, fixture.sourceRoot, "checkout", "-q", "-b", "feature/source-mismatch")

	result, err := promoteMissionRun(context.Background(), fixture.store, fixture.missionRun, &Mission{
		Goal: "Promote candidate while source workspace is on the wrong branch",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'base line' app.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})
	if err != nil {
		t.Fatalf("promoteMissionRun(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionBlocked {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.MissionRun.PromotionBlockedCode != schema.PromotionBlockedCodeSourceWorkspaceBranchMismatch {
		t.Fatalf("PromotionBlockedCode = %q", result.MissionRun.PromotionBlockedCode)
	}
	if !strings.Contains(result.MissionRun.PromotionBlockedReason, `target branch "main"`) {
		t.Fatalf("PromotionBlockedReason = %q", result.MissionRun.PromotionBlockedReason)
	}
}

func TestPromotionConflictRequiresContextForAutoResolution(t *testing.T) {
	if !promotionConflictRequiresBlock(&evaluator.ConflictTriageResult{
		Classification: "mechanical",
		Files: []evaluator.ConflictTriageAssessment{{
			Path:           "app.txt",
			Classification: "mechanical",
			Resolution:     "take_candidate",
			Confidence:     0.99,
		}},
	}, []evaluator.ConflictTriageFile{{
		Path: "app.txt",
	}}) {
		t.Fatal("expected missing conflict excerpt to block auto-resolution")
	}
}

func TestPromoteMissionRunHandlesMultipleRebaseConflictStops(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	origFactory := newPromotionEvaluator
	newPromotionEvaluator = func(Config) (promotionEvaluator, error) {
		return &sequencePromotionEvaluator{}, nil
	}
	defer func() { newPromotionEvaluator = origFactory }()

	for _, change := range []struct {
		path    string
		content string
	}{
		{path: "one.txt", content: "base one\n"},
		{path: "two.txt", content: "base two\n"},
	} {
		if err := os.WriteFile(filepath.Join(fixture.sourceRoot, change.path), []byte(change.content), 0o600); err != nil {
			t.Fatalf("WriteFile(source %s): %v", change.path, err)
		}
	}
	runGit(t, fixture.sourceRoot, "add", "one.txt", "two.txt")
	runGit(t, fixture.sourceRoot, "commit", "-q", "-m", "add extra files")

	if err := missionGitRun(context.Background(), fixture.execRoot, "rebase", "main"); err != nil {
		t.Fatalf("rebase exec onto main: %v", err)
	}
	fixture.missionRun.BaseHead = gitRevParse(t, fixture.sourceRoot, "main")
	if err := fixture.store.UpsertMissionRun(context.Background(), fixture.missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(base head): %v", err)
	}

	if err := os.WriteFile(filepath.Join(fixture.execRoot, "one.txt"), []byte("candidate one\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec one.txt): %v", err)
	}
	runGit(t, fixture.execRoot, "add", "one.txt")
	runGit(t, fixture.execRoot, "commit", "-q", "-m", "candidate one")
	if err := os.WriteFile(filepath.Join(fixture.execRoot, "two.txt"), []byte("candidate two\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec two.txt): %v", err)
	}
	runGit(t, fixture.execRoot, "add", "two.txt")
	runGit(t, fixture.execRoot, "commit", "-q", "-m", "candidate two")

	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, "one.txt"), []byte("main one\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(source one.txt): %v", err)
	}
	runGit(t, fixture.sourceRoot, "add", "one.txt")
	runGit(t, fixture.sourceRoot, "commit", "-q", "-m", "main one")
	if err := os.WriteFile(filepath.Join(fixture.sourceRoot, "two.txt"), []byte("main two\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(source two.txt): %v", err)
	}
	runGit(t, fixture.sourceRoot, "add", "two.txt")
	runGit(t, fixture.sourceRoot, "commit", "-q", "-m", "main two")

	result, err := promoteMissionRun(context.Background(), fixture.store, fixture.missionRun, &Mission{
		Goal: "Promote candidate across two rebase conflict stops",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "grep -q 'candidate one' one.txt && grep -q 'candidate two' two.txt",
			FailureAction: schema.GateFailureEscalate,
		}},
	})
	if err != nil {
		t.Fatalf("promoteMissionRun(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionPromoted {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || !result.Attempt.EvaluatorUsed || result.Attempt.RebasedTargetHead == "" {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	for _, change := range []struct {
		path string
		want string
	}{
		{path: "one.txt", want: "candidate one\n"},
		{path: "two.txt", want: "candidate two\n"},
	} {
		data, err := os.ReadFile(filepath.Join(fixture.sourceRoot, change.path))
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", change.path, err)
		}
		if string(data) != change.want {
			t.Fatalf("%s = %q, want %q", change.path, string(data), change.want)
		}
	}
}

func TestPromoteMissionRunBlocksAfterRetryableVerificationRecoveryExhausted(t *testing.T) {
	fixture := newMissionPromotionFixture(t)
	origFactory := newPromotionEvaluator
	newPromotionEvaluator = func(Config) (promotionEvaluator, error) {
		return fakePromotionEvaluator{
			gate: &evaluator.GateTriageCallResult{
				Triage: &evaluator.GateTriageResult{
					Gates: []evaluator.GateTriageAssessment{{
						Name:              "verify",
						FailureType:       "fundamental",
						Diagnosis:         "the integrated change never satisfies the verification gate",
						RecommendedAction: schema.GateFailureEscalate,
						Confidence:        0.83,
					}},
				},
			},
		}, nil
	}
	defer func() { newPromotionEvaluator = origFactory }()

	if err := os.WriteFile(filepath.Join(fixture.execRoot, "app.txt"), []byte("candidate line\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(exec app): %v", err)
	}

	result, err := promoteMissionRun(context.Background(), fixture.store, fixture.missionRun, &Mission{
		Goal: "Promote candidate with retryable integrated verification failure",
		VerificationGates: []VerificationGate{{
			Name:          "verify",
			Command:       "exit 1",
			FailureAction: schema.GateFailureRetry,
		}},
	})
	if err != nil {
		t.Fatalf("promoteMissionRun(): %v", err)
	}
	if result.MissionRun == nil || result.MissionRun.PromotionStatus != schema.PromotionBlocked {
		t.Fatalf("promotion result = %+v", result)
	}
	if result.Attempt == nil || result.Attempt.RecoveryAttempt != promotionRecoveryAttemptLimit {
		t.Fatalf("promotion attempt = %+v", result.Attempt)
	}
	if !strings.Contains(result.MissionRun.PromotionBlockedReason, "promotion recovery exhausted") {
		t.Fatalf("blocked reason = %q", result.MissionRun.PromotionBlockedReason)
	}
}

type fakePromotionEvaluator struct {
	conflict *evaluator.ConflictTriageCallResult
	gate     *evaluator.GateTriageCallResult
	err      error
}

type sequencePromotionEvaluator struct{}

func (s *sequencePromotionEvaluator) GateFailureTriage(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
	return &evaluator.GateTriageCallResult{Triage: &evaluator.GateTriageResult{}}, nil
}

func (s *sequencePromotionEvaluator) ConflictTriage(_ context.Context, input evaluator.ConflictTriageInput) (*evaluator.ConflictTriageCallResult, error) {
	files := make([]evaluator.ConflictTriageAssessment, 0, len(input.Files))
	for _, file := range input.Files {
		files = append(files, evaluator.ConflictTriageAssessment{
			Path:           file.Path,
			Classification: "mechanical",
			Resolution:     "take_candidate",
			Reason:         "candidate owns the updated file",
			Confidence:     0.99,
		})
	}
	return &evaluator.ConflictTriageCallResult{
		Triage: &evaluator.ConflictTriageResult{
			Classification: "mechanical",
			Summary:        "candidate should win both conflict stops",
			Files:          files,
		},
	}, nil
}

func (f fakePromotionEvaluator) GateFailureTriage(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.gate == nil {
		return &evaluator.GateTriageCallResult{Triage: &evaluator.GateTriageResult{}}, nil
	}
	return f.gate, nil
}

func (f fakePromotionEvaluator) ConflictTriage(context.Context, evaluator.ConflictTriageInput) (*evaluator.ConflictTriageCallResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.conflict == nil {
		return &evaluator.ConflictTriageCallResult{Triage: &evaluator.ConflictTriageResult{}}, nil
	}
	return f.conflict, nil
}
