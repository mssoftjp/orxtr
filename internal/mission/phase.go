package mission

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/mssoftjp/orxtr/internal/artifact"
	errs "github.com/mssoftjp/orxtr/internal/errs"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	rundir "github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

const DefaultArtifactInlineLimit = 8 * 1024

const gateFailureReview = "review"

var phaseTemplatePattern = regexp.MustCompile(`\{\{([^{}]+)\}\}`)
var legacyGateArtifactPathPattern = regexp.MustCompile(`\.orxtr/artifacts/([^/\s"'` + "`" + `]+)`)
var runtimeGateArtifactPathPattern = regexp.MustCompile(`\.orxtr/runtime/missions/[^/\s"'` + "`" + `]+/artifacts/([^/\s"'` + "`" + `]+)`)

type ArtifactDeps struct {
	FileExists      func(string) bool
	ReadFile        func(string) ([]byte, error)
	EnsureDir       func(string, os.FileMode) error
	WriteFileAtomic func(string, []byte, os.FileMode) error
}

type ResolvedArtifact struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	SourceRunID string `json:"source_run_id,omitempty"`
	Seed        bool   `json:"seed,omitempty"`
	Content     []byte `json:"-"`
}

type PhaseTemplateData struct {
	Mission       *schema.Mission
	Phase         schema.Phase
	PhaseIndex    int
	TotalPhases   int
	Artifacts     map[string]ResolvedArtifact
	GitDiff       string
	GitDiffStaged string
}

type PhasePromptInput struct {
	Mission             *schema.Mission
	Phase               schema.Phase
	PhaseIndex          int
	TotalPhases         int
	WorkspaceRoot       string
	MissionRunID        string
	Artifacts           []ResolvedArtifact
	GitDiff             string
	GitDiffStaged       string
	ArtifactInlineLimit int
}

type PhasePromptMetrics struct {
	MissionSectionBytes int
	ArtifactInlineBytes int
}

type PhasePromptResult struct {
	Prompt  string
	Metrics PhasePromptMetrics
}

func ResolvePhaseGate(gate string) (string, error) {
	gate = strings.ToLower(strings.TrimSpace(gate))
	switch gate {
	case "":
		return "", nil
	case schema.PhaseGateAuto, schema.PhaseGateQualityGate, schema.PhaseGateHumanApproval, schema.PhaseGateConditional:
		return gate, nil
	default:
		return "", errs.Wrap(errs.CodeConfigInvalid, "gate must be auto, quality_gate, human_approval, conditional, or empty", nil)
	}
}

func ResolveMissionPhaseGate(m *schema.Mission, gate string) (string, error) {
	return ResolvePhaseGate(gate)
}

