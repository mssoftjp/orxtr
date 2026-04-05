package fsutil

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

type tempFile interface {
	Name() string
	Write([]byte) (int, error)
	Chmod(os.FileMode) error
	Close() error
}

type TempFile = tempFile

// StateRoot returns the default orxtr state root underneath the user's home
// directory. A nil resolver defaults to os.UserHomeDir.
func StateRoot(userHomeDir func() (string, error)) (string, error) {
	if userHomeDir == nil {
		userHomeDir = os.UserHomeDir
	}
	base, err := userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, ".orxtr"), nil
}

// EnsureDir creates a directory and all parents with the given permissions.
func EnsureDir(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

// FileExists reports whether the named file exists.
func FileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// RealPath resolves path to an absolute path, following symlinks.
// If the path does not exist, the absolute path is returned without error.
func RealPath(path string) (string, error) {
	return RealPathWith(path, filepath.Abs, filepath.EvalSymlinks)
}

// RealPathWith resolves path using injected path functions.
func RealPathWith(path string, abs func(string) (string, error), evalSymlinks func(string) (string, error)) (string, error) {
	if abs == nil {
		abs = filepath.Abs
	}
	if evalSymlinks == nil {
		evalSymlinks = filepath.EvalSymlinks
	}
	absolute, err := abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := evalSymlinks(absolute)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			resolvedParent, suffix, parentErr := resolveExistingParentPath(absolute, evalSymlinks)
			if parentErr != nil {
				return "", parentErr
			}
			if resolvedParent == "" {
				return absolute, nil
			}
			if suffix == "" {
				return resolvedParent, nil
			}
			return filepath.Join(resolvedParent, suffix), nil
		}
		return "", err
	}
	return resolved, nil
}

func resolveExistingParentPath(path string, evalSymlinks func(string) (string, error)) (string, string, error) {
	current := filepath.Clean(path)
	suffixParts := []string{}
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return "", "", nil
		}
		suffixParts = append([]string{filepath.Base(current)}, suffixParts...)
		resolvedParent, err := evalSymlinks(parent)
		if err == nil {
			return resolvedParent, filepath.Join(suffixParts...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", "", err
		}
		current = parent
	}
}

// HashBytes returns the hex-encoded SHA-256 hash of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// WriteFileAtomic writes data to path atomically via a temporary file + rename.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return WriteFileAtomicWith(path, data, perm, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return os.CreateTemp(dir, pattern)
	}, os.Remove, os.Rename)
}

// WriteFileAtomicWith writes data atomically using injected filesystem
// functions.
func WriteFileAtomicWith(path string, data []byte, perm os.FileMode, ensureDir func(string, os.FileMode) error, createTemp func(string, string) (tempFile, error), remove func(string) error, rename func(string, string) error) error {
	if ensureDir == nil {
		ensureDir = EnsureDir
	}
	if createTemp == nil {
		createTemp = func(dir, pattern string) (tempFile, error) { return os.CreateTemp(dir, pattern) }
	}
	if remove == nil {
		remove = os.Remove
	}
	if rename == nil {
		rename = os.Rename
	}
	if err := ensureDir(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := createTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return rename(tmpName, path)
}

// WriteJSONAtomic marshals value as indented JSON and writes it atomically.
func WriteJSONAtomic(path string, value any, perm os.FileMode) error {
	return WriteJSONAtomicWith(path, value, perm, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return os.CreateTemp(dir, pattern)
	}, os.Remove, os.Rename)
}

// WriteJSONAtomicWith marshals JSON and writes it atomically using injected
// filesystem functions.
func WriteJSONAtomicWith(path string, value any, perm os.FileMode, ensureDir func(string, os.FileMode) error, createTemp func(string, string) (tempFile, error), remove func(string) error, rename func(string, string) error) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return WriteFileAtomicWith(path, data, perm, ensureDir, createTemp, remove, rename)
}

