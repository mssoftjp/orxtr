package claude

import (
	"bufio"
	"bytes"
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

// Use Claude's cheapest family alias for deep readiness probes. This keeps
// `doctor --deep` on the low-cost path without coupling to a version-pinned
// model ID that may churn underneath the CLI.
const deepPreflightModel = "haiku"

// NewRuntime creates a Runtime that can start and manage claude processes.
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
	if _, err := r.DoctorDetect(ctx); err != nil {
		return err
	}
	spec, cleanup, err := newPreflightSpec()
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "prepare claude preflight workspace", err)
	}
	defer cleanup()
	spec.Model = deepPreflightModel
	if strings.TrimSpace(preflightSpec.Mode) != "" {
		spec.Mode = strings.TrimSpace(preflightSpec.Mode)
	}

	args, err := r.core().BuildArgs(spec, "")
	if err != nil {
		return err
	}

	preflightCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return r.runPreflight(preflightCtx, spec, args)
}

func (r *Runtime) BuildArgs(spec providerapi.RunSpec, sessionID string) ([]string, error) {
	return r.core().BuildArgs(spec, sessionID)
}

func (r *Runtime) ModeArgs(mode string) []string { return r.core().ModeArgs(mode) }

func (r *Runtime) Start(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	if _, err := r.Detect(ctx); err != nil {
		return nil, err
	}
	args, err := r.core().BuildArgs(spec, "")
	if err != nil {
		return nil, err
	}
	return r.StartWithArgs(ctx, spec, args, sink)
}

func (r *Runtime) Resume(ctx context.Context, spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
	if _, err := r.Detect(ctx); err != nil {
		return nil, err
	}
	args, err := r.core().BuildArgs(spec, sessionID)
	if err != nil {
		return nil, err
	}
	return r.StartWithArgs(ctx, spec, args, sink)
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

	cmd := r.deps.ExecCommandContext(ctx, r.Cfg.Providers.Claude.Command, args...)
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
		return nil, errs.Wrap(errs.CodeInternal, "start claude process", err)
	}

	handle := &ClaudeHandle{
		Cmd:             cmd,
		RawFile:         rawFile,
		StderrFile:      stderrFile,
		ResultPath:      spec.ResultPath,
		RunID:           spec.RunID,
		StartedAt:       spec.StartedAt,
		WorkspaceRoot:   spec.WorkspaceRoot,
		WriteJSONAtomic: r.deps.WriteJSONAtomic,
		CmdWait:         r.deps.ExecCmdWait,
		Done:            make(chan struct{}),
	}
	handle.Wg.Add(3)
	go handle.WritePrompt(stdin, prompt)
	go handle.ReadStdout(stdout, spec.RunID, sink)
	go handle.ReadStderr(stderr)
	return handle, nil
}

func (r *Runtime) runPreflight(ctx context.Context, spec providerapi.RunSpec, args []string) error {
	cmd := r.deps.ExecCommandContext(ctx, r.Cfg.Providers.Claude.Command, args...)
	cmd.Dir = spec.WorkspaceRoot
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	env, err := providerapi.FilteredEnvForRun(os.Environ(), filepath.Dir(spec.ResultPath))
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "prepare provider tool environment", err)
	}
	cmd.Env = env

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open claude preflight stdout pipe", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open claude preflight stderr pipe", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open claude preflight stdin pipe", err)
	}

	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer

	if err := cmd.Start(); err != nil {
		return errs.Wrap(errs.CodeInternal, "start claude preflight process", err)
	}

	go providerapi.WriteProviderPrompt(stdin, []byte("Reply with READY.\n"))

	done := make(chan struct{})
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
		close(done)
	}()

	readyCh := make(chan struct{}, 1)
	failedCh := make(chan error, 1)
	var readWG sync.WaitGroup
	readWG.Add(2)
	go func() {
		defer readWG.Done()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			stdoutBuf.WriteString(line)
			stdoutBuf.WriteByte('\n')
			event, _, err := ParseJSONL(spec.RunID, line)
			if err != nil {
				continue
			}
			if event == nil {
				continue
			}
			switch event.Type {
			case "provider.thread.started", "provider.turn.started", "provider.turn.completed":
				select {
				case readyCh <- struct{}{}:
				default:
				}
			case "provider.turn.failed", "provider.error":
				detail := strings.TrimSpace(providerapi.ExtractString(event.Payload, "message", "error", "result"))
				if detail == "" {
					detail = strings.TrimSpace(line)
				}
				select {
				case failedCh <- claudePreflightFailure(detail):
				default:
				}
			}
		}
	}()
	go func() {
		defer readWG.Done()
		_, _ = io.Copy(&stderrBuf, stderr)
	}()

	stopHandle := func() {
		_ = providerapi.InterruptProcessGroup(cmd, done, 500*time.Millisecond)
		<-waitCh
		readWG.Wait()
	}

	select {
	case <-readyCh:
		stopHandle()
		return nil
	case err := <-failedCh:
		stopHandle()
		return err
	case waitErr := <-waitCh:
		readWG.Wait()
		if waitErr == nil {
			return nil
		}
		waitErr = providerapi.AttachContextCause(ctx, waitErr)
		return claudePreflightFailure(claudePreflightDetail(stdoutBuf.String(), stderrBuf.String(), waitErr))
	case <-ctx.Done():
		_ = providerapi.InterruptProcessGroup(cmd, done, 500*time.Millisecond)
		waitErr := <-waitCh
		readWG.Wait()
		waitErr = providerapi.AttachContextCause(ctx, waitErr)
		return errs.Wrap(errs.CodeProviderRuntime, "claude deep preflight timed out before the session became ready", waitErr)
	}
}