func validatePhases(m *schema.Mission) error {
	if m == nil || len(m.Phases) == 0 {
		return nil
	}
	if err := validateCheckpointPolicy(m, m.Checkpoint, "checkpoint"); err != nil {
		return err
	}
	if err := validateDriftPolicy(m.Drift, "drift"); err != nil {
		return err
	}

	firstProducer := make(map[string]int)
	for i, phase := range m.Phases {
		for _, output := range phase.Outputs {
			name := strings.TrimSpace(output)
			if name == "" {
				continue
			}
			if _, ok := firstProducer[name]; !ok {
				firstProducer[name] = i
			}
		}
	}

	phaseIndexByName := make(map[string]int, len(m.Phases))
	for i, phase := range m.Phases {
		name := strings.TrimSpace(phase.Name)
		if name == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].name is required", i), nil)
		}
		if _, exists := phaseIndexByName[name]; exists {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].name must be unique", i), nil)
		}
		phaseIndexByName[name] = i
	}

	for i, phase := range m.Phases {
		if strings.TrimSpace(phase.Prompt) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].prompt is required", i), nil)
		}
		if phase.MaxRuns < 0 || (phase.MaxRunsSet && phase.MaxRuns < 1) {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].max_runs must be >= 1", i), nil)
		}
		if phase.MaxAutoContinue < 0 {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].max_auto_continue must be >= 0", i), nil)
		}
		if phase.TokenBudgetTotal < 0 {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].token_budget_total must be >= 0", i), nil)
		}
		if err := validateBudgetExhaustedPolicy(phase.OnBudgetExhausted, fmt.Sprintf("phases[%d].on_budget_exhausted", i)); err != nil {
			return err
		}
		if err := validateCheckpointPolicy(m, phase.Checkpoint, fmt.Sprintf("phases[%d].checkpoint", i)); err != nil {
			return err
		}
		if err := validateDriftPolicy(phase.Drift, fmt.Sprintf("phases[%d].drift", i)); err != nil {
			return err
		}
		if provider := strings.TrimSpace(phase.Provider); provider != "" {
			switch provider {
			case schema.ProviderCodex, schema.ProviderClaude, schema.ProviderCopilot:
			default:
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].provider must be codex, claude, copilot, or empty", i), nil)
			}
		}
		if _, err := NormalizePhaseEffort(strings.TrimSpace(phase.Provider), phase.Effort); err != nil {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].effort %s", i, err.Error()), nil)
		}
		switch mode := strings.TrimSpace(phase.Mode); mode {
		case schema.ModeInspect, schema.ModeMutate:
		default:
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].mode must be inspect or mutate", i), nil)
		}
		if action := strings.TrimSpace(phase.OnInsufficient); action != "" {
			switch action {
			case schema.PhaseOnInsufficientRework, schema.PhaseOnInsufficientAccept, schema.PhaseOnInsufficientDiscard, schema.PhaseOnInsufficientStop:
			default:
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].on_insufficient must be rework, accept_with_warning, discard, stop, or empty", i), nil)
			}
		}
		reworkTarget := strings.TrimSpace(phase.ReworkTarget)
		if strings.TrimSpace(phase.OnInsufficient) == schema.PhaseOnInsufficientRework && reworkTarget == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].rework_target is required when on_insufficient=rework", i), nil)
		}
		if strings.TrimSpace(phase.OnInsufficient) != schema.PhaseOnInsufficientRework && reworkTarget != "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].rework_target is only valid when on_insufficient=rework", i), nil)
		}
		if reworkTarget != "" {
			targetIndex, ok := phaseIndexByName[reworkTarget]
			if !ok {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].rework_target %q must reference an existing phase", i, reworkTarget), nil)
			}
			if targetIndex >= i {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].rework_target %q must reference an earlier phase", i, reworkTarget), nil)
			}
		}
		gate, err := ResolvePhaseGate(phase.Gate)
		if err != nil {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].%s", i, err.Error()), nil)
		}
		if gate == schema.PhaseGateConditional && strings.TrimSpace(phase.GateCommand) == "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].gate_command is required when gate=conditional", i), nil)
		}
		if gate != schema.PhaseGateConditional && strings.TrimSpace(phase.GateCommand) != "" {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].gate_command is only valid when gate=conditional", i), nil)
		}
		if action := strings.TrimSpace(phase.GateFailureAction); action != "" {
			switch action {
			case gateFailureReview, schema.GateFailureEscalate:
			default:
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].gate_failure_action must be review or escalate", i), nil)
			}
			if gate != schema.PhaseGateConditional {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].gate_failure_action is only valid when gate=conditional", i), nil)
			}
		}
		if err := ValidateSavepointPhase(phase, fmt.Sprintf("phases[%d]", i)); err != nil {
			return err
		}
		if strings.TrimSpace(phase.Name) == schema.PhaseBuiltinIntegrate {
			if i != len(m.Phases)-1 {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].name %q must be the final phase", i, schema.PhaseBuiltinIntegrate), nil)
			}
			if strings.TrimSpace(phase.Mode) != schema.ModeMutate {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].mode must be mutate for %q", i, schema.PhaseBuiltinIntegrate), nil)
			}
			if strings.TrimSpace(phase.Gate) != "" {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].gate is not supported for %q", i, schema.PhaseBuiltinIntegrate), nil)
			}
			if strings.TrimSpace(phase.GateCommand) != "" {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].gate_command is not supported for %q", i, schema.PhaseBuiltinIntegrate), nil)
			}
			if phase.Savepoint || strings.TrimSpace(phase.SavepointMessage) != "" || phase.SavepointAutoAccept != nil {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].savepoint settings are not supported for %q", i, schema.PhaseBuiltinIntegrate), nil)
			}
			if phase.Checkpoint != nil {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].checkpoint is not supported for %q", i, schema.PhaseBuiltinIntegrate), nil)
			}
			if phase.Drift != nil {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].drift is not supported for %q", i, schema.PhaseBuiltinIntegrate), nil)
			}
		}

		if err := validateArtifactList(phase.Inputs, fmt.Sprintf("phases[%d].inputs", i)); err != nil {
			return err
		}
		if err := validateArtifactList(phase.Outputs, fmt.Sprintf("phases[%d].outputs", i)); err != nil {
			return err
		}
		for _, input := range phase.Inputs {
			name := strings.TrimSpace(input)
			if producerIndex, ok := firstProducer[name]; ok && producerIndex >= i {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].inputs references artifact %q before it is produced", i, name), nil)
			}
		}
		if err := validatePhaseTemplateReferences(phase, i); err != nil {
			return err
		}
		if err := validatePhaseGateCommand(phase, i); err != nil {
			return err
		}
	}

	return nil
}

