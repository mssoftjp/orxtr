package orxtr

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestE2ECodexWorkflow(t *testing.T) {
	if os.Getenv("ORXTR_E2E_CODEX") != "1" {
		t.Skip("set ORXTR_E2E_CODEX=1 to run real Codex smoke tests")
	}
	if os.Getenv("CODEX_SANDBOX_NETWORK_DISABLED") == "1" {
		t.Skip("real Codex smoke tests require network access")
	}
	t.Setenv("ORXTR_STATE_ROOT", filepath.Join(t.TempDir(), "state"))

	repoRoot := filepath.Clean(filepath.Join(mustGetwd(t), "..", ".."))
	binPath := filepath.Join(t.TempDir(), "orxtr")
	build := exec.Command("go", "build", "-o", binPath, "./cmd/orxtr")
	build.Dir = repoRoot
	build.Env = os.Environ()
	out, err := build.CombinedOutput()
	if err != nil {
		t.Fatalf("build orxtr binary: %v\n%s", err, out)
	}

	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	writeE2EDefaultProviderConfig(t, workspace, ProviderCodex)

	doctor := runCmd(t, workspace, binPath, "doctor", "--json")
	var report DoctorReport
	if err := json.Unmarshal([]byte(doctor), &report); err != nil {
		t.Fatalf("parse doctor output: %v\n%s", err, doctor)
	}
	foundProvider := false
	for _, check := range report.Checks {
		if check.Name == "codex provider" {
			foundProvider = true
			if !check.OK {
				t.Fatalf("doctor codex provider check failed: %s", check.Detail)
			}
		}
	}
	if !foundProvider {
		t.Fatal("doctor output missing codex provider check")
	}

	askOut := runCmd(t, workspace, binPath, "ask", "--allow-outside-git", "--context", "none", "--json", schemaPrompt("Hello."))
	var ask RunEnvelope
	if err := json.Unmarshal([]byte(askOut), &ask); err != nil {
		t.Fatalf("parse ask output: %v\n%s", err, askOut)
	}
	if ask.RuntimeState != RuntimeCompleted || ask.TaskState != TaskDone {
		t.Fatalf("ask state = %s/%s, want completed/done", ask.RuntimeState, ask.TaskState)
	}
	if ask.ProviderSessionID == "" {
		t.Fatal("ask did not persist provider_session_id")
	}

	continueOut := runCmd(t, workspace, binPath, "continue", "--json", schemaPrompt("Resumed."))
	var cont RunEnvelope
	if err := json.Unmarshal([]byte(continueOut), &cont); err != nil {
		t.Fatalf("parse continue output: %v\n%s", err, continueOut)
	}
	if cont.RuntimeState != RuntimeCompleted || cont.TaskState != TaskDone {
		t.Fatalf("continue state = %s/%s, want completed/done", cont.RuntimeState, cont.TaskState)
	}
	if cont.ProviderSessionID != ask.ProviderSessionID {
		t.Fatalf("continue provider_session_id = %q, want %q", cont.ProviderSessionID, ask.ProviderSessionID)
	}

	detachOut := runCmd(t, workspace, binPath, "ask", "--allow-outside-git", "--context", "none", "--json", "--detach", schemaPrompt("Detached."))
	var detached struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(detachOut), &detached); err != nil {
		t.Fatalf("parse detach output: %v\n%s", err, detachOut)
	}
	if detached.RunID == "" {
		t.Fatal("detach output did not include run_id")
	}

	var status RunEnvelope
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		statusOut := runCmd(t, workspace, binPath, "status", "--json", detached.RunID)
		if err := json.Unmarshal([]byte(statusOut), &status); err != nil {
			t.Fatalf("parse status output: %v\n%s", err, statusOut)
		}
		if status.IsTerminal {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !status.IsTerminal {
		t.Fatalf("detached run %s did not reach terminal state", detached.RunID)
	}
}

func runCmd(t *testing.T, dir string, bin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return wd
}

func schemaPrompt(summary string) string {
	return "Return exactly one valid final schema response. Set task_state to done, summary_md to " + summary + ", next_action to None., questions to [], warnings to []. No tools."
}

func writeE2EDefaultProviderConfig(t *testing.T, workspace, provider string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(workspace, ".orxtr"), 0o700); err != nil {
		t.Fatalf("mkdir .orxtr: %v", err)
	}
	configPath := filepath.Join(workspace, ".orxtr", "config.toml")
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf("default_provider = %q\n", provider)), 0o600); err != nil {
		t.Fatalf("write %s: %v", configPath, err)
	}
}
