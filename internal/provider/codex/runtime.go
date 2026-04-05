package codex

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

// Runtime wraps a core Provider with process management capabilities.
type Runtime struct {
	Cfg  schema.Config
	deps providerapi.ProcessDeps
}

// NewRuntime creates a Runtime that can start and manage codex processes.
func NewRuntime(cfg schema.Config, deps providerapi.ProcessDeps) *Runtime {
	return &Runtime{Cfg: cfg, deps: deps}
}

func (r *Runtime) core() *Provider {
	return New(r.Cfg, r.deps.ExecLookPath, r.deps.ExecCommandContext)
}

func (r *Runtime) Name() string { return r.core().Name() }
func (r *Runtime) Detect(ctx context.Context) (schema.Capabilities, error) {
	return r.core().Detect(ctx)
}

func (r *Runtime) DoctorDetect(ctx context.Context) (schema.Capabilities, error) {
	return r.Detect(ctx)
}

func (r *Runtime) Preflight(ctx context.Context) error {
	return r.PreflightWithSpec(ctx, providerapi.PreflightSpec{Mode: schema.ModeInspect})
}

func (r *Runtime) ResolvePermissions(mode string) schema.PermissionEvaluation {
	return r.core().ResolvePermissions(mode)
}

func (r *Runtime) PreflightWithSpec(ctx context.Context, preflightSpec providerapi.PreflightSpec) error {
	caps, err := r.DoctorDetect(ctx)
	if err != nil {
		return err
	}
	spec, cleanup, err := newPreflightSpec()
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "prepare codex preflight workspace", err)
	}
	defer cleanup()
	if strings.TrimSpace(preflightSpec.Mode) != "" {
		spec.Mode = strings.TrimSpace(preflightSpec.Mode)
	}

	preflightCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	failedCh := make(chan error, 1)
	var preflightErrMu sync.Mutex
	var preflightErr error
	setPreflightErr := func(err error) {
		if err == nil {
			return
		}
		preflightErrMu.Lock()
		if preflightErr == nil {
			preflightErr = err
		}
		preflightErrMu.Unlock()
	}
	currentPreflightErr := func() error {
		preflightErrMu.Lock()
		defer preflightErrMu.Unlock()
		return preflightErr
	}
	sink := func(event schema.ProviderEvent) error {
		switch event.Type {
		case "provider.thread.started", "provider.turn.started", "provider.item.started":
			select {
			case readyCh <- struct{}{}:
			default:
			}
		case "provider.error", "provider.turn.failed":
			detail := strings.TrimSpace(providerapi.ExtractString(event.Payload, "message", "error"))
			err := codexPreflightEventError(detail)
			if err == nil {
				return nil
			}
			setPreflightErr(err)
			select {
			case failedCh <- err:
			default:
			}
		}
		return nil
	}

	handle, err := r.StartWithArgs(preflightCtx, spec, r.core().BuildStartArgs(spec, caps), sink)
	if err != nil {
		return err
	}
	waitCh := make(chan schema.ExitStatus, 1)
	go func() {
		waitCh <- handle.Wait()
	}()

	stopHandle := func() {
		_ = handle.Interrupt(500 * time.Millisecond)
		<-waitCh
	}

	for {
		select {
		case <-readyCh:
			stopHandle()
			return nil
		case err := <-failedCh:
			stopHandle()
			return err
		case status := <-waitCh:
			if err := currentPreflightErr(); err != nil {
				return err
			}
			if status.ExitCode == 0 && status.Signal == "" {
				return nil
			}
			return errs.Wrap(errs.CodeProviderRuntime, "codex deep preflight ended before the session became ready", nil)
		case <-preflightCtx.Done():
			stopHandle()
			if err := currentPreflightErr(); err != nil {
				return err
			}
			return errs.Wrap(errs.CodeProviderRuntime, "codex deep preflight timed out before the session became ready", preflightCtx.Err())
		}
	}
}

func (r *Runtime) SandboxForMode(mode string) string { return r.core().SandboxForMode(mode) }
func (r *Runtime) BaseConfigArgs(caps schema.Capabilities) []string {
	return r.core().BaseConfigArgs(caps)
}

func (r *Runtime) Start(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	caps, err := r.Detect(ctx)
	if err != nil {
		return nil, err
	}
	return r.StartWithArgs(ctx, spec, r.core().BuildStartArgs(spec, caps), sink)
}

func (r *Runtime) Resume(ctx context.Context, spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
	caps, err := r.Detect(ctx)
	if err != nil {
		return nil, err
	}
	return r.StartWithArgs(ctx, spec, r.core().BuildResumeArgs(spec, caps, sessionID), sink)
}