func NormalizePhaseEffort(provider, effort string) (string, error) {
	return schema.NormalizeProviderEffort(provider, effort)
}

func WorkspaceArtifactsDir(workspaceRoot string) string {
	return filepath.Join(workspaceRoot, ".orxtr", "artifacts")
}

func WorkspaceArtifactPath(workspaceRoot, name string) string {
	return filepath.Join(WorkspaceArtifactsDir(workspaceRoot), name)
}

func WorkspaceInputsDir(workspaceRoot string) string {
	return filepath.Join(workspaceRoot, ".orxtr", "inputs")
}

func WorkspaceInputPath(workspaceRoot, name string) string {
	return filepath.Join(WorkspaceInputsDir(workspaceRoot), name)
}

func WorkspaceRuntimeDir(workspaceRoot string) string {
	return filepath.Join(workspaceRoot, ".orxtr", "runtime")
}

func WorkspaceMissionRuntimeDir(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceRuntimeDir(workspaceRoot), "missions", missionRunID)
}

func WorkspaceMissionArtifactsDir(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionRuntimeDir(workspaceRoot, missionRunID), "artifacts")
}

func WorkspaceMissionArtifactPath(workspaceRoot, missionRunID, name string) string {
	return filepath.Join(WorkspaceMissionArtifactsDir(workspaceRoot, missionRunID), name)
}

func WorkspaceMissionStateDir(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionRuntimeDir(workspaceRoot, missionRunID), "state")
}

func WorkspaceMissionRunStatePath(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionStateDir(workspaceRoot, missionRunID), "mission-run.json")
}

func WorkspaceMissionSnapshotPath(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionStateDir(workspaceRoot, missionRunID), "mission.json")
}

func WorkspaceMissionArtifactManifestPath(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionStateDir(workspaceRoot, missionRunID), "artifact-manifest.json")
}

func WorkspaceMissionCheckpointLogPath(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionStateDir(workspaceRoot, missionRunID), "checkpoints.jsonl")
}

func WorkspaceMissionDriftLogPath(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionStateDir(workspaceRoot, missionRunID), "drift.jsonl")
}

func WorkspaceMissionSavepointsPath(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionStateDir(workspaceRoot, missionRunID), "savepoints.jsonl")
}

func WorkspaceMissionPendingSavepointPath(workspaceRoot, missionRunID string) string {
	return filepath.Join(WorkspaceMissionStateDir(workspaceRoot, missionRunID), "pending-savepoint.json")
}

func ResolveArtifact(ctx context.Context, store *storepkg.Store, currentRun *schema.RunRecord, name string, deps ArtifactDeps) (ResolvedArtifact, error) {
	if currentRun == nil {
		return ResolvedArtifact{}, errs.Wrap(errs.CodeConfigInvalid, "artifact resolution requires an anchor run", nil)
	}
	return ResolveArtifactInWorkspace(ctx, store, currentRun.WorkspaceRoot, currentRun, name, deps)
}

