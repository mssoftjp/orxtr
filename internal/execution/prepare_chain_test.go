package execution

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

type noopLock struct{}

func (noopLock) WritePID(int) error { return nil }
func (noopLock) Close() error       { return nil }

func openTestStore(t *testing.T, now time.Time) *storepkg.Store {
	t.Helper()
	writeFileAtomic := func(path string, data []byte, perm os.FileMode) error {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, perm); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
	writeJSONAtomic := func(path string, value any, perm os.FileMode) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return writeFileAtomic(path, data, perm)
	}
	readJSON := func(path string, value any) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, value)
	}
	s, err := storepkg.Open(t.TempDir(), storepkg.Dependencies{
		EnsureDir:       os.MkdirAll,
		FileExists:      func(path string) bool { _, err := os.Stat(path); return err == nil },
		ReadDir:         os.ReadDir,
		RemoveAll:       os.RemoveAll,
		WriteFileAtomic: writeFileAtomic,
		WriteJSONAtomic: writeJSONAtomic,
		ReadJSON:        readJSON,
		WriteGitSnapshot: func(path string, snapshot *schema.GitSnapshot) error {
			return writeJSONAtomic(path, snapshot, 0o600)
		},
		AcquireLock:         func(string) (storepkg.Lock, error) { return noopLock{}, nil },
		AcquireLockBlocking: func(string) (storepkg.Lock, error) { return noopLock{}, nil },
		PID:                 func() int { return 1234 },
		Now:                 func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("store.Open(): %v", err)
	}
	return s
}

func TestPrepareRun(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace/sub",
		WorkspaceID:   "ws_1",
		IsGitRepo:     true,
	}
	compiledCalled := false
	run, warnings, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{"workspace_root": workspace.WorkspaceRoot}, []string{"AGENTS.md"}, &schema.GitSnapshot{Head: "abc"}, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) {
			return []string{"native instruction warning"}, nil
		},
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			compiledCalled = true
			if input.GlobalRuleRoot != store.GlobalRulesRoot() {
				t.Fatalf("GlobalRuleRoot = %q", input.GlobalRuleRoot)
			}
			if input.WorkspaceRoot != workspace.WorkspaceRoot {
				t.Fatalf("WorkspaceRoot = %q", input.WorkspaceRoot)
			}
			return schema.CompileResult{
				Prompt:       []byte("compiled prompt"),
				ContextJSON:  []byte(`{"ok":true}`),
				PromptHash:   "hash_1",
				TrimWarnings: []string{"trimmed shell context to fit the prompt budget"},
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_1" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "ship it",
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		ContextMode:  "full",
		Model:        "gpt-test",
		MissionRunID: "mission_run_1",
		PhaseIndex:   1,
		PhaseName:    "implement",
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}
	if !compiledCalled {
		t.Fatal("CompilePrompt was not called")
	}
	if len(warnings) != 2 || warnings[0] != "native instruction warning" || warnings[1] != "trimmed shell context to fit the prompt budget" {
		t.Fatalf("warnings = %v", warnings)
	}
	if run.RunID != "run_1" || run.Provider != schema.ProviderCodex || run.PromptHash != "hash_1" {
		t.Fatalf("run = %+v", run)
	}
	if run.OriginalPrompt != "ship it" {
		t.Fatalf("OriginalPrompt = %q, want %q", run.OriginalPrompt, "ship it")
	}
	if run.MissionRunID != "mission_run_1" || run.PhaseIndex != 1 || run.PhaseName != "implement" {
		t.Fatalf("phase metadata = %+v", run)
	}
	if run.CreatedAt != schema.NowRFC3339(now) || run.UpdatedAt != schema.NowRFC3339(now) {
		t.Fatalf("timestamps = %q / %q", run.CreatedAt, run.UpdatedAt)
	}
	if len(run.NativeInstructionPath) != 1 || run.NativeInstructionPath[0] != "AGENTS.md" {
		t.Fatalf("NativeInstructionPath = %v", run.NativeInstructionPath)
	}

	restored, err := store.GetRun(context.Background(), "run_1")
	if err != nil {
		t.Fatalf("store.GetRun(): %v", err)
	}
	if restored.RunID != "run_1" || restored.WorkspaceID != workspace.WorkspaceID {
		t.Fatalf("restored = %+v", restored)
	}
	if restored.OriginalPrompt != "ship it" {
		t.Fatalf("restored OriginalPrompt = %q, want %q", restored.OriginalPrompt, "ship it")
	}
	if restored.MissionRunID != "mission_run_1" || restored.PhaseIndex != 1 || restored.PhaseName != "implement" {
		t.Fatalf("restored phase metadata = %+v", restored)
	}
}

