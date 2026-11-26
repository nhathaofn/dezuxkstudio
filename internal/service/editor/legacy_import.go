// Package editor implements DezuxkStudio's standalone NLE Video Editor service,
// server-side bounded Undo/Redo stack, FFmpeg media cache pipeline, and studio importers.
package editor

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
)

type legacyTimelineDoc struct {
	Version    int           `json:"version"`
	FPS        float64       `json:"fps"`
	Width      int           `json:"width"`
	Height     int           `json:"height"`
	DuckBGM    bool          `json:"duck_bgm"`
	Tracks     []legacyTrack `json:"tracks"`
	VideoClips []legacyClip  `json:"video_clips"`
	AudioClips []legacyClip  `json:"audio_clips"`
	TextClips  []legacyClip  `json:"text_clips"`
}

type legacyTrack struct {
	ID     string       `json:"id"`
	Kind   string       `json:"kind"`
	Name   string       `json:"name"`
	Muted  bool         `json:"muted"`
	Volume *float64     `json:"volume"`
	Clips  []legacyClip `json:"clips"`
}

type legacyClip struct {
	ID            string   `json:"id"`
	TrackID       string   `json:"track_id"`
	Kind          string   `json:"kind"`
	ShotID        string   `json:"shot_id"`
	AssetID       string   `json:"asset_id"`
	MediaPath     string   `json:"media_path"`
	Name          string   `json:"name"`
	StartMs       int64    `json:"start_ms"`
	DurationMs    int64    `json:"duration_ms"`
	SourceStartMs int64    `json:"source_start_ms"`
	SourceDurMs   int64    `json:"source_dur_ms"`
	Volume        *float64 `json:"volume"`
	Muted         bool     `json:"muted"`
	Opacity       *float64 `json:"opacity"`
	Text          string   `json:"text"`
	Speaker       string   `json:"speaker"`
	FontFamily    string   `json:"font_family"`
	Bold          bool     `json:"bold"`
	FontSize      int      `json:"font_size"`
	Color         string   `json:"color"`
	BgColor       string   `json:"bg_color"`
	PosX          *float64 `json:"pos_x"`
	PosY          *float64 `json:"pos_y"`
}