func ResolveArtifactInWorkspace(ctx context.Context, store *storepkg.Store, workspaceRoot string, currentRun *schema.RunRecord, name string, deps ArtifactDeps) (ResolvedArtifact, error) {
	name = strings.TrimSpace(name)
	if err := validateArtifactName(name, "artifact"); err != nil {
		return ResolvedArtifact{}, err
	}
	if store == nil {
		return ResolvedArtifact{}, errs.Wrap(errs.CodeInternal, "missing store for artifact resolution", nil)
	}

	fileExists := deps.FileExists
	if fileExists == nil {
		fileExists = fsutil.FileExists
	}
	readFile := deps.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}

	for run := currentRun; run != nil; {
		candidate := rundir.ArtifactPath(store.RunDir(run.WorkspaceID, run.RunID), name)
		if fileExists(candidate) {
			content, err := readFile(candidate)
			if err != nil {
				return ResolvedArtifact{}, errs.Wrap(errs.CodeInternal, "read run artifact", err)
			}
			return ResolvedArtifact{
				Name:        name,
				Path:        candidate,
				SourceRunID: run.RunID,
				Content:     content,
			}, nil
		}
		if strings.TrimSpace(run.ContinueOfRunID) == "" {
			break
		}
		parent, err := store.GetRun(ctx, run.ContinueOfRunID)
		if err != nil {
			return ResolvedArtifact{}, err
		}
		run = parent
	}

	seedPath := WorkspaceInputPath(workspaceRoot, name)
	if fileExists(seedPath) {
		content, err := readFile(seedPath)
		if err != nil {
			return ResolvedArtifact{}, errs.Wrap(errs.CodeInternal, "read workspace input", err)
		}
		return ResolvedArtifact{
			Name:    name,
			Path:    seedPath,
			Seed:    true,
			Content: content,
		}, nil
	}

	return ResolvedArtifact{}, errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("artifact %q not found in run chain or .orxtr/inputs", name), nil)
}

func ResolveArtifacts(ctx context.Context, store *storepkg.Store, currentRun *schema.RunRecord, names []string, deps ArtifactDeps) ([]ResolvedArtifact, error) {
	resolved := make([]ResolvedArtifact, 0, len(names))
	for _, name := range names {
		artifact, err := ResolveArtifact(ctx, store, currentRun, name, deps)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, artifact)
	}
	return resolved, nil
}

func ResolveArtifactsInWorkspace(ctx context.Context, store *storepkg.Store, workspaceRoot string, currentRun *schema.RunRecord, names []string, deps ArtifactDeps) ([]ResolvedArtifact, error) {
	resolved := make([]ResolvedArtifact, 0, len(names))
	for _, name := range names {
		artifact, err := ResolveArtifactInWorkspace(ctx, store, workspaceRoot, currentRun, name, deps)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, artifact)
	}
	return resolved, nil
}

func WriteRunArtifact(store *storepkg.Store, run *schema.RunRecord, name string, data []byte, deps ArtifactDeps) (string, error) {
	if store == nil {
		return "", errs.Wrap(errs.CodeInternal, "missing store for artifact persistence", nil)
	}
	if run == nil {
		return "", errs.Wrap(errs.CodeInternal, "missing run for artifact persistence", nil)
	}
	if err := validateArtifactName(strings.TrimSpace(name), "artifact"); err != nil {
		return "", err
	}

	ensureDir := deps.EnsureDir
	if ensureDir == nil {
		ensureDir = fsutil.EnsureDir
	}
	writeFileAtomic := deps.WriteFileAtomic
	if writeFileAtomic == nil {
		writeFileAtomic = fsutil.WriteFileAtomic
	}

	path := rundir.ArtifactPath(store.RunDir(run.WorkspaceID, run.RunID), name)
	if err := ensureDir(filepath.Dir(path), 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "ensure artifact directory", err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "write run artifact", err)
	}
	return path, nil
}

func WriteWorkspaceArtifact(workspaceRoot, name string, data []byte, deps ArtifactDeps) (string, error) {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "", errs.Wrap(errs.CodeInternal, "missing workspace root for artifact persistence", nil)
	}
	if err := validateArtifactName(strings.TrimSpace(name), "artifact"); err != nil {
		return "", err
	}

	ensureDir := deps.EnsureDir
	if ensureDir == nil {
		ensureDir = fsutil.EnsureDir
	}
	writeFileAtomic := deps.WriteFileAtomic
	if writeFileAtomic == nil {
		writeFileAtomic = fsutil.WriteFileAtomic
	}

	path := WorkspaceArtifactPath(workspaceRoot, name)
	if err := ensureDir(filepath.Dir(path), 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "ensure workspace artifact directory", err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "write workspace artifact", err)
	}
	return path, nil
}

func WriteInputArtifact(workspaceRoot, name string, data []byte, deps ArtifactDeps) (string, error) {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "", errs.Wrap(errs.CodeInternal, "missing workspace root for input persistence", nil)
	}
	if err := validateArtifactName(strings.TrimSpace(name), "artifact"); err != nil {
		return "", err
	}

	ensureDir := deps.EnsureDir
	if ensureDir == nil {
		ensureDir = fsutil.EnsureDir
	}
	writeFileAtomic := deps.WriteFileAtomic
	if writeFileAtomic == nil {
		writeFileAtomic = fsutil.WriteFileAtomic
	}

	path := WorkspaceInputPath(workspaceRoot, name)
	if err := ensureDir(filepath.Dir(path), 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "ensure workspace input directory", err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "write workspace input", err)
	}
	return path, nil
}

