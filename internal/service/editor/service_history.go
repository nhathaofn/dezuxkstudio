package editor

import (
	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
	"context"
	"fmt"
	"strings"
	"time"
)

// Undo reverts the most recent edit operation on projectID (including AI Agent edits).
func (s *Service) Undo(ctx context.Context, projectID string, origin domaineditor.EditOrigin) (ProjectSnapshot, error) {
	return s.UndoWithRevision(ctx, projectID, 0, origin)
}

// Redo reapplies the most recently undone edit operation on projectID.
func (s *Service) Redo(ctx context.Context, projectID string, origin domaineditor.EditOrigin) (ProjectSnapshot, error) {
	return s.RedoWithRevision(ctx, projectID, 0, origin)
}

// UndoWithRevision reverts the most recent edit operation after verifying expectedRevision when > 0.
func (s *Service) UndoWithRevision(ctx context.Context, projectID string, expectedRevision int, origin ...domaineditor.EditOrigin) (ProjectSnapshot, error) {
	var orig domaineditor.EditOrigin
	if len(origin) > 0 {
		orig = origin[0]
	}
	return s.stepHistory(ctx, projectID, orig, expectedRevision, false)
}

// RedoWithRevision reapplies the most recently undone edit operation after verifying expectedRevision when > 0.
func (s *Service) RedoWithRevision(ctx context.Context, projectID string, expectedRevision int, origin ...domaineditor.EditOrigin) (ProjectSnapshot, error) {
	var orig domaineditor.EditOrigin
	if len(origin) > 0 {
		orig = origin[0]
	}
	return s.stepHistory(ctx, projectID, orig, expectedRevision, true)
}

func (s *Service) stepHistory(ctx context.Context, projectID string, origin domaineditor.EditOrigin, expectedRevision int, redo bool) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	if !origin.Valid() {
		origin = domaineditor.OriginUser
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(projectID))
	if err != nil {
		return ProjectSnapshot{}, err
	}
	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	defer unlock()

	curDoc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	if expectedRevision > 0 && curDoc.Revision != expectedRevision {
		return ProjectSnapshot{}, apperr.New(apperr.CodeConflict,
			fmt.Sprintf("project revision conflict: expected %d, actual %d", expectedRevision, curDoc.Revision)).
			WithMsg("errors.editor.revision_conflict", map[string]any{"expected": expectedRevision, "actual": curDoc.Revision})
	}

	entry, ok := s.peekHistory(rec.ID, redo)
	if !ok {
		if redo {
			return ProjectSnapshot{}, apperr.Validation("nothing to redo").WithMsg("errors.editor.nothing_to_redo", nil)
		}
		return ProjectSnapshot{}, apperr.Validation("nothing to undo").WithMsg("errors.editor.nothing_to_undo", nil)
	}

	version := entry.Before
	if redo {
		version = entry.After
	}
	targetDoc, err := version.decode()
	if err != nil {
		return ProjectSnapshot{}, apperr.Wrap(apperr.CodeIntegrity, "decode edit history", err)
	}
	curBin := curDoc.MediaBin
	if redo && len(curBin) > 0 {
		before, err := entry.Before.decode()
		if err != nil {
			return ProjectSnapshot{}, apperr.Wrap(apperr.CodeIntegrity, "decode media history", err)
		}
		// If this step intentionally removed MediaBin items (OpRemoveMedia), allow Redo to remove them again.
		afterIDs := make(map[string]bool, len(targetDoc.MediaBin))
		for _, it := range targetDoc.MediaBin {
			afterIDs[it.ID] = true
		}
		removedByStep := make(map[string]bool)
		for _, it := range before.MediaBin {
			if !afterIDs[it.ID] {
				removedByStep[it.ID] = true
			}
		}
		if len(removedByStep) > 0 {
			filtered := make([]domaineditor.MediaItem, 0, len(curBin))
			for _, it := range curBin {
				if !removedByStep[it.ID] {
					filtered = append(filtered, it)
				}
			}
			curBin = filtered
		}
	}
	// Preserve any cache fields computed after the snapshot was originally captured,
	// and retain newly imported MediaBin items missing from the historical snapshot.
	preserveMediaCacheFields(&targetDoc, curBin)
	if s.hasFileGuard(ctx) {
		s.sanitizeDocumentPaths(ctx, rec.ID, &targetDoc, "")
	}

	now := time.Now().UnixMilli()
	targetDoc.Revision = curDoc.Revision + 1
	targetDoc.UpdatedAt = now
	if _, err := s.saveEdit(ctx, rec, targetDoc); err != nil {
		return ProjectSnapshot{}, err
	}

	rec.Width = targetDoc.Width
	rec.Height = targetDoc.Height
	rec.FPS = targetDoc.FPS
	rec.DurationMs = domaineditor.TotalDurationMs(targetDoc)
	rec.UpdatedAt = now
	updatedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		return ProjectSnapshot{}, rollbackDocument(rec.RootDir, curDoc, err)
	}

	s.commitHistoryStep(rec.ID, redo)

	snap := s.snapshotFor(updatedRec, targetDoc)
	if s.emitter != nil {
		s.emitter.EmitProjectUpdated(ProjectUpdatedNotice{
			ProjectID:       updatedRec.ID,
			Revision:        targetDoc.Revision,
			Origin:          origin,
			Label:           entry.Label,
			AffectedClipIDs: diffChangedClipIDs(curDoc, targetDoc),
			CanUndo:         snap.CanUndo,
			CanRedo:         snap.CanRedo,
			UndoLabel:       snap.UndoLabel,
			RedoLabel:       snap.RedoLabel,
			Document:        snap.Document,
			Record:          snap.Record,
			CacheURLs:       snap.CacheURLs,
		})
	}
	return snap, nil
}
