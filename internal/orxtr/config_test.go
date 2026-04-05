package orxtr

import (
	"os"
	"path/filepath"
	"testing"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func writeRunMissionSnapshotFromPath(t *testing.T, run *RunRecord, missionPath string) {
	t.Helper()
	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()
	snapshot, err := missionpkg.Load(missionPath)
	if err != nil {
		t.Fatalf("Load(mission): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(store.PathsForRun(run).MissionJSON, snapshot); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}
}

func TestLoadConfigMergesGlobalWorkspaceLocalAndOverrides(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	globalConfig := []byte(`
default_rule_set = "global"

[execution_policy]
allow_outside_git = true

[providers.codex]
model = "global-model"

[providers.claude]
model = "claude-global"

[ui]
verbose_provider_stderr = false
notify_level = "default"
`)
	workspaceConfig := []byte(`
default_rule_set = "shared"

[execution_policy]
allow_outside_git = true

[providers.codex]
model = "workspace-model"

[providers.claude]
model = "claude-workspace"

[ui]
verbose_provider_stderr = true
notify_command = "echo notify"
`)
	localConfig := []byte(`
[execution_policy]
allow_outside_git = true

[providers.codex]
model = "local-model"

[providers.claude]
model = "claude-local"
`)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(stateRoot, "config.toml")), 0o700); err != nil {
		t.Fatalf("mkdir state root: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), globalConfig, 0o600); err != nil {
		t.Fatalf("write global config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), workspaceConfig, 0o600); err != nil {
		t.Fatalf("write workspace config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "local.toml"), localConfig, 0o600); err != nil {
		t.Fatalf("write local config: %v", err)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{
		Model: "cli-model",
	})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}

	if cfg.DefaultRuleSet != "shared" {
		t.Fatalf("DefaultRuleSet = %q, want shared", cfg.DefaultRuleSet)
	}
	if cfg.Providers.Codex.Model != "cli-model" {
		t.Fatalf("Providers.Codex.Model = %q, want cli-model", cfg.Providers.Codex.Model)
	}
	if cfg.Providers.Claude.Model != "claude-local" {
		t.Fatalf("Providers.Claude.Model = %q, want claude-local", cfg.Providers.Claude.Model)
	}
	if !cfg.ExecutionPolicy.AllowOutsideGit {
		t.Fatalf("ExecutionPolicy.AllowOutsideGit = false, want true from config")
	}
	if !cfg.UI.VerboseProviderStderr {
		t.Fatalf("VerboseProviderStderr = false, want true from workspace config")
	}
	if cfg.UI.NotifyLevel != "default" || cfg.UI.NotifyCommand != "echo notify" {
		t.Fatalf("UI notify config = %#v", cfg.UI)
	}
}

func TestLoadConfigAdditionalBranches(t *testing.T) {
	t.Run("state root failure", func(t *testing.T) {
		origHomeDir := osUserHomeDir
		defer func() { osUserHomeDir = origHomeDir }()
		osUserHomeDir = func() (string, error) { return "", os.ErrPermission }
		if _, err := LoadConfig("", ConfigOverrides{}); ErrorCode(err) != CodeInternal {
			t.Fatalf("LoadConfig(state root fail) code = %q, want %q", ErrorCode(err), CodeInternal)
		}
	})

	t.Run("verbose override applied", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		cfg, err := LoadConfig("", ConfigOverrides{VerboseProvider: boolPtr(true)})
		if err != nil {
			t.Fatalf("LoadConfig(verbose override): %v", err)
		}
		if !cfg.UI.VerboseProviderStderr {
			t.Fatal("VerboseProviderStderr = false, want true from override")
		}
	})
}

func TestLoadRunConfigAppliesMissionEvaluatorOverride(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[evaluator]
enabled = false
provider = "codex"
`), 0o600); err != nil {
		t.Fatalf("write workspace config: %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionData := []byte(`
goal = "Mission evaluator override"

[evaluator]
enabled = true
provider = "claude"
`)
	if err := os.WriteFile(missionPath, missionData, 0o600); err != nil {
		t.Fatalf("write mission: %v", err)
	}

	run := &RunRecord{
		RunID:         "run_test",
		WorkspaceID:   "ws_test",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   missionPath,
		MissionHash:   missionpkg.ContentHash(missionData),
	}
	writeRunMissionSnapshotFromPath(t, run, missionPath)
	cfg, err := loadRunConfig(run)
	if err != nil {
		t.Fatalf("loadRunConfig(): %v", err)
	}
	if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != ProviderClaude {
		t.Fatalf("cfg.Evaluator = %#v", cfg.Evaluator)
	}
}

func TestLoadRunConfigDefaultsMissionEvaluatorToRunProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionData := []byte(`
goal = "Mission default evaluator"
tasks = ["implement"]
done_criteria = ["done"]
`)
	if err := os.WriteFile(missionPath, missionData, 0o600); err != nil {
		t.Fatalf("write mission: %v", err)
	}

	run := &RunRecord{
		RunID:         "run_default_eval",
		WorkspaceID:   "ws_test",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderClaude,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   missionPath,
		MissionHash:   missionpkg.ContentHash(missionData),
	}
	writeRunMissionSnapshotFromPath(t, run, missionPath)
	cfg, err := loadRunConfig(run)
	if err != nil {
		t.Fatalf("loadRunConfig(): %v", err)
	}
	if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != ProviderClaude {
		t.Fatalf("cfg.Evaluator = %#v", cfg.Evaluator)
	}
}

func TestLoadRunConfigIgnoresLegacyWorkspaceEvaluatorDisable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(`
[evaluator]
enabled = false
provider = "codex"
`), 0o600); err != nil {
		t.Fatalf("write workspace config: %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionData := []byte(`
goal = "Mission default evaluator"
tasks = ["implement"]
done_criteria = ["done"]
`)
	if err := os.WriteFile(missionPath, missionData, 0o600); err != nil {
		t.Fatalf("write mission: %v", err)
	}

	run := &RunRecord{
		RunID:         "run_explicit_disable",
		WorkspaceID:   "ws_test",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderClaude,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   missionPath,
		MissionHash:   missionpkg.ContentHash(missionData),
	}
	writeRunMissionSnapshotFromPath(t, run, missionPath)
	cfg, err := loadRunConfig(run)
	if err != nil {
		t.Fatalf("loadRunConfig(): %v", err)
	}
	if !cfg.Evaluator.Enabled {
		t.Fatalf("cfg.Evaluator = %#v, want enabled", cfg.Evaluator)
	}
	if cfg.Evaluator.Provider != ProviderCodex {
		t.Fatalf("cfg.Evaluator.Provider = %q, want %q", cfg.Evaluator.Provider, ProviderCodex)
	}
}

func TestLoadRunConfigSupportsMissionEvaluatorOptOuts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	t.Run("legacy top-level disable is ignored", func(t *testing.T) {
		missionPath := filepath.Join(workspaceRoot, "mission-disabled.toml")
		missionData := []byte(`
goal = "Mission evaluator disabled"

[evaluator]
enabled = false
`)
		if err := os.WriteFile(missionPath, missionData, 0o600); err != nil {
			t.Fatalf("write mission: %v", err)
		}

		run := &RunRecord{
			RunID:         "run_disabled_eval",
			WorkspaceID:   "ws_test",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderClaude,
			Mode:          ModeInspect,
			RuleSet:       "base",
			MissionPath:   missionPath,
			MissionHash:   missionpkg.ContentHash(missionData),
		}
		writeRunMissionSnapshotFromPath(t, run, missionPath)
		cfg, err := loadRunConfig(run)
		if err != nil {
			t.Fatalf("loadRunConfig(): %v", err)
		}
		if !cfg.Evaluator.Enabled {
			t.Fatalf("cfg.Evaluator = %#v, want enabled", cfg.Evaluator)
		}
	})

	t.Run("post-run toggle opt out", func(t *testing.T) {
		missionPath := filepath.Join(workspaceRoot, "mission-post-run-off.toml")
		missionData := []byte(`
goal = "Mission evaluator post-run opt out"

[evaluator.post_run]
enabled = false
`)
		if err := os.WriteFile(missionPath, missionData, 0o600); err != nil {
			t.Fatalf("write mission: %v", err)
		}

		run := &RunRecord{
			RunID:         "run_post_run_off",
			WorkspaceID:   "ws_test",
			WorkspaceRoot: workspaceRoot,
			InvocationCWD: workspaceRoot,
			Provider:      ProviderClaude,
			Mode:          ModeInspect,
			RuleSet:       "base",
			MissionPath:   missionPath,
			MissionHash:   missionpkg.ContentHash(missionData),
		}
		writeRunMissionSnapshotFromPath(t, run, missionPath)
		cfg, err := loadRunConfig(run)
		if err != nil {
			t.Fatalf("loadRunConfig(): %v", err)
		}
		if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != ProviderClaude {
			t.Fatalf("cfg.Evaluator = %#v", cfg.Evaluator)
		}
		if cfg.Evaluator.PostRun.Enabled {
			t.Fatalf("cfg.Evaluator.PostRun.Enabled = true, want false")
		}
		if !cfg.Evaluator.PhaseCompletion.Enabled || !cfg.Evaluator.GateTriage.Enabled {
			t.Fatalf("cfg.Evaluator toggles = %#v", cfg.Evaluator)
		}
	})
}

func TestLoadRunConfigPrefersWorkspaceRuntimeMissionSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	missionData := []byte(`
goal = "Mission file without evaluator override"
tasks = ["implement"]
done_criteria = ["done"]
`)
	if err := os.WriteFile(missionPath, missionData, 0o600); err != nil {
		t.Fatalf("write mission: %v", err)
	}

	run := &RunRecord{
		RunID:         "run_runtime_snapshot_eval",
		WorkspaceID:   "ws_test",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		MissionPath:   missionPath,
		MissionHash:   missionpkg.ContentHash(missionData),
		MissionRunID:  "mr_runtime_snapshot_eval",
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()
	enabled := true
	codexProvider := ProviderCodex
	claudeProvider := ProviderClaude

	if err := missionpkg.WriteMissionSnapshot(store.PathsForRun(run).MissionJSON, &Mission{
		Goal: "stale state-root mission snapshot",
		Evaluator: &schema.EvaluatorConfigOverride{
			Enabled:  &enabled,
			Provider: &codexProvider,
		},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(state-root): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshotWithDeps(missionpkg.WorkspaceMissionSnapshotPath(workspaceRoot, run.MissionRunID), &Mission{
		Goal: "runtime snapshot mission override",
		Evaluator: &schema.EvaluatorConfigOverride{
			Enabled:  &enabled,
			Provider: &claudeProvider,
		},
	}, missionpkg.ArtifactDeps{}); err != nil {
		t.Fatalf("WriteMissionSnapshotWithDeps(runtime): %v", err)
	}

	cfg, err := loadRunConfig(run)
	if err != nil {
		t.Fatalf("loadRunConfig(): %v", err)
	}
	if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != ProviderClaude {
		t.Fatalf("cfg.Evaluator = %#v", cfg.Evaluator)
	}
}
