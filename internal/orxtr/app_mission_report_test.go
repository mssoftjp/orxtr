package orxtr

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestRunMissionReportWritesWorkspaceLocalFilesFromLocalState(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report local-only"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]

[[phases]]
name = "review"
prompt = "Review {{artifact:plan.md}}"
provider = "codex"
mode = "inspect"
inputs = ["plan.md"]
outputs = ["review.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := WorkspaceInfo{
		WorkspaceID:   "ws_report_local",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Date(2026, 4, 2, 12, 0, 0, 0, time.UTC)
	exitZero := 0
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_local",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_local",
		CurrentPhase:           1,
		Status:                 MissionRunCompleted,
		CreatedAt:              nowRFC3339(now.Add(-3 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		InputTokens:            120,
		OutputTokens:           80,
		TotalTokens:            200,
		TokenUsageReliable:     true,
		VerificationSummary:    "all gates passed",
		VerificationResults: []VerificationGateResult{
			{Name: "lint", Command: "go test ./...", Passed: true, ExitCode: 0},
		},
		AutoRerouteCounters: []schema.AutoRerouteCounter{
			{SourcePhase: "review", SourcePhaseIndex: 1, TargetPhase: "review", TargetPhaseIndex: 1, BlockedCode: "quality_gate_fail", Count: 2, LastTriggeredAt: nowRFC3339(now.Add(-30 * time.Second))},
		},
		Phases: []PhaseStatus{
			{
				Name:               "plan",
				Status:             PhaseStatusCompleted,
				RunID:              "run_plan",
				StartedAt:          nowRFC3339(now.Add(-3 * time.Minute)),
				EndedAt:            nowRFC3339(now.Add(-2 * time.Minute)),
				DurationMS:         60_000,
				TurnCount:          2,
				ExitCode:           &exitZero,
				Artifacts:          []string{"plan.md"},
				TotalTokens:        90,
				TokenUsageReliable: true,
			},
			{
				Name:                "review",
				Status:              PhaseStatusCompleted,
				RunID:               "run_review",
				StartedAt:           nowRFC3339(now.Add(-90 * time.Second)),
				EndedAt:             nowRFC3339(now),
				DurationMS:          90_000,
				TurnCount:           3,
				ExitCode:            &exitZero,
				Artifacts:           []string{"review.md"},
				VerificationSummary: "passed",
				VerificationStatus:  "passed",
				RoutingOutcome: &PhaseRoutingOutcome{
					Action:           schema.PhaseOnInsufficientAcceptWithWarning,
					BlockedCode:      "quality_gate_fail",
					AutoRerouteCount: 2,
					AutoRerouteLimit: 3,
				},
				TotalTokens:        110,
				TokenUsageReliable: true,
			},
		},
	}
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionRunLocalFirst(): %v", err)
	}

	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.PersistMissionSnapshotLocalFirst(store, missionRun, snapshot, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionSnapshotLocalFirst(): %v", err)
	}
	manifest := missionpkg.NewArtifactManifest(missionRun.MissionRunID)
	manifest.Set("plan.md", "run_plan")
	manifest.Set("review.md", "run_review")
	if err := missionpkg.PersistArtifactManifestLocalFirst(store, missionRun, manifest, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistArtifactManifestLocalFirst(): %v", err)
	}
	for _, name := range []string{"plan.md", "review.md"} {
		path := missionpkg.WorkspaceMissionArtifactPath(workspaceRoot, missionRun.MissionRunID, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("MkdirAll(%s): %v", name, err)
		}
		if err := os.WriteFile(path, []byte(name+"\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	if err := os.Remove(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root mission.json): %v", err)
	}
	if err := os.Remove(rundir.ArtifactManifestPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root artifact-manifest.json): %v", err)
	}

	if code := app.Run(ctx, []string{"mission", "report", "--write", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --write --json) code = %d, stderr=%q", code, stderr.String())
	}

	var report missionExecutionReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(report): %v", err)
	}
	if report.Mission.MissionRunID != missionRun.MissionRunID || report.Mission.Status != MissionRunCompleted {
		t.Fatalf("report.Mission = %+v", report.Mission)
	}
	if len(report.Phases) != 2 {
		t.Fatalf("len(report.Phases) = %d, want 2", len(report.Phases))
	}
	if got := report.Phases[1].AttemptCount; got != 3 {
		t.Fatalf("report.Phases[1].AttemptCount = %d, want 3", got)
	}
	if got := report.Phases[1].AttemptCountKind; got != missionReportAttemptCountKind {
		t.Fatalf("report.Phases[1].AttemptCountKind = %q", got)
	}
	reportDir := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "report")
	for _, name := range []string{missionReportMarkdownFilename, missionReportJSONFilename} {
		if _, err := os.Stat(filepath.Join(reportDir, name)); err != nil {
			t.Fatalf("Stat(%s): %v", name, err)
		}
	}
	markdown, err := os.ReadFile(filepath.Join(reportDir, missionReportMarkdownFilename))
	if err != nil {
		t.Fatalf("ReadFile(markdown): %v", err)
	}
	if !strings.Contains(string(markdown), "## Phase Summary") || !strings.Contains(string(markdown), "## Verification Results") {
		t.Fatalf("mission report markdown = %q", string(markdown))
	}
}

