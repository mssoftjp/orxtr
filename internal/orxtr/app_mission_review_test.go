package orxtr

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/ids"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
)

func TestRunMissionForegroundReviewContinuesPausedReviewFindings(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, _ := setupMissionCommandTestWorkspace(t, `
goal = "Interactive review findings mission"
tasks = ["review", "fix"]
done_criteria = ["completed"]

[[phases]]
name = "review"
prompt = "Review the implementation"
provider = "codex"
mode = "inspect"
outputs = ["review.md"]

[[phases]]
name = "fix"
prompt = "Apply the fixes"
provider = "codex"
mode = "mutate"
inputs = ["review.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	if err := os.WriteFile(filepath.Join(workspaceRoot, "README.md"), []byte("seed\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	runGit(t, workspaceRoot, "init", "-q")
	runGit(t, workspaceRoot, "config", "user.email", "test@example.com")
	runGit(t, workspaceRoot, "config", "user.name", "orxtr Test")
	runGit(t, workspaceRoot, "add", "README.md", ".orxtr/config.toml", "mission.toml")
	runGit(t, workspaceRoot, "commit", "-q", "-m", "init")

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	mission, _, err := missionpkg.LoadAndValidate(missionPath)
	if err != nil {
		t.Fatalf("LoadAndValidate(): %v", err)
	}

	now := time.Now()
	runReview := &RunRecord{
		RunID:         "run_review_findings_gate",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-time.Minute)),
		EndedAt:       nowRFC3339(now.Add(-time.Minute)),
		PromptHash:    "review-findings-phase",
		MissionPath:   missionPath,
		MissionRunID:  "mr_review_findings_gate",
		PhaseIndex:    0,
		PhaseName:     "review",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "review complete",
			NextAction: "none",
		},
	}
	createPreparedRunWithPrompt(t, store, runReview, "review prompt")
	paths := store.PathsForRun(runReview)
	if err := os.MkdirAll(paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.ArtifactsDir, "review.md"), []byte("Fix the two issues."), 0o600); err != nil {
		t.Fatalf("WriteFile(review artifact): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_review_findings_gate",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedFindingsRouting,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-time.Minute)),
		Phases: []PhaseStatus{
			{Name: "review", RunID: runReview.RunID, Status: PhaseStatusCompleted, Artifacts: []string{"review.md"}},
			{Name: "fix", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	app.stdin = strings.NewReader("c\n")
	app.missionReviewTTY = func() bool { return true }
	fixRuns := 0
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		fixRuns++
		now := nowRFC3339(time.Now())
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = now
		run.EndedAt = now
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "fix complete",
			NextAction: "none",
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	resolved, err := app.runMissionForegroundReview(context.Background(), store, missionRun, mission, cfg, workspace)
	if err != nil {
		t.Fatalf("runMissionForegroundReview(): %v", err)
	}
	if fixRuns != 1 {
		t.Fatalf("fixRuns = %d, want 1", fixRuns)
	}
	if resolved.Status != MissionRunCompleted {
		t.Fatalf("resolved.Status = %q, want %q", resolved.Status, MissionRunCompleted)
	}
	if resolved.Phases[1].Status != PhaseStatusCompleted {
		t.Fatalf("resolved phases = %+v", resolved.Phases)
	}
	out := stdout.String()
	if !strings.Contains(out, `Review findings: accept the findings and continue to phase "fix"`) {
		t.Fatalf("stdout missing review findings prompt:\n%s", out)
	}
	if !strings.Contains(out, "[c]ontinue") {
		t.Fatalf("stdout missing continue choice:\n%s", out)
	}
}

func TestRunMissionStatusShowsReviewFindingsRoutingSummary(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Review routing summary mission"
tasks = ["review", "fix"]
done_criteria = ["completed"]

[[phases]]
name = "review"
prompt = "Review"
provider = "codex"
mode = "inspect"
outputs = ["review.md"]

[[phases]]
name = "fix"
prompt = "Fix"
provider = "codex"
mode = "mutate"
inputs = ["review.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Now()
	runReview := &RunRecord{
		RunID:         "run_review_summary",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.WorkspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-time.Minute)),
		EndedAt:       nowRFC3339(now.Add(-time.Minute)),
		PromptHash:    "review-summary",
		MissionPath:   missionPath,
		MissionRunID:  "mr_review_summary",
		PhaseIndex:    0,
		PhaseName:     "review",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "review complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(context.Background(), runReview); err != nil {
		t.Fatalf("UpsertRun(review): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(runReview).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(now.Add(-time.Minute)),
		RunID:          runReview.RunID,
		Type:           "phase_completion_assessment",
		Response:       "pause",
		PolicyRef:      "evaluator.phase_completion",
		EvaluatorModel: "gpt-5.4-xhigh",
		Confidence:     0.92,
		Assessment:     json.RawMessage(`{"proceed":false,"confidence":0.92}`),
	}); err != nil {
		t.Fatalf("AppendDecision(phase completion): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(runReview).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(now.Add(-50 * time.Second)),
		RunID:          runReview.RunID,
		Type:           "review_findings_routing",
		Response:       "manual_routing_required",
		PolicyRef:      "phase.review_findings_routing",
		EvaluatorModel: "gpt-5.4-xhigh",
		Confidence:     0.92,
		Detail:         `next phase "fix" needs an operator decision`,
		Assessment:     json.RawMessage(`{"proceed":false,"confidence":0.92}`),
	}); err != nil {
		t.Fatalf("AppendDecision(review routing): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_review_summary",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedFindingsRouting,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-50 * time.Second)),
		Phases: []PhaseStatus{
			{Name: "review", RunID: runReview.RunID, Status: PhaseStatusCompleted, Artifacts: []string{"review.md"}},
			{Name: "fix", Status: PhaseStatusPending},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `Evaluator: phase completion assessed (confidence: 0.92, proceed: no); review findings require manual routing`) {
		t.Fatalf("mission status missing routing summary:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json) code = %d, stderr=%q", code, stderr.String())
	}
	var payload struct {
		PhaseEvaluators []missionPhaseEvaluatorSummary `json:"phase_evaluators"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if len(payload.PhaseEvaluators) != 2 {
		t.Fatalf("len(payload.PhaseEvaluators) = %d, want 2 (%+v)", len(payload.PhaseEvaluators), payload.PhaseEvaluators)
	}
	if payload.PhaseEvaluators[0].LatestType != "review_findings_routing" || payload.PhaseEvaluators[0].LatestResponse != "manual_routing_required" {
		t.Fatalf("phase 0 latest evaluator = %+v", payload.PhaseEvaluators[0])
	}
	if payload.PhaseEvaluators[0].Summary != "phase completion assessed (confidence: 0.92, proceed: no); review findings require manual routing" {
		t.Fatalf("phase 0 evaluator summary = %+v", payload.PhaseEvaluators[0])
	}
}

func TestRunMissionStatusShowsPhaseReviewAutoRecoverSummary(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Phase review auto recover mission"
tasks = ["implement", "fix"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the change"
provider = "codex"
mode = "mutate"
outputs = ["implementation.md"]
gate = "quality_gate"

[[phases]]
name = "fix"
prompt = "Apply the fixes"
provider = "codex"
mode = "mutate"
outputs = ["final.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 3, 27, 0, 0, 0, 0, time.UTC)
	workspaceID := ids.WorkspaceID(workspaceRoot)
	if err := store.EnsureWorkspace(context.Background(), WorkspaceInfo{
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_phase_quality_gate_summary",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  1,
		Status:        MissionRunRunning,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-50 * time.Second)),
		Phases: []PhaseStatus{
			{Name: "implement", RunID: "run_phase_quality_gate_summary", Status: PhaseStatusCompleted, Artifacts: []string{"implementation.md"}},
			{Name: "fix", Status: PhaseStatusRunning},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_phase_quality_gate_summary",
		WorkspaceID:   workspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeMutate,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-time.Minute)),
		EndedAt:       nowRFC3339(now.Add(-time.Minute)),
		PromptHash:    "ai-review-summary",
		MissionPath:   missionPath,
		MissionRunID:  "mr_phase_quality_gate_summary",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "implementation complete",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(now.Add(-time.Minute)),
		RunID:          run.RunID,
		Type:           "phase_completion_assessment",
		Response:       "pause",
		PolicyRef:      "evaluator.phase_completion",
		EvaluatorModel: "gpt-5.4",
		Confidence:     0.91,
		Assessment:     json.RawMessage(`{"proceed":false,"confidence":0.91}`),
	}); err != nil {
		t.Fatalf("AppendDecision(phase completion): %v", err)
	}
	if err := missionpkg.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:             nowRFC3339(now.Add(-50 * time.Second)),
		RunID:          run.RunID,
		Type:           "phase_quality_gate",
		Response:       "auto_recover",
		PolicyRef:      "evaluator.phase_completion",
		EvaluatorModel: "gpt-5.4",
		Confidence:     0.91,
		Detail:         `auto-recovered into phase "fix" using evaluator guidance`,
		Assessment:     json.RawMessage(`{"proceed":false,"confidence":0.91,"next_phase":"fix","recovery_prompt":"fix it"}`),
	}); err != nil {
		t.Fatalf("AppendDecision(phase ai review): %v", err)
	}

	if code := app.Run(context.Background(), []string{"mission", "status", "--verbose", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `Evaluator: phase completion assessed (confidence: 0.91, proceed: no); quality gate auto-recovered into fix`) {
		t.Fatalf("mission status missing auto-recover summary:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "status", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission status --json) code = %d, stderr=%q", code, stderr.String())
	}
	var payload struct {
		PhaseEvaluators []missionPhaseEvaluatorSummary `json:"phase_evaluators"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if len(payload.PhaseEvaluators) != 2 {
		t.Fatalf("len(payload.PhaseEvaluators) = %d, want 2 (%+v)", len(payload.PhaseEvaluators), payload.PhaseEvaluators)
	}
	if payload.PhaseEvaluators[0].LatestType != "phase_quality_gate" || payload.PhaseEvaluators[0].LatestResponse != "auto_recover" {
		t.Fatalf("phase 0 latest evaluator = %+v", payload.PhaseEvaluators[0])
	}
	if payload.PhaseEvaluators[0].Summary != "phase completion assessed (confidence: 0.91, proceed: no); quality gate auto-recovered into fix" {
		t.Fatalf("phase 0 evaluator summary = %+v", payload.PhaseEvaluators[0])
	}
}
