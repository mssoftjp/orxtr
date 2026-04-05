package execution

import (
	"errors"
	"strings"
	"testing"

	"github.com/mssoftjp/orxtr/internal/errs"
)

type errReader struct{}

func (errReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}

func TestResolvePrompt(t *testing.T) {
	t.Run("file", func(t *testing.T) {
		text, err := ResolvePrompt("prompt.md", nil, PromptDeps{
			ReadFile: func(string) ([]byte, error) { return []byte("from file\n"), nil },
		})
		if err != nil || text != "from file\n" {
			t.Fatalf("ResolvePrompt(file) = %q, %v", text, err)
		}
	})

	t.Run("empty file", func(t *testing.T) {
		_, err := ResolvePrompt("prompt.md", nil, PromptDeps{
			ReadFile: func(string) ([]byte, error) { return []byte(" \n"), nil },
		})
		if errs.Code(err) != errs.CodePromptEmpty {
			t.Fatalf("ResolvePrompt(empty file) code = %q, want %q", errs.Code(err), errs.CodePromptEmpty)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		_, err := ResolvePrompt("prompt.md", nil, PromptDeps{
			ReadFile: func(string) ([]byte, error) { return nil, errors.New("missing") },
		})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResolvePrompt(missing file) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("args", func(t *testing.T) {
		text, err := ResolvePrompt("", []string{"from", "args"}, PromptDeps{})
		if err != nil || text != "from args" {
			t.Fatalf("ResolvePrompt(args) = %q, %v", text, err)
		}
	})

	t.Run("blank args", func(t *testing.T) {
		_, err := ResolvePrompt("", []string{" ", "\n"}, PromptDeps{})
		if errs.Code(err) != errs.CodePromptEmpty {
			t.Fatalf("ResolvePrompt(blank args) code = %q, want %q", errs.Code(err), errs.CodePromptEmpty)
		}
	})

	t.Run("dash uses prompt reader", func(t *testing.T) {
		text, err := ResolvePrompt("", []string{"-"}, PromptDeps{
			ReadPrompt: func() (string, error) { return "from stdin", nil },
		})
		if err != nil || text != "from stdin" {
			t.Fatalf("ResolvePrompt(-) = %q, %v", text, err)
		}
	})

	t.Run("pipe uses prompt reader", func(t *testing.T) {
		text, err := ResolvePrompt("", nil, PromptDeps{
			ReadPrompt: func() (string, error) { return "from pipe", nil },
			StdinPiped: func() bool { return true },
		})
		if err != nil || text != "from pipe" {
			t.Fatalf("ResolvePrompt(pipe) = %q, %v", text, err)
		}
	})

	t.Run("missing prompt reader", func(t *testing.T) {
		_, err := ResolvePrompt("", []string{"-"}, PromptDeps{})
		if errs.Code(err) != errs.CodeInternal {
			t.Fatalf("ResolvePrompt(missing reader) code = %q, want %q", errs.Code(err), errs.CodeInternal)
		}
	})

	t.Run("missing prompt", func(t *testing.T) {
		_, err := ResolvePrompt("", nil, PromptDeps{})
		if errs.Code(err) != errs.CodePromptEmpty {
			t.Fatalf("ResolvePrompt(missing prompt) code = %q, want %q", errs.Code(err), errs.CodePromptEmpty)
		}
	})
}

func TestReadPrompt(t *testing.T) {
	text, err := ReadPrompt(strings.NewReader("hello\n"))
	if err != nil || text != "hello" {
		t.Fatalf("ReadPrompt() = %q, %v", text, err)
	}

	if _, err := ReadPrompt(strings.NewReader(" \n")); errs.Code(err) != errs.CodePromptEmpty {
		t.Fatalf("ReadPrompt(blank) code = %q, want %q", errs.Code(err), errs.CodePromptEmpty)
	}

	if _, err := ReadPrompt(errReader{}); errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ReadPrompt(error) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
}

func TestSplitContinueArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		filePath string
		wantRun  string
		wantText []string
	}{
		{name: "none", args: nil, wantText: nil},
		{name: "single prompt", args: []string{"follow-up"}, wantRun: "", wantText: []string{"follow-up"}},
		{name: "single run id", args: []string{"run_abc"}, wantRun: "run_abc", wantText: nil},
		{name: "single with file", args: []string{"run_abc"}, filePath: "prompt.md", wantRun: "run_abc", wantText: nil},
		{name: "explicit run and prompt", args: []string{"run_abc", "continue"}, wantRun: "run_abc", wantText: []string{"continue"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotRun, gotText := SplitContinueArgs(tc.args, tc.filePath)
			if gotRun != tc.wantRun {
				t.Fatalf("SplitContinueArgs() run = %q, want %q", gotRun, tc.wantRun)
			}
			if strings.Join(gotText, "\x00") != strings.Join(tc.wantText, "\x00") {
				t.Fatalf("SplitContinueArgs() text = %v, want %v", gotText, tc.wantText)
			}
		})
	}
}
