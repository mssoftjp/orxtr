package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/buildinfo"
)

func TestRunVersionJSONAndFlags(t *testing.T) {
	oldVersion, oldCommit, oldDate := buildinfo.Version, buildinfo.Commit, buildinfo.Date
	t.Cleanup(func() {
		buildinfo.Version, buildinfo.Commit, buildinfo.Date = oldVersion, oldCommit, oldDate
	})
	buildinfo.Version = "v1.2.3"
	buildinfo.Commit = "abc123"
	buildinfo.Date = "2026-03-20T00:00:00Z"

	t.Run("json", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, &bytes.Buffer{})
		if code := app.runVersion([]string{"--json"}); code != 0 {
			t.Fatalf("runVersion(--json) code = %d, want 0", code)
		}
		var payload map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
			t.Fatalf("Unmarshal(): %v", err)
		}
		if payload["version"] != "v1.2.3" {
			t.Fatalf("version = %#v, want v1.2.3", payload["version"])
		}
	})

	t.Run("dash version", func(t *testing.T) {
		var stdout bytes.Buffer
		app := NewApp(&stdout, &bytes.Buffer{})
		if code := app.Run(context.Background(), []string{"--version"}); code != 0 {
			t.Fatalf("Run(--version) code = %d, want 0", code)
		}
		if got := stdout.String(); !strings.Contains(got, "v1.2.3 (abc123, 2026-03-20T00:00:00Z)") {
			t.Fatalf("stdout = %q", got)
		}
	})
}
