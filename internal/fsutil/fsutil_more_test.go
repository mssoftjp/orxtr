package fsutil

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWrapperHelpers(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if FileExists(target) {
		t.Fatal("FileExists(missing) = true")
	}
	if err := WriteFileAtomic(target, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic(): %v", err)
	}
	if !FileExists(target) {
		t.Fatal("FileExists(target) = false")
	}
	resolved, err := RealPath(target)
	if err != nil {
		t.Fatalf("RealPath(): %v", err)
	}
	if resolved == "" {
		t.Fatal("RealPath() returned empty path")
	}

	jsonPath := filepath.Join(root, "data.json")
	if err := WriteJSONAtomic(jsonPath, map[string]any{"ok": true}, 0o600); err != nil {
		t.Fatalf("WriteJSONAtomic(): %v", err)
	}
	var decoded map[string]any
	if err := ReadJSON(jsonPath, &decoded); err != nil {
		t.Fatalf("ReadJSON(): %v", err)
	}
	if got, ok := decoded["ok"].(bool); !ok || !got {
		t.Fatalf("decoded = %#v", decoded)
	}
}

func TestLockHelpersAndErrors(t *testing.T) {
	lockErr := &LockError{Stage: LockStageFlock, Err: errors.New("boom")}
	if lockErr.Error() != "boom" {
		t.Fatalf("LockError.Error() = %q", lockErr.Error())
	}
	if !errors.Is(lockErr, lockErr.Err) {
		t.Fatal("LockError.Unwrap() did not expose wrapped error")
	}
	if (*LockError)(nil).Error() != "" {
		t.Fatal("nil LockError.Error() should be empty")
	}
	if (*LockError)(nil).Unwrap() != nil {
		t.Fatal("nil LockError.Unwrap() should be nil")
	}

	lockPath := filepath.Join(t.TempDir(), "lock")
	lock, err := AcquireLockBlocking(lockPath)
	if err != nil {
		t.Fatalf("AcquireLockBlocking(): %v", err)
	}
	if err := lock.WritePID(123); err != nil {
		t.Fatalf("WritePID(): %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}
}

func TestReadJSONError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}
	var out map[string]any
	if err := ReadJSON(path, &out); err == nil {
		t.Fatal("ReadJSON(invalid) error = nil, want failure")
	}

	marshalErr := WriteJSONAtomic(filepath.Join(t.TempDir(), "bad-write.json"), func() {}, 0o600)
	if marshalErr == nil {
		t.Fatal("WriteJSONAtomic(unmarshalable) error = nil, want failure")
	}

	data, err := json.Marshal(map[string]string{"ok": "value"})
	if err != nil {
		t.Fatalf("json.Marshal(): %v", err)
	}
	if HashBytes(data) == "" {
		t.Fatal("HashBytes() returned empty string")
	}
}
