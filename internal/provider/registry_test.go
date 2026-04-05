package provider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type fakeRegistryProvider struct {
	detectFn func(context.Context) (schema.Capabilities, error)
}

func (f fakeRegistryProvider) Name() string {
	return "fake"
}

func (f fakeRegistryProvider) Detect(ctx context.Context) (schema.Capabilities, error) {
	if f.detectFn == nil {
		return schema.Capabilities{}, nil
	}
	return f.detectFn(ctx)
}

func (f fakeRegistryProvider) Start(context.Context, providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error) {
	return fakeRegistryHandle{}, nil
}

func (f fakeRegistryProvider) Resume(context.Context, providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
	return fakeRegistryHandle{}, nil
}

type fakeRegistryHandle struct{}

func (fakeRegistryHandle) PIDs() (int, int) {
	return 0, 0
}

func (fakeRegistryHandle) Interrupt(time.Duration) error {
	return nil
}

func (fakeRegistryHandle) Wait() schema.ExitStatus {
	return schema.ExitStatus{}
}

type fakeRegistryClient struct{}

func (fakeRegistryClient) ReadThread(context.Context, string) (*appserver.Thread, error) {
	return nil, nil
}

func (fakeRegistryClient) ListThreads(context.Context, appserver.ThreadListParams) ([]appserver.Thread, string, error) {
	return nil, "", nil
}

func (fakeRegistryClient) Close() error {
	return nil
}

func cloneRegistrations() map[string]Registration {
	cloned := make(map[string]Registration, len(registrations))
	for name, reg := range registrations {
		cloned[name] = reg
	}
	return cloned
}

func restoreRegistrations(snapshot map[string]Registration) {
	for name := range registrations {
		delete(registrations, name)
	}
	for name, reg := range snapshot {
		registrations[name] = reg
	}
}

func TestSupportedProviders(t *testing.T) {
	want := []string{schema.ProviderClaude, schema.ProviderCodex, schema.ProviderCopilot}
	if got := SupportedProviders(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SupportedProviders() = %#v, want %#v", got, want)
	}
}

func TestProvidersWithSessions(t *testing.T) {
	want := []string{schema.ProviderCodex}
	if got := ProvidersWithSessions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ProvidersWithSessions() = %#v, want %#v", got, want)
	}
}

func TestProvidersWithNativeInstructions(t *testing.T) {
	want := []string{schema.ProviderClaude, schema.ProviderCodex}
	if got := ProvidersWithNativeInstructions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ProvidersWithNativeInstructions() = %#v, want %#v", got, want)
	}
}

func TestDetectReadyRegistryBranches(t *testing.T) {
	cfg := schema.Config{}
	ctx := context.Background()

	if err := DetectReady(ctx, cfg, "unknown"); errs.Code(err) != errs.CodeProviderNotFound {
		t.Fatalf("DetectReady(unknown) code = %q", errs.Code(err))
	}

	snapshot := cloneRegistrations()
	defer restoreRegistrations(snapshot)

	sentinel := errors.New("deep check failed")
	registrations["test-detect"] = Registration{
		Name: "test-detect",
		DetectReady: func(context.Context, schema.Config) error {
			return sentinel
		},
	}
	if err := DetectReady(ctx, cfg, "test-detect"); !errors.Is(err, sentinel) {
		t.Fatalf("DetectReady(test-detect) error = %v, want sentinel", err)
	}

	registrations["test-fallback"] = Registration{
		Name: "test-fallback",
		NewRuntime: func(schema.Config, providerapi.ProcessDeps) providerapi.Provider {
			return fakeRegistryProvider{
				detectFn: func(context.Context) (schema.Capabilities, error) {
					return schema.Capabilities{}, sentinel
				},
			}
		},
	}
	if err := DetectReady(ctx, cfg, "test-fallback"); !errors.Is(err, sentinel) {
		t.Fatalf("DetectReady(test-fallback) error = %v, want sentinel", err)
	}

	registrations["test-unsupported"] = Registration{Name: "test-unsupported"}
	if err := DetectReady(ctx, cfg, "test-unsupported"); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("DetectReady(test-unsupported) code = %q", errs.Code(err))
	}
}

