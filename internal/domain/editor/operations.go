package editor

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"

	"app/internal/apperr"
)

func newID(prefix string) string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return prefix + "-" + hex.EncodeToString(raw[:])
}

func findTrackIdx(doc *ProjectDocument, trackID string) int {
	for i := range doc.Tracks {
		if doc.Tracks[i].ID == trackID {
			return i
		}
	}
	return -1
}

func findClipLocation(doc *ProjectDocument, clipID string) (trackIdx, clipIdx int, ok bool) {
	for ti := range doc.Tracks {
		for ci := range doc.Tracks[ti].Clips {
			if doc.Tracks[ti].Clips[ci].ID == clipID {
				return ti, ci, true
			}
		}
	}
	return -1, -1, false
}

func findLinkedLocations(doc *ProjectDocument, linkID, excludeClipID string) [][2]int {
	if linkID == "" {
		return nil
	}
	var matches [][2]int
	for ti := range doc.Tracks {
		for ci := range doc.Tracks[ti].Clips {
			cl := doc.Tracks[ti].Clips[ci]
			if cl.LinkID == linkID && cl.ID != excludeClipID {
				matches = append(matches, [2]int{ti, ci})
			}
		}
	}
	return matches
}

func firstUnlockedTrackIdx(doc *ProjectDocument, kind TrackKind) int {
	for i := range doc.Tracks {
		if doc.Tracks[i].Kind == kind && !doc.Tracks[i].Locked {
			return i
		}
	}
	return -1
}

func ensureUnlockedAudioTrack(doc *ProjectDocument) (int, error) {
	if idx := firstUnlockedTrackIdx(doc, TrackAudio); idx >= 0 {
		return idx, nil
	}
	hasAudioTrack := false
	for _, tr := range doc.Tracks {
		if tr.Kind == TrackAudio {
			hasAudioTrack = true
			break
		}
	}
	if hasAudioTrack {
		return -1, apperr.Validation("all audio tracks are locked").
			WithMsg("errors.editor.track_locked", nil)
	}
	id := nextTrackID(doc, TrackAudio)
	name := nextTrackName(doc, TrackAudio)
	doc.Tracks = append(doc.Tracks, Track{ID: id, Kind: TrackAudio, Name: name, Clips: []Clip{}})
	return len(doc.Tracks) - 1, nil
}

func nextTrackID(doc *ProjectDocument, kind TrackKind) string {
	prefix := "v"
	if kind == TrackAudio {
		prefix = "a"
	}
	used := make(map[string]bool, len(doc.Tracks))
	for _, tr := range doc.Tracks {
		used[tr.ID] = true
	}
	for n := 1; ; n++ {
		cand := fmt.Sprintf("%s%d", prefix, n)
		if !used[cand] {
			return cand
		}
	}
}

func nextTrackName(doc *ProjectDocument, kind TrackKind) string {
	base := "Video"
	if kind == TrackAudio {
		base = "Audio"
	}
	count := 0
	for _, tr := range doc.Tracks {
		if tr.Kind == kind {
			count++
		}
	}
	return fmt.Sprintf("%s %d", base, count+1)
}

func uniqueClipID(doc *ProjectDocument, candidate string) string {
	used := make(map[string]bool)
	for _, tr := range doc.Tracks {
		for _, cl := range tr.Clips {
			used[cl.ID] = true
		}
	}
	base := strings.TrimSpace(candidate)
	if base == "" {
		for {
			cand := newID("clip")
			if !used[cand] {
				return cand
			}
		}
	}
	if !used[base] {
		return base
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s-%d", base, n)
		if !used[cand] {
			return cand
		}
	}
}

func shouldAffectLinked(op EditOp) bool {
	if op.Unlink {
		return false
	}
	if op.KeepLinked != nil && !*op.KeepLinked {
		return false
	}
	return true
}

func cloneSpeedRamp(sr *SpeedRamp) *SpeedRamp {
	if sr == nil {
		return nil
	}
	cp := *sr
	cp.Points = slices.Clone(sr.Points)
	return &cp
}

func findMediaItemForClip(doc *ProjectDocument, cl Clip) (MediaItem, bool) {
	if cl.MediaID != "" {
		for _, m := range doc.MediaBin {
			if m.ID == cl.MediaID {
				return m, true
			}
		}
	}
	if cl.AssetID != "" {
		for _, m := range doc.MediaBin {
			if m.AssetID == cl.AssetID {
				return m, true
			}
		}
	}
	if cl.MediaPath != "" {
		for _, m := range doc.MediaBin {
			if m.MediaPath == cl.MediaPath {
				return m, true
			}
		}
	}
	return MediaItem{}, false
}

func buildLinkedAudioClip(doc *ProjectDocument, trackID string, src Clip, linkID string) Clip {
	return Clip{
		ID:            uniqueClipID(doc, src.ID+"-aud"),
		TrackID:       trackID,
		Kind:          ClipAudio,
		MediaID:       src.MediaID,
		AssetID:       src.AssetID,
		MediaPath:     src.MediaPath,
		ShotID:        src.ShotID,
		Name:          src.Name,
		StartMs:       src.StartMs,
		DurationMs:    src.DurationMs,
		SourceStartMs: src.SourceStartMs,
		SourceDurMs:   src.SourceDurMs,
		LinkID:        linkID,
		GainDB:        src.GainDB,
		Freeze:        src.Freeze,
		Reversed:      src.Reversed,
		Speed:         cloneFloat64Ptr(src.Speed),
		SpeedRamp:     cloneSpeedRamp(src.SpeedRamp),
		FadeInMs:      src.FadeInMs,
		FadeOutMs:     src.FadeOutMs,
		FadeInCurve:   src.FadeInCurve,
		FadeOutCurve:  src.FadeOutCurve,
	}
}

func sourceSpanForDuration(cl Clip, durMs int64) int64 {
	if durMs <= 0 || cl.Freeze || (cl.Kind != ClipVideo && cl.Kind != ClipAudio) {
		return 0
	}
	probe := cl
	probe.SourceStartMs = 0
	probe.DurationMs = durMs
	probe.Reversed = false
	return SpeedRampSourceOffsetMs(probe, durMs)
}

func clampClipDurationToSource(cl Clip) int64 {
	if cl.SourceDurMs <= 0 || cl.Freeze || (cl.Kind != ClipVideo && cl.Kind != ClipAudio) {
		return cl.DurationMs
	}
	avail := cl.SourceDurMs - cl.SourceStartMs
	if avail <= 0 {
		return 0
	}
	if sourceSpanForDuration(cl, cl.DurationMs) <= avail {
		return cl.DurationMs
	}
	lo, hi := int64(1), cl.DurationMs
	best := int64(0)
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if sourceSpanForDuration(cl, mid) <= avail {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

func trimClipSourceStart(cl Clip, newStart, newDur int64) int64 {
	if cl.Freeze || (cl.Kind != ClipVideo && cl.Kind != ClipAudio) {
		return cl.SourceStartMs
	}
	oldStart := cl.StartMs
	oldEnd := cl.StartMs + cl.DurationMs
	newEnd := newStart + newDur
	if !cl.Reversed {
		deltaStart := newStart - oldStart
		if deltaStart == 0 {
			return cl.SourceStartMs
		}
		if deltaStart > 0 && deltaStart <= cl.DurationMs {
			return SpeedRampSourceOffsetMs(cl, deltaStart)
		}
		if deltaStart > cl.DurationMs {
			endSrc := SpeedRampSourceOffsetMs(cl, cl.DurationMs)
			tailSpd := EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, 1.0)
			return endSrc + int64(math.Round(float64(deltaStart-cl.DurationMs)*tailSpd))
		}
		headSpd := EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, 0.0)
		return cl.SourceStartMs - int64(math.Round(float64(-deltaStart)*headSpd))
	}

	deltaEnd := newEnd - oldEnd
	if deltaEnd == 0 {
		return cl.SourceStartMs
	}
	if deltaEnd < 0 {
		offset := newEnd - oldStart
		if offset >= 0 && offset <= cl.DurationMs {
			return SpeedRampSourceOffsetMs(cl, offset)
		}
		startSrc := SpeedRampSourceOffsetMs(cl, 0)
		headSpd := EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, 1.0)
		return startSrc + int64(math.Round(float64(-offset)*headSpd))
	}
	tailSpd := EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, 0.0)
	return cl.SourceStartMs - int64(math.Round(float64(deltaEnd)*tailSpd))
}

func closeTrackGaps(doc *ProjectDocument, trackIdx int, recordAffected func(...string)) {
	var cursor int64
	for ci := range doc.Tracks[trackIdx].Clips {
		cl := &doc.Tracks[trackIdx].Clips[ci]
		oldStart := cl.StartMs
		if oldStart != cursor {
			cl.StartMs = cursor
			recordAffected(cl.ID)
			shiftCaptionsForClip(doc, cl.ID, cursor-oldStart)
		}
		cursor += cl.DurationMs
	}
}