func TestMissionStartAutoMaterializesMissionReport(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Auto materialize mission report"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	app.runChainRunner = func(ctx context.Context, store *Store, run *RunRecord) (*RunRecord, error) {
		started := nowRFC3339(time.Now().Add(-1 * time.Minute))
		ended := nowRFC3339(time.Now())
		run.StartedAt = started
		run.RuntimeState = RuntimeCompleted
		run.TaskState = TaskDone
		run.UpdatedAt = ended
		run.EndedAt = ended
		run.TotalTokens = 42
		run.TokenUsageReliable = true
		run.TurnCount = 1
		run.Result = &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "completed",
			NextAction: "none",
			Artifacts: map[string]string{
				"plan.md": "plan artifact\n",
			},
		}
		if err := store.UpsertRun(ctx, run); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return run, nil
	}

	if code := app.Run(context.Background(), []string{"mission", "start", "--json", missionPath}); code != 0 {
		t.Fatalf("Run(mission start --json) code = %d, stderr=%q", code, stderr.String())
	}

	var started MissionRun
	if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
		t.Fatalf("json.Unmarshal(started): %v", err)
	}
	if started.Status != MissionRunCompleted {
		t.Fatalf("started.Status = %q, want completed", started.Status)
	}
	reportDir := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", started.MissionRunID, "report")
	reportJSONPath := filepath.Join(reportDir, missionReportJSONFilename)
	if _, err := os.Stat(reportJSONPath); err != nil {
		t.Fatalf("Stat(report json): %v", err)
	}
	reportData, err := os.ReadFile(reportJSONPath)
	if err != nil {
		t.Fatalf("ReadFile(report json): %v", err)
	}
	var report missionExecutionReport
	if err := json.Unmarshal(reportData, &report); err != nil {
		t.Fatalf("json.Unmarshal(materialized report): %v", err)
	}
	if report.Mission.MissionRunID != started.MissionRunID || report.Mission.Status != MissionRunCompleted {
		t.Fatalf("report.Mission = %+v", report.Mission)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "report", started.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report) code = %d, stderr=%q", code, stderr.String())
	}
	if text := stdout.String(); !strings.Contains(text, "# Mission Execution Report") || !strings.Contains(text, "## Summary") {
		t.Fatalf("mission report text = %q", text)
	}
}

