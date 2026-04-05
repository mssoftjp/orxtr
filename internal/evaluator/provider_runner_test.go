package evaluator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestProviderRunnerRejectsFailedRunEvenWithStructuredResult(t *testing.T) {
	now := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	runner := &providerRunner{
		cfg: schema.Config{
			Evaluator: schema.EvaluatorConfig{
				Enabled:        true,
				Provider:       schema.ProviderCodex,
				TimeoutSeconds: 15,
			},
		},
		providerFor: func(schema.Config, string) (providerapi.Provider, error) {
			return fakeEvaluatorProvider{
				startFn: func(_ context.Context, spec providerapi.RunSpec, _ providerapi.EventSink) (providerapi.Handle, error) {
					if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"human summary","evaluator_payload":"{\"should_continue\":true,\"continue_reason\":\"\",\"escalation\":{\"needed\":false,\"trigger\":\"\",\"reason\":\"\"},\"questions\":[],\"constraints\":{\"forbidden_violations\":[],\"missing_outputs\":[]},\"confidence\":0.9}","next_action":"none","questions":[],"warnings":[]}`), 0o600); err != nil {
						t.Fatalf("WriteFile(result): %v", err)
					}
					return fakeEvaluatorHandle{exit: schema.ExitStatus{ExitCode: 1}}, nil
				},
			}, nil
		},
		tempDir:   os.MkdirTemp,
		removeAll: os.RemoveAll,
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       func() time.Time { return now },
	}

	if _, err := runner.Run(context.Background(), RunInput{Purpose: "post_run", Prompt: "Assess this run"}); err == nil {
		t.Fatal("Run() unexpectedly succeeded")
	}
}

func TestProviderRunnerWaitsPastQuietThresholdWhileProviderKeepsRunning(t *testing.T) {
	now := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	runner := &providerRunner{
		cfg: schema.Config{
			HeartbeatIntervalSeconds: 1,
			Evaluator: schema.EvaluatorConfig{
				Enabled:        true,
				Provider:       schema.ProviderCodex,
				TimeoutSeconds: 1,
			},
		},
		providerFor: func(schema.Config, string) (providerapi.Provider, error) {
			return fakeEvaluatorProvider{
				startFn: func(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					_ = sink(schema.ProviderEvent{
						TS:        schema.NowRFC3339(now),
						RunID:     spec.RunID,
						Type:      "provider.thread.started",
						SessionID: "session-progress",
					})
					return fakeEvaluatorHandle{waitFn: func() schema.ExitStatus {
						select {
						case <-time.After(1100 * time.Millisecond):
							_ = os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"human summary","evaluator_payload":"{\"should_continue\":true,\"continue_reason\":\"\",\"escalation\":{\"needed\":false,\"trigger\":\"\",\"reason\":\"\"},\"questions\":[],\"constraints\":{\"forbidden_violations\":[],\"missing_outputs\":[]},\"confidence\":0.9}","next_action":"none","questions":[],"warnings":[]}`), 0o600)
							return schema.ExitStatus{}
						case <-ctx.Done():
							return schema.ExitStatus{ExitCode: 124, Signal: "context_done"}
						}
					}}, nil
				},
			}, nil
		},
		tempDir:   os.MkdirTemp,
		removeAll: os.RemoveAll,
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       func() time.Time { return now },
	}

	got, err := runner.Run(context.Background(), RunInput{Purpose: "post_run", Prompt: "Assess this run"})
	if err != nil {
		t.Fatalf("Run() = %v, want success", err)
	}
	if got == nil || got.ProviderResult == nil || got.ProviderResult.TaskState != schema.TaskDone {
		t.Fatalf("result = %#v", got)
	}
}

