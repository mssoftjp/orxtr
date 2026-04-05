package orxtr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mssoftjp/orxtr/internal/mission"
	providerpkg "github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/rundir"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type mockAppServerClient struct {
	readThreadFn  func(ctx context.Context, threadID string) (*AppServerThread, error)
	listThreadsFn func(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error)
}

func (m *mockAppServerClient) ReadThread(ctx context.Context, threadID string) (*AppServerThread, error) {
	if m.readThreadFn == nil {
		return nil, errors.New("unexpected app-server read thread call")
	}
	return m.readThreadFn(ctx, threadID)
}

func (m *mockAppServerClient) ListThreads(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error) {
	if m.listThreadsFn == nil {
		return nil, "", errors.New("unexpected app-server list threads call")
	}
	return m.listThreadsFn(ctx, params)
}

func (m *mockAppServerClient) Close() error { return nil }

func TestDoctorExitCodeReturns40OnFailure(t *testing.T) {
	report := DoctorReport{
		Checks: []DoctorCheck{
			{Name: "codex binary", OK: true},
			{Name: "codex provider", OK: false, Code: CodeProviderUnsupported},
		},
	}
	if got := doctorExitCode(report); got != 40 {
		t.Fatalf("doctorExitCode() = %d, want 40", got)
	}
}

func TestDoctorExitCodeIgnoresGitWorkspaceFailure(t *testing.T) {
	report := DoctorReport{
		Checks: []DoctorCheck{
			{Name: "git workspace", OK: false, Code: CodeGitRequired},
		},
	}
	if got := doctorExitCode(report); got != 0 {
		t.Fatalf("doctorExitCode() = %d, want 0", got)
	}
}

func TestDoctorExitCodeIgnoresWarningsOnly(t *testing.T) {
	report := DoctorReport{
		Checks: []DoctorCheck{
			{Name: "native instructions", OK: true, Warning: true},
			{Name: "codex provider", OK: false, Warning: true, Code: CodeProviderUnsupported},
		},
	}
	if got := doctorExitCode(report); got != 0 {
		t.Fatalf("doctorExitCode() = %d, want 0", got)
	}
}

func TestDoctorDisplayChecksCollapsesSuccessPairsOnlyWhenBothChecksPass(t *testing.T) {
	display := doctorDisplayChecks([]DoctorCheck{
		{Name: "codex binary", OK: true, Detail: "codex found"},
		{Name: "codex provider", OK: true, Detail: "required codex capabilities are available"},
		{Name: "claude binary", OK: true, Detail: "claude found"},
		{Name: "claude provider", OK: false, Warning: true, Detail: "claude login missing"},
		{Name: "git binary", OK: true, Detail: "git found"},
		{Name: "git workspace", OK: true, Detail: "/tmp/workspace"},
		{Name: "codex preflight", OK: true, Detail: "deep execution preflight passed"},
	})

	if len(display) != 5 {
		t.Fatalf("doctorDisplayChecks() len = %d, want 5 (%+v)", len(display), display)
	}
	if display[0].Name != "codex" || display[0].Detail != "codex found; required codex capabilities are available" {
		t.Fatalf("display[0] = %+v", display[0])
	}
	if display[1].Name != "claude binary" || display[2].Name != "claude provider" {
		t.Fatalf("warning pair should stay expanded: %+v", display)
	}
	if display[3].Name != "git" || display[3].Detail != "git found; /tmp/workspace" {
		t.Fatalf("display[3] = %+v", display[3])
	}
	if display[4].Name != "codex preflight" {
		t.Fatalf("preflight row should remain separate: %+v", display[4])
	}
}

func TestDoctorCheckDisplayDetailStripsDuplicatedErrorCodePrefix(t *testing.T) {
	check := DoctorCheck{
		Name:   "codex provider",
		Code:   CodeProviderUnsupported,
		Detail: CodeProviderUnsupported + ": codex exec is missing required flag --json",
	}
	if got := doctorCheckDisplayDetail(check); got != "codex exec is missing required flag --json" {
		t.Fatalf("doctorCheckDisplayDetail() = %q", got)
	}
}

func TestDoctorORXPathCheckReturnsNilOutsideDarwin(t *testing.T) {
	if check := doctorORXPathCheck("linux"); check != nil {
		t.Fatalf("doctorORXPathCheck(non-darwin) = %+v, want nil", *check)
	}
}

