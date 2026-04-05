package orxtr

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestMissionShowIncludesRunChainAndArtifactPaths(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Build a tiny app"
tasks = ["build"]
done_criteria = ["artifacts exist"]

[[phases]]
name = "build"
prompt = "Build the app"
provider = "claude"
mode = "mutate"
outputs = ["index.html", "styles.css", "app.js", "README.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 3, 22, 1, 0, 0, 0, time.UTC)
	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_chain",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run1 := &RunRecord{
		RunID:         "run_first",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeMutate,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskRetryable,
		ErrorCode:     errs.CodeResultInvalid,
		ErrorMessage:  "result.json is missing",
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now.Add(10 * time.Second)),
		PromptHash:    "hash_first",
		MissionPath:   missionPath,
		MissionRunID:  "mr_show_chain",
		PhaseIndex:    0,
		PhaseName:     "build",
		ChangedPaths:  []string{".orxtr/artifacts/index.html", ".orxtr/artifacts/styles.css", ".orxtr/artifacts/app.js", ".orxtr/artifacts/README.md"},
		ModifiedByRun: []string{".orxtr/artifacts/index.html", ".orxtr/artifacts/styles.css", ".orxtr/artifacts/app.js", ".orxtr/artifacts/README.md"},
		Result: &ProviderResult{
			TaskState:  schema.TaskRetryable,
			SummaryMD:  "Artifacts created but structured output was missing.",
			NextAction: "resume",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	run2 := &RunRecord{
		RunID:           "run_second",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		InvocationCWD:   workspace.InvocationCWD,
		Provider:        schema.ProviderClaude,
		Mode:            schema.ModeMutate,
		RuleSet:         "base",
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskDone,
		ContinueOfRunID: run1.RunID,
		CreatedAt:       schema.NowRFC3339(now.Add(20 * time.Second)),
		UpdatedAt:       schema.NowRFC3339(now.Add(30 * time.Second)),
		EndedAt:         schema.NowRFC3339(now.Add(30 * time.Second)),
		PromptHash:      "hash_second",
		MissionPath:     missionPath,
		MissionRunID:    "mr_show_chain",
		PhaseIndex:      0,
		PhaseName:       "build",
		ChangedPaths:    []string{".orxtr/artifacts/index.html", ".orxtr/artifacts/styles.css", ".orxtr/artifacts/app.js", ".orxtr/artifacts/README.md", ".orxtr/result.json"},
		ModifiedByRun:   []string{".orxtr/result.json"},
		Result: &ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "Recovered completion state and finished the mission.",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	run1.ContinuedByRunID = run2.RunID

	if err := store.UpsertRun(context.Background(), run1); err != nil {
		t.Fatalf("UpsertRun(run1): %v", err)
	}
	if err := store.UpsertRun(context.Background(), run2); err != nil {
		t.Fatalf("UpsertRun(run2): %v", err)
	}

	run2Paths := store.PathsForRun(run2)
	if err := os.MkdirAll(run2Paths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(artifacts): %v", err)
	}
	for _, name := range []string{"index.html", "styles.css", "app.js", "README.md"} {
		if err := os.WriteFile(filepath.Join(run2Paths.ArtifactsDir, name), []byte(name+"\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_chain",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		Phases: []PhaseStatus{{
			Name:      "build",
			RunID:     run2.RunID,
			Status:    PhaseStatusCompleted,
			Artifacts: []string{"index.html", "styles.css", "app.js", "README.md"},
		}},
		CurrentPhase: 0,
		Status:       MissionRunCompleted,
		CreatedAt:    schema.NowRFC3339(now),
		UpdatedAt:    schema.NowRFC3339(now.Add(30 * time.Second)),
		CompletedAt:  schema.NowRFC3339(now.Add(30 * time.Second)),
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), snapshot); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Artifact paths:",
		"index.html ->",
		"Run chain:",
		"run_first completed/retryable_error claude/mutate",
		"run_second completed/done claude/mutate",
		"Changed: .orxtr/result.json",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if len(shown.Phases) != 1 || len(shown.Phases[0].RunChain) != 2 {
		t.Fatalf("shown = %+v", shown)
	}
	if shown.Phases[0].RunChain[0].RunID != run1.RunID || shown.Phases[0].RunChain[1].RunID != run2.RunID {
		t.Fatalf("run chain = %+v", shown.Phases[0].RunChain)
	}
	if len(shown.Phases[0].RunChain[1].ModifiedByRun) != 1 || shown.Phases[0].RunChain[1].ModifiedByRun[0] != ".orxtr/result.json" {
		t.Fatalf("run chain modified paths = %+v", shown.Phases[0].RunChain[1])
	}
}

func TestMissionShowSurfacesProviderVerdictAndRoutingOutcome(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Check a feature"

[[phases]]
name = "check"
prompt = "Check the feature"
provider = "codex"
mode = "inspect"
outputs = ["check.md"]
on_insufficient = "accept_with_warning"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_routing",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_show_routing",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_show_routing",
		PhaseIndex:    0,
		PhaseName:     "check",
		Result: &ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "known issue accepted",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_routing",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunCompleted,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []PhaseStatus{{
			Name:   "check",
			RunID:  run.RunID,
			Status: PhaseStatusCompleted,
			ProviderVerdicts: []PhaseArtifactVerdictStatus{{
				Artifact: "check.md",
				Status:   schema.ArtifactVerdictInsufficient,
				Summary:  "known issue accepted",
			}},
			RoutingOutcome: &PhaseRoutingOutcome{
				Source:                  schema.PhaseRoutingSourceProviderVerdict,
				Action:                  schema.PhaseOnInsufficientAcceptWithWarning,
				Justification:           "known issue accepted",
				ProviderVerdictArtifact: "check.md",
				ProviderVerdictStatus:   schema.ArtifactVerdictInsufficient,
			},
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "Provider verdict: check.md insufficient") {
		t.Fatalf("mission show text = %q", text)
	}
	if !strings.Contains(text, "Routing: accept_with_warning via provider_verdict [check.md insufficient]") {
		t.Fatalf("mission show text = %q", text)
	}

	stdout.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if len(report.Phases) != 1 || len(report.Phases[0].ProviderVerdicts) != 1 {
		t.Fatalf("report.Phases = %#v", report.Phases)
	}
	if report.Phases[0].RoutingOutcome == nil || report.Phases[0].RoutingOutcome.Action != schema.PhaseOnInsufficientAcceptWithWarning {
		t.Fatalf("RoutingOutcome = %#v", report.Phases[0].RoutingOutcome)
	}
}

func TestMissionShowJSONKeepsRoutingTargetPhaseIndexZero(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Rework to plan"

[[phases]]
name = "plan"
prompt = "Plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "check"
prompt = "Check"
provider = "codex"
mode = "inspect"
outputs = ["check.md"]
on_insufficient = "rework"
rework_target = "plan"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_target_zero",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_show_target_zero",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_show_target_zero",
		PhaseIndex:    1,
		PhaseName:     "check",
		Result: &ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "reroute to plan",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	zero := 0
	missionRun := &MissionRun{
		MissionRunID:  "mr_show_target_zero",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  1,
		Status:        MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusPending},
			{
				Name:   "check",
				RunID:  run.RunID,
				Status: PhaseStatusCompleted,
				RoutingOutcome: &PhaseRoutingOutcome{
					Source:           schema.PhaseRoutingSourceProviderVerdict,
					Action:           schema.PhaseOnInsufficientRework,
					TargetPhase:      "plan",
					TargetPhaseIndex: &zero,
					Justification:    "return to plan",
				},
			},
		},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if report.Phases[1].RoutingOutcome == nil || report.Phases[1].RoutingOutcome.TargetPhaseIndex == nil {
		t.Fatalf("RoutingOutcome = %#v", report.Phases[1].RoutingOutcome)
	}
	if got := *report.Phases[1].RoutingOutcome.TargetPhaseIndex; got != 0 {
		t.Fatalf("TargetPhaseIndex = %d, want 0", got)
	}
}

func TestMissionShowSurfacesDiscardRoutingOutcome(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Check a feature"

[[phases]]
name = "check"
prompt = "Check the feature"
provider = "codex"
mode = "inspect"
outputs = ["check.md"]
on_insufficient = "discard"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_discard",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_show_discard",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		EndedAt:       "2026-03-28T00:00:00Z",
		MissionPath:   missionPath,
		MissionRunID:  "mr_show_discard",
		PhaseIndex:    0,
		PhaseName:     "check",
		Result: &ProviderResult{
			TaskState:  schema.TaskDone,
			SummaryMD:  "discard this candidate",
			NextAction: "none",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_discard",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunFailed,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []PhaseStatus{{
			Name:   "check",
			RunID:  run.RunID,
			Status: PhaseStatusFailed,
			RoutingOutcome: &PhaseRoutingOutcome{
				Source:                  schema.PhaseRoutingSourceProviderVerdict,
				Action:                  schema.PhaseOnInsufficientDiscard,
				Justification:           "discard this candidate",
				ProviderVerdictArtifact: "check.md",
				ProviderVerdictStatus:   schema.ArtifactVerdictBlocked,
			},
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Routing: discard via provider_verdict [check.md blocked]") {
		t.Fatalf("mission show text = %q", stdout.String())
	}
}

func TestMissionShowDisplaysBudgetExhaustedPolicy(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Check candidate"
on_budget_exhausted = "discard"

[[phases]]
name = "check"
prompt = "Check"
provider = "codex"
mode = "inspect"
outputs = ["check.md"]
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

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_budget_policy",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		CreatedAt:     "2026-03-28T00:00:00Z",
		UpdatedAt:     "2026-03-28T00:00:00Z",
		Phases: []PhaseStatus{{
			Name:   "check",
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Budget exhausted policy: Discard") {
		t.Fatalf("mission show text = %q", stdout.String())
	}
}

func TestMissionShowIncludesLatestPromotionAttempt(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Promote candidate"
tasks = ["build"]
done_criteria = ["done"]

[[phases]]
name = "build"
prompt = "Build the app"
provider = "claude"
mode = "mutate"
outputs = ["app.txt"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 3, 22, 3, 0, 0, 0, time.UTC)
	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_promotion",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:           "mr_show_promotion",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		RepoID:                 "repo_show",
		SourceWorkspaceRoot:    workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		IsolationMode:          schema.IsolationWorktree,
		MissionPath:            missionPath,
		TargetBranch:           "main",
		CandidateBranch:        "github.com/mssoftjp/orxtr/ws_show_promotion/mr_show_promotion",
		PromotionStatus:        schema.PromotionPromoted,
		PromotionStrategy:      schema.PromotionStrategyMerge,
		PromotedAt:             schema.NowRFC3339(now.Add(2 * time.Minute)),
		Phases: []PhaseStatus{{
			Name:   "build",
			Status: PhaseStatusCompleted,
		}},
		CurrentPhase: 0,
		Status:       MissionRunCompleted,
		CreatedAt:    schema.NowRFC3339(now),
		UpdatedAt:    schema.NowRFC3339(now.Add(2 * time.Minute)),
		CompletedAt:  schema.NowRFC3339(now.Add(1 * time.Minute)),
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)
	if err := missionpkg.AppendPromotionAttempt(
		rundir.PromotionJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)),
		PromotionAttempt{
			Seq:                2,
			TS:                 schema.NowRFC3339(now.Add(2 * time.Minute)),
			MissionRunID:       missionRun.MissionRunID,
			TargetBranch:       missionRun.TargetBranch,
			CandidateBranch:    missionRun.CandidateBranch,
			TargetHead:         "abc123",
			Strategy:           schema.PromotionStrategyMerge,
			MergeSucceeded:     true,
			VerificationPassed: true,
			VerificationNotes:  []string{"verify: PASS (exit 0)"},
			FinalCommit:        "fedcba9876543210",
		},
	); err != nil {
		t.Fatalf("AppendPromotionAttempt(): %v", err)
	}
	siblingRoot := filepath.Join(store.Root(), "worktrees", "show", "mr_show_sibling")
	if err := os.MkdirAll(siblingRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(siblingRoot): %v", err)
	}
	sibling := &MissionRun{
		MissionRunID:           "mr_show_sibling",
		WorkspaceID:            "ws_show_sibling",
		WorkspaceRoot:          siblingRoot,
		RepoID:                 "repo_show",
		SourceWorkspaceRoot:    workspaceRoot,
		ExecutionWorkspaceRoot: siblingRoot,
		IsolationMode:          schema.IsolationWorktree,
		MissionPath:            filepath.Join(siblingRoot, "mission.toml"),
		MissionHash:            "hash_show_sibling",
		TargetBranch:           "main",
		CandidateBranch:        "github.com/mssoftjp/orxtr/ws_show_promotion/mr_show_sibling",
		PromotionStatus:        schema.PromotionBlocked,
		PromotionBlockedReason: "merge conflict",
		Phases: []PhaseStatus{{
			Name:   "review",
			Status: PhaseStatusCompleted,
		}},
		CurrentPhase: 0,
		Status:       MissionRunCompleted,
		CreatedAt:    schema.NowRFC3339(now),
		UpdatedAt:    schema.NowRFC3339(now.Add(3 * time.Minute)),
		CompletedAt:  schema.NowRFC3339(now.Add(2 * time.Minute)),
	}
	if err := store.UpsertMissionRun(context.Background(), sibling); err != nil {
		t.Fatalf("UpsertMissionRun(sibling): %v", err)
	}
	trialRoot := filepath.Join(store.Root(), "trial-worktrees", "show", sibling.MissionRunID+"-001")
	if err := os.MkdirAll(trialRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(trialRoot): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Promotion: Promoted",
		"Promotion attempt: #2 merge promoted fedcba987654",
		"verify: PASS (exit 0)",
		"Related Missions",
		"mr_show_sibling Completed promotion=Blocked worktree=retained",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if shown.LatestPromotionAttempt == nil || shown.LatestPromotionAttempt.FinalCommit != "fedcba9876543210" {
		t.Fatalf("shown latest promotion attempt = %+v", shown.LatestPromotionAttempt)
	}
	if shown.RepoView == nil || len(shown.RepoView.Runs) != 2 {
		t.Fatalf("shown repo view = %+v", shown.RepoView)
	}
}

