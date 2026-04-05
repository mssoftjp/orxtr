package rundir

import "path/filepath"

func PromptCompiledPath(runDir string) string  { return filepath.Join(runDir, "prompt.compiled.md") }
func ContextJSONPath(runDir string) string     { return filepath.Join(runDir, "context.json") }
func PromptHashPath(runDir string) string      { return filepath.Join(runDir, "prompt.hash") }
func SchemaJSONPath(runDir string) string      { return filepath.Join(runDir, "schema.json") }
func RawEventsPath(runDir string) string       { return filepath.Join(runDir, "provider.stdout.jsonl") }
func StderrLogPath(runDir string) string       { return filepath.Join(runDir, "provider.stderr.log") }
func EventsNormPath(runDir string) string      { return filepath.Join(runDir, "events.norm.jsonl") }
func ResultJSONPath(runDir string) string      { return filepath.Join(runDir, "result.json") }
func GitBeforePath(runDir string) string       { return filepath.Join(runDir, "git.before.json") }
func GitAfterPath(runDir string) string        { return filepath.Join(runDir, "git.after.json") }
func RunJSONPath(runDir string) string         { return filepath.Join(runDir, "run.json") }
func CancelRequestedPath(runDir string) string { return filepath.Join(runDir, "cancel.requested") }
func SupervisorPIDPath(runDir string) string   { return filepath.Join(runDir, "supervisor.pid") }
func RunLockPath(runDir string) string         { return filepath.Join(runDir, "lock") }
func ArtifactsDir(runDir string) string        { return filepath.Join(runDir, "artifacts") }
func ArtifactPath(runDir, name string) string  { return filepath.Join(ArtifactsDir(runDir), name) }
func WorkspaceMissionRunsDir(wsDir string) string {
	return filepath.Join(wsDir, "mission-runs")
}
func MissionRunDir(wsDir, missionRunID string) string {
	return filepath.Join(WorkspaceMissionRunsDir(wsDir), missionRunID)
}
func MissionRunJSONPath(missionRunDir string) string {
	return filepath.Join(missionRunDir, "mission-run.json")
}
func ArtifactManifestPath(missionRunDir string) string {
	return filepath.Join(missionRunDir, "artifact-manifest.json")
}
func CheckpointsJSONLPath(missionRunDir string) string {
	return filepath.Join(missionRunDir, "checkpoints.jsonl")
}
func DriftJSONLPath(missionRunDir string) string {
	return filepath.Join(missionRunDir, "drift.jsonl")
}
func PromotionJSONLPath(missionRunDir string) string {
	return filepath.Join(missionRunDir, "promotion.jsonl")
}
func SavepointsJSONLPath(missionRunDir string) string {
	return filepath.Join(missionRunDir, "savepoints.jsonl")
}
func PendingSavepointPath(missionRunDir string) string {
	return filepath.Join(missionRunDir, "pending-savepoint.json")
}
func MissionRunLockPath(missionRunDir string) string { return filepath.Join(missionRunDir, "lock") }
func WorkspaceShellPath(wsDir string) string         { return filepath.Join(wsDir, "shell.json") }
func WorkspacePendingShellPath(wsDir string) string {
	return filepath.Join(wsDir, "shell.pending.json")
}
func WorkspaceActiveLock(wsDir string) string { return filepath.Join(wsDir, "active.lock") }
func WorkspaceRunsDir(wsDir string) string    { return filepath.Join(wsDir, "runs") }
func MissionJSONPath(runDir string) string    { return filepath.Join(runDir, "mission.json") }
func DecisionsJSONLPath(runDir string) string { return filepath.Join(runDir, "decisions.jsonl") }