func TestDoctorORXPathCheckWarnsWhenOrxIsMissingFromPATH(t *testing.T) {
	origExecutable := osExecutable
	origLookPath := execLookPath
	defer func() {
		osExecutable = origExecutable
		execLookPath = origLookPath
	}()

	exe := writeTestExecutable(t, t.TempDir(), "orxtr-current", "#!/bin/sh\nexit 0\n")
	osExecutable = func() (string, error) { return exe, nil }
	execLookPath = func(file string) (string, error) {
		return "", errors.New("missing")
	}

	check := doctorORXPathCheck("darwin")
	if check == nil {
		t.Fatal("doctorORXPathCheck(darwin) = nil, want warning")
	}
	if !check.OK || !check.Warning {
		t.Fatalf("doctorORXPathCheck(darwin) = %+v, want warning-only check", *check)
	}
	if check.Name != "orxtr path" {
		t.Fatalf("doctorORXPathCheck(darwin).Name = %q, want orxtr path", check.Name)
	}
	if !strings.Contains(check.Detail, "`orxtr` is not on PATH") {
		t.Fatalf("doctorORXPathCheck(darwin).Detail = %q", check.Detail)
	}
}

func TestDoctorORXPathCheckPassesWhenPATHResolvesCurrentExecutable(t *testing.T) {
	origExecutable := osExecutable
	origLookPath := execLookPath
	defer func() {
		osExecutable = origExecutable
		execLookPath = origLookPath
	}()

	dir := t.TempDir()
	exe := writeTestExecutable(t, dir, "orxtr-current", "#!/bin/sh\nexit 0\n")
	link := filepath.Join(dir, "orxtr")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatalf("Symlink(orxtr): %v", err)
	}
	osExecutable = func() (string, error) { return exe, nil }
	execLookPath = func(file string) (string, error) {
		if file != "orxtr" {
			t.Fatalf("execLookPath(%q), want orxtr", file)
		}
		return link, nil
	}

	check := doctorORXPathCheck("darwin")
	if check == nil {
		t.Fatal("doctorORXPathCheck(darwin) = nil, want success")
	}
	if !check.OK || check.Warning {
		t.Fatalf("doctorORXPathCheck(darwin) = %+v, want success-only check", *check)
	}
	if !strings.Contains(check.Detail, "PATH resolves `orxtr` to") {
		t.Fatalf("doctorORXPathCheck(darwin).Detail = %q", check.Detail)
	}
}

func TestBuildDoctorReportRunsProviderChecksInParallelAndPreservesOrder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	origLookPath := execLookPath
	defer func() { execLookPath = origLookPath }()
	execLookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }

	providerNames := providerpkg.SupportedProviders()
	started := make(chan string, len(providerNames))
	release := make(chan struct{})

	app := NewApp(io.Discard, io.Discard)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			detectFn: func(ctx context.Context) (Capabilities, error) {
				started <- name
				select {
				case <-release:
					return Capabilities{SupportsResume: true}, nil
				case <-ctx.Done():
					return Capabilities{}, ctx.Err()
				}
			},
		}, nil
	}

	reportCh := make(chan DoctorReport, 1)
	errCh := make(chan error, 1)
	go func() {
		report, err := app.buildDoctorReport(context.Background(), false)
		if err != nil {
			errCh <- err
			return
		}
		reportCh <- report
	}()

	seen := map[string]bool{}
	for len(seen) < len(providerNames) {
		select {
		case name := <-started:
			seen[name] = true
		case err := <-errCh:
			t.Fatalf("buildDoctorReport() error = %v", err)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for parallel provider starts; saw %v", seen)
		}
	}
	close(release)

	var report DoctorReport
	select {
	case err := <-errCh:
		t.Fatalf("buildDoctorReport() error = %v", err)
	case report = <-reportCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for buildDoctorReport() to finish")
	}

	wantPrefix := make([]string, 0, len(providerNames)*2)
	for _, name := range providerNames {
		wantPrefix = append(wantPrefix, name+" binary", name+" provider")
	}
	if len(report.Checks) < len(wantPrefix) {
		t.Fatalf("report.Checks len = %d, want at least %d", len(report.Checks), len(wantPrefix))
	}
	for i, want := range wantPrefix {
		if got := report.Checks[i].Name; got != want {
			t.Fatalf("report.Checks[%d].Name = %q, want %q", i, got, want)
		}
	}
}

func TestRunDoctorReturns40WhenDefaultProviderUnavailable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspaceRoot := t.TempDir()
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("mkdir state root: %v", err)
	}
	config := []byte(`
default_provider = "codex"

[providers.codex]
command = "definitely-not-a-real-codex-binary"
approval = "never"
sandbox_inspect = "read-only"
sandbox_mutate = "workspace-write"

[providers.claude]
command = "definitely-not-a-real-claude-binary"
permission_inspect = "dontAsk"
permission_mutate = "dontAsk"
allowed_tools_inspect = ["Read", "Grep", "Glob"]

[providers.copilot]
command = "definitely-not-a-real-copilot-binary"
`)
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), config, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	if code := app.runDoctor(t.Context(), nil); code != 40 {
		t.Fatalf("runDoctor() code = %d, want 40", code)
	}
}

