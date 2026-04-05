package orxtr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mssoftjp/orxtr/internal/evaluator"
	"github.com/mssoftjp/orxtr/internal/execution"
	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const promotionRecoveryAttemptLimit = 3
const promotionConflictAutoResolveMinConfidence = 0.9

type promotionEvaluator interface {
	GateFailureTriage(context.Context, evaluator.GateTriageInput) (*evaluator.GateTriageCallResult, error)
	ConflictTriage(context.Context, evaluator.ConflictTriageInput) (*evaluator.ConflictTriageCallResult, error)
}

var newPromotionEvaluator = func(cfg Config) (promotionEvaluator, error) {
	return evaluator.New(cfg)
}

func appendMissionPromotionAttempt(store *Store, missionRun *MissionRun, attempt *PromotionAttempt) error {
	if store == nil || missionRun == nil || attempt == nil {
		return nil
	}
	return missionpkg.AppendPromotionAttempt(
		rundir.PromotionJSONLPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)),
		*attempt,
	)
}

func missionGitConflictPaths(ctx context.Context, workspaceRoot string) ([]string, error) {
	output, err := missionGitOutput(ctx, workspaceRoot, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(output) == "" {
		return nil, nil
	}
	lines := strings.Split(output, "\n")
	paths := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}

func promotionConflictRequiresBlock(triage *evaluator.ConflictTriageResult, files []evaluator.ConflictTriageFile) bool {
	if triage == nil || strings.TrimSpace(triage.Classification) != "mechanical" || len(files) == 0 {
		return true
	}
	contextByPath := make(map[string]string, len(files))
	for _, file := range files {
		contextByPath[file.Path] = strings.TrimSpace(file.Excerpt)
	}
	seen := make(map[string]evaluator.ConflictTriageAssessment, len(triage.Files))
	for _, file := range triage.Files {
		seen[file.Path] = file
	}
	for _, input := range files {
		file, ok := seen[input.Path]
		if !ok || file.Classification != "mechanical" {
			return true
		}
		if strings.TrimSpace(contextByPath[input.Path]) == "" || file.Confidence < promotionConflictAutoResolveMinConfidence {
			return true
		}
		switch file.Resolution {
		case "take_target", "take_candidate":
		default:
			return true
		}
	}
	return false
}

func applyPromotionConflictResolution(ctx context.Context, workspaceRoot string, triage *evaluator.ConflictTriageResult) error {
	if triage == nil || strings.TrimSpace(triage.Classification) != "mechanical" || len(triage.Files) == 0 {
		return fmt.Errorf("conflict triage is missing")
	}
	for _, file := range triage.Files {
		var side string
		switch file.Resolution {
		case "take_target":
			side = "--ours"
		case "take_candidate":
			side = "--theirs"
		default:
			return fmt.Errorf("unsupported conflict resolution %q for %s", file.Resolution, file.Path)
		}
		if err := missionGitRun(ctx, workspaceRoot, "checkout", side, "--", file.Path); err != nil {
			return err
		}
		if err := missionGitRun(ctx, workspaceRoot, "add", "--", file.Path); err != nil {
			return err
		}
	}
	return nil
}

func buildPromotionConflictBlockedReason(operation string, triage *evaluator.ConflictTriageResult) string {
	label := "promotion conflict"
	if strings.TrimSpace(operation) == "rebase" {
		label = "rebase conflict"
	}
	if triage == nil {
		return label
	}
	if summary := strings.TrimSpace(triage.Summary); summary != "" {
		return fmt.Sprintf("%s: %s", label, summarizeInline(summary, 160))
	}
	return fmt.Sprintf("%s classified as %s", label, strings.TrimSpace(triage.Classification))
}

func resolvePromotionConflictWithEvaluator(ctx context.Context, cfg Config, snapshot *Mission, missionRun *MissionRun, workspaceRoot, operation, output string, paths []string, attempt *PromotionAttempt) (bool, string, error) {
	files, err := conflictTriageFiles(ctx, workspaceRoot, paths)
	if err != nil {
		return false, "", err
	}
	assessor, err := newPromotionEvaluator(cfg)
	if err != nil {
		attempt.EvaluatorFallback = fmt.Sprintf("build_evaluator: %v", err)
		return false, fmt.Sprintf("%s; evaluator fallback: %s", buildPromotionRawConflictReason(operation, missionRun, output), attempt.EvaluatorFallback), nil
	}
	call, err := assessor.ConflictTriage(ctx, evaluator.ConflictTriageInput{
		MissionGoal:     snapshot.Goal,
		TargetBranch:    missionRun.TargetBranch,
		CandidateBranch: missionRun.CandidateBranch,
		Operation:       operation,
		Output:          output,
		Files:           files,
	})
	if err != nil {
		attempt.EvaluatorFallback = err.Error()
		return false, fmt.Sprintf("%s; evaluator fallback: %s", buildPromotionRawConflictReason(operation, missionRun, output), attempt.EvaluatorFallback), nil
	}
	attempt.EvaluatorUsed = true
	attempt.ConflictPaths = append([]string(nil), paths...)
	attempt.ConflictSummary = strings.TrimSpace(call.Triage.Summary)
	if promotionConflictRequiresBlock(call.Triage, files) {
		return false, buildPromotionConflictBlockedReason(operation, call.Triage), nil
	}
	if err := applyPromotionConflictResolution(ctx, workspaceRoot, call.Triage); err != nil {
		return false, "", err
	}
	attempt.RecoveryAction = "auto_resolve_conflict"
	return true, "", nil
}

func conflictTriageFiles(ctx context.Context, workspaceRoot string, paths []string) ([]evaluator.ConflictTriageFile, error) {
	files := make([]evaluator.ConflictTriageFile, 0, len(paths))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		files = append(files, evaluator.ConflictTriageFile{
			Path:    path,
			Excerpt: promotionConflictExcerpt(ctx, workspaceRoot, path),
		})
	}
	return files, nil
}