func TestPrepareRunBindsResultRecoveryPath(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 5, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace",
		WorkspaceID:   "ws_bind",
		IsGitRepo:     true,
	}
	var compiledPrompt string
	_, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{}, nil, nil, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			compiledPrompt = input.UserPrompt
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_bind",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_bind" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "recover at " + providerapi.ResultRecoveryPathToken,
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		ContextMode:  "full",
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}
	want := providerapi.WorkspaceResultRecoveryPath(workspace.WorkspaceRoot, "run_bind")
	if !strings.Contains(compiledPrompt, want) {
		t.Fatalf("compiled prompt missing bound recovery path %q:\n%s", want, compiledPrompt)
	}
	if strings.Contains(compiledPrompt, providerapi.ResultRecoveryPathToken) {
		t.Fatalf("compiled prompt still contains placeholder:\n%s", compiledPrompt)
	}
}

func TestPrepareRunSanitizesMissionControlPathsFromGitContext(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 10, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`goal = "Keep focus"`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_git_sanitize",
		IsGitRepo:     true,
	}
	rawSnapshot := &schema.GitSnapshot{
		Branch:    "main",
		Head:      "abc123",
		Dirty:     true,
		Modified:  []string{"mission.toml"},
		Untracked: []string{".orxtr/local.toml", ".orxtr/artifacts/index.html", ".orxtr/runtime/missions/mr_1/artifacts/index.html"},
		FileHashes: map[string]string{
			"mission.toml":                "hash-mission",
			".orxtr/local.toml":           "hash-local",
			".orxtr/artifacts/index.html": "hash-artifact",
			".orxtr/runtime/missions/mr_1/artifacts/index.html": "hash-runtime",
		},
	}

	var compileContext map[string]any
	run, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{
				"workspace_root": workspaceRoot,
				"git_context": map[string]any{
					"branch":    rawSnapshot.Branch,
					"head":      rawSnapshot.Head,
					"dirty":     rawSnapshot.Dirty,
					"modified":  []any{"mission.toml"},
					"staged":    []any{},
					"untracked": []any{".orxtr/local.toml", ".orxtr/artifacts/index.html", ".orxtr/runtime/missions/mr_1/artifacts/index.html"},
				},
			}, nil, rawSnapshot, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			compileContext = input.Context
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_git_sanitize",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_git_sanitize" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "continue",
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeMutate,
		RuleSet:      "base",
		ContextMode:  "full",
		MissionPath:  missionPath,
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}

	gitContext, _ := compileContext["git_context"].(map[string]any)
	if gitContext == nil {
		t.Fatalf("compileContext[git_context] = %#v", compileContext["git_context"])
	}
	if dirty, _ := gitContext["dirty"].(bool); dirty {
		t.Fatalf("git_context.dirty = %#v, want false", gitContext["dirty"])
	}
	if got, ok := gitContext["modified"].([]any); !ok || len(got) != 0 {
		t.Fatalf("git_context.modified = %#v, want empty", gitContext["modified"])
	}
	if got, ok := gitContext["untracked"].([]any); !ok || len(got) != 0 {
		t.Fatalf("git_context.untracked = %#v, want empty", gitContext["untracked"])
	}

	gitBeforePath := rundir.GitBeforePath(store.RunDir(run.WorkspaceID, run.RunID))
	gitData, err := os.ReadFile(gitBeforePath)
	if err != nil {
		t.Fatalf("ReadFile(git-before): %v", err)
	}
	var storedSnapshot schema.GitSnapshot
	if err := json.Unmarshal(gitData, &storedSnapshot); err != nil {
		t.Fatalf("Unmarshal(git-before): %v", err)
	}
	if !reflect.DeepEqual(storedSnapshot.Modified, []string{}) {
		t.Fatalf("storedSnapshot.Modified = %#v, want empty", storedSnapshot.Modified)
	}
	if !reflect.DeepEqual(storedSnapshot.Untracked, []string{}) {
		t.Fatalf("storedSnapshot.Untracked = %#v, want empty", storedSnapshot.Untracked)
	}
}