func TestProviderRunnerKeepsFailureWorkspaceAndWritesStatus(t *testing.T) {
	now := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	root := filepath.Join(t.TempDir(), "evaluator-root")
	var removed bool
	runner := &providerRunner{
		cfg: schema.Config{
			HeartbeatIntervalSeconds: 1,
			Evaluator: schema.EvaluatorConfig{
				Enabled:        true,
				Provider:       schema.ProviderCodex,
				TimeoutSeconds: 5,
			},
		},
		providerFor: func(schema.Config, string) (providerapi.Provider, error) {
			return fakeEvaluatorProvider{
				startFn: func(_ context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
					_ = sink(schema.ProviderEvent{
						TS:        schema.NowRFC3339(now),
						RunID:     spec.RunID,
						Type:      "provider.thread.started",
						SessionID: "session-progress",
					})
					_ = sink(schema.ProviderEvent{
						TS:    schema.NowRFC3339(now.Add(time.Second)),
						RunID: spec.RunID,
						Type:  "provider.item.completed",
						Payload: map[string]any{
							"message": "read prompt",
						},
					})
					return fakeEvaluatorHandle{exit: schema.ExitStatus{ExitCode: 9, Signal: "killed"}}, nil
				},
			}, nil
		},
		tempDir: func(string, string) (string, error) {
			if err := os.MkdirAll(root, 0o700); err != nil {
				return "", err
			}
			return root, nil
		},
		removeAll: func(path string) error {
			removed = true
			return os.RemoveAll(path)
		},
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       func() time.Time { return now },
	}

	_, err := runner.Run(context.Background(), RunInput{Purpose: "gate_triage", Prompt: "Assess this run"})
	if err == nil {
		t.Fatal("Run() unexpectedly succeeded")
	}
	if removed {
		t.Fatal("failure workspace was removed")
	}
	if !strings.Contains(err.Error(), "evaluator.status.json") {
		t.Fatalf("error = %q, want status path", err)
	}
	statusPath := filepath.Join(root, "evaluator.status.json")
	data, readErr := os.ReadFile(statusPath)
	if readErr != nil {
		t.Fatalf("ReadFile(status): %v", readErr)
	}
	var status runtimeStatusSnapshot
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if status.State != evaluatorStateFailed {
		t.Fatalf("status.State = %q, want %q", status.State, evaluatorStateFailed)
	}
	if status.LastEventType != "provider.item.completed" {
		t.Fatalf("status.LastEventType = %q", status.LastEventType)
	}
}

func TestProviderRunnerPassesConfiguredEffort(t *testing.T) {
	now := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	var captured providerapi.RunSpec
	runner := &providerRunner{
		cfg: schema.Config{
			Evaluator: schema.EvaluatorConfig{
				Enabled:        true,
				Provider:       schema.ProviderCodex,
				Model:          "gpt-5.4",
				Effort:         "xhigh",
				TimeoutSeconds: 15,
			},
		},
		providerFor: func(schema.Config, string) (providerapi.Provider, error) {
			return fakeEvaluatorProvider{
				startFn: func(_ context.Context, spec providerapi.RunSpec, _ providerapi.EventSink) (providerapi.Handle, error) {
					captured = spec
					if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"human summary","evaluator_payload":"{\"should_continue\":true,\"continue_reason\":\"\",\"escalation\":{\"needed\":false,\"trigger\":\"\",\"reason\":\"\"},\"questions\":[],\"constraints\":{\"forbidden_violations\":[],\"missing_outputs\":[]},\"confidence\":0.9}","next_action":"none","questions":[],"warnings":[]}`), 0o600); err != nil {
						t.Fatalf("WriteFile(result): %v", err)
					}
					return fakeEvaluatorHandle{exit: schema.ExitStatus{}}, nil
				},
			}, nil
		},
		tempDir:   os.MkdirTemp,
		removeAll: os.RemoveAll,
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       func() time.Time { return now },
	}

	if _, err := runner.Run(context.Background(), RunInput{Purpose: "phase_completion", Prompt: "Assess this run"}); err != nil {
		t.Fatalf("Run() = %v, want success", err)
	}
	if captured.Effort != "xhigh" {
		t.Fatalf("captured.Effort = %q, want %q", captured.Effort, "xhigh")
	}
}

func TestProviderRunnerCapturesTokenUsageFromRawEvents(t *testing.T) {
	now := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	runner := &providerRunner{
		cfg: schema.Config{
			Evaluator: schema.EvaluatorConfig{
				Enabled:        true,
				Provider:       schema.ProviderCodex,
				TimeoutSeconds: 15,
			},
		},
		providerFor: func(schema.Config, string) (providerapi.Provider, error) {
			return fakeEvaluatorProvider{
				startFn: func(_ context.Context, spec providerapi.RunSpec, _ providerapi.EventSink) (providerapi.Handle, error) {
					if err := os.WriteFile(spec.RawEventsPath, []byte("{\"type\":\"response.completed\",\"usage\":{\"input_tokens\":321,\"output_tokens\":123}}\n"), 0o600); err != nil {
						t.Fatalf("WriteFile(raw events): %v", err)
					}
					if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"human summary","evaluator_payload":"{\"should_continue\":true,\"continue_reason\":\"\",\"escalation\":{\"needed\":false,\"trigger\":\"\",\"reason\":\"\"},\"questions\":[],\"constraints\":{\"forbidden_violations\":[],\"missing_outputs\":[]},\"confidence\":0.9}","next_action":"none","questions":[],"warnings":[]}`), 0o600); err != nil {
						t.Fatalf("WriteFile(result): %v", err)
					}
					return fakeEvaluatorHandle{exit: schema.ExitStatus{}}, nil
				},
			}, nil
		},
		tempDir:   os.MkdirTemp,
		removeAll: os.RemoveAll,
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       func() time.Time { return now },
	}

	got, err := runner.Run(context.Background(), RunInput{Purpose: "post_run", Prompt: "Assess this run"})
	if err != nil {
		t.Fatalf("Run() = %v, want success", err)
	}
	if got.Meta.InputTokens != 321 || got.Meta.OutputTokens != 123 {
		t.Fatalf("meta tokens = in=%d out=%d, want in=321 out=123", got.Meta.InputTokens, got.Meta.OutputTokens)
	}
}

