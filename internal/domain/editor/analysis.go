package editor

import (
	"app/internal/apperr"
	"strings"
)

// LoudnessTarget specifies the mastering integrated loudness target applied during export (Phase 2).
type LoudnessTarget string

const (
	LoudnessRaw         LoudnessTarget = "raw"
	LoudnessYouTube     LoudnessTarget = "youtube"
	LoudnessPodcast     LoudnessTarget = "podcast"
	LoudnessBroadcast   LoudnessTarget = "broadcast"
	LoudnessBroadcastUS LoudnessTarget = "broadcast_us"
)

// LoudnessTargets returns all supported export loudness targets in canonical order.
func LoudnessTargets() []LoudnessTarget {
	return []LoudnessTarget{
		LoudnessRaw,
		LoudnessYouTube,
		LoudnessPodcast,
		LoudnessBroadcast,
		LoudnessBroadcastUS,
	}
}

// Valid reports whether t is a supported LoudnessTarget.
func (t LoudnessTarget) Valid() bool {
	switch t {
	case LoudnessRaw, LoudnessYouTube, LoudnessPodcast, LoudnessBroadcast, LoudnessBroadcastUS:
		return true
	default:
		return false
	}
}

// TargetLUFS maps the loudness target enum to integrated LUFS (false when raw/disabled).
func (t LoudnessTarget) TargetLUFS() (float64, bool) {
	switch t {
	case LoudnessYouTube:
		return -14.0, true
	case LoudnessPodcast:
		return -16.0, true
	case LoudnessBroadcast:
		return -23.0, true
	case LoudnessBroadcastUS:
		return -24.0, true
	default:
		return 0, false
	}
}

// MediaBeatsAnalysis stores pure-Go DSP beat and bar grid detections for an audio/video item (Phase 3).
type MediaBeatsAnalysis struct {
	BPM        float64 `json:"bpm"`
	Confidence float64 `json:"confidence"`
	DurationMs int64   `json:"duration_ms"`
	BeatsMs    []int64 `json:"beats_ms"`
	BarsMs     []int64 `json:"bars_ms"`
}

// MediaTranscriptAnalysis stores word-level timed transcription segments for an audio/video item (Phase 3).
type MediaTranscriptAnalysis struct {
	Language string         `json:"language,omitempty"`
	Engine   string         `json:"engine"`
	Text     string         `json:"text"`
	Blocks   []CaptionBlock `json:"blocks"`
}

// Validate checks optional scene tags and transcript text integrity.
func (a *MediaTranscriptAnalysis) Normalize() error {
	if a == nil {
		return apperr.Validation("transcript analysis is required")
	}
	a.Language = strings.TrimSpace(a.Language)
	a.Engine = strings.TrimSpace(a.Engine)
	a.Text = strings.TrimSpace(a.Text)
	if a.Blocks == nil {
		a.Blocks = []CaptionBlock{}
	}
	for i := range a.Blocks {
		b := &a.Blocks[i]
		b.ID = strings.TrimSpace(b.ID)
		b.Text = strings.TrimSpace(b.Text)
		if b.StartMs < 0 {
			b.StartMs = 0
		}
		if b.EndMs <= b.StartMs {
			b.EndMs = b.StartMs + 500
		}
	}
	return nil
}