func TestRunMissionReportOnTheFlyUsesWorkspaceLocalHistories(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report local history"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := WorkspaceInfo{
		WorkspaceID:   "ws_report_local_history",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Date(2026, 4, 2, 12, 5, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_local_history",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_local_history",
		CurrentPhase:           0,
		Status:                 MissionRunCompleted,
		CreatedAt:              nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusCompleted, RunID: "run_plan"},
		},
	}
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionRunLocalFirst(): %v", err)
	}
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.PersistMissionSnapshotLocalFirst(store, missionRun, snapshot, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionSnapshotLocalFirst(): %v", err)
	}
	if err := missionpkg.AppendCheckpointLocalFirst(store, missionRun, CheckpointRecord{Seq: 1, PhaseName: "plan", Reason: "turn_interval:1", UserResponse: "continue"}, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("AppendCheckpointLocalFirst(): %v", err)
	}
	if err := missionpkg.AppendDriftLocalFirst(store, missionRun, DriftRecord{Seq: 1, PhaseName: "plan", Result: &schema.DriftResult{DriftScore: 2, Classification: "minor"}}, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("AppendDriftLocalFirst(): %v", err)
	}
	if err := missionpkg.AppendSavepointLocalFirst(store, missionRun, SavepointRecord{Seq: 1, PhaseName: "plan", AttemptID: "sp_001"}, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("AppendSavepointLocalFirst(): %v", err)
	}
	if err := os.Remove(rundir.CheckpointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root checkpoints): %v", err)
	}
	if err := os.Remove(rundir.DriftJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root drift): %v", err)
	}
	if err := os.Remove(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))); err != nil {
		t.Fatalf("Remove(state-root savepoints): %v", err)
	}

	if code := app.Run(ctx, []string{"mission", "report", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --json) code = %d, stderr=%q", code, stderr.String())
	}

	var report missionExecutionReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(report): %v", err)
	}
	if len(report.Checkpoints) != 1 || report.Checkpoints[0].Reason != "turn_interval:1" {
		t.Fatalf("report.Checkpoints = %+v", report.Checkpoints)
	}
	if len(report.Drift) != 1 || report.Drift[0].Result == nil || report.Drift[0].Result.DriftScore != 2 {
		t.Fatalf("report.Drift = %+v", report.Drift)
	}
	if len(report.Savepoints) != 1 || report.Savepoints[0].AttemptID != "sp_001" {
		t.Fatalf("report.Savepoints = %+v", report.Savepoints)
	}
}

func TestMaterializeMissionReportBestEffortPersistsMirrorWarnings(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Mission report warning persistence"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := WorkspaceInfo{
		WorkspaceID:   "ws_report_warning",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Date(2026, 4, 2, 12, 10, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_warning",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_warning",
		Status:                 MissionRunCompleted,
		CreatedAt:              nowRFC3339(now.Add(-1 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusCompleted, RunID: "run_plan"},
		},
	}
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionRunLocalFirst(): %v", err)
	}
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.PersistMissionSnapshotLocalFirst(store, missionRun, snapshot, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionSnapshotLocalFirst(): %v", err)
	}

	stateRootReportPath := filepath.Join(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID), "report")
	if err := os.MkdirAll(filepath.Dir(stateRootReportPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(state-root mission-run parent): %v", err)
	}
	if err := os.WriteFile(stateRootReportPath, []byte("block\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(state-root report blocker): %v", err)
	}

	if err := materializeMissionReportBestEffort(ctx, store, missionRun, false); err != nil {
		t.Fatalf("materializeMissionReportBestEffort(): %v", err)
	}
	if !containsWarning(missionRun.Warnings, "failed to prepare state-root mirror") {
		t.Fatalf("missionRun.Warnings = %+v", missionRun.Warnings)
	}
	loaded, err := missionpkg.ReadMissionRunSnapshot(missionpkg.WorkspaceMissionRunStatePath(workspaceRoot, missionRun.MissionRunID))
	if err != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", err)
	}
	if loaded == nil || !containsWarning(loaded.Warnings, "failed to prepare state-root mirror") {
		t.Fatalf("runtime warnings = %+v", loaded)
	}
	reportDir := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "report")
	if _, err := os.Stat(filepath.Join(reportDir, missionReportMarkdownFilename)); err != nil {
		t.Fatalf("Stat(workspace report markdown): %v", err)
	}
	reportData, err := os.ReadFile(filepath.Join(reportDir, missionReportJSONFilename))
	if err != nil {
		t.Fatalf("ReadFile(workspace report json): %v", err)
	}
	var report missionExecutionReport
	if err := json.Unmarshal(reportData, &report); err != nil {
		t.Fatalf("json.Unmarshal(workspace report): %v", err)
	}
	if !containsWarning(report.Warnings, "failed to prepare state-root mirror") {
		t.Fatalf("report.Warnings = %+v", report.Warnings)
	}
	if strings.TrimSpace(report.Mission.UpdatedAt) != strings.TrimSpace(missionRun.UpdatedAt) {
		t.Fatalf("report updated_at = %q, mission updated_at = %q", report.Mission.UpdatedAt, missionRun.UpdatedAt)
	}
}