func TestMissionShowIncludesSavepointHistory(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Inspect savepoints"
tasks = ["inspect"]
done_criteria = ["done"]

[[phases]]
name = "implement"
prompt = "Implement"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_savepoints",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_savepoints",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunPausedSavepoint,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now()),
		PendingSavepoint: &PendingSavepointRecord{
			Seq:        3,
			AttemptID:  "sp-003",
			PhaseIndex: 0,
			PhaseName:  "implement",
			RunID:      "run_impl",
		},
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusCompleted,
			RunID:  "run_impl",
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)
	if err := store.UpsertRun(context.Background(), &RunRecord{
		RunID:         "run_impl",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     missionRun.CreatedAt,
		UpdatedAt:     missionRun.UpdatedAt,
		MissionPath:   missionPath,
		MissionRunID:  missionRun.MissionRunID,
		PhaseIndex:    0,
		PhaseName:     "implement",
	}); err != nil {
		t.Fatalf("UpsertRun(run_impl): %v", err)
	}
	savepointsPath := rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	for _, record := range []SavepointRecord{
		{Seq: 1, AttemptID: "sp-001", TS: "2026-03-22T00:00:00Z", MissionRunID: missionRun.MissionRunID, PhaseIndex: 0, PhaseName: "implement", RunID: "run_impl", Commit: "0123456789abcdef", CreatedCommit: true},
		{Seq: 2, AttemptID: "sp-002", TS: "2026-03-22T00:01:00Z", MissionRunID: missionRun.MissionRunID, PhaseIndex: 0, PhaseName: "implement", RunID: "run_impl", Commit: "fedcba9876543210", CreatedCommit: false},
	} {
		if err := missionpkg.AppendSavepoint(savepointsPath, record); err != nil {
			t.Fatalf("AppendSavepoint(): %v", err)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if shown.LatestSavepoint == nil || shown.LatestSavepoint.AttemptID != "sp-002" {
		t.Fatalf("shown.LatestSavepoint = %+v", shown.LatestSavepoint)
	}
	if len(shown.Savepoints) != 2 || shown.ReportRun.PendingSavepoint == nil || shown.ReportRun.PendingSavepoint.AttemptID != "sp-003" {
		t.Fatalf("shown = %+v", shown)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{
		"Savepoint: head fedcba987654 after \"implement\"",
		"Pending savepoint: #3 sp-003 after \"implement\"",
		"pending #3 sp-003 after \"implement\"",
		"#1 commit 0123456789ab after \"implement\"",
		"#2 head fedcba987654 after \"implement\"",
	} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, stdout.String())
		}
	}
}

