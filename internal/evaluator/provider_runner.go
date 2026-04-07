package evaluator

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/ids"
	"github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type providerRunner struct {
	cfg         schema.Config
	providerFor func(schema.Config, string) (providerapi.Provider, error)
	tempDir     func(string, string) (string, error)
	removeAll   func(string) error
	writeFile   func(string, []byte, os.FileMode) error
	readFile    func(string) ([]byte, error)
	now         func() time.Time
}

func newProviderRunner(cfg schema.Config) Runner {
	processDeps := providerapi.ProcessDeps{
		ExecLookPath:       exec.LookPath,
		ExecCommandContext: exec.CommandContext,
		ExecCmdWait:        func(cmd *exec.Cmd) error { return cmd.Wait() },
		WriteJSONAtomic:    providerapi.DefaultWriteJSONAtomic,
	}
	return &providerRunner{
		cfg: cfg,
		providerFor: func(cfg schema.Config, name string) (providerapi.Provider, error) {
			return provider.NewRuntime(cfg, name, processDeps)
		},
		tempDir:   os.MkdirTemp,
		removeAll: os.RemoveAll,
		writeFile: os.WriteFile,
		readFile:  os.ReadFile,
		now:       time.Now,
	}
}

func (r *providerRunner) Run(ctx context.Context, input RunInput) (*RunOutput, error) {
	if r == nil {
		return nil, evaluatorInternalError("missing evaluator runner", nil)
	}
	providerName := evaluatorProviderName(r.cfg)

	root, err := r.tempDir("", "orxtr-evaluator-"+tempDirSuffix(input.Purpose)+"-")
	if err != nil {
		return nil, evaluatorInternalError("create evaluator temp dir", err)
	}
	cleanup := false
	defer func() {
		if cleanup {
			_ = r.removeAll(root)
		}
	}()

	now := r.now()
	runID := ids.RunID(now)
	promptPath := filepath.Join(root, "prompt.compiled.md")
	schemaPath := filepath.Join(root, "schema.json")
	resultPath := filepath.Join(root, "result.json")
	rawEventsPath := filepath.Join(root, "provider.stdout.jsonl")
	stderrPath := filepath.Join(root, "provider.stderr.log")
	statusPath := filepath.Join(root, "evaluator.status.json")

	prompt := rulepkg.BuildCompiledPrompt("", []byte("{}"), input.Prompt)
	if err := r.writeFile(promptPath, prompt, 0o600); err != nil {
		return nil, evaluatorInternalError("write evaluator prompt", err)
	}
	if err := r.writeFile(schemaPath, rulepkg.EvaluatorStructuredResultSchema(), 0o600); err != nil {
		return nil, evaluatorInternalError("write evaluator schema", err)
	}
	tracker := newRuntimeStatusTracker(r.now, r.writeFile, input.Purpose, providerName, evaluatorModelName(r.cfg), runID, statusPath, runtimeStatusPaths{
		Root:      root,
		Prompt:    promptPath,
		Schema:    schemaPath,
		Result:    resultPath,
		RawEvents: rawEventsPath,
		Stderr:    stderrPath,
		Status:    statusPath,
	}, evaluatorHeartbeatInterval(r.cfg), evaluatorQuietThreshold(r.cfg))
	tracker.persist()

	providerRuntime, err := r.providerFor(r.cfg, providerName)
	if err != nil {
		tracker.noteError(err)
		return nil, wrapEvaluatorError(errs.CodeProviderRuntime, tracker.summary(), err)
	}

	spec := providerapi.RunSpec{
		RunID:              runID,
		WorkspaceRoot:      root,
		InvocationCWD:      root,
		CompiledPromptPath: promptPath,
		SchemaPath:         schemaPath,
		ResultPath:         resultPath,
		RawEventsPath:      rawEventsPath,
		StderrPath:         stderrPath,
		StartedAt:          now,
		Mode:               schema.ModeInspect,
		RuleSet:            "base",
		AllowOutsideGit:    true,
		Model:              r.cfg.Evaluator.Model,
		Effort:             evaluatorEffortName(r.cfg),
	}

	started := time.Now()
	var sinkMu sync.Mutex
	handle, err := providerRuntime.Start(ctx, spec, func(event schema.ProviderEvent) error {
		sinkMu.Lock()
		defer sinkMu.Unlock()
		tracker.noteEvent(event)
		return nil
	})
	if err != nil {
		tracker.noteError(err)
		return nil, wrapEvaluatorError(errs.CodeProviderRuntime, "start evaluator provider run: "+tracker.summary(), err)
	}
	supervisorPID, providerPID := handle.PIDs()
	tracker.noteHandle(supervisorPID, providerPID)
	stopHeartbeat := make(chan struct{})
	go func() {
		interval := evaluatorHeartbeatInterval(r.cfg)
		if interval <= 0 {
			interval = 2 * time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				tracker.heartbeatTick()
			case <-stopHeartbeat:
				return
			}
		}
	}()
	exit := handle.Wait()
	close(stopHeartbeat)
	tracker.noteExit(exit)
	if exit.ExitCode != 0 || exit.Signal != "" {
		tracker.noteErrorText(fmt.Sprintf("provider exited with exit=%d signal=%q", exit.ExitCode, exit.Signal))
		return nil, wrapEvaluatorError(errs.CodeProviderRuntime, fmt.Sprintf("evaluator provider run failed (exit=%d signal=%q): %s", exit.ExitCode, exit.Signal, tracker.summary()), nil)
	}

	rawProviderResult, result, err := r.loadProviderResult(resultPath)
	if err != nil {
		tracker.noteError(err)
		return nil, evaluatorResultError(tracker.summary(), err)
	}
	inputTokens, outputTokens, ok := r.readTokenUsage(rawEventsPath)
	tracker.noteResultReady()
	cleanup = true

	meta := EvalMeta{
		Model:       evaluatorModelName(r.cfg),
		Latency:     time.Since(started),
		RawResponse: rawProviderResult,
	}
	if ok {
		meta.InputTokens = inputTokens
		meta.OutputTokens = outputTokens
	}

	return &RunOutput{
		ProviderResult:    result,
		RawProviderResult: rawProviderResult,
		RawPayload:        primaryEvaluatorPayload(result),
		PayloadSource:     primaryEvaluatorPayloadSource(result),
		Meta:              meta,
	}, nil
}