func claudePreflightDetail(stdoutText, stderrText string, waitErr error) string {
	detail := strings.TrimSpace(stdoutText)
	if stderr := strings.TrimSpace(stderrText); stderr != "" {
		if detail != "" {
			detail += "\n"
		}
		detail += stderr
	}
	if detail == "" && waitErr != nil {
		detail = waitErr.Error()
	}
	return detail
}

func claudePreflightFailure(detail string) error {
	detail = strings.TrimSpace(detail)
	if providerapi.IsPreflightAuthText(detail) {
		return errs.Wrap(errs.CodeProviderAuthRequired, "claude deep preflight failed", errors.New("claude authentication failed during execution: sign in again with `claude login`, then retry the run"))
	}
	if providerapi.IsPreflightModelUnavailableText(detail) {
		message := "claude deep preflight model \"" + deepPreflightModel + "\" may be unavailable or restricted; check Claude Code model availability or policy settings"
		return errs.Wrap(errs.CodeProviderUnsupported, "claude deep preflight failed", errors.New(message+": "+detail))
	}
	if providerapi.IsPreflightRateLimitText(detail) {
		return errs.Wrap(errs.CodeProviderRuntime, "claude deep preflight failed", errors.New("Claude deep preflight hit a rate limit or temporary throttle: "+detail))
	}
	return errs.Wrap(errs.CodeProviderRuntime, "claude deep preflight failed", errors.New(detail))
}

type ClaudeHandle struct {
	Cmd             *exec.Cmd
	RawFile         *os.File
	StderrFile      *os.File
	ResultPath      string
	RunID           string
	StartedAt       time.Time
	WorkspaceRoot   string
	WriteJSONAtomic func(string, any, os.FileMode) error
	CmdWait         func(*exec.Cmd) error
	Wg              sync.WaitGroup
	Done            chan struct{}
}

func (h *ClaudeHandle) PIDs() (int, int) {
	if h == nil {
		return os.Getpid(), 0
	}
	return providerapi.ProcessPIDs(h.Cmd)
}

func (h *ClaudeHandle) Interrupt(grace time.Duration) error {
	if h == nil {
		return nil
	}
	return providerapi.InterruptProcessGroup(h.Cmd, h.Done, grace)
}

func (h *ClaudeHandle) Wait() schema.ExitStatus {
	wait := h.CmdWait
	if wait == nil {
		wait = func(cmd *exec.Cmd) error { return cmd.Wait() }
	}
	h.Wg.Wait()
	status := providerapi.WaitProviderProcess(h.Cmd, wait)
	h.ensureResultPersisted()
	_ = h.RawFile.Close()
	_ = h.StderrFile.Close()
	defer close(h.Done)
	return status
}

func (h *ClaudeHandle) WritePrompt(stdin io.WriteCloser, prompt []byte) {
	defer h.Wg.Done()
	providerapi.WriteProviderPrompt(stdin, prompt)
}

func (h *ClaudeHandle) ReadStdout(stdout io.Reader, runID string, sink providerapi.EventSink) {
	defer h.Wg.Done()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	seq := 0
	for scanner.Scan() {
		line := scanner.Text()
		_, _ = h.RawFile.WriteString(line + "\n")
		event, result, err := ParseJSONL(runID, line)
		if err != nil {
			seq++
			_ = sink(schema.ProviderEvent{
				Seq:    seq,
				TS:     schema.NowRFC3339(time.Now()),
				RunID:  runID,
				Source: "provider.claude",
				Type:   "provider.error",
				Payload: map[string]any{
					"message": "failed to parse provider jsonl line",
					"line":    line,
				},
			})
			continue
		}
		if result != nil {
			writeJSON := h.WriteJSONAtomic
			if writeJSON == nil {
				writeJSON = providerapi.DefaultWriteJSONAtomic
			}
			if err := writeJSON(h.ResultPath, result, 0o600); err != nil {
				seq++
				_ = sink(schema.ProviderEvent{
					Seq:    seq,
					TS:     schema.NowRFC3339(time.Now()),
					RunID:  runID,
					Source: "provider.claude",
					Type:   "provider.error",
					Payload: map[string]any{
						"message": "failed to persist structured output",
						"error":   err.Error(),
					},
				})
			}
		}
		if event == nil {
			continue
		}
		seq++
		event.Seq = seq
		if err := sink(*event); err != nil {
			// Keep draining stdout even when the consumer rejects an event.
			// Otherwise later structured output can be lost, which makes
			// mission execution nondeterministically drop inspect artifacts.
			continue
		}
	}
	if err := scanner.Err(); err != nil {
		_ = sink(schema.ProviderEvent{
			Seq:    seq + 1,
			TS:     schema.NowRFC3339(time.Now()),
			RunID:  runID,
			Source: "provider.claude",
			Type:   "provider.error",
			Payload: map[string]any{
				"message": "provider stdout scan error",
				"error":   err.Error(),
			},
		})
	}
}