func (r *Runtime) StartWithArgs(ctx context.Context, spec providerapi.RunSpec, args []string, sink providerapi.EventSink) (providerapi.Handle, error) {
	prompt, err := os.ReadFile(spec.CompiledPromptPath)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "read compiled prompt", err)
	}
	rawFile, err := os.OpenFile(spec.RawEventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "open provider raw event log", err)
	}
	stderrFile, err := os.OpenFile(spec.StderrPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		_ = rawFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "open provider stderr log", err)
	}

	cmd := r.deps.ExecCommandContext(ctx, r.Cfg.Providers.Codex.Command, args...)
	cmd.Env, err = providerapi.FilteredEnvForRun(os.Environ(), filepath.Dir(spec.ResultPath))
	if err != nil {
		_ = rawFile.Close()
		_ = stderrFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "prepare provider tool environment", err)
	}
	cmd.Dir = spec.WorkspaceRoot
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = rawFile.Close()
		_ = stderrFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "open provider stdout pipe", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = rawFile.Close()
		_ = stderrFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "open provider stderr pipe", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = rawFile.Close()
		_ = stderrFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "open provider stdin pipe", err)
	}
	if err := cmd.Start(); err != nil {
		_ = rawFile.Close()
		_ = stderrFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "start codex process", err)
	}

	handle := &CodexHandle{
		Cmd:             cmd,
		RawFile:         rawFile,
		StderrFile:      stderrFile,
		ResultPath:      spec.ResultPath,
		Verbose:         r.Cfg.UI.VerboseProviderStderr,
		WriteJSONAtomic: r.deps.WriteJSONAtomic,
		CmdWait:         r.deps.ExecCmdWait,
		Done:            make(chan struct{}),
		RunID:           spec.RunID,
		Sink:            sink,
	}
	handle.Wg.Add(3)
	go handle.WritePrompt(stdin, prompt)
	go handle.ReadStdout(stdout, spec.RunID, sink)
	go handle.ReadStderr(stderr)
	return handle, nil
}

type CodexHandle struct {
	Cmd             *exec.Cmd
	RawFile         *os.File
	StderrFile      *os.File
	ResultPath      string
	Verbose         bool
	WriteJSONAtomic func(string, any, os.FileMode) error
	CmdWait         func(*exec.Cmd) error
	Wg              sync.WaitGroup
	Done            chan struct{}
	Exit            schema.ExitStatus
	ExitMu          sync.Mutex
	RunID           string
	Sink            providerapi.EventSink
	FatalOnce       sync.Once
}

func (h *CodexHandle) PIDs() (int, int) {
	if h == nil {
		return os.Getpid(), 0
	}
	return providerapi.ProcessPIDs(h.Cmd)
}

func (h *CodexHandle) Interrupt(grace time.Duration) error {
	if h == nil {
		return nil
	}
	return providerapi.InterruptProcessGroup(h.Cmd, h.Done, grace)
}

func (h *CodexHandle) Wait() schema.ExitStatus {
	wait := h.CmdWait
	if wait == nil {
		wait = func(cmd *exec.Cmd) error { return cmd.Wait() }
	}
	h.Wg.Wait()
	status := providerapi.WaitProviderProcess(h.Cmd, wait)
	h.ensureResultFromRawEvents()
	_ = h.RawFile.Close()
	_ = h.StderrFile.Close()
	h.ExitMu.Lock()
	defer h.ExitMu.Unlock()
	defer close(h.Done)
	h.Exit = status
	return status
}

