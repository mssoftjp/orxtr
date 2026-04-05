package mission

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mssoftjp/orxtr/internal/errs"
	fsutil "github.com/mssoftjp/orxtr/internal/fsutil"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type ArtifactManifest struct {
	MissionRunID string                           `json:"mission_run_id"`
	Artifacts    map[string]ArtifactManifestEntry `json:"artifacts,omitempty"`
}

type ArtifactManifestEntry struct {
	Name  string `json:"name"`
	RunID string `json:"run_id"`
}

func NewArtifactManifest(missionRunID string) *ArtifactManifest {
	return &ArtifactManifest{
		MissionRunID: strings.TrimSpace(missionRunID),
		Artifacts:    map[string]ArtifactManifestEntry{},
	}
}

func (m *ArtifactManifest) Set(name, runID string) {
	if m == nil {
		return
	}
	name = strings.TrimSpace(name)
	runID = strings.TrimSpace(runID)
	if name == "" || runID == "" {
		return
	}
	if m.Artifacts == nil {
		m.Artifacts = map[string]ArtifactManifestEntry{}
	}
	m.Artifacts[name] = ArtifactManifestEntry{Name: name, RunID: runID}
}

func (m *ArtifactManifest) RunIDFor(name string) string {
	if m == nil {
		return ""
	}
	entry, ok := m.Artifacts[strings.TrimSpace(name)]
	if !ok {
		return ""
	}
	return strings.TrimSpace(entry.RunID)
}

func (m *ArtifactManifest) Names() []string {
	if m == nil || len(m.Artifacts) == 0 {
		return nil
	}
	names := make([]string, 0, len(m.Artifacts))
	for name := range m.Artifacts {
		if strings.TrimSpace(name) == "" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// WriteMissionSnapshot serializes the mission to a JSON file in the run directory.
func WriteMissionSnapshot(path string, m *schema.Mission) error {
	return WriteMissionSnapshotWithDeps(path, m, ArtifactDeps{
		EnsureDir:       fsutil.EnsureDir,
		WriteFileAtomic: fsutil.WriteFileAtomic,
	})
}

// ReadMissionSnapshot loads a mission JSON file from a run directory.
func ReadMissionSnapshot(path string) (*schema.Mission, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read mission snapshot", err)
	}
	var m schema.Mission
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "parse mission snapshot", err)
	}
	return &m, nil
}

func WriteArtifactManifest(path string, manifest *ArtifactManifest) error {
	return WriteArtifactManifestWithDeps(path, manifest, ArtifactDeps{
		EnsureDir:       fsutil.EnsureDir,
		WriteFileAtomic: fsutil.WriteFileAtomic,
	})
}

func ReadArtifactManifest(path string) (*ArtifactManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read artifact manifest", err)
	}
	var manifest ArtifactManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "parse artifact manifest", err)
	}
	if manifest.Artifacts == nil {
		manifest.Artifacts = map[string]ArtifactManifestEntry{}
	}
	return &manifest, nil
}

// AppendDecision writes a supervisory decision record to a JSONL file.
func AppendDecision(path string, d schema.SupervisoryDecision) error {
	data, err := json.Marshal(d)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "marshal decision", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open decision log", err)
	}
	if _, err := fmt.Fprintf(f, "%s\n", data); err != nil {
		_ = f.Close()
		return errs.Wrap(errs.CodeInternal, "write decision record", err)
	}
	if err := f.Close(); err != nil {
		return errs.Wrap(errs.CodeInternal, "close decision log", err)
	}
	return nil
}

// ReadDecisions loads all supervisory decisions from a JSONL file.
func ReadDecisions(path string) ([]schema.SupervisoryDecision, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read decision log", err)
	}
	var decisions []schema.SupervisoryDecision
	for _, line := range splitLines(data) {
		if len(line) == 0 {
			continue
		}
		var d schema.SupervisoryDecision
		if err := json.Unmarshal(line, &d); err != nil {
			continue
		}
		decisions = append(decisions, d)
	}
	return decisions, nil
}