func TestPrepareRunWithMission(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 30, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace/sub",
		WorkspaceID:   "ws_mission",
		IsGitRepo:     true,
	}
	missionPath := filepath.Join(t.TempDir(), "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Implement feature X"
tasks = ["update handler", "add regression tests"]
done_criteria = ["tests pass"]

[[verification_gates]]
name = "test"
command = "go test ./..."
failure_action = "retry"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var compiledPrompt string
	run, warnings, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{"workspace_root": workspace.WorkspaceRoot}, nil, &schema.GitSnapshot{Head: "abc"}, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) {
			return nil, nil
		},
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			compiledPrompt = input.UserPrompt
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_mission",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_mission" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "ship the change with minimal diff",
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		ContextMode:  "full",
		Model:        "gpt-test",
		MissionPath:  missionPath,
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	for _, needle := range []string{
		"## Mission",
		"Implement feature X",
		"update handler",
		"go test ./...",
		"## Requested Work",
		"ship the change with minimal diff",
	} {
		if !strings.Contains(compiledPrompt, needle) {
			t.Fatalf("compiled prompt missing %q:\n%s", needle, compiledPrompt)
		}
	}
	if run.MissionHash == "" {
		t.Fatal("MissionHash should be set")
	}
	snapshot, err := mission.ReadMissionSnapshot(store.PathsForRun(run).MissionJSON)
	if err != nil {
		t.Fatalf("ReadMissionSnapshot(): %v", err)
	}
	if snapshot == nil || snapshot.Goal != "Implement feature X" {
		t.Fatalf("mission snapshot = %+v", snapshot)
	}
	if run.MissionPath != missionPath {
		t.Fatalf("MissionPath = %q, want %q", run.MissionPath, missionPath)
	}
	if run.PromptMetrics == nil {
		t.Fatal("PromptMetrics should be set")
	}
	if run.PromptMetrics.PromptBytes == 0 || run.PromptMetrics.CompiledBytes == 0 {
		t.Fatalf("PromptMetrics = %+v", run.PromptMetrics)
	}
}

func TestPrepareRunWithMissionAwarePrompt(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 45, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace",
		WorkspaceID:   "ws_mission_aware",
		IsGitRepo:     true,
	}
	missionPath := filepath.Join(t.TempDir(), "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`goal = "Mission aware"`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	var compiledPrompt string
	_, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{}, nil, nil, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) {
			return nil, nil
		},
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			compiledPrompt = input.UserPrompt
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_mission_aware",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_mission_aware" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:             "## Mission\n\nalready prepared\n",
		ProviderName:       schema.ProviderCodex,
		Mode:               schema.ModeInspect,
		RuleSet:            "base",
		ContextMode:        "full",
		MissionPath:        missionPath,
		PromptMissionAware: true,
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}
	if strings.Count(compiledPrompt, "## Mission") != 1 {
		t.Fatalf("compiled prompt should not duplicate mission section:\n%s", compiledPrompt)
	}
}