// insertWithRipple places newClip onto tr without overwriting neighboring clips:
// it shifts downstream clips (ex.StartMs >= downstreamFromMs) by rippleShiftMs,
// places newClip so it wins tie-breaks at its StartMs, and pushes any overlapping
// neighbors cleanly to the right so track clips remain strictly non-overlapping.
func insertWithRipple(
	doc *ProjectDocument,
	trackIdx int,
	newClip Clip,
	downstreamFromMs int64,
	rippleShiftMs int64,
	recordAffected func(...string),
) {
	tr := &doc.Tracks[trackIdx]
	newClip.TrackID = tr.ID
	if newClip.ID == "" {
		newClip.ID = uniqueClipID(doc, "")
	}

	updated := make([]Clip, 0, len(tr.Clips)+1)
	for _, ex := range tr.Clips {
		if ex.ID == newClip.ID {
			continue
		}
		moved := cloneClip(ex)
		if rippleShiftMs != 0 && moved.StartMs >= downstreamFromMs {
			oldS := moved.StartMs
			nextS := max(0, oldS+rippleShiftMs)
			if nextS != oldS {
				moved.StartMs = nextS
				shiftCaptionsForClip(doc, moved.ID, nextS-oldS)
				recordAffected(moved.ID)
			}
		}
		updated = append(updated, moved)
	}
	updated = append(updated, newClip)
	recordAffected(newClip.ID)

	slices.SortStableFunc(updated, func(a, b Clip) int {
		if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
			return c
		}
		if a.ID == newClip.ID && b.ID != newClip.ID {
			return -1
		}
		if b.ID == newClip.ID && a.ID != newClip.ID {
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})

	for i := 1; i < len(updated); i++ {
		prevEnd := updated[i-1].StartMs + updated[i-1].DurationMs
		if updated[i].StartMs < prevEnd {
			pushDelta := prevEnd - updated[i].StartMs
			updated[i].StartMs = prevEnd
			shiftCaptionsForClip(doc, updated[i].ID, pushDelta)
			recordAffected(updated[i].ID)
		}
	}

	tr.Clips = updated
}