func TestMissionShowMarksRunningWorkspaceOutputsAsProvisional(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Show provisional output"

[[phases]]
name = "implement"
prompt = "Write the summary"
mode = "mutate"
outputs = ["summary.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run := &RunRecord{
		RunID:         "run_provisional_output",
		WorkspaceID:   "ws_provisional_output",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeMutate,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeRunning,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(time.Now()),
		UpdatedAt:     schema.NowRFC3339(time.Now()),
		PromptHash:    "provisional-output",
		SupervisorPID: os.Getpid(),
		MissionPath:   missionPath,
		MissionRunID:  "mr_provisional_output",
		PhaseIndex:    0,
		PhaseName:     "implement",
		ModifiedByRun: []string{".orxtr/runtime/missions/mr_provisional_output/artifacts/summary.md"},
	}
	if err := store.EnsureWorkspace(context.Background(), WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   run.WorkspaceID,
		IsGitRepo:     true,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}
	runtimePath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, "mr_provisional_output", "summary.md")
	if err := os.MkdirAll(filepath.Dir(runtimePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime path): %v", err)
	}
	if err := os.WriteFile(runtimePath, []byte("draft"), 0o600); err != nil {
		t.Fatalf("WriteFile(summary): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_provisional_output",
		WorkspaceID:   run.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
		Phases: []PhaseStatus{{
			Name:   "implement",
			RunID:  run.RunID,
			Status: PhaseStatusRunning,
		}},
		CurrentPhase: 0,
		Status:       MissionRunRunning,
		CreatedAt:    schema.NowRFC3339(time.Now()),
		UpdatedAt:    schema.NowRFC3339(time.Now()),
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "[available]") {
		t.Fatalf("stdout = %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var report missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(report): %v", err)
	}
	if got := report.Phases[0].Outputs[0].Status; got != "available" {
		t.Fatalf("output status = %q, want available", got)
	}
}