func TestRunMissionReportWriteReturnsAndMirrorsRefreshedWarningReport(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report refreshed output"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := WorkspaceInfo{
		WorkspaceID:   "ws_report_refresh",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}

	now := time.Date(2026, 4, 2, 12, 20, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_refresh",
		WorkspaceID:            workspace.WorkspaceID,
		WorkspaceRoot:          workspace.WorkspaceRoot,
		ExecutionWorkspaceRoot: workspace.WorkspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_refresh",
		Status:                 MissionRunCompleted,
		CreatedAt:              nowRFC3339(now.Add(-1 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusCompleted, RunID: "run_plan"},
		},
	}
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionRunLocalFirst(): %v", err)
	}
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.PersistMissionSnapshotLocalFirst(store, missionRun, snapshot, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionSnapshotLocalFirst(): %v", err)
	}

	stateRootReportDir := filepath.Join(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID), "report")
	if err := os.MkdirAll(filepath.Join(stateRootReportDir, missionReportMarkdownFilename), 0o700); err != nil {
		t.Fatalf("MkdirAll(state-root markdown blocker): %v", err)
	}

	if code := app.Run(ctx, []string{"mission", "report", "--write", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --write --json) code = %d, stderr=%q", code, stderr.String())
	}

	var stdoutReport missionExecutionReport
	if err := json.Unmarshal(stdout.Bytes(), &stdoutReport); err != nil {
		t.Fatalf("json.Unmarshal(stdout report): %v", err)
	}
	if !containsWarning(stdoutReport.Warnings, "failed to mirror markdown to state root") {
		t.Fatalf("stdout report warnings = %+v", stdoutReport.Warnings)
	}

	stateRootJSONPath := filepath.Join(stateRootReportDir, missionReportJSONFilename)
	stateRootJSON, err := os.ReadFile(stateRootJSONPath)
	if err != nil {
		t.Fatalf("ReadFile(state-root report json): %v", err)
	}
	var mirroredReport missionExecutionReport
	if err := json.Unmarshal(stateRootJSON, &mirroredReport); err != nil {
		t.Fatalf("json.Unmarshal(mirrored report): %v", err)
	}
	if !containsWarning(mirroredReport.Warnings, "failed to mirror markdown to state root") {
		t.Fatalf("mirrored report warnings = %+v", mirroredReport.Warnings)
	}
	if strings.TrimSpace(mirroredReport.Mission.UpdatedAt) != strings.TrimSpace(stdoutReport.Mission.UpdatedAt) {
		t.Fatalf("mirrored updated_at = %q, stdout updated_at = %q", mirroredReport.Mission.UpdatedAt, stdoutReport.Mission.UpdatedAt)
	}
}

