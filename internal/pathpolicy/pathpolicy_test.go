package pathpolicy

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestPolicyClassifyAndFilters(t *testing.T) {
	policy := Policy{
		WorkspaceRoot: "/tmp/workspace",
		MissionPath:   "/tmp/workspace/mission.toml",
	}

	cases := map[string]Kind{
		"main.go":                   KindUser,
		".orxtr/artifacts/index.html": KindRuntimeControl,
		".orxtr/local.toml":           KindRuntimeControl,
		".orxtr/runtime/missions/mr_1/artifacts/index.html": KindRuntimeControl,
		".orxtr/provider-results/run_1.json":                KindRuntimeControl,
		".tmp/go-build/00/cache-entry":                    KindRuntimeControl,
		".tmp/go-test/tmpdir":                             KindRuntimeControl,
		".orxtr/tmp/go-build-cache/aa/cache-entry":          KindRuntimeControl,
		"mission.toml":                                    KindMissionDefinition,
	}
	for path, want := range cases {
		if got := policy.Classify(path); got != want {
			t.Fatalf("Classify(%q) = %q, want %q", path, got, want)
		}
	}

	runChanges := policy.FilterRunChangePaths([]string{
		"main.go",
		".orxtr/artifacts/index.html",
		".orxtr/local.toml",
		".orxtr/runtime/missions/mr_1/artifacts/index.html",
		".orxtr/provider-results/run_1.json",
		".tmp/go-build/00/cache-entry",
		".tmp/go-test/tmpdir",
		".orxtr/tmp/go-build-cache/aa/cache-entry",
		"mission.toml",
	})
	if !reflect.DeepEqual(runChanges, []string{"main.go"}) {
		t.Fatalf("FilterRunChangePaths() = %#v", runChanges)
	}

	promotion := policy.FilterMissionPromotionPaths([]string{
		"main.go",
		".orxtr/artifacts/index.html",
		".orxtr/local.toml",
		".orxtr/runtime/missions/mr_1/artifacts/index.html",
		"mission.toml",
	})
	if !reflect.DeepEqual(promotion, []string{"main.go"}) {
		t.Fatalf("FilterMissionPromotionPaths() = %#v", promotion)
	}
}

func TestPolicyArtifactsPathsRemainRuntimeOnly(t *testing.T) {
	policy := Policy{
		WorkspaceRoot: "/tmp/workspace",
		MissionPath:   "/tmp/workspace/mission.toml",
	}

	if got := policy.Classify(".orxtr/artifacts"); got != KindRuntimeControl {
		t.Fatalf("Classify(.orxtr/artifacts) = %q, want %q", got, KindRuntimeControl)
	}
	if policy.IncludeInRunChanges(".orxtr/artifacts/plan.md") {
		t.Fatal("IncludeInRunChanges(.orxtr/artifacts/plan.md) = true, want false")
	}
	if policy.IncludeInGitContext(".orxtr/artifacts/plan.md") {
		t.Fatal("IncludeInGitContext(.orxtr/artifacts/plan.md) = true, want false")
	}
	if policy.IncludeInMissionPromotion(".orxtr/artifacts/plan.md") {
		t.Fatal("IncludeInMissionPromotion(.orxtr/artifacts/plan.md) = true, want false")
	}
}

func TestIncludeInMissionPromotionInWorkspaceExcludesOrxRootWhenOnlyRuntimeChildrenExist(t *testing.T) {
	workspaceRoot := t.TempDir()
	policy := Policy{
		WorkspaceRoot: workspaceRoot,
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
	}
	runtimePath := filepath.Join(workspaceRoot, ".orxtr", "runtime", "missions", "mr_1", "artifacts")
	if err := os.MkdirAll(runtimePath, 0o700); err != nil {
		t.Fatalf("MkdirAll(runtime): %v", err)
	}
	if err := os.WriteFile(filepath.Join(runtimePath, "note.md"), []byte("note\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(runtime): %v", err)
	}
	if policy.IncludeInMissionPromotionInWorkspace(".orxtr") {
		t.Fatal("IncludeInMissionPromotionInWorkspace(.orxtr) = true, want false")
	}
}

func TestMissionPathInWorkspace(t *testing.T) {
	cases := []struct {
		name          string
		workspaceRoot string
		missionPath   string
		want          string
	}{
		{name: "inside", workspaceRoot: "/tmp/ws", missionPath: "/tmp/ws/mission.toml", want: "mission.toml"},
		{name: "nested", workspaceRoot: "/tmp/ws", missionPath: "/tmp/ws/config/mission.toml", want: "config/mission.toml"},
		{name: "outside", workspaceRoot: "/tmp/ws", missionPath: "/tmp/other/mission.toml", want: ""},
		{name: "empty", workspaceRoot: "/tmp/ws", missionPath: "", want: ""},
	}
	for _, tc := range cases {
		if got := MissionPathInWorkspace(tc.workspaceRoot, tc.missionPath); got != tc.want {
			t.Fatalf("%s: MissionPathInWorkspace() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFilterGitSnapshot(t *testing.T) {
	policy := Policy{
		WorkspaceRoot: "/tmp/workspace",
		MissionPath:   "/tmp/workspace/mission.toml",
	}
	snapshot := &schema.GitSnapshot{
		Branch:   "main",
		Head:     "abc123",
		Dirty:    true,
		Staged:   []string{"main.go", ".orxtr/local.toml", ".tmp/go-build/00/cache-entry"},
		Modified: []string{"mission.toml"},
		Untracked: []string{
			".orxtr/artifacts/index.html",
			".orxtr/runtime/missions/mr_1/artifacts/index.html",
			".orxtr/provider-results/run_1.json",
			".tmp/go-test/tmpdir",
			".orxtr/tmp/go-build-cache/aa/cache-entry",
		},
		FileHashes: map[string]string{
			"main.go":                   "hash-main",
			".orxtr/local.toml":           "hash-local",
			"mission.toml":              "hash-mission",
			".orxtr/artifacts/index.html": "hash-artifact",
			".orxtr/runtime/missions/mr_1/artifacts/index.html": "hash-runtime",
			".orxtr/provider-results/run_1.json":                "hash-recovery",
			".tmp/go-build/00/cache-entry":                    "hash-gobuild",
			".tmp/go-test/tmpdir":                             "hash-gotest",
			".orxtr/tmp/go-build-cache/aa/cache-entry":          "hash-orxcache",
		},
	}

	filtered := policy.FilterGitSnapshot(snapshot)
	if filtered == nil {
		t.Fatal("FilterGitSnapshot() = nil")
	}
	if !reflect.DeepEqual(filtered.Staged, []string{"main.go"}) {
		t.Fatalf("filtered.Staged = %#v", filtered.Staged)
	}
	if !reflect.DeepEqual(filtered.Modified, []string{}) {
		t.Fatalf("filtered.Modified = %#v", filtered.Modified)
	}
	if !reflect.DeepEqual(filtered.Untracked, []string{}) {
		t.Fatalf("filtered.Untracked = %#v", filtered.Untracked)
	}
	wantHashes := map[string]string{
		"main.go": "hash-main",
	}
	if !reflect.DeepEqual(filtered.FileHashes, wantHashes) {
		t.Fatalf("filtered.FileHashes = %#v, want %#v", filtered.FileHashes, wantHashes)
	}
	if !filtered.Dirty {
		t.Fatal("filtered.Dirty = false, want true")
	}
}
