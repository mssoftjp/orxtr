package copilot

import (
	"bufio"
	"context"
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

type Runtime struct {
	Cfg  schema.Config
	deps providerapi.ProcessDeps
}

const deepPreflightModel = "gpt-5-mini"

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
	return r.core().DoctorDetect(ctx)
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
	preflightCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	model := deepPreflightModel
	if strings.TrimSpace(preflightSpec.Mode) == schema.ModeMutate && strings.TrimSpace(r.Cfg.Providers.Copilot.Model) != "" {
		model = strings.TrimSpace(r.Cfg.Providers.Copilot.Model)
	}
	return r.core().readinessProbe(preflightCtx, model)
}

func (r *Runtime) Start(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	if _, err := r.Detect(ctx); err != nil {
		return nil, err
	}
	return r.start(ctx, spec, "", sink)
}

func (r *Runtime) Resume(ctx context.Context, spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
	if _, err := r.Detect(ctx); err != nil {
		return nil, err
	}
	return r.start(ctx, spec, sessionID, sink)
}

func (r *Runtime) start(ctx context.Context, spec providerapi.RunSpec, sessionID string, sink providerapi.EventSink) (providerapi.Handle, error) {
	promptBytes, err := os.ReadFile(spec.CompiledPromptPath)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "read compiled prompt", err)
	}
	prompt := providerapi.BindResultRecoveryPath(string(promptBytes), spec.WorkspaceRoot, spec.RunID)
	rawFile, err := os.OpenFile(spec.RawEventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "open provider raw event log", err)
	}
	stderrFile, err := os.OpenFile(spec.StderrPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		_ = rawFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "open provider stderr log", err)
	}
	args := r.core().BuildArgs(spec, prompt, sessionID)
	cmd := r.deps.ExecCommandContext(ctx, r.Cfg.Providers.Copilot.Command, args...)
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
	if err := cmd.Start(); err != nil {
		_ = rawFile.Close()
		_ = stderrFile.Close()
		return nil, errs.Wrap(errs.CodeInternal, "start copilot process", err)
	}

	handle := &Handle{
		Cmd:             cmd,
		RawFile:         rawFile,
		StderrFile:      stderrFile,
		ResultPath:      spec.ResultPath,
		RunID:           spec.RunID,
		WorkspaceRoot:   spec.WorkspaceRoot,
		WriteJSONAtomic: r.deps.WriteJSONAtomic,
		CmdWait:         r.deps.ExecCmdWait,
		Done:            make(chan struct{}),
	}
	handle.Wg.Add(2)
	go handle.ReadStdout(stdout, spec.RunID, sink)
	go handle.ReadStderr(stderr)
	return handle, nil
}

type Handle struct {
	Cmd             *exec.Cmd
	RawFile         *os.File
	StderrFile      *os.File
	ResultPath      string
	RunID           string
	WorkspaceRoot   string
	WriteJSONAtomic func(string, any, os.FileMode) error
	CmdWait         func(*exec.Cmd) error
	Wg              sync.WaitGroup
	Done            chan struct{}
}

func (h *Handle) PIDs() (int, int) { return providerapi.ProcessPIDs(h.Cmd) }

func (h *Handle) Interrupt(grace time.Duration) error {
	return providerapi.InterruptProcessGroup(h.Cmd, h.Done, grace)
}

func (h *Handle) Wait() schema.ExitStatus {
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

func (h *Handle) ReadStdout(stdout io.Reader, runID string, sink providerapi.EventSink) {
	defer h.Wg.Done()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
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
				Source: "provider.copilot",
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
			_ = writeJSON(h.ResultPath, result, 0o600)
		}
		if event == nil {
			continue
		}
		seq++
		event.Seq = seq
		_ = sink(*event)
	}
	if err := scanner.Err(); err != nil {
		_ = sink(schema.ProviderEvent{
			Seq:    seq + 1,
			TS:     schema.NowRFC3339(time.Now()),
			RunID:  runID,
			Source: "provider.copilot",
			Type:   "provider.error",
			Payload: map[string]any{
				"message": "provider stdout scan error",
				"error":   err.Error(),
			},
		})
	}
}

func (h *Handle) ReadStderr(stderr io.Reader) {
	defer h.Wg.Done()
	providerapi.CopyProviderStderr(h.StderrFile, stderr)
}

func (h *Handle) ensureResultPersisted() {
	if h == nil || h.ResultPath == "" || h.RawFile == nil {
		return
	}
	if h.resultFileIsUsable() {
		return
	}
	recovered := h.recoverResultFromRawEvents()
	if recovered == nil {
		return
	}
	recovered.Warnings = append([]string{
		"Recovered Copilot structured result from raw event fallback; primary result output was missing.",
	}, recovered.Warnings...)
	writeJSON := h.WriteJSONAtomic
	if writeJSON == nil {
		writeJSON = providerapi.DefaultWriteJSONAtomic
	}
	_ = writeJSON(h.ResultPath, recovered, 0o600)
}

func (h *Handle) recoverResultFromRawEvents() *schema.ProviderResult {
	_ = h.RawFile.Sync()
	data, err := os.ReadFile(h.RawFile.Name())
	if err != nil {
		return nil
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	var recovered *schema.ProviderResult
	for scanner.Scan() {
		_, result, err := ParseJSONL("", scanner.Text())
		if err != nil || result == nil {
			continue
		}
		candidate := *result
		recovered = &candidate
	}
	return recovered
}

func (h *Handle) resultFileIsUsable() bool {
	if h == nil || h.ResultPath == "" {
		return false
	}
	data, err := os.ReadFile(h.ResultPath)
	if err != nil {
		return false
	}
	result, ok := ParseResultText(string(data))
	return ok && schema.ValidateProviderResult(result) == nil
}
