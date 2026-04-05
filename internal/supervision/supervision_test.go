package supervision

import (
	"context"
	"testing"

	"github.com/mssoftjp/orxtr/internal/errs"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestExecutePreparedRunRequiresDeps(t *testing.T) {
	err := ExecutePreparedRun(context.Background(), nil, schema.Config{}, &schema.RunRecord{}, ExecuteDeps{})
	if errs.Code(err) != errs.CodeInternal {
		t.Fatalf("ExecutePreparedRun(missing deps) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
}

func TestSpawnDetachedSupervisorRequiresDeps(t *testing.T) {
	err := SpawnDetachedSupervisor("run_test", SpawnDeps{})
	if errs.Code(err) != errs.CodeInternal {
		t.Fatalf("SpawnDetachedSupervisor(missing deps) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
}

func TestSuperviseRunRequiresDeps(t *testing.T) {
	err := SuperviseRun(context.Background(), "run_test", SuperviseDeps{})
	if errs.Code(err) != errs.CodeInternal {
		t.Fatalf("SuperviseRun(missing deps) code = %q, want %q", errs.Code(err), errs.CodeInternal)
	}
}