// ImportLegacyTimelineJSON converts a legacy Studio Stage 5 v1 timeline.json payload
// (1-way migration) into a normalized schema v2 ProjectDocument without depending on deleted v1 types.
func ImportLegacyTimelineJSON(data []byte, fallbackFPS float64) (domaineditor.ProjectDocument, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return domaineditor.ProjectDocument{}, apperr.Validation("legacy timeline json is empty")
	}
	var legacy legacyTimelineDoc
	if err := json.Unmarshal(data, &legacy); err != nil {
		return domaineditor.ProjectDocument{}, apperr.Wrap(apperr.CodeValidation, "parse legacy timeline.json", err)
	}

	w := legacy.Width
	h := legacy.Height
	if w < domaineditor.MinDim || h < domaineditor.MinDim {
		w, h = domaineditor.DefaultWidth, domaineditor.DefaultHeight
	}
	fps := legacy.FPS
	if fps < domaineditor.MinFPS || fps > domaineditor.MaxFPS {
		fps = fallbackFPS
	}
	if fps < domaineditor.MinFPS || fps > domaineditor.MaxFPS {
		fps = domaineditor.DefaultFPS
	}

	doc := domaineditor.NewEmptyDocument(w, h, fps)
	doc.Tracks = nil

	mediaByPath := map[string]string{}
	addMedia := func(path, assetID, name string, kind domaineditor.ClipKind, durMs int64) string {
		trimmed := strings.TrimSpace(path)
		if strings.ContainsRune(trimmed, 0) {
			return ""
		}
		clean := filepath.Clean(trimmed)
		if clean == "" || clean == "." {
			return ""
		}
		if existingID, ok := mediaByPath[clean]; ok {
			return existingID
		}
		id := fmt.Sprintf("m-leg-%d", len(doc.MediaBin)+1)
		title := strings.TrimSpace(name)
		if title == "" {
			title = filepath.Base(clean)
		}
		doc.MediaBin = append(doc.MediaBin, domaineditor.MediaItem{
			ID:         id,
			AssetID:    assetID,
			MediaPath:  clean,
			Name:       title,
			Kind:       kind,
			DurationMs: durMs,
			Width:      doc.Width,
			Height:     doc.Height,
			FPS:        doc.FPS,
			HasAudio:   kind == domaineditor.ClipAudio || kind == domaineditor.ClipVideo,
		})
		mediaByPath[clean] = id
		return id
	}

	// Normalize legacy tracks or flat clip slices into tracks first.
	srcTracks := legacy.Tracks
	if len(srcTracks) == 0 {
		if len(legacy.VideoClips) > 0 {
			srcTracks = append(srcTracks, legacyTrack{ID: "v1", Kind: "video", Name: "Video 1", Clips: legacy.VideoClips})
		}
		if len(legacy.TextClips) > 0 {
			srcTracks = append(srcTracks, legacyTrack{ID: "t1", Kind: "text", Name: "Text Overlay", Clips: legacy.TextClips})
		}
		if len(legacy.AudioClips) > 0 {
			srcTracks = append(srcTracks, legacyTrack{ID: "a1", Kind: "audio", Name: "Audio 1", Clips: legacy.AudioClips})
		}
	}

	vSeq, aSeq := 0, 0
	var primaryAudioTrackID string
	for _, lt := range srcTracks {
		kindLower := strings.ToLower(strings.TrimSpace(lt.Kind))
		trKind := domaineditor.TrackVideo
		switch kindLower {
		case "audio":
			aSeq++
			trKind = domaineditor.TrackAudio
		default:
			vSeq++
			trKind = domaineditor.TrackVideo
		}
		trID := strings.TrimSpace(lt.ID)
		if trKind == domaineditor.TrackVideo && (trID == "" || kindLower == "text") {
			trID = fmt.Sprintf("v%d", vSeq)
		} else if trKind == domaineditor.TrackAudio && trID == "" {
			trID = fmt.Sprintf("a%d", aSeq)
		}
		if trKind == domaineditor.TrackAudio && primaryAudioTrackID == "" {
			primaryAudioTrackID = trID
		}

		trGainDB, trVolMuted := linearVolToGainDB(lt.Volume)
		tr := domaineditor.Track{
			ID:     trID,
			Kind:   trKind,
			Name:   strings.TrimSpace(lt.Name),
			Muted:  lt.Muted || trVolMuted,
			GainDB: trGainDB,
			Clips:  []domaineditor.Clip{},
		}
		if tr.Name == "" {
			if trKind == domaineditor.TrackAudio {
				tr.Name = fmt.Sprintf("Audio %d", aSeq)
			} else {
				tr.Name = fmt.Sprintf("Video %d", vSeq)
			}
		}
		if trKind == domaineditor.TrackAudio && legacy.DuckBGM && strings.Contains(strings.ToLower(tr.Name), "bgm") && primaryAudioTrackID != "" && primaryAudioTrackID != tr.ID {
			tr.DuckUnderTrackID = primaryAudioTrackID
			tr.DuckDB = -8.0
		}

		for ci, lc := range lt.Clips {
			if lc.DurationMs <= 0 {
				continue
			}
			clKind := convertLegacyClipKind(kindLower, lc.Kind)
			if trKind == domaineditor.TrackAudio {
				clKind = domaineditor.ClipAudio
			} else if kindLower == "text" || lc.Text != "" {
				clKind = domaineditor.ClipText
			}

			cid := strings.TrimSpace(lc.ID)
			if cid == "" {
				cid = fmt.Sprintf("%s-c%d", tr.ID, ci+1)
			}
			clGainDB, clVolMuted := linearVolToGainDB(lc.Volume)
			var mediaID string
			var cleanMedia string
			if clKind == domaineditor.ClipVideo || clKind == domaineditor.ClipAudio || clKind == domaineditor.ClipImage {
				rawMedia := strings.TrimSpace(lc.MediaPath)
				if strings.ContainsRune(rawMedia, 0) {
					return domaineditor.ProjectDocument{}, apperr.Validation("legacy clip media_path contains invalid characters")
				}
				cleanMedia = filepath.Clean(rawMedia)
				mediaID = addMedia(cleanMedia, lc.AssetID, lc.Name, clKind, maxInt64Legacy(lc.SourceDurMs, lc.DurationMs))
			}

			cl := domaineditor.Clip{
				ID:            cid,
				TrackID:       tr.ID,
				Kind:          clKind,
				MediaID:       mediaID,
				AssetID:       lc.AssetID,
				MediaPath:     cleanMedia,
				ShotID:        lc.ShotID,
				Name:          strings.TrimSpace(lc.Name),
				StartMs:       lc.StartMs,
				DurationMs:    lc.DurationMs,
				SourceStartMs: lc.SourceStartMs,
				SourceDurMs:   lc.SourceDurMs,
				GainDB:        clGainDB,
				Muted:         lc.Muted || clVolMuted,
				Opacity:       lc.Opacity,
			}
			if cl.Name == "" {
				if clKind == domaineditor.ClipText {
					cl.Name = "Title"
				} else if cleanMedia != "" {
					cl.Name = filepath.Base(cleanMedia)
				} else {
					cl.Name = cid
				}
			}
			if clKind == domaineditor.ClipText {
				cl.TextStyle = &domaineditor.TextStyle{
					Text:       lc.Text,
					Speaker:    lc.Speaker,
					FontFamily: lc.FontFamily,
					Bold:       lc.Bold,
					FontSize:   lc.FontSize,
					Color:      lc.Color,
					BgColor:    lc.BgColor,
					PosX:       lc.PosX,
					PosY:       lc.PosY,
				}
			}
			tr.Clips = append(tr.Clips, cl)
		}
		doc.Tracks = append(doc.Tracks, tr)
	}

	// Ensure at least V1 and A1 exist.
	hasV, hasA := false, false
	for _, tr := range doc.Tracks {
		if tr.Kind == domaineditor.TrackVideo {
			hasV = true
		} else if tr.Kind == domaineditor.TrackAudio {
			hasA = true
		}
	}
	if !hasV {
		doc.Tracks = append([]domaineditor.Track{{ID: "v1", Kind: domaineditor.TrackVideo, Name: "Video 1", Clips: []domaineditor.Clip{}}}, doc.Tracks...)
	}
	if !hasA {
		doc.Tracks = append(doc.Tracks, domaineditor.Track{ID: "a1", Kind: domaineditor.TrackAudio, Name: "Audio 1", Clips: []domaineditor.Clip{}})
	}

	if err := domaineditor.ValidateAndNormalize(&doc, domaineditor.DefaultMaxDim); err != nil {
		return domaineditor.ProjectDocument{}, err
	}
	return doc, nil
}

func convertLegacyClipKind(trackKind, clipKind string) domaineditor.ClipKind {
	k := strings.ToLower(strings.TrimSpace(clipKind))
	switch k {
	case "video":
		return domaineditor.ClipVideo
	case "audio":
		return domaineditor.ClipAudio
	case "image":
		return domaineditor.ClipImage
	case "text", "subtitle":
		return domaineditor.ClipText
	case "solid":
		return domaineditor.ClipSolid
	}
	switch trackKind {
	case "audio":
		return domaineditor.ClipAudio
	case "text":
		return domaineditor.ClipText
	default:
		return domaineditor.ClipVideo
	}
}

func linearVolToGainDB(v *float64) (float64, bool) {
	if v == nil {
		return 0, false
	}
	val := *v
	if val <= 0.001 {
		return 0, true
	}
	db := 20.0 * math.Log10(val)
	if db < domaineditor.MinGainDB {
		db = domaineditor.MinGainDB
	}
	if db > domaineditor.MaxGainDB {
		db = domaineditor.MaxGainDB
	}
	return math.Round(db*100) / 100, false
}

func maxInt64Legacy(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
