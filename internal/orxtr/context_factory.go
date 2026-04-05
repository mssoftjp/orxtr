package orxtr

import (
	"os"

	contextx "github.com/mssoftjp/orxtr/internal/contextx"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

func contextCollector() *contextx.Collector {
	return contextx.New(contextx.Dependencies{
		FileExists:      func(p string) bool { return FileExists(p) },
		RealPath:        func(p string) (string, error) { return RealPath(p) },
		ReadFile:        func(p string) ([]byte, error) { return osReadFile(p) },
		ReadJSON:        func(p string, v any) error { return ReadJSON(p, v) },
		WriteJSONAtomic: func(p string, v any, m os.FileMode) error { return WriteJSONAtomic(p, v, m) },
		ExecCommand:     execCommand,
		StateRoot:       StateRoot,
		EnsureDir:       func(p string, m os.FileMode) error { return EnsureDir(p, m) },
		GitRoot:         workspacepkg.GitRoot,
	})
}