func TestRunCancelReturns1WhenReferencedRunIsNotActive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run := &RunRecord{
		RunID:         "run_cancel_inactive",
		WorkspaceID:   "ws_cancel_inactive",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskDone,
		CreatedAt:     nowRFC3339(time.Now()),
		UpdatedAt:     nowRFC3339(time.Now()),
		EndedAt:       nowRFC3339(time.Now()),
		PromptHash:    "cancelhash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)

	if code := app.runCancel(context.Background(), []string{run.RunID}); code != 1 {
		t.Fatalf("runCancel() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no active run to cancel") {
		t.Fatalf("stderr = %q, want error containing %q", stderr.String(), "no active run to cancel")
	}
}

func TestRunAttachCreatesResumableNeedsFollowUpRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return nil, Wrap(CodeProviderUnsupported, "app-server unavailable in test", nil)
	}
	code := app.runAttach(context.Background(), []string{
		"--allow-outside-git",
		"--mode", "inspect",
		"--session-id", "session-attached",
		"--model", "gpt-5-codex",
		"--effort", "xhigh",
		"--auto-continue",
		"--max-auto-continue", "5",
		"--json",
	})
	if code != 0 {
		t.Fatalf("runAttach() code = %d, want 0, stderr = %q", code, stderr.String())
	}

	var envelope RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if envelope.ProviderSessionID != "session-attached" {
		t.Fatalf("ProviderSessionID = %q, want session-attached", envelope.ProviderSessionID)
	}
	if envelope.RuntimeState != RuntimeCompleted {
		t.Fatalf("RuntimeState = %q, want %q", envelope.RuntimeState, RuntimeCompleted)
	}
	if envelope.TaskState != TaskRetryable {
		t.Fatalf("TaskState = %q, want %q", envelope.TaskState, TaskRetryable)
	}
	if !envelope.NeedsFollowUp {
		t.Fatal("NeedsFollowUp = false, want true")
	}
	if envelope.ContinueOfRunID != "" {
		t.Fatalf("ContinueOfRunID = %q, want empty", envelope.ContinueOfRunID)
	}
	if !envelope.AutoContinue || envelope.AutoContinueLimit != 5 {
		t.Fatalf("auto-continue = %v/%d, want enabled with limit 5", envelope.AutoContinue, envelope.AutoContinueLimit)
	}
	if envelope.Model != "gpt-5-codex" {
		t.Fatalf("Model = %q, want gpt-5-codex", envelope.Model)
	}
	if envelope.Effort != "xhigh" {
		t.Fatalf("Effort = %q, want xhigh", envelope.Effort)
	}
	if envelope.Result == nil {
		t.Fatal("Result = nil, want structured result")
	}
	if !strings.Contains(envelope.Result.NextAction, "orxtr continue "+envelope.RunID) {
		t.Fatalf("NextAction = %q, want continue guidance for run %s", envelope.Result.NextAction, envelope.RunID)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run, err := store.GetRun(context.Background(), envelope.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	if run.ProviderSessionID != "session-attached" {
		t.Fatalf("persisted ProviderSessionID = %q, want session-attached", run.ProviderSessionID)
	}
	if run.StartedAt == "" || run.EndedAt == "" {
		t.Fatalf("StartedAt/EndedAt = %q/%q, want both populated", run.StartedAt, run.EndedAt)
	}

	events, err := os.ReadFile(rundir.EventsNormPath(store.RunDir(run.WorkspaceID, run.RunID)))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	text := string(events)
	for _, needle := range []string{
		`"type":"run.attached"`,
		`"type":"runtime.state.changed"`,
		`"type":"task.state.changed"`,
		`"type":"result.written"`,
		`"type":"run.completed"`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("events missing %s:\n%s", needle, text)
		}
	}
}

func TestRunAskPromptsForModeWhenInteractive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	session := &stubInteractiveSession{selectQueue: []string{"inspect"}}
	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }
	app.missionReviewTTY = func() bool { return true }

	if code := app.runAsk(context.Background(), []string{"--dry-run", "--allow-outside-git", "test prompt"}); code != 0 {
		t.Fatalf("runAsk() code = %d, want 0", code)
	}
	if len(session.selectViews) != 1 {
		t.Fatalf("Select() calls = %d, want 1", len(session.selectViews))
	}
	if session.selectViews[0].Label != "Mode" {
		t.Fatalf("selectViews[0].Label = %q, want Mode", session.selectViews[0].Label)
	}
}