func TestRunMissionReportDebugViewWriteSemantics(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report debug semantics"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 1, 0, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_debug",
		WorkspaceID:            "ws_report_debug",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_debug",
		Status:                 MissionRunPausedQuota,
		CreatedAt:              nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		QuotaStatus:            schema.QuotaStatusThresholdReached,
		QuotaReason:            "session quota nearly exhausted",
		QuotaAction:            "pause",
		QuotaProvider:          schema.ProviderCodex,
		QuotaSnapshots: []QuotaSnapshot{
			{Window: schema.QuotaWindowSession, RemainingPercent: 10, Reliable: true, ResetsAt: nowRFC3339(now.Add(time.Hour))},
		},
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:               schema.EvaluatorHealthDegraded,
			ConsecutiveFallbacks: 2,
			LastFallbackReason:   "external evaluator unavailable",
		},
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusRunning, RunID: "run_plan"},
		},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	reportDir := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", missionRun.MissionRunID, "report")
	debugPath := filepath.Join(reportDir, missionReportDebugMarkdownFilename)

	if code := app.Run(ctx, []string{"mission", "report", "--debug", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --debug) code = %d, stderr=%q", code, stderr.String())
	}
	if text := stdout.String(); !strings.Contains(text, "## Debug") || !strings.Contains(text, "Evaluator health: degraded") {
		t.Fatalf("mission report --debug output = %q", text)
	}
	if _, err := os.Stat(debugPath); !os.IsNotExist(err) {
		t.Fatalf("Stat(debug report after --debug): err=%v, want not exist", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(ctx, []string{"mission", "report", "--write", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --write) code = %d, stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(debugPath); !os.IsNotExist(err) {
		t.Fatalf("Stat(debug report after --write): err=%v, want not exist", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(ctx, []string{"mission", "report", "--debug", "--write", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --debug --write) code = %d, stderr=%q", code, stderr.String())
	}
	debugMarkdown, err := os.ReadFile(debugPath)
	if err != nil {
		t.Fatalf("ReadFile(debug report): %v", err)
	}
	if !strings.Contains(string(debugMarkdown), "## Debug") || !strings.Contains(string(debugMarkdown), "Evaluator health: degraded") {
		t.Fatalf("debug report markdown = %q", string(debugMarkdown))
	}
}

func TestRunMissionReportInProgressSnapshotShowsNextAction(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report in-progress"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 1, 5, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_in_progress",
		WorkspaceID:            "ws_report_in_progress",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_in_progress",
		Status:                 MissionRunPausedSavepoint,
		CreatedAt:              nowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		PendingSavepoint: &PendingSavepointRecord{
			Seq:       1,
			PhaseName: "plan",
			Reason:    "review the savepoint before continuing",
			AttemptID: "sp_pending",
		},
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusRunning, RunID: "run_plan"},
		},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	if code := app.Run(ctx, []string{"mission", "report", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "This is an in-progress snapshot generated before the mission reached a terminal state.") {
		t.Fatalf("mission report output = %q", text)
	}
	if !strings.Contains(text, "## Next Action") || !strings.Contains(text, "orxtr mission continue") {
		t.Fatalf("mission report next action = %q", text)
	}
	if !strings.Contains(text, "## Human Interventions") || !strings.Contains(text, "Pending savepoint in plan") {
		t.Fatalf("mission report interventions = %q", text)
	}
}

func TestRunMissionReportIgnoresStaleMaterializedReport(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report cache invalidation"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 1, 10, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_stale",
		WorkspaceID:            "ws_report_stale",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_stale",
		Status:                 MissionRunCompleted,
		CreatedAt:              nowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusCompleted, RunID: "run_plan"},
		},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	paths := missionReportPathsForRun(store, missionRun)
	stale := missionExecutionReport{
		GeneratedAt: nowRFC3339(now.Add(-2 * time.Minute)),
		Mission: missionExecutionReportMission{
			MissionRunID: missionRun.MissionRunID,
			Status:       missionRun.Status,
			UpdatedAt:    nowRFC3339(now.Add(-time.Minute)),
		},
		Summary: missionExecutionReportSummary{PhaseCount: 1},
	}
	staleJSON, err := marshalMissionExecutionReport(stale)
	if err != nil {
		t.Fatalf("marshalMissionExecutionReport(stale): %v", err)
	}
	if err := writeWorkspaceMissionReportArtifacts(paths, staleJSON, "STALE CACHE\n", "", false); err != nil {
		t.Fatalf("writeWorkspaceMissionReportArtifacts(stale): %v", err)
	}

	if code := app.Run(ctx, []string{"mission", "report", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if strings.Contains(text, "STALE CACHE") {
		t.Fatalf("mission report used stale materialized markdown: %q", text)
	}
	if !strings.Contains(text, "# Mission Execution Report") || !strings.Contains(text, "Mission report cache invalidation") {
		t.Fatalf("mission report fallback output = %q", text)
	}
}

func TestRunMissionReportDebugFallsBackWhenDebugMarkdownMissing(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report debug fallback"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 1, 15, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_debug_fallback",
		WorkspaceID:            "ws_report_debug_fallback",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_debug_fallback",
		Status:                 MissionRunPausedQuota,
		CreatedAt:              nowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		QuotaStatus:            schema.QuotaStatusThresholdReached,
		QuotaReason:            "debug fallback",
		EvaluatorHealth: &schema.EvaluatorHealthStatus{
			Status:             schema.EvaluatorHealthDegraded,
			LastFallbackReason: "fallback path",
		},
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusRunning, RunID: "run_plan"},
		},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	report, md, _, err := app.buildMissionReportArtifacts(ctx, store, missionRun, false, missionReportOptions{})
	if err != nil {
		t.Fatalf("buildMissionReportArtifacts(): %v", err)
	}
	paths := missionReportPathsForRun(store, missionRun)
	data, err := marshalMissionExecutionReport(report)
	if err != nil {
		t.Fatalf("marshalMissionExecutionReport(): %v", err)
	}
	if err := writeWorkspaceMissionReportArtifacts(paths, data, md, "", false); err != nil {
		t.Fatalf("writeWorkspaceMissionReportArtifacts(): %v", err)
	}

	if code := app.Run(ctx, []string{"mission", "report", "--debug", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --debug) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "## Debug") || !strings.Contains(text, "fallback path") {
		t.Fatalf("mission report --debug fallback output = %q", text)
	}
}

func TestRunMissionReportJSONOmitsUnavailableOptionalFields(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report omit empty fields"

[[phases]]
name = "plan"
prompt = "Write a plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 1, 20, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_omitempty",
		WorkspaceID:            "ws_report_omitempty",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_omitempty",
		Status:                 MissionRunCompleted,
		CreatedAt:              nowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusCompleted, RunID: "run_plan"},
		},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	if code := app.Run(ctx, []string{"mission", "report", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --json) code = %d, stderr=%q", code, stderr.String())
	}
	jsonText := stdout.String()
	for _, forbidden := range []string{
		`"started_at"`,
		`"ended_at"`,
		`"duration_ms"`,
		`"turn_count"`,
		`"exit_code"`,
		`"error_code"`,
		`"debug"`,
		`"pending_savepoint"`,
	} {
		if strings.Contains(jsonText, forbidden) {
			t.Fatalf("mission report json unexpectedly contains %s: %s", forbidden, jsonText)
		}
	}
}

