package orxtr

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	refdocs "github.com/mssoftjp/orxtr/docs/reference"
)

func TestAppRunReferencePrintsEmbeddedDocument(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)

	if code := app.Run(context.Background(), []string{"reference"}); code != 0 {
		t.Fatalf("Run(reference) code = %d, stderr=%q", code, stderr.String())
	}
	if stdout.String() != refdocs.ReferenceMarkdown {
		t.Fatal("reference output did not match embedded document")
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestAppRunReferenceSectionOutputs(t *testing.T) {
	t.Run("toml", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)

		if code := app.Run(context.Background(), []string{"reference", "toml"}); code != 0 {
			t.Fatalf("Run(reference toml) code = %d, stderr=%q", code, stderr.String())
		}
		text := stdout.String()
		if !strings.Contains(text, referenceHeadingTOML) {
			t.Fatalf("stdout missing TOML heading:\n%s", text)
		}
		for _, want := range []string{
			"# Safety cap; actual usage varies by model and task complexity.",
			"token_budget_total = 30000000",
			"on_budget_exhausted = \"pause\"",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("stdout missing %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "### Verification stack") {
			t.Fatalf("stdout unexpectedly crossed section boundary:\n%s", text)
		}
	})

	t.Run("exits", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)

		if code := app.Run(context.Background(), []string{"reference", "exits"}); code != 0 {
			t.Fatalf("Run(reference exits) code = %d, stderr=%q", code, stderr.String())
		}
		text := stdout.String()
		if !strings.Contains(text, referenceHeadingExits) || !strings.Contains(text, "| `20` | Needs user input |") {
			t.Fatalf("stdout missing exit code section:\n%s", text)
		}
		if strings.Contains(text, "## Native Instruction Files") {
			t.Fatalf("stdout unexpectedly crossed section boundary:\n%s", text)
		}
	})
}

func TestAppRunReferenceHelpAndInvalidArgs(t *testing.T) {
	t.Run("help", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)

		if code := app.Run(context.Background(), []string{"reference", "--help"}); code != 0 {
			t.Fatalf("Run(reference --help) code = %d", code)
		}
		if got := stderr.String(); !strings.Contains(got, "orxtr reference [toml|exits]") || !strings.Contains(got, referenceHelpHint) {
			t.Fatalf("stderr = %q", got)
		}
	})

	t.Run("invalid", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		app := NewApp(&stdout, &stderr)

		if code := app.Run(context.Background(), []string{"reference", "bogus"}); code != 40 {
			t.Fatalf("Run(reference bogus) code = %d, want 40", code)
		}
		if got := stderr.String(); !strings.Contains(got, "valid sections: toml, exits") || !strings.Contains(got, "orxtr reference --help") {
			t.Fatalf("stderr = %q", got)
		}
		if stdout.Len() != 0 {
			t.Fatalf("stdout = %q, want empty", stdout.String())
		}
	})
}

func TestEmbeddedReferenceIncludesExpectedHeadings(t *testing.T) {
	for _, heading := range []string{referenceHeadingTOML, referenceHeadingExits} {
		if !strings.Contains(refdocs.ReferenceMarkdown, heading) {
			t.Fatalf("embedded reference missing heading %q", heading)
		}
	}
}

func TestREADMEAdvertisesLocalReferenceCommand(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("ReadFile(README.md): %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "Run `orxtr reference` for the full embedded operational guide") {
		t.Fatalf("README missing local reference guidance:\n%s", text)
	}
	if !strings.Contains(text, "See [`docs/reference/reference.md`](docs/reference/reference.md)") {
		t.Fatalf("README missing docs/reference/reference.md link:\n%s", text)
	}
}
