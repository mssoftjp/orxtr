package providerapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractStringAndFilteredEnv(t *testing.T) {
	values := map[string]any{
		"first":  1,
		"second": "value",
	}
	if got := ExtractString(values, "missing", "second"); got != "value" {
		t.Fatalf("ExtractString() = %q", got)
	}
	if got := ExtractString(values, "missing"); got != "" {
		t.Fatalf("ExtractString(missing) = %q", got)
	}

	filtered := FilteredEnv([]string{"PATH=/bin", "ORXTR_SECRET=x", "HOME=/tmp"})
	if len(filtered) != 2 || filtered[0] != "PATH=/bin" || filtered[1] != "HOME=/tmp" {
		t.Fatalf("FilteredEnv() = %#v", filtered)
	}
}

func TestFilteredEnvForRunAddsRunScopedToolDirs(t *testing.T) {
	runDir := filepath.Join(t.TempDir(), "run")
	env, err := FilteredEnvForRun([]string{"PATH=/bin", "ORXTR_SECRET=x", "HOME=/tmp"}, runDir)
	if err != nil {
		t.Fatalf("FilteredEnvForRun(): %v", err)
	}
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "ORXTR_SECRET=") {
		t.Fatalf("FilteredEnvForRun() leaked ORXTR_ env: %v", env)
	}
	for _, prefix := range []string{"TMPDIR=", "TMP=", "TEMP=", "GOCACHE=", "GOTMPDIR="} {
		if !strings.Contains(joined, prefix) {
			t.Fatalf("FilteredEnvForRun() missing %s in %v", prefix, env)
		}
	}
	for _, rel := range []string{"tool-env/tmp", "tool-env/go-build", "tool-env/go-tmp"} {
		path := filepath.Join(runDir, rel)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat(%s): %v", path, err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", path)
		}
	}
}
