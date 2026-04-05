package attach

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/appserver"
	configx "github.com/mssoftjp/orxtr/internal/configx"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/execution"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestPrepareRequiresSessionID(t *testing.T) {
	if _, _, err := Prepare(context.Background(), Options{}, PrepareDeps{}, nil); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("Prepare(missing session) code = %q, want %q", errs.Code(err), errs.CodeConfigInvalid)
	}
}

func TestPrepareRequiresMode(t *testing.T) {
	if _, _, err := Prepare(context.Background(), Options{SessionID: "session-1"}, PrepareDeps{}, nil); errs.Code(err) != errs.CodeConfigInvalid {
		t.Fatalf("Prepare(missing mode) code = %q, want %q", errs.Code(err), errs.CodeConfigInvalid)
	}
}

func TestPrepareRequiresDeps(t *testing.T) {
	if _, _, err := Prepare(context.Background(), Options{SessionID: "session-1", Mode: schema.ModeInspect}, PrepareDeps{}, nil); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("Prepare(missing deps) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
}

func TestPrepareSuccess(t *testing.T) {
	now := time.Date(2026, 3, 19, 7, 0, 0, 0, time.UTC)
	store := openAttachTestStore(t, now)
	defer func() { _ = store.Close() }()

	bootstrap := schema.WorkspaceInfo{
		WorkspaceRoot: filepath.Join(t.TempDir(), "bootstrap"),
		InvocationCWD: filepath.Join(t.TempDir(), "bootstrap"),
		WorkspaceID:   "ws_bootstrap",
	}
	threadRoot := filepath.Join(t.TempDir(), "thread-workspace")
	if err := os.MkdirAll(threadRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(threadRoot): %v", err)
	}

	loadCount := 0
	var prepared execution.PrepareInput
	run, warnings, err := Prepare(context.Background(), Options{
		SessionID:       "session-1",
		ProviderName:    schema.ProviderCodex,
		Mode:            schema.ModeInspect,
		AllowOutsideGit: boolPtrAttach(true),
		AutoContinue:    boolPtrAttach(true),
		MaxAutoContinue: 2,
	}, PrepareDeps{
		OsGetwd: func() (string, error) { return bootstrap.WorkspaceRoot, nil },
		LoadConfig: func(string, configx.Overrides) (schema.Config, error) {
			loadCount++
			cfg := configx.Default()
			cfg.DefaultProvider = schema.ProviderCodex
			cfg.DefaultRuleSet = "base"
			cfg.ContextMode = "full"
			cfg.RetentionDays = 1
			cfg.ExecutionPolicy.AllowOutsideGit = true
			cfg.Providers.Codex.Model = "gpt-attach"
			return cfg, nil
		},
		ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return bootstrap, nil },
		ResolveWorkspace: func(string, bool) (schema.WorkspaceInfo, error) {
			t.Fatal("ResolveWorkspace should not be called when thread validation succeeds")
			return schema.WorkspaceInfo{}, nil
		},
		OpenStore:     func() (*storepkg.Store, error) { return store, nil },
		ProviderModel: func(schema.Config, string) string { return "gpt-attach" },
		ProviderEffort: func(schema.Config, string) string {
			return "xhigh"
		},
		PrepareRun: func(ctx context.Context, s *storepkg.Store, cfg schema.Config, workspace schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
			prepared = input
			run := &schema.RunRecord{
				RunID:               "run_attach_prepare",
				WorkspaceID:         workspace.WorkspaceID,
				WorkspaceRoot:       workspace.WorkspaceRoot,
				InvocationCWD:       workspace.InvocationCWD,
				Provider:            input.ProviderName,
				ProviderSessionID:   input.ContinueSessionID,
				Mode:                input.Mode,
				RuleSet:             input.RuleSet,
				Model:               input.Model,
				AutoContinue:        input.AutoContinue,
				AutoContinueLimit:   input.AutoContinueLimit,
				AutoContinueAttempt: input.AutoContinueAttempt,
				RuntimeState:        schema.RuntimeQueued,
				TaskState:           schema.TaskInProgress,
				CreatedAt:           schema.NowRFC3339(now),
				UpdatedAt:           schema.NowRFC3339(now),
				PromptHash:          "hash_attach_prepare",
			}
			createAttachedPreparedRun(t, s, run)
			return run, []string{"prepare warning"}, nil
		},
		Finalize: func(ctx context.Context, s *storepkg.Store, run *schema.RunRecord, thread *appserver.Thread) error {
			run.RuntimeState = schema.RuntimeCompleted
			run.TaskState = schema.TaskRetryable
			run.UpdatedAt = schema.NowRFC3339(now.Add(time.Second))
			run.EndedAt = run.UpdatedAt
			run.Result = &schema.ProviderResult{TaskState: schema.TaskRetryable, SummaryMD: "attached", NextAction: "continue", Questions: []string{}, Warnings: []string{}}
			return s.UpsertRun(ctx, run)
		},
	}, func(schema.Config, string) (appserver.Client, error) {
		return &mockClient{thread: &appserver.Thread{ID: "thread-1", CWD: threadRoot, Name: "attached"}}, nil
	})
	if err != nil {
		t.Fatalf("Prepare(): %v", err)
	}
	if loadCount != 3 {
		t.Fatalf("LoadConfig calls = %d, want 3", loadCount)
	}
	if run == nil || run.RunID != "run_attach_prepare" || run.RuntimeState != schema.RuntimeCompleted {
		t.Fatalf("run = %+v", run)
	}
	if len(warnings) != 1 || warnings[0] != "prepare warning" {
		t.Fatalf("warnings = %v", warnings)
	}
	if prepared.ContinueSessionID != "session-1" || !prepared.AutoContinue || prepared.AutoContinueLimit != 2 {
		t.Fatalf("prepared input = %+v", prepared)
	}
	if prepared.Model != "gpt-attach" || prepared.Effort != "xhigh" || prepared.ProviderName != schema.ProviderCodex {
		t.Fatalf("prepared input = %+v", prepared)
	}
}

