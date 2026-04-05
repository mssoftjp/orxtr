package rundir

import (
	"path/filepath"
	"testing"
)

func TestRunAndWorkspacePaths(t *testing.T) {
	runDir := filepath.Join("/tmp", "run")
	wsDir := filepath.Join("/tmp", "workspace")

	tests := map[string]string{
		PromptCompiledPath(runDir):      filepath.Join(runDir, "prompt.compiled.md"),
		ContextJSONPath(runDir):         filepath.Join(runDir, "context.json"),
		PromptHashPath(runDir):          filepath.Join(runDir, "prompt.hash"),
		SchemaJSONPath(runDir):          filepath.Join(runDir, "schema.json"),
		RawEventsPath(runDir):           filepath.Join(runDir, "provider.stdout.jsonl"),
		StderrLogPath(runDir):           filepath.Join(runDir, "provider.stderr.log"),
		EventsNormPath(runDir):          filepath.Join(runDir, "events.norm.jsonl"),
		ResultJSONPath(runDir):          filepath.Join(runDir, "result.json"),
		GitBeforePath(runDir):           filepath.Join(runDir, "git.before.json"),
		GitAfterPath(runDir):            filepath.Join(runDir, "git.after.json"),
		RunJSONPath(runDir):             filepath.Join(runDir, "run.json"),
		CancelRequestedPath(runDir):     filepath.Join(runDir, "cancel.requested"),
		SupervisorPIDPath(runDir):       filepath.Join(runDir, "supervisor.pid"),
		RunLockPath(runDir):             filepath.Join(runDir, "lock"),
		ArtifactsDir(runDir):            filepath.Join(runDir, "artifacts"),
		ArtifactPath(runDir, "plan.md"): filepath.Join(runDir, "artifacts", "plan.md"),
		WorkspaceMissionRunsDir(wsDir):  filepath.Join(wsDir, "mission-runs"),
		MissionRunDir(wsDir, "mr_1"):    filepath.Join(wsDir, "mission-runs", "mr_1"),
		MissionRunJSONPath(filepath.Join(wsDir, "mission-runs", "mr_1")):   filepath.Join(wsDir, "mission-runs", "mr_1", "mission-run.json"),
		CheckpointsJSONLPath(filepath.Join(wsDir, "mission-runs", "mr_1")): filepath.Join(wsDir, "mission-runs", "mr_1", "checkpoints.jsonl"),
		DriftJSONLPath(filepath.Join(wsDir, "mission-runs", "mr_1")):       filepath.Join(wsDir, "mission-runs", "mr_1", "drift.jsonl"),
		SavepointsJSONLPath(filepath.Join(wsDir, "mission-runs", "mr_1")):  filepath.Join(wsDir, "mission-runs", "mr_1", "savepoints.jsonl"),
		PendingSavepointPath(filepath.Join(wsDir, "mission-runs", "mr_1")): filepath.Join(wsDir, "mission-runs", "mr_1", "pending-savepoint.json"),
		MissionRunLockPath(filepath.Join(wsDir, "mission-runs", "mr_1")):   filepath.Join(wsDir, "mission-runs", "mr_1", "lock"),
		WorkspaceShellPath(wsDir):        filepath.Join(wsDir, "shell.json"),
		WorkspacePendingShellPath(wsDir): filepath.Join(wsDir, "shell.pending.json"),
		WorkspaceActiveLock(wsDir):       filepath.Join(wsDir, "active.lock"),
		WorkspaceRunsDir(wsDir):          filepath.Join(wsDir, "runs"),
	}

	for got, want := range tests {
		if got != want {
			t.Fatalf("path mismatch: got %q want %q", got, want)
		}
	}
}
