package orxtr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
)

func StateRoot() (string, error) {
	if env := os.Getenv("ORXTR_STATE_ROOT"); env != "" {
		return env, nil
	}
	root, err := fsutil.StateRoot(osUserHomeDir)
	if err != nil {
		return "", Wrap(CodeInternal, "resolve user home dir", err)
	}
	return root, nil
}

// EnsureDir delegates to fsutil.EnsureDir with orxtr error wrapping.
func EnsureDir(path string, perm os.FileMode) error {
	if err := fsutil.EnsureDir(path, perm); err != nil {
		return Wrap(CodeInternal, "create directory", err)
	}
	return nil
}

// FileExists delegates to fsutil.FileExists.
func FileExists(path string) bool {
	return fsutil.FileExists(path)
}

// RealPath uses the shimmed filepathAbs for testability.
func RealPath(path string) (string, error) {
	resolved, err := fsutil.RealPathWith(path, filepathAbs, filepath.EvalSymlinks)
	if err != nil {
		return "", Wrap(CodeInternal, "resolve path", err)
	}
	return resolved, nil
}

// HashBytes delegates to fsutil.HashBytes.
func HashBytes(in []byte) string {
	return fsutil.HashBytes(in)
}

// WriteFileAtomic uses shimmed osCreateTemp/osRename for testability.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := fsutil.WriteFileAtomicWith(path, data, perm, EnsureDir, func(dir, pattern string) (fsutil.TempFile, error) {
		return osCreateTemp(dir, pattern)
	}, os.Remove, osRename); err != nil {
		return Wrap(CodeInternal, "write file atomically", err)
	}
	return nil
}

// WriteJSONAtomic marshals to JSON and writes atomically via shimmed WriteFileAtomic.
func WriteJSONAtomic(path string, value any, perm os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return Wrap(CodeInternal, "marshal json", err)
	}
	data = append(data, '\n')
	return WriteFileAtomic(path, data, perm)
}

// ReadJSON uses shimmed osReadFile for testability.
func ReadJSON(path string, out any) error {
	data, err := osReadFile(path)
	if err != nil {
		return Wrap(CodeInternal, "read json file", err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return Wrap(CodeInternal, "parse json file", err)
	}
	return nil
}

// FileLock is re-exported from fsutil.
type FileLock = fsutil.FileLock

// AcquireLock uses shimmed osOpenFile for testability.
func AcquireLock(path string) (*FileLock, error) {
	return acquireLock(path, syscall.LOCK_EX|syscall.LOCK_NB, true)
}

// AcquireLockBlocking uses shimmed osOpenFile for testability.
func AcquireLockBlocking(path string) (*FileLock, error) {
	return acquireLock(path, syscall.LOCK_EX, false)
}

func acquireLock(path string, how int, workspaceLock bool) (*FileLock, error) {
	lock, err := fsutil.AcquireLockWith(path, how, EnsureDir, func(name string, flag int, perm os.FileMode) (fsutil.LockFile, error) {
		return osOpenFile(name, flag, perm)
	}, syscall.Flock)
	if err == nil {
		return lock, nil
	}
	var lockErr *fsutil.LockError
	if !errors.As(err, &lockErr) {
		return nil, Wrap(CodeInternal, "acquire lock", err)
	}
	switch lockErr.Stage {
	case fsutil.LockStageEnsureDir:
		return nil, Wrap(CodeInternal, "create directory", lockErr.Err)
	case fsutil.LockStageOpenFile:
		return nil, Wrap(CodeInternal, "open lock file", lockErr.Err)
	case fsutil.LockStageFlock:
		if workspaceLock {
			return nil, Wrap(CodeWorkspaceLocked, "workspace is already running an active orxtr task", lockErr.Err)
		}
		return nil, Wrap(CodeInternal, "acquire run lock", lockErr.Err)
	case fsutil.LockStageCreate:
		return nil, Wrap(CodeInternal, "create lock handle", lockErr.Err)
	default:
		return nil, Wrap(CodeInternal, "acquire lock", lockErr.Err)
	}
}

// PIDAlive delegates to fsutil.PIDAlive.
func PIDAlive(pid int) bool {
	return fsutil.PIDAlive(pid)
}

// ChildExitedNoHang delegates to fsutil.ChildExitedNoHang.
func ChildExitedNoHang(pid int) (bool, error) {
	return fsutil.ChildExitedNoHang(pid)
}