// insertWithOverwrite places newClip onto tr, trimming or splitting any existing overlapping clips
// across all 4 occlusion cases (full cover, left overlap, right overlap, interior split).
// Returns the IDs of all newly added or modified clips.
func insertWithOverwrite(doc *ProjectDocument, trackIdx int, newClip Clip) []string {
	tr := &doc.Tracks[trackIdx]
	newClip.TrackID = tr.ID
	if newClip.ID == "" {
		newClip.ID = uniqueClipID(doc, "")
	}
	newStart := newClip.StartMs
	newEnd := newClip.StartMs + newClip.DurationMs

	affected := []string{newClip.ID}
	updated := make([]Clip, 0, len(tr.Clips)+2)

	for _, ex := range tr.Clips {
		if ex.ID == newClip.ID {
			continue
		}
		exStart := ex.StartMs
		exEnd := ex.StartMs + ex.DurationMs
		// No overlap: keep intact.
		if exEnd <= newStart || exStart >= newEnd {
			updated = append(updated, ex)
			continue
		}
		// Case 1: New clip completely covers existing clip -> remove existing.
		if newStart <= exStart && newEnd >= exEnd {
			removeCaptionsForDeletedClips(doc, map[string]bool{ex.ID: true})
			continue
		}
		// Case 2: New clip cuts the middle out of existing clip -> split into left + right pieces.
		if exStart < newStart && exEnd > newEnd {
			left := cloneClip(ex)
			left.DurationMs = newStart - exStart
			right := cloneClip(ex)
			right.ID = uniqueClipID(doc, ex.ID+"-r")
			right.StartMs = newEnd
			right.DurationMs = exEnd - newEnd
			if !ex.Freeze && (ex.Kind == ClipVideo || ex.Kind == ClipAudio) {
				if ex.Reversed {
					left.SourceStartMs = SpeedRampSourceOffsetMs(ex, newStart-exStart)
					right.SourceStartMs = ex.SourceStartMs
				} else {
					right.SourceStartMs = SpeedRampSourceOffsetMs(ex, newEnd-exStart)
				}
			}
			// Splitting an existing clip breaks link on the newly minted right tail so V/A remain consistent.
			right.LinkID = ""
			right.TransitionIn = nil
			sliceEffects(&left, ex, 0, left.DurationMs)
			left.Keyframes = ShiftKeyframesForTrim(ex.Keyframes, 0, left.DurationMs)
			sliceEffects(&right, ex, newEnd-exStart, right.DurationMs)
			right.Keyframes = ShiftKeyframesForTrim(ex.Keyframes, newEnd-exStart, right.DurationMs)
			updated = append(updated, left, right)
			affected = append(affected, left.ID, right.ID)
			splitCaptionsForClip(doc, ex.ID, right.ID, newStart)
			clampCaptionsForClip(doc, ex.ID, left.StartMs, left.StartMs+left.DurationMs)
			clampCaptionsForClip(doc, right.ID, right.StartMs, right.StartMs+right.DurationMs)
			continue
		}
		// Case 3: New clip overlaps the right tail of existing clip -> trim existing end.
		if exStart < newStart && exEnd > newStart {
			left := cloneClip(ex)
			left.DurationMs = newStart - exStart
			if !ex.Freeze && (ex.Kind == ClipVideo || ex.Kind == ClipAudio) && ex.Reversed {
				left.SourceStartMs = SpeedRampSourceOffsetMs(ex, newStart-exStart)
			}
			sliceEffects(&left, ex, 0, left.DurationMs)
			left.Keyframes = ShiftKeyframesForTrim(ex.Keyframes, 0, left.DurationMs)
			updated = append(updated, left)
			affected = append(affected, left.ID)
			clampCaptionsForClip(doc, left.ID, left.StartMs, left.StartMs+left.DurationMs)
			continue
		}
		// Case 4: New clip overlaps the left head of existing clip -> trim existing start.
		if exStart >= newStart && exEnd > newEnd {
			right := cloneClip(ex)
			trimLeft := newEnd - exStart
			right.StartMs = newEnd
			right.DurationMs = exEnd - newEnd
			if !ex.Freeze && (ex.Kind == ClipVideo || ex.Kind == ClipAudio) && !ex.Reversed {
				right.SourceStartMs = SpeedRampSourceOffsetMs(ex, trimLeft)
			}
			sliceEffects(&right, ex, newEnd-exStart, right.DurationMs)
			right.Keyframes = ShiftKeyframesForTrim(ex.Keyframes, trimLeft, right.DurationMs)
			updated = append(updated, right)
			affected = append(affected, right.ID)
			clampCaptionsForClip(doc, right.ID, right.StartMs, right.StartMs+right.DurationMs)
		}
	}

	updated = append(updated, newClip)
	slices.SortStableFunc(updated, func(a, b Clip) int {
		if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	tr.Clips = updated
	return affected
}

func validateSourceBounds(cl Clip, newSourceStart, newDur int64) error {
	if newSourceStart < 0 {
		return apperr.Validation(fmt.Sprintf("clip %q source_start_ms must be >= 0", cl.ID)).
			WithMsg("errors.editor.invalid_trim", nil)
	}
	if newDur <= 0 {
		return apperr.Validation(fmt.Sprintf("clip %q duration_ms must be > 0", cl.ID)).
			WithMsg("errors.editor.invalid_trim", nil)
	}
	if cl.SourceDurMs > 0 && !cl.Freeze && (cl.Kind == ClipVideo || cl.Kind == ClipAudio) {
		needed := sourceSpanForDuration(cl, newDur)
		if newSourceStart+needed > cl.SourceDurMs {
			return apperr.Validation(fmt.Sprintf("clip %q trim exceeds source duration (%dms)", cl.ID, cl.SourceDurMs)).
				WithMsg("errors.editor.trim_exceeds_source", nil)
		}
	}
	return nil
}

// ApplyOps validates and applies a sequence of atomic NLE operations to doc.
// On success, doc is mutated in place, normalized, and the deduplicated list of affected clip IDs is returned.
// On error, doc remains unchanged.
func ApplyOps(doc *ProjectDocument, ops []EditOp, maxDim int) ([]string, error) {
	if doc == nil {
		return nil, apperr.Validation("editor project document is required").
			WithMsg("errors.editor.invalid_document", nil)
	}
	if len(ops) == 0 {
		return nil, apperr.Validation("at least one operation is required").
			WithMsg("errors.editor.invalid_operation", nil)
	}

	work := CloneDocument(*doc)
	affectedSet := make(map[string]bool)
	var affected []string
	recordAffected := func(ids ...string) {
		for _, id := range ids {
			if id != "" && !affectedSet[id] {
				affectedSet[id] = true
				affected = append(affected, id)
			}
		}
	}

	for _, op := range ops {
		if !op.Op.Valid() {
			return nil, apperr.Validation(fmt.Sprintf("unsupported editor operation %q", op.Op)).
				WithMsg("errors.editor.invalid_operation", nil)
		}

		switch op.Op {
		case OpAddClip:
			toAdd := slices.Clone(op.Clips)
			if op.Clip != nil {
				toAdd = append(toAdd, *op.Clip)
			}
			if len(toAdd) == 0 {
				return nil, apperr.Validation("add_clip requires clip or clips payload").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			for _, rawClip := range toAdd {
				cl := cloneClip(rawClip)
				cl.ID = uniqueClipID(&work, cl.ID)
				if cl.Kind == "" {
					return nil, apperr.Validation("clip kind is required").
						WithMsg("errors.editor.kind_mismatch", nil)
				}
				targetTrackID := strings.TrimSpace(op.TrackID)
				if targetTrackID == "" {
					targetTrackID = strings.TrimSpace(cl.TrackID)
				}
				var ti int
				if targetTrackID != "" {
					ti = findTrackIdx(&work, targetTrackID)
					if ti < 0 {
						return nil, apperr.NotFound(fmt.Sprintf("track %q not found", targetTrackID)).
							WithMsg("errors.editor.track_not_found", nil)
					}
					if work.Tracks[ti].Locked {
						return nil, apperr.Validation(fmt.Sprintf("track %q is locked", work.Tracks[ti].ID)).
							WithMsg("errors.editor.track_locked", nil)
					}
					if !trackAllowsClip(work.Tracks[ti].Kind, cl.Kind) {
						return nil, apperr.Validation(fmt.Sprintf("clip kind %q is not allowed on %q track %q", cl.Kind, work.Tracks[ti].Kind, work.Tracks[ti].ID)).
							WithMsg("errors.editor.kind_mismatch", nil)
					}
				} else {
					wantTrackKind := TrackVideo
					if cl.Kind == ClipAudio {
						wantTrackKind = TrackAudio
					}
					ti = firstUnlockedTrackIdx(&work, wantTrackKind)
					if ti < 0 {
						if wantTrackKind == TrackAudio {
							var err error
							ti, err = ensureUnlockedAudioTrack(&work)
							if err != nil {
								return nil, err
							}
						} else {
							return nil, apperr.Validation("no unlocked video track available").
								WithMsg("errors.editor.track_locked", nil)
						}
					}
				}

				shouldCreateLinkedAudio := op.LinkedAudio && cl.Kind == ClipVideo && (cl.MediaPath != "" || cl.AssetID != "" || cl.MediaID != "")
				if shouldCreateLinkedAudio {
					if item, found := findMediaItemForClip(&work, cl); found && !item.HasAudio {
						shouldCreateLinkedAudio = false
					}
				}
				if shouldCreateLinkedAudio {
					linkID := cl.LinkID
					if linkID == "" {
						linkID = newID("link")
						cl.LinkID = linkID
					}
					ati, err := ensureUnlockedAudioTrack(&work)
					if err != nil {
						return nil, err
					}
					// Keep embedded video audio muted when paired with an explicit linked audio track.
					cl.Muted = true
					audioClip := buildLinkedAudioClip(&work, work.Tracks[ati].ID, cl, linkID)
					recordAffected(insertWithOverwrite(&work, ti, cl)...)
					recordAffected(insertWithOverwrite(&work, ati, audioClip)...)
				} else {
					recordAffected(insertWithOverwrite(&work, ti, cl)...)
				}
			}

		case OpMoveClip:
			clipID := strings.TrimSpace(op.ClipID)
			ti, ci, ok := findClipLocation(&work, clipID)
			if !ok {
				return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", clipID)).
					WithMsg("errors.editor.clip_not_found", nil)
			}
			if work.Tracks[ti].Locked {
				return nil, apperr.Validation(fmt.Sprintf("track %q is locked", work.Tracks[ti].ID)).
					WithMsg("errors.editor.track_locked", nil)
			}
			cl := cloneClip(work.Tracks[ti].Clips[ci])
			oldStart := cl.StartMs
			newStart := oldStart + op.DeltaMs
			if op.StartMs != nil {
				newStart = *op.StartMs
			}
			if newStart < 0 {
				return nil, apperr.Validation("moved clip start_ms cannot be negative").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			delta := newStart - oldStart

			destTrackIdx := ti
			if dstID := strings.TrimSpace(op.TargetTrackID); dstID != "" && dstID != work.Tracks[ti].ID {
				destTrackIdx = findTrackIdx(&work, dstID)
				if destTrackIdx < 0 {
					return nil, apperr.NotFound(fmt.Sprintf("target track %q not found", dstID)).
						WithMsg("errors.editor.track_not_found", nil)
				}
				if work.Tracks[destTrackIdx].Locked {
					return nil, apperr.Validation(fmt.Sprintf("target track %q is locked", dstID)).
						WithMsg("errors.editor.track_locked", nil)
				}
				if !trackAllowsClip(work.Tracks[destTrackIdx].Kind, cl.Kind) {
					return nil, apperr.Validation(fmt.Sprintf("clip kind %q is not allowed on %q track %q", cl.Kind, work.Tracks[destTrackIdx].Kind, dstID)).
						WithMsg("errors.editor.kind_mismatch", nil)
				}
			}

			var linkedUpdates []struct {
				trackIdx int
				clip     Clip
			}
			if shouldAffectLinked(op) && cl.LinkID != "" {
				for _, loc := range findLinkedLocations(&work, cl.LinkID, cl.ID) {
					lti, lci := loc[0], loc[1]
					if work.Tracks[lti].Locked {
						return nil, apperr.Validation(fmt.Sprintf("linked clip track %q is locked", work.Tracks[lti].ID)).
							WithMsg("errors.editor.track_locked", nil)
					}
					partner := cloneClip(work.Tracks[lti].Clips[lci])
					if partner.StartMs+delta < 0 {
						return nil, apperr.Validation("linked clip start_ms cannot become negative").
							WithMsg("errors.editor.invalid_operation", nil)
					}
					partner.StartMs += delta
					linkedUpdates = append(linkedUpdates, struct {
						trackIdx int
						clip     Clip
					}{trackIdx: lti, clip: partner})
				}
			}
			if op.Unlink {
				cl.LinkID = ""
			}

			oldDur := cl.DurationMs
			work.Tracks[ti].Clips = slices.Delete(work.Tracks[ti].Clips, ci, ci+1)
			cl.StartMs = newStart
			if op.Ripple {
				if destTrackIdx == ti {
					insertWithRipple(&work, destTrackIdx, cl, oldStart+oldDur, delta, recordAffected)
				} else {
					// Pull downstream clips on the origin track left to close the hole, and ripple-push on destination track without overwriting.
					for k := range work.Tracks[ti].Clips {
						ex := &work.Tracks[ti].Clips[k]
						if ex.StartMs >= oldStart+oldDur {
							oldS := ex.StartMs
							nextS := max(0, oldS-oldDur)
							if nextS != oldS {
								ex.StartMs = nextS
								shiftCaptionsForClip(&work, ex.ID, nextS-oldS)
								recordAffected(ex.ID)
							}
						}
					}
					insertWithRipple(&work, destTrackIdx, cl, newStart, cl.DurationMs, recordAffected)
				}
			} else {
				recordAffected(insertWithOverwrite(&work, destTrackIdx, cl)...)
			}
			shiftCaptionsForClip(&work, cl.ID, delta)

			for _, lu := range linkedUpdates {
				_, curLci, found := findClipLocation(&work, lu.clip.ID)
				oldPartnerStart := lu.clip.StartMs - delta
				if found {
					oldPartnerStart = work.Tracks[lu.trackIdx].Clips[curLci].StartMs
					work.Tracks[lu.trackIdx].Clips = slices.Delete(work.Tracks[lu.trackIdx].Clips, curLci, curLci+1)
				}
				if op.Ripple {
					insertWithRipple(&work, lu.trackIdx, lu.clip, oldPartnerStart+lu.clip.DurationMs, delta, recordAffected)
				} else {
					recordAffected(insertWithOverwrite(&work, lu.trackIdx, lu.clip)...)
				}
				shiftCaptionsForClip(&work, lu.clip.ID, delta)
			}

		case OpTrimClip:
			clipID := strings.TrimSpace(op.ClipID)
			ti, ci, ok := findClipLocation(&work, clipID)
			if !ok {
				return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", clipID)).
					WithMsg("errors.editor.clip_not_found", nil)
			}
			if work.Tracks[ti].Locked {
				return nil, apperr.Validation(fmt.Sprintf("track %q is locked", work.Tracks[ti].ID)).
					WithMsg("errors.editor.track_locked", nil)
			}
			cl := cloneClip(work.Tracks[ti].Clips[ci])
			oldStart := cl.StartMs
			oldDur := cl.DurationMs
			oldSrcStart := cl.SourceStartMs

			newStart := oldStart
			if op.StartMs != nil {
				newStart = *op.StartMs
			}
			if newStart < 0 {
				return nil, apperr.Validation("trim start_ms cannot be negative").
					WithMsg("errors.editor.invalid_trim", nil)
			}
			newDur := oldDur
			if op.DurationMs != nil {
				newDur = *op.DurationMs
			} else if op.StartMs != nil {
				newDur = (oldStart + oldDur) - newStart
			}
			newSrcStart := oldSrcStart
			if op.SourceStartMs != nil {
				newSrcStart = *op.SourceStartMs
			} else {
				newSrcStart = trimClipSourceStart(cl, newStart, newDur)
			}
			sliceEffects(&cl, cl, newStart-oldStart, newDur)
			if err := validateSourceBounds(cl, newSrcStart, newDur); err != nil {
				return nil, err
			}

			var linkedUpdates []struct {
				trackIdx int
				clip     Clip
			}
			if shouldAffectLinked(op) && cl.LinkID != "" {
				startDelta := newStart - oldStart
				durDelta := newDur - oldDur
				srcDelta := newSrcStart - oldSrcStart
				for _, loc := range findLinkedLocations(&work, cl.LinkID, cl.ID) {
					lti, lci := loc[0], loc[1]
					if work.Tracks[lti].Locked {
						return nil, apperr.Validation(fmt.Sprintf("linked clip track %q is locked", work.Tracks[lti].ID)).
							WithMsg("errors.editor.track_locked", nil)
					}
					partner := cloneClip(work.Tracks[lti].Clips[lci])
					pStart := partner.StartMs + startDelta
					pDur := partner.DurationMs + durDelta
					pSrc := partner.SourceStartMs
					if op.SourceStartMs != nil {
						if !partner.Freeze && (partner.Kind == ClipVideo || partner.Kind == ClipAudio) {
							pSrc = partner.SourceStartMs + srcDelta
						}
					} else {
						pSrc = trimClipSourceStart(partner, pStart, pDur)
					}
					if pStart < 0 {
						return nil, apperr.Validation("linked clip start_ms cannot become negative").
							WithMsg("errors.editor.invalid_trim", nil)
					}
					sliceEffects(&partner, partner, startDelta, pDur)
					if err := validateSourceBounds(partner, pSrc, pDur); err != nil {
						return nil, err
					}
					partner.StartMs = pStart
					partner.DurationMs = pDur
					partner.SourceStartMs = pSrc
					partner.Keyframes = ShiftKeyframesForTrim(partner.Keyframes, startDelta, pDur)
					linkedUpdates = append(linkedUpdates, struct {
						trackIdx int
						clip     Clip
					}{trackIdx: lti, clip: partner})
				}
			}
			if op.Unlink {
				cl.LinkID = ""
			}
			cl.Keyframes = ShiftKeyframesForTrim(cl.Keyframes, newStart-oldStart, newDur)

			if op.Ripple {
				trimmedStart := newStart
				if op.StartMs != nil && newStart > oldStart && newDur < oldDur {
					// Head shorten in sticky/ripple mode keeps clip head anchored and pulls trailing clips left.
					trimmedStart = oldStart
				}
				oldEnd := oldStart + oldDur
				endDelta := (trimmedStart + newDur) - oldEnd
				work.Tracks[ti].Clips = slices.Delete(work.Tracks[ti].Clips, ci, ci+1)
				cl.StartMs = trimmedStart
				cl.DurationMs = newDur
				cl.SourceStartMs = newSrcStart
				insertWithRipple(&work, ti, cl, oldEnd, endDelta, recordAffected)
				if trimmedStart != newStart {
					clampCaptionsForClip(&work, cl.ID, newStart, newStart+newDur)
					shiftCaptionsForClip(&work, cl.ID, trimmedStart-newStart)
				}
				clampCaptionsForClip(&work, cl.ID, cl.StartMs, cl.StartMs+cl.DurationMs)

				for _, lu := range linkedUpdates {
					_, curLci, found := findClipLocation(&work, lu.clip.ID)
					pOldStart := lu.clip.StartMs
					pOldDur := lu.clip.DurationMs
					if found {
						pOldStart = work.Tracks[lu.trackIdx].Clips[curLci].StartMs
						pOldDur = work.Tracks[lu.trackIdx].Clips[curLci].DurationMs
						work.Tracks[lu.trackIdx].Clips = slices.Delete(work.Tracks[lu.trackIdx].Clips, curLci, curLci+1)
					}
					beforeRipple := lu.clip.StartMs
					if op.StartMs != nil && lu.clip.StartMs > pOldStart && lu.clip.DurationMs < pOldDur {
						lu.clip.StartMs = pOldStart
					}
					pOldEnd := pOldStart + pOldDur
					pEndDelta := (lu.clip.StartMs + lu.clip.DurationMs) - pOldEnd
					insertWithRipple(&work, lu.trackIdx, lu.clip, pOldEnd, pEndDelta, recordAffected)
					if lu.clip.StartMs != beforeRipple {
						clampCaptionsForClip(&work, lu.clip.ID, beforeRipple, beforeRipple+lu.clip.DurationMs)
						shiftCaptionsForClip(&work, lu.clip.ID, lu.clip.StartMs-beforeRipple)
					}
					clampCaptionsForClip(&work, lu.clip.ID, lu.clip.StartMs, lu.clip.StartMs+lu.clip.DurationMs)
				}
			} else {
				work.Tracks[ti].Clips = slices.Delete(work.Tracks[ti].Clips, ci, ci+1)
				cl.StartMs = newStart
				cl.DurationMs = newDur
				cl.SourceStartMs = newSrcStart
				recordAffected(insertWithOverwrite(&work, ti, cl)...)
				clampCaptionsForClip(&work, cl.ID, cl.StartMs, cl.StartMs+cl.DurationMs)

				for _, lu := range linkedUpdates {
					_, curLci, found := findClipLocation(&work, lu.clip.ID)
					if found {
						work.Tracks[lu.trackIdx].Clips = slices.Delete(work.Tracks[lu.trackIdx].Clips, curLci, curLci+1)
					}
					recordAffected(insertWithOverwrite(&work, lu.trackIdx, lu.clip)...)
					clampCaptionsForClip(&work, lu.clip.ID, lu.clip.StartMs, lu.clip.StartMs+lu.clip.DurationMs)
				}
			}

		case OpSplitClip:
			clipID := strings.TrimSpace(op.ClipID)
			if op.SplitTimeMs == nil {
				return nil, apperr.Validation("split_time_ms is required").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			splitMs := *op.SplitTimeMs
			ti, ci, ok := findClipLocation(&work, clipID)
			if !ok {
				return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", clipID)).
					WithMsg("errors.editor.clip_not_found", nil)
			}
			if work.Tracks[ti].Locked {
				return nil, apperr.Validation(fmt.Sprintf("track %q is locked", work.Tracks[ti].ID)).
					WithMsg("errors.editor.track_locked", nil)
			}
			orig := work.Tracks[ti].Clips[ci]
			if splitMs <= orig.StartMs || splitMs >= orig.StartMs+orig.DurationMs {
				return nil, apperr.Validation(fmt.Sprintf("split_time_ms %d must lie strictly inside clip [%d..%d]", splitMs, orig.StartMs, orig.StartMs+orig.DurationMs)).
					WithMsg("errors.editor.invalid_split", nil)
			}

			newRightLinkID := ""
			if shouldAffectLinked(op) && orig.LinkID != "" {
				newRightLinkID = newID("link")
			}

			splitOne := func(trackIdx int, clipIDToSplit, rightLink string) error {
				_, idx, found := findClipLocation(&work, clipIDToSplit)
				if !found {
					return nil
				}
				c := work.Tracks[trackIdx].Clips[idx]
				if splitMs <= c.StartMs || splitMs >= c.StartMs+c.DurationMs {
					return nil
				}
				leftDur := splitMs - c.StartMs
				rightDur := (c.StartMs + c.DurationMs) - splitMs

				left := cloneClip(c)
				left.DurationMs = leftDur
				if op.Unlink {
					left.LinkID = ""
				}

				right := cloneClip(c)
				right.ID = uniqueClipID(&work, c.ID+"-part")
				right.StartMs = splitMs
				right.DurationMs = rightDur
				right.LinkID = rightLink
				right.TransitionIn = nil

				if !c.Freeze && (c.Kind == ClipVideo || c.Kind == ClipAudio) {
					splitSrc := SpeedRampSourceOffsetMs(c, leftDur)
					if c.Reversed {
						left.SourceStartMs = splitSrc
						right.SourceStartMs = c.SourceStartMs
					} else {
						right.SourceStartMs = splitSrc
					}
				}
				sliceEffects(&left, c, 0, leftDur)
				sliceEffects(&right, c, leftDur, rightDur)
				left.Keyframes, right.Keyframes = SliceKeyframesForSplit(c.Keyframes, leftDur)

				work.Tracks[trackIdx].Clips[idx] = left
				work.Tracks[trackIdx].Clips = append(work.Tracks[trackIdx].Clips, right)
				recordAffected(left.ID, right.ID)
				splitCaptionsForClip(&work, left.ID, right.ID, splitMs)
				return nil
			}

			// Collect linked partners before mutating slices.
			var partnerTargets []struct {
				trackIdx int
				clipID   string
			}
			if shouldAffectLinked(op) && orig.LinkID != "" {
				for _, loc := range findLinkedLocations(&work, orig.LinkID, orig.ID) {
					if work.Tracks[loc[0]].Locked {
						return nil, apperr.Validation(fmt.Sprintf("linked clip track %q is locked", work.Tracks[loc[0]].ID)).
							WithMsg("errors.editor.track_locked", nil)
					}
					partnerTargets = append(partnerTargets, struct {
						trackIdx int
						clipID   string
					}{trackIdx: loc[0], clipID: work.Tracks[loc[0]].Clips[loc[1]].ID})
				}
			}

			if err := splitOne(ti, orig.ID, newRightLinkID); err != nil {
				return nil, err
			}
			for _, pt := range partnerTargets {
				if err := splitOne(pt.trackIdx, pt.clipID, newRightLinkID); err != nil {
					return nil, err
				}
			}

		case OpDeleteClips:
			targetSet := make(map[string]bool)
			if cid := strings.TrimSpace(op.ClipID); cid != "" {
				targetSet[cid] = true
			}
			for _, cid := range op.ClipIDs {
				if trimmed := strings.TrimSpace(cid); trimmed != "" {
					targetSet[trimmed] = true
				}
			}
			if len(targetSet) == 0 {
				return nil, apperr.Validation("delete_clips requires clip_id or clip_ids").
					WithMsg("errors.editor.invalid_operation", nil)
			}

			if shouldAffectLinked(op) {
				var linkIDs []string
				for _, tr := range work.Tracks {
					for _, cl := range tr.Clips {
						if targetSet[cl.ID] && cl.LinkID != "" {
							linkIDs = append(linkIDs, cl.LinkID)
						}
					}
				}
				for _, lid := range linkIDs {
					for _, tr := range work.Tracks {
						for _, cl := range tr.Clips {
							if cl.LinkID == lid {
								targetSet[cl.ID] = true
							}
						}
					}
				}
			}

			for ti := range work.Tracks {
				tr := &work.Tracks[ti]
				var deletedSpans []Clip
				kept := make([]Clip, 0, len(tr.Clips))
				for _, cl := range tr.Clips {
					if targetSet[cl.ID] {
						if tr.Locked {
							return nil, apperr.Validation(fmt.Sprintf("track %q is locked", tr.ID)).
								WithMsg("errors.editor.track_locked", nil)
						}
						deletedSpans = append(deletedSpans, cl)
						recordAffected(cl.ID)
					} else {
						kept = append(kept, cl)
					}
				}
				if len(deletedSpans) == 0 {
					continue
				}
				if op.Ripple {
					slices.SortFunc(deletedSpans, func(a, b Clip) int {
						return cmp.Compare(b.StartMs, a.StartMs)
					})
					for _, del := range deletedSpans {
						for ki := range kept {
							if kept[ki].StartMs > del.StartMs {
								oldStart := kept[ki].StartMs
								newStart := max(0, oldStart-del.DurationMs)
								kept[ki].StartMs = newStart
								recordAffected(kept[ki].ID)
								shiftCaptionsForClip(&work, kept[ki].ID, newStart-oldStart)
							}
						}
					}
				}
				tr.Clips = kept
			}
			removeCaptionsForDeletedClips(&work, targetSet)

		case OpDuplicateClip:
			clipID := strings.TrimSpace(op.ClipID)
			ti, ci, ok := findClipLocation(&work, clipID)
			if !ok {
				return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", clipID)).
					WithMsg("errors.editor.clip_not_found", nil)
			}
			if work.Tracks[ti].Locked {
				return nil, apperr.Validation(fmt.Sprintf("track %q is locked", work.Tracks[ti].ID)).
					WithMsg("errors.editor.track_locked", nil)
			}
			orig := work.Tracks[ti].Clips[ci]
			dupStart := orig.StartMs + orig.DurationMs
			if op.StartMs != nil {
				dupStart = *op.StartMs
			}
			if dupStart < 0 {
				return nil, apperr.Validation("duplicate start_ms cannot be negative").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			delta := dupStart - orig.StartMs
			newLink := ""
			if shouldAffectLinked(op) && orig.LinkID != "" {
				newLink = newID("link")
			}

			var partners []struct {
				trackIdx int
				clip     Clip
			}
			if shouldAffectLinked(op) && orig.LinkID != "" {
				for _, loc := range findLinkedLocations(&work, orig.LinkID, orig.ID) {
					if work.Tracks[loc[0]].Locked {
						return nil, apperr.Validation(fmt.Sprintf("linked track %q is locked", work.Tracks[loc[0]].ID)).
							WithMsg("errors.editor.track_locked", nil)
					}
					p := cloneClip(work.Tracks[loc[0]].Clips[loc[1]])
					if p.StartMs+delta < 0 {
						return nil, apperr.Validation("duplicate linked clip start_ms cannot be negative").
							WithMsg("errors.editor.invalid_operation", nil)
					}
					p.ID = uniqueClipID(&work, p.ID+"-copy")
					p.StartMs += delta
					p.LinkID = newLink
					partners = append(partners, struct {
						trackIdx int
						clip     Clip
					}{trackIdx: loc[0], clip: p})
				}
			}

			dup := cloneClip(orig)
			dup.ID = uniqueClipID(&work, orig.ID+"-copy")
			dup.StartMs = dupStart
			dup.LinkID = newLink
			recordAffected(insertWithOverwrite(&work, ti, dup)...)
			for _, pt := range partners {
				recordAffected(insertWithOverwrite(&work, pt.trackIdx, pt.clip)...)
			}

		case OpUpdateClip:
			targetIDs := make([]string, 0, 1+len(op.ClipIDs))
			if cid := strings.TrimSpace(op.ClipID); cid != "" {
				targetIDs = append(targetIDs, cid)
			}
			for _, cid := range op.ClipIDs {
				if trimmed := strings.TrimSpace(cid); trimmed != "" {
					targetIDs = append(targetIDs, trimmed)
				}
			}
			if len(targetIDs) == 0 {
				return nil, apperr.Validation("update_clip requires clip_id or clip_ids").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			for _, cid := range targetIDs {
				ti, ci, ok := findClipLocation(&work, cid)
				if !ok {
					return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", cid)).
						WithMsg("errors.editor.clip_not_found", nil)
				}
				if work.Tracks[ti].Locked {
					return nil, apperr.Validation(fmt.Sprintf("track %q is locked", work.Tracks[ti].ID)).
						WithMsg("errors.editor.track_locked", nil)
				}
				cl := &work.Tracks[ti].Clips[ci]
				if op.Name != nil {
					cl.Name = strings.TrimSpace(*op.Name)
				}
				if op.GainDB != nil {
					cl.GainDB = *op.GainDB
				}
				if op.Muted != nil {
					cl.Muted = *op.Muted
				}
				if op.Opacity != nil {
					v := *op.Opacity
					cl.Opacity = &v
				}
				if op.Freeze != nil {
					cl.Freeze = *op.Freeze
				}
				if op.Reversed != nil {
					cl.Reversed = *op.Reversed
				}
				if op.SolidColor != nil {
					cl.SolidColor = strings.TrimSpace(*op.SolidColor)
				}
				if op.TextStyle != nil {
					ts := *op.TextStyle
					ts.PosX = cloneFloat64Ptr(op.TextStyle.PosX)
					ts.PosY = cloneFloat64Ptr(op.TextStyle.PosY)
					cl.TextStyle = &ts
				}
				if op.Speed != nil {
					v := *op.Speed
					cl.Speed = &v
				}
				if op.ClearSpeedRamp {
					cl.SpeedRamp = nil
				} else if op.SpeedRamp != nil {
					sr := *op.SpeedRamp
					sr.Points = slices.Clone(op.SpeedRamp.Points)
					cl.SpeedRamp = &sr
				}
				if op.FadeInMs != nil {
					cl.FadeInMs = max(0, *op.FadeInMs)
				}
				if op.FadeOutMs != nil {
					cl.FadeOutMs = max(0, *op.FadeOutMs)
				}
				if op.FadeInCurve != nil {
					cl.FadeInCurve = *op.FadeInCurve
				}
				if op.FadeOutCurve != nil {
					cl.FadeOutCurve = *op.FadeOutCurve
				}
				if op.ClearGrade {
					cl.Grade = nil
				} else if op.Grade != nil {
					g := *op.Grade
					g.LUTIntensity = cloneFloat64Ptr(op.Grade.LUTIntensity)
					cl.Grade = &g
				}
				if op.ClearTransform {
					cl.Transform = nil
				} else if op.Transform != nil {
					trf := *op.Transform
					if op.Transform.ZoomMove != nil {
						zm := *op.Transform.ZoomMove
						trf.ZoomMove = &zm
					}
					cl.Transform = &trf
				}
				if op.ClearTransitionIn {
					cl.TransitionIn = nil
				} else if op.TransitionIn != nil {
					trin := *op.TransitionIn
					cl.TransitionIn = &trin
				}
				if op.Captioned != nil {
					cl.Captioned = *op.Captioned
				}
				if op.Unlink {
					cl.LinkID = ""
				}
				if op.Speed != nil || op.SpeedRamp != nil || op.ClearSpeedRamp || op.Freeze != nil || op.Reversed != nil {
					if maxDur := clampClipDurationToSource(*cl); maxDur > 0 && maxDur < cl.DurationMs {
						cl.DurationMs = maxDur
						cl.Keyframes = ShiftKeyframesForTrim(cl.Keyframes, 0, maxDur)
						clampCaptionsForClip(&work, cl.ID, cl.StartMs, cl.StartMs+cl.DurationMs)
					}
					if err := validateSourceBounds(*cl, cl.SourceStartMs, cl.DurationMs); err != nil {
						return nil, err
					}
				}
				if op.ClearKeyframes {
					cl.Keyframes = nil
				} else if op.Keyframes != nil {
					kfs, err := NormalizeAndValidateKeyframes(op.Keyframes, cl.Kind, cl.DurationMs)
					if err != nil {
						return nil, err
					}
					cl.Keyframes = kfs
				}
				recordAffected(cl.ID)
			}

		case OpDetachAudio:
			clipID := strings.TrimSpace(op.ClipID)
			ti, ci, ok := findClipLocation(&work, clipID)
			if !ok {
				return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", clipID)).
					WithMsg("errors.editor.clip_not_found", nil)
			}
			if work.Tracks[ti].Locked {
				return nil, apperr.Validation(fmt.Sprintf("track %q is locked", work.Tracks[ti].ID)).
					WithMsg("errors.editor.track_locked", nil)
			}
			cl := &work.Tracks[ti].Clips[ci]
			if cl.LinkID != "" {
				lid := cl.LinkID
				for pti := range work.Tracks {
					for pci := range work.Tracks[pti].Clips {
						if work.Tracks[pti].Clips[pci].LinkID == lid {
							if work.Tracks[pti].Locked {
								return nil, apperr.Validation(fmt.Sprintf("linked track %q is locked", work.Tracks[pti].ID)).
									WithMsg("errors.editor.track_locked", nil)
							}
							work.Tracks[pti].Clips[pci].LinkID = ""
							recordAffected(work.Tracks[pti].Clips[pci].ID)
						}
					}
				}
			} else if cl.Kind == ClipVideo {
				if cl.Muted {
					return nil, apperr.Validation(fmt.Sprintf("clip %q audio is already muted or detached", cl.ID)).
						WithMsg("errors.editor.no_audio_to_detach", nil)
				}
				if item, found := findMediaItemForClip(&work, *cl); found && !item.HasAudio {
					return nil, apperr.Validation(fmt.Sprintf("clip %q media has no audio stream to detach", cl.ID)).
						WithMsg("errors.editor.no_audio_to_detach", nil)
				}
				ati, err := ensureUnlockedAudioTrack(&work)
				if err != nil {
					return nil, err
				}
				audioClip := buildLinkedAudioClip(&work, work.Tracks[ati].ID, *cl, "")
				cl.Muted = true
				recordAffected(cl.ID)
				recordAffected(insertWithOverwrite(&work, ati, audioClip)...)
			} else {
				return nil, apperr.Validation("detach_audio only applies to video or linked clips").
					WithMsg("errors.editor.invalid_operation", nil)
			}

		case OpCloseGaps:
			if tid := strings.TrimSpace(op.TrackID); tid != "" {
				ti := findTrackIdx(&work, tid)
				if ti < 0 {
					return nil, apperr.NotFound(fmt.Sprintf("track %q not found", tid)).
						WithMsg("errors.editor.track_not_found", nil)
				}
				if work.Tracks[ti].Locked {
					return nil, apperr.Validation(fmt.Sprintf("track %q is locked", tid)).
						WithMsg("errors.editor.track_locked", nil)
				}
				closeTrackGaps(&work, ti, recordAffected)
			} else {
				for ti := range work.Tracks {
					if work.Tracks[ti].Locked {
						continue
					}
					closeTrackGaps(&work, ti, recordAffected)
				}
			}

		case OpAddTrack:
			if !op.TrackKind.Valid() {
				return nil, apperr.Validation(fmt.Sprintf("unsupported track_kind %q", op.TrackKind)).
					WithMsg("errors.editor.kind_mismatch", nil)
			}
			id := strings.TrimSpace(op.TrackID)
			if id == "" || findTrackIdx(&work, id) >= 0 {
				id = nextTrackID(&work, op.TrackKind)
			}
			name := ""
			if op.TrackName != nil {
				name = strings.TrimSpace(*op.TrackName)
			}
			if name == "" {
				name = nextTrackName(&work, op.TrackKind)
			}
			tr := Track{ID: id, Kind: op.TrackKind, Name: name, Clips: []Clip{}}
			// Keep video tracks grouped before audio tracks when adding a video track.
			if op.TrackKind == TrackVideo {
				insertAt := len(work.Tracks)
				for i, existing := range work.Tracks {
					if existing.Kind == TrackAudio {
						insertAt = i
						break
					}
				}
				work.Tracks = slices.Insert(work.Tracks, insertAt, tr)
			} else {
				work.Tracks = append(work.Tracks, tr)
			}

		case OpUpdateTrack:
			tid := strings.TrimSpace(op.TrackID)
			ti := findTrackIdx(&work, tid)
			if ti < 0 {
				return nil, apperr.NotFound(fmt.Sprintf("track %q not found", tid)).
					WithMsg("errors.editor.track_not_found", nil)
			}
			tr := &work.Tracks[ti]
			if op.TrackName != nil {
				tr.Name = strings.TrimSpace(*op.TrackName)
			}
			if op.TrackHidden != nil {
				tr.Hidden = *op.TrackHidden
			}
			if op.TrackMuted != nil {
				tr.Muted = *op.TrackMuted
			}
			if op.TrackSolo != nil {
				tr.Solo = *op.TrackSolo
			}
			if op.TrackLocked != nil {
				tr.Locked = *op.TrackLocked
			}
			if op.TrackGainDB != nil {
				tr.GainDB = *op.TrackGainDB
			}
			if op.DuckUnderTrackID != nil {
				duID := strings.TrimSpace(*op.DuckUnderTrackID)
				if duID != "" && findTrackIdx(&work, duID) < 0 {
					return nil, apperr.NotFound(fmt.Sprintf("duck_under_track_id %q not found", duID)).
						WithMsg("errors.editor.track_not_found", nil)
				}
				tr.DuckUnderTrackID = duID
				if duID != "" && tr.DuckDB == 0 && op.DuckDB == nil {
					tr.DuckDB = DefaultDuckDB
				}
			}
			if op.DuckDB != nil {
				tr.DuckDB = *op.DuckDB
			}

		case OpDeleteTrack:
			tid := strings.TrimSpace(op.TrackID)
			ti := findTrackIdx(&work, tid)
			if ti < 0 {
				return nil, apperr.NotFound(fmt.Sprintf("track %q not found", tid)).
					WithMsg("errors.editor.track_not_found", nil)
			}
			if work.Tracks[ti].Locked {
				return nil, apperr.Validation(fmt.Sprintf("track %q is locked", tid)).
					WithMsg("errors.editor.track_locked", nil)
			}
			if len(work.Tracks) <= 1 {
				return nil, apperr.Validation("cannot delete the last remaining track").
					WithMsg("errors.editor.last_track", nil)
			}
			deletedIDs := make(map[string]bool, len(work.Tracks[ti].Clips))
			for _, cl := range work.Tracks[ti].Clips {
				recordAffected(cl.ID)
				deletedIDs[cl.ID] = true
			}
			work.Tracks = slices.Delete(work.Tracks, ti, ti+1)
			removeCaptionsForDeletedClips(&work, deletedIDs)
			// Clear dangling duck references to the deleted track.
			for i := range work.Tracks {
				if work.Tracks[i].DuckUnderTrackID == tid {
					work.Tracks[i].DuckUnderTrackID = ""
				}
			}

		case OpReorderTracks:
			if len(op.TrackOrder) != len(work.Tracks) {
				return nil, apperr.Validation("track_order must contain every existing track ID").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			byID := make(map[string]Track, len(work.Tracks))
			for _, tr := range work.Tracks {
				byID[tr.ID] = tr
			}
			reordered := make([]Track, 0, len(work.Tracks))
			seen := make(map[string]bool, len(work.Tracks))
			for _, id := range op.TrackOrder {
				tr, exists := byID[id]
				if !exists || seen[id] {
					return nil, apperr.Validation("track_order contains unknown or duplicate track ID").
						WithMsg("errors.editor.invalid_operation", nil)
				}
				seen[id] = true
				reordered = append(reordered, tr)
			}
			work.Tracks = reordered

		case OpAddMarker:
			if op.Marker == nil {
				return nil, apperr.Validation("marker payload is required").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			mk := *op.Marker
			mk.ID = strings.TrimSpace(mk.ID)
			if mk.ID == "" {
				mk.ID = newID("mk")
			}
			replaced := false
			for i := range work.Markers {
				if work.Markers[i].ID == mk.ID {
					work.Markers[i] = mk
					replaced = true
					break
				}
			}
			if !replaced {
				work.Markers = append(work.Markers, mk)
			}

		case OpDeleteMarker:
			mid := strings.TrimSpace(op.MarkerID)
			if mid == "" {
				return nil, apperr.Validation("marker_id is required").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			idx := -1
			for i, mk := range work.Markers {
				if mk.ID == mid {
					idx = i
					break
				}
			}
			if idx < 0 {
				return nil, apperr.NotFound(fmt.Sprintf("marker %q not found", mid)).
					WithMsg("errors.editor.invalid_operation", nil)
			}
			work.Markers = slices.Delete(work.Markers, idx, idx+1)

		case OpSetInOut:
			if op.ClearInOut {
				work.InPointMs = nil
				work.OutPointMs = nil
			} else {
				if op.InPointMs != nil {
					if *op.InPointMs < 0 {
						work.InPointMs = nil
					} else {
						v := *op.InPointMs
						work.InPointMs = &v
					}
				}
				if op.OutPointMs != nil {
					if *op.OutPointMs < 0 {
						work.OutPointMs = nil
					} else {
						v := *op.OutPointMs
						work.OutPointMs = &v
					}
				}
			}

		case OpUpdateSequence:
			if op.Width != nil {
				work.Width = *op.Width
			}
			if op.Height != nil {
				work.Height = *op.Height
			}
			if op.FPS != nil {
				work.FPS = *op.FPS
			}

		case OpRemoveMedia:
			mid := strings.TrimSpace(op.MediaID)
			if mid == "" {
				return nil, apperr.Validation("media_id is required").
					WithMsg("errors.editor.invalid_operation", nil)
			}
			for _, tr := range work.Tracks {
				for _, cl := range tr.Clips {
					if cl.MediaID == mid {
						return nil, apperr.Validation(fmt.Sprintf("media item %q is still used by clip %q", mid, cl.ID)).
							WithMsg("errors.editor.media_in_use", nil)
					}
				}
			}
			idx := -1
			for i, m := range work.MediaBin {
				if m.ID == mid {
					idx = i
					break
				}
			}
			if idx < 0 {
				return nil, apperr.NotFound(fmt.Sprintf("media item %q not found", mid)).
					WithMsg("errors.editor.invalid_operation", nil)
			}
			work.MediaBin = slices.Delete(work.MediaBin, idx, idx+1)

		case OpUpdateCaptions:
			if op.Captions != nil {
				cp := *op.Captions
				cp.Blocks = make([]CaptionBlock, len(op.Captions.Blocks))
				for i, b := range op.Captions.Blocks {
					nb := b
					if strings.TrimSpace(nb.ID) == "" {
						nb.ID = newID("cap")
					}
					nb.Words = slices.Clone(b.Words)
					cp.Blocks[i] = nb
				}
				work.Captions = &cp
				break
			}
			if work.Captions == nil {
				work.Captions = &CaptionTrack{Enabled: true}
			}
			if op.CaptionsEnabled != nil {
				work.Captions.Enabled = *op.CaptionsEnabled
			}
			if op.CaptionStyle != nil {
				work.Captions.Style = *op.CaptionStyle
			}
			if op.CaptionBlocks != nil {
				blocks := make([]CaptionBlock, len(op.CaptionBlocks))
				for i, b := range op.CaptionBlocks {
					nb := b
					if strings.TrimSpace(nb.ID) == "" {
						nb.ID = newID("cap")
					}
					nb.Words = slices.Clone(b.Words)
					blocks[i] = nb
				}
				work.Captions.Blocks = blocks
			}

		case OpUpdateMediaMeta:
			mid := strings.TrimSpace(op.MediaID)
			idx := -1
			for i, m := range work.MediaBin {
				if m.ID == mid {
					idx = i
					break
				}
			}
			if idx < 0 {
				return nil, apperr.NotFound(fmt.Sprintf("media item %q not found", mid)).
					WithMsg("errors.editor.invalid_operation", nil)
			}
			if op.Name != nil {
				work.MediaBin[idx].Name = strings.TrimSpace(*op.Name)
			}
			if op.Folder != nil {
				work.MediaBin[idx].Folder = strings.TrimSpace(*op.Folder)
			}
			if op.Notes != nil {
				work.MediaBin[idx].Notes = strings.TrimSpace(*op.Notes)
			}
			if op.SceneTags != nil {
				work.MediaBin[idx].SceneTags = slices.Clone(op.SceneTags)
			}
			if op.BeatsReady != nil {
				work.MediaBin[idx].BeatsReady = *op.BeatsReady
			}
			if op.TranscriptReady != nil {
				work.MediaBin[idx].TranscriptReady = *op.TranscriptReady
			}
			if op.BeatsPath != nil {
				work.MediaBin[idx].BeatsPath = strings.TrimSpace(*op.BeatsPath)
			}
			if op.TranscriptPath != nil {
				work.MediaBin[idx].TranscriptPath = strings.TrimSpace(*op.TranscriptPath)
			}
			if op.BPM != nil {
				work.MediaBin[idx].BPM = *op.BPM
			}
			if op.BeatCount != nil {
				work.MediaBin[idx].BeatCount = *op.BeatCount
			}

		case OpManageMediaFolders:
			if err := applyManageMediaFolders(&work, op); err != nil {
				return nil, err
			}

		case OpRollEdit:
			if err := applyRollEdit(&work, op, recordAffected); err != nil {
				return nil, err
			}
		}
	}

	if err := ValidateAndNormalize(&work, maxDim); err != nil {
		return nil, err
	}
	*doc = work
	return affected, nil
}

const minRollDurationMs = int64(100)

type rollEditPair struct {
	trackIdx int
	leftIdx  int
	rightIdx int
}

func applyManageMediaFolders(doc *ProjectDocument, op EditOp) error {
	action := strings.TrimSpace(op.FolderAction)
	name := strings.TrimSpace(op.FolderName)
	switch action {
	case "add":
		if name == "" {
			return apperr.Validation("folder_name is required").
				WithMsg("errors.editor.invalid_operation", nil)
		}
		if !slices.Contains(doc.MediaFolders, name) {
			doc.MediaFolders = append(doc.MediaFolders, name)
		}
		doc.MediaFolders = normalizeMediaFolders(doc.MediaFolders, doc.MediaBin)
	case "rename":
		newName := strings.TrimSpace(op.NewFolderName)
		if name == "" || newName == "" {
			return apperr.Validation("folder_name and new_folder_name are required").
				WithMsg("errors.editor.invalid_operation", nil)
		}
		for i := range doc.MediaFolders {
			if strings.TrimSpace(doc.MediaFolders[i]) == name {
				doc.MediaFolders[i] = newName
			}
		}
		for i := range doc.MediaBin {
			if strings.TrimSpace(doc.MediaBin[i].Folder) == name {
				doc.MediaBin[i].Folder = newName
			}
		}
		doc.MediaFolders = normalizeMediaFolders(doc.MediaFolders, doc.MediaBin)
	case "delete":
		if name == "" {
			return apperr.Validation("folder_name is required").
				WithMsg("errors.editor.invalid_operation", nil)
		}
		kept := make([]string, 0, len(doc.MediaFolders))
		for _, f := range doc.MediaFolders {
			if strings.TrimSpace(f) != name {
				kept = append(kept, f)
			}
		}
		doc.MediaFolders = kept
		for i := range doc.MediaBin {
			if strings.TrimSpace(doc.MediaBin[i].Folder) == name {
				doc.MediaBin[i].Folder = ""
			}
		}
		doc.MediaFolders = normalizeMediaFolders(doc.MediaFolders, doc.MediaBin)
	default:
		return apperr.Validation(fmt.Sprintf("unsupported folder_action %q", op.FolderAction)).
			WithMsg("errors.editor.invalid_operation", nil)
	}
	return nil
}

func clipsTouch(left, right Clip) bool {
	gap := right.StartMs - (left.StartMs + left.DurationMs)
	return gap >= -1 && gap <= 1
}

func rollPairValid(doc *ProjectDocument, p rollEditPair, delta int64) bool {
	left := doc.Tracks[p.trackIdx].Clips[p.leftIdx]
	right := doc.Tracks[p.trackIdx].Clips[p.rightIdx]
	newLeftDur := left.DurationMs + delta
	newRightStart := right.StartMs + delta
	newRightDur := right.DurationMs - delta
	if newLeftDur < minRollDurationMs || newRightDur < minRollDurationMs || newRightStart < 0 {
		return false
	}
	newLeftSrc := trimClipSourceStart(left, left.StartMs, newLeftDur)
	if validateSourceBounds(left, newLeftSrc, newLeftDur) != nil {
		return false
	}
	newRightSrc := trimClipSourceStart(right, newRightStart, newRightDur)
	if validateSourceBounds(right, newRightSrc, newRightDur) != nil {
		return false
	}
	return true
}

func clampRollEditDelta(doc *ProjectDocument, pairs []rollEditPair, reqDelta int64) int64 {
	if reqDelta == 0 {
		return 0
	}
	allValid := func(d int64) bool {
		for _, p := range pairs {
			if !rollPairValid(doc, p, d) {
				return false
			}
		}
		return true
	}

	if reqDelta > 0 {
		lo := int64(0)
		hi := reqDelta
		for _, p := range pairs {
			l := doc.Tracks[p.trackIdx].Clips[p.leftIdx]
			r := doc.Tracks[p.trackIdx].Clips[p.rightIdx]
			lo = max(lo, minRollDurationMs-l.DurationMs)
			hi = min(hi, r.DurationMs-minRollDurationMs)
		}
		if lo > hi || hi <= 0 {
			return 0
		}
		if allValid(hi) {
			return hi
		}
		if !allValid(lo) {
			return 0
		}
		best := lo
		for lo <= hi {
			mid := lo + (hi-lo)/2
			if allValid(mid) {
				best = mid
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		return best
	}

	lo := reqDelta
	hi := int64(0)
	for _, p := range pairs {
		l := doc.Tracks[p.trackIdx].Clips[p.leftIdx]
		r := doc.Tracks[p.trackIdx].Clips[p.rightIdx]
		lo = max(lo, minRollDurationMs-l.DurationMs, -r.StartMs)
		hi = min(hi, r.DurationMs-minRollDurationMs)
	}
	if lo > hi || lo >= 0 {
		return 0
	}
	if allValid(lo) {
		return lo
	}
	if !allValid(hi) {
		return 0
	}
	best := hi
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if allValid(mid) {
			best = mid
			hi = mid - 1
		} else {
			lo = mid + 1
		}
	}
	return best
}

func applyRollEdit(doc *ProjectDocument, op EditOp, recordAffected func(...string)) error {
	leftID := strings.TrimSpace(op.LeftClipID)
	rightID := strings.TrimSpace(op.RightClipID)
	if leftID == "" || rightID == "" {
		return apperr.Validation("roll_edit requires left_clip_id and right_clip_id").
			WithMsg("errors.editor.invalid_operation", nil)
	}
	if leftID == rightID {
		return apperr.Validation("left_clip_id and right_clip_id must be distinct").
			WithMsg("errors.editor.invalid_operation", nil)
	}

	lti, lci, lok := findClipLocation(doc, leftID)
	if !lok {
		return apperr.NotFound(fmt.Sprintf("clip %q not found", leftID)).
			WithMsg("errors.editor.clip_not_found", nil)
	}
	rti, rci, rok := findClipLocation(doc, rightID)
	if !rok {
		return apperr.NotFound(fmt.Sprintf("clip %q not found", rightID)).
			WithMsg("errors.editor.clip_not_found", nil)
	}
	if lti != rti {
		return apperr.Validation("roll_edit clips must be on the same track").
			WithMsg("errors.editor.invalid_operation", nil)
	}
	if doc.Tracks[lti].Locked {
		return apperr.Validation(fmt.Sprintf("track %q is locked", doc.Tracks[lti].ID)).
			WithMsg("errors.editor.track_locked", nil)
	}

	left := doc.Tracks[lti].Clips[lci]
	right := doc.Tracks[lti].Clips[rci]
	if !clipsTouch(left, right) {
		return apperr.Validation(fmt.Sprintf("roll_edit clips %q and %q must be adjacent", left.ID, right.ID)).
			WithMsg("errors.editor.invalid_trim", nil)
	}

	pairs := []rollEditPair{{trackIdx: lti, leftIdx: lci, rightIdx: rci}}
	if shouldAffectLinked(op) && left.LinkID != "" && right.LinkID != "" {
		leftPartners := findLinkedLocations(doc, left.LinkID, left.ID)
		rightPartners := findLinkedLocations(doc, right.LinkID, right.ID)
		for _, pl := range leftPartners {
			for _, pr := range rightPartners {
				if pl[0] != pr[0] || pl[0] == lti || pl[1] == pr[1] {
					continue
				}
				pti := pl[0]
				pLeft := doc.Tracks[pti].Clips[pl[1]]
				pRight := doc.Tracks[pti].Clips[pr[1]]
				if !clipsTouch(pLeft, pRight) {
					continue
				}
				if doc.Tracks[pti].Locked {
					return apperr.Validation(fmt.Sprintf("linked clip track %q is locked", doc.Tracks[pti].ID)).
						WithMsg("errors.editor.track_locked", nil)
				}
				pairs = append(pairs, rollEditPair{trackIdx: pti, leftIdx: pl[1], rightIdx: pr[1]})
			}
		}
	}

	if op.Unlink {
		doc.Tracks[lti].Clips[lci].LinkID = ""
		doc.Tracks[lti].Clips[rci].LinkID = ""
		recordAffected(left.ID, right.ID)
	}

	delta := clampRollEditDelta(doc, pairs, op.DeltaMs)
	if delta == 0 {
		return nil
	}

	for _, p := range pairs {
		leftPtr := &doc.Tracks[p.trackIdx].Clips[p.leftIdx]
		rightPtr := &doc.Tracks[p.trackIdx].Clips[p.rightIdx]
		leftOrig := *leftPtr
		rightOrig := *rightPtr

		newLeftDur := leftOrig.DurationMs + delta
		newLeftSrc := trimClipSourceStart(leftOrig, leftOrig.StartMs, newLeftDur)
		newRightStart := rightOrig.StartMs + delta
		newRightDur := rightOrig.DurationMs - delta
		newRightSrc := trimClipSourceStart(rightOrig, newRightStart, newRightDur)

		sliceEffects(leftPtr, leftOrig, 0, newLeftDur)
		sliceEffects(rightPtr, rightOrig, delta, newRightDur)
		leftPtr.DurationMs = newLeftDur
		leftPtr.SourceStartMs = newLeftSrc
		leftPtr.Keyframes = ShiftKeyframesForTrim(leftOrig.Keyframes, 0, newLeftDur)

		rightPtr.StartMs = newRightStart
		rightPtr.DurationMs = newRightDur
		rightPtr.SourceStartMs = newRightSrc
		rightPtr.Keyframes = ShiftKeyframesForTrim(rightOrig.Keyframes, delta, newRightDur)

		clampCaptionsForClip(doc, leftPtr.ID, leftPtr.StartMs, leftPtr.StartMs+leftPtr.DurationMs)
		clampCaptionsForClip(doc, rightPtr.ID, rightPtr.StartMs, rightPtr.StartMs+rightPtr.DurationMs)
		recordAffected(leftPtr.ID, rightPtr.ID)
	}
	return nil
}

func shiftCaptionsForClip(doc *ProjectDocument, clipID string, deltaMs int64) {
	if doc.Captions == nil || deltaMs == 0 || clipID == "" {
		return
	}
	for i := range doc.Captions.Blocks {
		blk := &doc.Captions.Blocks[i]
		if blk.ClipID != clipID {
			continue
		}
		dur := blk.EndMs - blk.StartMs
		blk.StartMs = max(0, blk.StartMs+deltaMs)
		blk.EndMs = blk.StartMs + dur
		for wi := range blk.Words {
			w := &blk.Words[wi]
			wdur := w.EndMs - w.StartMs
			w.StartMs = max(blk.StartMs, w.StartMs+deltaMs)
			w.EndMs = min(blk.EndMs, w.StartMs+wdur)
		}
	}
}

func clampCaptionsForClip(doc *ProjectDocument, clipID string, minMs, maxMs int64) {
	if doc.Captions == nil || clipID == "" {
		return
	}
	kept := make([]CaptionBlock, 0, len(doc.Captions.Blocks))
	for _, blk := range doc.Captions.Blocks {
		if blk.ClipID != clipID {
			kept = append(kept, blk)
			continue
		}
		ns := max(blk.StartMs, minMs)
		ne := min(blk.EndMs, maxMs)
		if ne <= ns {
			continue
		}
		blk.StartMs = ns
		blk.EndMs = ne
		if len(blk.Words) > 0 {
			var kw []CaptionWord
			for _, w := range blk.Words {
				ws := max(w.StartMs, ns)
				we := min(w.EndMs, ne)
				if we > ws {
					w.StartMs = ws
					w.EndMs = we
					kw = append(kw, w)
				}
			}
			if len(kw) == 0 {
				continue
			}
			blk.Words = kw
			if jt := joinCaptionWords(kw); jt != "" {
				blk.Text = jt
			}
		}
		kept = append(kept, blk)
	}
	doc.Captions.Blocks = kept
}

func splitCaptionsForClip(doc *ProjectDocument, leftClipID, rightClipID string, splitMs int64) {
	if doc.Captions == nil || leftClipID == "" || rightClipID == "" {
		return
	}
	out := make([]CaptionBlock, 0, len(doc.Captions.Blocks)+2)
	for _, blk := range doc.Captions.Blocks {
		if blk.ClipID != leftClipID {
			out = append(out, blk)
			continue
		}
		if blk.EndMs <= splitMs {
			out = append(out, blk)
			continue
		}
		if blk.StartMs >= splitMs {
			blk.ClipID = rightClipID
			out = append(out, blk)
			continue
		}
		// Block spans splitMs: divide cleanly at splitMs into left + right blocks.
		leftWords := make([]CaptionWord, 0)
		rightWords := make([]CaptionWord, 0)
		for _, w := range blk.Words {
			mid := (w.StartMs + w.EndMs) / 2
			if mid < splitMs {
				if w.EndMs > splitMs {
					w.EndMs = splitMs
				}
				if w.EndMs > w.StartMs {
					leftWords = append(leftWords, w)
				}
			} else {
				if w.StartMs < splitMs {
					w.StartMs = splitMs
				}
				if w.EndMs > w.StartMs {
					rightWords = append(rightWords, w)
				}
			}
		}
		leftText := blk.Text
		rightText := blk.Text
		if len(leftWords) > 0 || len(rightWords) > 0 {
			if lt := joinCaptionWords(leftWords); lt != "" {
				leftText = lt
			}
			if rt := joinCaptionWords(rightWords); rt != "" {
				rightText = rt
			}
		}
		leftBlk := CaptionBlock{
			ID:      blk.ID,
			ClipID:  leftClipID,
			StartMs: blk.StartMs,
			EndMs:   splitMs,
			Text:    leftText,
			Words:   leftWords,
		}
		rightBlk := CaptionBlock{
			ID:      newID("cap"),
			ClipID:  rightClipID,
			StartMs: splitMs,
			EndMs:   blk.EndMs,
			Text:    rightText,
			Words:   rightWords,
		}
		if leftBlk.EndMs > leftBlk.StartMs && (len(leftWords) > 0 || len(blk.Words) == 0) {
			out = append(out, leftBlk)
		}
		if rightBlk.EndMs > rightBlk.StartMs && (len(rightWords) > 0 || len(blk.Words) == 0) {
			out = append(out, rightBlk)
		}
	}
	doc.Captions.Blocks = out
}

func removeCaptionsForDeletedClips(doc *ProjectDocument, deletedClipIDs map[string]bool) {
	if doc.Captions == nil || len(deletedClipIDs) == 0 {
		return
	}
	kept := make([]CaptionBlock, 0, len(doc.Captions.Blocks))
	for _, blk := range doc.Captions.Blocks {
		if blk.ClipID != "" && deletedClipIDs[blk.ClipID] {
			continue
		}
		kept = append(kept, blk)
	}
	doc.Captions.Blocks = kept
}

func joinCaptionWords(words []CaptionWord) string {
	var parts []string
	for _, w := range words {
		if t := strings.TrimSpace(w.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}
