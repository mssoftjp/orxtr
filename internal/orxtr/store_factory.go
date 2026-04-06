package orxtr

import (
	"os"
	"time"

	eventlog "github.com/mssoftjp/orxtr/internal/eventlog"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

// Store is an alias for store.Store so that existing code in this package
// (and white-box tests) can refer to it without a package qualifier.
// This alias will be removed once tests move to internal/store/ (step 7).
type Store = storepkg.Store

func openStore() (*storepkg.Store, error) {
	stateRoot, err := StateRoot()
	if err != nil {
		return nil, err
	}
	return storepkg.Open(stateRoot, storeDeps())
}

func storeDeps() storepkg.Dependencies {
	// Start from DefaultDependencies (which uses fsutil directly),
	// then override fields that need shim indirection for testability.
	deps := storepkg.DefaultDependencies()

	// File operations: use shimmed versions so tests can intercept.
	deps.EnsureDir = func(p string, m os.FileMode) error { return EnsureDir(p, m) }
	deps.WriteFileAtomic = func(p string, d []byte, m os.FileMode) error { return WriteFileAtomic(p, d, m) }
	deps.WriteJSONAtomic = func(p string, v any, m os.FileMode) error { return WriteJSONAtomic(p, v, m) }
	deps.ReadJSON = func(p string, v any) error { return ReadJSON(p, v) }
	deps.AcquireLock = func(path string) (storepkg.Lock, error) { return AcquireLock(path) }
	deps.AcquireLockBlocking = func(path string) (storepkg.Lock, error) { return AcquireLockBlocking(path) }

	// Domain-specific dependencies.
	deps.WriteGitSnapshot = func(p string, s *schema.GitSnapshot) error {
		return contextCollector().WriteGitSnapshot(p, s)
	}
	deps.StructuredResultSchema = StructuredResultSchema
	deps.OpenEventWriter = func(path string, perm os.FileMode) eventlog.Writer {
		return eventlog.NewJSONLFileWriterWithOpener(path, perm, osOpenFile)
	}

	// Shimmed infrastructure.
	deps.Now = func() time.Time { return timeNow() }
	return deps
}

func pidAliveNullable(value *int) bool {
	return storepkg.PIDAliveNullable(value, PIDAlive)
}

func isExpiredTerminalRun(run *RunRecord, cutoff time.Time) bool {
	return storepkg.IsExpiredTerminalRun(run, cutoff)
}
