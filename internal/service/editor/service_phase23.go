package editor

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	"app/internal/fsutil"
	editortools "app/internal/tools/editor"
)

// ImportLUT validates a .cube 3D LUT file, copies it into <project>/cache/luts/, and returns a signed URL.
func (s *Service) ImportLUT(ctx context.Context, projectID, filePath string) (contracts.EditorImportLUTResult, error) {
	ctx = s.withFileGuard(ctx)
	pid := strings.TrimSpace(projectID)
	rawPath := strings.TrimSpace(filePath)
	if pid == "" {
		return contracts.EditorImportLUTResult{}, apperr.Validation("project_id is required")
	}
	if rawPath == "" {
		return contracts.EditorImportLUTResult{}, apperr.Validation("file_path is required")
	}
	cleanSrc, err := s.anchorPath(ctx, rawPath)
	if err != nil {
		return contracts.EditorImportLUTResult{}, err
	}
	if !strings.EqualFold(filepath.Ext(cleanSrc), ".cube") {
		return contracts.EditorImportLUTResult{}, apperr.Validation("LUT file must use .cube extension").
			WithMsg("errors.editor.invalid_lut", nil)
	}
	if err := s.checkFile(ctx, cleanSrc, false); err != nil {
		return contracts.EditorImportLUTResult{}, err
	}

	rec, err := s.repo.GetProject(ctx, pid)
	if err != nil {
		return contracts.EditorImportLUTResult{}, err
	}

	realSrc, err := filepath.EvalSymlinks(cleanSrc)
	if err != nil {
		if os.IsNotExist(err) {
			return contracts.EditorImportLUTResult{}, apperr.Validation("LUT file not found").
				WithMsg("errors.editor.invalid_lut", nil)
		}
		return contracts.EditorImportLUTResult{}, apperr.Wrap(apperr.CodeValidation, "invalid LUT path", err).
			WithMsg("errors.editor.invalid_lut", nil)
	}
	if err := s.checkFile(ctx, realSrc, false); err != nil {
		return contracts.EditorImportLUTResult{}, err
	}

	info, err := os.Stat(realSrc)
	if err != nil {
		return contracts.EditorImportLUTResult{}, apperr.Validation("LUT file not found").
			WithMsg("errors.editor.invalid_lut", nil)
	}
	maxLUTBytes := s.editorCfg.MaxLUTFileBytes
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxLUTBytes {
		return contracts.EditorImportLUTResult{}, apperr.Validation("LUT file is empty or exceeds size limit").
			WithMsg("errors.editor.invalid_lut", nil)
	}
	raw, err := os.ReadFile(realSrc)
	if err != nil {
		return contracts.EditorImportLUTResult{}, apperr.Wrap(apperr.CodeInternal, "read LUT file", err)
	}
	title, size, err := parseCubeLUTMeta(raw)
	if err != nil {
		return contracts.EditorImportLUTResult{}, err
	}

	lutsDir := filepath.Join(filepath.Clean(rec.RootDir), "cache", string(CacheLUTs))
	realLUTsDir := lutsDir
	if resolvedDir, rErr := filepath.EvalSymlinks(lutsDir); rErr == nil {
		realLUTsDir = resolvedDir
	}
	baseName := filepath.Base(realSrc)
	inLUTsDir := fsutil.IsSubpath(realLUTsDir, realSrc, false) &&
		strings.EqualFold(filepath.Clean(filepath.Dir(realSrc)), filepath.Clean(realLUTsDir))

	var (
		fileName string
		destPath string
	)
	if inLUTsDir && isSanitizedLUTFileName(baseName) && fsutil.IsSubpath(lutsDir, cleanSrc, false) {
		fileName = filepath.Base(cleanSrc)
		destPath = cleanSrc
	} else {
		sum := sha256.Sum256(raw)
		hash12 := hex.EncodeToString(sum[:])[:12]
		stem := strings.TrimSuffix(baseName, filepath.Ext(baseName))
		safeStem := sanitizeLUTStem(stem)
		fileName = hash12 + "_" + safeStem + ".cube"
		destPath = filepath.Join(lutsDir, fileName)
		if err := s.checkFile(ctx, destPath, true); err != nil {
			return contracts.EditorImportLUTResult{}, err
		}
		if err := os.MkdirAll(lutsDir, 0o755); err != nil {
			return contracts.EditorImportLUTResult{}, apperr.Wrap(apperr.CodeInternal, "create LUT cache dir", err)
		}
		if _, statErr := os.Stat(destPath); statErr != nil {
			if err := fsutil.WriteFileAtomic(destPath, raw, 0o644); err != nil {
				return contracts.EditorImportLUTResult{}, apperr.Wrap(apperr.CodeInternal, "cache LUT file", err)
			}
		}
	}

	var signedURL string
	if s.signer != nil {
		if u, err := s.SignCacheURL(rec.ID, CacheLUTs, fileName); err == nil {
			signedURL = u
		}
	}
	return contracts.EditorImportLUTResult{
		LUTPath:   destPath,
		SignedURL: signedURL,
		Title:     title,
		Size:      size,
	}, nil
}

// AutoLevelClips measures EBU R128 loudness on each requested clip and normalizes GainDB toward TargetLUFS in 1 Undo step.
func (s *Service) AutoLevelClips(ctx context.Context, p contracts.EditorAutoLevelPayload) (contracts.EditorAutoLevelResult, error) {
	return s.AutoLevelClipsWithOrigin(ctx, p, domaineditor.OriginUser)
}