func TestRunMissionReportRendersConditionalSections(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Mission report conditional sections"

[[phases]]
name = "implement"
prompt = "Implement the change"
provider = "codex"
mode = "mutate"
outputs = ["impl.md"]
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 1, 25, 0, 0, time.UTC)
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_sections",
		WorkspaceID:            "ws_report_sections",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_sections",
		Status:                 MissionRunFailed,
		CreatedAt:              nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		CandidateBranch:        "feature/report",
		TargetBranch:           "main",
		PromotionStatus:        schema.PromotionBlocked,
		PromotionBlockedReason: "source workspace must be clean before promotion finalization",
		VerificationSummary:    "verification failed",
		VerificationResults:    []VerificationGateResult{{Name: "integration", Command: "go test ./...", Passed: false, ExitCode: 1, Output: "FAIL: TestEndpoint"}},
		AutoRerouteCounters:    []schema.AutoRerouteCounter{{SourcePhase: "implement", SourcePhaseIndex: 0, TargetPhase: "implement", TargetPhaseIndex: 0, BlockedCode: "quality_gate_fail", Count: 1}},
		PendingSavepoint:       &PendingSavepointRecord{Seq: 2, PhaseName: "implement", Reason: "wait for operator sign-off", AttemptID: "sp_wait"},
		Phases: []PhaseStatus{
			{
				Name:                "implement",
				Status:              PhaseStatusFailed,
				RunID:               "run_implement",
				ErrorCode:           "quality_gate_fail",
				ErrorMessage:        "implementation.md is missing the remediation section",
				VerificationSummary: "failed",
				VerificationStatus:  "failed",
				RoutingOutcome: &PhaseRoutingOutcome{
					Action:           schema.PhaseOnInsufficientRework,
					TargetPhase:      "implement",
					BlockedCode:      "quality_gate_fail",
					AutoRerouteCount: 1,
					AutoRerouteLimit: 2,
				},
			},
		},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	if code := app.Run(ctx, []string{"mission", "report", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	for _, required := range []string{
		"## Notable Events",
		"## Verification Results",
		"## Human Interventions",
		"## Promotion / Branch Result",
		"## Error / Recovery Appendix",
		"Pending savepoint in implement",
		"quality_gate_fail",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("mission report missing %q:\n%s", required, text)
		}
	}
}

