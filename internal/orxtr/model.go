package orxtr

import (
	schema "github.com/mssoftjp/orxtr/internal/schema"
	"time"
)

const (
	ProviderCodex   = schema.ProviderCodex
	ProviderClaude  = schema.ProviderClaude
	ProviderCopilot = schema.ProviderCopilot
	ModeInspect     = schema.ModeInspect
	ModeMutate      = schema.ModeMutate
)

const (
	RuntimeQueued      = schema.RuntimeQueued
	RuntimeStarting    = schema.RuntimeStarting
	RuntimeRunning     = schema.RuntimeRunning
	RuntimeStalled     = schema.RuntimeStalled
	RuntimeCompleted   = schema.RuntimeCompleted
	RuntimeFailed      = schema.RuntimeFailed
	RuntimeInterrupted = schema.RuntimeInterrupted
)

const (
	TaskInProgress = schema.TaskInProgress
	TaskDone       = schema.TaskDone
	TaskNeedsInput = schema.TaskNeedsInput
	TaskBlocked    = schema.TaskBlocked
	TaskRetryable  = schema.TaskRetryable
	TaskPartial    = schema.TaskPartial
)

const (
	MissionRunRunning               = schema.MissionRunRunning
	MissionRunPausedApproval        = schema.MissionRunPausedApproval
	MissionRunPausedFindingsRouting = schema.MissionRunPausedFindingsRouting
	MissionRunPausedFailure         = schema.MissionRunPausedFailure
	MissionRunPausedQuota           = schema.MissionRunPausedQuota
	MissionRunPausedCheckpoint      = schema.MissionRunPausedCheckpoint
	MissionRunPausedDrift           = schema.MissionRunPausedDrift
	MissionRunPausedSavepoint       = schema.MissionRunPausedSavepoint
	MissionRunCompleted             = schema.MissionRunCompleted
	MissionRunFailed                = schema.MissionRunFailed
)

const (
	PhaseStatusPending   = schema.PhaseStatusPending
	PhaseStatusRunning   = schema.PhaseStatusRunning
	PhaseStatusCompleted = schema.PhaseStatusCompleted
	PhaseStatusFailed    = schema.PhaseStatusFailed
	PhaseStatusSkipped   = schema.PhaseStatusSkipped
)

type Config = schema.Config
type ExecutionPolicy = schema.ExecutionPolicy
type Providers = schema.Providers
type CodexProviderConfig = schema.CodexProviderConfig
type ClaudeProviderConfig = schema.ClaudeProviderConfig
type CopilotProviderConfig = schema.CopilotProviderConfig
type ContextConfig = schema.ContextConfig
type UIConfig = schema.UIConfig
type WorkspaceInfo = schema.WorkspaceInfo
type ShellSnapshot = schema.ShellSnapshot
type GitSnapshot = schema.GitSnapshot
type ProviderResult = schema.ProviderResult
type ArtifactVerdict = schema.ArtifactVerdict
type PhaseArtifactVerdictStatus = schema.PhaseArtifactVerdictStatus
type PhaseRoutingOutcome = schema.PhaseRoutingOutcome
type VerificationGate = schema.VerificationGate
type VerificationGateResult = schema.VerificationGateResult
type RunRecord = schema.RunRecord
type RunEnvelope = schema.RunEnvelope
type RunPaths = schema.RunPaths
type ProviderEvent = schema.ProviderEvent
type ExitStatus = schema.ExitStatus
type Capabilities = schema.Capabilities
type DoctorCheck = schema.DoctorCheck
type DoctorReport = schema.DoctorReport
type CompileResult = schema.CompileResult
type Mission = schema.Mission
type QuotaPolicy = schema.QuotaPolicy
type QuotaDefaults = schema.QuotaDefaults
type QuotaWindows = schema.QuotaWindows
type QuotaWindow = schema.QuotaWindow
type QuotaSnapshot = schema.QuotaSnapshot
type Phase = schema.Phase
type MissionRun = schema.MissionRun
type PhaseStatus = schema.PhaseStatus
type SupervisoryDecision = schema.SupervisoryDecision
type CheckpointRecord = schema.CheckpointRecord
type DriftRecord = schema.DriftRecord
type DriftGateResult = schema.DriftGateResult
type DriftCorrection = schema.DriftCorrection
type PromotionAttempt = schema.PromotionAttempt
type SavepointIdentity = schema.SavepointIdentity
type SavepointRecord = schema.SavepointRecord
type PendingSavepointRecord = schema.PendingSavepointRecord

func nowRFC3339(ts time.Time) string {
	return schema.NowRFC3339(ts)
}
