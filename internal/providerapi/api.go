package providerapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type RunSpec struct {
	RunID              string
	WorkspaceRoot      string
	InvocationCWD      string
	CompiledPromptPath string
	SchemaPath         string
	ResultPath         string
	RawEventsPath      string
	StderrPath         string
	StartedAt          time.Time
	Mode               string
	RuleSet            string
	AllowOutsideGit    bool
	Model              string
	Effort             string
}

type EventSink func(schema.ProviderEvent) error

// Provider performs a non-billable capability check via Detect and can start or
// resume a real provider run when execution is requested.
type Provider interface {
	Name() string
	Detect(ctx context.Context) (schema.Capabilities, error)
	Start(ctx context.Context, spec RunSpec, sink EventSink) (Handle, error)
	Resume(ctx context.Context, spec RunSpec, sessionID string, sink EventSink) (Handle, error)
}

// DoctorDetectCapable providers can supply a non-billable capability check for
// `orxtr doctor` while preserving stricter Detect semantics for execution paths.
type DoctorDetectCapable interface {
	DoctorDetect(ctx context.Context) (schema.Capabilities, error)
}

// PreflightCapable providers support an explicit billable readiness probe for
// `doctor --deep`. Preflight may consume provider usage or premium requests.
type PreflightCapable interface {
	Preflight(ctx context.Context) error
}

type PreflightSpec struct {
	Mode                 string
	EffectivePermissions map[string]any
}

type PreflightWithSpecCapable interface {
	PreflightWithSpec(ctx context.Context, spec PreflightSpec) error
}

type PermissionResolutionCapable interface {
	ResolvePermissions(mode string) schema.PermissionEvaluation
}

type Handle interface {
	PIDs() (supervisorPID int, providerPID int)
	Interrupt(grace time.Duration) error
	Wait() schema.ExitStatus
}

func ExtractString(values map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := values[key]
		if ok {
			if text, ok := value.(string); ok {
				return text
			}
		}
	}
	return ""
}

func FilteredEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, item := range env {
		if strings.HasPrefix(item, "ORXTR_") {
			continue
		}
		out = append(out, item)
	}
	return out
}

func FilteredEnvForRun(env []string, runDir string) ([]string, error) {
	filtered := FilteredEnv(env)
	runDir = strings.TrimSpace(runDir)
	if runDir == "" {
		return filtered, nil
	}
	envRoot := filepath.Join(runDir, "tool-env")
	tmpDir := filepath.Join(envRoot, "tmp")
	goCacheDir := filepath.Join(envRoot, "go-build")
	goTmpDir := filepath.Join(envRoot, "go-tmp")
	for _, path := range []string{tmpDir, goCacheDir, goTmpDir} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
	}
	filtered = append(filtered,
		"TMPDIR="+tmpDir,
		"TMP="+tmpDir,
		"TEMP="+tmpDir,
		"GOCACHE="+goCacheDir,
		"GOTMPDIR="+goTmpDir,
	)
	return filtered, nil
}
