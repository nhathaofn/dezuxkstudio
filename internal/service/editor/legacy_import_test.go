package editor

import (
	"testing"

	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
)

func TestImportLegacyTimelineJSON_ConvertsTracksTextAndDucking(t *testing.T) {
	raw := `{
		"version": 1,
		"fps": 24,
		"width": 1280,
		"height": 720,
		"duck_bgm": true,
		"tracks": [
			{
				"id": "v1",
				"kind": "video",
				"name": "Video",
				"clips": [
					{"id": "c1", "kind": "video", "shot_id": "s1", "media_path": "shots/s1.mp4", "start_ms": 0, "duration_ms": 3000}
				]
			},
			{
				"id": "t1",
				"kind": "text",
				"name": "Subtitles",
				"clips": [
					{"id": "tx1", "text": "Scene One", "speaker": "Narrator", "font_size": 42, "color": "#FFFFFF", "start_ms": 200, "duration_ms": 2000}
				]
			},
			{
				"id": "a1",
				"kind": "audio",
				"name": "Dialogue",
				"clips": [
					{"id": "vo1", "media_path": "audio/vo.wav", "start_ms": 0, "duration_ms": 2500, "volume": 1.0}
				]
			},
			{
				"id": "a2",
				"kind": "audio",
				"name": "BGM Music",
				"clips": [
					{"id": "bgm1", "media_path": "audio/bgm.mp3", "start_ms": 0, "duration_ms": 3000, "volume": 0.5}
				]
			}
		]
	}`

	doc, err := ImportLegacyTimelineJSON([]byte(raw), 30)
	if err != nil {
		t.Fatalf("ImportLegacyTimelineJSON failed: %v", err)
	}
	if doc.SchemaVersion != domaineditor.SchemaVersion || doc.Width != 1280 || doc.FPS != 24 {
		t.Fatalf("unexpected sequence metadata: %+v", doc)
	}
	if len(doc.Tracks) != 4 {
		t.Fatalf("expected 4 tracks, got %d", len(doc.Tracks))
	}
	// Text track t1 promoted to video overlay track v2 with ClipText + TextStyle.
	textTrack := doc.Tracks[1]
	if textTrack.Kind != domaineditor.TrackVideo || len(textTrack.Clips) != 1 || textTrack.Clips[0].Kind != domaineditor.ClipText {
		t.Fatalf("expected text track converted to TrackVideo with ClipText, got %+v", textTrack)
	}
	if textTrack.Clips[0].TextStyle == nil || textTrack.Clips[0].TextStyle.Text != "Scene One" {
		t.Fatalf("missing TextStyle on converted clip: %+v", textTrack.Clips[0])
	}
	// BGM track should duck under a1 when duck_bgm was true.
	bgmTrack := doc.Tracks[3]
	if bgmTrack.DuckUnderTrackID != "a1" {
		t.Fatalf("expected BGM duck_under_track_id=a1, got %q", bgmTrack.DuckUnderTrackID)
	}
	// 0.5 linear volume ~= -6.02 dB.
	if bgmTrack.Clips[0].GainDB > -5.5 || bgmTrack.Clips[0].GainDB < -6.5 {
		t.Fatalf("expected ~ -6dB gain for volume=0.5, got %.2f", bgmTrack.Clips[0].GainDB)
	}
	if len(doc.MediaBin) != 3 {
		t.Fatalf("expected 3 media bin items, got %d", len(doc.MediaBin))
	}
}

func TestImportLegacyTimelineJSON_FlatArraysValidationAndMutedVolume(t *testing.T) {
	// Empty and invalid JSON rejected cleanly.
	if _, err := ImportLegacyTimelineJSON([]byte("   \n\t "), 30); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for empty legacy JSON, got %v", err)
	}
	if _, err := ImportLegacyTimelineJSON([]byte("{invalid"), 30); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for corrupt legacy JSON, got %v", err)
	}

	// NUL byte in clip media_path rejected cleanly.
	nulJSON := `{"tracks":[{"id":"v1","kind":"video","clips":[{"id":"c1","media_path":"bad\u0000.mp4","start_ms":0,"duration_ms":1000}]}]}`
	if _, err := ImportLegacyTimelineJSON([]byte(nulJSON), 30); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for NUL media_path, got %v", err)
	}

	// Flat top-level video_clips / audio_clips / text_clips schema + volume <= 0.001 mute conversion.
	flatJSON := `{
		"version": 1,
		"duck_bgm": true,
		"video_clips": [
			{"id":"fv1","media_path":"v/shot.mp4","start_ms":0,"duration_ms":3000,"opacity":0.75}
		],
		"audio_clips": [
			{"id":"fa1","media_path":"a/bgm.wav","start_ms":0,"duration_ms":3000,"volume":0.0}
		],
		"text_clips": [
			{"id":"ft1","text":"Title Card","pos_x":0.5,"pos_y":0.2,"start_ms":100,"duration_ms":1500}
		]
	}`
	doc, err := ImportLegacyTimelineJSON([]byte(flatJSON), 25)
	if err != nil {
		t.Fatalf("flat legacy import failed: %v", err)
	}
	if doc.FPS != 25 {
		t.Fatalf("expected fallbackFPS=25 when omitted, got %.2f", doc.FPS)
	}
	var sawVideo, sawAudio, sawText bool
	for _, tr := range doc.Tracks {
		for _, cl := range tr.Clips {
			switch cl.ID {
			case "fv1":
				sawVideo = cl.Opacity != nil && *cl.Opacity == 0.75
			case "fa1":
				sawAudio = cl.Muted && cl.GainDB == 0
			case "ft1":
				sawText = cl.TextStyle != nil && cl.TextStyle.Text == "Title Card" && cl.TextStyle.PosY != nil && *cl.TextStyle.PosY == 0.2
			}
		}
	}
	if !sawVideo || !sawAudio || !sawText {
		t.Fatalf("missing expected flat-array converted clips (vid=%v aud=%v txt=%v) in %+v", sawVideo, sawAudio, sawText, doc.Tracks)
	}
}
