package hook

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestInstallZshHookErrorBranches(t *testing.T) {
	cases := []struct {
		name string
		deps Dependencies
	}{
		{
			name: "state root",
			deps: Dependencies{
				StateRoot: func() (string, error) { return "", errors.New("state failed") },
			},
		},
		{
			name: "ensure dir",
			deps: Dependencies{
				StateRoot: func() (string, error) { return t.TempDir(), nil },
				EnsureDir: func(string, os.FileMode) error { return errors.New("mkdir failed") },
			},
		},
		{
			name: "executable",
			deps: Dependencies{
				StateRoot: func() (string, error) { return t.TempDir(), nil },
				EnsureDir: func(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) },
				OsExecutable: func() (string, error) {
					return "", errors.New("exe failed")
				},
			},
		},
		{
			name: "realpath",
			deps: Dependencies{
				StateRoot:    func() (string, error) { return t.TempDir(), nil },
				EnsureDir:    func(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) },
				OsExecutable: func() (string, error) { return "/bin/orxtr", nil },
				RealPath:     func(string) (string, error) { return "", errors.New("realpath failed") },
			},
		},
		{
			name: "write script",
			deps: Dependencies{
				StateRoot:       func() (string, error) { return t.TempDir(), nil },
				EnsureDir:       func(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) },
				OsExecutable:    func() (string, error) { return "/bin/orxtr", nil },
				RealPath:        func(path string) (string, error) { return path, nil },
				WriteFileAtomic: func(string, []byte, os.FileMode) error { return errors.New("write failed") },
			},
		},
		{
			name: "home",
			deps: Dependencies{
				StateRoot:       func() (string, error) { return t.TempDir(), nil },
				EnsureDir:       func(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) },
				OsExecutable:    func() (string, error) { return "/bin/orxtr", nil },
				RealPath:        func(path string) (string, error) { return path, nil },
				WriteFileAtomic: func(string, []byte, os.FileMode) error { return nil },
				OsUserHomeDir:   func() (string, error) { return "", errors.New("home failed") },
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.deps).InstallZshHook(); err == nil {
				t.Fatalf("InstallZshHook(%s) error = nil, want failure", tc.name)
			}
		})
	}
}

func TestInstallZshHookExistingZshrcErrors(t *testing.T) {
	home := t.TempDir()
	manager := New(Dependencies{
		StateRoot:       func() (string, error) { return t.TempDir(), nil },
		EnsureDir:       func(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) },
		OsExecutable:    func() (string, error) { return "/bin/orxtr", nil },
		RealPath:        func(path string) (string, error) { return path, nil },
		WriteFileAtomic: func(path string, data []byte, mode os.FileMode) error { return os.WriteFile(path, data, mode) },
		OsUserHomeDir:   func() (string, error) { return home, nil },
		FileExists:      func(string) bool { return true },
		OsReadFile: func(string) ([]byte, error) {
			return nil, errors.New("read failed")
		},
	})
	if _, err := manager.InstallZshHook(); err == nil {
		t.Fatal("InstallZshHook(read zshrc fail) error = nil, want failure")
	}

	manager = New(Dependencies{
		StateRoot:       func() (string, error) { return t.TempDir(), nil },
		EnsureDir:       func(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) },
		OsExecutable:    func() (string, error) { return "/bin/orxtr", nil },
		RealPath:        func(path string) (string, error) { return path, nil },
		WriteFileAtomic: func(path string, data []byte, mode os.FileMode) error { return os.WriteFile(path, data, mode) },
		OsUserHomeDir:   func() (string, error) { return home, nil },
		FileExists:      func(string) bool { return false },
		OsOpenFile: func(string, int, os.FileMode) (*os.File, error) {
			return nil, errors.New("open failed")
		},
	})
	if _, err := manager.InstallZshHook(); err == nil {
		t.Fatal("InstallZshHook(open zshrc fail) error = nil, want failure")
	}
}

func TestUninstallZshHookErrorBranches(t *testing.T) {
	home := t.TempDir()
	zshrc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(zshrc, []byte("source \"/tmp/orxtr-state/hooks/orxtr.zsh\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(.zshrc): %v", err)
	}

	cases := []struct {
		name string
		deps Dependencies
	}{
		{
			name: "state root",
			deps: Dependencies{
				StateRoot: func() (string, error) { return "", errors.New("state failed") },
			},
		},
		{
			name: "home",
			deps: Dependencies{
				StateRoot:     func() (string, error) { return t.TempDir(), nil },
				OsUserHomeDir: func() (string, error) { return "", errors.New("home failed") },
			},
		},
		{
			name: "read zshrc",
			deps: Dependencies{
				StateRoot:     func() (string, error) { return t.TempDir(), nil },
				OsUserHomeDir: func() (string, error) { return home, nil },
				FileExists:    func(string) bool { return true },
				OsReadFile: func(string) ([]byte, error) {
					return nil, errors.New("read failed")
				},
			},
		},
		{
			name: "rewrite zshrc",
			deps: Dependencies{
				StateRoot:     func() (string, error) { return "/tmp/orxtr-state", nil },
				OsUserHomeDir: func() (string, error) { return home, nil },
				FileExists: func(path string) bool {
					return path == zshrc
				},
				OsReadFile: func(string) ([]byte, error) {
					return os.ReadFile(zshrc)
				},
				WriteFileAtomic: func(string, []byte, os.FileMode) error {
					return errors.New("rewrite failed")
				},
			},
		},
		{
			name: "remove script",
			deps: Dependencies{
				StateRoot:     func() (string, error) { return "/tmp/orxtr-state", nil },
				OsUserHomeDir: func() (string, error) { return home, nil },
				FileExists: func(path string) bool {
					return path == filepath.Join("/tmp/orxtr-state", "hooks", "orxtr.zsh")
				},
				OsRemove: func(string) error { return errors.New("remove failed") },
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.deps).UninstallZshHook(); err == nil {
				t.Fatalf("UninstallZshHook(%s) error = nil, want failure", tc.name)
			}
		})
	}
}

func TestNativeInstructionErrorBranches(t *testing.T) {
	manager := New(Dependencies{
		ResolveRules: func(string, string, string, []string) ([]RuleFragment, error) {
			return nil, errors.New("resolve failed")
		},
	})
	if _, err := manager.BuildNativeInstruction("", "/workspace", schema.ProviderCodex, "base", nil); err == nil {
		t.Fatal("BuildNativeInstruction(resolve fail) error = nil, want failure")
	}

	path := filepath.Join(t.TempDir(), "AGENTS.override.md")
	manager = New(Dependencies{
		FileExists: func(string) bool { return true },
		OsReadFile: func(string) ([]byte, error) { return []byte(GeneratedNativeInstructionHeader()), nil },
		WriteFileAtomic: func(string, []byte, os.FileMode) error {
			return errors.New("write failed")
		},
	})
	if err := manager.WriteNativeInstruction(NativeSyncResult{Path: path, Content: []byte("new")}, false); err == nil {
		t.Fatal("WriteNativeInstruction(write fail) error = nil, want failure")
	}
}
