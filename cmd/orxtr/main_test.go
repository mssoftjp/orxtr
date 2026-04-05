package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestMainEntrypoint(t *testing.T) {
	if os.Getenv("GO_WANT_MAIN_HELPER") == "1" {
		os.Args = []string{"orxtr"}
		main()
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=TestMainEntrypoint")
	cmd.Env = append(os.Environ(), "GO_WANT_MAIN_HELPER=1")
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("cmd.Run() error = %v, want ExitError", err)
	}
	if exitErr.ExitCode() != 40 {
		t.Fatalf("exit code = %d, want 40", exitErr.ExitCode())
	}
}

func TestMainEntrypointVersion(t *testing.T) {
	if os.Getenv("GO_WANT_MAIN_VERSION_HELPER") == "1" {
		os.Args = []string{"orxtr", "--version"}
		main()
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=TestMainEntrypointVersion")
	cmd.Env = append(os.Environ(), "GO_WANT_MAIN_VERSION_HELPER=1")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("cmd.Run(): %v", err)
	}
	if got := stdout.String(); got == "" {
		t.Fatal("stdout is empty")
	}
}
