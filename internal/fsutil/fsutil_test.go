package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type fsutilTempFile = tempFile
type fsutilLockFile = lockFile

type stubTemp struct {
	name     string
	writeErr error
	chmodErr error
	closeErr error
}

func (s *stubTemp) Name() string { return s.name }
func (s *stubTemp) Write(data []byte) (int, error) {
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	return len(data), nil
}
func (s *stubTemp) Chmod(os.FileMode) error { return s.chmodErr }
func (s *stubTemp) Close() error            { return s.closeErr }

type stubLock struct {
	fd          uintptr
	closeErr    error
	truncateErr error
	seekErr     error
	writeErr    error
}

func (s *stubLock) Fd() uintptr { return s.fd }
func (s *stubLock) Truncate(int64) error {
	return s.truncateErr
}
func (s *stubLock) Seek(int64, int) (int64, error) {
	if s.seekErr != nil {
		return 0, s.seekErr
	}
	return 0, nil
}
func (s *stubLock) WriteString(string) (int, error) {
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	return 1, nil
}
func (s *stubLock) Close() error { return s.closeErr }

func TestStateRoot(t *testing.T) {
	root, err := StateRoot(func() (string, error) { return "/tmp/home", nil })
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if root != filepath.Join("/tmp/home", ".orxtr") {
		t.Fatalf("StateRoot() = %q", root)
	}
	if _, err := StateRoot(func() (string, error) { return "", errors.New("boom") }); err == nil {
		t.Fatal("StateRoot(error) expected failure")
	}
}

func TestRealPathWith(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(target): %v", err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink(): %v", err)
	}
	resolved, err := RealPathWith(link, filepath.Abs, filepath.EvalSymlinks)
	if err != nil {
		t.Fatalf("RealPathWith(link): %v", err)
	}
	want, err := RealPathWith(target, filepath.Abs, filepath.EvalSymlinks)
	if err != nil {
		t.Fatalf("RealPathWith(target): %v", err)
	}
	if resolved != want {
		t.Fatalf("RealPathWith(link) = %q, want %q", resolved, want)
	}
	missing := filepath.Join(root, "missing")
	resolved, err = RealPathWith(missing, filepath.Abs, filepath.EvalSymlinks)
	if err != nil {
		t.Fatalf("RealPathWith(missing): %v", err)
	}
	resolvedRoot, err := RealPathWith(root, filepath.Abs, filepath.EvalSymlinks)
	if err != nil {
		t.Fatalf("RealPathWith(root): %v", err)
	}
	wantMissing := filepath.Join(resolvedRoot, "missing")
	if resolved != wantMissing {
		t.Fatalf("RealPathWith(missing) = %q, want %q", resolved, wantMissing)
	}
	if _, err := RealPathWith("x", func(string) (string, error) { return "", errors.New("abs fail") }, filepath.EvalSymlinks); err == nil {
		t.Fatal("RealPathWith(abs fail) expected error")
	}
}

func TestRealPathWithResolvesNearestExistingParentForMissingPath(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	linkDir := filepath.Join(root, "link")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(realDir): %v", err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("Symlink(linkDir): %v", err)
	}

	missing := filepath.Join(linkDir, "nested", "mission.toml")
	resolved, err := RealPathWith(missing, filepath.Abs, filepath.EvalSymlinks)
	if err != nil {
		t.Fatalf("RealPathWith(missing through symlinked parent): %v", err)
	}
	resolvedRealDir, err := RealPathWith(realDir, filepath.Abs, filepath.EvalSymlinks)
	if err != nil {
		t.Fatalf("RealPathWith(realDir): %v", err)
	}
	want := filepath.Join(resolvedRealDir, "nested", "mission.toml")
	if resolved != want {
		t.Fatalf("RealPathWith(missing through symlinked parent) = %q, want %q", resolved, want)
	}
}