func TestRunAttachPromptsForModeWhenInteractive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	session := &stubInteractiveSession{selectQueue: []string{"inspect"}}
	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }
	app.missionReviewTTY = func() bool { return true }
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return nil, Wrap(CodeProviderUnsupported, "app-server unavailable in test", nil)
	}

	if code := app.runAttach(context.Background(), []string{"--allow-outside-git", "--session-id", "session-attached"}); code != 0 {
		t.Fatalf("runAttach() code = %d, want 0", code)
	}
	if len(session.selectViews) != 1 {
		t.Fatalf("Select() calls = %d, want 1", len(session.selectViews))
	}
	if session.selectViews[0].Label != "Mode" {
		t.Fatalf("selectViews[0].Label = %q, want Mode", session.selectViews[0].Label)
	}
}

func TestRunAttachStatusJSONShowsNeedsFollowUp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var attachOut bytes.Buffer
	app := NewApp(&attachOut, io.Discard)
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return nil, Wrap(CodeProviderUnsupported, "app-server unavailable in test", nil)
	}
	if code := app.runAttach(context.Background(), []string{"--allow-outside-git", "--mode", "inspect", "--session-id", "session-status", "--json"}); code != 0 {
		t.Fatalf("runAttach() code = %d, want 0", code)
	}

	var attached RunEnvelope
	if err := json.Unmarshal(attachOut.Bytes(), &attached); err != nil {
		t.Fatalf("json.Unmarshal(attach): %v", err)
	}

	var statusOut bytes.Buffer
	statusApp := NewApp(&statusOut, io.Discard)
	if code := statusApp.runStatus(context.Background(), []string{"--json", attached.RunID}); code != 0 {
		t.Fatalf("runStatus() code = %d, want 0", code)
	}

	var status RunEnvelope
	if err := json.Unmarshal(statusOut.Bytes(), &status); err != nil {
		t.Fatalf("json.Unmarshal(status): %v", err)
	}
	if !status.NeedsFollowUp {
		t.Fatal("status NeedsFollowUp = false, want true")
	}
	if !status.IsTerminal {
		t.Fatal("status IsTerminal = false, want true")
	}
	if status.ProviderSessionID != "session-status" {
		t.Fatalf("status ProviderSessionID = %q, want session-status", status.ProviderSessionID)
	}
}

func TestRunAttachRequiresSessionID(t *testing.T) {
	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)
	if code := app.runAttach(context.Background(), nil); code != 40 {
		t.Fatalf("runAttach() code = %d, want 40", code)
	}
	if !strings.Contains(stderr.String(), "session-id is required") {
		t.Fatalf("stderr = %q, want session-id error", stderr.String())
	}
}

func TestRunAttachUsesCodexAppServerThreadCWD(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	threadCWD := filepath.Join(workspaceRoot, "nested")
	if err := os.MkdirAll(threadCWD, 0o700); err != nil {
		t.Fatalf("mkdir thread cwd: %v", err)
	}
	resolvedWorkspaceRoot, err := RealPath(workspaceRoot)
	if err != nil {
		t.Fatalf("RealPath(workspaceRoot): %v", err)
	}
	resolvedThreadCWD, err := RealPath(threadCWD)
	if err != nil {
		t.Fatalf("RealPath(threadCWD): %v", err)
	}
	gitInit := exec.Command("git", "init", workspaceRoot)
	if out, err := gitInit.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}
	gitConfigName := exec.Command("git", "-C", workspaceRoot, "config", "user.name", "orxtr Test")
	if out, err := gitConfigName.CombinedOutput(); err != nil {
		t.Fatalf("git config user.name: %v\n%s", err, string(out))
	}
	gitConfigEmail := exec.Command("git", "-C", workspaceRoot, "config", "user.email", "orxtr-test@example.com")
	if out, err := gitConfigEmail.CombinedOutput(); err != nil {
		t.Fatalf("git config user.email: %v\n%s", err, string(out))
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, "README.md"), []byte("test\n"), 0o600); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	gitAdd := exec.Command("git", "-C", workspaceRoot, "add", "README.md")
	if out, err := gitAdd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, string(out))
	}
	gitCommit := exec.Command("git", "-C", workspaceRoot, "commit", "-m", "init")
	if out, err := gitCommit.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, string(out))
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	otherDir := filepath.Join(t.TempDir(), "other")
	if err := os.MkdirAll(otherDir, 0o700); err != nil {
		t.Fatalf("mkdir other dir: %v", err)
	}
	if err := os.Chdir(otherDir); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return &mockAppServerClient{
			readThreadFn: func(ctx context.Context, threadID string) (*AppServerThread, error) {
				if threadID != "session-thread-cwd" {
					t.Fatalf("threadID = %q, want session-thread-cwd", threadID)
				}
				return &AppServerThread{
					ID:      threadID,
					CWD:     threadCWD,
					Name:    "Imported Thread",
					Preview: "preview text",
				}, nil
			},
		}, nil
	}

	if code := app.runAttach(context.Background(), []string{"--provider", "codex", "--allow-outside-git", "--mode", "inspect", "--session-id", "session-thread-cwd", "--json"}); code != 0 {
		t.Fatalf("runAttach() code = %d, want 0, stderr = %q", code, stderr.String())
	}

	var envelope RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if envelope.WorkspaceRoot != resolvedWorkspaceRoot {
		t.Fatalf("WorkspaceRoot = %q, want %q", envelope.WorkspaceRoot, resolvedWorkspaceRoot)
	}
	if envelope.InvocationCWD != resolvedThreadCWD {
		t.Fatalf("InvocationCWD = %q, want %q", envelope.InvocationCWD, resolvedThreadCWD)
	}
	if envelope.Result == nil || !strings.Contains(envelope.Result.SummaryMD, "Imported Thread") {
		t.Fatalf("Result summary = %#v, want imported thread title", envelope.Result)
	}
	if len(envelope.Result.Warnings) == 0 || !strings.Contains(envelope.Result.Warnings[0], resolvedThreadCWD) {
		t.Fatalf("Result warnings = %#v, want imported cwd", envelope.Result.Warnings)
	}
}

