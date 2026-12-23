package editor

import (
	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
	"app/internal/progress"
	"app/internal/service/media"
	"app/internal/tools/mediautil"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ImportMedia imports local file paths, a 1-level directory scan, and/or Media Library asset_ids into the project's MediaBin.
func (s *Service) ImportMedia(ctx context.Context, p ImportMediaParams) (ProjectSnapshot, []domaineditor.MediaItem, error) {
	ctx = s.withFileGuard(ctx)
	if strings.TrimSpace(p.ProjectID) == "" {
		return ProjectSnapshot{}, nil, apperr.Validation("project_id is required")
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}

	type candidate struct {
		path    string
		assetID string
	}
	var cands []candidate

	for _, rawPath := range p.Paths {
		if strings.TrimSpace(rawPath) == "" {
			continue
		}
		clean, err := s.anchorPath(ctx, rawPath)
		if err != nil {
			return ProjectSnapshot{}, nil, err
		}
		if err := s.checkFile(ctx, clean, false); err != nil {
			return ProjectSnapshot{}, nil, err
		}
		info, err := os.Stat(clean)
		if err != nil {
			return ProjectSnapshot{}, nil, apperr.Validation(fmt.Sprintf("media path not found: %s", filepath.Base(clean))).
				WithMsg("errors.editor.media_missing", nil)
		}
		if info.IsDir() {
			dirCands, err := s.scanDirOneLevel(ctx, clean)
			if err != nil {
				return ProjectSnapshot{}, nil, err
			}
			for _, dc := range dirCands {
				cands = append(cands, candidate{path: dc})
			}
		} else {
			if !isSupportedImportFile(clean) {
				return ProjectSnapshot{}, nil, apperr.Validation(fmt.Sprintf("unsupported media file extension %q", filepath.Ext(clean))).
					WithMsg("errors.editor.unsupported_media", nil)
			}
			cands = append(cands, candidate{path: clean})
		}
	}

	if strings.TrimSpace(p.Folder) != "" {
		folder, err := s.anchorPath(ctx, p.Folder)
		if err != nil {
			return ProjectSnapshot{}, nil, err
		}
		if err := s.checkFile(ctx, folder, false); err != nil {
			return ProjectSnapshot{}, nil, err
		}
		dirCands, err := s.scanDirOneLevel(ctx, folder)
		if err != nil {
			return ProjectSnapshot{}, nil, err
		}
		for _, dc := range dirCands {
			cands = append(cands, candidate{path: dc})
		}
	}

	if len(p.AssetIDs) > 0 && s.media != nil {
		for _, aid := range p.AssetIDs {
			cleanID := strings.TrimSpace(aid)
			if cleanID == "" {
				continue
			}
			asset, err := s.media.GetAsset(ctx, cleanID)
			if err != nil {
				return ProjectSnapshot{}, nil, err
			}
			anchoredAsset, err := s.anchorPath(ctx, asset.FilePath)
			if err != nil {
				return ProjectSnapshot{}, nil, err
			}
			if err := s.checkFile(ctx, anchoredAsset, false); err != nil {
				return ProjectSnapshot{}, nil, err
			}
			cands = append(cands, candidate{path: anchoredAsset, assetID: asset.ID})
		}
	}

	if len(cands) == 0 {
		return ProjectSnapshot{}, nil, apperr.Validation("no supported media files to import").
			WithMsg("errors.editor.unsupported_media", nil)
	}

	// Snapshot existing MediaBin paths briefly so slow FFprobe/RegisterAsset calls do not hold project lock.
	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	initDoc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	unlock()
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	initialExisting := make(map[string]domaineditor.MediaItem, len(initDoc.MediaBin))
	for _, it := range initDoc.MediaBin {
		initialExisting[filepath.Clean(it.MediaPath)] = it
	}

	ffprobeExe := s.resolveBinaryOptional(ctx, "ffprobe")

	var probedItems []domaineditor.MediaItem
	func() {
		defer progress.KeepAlive(ctx)()
		seenCand := make(map[string]bool, len(cands))
		for i, c := range cands {
			if ctx.Err() != nil {
				return
			}
			if _, ok := initialExisting[c.path]; ok || seenCand[c.path] {
				continue
			}
			seenCand[c.path] = true
			progress.Report(ctx, progress.Update{
				Percent: float64(i) * 90.0 / float64(len(cands)),
				Message: fmt.Sprintf("Inspecting media (%d/%d)…", i+1, len(cands)),
				Key:     "editor.progress.importing_media",
			})
			kind := detectMediaClipKind(c.path)
			assetID := c.assetID
			var meta mediautil.FFprobeResult
			if ffprobeExe != "" && (kind == domaineditor.ClipVideo || kind == domaineditor.ClipAudio) {
				probeCtx, cancel := context.WithTimeout(ctx, s.editorCfg.FFprobeTimeout)
				meta, _ = mediautil.ProbeFile(probeCtx, ffprobeExe, c.path)
				cancel()
			}
			if assetID == "" && s.media != nil {
				if reg, rErr := s.media.RegisterAsset(ctx, media.RegisterAssetParams{
					Kind:           string(kind),
					SourceNode:     "editor.import",
					FilePath:       c.path,
					RegisteredRoot: filepath.Dir(c.path),
					Width:          meta.Width,
					Height:         meta.Height,
					DurationSec:    meta.DurationSec,
				}); rErr == nil && reg != nil {
					assetID = reg.ID
				}
			}
			durMs := int64(meta.DurationSec * 1000.0)
			if durMs <= 0 && kind == domaineditor.ClipImage {
				durMs = domaineditor.DefaultShotDurationMs
			}
			probedItems = append(probedItems, domaineditor.MediaItem{
				ID:         newEditorID("m"),
				AssetID:    assetID,
				MediaPath:  c.path,
				Name:       filepath.Base(c.path),
				Kind:       kind,
				DurationMs: durMs,
				Width:      meta.Width,
				Height:     meta.Height,
				FPS:        meta.FPS,
				HasAudio:   meta.HasAudio || kind == domaineditor.ClipAudio,
				VideoCodec: meta.VideoCodec,
				AudioCodec: meta.AudioCodec,
			})
		}
	}()
	if err := ctx.Err(); err != nil {
		return ProjectSnapshot{}, nil, apperr.From(err)
	}

	unlock, err = s.lockRecord(ctx, &rec)
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	defer unlock()

	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	beforeDoc := domaineditor.CloneDocument(doc)

	existingByPath := make(map[string]domaineditor.MediaItem, len(doc.MediaBin))
	for _, it := range doc.MediaBin {
		existingByPath[filepath.Clean(it.MediaPath)] = it
	}
	probedByPath := make(map[string]domaineditor.MediaItem, len(probedItems))
	for _, it := range probedItems {
		probedByPath[it.MediaPath] = it
	}

	var added []domaineditor.MediaItem
	var newlyAdded []domaineditor.MediaItem
	for _, c := range cands {
		if ex, ok := existingByPath[c.path]; ok {
			added = append(added, ex)
			continue
		}
		item, ok := probedByPath[c.path]
		if !ok {
			continue
		}
		doc.MediaBin = append(doc.MediaBin, item)
		existingByPath[c.path] = item
		added = append(added, item)
		newlyAdded = append(newlyAdded, item)
	}

	now := time.Now().UnixMilli()
	doc.Revision++
	doc.UpdatedAt = now
	if err := s.writeGuardedProject(ctx, rec.RootDir, doc); err != nil {
		return ProjectSnapshot{}, nil, err
	}
	rec.UpdatedAt = now
	updatedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		return ProjectSnapshot{}, nil, rollbackDocument(rec.RootDir, beforeDoc, err)
	}

	s.enqueueMediaBinCache(updatedRec, newlyAdded)
	progress.Report(ctx, progress.Update{Percent: 100, Message: "Media imported", Key: "editor.progress.complete"})

	snap := s.snapshotFor(updatedRec, doc)
	if s.emitter != nil {
		s.emitter.EmitProjectUpdated(ProjectUpdatedNotice{
			ProjectID:       updatedRec.ID,
			Revision:        doc.Revision,
			Origin:          domaineditor.OriginUser,
			Label:           "import_media",
			AffectedClipIDs: []string{},
			CanUndo:         snap.CanUndo,
			CanRedo:         snap.CanRedo,
			UndoLabel:       snap.UndoLabel,
			RedoLabel:       snap.RedoLabel,
			Document:        snap.Document,
			Record:          snap.Record,
			CacheURLs:       snap.CacheURLs,
		})
	}
	return snap, added, nil
}