// AutoLevelClipsWithOrigin measures EBU R128 loudness and applies normalized GainDB under the supplied EditOrigin.
func (s *Service) AutoLevelClipsWithOrigin(ctx context.Context, p contracts.EditorAutoLevelPayload, origin domaineditor.EditOrigin) (contracts.EditorAutoLevelResult, error) {
	ctx = s.withFileGuard(ctx)
	if err := p.Validate(); err != nil {
		return contracts.EditorAutoLevelResult{}, err
	}
	targetLUFS := p.TargetLUFS
	if targetLUFS == 0 {
		targetLUFS = -14.0
	}
	if math.IsNaN(targetLUFS) || math.IsInf(targetLUFS, 0) || targetLUFS < -60.0 || targetLUFS > 0.0 {
		return contracts.EditorAutoLevelResult{}, apperr.Validation("target_lufs must be between -60 and 0")
	}

	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return contracts.EditorAutoLevelResult{}, err
	}

	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return contracts.EditorAutoLevelResult{}, err
	}
	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	baseRevision := doc.Revision
	unlock()
	if err != nil {
		return contracts.EditorAutoLevelResult{}, err
	}

	type autoLevelTarget struct {
		clip        domaineditor.Clip
		trackGainDB float64
		srcDurMs    int64
	}
	seen := make(map[string]bool, len(p.ClipIDs))
	targets := make([]autoLevelTarget, 0, len(p.ClipIDs))
	for _, rawID := range p.ClipIDs {
		cid := strings.TrimSpace(rawID)
		if cid == "" || seen[cid] {
			continue
		}
		seen[cid] = true
		cl, trackGainDB, ok := findDocClipWithTrackGain(doc, cid)
		if !ok {
			return contracts.EditorAutoLevelResult{}, apperr.NotFound(fmt.Sprintf("clip %q not found", cid)).
				WithMsg("errors.editor.clip_not_found", nil)
		}
		if (cl.Kind != domaineditor.ClipVideo && cl.Kind != domaineditor.ClipAudio) || strings.TrimSpace(cl.MediaPath) == "" {
			return contracts.EditorAutoLevelResult{}, apperr.Validation(fmt.Sprintf("clip %q has no audio media to auto-level", cid))
		}
		anchoredPath, err := s.anchorPath(ctx, cl.MediaPath)
		if err != nil {
			return contracts.EditorAutoLevelResult{}, err
		}
		if err := s.checkFile(ctx, anchoredPath, false); err != nil {
			return contracts.EditorAutoLevelResult{}, err
		}
		cl.MediaPath = anchoredPath
		tmpClip := cl
		tmpClip.Reversed = false
		srcDurMs := domaineditor.SpeedRampSourceOffsetMs(tmpClip, cl.DurationMs) - cl.SourceStartMs
		if srcDurMs <= 0 {
			srcDurMs = cl.DurationMs
		}
		targets = append(targets, autoLevelTarget{
			clip:        cl,
			trackGainDB: trackGainDB,
			srcDurMs:    srcDurMs,
		})
	}
	if len(targets) == 0 {
		return contracts.EditorAutoLevelResult{}, apperr.Validation("clip_ids must target at least one audio or video clip")
	}

	results := make([]contracts.EditorClipLoudness, 0, len(targets))
	ops := make([]domaineditor.EditOp, 0, len(targets))
	for _, tgt := range targets {
		cl := tgt.clip
		out, err := s.runAnalyzeNode(ctx, contracts.EditorAnalyzeInput{
			Mode:       "auto_level",
			MediaPath:  cl.MediaPath,
			SrcStartMs: cl.SourceStartMs,
			DurationMs: tgt.srcDurMs,
		})
		if err != nil {
			return contracts.EditorAutoLevelResult{}, err
		}
		measured := -70.0
		if out.IntegratedLUFS != nil {
			measured = *out.IntegratedLUFS
		}
		appliedGain := cl.GainDB
		if measured > -69.5 {
			delta := targetLUFS - measured - tgt.trackGainDB
			if delta < domaineditor.MinGainDB {
				delta = domaineditor.MinGainDB
			} else if delta > domaineditor.MaxGainDB {
				delta = domaineditor.MaxGainDB
			}
			appliedGain = math.Round(delta*100) / 100
		}
		g := appliedGain
		results = append(results, contracts.EditorClipLoudness{
			ClipID:        cl.ID,
			MeasuredLUFS:  measured,
			AppliedGainDB: appliedGain,
		})
		ops = append(ops, domaineditor.EditOp{
			Op:     domaineditor.OpUpdateClip,
			ClipID: cl.ID,
			GainDB: &g,
		})
	}

	snap, err := s.ApplyOperations(ctx, ApplyOpsParams{
		ProjectID:        rec.ID,
		ExpectedRevision: baseRevision,
		Origin:           origin,
		Label:            "auto_level",
		Ops:              ops,
	})
	if err != nil {
		return contracts.EditorAutoLevelResult{}, err
	}
	return contracts.EditorAutoLevelResult{
		Snapshot: snap.ToContract(),
		Results:  results,
	}, nil
}

// AnalyzeMedia runs Beat Detection, Hybrid STT, or Vision Scene Tagging on a bin item and persists results.
func (s *Service) AnalyzeMedia(ctx context.Context, p contracts.EditorAnalyzeMediaPayload) (contracts.EditorAnalyzeMediaResult, error) {
	return s.AnalyzeMediaWithOrigin(ctx, p, domaineditor.OriginUser)
}