// ReadJSON reads a JSON file and unmarshals it into out.
func ReadJSON(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// lockFile is the minimal interface needed from *os.File for locking.
type lockFile interface {
	Fd() uintptr
	Truncate(size int64) error
	Seek(offset int64, whence int) (int64, error)
	WriteString(s string) (int, error)
	Close() error
}

type LockFile = lockFile

// FileLock is an exclusive file-based lock using flock(2).
type FileLock struct {
	file lockFile
}

type LockErrorStage string

const (
	LockStageEnsureDir LockErrorStage = "ensure_dir"
	LockStageOpenFile  LockErrorStage = "open_file"
	LockStageFlock     LockErrorStage = "flock"
	LockStageCreate    LockErrorStage = "create_lock"
)

// LockError reports which stage of lock acquisition failed.
type LockError struct {
	Stage LockErrorStage
	Err   error
}

func (e *LockError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *LockError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// NewFileLock creates a FileLock from an already-locked file.
// The caller must have already acquired the flock.
func NewFileLock(file lockFile) (*FileLock, error) {
	return &FileLock{file: file}, nil
}

// AcquireLock acquires a non-blocking exclusive lock on the given path.
// Returns an error if the lock is already held.
func AcquireLock(path string) (*FileLock, error) {
	return AcquireLockWith(path, syscall.LOCK_EX|syscall.LOCK_NB, EnsureDir, func(name string, flag int, perm os.FileMode) (lockFile, error) {
		return os.OpenFile(name, flag, perm)
	}, syscall.Flock)
}

// AcquireLockBlocking acquires a blocking exclusive lock on the given path.
func AcquireLockBlocking(path string) (*FileLock, error) {
	return AcquireLockWith(path, syscall.LOCK_EX, EnsureDir, func(name string, flag int, perm os.FileMode) (lockFile, error) {
		return os.OpenFile(name, flag, perm)
	}, syscall.Flock)
}

// AcquireLockWith acquires an exclusive lock using injected filesystem and
// flock functions.
func AcquireLockWith(path string, how int, ensureDir func(string, os.FileMode) error, openFile func(string, int, os.FileMode) (lockFile, error), flock func(int, int) error) (*FileLock, error) {
	if ensureDir == nil {
		ensureDir = EnsureDir
	}
	if openFile == nil {
		openFile = func(name string, flag int, perm os.FileMode) (lockFile, error) {
			return os.OpenFile(name, flag, perm)
		}
	}
	if flock == nil {
		flock = syscall.Flock
	}
	if err := ensureDir(filepath.Dir(path), 0o700); err != nil {
		return nil, &LockError{Stage: LockStageEnsureDir, Err: err}
	}
	file, err := openFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, &LockError{Stage: LockStageOpenFile, Err: err}
	}
	if err := flock(int(file.Fd()), how); err != nil {
		_ = file.Close()
		return nil, &LockError{Stage: LockStageFlock, Err: err}
	}
	lock, err := NewFileLock(file)
	if err != nil {
		_ = file.Close()
		return nil, &LockError{Stage: LockStageCreate, Err: err}
	}
	return lock, nil
}

// WritePID writes the given PID to the lock file.
func (l *FileLock) WritePID(pid int) error {
	if l == nil || l.file == nil {
		return nil
	}
	if err := l.file.Truncate(0); err != nil {
		return err
	}
	if _, err := l.file.Seek(0, 0); err != nil {
		return err
	}
	_, err := l.file.WriteString(strconv.Itoa(pid))
	return err
}

// Close releases the lock and closes the underlying file.
func (l *FileLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	defer func() { l.file = nil }()
	if err := syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN); err != nil {
		_ = l.file.Close()
		return err
	}
	return l.file.Close()
}

// CloseUnderlying closes the underlying file without releasing the flock.
// This is useful in tests to simulate a broken lock state.
func (l *FileLock) CloseUnderlying() error {
	if l == nil || l.file == nil {
		return nil
	}
	return l.file.Close()
}

// ClearFile sets the internal file handle to nil.
// This is useful in tests to simulate a nil lock state.
func (l *FileLock) ClearFile() {
	if l != nil {
		l.file = nil
	}
}

// PIDAlive reports whether the given process is still running.
// For child processes of the current process, it uses wait4(WNOHANG) first so
// exited-but-unreaped children are not treated as live.
func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	knownChild, exited, err := childStateNoHang(pid)
	switch {
	case err != nil:
		return false
	case knownChild:
		return !exited
	}
	return syscall.Kill(pid, 0) == nil
}

// ChildExitedNoHang reports whether the given child process has already exited.
// It uses wait4 with WNOHANG so callers can distinguish a live child from a
// zombie that would still satisfy kill(pid, 0). If pid is not a waitable child
// of the current process, it returns false with no error.
func ChildExitedNoHang(pid int) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	knownChild, exited, err := childStateNoHang(pid)
	if err != nil {
		return false, err
	}
	if !knownChild {
		return false, nil
	}
	return exited, nil
}

func childStateNoHang(pid int) (knownChild bool, exited bool, err error) {
	for {
		var status syscall.WaitStatus
		waitedPID, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
		switch {
		case waitedPID == pid:
			return true, true, nil
		case waitedPID == 0 && err == nil:
			return true, false, nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.ECHILD):
			return false, false, nil
		default:
			return false, false, err
		}
	}
}
