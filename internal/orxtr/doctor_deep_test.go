package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunDoctorDeepReportsProviderPreflightFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	workspaceRoot := t.TempDir()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()

	origLookPath := execLookPath
	defer func() { execLookPath = origLookPath }()
	execLookPath = func(string) (string, error) { return "/bin/sh", nil }

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		switch name {
		case ProviderCodex:
			return &mockProvider{
				detectFn: func(context.Context) (Capabilities, error) {
					return Capabilities{SupportsResume: true}, nil
				},
				preflightFn: func(context.Context) error {
					return Wrap(CodeProviderAuthRequired, "codex deep preflight failed", nil)
				},
			}, nil
		case ProviderClaude:
			return &mockProvider{
				detectFn: func(context.Context) (Capabilities, error) {
					return Capabilities{SupportsResume: true}, nil
				},
			}, nil
		default:
			return nil, Wrap(CodeProviderNotFound, "missing provider", nil)
		}
	}

	if code := app.runDoctor(context.Background(), []string{"--json", "--deep"}); code != 40 {
		t.Fatalf("runDoctor(--json --deep) code = %d, want 40", code)
	}

	var report DoctorReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(doctor): %v", err)
	}

	found := false
	for _, check := range report.Checks {
		if check.Name != "codex preflight" {
			continue
		}
		found = true
		if check.OK || check.Warning || check.Code != CodeProviderAuthRequired {
			t.Fatalf("codex preflight check = %+v", check)
		}
	}
	if !found {
		t.Fatalf("doctor report missing codex preflight check: %+v", report.Checks)
	}
}

func TestRunDoctorDeepTreatsRateLimitAndModelRestrictionAsWarnings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	workspaceRoot := t.TempDir()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()

	origLookPath := execLookPath
	defer func() { execLookPath = origLookPath }()
	execLookPath = func(string) (string, error) { return "/bin/sh", nil }

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		switch name {
		case ProviderCodex:
			return &mockProvider{
				detectFn:    func(context.Context) (Capabilities, error) { return Capabilities{SupportsResume: true}, nil },
				preflightFn: func(context.Context) error { return nil },
			}, nil
		case ProviderClaude:
			return &mockProvider{
				detectFn: func(context.Context) (Capabilities, error) { return Capabilities{SupportsResume: true}, nil },
				preflightFn: func(context.Context) error {
					return Wrap(CodeProviderRuntime, "claude deep preflight failed", errString("HTTP 429 too many requests"))
				},
			}, nil
		case ProviderCopilot:
			return &mockProvider{
				detectFn: func(context.Context) (Capabilities, error) { return Capabilities{SupportsResume: true}, nil },
				preflightFn: func(context.Context) error {
					return Wrap(CodeProviderUnsupported, "copilot deep preflight failed", errString(`model "gpt-5-mini" is not allowed by availableModels`))
				},
			}, nil
		default:
			return nil, Wrap(CodeProviderNotFound, "missing provider", nil)
		}
	}

	if code := app.runDoctor(context.Background(), []string{"--json", "--deep"}); code != 0 {
		t.Fatalf("runDoctor(--json --deep) code = %d, want 0", code)
	}

	var report DoctorReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(doctor): %v", err)
	}

	for _, name := range []string{"claude preflight", "copilot preflight"} {
		found := false
		for _, check := range report.Checks {
			if check.Name != name {
				continue
			}
			found = true
			if !check.OK || !check.Warning {
				t.Fatalf("%s = %+v, want warning", name, check)
			}
		}
		if !found {
			t.Fatalf("doctor report missing %s: %+v", name, report.Checks)
		}
	}
}

func TestRunDoctorDeepRunsPreflightSequentially(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	workspaceRoot := t.TempDir()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()

	origLookPath := execLookPath
	defer func() { execLookPath = origLookPath }()
	execLookPath = func(string) (string, error) { return "/bin/sh", nil }

	var current int32
	var maxConcurrent int32
	var mu sync.Mutex
	order := make([]string, 0, 3)

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			detectFn: func(context.Context) (Capabilities, error) {
				return Capabilities{SupportsResume: true}, nil
			},
			preflightFn: func(context.Context) error {
				mu.Lock()
				order = append(order, name)
				mu.Unlock()
				now := atomic.AddInt32(&current, 1)
				for {
					max := atomic.LoadInt32(&maxConcurrent)
					if now <= max || atomic.CompareAndSwapInt32(&maxConcurrent, max, now) {
						break
					}
				}
				time.Sleep(20 * time.Millisecond)
				atomic.AddInt32(&current, -1)
				return nil
			},
		}, nil
	}

	if code := app.runDoctor(context.Background(), []string{"--json", "--deep"}); code != 0 {
		t.Fatalf("runDoctor(--json --deep) code = %d, want 0", code)
	}
	if got := atomic.LoadInt32(&maxConcurrent); got != 1 {
		t.Fatalf("max concurrent preflights = %d, want 1 (order=%v)", got, order)
	}
}

func TestRunDoctorUsesDoctorDetectInsteadOfDetect(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	workspaceRoot := t.TempDir()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()

	origLookPath := execLookPath
	defer func() { execLookPath = origLookPath }()
	execLookPath = func(string) (string, error) { return "/bin/sh", nil }

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			detectFn: func(context.Context) (Capabilities, error) {
				return Capabilities{}, Wrap(CodeProviderAuthRequired, "detect should not run for doctor", nil)
			},
			doctorDetectFn: func(context.Context) (Capabilities, error) {
				return Capabilities{SupportsResume: true}, nil
			},
		}, nil
	}

	if code := app.runDoctor(context.Background(), []string{"--json"}); code != 0 {
		t.Fatalf("runDoctor(--json) code = %d, want 0", code)
	}

	var report DoctorReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json.Unmarshal(doctor): %v", err)
	}

	for _, check := range report.Checks {
		if strings.HasSuffix(check.Name, "provider") && !check.OK {
			t.Fatalf("doctor provider check = %+v, want success via DoctorDetect()", check)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