// AnalyzeMediaWithOrigin runs media analysis and records resulting document edits under the given EditOrigin.
func (s *Service) AnalyzeMediaWithOrigin(ctx context.Context, p contracts.EditorAnalyzeMediaPayload, origin domaineditor.EditOrigin) (contracts.EditorAnalyzeMediaResult, error) {
	ctx = s.withFileGuard(ctx)
	if err := p.Validate(); err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}

	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}
	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)

	unlock()
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}

	var (
		item  domaineditor.MediaItem
		found bool
	)
	for _, it := range doc.MediaBin {
		if it.ID == strings.TrimSpace(p.MediaID) {
			item = it
			found = true
			break
		}
	}
	if !found {
		return contracts.EditorAnalyzeMediaResult{}, apperr.NotFound(fmt.Sprintf("media item %q not found", p.MediaID)).
			WithMsg("errors.editor.media_missing", nil)
	}
	anchoredMediaPath, err := s.anchorPath(ctx, item.MediaPath)
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}
	if err := s.checkFile(ctx, anchoredMediaPath, false); err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}

	out, err := s.runAnalyzeNode(ctx, contracts.EditorAnalyzeInput{
		Mode:       strings.TrimSpace(p.Mode),
		MediaPath:  anchoredMediaPath,
		Engine:     strings.TrimSpace(p.Engine),
		Language:   strings.TrimSpace(p.Language),
		ModelRef:   strings.TrimSpace(p.ModelRef),
		DurationMs: item.DurationMs,
	})
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}

	// Provider work runs unlocked. Recheck the source before touching the cache,
	// then map and commit against one current timeline under the same lock.
	unlock, err = s.lockRecord(ctx, &rec)
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}
	defer unlock()
	curDoc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}
	idx := slices.IndexFunc(curDoc.MediaBin, func(m domaineditor.MediaItem) bool { return m.ID == item.ID })
	if idx < 0 || curDoc.MediaBin[idx].MediaPath != item.MediaPath || curDoc.MediaBin[idx].AssetID != item.AssetID || curDoc.MediaBin[idx].DurationMs != item.DurationMs {
		return contracts.EditorAnalyzeMediaResult{}, apperr.New(apperr.CodeConflict, "media removed or replaced during analysis")
	}
	item = curDoc.MediaBin[idx]
	trueVal := true
	ops := make([]domaineditor.EditOp, 0, 8)
	res := contracts.EditorAnalyzeMediaResult{
		MediaID: item.ID,
		Mode:    strings.TrimSpace(p.Mode),
	}

	switch res.Mode {
	case "beats":
		if out.Beats == nil {
			return contracts.EditorAnalyzeMediaResult{}, apperr.New(apperr.CodeInternal, "beat analysis returned empty output")
		}
		fileName := item.ID + "_beats.json"
		if err := saveAnalysisJSON(ctx, rec.RootDir, fileName, out.Beats); err != nil {
			return contracts.EditorAnalyzeMediaResult{}, err
		}
		bpm := out.Beats.BPM
		cnt := len(out.Beats.BeatsMs)
		ops = append(ops, domaineditor.EditOp{
			Op:         domaineditor.OpUpdateMediaMeta,
			MediaID:    item.ID,
			BeatsReady: &trueVal,
			BeatsPath:  &fileName,
			BPM:        &bpm,
			BeatCount:  &cnt,
		})
		if p.ApplyMarkers {
			ops = append(ops, buildBeatMarkerOps(curDoc, item.ID, out.Beats, s.editorCfg.MaxBeatMarkersPerApply)...)
		}
		res.Beats = out.Beats

	case "transcript":
		if out.Transcript == nil {
			return contracts.EditorAnalyzeMediaResult{}, apperr.New(apperr.CodeInternal, "transcript analysis returned empty output")
		}
		_ = out.Transcript.Normalize()
		fileName := item.ID + "_transcript.json"
		if err := saveAnalysisJSON(ctx, rec.RootDir, fileName, out.Transcript); err != nil {
			return contracts.EditorAnalyzeMediaResult{}, err
		}
		ops = append(ops, domaineditor.EditOp{
			Op:              domaineditor.OpUpdateMediaMeta,
			MediaID:         item.ID,
			TranscriptReady: &trueVal,
			TranscriptPath:  &fileName,
		})
		if p.ApplyCaptions {
			ops = append(ops, buildTranscriptCaptionOps(curDoc, item.ID, out.Transcript)...)
		}
		res.Transcript = out.Transcript

	case "scene_tags":
		metaOp := domaineditor.EditOp{
			Op:        domaineditor.OpUpdateMediaMeta,
			MediaID:   item.ID,
			SceneTags: slices.Clone(out.SceneTags),
		}
		if strings.TrimSpace(out.Notes) != "" && strings.TrimSpace(item.Notes) == "" {
			notesCopy := strings.TrimSpace(out.Notes)
			metaOp.Notes = &notesCopy
		}
		ops = append(ops, metaOp)
		res.SceneTags = out.SceneTags
		res.Notes = out.Notes

	default:
		return contracts.EditorAnalyzeMediaResult{}, apperr.Validation(fmt.Sprintf("unsupported analysis mode %q", p.Mode))
	}

	snap, err := s.applyOperationsLocked(ctx, rec, ApplyOpsParams{
		ProjectID:        rec.ID,
		ExpectedRevision: curDoc.Revision,
		Origin:           origin,
		Label:            "analyze_" + res.Mode,
		Ops:              ops,
	})
	if err != nil {
		return contracts.EditorAnalyzeMediaResult{}, err
	}
	res.Snapshot = snap.ToContract()
	return res, nil
}

// GetProjectAnalysis returns persisted beat and transcript analysis payloads for one or all bin items.
func (s *Service) GetProjectAnalysis(ctx context.Context, projectID, mediaID string) (contracts.EditorGetAnalysisResult, error) {
	ctx = s.withFileGuard(ctx)
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return contracts.EditorGetAnalysisResult{}, apperr.Validation("project_id is required")
	}
	rec, err := s.repo.GetProject(ctx, pid)
	if err != nil {
		return contracts.EditorGetAnalysisResult{}, err
	}
	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return contracts.EditorGetAnalysisResult{}, err
	}
	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	unlock()
	if err != nil {
		return contracts.EditorGetAnalysisResult{}, err
	}

	targetID := strings.TrimSpace(mediaID)
	entries := make([]contracts.EditorMediaAnalysisEntry, 0, len(doc.MediaBin))
	matchedTarget := false
	for _, it := range doc.MediaBin {
		if targetID != "" && it.ID != targetID {
			continue
		}
		matchedTarget = true
		entry := contracts.EditorMediaAnalysisEntry{MediaID: it.ID}
		if it.BeatsPath != "" {
			if beats, rErr := readAnalysisJSON[domaineditor.MediaBeatsAnalysis](ctx, rec.RootDir, it.BeatsPath); rErr == nil {
				entry.Beats = beats
			}
		}
		if it.TranscriptPath != "" {
			if tr, rErr := readAnalysisJSON[domaineditor.MediaTranscriptAnalysis](ctx, rec.RootDir, it.TranscriptPath); rErr == nil {
				entry.Transcript = tr
			}
		}
		if entry.Beats != nil || entry.Transcript != nil || targetID != "" {
			entries = append(entries, entry)
		}
	}
	if targetID != "" && !matchedTarget {
		return contracts.EditorGetAnalysisResult{}, apperr.NotFound(fmt.Sprintf("media item %q not found", targetID)).
			WithMsg("errors.editor.media_missing", nil)
	}
	return contracts.EditorGetAnalysisResult{Entries: entries}, nil
}

