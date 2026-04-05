package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	errs "github.com/mssoftjp/orxtr/internal/errs"
)

func TestEnsureIgnoredUsesGitInfoExcludeAndDeduplicates(t *testing.T) {
	workspaceRoot := t.TempDir()
	gitInfo := filepath.Join(workspaceRoot, ".git", "info")
	if err := os.MkdirAll(gitInfo, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	target := filepath.Join(gitInfo, "exclude")
	if err := os.WriteFile(target, []byte("existing\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	if err := EnsureIgnored(workspaceRoot, ".orxtr/local.toml"); err != nil {
		t.Fatalf("EnsureIgnored(): %v", err)
	}
	if err := EnsureIgnored(workspaceRoot, ".orxtr/local.toml"); err != nil {
		t.Fatalf("EnsureIgnored() second call: %v", err)
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile(): %v", err)
	}
	if count := strings.Count(string(data), ".orxtr/local.toml"); count != 1 {
		t.Fatalf("exclude contents = %q, want single ignore entry", string(data))
	}
}

func TestEnsureIgnoredAppendsMultipleRuntimeEntries(t *testing.T) {
	workspaceRoot := t.TempDir()
	target := filepath.Join(workspaceRoot, ".gitignore")

	for _, path := range []string{".orxtr/local.toml", ".orxtr/runtime/", ".orxtr/provider-results/", ".orxtr/result.json"} {
		if err := EnsureIgnored(workspaceRoot, path); err != nil {
			t.Fatalf("EnsureIgnored(%q): %v", path, err)
		}
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	for _, path := range []string{".orxtr/local.toml", ".orxtr/runtime/", ".orxtr/provider-results/", ".orxtr/result.json"} {
		if !strings.Contains(string(data), path) {
			t.Fatalf(".gitignore = %q, want %q", string(data), path)
		}
	}
}

func TestEnsureIgnoredDoesNotTreatLegacyArtifactsAsRuntimeEntry(t *testing.T) {
	workspaceRoot := t.TempDir()
	target := filepath.Join(workspaceRoot, ".gitignore")
	if err := os.WriteFile(target, []byte(".orxtr/artifacts/\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(.gitignore): %v", err)
	}

	for _, path := range []string{".orxtr/local.toml", ".orxtr/runtime/", ".orxtr/provider-results/", ".orxtr/result.json"} {
		if err := EnsureIgnored(workspaceRoot, path); err != nil {
			t.Fatalf("EnsureIgnored(%q): %v", path, err)
		}
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	if count := strings.Count(string(data), ".orxtr/artifacts/"); count != 1 {
		t.Fatalf(".gitignore = %q, want legacy artifacts entry preserved exactly once", string(data))
	}
}

func TestEnsureIgnoredFailures(t *testing.T) {
	t.Run("read dir failure", func(t *testing.T) {
		workspaceRoot := t.TempDir()
		target := filepath.Join(workspaceRoot, ".gitignore")
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatalf("MkdirAll(.gitignore dir): %v", err)
		}
		if code := errs.Code(EnsureIgnored(workspaceRoot, ".orxtr/local.toml")); code != errs.CodeInternal {
			t.Fatalf("EnsureIgnored(read dir) code = %q, want %q", code, errs.CodeInternal)
		}
	})

	t.Run("append and open failure", func(t *testing.T) {
		workspaceRoot := t.TempDir()
		target := filepath.Join(workspaceRoot, ".git", "info", "exclude")
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatalf("MkdirAll(.git/info): %v", err)
		}
		if err := os.WriteFile(target, nil, 0o600); err != nil {
			t.Fatalf("WriteFile(exclude): %v", err)
		}
		readonly := filepath.Join(t.TempDir(), "readonly-ignore")
		if err := os.WriteFile(readonly, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(readonly): %v", err)
		}

		origOpen := ignoreOpenFile
		t.Cleanup(func() { ignoreOpenFile = origOpen })

		ignoreOpenFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
			if name == target {
				return os.Open(readonly)
			}
			return os.OpenFile(name, flag, perm)
		}
		if code := errs.Code(EnsureIgnored(workspaceRoot, ".orxtr/local.toml")); code != errs.CodeInternal {
			t.Fatalf("EnsureIgnored(append fail) code = %q, want %q", code, errs.CodeInternal)
		}

		ignoreOpenFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
			if name == target {
				return nil, errors.New("open failed")
			}
			return os.OpenFile(name, flag, perm)
		}
		if code := errs.Code(EnsureIgnored(workspaceRoot, ".orxtr/another.toml")); code != errs.CodeInternal {
			t.Fatalf("EnsureIgnored(open fail) code = %q, want %q", code, errs.CodeInternal)
		}
	})
}
