package editor

import (
	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// ApplyOperations executes atomic edits on a project with CAS revision checking, server-side Undo push,
// atomic project.json persistence, and realtime event emission.
func (s *Service) ApplyOperations(ctx context.Context, p ApplyOpsParams) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	if strings.TrimSpace(p.ProjectID) == "" {
		return ProjectSnapshot{}, apperr.Validation("project_id is required")
	}
	if len(p.Ops) == 0 {
		return ProjectSnapshot{}, apperr.Validation("at least one operation is required")
	}
	if !p.Origin.Valid() {
		p.Origin = domaineditor.OriginUser
	}

	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return ProjectSnapshot{}, err
	}

	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	defer unlock()

	return s.applyOperationsLocked(ctx, rec, p)
}

// applyOperationsLocked requires the project lock and the guarded context.
func (s *Service) applyOperationsLocked(ctx context.Context, rec domaineditor.ProjectRecord, p ApplyOpsParams) (ProjectSnapshot, error) {
	if !p.Origin.Valid() {
		p.Origin = domaineditor.OriginUser
	}
	var beforeBytes []byte
	doc, err := s.loadDocument(ctx, rec.RootDir, rec, &beforeBytes, nil)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	if p.ExpectedRevision > 0 && doc.Revision != p.ExpectedRevision {
		return ProjectSnapshot{}, apperr.New(apperr.CodeConflict,
			fmt.Sprintf("project revision conflict: expected %d, actual %d", p.ExpectedRevision, doc.Revision)).
			WithMsg("errors.editor.revision_conflict", map[string]any{"expected": p.ExpectedRevision, "actual": doc.Revision})
	}

	// Anchor relative paths against WorkspaceDir and enforce FileGuard read checks BEFORE ApplyOps/persistence.
	ops := make([]domaineditor.EditOp, len(p.Ops))
	for i, rawOp := range p.Ops {
		op := rawOp
		if op.Op == domaineditor.OpUpdateMediaMeta {
			for _, field := range []*string{op.BeatsPath, op.TranscriptPath} {
				if field == nil || strings.TrimSpace(*field) == "" {
					continue
				}
				_, name, err := validateCacheRef(rec.ID, CacheAnalysis, *field)
				if err != nil {
					return ProjectSnapshot{}, err
				}
				if err := s.checkFile(ctx, filepath.Join(rec.RootDir, "cache", string(CacheAnalysis), name), false); err != nil {
					return ProjectSnapshot{}, err
				}
			}
		}
		if op.Grade != nil && strings.TrimSpace(op.Grade.LUTPath) != "" {
			anchored, aErr := s.anchorPath(ctx, op.Grade.LUTPath)
			if aErr != nil {
				return ProjectSnapshot{}, aErr
			}
			if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
				return ProjectSnapshot{}, cErr
			}
			gCopy := *op.Grade
			gCopy.LUTPath = anchored
			op.Grade = &gCopy
		}
		if op.Clip != nil {
			cCopy := *op.Clip
			if strings.TrimSpace(cCopy.MediaPath) != "" {
				anchored, aErr := s.anchorPath(ctx, cCopy.MediaPath)
				if aErr != nil {
					return ProjectSnapshot{}, aErr
				}
				if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
					return ProjectSnapshot{}, cErr
				}
				cCopy.MediaPath = anchored
			}
			if cCopy.Grade != nil && strings.TrimSpace(cCopy.Grade.LUTPath) != "" {
				anchored, aErr := s.anchorPath(ctx, cCopy.Grade.LUTPath)
				if aErr != nil {
					return ProjectSnapshot{}, aErr
				}
				if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
					return ProjectSnapshot{}, cErr
				}
				gCopy := *cCopy.Grade
				gCopy.LUTPath = anchored
				cCopy.Grade = &gCopy
			}
			op.Clip = &cCopy
		}
		if len(op.Clips) > 0 {
			clipsCopy := make([]domaineditor.Clip, len(op.Clips))
			for j, cl := range op.Clips {
				if strings.TrimSpace(cl.MediaPath) != "" {
					anchored, aErr := s.anchorPath(ctx, cl.MediaPath)
					if aErr != nil {
						return ProjectSnapshot{}, aErr
					}
					if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
						return ProjectSnapshot{}, cErr
					}
					cl.MediaPath = anchored
				}
				if cl.Grade != nil && strings.TrimSpace(cl.Grade.LUTPath) != "" {
					anchored, aErr := s.anchorPath(ctx, cl.Grade.LUTPath)
					if aErr != nil {
						return ProjectSnapshot{}, aErr
					}
					if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
						return ProjectSnapshot{}, cErr
					}
					gCopy := *cl.Grade
					gCopy.LUTPath = anchored
					cl.Grade = &gCopy
				}
				clipsCopy[j] = cl
			}
			op.Clips = clipsCopy
		}
		ops[i] = op
	}

	// readProjectJSON owns this fresh document. ApplyOps edits a deep copy
	// and replaces doc only on success, so the original is safe for undo.
	beforeDoc := doc
	affectedIDs, err := domaineditor.ApplyOps(&doc, ops, s.maxDim())
	if err != nil {
		return ProjectSnapshot{}, err
	}

	now := time.Now().UnixMilli()
	doc.Revision++
	doc.UpdatedAt = now
	if beforeBytes == nil {
		beforeBytes, err = json.Marshal(beforeDoc)
		if err != nil {
			return ProjectSnapshot{}, apperr.Wrap(apperr.CodeInternal, "encode undo document", err)
		}
	}
	afterBytes, err := s.saveEdit(ctx, rec, doc)
	if err != nil {
		return ProjectSnapshot{}, err
	}

	rec.Width = doc.Width
	rec.Height = doc.Height
	rec.FPS = doc.FPS
	rec.DurationMs = domaineditor.TotalDurationMs(doc)
	rec.UpdatedAt = now
	updatedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		return ProjectSnapshot{}, rollbackDocument(rec.RootDir, beforeDoc, err)
	}

	label := strings.TrimSpace(p.Label)
	if label == "" {
		label = string(ops[0].Op)
	}
	s.pushUndo(rec.ID, label, beforeBytes, afterBytes)

	snap := s.snapshotFor(updatedRec, doc)
	if s.emitter != nil {
		s.emitter.EmitProjectUpdated(ProjectUpdatedNotice{
			ProjectID:       updatedRec.ID,
			Revision:        doc.Revision,
			Origin:          p.Origin,
			ExcludeClientID: p.ExcludeClientID,
			Previous:        &beforeDoc,
			Label:           label,
			AffectedClipIDs: affectedIDs,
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