func TestWriteFileAtomicWith(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := WriteFileAtomicWith(target, []byte("ok"), 0o600, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return os.CreateTemp(dir, pattern)
	}, os.Remove, os.Rename); err != nil {
		t.Fatalf("WriteFileAtomicWith(): %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile(target): %v", err)
	}
	if string(data) != "ok" {
		t.Fatalf("target data = %q", string(data))
	}
	if err := WriteJSONAtomicWith(filepath.Join(root, "data.json"), map[string]string{"a": "b"}, 0o600, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return os.CreateTemp(dir, pattern)
	}, os.Remove, os.Rename); err != nil {
		t.Fatalf("WriteJSONAtomicWith(): %v", err)
	}
	if err := WriteFileAtomicWith(target, []byte("x"), 0o600, func(string, os.FileMode) error { return errors.New("ensure fail") }, nil, nil, nil); err == nil {
		t.Fatal("WriteFileAtomicWith(ensure fail) expected error")
	}
	if err := WriteFileAtomicWith(target, []byte("x"), 0o600, EnsureDir, func(string, string) (tempFile, error) {
		return nil, errors.New("create fail")
	}, nil, nil); err == nil {
		t.Fatal("WriteFileAtomicWith(create fail) expected error")
	}
	if err := WriteFileAtomicWith(target, []byte("x"), 0o600, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return &stubTemp{name: filepath.Join(dir, "write"), writeErr: errors.New("write fail")}, nil
	}, nil, nil); err == nil {
		t.Fatal("WriteFileAtomicWith(write fail) expected error")
	}
	if err := WriteFileAtomicWith(target, []byte("x"), 0o600, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return &stubTemp{name: filepath.Join(dir, "chmod"), chmodErr: errors.New("chmod fail")}, nil
	}, nil, nil); err == nil {
		t.Fatal("WriteFileAtomicWith(chmod fail) expected error")
	}
	if err := WriteFileAtomicWith(target, []byte("x"), 0o600, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return &stubTemp{name: filepath.Join(dir, "close"), closeErr: errors.New("close fail")}, nil
	}, nil, nil); err == nil {
		t.Fatal("WriteFileAtomicWith(close fail) expected error")
	}
	if err := WriteFileAtomicWith(target, []byte("x"), 0o600, EnsureDir, func(dir, pattern string) (tempFile, error) {
		return &stubTemp{name: filepath.Join(dir, "rename")}, nil
	}, nil, func(string, string) error { return errors.New("rename fail") }); err == nil {
		t.Fatal("WriteFileAtomicWith(rename fail) expected error")
	}
}

func TestAcquireLockWith(t *testing.T) {
	root := t.TempDir()
	lockPath := filepath.Join(root, "lock")
	lock, err := AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireLock(): %v", err)
	}
	defer lock.Close()
	if _, err := AcquireLockWith(lockPath, syscall.LOCK_EX|syscall.LOCK_NB, EnsureDir, func(name string, flag int, perm os.FileMode) (lockFile, error) {
		return os.OpenFile(name, flag, perm)
	}, syscall.Flock); err == nil {
		t.Fatal("AcquireLockWith(contention) expected error")
	} else {
		var lockErr *LockError
		if !errors.As(err, &lockErr) || lockErr.Stage != LockStageFlock {
			t.Fatalf("AcquireLockWith(contention) = %v", err)
		}
	}
	if _, err := AcquireLockWith(lockPath, syscall.LOCK_EX, func(string, os.FileMode) error { return errors.New("ensure fail") }, nil, nil); err == nil {
		t.Fatal("AcquireLockWith(ensure fail) expected error")
	}
	if _, err := AcquireLockWith(lockPath, syscall.LOCK_EX, EnsureDir, func(string, int, os.FileMode) (lockFile, error) {
		return nil, errors.New("open fail")
	}, nil); err == nil {
		t.Fatal("AcquireLockWith(open fail) expected error")
	}
	file, err := os.CreateTemp(root, "lock-*")
	if err != nil {
		t.Fatalf("CreateTemp(): %v", err)
	}
	defer file.Close()
	if _, err := AcquireLockWith(lockPath, syscall.LOCK_EX, EnsureDir, func(string, int, os.FileMode) (lockFile, error) {
		return file, nil
	}, func(int, int) error { return errors.New("flock fail") }); err == nil {
		t.Fatal("AcquireLockWith(flock fail) expected error")
	}
}

func TestFileLockHelpersAndPIDAlive(t *testing.T) {
	lock, _ := NewFileLock(&stubLock{})
	if err := lock.WritePID(1); err != nil {
		t.Fatalf("WritePID(): %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}
	if err := (*FileLock)(nil).WritePID(1); err != nil {
		t.Fatalf("nil WritePID(): %v", err)
	}
	if err := (*FileLock)(nil).Close(); err != nil {
		t.Fatalf("nil Close(): %v", err)
	}
	lock, _ = NewFileLock(&stubLock{truncateErr: errors.New("truncate fail")})
	if err := lock.WritePID(1); err == nil {
		t.Fatal("WritePID(truncate fail) expected error")
	}
	lock, _ = NewFileLock(&stubLock{seekErr: errors.New("seek fail")})
	if err := lock.WritePID(1); err == nil {
		t.Fatal("WritePID(seek fail) expected error")
	}
	lock, _ = NewFileLock(&stubLock{writeErr: errors.New("write fail")})
	if err := lock.WritePID(1); err == nil {
		t.Fatal("WritePID(write fail) expected error")
	}
	file, err := os.CreateTemp(t.TempDir(), "underlying-*")
	if err != nil {
		t.Fatalf("CreateTemp(): %v", err)
	}
	lock, _ = NewFileLock(file)
	if err := lock.CloseUnderlying(); err != nil {
		t.Fatalf("CloseUnderlying(): %v", err)
	}
	lock.ClearFile()
	if got := HashBytes([]byte("abc")); got == "" {
		t.Fatal("HashBytes() returned empty string")
	}
	if PIDAlive(0) {
		t.Fatal("PIDAlive(0) = true")
	}
}