// AppendCheckpoint writes a checkpoint record to a JSONL file.
func AppendCheckpoint(path string, checkpoint schema.CheckpointRecord) error {
	data, err := json.Marshal(checkpoint)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "marshal checkpoint", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open checkpoint log", err)
	}
	if _, err := fmt.Fprintf(f, "%s\n", data); err != nil {
		_ = f.Close()
		return errs.Wrap(errs.CodeInternal, "write checkpoint record", err)
	}
	if err := f.Close(); err != nil {
		return errs.Wrap(errs.CodeInternal, "close checkpoint log", err)
	}
	return nil
}

// ReadCheckpoints loads all checkpoint records from a JSONL file.
func ReadCheckpoints(path string) ([]schema.CheckpointRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read checkpoint log", err)
	}
	var checkpoints []schema.CheckpointRecord
	for _, line := range splitLines(data) {
		if len(line) == 0 {
			continue
		}
		var checkpoint schema.CheckpointRecord
		if err := json.Unmarshal(line, &checkpoint); err != nil {
			continue
		}
		checkpoints = append(checkpoints, checkpoint)
	}
	return checkpoints, nil
}

// WriteCheckpoints rewrites a checkpoint JSONL file from the provided records.
func WriteCheckpoints(path string, checkpoints []schema.CheckpointRecord) error {
	var data bytes.Buffer
	for _, checkpoint := range checkpoints {
		line, err := json.Marshal(checkpoint)
		if err != nil {
			return errs.Wrap(errs.CodeInternal, "marshal checkpoint", err)
		}
		data.Write(line)
		data.WriteByte('\n')
	}
	if err := fsutil.WriteFileAtomic(path, data.Bytes(), 0o600); err != nil {
		return errs.Wrap(errs.CodeInternal, "write checkpoint log", err)
	}
	return nil
}

// LatestCheckpoint returns the most recent checkpoint record from a JSONL file.
func LatestCheckpoint(path string) (*schema.CheckpointRecord, error) {
	checkpoints, err := ReadCheckpoints(path)
	if err != nil {
		return nil, err
	}
	if len(checkpoints) == 0 {
		return nil, nil
	}
	latest := checkpoints[len(checkpoints)-1]
	return &latest, nil
}

// UpdateLatestCheckpointResponse stores the user's response on the latest checkpoint.
func UpdateLatestCheckpointResponse(path string, response string, feedback string) (*schema.CheckpointRecord, error) {
	checkpoints, err := ReadCheckpoints(path)
	if err != nil {
		return nil, err
	}
	if len(checkpoints) == 0 {
		return nil, nil
	}
	checkpoints[len(checkpoints)-1].UserResponse = response
	checkpoints[len(checkpoints)-1].UserFeedback = feedback
	if err := WriteCheckpoints(path, checkpoints); err != nil {
		return nil, err
	}
	latest := checkpoints[len(checkpoints)-1]
	return &latest, nil
}

// AppendDrift writes a drift record to a JSONL file.
func AppendDrift(path string, drift schema.DriftRecord) error {
	data, err := json.Marshal(drift)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "marshal drift", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open drift log", err)
	}
	if _, err := fmt.Fprintf(f, "%s\n", data); err != nil {
		_ = f.Close()
		return errs.Wrap(errs.CodeInternal, "write drift record", err)
	}
	if err := f.Close(); err != nil {
		return errs.Wrap(errs.CodeInternal, "close drift log", err)
	}
	return nil
}

// ReadDriftRecords loads all drift records from a JSONL file.
func ReadDriftRecords(path string) ([]schema.DriftRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read drift log", err)
	}
	var drifts []schema.DriftRecord
	for _, line := range splitLines(data) {
		if len(line) == 0 {
			continue
		}
		var drift schema.DriftRecord
		if err := json.Unmarshal(line, &drift); err != nil {
			continue
		}
		drifts = append(drifts, drift)
	}
	return drifts, nil
}

// WriteDriftRecords rewrites a drift JSONL file from the provided records.
func WriteDriftRecords(path string, drifts []schema.DriftRecord) error {
	var data bytes.Buffer
	for _, drift := range drifts {
		line, err := json.Marshal(drift)
		if err != nil {
			return errs.Wrap(errs.CodeInternal, "marshal drift", err)
		}
		data.Write(line)
		data.WriteByte('\n')
	}
	if err := fsutil.WriteFileAtomic(path, data.Bytes(), 0o600); err != nil {
		return errs.Wrap(errs.CodeInternal, "write drift log", err)
	}
	return nil
}

