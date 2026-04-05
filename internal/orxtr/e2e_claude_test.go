package orxtr

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestE2EClaudeWorkflow(t *testing.T) {
	if os.Getenv("ORXTR_E2E_CLAUDE") != "1" {
		t.Skip("set ORXTR_E2E_CLAUDE=1 to run real Claude smoke tests")
	}
	if os.Getenv("CODEX_SANDBOX_NETWORK_DISABLED") == "1" {
		t.Skip("real Claude smoke tests require network access")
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
	writeE2EDefaultProviderConfig(t, workspace, ProviderClaude)

	doctor := runCmd(t, workspace, binPath, "doctor", "--json")
	var report DoctorReport
	if err := json.Unmarshal([]byte(doctor), &report); err != nil {
		t.Fatalf("parse doctor output: %v\n%s", err, doctor)
	}
	foundProvider := false
	for _, check := range report.Checks {
		if check.Name == "claude provider" {
			foundProvider = true
			if !check.OK {
				t.Fatalf("doctor claude provider check failed: %s", check.Detail)
			}
		}
	}
	if !foundProvider {
		t.Fatal("doctor output missing claude provider check")
	}

	askOut := runCmd(t, workspace, binPath, "ask", "--provider", "claude", "--allow-outside-git", "--context", "none", "--json", schemaPrompt("Claude first."))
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

	continueOut := runCmd(t, workspace, binPath, "continue", "--json", schemaPrompt("Claude resumed."))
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

	detachOut := runCmd(t, workspace, binPath, "ask", "--provider", "claude", "--allow-outside-git", "--context", "none", "--json", "--detach", schemaPrompt("Claude detached."))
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
	deadline := time.Now().Add(45 * time.Second)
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