func TestProviderRunnerLoadProviderResultIgnoresNonStringArtifacts(t *testing.T) {
	runner := &providerRunner{
		readFile: func(string) ([]byte, error) {
			return []byte(`{
				"task_state":"done",
				"summary_md":"human summary",
				"evaluator_payload":"{\"should_continue\":true}",
				"next_action":"none",
				"questions":[],
				"warnings":[],
				"artifacts":{
					"phase_completion.json":"/tmp/phase_completion.json",
					"focused_verification":["go test ./internal/phase"]
				}
			}`), nil
		},
	}

	raw, result, err := runner.loadProviderResult("/tmp/result.json")
	if err != nil {
		t.Fatalf("loadProviderResult() = %v, want success", err)
	}
	if !strings.Contains(raw, `"evaluator_payload":"{\"should_continue\":true}"`) {
		t.Fatalf("raw provider result = %q", raw)
	}
	if len(result.Artifacts) != 1 {
		t.Fatalf("len(Artifacts) = %d, want 1 (%#v)", len(result.Artifacts), result.Artifacts)
	}
	if got := result.Artifacts["phase_completion.json"]; got != "/tmp/phase_completion.json" {
		t.Fatalf("Artifacts[phase_completion.json] = %q", got)
	}
	if _, ok := result.Artifacts["focused_verification"]; ok {
		t.Fatalf("Artifacts should ignore non-string entries: %#v", result.Artifacts)
	}
}

func TestProviderRunnerReturnsRawProviderEnvelopeAndPayload(t *testing.T) {
	now := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	resultJSON := `{"task_state":"done","summary_md":"Evaluator recommends continuing after a clean run.","evaluator_payload":"{\"should_continue\":true,\"continue_reason\":\"ok\",\"escalation\":{\"needed\":false,\"trigger\":\"\",\"reason\":\"\"},\"questions\":[],\"constraints\":{\"forbidden_violations\":[],\"missing_outputs\":[]},\"confidence\":0.9}","next_action":"none","questions":[],"warnings":[]}`
	runner := &providerRunner{
		cfg: schema.Config{
			Evaluator: schema.EvaluatorConfig{
				Enabled:        true,
				Provider:       schema.ProviderCodex,
				TimeoutSeconds: 15,
			},
		},
		providerFor: func(schema.Config, string) (providerapi.Provider, error) {
			return fakeEvaluatorProvider{
				startFn: func(_ context.Context, spec providerapi.RunSpec, _ providerapi.EventSink) (providerapi.Handle, error) {
					if err := os.WriteFile(spec.ResultPath, []byte(resultJSON), 0o600); err != nil {
						t.Fatalf("WriteFile(result): %v", err)
					}
					return fakeEvaluatorHandle{exit: schema.ExitStatus{}}, nil
				},
			}, nil
		},
		tempDir:   os.MkdirTemp,
		removeAll: os.RemoveAll,
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       func() time.Time { return now },
	}

	got, err := runner.Run(context.Background(), RunInput{Purpose: "post_run", Prompt: "Assess this run"})
	if err != nil {
		t.Fatalf("Run() = %v, want success", err)
	}
	if got.RawProviderResult != resultJSON {
		t.Fatalf("RawProviderResult = %q", got.RawProviderResult)
	}
	if got.Meta.RawResponse != resultJSON {
		t.Fatalf("Meta.RawResponse = %q", got.Meta.RawResponse)
	}
	if got.RawPayload != strings.TrimSpace(got.ProviderResult.EvaluatorPayload) {
		t.Fatalf("RawPayload = %q EvaluatorPayload = %q", got.RawPayload, got.ProviderResult.EvaluatorPayload)
	}
	if got.PayloadSource != payloadSourceProviderEvaluator {
		t.Fatalf("PayloadSource = %q", got.PayloadSource)
	}
}

