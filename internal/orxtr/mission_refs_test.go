package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateMissionLabelRules(t *testing.T) {
	t.Parallel()

	valid := []string{"Calendar.Edit_1", "a", "A-1.b_c", strings.Repeat("a", 63)}
	for _, label := range valid {
		if err := validateMissionLabel(label); err != nil {
			t.Fatalf("validateMissionLabel(%q) error = %v", label, err)
		}
	}

	invalid := []string{"", "bad label", "mr_abc", "MR_test", strings.Repeat("a", 64)}
	for _, label := range invalid {
		if err := validateMissionLabel(label); err == nil {
			t.Fatalf("validateMissionLabel(%q) error = nil, want failure", label)
		}
	}
}

func TestNextAutoMissionLabelStripsMissionSuffix(t *testing.T) {
	t.Parallel()

	label := nextAutoMissionLabel(nil, "/tmp/edit-events.mission.toml")
	if label != "edit-events#1" {
		t.Fatalf("nextAutoMissionLabel() = %q, want %q", label, "edit-events#1")
	}
}

func TestResolveMissionRunRefSupportsLabelsAndPrefixes(t *testing.T) {
	workspaceRoot, missionPath, _, _, _ := setupMissionCommandTestWorkspace(t, `
goal = "Lookup mission"
tasks = ["implement"]
done_criteria = ["done"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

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

	now := nowRFC3339(time.Now())
	for _, run := range []*MissionRun{
		{
			MissionRunID:  "mr_alpha123",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspaceRoot,
			MissionPath:   missionPath,
			Label:         "Edit.Events_1",
			Status:        MissionRunPausedFailure,
			CreatedAt:     now,
			UpdatedAt:     now,
		},
		{
			MissionRunID:  "mr_beta456",
			WorkspaceID:   workspace.WorkspaceID,
			WorkspaceRoot: workspaceRoot,
			MissionPath:   missionPath,
			Label:         "Edit.Events_2",
			Status:        MissionRunRunning,
			CreatedAt:     now,
			UpdatedAt:     now,
		},
	} {
		if err := store.UpsertMissionRun(context.Background(), run); err != nil {
			t.Fatalf("UpsertMissionRun(%s): %v", run.MissionRunID, err)
		}
	}

	resolved, err := resolveMissionRunRef(context.Background(), store, "edit.events_1")
	if err != nil {
		t.Fatalf("resolveMissionRunRef(exact label): %v", err)
	}
	if resolved.MissionRunID != "mr_alpha123" {
		t.Fatalf("resolved exact label = %q, want mr_alpha123", resolved.MissionRunID)
	}

	resolved, err = resolveMissionRunRef(context.Background(), store, "mr_beta")
	if err != nil {
		t.Fatalf("resolveMissionRunRef(id prefix): %v", err)
	}
	if resolved.MissionRunID != "mr_beta456" {
		t.Fatalf("resolved id prefix = %q, want mr_beta456", resolved.MissionRunID)
	}

	_, err = resolveMissionRunRef(context.Background(), store, "edit.events_")
	if err == nil {
		t.Fatalf("resolveMissionRunRef(ambiguous prefix) error = nil, want failure")
	}
	if ErrorCode(err) != CodeConfigInvalid {
		t.Fatalf("resolveMissionRunRef(ambiguous prefix) code = %q, want %q", ErrorCode(err), CodeConfigInvalid)
	}
	if !strings.Contains(err.Error(), "exact label or run ID") {
		t.Fatalf("resolveMissionRunRef(ambiguous prefix) error = %q", err.Error())
	}
}

func TestRunMissionStartAssignsAndPreservesLabels(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Label mission"
tasks = ["implement"]
done_criteria = ["done"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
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
			SummaryMD:  "done",
			NextAction: "none",
		}
		if err := store.UpsertRun(ctx, &final); err != nil {
			t.Fatalf("UpsertRun(): %v", err)
		}
		return &final, nil
	}

	assertStart := func(args []string, wantLabel string, wantCode int) {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if code := app.Run(context.Background(), args); code != wantCode {
			t.Fatalf("Run(%v) code = %d, stderr=%q", args, code, stderr.String())
		}
		if wantCode != 0 {
			return
		}
		var started MissionRun
		if err := json.Unmarshal(stdout.Bytes(), &started); err != nil {
			t.Fatalf("json.Unmarshal(start): %v", err)
		}
		if started.Label != wantLabel {
			t.Fatalf("started.Label = %q, want %q", started.Label, wantLabel)
		}
	}

	assertStart([]string{"mission", "start", "--json", missionPath}, "mission#1", 0)
	assertStart([]string{"mission", "start", "--json", missionPath}, "mission#2", 0)
	assertStart([]string{"mission", "start", "--json", "--label", "Calendar.Edit_1", missionPath}, "Calendar.Edit_1", 0)

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "start", "--json", "--label", "calendar.edit_1", missionPath}); code == 0 {
		t.Fatalf("Run(start duplicate label) code = 0, want error")
	}
	if !strings.Contains(stderr.String(), "already in use") {
		t.Fatalf("duplicate label stderr = %q", stderr.String())
	}
}

func TestRunMissionStopResolvesLabel(t *testing.T) {
	workspaceRoot, missionPath, app, stdout, stderr := setupMissionCommandTestWorkspace(t, `
goal = "Stop mission"
tasks = ["implement"]
done_criteria = ["done"]

[[phases]]
name = "implement"
prompt = "Implement"
provider = "codex"
mode = "inspect"
`)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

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

	now := nowRFC3339(time.Now())
	missionRun := &MissionRun{
		MissionRunID:  "mr_stop_label",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspaceRoot,
		MissionPath:   missionPath,
		Label:         "Stop.Me_1",
		CurrentPhase:  0,
		Status:        MissionRunCompleted,
		CreatedAt:     now,
		UpdatedAt:     now,
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusCompleted,
		}},
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"mission", "stop", "stop.me_1"}); code != 0 {
		t.Fatalf("Run(mission stop label) code = %d, stderr=%q", code, stderr.String())
	}

	stopped, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if stopped.Status != MissionRunCompleted {
		t.Fatalf("stopped.Status = %q, want %q", stopped.Status, MissionRunCompleted)
	}
	if !strings.Contains(stdout.String(), "Label: Stop.Me_1") {
		t.Fatalf("mission stop output = %q", stdout.String())
	}
	if !strings.Contains(strings.ToLower(stdout.String()), "status: completed") {
		t.Fatalf("mission stop output = %q", stdout.String())
	}
}

func TestBareMissionStatusStaysScopedToCurrentWorkspace(t *testing.T) {
	root := isolatedTempDir(t)
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("ORXTR_STATE_ROOT", filepath.Join(root, "state"))

	workspaceA := filepath.Join(root, "workspace-a")
	workspaceB := filepath.Join(root, "workspace-b")
	for _, dir := range []string{
		filepath.Join(workspaceA, ".orxtr"),
		filepath.Join(workspaceB, ".orxtr"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
			t.Fatalf("WriteFile(%s/config.toml): %v", dir, err)
		}
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	resolvedA, err := ResolveWorkspace(workspaceA, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(workspaceA): %v", err)
	}
	if err := store.EnsureWorkspace(context.Background(), resolvedA); err != nil {
		t.Fatalf("EnsureWorkspace(workspaceA): %v", err)
	}

	now := nowRFC3339(time.Now())
	if err := store.UpsertMissionRun(context.Background(), &MissionRun{
		MissionRunID:  "mr_scope_a",
		WorkspaceID:   resolvedA.WorkspaceID,
		WorkspaceRoot: workspaceA,
		MissionPath:   filepath.Join(workspaceA, "mission.toml"),
		Label:         "scope-a#1",
		Status:        MissionRunPausedFailure,
		CreatedAt:     now,
		UpdatedAt:     now,
		Phases: []PhaseStatus{{
			Name:   "implement",
			Status: PhaseStatusFailed,
		}},
	}); err != nil {
		t.Fatalf("UpsertMissionRun(workspaceA): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(workspaceB); err != nil {
		t.Fatalf("Chdir(workspaceB): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	if code := app.Run(context.Background(), []string{"mission", "status"}); code == 0 {
		t.Fatalf("Run(mission status) code = 0, want error; stdout=%q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "no mission runs found") {
		t.Fatalf("stderr = %q, want scoped no mission runs message", stderr.String())
	}
	if strings.Contains(stdout.String(), "scope-a#1") {
		t.Fatalf("stdout leaked mission from another workspace: %q", stdout.String())
	}
}
