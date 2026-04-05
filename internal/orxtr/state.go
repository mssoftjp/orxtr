package orxtr

import (
	live "github.com/mssoftjp/orxtr/internal/live"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	"os"
	"time"
)

func ValidateResult(result ProviderResult) error {
	if err := schema.ValidateProviderResult(&result); err != nil {
		return Wrap(CodeResultInvalid, err.Error(), nil)
	}
	return nil
}

func LoadAndValidateResult(path string) (*ProviderResult, error) {
	if !FileExists(path) {
		return nil, Wrap(CodeResultInvalid, "result.json is missing", os.ErrNotExist)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, Wrap(CodeResultInvalid, "read result.json", err)
	}
	result, err := schema.ParseProviderResultJSON(data)
	if err != nil {
		return nil, Wrap(CodeResultInvalid, "parse result.json", err)
	}
	if err := schema.ValidateProviderResult(result); err != nil {
		return nil, Wrap(CodeResultInvalid, err.Error(), nil)
	}
	return result, nil
}

func ApplyProviderEvent(run *RunRecord, event ProviderEvent, stallTimeout time.Duration) {
	live.ApplyProviderEvent(run, event, stallTimeout)
}

func RecoverActiveRun(run *RunRecord, now time.Time, heartbeatInterval time.Duration) bool {
	return live.RecoverActiveRun(run, now, heartbeatInterval)
}

func MarkStalled(run *RunRecord, now time.Time, stallTimeout time.Duration) {
	live.MarkStalled(run, now, stallTimeout)
}

func FinalizeRun(run *RunRecord, exit ExitStatus, result *ProviderResult, resultErr error, turnCompleted, turnFailed, interrupted bool) {
	live.FinalizeRun(run, exit, result, resultErr, turnCompleted, turnFailed, interrupted, CodeResultInvalid, ErrorCode)
}

func IsActive(runtimeState string) bool {
	return live.IsActive(runtimeState)
}

func IsTerminal(runtimeState string) bool {
	return live.IsTerminal(runtimeState)
}

func ChangedPaths(mode string, before, after *GitSnapshot) []string {
	return live.ChangedPaths(mode, before, after)
}

func ActuallyChangedPaths(mode string, before, after *GitSnapshot) []string {
	return live.ActuallyChangedPaths(mode, before, after)
}

func ExitCodeForRun(run *RunRecord) int {
	return live.ExitCodeForRun(run)
}

func BuildEnvelope(run *RunRecord, paths RunPaths) RunEnvelope {
	return live.BuildEnvelope(run, paths)
}
