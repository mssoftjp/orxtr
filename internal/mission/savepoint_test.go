package mission

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/ids"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestPreflightMissionSavepointsRequiresWorktreeIsolation(t *testing.T) {
	repo := initSavepointRepo(t, true)
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(repo),
		WorkspaceRoot: repo,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal:   "savepoint",
		Phases: []schema.Phase{{Name: "plan", Prompt: "a", Savepoint: true}},
	}
	if _, err := PreflightMissionSavepoints(context.Background(), m, workspace, schema.IsolationInPlace, "main"); err == nil || !strings.Contains(err.Error(), "--isolation worktree") {
		t.Fatalf("PreflightMissionSavepoints() err = %v", err)
	}
}

func TestPreflightMissionSavepointsRequiresGitIdentity(t *testing.T) {
	repo := initSavepointRepo(t, true)
	runGitSavepoint(t, repo, "config", "--unset", "user.email")
	runGitSavepoint(t, repo, "config", "--unset", "user.name")
	workspace := schema.WorkspaceInfo{
		WorkspaceID:   ids.WorkspaceID(repo),
		WorkspaceRoot: repo,
		IsGitRepo:     true,
	}
	m := &schema.Mission{
		Goal:   "savepoint",
		Phases: []schema.Phase{{Name: "plan", Prompt: "a", Savepoint: true}},
	}
	if _, err := PreflightMissionSavepoints(context.Background(), m, workspace, schema.IsolationWorktree, currentBranchSavepoint(t, repo)); err == nil || !strings.Contains(err.Error(), "git user.name") {
		t.Fatalf("PreflightMissionSavepoints() err = %v", err)
	}
}

func TestSavepointPathsByRelevanceUsesPromotionPolicy(t *testing.T) {
	workspaceRoot := t.TempDir()
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	entries := []savepointStatusEntry{
		{Paths: []string{"main.go"}},
		{Paths: []string{"mission.toml"}},
		{Paths: []string{".orxtr/runtime/missions/mr_1/artifacts/note.md"}},
		{Paths: []string{".orxtr/local.toml"}},
	}
	included, excluded := savepointPathsByRelevance(workspaceRoot, missionPath, entries)
	if got := strings.Join(included, ","); got != "main.go" {
		t.Fatalf("included = %q", got)
	}
	if got := strings.Join(excluded, ","); got != ".orxtr/local.toml,.orxtr/runtime/missions/mr_1/artifacts/note.md,mission.toml" {
		t.Fatalf("excluded = %q", got)
	}
}

func TestSavepointPathsByRelevanceClassifiesRenameSidesIndependently(t *testing.T) {
	workspaceRoot := t.TempDir()
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	entries := []savepointStatusEntry{
		{Paths: []string{"mission.toml", "internal/main.go"}},
		{Paths: []string{"pkg/keep.go", ".orxtr/runtime/missions/mr_1/artifacts/note.md"}},
	}
	included, excluded := savepointPathsByRelevance(workspaceRoot, missionPath, entries)
	if got := strings.Join(included, ","); got != "internal/main.go,pkg/keep.go" {
		t.Fatalf("included = %q", got)
	}
	if got := strings.Join(excluded, ","); got != ".orxtr/runtime/missions/mr_1/artifacts/note.md,mission.toml" {
		t.Fatalf("excluded = %q", got)
	}
}

func TestSavepointPathsByRelevanceExcludesOrxRootWhenOnlyRuntimeFilesExist(t *testing.T) {
	workspaceRoot := t.TempDir()
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", "mr_1", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", "mr_1", "artifacts", "note.md"), []byte("note\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtime): %v", err)
	}
	entries := []savepointStatusEntry{
		{Paths: []string{".orxtr"}},
		{Paths: []string{"main.go"}},
	}
	included, excluded := savepointPathsByRelevance(workspaceRoot, missionPath, entries)
	if got := strings.Join(included, ","); got != "main.go" {
		t.Fatalf("included = %q", got)
	}
	if got := strings.Join(excluded, ","); got != ".orxtr" {
		t.Fatalf("excluded = %q", got)
	}
}