func promotionConflictExcerpt(ctx context.Context, workspaceRoot, path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if data, err := os.ReadFile(filepath.Join(workspaceRoot, filepath.FromSlash(path))); err == nil {
		if excerpt := extractConflictMarkerExcerpt(string(data)); excerpt != "" {
			return excerpt
		}
	}
	output, exitCode, err := missionGitOutputWithExitCode(ctx, workspaceRoot, "diff", "--", path)
	if err == nil && exitCode == 0 && strings.TrimSpace(output) != "" {
		return truncateConflictExcerpt(output, 2048)
	}
	return ""
}

func extractConflictMarkerExcerpt(content string) string {
	if !strings.Contains(content, "<<<<<<<") {
		return ""
	}
	lines := strings.Split(content, "\n")
	start, end := -1, -1
	for i, line := range lines {
		if start == -1 && strings.HasPrefix(line, "<<<<<<<") {
			start = i
			continue
		}
		if start != -1 && strings.HasPrefix(line, ">>>>>>>") {
			end = i
			break
		}
	}
	if start == -1 {
		return ""
	}
	if end == -1 {
		end = start
	}
	from := start - 8
	if from < 0 {
		from = 0
	}
	to := end + 9
	if to > len(lines) {
		to = len(lines)
	}
	return truncateConflictExcerpt(strings.Join(lines[from:to], "\n"), 2048)
}

func truncateConflictExcerpt(raw string, limit int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || limit <= 0 {
		return ""
	}
	if len(raw) <= limit {
		return raw
	}
	if limit <= 3 {
		return raw[:limit]
	}
	return raw[:limit-3] + "..."
}

func buildPromotionRawConflictReason(operation string, missionRun *MissionRun, output string) string {
	if strings.TrimSpace(operation) == "rebase" {
		reason := summarizeInline(strings.TrimSpace(output), 160)
		if reason == "" {
			reason = "rebase recovery failed"
		}
		return "rebase conflict: " + reason
	}
	return promotionMergeBlockedReason(missionRun.PromotionStrategy, missionRun.TargetBranch, output)
}

func rebaseCandidateOntoTargetHead(ctx context.Context, cfg Config, snapshot *Mission, missionRun *MissionRun, workspaceRoot, targetHead string, attempt *PromotionAttempt) (string, error) {
	output, exitCode, err := missionGitOutputWithExitCode(ctx, workspaceRoot, "rebase", targetHead)
	if err != nil {
		return "", err
	}
	if exitCode == 0 {
		return "", nil
	}
	for {
		paths, err := missionGitConflictPaths(ctx, workspaceRoot)
		if err != nil {
			_ = missionGitRun(ctx, workspaceRoot, "rebase", "--abort")
			return "", err
		}
		if len(paths) == 0 {
			_ = missionGitRun(ctx, workspaceRoot, "rebase", "--abort")
			return buildPromotionRawConflictReason("rebase", missionRun, output), nil
		}
		resolved, reason, err := resolvePromotionConflictWithEvaluator(ctx, cfg, snapshot, missionRun, workspaceRoot, "rebase", output, paths, attempt)
		if err != nil {
			_ = missionGitRun(ctx, workspaceRoot, "rebase", "--abort")
			return "", err
		}
		if !resolved {
			_ = missionGitRun(ctx, workspaceRoot, "rebase", "--abort")
			return reason, nil
		}
		output, exitCode, err = missionGitOutputWithExitCode(ctx, workspaceRoot, "-c", "core.editor=true", "rebase", "--continue")
		if err != nil {
			_ = missionGitRun(ctx, workspaceRoot, "rebase", "--abort")
			return "", err
		}
		if exitCode == 0 {
			return "", nil
		}
	}
}

