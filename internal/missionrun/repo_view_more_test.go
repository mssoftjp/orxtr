package missionrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestMissionRunMatchesRepo(t *testing.T) {
	run := &schema.MissionRun{
		MissionRunID:           "mr_1",
		SourceWorkspaceRoot:    "/tmp/source",
		ExecutionWorkspaceRoot: "/tmp/exec",
	}

	if matched, inferred, err := MissionRunMatchesRepo("repo_a", nil, nil); err != nil || matched || inferred != "" {
		t.Fatalf("MissionRunMatchesRepo(nil) = (%v, %q, %v)", matched, inferred, err)
	}

	run.RepoID = "repo_a"
	if matched, inferred, err := MissionRunMatchesRepo("repo_a", run, nil); err != nil || !matched || inferred != "repo_a" {
		t.Fatalf("MissionRunMatchesRepo(direct) = (%v, %q, %v)", matched, inferred, err)
	}
	if matched, inferred, err := MissionRunMatchesRepo("repo_b", run, nil); err != nil || matched || inferred != "" {
		t.Fatalf("MissionRunMatchesRepo(mismatch) = (%v, %q, %v)", matched, inferred, err)
	}
}

func TestInferMissionRunRepoID(t *testing.T) {
	run := &schema.MissionRun{
		MissionRunID:           "mr_1",
		SourceWorkspaceRoot:    "/tmp/source",
		ExecutionWorkspaceRoot: "/tmp/exec",
		WorkspaceRoot:          "/tmp/workspace",
	}

	if got, err := InferMissionRunRepoID(run, nil); err != nil || got != "" {
		t.Fatalf("InferMissionRunRepoID(nil resolver) = (%q, %v)", got, err)
	}

	resolve := func(root string) (string, error) {
		switch filepath.Clean(root) {
		case filepath.Clean("/tmp/source"):
			return "", errors.New("transient")
		case filepath.Clean("/tmp/exec"), filepath.Clean("/tmp/workspace"):
			return "repo_a", nil
		default:
			return "", nil
		}
	}
	if got, err := InferMissionRunRepoID(run, resolve); err != nil || got != "repo_a" {
		t.Fatalf("InferMissionRunRepoID(resolved) = (%q, %v), want repo_a", got, err)
	}

	conflictResolve := func(root string) (string, error) {
		switch filepath.Clean(root) {
		case filepath.Clean("/tmp/source"):
			return "repo_a", nil
		case filepath.Clean("/tmp/exec"):
			return "repo_b", nil
		default:
			return "", nil
		}
	}
	if got, err := InferMissionRunRepoID(run, conflictResolve); err != nil || got != "" {
		t.Fatalf("InferMissionRunRepoID(conflict) = (%q, %v), want empty", got, err)
	}
}

func TestBuildRepoViewWrapper(t *testing.T) {
	ctx := context.Background()
	store := openRepoViewTestStore(t)
	root := t.TempDir()
	execRoot := filepath.Join(root, "exec")
	if err := os.MkdirAll(execRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(execRoot): %v", err)
	}

	run := &schema.MissionRun{
		MissionRunID:           "mr_ready",
		WorkspaceID:            "ws_ready",
		WorkspaceRoot:          execRoot,
		RepoID:                 "repo_abc",
		ExecutionWorkspaceRoot: execRoot,
		SourceWorkspaceRoot:    filepath.Join(root, "source"),
		IsolationMode:          schema.IsolationWorktree,
		TargetBranch:           "main",
		CandidateBranch:        "github.com/mssoftjp/orxtr/abc/mr_ready",
		PromotionStatus:        schema.PromotionReady,
		MissionPath:            filepath.Join(execRoot, "mission.toml"),
		MissionHash:            "hash_ready",
		Status:                 schema.MissionRunCompleted,
		CreatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 2, 0, 0, 0, time.UTC)),
		UpdatedAt:              schema.NowRFC3339(time.Date(2026, 3, 23, 2, 30, 0, 0, time.UTC)),
	}
	if err := store.UpsertMissionRun(ctx, run); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}

	view, err := BuildRepoView(store, []*schema.MissionRun{run})
	if err != nil {
		t.Fatalf("BuildRepoView(): %v", err)
	}
	if view.RepoID != "repo_abc" || len(view.Runs) != 1 || view.Runs[0].MissionRunID != run.MissionRunID {
		t.Fatalf("BuildRepoView() = %+v", view)
	}
}
