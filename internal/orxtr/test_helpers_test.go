package orxtr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	testutil "github.com/mssoftjp/orxtr/internal/testutil"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

type failingWriteCloser struct{}

func (failingWriteCloser) Write([]byte) (int, error) { return 0, errors.New("boom") }
func (failingWriteCloser) Close() error              { return nil }

func createPreparedRunForTest(t *testing.T, store *Store, run *RunRecord, promptHash string) {
	t.Helper()
	if promptHash == "" {
		promptHash = "test-prompt-hash"
	}
	if run.PromptHash == "" {
		run.PromptHash = promptHash
	}
	if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(%s): %v", run.RunID, err)
	}
}

func writeTestExecutable(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	return path
}

func prependTestPath(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func isolatedTempDir(t *testing.T) string {
	t.Helper()
	_, anchorFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	return testutil.OutsideRepoTempDir(t, anchorFile, "orxtr-test-")
}

func withIsolatedWorkspace(t *testing.T) string {
	t.Helper()
	root := isolatedTempDir(t)
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("ORXTR_STATE_ROOT", filepath.Join(root, "state"))
	workspaceRoot := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(workspace): %v", err)
	}
	return workspaceRoot
}

func writeRunSpecFixture(t *testing.T, root, prefix string) RunSpec {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("MkdirAll(%s): %v", root, err)
	}
	spec := RunSpec{
		RunID:              prefix + "_run",
		WorkspaceRoot:      root,
		InvocationCWD:      root,
		CompiledPromptPath: filepath.Join(root, prefix+".prompt.md"),
		SchemaPath:         filepath.Join(root, prefix+".schema.json"),
		ResultPath:         filepath.Join(root, prefix+".result.json"),
		RawEventsPath:      filepath.Join(root, prefix+".stdout.jsonl"),
		StderrPath:         filepath.Join(root, prefix+".stderr.log"),
		Mode:               ModeInspect,
	}
	if err := os.WriteFile(spec.CompiledPromptPath, []byte("test prompt\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(prompt): %v", err)
	}
	if err := os.WriteFile(spec.SchemaPath, []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatalf("WriteFile(schema): %v", err)
	}
	return spec
}

func currentWorkspaceForLookupForTest() (WorkspaceInfo, error) {
	return workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
}

type missionPathWorkspaceFixture struct {
	CallerRoot  string
	MissionRoot string
	MissionPath string
}

func setupMissionPathWorkspaceFixture(t *testing.T, missionText string) missionPathWorkspaceFixture {
	t.Helper()
	root := isolatedTempDir(t)
	t.Setenv("HOME", filepath.Join(root, "home"))
	callerRoot := filepath.Join(root, "caller")
	missionRoot := filepath.Join(root, "mission-workspace")
	for _, dir := range []string{callerRoot, missionRoot, filepath.Join(missionRoot, ".orxtr")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(missionRoot, ".orxtr", "config.toml"), []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	missionPath := filepath.Join(missionRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(missionText), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWD) })
	if err := os.Chdir(callerRoot); err != nil {
		t.Fatalf("Chdir(callerRoot): %v", err)
	}

	return missionPathWorkspaceFixture{
		CallerRoot:  callerRoot,
		MissionRoot: missionRoot,
		MissionPath: missionPath,
	}
}

func (f missionPathWorkspaceFixture) writeCallerNativeInstruction(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(f.CallerRoot, "AGENTS.md")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile(caller AGENTS.md): %v", err)
	}
	return path
}

func (f missionPathWorkspaceFixture) writeMissionNativeInstruction(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(f.MissionRoot, "AGENTS.md")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile(mission AGENTS.md): %v", err)
	}
	return path
}

func (f missionPathWorkspaceFixture) resolvedMissionRoot(t *testing.T) string {
	t.Helper()
	resolvedRoot, err := RealPath(f.MissionRoot)
	if err != nil {
		t.Fatalf("RealPath(missionRoot): %v", err)
	}
	return resolvedRoot
}