func staticPromotionGateFailureAction(results []missionpkg.GateResult) string {
	hasRetry := false
	for _, result := range results {
		if result.Passed || result.Skipped || result.FailureAction == schema.GateFailureIgnore {
			continue
		}
		if result.FailureAction == schema.GateFailureEscalate {
			return schema.GateFailureEscalate
		}
		hasRetry = true
	}
	if hasRetry {
		return schema.GateFailureRetry
	}
	return schema.GateFailureIgnore
}

func triagedPromotionGateFailureAction(assessments []evaluator.GateTriageAssessment) string {
	if len(assessments) == 0 {
		return schema.GateFailureRetry
	}
	allFlaky := true
	for _, assessment := range assessments {
		if assessment.FailureType == "fundamental" {
			return schema.GateFailureEscalate
		}
		if assessment.FailureType != "flaky" {
			allFlaky = false
		}
	}
	if allFlaky {
		return schema.GateFailureIgnore
	}
	return schema.GateFailureRetry
}

func promotionVerificationBlockedReasonWithTriage(results []missionpkg.GateResult, assessments []evaluator.GateTriageAssessment, fallback string) string {
	base := promotionVerificationBlockedReason(results)
	if strings.TrimSpace(fallback) != "" {
		return fmt.Sprintf("%s; evaluator fallback: %s", base, fallback)
	}
	for _, assessment := range assessments {
		if assessment.FailureType == "fundamental" {
			reason := strings.TrimSpace(assessment.Diagnosis)
			if reason == "" {
				reason = "fundamental verification failure"
			}
			return fmt.Sprintf("%s; %s", base, summarizeInline(reason, 160))
		}
	}
	return base
}

func evaluatePromotionVerificationFailure(ctx context.Context, cfg Config, snapshot *Mission, missionRun *MissionRun, results []missionpkg.GateResult, attempt *PromotionAttempt) string {
	staticAction := staticPromotionGateFailureAction(results)
	if staticAction == schema.GateFailureEscalate {
		return promotionVerificationBlockedReason(results)
	}
	assessor, err := newPromotionEvaluator(cfg)
	if err != nil {
		attempt.EvaluatorFallback = fmt.Sprintf("build_evaluator: %v", err)
		return promotionVerificationBlockedReasonWithTriage(results, nil, attempt.EvaluatorFallback)
	}
	call, err := assessor.GateFailureTriage(ctx, evaluator.GateTriageInput{
		MissionGoal: snapshot.Goal,
		SummaryMD:   "Promotion integrated verification remained failing after deterministic retries.",
		Gates:       promotionGateTriageEntries(results),
	})
	if err != nil {
		attempt.EvaluatorFallback = err.Error()
		return promotionVerificationBlockedReasonWithTriage(results, nil, attempt.EvaluatorFallback)
	}
	attempt.EvaluatorUsed = true
	action := execution.MergeGateFailureActions(staticAction, triagedPromotionGateFailureAction(call.Triage.Gates))
	if action == schema.GateFailureIgnore {
		return ""
	}
	return promotionVerificationBlockedReasonWithTriage(results, call.Triage.Gates, "")
}

func promotionGateTriageEntries(results []missionpkg.GateResult) []evaluator.GateTriageEntry {
	failures := promotionFailedGateResults(results)
	entries := make([]evaluator.GateTriageEntry, 0, len(failures))
	for _, result := range failures {
		entries = append(entries, evaluator.GateTriageEntry{
			Name:          result.Name,
			Command:       result.Command,
			Passed:        result.Passed,
			ExitCode:      result.ExitCode,
			Output:        result.Output,
			FailureAction: result.FailureAction,
		})
	}
	return entries
}

func promotionFailedGateResults(results []missionpkg.GateResult) []missionpkg.GateResult {
	filtered := make([]missionpkg.GateResult, 0, len(results))
	for _, result := range results {
		if result.Passed || result.Skipped || result.FailureAction == schema.GateFailureIgnore {
			continue
		}
		filtered = append(filtered, result)
	}
	return filtered
}