func (h *CodexHandle) ensureResultFromRawEvents() {
	if h == nil || h.ResultPath == "" || h.RawFile == nil {
		return
	}
	if h.resultFileIsUsable() {
		return
	}
	writeJSON := h.WriteJSONAtomic
	if writeJSON == nil {
		writeJSON = providerapi.DefaultWriteJSONAtomic
	}
	_ = h.RawFile.Sync()
	data, err := os.ReadFile(h.RawFile.Name())
	if err != nil {
		return
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var recovered *schema.ProviderResult
	sawTurnCompleted := false
	sawTurnFailed := false
	for scanner.Scan() {
		event, status := ParseJSONL("", scanner.Text())
		if status != ParseOK {
			continue
		}
		switch event.Type {
		case "provider.turn.completed":
			sawTurnCompleted = true
		case "provider.turn.failed":
			sawTurnFailed = true
		}
		if result, ok := ExtractAgentMessageResult(event.Payload); ok {
			candidate := *result
			recovered = &candidate
		}
	}
	if recovered == nil || !sawTurnCompleted || sawTurnFailed {
		return
	}
	recovered.Warnings = append([]string{
		"Recovered Codex structured result from raw event fallback; output-last-message was missing.",
	}, recovered.Warnings...)
	_ = writeJSON(h.ResultPath, recovered, 0o600)
}

func (h *CodexHandle) resultFileIsUsable() bool {
	if h == nil || h.ResultPath == "" {
		return false
	}
	data, err := os.ReadFile(h.ResultPath)
	if err != nil {
		return false
	}
	result, ok := ParseResultText(string(data))
	return ok && validateProviderResult(result)
}

func (h *CodexHandle) WritePrompt(stdin io.WriteCloser, prompt []byte) {
	defer h.Wg.Done()
	providerapi.WriteProviderPrompt(stdin, prompt)
}

func (h *CodexHandle) ReadStdout(stdout io.Reader, runID string, sink providerapi.EventSink) {
	defer h.Wg.Done()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	seq := 0
	for scanner.Scan() {
		line := scanner.Text()
		_, _ = h.RawFile.WriteString(line + "\n")
		event, status := ParseJSONL(runID, line)
		if status == ParseIgnored {
			continue
		}
		if status == ParseInvalid {
			seq++
			_ = sink(schema.ProviderEvent{
				Seq:    seq,
				TS:     schema.NowRFC3339(time.Now()),
				RunID:  runID,
				Source: "provider.codex",
				Type:   "provider.error",
				Payload: map[string]any{
					"message": "failed to parse provider jsonl line",
					"line":    line,
				},
			})
			continue
		}
		seq++
		event.Seq = seq
		if err := sink(event); err != nil {
			// Keep draining stdout even when event persistence fails so later
			// provider lifecycle output is not discarded.
			continue
		}
	}
	if err := scanner.Err(); err != nil {
		_ = sink(schema.ProviderEvent{
			Seq:    seq + 1,
			TS:     schema.NowRFC3339(time.Now()),
			RunID:  runID,
			Source: "provider.codex",
			Type:   "provider.error",
			Payload: map[string]any{
				"message": "provider stdout scan error",
				"error":   err.Error(),
			},
		})
	}
}

func (h *CodexHandle) ReadStderr(stderr io.Reader) {
	defer h.Wg.Done()
	reader := bufio.NewReader(stderr)
	for {
		line, err := reader.ReadString('\n')
		if line != "" {
			_, _ = h.StderrFile.WriteString(line)
			if h.Verbose {
				_, _ = os.Stderr.WriteString(line)
			}
			if message := codexFatalStderrMessage(line); message != "" {
				h.reportFatalStderr(message)
			}
		}
		if err != nil {
			if err != io.EOF && err.Error() != "" {
				_, _ = h.StderrFile.WriteString(err.Error())
				if h.Verbose {
					_, _ = os.Stderr.WriteString(err.Error())
				}
			}
			return
		}
	}
}

func (h *CodexHandle) reportFatalStderr(message string) {
	if h == nil || strings.TrimSpace(message) == "" {
		return
	}
	h.FatalOnce.Do(func() {
		if h.Sink != nil {
			_ = h.Sink(schema.ProviderEvent{
				TS:     schema.NowRFC3339(time.Now()),
				RunID:  h.RunID,
				Source: "provider.codex",
				Type:   "provider.error",
				Payload: map[string]any{
					"message":      message,
					"stderr_class": "fatal_auth",
				},
			})
		}
		if h.Cmd != nil && h.Cmd.Process != nil && h.Cmd.Process.Pid > 0 {
			_ = syscall.Kill(-h.Cmd.Process.Pid, syscall.SIGTERM)
		}
	})
}

func codexFatalStderrMessage(line string) string {
	return codexAuthFailureMessage(line)
}

func codexAuthFailureMessage(text string) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	switch {
	case strings.Contains(lower, "refresh_token_reused"),
		strings.Contains(lower, "access token could not be refreshed"),
		strings.Contains(lower, "please try signing in again"),
		strings.Contains(lower, "please log out and sign in again"),
		strings.Contains(lower, "sign in again with `codex auth`"),
		strings.Contains(lower, "authentication failed during execution"):
		return "Codex authentication failed during execution: sign in again with `codex auth`, then retry the run."
	default:
		return ""
	}
}

func codexPreflightEventError(detail string) error {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return nil
	}
	if message := codexAuthFailureMessage(detail); message != "" {
		return errs.Wrap(errs.CodeProviderAuthRequired, "codex deep preflight failed", errors.New(message))
	}
	return errs.Wrap(errs.CodeProviderRuntime, "codex deep preflight failed", errors.New(detail))
}

func newPreflightSpec() (providerapi.RunSpec, func(), error) {
	root, err := os.MkdirTemp("", "orxtr-codex-preflight-")
	if err != nil {
		return providerapi.RunSpec{}, nil, err
	}
	spec := providerapi.RunSpec{
		RunID:              "run_codex_preflight",
		WorkspaceRoot:      root,
		InvocationCWD:      root,
		CompiledPromptPath: filepath.Join(root, "prompt.md"),
		SchemaPath:         filepath.Join(root, "schema.json"),
		ResultPath:         filepath.Join(root, "result.json"),
		RawEventsPath:      filepath.Join(root, "events.jsonl"),
		StderrPath:         filepath.Join(root, "stderr.log"),
		Mode:               schema.ModeInspect,
		RuleSet:            "base",
		AllowOutsideGit:    true,
	}
	if err := os.WriteFile(spec.CompiledPromptPath, []byte("Reply with one short sentence.\n"), 0o600); err != nil {
		_ = os.RemoveAll(root)
		return providerapi.RunSpec{}, nil, err
	}
	if err := os.WriteFile(spec.SchemaPath, []byte(`{"type":"object"}`), 0o600); err != nil {
		_ = os.RemoveAll(root)
		return providerapi.RunSpec{}, nil, err
	}
	return spec, func() { _ = os.RemoveAll(root) }, nil
}
