package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/fsutil"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type runTombstone struct {
	RunID       string `json:"run_id"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	DeletedAt   string `json:"deleted_at"`
	Reason      string `json:"reason"`
}

const runTombstoneReasonRetentionGC = "retention_gc"

func (s *Store) runTombstonePath(runID string) string {
	return filepath.Join(s.stateRoot, "state", "tombstones", "runs", strings.TrimSpace(runID)+".json")
}

func (s *Store) writeRunTombstone(runID, workspaceID, reason string) error {
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(reason) == "" {
		return nil
	}
	path := s.runTombstonePath(runID)
	if err := s.deps.EnsureDir(filepath.Dir(path), 0o700); err != nil {
		return errs.Wrap(errs.CodeInternal, "create run tombstone directory", err)
	}
	record := runTombstone{
		RunID:       strings.TrimSpace(runID),
		WorkspaceID: strings.TrimSpace(workspaceID),
		DeletedAt:   schema.NowRFC3339(s.now()),
		Reason:      strings.TrimSpace(reason),
	}
	if err := fsutil.WriteJSONAtomic(path, record, 0o600); err != nil {
		return errs.Wrap(errs.CodeInternal, "write run tombstone", err)
	}
	return nil
}

func (s *Store) readRunTombstone(runID string) (*runTombstone, error) {
	path := s.runTombstonePath(runID)
	var record runTombstone
	if err := s.deps.ReadJSON(path, &record); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, errs.Wrap(errs.CodeInternal, "read run tombstone", err)
	}
	if strings.TrimSpace(record.RunID) == "" {
		record.RunID = strings.TrimSpace(runID)
	}
	return &record, nil
}

func (s *Store) runNotFoundError(ctx context.Context, runID string, err error) error {
	if errs.Code(err) != errs.CodeRunNotFound || strings.TrimSpace(runID) == "" {
		return err
	}
	tombstone, tombstoneErr := s.readRunTombstone(runID)
	if tombstoneErr != nil {
		return tombstoneErr
	}
	if tombstone == nil {
		return err
	}
	if tombstone.Reason == runTombstoneReasonRetentionGC {
		return errs.Wrap(errs.CodeRunNotFound, "run was deleted by retention GC; it is no longer available", nil)
	}
	return errs.Wrap(errs.CodeRunNotFound, "run is no longer available", nil)
}