func TestPreviewRunBuildsPreviewWithoutPersistingRun(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 47, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace",
		WorkspaceID:   "ws_preview_run",
		IsGitRepo:     true,
	}

	preview, err := PreviewRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{"workspace_root": workspace.WorkspaceRoot}, []string{"AGENTS.md"}, nil, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) {
			return []string{"preview warning"}, nil
		},
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			return schema.CompileResult{
				Prompt:       []byte("compiled preview"),
				ContextJSON:  []byte(`{"ok":true}`),
				RulesText:    []byte("rules"),
				PromptHash:   "hash_preview_run",
				TrimWarnings: []string{"trim warning"},
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_preview_only" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "preview only",
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		ContextMode:  "full",
	})
	if err != nil {
		t.Fatalf("PreviewRun(): %v", err)
	}
	if preview.Run == nil || preview.Run.RunID != "run_preview_only" {
		t.Fatalf("preview.Run = %+v", preview.Run)
	}
	if preview.CompiledBytes == 0 || preview.Prompt != "compiled preview" {
		t.Fatalf("preview = %+v", preview)
	}
	if len(preview.NativeInstructionPath) != 1 || preview.NativeInstructionPath[0] != "AGENTS.md" {
		t.Fatalf("preview.NativeInstructionPath = %v", preview.NativeInstructionPath)
	}
	if len(preview.Warnings) != 2 || preview.Warnings[0] != "preview warning" || preview.Warnings[1] != "trim warning" || len(preview.TrimWarnings) != 1 || preview.TrimWarnings[0] != "trim warning" {
		t.Fatalf("preview warnings = %+v", preview)
	}
	if _, err := store.GetRun(context.Background(), "run_preview_only"); errs.Code(err) != errs.CodeRunNotFound {
		t.Fatalf("store.GetRun(preview) code = %q, want %q", errs.Code(err), errs.CodeRunNotFound)
	}
}

func TestPrepareRunPersistsPromptPreparedEvent(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 50, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace",
		WorkspaceID:   "ws_prompt_metrics",
		IsGitRepo:     true,
	}
	run, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{"workspace_root": workspace.WorkspaceRoot}, nil, nil, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				RulesText:   []byte("rules"),
				PromptHash:  "hash_prompt_metrics",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_prompt_metrics" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:              "continue",
		PromptProfile:       continuationPromptProfileDelta,
		ProviderName:        schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		ContextMode:         "full",
		ContinueOfRunID:     "run_prev",
		ContinueSessionID:   "session_1",
		MissionSectionBytes: 42,
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}
	eventsPath := filepath.Join(store.RunDir(run.WorkspaceID, run.RunID), "events.norm.jsonl")
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	for _, needle := range []string{"run.prompt.prepared", "\"prompt_bytes\":8", "\"mission_section_bytes\":42", "\"continuation_prompt_profile\":\"delta\""} {
		if !strings.Contains(string(data), needle) {
			t.Fatalf("events missing %q:\n%s", needle, string(data))
		}
	}
}

func TestPrepareRunFailsWhenMissionSnapshotCannotBePersisted(t *testing.T) {
	now := time.Date(2026, 3, 18, 14, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_snapshot_fail",
		IsGitRepo:     true,
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`goal = "Persist mission"`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}
	blockedRunDir := store.RunDir(workspace.WorkspaceID, "run_snapshot_fail")
	if err := os.MkdirAll(filepath.Dir(blockedRunDir), 0o700); err != nil {
		t.Fatalf("MkdirAll(run parent): %v", err)
	}
	if err := os.WriteFile(blockedRunDir, []byte("not-a-directory"), 0o600); err != nil {
		t.Fatalf("WriteFile(run dir blocker): %v", err)
	}

	_, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{}, nil, nil, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_snapshot_fail",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_snapshot_fail" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "ship it",
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		ContextMode:  "full",
		MissionPath:  missionPath,
	})
	if err == nil {
		t.Fatal("PrepareRun() error = nil, want snapshot persistence failure")
	}
	if _, getErr := store.GetRun(context.Background(), "run_snapshot_fail"); getErr == nil {
		t.Fatal("GetRun(run_snapshot_fail) error = nil, want no persisted run row")
	}
}

