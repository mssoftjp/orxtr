package schema

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/artifact"
)

const (
	ProviderCodex   = "codex"
	ProviderClaude  = "claude"
	ProviderCopilot = "copilot"
	ModeInspect     = "inspect"
	ModeMutate      = "mutate"
)

const (
	IsolationInPlace  = "inplace"
	IsolationWorktree = "worktree"
)

const (
	PromotionPending   = "pending"
	PromotionReady     = "ready"
	PromotionBlocked   = "blocked"
	PromotionPromoted  = "promoted"
	PromotionDiscarded = "discarded"
)

const (
	PromotionBlockedCodeSourceWorkspaceDirty          = "source_workspace_dirty"
	PromotionBlockedCodeSourceWorkspaceBranchMismatch = "source_workspace_branch_mismatch"
	PromotionBlockedCodeRebaseConflict                = "rebase_conflict"
	PromotionBlockedCodeMergeConflict                 = "merge_conflict"
	PromotionBlockedCodeVerificationFailure           = "verification_failure"
	PromotionBlockedCodeTargetHeadDrift               = "target_head_drift"
)

const (
	PromotionStrategyMerge  = "merge"
	PromotionStrategySquash = "squash"
	PromotionStrategyFFOnly = "ff-only"
)

const (
	PhaseGateAuto          = "auto"
	PhaseGateQualityGate   = "quality_gate"
	PhaseGateHumanApproval = "human_approval"
	PhaseGateConditional   = "conditional"
)

const (
	PhaseBuiltinIntegrate                = "integrate"
	PhaseOnInsufficientRework            = "rework"
	PhaseOnInsufficientAcceptWithWarning = "accept_with_warning"
	PhaseOnInsufficientAccept            = PhaseOnInsufficientAcceptWithWarning
	PhaseOnInsufficientDiscard           = "discard"
	PhaseOnInsufficientStop              = "stop"
	PhaseRoutingActionPause              = "pause"
)

const (
	BudgetExhaustedActionPause   = "pause"
	BudgetExhaustedActionStop    = "stop"
	BudgetExhaustedActionDiscard = "discard"
)

const (
	QuotaThresholdActionPauseAfterTurn  = "pause_after_turn"
	QuotaThresholdActionPauseAtBoundary = "pause_at_boundary"
)

const (
	QuotaWindowSession = "session"
	QuotaWindowWeekly  = "weekly"
)

const (
	QuotaStatusUnknown          = "unknown"
	QuotaStatusWithin           = "within_quota"
	QuotaStatusThresholdReached = "threshold_reached"
)

const (
	ArtifactVerdictSufficient   = "sufficient"
	ArtifactVerdictInsufficient = "insufficient"
	ArtifactVerdictBlocked      = "blocked"
)

func NormalizeProviderEffort(provider, effort string) (string, error) {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch effort {
	case "":
		return "", nil
	case "mid":
		effort = "medium"
	case "low", "medium", "high", "xhigh", "max":
	default:
		return "", fmt.Errorf("must be low, medium, high, xhigh, max, or empty")
	}
	switch strings.TrimSpace(provider) {
	case "":
		return effort, nil
	case ProviderClaude:
		if effort == "xhigh" {
			return "max", nil
		}
		return effort, nil
	case ProviderCodex:
		if effort == "max" {
			return "xhigh", nil
		}
		switch effort {
		case "low", "medium", "high", "xhigh":
			return effort, nil
		default:
			return "", fmt.Errorf("must be low, medium, high, xhigh, or empty for provider codex")
		}
	case ProviderCopilot:
		switch effort {
		case "low", "medium", "high":
			return effort, nil
		default:
			return "", fmt.Errorf("must be low, medium, high, or empty for provider copilot")
		}
	default:
		return effort, nil
	}
}

const (
	PhaseRoutingSourceProviderVerdict = "provider_verdict"
	PhaseRoutingSourceEvaluator       = "evaluator"
	PhaseRoutingSourceCombined        = "combined"
)

const (
	CheckpointActionReview = "review"
	CheckpointActionNotify = "notify"
	CheckpointActionAuto   = "auto"
)

const (
	DriftModeSelf  = "self"
	DriftModeCross = "cross"
	DriftModeGate  = "gate"
)

const (
	DriftThresholdMinor = "minor"
	DriftThresholdMajor = "major"
)

const (
	DriftActionPause       = "pause"
	DriftActionNotify      = "notify"
	DriftActionAutoCorrect = "auto_correct"
)

const (
	DriftClassificationOnTrack = "on_track"
	DriftClassificationMinor   = "minor_drift"
	DriftClassificationMajor   = "major_drift"
)

const (
	RuntimeQueued      = "queued"
	RuntimeStarting    = "starting"
	RuntimeRunning     = "running"
	RuntimeStalled     = "stalled"
	RuntimeCompleted   = "completed"
	RuntimeFailed      = "failed"
	RuntimeInterrupted = "interrupted"
)

const (
	TaskInProgress = "in_progress"
	TaskDone       = "done"
	TaskNeedsInput = "needs_input"
	TaskBlocked    = "blocked"
	TaskRetryable  = "retryable_error"
	TaskPartial    = "partial_output"
)

const (
	MissionTransitionPhaseHandoffPending = "phase_handoff_pending"
)

const (
	MissionRecoveryReasonStaleSupervisorHandoff = "stale_supervisor_handoff"
	MissionRecoveryReasonFailedPhaseRun         = "failed_phase_run"
	MissionRecoveryReasonInterruptedPhaseRun    = "interrupted_phase_run"
	MissionRecoveryReasonMissingPhaseRunRecord  = "missing_phase_run_record"
	MissionRecoveryReasonRecoveryMissionAdopted = "recovery_mission_adopted"
)

const (
	EvaluatorHealthHealthy  = "healthy"
	EvaluatorHealthDegraded = "degraded"
)

const (
	TokenBudgetStatusWithin           = "within_budget"
	TokenBudgetStatusExhausted        = "budget_exhausted"
	TokenBudgetStatusUsageUnavailable = "usage_unavailable"
	TokenBudgetStatusPendingUsage     = "pending_usage"
)

const (
	AutoIterationMechanismProviderContinuation = "provider_continuation"
	AutoIterationMechanismGateRetry            = "gate_retry"
	AutoIterationMechanismPhaseReroute         = "phase_reroute"
)

const (
	AutoIterationStopReasonIterationBudgetExhausted = "iteration_budget_exhausted"
	AutoIterationStopReasonTokenCeilingExhausted    = "token_ceiling_exhausted"
)

type Config struct {
	DefaultProvider                string          `toml:"default_provider" json:"default_provider"`
	DefaultRuleSet                 string          `toml:"default_rule_set" json:"default_rule_set"`
	ContextMode                    string          `toml:"context_mode" json:"context_mode"`
	AllowNativeProjectInstructions string          `toml:"allow_native_project_instructions" json:"allow_native_project_instructions"`
	MissionDefaults                MissionDefaults `toml:"mission_defaults" json:"mission_defaults"`
	StallTimeoutSeconds            int             `toml:"stall_timeout_seconds" json:"stall_timeout_seconds"`
	StallRecoveryGraceSeconds      int             `toml:"stall_recovery_grace_seconds" json:"stall_recovery_grace_seconds"`
	RunTimeoutSeconds              int             `toml:"run_timeout_seconds" json:"run_timeout_seconds"`
	HeartbeatIntervalSeconds       int             `toml:"heartbeat_interval_seconds" json:"heartbeat_interval_seconds"`
	RetentionDays                  int             `toml:"retention_days" json:"retention_days"`
	ExecutionPolicy                ExecutionPolicy `toml:"execution_policy" json:"execution_policy"`
	Providers                      Providers       `toml:"providers" json:"providers"`
	Context                        ContextConfig   `toml:"context" json:"context"`
	UI                             UIConfig        `toml:"ui" json:"ui"`
	Evaluator                      EvaluatorConfig `toml:"evaluator" json:"evaluator"`
}

