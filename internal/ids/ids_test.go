package ids

import (
	"strings"
	"testing"
	"time"
)

func TestWorkspaceID(t *testing.T) {
	const root = "/tmp/orxtr-workspace"
	if got := WorkspaceID(root); got != WorkspaceID(root) {
		t.Fatalf("WorkspaceID() not stable: %q != %q", got, WorkspaceID(root))
	}
	if !strings.HasPrefix(WorkspaceID(root), "ws_") {
		t.Fatalf("WorkspaceID() = %q, want ws_ prefix", WorkspaceID(root))
	}
	if len(WorkspaceID(root)) != len("ws_")+16 {
		t.Fatalf("WorkspaceID() len = %d, want %d", len(WorkspaceID(root)), len("ws_")+16)
	}
}

func TestRepoID(t *testing.T) {
	const root = "/tmp/orxtr-repo"
	if got := RepoID(root); got != RepoID(root) {
		t.Fatalf("RepoID() not stable: %q != %q", got, RepoID(root))
	}
	if !strings.HasPrefix(RepoID(root), "repo_") {
		t.Fatalf("RepoID() = %q, want repo_ prefix", RepoID(root))
	}
	if len(RepoID(root)) != len("repo_")+16 {
		t.Fatalf("RepoID() len = %d, want %d", len(RepoID(root)), len("repo_")+16)
	}
}

func TestRunID(t *testing.T) {
	got := RunID(time.Date(2026, 3, 18, 12, 34, 56, 0, time.UTC))
	if !strings.HasPrefix(got, "run_20260318T123456Z_") {
		t.Fatalf("RunID() = %q", got)
	}
	if len(got) != len("run_20260318T123456Z_")+12 {
		t.Fatalf("RunID() len = %d", len(got))
	}
}

func TestMissionRunID(t *testing.T) {
	got := MissionRunID(time.Date(2026, 3, 18, 12, 34, 56, 0, time.UTC))
	if !strings.HasPrefix(got, "mr_20260318T123456Z_") {
		t.Fatalf("MissionRunID() = %q", got)
	}
	if len(got) != len("mr_20260318T123456Z_")+12 {
		t.Fatalf("MissionRunID() len = %d", len(got))
	}
}