func EnsureMissionRuntimeDir(workspaceRoot, missionRunID string, deps ArtifactDeps) (string, error) {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "", errs.Wrap(errs.CodeInternal, "missing workspace root for mission runtime directory", nil)
	}
	missionRunID = strings.TrimSpace(missionRunID)
	if missionRunID == "" {
		return "", errs.Wrap(errs.CodeInternal, "missing mission run id for mission runtime directory", nil)
	}

	ensureDir := deps.EnsureDir
	if ensureDir == nil {
		ensureDir = fsutil.EnsureDir
	}

	path := WorkspaceMissionRuntimeDir(workspaceRoot, missionRunID)
	if err := ensureDir(path, 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "ensure mission runtime directory", err)
	}
	if err := ensureDir(WorkspaceMissionArtifactsDir(workspaceRoot, missionRunID), 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "ensure mission runtime artifact directory", err)
	}
	if err := ensureDir(WorkspaceMissionStateDir(workspaceRoot, missionRunID), 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "ensure mission runtime state directory", err)
	}
	return path, nil
}

func WriteMissionRuntimeArtifact(workspaceRoot, missionRunID, name string, data []byte, deps ArtifactDeps) (string, error) {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "", errs.Wrap(errs.CodeInternal, "missing workspace root for mission runtime artifact persistence", nil)
	}
	if strings.TrimSpace(missionRunID) == "" {
		return "", errs.Wrap(errs.CodeInternal, "missing mission run id for mission runtime artifact persistence", nil)
	}
	if err := validateArtifactName(strings.TrimSpace(name), "artifact"); err != nil {
		return "", err
	}

	ensureDir := deps.EnsureDir
	if ensureDir == nil {
		ensureDir = fsutil.EnsureDir
	}
	writeFileAtomic := deps.WriteFileAtomic
	if writeFileAtomic == nil {
		writeFileAtomic = fsutil.WriteFileAtomic
	}

	path := WorkspaceMissionArtifactPath(workspaceRoot, missionRunID, name)
	if err := ensureDir(filepath.Dir(path), 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "ensure mission runtime artifact directory", err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", errs.Wrap(errs.CodeInternal, "write mission runtime artifact", err)
	}
	return path, nil
}

func ResolvePhaseTemplate(text string, data PhaseTemplateData) (string, error) {
	var resolveErr error
	resolved := phaseTemplatePattern.ReplaceAllStringFunc(text, func(match string) string {
		if resolveErr != nil {
			return match
		}
		token := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(match, "{{"), "}}"))
		switch {
		case strings.HasPrefix(token, "artifact:"):
			name := strings.TrimSpace(strings.TrimPrefix(token, "artifact:"))
			artifact, ok := data.Artifacts[name]
			if !ok {
				resolveErr = errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phase template references unknown artifact %q", name), nil)
				return match
			}
			return string(artifact.Content)
		case strings.HasPrefix(token, "artifact_path:"):
			name := strings.TrimSpace(strings.TrimPrefix(token, "artifact_path:"))
			artifact, ok := data.Artifacts[name]
			if !ok {
				resolveErr = errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phase template references unknown artifact path %q", name), nil)
				return match
			}
			return artifact.Path
		case token == "git:diff":
			return data.GitDiff
		case token == "git:diff:staged":
			return data.GitDiffStaged
		case token == "phase:index":
			return strconv.Itoa(data.PhaseIndex)
		case token == "phase:name":
			return data.Phase.Name
		case token == "phase:total":
			return strconv.Itoa(data.TotalPhases)
		case token == "mission:goal":
			if data.Mission == nil {
				return ""
			}
			return data.Mission.Goal
		default:
			resolveErr = errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("unsupported phase template variable %q", token), nil)
			return match
		}
	})
	if resolveErr != nil {
		return "", resolveErr
	}
	return resolved, nil
}