type ExecutionPolicy struct {
	AllowOutsideGit bool `toml:"allow_outside_git" json:"allow_outside_git"`
}

type MissionDefaults struct {
	MaxAutoContinue  int `toml:"max_auto_continue" json:"max_auto_continue,omitempty"`
	TokenBudgetTotal int `toml:"token_budget_total" json:"token_budget_total,omitempty"`
}

type Providers struct {
	Codex   CodexProviderConfig   `toml:"codex" json:"codex"`
	Claude  ClaudeProviderConfig  `toml:"claude" json:"claude"`
	Copilot CopilotProviderConfig `toml:"copilot" json:"copilot"`
}

type CodexProviderConfig struct {
	Command        string `toml:"command" json:"command"`
	Model          string `toml:"model" json:"model"`
	Effort         string `toml:"effort" json:"effort"`
	SandboxInspect string `toml:"sandbox_inspect" json:"sandbox_inspect"`
	SandboxMutate  string `toml:"sandbox_mutate" json:"sandbox_mutate"`
	Approval       string `toml:"approval" json:"approval"`

	SandboxInspectConfigured bool `toml:"-" json:"-"`
	SandboxMutateConfigured  bool `toml:"-" json:"-"`
}

type ClaudeProviderConfig struct {
	Command             string   `toml:"command" json:"command"`
	Model               string   `toml:"model" json:"model"`
	Effort              string   `toml:"effort" json:"effort"`
	PermissionInspect   string   `toml:"permission_inspect" json:"permission_inspect"`
	PermissionMutate    string   `toml:"permission_mutate" json:"permission_mutate"`
	AllowedToolsInspect []string `toml:"allowed_tools_inspect" json:"allowed_tools_inspect"`
	AllowedToolsMutate  []string `toml:"allowed_tools_mutate" json:"allowed_tools_mutate"`

	AllowedToolsInspectConfigured bool `toml:"-" json:"-"`
	AllowedToolsMutateConfigured  bool `toml:"-" json:"-"`
}

type CopilotProviderConfig struct {
	Command string `toml:"command" json:"command"`
	Model   string `toml:"model" json:"model"`
	Effort  string `toml:"effort" json:"effort"`
}

type ContextConfig struct {
	IncludeGit   bool `toml:"include_git" json:"include_git"`
	IncludeShell bool `toml:"include_shell" json:"include_shell"`
	MaxGitPaths  int  `toml:"max_git_paths" json:"max_git_paths"`
}

type UIConfig struct {
	Color                 string `toml:"color" json:"color"`
	VerboseProviderStderr bool   `toml:"verbose_provider_stderr" json:"verbose_provider_stderr"`
	NotifyLevel           string `toml:"notify_level" json:"notify_level"`
	NotifyCommand         string `toml:"notify_command" json:"notify_command"`
}

type EvaluatorConfig struct {
	Enabled          bool            `toml:"enabled" json:"enabled"`
	EnabledExplicit  bool            `toml:"-" json:"-"`
	Provider         string          `toml:"provider" json:"provider"`
	ProviderExplicit bool            `toml:"-" json:"-"`
	Model            string          `toml:"model" json:"model"`
	Effort           string          `toml:"effort" json:"effort"`
	TimeoutSeconds   int             `toml:"timeout_seconds" json:"timeout_seconds"`
	PostRun          EvaluatorToggle `toml:"post_run" json:"post_run"`
	PhaseCompletion  EvaluatorToggle `toml:"phase_completion" json:"phase_completion"`
	GateTriage       EvaluatorToggle `toml:"gate_triage" json:"gate_triage"`
	ConflictTriage   EvaluatorToggle `toml:"conflict_triage" json:"conflict_triage"`
	FailureTriage    EvaluatorToggle `toml:"failure_triage" json:"failure_triage"`
	StallRecovery    EvaluatorToggle `toml:"stall_recovery" json:"stall_recovery"`
}

type EvaluatorToggle struct {
	Enabled bool `toml:"enabled" json:"enabled"`
}

type EvaluatorConfigOverride struct {
	Enabled         *bool                    `toml:"enabled" json:"enabled,omitempty"`
	Provider        *string                  `toml:"provider" json:"provider,omitempty"`
	Model           *string                  `toml:"model" json:"model,omitempty"`
	Effort          *string                  `toml:"effort" json:"effort,omitempty"`
	TimeoutSeconds  *int                     `toml:"timeout_seconds" json:"timeout_seconds,omitempty"`
	PostRun         *EvaluatorToggleOverride `toml:"post_run" json:"post_run,omitempty"`
	PhaseCompletion *EvaluatorToggleOverride `toml:"phase_completion" json:"phase_completion,omitempty"`
	GateTriage      *EvaluatorToggleOverride `toml:"gate_triage" json:"gate_triage,omitempty"`
	ConflictTriage  *EvaluatorToggleOverride `toml:"conflict_triage" json:"conflict_triage,omitempty"`
	FailureTriage   *EvaluatorToggleOverride `toml:"failure_triage" json:"failure_triage,omitempty"`
	StallRecovery   *EvaluatorToggleOverride `toml:"stall_recovery" json:"stall_recovery,omitempty"`
}

type EvaluatorToggleOverride struct {
	Enabled *bool `toml:"enabled" json:"enabled,omitempty"`
}

type EvaluatorResolutionSnapshot struct {
	Enabled                       bool   `json:"enabled"`
	EnabledSource                 string `json:"enabled_source,omitempty"`
	Provider                      string `json:"provider,omitempty"`
	ProviderSource                string `json:"provider_source,omitempty"`
	PostRunEnabled                bool   `json:"post_run_enabled"`
	PostRunSource                 string `json:"post_run_source,omitempty"`
	PhaseCompletionEnabled        bool   `json:"phase_completion_enabled"`
	PhaseCompletionSource         string `json:"phase_completion_source,omitempty"`
	PhaseCompletionInactiveReason string `json:"phase_completion_inactive_reason,omitempty"`
	GateTriageEnabled             bool   `json:"gate_triage_enabled"`
	GateTriageSource              string `json:"gate_triage_source,omitempty"`
	ConflictTriageEnabled         bool   `json:"conflict_triage_enabled"`
	ConflictTriageSource          string `json:"conflict_triage_source,omitempty"`
	FailureTriageEnabled          bool   `json:"failure_triage_enabled"`
	FailureTriageSource           string `json:"failure_triage_source,omitempty"`
	StallRecoveryEnabled          bool   `json:"stall_recovery_enabled"`
	StallRecoverySource           string `json:"stall_recovery_source,omitempty"`
}

type WorkspaceInfo struct {
	WorkspaceRoot string
	InvocationCWD string
	RelativeCWD   string
	WorkspaceID   string
	RepoID        string
	IsGitRepo     bool
}

type ShellSnapshot struct {
	WorkspaceRoot string `json:"workspace_root"`
	CWD           string `json:"cwd"`
	Command       string `json:"command"`
	ExitCode      int    `json:"exit_code"`
	StartedAt     string `json:"started_at"`
	EndedAt       string `json:"ended_at"`
	ShellPID      int    `json:"shell_pid"`
	TTY           string `json:"tty"`
}

type GitSnapshot struct {
	Branch     string            `json:"branch"`
	Head       string            `json:"head"`
	Dirty      bool              `json:"dirty"`
	Staged     []string          `json:"staged"`
	Modified   []string          `json:"modified"`
	Untracked  []string          `json:"untracked"`
	FileHashes map[string]string `json:"file_hashes,omitempty"`
}