func TestPrepareBranches(t *testing.T) {
	t.Run("cwd resolution failure", func(t *testing.T) {
		_, _, err := Prepare(context.Background(), Options{SessionID: "session-1", Mode: schema.ModeInspect}, PrepareDeps{
			OsGetwd: func() (string, error) { return "", errors.New("cwd failed") },
			LoadConfig: func(string, configx.Overrides) (schema.Config, error) {
				return configx.Default(), nil
			},
			ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
			ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return schema.WorkspaceInfo{}, nil },
			OpenStore:            func() (*storepkg.Store, error) { return nil, nil },
			ProviderModel:        func(schema.Config, string) string { return "" },
			ProviderEffort:       func(schema.Config, string) string { return "" },
			PrepareRun: func(context.Context, *storepkg.Store, schema.Config, schema.WorkspaceInfo, execution.PrepareInput) (*schema.RunRecord, []string, error) {
				return nil, nil, nil
			},
			Finalize: func(context.Context, *storepkg.Store, *schema.RunRecord, *appserver.Thread) error { return nil },
		}, nil)
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("Prepare(cwd fail) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("finalize failure preserves warnings", func(t *testing.T) {
		now := time.Date(2026, 3, 19, 7, 30, 0, 0, time.UTC)
		store := openAttachTestStore(t, now)
		defer func() { _ = store.Close() }()

		bootstrap := schema.WorkspaceInfo{
			WorkspaceRoot: filepath.Join(t.TempDir(), "bootstrap"),
			InvocationCWD: filepath.Join(t.TempDir(), "bootstrap"),
			WorkspaceID:   "ws_bootstrap_fail",
		}
		workspace := schema.WorkspaceInfo{
			WorkspaceRoot: filepath.Join(t.TempDir(), "workspace"),
			InvocationCWD: filepath.Join(t.TempDir(), "workspace"),
			WorkspaceID:   "ws_attach_fail",
		}
		if err := os.MkdirAll(workspace.WorkspaceRoot, 0o700); err != nil {
			t.Fatalf("MkdirAll(workspace): %v", err)
		}

		_, warnings, err := Prepare(context.Background(), Options{
			SessionID:       "session-2",
			ProviderName:    schema.ProviderClaude,
			Mode:            schema.ModeInspect,
			AllowOutsideGit: boolPtrAttach(true),
		}, PrepareDeps{
			OsGetwd: func() (string, error) { return bootstrap.WorkspaceRoot, nil },
			LoadConfig: func(string, configx.Overrides) (schema.Config, error) {
				cfg := configx.Default()
				cfg.DefaultProvider = schema.ProviderClaude
				cfg.DefaultRuleSet = "base"
				cfg.ContextMode = "full"
				cfg.ExecutionPolicy.AllowOutsideGit = true
				return cfg, nil
			},
			ResolveInitWorkspace: func(string) (schema.WorkspaceInfo, error) { return bootstrap, nil },
			ResolveWorkspace:     func(string, bool) (schema.WorkspaceInfo, error) { return workspace, nil },
			OpenStore:            func() (*storepkg.Store, error) { return store, nil },
			ProviderModel:        func(schema.Config, string) string { return "" },
			ProviderEffort:       func(schema.Config, string) string { return "" },
			PrepareRun: func(ctx context.Context, s *storepkg.Store, cfg schema.Config, workspace schema.WorkspaceInfo, input execution.PrepareInput) (*schema.RunRecord, []string, error) {
				run := &schema.RunRecord{
					RunID:         "run_attach_prepare_fail",
					WorkspaceID:   workspace.WorkspaceID,
					WorkspaceRoot: workspace.WorkspaceRoot,
					InvocationCWD: workspace.InvocationCWD,
					Provider:      input.ProviderName,
					Mode:          input.Mode,
					RuleSet:       input.RuleSet,
					RuntimeState:  schema.RuntimeQueued,
					TaskState:     schema.TaskInProgress,
					CreatedAt:     schema.NowRFC3339(now),
					UpdatedAt:     schema.NowRFC3339(now),
					PromptHash:    "hash_attach_prepare_fail",
				}
				createAttachedPreparedRun(t, s, run)
				return run, []string{"warn one"}, nil
			},
			Finalize: func(context.Context, *storepkg.Store, *schema.RunRecord, *appserver.Thread) error {
				return errors.New("finalize failed")
			},
		}, nil)
		if err == nil {
			t.Fatal("Prepare(finalize fail) error = nil, want failure")
		}
		if len(warnings) != 1 || warnings[0] != "warn one" {
			t.Fatalf("warnings = %v", warnings)
		}
	})
}

func boolPtrAttach(value bool) *bool {
	return &value
}