func TestNewSessionClientRegistryBranches(t *testing.T) {
	cfg := schema.Config{}
	ctx := context.Background()

	if _, err := NewSessionClient(ctx, cfg, "unknown", nil); errs.Code(err) != errs.CodeProviderNotFound {
		t.Fatalf("NewSessionClient(unknown) code = %q", errs.Code(err))
	}
	if _, err := NewSessionClient(ctx, cfg, schema.ProviderClaude, nil); errs.Code(err) != errs.CodeProviderUnsupported {
		t.Fatalf("NewSessionClient(claude) code = %q", errs.Code(err))
	}

	snapshot := cloneRegistrations()
	defer restoreRegistrations(snapshot)

	wantClient := fakeRegistryClient{}
	sentinel := errors.New("session failure")
	registrations["test-session-success"] = Registration{
		Name: "test-session-success",
		NewSessionClient: func(context.Context, schema.Config, appserver.CommandContextFunc) (appserver.Client, error) {
			return wantClient, nil
		},
	}
	got, err := NewSessionClient(ctx, cfg, "test-session-success", nil)
	if err != nil {
		t.Fatalf("NewSessionClient(test-session-success) error = %v", err)
	}
	if !reflect.DeepEqual(got, wantClient) {
		t.Fatalf("NewSessionClient(test-session-success) = %#v, want %#v", got, wantClient)
	}

	registrations["test-session-error"] = Registration{
		Name: "test-session-error",
		NewSessionClient: func(context.Context, schema.Config, appserver.CommandContextFunc) (appserver.Client, error) {
			return nil, sentinel
		},
	}
	if _, err := NewSessionClient(ctx, cfg, "test-session-error", nil); !errors.Is(err, sentinel) {
		t.Fatalf("NewSessionClient(test-session-error) error = %v, want sentinel", err)
	}
}

func TestNativeInstructionHelpers(t *testing.T) {
	root := t.TempDir()

	if got := NativeInstructionCandidates(root, "unknown"); got != nil {
		t.Fatalf("NativeInstructionCandidates(unknown) = %#v, want nil", got)
	}
	if got := NativeInstructionTitle(schema.ProviderCopilot); got != "" {
		t.Fatalf("NativeInstructionTitle(copilot) = %q, want empty", got)
	}
	if got, ok := NativeInstructionSyncPath(root, schema.ProviderCopilot); ok || got != "" {
		t.Fatalf("NativeInstructionSyncPath(copilot) = %q/%v, want empty/false", got, ok)
	}

	claudeCandidates := NativeInstructionCandidates(root, schema.ProviderClaude)
	wantClaudeCandidates := []string{
		filepath.Join(root, "CLAUDE.md"),
		filepath.Join(root, ".claude", "CLAUDE.md"),
		filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.local.json"),
	}
	if !reflect.DeepEqual(claudeCandidates, wantClaudeCandidates) {
		t.Fatalf("NativeInstructionCandidates(claude) = %#v, want %#v", claudeCandidates, wantClaudeCandidates)
	}
	if got, ok := NativeInstructionSyncPath(root, schema.ProviderClaude); !ok || got != filepath.Join(root, ".claude", "CLAUDE.md") {
		t.Fatalf("NativeInstructionSyncPath(claude) = %q/%v", got, ok)
	}
	if got := NativeInstructionTitle(schema.ProviderCodex); got != "orxtr Synced Instructions" {
		t.Fatalf("NativeInstructionTitle(codex) = %q", got)
	}
}

func TestReadObservedSettingsForRun(t *testing.T) {
	got, ok, err := ReadObservedSettingsForRun(schema.ProviderClaude, filepath.Join(t.TempDir(), "missing.jsonl"), &schema.RunRecord{})
	if err != nil {
		t.Fatalf("ReadObservedSettingsForRun(claude) error = %v", err)
	}
	if ok || !reflect.DeepEqual(got, ObservedSettings{}) {
		t.Fatalf("ReadObservedSettingsForRun(claude) = %#v/%v, want empty/false", got, ok)
	}

	sessionPath := filepath.Join(t.TempDir(), "session.jsonl")
	data := "" +
		"{\"timestamp\":\"2026-03-22T12:00:00Z\",\"type\":\"turn_context\",\"payload\":{\"model\":\"gpt-5.4\",\"effort\":\"medium\"}}\n" +
		"{\"timestamp\":\"2026-03-22T12:05:00Z\",\"type\":\"turn_context\",\"payload\":{\"model\":\"gpt-5.4-mini\",\"effort\":\"xhigh\"}}\n"
	if err := os.WriteFile(sessionPath, []byte(data), 0o600); err != nil {
		t.Fatalf("WriteFile(session): %v", err)
	}

	got, ok, err = ReadObservedSettingsForRun(schema.ProviderCodex, sessionPath, &schema.RunRecord{
		StartedAt: "2026-03-22T12:04:59Z",
		EndedAt:   "2026-03-22T12:05:01Z",
	})
	if err != nil {
		t.Fatalf("ReadObservedSettingsForRun(codex) error = %v", err)
	}
	want := ObservedSettings{Model: "gpt-5.4-mini", Effort: "xhigh"}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadObservedSettingsForRun(codex) = %#v/%v, want %#v/true", got, ok, want)
	}

	_, ok, err = ReadObservedSettingsForRun(schema.ProviderCodex, filepath.Join(t.TempDir(), "missing.jsonl"), &schema.RunRecord{})
	if !ok {
		t.Fatal("ReadObservedSettingsForRun(codex missing file) ok = false, want true")
	}
	if err == nil {
		t.Fatal("ReadObservedSettingsForRun(codex missing file) error = nil, want failure")
	}
}