// SearchProjectMedia performs smart case-insensitive search over filenames, notes, scene_tags, and transcripts.
func (s *Service) SearchProjectMedia(ctx context.Context, projectID, query string) (contracts.EditorSearchMediaResult, error) {
	ctx = s.withFileGuard(ctx)
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return contracts.EditorSearchMediaResult{}, apperr.Validation("project_id is required")
	}
	rec, err := s.repo.GetProject(ctx, pid)
	if err != nil {
		return contracts.EditorSearchMediaResult{}, err
	}
	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return contracts.EditorSearchMediaResult{}, err
	}
	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	unlock()
	if err != nil {
		return contracts.EditorSearchMediaResult{}, err
	}

	q := strings.ToLower(strings.TrimSpace(query))
	hits := make([]contracts.EditorMediaSearchHit, 0)
	for _, it := range doc.MediaBin {
		if q == "" {
			hits = append(hits, contracts.EditorMediaSearchHit{
				MediaID:     it.ID,
				Name:        it.Name,
				MatchFields: []string{"name"},
			})
			continue
		}
		var fields []string
		if strings.Contains(strings.ToLower(it.Name), q) {
			fields = append(fields, "name")
		}
		if strings.Contains(strings.ToLower(it.Notes), q) {
			fields = append(fields, "notes")
		}
		for _, tag := range it.SceneTags {
			if strings.Contains(strings.ToLower(tag), q) {
				fields = append(fields, "scene_tags")
				break
			}
		}
		var trMatches []contracts.EditorTranscriptMatch
		if it.TranscriptPath != "" {
			if tr, rErr := readAnalysisJSON[domaineditor.MediaTranscriptAnalysis](ctx, rec.RootDir, it.TranscriptPath); rErr == nil && tr != nil {
				for _, blk := range tr.Blocks {
					if strings.Contains(strings.ToLower(blk.Text), q) {
						trMatches = append(trMatches, contracts.EditorTranscriptMatch{
							BlockID: blk.ID,
							StartMs: blk.StartMs,
							EndMs:   blk.EndMs,
							Text:    blk.Text,
						})
					}
				}
				if len(trMatches) > 0 {
					fields = append(fields, "transcript")
				}
			}
		}
		if len(fields) > 0 {
			hits = append(hits, contracts.EditorMediaSearchHit{
				MediaID:           it.ID,
				Name:              it.Name,
				MatchFields:       fields,
				TranscriptMatches: trMatches,
			})
		}
	}
	return contracts.EditorSearchMediaResult{Hits: hits}, nil
}

// CutToBeat slices a single long visual clip on detected beats or aligns a sequence of clips onto beats in 1 Undo step.
func (s *Service) CutToBeat(ctx context.Context, p contracts.EditorCutToBeatPayload) (ProjectSnapshot, error) {
	return s.CutToBeatWithOrigin(ctx, p, domaineditor.OriginUser)
}

