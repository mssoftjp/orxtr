package attach

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type unsupportedClient struct{}

func (unsupportedClient) ReadThread(context.Context, string) (*appserver.Thread, error) {
	return nil, errs.Wrap(errs.CodeProviderUnsupported, "unsupported", nil)
}
func (unsupportedClient) ListThreads(context.Context, appserver.ThreadListParams) ([]appserver.Thread, string, error) {
	return nil, "", nil
}
func (unsupportedClient) Close() error { return nil }

func TestResolveSessionAdditionalBranches(t *testing.T) {
	fallback := schema.WorkspaceInfo{WorkspaceRoot: "/fallback"}

	t.Run("provider unsupported warning", func(t *testing.T) {
		info, err := ResolveSession(context.Background(), schema.Config{}, schema.ProviderCodex, "session-1", true, fallback, func(schema.Config, string) (appserver.Client, error) {
			return unsupportedClient{}, nil
		})
		if err != nil {
			t.Fatalf("ResolveSession(unsupported): %v", err)
		}
		if len(info.Warnings) == 0 || info.Workspace.WorkspaceRoot != fallback.WorkspaceRoot {
			t.Fatalf("info = %+v", info)
		}
	})

	t.Run("workspace resolve success", func(t *testing.T) {
		root := t.TempDir()
		info, err := ResolveSession(context.Background(), schema.Config{}, schema.ProviderCodex, "session-2", true, fallback, func(schema.Config, string) (appserver.Client, error) {
			return &mockClient{thread: &appserver.Thread{CWD: root, Name: "attached"}}, nil
		})
		if err != nil {
			t.Fatalf("ResolveSession(success): %v", err)
		}
		if info.Thread == nil || info.Thread.Name != "attached" {
			t.Fatalf("thread = %+v", info.Thread)
		}
		if info.Workspace.WorkspaceRoot == fallback.WorkspaceRoot || info.Workspace.InvocationCWD == "" {
			t.Fatalf("workspace = %+v", info.Workspace)
		}
		if info.Thread.CWD != info.Workspace.InvocationCWD {
			t.Fatalf("thread cwd = %q workspace cwd = %q", info.Thread.CWD, info.Workspace.InvocationCWD)
		}
	})

	t.Run("workspace resolve error", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "non-git")
		info, err := ResolveSession(context.Background(), schema.Config{}, schema.ProviderCodex, "session-3", false, fallback, func(schema.Config, string) (appserver.Client, error) {
			return &mockClient{thread: &appserver.Thread{CWD: root}}, nil
		})
		if err == nil {
			t.Fatal("ResolveSession(workspace error) error = nil, want failure")
		}
		if info.Workspace.WorkspaceRoot != fallback.WorkspaceRoot {
			t.Fatalf("info = %+v", info)
		}
	})
}
