package orxtr

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

var missionLabelPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)

func validateMissionLabel(label string) error {
	label = strings.TrimSpace(label)
	switch {
	case label == "":
		return Wrap(CodeConfigInvalid, "mission label is required", nil)
	case !missionLabelPattern.MatchString(label):
		return Wrap(CodeConfigInvalid, "mission label must match ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$", nil)
	case strings.HasPrefix(strings.ToLower(label), "mr_"):
		return Wrap(CodeConfigInvalid, "mission label cannot use reserved prefix \"mr_\"", nil)
	default:
		return nil
	}
}

func missionLabelKey(label string) string {
	return strings.ToLower(strings.TrimSpace(label))
}

func sanitizeMissionLabelBase(missionPath string) string {
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(missionPath)))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = strings.TrimSuffix(base, ".mission")
	base = strings.ToLower(base)
	var b strings.Builder
	lastDash := false
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
			lastDash = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	value := strings.Trim(b.String(), "-")
	if value == "" {
		return "mission"
	}
	return value
}

func nextAutoMissionLabel(runs []*MissionRun, missionPath string) string {
	base := sanitizeMissionLabelBase(missionPath)
	prefix := base + "#"
	next := 1
	for _, run := range runs {
		if run == nil {
			continue
		}
		label := strings.TrimSpace(run.Label)
		if !strings.HasPrefix(strings.ToLower(label), prefix) {
			continue
		}
		seq, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(label), prefix))
		if err != nil || seq < 1 {
			continue
		}
		if seq >= next {
			next = seq + 1
		}
	}
	return fmt.Sprintf("%s#%d", base, next)
}

func missionLabelDisplay(run *MissionRun) string {
	if run == nil {
		return ""
	}
	if label := strings.TrimSpace(run.Label); label != "" {
		return label
	}
	return strings.TrimSpace(run.MissionRunID)
}

func missionLookupRuns(ctx context.Context, store *Store) (WorkspaceInfo, []*MissionRun, error) {
	workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
	if err != nil {
		return WorkspaceInfo{}, nil, err
	}
	runs, err := listMissionRunsForLookup(ctx, store, workspace, 0)
	if err != nil {
		return WorkspaceInfo{}, nil, err
	}
	return workspace, runs, nil
}

func resolveMissionRunRef(ctx context.Context, store *Store, ref string) (*MissionRun, error) {
	ref = strings.TrimSpace(ref)
	if ref != "" {
		if run, err := store.GetMissionRun(ctx, ref); err == nil && run != nil {
			return run, nil
		} else if err != nil && ErrorCode(err) != CodeRunNotFound {
			return nil, err
		}
	}
	_, runs, err := missionLookupRuns(ctx, store)
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return nil, Wrap(CodeRunNotFound, "no mission runs found", nil)
	}
	if ref == "" {
		return runs[0], nil
	}

	refKey := missionLabelKey(ref)
	labelExact := missionRunsMatching(runs, func(run *MissionRun) bool {
		return missionLabelKey(run.Label) == refKey && refKey != ""
	})
	if len(labelExact) == 1 {
		return labelExact[0], nil
	}
	if len(labelExact) > 1 {
		return nil, ambiguousMissionRefError(ref, labelExact)
	}

	idExact := missionRunsMatching(runs, func(run *MissionRun) bool {
		return strings.TrimSpace(run.MissionRunID) == ref
	})
	if len(idExact) == 1 {
		return idExact[0], nil
	}
	if len(idExact) > 1 {
		return nil, ambiguousMissionRefError(ref, idExact)
	}

	labelPrefix := missionRunsMatching(runs, func(run *MissionRun) bool {
		label := missionLabelKey(run.Label)
		return label != "" && strings.HasPrefix(label, refKey)
	})
	if len(labelPrefix) == 1 {
		return labelPrefix[0], nil
	}
	if len(labelPrefix) > 1 {
		return nil, ambiguousMissionRefError(ref, labelPrefix)
	}

	idPrefix := missionRunsMatching(runs, func(run *MissionRun) bool {
		return strings.HasPrefix(strings.TrimSpace(run.MissionRunID), ref)
	})
	if len(idPrefix) == 1 {
		return idPrefix[0], nil
	}
	if len(idPrefix) > 1 {
		return nil, ambiguousMissionRefError(ref, idPrefix)
	}

	return nil, Wrap(CodeRunNotFound, fmt.Sprintf("mission run %q not found", ref), nil)
}

func missionRunsMatching(runs []*MissionRun, match func(*MissionRun) bool) []*MissionRun {
	matches := make([]*MissionRun, 0, len(runs))
	for _, run := range runs {
		if run == nil || !match(run) {
			continue
		}
		matches = append(matches, run)
	}
	return matches
}

func ambiguousMissionRefError(ref string, runs []*MissionRun) error {
	items := make([]string, 0, len(runs))
	for _, run := range runs {
		if run == nil {
			continue
		}
		item := missionLabelDisplay(run)
		if item != strings.TrimSpace(run.MissionRunID) {
			item += " (" + strings.TrimSpace(run.MissionRunID) + ")"
		}
		items = append(items, item)
	}
	sort.Strings(items)
	return Wrap(CodeConfigInvalid, fmt.Sprintf("mission reference %q is ambiguous: %s. Retry with an exact label or run ID, for example `orxtr mission status %s`", ref, strings.Join(items, ", "), firstMissionRefExample(runs)), nil)
}

func firstMissionRefExample(runs []*MissionRun) string {
	for _, run := range runs {
		if run == nil {
			continue
		}
		if label := strings.TrimSpace(run.Label); label != "" {
			return label
		}
		if id := strings.TrimSpace(run.MissionRunID); id != "" {
			return id
		}
	}
	return "mr_..."
}

func missionRunLabelConflicts(runs []*MissionRun, label string, exceptMissionRunID string) bool {
	labelKey := missionLabelKey(label)
	if labelKey == "" {
		return false
	}
	for _, run := range runs {
		if run == nil || strings.TrimSpace(run.MissionRunID) == strings.TrimSpace(exceptMissionRunID) {
			continue
		}
		if missionLabelKey(run.Label) == labelKey {
			return true
		}
	}
	return false
}

func activeMissionRunsForPath(runs []*MissionRun, missionPath string, exceptMissionRunID string) []*MissionRun {
	missionPath = strings.TrimSpace(missionPath)
	matches := make([]*MissionRun, 0, len(runs))
	for _, run := range runs {
		if run == nil || strings.TrimSpace(run.MissionRunID) == strings.TrimSpace(exceptMissionRunID) {
			continue
		}
		if strings.TrimSpace(run.MissionPath) != missionPath {
			continue
		}
		if !missionRunIsActiveForCoTargetWarning(run) {
			continue
		}
		matches = append(matches, run)
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return missionRunUpdatedAtForSort(matches[i]).After(missionRunUpdatedAtForSort(matches[j]))
	})
	return matches
}

func missionRunUpdatedAtForSort(missionRun *MissionRun) time.Time {
	if missionRun == nil {
		return time.Time{}
	}
	if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(missionRun.UpdatedAt)); err == nil {
		return parsed
	}
	if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(missionRun.CreatedAt)); err == nil {
		return parsed
	}
	return time.Time{}
}