func TestMissionShowIncludesEvaluatorResolutionWithoutDecisions(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Evaluator resolution mission"
tasks = ["plan"]
done_criteria = ["planned"]

[evaluator]
provider = "claude"

[evaluator.phase_completion]
enabled = false

[[phases]]
name = "plan"
prompt = "Write the plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 3, 22, 4, 0, 0, 0, time.UTC)
	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_evaluator_resolution",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_evaluator_resolution",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunRunning,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		Phases: []PhaseStatus{{
			Name:   "plan",
			Status: PhaseStatusPending,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show evaluator resolution) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Evaluator: Enabled via Claude (implicit mission default; provider from explicit mission override; Post-run check: on · Phase completion check: off [explicit mission override] · Gate resolution: on · Conflict resolution: on · Failure recovery: on · Stall recovery: on)") {
		t.Fatalf("mission show evaluator output missing resolution:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json evaluator resolution) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if len(shown.Phases) != 1 || shown.Phases[0].Evaluator == nil {
		t.Fatalf("shown.Phases = %+v", shown.Phases)
	}
	if shown.Phases[0].Evaluator.EnabledSource != "mission_default" || shown.Phases[0].Evaluator.Provider != schema.ProviderClaude || shown.Phases[0].Evaluator.ProviderSource != "mission_override" {
		t.Fatalf("shown.Phases[0].Evaluator = %+v", shown.Phases[0].Evaluator)
	}
	if shown.Phases[0].Evaluator.PhaseCompletionEnabled || shown.Phases[0].Evaluator.PhaseCompletionSource != "mission_override" {
		t.Fatalf("shown.Phases[0].Evaluator = %+v", shown.Phases[0].Evaluator)
	}
}

func TestMissionShowUsesStoredEvaluatorResolutionAfterConfigChange(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Stored evaluator show mission"
tasks = ["implement"]
done_criteria = ["completed"]

[[phases]]
name = "implement"
prompt = "Implement the notes"
provider = "codex"
mode = "inspect"
outputs = ["note.md"]
`)

	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]

[evaluator]
enabled = true
provider = "claude"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{}, nil
	}
	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		final := *run
		now := nowRFC3339(time.Now())
		final.RuntimeState = RuntimeCompleted
		final.TaskState = TaskDone
		final.UpdatedAt = now
		final.EndedAt = now
		final.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"note.md": "note artifact\n",
			},
		}
		if err := store.UpsertRun(ctx, &final); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return &final, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start) code = %d, stderr=%q", code, stderr.String())
	}
	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(start): %v", err)
	}

	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte("[[[\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(broken config): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json stored evaluator) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if len(shown.Phases) != 1 || shown.Phases[0].Evaluator == nil {
		t.Fatalf("shown.Phases = %+v", shown.Phases)
	}
	if shown.Phases[0].Evaluator.Provider != schema.ProviderClaude || shown.Phases[0].Evaluator.ProviderSource != "config" || shown.Phases[0].Evaluator.EnabledSource != "config" {
		t.Fatalf("shown.Phases[0].Evaluator = %+v", shown.Phases[0].Evaluator)
	}
	if shown.Phases[0].Evaluator.PhaseCompletionEnabled || shown.Phases[0].Evaluator.PhaseCompletionInactiveReason != "single_phase_mission" {
		t.Fatalf("shown.Phases[0].Evaluator = %+v", shown.Phases[0].Evaluator)
	}
	if !shown.Phases[0].Evaluator.ConflictTriageEnabled || shown.Phases[0].Evaluator.ConflictTriageSource != "config" {
		t.Fatalf("shown.Phases[0].Evaluator = %+v", shown.Phases[0].Evaluator)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show stored evaluator) code = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Evaluator: Enabled via Claude (explicit config; Post-run check: on · Phase completion check: off [single-phase mission] · Gate resolution: on · Conflict resolution: on · Failure recovery: on · Stall recovery: on)") {
		t.Fatalf("mission show stored evaluator output = %q", stdout.String())
	}
}

func TestMissionShowRunChainTruncatesMissingAncestor(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Build a tiny app"
tasks = ["build"]
done_criteria = ["artifacts exist"]

[[phases]]
name = "build"
prompt = "Build the app"
provider = "claude"
mode = "mutate"
outputs = ["index.html"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 3, 22, 2, 0, 0, 0, time.UTC)
	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_chain_missing",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:           "run_latest",
		WorkspaceID:     workspace.WorkspaceID,
		WorkspaceRoot:   workspace.WorkspaceRoot,
		InvocationCWD:   workspace.InvocationCWD,
		Provider:        schema.ProviderClaude,
		Mode:            schema.ModeMutate,
		RuleSet:         "base",
		RuntimeState:    schema.RuntimeCompleted,
		TaskState:       schema.TaskDone,
		ContinueOfRunID: "run_missing_gc_parent",
		CreatedAt:       schema.NowRFC3339(now),
		UpdatedAt:       schema.NowRFC3339(now),
		EndedAt:         schema.NowRFC3339(now),
		PromptHash:      "hash_latest",
		MissionPath:     missionPath,
		MissionRunID:    "mr_show_chain_missing",
		PhaseIndex:      0,
		PhaseName:       "build",
		ModifiedByRun:   []string{"index.html"},
		Result: &ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "Latest retained run finished successfully.",
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	runPaths := store.PathsForRun(run)
	if err := os.MkdirAll(runPaths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(runPaths.ArtifactsDir, "index.html"), []byte("ok\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(index.html): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_chain_missing",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		Phases: []PhaseStatus{{
			Name:      "build",
			RunID:     run.RunID,
			Status:    PhaseStatusCompleted,
			Artifacts: []string{"index.html"},
		}},
		CurrentPhase: 0,
		Status:       MissionRunCompleted,
		CreatedAt:    schema.NowRFC3339(now),
		UpdatedAt:    schema.NowRFC3339(now),
		CompletedAt:  schema.NowRFC3339(now),
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "run not found") {
		t.Fatalf("mission show should truncate missing ancestors, stderr=%q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Run: run_latest") {
		t.Fatalf("mission show output missing latest run:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "Run chain:") {
		t.Fatalf("single retained run should not render multi-run chain:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show --json) code = %d, stderr=%q", code, stderr.String())
	}
	var shown missionShowReport
	if err := json.Unmarshal(stdout.Bytes(), &shown); err != nil {
		t.Fatalf("json.Unmarshal(show): %v", err)
	}
	if len(shown.Phases) != 1 || len(shown.Phases[0].RunChain) != 1 {
		t.Fatalf("shown = %+v", shown)
	}
	if shown.Phases[0].RunChain[0].RunID != run.RunID {
		t.Fatalf("run chain = %+v", shown.Phases[0].RunChain)
	}
}

func TestMissionShowOutputsMarksCompletedCheckpointArtifactsAsAwaitingAcceptance(t *testing.T) {
	workspaceRoot := t.TempDir()
	artifactPath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, "mr_checkpoint_done", "app.js")
	if err := os.MkdirAll(filepath.Dir(artifactPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(artifactPath, []byte("console.log('ok')\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_checkpoint_done",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		ModifiedByRun: []string{".orxtr/runtime/missions/mr_checkpoint_done/artifacts/app.js"},
	}
	outputs := missionShowOutputs(workspaceRoot, "mr_checkpoint_done", []string{"app.js"}, nil, PhaseStatusRunning, run, nil)
	if len(outputs) != 1 {
		t.Fatalf("len(outputs) = %d, want 1", len(outputs))
	}
	if !outputs[0].Available || outputs[0].Status != "checkpoint_pending" {
		t.Fatalf("outputs[0] = %+v", outputs[0])
	}
	if got := missionShowOutputSummary(outputs[0]); !strings.Contains(got, "[awaiting checkpoint acceptance]") {
		t.Fatalf("missionShowOutputSummary() = %q", got)
	}
}

func TestMissionShowOutputsIgnoreSeedArtifactsForCompletedCheckpoint(t *testing.T) {
	workspaceRoot := t.TempDir()
	artifactPath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, "mr_checkpoint_done_seed_only", "app.js")
	if err := os.MkdirAll(filepath.Dir(artifactPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(artifactPath, []byte("console.log('seed')\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_checkpoint_done_seed_only",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		ModifiedByRun: []string{".orxtr/runtime/missions/mr_checkpoint_done_seed_only/artifacts/README.md"},
	}
	outputs := missionShowOutputs(workspaceRoot, "mr_checkpoint_done_seed_only", []string{"app.js"}, nil, PhaseStatusRunning, run, nil)
	if len(outputs) != 1 {
		t.Fatalf("len(outputs) = %d, want 1", len(outputs))
	}
	if outputs[0].Available || outputs[0].Status != "running" {
		t.Fatalf("outputs[0] = %+v", outputs[0])
	}
}

func TestMissionShowOutputsUseWholeRunChainForProvisionalWorkspaceOutputs(t *testing.T) {
	workspaceRoot := t.TempDir()
	artifactPath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, "mr_chain", "app.js")
	if err := os.MkdirAll(filepath.Dir(artifactPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(artifactPath, []byte("console.log('ok')\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	run := &RunRecord{
		RunID:        "run_chain_leaf",
		RuntimeState: RuntimeRunning,
		TaskState:    TaskInProgress,
	}
	runChain := []missionShowRun{
		{
			RunID:         "run_chain_parent",
			ModifiedByRun: []string{".orxtr/runtime/missions/mr_chain/artifacts/app.js"},
		},
		{
			RunID: "run_chain_leaf",
		},
	}
	outputs := missionShowOutputs(workspaceRoot, "mr_chain", []string{"app.js"}, nil, PhaseStatusRunning, run, runChain)
	if len(outputs) != 1 {
		t.Fatalf("len(outputs) = %d, want 1", len(outputs))
	}
	if !outputs[0].Available || outputs[0].Status != "provisional" {
		t.Fatalf("outputs[0] = %+v", outputs[0])
	}
}

func TestMissionShowInputsDoesNotTreatLegacyWorkspaceArtifactsAsSeedForManifestBackedRuns(t *testing.T) {
	workspaceRoot := t.TempDir()
	legacyPath := missionpkg.WorkspaceArtifactPath(workspaceRoot, "plan.md")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(legacyPath, []byte("legacy\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	inputs := missionShowInputs(workspaceRoot, []string{"plan.md"}, nil, nil)
	if len(inputs) != 1 {
		t.Fatalf("len(inputs) = %d, want 1", len(inputs))
	}
	if inputs[0].Available || inputs[0].Seed || inputs[0].Status != "missing" {
		t.Fatalf("inputs[0] = %+v", inputs[0])
	}
}

func TestMissionShowInputsDoesNotTreatLegacyWorkspaceArtifactsAsCompatibilityForLegacyRuns(t *testing.T) {
	workspaceRoot := t.TempDir()
	legacyPath := missionpkg.WorkspaceArtifactPath(workspaceRoot, "plan.md")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(legacyPath, []byte("legacy\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	inputs := missionShowInputs(workspaceRoot, []string{"plan.md"}, nil, nil)
	if len(inputs) != 1 {
		t.Fatalf("len(inputs) = %d, want 1", len(inputs))
	}
	if inputs[0].Available || inputs[0].Seed || inputs[0].Status != "missing" || inputs[0].Path != "" {
		t.Fatalf("inputs[0] = %+v", inputs[0])
	}
}

func TestMissionShowOutputsRequireObservedMissionRuntimeProjection(t *testing.T) {
	workspaceRoot := t.TempDir()
	runtimePath := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, "mr_runtime_projection", "app.js")
	if err := os.MkdirAll(filepath.Dir(runtimePath), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(runtimePath, []byte("console.log('runtime')\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	run := &RunRecord{
		RunID:        "run_runtime_projection",
		RuntimeState: RuntimeRunning,
		TaskState:    TaskInProgress,
	}
	outputs := missionShowOutputs(workspaceRoot, "mr_runtime_projection", []string{"app.js"}, nil, PhaseStatusRunning, run, nil)
	if len(outputs) != 1 {
		t.Fatalf("len(outputs) = %d, want 1", len(outputs))
	}
	if outputs[0].Available || outputs[0].Status != "running" {
		t.Fatalf("outputs[0] = %+v", outputs[0])
	}
}

func TestMissionShowStripsRecoveredArtifactDelimitersFromSummary(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Plan mission"
tasks = ["plan"]
done_criteria = ["plan captured"]

[[phases]]
name = "plan"
prompt = "Write the plan"
provider = "claude"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Date(2026, 3, 22, 3, 0, 0, 0, time.UTC)
	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_summary_strip",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	run := &RunRecord{
		RunID:         "run_summary_strip",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		InvocationCWD: workspace.InvocationCWD,
		Provider:      schema.ProviderClaude,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeCompleted,
		TaskState:     schema.TaskDone,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		EndedAt:       schema.NowRFC3339(now),
		PromptHash:    "summary-strip-hash",
		MissionPath:   missionPath,
		MissionRunID:  "mr_show_summary_strip",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState: schema.TaskDone,
			SummaryMD: "Plan summary\n\n--- BEGIN plan.md ---\n# Plan\n\nUse summary fallback.\n--- END plan.md ---",
			Warnings:  []string{"Recovered plain-text Claude result from summary fallback; structured_output was missing."},
		},
	}
	if err := store.UpsertRun(context.Background(), run); err != nil {
		t.Fatalf("UpsertRun(run): %v", err)
	}

	runPaths := store.PathsForRun(run)
	if err := os.MkdirAll(runPaths.ArtifactsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(artifacts): %v", err)
	}
	if err := os.WriteFile(filepath.Join(runPaths.ArtifactsDir, "plan.md"), []byte("# Plan\n\nUse summary fallback.\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(plan.md): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_summary_strip",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunCompleted,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		CompletedAt:   schema.NowRFC3339(now),
		Phases: []PhaseStatus{{
			Name:      "plan",
			Status:    PhaseStatusCompleted,
			RunID:     run.RunID,
			Artifacts: []string{"plan.md"},
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	for _, unexpected := range []string{"--- BEGIN plan.md ---", "--- END plan.md ---"} {
		if strings.Contains(text, unexpected) {
			t.Fatalf("mission show output unexpectedly contains %q:\n%s", unexpected, text)
		}
	}
	for _, needle := range []string{"Plan summary", "# Plan", "Use summary fallback."} {
		if !strings.Contains(text, needle) {
			t.Fatalf("mission show output missing %q:\n%s", needle, text)
		}
	}
}

func TestMissionShowCheckpointReason(t *testing.T) {
	cases := []struct {
		name             string
		reason           string
		want             string
		wantIncludesTurn bool
	}{
		{
			name:             "turn interval",
			reason:           "turn_interval:2",
			want:             "completed 2 turns in this phase",
			wantIncludesTurn: true,
		},
		{
			name:             "max turns",
			reason:           "max_turns_reached:3",
			want:             "reached the phase turn limit at 3 turns",
			wantIncludesTurn: true,
		},
		{
			name:             "file pattern",
			reason:           "file_pattern:db/*.sql:db/migrate.sql",
			want:             "file change matched db/*.sql (db/migrate.sql)",
			wantIncludesTurn: false,
		},
		{
			name:             "task boundary",
			reason:           "task_boundary:Implement endpoint",
			want:             "completed task \"Implement endpoint\"",
			wantIncludesTurn: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, includesTurn := missionShowCheckpointReason(tc.reason)
			if got != tc.want || includesTurn != tc.wantIncludesTurn {
				t.Fatalf("missionShowCheckpointReason(%q) = %q/%v, want %q/%v", tc.reason, got, includesTurn, tc.want, tc.wantIncludesTurn)
			}
		})
	}
}

func TestMissionShowActionHintAuthFailure(t *testing.T) {
	missionRun := &MissionRun{Status: MissionRunPausedFailure}
	phases := []missionShowPhase{{
		Name:      "plan",
		Status:    PhaseStatusFailed,
		Provider:  schema.ProviderCodex,
		ErrorCode: errs.CodeProviderAuthRequired,
	}}

	got := missionShowActionHint(missionRun, phases)
	if !strings.Contains(got, "codex auth") || !strings.Contains(got, "orxtr mission continue") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowActionHintPartialOutputs(t *testing.T) {
	missionRun := &MissionRun{Status: MissionRunPausedFailure}
	phases := []missionShowPhase{{
		Name:      "implement",
		Status:    PhaseStatusFailed,
		TaskState: schema.TaskPartial,
		RunChain: []missionShowRun{{
			RunID:         "run_partial",
			ModifiedByRun: []string{".orxtr/artifacts/index.html", ".orxtr/artifacts/app.js"},
		}},
		Outputs: []missionShowOutput{
			{Name: "index.html", Available: true},
			{Name: "README.md", Available: false},
		},
	}}

	got := missionShowActionHint(missionRun, phases)
	if !strings.Contains(got, "inspect the files changed by the failed phase") || !strings.Contains(got, "README.md") || !strings.Contains(got, "orxtr mission continue") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowActionHintReviewFindings(t *testing.T) {
	got := missionShowActionHint(&MissionRun{Status: MissionRunPausedFindingsRouting}, nil)
	if !strings.Contains(got, "orxtr mission continue") || !strings.Contains(got, "orxtr mission reject") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
	if !strings.Contains(got, "advance to fix") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowActionHintPausedSavepoint(t *testing.T) {
	got := missionShowActionHint(&MissionRun{Status: MissionRunPausedSavepoint}, nil)
	if !strings.Contains(got, "orxtr mission continue") || !strings.Contains(got, "savepoint") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowActionHintReadRecoveryFailure(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status:         MissionRunPausedFailure,
		RecoveryReason: schema.MissionRecoveryReasonInterruptedPhaseRun,
	}, nil)
	if !strings.Contains(got, "interrupted during detached execution") || !strings.Contains(got, "orxtr mission continue") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowActionHintReadRecoveryTerminalFailure(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status:         MissionRunPausedFailure,
		RecoveryReason: schema.MissionRecoveryReasonFailedPhaseRun,
	}, nil)
	if !strings.Contains(got, "terminal failure") || !strings.Contains(got, "orxtr mission continue") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowActionHintPromotionBlockedFailure(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status:                 MissionRunPausedFailure,
		PromotionBlockedCode:   schema.PromotionBlockedCodeSourceWorkspaceDirty,
		PromotionBlockedReason: "source workspace must be clean before promotion finalization",
		CurrentPhase:           0,
	}, []missionShowPhase{{
		Name: "integrate",
		RoutingOutcome: &PhaseRoutingOutcome{
			ResumeGuidance:          "clean the source workspace before retrying integration",
			AutomationBlockedReason: "auto-reroute limit reached after 2/2 attempts for phase \"integrate\" -> phase \"fix\" on blocker \"source_workspace_dirty\"",
		},
	}})
	if !strings.Contains(got, "clean the source workspace before retrying integration") || !strings.Contains(got, "orxtr mission continue") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
	if !strings.Contains(got, "auto-reroute limit reached") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowActionHintPromotionBlockedBranchMismatch(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status:                 MissionRunPausedFailure,
		PromotionBlockedCode:   schema.PromotionBlockedCodeSourceWorkspaceBranchMismatch,
		PromotionBlockedReason: `source workspace must be on target branch "main" before promotion`,
		CurrentPhase:           0,
	}, []missionShowPhase{{
		Name: "integrate",
	}})
	if !strings.Contains(got, "switch the source workspace back to the target branch") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
	if !strings.Contains(got, "rerun integrate") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestRenderAutoIterationSummary(t *testing.T) {
	got := renderAutoIterationSummary(&schema.AutoIterationState{
		EventCount: 4,
		EventLimit: 10,
		Breakdown: []schema.AutoIterationBreakdown{
			{Mechanism: schema.AutoIterationMechanismProviderContinuation, Count: 2},
			{Mechanism: schema.AutoIterationMechanismGateRetry, Count: 1},
			{Mechanism: schema.AutoIterationMechanismPhaseReroute, Count: 1},
		},
	})
	if !strings.Contains(got, "4/10 events") {
		t.Fatalf("renderAutoIterationSummary() = %q", got)
	}
	for _, needle := range []string{"provider continuation 2", "gate retry 1", "phase reroute 1"} {
		if !strings.Contains(got, needle) {
			t.Fatalf("renderAutoIterationSummary() missing %q: %q", needle, got)
		}
	}
}

func TestMissionShowActionHintAutoIterationBudget(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status: MissionRunPausedFailure,
		AutoIteration: &schema.AutoIterationState{
			LastStopReason: schema.AutoIterationStopReasonIterationBudgetExhausted,
			LastStopDetail: "auto-iteration event budget exhausted (15/15)",
		},
	}, nil)
	if !strings.Contains(got, "auto-iteration event budget exhausted") || !strings.Contains(got, "orxtr mission continue") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
}

func TestMissionShowRendersMissionWarnings(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Status warning surface"

[[phases]]
name = "integrate"
prompt = "Integrate"
provider = "codex"
mode = "mutate"
outputs = ["integrate.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace := WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_show_warning",
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(context.Background(), workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	missionRun := &MissionRun{
		MissionRunID:  "mr_show_warning",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:   missionPath,
		CurrentPhase:  0,
		Status:        MissionRunCompleted,
		Warnings: []string{
			"source workspace has promotion-relevant local changes (scratch.txt); integrate promotion will pause until the source workspace is clean",
		},
		CreatedAt: "2026-03-29T00:00:00Z",
		UpdatedAt: "2026-03-29T00:00:00Z",
		Phases: []PhaseStatus{{
			Name:   "integrate",
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	writeMissionSnapshotForRunFromPath(t, store, missionRun, missionPath)

	if code := app.Run(context.Background(), []string{"mission", "show", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission show) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "Warning:") || !strings.Contains(text, "promotion-relevant local changes") {
		t.Fatalf("mission show text = %q", text)
	}
}

func TestMissionShowActionHintFinalizationPending(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status:        MissionRunRunning,
		Detached:      true,
		SupervisorPID: 123,
		CurrentPhase:  0,
		Phases: []PhaseStatus{{
			Name:   "integrate",
			Status: PhaseStatusCompleted,
		}},
	}, nil)
	if !strings.Contains(got, "reconciled by the detached supervisor") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
	if strings.Contains(got, "orxtr mission continue") || strings.Contains(got, "orxtr mission abort") || strings.Contains(got, "orxtr mission skip") {
		t.Fatalf("missionShowActionHint() = %q, want no intervention commands", got)
	}
}

func TestMissionShowActionHintDetachedReconciliationPending(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status:          MissionRunRunning,
		Detached:        true,
		SupervisorPID:   123,
		CurrentPhase:    0,
		TransitionState: schema.MissionTransitionPhaseHandoffPending,
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusCompleted,
		}, {
			Name:   "review",
			Status: PhaseStatusPending,
		}},
	}, []missionShowPhase{{
		Name:   "implement",
		Status: PhaseStatusCompleted,
	}, {
		Name:   "review",
		Status: PhaseStatusPending,
	}})
	if !strings.Contains(got, "phase handoff is still being reconciled") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
	if strings.Contains(got, "orxtr mission continue") || strings.Contains(got, "orxtr mission abort") || strings.Contains(got, "orxtr mission skip") {
		t.Fatalf("missionShowActionHint() = %q, want no intervention commands", got)
	}
}

func TestMissionShowActionHintDetachedInterruptedPhaseReconciliation(t *testing.T) {
	got := missionShowActionHint(&MissionRun{
		Status:        MissionRunRunning,
		Detached:      true,
		SupervisorPID: 123,
		CurrentPhase:  0,
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusRunning,
		}},
	}, []missionShowPhase{{
		Name:         "implement",
		Status:       PhaseStatusRunning,
		RuntimeState: schema.RuntimeInterrupted,
		TaskState:    schema.TaskRetryable,
	}})
	if !strings.Contains(got, "still reconciling the current phase") {
		t.Fatalf("missionShowActionHint() = %q", got)
	}
	if strings.Contains(got, "orxtr mission continue") || strings.Contains(got, "orxtr mission abort") || strings.Contains(got, "orxtr mission skip") {
		t.Fatalf("missionShowActionHint() = %q, want no intervention commands", got)
	}
}
