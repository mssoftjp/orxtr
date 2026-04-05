package orxtr

import (
	"os"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	supervision "github.com/mssoftjp/orxtr/internal/supervision"
)

func supervisionExecuteDeps(a *App, progress func(supervision.ProgressUpdate)) supervision.ExecuteDeps {
	coll := contextCollector()
	return supervision.ExecuteDeps{
		ProviderFor: func(cfg Config, name string) (Provider, error) {
			return a.providerFor(cfg, name)
		},
		Now:                   timeNow,
		PID:                   os.Getpid,
		WriteFileAtomic:       WriteFileAtomic,
		LoadAndValidateResult: LoadAndValidateResult,
		ApplyProviderEvent:    ApplyProviderEvent,
		MarkStalled:           MarkStalled,
		FinalizeRun:           FinalizeRun,
		ChangedPaths:          ChangedPaths,
		ActuallyChangedPaths:  ActuallyChangedPaths,
		CaptureGitSnapshot:    coll.CaptureGitSnapshot,
		WriteGitSnapshot:      coll.WriteGitSnapshot,
		ReadJSON:              ReadJSON,
		FileExists:            FileExists,
		NewStallRecoveryAssessor: func(cfg Config) (supervision.StallRecoveryAssessor, error) {
			return evaluator.New(cfg)
		},
		LoadMissionSnapshot: loadMissionSnapshot,
		AppendDecision: func(store *Store, run *RunRecord, d SupervisoryDecision) error {
			return appendDecisionForRun(store, run, d)
		},
		Progress: progress,
	}
}
