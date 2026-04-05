package orxtr

import (
	"os"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func hookManager() *hookpkg.Manager {
	coll := contextCollector()
	return hookpkg.New(hookpkg.Dependencies{
		StateRoot:       StateRoot,
		EnsureDir:       func(p string, m os.FileMode) error { return EnsureDir(p, m) },
		WriteFileAtomic: func(p string, d []byte, m os.FileMode) error { return WriteFileAtomic(p, d, m) },
		WriteJSONAtomic: func(p string, v any, m os.FileMode) error { return WriteJSONAtomic(p, v, m) },
		FileExists:      func(p string) bool { return FileExists(p) },
		RealPath:        func(p string) (string, error) { return RealPath(p) },
		ReadJSON:        func(p string, v any) error { return ReadJSON(p, v) },
		OsExecutable:    func() (string, error) { return osExecutable() },
		OsUserHomeDir:   func() (string, error) { return osUserHomeDir() },
		OsReadFile:      func(p string) ([]byte, error) { return osReadFile(p) },
		OsOpenFile:      func(n string, f int, m os.FileMode) (*os.File, error) { return osOpenFile(n, f, m) },
		OsRemove:        func(p string) error { return os.Remove(p) },
		ResolveWorkspace: func(cwd string, allowOutsideGit bool) (schema.WorkspaceInfo, error) {
			return ResolveWorkspace(cwd, allowOutsideGit)
		},
		EnsureWorkspaceRuntimeDirs: func(workspaceID string) (string, string, error) {
			return coll.EnsureWorkspaceRuntimeDirs(workspaceID)
		},
		ResolveRules: func(g, w, r string, c []string) ([]hookpkg.RuleFragment, error) {
			return rulepkg.ResolveRules(g, w, r, c)
		},
		RenderRules: func(f []hookpkg.RuleFragment) string {
			return rulepkg.RenderRules(f)
		},
	})
}