func TestPrepareRunResolvesRelativeMissionPathAgainstInvocationCWD(t *testing.T) {
	now := time.Date(2026, 3, 18, 13, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	invocationCWD := filepath.Join(workspaceRoot, "subdir")
	if err := os.MkdirAll(invocationCWD, 0o700); err != nil {
		t.Fatalf("MkdirAll(invocation cwd): %v", err)
	}
	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: invocationCWD,
		WorkspaceID:   "ws_relative_mission",
		IsGitRepo:     true,
	}
	relativeMissionPath := filepath.Join("missions", "task.toml")
	absoluteMissionPath := filepath.Join(invocationCWD, relativeMissionPath)
	if err := os.MkdirAll(filepath.Dir(absoluteMissionPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(mission dir): %v", err)
	}
	if err := os.WriteFile(absoluteMissionPath, []byte(`goal = "Relative mission"`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	run, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{}, nil, nil, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_relative_mission",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_relative_mission" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "ship it",
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		ContextMode:  "full",
		MissionPath:  relativeMissionPath,
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}
	if run.MissionPath != absoluteMissionPath {
		t.Fatalf("MissionPath = %q, want %q", run.MissionPath, absoluteMissionPath)
	}
}

func TestPrepareRunEmptyPrompt(t *testing.T) {
	store := openTestStore(t, time.Unix(0, 0).UTC())
	defer func() { _ = store.Close() }()

	_, _, err := PrepareRun(context.Background(), store, PrepareDeps{}, schema.Config{}, schema.WorkspaceInfo{}, PrepareInput{})
	if err == nil || err.Error() == "" {
		t.Fatal("PrepareRun(empty prompt) should fail")
	}
}

func TestPrepareRunContinuationDoesNotPersistSynthesizedPromptAsOriginal(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 1, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: "/tmp/workspace",
		InvocationCWD: "/tmp/workspace",
		WorkspaceID:   "ws_continue_prompt",
		IsGitRepo:     true,
	}
	run, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{"workspace_root": workspace.WorkspaceRoot}, nil, &schema.GitSnapshot{Head: "abc"}, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) {
			return nil, nil
		},
		CompilePrompt: func(rulepkg.CompileInput) (schema.CompileResult, error) {
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_continue_prompt",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_continue_prompt" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:            "Continue the existing orxtr-managed thread.\n\n## Original Request\n\nRecovered prompt",
		ProviderName:      schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		ContextMode:       "full",
		Model:             "gpt-test",
		ContinueOfRunID:   "run_prev",
		ContinueSessionID: "session_1",
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}
	if run.OriginalPrompt != "" {
		t.Fatalf("OriginalPrompt = %q, want empty", run.OriginalPrompt)
	}
}