func ResolveGateTemplate(text string, artifacts map[string]ResolvedArtifact) (string, error) {
	matches := phaseTemplatePattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text, nil
	}
	var b strings.Builder
	last := 0
	for _, match := range matches {
		if len(match) < 4 {
			continue
		}
		start, end := match[0], match[1]
		tokenStart, tokenEnd := match[2], match[3]
		token := strings.TrimSpace(text[tokenStart:tokenEnd])
		if !strings.HasPrefix(token, "artifact_path:") {
			return "", errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("unsupported gate template variable %q; use {{artifact_path:name}}", token), nil)
		}
		name := strings.TrimSpace(strings.TrimPrefix(token, "artifact_path:"))
		artifact, ok := artifacts[name]
		if !ok {
			return "", errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("gate template references unknown artifact path %q", name), nil)
		}
		replaceStart, replaceEnd := start, end
		if start > 0 && end < len(text) && text[start-1] == '\'' && text[end] == '\'' {
			replaceStart = start - 1
			replaceEnd = end + 1
		} else if start > 0 && end < len(text) && text[start-1] == '"' && text[end] == '"' {
			replaceStart = start - 1
			replaceEnd = end + 1
		}
		b.WriteString(text[last:replaceStart])
		b.WriteString(shellQuote(artifact.Path))
		last = replaceEnd
	}
	b.WriteString(text[last:])
	return b.String(), nil
}

func BuildPhasePrompt(input PhasePromptInput) (string, error) {
	result, err := BuildPhasePromptResult(input)
	if err != nil {
		return "", err
	}
	return result.Prompt, nil
}