func TestExecuteSavepointGitCommitsIncludedPathsOnly(t *testing.T) {
	repo := initSavepointRepo(t, true)
	missionPath := filepath.Join(repo, "mission.toml")
	if err := os.WriteFile(missionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	runGitSavepoint(t, repo, "add", "mission.toml")
	runGitSavepoint(t, repo, "commit", "-q", "-m", "add mission")

	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	if err := os.WriteFile(missionPath, []byte("goal = \"changed\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission changed): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".orxtr", "runtime", "missions", "mr_1", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".orxtr", "runtime", "missions", "mr_1", "artifacts", "note.md"), []byte("note\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtime): %v", err)
	}
	runGitSavepoint(t, repo, "add", "mission.toml", ".orxtr/runtime/missions/mr_1/artifacts/note.md")

	result, err := executeSavepointGit(context.Background(), repo, missionPath, currentBranchSavepoint(t, repo), &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"}, "savepoint commit")
	if err != nil {
		t.Fatalf("executeSavepointGit(): %v", err)
	}
	if !result.CreatedCommit {
		t.Fatal("CreatedCommit = false, want true")
	}
	if got := strings.Join(result.IncludedPaths, ","); got != "main.go" {
		t.Fatalf("IncludedPaths = %q", got)
	}
	if got := strings.Join(result.ExcludedPaths, ","); !strings.Contains(got, "mission.toml") || !strings.Contains(got, ".orxtr/runtime/missions/mr_1/artifacts/note.md") {
		t.Fatalf("ExcludedPaths = %q", got)
	}
	names := gitOutputSavepoint(t, repo, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD")
	if strings.TrimSpace(names) != "main.go" {
		t.Fatalf("commit names = %q", names)
	}
}

func TestExecuteSavepointGitSkipsExcludedRenameSides(t *testing.T) {
	repo := initSavepointRepo(t, true)
	missionPath := filepath.Join(repo, "mission.toml")
	if err := os.WriteFile(missionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	runGitSavepoint(t, repo, "add", "mission.toml")
	runGitSavepoint(t, repo, "commit", "-q", "-m", "add mission")

	if err := os.MkdirAll(filepath.Join(repo, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".orxtr", "local.toml"), []byte("setting = true\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(.orxtr/local.toml): %v", err)
	}
	runGitSavepoint(t, repo, "add", ".orxtr/local.toml")
	runGitSavepoint(t, repo, "commit", "-q", "-m", "add local config")
	if err := os.Rename(filepath.Join(repo, ".orxtr", "local.toml"), filepath.Join(repo, "kept.toml")); err != nil {
		t.Fatalf("Rename(local config): %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "rename.go"), []byte("package main\nconst Y = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(rename.go): %v", err)
	}
	runGitSavepoint(t, repo, "add", "rename.go")
	runGitSavepoint(t, repo, "commit", "-q", "-m", "add rename source")
	if err := os.MkdirAll(filepath.Join(repo, ".orxtr", "runtime", "missions", "mr_1", "artifacts"), 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".orxtr", "runtime", "missions", "mr_1", "artifacts", "note.md"), []byte("note\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtime): %v", err)
	}
	runGitSavepoint(t, repo, "add", ".orxtr/runtime/missions/mr_1/artifacts/note.md")
	if err := os.Rename(filepath.Join(repo, "rename.go"), filepath.Join(repo, ".orxtr", "runtime", "missions", "mr_1", "artifacts", "renamed.go")); err != nil {
		t.Fatalf("Rename(runtime): %v", err)
	}

	result, err := executeSavepointGit(context.Background(), repo, missionPath, currentBranchSavepoint(t, repo), &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"}, "rename savepoint")
	if err != nil {
		t.Fatalf("executeSavepointGit(): %v", err)
	}
	if !result.CreatedCommit {
		t.Fatal("CreatedCommit = false, want true")
	}
	if got := strings.Join(result.IncludedPaths, ","); got != "kept.toml,rename.go" {
		t.Fatalf("IncludedPaths = %q", got)
	}
	if got := strings.Join(result.ExcludedPaths, ","); got != ".orxtr/local.toml,.orxtr/runtime/missions/mr_1/artifacts/note.md,.orxtr/runtime/missions/mr_1/artifacts/renamed.go" {
		t.Fatalf("ExcludedPaths = %q", got)
	}
	names := strings.Fields(gitOutputSavepoint(t, repo, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD"))
	got := strings.Join(names, ",")
	if got != "kept.toml,rename.go" {
		t.Fatalf("commit names = %q", got)
	}
}

func TestResolveSavepointIdentity(t *testing.T) {
	repo := initSavepointRepo(t, true)
	got, err := ResolveSavepointIdentity(context.Background(), repo)
	if err != nil {
		t.Fatalf("ResolveSavepointIdentity() error = %v", err)
	}
	if got == nil || got.Name != "orxtr Test" || got.Email != "orxtr@example.com" {
		t.Fatalf("ResolveSavepointIdentity() = %#v", got)
	}
}

func TestResolveSavepointIdentityRequiresName(t *testing.T) {
	repo := initSavepointRepo(t, true)
	runGitSavepoint(t, repo, "config", "--unset", "user.name")
	if _, err := ResolveSavepointIdentity(context.Background(), repo); err == nil || !strings.Contains(err.Error(), "git user.name") {
		t.Fatalf("ResolveSavepointIdentity() err = %v", err)
	}
}

func TestResolveSavepointIdentityRequiresEmail(t *testing.T) {
	repo := initSavepointRepo(t, true)
	runGitSavepoint(t, repo, "config", "--unset", "user.email")
	if _, err := ResolveSavepointIdentity(context.Background(), repo); err == nil || !strings.Contains(err.Error(), "git user.email") {
		t.Fatalf("ResolveSavepointIdentity() err = %v", err)
	}
}

func TestMaybeCreatePhaseSavepointPersistsCommitRecord(t *testing.T) {
	store := openMissionTestStore(t)
	defer func() { _ = store.Close() }()

	repo := initSavepointRepo(t, true)
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_1",
		WorkspaceID:            ids.WorkspaceID(repo),
		WorkspaceRoot:          repo,
		ExecutionWorkspaceRoot: repo,
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        currentBranchSavepoint(t, repo),
		MissionPath:            filepath.Join(repo, "mission.toml"),
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-03-23T00:00:00Z",
		UpdatedAt:              "2026-03-23T00:00:00Z",
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		Phases:                 []schema.PhaseStatus{{Name: "implement", Status: schema.PhaseStatusCompleted}},
	}
	if err := os.WriteFile(missionRun.MissionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	now := time.Date(2026, 3, 23, 12, 0, 0, 0, time.UTC)
	if err := MaybeCreatePhaseSavepoint(context.Background(), store, missionRun, schema.Phase{Name: "implement", Savepoint: true, SavepointMessage: "slice accepted"}, 0, "run_1", now, ArtifactDeps{}); err != nil {
		t.Fatalf("MaybeCreatePhaseSavepoint(): %v", err)
	}
	if missionRun.PendingSavepoint != nil {
		t.Fatalf("PendingSavepoint = %+v, want nil", missionRun.PendingSavepoint)
	}
	if missionRun.SavepointSeq != 1 {
		t.Fatalf("SavepointSeq = %d", missionRun.SavepointSeq)
	}
	missionRunDir := store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)
	records, err := ReadSavepoints(rundir.SavepointsJSONLPath(missionRunDir))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || !records[0].CreatedCommit || records[0].Commit == "" {
		t.Fatalf("records = %+v", records)
	}
	if records[0].AttemptID != "sp_mr_1_001" {
		t.Fatalf("AttemptID = %q", records[0].AttemptID)
	}
	if records[0].Message != "orxtr mission mr_1: savepoint #1 [sp_mr_1_001] after phase \"implement\" - slice accepted" {
		t.Fatalf("Message = %q", records[0].Message)
	}
	if records[0].MessageSuffix != "slice accepted" {
		t.Fatalf("MessageSuffix = %q", records[0].MessageSuffix)
	}
	if pending, err := ReadPendingSavepoint(rundir.PendingSavepointPath(missionRunDir)); err != nil || pending != nil {
		t.Fatalf("ReadPendingSavepoint() pending=%+v err=%v", pending, err)
	}
}

func TestMaybeCreatePhaseSavepointPersistsNoOpHeadRecord(t *testing.T) {
	store := openMissionTestStore(t)
	defer func() { _ = store.Close() }()

	repo := initSavepointRepo(t, true)
	head := gitOutputSavepoint(t, repo, "rev-parse", "HEAD")
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_2",
		WorkspaceID:            ids.WorkspaceID(repo),
		WorkspaceRoot:          repo,
		ExecutionWorkspaceRoot: repo,
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        currentBranchSavepoint(t, repo),
		MissionPath:            filepath.Join(repo, "mission.toml"),
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-03-23T00:00:00Z",
		UpdatedAt:              "2026-03-23T00:00:00Z",
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		Phases:                 []schema.PhaseStatus{{Name: "inspect", Status: schema.PhaseStatusCompleted}},
	}
	if err := os.WriteFile(missionRun.MissionPath, []byte("goal = \"changed\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	if err := MaybeCreatePhaseSavepoint(context.Background(), store, missionRun, schema.Phase{Name: "inspect", Savepoint: true}, 0, "run_2", time.Date(2026, 3, 23, 12, 0, 1, 0, time.UTC), ArtifactDeps{}); err != nil {
		t.Fatalf("MaybeCreatePhaseSavepoint(): %v", err)
	}
	records, err := ReadSavepoints(rundir.SavepointsJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)))
	if err != nil {
		t.Fatalf("ReadSavepoints(): %v", err)
	}
	if len(records) != 1 || records[0].CreatedCommit || records[0].Commit != head {
		t.Fatalf("records = %+v head=%q", records, head)
	}
	if records[0].Message != "orxtr mission mr_2: savepoint #1 [sp_mr_2_001] after phase \"inspect\"" {
		t.Fatalf("Message = %q", records[0].Message)
	}
}

func TestMaybeCreatePhaseSavepointPersistsWorkspaceRuntimeStateWhenStateRootMirrorFails(t *testing.T) {
	store := openMissionTestStore(t)
	defer func() { _ = store.Close() }()

	repo := initSavepointRepo(t, true)
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	missionRun := &schema.MissionRun{
		MissionRunID:           "mr_savepoint_local_first",
		WorkspaceID:            ids.WorkspaceID(repo),
		WorkspaceRoot:          repo,
		ExecutionWorkspaceRoot: repo,
		IsolationMode:          schema.IsolationWorktree,
		CandidateBranch:        currentBranchSavepoint(t, repo),
		MissionPath:            filepath.Join(repo, "mission.toml"),
		Status:                 schema.MissionRunRunning,
		CreatedAt:              "2026-03-23T00:00:00Z",
		UpdatedAt:              "2026-03-23T00:00:00Z",
		SavepointIdentity:      &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"},
		Phases:                 []schema.PhaseStatus{{Name: "implement", Status: schema.PhaseStatusCompleted}},
	}
	if err := os.WriteFile(missionRun.MissionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	stateRootPath := rundir.MissionRunJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID))
	now := time.Date(2026, 3, 23, 12, 0, 0, 0, time.UTC)
	if err := MaybeCreatePhaseSavepoint(context.Background(), store, missionRun, schema.Phase{Name: "implement", Savepoint: true}, 0, "run_1", now, ArtifactDeps{
		EnsureDir: os.MkdirAll,
		WriteFileAtomic: func(path string, data []byte, perm os.FileMode) error {
			if filepath.Clean(path) == filepath.Clean(stateRootPath) {
				return os.ErrPermission
			}
			return fsutil.WriteFileAtomic(path, data, perm)
		},
	}); err != nil {
		t.Fatalf("MaybeCreatePhaseSavepoint(): %v", err)
	}

	runtimeSnapshot, err := ReadMissionRunSnapshot(WorkspaceMissionRunStatePath(repo, missionRun.MissionRunID))
	if err != nil {
		t.Fatalf("ReadMissionRunSnapshot(runtime): %v", err)
	}
	if runtimeSnapshot == nil || !strings.Contains(strings.Join(runtimeSnapshot.Warnings, "\n"), "mission state persisted locally but failed to mirror to state root") {
		t.Fatalf("runtime snapshot warnings = %+v", runtimeSnapshot)
	}
}

func TestExecuteSavepointGitMatchesExactMessageForIdempotency(t *testing.T) {
	repo := initSavepointRepo(t, true)
	missionPath := filepath.Join(repo, "mission.toml")
	if err := os.WriteFile(missionPath, []byte("goal = \"x\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	runGitSavepoint(t, repo, "add", "mission.toml")
	runGitSavepoint(t, repo, "commit", "-q", "-m", "add mission")

	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nconst X = 2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGitSavepoint(t, repo, "commit", "-aq", "-m", "orxtr mission other: savepoint #1 [sp-001] after phase \"implement\"")

	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nconst X = 3\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go second): %v", err)
	}
	message := "orxtr mission mr_exact: savepoint #1 [sp_mr_exact_001] after phase \"implement\""
	result, err := executeSavepointGit(context.Background(), repo, missionPath, currentBranchSavepoint(t, repo), &schema.SavepointIdentity{Name: "orxtr Test", Email: "orxtr@example.com"}, message)
	if err != nil {
		t.Fatalf("executeSavepointGit(): %v", err)
	}
	if !result.CreatedCommit {
		t.Fatal("CreatedCommit = false, want true")
	}
	subject := gitOutputSavepoint(t, repo, "log", "-1", "--format=%s", "HEAD")
	if subject != message {
		t.Fatalf("subject = %q", subject)
	}
}

func initSavepointRepo(t *testing.T, configureIdentity bool) string {
	t.Helper()
	repo := t.TempDir()
	runGitSavepoint(t, repo, "init", "-q")
	if configureIdentity {
		runGitSavepoint(t, repo, "config", "user.email", "orxtr@example.com")
		runGitSavepoint(t, repo, "config", "user.name", "orxtr Test")
	}
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nconst X = 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.go): %v", err)
	}
	runGitSavepoint(t, repo, "add", "main.go")
	runGitSavepoint(t, repo, "commit", "-q", "-m", "baseline")
	return repo
}

func currentBranchSavepoint(t *testing.T, repo string) string {
	t.Helper()
	return gitOutputSavepoint(t, repo, "symbolic-ref", "--quiet", "--short", "HEAD")
}

func gitOutputSavepoint(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func runGitSavepoint(t *testing.T, dir string, args ...string) {
	t.Helper()
	_ = gitOutputSavepoint(t, dir, args...)
}
