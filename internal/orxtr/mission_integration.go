package orxtr

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	phasepkg "github.com/mssoftjp/orxtr/internal/phase"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const integrateVerificationFailureAutoRerouteLimit = 2

func executeIntegratePhase(ctx context.Context, store *Store, input phasepkg.ExecuteInput, missionRun *MissionRun, phaseDef Phase, phaseIndex int, run *RunRecord) (*phasepkg.IntegratePhaseResult, error) {
	if store == nil || missionRun == nil {
		return nil, Wrap(CodeRunNotFound, "integrate phase requires a mission run", nil)
	}
	if input.Mission == nil {
		return nil, Wrap(CodeConfigInvalid, "integrate phase requires a mission snapshot", nil)
	}
	switch missionRun.IsolationMode {
	case schema.IsolationWorktree:
		return executeWorktreeIntegratePhase(ctx, store, input, missionRun, phaseDef, phaseIndex)
	default:
		return executeInPlaceIntegratePhase(ctx, store, input, missionRun, phaseDef, phaseIndex, run)
	}
}

func executeWorktreeIntegratePhase(ctx context.Context, store *Store, input phasepkg.ExecuteInput, missionRun *MissionRun, phaseDef Phase, phaseIndex int) (*phasepkg.IntegratePhaseResult, error) {
	result, err := promoteMissionRunWithMode(ctx, store, missionRun, input.Mission, true)
	if err != nil {
		return nil, err
	}
	if result != nil && result.MissionRun != nil && result.MissionRun.PromotionStatus == schema.PromotionPromoted {
		missionRun.PromotionBlockedCode = ""
		missionRun.PromotionBlockedReason = ""
		summary := buildIntegrateSuccessSummary(result.MissionRun, result.Attempt)
		return &phasepkg.IntegratePhaseResult{
			Result: &schema.ProviderResult{
				TaskState:        schema.TaskDone,
				SummaryMD:        summary,
				NextAction:       "none",
				Warnings:         []string{},
				Artifacts:        integrateArtifactsForPhase(phaseDef, summary),
				ArtifactVerdicts: integrateArtifactVerdictsForPhase(phaseDef, schema.ArtifactVerdictSufficient, "integration completed successfully"),
			},
		}, nil
	}
	reason := "integration blocked"
	blockedCode := ""
	if result != nil && result.MissionRun != nil && strings.TrimSpace(result.MissionRun.PromotionBlockedReason) != "" {
		reason = strings.TrimSpace(result.MissionRun.PromotionBlockedReason)
		blockedCode = strings.TrimSpace(result.MissionRun.PromotionBlockedCode)
	}
	return integrateBlockedResult(input.Mission, phaseDef, phaseIndex, blockedCode, reason), nil
}

func executeInPlaceIntegratePhase(ctx context.Context, store *Store, input phasepkg.ExecuteInput, missionRun *MissionRun, phaseDef Phase, phaseIndex int, run *RunRecord) (*phasepkg.IntegratePhaseResult, error) {
	results, err := missionpkg.RunGates(ctx, input.Mission, input.Workspace.WorkspaceRoot, missionpkg.GateDeps{
		Artifacts:            missionpkg.MissionRunGateArtifacts(input.Workspace.WorkspaceRoot, missionRun.MissionRunID, missionRun.Phases, input.Mission),
		EvaluatePrecondition: gatePreconditionEvaluator(input.Config),
	})
	if err != nil {
		summary := fmt.Sprintf("In-place integrate verification failed to execute: %v", err)
		return &phasepkg.IntegratePhaseResult{
			Result: &schema.ProviderResult{
				TaskState:        schema.TaskRetryable,
				SummaryMD:        summary,
				NextAction:       "retry",
				Warnings:         []string{},
				ArtifactVerdicts: integrateArtifactVerdictsForPhase(phaseDef, schema.ArtifactVerdictBlocked, summary),
			},
		}, nil
	}
	if !promotionHasBlockingGateFailure(results) {
		missionRun.PromotionBlockedCode = ""
		missionRun.PromotionBlockedReason = ""
		summary := buildInPlaceIntegrateSuccessSummary(results)
		return &phasepkg.IntegratePhaseResult{
			Result: &schema.ProviderResult{
				TaskState:        schema.TaskDone,
				SummaryMD:        summary,
				NextAction:       "none",
				Warnings:         []string{},
				Artifacts:        integrateArtifactsForPhase(phaseDef, summary),
				ArtifactVerdicts: integrateArtifactVerdictsForPhase(phaseDef, schema.ArtifactVerdictSufficient, "integration completed successfully"),
			},
		}, nil
	}
	reason := promotionVerificationBlockedReason(results)
	if strings.TrimSpace(reason) == "" {
		reason = "integrated verification failed"
	}
	missionRun.PromotionBlockedCode = schema.PromotionBlockedCodeVerificationFailure
	missionRun.PromotionBlockedReason = reason
	_ = run
	return integrateBlockedResult(input.Mission, phaseDef, phaseIndex, schema.PromotionBlockedCodeVerificationFailure, reason), nil
}