func BuildPhasePromptResult(input PhasePromptInput) (PhasePromptResult, error) {
	if strings.TrimSpace(input.Phase.Name) == "" {
		return PhasePromptResult{}, errs.Wrap(errs.CodeConfigInvalid, "phase name is required", nil)
	}
	if strings.TrimSpace(input.Phase.Prompt) == "" {
		return PhasePromptResult{}, errs.Wrap(errs.CodeConfigInvalid, "phase prompt is required", nil)
	}
	if input.TotalPhases <= 0 {
		input.TotalPhases = len(input.Mission.Phases)
		if input.TotalPhases <= 0 {
			input.TotalPhases = 1
		}
	}
	inlineLimit := input.ArtifactInlineLimit
	if inlineLimit <= 0 {
		inlineLimit = DefaultArtifactInlineLimit
	}

	artifactMap := make(map[string]ResolvedArtifact, len(input.Artifacts))
	for _, artifact := range input.Artifacts {
		artifactMap[artifact.Name] = artifact
	}
	objective, err := ResolvePhaseTemplate(strings.TrimSpace(input.Phase.Prompt), PhaseTemplateData{
		Mission:       input.Mission,
		Phase:         input.Phase,
		PhaseIndex:    input.PhaseIndex,
		TotalPhases:   input.TotalPhases,
		Artifacts:     artifactMap,
		GitDiff:       input.GitDiff,
		GitDiffStaged: input.GitDiffStaged,
	})
	if err != nil {
		return PhasePromptResult{}, err
	}

	var b strings.Builder
	metrics := PhasePromptMetrics{}
	if missionSection := AgentPromptSection(input.Mission, input.PhaseIndex+1 >= input.TotalPhases); missionSection != "" {
		b.WriteString(missionSection)
		b.WriteByte('\n')
		metrics.MissionSectionBytes = len(missionSection) + 1
	}

	fmt.Fprintf(&b, "## Current Phase: %s (%d of %d)\n\n", strings.TrimSpace(input.Phase.Name), input.PhaseIndex+1, input.TotalPhases)
	b.WriteString("Phase objective:\n")
	b.WriteString(strings.TrimSpace(objective))
	b.WriteString("\n")

	if len(input.Artifacts) > 0 {
		b.WriteString("\n## Provided Artifacts\n\n")
		for _, artifact := range input.Artifacts {
			fmt.Fprintf(&b, "### %s\n", artifact.Name)
			if len(artifact.Content) <= inlineLimit {
				metrics.ArtifactInlineBytes += len(artifact.Content)
				b.WriteString("```text\n")
				b.Write(artifact.Content)
				if len(artifact.Content) == 0 || artifact.Content[len(artifact.Content)-1] != '\n' {
					b.WriteByte('\n')
				}
				b.WriteString("```\n\n")
				continue
			}
			fmt.Fprintf(&b, "Artifact exceeds the inline threshold. Read `%s` directly from disk.\n\n", artifact.Path)
		}
	}

	b.WriteString("## Phase Instructions\n")
	fmt.Fprintf(&b, "- You are working on phase %q of a multi-phase mission.\n", strings.TrimSpace(input.Phase.Name))
	if len(input.Phase.Outputs) > 0 {
		fmt.Fprintf(&b, "- You MUST produce the following output artifacts: %s.\n", strings.Join(input.Phase.Outputs, ", "))
		switch strings.TrimSpace(input.Phase.Mode) {
		case schema.ModeInspect:
			b.WriteString("- Return each artifact in the structured output `artifacts` map using the declared file names as keys. This is the primary return channel for inspect-mode artifacts.\n")
			b.WriteString("- When you can assess output status, return `artifact_verdicts` alongside `artifacts` using each declared output name as the key and values like `{ \"status\": \"sufficient|insufficient|blocked\", \"summary\": \"...\", \"reasons\": [] }`. Keep machine-readable sufficiency signals here instead of encoding them in `summary_md`.\n")
			if strings.TrimSpace(input.Phase.OnInsufficient) != "" {
				b.WriteString("- For this phase, `artifact_verdicts` are required for every declared output because orxtr uses them for insufficiency routing.\n")
				b.WriteString("- If any substantive audit item is `partially_done` or `not_done`, mark the affected output verdict as `insufficient` unless that unfinished work is explicitly deferred to a later phase by mission design.\n")
				b.WriteString("- Keep `task_state = \"done\"` for a completed audit; report insufficiency via `artifact_verdicts` instead of suppressing the audit artifact.\n")
				b.WriteString("- Use `blocked` only for external dependency or policy blockers; use `insufficient` for actionable implementation gaps.\n")
			}
			b.WriteString("- Also write each artifact to the workspace artifact directory if your environment allows it:\n")
			for _, output := range input.Phase.Outputs {
				fmt.Fprintf(&b, "  %s\n", WorkspaceMissionArtifactPath(input.WorkspaceRoot, executionMissionRunID(input.MissionRunID), output))
			}
			b.WriteString("- If your client cannot populate `artifacts`, append each artifact to `summary_md` using exact delimiter blocks:\n")
			for _, output := range input.Phase.Outputs {
				fmt.Fprintf(&b, "  --- BEGIN %s ---\n", output)
				fmt.Fprintf(&b, "  <content for %s>\n", output)
				fmt.Fprintf(&b, "  --- END %s ---\n", output)
			}
		default:
			b.WriteString("- Write each artifact to the workspace artifact directory:\n")
			for _, output := range input.Phase.Outputs {
				fmt.Fprintf(&b, "  %s\n", WorkspaceMissionArtifactPath(input.WorkspaceRoot, executionMissionRunID(input.MissionRunID), output))
			}
		}
	}
	if input.PhaseIndex+1 < input.TotalPhases {
		b.WriteString("- Do not attempt work beyond this phase's scope.\n")
	} else {
		b.WriteString("- This is the final phase. Ensure the mission done criteria are satisfied before finishing.\n")
	}
	checkpointPolicy := input.Phase.Checkpoint
	if checkpointPolicy == nil && input.Mission != nil {
		checkpointPolicy = input.Mission.Checkpoint
	}
	if checkpointPolicy != nil && checkpointPolicy.OnTaskBoundary {
		b.WriteString("- When you complete a mission task, include a line in `summary_md` exactly as `TASK_COMPLETE: <task name>`.\n")
	}

	return PhasePromptResult{
		Prompt:  strings.TrimRight(b.String(), "\n") + "\n",
		Metrics: metrics,
	}, nil
}

func executionMissionRunID(missionRunID string) string {
	missionRunID = strings.TrimSpace(missionRunID)
	if missionRunID == "" {
		return "<mission_run_id>"
	}
	return missionRunID
}

func validateArtifactList(values []string, field string) error {
	seen := make(map[string]struct{}, len(values))
	for idx, value := range values {
		name := strings.TrimSpace(value)
		if err := validateArtifactName(name, fmt.Sprintf("%s[%d]", field, idx)); err != nil {
			return err
		}
		if _, exists := seen[name]; exists {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s contains duplicate artifact %q", field, name), nil)
		}
		seen[name] = struct{}{}
	}
	return nil
}

func validateArtifactName(name, field string) error {
	return artifact.ValidateName(name, field)
}

