package orxtr

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestResolveMissionStartExecutionPlanWarnsAboutCoTargetingMissions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sourceRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(sourceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(sourceRoot): %v", err)
	}
	runGit(t, sourceRoot, "init", "-q", "-b", "main")
	runGit(t, sourceRoot, "config", "user.email", "test@example.com")
	runGit(t, sourceRoot, "config", "user.name", "orxtr Test")
	if err := os.WriteFile(filepath.Join(sourceRoot, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, sourceRoot, "add", "README.md")
	runGit(t, sourceRoot, "commit", "-q", "-m", "init")

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	sourceWorkspace, err := ResolveWorkspace(sourceRoot, false)
	if err != nil {
		t.Fatalf("ResolveWorkspace(source): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), sourceWorkspace); err != nil {
		t.Fatalf("EnsureWorkspace(source): %v", err)
	}
	legacyRun := &RunRecord{
		RunID:         "run_existing_target_implement",
		WorkspaceID:   sourceWorkspace.WorkspaceID,
		WorkspaceRoot: sourceWorkspace.WorkspaceRoot,
		InvocationCWD: sourceWorkspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-2 * time.Minute)),
		PromptHash:    "hash_existing_target_run",
		MissionPath:   filepath.Join(sourceRoot, "existing.toml"),
		MissionRunID:  "mr_existing_target",
		PhaseIndex:    0,
		PhaseName:     "implement",
		ChangedPaths:  []string{"README.md", "docs/releasing.md"},
	}
	if err := store.UpsertRun(context.Background(), legacyRun); err != nil {
		t.Fatalf("UpsertRun(legacyRun): %v", err)
	}
	activeRun := &MissionRun{
		MissionRunID:        "mr_existing_target",
		WorkspaceID:         sourceWorkspace.WorkspaceID,
		WorkspaceRoot:       sourceWorkspace.WorkspaceRoot,
		RepoID:              sourceWorkspace.RepoID,
		SourceWorkspaceRoot: sourceWorkspace.WorkspaceRoot,
		IsolationMode:       schema.IsolationWorktree,
		TargetBranch:        "main",
		CandidateBranch:     "feature/existing",
		MissionPath:         filepath.Join(sourceRoot, "existing.toml"),
		MissionHash:         "hash_existing_target",
		Status:              MissionRunRunning,
		CreatedAt:           nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt:           nowRFC3339(time.Now()),
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  legacyRun.RunID,
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), activeRun); err != nil {
		t.Fatalf("UpsertMissionRun(activeRun): %v", err)
	}

	plan, err := resolveMissionStartExecutionPlan(context.Background(), store, sourceWorkspace, schema.IsolationWorktree, "main", schema.PromotionStrategyMerge, "")
	if plan != nil {
		cleanupAbandonedMissionExecutionPlan(context.Background(), plan)
	}
	if err != nil {
		t.Fatalf("resolveMissionStartExecutionPlan(): %v", err)
	}
	if len(plan.Warnings) < 2 {
		t.Fatalf("plan.Warnings = %#v, want co-target warnings", plan.Warnings)
	}
	if !strings.Contains(plan.Warnings[0], activeRun.MissionRunID) {
		t.Fatalf("plan.Warnings[0] = %q", plan.Warnings[0])
	}
	if !strings.Contains(plan.Warnings[1], "README.md") || !strings.Contains(plan.Warnings[1], "docs/releasing.md") {
		t.Fatalf("plan.Warnings[1] = %q", plan.Warnings[1])
	}
}

func TestRenderMissionRunShowsReadRecoveryAndHandoffSummary(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, _ := setupMissionCommandTestWorkspace(t, `
goal = "Status recovery surface"

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	missionRun := &MissionRun{
		MissionRunID:        "mr_status_recovery_surface",
		WorkspaceRoot:       workspaceRoot,
		MissionPath:         missionPath,
		CurrentPhase:        0,
		Status:              MissionRunRunning,
		RecoveryReason:      schema.MissionRecoveryReasonStaleSupervisorHandoff,
		TransitionState:     schema.MissionTransitionPhaseHandoffPending,
		TransitionUpdatedAt: "2026-03-26T12:00:00Z",
		CreatedAt:           "2026-03-26T11:59:00Z",
		UpdatedAt:           "2026-03-26T12:00:00Z",
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusCompleted,
		}},
	}

	if err := app.renderMissionRunWithOptions(nil, missionRun, false, missionRenderOptions{ReadRecoveryApplied: true}); err != nil {
		t.Fatalf("renderMissionRunWithOptions(): %v", err)
	}
	for _, needle := range []string{
		`Status: Running (phase 1/1 "implement" completed, handoff pending)`,
		"Read recovery: repaired mission state during this read",
		"Recovery: stale detached supervisor handoff was recovered",
		"Transition: phase handoff pending since 2026-03-26T12:00:00Z",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("rendered status missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestRunMissionValidateTextOmitsDefaultBudgetExhaustedPolicy(t *testing.T) {
	workspaceRoot := withIsolatedWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Build feature"

[[phases]]
name = "check"
prompt = "Check"
provider = "codex"
mode = "inspect"
outputs = ["check.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	if code := app.Run(context.Background(), []string{"mission", "validate", missionPath}); code != 0 {
		t.Fatalf("Run(mission validate) code = %d", code)
	}
	if strings.Contains(stdout.String(), "budget_exhausted_policy:") {
		t.Fatalf("mission validate text should omit default budget policy:\n%s", stdout.String())
	}
}

func TestPromoteMissionRunPersistsVerificationFailureBlockCode(t *testing.T) {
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
	if result.MissionRun.PromotionBlockedCode != schema.PromotionBlockedCodeVerificationFailure {
		t.Fatalf("PromotionBlockedCode = %q", result.MissionRun.PromotionBlockedCode)
	}
}

func TestPromotionAttemptDetailLinesIncludeConflictSiblings(t *testing.T) {
	lines := promotionAttemptDetailLines(&PromotionAttempt{
		ConflictSummary: "candidate overlaps with a recently promoted mission",
		ConflictPaths:   []string{"README.md"},
		ConflictSiblings: []schema.PromotionConflictSibling{{
			MissionRunID: "mr_sibling",
			PromotedAt:   time.Now().Add(-time.Minute).Format(time.RFC3339),
			MatchedPaths: []string{"README.md"},
		}},
	})
	if len(lines) < 3 {
		t.Fatalf("detail lines = %#v", lines)
	}
	if !strings.Contains(lines[0], "conflict summary:") {
		t.Fatalf("lines[0] = %q", lines[0])
	}
	if !strings.Contains(lines[1], "conflict paths: README.md") {
		t.Fatalf("lines[1] = %q", lines[1])
	}
	if !strings.Contains(lines[2], "likely sibling mission: mr_sibling") {
		t.Fatalf("lines[2] = %q", lines[2])
	}
}