// CutToBeatWithOrigin aligns or splits target visual clips onto detected beats under the given EditOrigin.
func (s *Service) CutToBeatWithOrigin(ctx context.Context, p contracts.EditorCutToBeatPayload, origin domaineditor.EditOrigin) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	if err := p.Validate(); err != nil {
		return ProjectSnapshot{}, err
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return ProjectSnapshot{}, err
	}

	unlock, err := s.lockRecord(ctx, &rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	baseRevision := doc.Revision
	unlock()
	if err != nil {
		return ProjectSnapshot{}, err
	}

	rawBeats := resolveTimelineBeatsMs(ctx, rec.RootDir, doc, strings.TrimSpace(p.AudioMediaID), strings.TrimSpace(p.AudioTrackID))
	if len(rawBeats) == 0 {
		return ProjectSnapshot{}, apperr.Validation("no beat analysis found for target audio")
	}

	step := p.EveryNBeats
	if step <= 0 {
		step = 1
	}
	beats := make([]int64, 0, (len(rawBeats)+step-1)/step)
	for i := 0; i < len(rawBeats); i += step {
		if len(beats) == 0 || rawBeats[i] > beats[len(beats)-1] {
			beats = append(beats, rawBeats[i])
		}
	}

	targetClips, err := collectCutToBeatTargetClips(doc, strings.TrimSpace(p.TargetTrackID), p.ClipIDs)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	if len(targetClips) == 0 {
		return ProjectSnapshot{}, apperr.Validation("no visual clips found to align or split onto beats")
	}

	var ops []domaineditor.EditOp
	if len(targetClips) == 1 {
		cl := targetClips[0]
		var internal []int64
		for _, b := range beats {
			if b > cl.StartMs+10 && b < cl.StartMs+cl.DurationMs-10 {
				internal = append(internal, b)
			}
		}
		if len(internal) == 0 {
			return ProjectSnapshot{}, apperr.Validation("no beats fall strictly inside the selected clip range")
		}
		// Iterate right-to-left because OpSplitClip preserves the original ClipID on the left piece.
		for i := len(internal) - 1; i >= 0; i-- {
			splitMs := internal[i]
			ops = append(ops, domaineditor.EditOp{
				Op:          domaineditor.OpSplitClip,
				ClipID:      cl.ID,
				SplitTimeMs: &splitMs,
				Unlink:      true,
			})
		}
	} else {
		if len(beats) < 2 {
			return ProjectSnapshot{}, apperr.Validation("at least two beats are required to align multiple clips")
		}
		count := len(targetClips)
		if count > len(beats)-1 {
			count = len(beats) - 1
		}
		type planSlot struct {
			clip     domaineditor.Clip
			newStart int64
			newDur   int64
		}
		slots := make([]planSlot, 0, count)
		for i := 0; i < count; i++ {
			cl := targetClips[i]
			slotStart := beats[i]
			slotDur := beats[i+1] - beats[i]
			if slotDur < 10 {
				continue
			}
			if maxDur := maxTimelineDurForSource(cl, slotDur); maxDur < slotDur {
				if maxDur < 10 {
					continue
				}
				slotDur = maxDur
			}
			slots = append(slots, planSlot{clip: cl, newStart: slotStart, newDur: slotDur})
		}
		if len(slots) == 0 {
			return ProjectSnapshot{}, apperr.Validation("no valid beat intervals found to align clips")
		}
		anyChanged := false
		for _, sl := range slots {
			if sl.newStart != sl.clip.StartMs || sl.newDur != sl.clip.DurationMs {
				anyChanged = true
				break
			}
		}
		if anyChanged {
			// Stage all target clips past both the current timeline end and the final target span
			// on disjoint intervals large enough for expanded durations so intermediate trims/moves never collide.
			maxEnd := domaineditor.TotalDurationMs(doc)
			for _, sl := range slots {
				if end := sl.newStart + sl.newDur; end > maxEnd {
					maxEnd = end
				}
			}
			stageCursor := maxEnd + 1000
			for _, sl := range slots {
				st := stageCursor
				stageCursor += maxInt64Editor(sl.clip.DurationMs, sl.newDur) + 1000
				ops = append(ops, domaineditor.EditOp{
					Op:            domaineditor.OpMoveClip,
					ClipID:        sl.clip.ID,
					TargetTrackID: sl.clip.TrackID,
					StartMs:       &st,
					Unlink:        true,
				})
			}
			for _, sl := range slots {
				if sl.newDur != sl.clip.DurationMs {
					d := sl.newDur
					ops = append(ops, domaineditor.EditOp{
						Op:         domaineditor.OpTrimClip,
						ClipID:     sl.clip.ID,
						DurationMs: &d,
						Unlink:     true,
					})
				}
			}
			for _, sl := range slots {
				st := sl.newStart
				ops = append(ops, domaineditor.EditOp{
					Op:            domaineditor.OpMoveClip,
					ClipID:        sl.clip.ID,
					TargetTrackID: sl.clip.TrackID,
					StartMs:       &st,
					Unlink:        true,
				})
			}
		}
	}

	if len(ops) == 0 {
		return s.GetProject(ctx, rec.ID)
	}
	return s.ApplyOperations(ctx, ApplyOpsParams{
		ProjectID:        rec.ID,
		ExpectedRevision: baseRevision,
		Origin:           origin,
		Label:            "cut_to_beat",
		Ops:              ops,
	})
}

func (s *Service) runAnalyzeNode(ctx context.Context, in contracts.EditorAnalyzeInput) (contracts.EditorAnalyzeOutput, error) {
	rawIn, err := json.Marshal(in)
	if err != nil {
		return contracts.EditorAnalyzeOutput{}, apperr.Wrap(apperr.CodeInternal, "marshal analyze input", err)
	}

	var resAny any
	if s.workflow != nil {
		resAny, err = s.workflow.RunNode(ctx, contracts.NodeTypeEditorAnalyze, rawIn)
	} else {
		node := editortools.NewAnalyzeNode(editortools.Options{
			MediaGen:     s.mediaGen,
			Binaries:     s.binaries,
			ToolsDir:     s.toolsDir,
			StudioConfig: s.studioCfg,
			EditorConfig: s.editorCfg,
			WorkspaceDir: s.getWorkspaceDir(),
			Logger:       s.log,
		})
		resAny, err = node.Run(ctx, rawIn)
	}
	if err != nil {
		return contracts.EditorAnalyzeOutput{}, err
	}

	switch v := resAny.(type) {
	case contracts.EditorAnalyzeOutput:
		return v, nil
	case *contracts.EditorAnalyzeOutput:
		if v == nil {
			return contracts.EditorAnalyzeOutput{}, apperr.New(apperr.CodeInternal, "nil analyze output")
		}
		return *v, nil
	case json.RawMessage:
		var out contracts.EditorAnalyzeOutput
		if err := json.Unmarshal(v, &out); err != nil {
			return contracts.EditorAnalyzeOutput{}, apperr.Wrap(apperr.CodeInternal, "decode analyze output", err)
		}
		return out, nil
	case []byte:
		var out contracts.EditorAnalyzeOutput
		if err := json.Unmarshal(v, &out); err != nil {
			return contracts.EditorAnalyzeOutput{}, apperr.Wrap(apperr.CodeInternal, "decode analyze output", err)
		}
		return out, nil
	default:
		b, mErr := json.Marshal(resAny)
		if mErr != nil {
			return contracts.EditorAnalyzeOutput{}, apperr.New(apperr.CodeInternal, "unexpected analyze node result type")
		}
		var out contracts.EditorAnalyzeOutput
		if uErr := json.Unmarshal(b, &out); uErr != nil {
			return contracts.EditorAnalyzeOutput{}, apperr.New(apperr.CodeInternal, "unexpected analyze node result shape")
		}
		return out, nil
	}
}