func TestPrepareAutoContinue(t *testing.T) {
	target := &schema.RunRecord{
		RunID:               "run_prev",
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeCompleted,
		TaskState:           schema.TaskRetryable,
		ProviderSessionID:   "session_1",
		AllowOutsideGit:     true,
		RunTimeoutSeconds:   90,
	}
	var gotInput PrepareInput
	var gotEvent string
	var gotPayload map[string]any
	next, warnings, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		ProviderModel: func(schema.Config, string) string { return "default-model" },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotInput = input
			return &schema.RunRecord{
				RunID:               "run_next",
				AutoContinueAttempt: 1,
				AutoContinueLimit:   2,
			}, []string{"scheduled warning"}, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, eventType string, payload map[string]any) error {
			gotEvent = eventType
			gotPayload = payload
			return nil
		},
		UpsertRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error {
			return nil
		},
		Now: func() time.Time {
			return time.Date(2026, 3, 18, 13, 0, 0, 0, time.UTC)
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if next == nil || next.RunID != "run_next" {
		t.Fatalf("next = %+v", next)
	}
	if len(warnings) != 1 || warnings[0] != "scheduled warning" {
		t.Fatalf("warnings = %v", warnings)
	}
	if gotInput.ContinueOfRunID != "run_prev" || gotInput.ContinueSessionID != "session_1" {
		t.Fatalf("gotInput = %+v", gotInput)
	}
	if gotInput.PromptMissionAware {
		t.Fatal("PromptMissionAware should be false for non-mission continuation")
	}
	if gotInput.PromptProfile != continuationPromptProfileFull {
		t.Fatalf("PromptProfile = %q, want %q", gotInput.PromptProfile, continuationPromptProfileFull)
	}
	if gotInput.Model != "default-model" {
		t.Fatalf("Model = %q", gotInput.Model)
	}
	if gotInput.RunTimeoutSeconds != 90 {
		t.Fatalf("RunTimeoutSeconds = %d, want 90", gotInput.RunTimeoutSeconds)
	}
	if !strings.Contains(gotInput.Prompt, "## Recovery Context") {
		t.Fatalf("full continuation should include recovery context:\n%s", gotInput.Prompt)
	}
	if gotEvent != "run.auto_continue.scheduled" || gotPayload["next_run_id"] != "run_next" {
		t.Fatalf("event = %q payload = %#v", gotEvent, gotPayload)
	}
	if gotPayload["continuation_prompt_profile"] != continuationPromptProfileFull {
		t.Fatalf("continuation_prompt_profile = %#v", gotPayload["continuation_prompt_profile"])
	}
	if target.ContinuedByRunID != "run_next" {
		t.Fatalf("ContinuedByRunID = %q", target.ContinuedByRunID)
	}
}

func TestPrepareAutoContinueClearsResumeSessionForStallRestart(t *testing.T) {
	target := &schema.RunRecord{
		RunID:               "run_prev",
		Provider:            schema.ProviderCodex,
		Mode:                schema.ModeInspect,
		RuleSet:             "base",
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 0,
		RuntimeState:        schema.RuntimeInterrupted,
		TaskState:           schema.TaskRetryable,
		ProviderSessionID:   "session_1",
		RecoveryClass:       "stall_restart",
	}
	var gotInput PrepareInput
	_, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		ProviderModel: func(schema.Config, string) string { return "default-model" },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotInput = input
			return &schema.RunRecord{RunID: "run_next"}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if gotInput.ContinueOfRunID != "run_prev" {
		t.Fatalf("ContinueOfRunID = %q, want run_prev", gotInput.ContinueOfRunID)
	}
	if gotInput.ContinueSessionID != "" {
		t.Fatalf("ContinueSessionID = %q, want empty for stall_restart", gotInput.ContinueSessionID)
	}
	if !strings.Contains(gotInput.Prompt, "Recovery mode: stalled-run restart.") {
		t.Fatalf("prompt missing stalled-run restart guidance:\n%s", gotInput.Prompt)
	}
}

func TestPrepareAutoContinueFallsBackToFullAfterDeltaContinuation(t *testing.T) {
	target := &schema.RunRecord{
		RunID:                     "run_prev",
		Provider:                  schema.ProviderCodex,
		Mode:                      schema.ModeInspect,
		RuleSet:                   "base",
		AutoContinue:              true,
		RuntimeState:              schema.RuntimeCompleted,
		TaskState:                 schema.TaskRetryable,
		ProviderSessionID:         "session_1",
		ContinueOfRunID:           "run_older",
		ContinuationPromptProfile: continuationPromptProfileDelta,
	}
	var gotInput PrepareInput
	_, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		ProviderModel: func(schema.Config, string) string { return "default-model" },
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotInput = input
			return &schema.RunRecord{RunID: "run_next"}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, _ map[string]any) error { return nil },
		UpsertRun:            func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if gotInput.PromptProfile != continuationPromptProfileFull {
		t.Fatalf("PromptProfile = %q, want %q", gotInput.PromptProfile, continuationPromptProfileFull)
	}
	if !strings.Contains(gotInput.Prompt, "## Recovery Context") {
		t.Fatalf("full continuation should include recovery context:\n%s", gotInput.Prompt)
	}
}

