package editor

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"app/internal/apperr"
)

func trackAllowsClip(trackKind TrackKind, clipKind ClipKind) bool {
	switch trackKind {
	case TrackVideo:
		return clipKind == ClipVideo || clipKind == ClipImage || clipKind == ClipSolid || clipKind == ClipText
	case TrackAudio:
		return clipKind == ClipAudio
	default:
		return false
	}
}

func validateFiniteRange(val float64, field string, minVal, maxVal float64, msgKey string) error {
	if math.IsNaN(val) || math.IsInf(val, 0) || val < minVal || val > maxVal {
		return apperr.Validation(fmt.Sprintf("%s must be a finite number between %g and %g", field, minVal, maxVal)).
			WithMsg(msgKey, nil)
	}
	return nil
}

func validateFinitePtrRange(val *float64, field string, minVal, maxVal float64, msgKey string) error {
	if val == nil {
		return nil
	}
	return validateFiniteRange(*val, field, minVal, maxVal, msgKey)
}

// Validate enforces invariants on a SQLite ProjectRecord index entry.
func (r *ProjectRecord) Validate(maxDim int) error {
	if r == nil {
		return apperr.Validation("editor project record is required").
			WithMsg("errors.editor.invalid_project", nil)
	}
	if maxDim <= 0 {
		maxDim = DefaultMaxDim
	}
	r.ID = strings.TrimSpace(r.ID)
	r.Slug = strings.TrimSpace(r.Slug)
	r.Title = strings.TrimSpace(r.Title)
	r.RootDir = strings.TrimSpace(r.RootDir)
	r.StudioProjectID = strings.TrimSpace(r.StudioProjectID)
	r.StudioEpisodeID = strings.TrimSpace(r.StudioEpisodeID)
	if r.Title == "" {
		return apperr.Validation("project title is required").
			WithMsg("errors.editor.title_required", nil)
	}
	if r.Slug == "" {
		r.Slug = Slugify(r.Title)
	}
	if r.RootDir == "" {
		return apperr.Validation("project root_dir is required").
			WithMsg("errors.editor.invalid_project", nil)
	}
	if r.Width < MinDim || r.Width > maxDim || r.Width%2 != 0 ||
		r.Height < MinDim || r.Height > maxDim || r.Height%2 != 0 {
		return apperr.Validation(fmt.Sprintf("project dimensions must be even integers in [%d..%d]", MinDim, maxDim)).
			WithMsg("errors.editor.invalid_resolution", map[string]any{"min": MinDim, "max": maxDim})
	}
	if err := validateFiniteRange(r.FPS, "fps", MinFPS, MaxFPS, "errors.editor.invalid_fps"); err != nil {
		return err
	}
	if r.DurationMs < 0 {
		return apperr.Validation("project duration_ms must be >= 0").
			WithMsg("errors.editor.invalid_project", nil)
	}
	return nil
}

