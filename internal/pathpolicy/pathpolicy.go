package pathpolicy

import (
	"io/fs"
	"path/filepath"
	"strings"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type Kind string

const (
	KindUser              Kind = "user"
	KindRuntimeControl    Kind = "runtime_control"
	KindMissionDefinition Kind = "mission_definition"
)

type Policy struct {
	WorkspaceRoot string
	MissionPath   string
}

func (p Policy) Classify(relPath string) Kind {
	relPath = normalize(relPath)
	switch {
	case relPath == "":
		return KindUser
	case isBuildCacheNoise(relPath):
		return KindRuntimeControl
	case isRuntimeControl(relPath):
		return KindRuntimeControl
	case relPath == MissionPathInWorkspace(p.WorkspaceRoot, p.MissionPath):
		return KindMissionDefinition
	default:
		return KindUser
	}
}

func (p Policy) IncludeInRunChanges(relPath string) bool {
	switch p.Classify(relPath) {
	case KindRuntimeControl, KindMissionDefinition:
		return false
	default:
		return true
	}
}

func (p Policy) IncludeInGitContext(relPath string) bool {
	return p.IncludeInRunChanges(relPath)
}

func (p Policy) IncludeInMissionPromotion(relPath string) bool {
	return p.Classify(relPath) == KindUser
}

func (p Policy) IncludeInMissionPromotionInWorkspace(relPath string) bool {
	relPath = normalize(relPath)
	switch relPath {
	case ".orxtr":
		orxRoot := filepath.Join(strings.TrimSpace(p.WorkspaceRoot), ".orxtr")
		foundIncluded := false
		_ = filepath.WalkDir(orxRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, relErr := filepath.Rel(strings.TrimSpace(p.WorkspaceRoot), path)
			if relErr != nil {
				return relErr
			}
			if p.IncludeInMissionPromotion(filepath.ToSlash(rel)) {
				foundIncluded = true
				return fs.SkipAll
			}
			return nil
		})
		return foundIncluded
	default:
		return p.IncludeInMissionPromotion(relPath)
	}
}

func (p Policy) FilterRunChangePaths(paths []string) []string {
	return FilterPaths(paths, p.IncludeInRunChanges)
}

func (p Policy) FilterGitSnapshot(snapshot *schema.GitSnapshot) *schema.GitSnapshot {
	return FilterGitSnapshot(snapshot, p.IncludeInGitContext)
}

func (p Policy) FilterMissionPromotionPaths(paths []string) []string {
	return FilterPaths(paths, p.IncludeInMissionPromotion)
}

func MissionPathInWorkspace(workspaceRoot, missionPath string) string {
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	missionPath = strings.TrimSpace(missionPath)
	if workspaceRoot == "" || missionPath == "" {
		return ""
	}
	relPath, err := filepath.Rel(workspaceRoot, missionPath)
	if err != nil {
		return ""
	}
	relPath = normalize(relPath)
	if relPath == "" || relPath == "." || relPath == ".." || relPath == "/" {
		return ""
	}
	if strings.HasPrefix(relPath, "../") {
		return ""
	}
	return relPath
}

func FilterPaths(paths []string, include func(string) bool) []string {
	if paths == nil {
		return nil
	}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		path = normalize(path)
		if path == "" {
			continue
		}
		if include != nil && !include(path) {
			continue
		}
		out = append(out, path)
	}
	if len(out) == 0 {
		return []string{}
	}
	return out
}

func FilterGitSnapshot(snapshot *schema.GitSnapshot, include func(string) bool) *schema.GitSnapshot {
	if snapshot == nil {
		return nil
	}
	filtered := &schema.GitSnapshot{
		Branch:    snapshot.Branch,
		Head:      snapshot.Head,
		Staged:    FilterPaths(snapshot.Staged, include),
		Modified:  FilterPaths(snapshot.Modified, include),
		Untracked: FilterPaths(snapshot.Untracked, include),
	}
	if len(snapshot.FileHashes) > 0 {
		hashes := make(map[string]string, len(snapshot.FileHashes))
		for path, hash := range snapshot.FileHashes {
			path = normalize(path)
			if path == "" {
				continue
			}
			if include != nil && !include(path) {
				continue
			}
			hashes[path] = hash
		}
		if len(hashes) > 0 {
			filtered.FileHashes = hashes
		}
	}
	filtered.Dirty = len(filtered.Staged)+len(filtered.Modified)+len(filtered.Untracked) > 0
	return filtered
}

func normalize(path string) string {
	path = filepath.ToSlash(strings.TrimSpace(path))
	switch path {
	case "", ".":
		return ""
	default:
		return filepath.Clean(path)
	}
}

func isRuntimeControl(path string) bool {
	switch path {
	case ".orxtr/local.toml":
		return true
	}
	if path == ".orxtr/runtime" || strings.HasPrefix(path, ".orxtr/runtime/") {
		return true
	}
	if path == ".orxtr/provider-results" || strings.HasPrefix(path, ".orxtr/provider-results/") {
		return true
	}
	return path == ".orxtr/artifacts" || strings.HasPrefix(path, ".orxtr/artifacts/")
}

func isBuildCacheNoise(path string) bool {
	switch {
	case path == ".tmp/go-build", strings.HasPrefix(path, ".tmp/go-build/"):
		return true
	case path == ".tmp/go-test", strings.HasPrefix(path, ".tmp/go-test/"):
		return true
	case path == ".orxtr/tmp/go-build-cache", strings.HasPrefix(path, ".orxtr/tmp/go-build-cache/"):
		return true
	default:
		return false
	}
}