func containsWarning(warnings []string, want string) bool {
	want = strings.TrimSpace(want)
	for _, warning := range warnings {
		if strings.Contains(strings.TrimSpace(warning), want) {
			return true
		}
	}
	return false
}

func TestRunMissionReportUsesBlockedSummaryFallbackWhenErrorMessageIsEmpty(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Report blocked summary fallback"

[[phases]]
name = "implement"
prompt = "Implement"
provider = "claude"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 2, 0, 0, 0, time.UTC)
	if err := store.EnsureWorkspace(ctx, WorkspaceInfo{
		WorkspaceID:   "ws_report_blocked_summary",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run := &RunRecord{
		RunID:         "run_report_blocked_summary",
		WorkspaceID:   "ws_report_blocked_summary",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderClaude,
		Mode:          ModeMutate,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskBlocked,
		CreatedAt:     nowRFC3339(now.Add(-time.Minute)),
		UpdatedAt:     nowRFC3339(now),
		EndedAt:       nowRFC3339(now),
		PromptHash:    "report-blocked-summary",
		MissionPath:   missionPath,
		MissionRunID:  "mr_report_blocked_summary",
		PhaseIndex:    0,
		PhaseName:     "implement",
		Result: &ProviderResult{
			TaskState:  TaskBlocked,
			SummaryMD:  "file modification tools (Edit, Write, Bash) denied by permission policy",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, run); err != nil {
		t.Fatalf("UpsertRun(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_blocked_summary",
		WorkspaceID:            "ws_report_blocked_summary",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_blocked_summary",
		Status:                 MissionRunFailed,
		CurrentPhase:           0,
		CreatedAt:              nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusFailed,
			RunID:  run.RunID,
		}},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	if code := app.Run(ctx, []string{"mission", "report", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report blocked summary) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	for _, needle := range []string{
		"## Error / Recovery Appendix",
		"implement: blocked - file modification tools (Edit, Write, Bash) denied by permission policy",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("mission report blocked summary missing %q:\n%s", needle, text)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(ctx, []string{"mission", "report", "--json", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report --json blocked summary) code = %d, stderr=%q", code, stderr.String())
	}
	var payload struct {
		Phases []struct {
			TaskState string `json:"task_state"`
			Summary   string `json:"summary"`
		} `json:"phases"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(report blocked summary): %v", err)
	}
	if len(payload.Phases) != 1 || payload.Phases[0].TaskState != TaskBlocked || !strings.Contains(payload.Phases[0].Summary, "file modification tools") {
		t.Fatalf("payload.Phases = %#v", payload.Phases)
	}
}

func TestRunMissionReportAppendixSkipsSuccessfulPhaseSummaries(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Report appendix focuses on failures"

[[phases]]
name = "plan"
prompt = "Plan"
provider = "codex"
mode = "inspect"

[[phases]]
name = "implement"
prompt = "Implement"
provider = "claude"
mode = "mutate"
`)

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 3, 2, 10, 0, 0, time.UTC)
	if err := store.EnsureWorkspace(ctx, WorkspaceInfo{
		WorkspaceID:   "ws_report_appendix_filter",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	doneRun := &RunRecord{
		RunID:         "run_report_appendix_done",
		WorkspaceID:   "ws_report_appendix_filter",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(now.Add(-90 * time.Second)),
		EndedAt:       nowRFC3339(now.Add(-90 * time.Second)),
		PromptHash:    "report-appendix-done",
		MissionPath:   missionPath,
		MissionRunID:  "mr_report_appendix_filter",
		PhaseIndex:    0,
		PhaseName:     "plan",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "plan completed normally",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, doneRun); err != nil {
		t.Fatalf("UpsertRun(done): %v", err)
	}
	blockedRun := &RunRecord{
		RunID:         "run_report_appendix_blocked",
		WorkspaceID:   "ws_report_appendix_filter",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderClaude,
		Mode:          ModeMutate,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskBlocked,
		CreatedAt:     nowRFC3339(now.Add(-80 * time.Second)),
		UpdatedAt:     nowRFC3339(now),
		EndedAt:       nowRFC3339(now),
		PromptHash:    "report-appendix-blocked",
		MissionPath:   missionPath,
		MissionRunID:  "mr_report_appendix_filter",
		PhaseIndex:    1,
		PhaseName:     "implement",
		Result: &ProviderResult{
			TaskState:  TaskBlocked,
			SummaryMD:  "file modification tools denied",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.UpsertRun(ctx, blockedRun); err != nil {
		t.Fatalf("UpsertRun(blocked): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:           "mr_report_appendix_filter",
		WorkspaceID:            "ws_report_appendix_filter",
		WorkspaceRoot:          workspaceRoot,
		ExecutionWorkspaceRoot: workspaceRoot,
		MissionPath:            missionPath,
		MissionHash:            "hash_report_appendix_filter",
		Status:                 MissionRunFailed,
		CurrentPhase:           1,
		CreatedAt:              nowRFC3339(now.Add(-3 * time.Minute)),
		UpdatedAt:              nowRFC3339(now),
		CompletedAt:            nowRFC3339(now),
		Phases: []PhaseStatus{
			{Name: "plan", Status: PhaseStatusCompleted, RunID: doneRun.RunID},
			{Name: "implement", Status: PhaseStatusFailed, RunID: blockedRun.RunID},
		},
	}
	persistMissionReportTestState(t, ctx, store, workspaceRoot, missionPath, missionRun)

	if code := app.Run(ctx, []string{"mission", "report", missionRun.MissionRunID}); code != 0 {
		t.Fatalf("Run(mission report appendix filter) code = %d, stderr=%q", code, stderr.String())
	}
	text := stdout.String()
	if strings.Contains(text, "plan completed normally") {
		t.Fatalf("mission report appendix unexpectedly included successful summary:\n%s", text)
	}
	if !strings.Contains(text, "implement: blocked - file modification tools denied") {
		t.Fatalf("mission report appendix missing blocked reason:\n%s", text)
	}
}

func persistMissionReportTestState(t *testing.T, ctx context.Context, store *Store, workspaceRoot string, missionPath string, missionRun *MissionRun) {
	t.Helper()
	workspace := WorkspaceInfo{
		WorkspaceID:   missionRun.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		IsGitRepo:     true,
	}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	if err := missionpkg.PersistMissionRunLocalFirst(ctx, store, missionRun, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionRunLocalFirst(): %v", err)
	}
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.PersistMissionSnapshotLocalFirst(store, missionRun, snapshot, nil, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("PersistMissionSnapshotLocalFirst(): %v", err)
	}
}
