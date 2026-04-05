package orxtr

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestE2ECopilotProviderDetection(t *testing.T) {
	if os.Getenv("ORXTR_E2E_COPILOT") != "1" {
		t.Skip("set ORXTR_E2E_COPILOT=1 to run real Copilot provider-detection smoke tests")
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
	writeE2EDefaultProviderConfig(t, workspace, ProviderCopilot)

	doctor := runCmd(t, workspace, binPath, "doctor", "--json")
	var report DoctorReport
	if err := json.Unmarshal([]byte(doctor), &report); err != nil {
		t.Fatalf("parse doctor output: %v\n%s", err, doctor)
	}
	foundProvider := false
	for _, check := range report.Checks {
		if check.Name == "copilot provider" {
			foundProvider = true
			if !check.OK {
				t.Fatalf("doctor copilot provider check failed: %s", check.Detail)
			}
		}
	}
	if !foundProvider {
		t.Fatal("doctor output missing copilot provider check")
	}
}