func validatePhaseTemplateReferences(phase schema.Phase, phaseIndex int) error {
	inputs := make(map[string]struct{}, len(phase.Inputs))
	for _, input := range phase.Inputs {
		inputs[strings.TrimSpace(input)] = struct{}{}
	}

	matches := phaseTemplatePattern.FindAllStringSubmatch(phase.Prompt, -1)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		token := strings.TrimSpace(match[1])
		switch {
		case strings.HasPrefix(token, "artifact:"):
			name := strings.TrimSpace(strings.TrimPrefix(token, "artifact:"))
			if err := validateArtifactName(name, fmt.Sprintf("phases[%d].prompt artifact reference", phaseIndex)); err != nil {
				return err
			}
			if _, ok := inputs[name]; !ok {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].prompt references artifact %q but it is not listed in inputs", phaseIndex, name), nil)
			}
		case strings.HasPrefix(token, "artifact_path:"):
			name := strings.TrimSpace(strings.TrimPrefix(token, "artifact_path:"))
			if err := validateArtifactName(name, fmt.Sprintf("phases[%d].prompt artifact_path reference", phaseIndex)); err != nil {
				return err
			}
			if _, ok := inputs[name]; !ok {
				return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].prompt references artifact path %q but it is not listed in inputs", phaseIndex, name), nil)
			}
		case token == "git:diff", token == "git:diff:staged", token == "phase:index", token == "phase:name", token == "phase:total", token == "mission:goal":
			continue
		default:
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("phases[%d].prompt uses unsupported template variable %q", phaseIndex, token), nil)
		}
	}

	return nil
}

func ValidateGateCommand(command string, availableArtifacts []string, field string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	if strings.Contains(command, ".orxtr/artifacts/") {
		if name, ok := legacyGatePathArtifactName(command); ok {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s references legacy .orxtr/artifacts path; use {{artifact_path:%s}} instead", field, name), nil)
		}
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s references legacy .orxtr/artifacts paths; use {{artifact_path:name}} instead of literal workspace paths", field), nil)
	}
	if strings.Contains(command, ".orxtr/runtime/missions/") {
		if name, ok := runtimeGatePathArtifactName(command); ok {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s references runtime mission artifact path; use {{artifact_path:%s}} instead", field, name), nil)
		}
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s references runtime mission artifact paths; use {{artifact_path:name}} instead of literal mission runtime paths", field), nil)
	}
	if name, ok := legacyGatePathArtifactName(command); ok {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s references legacy .orxtr/artifacts path; use {{artifact_path:%s}} instead", field, name), nil)
	}
	if name, ok := runtimeGatePathArtifactName(command); ok {
		return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s references runtime mission artifact path; use {{artifact_path:%s}} instead", field, name), nil)
	}

	available := make(map[string]struct{}, len(availableArtifacts))
	for _, name := range availableArtifacts {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		available[name] = struct{}{}
	}

	matches := phaseTemplatePattern.FindAllStringSubmatch(command, -1)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		token := strings.TrimSpace(match[1])
		if !strings.HasPrefix(token, "artifact_path:") {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s uses unsupported gate template variable %q; use {{artifact_path:name}}", field, token), nil)
		}
		name := strings.TrimSpace(strings.TrimPrefix(token, "artifact_path:"))
		if err := validateArtifactName(name, field+" artifact_path reference"); err != nil {
			return err
		}
		if _, ok := available[name]; !ok {
			return errs.Wrap(errs.CodeConfigInvalid, fmt.Sprintf("%s references artifact path %q but it is not available to this gate", field, name), nil)
		}
	}
	return nil
}

func validatePhaseGateCommand(phase schema.Phase, phaseIndex int) error {
	if strings.TrimSpace(phase.GateCommand) == "" {
		return nil
	}
	availableArtifacts := append([]string{}, phase.Inputs...)
	availableArtifacts = append(availableArtifacts, phase.Outputs...)
	return ValidateGateCommand(phase.GateCommand, availableArtifacts, fmt.Sprintf("phases[%d].gate_command", phaseIndex))
}

func legacyGatePathArtifactName(command string) (string, bool) {
	match := legacyGateArtifactPathPattern.FindStringSubmatch(command)
	if len(match) < 2 {
		return "", false
	}
	return strings.TrimSpace(match[1]), true
}

func runtimeGatePathArtifactName(command string) (string, bool) {
	match := runtimeGateArtifactPathPattern.FindStringSubmatch(command)
	if len(match) < 2 {
		return "", false
	}
	return strings.TrimSpace(match[1]), true
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
