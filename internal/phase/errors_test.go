package phase

import (
	"testing"

	"github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

func TestValidateMissionPreparationUsesCodes(t *testing.T) {
	if code := errs.Code(validateMissionPreparation(nil, nil, ExecutorDeps{}, true)); code != errs.CodeInternal {
		t.Fatalf("validateMissionPreparation(nil store) code = %q, want %q", code, errs.CodeInternal)
	}

	if code := errs.Code(validateMissionPreparation(new(storepkg.Store), nil, ExecutorDeps{}, true)); code != errs.CodeConfigInvalid {
		t.Fatalf("validateMissionPreparation(nil mission) code = %q, want %q", code, errs.CodeConfigInvalid)
	}

	mission := &schema.Mission{}
	if code := errs.Code(validateMissionPreparation(new(storepkg.Store), mission, ExecutorDeps{}, true)); code != errs.CodeConfigInvalid {
		t.Fatalf("validateMissionPreparation(no phases) code = %q, want %q", code, errs.CodeConfigInvalid)
	}
}

func TestValidateMissionRunUsesCodes(t *testing.T) {
	mission := &schema.Mission{Phases: []schema.Phase{{Name: "build"}}}

	if code := errs.Code(validateMissionRun(nil, mission)); code != errs.CodeRunNotResumable {
		t.Fatalf("validateMissionRun(nil) code = %q, want %q", code, errs.CodeRunNotResumable)
	}

	run := &schema.MissionRun{CurrentPhase: 1, Phases: []schema.PhaseStatus{{Name: "build"}}}
	if code := errs.Code(validateMissionRun(run, mission)); code != errs.CodeRunNotResumable {
		t.Fatalf("validateMissionRun(out of range) code = %q, want %q", code, errs.CodeRunNotResumable)
	}
}