type ProviderResult struct {
	TaskState        string                     `json:"task_state"`
	SummaryMD        string                     `json:"summary_md"`
	EvaluatorPayload string                     `json:"evaluator_payload,omitempty"`
	NextAction       string                     `json:"next_action"`
	Questions        []string                   `json:"questions"`
	Warnings         []string                   `json:"warnings"`
	Artifacts        map[string]string          `json:"artifacts,omitempty"`
	ArtifactVerdicts map[string]ArtifactVerdict `json:"artifact_verdicts,omitempty"`
}

type ArtifactVerdict struct {
	Status  string   `json:"status"`
	Summary string   `json:"summary,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

type rawProviderResult struct {
	TaskState        string          `json:"task_state"`
	SummaryMD        string          `json:"summary_md"`
	EvaluatorPayload string          `json:"evaluator_payload"`
	NextAction       string          `json:"next_action"`
	Questions        []string        `json:"questions"`
	Warnings         []string        `json:"warnings"`
	Artifacts        json.RawMessage `json:"artifacts"`
	ArtifactVerdicts json.RawMessage `json:"artifact_verdicts"`
}

// ParseProviderResultJSON decodes a provider result while tolerating
// non-string artifact metadata entries. Only string-valued artifact entries are
// retained in the normalized result.
func ParseProviderResultJSON(data []byte) (*ProviderResult, error) {
	var raw rawProviderResult
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	result := &ProviderResult{
		TaskState:        strings.TrimSpace(raw.TaskState),
		SummaryMD:        raw.SummaryMD,
		EvaluatorPayload: raw.EvaluatorPayload,
		NextAction:       strings.TrimSpace(raw.NextAction),
		Questions:        raw.Questions,
		Warnings:         raw.Warnings,
	}
	result.Artifacts = parseStringArtifacts(raw.Artifacts)
	result.ArtifactVerdicts = parseArtifactVerdicts(raw.ArtifactVerdicts)
	NormalizeProviderResult(result)
	return result, nil
}

func parseStringArtifacts(data json.RawMessage) map[string]string {
	if len(data) == 0 {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	artifacts := make(map[string]string, len(raw))
	for key, value := range raw {
		var path string
		if err := json.Unmarshal(value, &path); err != nil {
			continue
		}
		artifacts[key] = path
	}
	if len(artifacts) == 0 {
		return nil
	}
	return artifacts
}

func parseArtifactVerdicts(data json.RawMessage) map[string]ArtifactVerdict {
	if len(data) == 0 {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	verdicts := make(map[string]ArtifactVerdict, len(raw))
	for key, value := range raw {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		var verdict ArtifactVerdict
		if err := json.Unmarshal(value, &verdict); err != nil {
			continue
		}
		verdict.Status = strings.TrimSpace(verdict.Status)
		if !validArtifactVerdictStatus(verdict.Status) {
			continue
		}
		verdict.Summary = strings.TrimSpace(verdict.Summary)
		verdict.Reasons = normalizeStringSlice(verdict.Reasons)
		verdicts[key] = verdict
	}
	if len(verdicts) == 0 {
		return nil
	}
	return verdicts
}

// NormalizeProviderResult fills provider-level defaults for optional fields so
// downstream validation can distinguish omissions from invalid states.
func NormalizeProviderResult(result *ProviderResult) {
	if result == nil {
		return
	}
	// Normalize artifacts and verdicts first so that
	// allowSummarylessTerminalResult sees only valid entries.
	result.Artifacts = artifact.FilterMap(result.Artifacts)
	result.ArtifactVerdicts = normalizeArtifactVerdicts(result.ArtifactVerdicts)
	result.EvaluatorPayload = strings.TrimSpace(result.EvaluatorPayload)
	if result.SummaryMD == "" && allowSummarylessTerminalResult(result) {
		result.SummaryMD = "Provider completed without a summary."
	}
	if result.NextAction == "" && result.TaskState != TaskNeedsInput {
		result.NextAction = "none"
	}
	if result.Questions == nil {
		result.Questions = []string{}
	}
	if result.Warnings == nil {
		result.Warnings = []string{}
	}
}

func ValidateProviderResult(result *ProviderResult) error {
	if result == nil {
		return fmt.Errorf("provider result is missing")
	}
	NormalizeProviderResult(result)
	switch result.TaskState {
	case TaskDone, TaskNeedsInput, TaskBlocked, TaskRetryable:
	default:
		return fmt.Errorf("task_state is invalid")
	}
	if result.SummaryMD == "" {
		return fmt.Errorf("summary_md is required")
	}
	if result.NextAction == "" {
		return fmt.Errorf("next_action is required")
	}
	if result.TaskState == TaskNeedsInput && len(result.Questions) == 0 {
		return fmt.Errorf("questions must contain at least one item for needs_input")
	}
	return nil
}

func allowSummarylessTerminalResult(result *ProviderResult) bool {
	if result == nil || result.TaskState != TaskDone {
		return false
	}
	return len(result.Artifacts) > 0 || len(result.ArtifactVerdicts) > 0
}

func normalizeArtifactVerdicts(verdicts map[string]ArtifactVerdict) map[string]ArtifactVerdict {
	if len(verdicts) == 0 {
		return nil
	}
	normalized := make(map[string]ArtifactVerdict, len(verdicts))
	for name, verdict := range verdicts {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		verdict.Status = strings.TrimSpace(verdict.Status)
		if !validArtifactVerdictStatus(verdict.Status) {
			continue
		}
		verdict.Summary = strings.TrimSpace(verdict.Summary)
		verdict.Reasons = normalizeStringSlice(verdict.Reasons)
		normalized[name] = verdict
	}
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

func normalizeStringSlice(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		normalized = append(normalized, value)
	}
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

func validArtifactVerdictStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case ArtifactVerdictSufficient, ArtifactVerdictInsufficient, ArtifactVerdictBlocked:
		return true
	default:
		return false
	}
}

type CheckpointPolicy struct {
	EveryNTurns    int      `toml:"every_n_turns" json:"every_n_turns,omitempty"`
	OnFilePatterns []string `toml:"on_file_patterns" json:"on_file_patterns,omitempty"`
	OnMaxTurns     int      `toml:"on_max_turns" json:"on_max_turns,omitempty"`
	OnTaskBoundary bool     `toml:"on_task_boundary" json:"on_task_boundary,omitempty"`
	Action         string   `toml:"action" json:"action,omitempty"`
}

type DriftGate struct {
	Name     string `toml:"name" json:"name"`
	Command  string `toml:"command" json:"command"`
	MaxValue int    `toml:"max_value" json:"max_value,omitempty"`
	Message  string `toml:"message" json:"message,omitempty"`
}

type DriftPolicy struct {
	Enabled             bool        `toml:"enabled" json:"enabled,omitempty"`
	EvaluateEveryNTurns int         `toml:"evaluate_every_n_turns" json:"evaluate_every_n_turns,omitempty"`
	EvaluatorProvider   string      `toml:"evaluator_provider" json:"evaluator_provider,omitempty"`
	EvaluatorModel      string      `toml:"evaluator_model" json:"evaluator_model,omitempty"`
	Mode                string      `toml:"mode" json:"mode,omitempty"`
	Threshold           string      `toml:"threshold" json:"threshold,omitempty"`
	Action              string      `toml:"action" json:"action,omitempty"`
	MaxDriftScore       int         `toml:"max_drift_score" json:"max_drift_score,omitempty"`
	CustomCriteria      []string    `toml:"custom_criteria" json:"custom_criteria,omitempty"`
	Gates               []DriftGate `toml:"gates" json:"gates,omitempty"`
	MaxAutoCorrections  int         `toml:"max_auto_corrections" json:"max_auto_corrections,omitempty"`
}

type DriftGateResult struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Value   int    `json:"value,omitempty"`
	Output  string `json:"output,omitempty"`
	Message string `json:"message,omitempty"`
}

type DriftResult struct {
	DriftScore         int      `json:"drift_score"`
	Classification     string   `json:"classification"`
	Explanation        string   `json:"explanation"`
	SpecificConcerns   []string `json:"specific_concerns,omitempty"`
	RecommendedAction  string   `json:"recommended_action,omitempty"`
	SteeringSuggestion string   `json:"steering_suggestion,omitempty"`
	Confidence         float64  `json:"confidence"`
}

type DriftCorrection struct {
	DriftScore        int      `json:"drift_score,omitempty"`
	Classification    string   `json:"classification,omitempty"`
	Explanation       string   `json:"explanation,omitempty"`
	Concerns          []string `json:"concerns,omitempty"`
	RecommendedAction string   `json:"recommended_action,omitempty"`
	Suggestion        string   `json:"suggestion,omitempty"`
	Confidence        float64  `json:"confidence,omitempty"`
}

type AutoResponseAnswer struct {
	QuestionMatch []string `toml:"question_match" json:"question_match,omitempty"`
	Answer        string   `toml:"answer" json:"answer"`
	Basis         string   `toml:"basis" json:"basis,omitempty"`
}

// Mission is the durable instruction package for a supervised task.
type Mission struct {
	Goal                string                   `toml:"goal" json:"goal"`
	Tasks               []string                 `toml:"tasks" json:"tasks"`
	DoneCriteria        []string                 `toml:"done_criteria" json:"done_criteria"`
	AllowedAssumptions  []string                 `toml:"allowed_assumptions" json:"allowed_assumptions"`
	ForbiddenActions    []string                 `toml:"forbidden_actions" json:"forbidden_actions"`
	CodingConventions   []string                 `toml:"coding_conventions" json:"coding_conventions"`
	VerificationGates   []VerificationGate       `toml:"verification_gates" json:"verification_gates"`
	TokenBudgetTotal    int                      `toml:"token_budget_total" json:"token_budget_total,omitempty"`
	OnBudgetExhausted   string                   `toml:"on_budget_exhausted" json:"on_budget_exhausted,omitempty"`
	MaxAutoContinue     int                      `toml:"max_auto_continue" json:"max_auto_continue,omitempty"`
	AutoResponsePolicy  []string                 `toml:"auto_response_policy" json:"auto_response_policy"`
	AutoResponseAnswers []AutoResponseAnswer     `toml:"auto_response_answers" json:"auto_response_answers,omitempty"`
	EscalationTriggers  []string                 `toml:"escalation_triggers" json:"escalation_triggers"`
	Evaluator           *EvaluatorConfigOverride `toml:"evaluator" json:"evaluator,omitempty"`
	Checkpoint          *CheckpointPolicy        `toml:"checkpoint" json:"checkpoint,omitempty"`
	Drift               *DriftPolicy             `toml:"drift" json:"drift,omitempty"`
	Quota               *QuotaPolicy             `toml:"quota" json:"quota,omitempty"`
	Recovery            *MissionRecovery         `toml:"recovery" json:"recovery,omitempty"`
	Phases              []Phase                  `toml:"phases" json:"phases"`
	EffectiveSources    *MissionEffectiveSources `toml:"-" json:"effective_sources,omitempty"`
	MaxAutoContinueSet  bool                     `toml:"-" json:"-"`
	TokenBudgetTotalSet bool                     `toml:"-" json:"-"`
}

type MissionEffectiveSources struct {
	MaxAutoContinue  string `toml:"-" json:"max_auto_continue,omitempty"`
	TokenBudgetTotal string `toml:"-" json:"token_budget_total,omitempty"`
}

type QuotaPolicy struct {
	Enabled  bool          `toml:"enabled" json:"enabled,omitempty"`
	Defaults QuotaDefaults `toml:"defaults" json:"defaults,omitempty"`
	Windows  QuotaWindows  `toml:"windows" json:"windows,omitempty"`
}

type QuotaDefaults struct {
	OnThreshold string `toml:"on_threshold" json:"on_threshold,omitempty"`
}

type QuotaWindows struct {
	Session QuotaWindow `toml:"session" json:"session,omitempty"`
	Weekly  QuotaWindow `toml:"weekly" json:"weekly,omitempty"`
}

type QuotaWindow struct {
	Enabled          bool `toml:"enabled" json:"enabled,omitempty"`
	ThresholdPercent int  `toml:"threshold_percent" json:"threshold_percent,omitempty"`
}

type MissionRecovery struct {
	ParentMissionRunID string `toml:"parent_mission_run_id" json:"parent_mission_run_id,omitempty"`
	ParentPhaseIndex   int    `toml:"parent_phase_index" json:"parent_phase_index,omitempty"`
	Artifact           string `toml:"artifact" json:"artifact,omitempty"`
	Purpose            string `toml:"purpose" json:"purpose,omitempty"`
}

// VerificationGate defines a command to run as a completion check.
type VerificationGate struct {
	Name          string `toml:"name" json:"name"`
	Command       string `toml:"command" json:"command"`
	FailureAction string `toml:"failure_action" json:"failure_action"`
	Class         string `toml:"class" json:"class,omitempty"`
	Precondition  string `toml:"precondition" json:"precondition,omitempty"`
}

// Phase defines one step in a phased mission pipeline.
type Phase struct {
	Name                string                 `toml:"name" json:"name"`
	Prompt              string                 `toml:"prompt" json:"prompt"`
	Provider            string                 `toml:"provider" json:"provider,omitempty"`
	Mode                string                 `toml:"mode" json:"mode,omitempty"`
	Requires            []PermissionCapability `toml:"requires" json:"requires,omitempty"`
	Model               string                 `toml:"model" json:"model,omitempty"`
	Effort              string                 `toml:"effort" json:"effort,omitempty"`
	RuleSet             string                 `toml:"rule_set" json:"rule_set,omitempty"`
	Inputs              []string               `toml:"inputs" json:"inputs,omitempty"`
	Outputs             []string               `toml:"outputs" json:"outputs,omitempty"`
	OnInsufficient      string                 `toml:"on_insufficient" json:"on_insufficient,omitempty"`
	ReworkTarget        string                 `toml:"rework_target" json:"rework_target,omitempty"`
	OnBudgetExhausted   string                 `toml:"on_budget_exhausted" json:"on_budget_exhausted,omitempty"`
	Gate                string                 `toml:"gate" json:"gate,omitempty"`
	GateCommand         string                 `toml:"gate_command" json:"gate_command,omitempty"`
	GateFailureAction   string                 `toml:"gate_failure_action" json:"gate_failure_action,omitempty"`
	Savepoint           bool                   `toml:"savepoint" json:"savepoint,omitempty"`
	SavepointAutoAccept *bool                  `toml:"savepoint_auto_accept" json:"savepoint_auto_accept,omitempty"`
	SavepointMessage    string                 `toml:"savepoint_message" json:"savepoint_message,omitempty"`
	MaxRuns             int                    `toml:"max_runs" json:"max_runs,omitempty"`
	MaxAutoContinue     int                    `toml:"max_auto_continue" json:"max_auto_continue,omitempty"`
	TokenBudgetTotal    int                    `toml:"token_budget_total" json:"token_budget_total,omitempty"`
	Checkpoint          *CheckpointPolicy      `toml:"checkpoint" json:"checkpoint,omitempty"`
	Drift               *DriftPolicy           `toml:"drift" json:"drift,omitempty"`
	MaxRunsSet          bool                   `toml:"-" json:"-"`
	MaxAutoContinueSet  bool                   `toml:"-" json:"-"`
	TokenBudgetTotalSet bool                   `toml:"-" json:"-"`
}

// SupervisoryDecision records an automatic answer given by the supervisor.
type SupervisoryDecision struct {
	Seq            int             `json:"seq"`
	TS             string          `json:"ts"`
	RunID          string          `json:"run_id"`
	Type           string          `json:"type,omitempty"`
	AgentQuestion  string          `json:"agent_question"`
	Response       string          `json:"response"`
	Justification  string          `json:"justification"`
	PolicyRef      string          `json:"policy_ref"`
	Detail         string          `json:"detail,omitempty"`
	EvaluatorRunID string          `json:"evaluator_run_id,omitempty"`
	EvaluatorModel string          `json:"evaluator_model,omitempty"`
	LatencyMS      int             `json:"latency_ms,omitempty"`
	InputTokens    int             `json:"input_tokens,omitempty"`
	OutputTokens   int             `json:"output_tokens,omitempty"`
	Confidence     float64         `json:"confidence,omitempty"`
	FallbackUsed   bool            `json:"fallback_used,omitempty"`
	FallbackReason string          `json:"fallback_reason,omitempty"`
	Assessment     json.RawMessage `json:"assessment,omitempty"`
}

const (
	GateFailureRetry    = "retry"
	GateFailureEscalate = "escalate"
	GateFailureIgnore   = "ignore"
)

const (
	VerificationGateClassDeterministic = "deterministic"
	VerificationGateClassEnvironment   = "environment"
)

const (
	MissionRunRunning               = "running"
	MissionRunPausedApproval        = "paused_approval"
	MissionRunPausedFindingsRouting = "paused_findings_routing"
	MissionRunPausedFailure         = "paused_failure"
	MissionRunPausedQuota           = "paused_quota"
	MissionRunPausedCheckpoint      = "paused_checkpoint"
	MissionRunPausedDrift           = "paused_drift"
	MissionRunPausedSavepoint       = "paused_savepoint"
	MissionRunCompleted             = "completed"
	MissionRunFailed                = "failed"
)

const (
	PhaseStatusPending   = "pending"
	PhaseStatusRunning   = "running"
	PhaseStatusCompleted = "completed"
	PhaseStatusFailed    = "failed"
	PhaseStatusSkipped   = "skipped"
)

type RunRecord struct {
	RunID                     string           `json:"run_id"`
	WorkspaceID               string           `json:"workspace_id"`
	WorkspaceRoot             string           `json:"workspace_root"`
	RepoID                    string           `json:"repo_id,omitempty"`
	SourceWorkspaceRoot       string           `json:"source_workspace_root,omitempty"`
	ExecutionWorkspaceRoot    string           `json:"execution_workspace_root,omitempty"`
	InvocationCWD             string           `json:"invocation_cwd"`
	Provider                  string           `json:"provider"`
	ProviderSessionID         string           `json:"provider_session_id"`
	Mode                      string           `json:"mode"`
	RuleSet                   string           `json:"rule_set"`
	Model                     string           `json:"model,omitempty"`
	Effort                    string           `json:"effort,omitempty"`
	ObservedModel             string           `json:"observed_model,omitempty"`
	ObservedEffort            string           `json:"observed_effort,omitempty"`
	AutoContinue              bool             `json:"auto_continue,omitempty"`
	AutoContinueLimit         int              `json:"auto_continue_limit,omitempty"`
	AutoContinueAttempt       int              `json:"auto_continue_attempt,omitempty"`
	ContinuedByRunID          string           `json:"continued_by_run_id,omitempty"`
	RuntimeState              string           `json:"runtime_state"`
	TaskState                 string           `json:"task_state"`
	SupervisorPID             int              `json:"supervisor_pid"`
	ProviderPID               int              `json:"provider_pid"`
	ContinueOfRunID           string           `json:"continue_of_run_id,omitempty"`
	CreatedAt                 string           `json:"created_at"`
	StartedAt                 string           `json:"started_at,omitempty"`
	UpdatedAt                 string           `json:"updated_at"`
	EndedAt                   string           `json:"ended_at,omitempty"`
	DeadlineAt                string           `json:"deadline_at,omitempty"`
	LastEventSeq              int              `json:"last_event_seq"`
	LastEventAt               string           `json:"last_event_at,omitempty"`
	ExitCode                  *int             `json:"exit_code"`
	Signal                    string           `json:"signal,omitempty"`
	PromptHash                string           `json:"prompt_hash"`
	PromptMetrics             *PromptMetrics   `json:"prompt_metrics,omitempty"`
	OriginalPrompt            string           `json:"original_prompt,omitempty"`
	RecoveryClass             string           `json:"recovery_class,omitempty"`
	AutoIterationMechanism    string           `json:"auto_iteration_mechanism,omitempty"`
	AutoIterationSourcePhase  string           `json:"auto_iteration_source_phase,omitempty"`
	AutoIterationSourceIndex  int              `json:"auto_iteration_source_index,omitempty"`
	AutoIterationTargetPhase  string           `json:"auto_iteration_target_phase,omitempty"`
	AutoIterationTargetIndex  int              `json:"auto_iteration_target_index,omitempty"`
	AutoIterationBlockedCode  string           `json:"auto_iteration_blocked_code,omitempty"`
	ContinuationPromptProfile string           `json:"continuation_prompt_profile,omitempty"`
	RunTimeoutSeconds         int              `json:"run_timeout_seconds,omitempty"`
	ResultPath                string           `json:"result_path,omitempty"`
	ErrorCode                 string           `json:"error_code,omitempty"`
	ProviderErrorCode         string           `json:"provider_error_code,omitempty"`
	ErrorMessage              string           `json:"error_message,omitempty"`
	AllowOutsideGit           bool             `json:"allow_outside_git,omitempty"`
	NativeInstructionPath     []string         `json:"native_instruction_paths,omitempty"`
	ChangedPaths              []string         `json:"changed_paths,omitempty"`
	ModifiedByRun             []string         `json:"modified_by_run,omitempty"`
	TurnCount                 int              `json:"turn_count,omitempty"`
	InputTokens               int              `json:"input_tokens,omitempty"`
	OutputTokens              int              `json:"output_tokens,omitempty"`
	TotalTokens               int              `json:"total_tokens,omitempty"`
	TokenUsageReliable        bool             `json:"token_usage_reliable,omitempty"`
	TokenUsageSource          string           `json:"token_usage_source,omitempty"`
	TokenBudgetTotal          int              `json:"token_budget_total,omitempty"`
	TokenBudgetRemaining      int              `json:"token_budget_remaining,omitempty"`
	TokenBudgetStatus         string           `json:"token_budget_status,omitempty"`
	TokenBudgetReason         string           `json:"token_budget_reason,omitempty"`
	Result                    *ProviderResult  `json:"result,omitempty"`
	DriftCorrection           *DriftCorrection `json:"drift_correction,omitempty"`
	MissionPath               string           `json:"mission_path,omitempty"`
	MissionHash               string           `json:"mission_hash,omitempty"`
	SkipVerificationGates     bool             `json:"skip_verification_gates,omitempty"`
	MissionRunID              string           `json:"mission_run_id,omitempty"`
	PhaseIndex                int              `json:"phase_index,omitempty"`
	PhaseName                 string           `json:"phase_name,omitempty"`
	CandidateBranch           string           `json:"candidate_branch,omitempty"`
	TargetBranch              string           `json:"target_branch,omitempty"`
	IsDriftEvaluation         bool             `json:"is_drift_evaluation,omitempty"`
	DriftForRunID             string           `json:"drift_for_run_id,omitempty"`
}

type PromptMetrics struct {
	PromptBytes         int `json:"prompt_bytes"`
	RulesBytes          int `json:"rules_bytes"`
	ContextBytes        int `json:"context_bytes"`
	CompiledBytes       int `json:"compiled_bytes"`
	MissionSectionBytes int `json:"mission_section_bytes,omitempty"`
	ArtifactInlineBytes int `json:"artifact_inline_bytes,omitempty"`
}

type RunEnvelope struct {
	RunID                string           `json:"run_id"`
	WorkspaceID          string           `json:"workspace_id"`
	WorkspaceRoot        string           `json:"workspace_root"`
	InvocationCWD        string           `json:"invocation_cwd"`
	Provider             string           `json:"provider"`
	ProviderSessionID    string           `json:"provider_session_id"`
	Mode                 string           `json:"mode"`
	Model                string           `json:"model,omitempty"`
	Effort               string           `json:"effort,omitempty"`
	RequestedModel       string           `json:"requested_model,omitempty"`
	RequestedEffort      string           `json:"requested_effort,omitempty"`
	ObservedModel        string           `json:"observed_model,omitempty"`
	ObservedEffort       string           `json:"observed_effort,omitempty"`
	ModelSource          string           `json:"model_source,omitempty"`
	EffortSource         string           `json:"effort_source,omitempty"`
	ContinueOfRunID      string           `json:"continue_of_run_id,omitempty"`
	RuntimeState         string           `json:"runtime_state"`
	TaskState            string           `json:"task_state"`
	AutoContinue         bool             `json:"auto_continue,omitempty"`
	AutoContinueLimit    int              `json:"auto_continue_limit,omitempty"`
	AutoContinueAttempt  int              `json:"auto_continue_attempt,omitempty"`
	ContinuedByRunID     string           `json:"continued_by_run_id,omitempty"`
	IsActive             bool             `json:"is_active"`
	IsTerminal           bool             `json:"is_terminal"`
	IsDone               bool             `json:"is_done"`
	NeedsFollowUp        bool             `json:"needs_follow_up"`
	CreatedAt            string           `json:"created_at"`
	UpdatedAt            string           `json:"updated_at"`
	EndedAt              string           `json:"ended_at,omitempty"`
	DeadlineAt           string           `json:"deadline_at,omitempty"`
	ErrorCode            string           `json:"error_code,omitempty"`
	ProviderErrorCode    string           `json:"provider_error_code,omitempty"`
	ErrorMessage         string           `json:"error_message,omitempty"`
	RunTimeoutSeconds    int              `json:"run_timeout_seconds,omitempty"`
	ChangedPaths         []string         `json:"changed_paths"`
	ModifiedByRun        []string         `json:"modified_by_run,omitempty"`
	TurnCount            int              `json:"turn_count,omitempty"`
	InputTokens          int              `json:"input_tokens,omitempty"`
	OutputTokens         int              `json:"output_tokens,omitempty"`
	TotalTokens          int              `json:"total_tokens,omitempty"`
	TokenUsageReliable   bool             `json:"token_usage_reliable,omitempty"`
	TokenUsageSource     string           `json:"token_usage_source,omitempty"`
	TokenBudgetTotal     int              `json:"token_budget_total,omitempty"`
	TokenBudgetRemaining int              `json:"token_budget_remaining,omitempty"`
	TokenBudgetStatus    string           `json:"token_budget_status,omitempty"`
	TokenBudgetReason    string           `json:"token_budget_reason,omitempty"`
	NativeInstructionals []string         `json:"native_instruction_paths"`
	Result               *ProviderResult  `json:"result"`
	DriftCorrection      *DriftCorrection `json:"drift_correction,omitempty"`
	MissionPath          string           `json:"mission_path,omitempty"`
	MissionHash          string           `json:"mission_hash,omitempty"`
	MissionRunID         string           `json:"mission_run_id,omitempty"`
	PhaseIndex           int              `json:"phase_index,omitempty"`
	PhaseName            string           `json:"phase_name,omitempty"`
	IsDriftEvaluation    bool             `json:"is_drift_evaluation,omitempty"`
	DriftForRunID        string           `json:"drift_for_run_id,omitempty"`
	Paths                RunPaths         `json:"paths"`
}

type QuotaSnapshot struct {
	Provider         string `json:"provider,omitempty"`
	Window           string `json:"window,omitempty"`
	RemainingPercent int    `json:"remaining_percent,omitempty"`
	FetchedAt        string `json:"fetched_at,omitempty"`
	ResetsAt         string `json:"resets_at,omitempty"`
	Reliable         bool   `json:"reliable,omitempty"`
}

type MissionRun struct {
	MissionRunID             string                   `json:"mission_run_id"`
	Label                    string                   `json:"label,omitempty"`
	WorkspaceID              string                   `json:"workspace_id"`
	WorkspaceRoot            string                   `json:"workspace_root"`
	RepoID                   string                   `json:"repo_id,omitempty"`
	SourceWorkspaceRoot      string                   `json:"source_workspace_root,omitempty"`
	ExecutionWorkspaceID     string                   `json:"execution_workspace_id,omitempty"`
	ExecutionWorkspaceRoot   string                   `json:"execution_workspace_root,omitempty"`
	IsolationMode            string                   `json:"isolation_mode,omitempty"`
	TargetBranch             string                   `json:"target_branch,omitempty"`
	CandidateBranch          string                   `json:"candidate_branch,omitempty"`
	BaseHead                 string                   `json:"base_head,omitempty"`
	PromotionStatus          string                   `json:"promotion_status,omitempty"`
	PromotionStrategy        string                   `json:"promotion_strategy,omitempty"`
	PromotedAt               string                   `json:"promoted_at,omitempty"`
	PromotionBlockedCode     string                   `json:"promotion_blocked_code,omitempty"`
	PromotionBlockedReason   string                   `json:"promotion_blocked_reason,omitempty"`
	Warnings                 []string                 `json:"warnings,omitempty"`
	AutoRerouteCounters      []AutoRerouteCounter     `json:"auto_reroute_counters,omitempty"`
	AutoIteration            *AutoIterationState      `json:"auto_iteration,omitempty"`
	MissionPath              string                   `json:"mission_path"`
	MissionHash              string                   `json:"mission_hash"`
	Phases                   []PhaseStatus            `json:"phases"`
	CurrentPhase             int                      `json:"current_phase"`
	Status                   string                   `json:"status"`
	RecoveryReason           string                   `json:"recovery_reason,omitempty"`
	TransitionState          string                   `json:"transition_state,omitempty"`
	TransitionUpdatedAt      string                   `json:"transition_updated_at,omitempty"`
	Detached                 bool                     `json:"detached,omitempty"`
	SupervisorPID            int                      `json:"supervisor_pid,omitempty"`
	PendingAction            string                   `json:"pending_action,omitempty"`
	PendingFeedback          string                   `json:"pending_feedback,omitempty"`
	CheckpointSeq            int                      `json:"checkpoint_seq,omitempty"`
	DriftSeq                 int                      `json:"drift_seq,omitempty"`
	SavepointSeq             int                      `json:"savepoint_seq,omitempty"`
	SavepointIdentity        *SavepointIdentity       `json:"savepoint_identity,omitempty"`
	PendingSavepoint         *PendingSavepointRecord  `json:"pending_savepoint,omitempty"`
	VerificationResults      []VerificationGateResult `json:"verification_results,omitempty"`
	VerificationSummary      string                   `json:"verification_summary,omitempty"`
	InputTokens              int                      `json:"input_tokens,omitempty"`
	OutputTokens             int                      `json:"output_tokens,omitempty"`
	TotalTokens              int                      `json:"total_tokens,omitempty"`
	TokenUsageReliable       bool                     `json:"token_usage_reliable,omitempty"`
	TokenUsageSource         string                   `json:"token_usage_source,omitempty"`
	TokenBudgetTotal         int                      `json:"token_budget_total,omitempty"`
	TokenBudgetRemaining     int                      `json:"token_budget_remaining,omitempty"`
	TokenBudgetStatus        string                   `json:"token_budget_status,omitempty"`
	TokenBudgetReason        string                   `json:"token_budget_reason,omitempty"`
	TokenBudgetAccountedRuns []string                 `json:"token_budget_accounted_runs,omitempty"`
	QuotaSnapshots           []QuotaSnapshot          `json:"quota_snapshots,omitempty"`
	QuotaStatus              string                   `json:"quota_status,omitempty"`
	QuotaReason              string                   `json:"quota_reason,omitempty"`
	QuotaAction              string                   `json:"quota_action,omitempty"`
	QuotaProvider            string                   `json:"quota_provider,omitempty"`
	QuotaWindow              string                   `json:"quota_window,omitempty"`
	QuotaRemainingPercent    int                      `json:"quota_remaining_percent,omitempty"`
	QuotaThresholdPercent    int                      `json:"quota_threshold_percent,omitempty"`
	EvaluatorHealth          *EvaluatorHealthStatus   `json:"evaluator_health,omitempty"`
	CreatedAt                string                   `json:"created_at"`
	UpdatedAt                string                   `json:"updated_at"`
	CompletedAt              string                   `json:"completed_at,omitempty"`
}

type EvaluatorHealthStatus struct {
	Status               string `json:"status,omitempty"`
	ConsecutiveFallbacks int    `json:"consecutive_fallbacks,omitempty"`
	DegradedAt           string `json:"degraded_at,omitempty"`
	LastEvaluatorType    string `json:"last_evaluator_type,omitempty"`
	LastEvaluatorModel   string `json:"last_evaluator_model,omitempty"`
	LastSuccessAt        string `json:"last_success_at,omitempty"`
	LastSuccessType      string `json:"last_success_type,omitempty"`
	LastFallbackAt       string `json:"last_fallback_at,omitempty"`
	LastFallbackType     string `json:"last_fallback_type,omitempty"`
	LastFallbackReason   string `json:"last_fallback_reason,omitempty"`
}

type AutoRerouteCounter struct {
	SourcePhase      string `json:"source_phase,omitempty"`
	SourcePhaseIndex int    `json:"source_phase_index,omitempty"`
	TargetPhase      string `json:"target_phase,omitempty"`
	TargetPhaseIndex int    `json:"target_phase_index,omitempty"`
	BlockedCode      string `json:"blocked_code,omitempty"`
	Count            int    `json:"count,omitempty"`
	LastTriggeredAt  string `json:"last_triggered_at,omitempty"`
}

type AutoIterationState struct {
	EventCount         int                      `json:"event_count,omitempty"`
	EventLimit         int                      `json:"event_limit,omitempty"`
	TokenCeiling       int                      `json:"token_ceiling,omitempty"`
	InputTokens        int                      `json:"input_tokens,omitempty"`
	OutputTokens       int                      `json:"output_tokens,omitempty"`
	TotalTokens        int                      `json:"total_tokens,omitempty"`
	TokenUsageReliable bool                     `json:"token_usage_reliable,omitempty"`
	LastTriggeredAt    string                   `json:"last_triggered_at,omitempty"`
	LastStopReason     string                   `json:"last_stop_reason,omitempty"`
	LastStopDetail     string                   `json:"last_stop_detail,omitempty"`
	LastStopAt         string                   `json:"last_stop_at,omitempty"`
	AccountedRuns      []string                 `json:"accounted_runs,omitempty"`
	Breakdown          []AutoIterationBreakdown `json:"breakdown,omitempty"`
}

type AutoIterationBreakdown struct {
	Mechanism          string `json:"mechanism,omitempty"`
	SourcePhase        string `json:"source_phase,omitempty"`
	SourcePhaseIndex   int    `json:"source_phase_index,omitempty"`
	TargetPhase        string `json:"target_phase,omitempty"`
	TargetPhaseIndex   int    `json:"target_phase_index,omitempty"`
	BlockedCode        string `json:"blocked_code,omitempty"`
	Count              int    `json:"count,omitempty"`
	InputTokens        int    `json:"input_tokens,omitempty"`
	OutputTokens       int    `json:"output_tokens,omitempty"`
	TotalTokens        int    `json:"total_tokens,omitempty"`
	TokenUsageReliable bool   `json:"token_usage_reliable,omitempty"`
	LastTriggeredAt    string `json:"last_triggered_at,omitempty"`
}

type PhaseStatus struct {
	Name                     string                       `json:"name"`
	RunID                    string                       `json:"run_id,omitempty"`
	Status                   string                       `json:"status"`
	RunCount                 int                          `json:"run_count,omitempty"`
	MaxRuns                  int                          `json:"max_runs,omitempty"`
	ConfiguredEvaluator      *EvaluatorResolutionSnapshot `json:"configured_evaluator,omitempty"`
	TaskState                string                       `json:"task_state,omitempty"`
	FailureSummary           string                       `json:"failure_summary,omitempty"`
	FailureTriage            *FailureTriageSummary        `json:"failure_triage,omitempty"`
	StallRecovery            *StallRecoverySummary        `json:"stall_recovery,omitempty"`
	InlineIntervention       *InlineInterventionSummary   `json:"inline_intervention,omitempty"`
	StartedAt                string                       `json:"started_at,omitempty"`
	EndedAt                  string                       `json:"ended_at,omitempty"`
	DurationMS               int                          `json:"duration_ms,omitempty"`
	ErrorCode                string                       `json:"error_code,omitempty"`
	ErrorMessage             string                       `json:"error_message,omitempty"`
	ExitCode                 *int                         `json:"exit_code,omitempty"`
	TurnCount                int                          `json:"turn_count,omitempty"`
	ChangedPaths             []string                     `json:"changed_paths,omitempty"`
	Artifacts                []string                     `json:"artifacts,omitempty"`
	ProviderVerdicts         []PhaseArtifactVerdictStatus `json:"provider_verdicts,omitempty"`
	RoutingOutcome           *PhaseRoutingOutcome         `json:"routing_outcome,omitempty"`
	VerificationResults      []VerificationGateResult     `json:"verification_results,omitempty"`
	VerificationSummary      string                       `json:"verification_summary,omitempty"`
	VerificationStatus       string                       `json:"verification_status,omitempty"`
	VerificationReason       string                       `json:"verification_reason,omitempty"`
	InputTokens              int                          `json:"input_tokens,omitempty"`
	OutputTokens             int                          `json:"output_tokens,omitempty"`
	TotalTokens              int                          `json:"total_tokens,omitempty"`
	TokenUsageReliable       bool                         `json:"token_usage_reliable,omitempty"`
	TokenUsageSource         string                       `json:"token_usage_source,omitempty"`
	TokenBudgetTotal         int                          `json:"token_budget_total,omitempty"`
	TokenBudgetRemaining     int                          `json:"token_budget_remaining,omitempty"`
	TokenBudgetStatus        string                       `json:"token_budget_status,omitempty"`
	TokenBudgetReason        string                       `json:"token_budget_reason,omitempty"`
	TokenBudgetAccountedRuns []string                     `json:"token_budget_accounted_runs,omitempty"`
}

type PhaseArtifactVerdictStatus struct {
	Artifact string   `json:"artifact"`
	Status   string   `json:"status"`
	Summary  string   `json:"summary,omitempty"`
	Reasons  []string `json:"reasons,omitempty"`
}

type PhaseRoutingOutcome struct {
	Source                  string  `json:"source,omitempty"`
	Action                  string  `json:"action,omitempty"`
	TargetPhase             string  `json:"target_phase,omitempty"`
	TargetPhaseIndex        *int    `json:"target_phase_index,omitempty"`
	Justification           string  `json:"justification,omitempty"`
	Detail                  string  `json:"detail,omitempty"`
	ProviderVerdictArtifact string  `json:"provider_verdict_artifact,omitempty"`
	ProviderVerdictStatus   string  `json:"provider_verdict_status,omitempty"`
	BlockedCode             string  `json:"blocked_code,omitempty"`
	BlockedReason           string  `json:"blocked_reason,omitempty"`
	AutoRerouteCount        int     `json:"auto_reroute_count,omitempty"`
	AutoRerouteLimit        int     `json:"auto_reroute_limit,omitempty"`
	ResumeGuidance          string  `json:"resume_guidance,omitempty"`
	AutomationBlockedReason string  `json:"automation_blocked_reason,omitempty"`
	EvaluatorProceed        *bool   `json:"evaluator_proceed,omitempty"`
	EvaluatorConfidence     float64 `json:"evaluator_confidence,omitempty"`
	EvaluatorRecommendation string  `json:"evaluator_recommendation,omitempty"`
}

type VerificationGateResult struct {
	Name          string `json:"name"`
	Command       string `json:"command"`
	Passed        bool   `json:"passed"`
	Output        string `json:"output,omitempty"`
	ExitCode      int    `json:"exit_code"`
	FailureAction string `json:"failure_action,omitempty"`
	Class         string `json:"class,omitempty"`
	Precondition  string `json:"precondition,omitempty"`
	Skipped       bool   `json:"skipped,omitempty"`
	SkipReason    string `json:"skip_reason,omitempty"`
}

type CheckpointRecord struct {
	Seq          int      `json:"seq"`
	TS           string   `json:"ts"`
	RunID        string   `json:"run_id"`
	PhaseIndex   int      `json:"phase_index"`
	PhaseName    string   `json:"phase_name"`
	TurnCount    int      `json:"turn_count"`
	Reason       string   `json:"reason"`
	Action       string   `json:"action"`
	ChangedPaths []string `json:"changed_paths,omitempty"`
	SummaryMD    string   `json:"summary_md,omitempty"`
	UserResponse string   `json:"user_response,omitempty"`
	UserFeedback string   `json:"user_feedback,omitempty"`
}

type DriftRecord struct {
	Seq               int               `json:"seq"`
	TS                string            `json:"ts"`
	RunID             string            `json:"run_id"`
	PhaseIndex        int               `json:"phase_index"`
	PhaseName         string            `json:"phase_name"`
	TurnCount         int               `json:"turn_count"`
	EvaluatorProvider string            `json:"evaluator_provider,omitempty"`
	EvaluatorRunID    string            `json:"evaluator_run_id,omitempty"`
	EvaluatorModel    string            `json:"evaluator_model,omitempty"`
	LatencyMS         int               `json:"latency_ms,omitempty"`
	InputTokens       int               `json:"input_tokens,omitempty"`
	OutputTokens      int               `json:"output_tokens,omitempty"`
	Result            *DriftResult      `json:"result,omitempty"`
	GateResults       []DriftGateResult `json:"gate_results,omitempty"`
	ActionTaken       string            `json:"action_taken"`
	AutoCorrectionSeq int               `json:"auto_correction_seq,omitempty"`
}

type PromotionAttempt struct {
	Seq                int                        `json:"seq"`
	TS                 string                     `json:"ts"`
	MissionRunID       string                     `json:"mission_run_id"`
	TargetBranch       string                     `json:"target_branch"`
	CandidateBranch    string                     `json:"candidate_branch"`
	TargetHead         string                     `json:"target_head"`
	Strategy           string                     `json:"strategy"`
	RecoveryAttempt    int                        `json:"recovery_attempt,omitempty"`
	RecoveryReason     string                     `json:"recovery_reason,omitempty"`
	RecoveryAction     string                     `json:"recovery_action,omitempty"`
	BaseHeadBefore     string                     `json:"base_head_before,omitempty"`
	RebasedTargetHead  string                     `json:"rebased_target_head,omitempty"`
	MergeSucceeded     bool                       `json:"merge_succeeded"`
	VerificationPassed bool                       `json:"verification_passed"`
	BlockingReason     string                     `json:"blocking_reason,omitempty"`
	EvaluatorUsed      bool                       `json:"evaluator_used,omitempty"`
	EvaluatorFallback  string                     `json:"evaluator_fallback,omitempty"`
	ConflictSummary    string                     `json:"conflict_summary,omitempty"`
	ConflictPaths      []string                   `json:"conflict_paths,omitempty"`
	ConflictSiblings   []PromotionConflictSibling `json:"conflict_siblings,omitempty"`
	VerificationNotes  []string                   `json:"verification_notes,omitempty"`
	FinalCommit        string                     `json:"final_commit,omitempty"`
}

type PromotionConflictSibling struct {
	MissionRunID string   `json:"mission_run_id"`
	PromotedAt   string   `json:"promoted_at,omitempty"`
	MatchedPaths []string `json:"matched_paths,omitempty"`
}

type SavepointIdentity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type SavepointRecord struct {
	Seq           int      `json:"seq"`
	AttemptID     string   `json:"attempt_id"`
	TS            string   `json:"ts"`
	MissionRunID  string   `json:"mission_run_id"`
	PhaseIndex    int      `json:"phase_index"`
	PhaseName     string   `json:"phase_name"`
	RunID         string   `json:"run_id"`
	Reason        string   `json:"reason"`
	Message       string   `json:"message,omitempty"`
	MessageSuffix string   `json:"message_suffix,omitempty"`
	Commit        string   `json:"commit"`
	CreatedCommit bool     `json:"created_commit"`
	IncludedPaths []string `json:"included_paths,omitempty"`
	ExcludedPaths []string `json:"excluded_paths,omitempty"`
}

type PendingSavepointRecord struct {
	Seq             int      `json:"seq"`
	AttemptID       string   `json:"attempt_id"`
	TS              string   `json:"ts"`
	MissionRunID    string   `json:"mission_run_id"`
	PhaseIndex      int      `json:"phase_index"`
	PhaseName       string   `json:"phase_name"`
	RunID           string   `json:"run_id"`
	Reason          string   `json:"reason"`
	Message         string   `json:"message,omitempty"`
	MessageSuffix   string   `json:"message_suffix,omitempty"`
	CandidateBranch string   `json:"candidate_branch,omitempty"`
	GitResolved     bool     `json:"git_resolved,omitempty"`
	Commit          string   `json:"commit,omitempty"`
	CreatedCommit   bool     `json:"created_commit,omitempty"`
	IncludedPaths   []string `json:"included_paths,omitempty"`
	ExcludedPaths   []string `json:"excluded_paths,omitempty"`
}

type RunPaths struct {
	RunDir          string `json:"run_dir"`
	StderrLog       string `json:"stderr_log"`
	RawEvents       string `json:"raw_events"`
	NormalizedEvent string `json:"normalized_events"`
	ResultJSON      string `json:"result_json"`
	MissionJSON     string `json:"mission_json,omitempty"`
	DecisionsJSONL  string `json:"decisions_jsonl,omitempty"`
	ArtifactsDir    string `json:"artifacts_dir,omitempty"`
}

type ProviderEvent struct {
	Seq       int            `json:"seq"`
	TS        string         `json:"ts"`
	RunID     string         `json:"run_id"`
	Source    string         `json:"source"`
	Type      string         `json:"type"`
	SessionID string         `json:"session_id,omitempty"`
	Payload   map[string]any `json:"payload"`
}

type ExitStatus struct {
	ExitCode int
	Signal   string
}

// Capabilities reports provider contract metadata discovered during Detect().
//
// The three result-contract flags below are descriptive first. They document
// what the provider CLI appears to guarantee, but they do not by themselves
// authorize common runtime code to change parse or recovery policy. Provider-
// local runtime and parser logic remain authoritative unless a later design
// explicitly promotes these flags into control flow.
type Capabilities struct {
	SupportsResume                 bool
	SupportsApprovalFlag           bool
	SupportsResumeCD               bool
	SupportsResumeSchema           bool
	SupportsConfigOverride         bool
	SupportsDirectResultFile       bool
	SupportsStructuredOutputSchema bool
	SupportsJSONLStreamOutput      bool
}

type DoctorCheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
	Code    string `json:"code,omitempty"`
	Warning bool   `json:"warning,omitempty"`
}

type DoctorReport struct {
	GeneratedAt string        `json:"generated_at"`
	Checks      []DoctorCheck `json:"checks"`
}

type CompileResult struct {
	Prompt       []byte
	ContextJSON  []byte
	RulesText    []byte
	PromptHash   string
	TrimWarnings []string
}

func NowRFC3339(ts time.Time) string {
	return ts.UTC().Format(time.RFC3339)
}
