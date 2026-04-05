package orxtr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreMoreWriteFileAtomicAndFileLockBranches(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "nested", "state.txt")
	if err := WriteFileAtomic(target, []byte("first"), 0o640); err != nil {
		t.Fatalf("WriteFileAtomic(first): %v", err)
	}
	if err := WriteFileAtomic(target, []byte("second"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic(second): %v", err)
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile(target): %v", err)
	}
	if string(data) != "second" {
		t.Fatalf("target content = %q, want second", string(data))
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat(target): %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("target perms = %o, want 600", info.Mode().Perm())
	}

	emptyLock := &FileLock{}
	if err := emptyLock.WritePID(123); err != nil {
		t.Fatalf("WritePID(nil file): %v", err)
	}
	if err := emptyLock.Close(); err != nil {
		t.Fatalf("Close(nil file): %v", err)
	}

	lock, err := AcquireLock(filepath.Join(root, "lock"))
	if err != nil {
		t.Fatalf("AcquireLock(): %v", err)
	}
	if err := lock.CloseUnderlying(); err != nil {
		t.Fatalf("close underlying file: %v", err)
	}
	if err := lock.Close(); err == nil {
		t.Fatal("Close(closed file) expected error")
	}
	// After Close (even on error), a second Close should be a no-op.
	if err := lock.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}
}