func primaryEvaluatorPayload(result *schema.ProviderResult) string {
	if result == nil {
		return ""
	}
	return strings.TrimSpace(result.EvaluatorPayload)
}

func primaryEvaluatorPayloadSource(result *schema.ProviderResult) string {
	return payloadSourceProviderEvaluator
}

func tempDirSuffix(purpose string) string {
	switch purpose {
	case "post_run", "phase_completion", "gate_triage", "failure_triage", "conflict_triage", "stall_recovery":
		return purpose
	default:
		return "run"
	}
}

func (r *providerRunner) loadProviderResult(path string) (string, *schema.ProviderResult, error) {
	data, err := r.readFile(path)
	if err != nil {
		return "", nil, evaluatorResultError("read evaluator result", err)
	}
	result, err := schema.ParseProviderResultJSON(data)
	if err != nil {
		return "", nil, evaluatorResultError("parse evaluator result", err)
	}
	if err := schema.ValidateProviderResult(result); err != nil {
		return "", nil, evaluatorResultError("validate evaluator result", err)
	}
	return string(data), result, nil
}

func (r *providerRunner) readTokenUsage(path string) (int, int, bool) {
	if r == nil || r.readFile == nil || strings.TrimSpace(path) == "" {
		return 0, 0, false
	}
	data, err := r.readFile(path)
	if err != nil || len(data) == 0 {
		return 0, 0, false
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	maxToken := 1024 * 1024
	scanner.Buffer(make([]byte, 0, 64*1024), maxToken)
	found := false
	inputTokens := 0
	outputTokens := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var payload any
		if err := json.Unmarshal([]byte(line), &payload); err != nil {
			continue
		}
		in, out, ok := tokenUsageFromValue(payload)
		if !ok {
			continue
		}
		inputTokens = in
		outputTokens = out
		found = true
	}
	if !found {
		return 0, 0, false
	}
	if err := scanner.Err(); err != nil {
		return 0, 0, false
	}
	return inputTokens, outputTokens, true
}

func tokenUsageFromValue(value any) (int, int, bool) {
	switch typed := value.(type) {
	case map[string]any:
		if in, out, ok := tokenUsageFromMap(typed); ok {
			return in, out, true
		}
		for _, nested := range typed {
			if in, out, ok := tokenUsageFromValue(nested); ok {
				return in, out, true
			}
		}
	case []any:
		for _, nested := range typed {
			if in, out, ok := tokenUsageFromValue(nested); ok {
				return in, out, true
			}
		}
	}
	return 0, 0, false
}

func tokenUsageFromMap(payload map[string]any) (int, int, bool) {
	if payload == nil {
		return 0, 0, false
	}
	if usageRaw, ok := payload["usage"]; ok {
		if usage, ok := usageRaw.(map[string]any); ok {
			if in, out, ok := parseTokenUsageMap(usage); ok {
				return in, out, true
			}
		}
	}
	return parseTokenUsageMap(payload)
}

func parseTokenUsageMap(payload map[string]any) (int, int, bool) {
	if payload == nil {
		return 0, 0, false
	}
	input, inOK := firstIntValue(payload,
		"input_tokens", "prompt_tokens", "promptTokens", "inputTokens", "prompt_token_count",
	)
	output, outOK := firstIntValue(payload,
		"output_tokens", "completion_tokens", "completionTokens", "outputTokens", "completion_token_count",
	)
	if inOK || outOK {
		return input, output, true
	}
	total, totalOK := firstIntValue(payload, "total_tokens", "totalTokens")
	if totalOK {
		return total, 0, true
	}
	return 0, 0, false
}

func firstIntValue(payload map[string]any, keys ...string) (int, bool) {
	for _, key := range keys {
		value, ok := payload[key]
		if !ok {
			continue
		}
		if parsed, ok := normalizeIntValue(value); ok {
			return parsed, true
		}
	}
	return 0, false
}

func normalizeIntValue(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int32:
		return int(typed), true
	case int64:
		return int(typed), true
	case float64:
		return int(typed), true
	case json.Number:
		v, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return int(v), true
	case string:
		v, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0, false
		}
		return v, true
	default:
		return 0, false
	}
}