func integrateBlockedResult(m *Mission, phaseDef Phase, phaseIndex int, blockedCode, reason string) *phasepkg.IntegratePhaseResult {
	_ = phaseIndex
	summary := buildIntegrateBlockedSummary(reason)
	action, targetName, targetIndex, autoRerouteLimit, resumeGuidance := integrateRoutingPolicy(m, phaseDef, blockedCode, reason)
	result := &phasepkg.IntegratePhaseResult{
		Result: &schema.ProviderResult{
			TaskState:        schema.TaskDone,
			SummaryMD:        summary,
			NextAction:       "none",
			Warnings:         []string{},
			Artifacts:        integrateArtifactsForPhase(phaseDef, summary),
			ArtifactVerdicts: integrateArtifactVerdictsForPhase(phaseDef, schema.ArtifactVerdictBlocked, reason),
		},
	}
	if action == schema.PhaseOnInsufficientRework {
		summary = buildIntegrateReworkSummary(reason, targetName)
		result.Result = &schema.ProviderResult{
			TaskState:        schema.TaskDone,
			SummaryMD:        summary,
			NextAction:       "none",
			Warnings:         []string{},
			Artifacts:        integrateArtifactsForPhase(phaseDef, summary),
			ArtifactVerdicts: integrateArtifactVerdictsForPhase(phaseDef, schema.ArtifactVerdictBlocked, reason),
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"action":                    action,
		"source":                    schema.PhaseRoutingSourceProviderVerdict,
		"justification":             integrateRoutingJustification(action, targetName, blockedCode, reason),
		"detail":                    integrateRoutingDetail(phaseDef.Name, action, targetName, blockedCode),
		"recommendation":            reason,
		"target_phase":              targetName,
		"target_phase_index":        targetIndex,
		"feedback":                  integrateReworkPrompt(reason, targetName),
		"rework_prompt":             integrateReworkPrompt(reason, targetName),
		"provider_verdict_artifact": firstPhaseOutput(phaseDef),
		"provider_verdict_status":   schema.ArtifactVerdictBlocked,
		"blocked_code":              strings.TrimSpace(blockedCode),
		"blocked_reason":            strings.TrimSpace(reason),
		"auto_reroute_limit":        autoRerouteLimit,
		"resume_guidance":           resumeGuidance,
	})
	result.Decision = &schema.SupervisoryDecision{
		Type:          "phase_completion_routing",
		Response:      integrateRoutingResponse(action),
		Justification: integrateRoutingJustification(action, targetName, blockedCode, reason),
		PolicyRef:     "phase.on_insufficient",
		Detail:        integrateRoutingDetail(phaseDef.Name, action, targetName, blockedCode),
		Confidence:    1.0,
		Assessment:    payload,
	}
	return result
}

