package orxtr

import (
	"encoding/json"
	"strings"
	"testing"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

func TestIntegrateBlockedResultPausesForSourceWorkspaceDirty(t *testing.T) {
	result := integrateBlockedResult(&Mission{
		Phases: []Phase{
			{Name: "fix"},
			{Name: schema.PhaseBuiltinIntegrate},
		},
	}, Phase{
		Name:           schema.PhaseBuiltinIntegrate,
		OnInsufficient: schema.PhaseOnInsufficientRework,
		ReworkTarget:   "fix",
		Outputs:        []string{"integrate.md"},
	}, 1, schema.PromotionBlockedCodeSourceWorkspaceDirty, "source workspace must be clean before promotion finalization")

	if result == nil || result.Result == nil || result.Decision == nil {
		t.Fatalf("integrateBlockedResult() = %+v", result)
	}
	if result.Result.TaskState != schema.TaskDone {
		t.Fatalf("TaskState = %q, want %q", result.Result.TaskState, schema.TaskDone)
	}
	if result.Decision.Response != schema.PhaseRoutingActionPause {
		t.Fatalf("Decision.Response = %q, want %q", result.Decision.Response, schema.PhaseRoutingActionPause)
	}
	var payload struct {
		Action         string `json:"action"`
		BlockedCode    string `json:"blocked_code"`
		BlockedReason  string `json:"blocked_reason"`
		ResumeGuidance string `json:"resume_guidance"`
	}
	if err := json.Unmarshal(result.Decision.Assessment, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Action != schema.PhaseRoutingActionPause {
		t.Fatalf("payload.Action = %q, want %q", payload.Action, schema.PhaseRoutingActionPause)
	}
	if payload.BlockedCode != schema.PromotionBlockedCodeSourceWorkspaceDirty {
		t.Fatalf("payload.BlockedCode = %q", payload.BlockedCode)
	}
	if !strings.Contains(payload.ResumeGuidance, "clean the source workspace") {
		t.Fatalf("payload.ResumeGuidance = %q", payload.ResumeGuidance)
	}
	if got := result.Result.Artifacts["integrate.md"]; !strings.Contains(got, "source workspace must be clean") {
		t.Fatalf("integrate artifact = %q", got)
	}
}

func TestIntegrateBlockedResultReworksVerificationFailureWithAutoRerouteLimit(t *testing.T) {
	result := integrateBlockedResult(&Mission{
		Phases: []Phase{
			{Name: "fix"},
			{Name: schema.PhaseBuiltinIntegrate},
		},
	}, Phase{
		Name:           schema.PhaseBuiltinIntegrate,
		OnInsufficient: schema.PhaseOnInsufficientRework,
		ReworkTarget:   "fix",
		Outputs:        []string{"integrate.md"},
	}, 1, schema.PromotionBlockedCodeVerificationFailure, "integrated verification failed")

	if result == nil || result.Result == nil || result.Decision == nil {
		t.Fatalf("integrateBlockedResult() = %+v", result)
	}
	if result.Decision.Response != "auto_rework" {
		t.Fatalf("Decision.Response = %q, want auto_rework", result.Decision.Response)
	}
	var payload struct {
		Action           string `json:"action"`
		TargetPhase      string `json:"target_phase"`
		AutoRerouteLimit int    `json:"auto_reroute_limit"`
		ResumeGuidance   string `json:"resume_guidance"`
	}
	if err := json.Unmarshal(result.Decision.Assessment, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Action != schema.PhaseOnInsufficientRework {
		t.Fatalf("payload.Action = %q, want %q", payload.Action, schema.PhaseOnInsufficientRework)
	}
	if payload.TargetPhase != "fix" {
		t.Fatalf("payload.TargetPhase = %q, want fix", payload.TargetPhase)
	}
	if payload.AutoRerouteLimit != 2 {
		t.Fatalf("payload.AutoRerouteLimit = %d, want 2", payload.AutoRerouteLimit)
	}
	if !strings.Contains(payload.ResumeGuidance, "integrated verification failure") {
		t.Fatalf("payload.ResumeGuidance = %q", payload.ResumeGuidance)
	}
}

func TestIntegrateBlockedResultPausesForTargetHeadDrift(t *testing.T) {
	result := integrateBlockedResult(&Mission{
		Phases: []Phase{
			{Name: "fix"},
			{Name: schema.PhaseBuiltinIntegrate},
		},
	}, Phase{
		Name:           schema.PhaseBuiltinIntegrate,
		OnInsufficient: schema.PhaseOnInsufficientRework,
		ReworkTarget:   "fix",
		Outputs:        []string{"integrate.md"},
	}, 1, schema.PromotionBlockedCodeTargetHeadDrift, "promotion recovery exhausted after 2 attempts: target branch \"main\" kept moving during promotion")

	if result == nil || result.Decision == nil {
		t.Fatalf("integrateBlockedResult() = %+v", result)
	}
	var payload struct {
		Action         string `json:"action"`
		BlockedCode    string `json:"blocked_code"`
		ResumeGuidance string `json:"resume_guidance"`
	}
	if err := json.Unmarshal(result.Decision.Assessment, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Action != schema.PhaseRoutingActionPause || payload.BlockedCode != schema.PromotionBlockedCodeTargetHeadDrift {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(payload.ResumeGuidance, "latest target branch") {
		t.Fatalf("payload.ResumeGuidance = %q", payload.ResumeGuidance)
	}
}

func TestIntegrateBlockedResultPausesConflictWhenConflictTriageIsUnavailable(t *testing.T) {
	result := integrateBlockedResult(&Mission{
		Phases: []Phase{
			{Name: "fix"},
			{Name: schema.PhaseBuiltinIntegrate},
		},
	}, Phase{
		Name:           schema.PhaseBuiltinIntegrate,
		OnInsufficient: schema.PhaseOnInsufficientRework,
		ReworkTarget:   "fix",
		Outputs:        []string{"integrate.md"},
	}, 1, schema.PromotionBlockedCodeRebaseConflict, "rebase conflict: app.txt; evaluator fallback: evaluator unavailable: conflict_triage_disabled")

	if result == nil || result.Decision == nil {
		t.Fatalf("integrateBlockedResult() = %+v", result)
	}
	var payload struct {
		Action         string `json:"action"`
		BlockedCode    string `json:"blocked_code"`
		ResumeGuidance string `json:"resume_guidance"`
	}
	if err := json.Unmarshal(result.Decision.Assessment, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Action != schema.PhaseRoutingActionPause || payload.BlockedCode != schema.PromotionBlockedCodeRebaseConflict {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(payload.ResumeGuidance, "conflict triage is unavailable") {
		t.Fatalf("payload.ResumeGuidance = %q", payload.ResumeGuidance)
	}
}

func TestIntegrateBlockedResultHonorsExplicitStopPolicy(t *testing.T) {
	result := integrateBlockedResult(&Mission{
		Phases: []Phase{
			{Name: "fix"},
			{Name: schema.PhaseBuiltinIntegrate},
		},
	}, Phase{
		Name:           schema.PhaseBuiltinIntegrate,
		OnInsufficient: schema.PhaseOnInsufficientStop,
		Outputs:        []string{"integrate.md"},
	}, 1, schema.PromotionBlockedCodeSourceWorkspaceDirty, "source workspace must be clean before promotion finalization")

	if result == nil || result.Decision == nil {
		t.Fatalf("integrateBlockedResult() = %+v", result)
	}
	if result.Decision.Response != schema.PhaseOnInsufficientStop {
		t.Fatalf("Decision.Response = %q, want %q", result.Decision.Response, schema.PhaseOnInsufficientStop)
	}
	var payload struct {
		Action         string `json:"action"`
		BlockedCode    string `json:"blocked_code"`
		ResumeGuidance string `json:"resume_guidance"`
	}
	if err := json.Unmarshal(result.Decision.Assessment, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Action != schema.PhaseOnInsufficientStop {
		t.Fatalf("payload.Action = %q, want %q", payload.Action, schema.PhaseOnInsufficientStop)
	}
	if payload.BlockedCode != schema.PromotionBlockedCodeSourceWorkspaceDirty {
		t.Fatalf("payload.BlockedCode = %q", payload.BlockedCode)
	}
	if !strings.Contains(payload.ResumeGuidance, "clean the source workspace") {
		t.Fatalf("payload.ResumeGuidance = %q", payload.ResumeGuidance)
	}
}

func TestIntegrateBlockedResultHonorsExplicitAcceptPolicy(t *testing.T) {
	result := integrateBlockedResult(&Mission{
		Phases: []Phase{
			{Name: "fix"},
			{Name: schema.PhaseBuiltinIntegrate},
		},
	}, Phase{
		Name:           schema.PhaseBuiltinIntegrate,
		OnInsufficient: schema.PhaseOnInsufficientAcceptWithWarning,
		Outputs:        []string{"integrate.md"},
	}, 1, schema.PromotionBlockedCodeSourceWorkspaceDirty, "source workspace must be clean before promotion finalization")

	if result == nil || result.Decision == nil {
		t.Fatalf("integrateBlockedResult() = %+v", result)
	}
	if result.Decision.Response != schema.PhaseOnInsufficientAcceptWithWarning {
		t.Fatalf("Decision.Response = %q, want %q", result.Decision.Response, schema.PhaseOnInsufficientAcceptWithWarning)
	}
	var payload struct {
		Action         string `json:"action"`
		BlockedCode    string `json:"blocked_code"`
		ResumeGuidance string `json:"resume_guidance"`
	}
	if err := json.Unmarshal(result.Decision.Assessment, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Action != schema.PhaseOnInsufficientAcceptWithWarning {
		t.Fatalf("payload.Action = %q, want %q", payload.Action, schema.PhaseOnInsufficientAcceptWithWarning)
	}
	if payload.BlockedCode != schema.PromotionBlockedCodeSourceWorkspaceDirty {
		t.Fatalf("payload.BlockedCode = %q", payload.BlockedCode)
	}
	if !strings.Contains(payload.ResumeGuidance, "clean the source workspace") {
		t.Fatalf("payload.ResumeGuidance = %q", payload.ResumeGuidance)
	}
}

func TestIntegrateBlockedResultHonorsExplicitDiscardPolicy(t *testing.T) {
	result := integrateBlockedResult(&Mission{
		Phases: []Phase{
			{Name: "fix"},
			{Name: schema.PhaseBuiltinIntegrate},
		},
	}, Phase{
		Name:           schema.PhaseBuiltinIntegrate,
		OnInsufficient: schema.PhaseOnInsufficientDiscard,
		Outputs:        []string{"integrate.md"},
	}, 1, schema.PromotionBlockedCodeSourceWorkspaceDirty, "source workspace must be clean before promotion finalization")

	if result == nil || result.Decision == nil {
		t.Fatalf("integrateBlockedResult() = %+v", result)
	}
	if result.Decision.Response != schema.PhaseOnInsufficientDiscard {
		t.Fatalf("Decision.Response = %q, want %q", result.Decision.Response, schema.PhaseOnInsufficientDiscard)
	}
	var payload struct {
		Action         string `json:"action"`
		BlockedCode    string `json:"blocked_code"`
		ResumeGuidance string `json:"resume_guidance"`
	}
	if err := json.Unmarshal(result.Decision.Assessment, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Action != schema.PhaseOnInsufficientDiscard {
		t.Fatalf("payload.Action = %q, want %q", payload.Action, schema.PhaseOnInsufficientDiscard)
	}
	if payload.BlockedCode != schema.PromotionBlockedCodeSourceWorkspaceDirty {
		t.Fatalf("payload.BlockedCode = %q", payload.BlockedCode)
	}
	if !strings.Contains(payload.ResumeGuidance, "clean the source workspace") {
		t.Fatalf("payload.ResumeGuidance = %q", payload.ResumeGuidance)
	}
}