func parseCubeLUTMeta(raw []byte) (string, int, error) {
	text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
	lines := strings.Split(text, "\n")
	var (
		title    string
		size     int
		triplets int
	)
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		kw := strings.ToUpper(fields[0])
		switch kw {
		case "TITLE":
			rest := strings.TrimSpace(line[len(fields[0]):])
			title = strings.Trim(rest, `"'`)
		case "LUT_1D_SIZE":
			return "", 0, apperr.Validation("1D .cube LUTs are not supported; please import a 3D LUT").
				WithMsg("errors.editor.invalid_lut", nil)
		case "LUT_3D_SIZE":
			if len(fields) < 2 {
				return "", 0, apperr.Validation("invalid LUT_3D_SIZE header").
					WithMsg("errors.editor.invalid_lut", nil)
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil || n < 2 || n > 65 {
				return "", 0, apperr.Validation("LUT_3D_SIZE must be between 2 and 65").
					WithMsg("errors.editor.invalid_lut", nil)
			}
			size = n
		case "DOMAIN_MIN", "DOMAIN_MAX":
			if len(fields) != 4 {
				return "", 0, apperr.Validation("invalid LUT domain declaration").
					WithMsg("errors.editor.invalid_lut", nil)
			}
			for _, tok := range fields[1:] {
				v, err := strconv.ParseFloat(tok, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return "", 0, apperr.Validation("invalid LUT domain numeric value").
						WithMsg("errors.editor.invalid_lut", nil)
				}
			}
		case "LUT_3D_INPUT_RANGE":
			if len(fields) != 3 {
				return "", 0, apperr.Validation("invalid LUT input range declaration").
					WithMsg("errors.editor.invalid_lut", nil)
			}
			for _, tok := range fields[1:] {
				v, err := strconv.ParseFloat(tok, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return "", 0, apperr.Validation("invalid LUT input range numeric value").
						WithMsg("errors.editor.invalid_lut", nil)
				}
			}
		default:
			if len(fields) != 3 {
				return "", 0, apperr.Validation("invalid .cube LUT data row (expected 3 RGB floats)").
					WithMsg("errors.editor.invalid_lut", nil)
			}
			for _, tok := range fields {
				v, err := strconv.ParseFloat(tok, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return "", 0, apperr.Validation("invalid .cube LUT numeric sample").
						WithMsg("errors.editor.invalid_lut", nil)
				}
			}
			triplets++
		}
	}
	if size == 0 {
		return "", 0, apperr.Validation("missing LUT_3D_SIZE header in .cube file").
			WithMsg("errors.editor.invalid_lut", nil)
	}
	expected := size * size * size
	if triplets != expected {
		return "", 0, apperr.Validation(fmt.Sprintf("invalid .cube LUT sample count: expected %d, got %d", expected, triplets)).
			WithMsg("errors.editor.invalid_lut", nil)
	}
	return title, size, nil
}