func integrateRoutingPolicy(m *Mission, phaseDef Phase, blockedCode, reason string) (string, string, int, int, string) {
	action := strings.TrimSpace(phaseDef.OnInsufficient)
	resumeGuidance := integrateResumeGuidance(blockedCode, reason)
	if strings.TrimSpace(blockedCode) == schema.PromotionBlockedCodeVerificationFailure && action == schema.PhaseOnInsufficientRework {
		target := strings.TrimSpace(phaseDef.ReworkTarget)
		if target != "" && m != nil {
			for i, phase := range m.Phases {
				if strings.TrimSpace(phase.Name) == target {
					return schema.PhaseOnInsufficientRework, target, i, integrateVerificationFailureAutoRerouteLimit, resumeGuidance
				}
			}
		}
	}
	switch action {
	case schema.PhaseOnInsufficientAccept, schema.PhaseOnInsufficientDiscard, schema.PhaseOnInsufficientStop:
		return action, "", -1, 0, resumeGuidance
	}
	return schema.PhaseRoutingActionPause, "", -1, 0, resumeGuidance
}

func integrateArtifactsForPhase(phaseDef Phase, summary string) map[string]string {
	outputs := make(map[string]string)
	for _, name := range phaseDef.Outputs {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		outputs[name] = summary
	}
	if len(outputs) == 0 {
		return nil
	}
	return outputs
}

func integrateArtifactVerdictsForPhase(phaseDef Phase, status, summary string) map[string]schema.ArtifactVerdict {
	verdicts := make(map[string]schema.ArtifactVerdict)
	for _, name := range phaseDef.Outputs {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		verdicts[name] = schema.ArtifactVerdict{
			Status:  status,
			Summary: strings.TrimSpace(summary),
		}
	}
	if len(verdicts) == 0 {
		return nil
	}
	return verdicts
}

func integrateReworkPrompt(reason, target string) string {
	var b strings.Builder
	b.WriteString("## Integrate Rework Guidance\n\n")
	b.WriteString("The orxtr-managed integrate phase could not finalize integration.\n")
	if strings.TrimSpace(reason) != "" {
		b.WriteString("\n### Blocking Reason\n")
		b.WriteString(reason)
		b.WriteByte('\n')
	}
	if strings.TrimSpace(target) != "" {
		b.WriteString("\nReturn to phase `")
		b.WriteString(target)
		b.WriteString("` and address the integration blocker before attempting integrate again.\n")
	}
	b.WriteString("\nPrioritize the smallest code or verification change that resolves the blocker without redoing already-sufficient work.\n")
	return b.String()
}

func integrateRoutingResponse(action string) string {
	if action == schema.PhaseOnInsufficientRework {
		return "auto_rework"
	}
	if action == schema.PhaseRoutingActionPause {
		return schema.PhaseRoutingActionPause
	}
	return action
}

func integrateRoutingJustification(action, target, blockedCode, reason string) string {
	switch action {
	case schema.PhaseOnInsufficientRework:
		if strings.TrimSpace(target) == "" {
			return orxPickNonEmpty(reason, "integrate phase reported an insufficient result")
		}
		return fmt.Sprintf("integrate phase could not finalize integration and returned work to phase %q", target)
	case schema.PhaseRoutingActionPause:
		if blockedCode != "" {
			return fmt.Sprintf("integrate phase paused because blocked promotion code %q requires operator intervention", strings.TrimSpace(blockedCode))
		}
		return orxPickNonEmpty(reason, "integrate phase paused because the blocker requires operator intervention")
	default:
		return orxPickNonEmpty(reason, "integrate phase reported an insufficient result")
	}
}

func integrateRoutingDetail(phaseName, action, target, blockedCode string) string {
	switch action {
	case schema.PhaseOnInsufficientRework:
		return fmt.Sprintf("auto-routed phase %q back to phase %q after integration failure", phaseName, target)
	case schema.PhaseRoutingActionPause:
		if blockedCode != "" {
			return fmt.Sprintf("paused phase %q because blocked promotion code %q requires operator recovery", phaseName, strings.TrimSpace(blockedCode))
		}
		return fmt.Sprintf("paused phase %q because the integration blocker requires operator recovery", phaseName)
	default:
		return fmt.Sprintf("phase %q reported an integration blocker", phaseName)
	}
}