// LatestDriftRecord returns the most recent drift record from a JSONL file.
func LatestDriftRecord(path string) (*schema.DriftRecord, error) {
	drifts, err := ReadDriftRecords(path)
	if err != nil {
		return nil, err
	}
	if len(drifts) == 0 {
		return nil, nil
	}
	latest := drifts[len(drifts)-1]
	return &latest, nil
}

// AppendPromotionAttempt writes a promotion attempt record to a JSONL file.
func AppendPromotionAttempt(path string, attempt schema.PromotionAttempt) error {
	data, err := json.Marshal(attempt)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "marshal promotion attempt", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open promotion log", err)
	}
	if _, err := fmt.Fprintf(f, "%s\n", data); err != nil {
		_ = f.Close()
		return errs.Wrap(errs.CodeInternal, "write promotion attempt", err)
	}
	if err := f.Close(); err != nil {
		return errs.Wrap(errs.CodeInternal, "close promotion log", err)
	}
	return nil
}

// ReadPromotionAttempts loads all promotion attempt records from a JSONL file.
func ReadPromotionAttempts(path string) ([]schema.PromotionAttempt, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read promotion log", err)
	}
	var attempts []schema.PromotionAttempt
	for _, line := range splitLines(data) {
		if len(line) == 0 {
			continue
		}
		var attempt schema.PromotionAttempt
		if err := json.Unmarshal(line, &attempt); err != nil {
			continue
		}
		attempts = append(attempts, attempt)
	}
	return attempts, nil
}

// LatestPromotionAttempt returns the most recent promotion attempt from a JSONL file.
func LatestPromotionAttempt(path string) (*schema.PromotionAttempt, error) {
	attempts, err := ReadPromotionAttempts(path)
	if err != nil {
		return nil, err
	}
	if len(attempts) == 0 {
		return nil, nil
	}
	latest := attempts[len(attempts)-1]
	return &latest, nil
}

func AppendSavepoint(path string, record schema.SavepointRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "marshal savepoint", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open savepoint log", err)
	}
	if _, err := fmt.Fprintf(f, "%s\n", data); err != nil {
		_ = f.Close()
		return errs.Wrap(errs.CodeInternal, "write savepoint record", err)
	}
	if err := f.Close(); err != nil {
		return errs.Wrap(errs.CodeInternal, "close savepoint log", err)
	}
	return nil
}

func ReadSavepoints(path string) ([]schema.SavepointRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read savepoint log", err)
	}
	var records []schema.SavepointRecord
	for _, line := range splitLines(data) {
		if len(line) == 0 {
			continue
		}
		var record schema.SavepointRecord
		if err := json.Unmarshal(line, &record); err != nil {
			continue
		}
		records = append(records, record)
	}
	return records, nil
}

func LatestSavepoint(path string) (*schema.SavepointRecord, error) {
	records, err := ReadSavepoints(path)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, nil
	}
	latest := records[len(records)-1]
	return &latest, nil
}

func WritePendingSavepoint(path string, pending *schema.PendingSavepointRecord) error {
	if pending == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return errs.Wrap(errs.CodeInternal, "remove pending savepoint", err)
		}
		return nil
	}
	if err := fsutil.WriteJSONAtomic(path, pending, 0o600); err != nil {
		return errs.Wrap(errs.CodeInternal, "write pending savepoint", err)
	}
	return nil
}

func ReadPendingSavepoint(path string) (*schema.PendingSavepointRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read pending savepoint", err)
	}
	var pending schema.PendingSavepointRecord
	if err := json.Unmarshal(data, &pending); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "parse pending savepoint", err)
	}
	return &pending, nil
}

func splitLines(data []byte) [][]byte {
	var lines [][]byte
	start := 0
	for i, b := range data {
		if b == '\n' {
			lines = append(lines, data[start:i])
			start = i + 1
		}
	}
	if start < len(data) {
		lines = append(lines, data[start:])
	}
	return lines
}