func isSanitizedLUTFileName(name string) bool {
	if !strings.EqualFold(filepath.Ext(name), ".cube") || strings.Contains(name, "..") {
		return false
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	if stem == "" || strings.Trim(stem, "_") != stem {
		return false
	}
	for _, r := range stem {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func sanitizeLUTStem(stem string) string {
	var b strings.Builder
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "lut"
	}
	return out
}

func findDocClipWithTrackGain(doc domaineditor.ProjectDocument, clipID string) (domaineditor.Clip, float64, bool) {
	for _, tr := range doc.Tracks {
		for _, cl := range tr.Clips {
			if cl.ID == clipID {
				return cl, tr.GainDB, true
			}
		}
	}
	return domaineditor.Clip{}, 0, false
}

func findDocClipByID(doc domaineditor.ProjectDocument, clipID string) (domaineditor.Clip, bool) {
	cl, _, ok := findDocClipWithTrackGain(doc, clipID)
	return cl, ok
}

func buildBeatMarkerOps(doc domaineditor.ProjectDocument, mediaID string, beats *domaineditor.MediaBeatsAnalysis, maxMarkers int) []domaineditor.EditOp {
	if beats == nil || len(beats.BeatsMs) == 0 {
		return nil
	}
	if maxMarkers <= 0 {
		maxMarkers = 1
	}
	barSet := make(map[int64]bool, len(beats.BarsMs))
	for _, b := range beats.BarsMs {
		barSet[b] = true
	}

	type timelineBeat struct {
		tMs   int64
		isBar bool
	}
	var mapped []timelineBeat
	var placements []domaineditor.Clip
	seenLink := map[string]bool{}
	for _, tr := range doc.Tracks {
		for _, cl := range tr.Clips {
			if cl.MediaID != mediaID {
				continue
			}
			if cl.LinkID != "" {
				if seenLink[cl.LinkID] {
					continue
				}
				seenLink[cl.LinkID] = true
			}
			placements = append(placements, cl)
		}
	}

	if len(placements) == 0 {
		for _, b := range beats.BeatsMs {
			mapped = append(mapped, timelineBeat{tMs: b, isBar: barSet[b]})
		}
	} else {
		for _, cl := range placements {
			for _, b := range beats.BeatsMs {
				tMs, ok := mapSourceTimeToTimelineMs(cl, b)
				if !ok {
					continue
				}
				mapped = append(mapped, timelineBeat{tMs: tMs, isBar: barSet[b]})
			}
		}
	}
	if len(mapped) == 0 {
		return nil
	}
	slices.SortFunc(mapped, func(a, b timelineBeat) int {
		return cmp.Compare(a.tMs, b.tMs)
	})
	stride := 1
	if len(mapped) > maxMarkers {
		stride = (len(mapped) + maxMarkers - 1) / maxMarkers
	}
	var ops []domaineditor.EditOp
	for i := 0; i < len(mapped); i += stride {
		m := mapped[i]
		name := fmt.Sprintf("Beat %d", i+1)
		if m.isBar {
			name = fmt.Sprintf("Bar Beat %d", i+1)
		}
		mk := domaineditor.Marker{
			ID:     fmt.Sprintf("mk-beat-%s-%d", mediaID, m.tMs),
			TimeMs: m.tMs,
			Name:   name,
			Color:  "#F59E0B",
		}
		ops = append(ops, domaineditor.EditOp{
			Op:     domaineditor.OpAddMarker,
			Marker: &mk,
		})
	}
	return ops
}

func buildTranscriptCaptionOps(doc domaineditor.ProjectDocument, mediaID string, tr *domaineditor.MediaTranscriptAnalysis) []domaineditor.EditOp {
	if tr == nil {
		return nil
	}
	var placements []domaineditor.Clip
	seenLink := map[string]bool{}
	targetedClipIDs := map[string]bool{}
	// Prefer audio clips first so a linked V+A shot maps once cleanly.
	for _, passKind := range []domaineditor.TrackKind{domaineditor.TrackAudio, domaineditor.TrackVideo} {
		for _, track := range doc.Tracks {
			if track.Kind != passKind {
				continue
			}
			for _, cl := range track.Clips {
				if cl.MediaID != mediaID {
					continue
				}
				if cl.LinkID != "" {
					if seenLink[cl.LinkID] {
						continue
					}
					seenLink[cl.LinkID] = true
				}
				placements = append(placements, cl)
				targetedClipIDs[cl.ID] = true
			}
		}
	}

	var generated []domaineditor.CaptionBlock
	if len(placements) == 0 {
		for i, blk := range tr.Blocks {
			nb := blk
			if strings.TrimSpace(nb.ID) == "" {
				nb.ID = fmt.Sprintf("cap-%s-%d", mediaID, i+1)
			}
			nb.Words = slices.Clone(blk.Words)
			generated = append(generated, nb)
		}
	} else {
		seq := 0
		for _, cl := range placements {
			srcMin, srcMax, ok := clipSourceWindow(cl)
			if !ok {
				continue
			}
			for _, blk := range tr.Blocks {
				if blk.EndMs <= srcMin || blk.StartMs >= srcMax {
					continue
				}
				cs := maxInt64Editor(blk.StartMs, srcMin)
				ce := minInt64EditorPhase23(blk.EndMs, srcMax)
				if ce <= cs {
					continue
				}
				sMs, okS := mapSourceTimeToTimelineMs(cl, cs)
				eMs, okE := mapSourceTimeToTimelineMs(cl, ce)
				if !okS || !okE {
					continue
				}
				if eMs < sMs {
					sMs, eMs = eMs, sMs
				}
				if eMs <= sMs {
					continue
				}
				words := make([]domaineditor.CaptionWord, 0, len(blk.Words))
				for _, w := range blk.Words {
					if w.EndMs <= srcMin || w.StartMs >= srcMax {
						continue
					}
					wcs := maxInt64Editor(w.StartMs, srcMin)
					wce := minInt64EditorPhase23(w.EndMs, srcMax)
					ws, okWS := mapSourceTimeToTimelineMs(cl, wcs)
					we, okWE := mapSourceTimeToTimelineMs(cl, wce)
					if !okWS || !okWE {
						continue
					}
					if we < ws {
						ws, we = we, ws
					}
					ws = maxInt64Editor(ws, sMs)
					we = minInt64EditorPhase23(we, eMs)
					if we <= ws {
						we = minInt64EditorPhase23(eMs, ws+10)
					}
					if we <= ws {
						continue
					}
					words = append(words, domaineditor.CaptionWord{
						Text:    w.Text,
						StartMs: ws,
						EndMs:   we,
					})
				}
				if len(blk.Words) > 0 && len(words) == 0 {
					continue
				}
				slices.SortStableFunc(words, func(a, b domaineditor.CaptionWord) int {
					if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
						return c
					}
					return cmp.Compare(a.EndMs, b.EndMs)
				})
				blkText := blk.Text
				if len(words) > 0 && (cl.Reversed || len(words) < len(blk.Words)) {
					if joined := joinPhase23CaptionWords(words); joined != "" {
						blkText = joined
					}
				}
				seq++
				generated = append(generated, domaineditor.CaptionBlock{
					ID:      fmt.Sprintf("cap-%s-%d", cl.ID, seq),
					ClipID:  cl.ID,
					StartMs: sMs,
					EndMs:   eMs,
					Text:    blkText,
					Words:   words,
				})
			}
		}
	}

	var merged []domaineditor.CaptionBlock
	if doc.Captions != nil {
		for _, existing := range doc.Captions.Blocks {
			if existing.ClipID != "" && targetedClipIDs[existing.ClipID] {
				continue
			}
			if len(placements) == 0 && strings.HasPrefix(existing.ID, "cap-"+mediaID+"-") {
				continue
			}
			merged = append(merged, existing)
		}
	}
	merged = append(merged, generated...)
	slices.SortFunc(merged, func(a, b domaineditor.CaptionBlock) int {
		if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	enabled := true
	op := domaineditor.EditOp{
		Op:              domaineditor.OpUpdateCaptions,
		CaptionsEnabled: &enabled,
		CaptionBlocks:   merged,
	}
	if doc.Captions == nil {
		op.CaptionStyle = &domaineditor.CaptionStyle{
			FontSize:       42,
			Color:          "#FFFFFF",
			HighlightColor: "#FACC15",
			BgColor:        "#111827",
			PosY:           0.84,
		}
	}
	return []domaineditor.EditOp{op}
}

func resolveTimelineBeatsMs(ctx context.Context, projectDir string, doc domaineditor.ProjectDocument, audioMediaID, audioTrackID string) []int64 {
	binByID := make(map[string]domaineditor.MediaItem, len(doc.MediaBin))
	for _, it := range doc.MediaBin {
		binByID[it.ID] = it
	}
	loadMediaBeats := func(it domaineditor.MediaItem) []int64 {
		if it.BeatsPath == "" {
			return nil
		}
		b, err := readAnalysisJSON[domaineditor.MediaBeatsAnalysis](ctx, projectDir, it.BeatsPath)
		if err != nil || b == nil {
			return nil
		}
		return b.BeatsMs
	}

	var out []int64
	if audioMediaID != "" {
		item, ok := binByID[audioMediaID]
		if !ok {
			return nil
		}
		beats := loadMediaBeats(item)
		if len(beats) == 0 {
			return nil
		}
		placed := false
		for _, tr := range doc.Tracks {
			if audioTrackID != "" && tr.ID != audioTrackID {
				continue
			}
			for _, cl := range tr.Clips {
				if cl.MediaID != audioMediaID {
					continue
				}
				placed = true
				for _, b := range beats {
					if tMs, ok := mapSourceTimeToTimelineMs(cl, b); ok {
						out = append(out, tMs)
					}
				}
			}
		}
		if !placed {
			out = append(out, beats...)
		}
	} else {
		// Scan requested AudioTrackID or any audio track with analyzed items.
		for _, tr := range doc.Tracks {
			if audioTrackID != "" && tr.ID != audioTrackID {
				continue
			}
			if audioTrackID == "" && tr.Kind != domaineditor.TrackAudio {
				continue
			}
			for _, cl := range tr.Clips {
				if cl.MediaID == "" {
					continue
				}
				it, ok := binByID[cl.MediaID]
				if !ok || it.BeatsPath == "" {
					continue
				}
				for _, b := range loadMediaBeats(it) {
					if tMs, ok := mapSourceTimeToTimelineMs(cl, b); ok {
						out = append(out, tMs)
					}
				}
			}
			if len(out) > 0 {
				break
			}
		}
	}

	if len(out) == 0 && audioMediaID == "" && audioTrackID == "" {
		// Fallback to Beat markers on the sequence or first analyzed MediaBin audio item.
		for _, mk := range doc.Markers {
			if strings.HasPrefix(mk.ID, "mk-beat-") || strings.HasPrefix(mk.Name, "Beat ") || strings.HasPrefix(mk.Name, "Bar Beat ") {
				out = append(out, mk.TimeMs)
			}
		}
		if len(out) == 0 {
			for _, it := range doc.MediaBin {
				if it.BeatsPath != "" {
					out = append(out, loadMediaBeats(it)...)
					if len(out) > 0 {
						break
					}
				}
			}
		}
	}

	slices.Sort(out)
	return slices.Compact(out)
}

func collectCutToBeatTargetClips(doc domaineditor.ProjectDocument, targetTrackID string, clipIDs []string) ([]domaineditor.Clip, error) {
	var clips []domaineditor.Clip
	if len(clipIDs) > 0 {
		seen := map[string]bool{}
		for _, rawID := range clipIDs {
			cid := strings.TrimSpace(rawID)
			if cid == "" || seen[cid] {
				continue
			}
			seen[cid] = true
			cl, ok := findDocClipByID(doc, cid)
			if !ok {
				return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", cid)).WithMsg("errors.editor.clip_not_found", nil)
			}
			clips = append(clips, cl)
		}
	} else {
		tid := targetTrackID
		for _, tr := range doc.Tracks {
			if tid != "" {
				if tr.ID == tid {
					clips = append(clips, tr.Clips...)
					break
				}
			} else if tr.Kind == domaineditor.TrackVideo {
				clips = append(clips, tr.Clips...)
				break
			}
		}
	}
	slices.SortFunc(clips, func(a, b domaineditor.Clip) int {
		if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return clips, nil
}

func minInt64EditorPhase23(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func absInt64Phase23(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func clipSourceWindow(cl domaineditor.Clip) (int64, int64, bool) {
	if cl.Freeze || cl.DurationMs <= 0 {
		return 0, 0, false
	}
	a := domaineditor.SpeedRampSourceOffsetMs(cl, 0)
	b := domaineditor.SpeedRampSourceOffsetMs(cl, cl.DurationMs)
	if a > b {
		a, b = b, a
	}
	if b <= a {
		return 0, 0, false
	}
	return a, b, true
}

// mapSourceTimeToTimelineMs maps a source media timestamp srcMs into sequence timeline ms on cl
// by inverting SpeedRampSourceOffsetMs via binary search.
func mapSourceTimeToTimelineMs(cl domaineditor.Clip, srcMs int64) (int64, bool) {
	srcMin, srcMax, ok := clipSourceWindow(cl)
	if !ok || srcMs < srcMin || srcMs > srcMax {
		return 0, false
	}
	lo := int64(0)
	hi := cl.DurationMs
	if !cl.Reversed {
		for lo < hi {
			mid := lo + (hi-lo)/2
			if domaineditor.SpeedRampSourceOffsetMs(cl, mid) < srcMs {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
	} else {
		for lo < hi {
			mid := lo + (hi-lo)/2
			if domaineditor.SpeedRampSourceOffsetMs(cl, mid) > srcMs {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
	}
	bestT := lo
	if lo > 0 {
		dBest := absInt64Phase23(domaineditor.SpeedRampSourceOffsetMs(cl, bestT) - srcMs)
		dPrev := absInt64Phase23(domaineditor.SpeedRampSourceOffsetMs(cl, lo-1) - srcMs)
		if dPrev < dBest {
			bestT = lo - 1
		}
	}
	return cl.StartMs + bestT, true
}

func maxTimelineDurForSource(cl domaineditor.Clip, desiredDur int64) int64 {
	if cl.Freeze || (cl.Kind != domaineditor.ClipVideo && cl.Kind != domaineditor.ClipAudio) {
		return desiredDur
	}
	if cl.SourceDurMs <= 0 && !cl.Reversed {
		return desiredDur
	}
	spanAt := func(d int64) int64 {
		probe := cl
		probe.SourceStartMs = 0
		probe.DurationMs = d
		probe.Reversed = false
		return domaineditor.SpeedRampSourceOffsetMs(probe, d)
	}
	srcStartAt := func(d int64) int64 {
		if !cl.Reversed {
			return cl.SourceStartMs
		}
		if d <= cl.DurationMs {
			return domaineditor.SpeedRampSourceOffsetMs(cl, d)
		}
		tailSpd := domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, 0.0)
		return cl.SourceStartMs - int64(math.Round(float64(d-cl.DurationMs)*tailSpd))
	}
	fits := func(d int64) bool {
		s := srcStartAt(d)
		if s < 0 {
			return false
		}
		if cl.SourceDurMs > 0 && s+spanAt(d) > cl.SourceDurMs {
			return false
		}
		return true
	}
	if fits(desiredDur) {
		return desiredDur
	}
	lo, hi := int64(1), desiredDur
	best := int64(0)
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if fits(mid) {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

func joinPhase23CaptionWords(words []domaineditor.CaptionWord) string {
	parts := make([]string, 0, len(words))
	for _, w := range words {
		if t := strings.TrimSpace(w.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}