func integrateResumeGuidance(blockedCode, reason string) string {
	switch strings.TrimSpace(blockedCode) {
	case schema.PromotionBlockedCodeSourceWorkspaceDirty:
		return "clean the source workspace before retrying integration"
	case schema.PromotionBlockedCodeSourceWorkspaceBranchMismatch:
		return "switch the source workspace back to the target branch before retrying integration"
	case schema.PromotionBlockedCodeTargetHeadDrift:
		return "refresh the candidate against the latest target branch before retrying integration"
	case schema.PromotionBlockedCodeRebaseConflict, schema.PromotionBlockedCodeMergeConflict:
		if strings.Contains(strings.TrimSpace(reason), "conflict_triage_disabled") {
			return "conflict triage is unavailable; resolve the promotion conflict manually before retrying integration"
		}
		return "resolve the promotion conflict or refresh the candidate before retrying integration"
	case schema.PromotionBlockedCodeVerificationFailure:
		return "fix the integrated verification failure before retrying integration"
	default:
		return "resolve the integration blocker before retrying integration"
	}
}

func firstPhaseOutput(phaseDef Phase) string {
	for _, name := range phaseDef.Outputs {
		name = strings.TrimSpace(name)
		if name != "" {
			return name
		}
	}
	return ""
}

func orxPickNonEmpty(primary, fallback string) string {
	primary = strings.TrimSpace(primary)
	if primary != "" {
		return primary
	}
	return strings.TrimSpace(fallback)
}

func buildIntegrateSuccessSummary(missionRun *MissionRun, attempt *PromotionAttempt) string {
	var b strings.Builder
	b.WriteString("# Integrate Result\n\n")
	b.WriteString("Overall verdict: sufficient\n\n")
	b.WriteString("The candidate branch was integrated successfully.\n")
	if missionRun != nil {
		if branch := strings.TrimSpace(missionRun.TargetBranch); branch != "" {
			b.WriteString("\n- Target branch: `")
			b.WriteString(branch)
			b.WriteString("`\n")
		}
		if strategy := strings.TrimSpace(missionRun.PromotionStrategy); strategy != "" {
			b.WriteString("- Strategy: `")
			b.WriteString(strategy)
			b.WriteString("`\n")
		}
	}
	if attempt != nil {
		if commit := strings.TrimSpace(attempt.FinalCommit); commit != "" {
			b.WriteString("- Final commit: `")
			b.WriteString(commit)
			b.WriteString("`\n")
		}
		if len(attempt.VerificationNotes) > 0 {
			b.WriteString("\n## Integrated Verification\n")
			for _, note := range attempt.VerificationNotes {
				note = strings.TrimSpace(note)
				if note == "" {
					continue
				}
				b.WriteString("- ")
				b.WriteString(note)
				b.WriteByte('\n')
			}
		}
	}
	return strings.TrimSpace(b.String()) + "\n"
}

func buildInPlaceIntegrateSuccessSummary(results []missionpkg.GateResult) string {
	var b strings.Builder
	b.WriteString("# Integrate Result\n\n")
	b.WriteString("Overall verdict: sufficient\n\n")
	b.WriteString("In-place integrate completed without promotion because no isolated candidate branch is in use.\n")
	if len(results) > 0 {
		b.WriteString("\n## Integrated Verification\n")
		for _, note := range promotionVerificationNotes(results) {
			note = strings.TrimSpace(note)
			if note == "" {
				continue
			}
			b.WriteString("- ")
			b.WriteString(note)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String()) + "\n"
}

func buildIntegrateBlockedSummary(reason string) string {
	var b strings.Builder
	b.WriteString("# Integrate Result\n\n")
	b.WriteString("Overall verdict: insufficient\n\n")
	b.WriteString("The orxtr-managed integrate phase could not finalize integration.\n")
	if strings.TrimSpace(reason) != "" {
		b.WriteString("\n## Blocking Reason\n")
		b.WriteString(reason)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String()) + "\n"
}

func buildIntegrateReworkSummary(reason, target string) string {
	summary := buildIntegrateBlockedSummary(reason)
	if strings.TrimSpace(target) == "" {
		return summary
	}
	return strings.TrimRight(summary, "\n") + "\n\nReturn work to `" + target + "` and resolve the integration blocker before retrying.\n"
}