// ValidateAndNormalize enforces ProjectDocument v2 invariants, trims fields, sorts clips per track,
// snaps <=1ms rounding overlaps, and rejects >1ms overlaps.
func ValidateAndNormalize(doc *ProjectDocument, maxDim int) error {
	if doc == nil {
		return apperr.Validation("editor project document is required").
			WithMsg("errors.editor.invalid_document", nil)
	}
	if maxDim <= 0 {
		maxDim = DefaultMaxDim
	}
	if doc.SchemaVersion != SchemaVersion {
		return apperr.Validation(fmt.Sprintf("editor schema_version must be %d", SchemaVersion)).
			WithMsg("errors.editor.invalid_document", nil)
	}
	if doc.Revision < 0 {
		return apperr.Validation("editor revision must be >= 0").
			WithMsg("errors.editor.invalid_document", nil)
	}
	if doc.Width < MinDim || doc.Width > maxDim || doc.Width%2 != 0 ||
		doc.Height < MinDim || doc.Height > maxDim || doc.Height%2 != 0 {
		return apperr.Validation(fmt.Sprintf("sequence width and height must be even integers in [%d..%d]", MinDim, maxDim)).
			WithMsg("errors.editor.invalid_resolution", map[string]any{"min": MinDim, "max": maxDim})
	}
	if err := validateFiniteRange(doc.FPS, "fps", MinFPS, MaxFPS, "errors.editor.invalid_fps"); err != nil {
		return err
	}

	if doc.InPointMs != nil && *doc.InPointMs < 0 {
		return apperr.Validation("in_point_ms must be >= 0").
			WithMsg("errors.editor.invalid_in_out", nil)
	}
	if doc.OutPointMs != nil && *doc.OutPointMs < 0 {
		return apperr.Validation("out_point_ms must be >= 0").
			WithMsg("errors.editor.invalid_in_out", nil)
	}
	if doc.InPointMs != nil && doc.OutPointMs != nil && *doc.OutPointMs <= *doc.InPointMs {
		return apperr.Validation("out_point_ms must be greater than in_point_ms").
			WithMsg("errors.editor.invalid_in_out", nil)
	}

	if doc.MediaBin == nil {
		doc.MediaBin = []MediaItem{}
	}
	seenMediaIDs := make(map[string]bool, len(doc.MediaBin))
	for mi := range doc.MediaBin {
		m := &doc.MediaBin[mi]
		m.ID = strings.TrimSpace(m.ID)
		m.AssetID = strings.TrimSpace(m.AssetID)
		m.MediaPath = strings.TrimSpace(m.MediaPath)
		m.Name = strings.TrimSpace(m.Name)
		m.Folder = strings.TrimSpace(m.Folder)
		m.Kind = ClipKind(strings.TrimSpace(string(m.Kind)))
		if m.ID == "" {
			return apperr.Validation("media_bin item id is required").
				WithMsg("errors.editor.invalid_document", nil)
		}
		if seenMediaIDs[m.ID] {
			return apperr.Validation(fmt.Sprintf("duplicate media_bin item id %q", m.ID)).
				WithMsg("errors.editor.invalid_document", nil)
		}
		seenMediaIDs[m.ID] = true
		if !m.Kind.Valid() {
			return apperr.Validation(fmt.Sprintf("unsupported media_bin kind %q", m.Kind)).
				WithMsg("errors.editor.invalid_document", nil)
		}
		if m.DurationMs < 0 {
			return apperr.Validation(fmt.Sprintf("media_bin item %q duration_ms must be >= 0", m.ID)).
				WithMsg("errors.editor.invalid_document", nil)
		}
	}
	doc.MediaFolders = normalizeMediaFolders(doc.MediaFolders, doc.MediaBin)

	if doc.Tracks == nil {
		doc.Tracks = []Track{}
	}
	seenTrackIDs := make(map[string]bool, len(doc.Tracks))
	seenClipIDs := make(map[string]bool)

	for ti := range doc.Tracks {
		tr := &doc.Tracks[ti]
		tr.ID = strings.TrimSpace(tr.ID)
		tr.Name = strings.TrimSpace(tr.Name)
		tr.Kind = TrackKind(strings.TrimSpace(string(tr.Kind)))
		tr.DuckUnderTrackID = strings.TrimSpace(tr.DuckUnderTrackID)

		if tr.ID == "" {
			return apperr.Validation("track id is required").
				WithMsg("errors.editor.invalid_document", nil)
		}
		if seenTrackIDs[tr.ID] {
			return apperr.Validation(fmt.Sprintf("duplicate track id %q", tr.ID)).
				WithMsg("errors.editor.invalid_document", nil)
		}
		seenTrackIDs[tr.ID] = true

		if !tr.Kind.Valid() {
			return apperr.Validation(fmt.Sprintf("unsupported track kind %q", tr.Kind)).
				WithMsg("errors.editor.kind_mismatch", map[string]any{"value": string(tr.Kind)})
		}
		if err := validateFiniteRange(tr.GainDB, "track.gain_db", MinGainDB, MaxGainDB, "errors.editor.invalid_gain"); err != nil {
			return err
		}
		if err := validateFiniteRange(tr.DuckDB, "track.duck_db", MinGainDB, 0, "errors.editor.invalid_gain"); err != nil {
			return err
		}
		if tr.DuckUnderTrackID != "" && tr.DuckUnderTrackID == tr.ID {
			return apperr.Validation(fmt.Sprintf("track %q cannot duck under itself", tr.ID)).
				WithMsg("errors.editor.invalid_document", nil)
		}

		if tr.Clips == nil {
			tr.Clips = []Clip{}
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			cl.ID = strings.TrimSpace(cl.ID)
			cl.TrackID = tr.ID
			cl.Kind = ClipKind(strings.TrimSpace(string(cl.Kind)))
			cl.MediaID = strings.TrimSpace(cl.MediaID)
			cl.AssetID = strings.TrimSpace(cl.AssetID)
			cl.MediaPath = strings.TrimSpace(cl.MediaPath)
			cl.PosterAssetID = strings.TrimSpace(cl.PosterAssetID)
			cl.ShotID = strings.TrimSpace(cl.ShotID)
			cl.Name = strings.TrimSpace(cl.Name)
			cl.LinkID = strings.TrimSpace(cl.LinkID)
			cl.SolidColor = strings.TrimSpace(cl.SolidColor)

			if cl.ID == "" {
				return apperr.Validation("clip id is required").
					WithMsg("errors.editor.invalid_document", nil)
			}
			if seenClipIDs[cl.ID] {
				return apperr.Validation(fmt.Sprintf("duplicate clip id %q", cl.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			seenClipIDs[cl.ID] = true

			if !cl.Kind.Valid() {
				return apperr.Validation(fmt.Sprintf("unsupported clip kind %q", cl.Kind)).
					WithMsg("errors.editor.kind_mismatch", map[string]any{"value": string(cl.Kind)})
			}
			if !trackAllowsClip(tr.Kind, cl.Kind) {
				return apperr.Validation(fmt.Sprintf("clip kind %q is not allowed on %q track %q", cl.Kind, tr.Kind, tr.ID)).
					WithMsg("errors.editor.kind_mismatch", map[string]any{"track_kind": string(tr.Kind), "clip_kind": string(cl.Kind)})
			}
			if cl.StartMs < 0 {
				return apperr.Validation(fmt.Sprintf("clip %q start_ms must be >= 0", cl.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if cl.DurationMs <= 0 {
				return apperr.Validation(fmt.Sprintf("clip %q duration_ms must be > 0", cl.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if cl.StartMs > math.MaxInt64-cl.DurationMs {
				return apperr.Validation(fmt.Sprintf("clip %q timing overflows int64", cl.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if cl.SourceStartMs < 0 || cl.SourceDurMs < 0 {
				return apperr.Validation(fmt.Sprintf("clip %q source_start_ms and source_dur_ms must be >= 0", cl.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if err := validateFiniteRange(cl.GainDB, "clip.gain_db", MinGainDB, MaxGainDB, "errors.editor.invalid_gain"); err != nil {
				return err
			}
			if err := validateFinitePtrRange(cl.Opacity, "clip.opacity", 0, 1, "errors.editor.invalid_document"); err != nil {
				return err
			}
			if cl.Speed != nil {
				if err := validateFiniteRange(*cl.Speed, "clip.speed", 0.1, 16.0, "errors.editor.invalid_document"); err != nil {
					return err
				}
			}
			if cl.SpeedRamp != nil {
				cl.SpeedRamp.Ease = strings.TrimSpace(cl.SpeedRamp.Ease)
				for pi := range cl.SpeedRamp.Points {
					pt := &cl.SpeedRamp.Points[pi]
					if err := validateFiniteRange(pt.TimeRatio, "clip.speed_ramp.time_ratio", 0, 1, "errors.editor.invalid_document"); err != nil {
						return err
					}
					if err := validateFiniteRange(pt.Speed, "clip.speed_ramp.speed", 0.1, 16.0, "errors.editor.invalid_document"); err != nil {
						return err
					}
				}
				slices.SortStableFunc(cl.SpeedRamp.Points, func(a, b SpeedRampPoint) int {
					return cmp.Compare(a.TimeRatio, b.TimeRatio)
				})
			}
			if cl.Grade != nil {
				cl.Grade.LookID = strings.TrimSpace(cl.Grade.LookID)
				cl.Grade.LUTPath = strings.TrimSpace(cl.Grade.LUTPath)
				if err := validateFinitePtrRange(cl.Grade.LUTIntensity, "clip.grade.lut_intensity", 0, 1, "errors.editor.invalid_document"); err != nil {
					return err
				}
				for _, pair := range []struct {
					val  float64
					name string
					min  float64
					max  float64
				}{
					{cl.Grade.Exposure, "clip.grade.exposure", -3, 3},
					{cl.Grade.Contrast, "clip.grade.contrast", -1, 1},
					{cl.Grade.Temperature, "clip.grade.temperature", -1, 1},
					{cl.Grade.Tint, "clip.grade.tint", -1, 1},
					{cl.Grade.Saturation, "clip.grade.saturation", -1, 2},
					{cl.Grade.Highlights, "clip.grade.highlights", -1, 1},
					{cl.Grade.Shadows, "clip.grade.shadows", -1, 1},
				} {
					if err := validateFiniteRange(pair.val, pair.name, pair.min, pair.max, "errors.editor.invalid_document"); err != nil {
						return err
					}
				}
			}
			if cl.Transform != nil {
				trf := cl.Transform
				for _, pair := range []struct {
					val  float64
					name string
					min  float64
					max  float64
				}{
					{trf.Scale, "clip.transform.scale", 0, 10},
					{trf.PosX, "clip.transform.pos_x", -2, 2},
					{trf.PosY, "clip.transform.pos_y", -2, 2},
					{trf.Rotation, "clip.transform.rotation", -360, 360},
					{trf.CropTop, "clip.transform.crop_top", 0, 0.95},
					{trf.CropBottom, "clip.transform.crop_bottom", 0, 0.95},
					{trf.CropLeft, "clip.transform.crop_left", 0, 0.95},
					{trf.CropRight, "clip.transform.crop_right", 0, 0.95},
				} {
					if err := validateFiniteRange(pair.val, pair.name, pair.min, pair.max, "errors.editor.invalid_document"); err != nil {
						return err
					}
				}
				if trf.CropTop+trf.CropBottom >= 0.98 || trf.CropLeft+trf.CropRight >= 0.98 {
					return apperr.Validation(fmt.Sprintf("clip %q crop sum must remain < 0.98", cl.ID)).
						WithMsg("errors.editor.invalid_document", nil)
				}
				if trf.ZoomMove != nil {
					zm := trf.ZoomMove
					for _, pair := range []struct {
						val  float64
						name string
						min  float64
						max  float64
					}{
						{zm.StartScale, "clip.transform.zoom_move.start_scale", 0, 10},
						{zm.EndScale, "clip.transform.zoom_move.end_scale", 0, 10},
						{zm.StartX, "clip.transform.zoom_move.start_x", -1, 1},
						{zm.StartY, "clip.transform.zoom_move.start_y", -1, 1},
						{zm.EndX, "clip.transform.zoom_move.end_x", -1, 1},
						{zm.EndY, "clip.transform.zoom_move.end_y", -1, 1},
					} {
						if err := validateFiniteRange(pair.val, pair.name, pair.min, pair.max, "errors.editor.invalid_document"); err != nil {
							return err
						}
					}
				}
			}
			if cl.FadeInMs < 0 || cl.FadeOutMs < 0 {
				return apperr.Validation(fmt.Sprintf("clip %q fade durations must be >= 0", cl.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if cl.FadeInCurve != "" && !cl.FadeInCurve.Valid() {
				return apperr.Validation(fmt.Sprintf("unsupported fade_in_curve %q", cl.FadeInCurve)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if cl.FadeOutCurve != "" && !cl.FadeOutCurve.Valid() {
				return apperr.Validation(fmt.Sprintf("unsupported fade_out_curve %q", cl.FadeOutCurve)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if cl.TransitionIn != nil {
				if !cl.TransitionIn.Kind.Valid() || cl.TransitionIn.DurationMs <= 0 {
					return apperr.Validation(fmt.Sprintf("clip %q has invalid transition_in", cl.ID)).
						WithMsg("errors.editor.invalid_document", nil)
				}
			}
			if len(cl.Keyframes) > 0 {
				kfs, err := NormalizeAndValidateKeyframes(cl.Keyframes, cl.Kind, cl.DurationMs)
				if err != nil {
					return err
				}
				cl.Keyframes = kfs
			} else if cl.Keyframes != nil {
				cl.Keyframes = nil
			}

			if (cl.Kind == ClipVideo || cl.Kind == ClipImage || cl.Kind == ClipAudio) &&
				cl.MediaPath == "" && cl.AssetID == "" && cl.MediaID == "" {
				return apperr.Validation(fmt.Sprintf("media clip %q requires media_path, asset_id, or media_id", cl.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if cl.Kind == ClipSolid && cl.SolidColor == "" {
				cl.SolidColor = "#000000"
			}
			if cl.Kind == ClipText {
				if cl.TextStyle == nil {
					cl.TextStyle = &TextStyle{}
				}
				cl.TextStyle.Speaker = strings.TrimSpace(cl.TextStyle.Speaker)
				cl.TextStyle.FontFamily = strings.TrimSpace(cl.TextStyle.FontFamily)
				cl.TextStyle.Color = strings.TrimSpace(cl.TextStyle.Color)
				cl.TextStyle.BgColor = strings.TrimSpace(cl.TextStyle.BgColor)
				if cl.TextStyle.FontSize <= 0 {
					cl.TextStyle.FontSize = 42
				}
				if cl.TextStyle.Color == "" {
					cl.TextStyle.Color = "#FFFFFF"
				}
				if err := validateFinitePtrRange(cl.TextStyle.PosX, "clip.text_style.pos_x", 0, 1, "errors.editor.invalid_document"); err != nil {
					return err
				}
				if err := validateFinitePtrRange(cl.TextStyle.PosY, "clip.text_style.pos_y", 0, 1, "errors.editor.invalid_document"); err != nil {
					return err
				}
				if cl.TextStyle.PosX == nil {
					v := 0.5
					cl.TextStyle.PosX = &v
				}
				if cl.TextStyle.PosY == nil {
					v := 0.88
					cl.TextStyle.PosY = &v
				}
			}
		}

		slices.SortStableFunc(tr.Clips, func(a, b Clip) int {
			if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
				return c
			}
			if c := cmp.Compare(a.DurationMs, b.DurationMs); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})

		for ci := 1; ci < len(tr.Clips); ci++ {
			prev := &tr.Clips[ci-1]
			cur := &tr.Clips[ci]
			prevEnd := prev.StartMs + prev.DurationMs
			overlap := prevEnd - cur.StartMs
			if overlap > 1 {
				return apperr.Validation(fmt.Sprintf("clips %q and %q overlap by %dms on track %q", prev.ID, cur.ID, overlap, tr.ID)).
					WithMsg("errors.editor.clip_overlap", map[string]any{"track_id": tr.ID})
			}
			if overlap > 0 {
				cur.StartMs = prevEnd
			}
		}
	}

	if doc.Markers == nil {
		doc.Markers = []Marker{}
	}
	seenMarkerIDs := make(map[string]bool, len(doc.Markers))
	for mi := range doc.Markers {
		mk := &doc.Markers[mi]
		mk.ID = strings.TrimSpace(mk.ID)
		mk.Name = strings.TrimSpace(mk.Name)
		mk.Color = strings.TrimSpace(mk.Color)
		if mk.ID == "" {
			return apperr.Validation("marker id is required").
				WithMsg("errors.editor.invalid_document", nil)
		}
		if seenMarkerIDs[mk.ID] {
			return apperr.Validation(fmt.Sprintf("duplicate marker id %q", mk.ID)).
				WithMsg("errors.editor.invalid_document", nil)
		}
		seenMarkerIDs[mk.ID] = true
		if mk.TimeMs < 0 {
			return apperr.Validation(fmt.Sprintf("marker %q time_ms must be >= 0", mk.ID)).
				WithMsg("errors.editor.invalid_document", nil)
		}
	}
	slices.SortStableFunc(doc.Markers, func(a, b Marker) int {
		if c := cmp.Compare(a.TimeMs, b.TimeMs); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	if doc.Captions != nil {
		doc.Captions.Style.FontFamily = strings.TrimSpace(doc.Captions.Style.FontFamily)
		doc.Captions.Style.Color = strings.TrimSpace(doc.Captions.Style.Color)
		doc.Captions.Style.HighlightColor = strings.TrimSpace(doc.Captions.Style.HighlightColor)
		doc.Captions.Style.BgColor = strings.TrimSpace(doc.Captions.Style.BgColor)
		if doc.Captions.Style.FontSize <= 0 {
			doc.Captions.Style.FontSize = 48
		}
		if doc.Captions.Style.Color == "" {
			doc.Captions.Style.Color = "#FFFFFF"
		}
		if doc.Captions.Style.HighlightColor == "" {
			doc.Captions.Style.HighlightColor = "#FACC15"
		}
		if doc.Captions.Style.PosY <= 0 || doc.Captions.Style.PosY > 1 {
			doc.Captions.Style.PosY = 0.86
		}
		seenCapIDs := make(map[string]bool, len(doc.Captions.Blocks))
		for bi := range doc.Captions.Blocks {
			blk := &doc.Captions.Blocks[bi]
			blk.ID = strings.TrimSpace(blk.ID)
			blk.ClipID = strings.TrimSpace(blk.ClipID)
			blk.Text = strings.TrimSpace(blk.Text)
			if blk.ID == "" {
				return apperr.Validation("caption block id is required").
					WithMsg("errors.editor.invalid_document", nil)
			}
			if seenCapIDs[blk.ID] {
				return apperr.Validation(fmt.Sprintf("duplicate caption block id %q", blk.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			seenCapIDs[blk.ID] = true
			if blk.StartMs < 0 {
				return apperr.Validation(fmt.Sprintf("caption block %q start_ms must be >= 0", blk.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if blk.EndMs <= blk.StartMs {
				return apperr.Validation(fmt.Sprintf("caption block %q end_ms must be greater than start_ms", blk.ID)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			for wi := range blk.Words {
				w := &blk.Words[wi]
				w.Text = strings.TrimSpace(w.Text)
				if w.StartMs < blk.StartMs {
					w.StartMs = blk.StartMs
				}
				if w.EndMs > blk.EndMs {
					w.EndMs = blk.EndMs
				}
				if w.EndMs < w.StartMs {
					w.EndMs = w.StartMs
				}
			}
		}
		slices.SortStableFunc(doc.Captions.Blocks, func(a, b CaptionBlock) int {
			if c := cmp.Compare(a.StartMs, b.StartMs); c != 0 {
				return c
			}
			if c := cmp.Compare(a.EndMs, b.EndMs); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}

	return nil
}

// TotalDurationMs computes the end timestamp of the latest clip across all tracks.
func TotalDurationMs(doc ProjectDocument) int64 {
	var maxEnd int64
	for _, tr := range doc.Tracks {
		for _, cl := range tr.Clips {
			if end := cl.StartMs + cl.DurationMs; end > maxEnd {
				maxEnd = end
			}
		}
	}
	return maxEnd
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneFloat64Ptr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneClip(c Clip) Clip {
	out := c
	out.Opacity = cloneFloat64Ptr(c.Opacity)
	out.Speed = cloneFloat64Ptr(c.Speed)
	if c.TextStyle != nil {
		ts := *c.TextStyle
		ts.PosX = cloneFloat64Ptr(c.TextStyle.PosX)
		ts.PosY = cloneFloat64Ptr(c.TextStyle.PosY)
		out.TextStyle = &ts
	}
	if c.SpeedRamp != nil {
		sr := *c.SpeedRamp
		sr.Points = slices.Clone(c.SpeedRamp.Points)
		out.SpeedRamp = &sr
	}
	if c.Grade != nil {
		g := *c.Grade
		g.LUTIntensity = cloneFloat64Ptr(c.Grade.LUTIntensity)
		out.Grade = &g
	}
	if c.Transform != nil {
		t := *c.Transform
		if c.Transform.ZoomMove != nil {
			zm := *c.Transform.ZoomMove
			t.ZoomMove = &zm
		}
		out.Transform = &t
	}
	if c.TransitionIn != nil {
		tr := *c.TransitionIn
		out.TransitionIn = &tr
	}
	out.Keyframes = CloneKeyframeTracks(c.Keyframes)
	return out
}

func normalizeMediaFolders(folders []string, media []MediaItem) []string {
	seen := make(map[string]struct{}, len(folders)+len(media))
	var out []string
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		if _, exists := seen[trimmed]; exists {
			return
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	for _, f := range folders {
		add(f)
	}
	for _, m := range media {
		add(m.Folder)
	}
	slices.Sort(out)
	return out
}

// CloneDocument produces a full deep copy of doc safe for concurrent mutation and undo snapshots.
func CloneDocument(doc ProjectDocument) ProjectDocument {
	out := doc
	out.InPointMs = cloneInt64Ptr(doc.InPointMs)
	out.OutPointMs = cloneInt64Ptr(doc.OutPointMs)
	out.MediaFolders = slices.Clone(doc.MediaFolders)
	out.MediaBin = make([]MediaItem, len(doc.MediaBin))
	for i, m := range doc.MediaBin {
		mCopy := m
		mCopy.SceneTags = slices.Clone(m.SceneTags)
		out.MediaBin[i] = mCopy
	}
	out.Tracks = make([]Track, len(doc.Tracks))
	for ti, tr := range doc.Tracks {
		trCopy := tr
		trCopy.Clips = make([]Clip, len(tr.Clips))
		for ci, cl := range tr.Clips {
			trCopy.Clips[ci] = cloneClip(cl)
		}
		out.Tracks[ti] = trCopy
	}
	out.Markers = slices.Clone(doc.Markers)
	if doc.Captions != nil {
		capCopy := *doc.Captions
		capCopy.Blocks = make([]CaptionBlock, len(doc.Captions.Blocks))
		for bi, blk := range doc.Captions.Blocks {
			bCopy := blk
			bCopy.Words = slices.Clone(blk.Words)
			capCopy.Blocks[bi] = bCopy
		}
		out.Captions = &capCopy
	}
	return out
}

// Slugify produces a lowercase ASCII kebab-case slug suitable for workspace directory names.
func Slugify(title string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if r <= unicode.MaxASCII {
				b.WriteRune(r)
				prevDash = false
				continue
			}
		}
		if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > MaxSlugLength {
		s = strings.TrimRight(s[:MaxSlugLength], "-")
	}
	if s == "" {
		return "editor-project"
	}
	return s
}