func TestPrepareAutoContinueUsesDeltaProfileForPhasedMission(t *testing.T) {
	target := &schema.RunRecord{
		RunID:             "run_prev",
		Provider:          schema.ProviderCodex,
		Mode:              schema.ModeInspect,
		RuleSet:           "base",
		AutoContinue:      true,
		RuntimeState:      schema.RuntimeCompleted,
		TaskState:         schema.TaskRetryable,
		ProviderSessionID: "session_1",
		AllowOutsideGit:   true,
		MissionPath:       "/tmp/mission.toml",
		PhaseIndex:        0,
		Result:            &schema.ProviderResult{SummaryMD: "need one retry", NextAction: "continue"},
	}
	var gotInput PrepareInput
	var gotPayload map[string]any
	_, _, err := PrepareAutoContinue(context.Background(), nil, target, PrepareAutoContinueDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{ContextMode: "full"}, nil
		},
		ContinueWorkspaceInfo: func(*schema.RunRecord) schema.WorkspaceInfo {
			return schema.WorkspaceInfo{WorkspaceID: "ws_1", WorkspaceRoot: "/tmp/work"}
		},
		PrepareRun: func(_ context.Context, _ *storepkg.Store, _ schema.Config, _ schema.WorkspaceInfo, input PrepareInput) (*schema.RunRecord, []string, error) {
			gotInput = input
			return &schema.RunRecord{RunID: "run_next"}, nil, nil
		},
		AppendLifecycleEvent: func(_ *storepkg.Store, _ *schema.RunRecord, _ string, payload map[string]any) error {
			gotPayload = payload
			return nil
		},
		UpsertRun: func(context.Context, *storepkg.Store, *schema.RunRecord) error { return nil },
		LoadMissionSnapshot: func(_ *storepkg.Store, _ *schema.RunRecord) (*schema.Mission, error) {
			return &schema.Mission{
				Phases: []schema.Phase{{
					Name:    "implement",
					Prompt:  "Implement the endpoint",
					Mode:    schema.ModeInspect,
					Outputs: []string{"plan.md"},
				}},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAutoContinue(): %v", err)
	}
	if gotInput.PromptProfile != continuationPromptProfileDelta {
		t.Fatalf("PromptProfile = %q, want %q", gotInput.PromptProfile, continuationPromptProfileDelta)
	}
	if !gotInput.PromptMissionAware {
		t.Fatal("PromptMissionAware should be true for mission continuation prompts that already include mission context")
	}
	if strings.Contains(gotInput.Prompt, "## Original Request") {
		t.Fatalf("delta continuation should omit original request:\n%s", gotInput.Prompt)
	}
	if gotPayload["continuation_prompt_profile"] != continuationPromptProfileDelta {
		t.Fatalf("continuation_prompt_profile = %#v", gotPayload["continuation_prompt_profile"])
	}
}

func TestPrepareRunSanitizePreparedGitContextPreservesLeanInspectShape(t *testing.T) {
	now := time.Date(2026, 3, 18, 12, 40, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	workspaceRoot := t.TempDir()
	workspace := schema.WorkspaceInfo{
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		WorkspaceID:   "ws_git_shape",
		IsGitRepo:     true,
	}
	rawSnapshot := &schema.GitSnapshot{
		Branch:    "main",
		Head:      "abc123",
		Dirty:     true,
		Modified:  []string{"tracked.txt"},
		Untracked: []string{"note.txt"},
	}

	var compileContext map[string]any
	_, _, err := PrepareRun(context.Background(), store, PrepareDeps{
		CollectContext: func(schema.Config, schema.WorkspaceInfo, string, string, string) (map[string]any, []string, *schema.GitSnapshot, error) {
			return map[string]any{
				"workspace_root": workspaceRoot,
				"git_context": map[string]any{
					"branch": rawSnapshot.Branch,
					"head":   rawSnapshot.Head,
					"dirty":  rawSnapshot.Dirty,
				},
			}, nil, rawSnapshot, nil
		},
		ApplyNativeInstructionPolicy: func(schema.Config, []string) ([]string, error) { return nil, nil },
		CompilePrompt: func(input rulepkg.CompileInput) (schema.CompileResult, error) {
			compileContext = input.Context
			return schema.CompileResult{
				Prompt:      []byte("compiled prompt"),
				ContextJSON: []byte(`{"ok":true}`),
				PromptHash:  "hash_git_shape",
			}, nil
		},
		NewRunID: func(time.Time) string { return "run_git_shape" },
		Now:      func() time.Time { return now },
	}, schema.Config{}, workspace, PrepareInput{
		Prompt:       "continue",
		ProviderName: schema.ProviderCodex,
		Mode:         schema.ModeInspect,
		RuleSet:      "base",
		ContextMode:  "auto",
	})
	if err != nil {
		t.Fatalf("PrepareRun(): %v", err)
	}

	gitContext, _ := compileContext["git_context"].(map[string]any)
	if gitContext == nil {
		t.Fatalf("compileContext[git_context] = %#v", compileContext["git_context"])
	}
	for _, key := range []string{"staged", "modified", "untracked"} {
		if _, ok := gitContext[key]; ok {
			t.Fatalf("git_context should preserve lean inspect shape and omit %q: %#v", key, gitContext)
		}
	}
}

func TestExecuteRunChain(t *testing.T) {
	now := time.Date(2026, 3, 18, 14, 0, 0, 0, time.UTC)
	store := openTestStore(t, now)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	workspace := schema.WorkspaceInfo{WorkspaceID: "ws_chain", WorkspaceRoot: "/tmp/ws_chain"}
	if err := store.EnsureWorkspace(ctx, workspace); err != nil {
		t.Fatalf("EnsureWorkspace(): %v", err)
	}
	run1 := &schema.RunRecord{
		RunID:         "run_1",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash1",
	}
	run2 := &schema.RunRecord{
		RunID:         "run_2",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		Provider:      schema.ProviderCodex,
		Mode:          schema.ModeInspect,
		RuleSet:       "base",
		RuntimeState:  schema.RuntimeQueued,
		TaskState:     schema.TaskInProgress,
		CreatedAt:     schema.NowRFC3339(now),
		UpdatedAt:     schema.NowRFC3339(now),
		PromptHash:    "hash2",
	}
	if err := store.UpsertRun(ctx, run1); err != nil {
		t.Fatalf("UpsertRun(run1): %v", err)
	}

	var warnings []string
	executeCalls := 0
	finalRun, err := ExecuteRunChain(ctx, store, run1, ChainDeps{
		LoadConfig: func(*schema.RunRecord) (schema.Config, error) {
			return schema.Config{}, nil
		},
		ExecutePreparedRun: func(ctx context.Context, s *storepkg.Store, _ schema.Config, run *schema.RunRecord) error {
			executeCalls++
			run.RuntimeState = schema.RuntimeCompleted
			if run.RunID == "run_2" {
				run.TaskState = schema.TaskDone
			} else {
				run.TaskState = schema.TaskRetryable
			}
			run.UpdatedAt = schema.NowRFC3339(now)
			return s.UpsertRun(ctx, run)
		},
		PrepareAutoContinue: func(ctx context.Context, s *storepkg.Store, target *schema.RunRecord) (*schema.RunRecord, []string, error) {
			if target.RunID != "run_1" {
				return nil, nil, nil
			}
			if err := s.UpsertRun(ctx, run2); err != nil {
				return nil, nil, err
			}
			return run2, []string{"follow-up scheduled"}, nil
		},
		Warn: func(line string) {
			warnings = append(warnings, line)
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRunChain(): %v", err)
	}
	if finalRun.RunID != "run_2" {
		t.Fatalf("finalRun = %+v", finalRun)
	}
	if executeCalls != 2 {
		t.Fatalf("executeCalls = %d", executeCalls)
	}
	if len(warnings) != 1 || warnings[0] != "follow-up scheduled" {
		t.Fatalf("warnings = %v", warnings)
	}
}