func TestProviderRunnerLeavesRawPayloadEmptyWhenEvaluatorPayloadIsMissing(t *testing.T) {
	now := time.Date(2026, 3, 22, 12, 0, 0, 0, time.UTC)
	resultJSON := `{"task_state":"done","summary_md":"Fallback summary payload","next_action":"none","questions":[],"warnings":[]}`
	runner := &providerRunner{
		cfg: schema.Config{
			Evaluator: schema.EvaluatorConfig{
				Enabled:        true,
				Provider:       schema.ProviderCodex,
				TimeoutSeconds: 15,
			},
		},
		providerFor: func(schema.Config, string) (providerapi.Provider, error) {
			return fakeEvaluatorProvider{
				startFn: func(_ context.Context, spec providerapi.RunSpec, _ providerapi.EventSink) (providerapi.Handle, error) {
					if err := os.WriteFile(spec.ResultPath, []byte(resultJSON), 0o600); err != nil {
						t.Fatalf("WriteFile(result): %v", err)
					}
					return fakeEvaluatorHandle{exit: schema.ExitStatus{}}, nil
				},
			}, nil
		},
		tempDir:   os.MkdirTemp,
		removeAll: os.RemoveAll,
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       func() time.Time { return now },
	}

	got, err := runner.Run(context.Background(), RunInput{Purpose: "post_run", Prompt: "Assess this run"})
	if err != nil {
		t.Fatalf("Run() = %v, want success", err)
	}
	if got.RawPayload != "" {
		t.Fatalf("RawPayload = %q, want empty", got.RawPayload)
	}
	if got.PayloadSource != payloadSourceProviderEvaluator {
		t.Fatalf("PayloadSource = %q", got.PayloadSource)
	}
}

func TestTokenUsageFromValue(t *testing.T) {
	cases := []struct {
		name     string
		value    any
		wantIn   int
		wantOut  int
		wantOkay bool
	}{
		{
			name: "nested usage map",
			value: map[string]any{
				"type": "response.completed",
				"data": map[string]any{
					"usage": map[string]any{"input_tokens": 12, "output_tokens": 5},
				},
			},
			wantIn:   12,
			wantOut:  5,
			wantOkay: true,
		},
		{
			name: "array fallback",
			value: []any{
				"skip",
				map[string]any{"total_tokens": 33},
			},
			wantIn:   33,
			wantOut:  0,
			wantOkay: true,
		},
		{
			name:  "no usage",
			value: map[string]any{"message": "none"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, out, ok := tokenUsageFromValue(tc.value)
			if in != tc.wantIn || out != tc.wantOut || ok != tc.wantOkay {
				t.Fatalf("tokenUsageFromValue() = %d, %d, %v; want %d, %d, %v", in, out, ok, tc.wantIn, tc.wantOut, tc.wantOkay)
			}
		})
	}
}

func TestNormalizeIntValue(t *testing.T) {
	cases := []struct {
		name     string
		value    any
		want     int
		wantOkay bool
	}{
		{name: "int", value: int(3), want: 3, wantOkay: true},
		{name: "int32", value: int32(4), want: 4, wantOkay: true},
		{name: "int64", value: int64(5), want: 5, wantOkay: true},
		{name: "float64", value: float64(6), want: 6, wantOkay: true},
		{name: "json number", value: json.Number("7"), want: 7, wantOkay: true},
		{name: "string", value: " 8 ", want: 8, wantOkay: true},
		{name: "invalid string", value: "x", wantOkay: false},
		{name: "invalid json number", value: json.Number("1.5"), wantOkay: false},
		{name: "unsupported type", value: true, wantOkay: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := normalizeIntValue(tc.value)
			if got != tc.want || ok != tc.wantOkay {
				t.Fatalf("normalizeIntValue(%#v) = %d, %v; want %d, %v", tc.value, got, ok, tc.want, tc.wantOkay)
			}
		})
	}
}

type fakeEvaluatorProvider struct {
	startFn func(context.Context, providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error)
}

func (f fakeEvaluatorProvider) Name() string { return "fake" }

func (f fakeEvaluatorProvider) Detect(context.Context) (schema.Capabilities, error) {
	return schema.Capabilities{}, nil
}

func (f fakeEvaluatorProvider) Start(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	return f.startFn(ctx, spec, sink)
}

func (f fakeEvaluatorProvider) Resume(context.Context, providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
	return nil, nil
}

type fakeEvaluatorHandle struct {
	exit   schema.ExitStatus
	waitFn func() schema.ExitStatus
}

func (f fakeEvaluatorHandle) PIDs() (int, int) { return 1, 2 }

func (f fakeEvaluatorHandle) Interrupt(time.Duration) error { return nil }

func (f fakeEvaluatorHandle) Wait() schema.ExitStatus {
	if f.waitFn != nil {
		return f.waitFn()
	}
	return f.exit
}