func (h *ClaudeHandle) ReadStderr(stderr io.Reader) {
	defer h.Wg.Done()
	providerapi.CopyProviderStderr(h.StderrFile, stderr)
}

func (h *ClaudeHandle) ensureResultPersisted() {
	if h == nil || h.ResultPath == "" || h.RawFile == nil {
		return
	}
	if h.resultFileIsUsable() {
		h.cleanupRunScopedWorkspaceRecovery()
		return
	}
	writeJSON := h.WriteJSONAtomic
	if writeJSON == nil {
		writeJSON = providerapi.DefaultWriteJSONAtomic
	}
	if recovered := h.recoverResultFromRawEvents(); recovered != nil {
		if err := writeJSON(h.ResultPath, recovered, 0o600); err == nil {
			h.cleanupRunScopedWorkspaceRecovery()
			return
		}
	}
	recovered := h.loadWorkspaceRecoveryResult()
	if recovered == nil {
		return
	}
	if err := writeJSON(h.ResultPath, recovered.Result, 0o600); err == nil && recovered.Path == h.runScopedWorkspaceRecoveryPath() {
		_ = os.Remove(recovered.Path)
	}
}

func (h *ClaudeHandle) recoverResultFromRawEvents() *schema.ProviderResult {
	_ = h.RawFile.Sync()
	data, err := os.ReadFile(h.RawFile.Name())
	if err != nil {
		return nil
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var recovered *schema.ProviderResult
	for scanner.Scan() {
		_, result, err := ParseJSONL("", scanner.Text())
		if err != nil || result == nil {
			continue
		}
		candidate := *result
		recovered = &candidate
	}
	if recovered == nil {
		return nil
	}
	return recovered
}

func (h *ClaudeHandle) resultFileIsUsable() bool {
	if h == nil || h.ResultPath == "" {
		return false
	}
	data, err := os.ReadFile(h.ResultPath)
	if err != nil {
		return false
	}
	result, ok := ParseWorkspaceResultText(string(data))
	return ok && validateProviderResult(result)
}

func newPreflightSpec() (providerapi.RunSpec, func(), error) {
	root, err := os.MkdirTemp("", "orxtr-claude-preflight-")
	if err != nil {
		return providerapi.RunSpec{}, nil, err
	}
	spec := providerapi.RunSpec{
		RunID:              "run_claude_preflight",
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
	if err := os.WriteFile(spec.CompiledPromptPath, []byte("Reply with READY.\n"), 0o600); err != nil {
		_ = os.RemoveAll(root)
		return providerapi.RunSpec{}, nil, err
	}
	if err := os.WriteFile(spec.SchemaPath, []byte(`{"type":"object"}`), 0o600); err != nil {
		_ = os.RemoveAll(root)
		return providerapi.RunSpec{}, nil, err
	}
	return spec, func() { _ = os.RemoveAll(root) }, nil
}

type workspaceRecoveryResult struct {
	Result *schema.ProviderResult
	Path   string
}

func (h *ClaudeHandle) loadWorkspaceRecoveryResult() *workspaceRecoveryResult {
	return h.loadRunScopedWorkspaceRecoveryResult()
}

func (h *ClaudeHandle) loadRunScopedWorkspaceRecoveryResult() *workspaceRecoveryResult {
	path := h.runScopedWorkspaceRecoveryPath()
	if path == "" {
		return nil
	}
	return h.readWorkspaceRecoveryResult(path)
}

func (h *ClaudeHandle) readWorkspaceRecoveryResult(path string) *workspaceRecoveryResult {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	result, ok := ParseWorkspaceResultText(string(data))
	if !ok {
		return nil
	}
	return &workspaceRecoveryResult{Result: result, Path: path}
}

func (h *ClaudeHandle) runScopedWorkspaceRecoveryPath() string {
	if h == nil {
		return ""
	}
	return providerapi.WorkspaceResultRecoveryPath(h.WorkspaceRoot, h.RunID)
}

func (h *ClaudeHandle) cleanupRunScopedWorkspaceRecovery() {
	path := h.runScopedWorkspaceRecoveryPath()
	if strings.TrimSpace(path) == "" {
		return
	}
	_ = os.Remove(path)
}