func TestRunAttachFailsWhenCodexAppServerThreadMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stderr bytes.Buffer
	app := NewApp(io.Discard, &stderr)
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return &mockAppServerClient{
			readThreadFn: func(ctx context.Context, threadID string) (*AppServerThread, error) {
				return nil, Wrap(CodeRunNotFound, "codex thread not found in app-server", nil)
			},
		}, nil
	}

	if code := app.runAttach(context.Background(), []string{"--provider", "codex", "--allow-outside-git", "--mode", "inspect", "--session-id", "missing-thread"}); code != 1 {
		t.Fatalf("runAttach() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "codex thread not found in app-server") {
		t.Fatalf("stderr = %q, want not found message", stderr.String())
	}
}

func TestRunThreadsJSONUsesAppServerList(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		if providerName != ProviderCodex {
			t.Fatalf("providerName = %q, want codex", providerName)
		}
		return &mockAppServerClient{
			listThreadsFn: func(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error) {
				if params.Limit != 5 {
					t.Fatalf("Limit = %d, want 5", params.Limit)
				}
				if params.SearchTerm != "alpha" {
					t.Fatalf("SearchTerm = %q, want alpha", params.SearchTerm)
				}
				return []AppServerThread{{
					ID:         "thread-1",
					CWD:        "/tmp/work",
					Name:       "Test Thread",
					Preview:    "preview",
					StatusType: "idle",
				}}, "cursor-2", nil
			},
		}, nil
	}

	if code := app.runThreads(context.Background(), []string{"--provider", "codex", "--limit", "5", "--search", "alpha", "--json"}); code != 0 {
		t.Fatalf("runThreads() code = %d, want 0", code)
	}
	var payload struct {
		Provider   string            `json:"provider"`
		Threads    []AppServerThread `json:"threads"`
		NextCursor string            `json:"next_cursor"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if payload.Provider != ProviderCodex {
		t.Fatalf("Provider = %q, want codex", payload.Provider)
	}
	if len(payload.Threads) != 1 || payload.Threads[0].ID != "thread-1" {
		t.Fatalf("Threads = %#v, want thread-1", payload.Threads)
	}
	if payload.NextCursor != "cursor-2" {
		t.Fatalf("NextCursor = %q, want cursor-2", payload.NextCursor)
	}
}

func TestRunThreadsTextRendersSummary(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	app.appServerFactory = func(cfg Config, providerName string) (AppServerClient, error) {
		return &mockAppServerClient{
			listThreadsFn: func(ctx context.Context, params AppServerThreadListParams) ([]AppServerThread, string, error) {
				return []AppServerThread{{
					ID:         "thread-2",
					CWD:        "/tmp/work",
					Name:       "",
					Preview:    "first line\nsecond line",
					StatusType: "notLoaded",
				}}, "", nil
			},
		}, nil
	}

	if code := app.runThreads(context.Background(), []string{"--provider", "codex"}); code != 0 {
		t.Fatalf("runThreads() code = %d, want 0", code)
	}
	text := stdout.String()
	for _, needle := range []string{"thread-2", "notLoaded", "/tmp/work", "first line second line"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runThreads() output missing %q:\n%s", needle, text)
		}
	}
}

func TestRecoverRunForReadMarksStaleActiveRunStalled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	staleAt := time.Now().Add(-6 * time.Minute)
	run := &RunRecord{
		RunID:         "run_stale_active",
		WorkspaceID:   "ws_stale_active",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeInspect,
		RuleSet:       "base",
		RuntimeState:  RuntimeRunning,
		TaskState:     TaskInProgress,
		SupervisorPID: os.Getpid(),
		CreatedAt:     nowRFC3339(staleAt),
		UpdatedAt:     nowRFC3339(staleAt),
		LastEventAt:   nowRFC3339(staleAt),
		PromptHash:    "stalehash",
	}
	if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
		Prompt:      []byte("prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}

	app := NewApp(io.Discard, io.Discard)
	current, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun(): %v", err)
	}
	current, err = app.loadReadableRun(context.Background(), store, current.RunID, false, false)
	if err != nil {
		t.Fatalf("loadReadableRun(): %v", err)
	}
	if current.RuntimeState != RuntimeStalled {
		t.Fatalf("RuntimeState = %q, want stalled", current.RuntimeState)
	}
	if current.TaskState != TaskInProgress {
		t.Fatalf("TaskState = %q, want in_progress", current.TaskState)
	}
	if current.EndedAt != "" {
		t.Fatalf("EndedAt = %q, want empty", current.EndedAt)
	}

	persisted, err := store.GetRun(context.Background(), run.RunID)
	if err != nil {
		t.Fatalf("GetRun() after recover = %v", err)
	}
	if persisted.RuntimeState != RuntimeStalled {
		t.Fatalf("persisted RuntimeState = %q, want stalled", persisted.RuntimeState)
	}

	events, err := os.ReadFile(rundir.EventsNormPath(store.RunDir(run.WorkspaceID, run.RunID)))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	text := string(events)
	if !strings.Contains(text, `"type":"runtime.state.changed"`) || !strings.Contains(text, `"from":"running","to":"stalled"`) {
		t.Fatalf("events missing running->stalled transition: %s", text)
	}
	if strings.Contains(text, `"type":"run.completed"`) {
		t.Fatalf("events unexpectedly contain run.completed: %s", text)
	}
}

func TestRunStatusFollowReturnsLeafRunJSONWithModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Now()
	parent := &RunRecord{
		RunID:             "run_parent_follow",
		WorkspaceID:       "ws_follow",
		WorkspaceRoot:     workspaceRoot,
		InvocationCWD:     workspaceRoot,
		Provider:          ProviderCodex,
		Mode:              ModeMutate,
		RuleSet:           "base",
		Model:             "gpt-5-codex",
		AutoContinue:      true,
		AutoContinueLimit: 2,
		RuntimeState:      RuntimeCompleted,
		TaskState:         TaskRetryable,
		CreatedAt:         nowRFC3339(now.Add(-2 * time.Minute)),
		UpdatedAt:         nowRFC3339(now.Add(-time.Minute)),
		EndedAt:           nowRFC3339(now.Add(-time.Minute)),
		ProviderSessionID: "session-follow",
		PromptHash:        "parenthash",
		ContinuedByRunID:  "run_child_follow",
		Result: &ProviderResult{
			TaskState:  TaskRetryable,
			SummaryMD:  "parent summary",
			NextAction: "continue",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.CreatePreparedRun(context.Background(), parent, CompileResult{
		Prompt:      []byte("parent prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  parent.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(parent): %v", err)
	}

	child := &RunRecord{
		RunID:               "run_child_follow",
		WorkspaceID:         parent.WorkspaceID,
		WorkspaceRoot:       workspaceRoot,
		InvocationCWD:       workspaceRoot,
		Provider:            ProviderCodex,
		ProviderSessionID:   "session-follow",
		Mode:                ModeMutate,
		RuleSet:             "base",
		Model:               "gpt-5-codex",
		AutoContinue:        true,
		AutoContinueLimit:   2,
		AutoContinueAttempt: 1,
		RuntimeState:        RuntimeCompleted,
		TaskState:           TaskDone,
		ContinueOfRunID:     parent.RunID,
		CreatedAt:           nowRFC3339(now.Add(-50 * time.Second)),
		UpdatedAt:           nowRFC3339(now.Add(-30 * time.Second)),
		EndedAt:             nowRFC3339(now.Add(-30 * time.Second)),
		PromptHash:          "childhash",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "child summary",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{},
		},
	}
	if err := store.CreatePreparedRun(context.Background(), child, CompileResult{
		Prompt:      []byte("child prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  child.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(child): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runStatus(context.Background(), []string{"--json", "--follow", parent.RunID}); code != 0 {
		t.Fatalf("runStatus() code = %d, want 0", code)
	}

	var envelope RunEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(): %v", err)
	}
	if envelope.RunID != child.RunID {
		t.Fatalf("RunID = %q, want %q", envelope.RunID, child.RunID)
	}
	if envelope.Model != child.Model {
		t.Fatalf("Model = %q, want %q", envelope.Model, child.Model)
	}
	if envelope.ContinueOfRunID != parent.RunID {
		t.Fatalf("ContinueOfRunID = %q, want %q", envelope.ContinueOfRunID, parent.RunID)
	}
	if envelope.AutoContinueAttempt != 1 {
		t.Fatalf("AutoContinueAttempt = %d, want 1", envelope.AutoContinueAttempt)
	}
}

func TestRunShowDisplaysModelAndContinuationDetails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	parent := &RunRecord{
		RunID:             "run_show_parent",
		WorkspaceID:       "ws_show_follow",
		WorkspaceRoot:     workspaceRoot,
		InvocationCWD:     workspaceRoot,
		Provider:          ProviderCodex,
		Mode:              ModeMutate,
		RuleSet:           "base",
		Model:             "gpt-5-codex",
		AutoContinue:      true,
		AutoContinueLimit: 3,
		MissionPath:       filepath.Join(workspaceRoot, "mission.toml"),
		MissionHash:       "mission-show-hash",
		RuntimeState:      RuntimeCompleted,
		TaskState:         TaskRetryable,
		CreatedAt:         nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:         nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:           nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:        "showparent",
		ContinuedByRunID:  "run_show_child",
	}
	if err := store.CreatePreparedRun(context.Background(), parent, CompileResult{
		Prompt:      []byte("parent prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  parent.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(parent): %v", err)
	}

	child := &RunRecord{
		RunID:               "run_show_child",
		WorkspaceID:         parent.WorkspaceID,
		WorkspaceRoot:       workspaceRoot,
		InvocationCWD:       workspaceRoot,
		Provider:            ProviderCodex,
		Mode:                ModeMutate,
		RuleSet:             "base",
		Model:               "gpt-5-codex",
		AutoContinue:        true,
		AutoContinueLimit:   3,
		AutoContinueAttempt: 1,
		MissionPath:         parent.MissionPath,
		MissionHash:         parent.MissionHash,
		RuntimeState:        RuntimeCompleted,
		TaskState:           TaskDone,
		ContinueOfRunID:     parent.RunID,
		CreatedAt:           nowRFC3339(time.Now().Add(-50 * time.Second)),
		UpdatedAt:           nowRFC3339(time.Now().Add(-30 * time.Second)),
		EndedAt:             nowRFC3339(time.Now().Add(-30 * time.Second)),
		PromptHash:          "showchild",
		Result: &ProviderResult{
			TaskState:  TaskDone,
			SummaryMD:  "finished child run",
			NextAction: "none",
			Questions:  []string{},
			Warnings:   []string{"minor note"},
		},
	}
	if err := store.CreatePreparedRun(context.Background(), child, CompileResult{
		Prompt:      []byte("child prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  child.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(child): %v", err)
	}
	showMission := &Mission{
		Goal:         "Ship mission review UX polish",
		Tasks:        []string{"show the mission summary", "show the supervision summary"},
		DoneCriteria: []string{"show output is easy to scan"},
		VerificationGates: []VerificationGate{
			{Name: "unit", Command: "go test ./...", FailureAction: "retry"},
			{Name: "lint", Command: "golangci-lint run", FailureAction: "ignore"},
		},
		EscalationTriggers: []string{"schema migration"},
	}
	if err := mission.WriteMissionSnapshot(store.PathsForRun(child).MissionJSON, showMission); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(parent).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now().Add(-45 * time.Second)),
		RunID:         parent.RunID,
		AgentQuestion: "Proceed with routine continuation?",
		Response:      "auto_continued",
		Justification: "mission allowed routine continuation",
		PolicyRef:     "auto_response_policy",
	}); err != nil {
		t.Fatalf("AppendDecision(parent): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(child).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now().Add(-20 * time.Second)),
		RunID:         child.RunID,
		Response:      "all_gates_passed",
		Justification: "Verification gates:\n  unit: PASS (exit 0)\n  lint: PASS (exit 0)",
		PolicyRef:     "verification_gates",
	}); err != nil {
		t.Fatalf("AppendDecision(child): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runShow(context.Background(), []string{"--follow", parent.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d, want 0", code)
	}

	text := stdout.String()
	for _, needle := range []string{
		"run_show_child",
		"provider:  codex",
		"model:  gpt-5-codex",
		"mode:  mutate",
		"auto-continue:  enabled (1/3)",
		"continue of:  run_show_parent",
		"Chain",
		"1. run_show_parent",
		"2. run_show_child",
		"Mission",
		"goal:  Ship mission review UX polish",
		"tasks:  2",
		"done criteria:  1",
		"gates:  unit (retry), lint (ignore)",
		"escalation triggers:  1",
		"Verification",
		"status:  passed",
		"unit:  PASS (exit 0) [retry]",
		"lint:  PASS (exit 0) [ignore]",
		"latest_response:  all_gates_passed",
		"latest_summary:",
		"Verification gates:",
		"unit: PASS (exit 0)",
		"lint: PASS (exit 0)",
		"Supervision",
		"decisions:  2",
		"responses:  auto_continued -> all_gates_passed",
		"latest_response:  all_gates_passed",
		"latest_policy:  verification_gates",
		"latest_justification:",
		"Verification gates:",
		"unit: PASS (exit 0)",
		"lint: PASS (exit 0)",
		"finished child run",
		"⚠ minor note",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}
}

func TestRunShowDisplaysActionRequiredForEscalation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	run := &RunRecord{
		RunID:         "run_show_escalated",
		WorkspaceID:   "ws_show_escalated",
		WorkspaceRoot: workspaceRoot,
		InvocationCWD: workspaceRoot,
		Provider:      ProviderCodex,
		Mode:          ModeMutate,
		RuleSet:       "base",
		MissionPath:   filepath.Join(workspaceRoot, "mission.toml"),
		RuntimeState:  RuntimeCompleted,
		TaskState:     TaskNeedsInput,
		CreatedAt:     nowRFC3339(time.Now().Add(-2 * time.Minute)),
		UpdatedAt:     nowRFC3339(time.Now().Add(-time.Minute)),
		EndedAt:       nowRFC3339(time.Now().Add(-time.Minute)),
		PromptHash:    "show-escalated",
		Result: &ProviderResult{
			TaskState:  TaskNeedsInput,
			SummaryMD:  "need a product decision",
			NextAction: "wait for user input",
			Questions:  []string{"Should I proceed with the schema migration?"},
		},
	}
	if err := store.CreatePreparedRun(context.Background(), run, CompileResult{
		Prompt:      []byte("escalated prompt"),
		ContextJSON: []byte(`{"provider":"codex"}`),
		PromptHash:  run.PromptHash,
	}, map[string]any{"provider": "codex"}, nil); err != nil {
		t.Fatalf("CreatePreparedRun(): %v", err)
	}
	if err := mission.WriteMissionSnapshot(store.PathsForRun(run).MissionJSON, &Mission{
		Goal:               "Finish the migration-sensitive task",
		Tasks:              []string{"update the schema"},
		DoneCriteria:       []string{"tests pass"},
		EscalationTriggers: []string{"schema migration"},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}
	if err := mission.AppendDecision(store.PathsForRun(run).DecisionsJSONL, SupervisoryDecision{
		TS:            nowRFC3339(time.Now().Add(-30 * time.Second)),
		RunID:         run.RunID,
		AgentQuestion: "Should I proceed with the schema migration?",
		Response:      "escalated_to_user",
		Justification: "escalation trigger matched: schema migration",
		PolicyRef:     "escalation_triggers",
	}); err != nil {
		t.Fatalf("AppendDecision(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, io.Discard)
	if code := app.runShow(context.Background(), []string{run.RunID}); code != 0 {
		t.Fatalf("runShow() code = %d, want 0", code)
	}

	text := stdout.String()
	for _, needle := range []string{
		"Action Required",
		"reason:  escalation trigger matched: schema migration",
		"question:",
		"Should I proceed with the schema migration?",
		"public single-run commands are retired",
		"restage this work as a phased mission",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("runShow() output missing %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "orxtr continue run_show_escalated") {
		t.Fatalf("runShow() still references retired continue command:\n%s", text)
	}
}

func TestRunAskJSONKeepsWarningsOnStderr(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, "AGENTS.md"), []byte("# ambient"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	app := NewApp(&stdout, &stderr)
	app.providerFactory = func(cfg Config, name string) (Provider, error) {
		return &mockProvider{
			startFn: func(spec RunSpec, sink EventSink) (Handle, error) {
				_ = sink(ProviderEvent{TS: nowRFC3339(time.Now()), Source: "provider.mock", Type: "provider.turn.completed", Payload: map[string]any{}})
				if err := WriteJSONAtomic(spec.ResultPath, ProviderResult{
					TaskState:  TaskDone,
					SummaryMD:  "done",
					NextAction: "none",
					Questions:  []string{},
					Warnings:   []string{},
				}, 0o600); err != nil {
					t.Fatalf("write result: %v", err)
				}
				return mockHandle{waitFn: func() ExitStatus { return ExitStatus{} }}, nil
			},
			resumeFn: func(spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
				t.Fatalf("unexpected resume call")
				return nil, nil
			},
		}, nil
	}

	if code := app.runAsk(context.Background(), []string{"--json", "--mode", "inspect", "--allow-outside-git", "--context", "none", "test prompt"}); code != 0 {
		t.Fatalf("runAsk() code = %d, want 0", code)
	}
	if !json.Valid(stdout.Bytes()) {
		t.Fatalf("stdout is not valid JSON: %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "native project instruction detected") {
		t.Fatalf("stdout unexpectedly contains warning text: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "native project instruction detected") {
		t.Fatalf("stderr missing warning text: %q", stderr.String())
	}
}
