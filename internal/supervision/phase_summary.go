package supervision

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/mission"
	schema "github.com/mssoftjp/orxtr/internal/schema"
	storepkg "github.com/mssoftjp/orxtr/internal/store"
)

const inlineToolDenialThreshold = 2

var deniedToolMatchers = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{name: "Edit", pattern: regexp.MustCompile(`\bedit\b`)},
	{name: "Write", pattern: regexp.MustCompile(`\bwrite\b`)},
	{name: "Bash", pattern: regexp.MustCompile(`\bbash\b`)},
	{name: "Read", pattern: regexp.MustCompile(`\bread\b`)},
	{name: "Grep", pattern: regexp.MustCompile(`\bgrep\b`)},
	{name: "Glob", pattern: regexp.MustCompile(`\bglob\b`)},
}

var capabilityToolFamilies = map[schema.PermissionCapability][]string{
	schema.PermCapRead:     {"Read", "Grep", "Glob"},
	schema.PermCapFileEdit: {"Edit", "Write"},
	schema.PermCapShell:    {"Bash"},
}

func persistPhaseSummary(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, apply func(*schema.PhaseStatus)) error {
	if store == nil || run == nil || strings.TrimSpace(run.MissionRunID) == "" || run.PhaseIndex < 0 {
		return nil
	}
	return store.WithMissionRunLock(run.WorkspaceID, run.MissionRunID, func() error {
		missionRun, err := store.GetMissionRun(ctx, run.MissionRunID)
		if err != nil {
			return err
		}
		if missionRun == nil || run.PhaseIndex >= len(missionRun.Phases) {
			return nil
		}
		apply(&missionRun.Phases[run.PhaseIndex])
		return mission.PersistMissionRunLocalFirstUnlocked(ctx, store, missionRun, nil, mission.ArtifactDeps{})
	})
}

func persistStallRecoverySummary(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, decision StallAssessmentDecision, applied bool) error {
	return persistPhaseSummary(ctx, store, run, func(phase *schema.PhaseStatus) {
		summary := &schema.StallRecoverySummary{
			Response:       strings.TrimSpace(decision.Action),
			Detail:         strings.TrimSpace(decision.Diagnosis),
			Confidence:     decision.Confidence,
			FallbackReason: strings.TrimSpace(decision.FallbackReason),
		}
		if applied {
			summary.AppliedAction = strings.TrimSpace(decision.Action)
		}
		phase.StallRecovery = summary
	})
}

func persistInlineInterventionSummary(ctx context.Context, store *storepkg.Store, run *schema.RunRecord, summary schema.InlineInterventionSummary) error {
	return persistPhaseSummary(ctx, store, run, func(phase *schema.PhaseStatus) {
		copy := summary
		copy.DeniedTools = append([]string(nil), summary.DeniedTools...)
		phase.InlineIntervention = &copy
	})
}

func appendInlineInterventionDecision(store *storepkg.Store, run *schema.RunRecord, summary schema.InlineInterventionSummary, appendDecision func(*storepkg.Store, *schema.RunRecord, schema.SupervisoryDecision) error, nowFn func() time.Time) error {
	if appendDecision == nil || store == nil || run == nil {
		return nil
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	payload, _ := json.Marshal(summary)
	return appendDecision(store, run, schema.SupervisoryDecision{
		TS:            schema.NowRFC3339(nowFn()),
		RunID:         run.RunID,
		Type:          "inline_intervention",
		Response:      strings.TrimSpace(summary.ActionTaken),
		Justification: strings.TrimSpace(summary.Detail),
		PolicyRef:     "inline_supervision",
		Detail:        strings.TrimSpace(summary.Trigger),
		Assessment:    payload,
	})
}

func detectDeniedTool(event schema.ProviderEvent) (string, bool) {
	if !strings.HasPrefix(event.Type, "provider.") {
		return "", false
	}
	payload, _ := json.Marshal(event.Payload)
	text := strings.ToLower(string(payload))
	if !strings.Contains(text, "denied") && !strings.Contains(text, "not allowed") && !strings.Contains(text, "permission denied") && !strings.Contains(text, "disallowed") {
		return "", false
	}
	for _, matcher := range deniedToolMatchers {
		if matcher.pattern.MatchString(text) {
			return matcher.name, true
		}
	}
	return "", false
}

func requiredCapabilitiesForInlineIntervention(store *storepkg.Store, run *schema.RunRecord, loadMissionSnapshot func(*storepkg.Store, *schema.RunRecord) (*schema.Mission, error)) []schema.PermissionCapability {
	if run == nil {
		return nil
	}
	if loadMissionSnapshot != nil {
		if missionSnapshot, err := loadMissionSnapshot(store, run); err == nil && missionSnapshot != nil && run.PhaseIndex >= 0 && run.PhaseIndex < len(missionSnapshot.Phases) {
			return schema.ResolvePhasePermissionRequirements(missionSnapshot.Phases[run.PhaseIndex])
		}
	}
	return schema.DefaultPermissionCapabilitiesForMode(run.Mode)
}

func deniedToolsBlockRequirements(required []schema.PermissionCapability, deniedTools []string) bool {
	required = schema.NormalizePermissionCapabilities(required)
	if len(required) == 0 || len(deniedTools) == 0 {
		return false
	}
	remaining := append([]schema.PermissionCapability(nil), required...)
	denied := make(map[string]struct{}, len(deniedTools))
	for _, tool := range deniedTools {
		tool = strings.TrimSpace(tool)
		if tool == "" {
			continue
		}
		denied[tool] = struct{}{}
	}
	for _, capability := range required {
		family, ok := capabilityToolFamilies[capability]
		if !ok || !allToolsDenied(denied, family) {
			continue
		}
		remaining = removeCapability(remaining, capability)
	}
	check := (schema.PermissionEvaluation{
		Status:                schema.PermissionEvaluationKnown,
		EffectiveCapabilities: remaining,
	}).Check(required)
	return check.Status == schema.PermissionCheckInsufficient
}

func allToolsDenied(denied map[string]struct{}, tools []string) bool {
	if len(tools) == 0 {
		return false
	}
	for _, tool := range tools {
		if _, ok := denied[tool]; !ok {
			return false
		}
	}
	return true
}

func removeCapability(values []schema.PermissionCapability, target schema.PermissionCapability) []schema.PermissionCapability {
	out := values[:0]
	for _, value := range values {
		if value == target {
			continue
		}
		out = append(out, value)
	}
	return out
}
