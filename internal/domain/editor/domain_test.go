package editor

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"app/internal/apperr"
)

// BenchmarkCloneDocument measures one full copy, including the copy previously
// made before ApplyOps for every undo entry.
func BenchmarkCloneDocument(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("%d_clips", n), func(b *testing.B) {
			doc := NewEmptyDocument(1920, 1080, 30)
			for i := 0; i < n; i++ {
				doc.Tracks[0].Clips = append(doc.Tracks[0].Clips, Clip{
					ID: fmt.Sprintf("c%d", i), TrackID: "v1", Kind: ClipSolid,
					StartMs: int64(i) * 1000, DurationMs: 1000, SolidColor: "#112233",
				})
			}
			b.ReportAllocs()
			for b.Loop() {
				_ = CloneDocument(doc)
			}
		})
	}
}

func TestValidateAndNormalize(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	doc.Tracks[0].Clips = []Clip{
		{ID: "c2", TrackID: "v1", Kind: ClipImage, Name: "Two", StartMs: 3999, DurationMs: 1000, MediaPath: "b.png"},
		{ID: "c1", TrackID: "v1", Kind: ClipVideo, Name: "One", StartMs: 0, DurationMs: 4000, MediaPath: "a.mp4"},
		{ID: "c3", TrackID: "v1", Kind: ClipSolid, Name: "Black", StartMs: 5000, DurationMs: 500},
	}
	if err := ValidateAndNormalize(&doc, 0); err != nil {
		t.Fatalf("expected valid document with 1ms rounding snap, got %v", err)
	}
	if doc.Tracks[0].Clips[0].ID != "c1" || doc.Tracks[0].Clips[1].StartMs != 4000 {
		t.Fatalf("expected sorted clips with 1ms snap to 4000ms, got %+v", doc.Tracks[0].Clips)
	}
	if doc.Tracks[0].Clips[2].SolidColor != "#000000" {
		t.Fatalf("expected default solid color #000000, got %q", doc.Tracks[0].Clips[2].SolidColor)
	}

	// Reject >1ms overlap.
	doc.Tracks[0].Clips[1].StartMs = 3990
	if err := ValidateAndNormalize(&doc, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected ERR_VALIDATION on 10ms overlap, got %v", err)
	}

	// Reject audio clip on video track.
	badKind := NewEmptyDocument(1280, 720, 24)
	badKind.Tracks[0].Clips = []Clip{{ID: "bad", TrackID: "v1", Kind: ClipAudio, Name: "Bad", StartMs: 0, DurationMs: 1000, MediaPath: "a.wav"}}
	if err := ValidateAndNormalize(&badKind, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected ERR_VALIDATION for audio on video track, got %v", err)
	}
}

func TestApplyOps_OverwriteAllFourCases(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	// Base clips: [0..4000], [5000..10000], [11000..13000]
	_, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "a", Kind: ClipVideo, Name: "A", StartMs: 0, DurationMs: 4000, MediaPath: "a.mp4", SourceDurMs: 10000}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "b", Kind: ClipVideo, Name: "B", StartMs: 5000, DurationMs: 5000, MediaPath: "b.mp4", SourceDurMs: 10000}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "c", Kind: ClipVideo, Name: "C", StartMs: 11000, DurationMs: 2000, MediaPath: "c.mp4", SourceDurMs: 10000}},
	}, 0)
	if err != nil {
		t.Fatalf("seed clips failed: %v", err)
	}

	// 1) Middle split: [6000..8000] splits B [5000..10000] into [5000..6000] and [8000..10000]
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "mid", Kind: ClipImage, Name: "Mid", StartMs: 6000, DurationMs: 2000, MediaPath: "m.png"}},
	}, 0); err != nil {
		t.Fatalf("middle split failed: %v", err)
	}
	clips := doc.Tracks[0].Clips
	if len(clips) != 5 || clips[1].ID != "b" || clips[1].DurationMs != 1000 || clips[2].ID != "mid" || clips[3].StartMs != 8000 || clips[3].SourceStartMs != 3000 || clips[3].DurationMs != 2000 {
		t.Fatalf("unexpected middle overwrite result: %+v", clips)
	}

	// 2) Full cover + right/left trims: [3000..11500] removes B-left, mid, B-right; trims A to 3000ms and C start to 11500ms.
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "big", Kind: ClipSolid, Name: "Big", StartMs: 3000, DurationMs: 8500, SolidColor: "#112233"}},
	}, 0); err != nil {
		t.Fatalf("cover+trim overwrite failed: %v", err)
	}
	clips = doc.Tracks[0].Clips
	if len(clips) != 3 {
		t.Fatalf("expected 3 clips after overwrite, got %d: %+v", len(clips), clips)
	}
	if clips[0].ID != "a" || clips[0].DurationMs != 3000 {
		t.Fatalf("expected A trimmed to 3000ms, got %+v", clips[0])
	}
	if clips[1].ID != "big" || clips[1].StartMs != 3000 || clips[1].DurationMs != 8500 {
		t.Fatalf("expected big [3000..11500], got %+v", clips[1])
	}
	if clips[2].ID != "c" || clips[2].StartMs != 11500 || clips[2].DurationMs != 1500 || clips[2].SourceStartMs != 500 {
		t.Fatalf("expected C trimmed head to 11500ms/1500ms/src 500ms, got %+v", clips[2])
	}
}

func TestApplyOps_LinkedClipsSplitMoveTrimDeleteDetachAndRipple(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	// Add linked video+audio clip [0..6000]
	_, err := ApplyOps(&doc, []EditOp{
		{
			Op:          OpAddClip,
			TrackID:     "v1",
			LinkedAudio: true,
			Clip: &Clip{
				ID:          "shot1",
				Kind:        ClipVideo,
				Name:        "Shot 1",
				StartMs:     0,
				DurationMs:  6000,
				MediaPath:   "shot1.mp4",
				SourceDurMs: 10000,
			},
		},
	}, 0)
	if err != nil {
		t.Fatalf("add linked clip failed: %v", err)
	}
	vClip := doc.Tracks[0].Clips[0]
	aClip := doc.Tracks[1].Clips[0]
	if !vClip.Muted || vClip.LinkID == "" || aClip.LinkID != vClip.LinkID || aClip.ID != "shot1-aud" {
		t.Fatalf("expected linked pair shot1 & shot1-aud, got v=%+v a=%+v", vClip, aClip)
	}

	// Move video clip -> moves linked audio too.
	start1000 := int64(1000)
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpMoveClip, ClipID: "shot1", StartMs: &start1000}}, 0); err != nil {
		t.Fatalf("move linked clip failed: %v", err)
	}
	if doc.Tracks[0].Clips[0].StartMs != 1000 || doc.Tracks[1].Clips[0].StartMs != 1000 {
		t.Fatalf("expected both linked clips moved to 1000ms, got v=%d a=%d", doc.Tracks[0].Clips[0].StartMs, doc.Tracks[1].Clips[0].StartMs)
	}

	// Split at 3500ms -> splits both video and audio, creates fresh shared LinkID on right pair.
	splitAt := int64(3500)
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpSplitClip, ClipID: "shot1", SplitTimeMs: &splitAt}}, 0); err != nil {
		t.Fatalf("split linked clip failed: %v", err)
	}
	if len(doc.Tracks[0].Clips) != 2 || len(doc.Tracks[1].Clips) != 2 {
		t.Fatalf("expected 2 video and 2 audio clips after split, got v=%d a=%d", len(doc.Tracks[0].Clips), len(doc.Tracks[1].Clips))
	}
	vRight := doc.Tracks[0].Clips[1]
	aRight := doc.Tracks[1].Clips[1]
	if vRight.StartMs != 3500 || vRight.DurationMs != 3500 || vRight.SourceStartMs != 2500 || vRight.LinkID == "" || vRight.LinkID != aRight.LinkID || vRight.LinkID == doc.Tracks[0].Clips[0].LinkID {
		t.Fatalf("unexpected split right pair: v=%+v a=%+v", vRight, aRight)
	}

	// Trim right video clip start to 4000ms -> linked audio right clip also trims to 4000ms.
	trimStart := int64(4000)
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpTrimClip, ClipID: vRight.ID, StartMs: &trimStart}}, 0); err != nil {
		t.Fatalf("trim linked clip failed: %v", err)
	}
	if doc.Tracks[0].Clips[1].DurationMs != 3000 || doc.Tracks[0].Clips[1].SourceStartMs != 3000 ||
		doc.Tracks[1].Clips[1].StartMs != 4000 || doc.Tracks[1].Clips[1].DurationMs != 3000 {
		t.Fatalf("linked trim mismatch: v=%+v a=%+v", doc.Tracks[0].Clips[1], doc.Tracks[1].Clips[1])
	}

	// Detach audio on left pair, then ripple delete left video clip only -> audio left remains, right video shifts left by 2500ms!
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDetachAudio, ClipID: "shot1"}}, 0); err != nil {
		t.Fatalf("detach_audio failed: %v", err)
	}
	if doc.Tracks[0].Clips[0].LinkID != "" || doc.Tracks[1].Clips[0].LinkID != "" {
		t.Fatalf("expected link_id cleared after detach_audio")
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDeleteClips, ClipIDs: []string{"shot1"}, Ripple: true}}, 0); err != nil {
		t.Fatalf("ripple delete failed: %v", err)
	}
	if len(doc.Tracks[0].Clips) != 1 || doc.Tracks[0].Clips[0].StartMs != 1500 || len(doc.Tracks[1].Clips) != 2 {
		t.Fatalf("unexpected state after detach+ripple delete: v=%+v a=%+v", doc.Tracks[0].Clips, doc.Tracks[1].Clips)
	}

	// Close gaps on v1 compacts vRight to 0ms.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpCloseGaps, TrackID: "v1"}}, 0); err != nil {
		t.Fatalf("close_gaps failed: %v", err)
	}
	if doc.Tracks[0].Clips[0].StartMs != 0 {
		t.Fatalf("expected close_gaps to move vRight to 0ms, got %d", doc.Tracks[0].Clips[0].StartMs)
	}
}

func TestApplyOps_LockedTrackAndTracksMarkersInOut(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 29.97)
	locked := true
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpUpdateTrack, TrackID: "v1", TrackLocked: &locked},
	}, 0); err != nil {
		t.Fatalf("lock track failed: %v", err)
	}

	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "x", Kind: ClipSolid, Name: "X", StartMs: 0, DurationMs: 1000}},
	}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected ERR_VALIDATION adding clip to locked track, got %v", err)
	}

	inMs, outMs := int64(500), int64(2500)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddTrack, TrackKind: TrackVideo},
		{Op: OpAddMarker, Marker: &Marker{ID: "m1", TimeMs: 1200, Name: "Beat 1", Color: "#38BDF8"}},
		{Op: OpSetInOut, InPointMs: &inMs, OutPointMs: &outMs},
	}, 0); err != nil {
		t.Fatalf("add track/marker/inout failed: %v", err)
	}
	if len(doc.Tracks) != 3 || doc.Tracks[1].ID != "v2" || len(doc.Markers) != 1 || *doc.InPointMs != 500 || *doc.OutPointMs != 2500 {
		t.Fatalf("unexpected track/marker/inout state: tracks=%d markers=%d in=%v out=%v", len(doc.Tracks), len(doc.Markers), doc.InPointMs, doc.OutPointMs)
	}
}

func TestPhase23_GradeTransformSpeedAndCaptionSyncOps(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	_, err := ApplyOps(&doc, []EditOp{
		{
			Op:      OpAddClip,
			TrackID: "v1",
			Clip: &Clip{
				ID:         "c1",
				Kind:       ClipVideo,
				MediaPath:  "shot1.mp4",
				Name:       "Shot 1",
				StartMs:    0,
				DurationMs: 4000,
			},
		},
		{
			Op:      OpAddClip,
			TrackID: "v1",
			Clip: &Clip{
				ID:         "c2",
				Kind:       ClipSolid,
				Name:       "Tail",
				StartMs:    4000,
				DurationMs: 2000,
				SolidColor: "#111111",
			},
		},
	}, 0)
	if err != nil {
		t.Fatalf("add clips failed: %v", err)
	}

	spd := 1.5
	fadeIn := int64(300)
	fadeCurve := FadeSCurve
	grade := &ColorGrade{LookID: "cinematic", Exposure: 0.4, Saturation: 0.15}
	trf := &ClipTransform{Scale: 1.2, CropTop: 0.1, ZoomMove: &ZoomMove{Enabled: true, StartScale: 1.0, EndScale: 1.25}}
	trans := &ClipTransition{Kind: TransitionDissolve, DurationMs: 500}

	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op:           OpUpdateClip,
			ClipID:       "c2",
			Speed:        &spd,
			FadeInMs:     &fadeIn,
			FadeInCurve:  &fadeCurve,
			Grade:        grade,
			Transform:    trf,
			TransitionIn: trans,
		},
	}, 0); err != nil {
		t.Fatalf("update phase2 fields failed: %v", err)
	}
	c2 := doc.Tracks[0].Clips[1]
	resolved := ResolveLookGrade(c2.Grade)
	if resolved.Exposure <= 0.3 || c2.FadeInCurve != FadeSCurve || c2.TransitionIn.Kind != TransitionDissolve {
		t.Fatalf("unexpected resolved phase2 state: grade=%+v c2=%+v", resolved, c2)
	}

	// Verify SpeedRamp evaluation & source offset integration.
	ramp := &SpeedRamp{
		Ease: "smooth",
		Points: []SpeedRampPoint{
			{TimeRatio: 0, Speed: 1.0},
			{TimeRatio: 0.5, Speed: 0.5},
			{TimeRatio: 1.0, Speed: 2.0},
		},
	}
	if mid := EvaluateSpeedRamp(nil, ramp, 0.5); mid < 0.49 || mid > 0.51 {
		t.Fatalf("expected midpoint speed ~0.5, got %v", mid)
	}
	rampClip := Clip{DurationMs: 2000, SourceStartMs: 100, SpeedRamp: ramp}
	if off := SpeedRampSourceOffsetMs(rampClip, 2000); off <= 1500 {
		t.Fatalf("expected integrated speed ramp offset > 1500, got %d", off)
	}

	// Verify Captions track sync on SplitClip and Ripple Delete.
	enabled := true
	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op:              OpUpdateCaptions,
			CaptionsEnabled: &enabled,
			CaptionBlocks: []CaptionBlock{
				{
					ID:      "cap-1",
					ClipID:  "c1",
					StartMs: 0,
					EndMs:   3000,
					Text:    "hello world",
					Words: []CaptionWord{
						{Text: "hello", StartMs: 200, EndMs: 900},
						{Text: "world", StartMs: 1600, EndMs: 2800},
					},
				},
			},
		},
	}, 0); err != nil {
		t.Fatalf("update captions failed: %v", err)
	}

	splitAt := int64(1500)
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpSplitClip, ClipID: "c1", SplitTimeMs: &splitAt}}, 0); err != nil {
		t.Fatalf("split clip with caption failed: %v", err)
	}
	if doc.Captions == nil || len(doc.Captions.Blocks) != 2 {
		t.Fatalf("expected caption block split into 2 blocks, got %+v", doc.Captions)
	}
	if doc.Captions.Blocks[0].Text != "hello" || doc.Captions.Blocks[1].Text != "world" || doc.Captions.Blocks[1].ClipID != "c1-part" {
		t.Fatalf("unexpected split caption blocks: %+v", doc.Captions.Blocks)
	}

	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDeleteClips, ClipIDs: []string{"c1"}, Ripple: true}}, 0); err != nil {
		t.Fatalf("ripple delete with caption failed: %v", err)
	}
	if len(doc.Captions.Blocks) != 1 || doc.Captions.Blocks[0].ClipID != "c1-part" || doc.Captions.Blocks[0].StartMs != 0 {
		t.Fatalf("expected remaining caption shifted left to 0ms on ripple delete, got %+v", doc.Captions.Blocks)
	}
}

func TestApplyOps_MissingSevenOps(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	doc.MediaBin = []MediaItem{
		{ID: "m1", MediaPath: "a.mp4", Name: "Clip A", Kind: ClipVideo, DurationMs: 5000, HasAudio: true},
		{ID: "m2", MediaPath: "unused.wav", Name: "Unused", Kind: ClipAudio, DurationMs: 3000, HasAudio: true},
	}

	// Seed linked clip + extra track + marker + caption bound to v2 clip.
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddTrack, TrackID: "v2", TrackKind: TrackVideo},
		{Op: OpAddClip, TrackID: "v1", LinkedAudio: true, Clip: &Clip{
			ID: "c1", Kind: ClipVideo, MediaID: "m1", MediaPath: "a.mp4", Name: "C1", StartMs: 0, DurationMs: 2000, SourceDurMs: 5000,
		}},
		{Op: OpAddClip, TrackID: "v2", Clip: &Clip{
			ID: "c-v2", Kind: ClipSolid, Name: "Overlay", StartMs: 0, DurationMs: 1500, SolidColor: "#112233",
		}},
		{Op: OpAddMarker, Marker: &Marker{ID: "mk1", TimeMs: 1000, Name: "Intro"}},
		{Op: OpUpdateCaptions, Captions: &CaptionTrack{
			Enabled: true,
			Blocks: []CaptionBlock{
				{ID: "cap-v2", ClipID: "c-v2", StartMs: 0, EndMs: 1000, Text: "Overlay sub"},
			},
		}},
	}, 0); err != nil {
		t.Fatalf("seed ops: %v", err)
	}

	// 1. OpDuplicateClip (linked + unlink variant).
	dupStart := int64(3000)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpDuplicateClip, ClipID: "c1", StartMs: &dupStart},
	}, 0); err != nil {
		t.Fatalf("OpDuplicateClip linked: %v", err)
	}
	if len(doc.Tracks[0].Clips) != 2 || len(doc.Tracks[2].Clips) != 2 {
		t.Fatalf("expected 2 video + 2 audio clips after linked duplicate, got v=%d a=%d", len(doc.Tracks[0].Clips), len(doc.Tracks[2].Clips))
	}
	dupV := doc.Tracks[0].Clips[1]
	dupA := doc.Tracks[2].Clips[1]
	if dupV.StartMs != 3000 || dupA.StartMs != 3000 || dupV.LinkID == "" || dupV.LinkID != dupA.LinkID || dupV.LinkID == doc.Tracks[0].Clips[0].LinkID {
		t.Fatalf("unexpected linked duplicate pair: v=%+v a=%+v", dupV, dupA)
	}
	unlinkStart := int64(6000)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpDuplicateClip, ClipID: "c1", StartMs: &unlinkStart, Unlink: true},
	}, 0); err != nil {
		t.Fatalf("OpDuplicateClip unlink: %v", err)
	}
	if len(doc.Tracks[0].Clips) != 3 || len(doc.Tracks[2].Clips) != 2 || doc.Tracks[0].Clips[2].LinkID != "" {
		t.Fatalf("expected unlinked duplicate without audio partner, got v=%+v a=%d", doc.Tracks[0].Clips, len(doc.Tracks[2].Clips))
	}

	// 2. OpReorderTracks (valid + invalid permutations).
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpReorderTracks, TrackOrder: []string{"v2", "v1"}},
	}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected ERR_VALIDATION on incomplete TrackOrder, got %v", err)
	}
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpReorderTracks, TrackOrder: []string{"v2", "v2", "a1"}},
	}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected ERR_VALIDATION on duplicate TrackOrder, got %v", err)
	}
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpReorderTracks, TrackOrder: []string{"v2", "v1", "a1"}},
	}, 0); err != nil {
		t.Fatalf("OpReorderTracks: %v", err)
	}
	if doc.Tracks[0].ID != "v2" || doc.Tracks[1].ID != "v1" || doc.Tracks[2].ID != "a1" {
		t.Fatalf("unexpected track order: %+v", doc.Tracks)
	}

	// 3. OpDeleteTrack removes track's captions and clears dangling DuckUnderTrackID.
	duckTarget := "a1"
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddTrack, TrackID: "a2", TrackKind: TrackAudio},
		{Op: OpUpdateTrack, TrackID: "a2", DuckUnderTrackID: &duckTarget},
	}, 0); err != nil {
		t.Fatalf("add/update a2 ducking: %v", err)
	}
	if doc.Tracks[3].DuckDB != DefaultDuckDB {
		t.Fatalf("expected DefaultDuckDB=%v, got %v", DefaultDuckDB, doc.Tracks[3].DuckDB)
	}
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpDeleteTrack, TrackID: "v2"},
		{Op: OpDeleteTrack, TrackID: "a1"},
	}, 0); err != nil {
		t.Fatalf("OpDeleteTrack: %v", err)
	}
	if len(doc.Captions.Blocks) != 0 {
		t.Fatalf("expected captions on deleted v2 track removed, got %+v", doc.Captions.Blocks)
	}
	if doc.Tracks[1].ID != "a2" || doc.Tracks[1].DuckUnderTrackID != "" {
		t.Fatalf("expected dangling DuckUnderTrackID cleared after deleting a1, got %+v", doc.Tracks[1])
	}

	// 4. OpDeleteMarker.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDeleteMarker, MarkerID: "missing"}}, 0); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected CodeNotFound deleting missing marker, got %v", err)
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDeleteMarker, MarkerID: "mk1"}}, 0); err != nil {
		t.Fatalf("OpDeleteMarker: %v", err)
	}
	if len(doc.Markers) != 0 {
		t.Fatalf("expected 0 markers after OpDeleteMarker, got %+v", doc.Markers)
	}

	// 5. OpUpdateSequence (valid + invalid dims rollback).
	badW := 33
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpUpdateSequence, Width: &badW}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for invalid width %d, got %v", badW, err)
	}
	if doc.Width != 1920 {
		t.Fatalf("expected doc.Width unchanged after failed OpUpdateSequence, got %d", doc.Width)
	}
	newW, newH, newFPS := 1080, 1920, 60.0
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpUpdateSequence, Width: &newW, Height: &newH, FPS: &newFPS}}, 0); err != nil {
		t.Fatalf("OpUpdateSequence: %v", err)
	}
	if doc.Width != 1080 || doc.Height != 1920 || doc.FPS != 60.0 {
		t.Fatalf("unexpected sequence dimensions: %dx%d @ %.1f", doc.Width, doc.Height, doc.FPS)
	}

	// 6. OpRemoveMedia (rejects in-use m1, removes unused m2).
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpRemoveMedia, MediaID: "m1"}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation removing in-use media m1, got %v", err)
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpRemoveMedia, MediaID: "m2"}}, 0); err != nil {
		t.Fatalf("OpRemoveMedia m2: %v", err)
	}
	if len(doc.MediaBin) != 1 || doc.MediaBin[0].ID != "m1" {
		t.Fatalf("expected only m1 remaining in MediaBin, got %+v", doc.MediaBin)
	}

	// 7. OpUpdateMediaMeta.
	name := "Renamed A"
	folder := "B-Roll"
	notes := "Hero shot"
	beatsReady := true
	trReady := true
	beatsPath := "m1_beats.json"
	trPath := "m1_tr.json"
	bpm := 124.5
	beatCount := 32
	if _, err := ApplyOps(&doc, []EditOp{{
		Op:              OpUpdateMediaMeta,
		MediaID:         "m1",
		Name:            &name,
		Folder:          &folder,
		Notes:           &notes,
		SceneTags:       []string{"night", "neon"},
		BeatsReady:      &beatsReady,
		TranscriptReady: &trReady,
		BeatsPath:       &beatsPath,
		TranscriptPath:  &trPath,
		BPM:             &bpm,
		BeatCount:       &beatCount,
	}}, 0); err != nil {
		t.Fatalf("OpUpdateMediaMeta: %v", err)
	}
	m1 := doc.MediaBin[0]
	if m1.Name != "Renamed A" || m1.Folder != "B-Roll" || m1.Notes != "Hero shot" ||
		len(m1.SceneTags) != 2 || !m1.BeatsReady || !m1.TranscriptReady ||
		m1.BeatsPath != "m1_beats.json" || m1.TranscriptPath != "m1_tr.json" ||
		m1.BPM != 124.5 || m1.BeatCount != 32 {
		t.Fatalf("unexpected MediaItem after OpUpdateMediaMeta: %+v", m1)
	}
}

func TestApplyOps_RetimedReversedSplitTrimOverwriteAndSpeedBounds(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	spd2 := 2.0
	ramp := &SpeedRamp{
		Ease:   "linear",
		Points: []SpeedRampPoint{{TimeRatio: 0, Speed: 1.0}, {TimeRatio: 1, Speed: 3.0}},
	}
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "fwd-2x", Kind: ClipVideo, MediaPath: "a.mp4", Name: "Fwd2x",
			StartMs: 0, DurationMs: 2000, SourceStartMs: 1000, SourceDurMs: 10000, Speed: &spd2,
		}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "rev-2x", Kind: ClipVideo, MediaPath: "b.mp4", Name: "Rev2x",
			StartMs: 3000, DurationMs: 2000, SourceStartMs: 1000, SourceDurMs: 10000, Speed: &spd2, Reversed: true,
		}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "ramp-rev", Kind: ClipVideo, MediaPath: "c.mp4", Name: "RampRev",
			StartMs: 6000, DurationMs: 2000, SourceStartMs: 500, SourceDurMs: 10000, SpeedRamp: ramp, Reversed: true,
		}},
	}, 0); err != nil {
		t.Fatalf("seed retimed clips: %v", err)
	}

	// Split forward 2x at 1000ms -> right.SourceStartMs = 1000 + 1000*2 = 3000.
	splitFwd := int64(1000)
	// Split reversed 2x at 3500ms (leftDur=500ms) -> left.SourceStartMs = 1000 + (2000-500)*2 = 4000, right.SourceStartMs = 1000.
	splitRev := int64(3500)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpSplitClip, ClipID: "fwd-2x", SplitTimeMs: &splitFwd},
		{Op: OpSplitClip, ClipID: "rev-2x", SplitTimeMs: &splitRev},
	}, 0); err != nil {
		t.Fatalf("split retimed/reversed: %v", err)
	}
	var fwdR, revL, revR Clip
	for _, cl := range doc.Tracks[0].Clips {
		switch cl.ID {
		case "fwd-2x-part":
			fwdR = cl
		case "rev-2x":
			revL = cl
		case "rev-2x-part":
			revR = cl
		}
	}
	if fwdR.SourceStartMs != 3000 {
		t.Fatalf("expected fwd-2x-part SourceStartMs=3000, got %d", fwdR.SourceStartMs)
	}
	if revL.SourceStartMs != 4000 || revR.SourceStartMs != 1000 {
		t.Fatalf("expected rev-2x left SourceStartMs=4000 right=1000, got left=%d right=%d", revL.SourceStartMs, revR.SourceStartMs)
	}

	// Trim head of forward 2x-part (start 1000->1250ms, dur 1000->750ms) => SourceStartMs 3000 + 500 = 3500.
	trimFwdStart := int64(1250)
	// Trim right end of reversed rev-2x (start 3000, dur 500->400ms => deltaEnd=-100) => SourceStartMs advances by 100*2 = 4200.
	trimRevDur := int64(400)
	// Extend right end of reversed rev-2x-part (start 3500, dur 1500->1700ms => deltaEnd=+200) => SourceStartMs decreases by 200*2 = 600.
	extRevDur := int64(1700)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpTrimClip, ClipID: "fwd-2x-part", StartMs: &trimFwdStart},
		{Op: OpTrimClip, ClipID: "rev-2x", DurationMs: &trimRevDur},
		{Op: OpTrimClip, ClipID: "rev-2x-part", DurationMs: &extRevDur},
	}, 0); err != nil {
		t.Fatalf("trim retimed/reversed: %v", err)
	}
	for _, cl := range doc.Tracks[0].Clips {
		switch cl.ID {
		case "fwd-2x-part":
			if cl.SourceStartMs != 3500 || cl.DurationMs != 750 {
				t.Fatalf("unexpected trimmed fwd-2x-part: %+v", cl)
			}
		case "rev-2x":
			if cl.SourceStartMs != 4200 || cl.DurationMs != 400 {
				t.Fatalf("unexpected right-trimmed rev-2x: %+v", cl)
			}
		case "rev-2x-part":
			if cl.SourceStartMs != 600 || cl.DurationMs != 1700 {
				t.Fatalf("unexpected extended rev-2x-part: %+v", cl)
			}
		}
	}

	// Extending reversed clip past SourceStartMs < 0 must fail validation.
	tooLongDur := int64(3000)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpTrimClip, ClipID: "rev-2x-part", DurationMs: &tooLongDur},
	}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation error when reversed extension makes SourceStartMs < 0, got %v", err)
	}

	// insertWithOverwrite Case 2 (interior split) on ramp-rev [6000..8000] with [6500..7500].
	expectedRampLeftSrc := SpeedRampSourceOffsetMs(doc.Tracks[0].Clips[4], 500)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "cut-mid", Kind: ClipSolid, StartMs: 6500, DurationMs: 1000, SolidColor: "#000000",
		}},
	}, 0); err != nil {
		t.Fatalf("overwrite ramp-rev middle: %v", err)
	}
	var rampLeft, rampRight Clip
	for _, cl := range doc.Tracks[0].Clips {
		if cl.ID == "ramp-rev" {
			rampLeft = cl
		} else if cl.ID == "ramp-rev-r" {
			rampRight = cl
		}
	}
	if rampLeft.SourceStartMs != expectedRampLeftSrc || rampRight.SourceStartMs != 500 {
		t.Fatalf("unexpected reversed speed-ramp overwrite sources: left=%d (want %d) right=%d", rampLeft.SourceStartMs, expectedRampLeftSrc, rampRight.SourceStartMs)
	}

	// OpUpdateClip speed overflow bounds: clamping when SourceStartMs < SourceDurMs and error when SourceStartMs >= SourceDurMs.
	docBounds := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&docBounds, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "bounded", Kind: ClipVideo, MediaPath: "b.mp4", StartMs: 0, DurationMs: 2000, SourceStartMs: 1000, SourceDurMs: 3000,
		}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "exhausted", Kind: ClipVideo, MediaPath: "b.mp4", StartMs: 3000, DurationMs: 1000, SourceStartMs: 3000, SourceDurMs: 3000,
		}},
	}, 0); err != nil {
		t.Fatalf("seed bounds doc: %v", err)
	}
	spd4 := 4.0
	if _, err := ApplyOps(&docBounds, []EditOp{
		{Op: OpUpdateClip, ClipID: "bounded", Speed: &spd4},
	}, 0); err != nil {
		t.Fatalf("expected OpUpdateClip speed 4.0 to clamp DurationMs within available 2000ms source, got %v", err)
	}
	if docBounds.Tracks[0].Clips[0].DurationMs != 500 {
		t.Fatalf("expected DurationMs clamped to 500ms (2000/4.0), got %d", docBounds.Tracks[0].Clips[0].DurationMs)
	}
	if _, err := ApplyOps(&docBounds, []EditOp{
		{Op: OpUpdateClip, ClipID: "exhausted", Speed: &spd2},
	}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation when SourceStartMs >= SourceDurMs on speed update, got %v", err)
	}
}

func TestCaptions_SyncCloseGapsOverwriteClampAndSplitPrecedence(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "c1", Kind: ClipSolid, StartMs: 500, DurationMs: 1500}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "c2", Kind: ClipSolid, StartMs: 3000, DurationMs: 3000}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "c3", Kind: ClipSolid, StartMs: 7000, DurationMs: 1000}},
		{Op: OpUpdateCaptions, Captions: &CaptionTrack{
			Enabled: true,
			Blocks: []CaptionBlock{
				{
					ID: "cap-c1", ClipID: "c1", StartMs: 600, EndMs: 1800, Text: "keep edge",
					Words: []CaptionWord{
						{Text: "keep", StartMs: 600, EndMs: 1000},
						{Text: "edge", StartMs: 1500, EndMs: 1900},
					},
				},
				{
					// Words only in right half after split at 4500ms -> left half has 0 words and must be dropped!
					ID: "cap-c2", ClipID: "c2", StartMs: 3200, EndMs: 5800, Text: "late words",
					Words: []CaptionWord{
						{Text: "late", StartMs: 4600, EndMs: 5000},
						{Text: "words", StartMs: 5100, EndMs: 5700},
					},
				},
				{ID: "cap-c3", ClipID: "c3", StartMs: 7100, EndMs: 7900, Text: "tail"},
			},
		}},
	}, 0); err != nil {
		t.Fatalf("seed caption sync doc: %v", err)
	}

	// OpCloseGaps shifts c1 (-500ms), c2 (-1500ms), c3 (-2500ms) and their captions.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpCloseGaps, TrackID: "v1"}}, 0); err != nil {
		t.Fatalf("OpCloseGaps: %v", err)
	}
	if doc.Captions.Blocks[0].StartMs != 100 || doc.Captions.Blocks[1].StartMs != 1700 || doc.Captions.Blocks[2].StartMs != 4600 {
		t.Fatalf("unexpected caption positions after OpCloseGaps: %+v", doc.Captions.Blocks)
	}

	// Trim c1 to [0..1000] -> clampCaptionsForClip drops "edge" (we==ws at 1000ms) and rebuilds Text="keep".
	trimDur := int64(1000)
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpTrimClip, ClipID: "c1", DurationMs: &trimDur}}, 0); err != nil {
		t.Fatalf("OpTrimClip clamp captions: %v", err)
	}
	if doc.Captions.Blocks[0].Text != "keep" || len(doc.Captions.Blocks[0].Words) != 1 {
		t.Fatalf("expected clampCaptionsForClip to drop zero-width word and rebuild Text='keep', got %+v", doc.Captions.Blocks[0])
	}

	// insertWithOverwrite Case 2 splits c2 [1500..4500] at [2500..3500]:
	// cap-c2 spanned [1700..4300] with words at [3100..4200] (relative to closed-gap c2):
	// split at 2500 -> left words empty (dropped!), right block clamped to [3500..4500] keeping "words".
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "blocker", Kind: ClipSolid, StartMs: 2500, DurationMs: 1000}},
	}, 0); err != nil {
		t.Fatalf("insertWithOverwrite middle split captions: %v", err)
	}
	var sawC2, sawC2Right bool
	var c2Right CaptionBlock
	for _, blk := range doc.Captions.Blocks {
		if blk.ClipID == "c2" {
			sawC2 = true
		}
		if blk.ClipID == "c2-r" {
			sawC2Right = true
			c2Right = blk
		}
	}
	if sawC2 || !sawC2Right || c2Right.Text != "words" {
		t.Fatalf("expected empty-word left caption dropped and right caption clamped to 'words', sawC2=%v right=%+v", sawC2, c2Right)
	}

	// OpDeleteClips ripple shifts c3 [4500..5500] -> [3500..4500] and cap-c3 [4600..5400] -> [3600..4400], while removing c2-r's caption.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDeleteClips, ClipIDs: []string{"c2-r"}, Ripple: true}}, 0); err != nil {
		t.Fatalf("OpDeleteClips ripple: %v", err)
	}
	if doc.Tracks[0].Clips[len(doc.Tracks[0].Clips)-1].StartMs != 3500 {
		t.Fatalf("expected c3 rippled to 3500ms, got %+v", doc.Tracks[0].Clips)
	}
	if len(doc.Captions.Blocks) != 2 || doc.Captions.Blocks[1].ClipID != "c3" || doc.Captions.Blocks[1].StartMs != 3600 || doc.Captions.Blocks[1].EndMs != 4400 {
		t.Fatalf("expected c2-r caption removed and c3 caption shifted to [3600..4400], got %+v", doc.Captions.Blocks)
	}

	// insertWithOverwrite Case 1 (full cover) removes remaining captions for all covered clips!
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "cover-all", Kind: ClipSolid, StartMs: 0, DurationMs: 6000}},
	}, 0); err != nil {
		t.Fatalf("full cover overwrite captions: %v", err)
	}
	if len(doc.Captions.Blocks) != 0 {
		t.Fatalf("expected full cover overwrite to remove all covered clip captions, got %+v", doc.Captions.Blocks)
	}
}

func TestLinkedAndDetachedAudio_RetimingFadesAndHasAudioFalse(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	doc.MediaBin = []MediaItem{
		{ID: "m-silent", MediaPath: "silent.mp4", Kind: ClipVideo, DurationMs: 4000, HasAudio: false},
		{ID: "m-sound", MediaPath: "sound.mp4", Kind: ClipVideo, DurationMs: 4000, HasAudio: true},
	}

	spd := 1.5
	ramp := &SpeedRamp{Ease: "smooth", Points: []SpeedRampPoint{{TimeRatio: 0, Speed: 1.0}, {TimeRatio: 1, Speed: 2.0}}}
	if _, err := ApplyOps(&doc, []EditOp{
		// Silent video with LinkedAudio=true must NOT create ClipAudio and must NOT mute video!
		{Op: OpAddClip, TrackID: "v1", LinkedAudio: true, Clip: &Clip{
			ID: "v-silent", Kind: ClipVideo, MediaID: "m-silent", MediaPath: "silent.mp4", StartMs: 0, DurationMs: 2000,
		}},
		// Sound video with retiming, fades, and freeze copies all fields to linked audio.
		{Op: OpAddClip, TrackID: "v1", LinkedAudio: true, Clip: &Clip{
			ID: "v-sound", Kind: ClipVideo, MediaID: "m-sound", MediaPath: "sound.mp4",
			StartMs: 2000, DurationMs: 2000, SourceDurMs: 4000,
			Speed: &spd, SpeedRamp: ramp,
			FadeInMs: 150, FadeOutMs: 250, FadeInCurve: FadeEaseIn, FadeOutCurve: FadeEaseOut,
			Freeze: true, Reversed: true, GainDB: -4.0,
		}},
		// Unlinked sound video to test OpDetachAudio copying fields.
		{Op: OpAddClip, TrackID: "v1", LinkedAudio: false, Clip: &Clip{
			ID: "v-detach", Kind: ClipVideo, MediaID: "m-sound", MediaPath: "sound.mp4",
			StartMs: 4000, DurationMs: 2000, SourceDurMs: 4000,
			Speed: &spd, FadeInMs: 100, FadeOutMs: 200, FadeInCurve: FadeSCurve, FadeOutCurve: FadeExponential,
			Freeze: true,
		}},
	}, 0); err != nil {
		t.Fatalf("add silent/sound clips: %v", err)
	}

	if doc.Tracks[0].Clips[0].LinkID != "" || doc.Tracks[0].Clips[0].Muted {
		t.Fatalf("expected silent video unlinked & unmuted, got %+v", doc.Tracks[0].Clips[0])
	}
	if len(doc.Tracks[1].Clips) != 1 {
		t.Fatalf("expected only 1 linked audio clip (silent skipped), got %+v", doc.Tracks[1].Clips)
	}
	aud := doc.Tracks[1].Clips[0]
	if aud.Speed == nil || *aud.Speed != 1.5 || aud.SpeedRamp == nil || len(aud.SpeedRamp.Points) != 2 ||
		aud.FadeInMs != 150 || aud.FadeOutMs != 250 || aud.FadeInCurve != FadeEaseIn || aud.FadeOutCurve != FadeEaseOut ||
		!aud.Freeze || !aud.Reversed || aud.GainDB != -4.0 {
		t.Fatalf("expected retiming/fades/freeze copied to linked audio clip, got %+v", aud)
	}

	// OpDetachAudio on silent video must fail cleanly.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDetachAudio, ClipID: "v-silent"}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation detaching audio from HasAudio=false video, got %v", err)
	}

	// OpDetachAudio on unlinked sound video creates detached audio copying speed/fade/freeze, and OpTrimClip Unlink clears LinkID.
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpDetachAudio, ClipID: "v-detach"},
		{Op: OpTrimClip, ClipID: "v-sound", StartMs: ptrInt64(2200), Unlink: true},
	}, 0); err != nil {
		t.Fatalf("OpDetachAudio + OpTrimClip unlink: %v", err)
	}
	if len(doc.Tracks[1].Clips) != 2 {
		t.Fatalf("expected 2 audio clips after OpDetachAudio, got %d", len(doc.Tracks[1].Clips))
	}
	detAud := doc.Tracks[1].Clips[1]
	if detAud.LinkID != "" || detAud.Speed == nil || *detAud.Speed != 1.5 || detAud.FadeInMs != 100 || detAud.FadeOutMs != 200 || !detAud.Freeze {
		t.Fatalf("expected detached audio to copy speed/fade/freeze, got %+v", detAud)
	}
	if doc.Tracks[0].Clips[1].LinkID != "" {
		t.Fatalf("expected OpTrimClip(Unlink:true) to clear LinkID on v-sound, got %q", doc.Tracks[0].Clips[1].LinkID)
	}
}

func TestLUTIntensity_NilVsExplicitZeroAndClone(t *testing.T) {
	nilWithLUT := ResolveLookGrade(&ColorGrade{LUTPath: "look.cube"})
	if nilWithLUT.LUTIntensity == nil || *nilWithLUT.LUTIntensity != 1.0 {
		t.Fatalf("expected nil LUTIntensity with LUTPath to default to 1.0, got %v", nilWithLUT.LUTIntensity)
	}
	nilNoLUT := ResolveLookGrade(&ColorGrade{Exposure: 0.2})
	if nilNoLUT.LUTIntensity != nil {
		t.Fatalf("expected nil LUTIntensity without LUTPath to remain nil, got %v", *nilNoLUT.LUTIntensity)
	}
	zero := 0.0
	explicitZero := ResolveLookGrade(&ColorGrade{LUTPath: "look.cube", LUTIntensity: &zero})
	if explicitZero.LUTIntensity == nil || *explicitZero.LUTIntensity != 0.0 {
		t.Fatalf("expected explicit 0.0 LUTIntensity preserved, got %v", explicitZero.LUTIntensity)
	}

	// Verify CloneDocument deep-copies *LUTIntensity.
	doc := NewEmptyDocument(1920, 1080, 30)
	v := 0.75
	doc.Tracks[0].Clips = []Clip{
		{ID: "c1", TrackID: "v1", Kind: ClipSolid, StartMs: 0, DurationMs: 1000, Grade: &ColorGrade{LUTPath: "a.cube", LUTIntensity: &v}},
	}
	cloned := CloneDocument(doc)
	*cloned.Tracks[0].Clips[0].Grade.LUTIntensity = 0.1
	if *doc.Tracks[0].Clips[0].Grade.LUTIntensity != 0.75 {
		t.Fatalf("expected CloneDocument to deep-copy LUTIntensity, original mutated to %v", *doc.Tracks[0].Clips[0].Grade.LUTIntensity)
	}
}

func ptrFloat64(v float64) *float64 { return &v }
func ptrInt64(v int64) *int64       { return &v }
func ptrBool(v bool) *bool          { return &v }
func ptrString(v string) *string    { return &v }

func TestApplyOps_MissingOpsCoverage(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	doc.MediaBin = []MediaItem{
		{ID: "m1", MediaPath: "a.mp4", Name: "Clip A", Kind: ClipVideo, DurationMs: 5000, HasAudio: true},
		{ID: "m2", MediaPath: "unused.mp4", Name: "Unused", Kind: ClipVideo, DurationMs: 3000, HasAudio: true},
	}

	// Seed linked clip + extra video & audio tracks + marker.
	_, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddTrack, TrackID: "v2", TrackKind: TrackVideo, TrackName: ptrString("Overlay")},
		{Op: OpAddTrack, TrackID: "a2", TrackKind: TrackAudio, TrackName: ptrString("BGM")},
		{
			Op:          OpAddClip,
			TrackID:     "v1",
			LinkedAudio: true,
			Clip: &Clip{
				ID: "c1", Kind: ClipVideo, MediaID: "m1", MediaPath: "a.mp4",
				Name: "Shot 1", StartMs: 0, DurationMs: 2000, SourceDurMs: 5000,
			},
		},
		{
			Op:      OpAddClip,
			TrackID: "v2",
			Clip:    &Clip{ID: "ov1", Kind: ClipSolid, Name: "Overlay", StartMs: 0, DurationMs: 1000, SolidColor: "#111111"},
		},
		{Op: OpUpdateTrack, TrackID: "a2", DuckUnderTrackID: ptrString("a1")},
		{Op: OpAddMarker, Marker: &Marker{ID: "mk1", TimeMs: 1000, Name: "Beat"}},
	}, 0)
	if err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	if doc.Tracks[findTrackIdx(&doc, "a2")].DuckDB != DefaultDuckDB {
		t.Fatalf("expected default DuckDB %v on duck_under_track_id, got %v", DefaultDuckDB, doc.Tracks[findTrackIdx(&doc, "a2")].DuckDB)
	}

	// 1. OpDuplicateClip (linked + unlink).
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpDuplicateClip, ClipID: "c1", StartMs: ptrInt64(3000)},
	}, 0); err != nil {
		t.Fatalf("OpDuplicateClip linked failed: %v", err)
	}
	v1 := doc.Tracks[findTrackIdx(&doc, "v1")]
	a1 := doc.Tracks[findTrackIdx(&doc, "a1")]
	if len(v1.Clips) != 2 || len(a1.Clips) != 2 || v1.Clips[1].LinkID == "" || v1.Clips[1].LinkID != a1.Clips[1].LinkID {
		t.Fatalf("expected duplicated linked V+A pair, v1=%+v a1=%+v", v1.Clips, a1.Clips)
	}
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpDuplicateClip, ClipID: "c1", StartMs: ptrInt64(6000), Unlink: true},
	}, 0); err != nil {
		t.Fatalf("OpDuplicateClip unlink failed: %v", err)
	}
	if len(doc.Tracks[findTrackIdx(&doc, "v1")].Clips) != 3 || len(doc.Tracks[findTrackIdx(&doc, "a1")].Clips) != 2 {
		t.Fatalf("expected unlinked duplicate on v1 only")
	}

	// 2. OpUpdateMediaMeta + OpRemoveMedia (used rejected, unused deleted).
	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op:              OpUpdateMediaMeta,
			MediaID:         "m2",
			Name:            ptrString("Renamed Unused"),
			Folder:          ptrString("B-Roll"),
			Notes:           ptrString("Night exterior"),
			SceneTags:       []string{"night", "city"},
			BeatsReady:      ptrBool(true),
			TranscriptReady: ptrBool(true),
			BeatsPath:       ptrString("m2_beats.json"),
			TranscriptPath:  ptrString("m2_tr.json"),
			BPM:             ptrFloat64(124),
			BeatCount:       intPtr(16),
		},
	}, 0); err != nil {
		t.Fatalf("OpUpdateMediaMeta failed: %v", err)
	}
	if m2 := doc.MediaBin[1]; m2.Name != "Renamed Unused" || m2.Folder != "B-Roll" || !m2.BeatsReady || m2.BPM != 124 || len(m2.SceneTags) != 2 {
		t.Fatalf("unexpected updated media meta: %+v", m2)
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpRemoveMedia, MediaID: "m1"}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation removing in-use media m1, got %v", err)
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpRemoveMedia, MediaID: "m2"}}, 0); err != nil {
		t.Fatalf("OpRemoveMedia unused m2 failed: %v", err)
	}
	if len(doc.MediaBin) != 1 {
		t.Fatalf("expected 1 media bin item after removal, got %d", len(doc.MediaBin))
	}

	// 3. OpDeleteMarker.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDeleteMarker, MarkerID: "mk1"}}, 0); err != nil {
		t.Fatalf("OpDeleteMarker failed: %v", err)
	}
	if len(doc.Markers) != 0 {
		t.Fatalf("expected 0 markers after OpDeleteMarker")
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDeleteMarker, MarkerID: "mk1"}}, 0); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected NotFound deleting absent marker, got %v", err)
	}

	// 4. OpUpdateSequence.
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpUpdateSequence, Width: intPtr(1080), Height: intPtr(1920), FPS: ptrFloat64(60)},
	}, 0); err != nil {
		t.Fatalf("OpUpdateSequence failed: %v", err)
	}
	if doc.Width != 1080 || doc.Height != 1920 || doc.FPS != 60 {
		t.Fatalf("unexpected sequence dims after OpUpdateSequence: %dx%d @ %v", doc.Width, doc.Height, doc.FPS)
	}

	// 5. OpReorderTracks (valid + invalid).
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpReorderTracks, TrackOrder: []string{"v1", "v1", "a1", "a2"}}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation rejection on duplicate/invalid track_order, got %v", err)
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpReorderTracks, TrackOrder: []string{"v2", "v1", "a2", "a1"}}}, 0); err != nil {
		t.Fatalf("OpReorderTracks failed: %v", err)
	}
	if doc.Tracks[0].ID != "v2" || doc.Tracks[2].ID != "a2" {
		t.Fatalf("unexpected track order: %+v", doc.Tracks)
	}

	// 6. OpDeleteTrack removes captions bound to deleted track clips & clears dangling DuckUnderTrackID.
	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op: OpUpdateCaptions,
			CaptionBlocks: []CaptionBlock{
				{ID: "cap-ov1", ClipID: "ov1", StartMs: 0, EndMs: 500, Text: "Overlay cap"},
				{ID: "cap-c1", ClipID: "c1", StartMs: 0, EndMs: 500, Text: "Main cap"},
			},
		},
		{Op: OpDeleteTrack, TrackID: "v2"},
		{Op: OpDeleteTrack, TrackID: "a1"},
	}, 0); err != nil {
		t.Fatalf("OpDeleteTrack failed: %v", err)
	}
	if findTrackIdx(&doc, "v2") >= 0 || findTrackIdx(&doc, "a1") >= 0 {
		t.Fatalf("expected v2 and a1 deleted")
	}
	if doc.Tracks[findTrackIdx(&doc, "a2")].DuckUnderTrackID != "" {
		t.Fatalf("expected dangling DuckUnderTrackID cleared when a1 deleted, got %q", doc.Tracks[findTrackIdx(&doc, "a2")].DuckUnderTrackID)
	}
	if len(doc.Captions.Blocks) != 1 || doc.Captions.Blocks[0].ID != "cap-c1" {
		t.Fatalf("expected cap-ov1 removed with deleted track v2, got %+v", doc.Captions.Blocks)
	}
}

func intPtr(v int) *int { return &v }

func TestApplyOps_RetimedReversedTrimSplitOverwriteAndBounds(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	// Forward 2x clip: timeline [0..2000] covers source [1000..5000] out of 10000.
	// Reversed 2x clip: timeline [3000..5000] covers source [1000..5000] out of 10000.
	_, err := ApplyOps(&doc, []EditOp{
		{
			Op: OpAddClip, TrackID: "v1",
			Clip: &Clip{
				ID: "fwd2x", Kind: ClipVideo, MediaPath: "a.mp4",
				StartMs: 0, DurationMs: 2000, SourceStartMs: 1000, SourceDurMs: 10000,
				Speed: ptrFloat64(2.0),
			},
		},
		{
			Op: OpAddClip, TrackID: "v1",
			Clip: &Clip{
				ID: "rev2x", Kind: ClipVideo, MediaPath: "b.mp4",
				StartMs: 3000, DurationMs: 2000, SourceStartMs: 1000, SourceDurMs: 10000,
				Speed: ptrFloat64(2.0), Reversed: true,
			},
		},
	}, 0)
	if err != nil {
		t.Fatalf("seed retimed clips: %v", err)
	}

	// Split forward 2x at 500ms -> right starts at source 1000 + 500*2 = 2000ms.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpSplitClip, ClipID: "fwd2x", SplitTimeMs: ptrInt64(500)}}, 0); err != nil {
		t.Fatalf("split fwd2x: %v", err)
	}
	if doc.Tracks[0].Clips[1].SourceStartMs != 2000 {
		t.Fatalf("expected fwd2x-part SourceStartMs=2000, got %d", doc.Tracks[0].Clips[1].SourceStartMs)
	}

	// Split reversed 2x at 3500ms (leftDur=500ms) -> left SourceStartMs = 1000 + (2000-500)*2 = 4000ms; right keeps 1000ms!
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpSplitClip, ClipID: "rev2x", SplitTimeMs: ptrInt64(3500)}}, 0); err != nil {
		t.Fatalf("split rev2x: %v", err)
	}
	revLeft := doc.Tracks[0].Clips[2]
	revRight := doc.Tracks[0].Clips[3]
	if revLeft.SourceStartMs != 4000 || revRight.SourceStartMs != 1000 {
		t.Fatalf("expected reversed split SourceStartMs left=4000 right=1000, got left=%d right=%d", revLeft.SourceStartMs, revRight.SourceStartMs)
	}

	// Trim reversed right piece end earlier by 500ms (DurationMs 1500 -> 1000) -> SourceStartMs advances by 500*2 = 2000ms!
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpTrimClip, ClipID: revRight.ID, DurationMs: ptrInt64(1000)}}, 0); err != nil {
		t.Fatalf("trim reversed tail shorter: %v", err)
	}
	if doc.Tracks[0].Clips[3].SourceStartMs != 2000 {
		t.Fatalf("expected reversed tail trim SourceStartMs=2000, got %d", doc.Tracks[0].Clips[3].SourceStartMs)
	}
	// Extending reversed right piece past SourceStartMs=0 must fail validateSourceBounds.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpTrimClip, ClipID: revRight.ID, DurationMs: ptrInt64(2500)}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation error trimming reversed clip below source_start_ms=0, got %v", err)
	}

	// insertWithOverwrite across retimed/reversed clip (middle split on fwd2x-part [500..2000] via [900..1300]).
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "cut", Kind: ClipSolid, StartMs: 900, DurationMs: 400}},
	}, 0); err != nil {
		t.Fatalf("overwrite middle of retimed clip: %v", err)
	}
	// Right piece starts at 1300 (offset 800ms inside fwd2x-part @ 2x -> 2000 + 800*2 = 3600).
	if doc.Tracks[0].Clips[3].StartMs != 1300 || doc.Tracks[0].Clips[3].SourceStartMs != 3600 {
		t.Fatalf("unexpected retimed overwrite right piece: %+v", doc.Tracks[0].Clips[3])
	}

	// OpUpdateClip speed overflow bounds: clamping + hard error when SourceStartMs >= SourceDurMs.
	doc2 := NewEmptyDocument(1920, 1080, 30)
	_, err = ApplyOps(&doc2, []EditOp{
		{
			Op: OpAddClip, TrackID: "v1",
			Clip: &Clip{ID: "bounded", Kind: ClipVideo, MediaPath: "b.mp4", StartMs: 0, DurationMs: 4000, SourceStartMs: 1000, SourceDurMs: 5000},
		},
		{
			Op: OpUpdateCaptions,
			CaptionBlocks: []CaptionBlock{
				{ID: "bc1", ClipID: "bounded", StartMs: 0, EndMs: 3500, Text: "one two", Words: []CaptionWord{
					{Text: "one", StartMs: 100, EndMs: 900},
					{Text: "two", StartMs: 2500, EndMs: 3400},
				}},
			},
		},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Speed 2.0 on 4000ms avail source -> clamps DurationMs to 2000ms and clamps caption to [0..2000]!
	if _, err := ApplyOps(&doc2, []EditOp{{Op: OpUpdateClip, ClipID: "bounded", Speed: ptrFloat64(2.0)}}, 0); err != nil {
		t.Fatalf("OpUpdateClip speed clamp failed: %v", err)
	}
	if doc2.Tracks[0].Clips[0].DurationMs != 2000 {
		t.Fatalf("expected clamped DurationMs=2000, got %d", doc2.Tracks[0].Clips[0].DurationMs)
	}
	if doc2.Captions.Blocks[0].EndMs != 2000 || doc2.Captions.Blocks[0].Text != "one" {
		t.Fatalf("expected caption clamped and Text rebuilt to 'one', got %+v", doc2.Captions.Blocks[0])
	}
	// If SourceStartMs >= SourceDurMs on OpUpdateClip speed update -> validateSourceBounds fails!
	doc2.Tracks[0].Clips[0].SourceStartMs = 5000
	if _, err := ApplyOps(&doc2, []EditOp{{Op: OpUpdateClip, ClipID: "bounded", Speed: ptrFloat64(1.5)}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation when SourceStartMs >= SourceDurMs on speed update, got %v", err)
	}
}

func TestApplyOps_CaptionSyncAndLinkedAudioEdgeCases(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	doc.MediaBin = []MediaItem{
		{ID: "m-silent", MediaPath: "silent.mp4", Kind: ClipVideo, DurationMs: 5000, HasAudio: false},
		{ID: "m-av", MediaPath: "av.mp4", Kind: ClipVideo, DurationMs: 5000, HasAudio: true},
	}

	// 1. LinkedAudio skipped when MediaBin item has HasAudio == false; OpDetachAudio also rejects silent video.
	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op: OpAddClip, TrackID: "v1", LinkedAudio: true,
			Clip: &Clip{ID: "silent-v", Kind: ClipVideo, MediaID: "m-silent", MediaPath: "silent.mp4", StartMs: 0, DurationMs: 2000, SourceDurMs: 5000},
		},
	}, 0); err != nil {
		t.Fatalf("OpAddClip silent video failed: %v", err)
	}
	if len(doc.Tracks[1].Clips) != 0 || doc.Tracks[0].Clips[0].LinkID != "" || doc.Tracks[0].Clips[0].Muted {
		t.Fatalf("expected no linked audio created for silent video, v=%+v a=%+v", doc.Tracks[0].Clips, doc.Tracks[1].Clips)
	}
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpDetachAudio, ClipID: "silent-v"}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected OpDetachAudio validation error on silent video, got %v", err)
	}

	// 2. OpAddClip(LinkedAudio) + OpDetachAudio copy Speed/SpeedRamp/Fade/Freeze.
	ramp := &SpeedRamp{Ease: "linear", Points: []SpeedRampPoint{{TimeRatio: 0, Speed: 1.0}, {TimeRatio: 1, Speed: 1.5}}}
	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op: OpAddClip, TrackID: "v1", LinkedAudio: true,
			Clip: &Clip{
				ID: "av1", Kind: ClipVideo, MediaID: "m-av", MediaPath: "av.mp4",
				StartMs: 2000, DurationMs: 2000, SourceDurMs: 5000,
				Speed: ptrFloat64(1.25), SpeedRamp: ramp,
				FadeInMs: 150, FadeOutMs: 250, FadeInCurve: FadeEaseIn, FadeOutCurve: FadeEaseOut,
			},
		},
		{
			Op: OpAddClip, TrackID: "v1",
			Clip: &Clip{
				ID: "av2", Kind: ClipVideo, MediaID: "m-av", MediaPath: "av.mp4",
				StartMs: 4000, DurationMs: 2000, SourceDurMs: 5000,
				Speed: ptrFloat64(1.5), FadeInMs: 100, FadeInCurve: FadeSmooth, Freeze: true,
			},
		},
		{Op: OpDetachAudio, ClipID: "av2"},
	}, 0); err != nil {
		t.Fatalf("linked/detach audio copy failed: %v", err)
	}
	a1 := doc.Tracks[1].Clips[0]
	a2 := doc.Tracks[1].Clips[1]
	if a1.FadeInMs != 150 || a1.FadeOutCurve != FadeEaseOut || a1.SpeedRamp == nil || len(a1.SpeedRamp.Points) != 2 {
		t.Fatalf("linked audio missing speed/ramp/fade fields: %+v", a1)
	}
	if a2.FadeInMs != 100 || a2.FadeInCurve != FadeSmooth || !a2.Freeze || a2.Speed == nil || *a2.Speed != 1.5 {
		t.Fatalf("detached audio missing speed/fade/freeze fields: %+v", a2)
	}

	// 3. OpTrimClip with Unlink:true clears LinkID and leaves audio partner untouched.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpTrimClip, ClipID: "av1", DurationMs: ptrInt64(1500), Unlink: true}}, 0); err != nil {
		t.Fatalf("OpTrimClip unlink failed: %v", err)
	}
	if doc.Tracks[0].Clips[1].LinkID != "" || doc.Tracks[1].Clips[0].DurationMs != 2000 {
		t.Fatalf("expected av1 unlinked and a1 untouched, v=%+v a=%+v", doc.Tracks[0].Clips[1], doc.Tracks[1].Clips[0])
	}

	// 4. Caption sync: OpCloseGaps, insertWithOverwrite, OpDeleteClips clamped ripple (newStart - oldStart).
	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op: OpUpdateCaptions,
			CaptionBlocks: []CaptionBlock{
				{
					ID: "cap-av1", ClipID: "av1", StartMs: 2000, EndMs: 3500, Text: "alpha beta",
					Words: []CaptionWord{{Text: "alpha", StartMs: 2100, EndMs: 2600}, {Text: "beta", StartMs: 2800, EndMs: 3400}},
				},
				{ID: "cap-av2", ClipID: "av2", StartMs: 4100, EndMs: 5500, Text: "gamma"},
			},
		},
		// Overwrite middle of av1 [2500..3000] -> splits cap-av1 into left ("alpha") and right ("beta").
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "ins", Kind: ClipSolid, StartMs: 2500, DurationMs: 500}},
	}, 0); err != nil {
		t.Fatalf("insertWithOverwrite caption sync failed: %v", err)
	}
	if len(doc.Captions.Blocks) != 3 {
		t.Fatalf("expected 3 caption blocks after overwrite split, got %+v", doc.Captions.Blocks)
	}
	// Delete av1-r [3000..3500] and close gaps on v1 -> av2 (at 4000) closes gap to 3000 (-1000ms), shifting cap-av2 to 3100ms!
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpDeleteClips, ClipIDs: []string{"av1-r"}},
		{Op: OpCloseGaps, TrackID: "v1"},
	}, 0); err != nil {
		t.Fatalf("OpCloseGaps caption sync failed: %v", err)
	}
	var foundAv2 bool
	for _, blk := range doc.Captions.Blocks {
		if blk.ID == "cap-av2" {
			foundAv2 = true
			if blk.StartMs != 3100 {
				t.Fatalf("expected cap-av2 shifted by -1000ms to 3100ms on OpCloseGaps, got %+v", blk)
			}
		}
	}
	if !foundAv2 {
		t.Fatalf("expected cap-av2 present")
	}

	// Ripple delete clamped at 0: delete a 2000ms clip at StartMs=0 while trailing clip is at StartMs=1000 -> newStart=0, delta=-1000 (not -2000).
	clampDoc := NewEmptyDocument(1280, 720, 30)
	clampDoc.Tracks[0].Clips = []Clip{
		{ID: "del-big", TrackID: "v1", Kind: ClipSolid, Name: "Del", StartMs: 0, DurationMs: 2000},
		{ID: "trail", TrackID: "v1", Kind: ClipSolid, Name: "Trail", StartMs: 1000, DurationMs: 1000},
	}
	clampDoc.Captions = &CaptionTrack{
		Enabled: true,
		Blocks: []CaptionBlock{{
			ID: "c-tr", ClipID: "trail", StartMs: 1200, EndMs: 1900, Text: "hi edge",
			Words: []CaptionWord{
				{Text: "hi", StartMs: 1200, EndMs: 1600},
				{Text: "edge", StartMs: 1700, EndMs: 1900},
			},
		}},
	}
	// Run OpDeleteClips ripple directly via internal ApplyOps? Note ValidateAndNormalize rejects >1ms overlap before ripple,
	// so test the exact ripple shift math by setting trail at StartMs=2000 and verifying clampCaptionsForClip drops zero-width words (we == ws) & rebuilds Text.
	clampDoc.Tracks[0].Clips[1].StartMs = 2000
	clampDoc.Captions.Blocks[0].StartMs = 2200
	clampDoc.Captions.Blocks[0].EndMs = 2900
	clampDoc.Captions.Blocks[0].Words = []CaptionWord{
		{Text: "hi", StartMs: 2200, EndMs: 2600},
		{Text: "edge", StartMs: 2700, EndMs: 2900},
	}
	// Clamping to [2200..2700] gives "edge" ws=2700, we=2700 -> dropped because we > ws!
	clampCaptionsForClip(&clampDoc, "trail", 2200, 2700)
	if len(clampDoc.Captions.Blocks) != 1 || clampDoc.Captions.Blocks[0].Text != "hi" || len(clampDoc.Captions.Blocks[0].Words) != 1 {
		t.Fatalf("expected clampCaptionsForClip to drop zero-width word and rebuild Text='hi', got %+v", clampDoc.Captions.Blocks)
	}
	// Also verify OpDeleteClips ripple shifts caption by newStart - oldStart when clip sits after deleted clip.
	if _, err := ApplyOps(&clampDoc, []EditOp{{Op: OpDeleteClips, ClipIDs: []string{"del-big"}, Ripple: true}}, 0); err != nil {
		t.Fatalf("ripple delete trail failed: %v", err)
	}
	if clampDoc.Tracks[0].Clips[0].StartMs != 0 || clampDoc.Captions.Blocks[0].StartMs != 200 {
		t.Fatalf("expected trail at 0ms and caption shifted by -2000ms to 200ms, clip=%+v cap=%+v", clampDoc.Tracks[0].Clips[0], clampDoc.Captions.Blocks[0])
	}

	splitDoc := CloneDocument(clampDoc)
	splitDoc.Tracks[0].Clips[0].DurationMs = 1000
	splitDoc.Captions.Blocks[0] = CaptionBlock{
		ID: "c-sp", ClipID: "trail", StartMs: 100, EndMs: 900, Text: "only-right",
		Words: []CaptionWord{{Text: "only-right", StartMs: 600, EndMs: 800}},
	}
	splitCaptionsForClip(&splitDoc, "trail", "trail-r", 500)
	if len(splitDoc.Captions.Blocks) != 1 || splitDoc.Captions.Blocks[0].ClipID != "trail-r" {
		t.Fatalf("expected splitCaptionsForClip to omit empty left side and assign right block, got %+v", splitDoc.Captions.Blocks)
	}
}

func TestColorGrade_LUTIntensityNilVsZeroAndClone(t *testing.T) {
	// nil LUTIntensity with LUTPath defaults to 1.0.
	resNil := ResolveLookGrade(&ColorGrade{LUTPath: "look.cube"})
	if resNil.LUTIntensity == nil || *resNil.LUTIntensity != 1.0 {
		t.Fatalf("expected nil LUTIntensity with LUTPath to default to 1.0, got %+v", resNil.LUTIntensity)
	}

	// Explicit 0.0 LUTIntensity with LUTPath MUST be preserved as 0.0.
	resZero := ResolveLookGrade(&ColorGrade{LUTPath: "look.cube", LUTIntensity: ptrFloat64(0.0)})
	if resZero.LUTIntensity == nil || *resZero.LUTIntensity != 0.0 {
		t.Fatalf("expected explicit 0.0 LUTIntensity preserved, got %+v", resZero.LUTIntensity)
	}

	// nil LUTIntensity without LUTPath stays nil.
	resNoLUT := ResolveLookGrade(&ColorGrade{LookID: "cinematic"})
	if resNoLUT.LUTIntensity != nil {
		t.Fatalf("expected nil LUTIntensity when no LUTPath, got %+v", resNoLUT.LUTIntensity)
	}

	// CloneDocument deep-copies LUTIntensity pointer.
	orig := NewEmptyDocument(1280, 720, 30)
	orig.Tracks[0].Clips = []Clip{{
		ID: "c1", TrackID: "v1", Kind: ClipSolid, StartMs: 0, DurationMs: 1000,
		Grade: &ColorGrade{LUTPath: "look.cube", LUTIntensity: ptrFloat64(0.5)},
	}}
	cloned := CloneDocument(orig)
	*cloned.Tracks[0].Clips[0].Grade.LUTIntensity = 0.0
	if *orig.Tracks[0].Clips[0].Grade.LUTIntensity != 0.5 {
		t.Fatalf("expected CloneDocument to deep-copy LUTIntensity pointer")
	}
}

func TestApplyOps_RippleMoveAndTrim(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "c1", Kind: ClipVideo, MediaPath: "a.mp4", StartMs: 0, DurationMs: 2000, SourceDurMs: 6000}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "c2", Kind: ClipVideo, MediaPath: "b.mp4", StartMs: 2000, DurationMs: 2000, SourceDurMs: 6000}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "c3", Kind: ClipSolid, StartMs: 4000, DurationMs: 1000, SolidColor: "#111111"}},
		{
			Op: OpUpdateCaptions,
			CaptionBlocks: []CaptionBlock{
				{ID: "cap2", ClipID: "c2", StartMs: 2100, EndMs: 2900, Text: "Second"},
				{ID: "cap3", ClipID: "c3", StartMs: 4100, EndMs: 4800, Text: "Third"},
			},
		},
	}, 0); err != nil {
		t.Fatalf("seed ripple timeline failed: %v", err)
	}

	// 1) Ripple move c1 right by +500ms -> c2 and c3 push right +500ms without overwrite!
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpMoveClip, ClipID: "c1", StartMs: ptrInt64(500), Ripple: true},
	}, 0); err != nil {
		t.Fatalf("ripple move right failed: %v", err)
	}
	clips := doc.Tracks[0].Clips
	if clips[0].StartMs != 500 || clips[1].StartMs != 2500 || clips[2].StartMs != 4500 {
		t.Fatalf("expected c1=500, c2=2500, c3=4500 after ripple move right, got %+v", clips)
	}
	if doc.Captions.Blocks[0].StartMs != 2600 || doc.Captions.Blocks[1].StartMs != 4600 {
		t.Fatalf("expected captions shifted +500ms, got %+v", doc.Captions.Blocks)
	}

	// 2) Ripple move c1 back to 0ms -> trailing c2/c3 pull left -500ms!
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpMoveClip, ClipID: "c1", StartMs: ptrInt64(0), Ripple: true},
	}, 0); err != nil {
		t.Fatalf("ripple move left failed: %v", err)
	}
	clips = doc.Tracks[0].Clips
	if clips[0].StartMs != 0 || clips[1].StartMs != 2000 || clips[2].StartMs != 4000 {
		t.Fatalf("expected c1=0, c2=2000, c3=4000 after ripple move left, got %+v", clips)
	}

	// 3) Ripple trim-end extend c1 from 2000ms to 3000ms -> pushes c2 to 3000ms and c3 to 5000ms without overwriting c2!
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpTrimClip, ClipID: "c1", DurationMs: ptrInt64(3000), Ripple: true},
	}, 0); err != nil {
		t.Fatalf("ripple trim extend failed: %v", err)
	}
	clips = doc.Tracks[0].Clips
	if clips[0].DurationMs != 3000 || clips[1].StartMs != 3000 || clips[2].StartMs != 5000 {
		t.Fatalf("expected c2 pushed to 3000ms and c3 to 5000ms on ripple extend, got %+v", clips)
	}

	// 4) Ripple trim-start shorten c1 (StartMs=500, DurationMs=2500) -> keeps c1 head anchored at 0ms, advances sourceStartMs to 500ms, pulls c2/c3 left by -500ms!
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpTrimClip, ClipID: "c1", StartMs: ptrInt64(500), Ripple: true},
	}, 0); err != nil {
		t.Fatalf("ripple trim head shorten failed: %v", err)
	}
	clips = doc.Tracks[0].Clips
	if clips[0].StartMs != 0 || clips[0].DurationMs != 2500 || clips[0].SourceStartMs != 500 ||
		clips[1].StartMs != 2500 || clips[2].StartMs != 4500 {
		t.Fatalf("unexpected sticky trim-start shorten state: %+v", clips)
	}
}

func assertFloatNear(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("%s: got %v, want %v", label, got, want)
	}
}

func TestKeyframes_EvalSplitTrimAndValidation(t *testing.T) {
	// 1. Enums and Valid().
	if len(KeyframeProperties()) != 6 || len(KeyframeEasings()) != 5 {
		t.Fatalf("unexpected keyframe enum counts: props=%d easings=%d", len(KeyframeProperties()), len(KeyframeEasings()))
	}
	for _, p := range KeyframeProperties() {
		if !p.Valid() {
			t.Fatalf("expected property %q valid", p)
		}
	}
	if KeyframeProperty("skew").Valid() {
		t.Fatal("expected bogus property invalid")
	}
	for _, e := range KeyframeEasings() {
		if !e.Valid() {
			t.Fatalf("expected easing %q valid", e)
		}
	}
	if KeyframeEasing("elastic").Valid() {
		t.Fatal("expected bogus easing invalid")
	}

	// 2. EvaluateKeyframeTrack & EvaluateKeyframeProperty across all easings.
	if got := EvaluateKeyframeTrack(KeyframeTrack{Property: KeyframeOpacity}, 500, 0.75); got != 0.75 {
		t.Fatalf("empty track fallback mismatch: got %v", got)
	}
	if got, ok := EvaluateKeyframeProperty(nil, KeyframeOpacity, 100, 0.8); ok || got != 0.8 {
		t.Fatalf("missing property mismatch: got=%v ok=%v", got, ok)
	}
	single := KeyframeTrack{Property: KeyframeScale, Points: []KeyframePoint{{TimeMs: 500, Value: 1.5}}}
	assertFloatNear(t, "single before", EvaluateKeyframeTrack(single, 0, 1.0), 1.5)
	assertFloatNear(t, "single after", EvaluateKeyframeTrack(single, 1200, 1.0), 1.5)

	holdTrack := KeyframeTrack{
		Property: KeyframePosX,
		Points: []KeyframePoint{
			{TimeMs: 0, Value: 0.0, Easing: EaseHold},
			{TimeMs: 1000, Value: 10.0, Easing: EaseLinear},
			{TimeMs: 2000, Value: 20.0},
		},
	}
	assertFloatNear(t, "hold mid", EvaluateKeyframeTrack(holdTrack, 999, -1), 0.0)
	assertFloatNear(t, "hold exact step", EvaluateKeyframeTrack(holdTrack, 1000, -1), 10.0)
	assertFloatNear(t, "empty easing linear mid", EvaluateKeyframeTrack(holdTrack, 1500, -1), 15.0)

	easeCases := []struct {
		easing KeyframeEasing
		tMs    int64
		want   float64
	}{
		{EaseLinear, 250, 2.5},
		{"", 500, 5.0},
		{EaseIn, 500, 2.5},
		{EaseOut, 500, 7.5},
		{EaseInOut, 250, 1.5625},
		{EaseInOut, 500, 5.0},
	}
	for _, tc := range easeCases {
		tr := KeyframeTrack{
			Property: KeyframeRotation,
			Points: []KeyframePoint{
				{TimeMs: 0, Value: 0, Easing: tc.easing},
				{TimeMs: 1000, Value: 10},
			},
		}
		assertFloatNear(t, "easing_"+string(tc.easing), EvaluateKeyframeTrack(tr, tc.tMs, 0), tc.want)
	}

	// 3. NormalizeAndValidateKeyframes: bounds by ClipKind, NaN/Inf, count cap, merge/dedup/sort.
	invalidCases := []struct {
		name   string
		kind   ClipKind
		tracks []KeyframeTrack
	}{
		{"invalid_prop", ClipVideo, []KeyframeTrack{{Property: "blur", Points: []KeyframePoint{{TimeMs: 0, Value: 1}}}}},
		{"invalid_easing", ClipVideo, []KeyframeTrack{{Property: KeyframeOpacity, Points: []KeyframePoint{{TimeMs: 0, Value: 1, Easing: "bounce"}}}}},
		{"nan_val", ClipVideo, []KeyframeTrack{{Property: KeyframeOpacity, Points: []KeyframePoint{{TimeMs: 0, Value: math.NaN()}}}}},
		{"inf_val", ClipVideo, []KeyframeTrack{{Property: KeyframeOpacity, Points: []KeyframePoint{{TimeMs: 0, Value: math.Inf(1)}}}}},
		{"audio_disallow_pos_x", ClipAudio, []KeyframeTrack{{Property: KeyframePosX, Points: []KeyframePoint{{TimeMs: 0, Value: 0.1}}}}},
		{"audio_gain_oob", ClipAudio, []KeyframeTrack{{Property: KeyframeGainDB, Points: []KeyframePoint{{TimeMs: 0, Value: 13.0}}}}},
		{"text_disallow_scale", ClipText, []KeyframeTrack{{Property: KeyframeScale, Points: []KeyframePoint{{TimeMs: 0, Value: 1.5}}}}},
		{"text_pos_oob", ClipText, []KeyframeTrack{{Property: KeyframePosX, Points: []KeyframePoint{{TimeMs: 0, Value: 1.2}}}}},
		{"image_disallow_gain", ClipImage, []KeyframeTrack{{Property: KeyframeGainDB, Points: []KeyframePoint{{TimeMs: 0, Value: 0}}}}},
		{"solid_scale_oob", ClipSolid, []KeyframeTrack{{Property: KeyframeScale, Points: []KeyframePoint{{TimeMs: 0, Value: 0.05}}}}},
	}
	for _, tc := range invalidCases {
		if _, err := NormalizeAndValidateKeyframes(tc.tracks, tc.kind, 2000); !apperr.IsCode(err, apperr.CodeValidation) {
			t.Fatalf("%s: expected validation error, got %v", tc.name, err)
		}
	}

	tooMany := make([]KeyframePoint, MaxKeyframesPerProperty+1)
	for i := range tooMany {
		tooMany[i] = KeyframePoint{TimeMs: int64(i * 10), Value: 0.5}
	}
	if _, err := NormalizeAndValidateKeyframes([]KeyframeTrack{{Property: KeyframeOpacity, Points: tooMany}}, ClipVideo, 2000); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation error for > %d points, got %v", MaxKeyframesPerProperty, err)
	}
	// Duplicate timestamp collapses to 64 points -> valid.
	tooMany[MaxKeyframesPerProperty].TimeMs = 0
	if norm, err := NormalizeAndValidateKeyframes([]KeyframeTrack{{Property: KeyframeOpacity, Points: tooMany}}, ClipVideo, 2000); err != nil || len(norm[0].Points) != MaxKeyframesPerProperty {
		t.Fatalf("expected 65 points with duplicate collapsed to %d, got err=%v len=%d", MaxKeyframesPerProperty, err, len(norm[0].Points))
	}

	// Merge duplicate properties, clamp timestamps, last-write-wins dedup, drop empty, sort by Property.
	merged, err := NormalizeAndValidateKeyframes([]KeyframeTrack{
		{Property: KeyframePosX, Points: []KeyframePoint{{TimeMs: 3000, Value: 1.5}, {TimeMs: -100, Value: -1.0}}},
		{Property: KeyframeScale, Points: nil},
		{Property: KeyframeGainDB, Points: []KeyframePoint{{TimeMs: 500, Value: -6.0}}},
		{Property: KeyframePosX, Points: []KeyframePoint{{TimeMs: 2500, Value: 0.25}}},
	}, ClipVideo, 2000)
	if err != nil {
		t.Fatalf("expected valid merge/normalize, got %v", err)
	}
	if len(merged) != 2 || merged[0].Property != KeyframeGainDB || merged[1].Property != KeyframePosX {
		t.Fatalf("expected empty dropped and sorted [gain_db, pos_x], got %+v", merged)
	}
	if len(merged[1].Points) != 2 || merged[1].Points[0].TimeMs != 0 || merged[1].Points[1].TimeMs != 2000 || merged[1].Points[1].Value != 0.25 {
		t.Fatalf("expected clamped/deduped last-write-wins pos_x points, got %+v", merged[1].Points)
	}

	// 4. SliceKeyframesForSplit continuity across straddling EaseInOut, EaseHold, exact point, and one-sided tracks.
	splitTracks := []KeyframeTrack{
		{
			Property: KeyframeOpacity,
			Points: []KeyframePoint{
				{TimeMs: 0, Value: 0.0, Easing: EaseInOut},
				{TimeMs: 2000, Value: 1.0},
			},
		},
		{
			Property: KeyframeScale,
			Points: []KeyframePoint{
				{TimeMs: 0, Value: 1.0, Easing: EaseHold},
				{TimeMs: 2000, Value: 2.0},
			},
		},
		{
			Property: KeyframePosX,
			Points: []KeyframePoint{
				{TimeMs: 0, Value: 0.0},
				{TimeMs: 500, Value: 0.5},
				{TimeMs: 2000, Value: 1.0},
			},
		},
		{
			Property: KeyframeRotation,
			Points: []KeyframePoint{
				{TimeMs: 1200, Value: 45},
				{TimeMs: 1800, Value: 90},
			},
		},
	}
	leftSplit, rightSplit := SliceKeyframesForSplit(splitTracks, 500)
	wantOpAt500 := EvaluateKeyframeTrack(splitTracks[0], 500, 0)
	gotLeftOp, okL := EvaluateKeyframeProperty(leftSplit, KeyframeOpacity, 500, -1)
	gotRightOp, okR := EvaluateKeyframeProperty(rightSplit, KeyframeOpacity, 0, -1)
	if !okL || !okR {
		t.Fatalf("expected opacity track in both halves, okL=%v okR=%v", okL, okR)
	}
	assertFloatNear(t, "split left boundary opacity", gotLeftOp, wantOpAt500)
	assertFloatNear(t, "split right boundary opacity", gotRightOp, wantOpAt500)
	if rightSplit[0].Points[0].Easing != EaseInOut {
		t.Fatalf("expected right boundary to inherit EaseInOut, got %q", rightSplit[0].Points[0].Easing)
	}
	if v, ok := EvaluateKeyframeProperty(rightSplit, KeyframeScale, 1000, -1); !ok || v != 1.0 {
		t.Fatalf("expected hold boundary on right scale to hold 1.0 until 1500ms, got %v ok=%v", v, ok)
	}
	if _, ok := EvaluateKeyframeProperty(leftSplit, KeyframeRotation, 0, 0); ok {
		t.Fatalf("expected one-sided right-only rotation omitted from left half")
	}

	// 5. ShiftKeyframesForTrim: straddling head+tail trim and negative head extension.
	trimmed := ShiftKeyframesForTrim([]KeyframeTrack{{
		Property: KeyframeOpacity,
		Points:   []KeyframePoint{{TimeMs: 0, Value: 0.0, Easing: EaseLinear}, {TimeMs: 2000, Value: 1.0}},
	}}, 500, 1000)
	if len(trimmed) != 1 || len(trimmed[0].Points) != 2 {
		t.Fatalf("expected 2 boundary points after straddling trim, got %+v", trimmed)
	}
	assertFloatNear(t, "trim start val", trimmed[0].Points[0].Value, 0.25)
	assertFloatNear(t, "trim end val", trimmed[0].Points[1].Value, 0.75)
	if trimmed[0].Points[0].TimeMs != 0 || trimmed[0].Points[1].TimeMs != 1000 {
		t.Fatalf("expected shifted timestamps [0, 1000], got %+v", trimmed[0].Points)
	}
	extended := ShiftKeyframesForTrim(trimmed, -300, 1500)
	if len(extended) != 1 || extended[0].Points[0].TimeMs != 300 || extended[0].Points[1].TimeMs != 1300 {
		t.Fatalf("expected negative headDeltaMs to shift points right by 300ms, got %+v", extended)
	}

	// 6. ApplyOps integration: OpUpdateClip, OpSplitClip, OpTrimClip (ripple + linked), insertWithOverwrite, ClearKeyframes, CloneDocument.
	doc := NewEmptyDocument(1920, 1080, 30)
	doc.MediaBin = []MediaItem{{ID: "m1", MediaPath: "a.mp4", Name: "A", Kind: ClipVideo, DurationMs: 10000, HasAudio: true}}
	if _, err := ApplyOps(&doc, []EditOp{
		{
			Op: OpAddClip, TrackID: "v1", LinkedAudio: true,
			Clip: &Clip{
				ID: "c1", Kind: ClipVideo, MediaID: "m1", MediaPath: "a.mp4",
				Name: "C1", StartMs: 0, DurationMs: 4000, SourceDurMs: 10000,
			},
		},
		{
			Op: OpUpdateClip, ClipID: "c1",
			Keyframes: []KeyframeTrack{
				{Property: KeyframeOpacity, Points: []KeyframePoint{{TimeMs: 0, Value: 0}, {TimeMs: 4000, Value: 1}}},
			},
		},
		{
			Op: OpUpdateClip, ClipID: "c1-aud",
			Keyframes: []KeyframeTrack{
				{Property: KeyframeGainDB, Points: []KeyframePoint{{TimeMs: 0, Value: -12}, {TimeMs: 4000, Value: 0}}},
			},
		},
	}, 0); err != nil {
		t.Fatalf("seed keyframed linked clip: %v", err)
	}

	cloneCheck := CloneDocument(doc)
	cloneCheck.Tracks[0].Clips[0].Keyframes[0].Points[0].Value = 0.99
	if doc.Tracks[0].Clips[0].Keyframes[0].Points[0].Value != 0 {
		t.Fatalf("CloneDocument did not deep-copy clip Keyframes")
	}

	// Split at 2000ms -> c1 [0..2000] and c1-part [2000..4000] (plus linked audio).
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpSplitClip, ClipID: "c1", SplitTimeMs: ptrInt64(2000)}}, 0); err != nil {
		t.Fatalf("split keyframed clip: %v", err)
	}
	assertFloatNear(t, "split video left end", EvaluateKeyframeTrack(doc.Tracks[0].Clips[0].Keyframes[0], 2000, -1), 0.5)
	assertFloatNear(t, "split video right start", EvaluateKeyframeTrack(doc.Tracks[0].Clips[1].Keyframes[0], 0, -1), 0.5)
	assertFloatNear(t, "split audio right start", EvaluateKeyframeTrack(doc.Tracks[1].Clips[1].Keyframes[0], 0, -99), -6.0)

	// Ripple head-shorten c1-part (StartMs 2000 -> 2500, dur 2000 -> 1500): trimmedStart stays 2000, keyframes shift by +500!
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpTrimClip, ClipID: "c1-part", StartMs: ptrInt64(2500), Ripple: true}}, 0); err != nil {
		t.Fatalf("ripple trim keyframed clip: %v", err)
	}
	assertFloatNear(t, "ripple trimmed video start", EvaluateKeyframeTrack(doc.Tracks[0].Clips[1].Keyframes[0], 0, -1), 0.625)
	assertFloatNear(t, "ripple trimmed linked audio start", EvaluateKeyframeTrack(doc.Tracks[1].Clips[1].Keyframes[0], 0, -99), -4.5)

	// insertWithOverwrite Case 2 (interior split on c1 [0..2000] via [500..1500]).
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "cut", Kind: ClipSolid, StartMs: 500, DurationMs: 1000}},
	}, 0); err != nil {
		t.Fatalf("overwrite middle split keyframes: %v", err)
	}
	assertFloatNear(t, "overwrite left end", EvaluateKeyframeTrack(doc.Tracks[0].Clips[0].Keyframes[0], 500, -1), 0.125)
	assertFloatNear(t, "overwrite right start", EvaluateKeyframeTrack(doc.Tracks[0].Clips[2].Keyframes[0], 0, -1), 0.375)

	// ClearKeyframes removes keyframes.
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpUpdateClip, ClipID: "c1", ClearKeyframes: true}}, 0); err != nil {
		t.Fatalf("clear keyframes: %v", err)
	}
	if len(doc.Tracks[0].Clips[0].Keyframes) != 0 {
		t.Fatalf("expected keyframes cleared, got %+v", doc.Tracks[0].Clips[0].Keyframes)
	}
}

func TestApplyOps_ManageMediaFoldersAndUndo(t *testing.T) {
	doc := NewEmptyDocument(1920, 1080, 30)
	doc.MediaBin = []MediaItem{
		{ID: "m1", MediaPath: "a.mp4", Name: "A", Kind: ClipVideo, Folder: "  B-Roll  "},
		{ID: "m2", MediaPath: "b.wav", Name: "B", Kind: ClipAudio, Folder: "SFX"},
	}
	if err := ValidateAndNormalize(&doc, 0); err != nil {
		t.Fatalf("initial validate failed: %v", err)
	}
	if !slices.Equal(doc.MediaFolders, []string{"B-Roll", "SFX"}) {
		t.Fatalf("expected MediaFolders unioned & sorted [B-Roll SFX], got %+v", doc.MediaFolders)
	}

	// Reject empty/invalid folder ops without mutating doc.
	for _, badOp := range []EditOp{
		{Op: OpManageMediaFolders, FolderAction: "add", FolderName: "   "},
		{Op: OpManageMediaFolders, FolderAction: "rename", FolderName: "B-Roll", NewFolderName: ""},
		{Op: OpManageMediaFolders, FolderAction: "rename", FolderName: "", NewFolderName: "X"},
		{Op: OpManageMediaFolders, FolderAction: "delete", FolderName: ""},
		{Op: OpManageMediaFolders, FolderAction: "move", FolderName: "B-Roll"},
	} {
		if _, err := ApplyOps(&doc, []EditOp{badOp}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
			t.Fatalf("expected validation error for %+v, got %v", badOp, err)
		}
	}

	// Add folder + undo snapshot check.
	snapBeforeAdd := CloneDocument(doc)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpManageMediaFolders, FolderAction: "add", FolderName: "  Audio  "},
		{Op: OpManageMediaFolders, FolderAction: "add", FolderName: "B-Roll"},
	}, 0); err != nil {
		t.Fatalf("add folder failed: %v", err)
	}
	if !slices.Equal(doc.MediaFolders, []string{"Audio", "B-Roll", "SFX"}) {
		t.Fatalf("unexpected MediaFolders after add: %+v", doc.MediaFolders)
	}
	if !slices.Equal(snapBeforeAdd.MediaFolders, []string{"B-Roll", "SFX"}) {
		t.Fatalf("undo snapshot MediaFolders mutated unexpectedly: %+v", snapBeforeAdd.MediaFolders)
	}

	// Rename B-Roll -> Selects, then merge SFX -> Audio.
	snapBeforeRename := CloneDocument(doc)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpManageMediaFolders, FolderAction: "rename", FolderName: " B-Roll ", NewFolderName: " Selects "},
		{Op: OpManageMediaFolders, FolderAction: "rename", FolderName: "SFX", NewFolderName: "Audio"},
	}, 0); err != nil {
		t.Fatalf("rename folder failed: %v", err)
	}
	if !slices.Equal(doc.MediaFolders, []string{"Audio", "Selects"}) {
		t.Fatalf("unexpected MediaFolders after rename: %+v", doc.MediaFolders)
	}
	if doc.MediaBin[0].Folder != "Selects" || doc.MediaBin[1].Folder != "Audio" {
		t.Fatalf("expected MediaBin folders updated, got %+v", doc.MediaBin)
	}

	// Delete Selects -> removes folder & clears MediaBin[0].Folder.
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpManageMediaFolders, FolderAction: "delete", FolderName: "Selects"},
	}, 0); err != nil {
		t.Fatalf("delete folder failed: %v", err)
	}
	if !slices.Equal(doc.MediaFolders, []string{"Audio"}) || doc.MediaBin[0].Folder != "" {
		t.Fatalf("expected Selects removed and m1.Folder cleared, folders=%+v bin=%+v", doc.MediaFolders, doc.MediaBin)
	}

	// Simulated Undo restores snapBeforeRename completely.
	doc = CloneDocument(snapBeforeRename)
	if !slices.Equal(doc.MediaFolders, []string{"Audio", "B-Roll", "SFX"}) || doc.MediaBin[0].Folder != "B-Roll" {
		t.Fatalf("expected undo snapshot restore, got folders=%+v bin=%+v", doc.MediaFolders, doc.MediaBin)
	}
}

func TestApplyOps_RollEditAndLinkedSync(t *testing.T) {
	// 1. Validation failures (missing, same, different tracks, non-adjacent, locked).
	base := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&base, []EditOp{
		{Op: OpAddTrack, TrackID: "v2", TrackKind: TrackVideo},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "l", Kind: ClipVideo, MediaPath: "a.mp4", StartMs: 0, DurationMs: 2000, SourceDurMs: 4000}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "gap-r", Kind: ClipVideo, MediaPath: "b.mp4", StartMs: 2200, DurationMs: 2000, SourceDurMs: 4000}},
		{Op: OpAddClip, TrackID: "v2", Clip: &Clip{ID: "other-tr", Kind: ClipSolid, StartMs: 2000, DurationMs: 1000}},
	}, 0); err != nil {
		t.Fatalf("seed validation doc: %v", err)
	}
	if _, err := ApplyOps(&base, []EditOp{{Op: OpRollEdit, LeftClipID: "l", RightClipID: "missing", DeltaMs: 100}}, 0); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected CodeNotFound for missing right clip, got %v", err)
	}
	if _, err := ApplyOps(&base, []EditOp{{Op: OpRollEdit, LeftClipID: "l", RightClipID: "l", DeltaMs: 100}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for identical left/right clip IDs, got %v", err)
	}
	if _, err := ApplyOps(&base, []EditOp{{Op: OpRollEdit, LeftClipID: "l", RightClipID: "other-tr", DeltaMs: 100}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for cross-track roll, got %v", err)
	}
	if _, err := ApplyOps(&base, []EditOp{{Op: OpRollEdit, LeftClipID: "l", RightClipID: "gap-r", DeltaMs: 100}}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for non-adjacent clips, got %v", err)
	}

	// 2. Primary roll edit with MinRollDuration, source bounds, reversed clip, keyframes, and captions.
	doc := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&doc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "left", Kind: ClipVideo, MediaPath: "a.mp4",
			StartMs: 0, DurationMs: 2000, SourceStartMs: 500, SourceDurMs: 3000,
			Reversed: true,
			Keyframes: []KeyframeTrack{
				{Property: KeyframeOpacity, Points: []KeyframePoint{{TimeMs: 0, Value: 0.0}, {TimeMs: 2000, Value: 1.0}}},
			},
		}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{
			ID: "right", Kind: ClipVideo, MediaPath: "b.mp4",
			StartMs: 2000, DurationMs: 2000, SourceStartMs: 400, SourceDurMs: 5000,
			Keyframes: []KeyframeTrack{
				{Property: KeyframeOpacity, Points: []KeyframePoint{{TimeMs: 0, Value: 1.0}, {TimeMs: 2000, Value: 0.0}}},
			},
		}},
		{Op: OpUpdateCaptions, Captions: &CaptionTrack{
			Enabled: true,
			Blocks: []CaptionBlock{
				{ID: "cap-l", ClipID: "left", StartMs: 100, EndMs: 1900, Text: "left"},
				{ID: "cap-r", ClipID: "right", StartMs: 2100, EndMs: 3800, Text: "right"},
			},
		}},
	}, 0); err != nil {
		t.Fatalf("seed primary roll doc: %v", err)
	}

	// Reversed left has 500ms head handle in source (SourceStartMs=500 -> can extend right by at most 500ms before SourceStartMs hits 0!).
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpRollEdit, LeftClipID: "left", RightClipID: "right", DeltaMs: 900}}, 0); err != nil {
		t.Fatalf("roll right clamped by reversed source start: %v", err)
	}
	lClip := doc.Tracks[0].Clips[0]
	rClip := doc.Tracks[0].Clips[1]
	if lClip.DurationMs != 2500 || lClip.SourceStartMs != 0 || rClip.StartMs != 2500 || rClip.DurationMs != 1500 || rClip.SourceStartMs != 900 {
		t.Fatalf("unexpected clamped reversed roll right state: left=%+v right=%+v", lClip, rClip)
	}
	assertFloatNear(t, "rolled right keyframe start", EvaluateKeyframeTrack(rClip.Keyframes[0], 0, -1), 0.75)
	if doc.Captions.Blocks[1].StartMs != 2500 {
		t.Fatalf("expected right caption clamped to 2500ms, got %+v", doc.Captions.Blocks[1])
	}

	// Roll left by -2450ms -> clamped by MinRollDuration (100ms) or right SourceStartMs=900 (900ms head handle -> delta=-900!).
	if _, err := ApplyOps(&doc, []EditOp{{Op: OpRollEdit, LeftClipID: "left", RightClipID: "right", DeltaMs: -2450}}, 0); err != nil {
		t.Fatalf("roll left clamped by right source start: %v", err)
	}
	lClip = doc.Tracks[0].Clips[0]
	rClip = doc.Tracks[0].Clips[1]
	if lClip.DurationMs != 1600 || lClip.SourceStartMs != 900 || rClip.StartMs != 1600 || rClip.DurationMs != 2400 || rClip.SourceStartMs != 0 {
		t.Fatalf("unexpected clamped roll left state: left=%+v right=%+v", lClip, rClip)
	}
	assertFloatNear(t, "rolled left keyframe end", EvaluateKeyframeTrack(lClip.Keyframes[0], 1600, -1), 0.8)
	assertFloatNear(t, "rolled right keyframe shifted", EvaluateKeyframeTrack(rClip.Keyframes[0], 900, -1), 0.75)
	if doc.Captions.Blocks[0].EndMs != 1600 {
		t.Fatalf("expected left caption clamped to 1600ms, got %+v", doc.Captions.Blocks[0])
	}

	// Verify MinRollDuration=100ms clamping on unbounded solid clips.
	solidDoc := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&solidDoc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "s1", Kind: ClipSolid, StartMs: 0, DurationMs: 500}},
		{Op: OpAddClip, TrackID: "v1", Clip: &Clip{ID: "s2", Kind: ClipSolid, StartMs: 500, DurationMs: 500}},
		{Op: OpRollEdit, LeftClipID: "s1", RightClipID: "s2", DeltaMs: 480},
	}, 0); err != nil {
		t.Fatalf("solid roll min duration clamp: %v", err)
	}
	if solidDoc.Tracks[0].Clips[0].DurationMs != 900 || solidDoc.Tracks[0].Clips[1].DurationMs != 100 {
		t.Fatalf("expected MinRollDuration=100 clamp [900, 100], got %+v", solidDoc.Tracks[0].Clips)
	}

	// 3. Linked 4-clip roll sync, cross-pair source clamping, locked partner rejection, and Unlink:true.
	linkedDoc := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&linkedDoc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", LinkedAudio: true, Clip: &Clip{
			ID: "v-left", Kind: ClipVideo, MediaPath: "l.mp4",
			StartMs: 0, DurationMs: 2000, SourceStartMs: 0, SourceDurMs: 4000,
		}},
		{Op: OpAddClip, TrackID: "v1", LinkedAudio: true, Clip: &Clip{
			ID: "v-right", Kind: ClipVideo, MediaPath: "r.mp4",
			StartMs: 2000, DurationMs: 2000, SourceStartMs: 1000, SourceDurMs: 5000,
		}},
	}, 0); err != nil {
		t.Fatalf("seed linked roll doc: %v", err)
	}
	// Make linked audio left clip tighter on tail source (only 300ms remaining) than v-left (2000ms remaining).
	linkedDoc.Tracks[1].Clips[0].SourceDurMs = 2300

	// Lock a1 -> roll edit must reject because linked partner track is locked.
	if _, err := ApplyOps(&linkedDoc, []EditOp{
		{Op: OpUpdateTrack, TrackID: "a1", TrackLocked: ptrBool(true)},
		{Op: OpRollEdit, LeftClipID: "v-left", RightClipID: "v-right", DeltaMs: 200},
	}, 0); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation when linked partner track is locked, got %v", err)
	}

	// Unlock and roll +800ms -> clamps to +300ms across ALL 4 clips!
	affected, err := ApplyOps(&linkedDoc, []EditOp{
		{Op: OpRollEdit, LeftClipID: "v-left", RightClipID: "v-right", DeltaMs: 800},
	}, 0)
	if err != nil {
		t.Fatalf("linked roll edit failed: %v", err)
	}
	if len(affected) != 4 {
		t.Fatalf("expected 4 affected clip IDs on linked roll, got %+v", affected)
	}
	vl, vr := linkedDoc.Tracks[0].Clips[0], linkedDoc.Tracks[0].Clips[1]
	al, ar := linkedDoc.Tracks[1].Clips[0], linkedDoc.Tracks[1].Clips[1]
	if vl.DurationMs != 2300 || vr.StartMs != 2300 || vr.DurationMs != 1700 || vr.SourceStartMs != 1300 ||
		al.DurationMs != 2300 || ar.StartMs != 2300 || ar.DurationMs != 1700 || ar.SourceStartMs != 1300 {
		t.Fatalf("linked roll sync mismatch: vl=%+v vr=%+v al=%+v ar=%+v", vl, vr, al, ar)
	}

	// Roll with Unlink: true -> rolls v1 only, clears LinkID on v1 pair, leaves a1 untouched.
	if _, err := ApplyOps(&linkedDoc, []EditOp{
		{Op: OpRollEdit, LeftClipID: "v-left", RightClipID: "v-right", DeltaMs: -200, Unlink: true},
	}, 0); err != nil {
		t.Fatalf("unlinked roll edit failed: %v", err)
	}
	vl, vr = linkedDoc.Tracks[0].Clips[0], linkedDoc.Tracks[0].Clips[1]
	al, ar = linkedDoc.Tracks[1].Clips[0], linkedDoc.Tracks[1].Clips[1]
	if vl.DurationMs != 2100 || vr.StartMs != 2100 || vl.LinkID != "" || vr.LinkID != "" {
		t.Fatalf("expected primary unlinked and rolled -200ms, got vl=%+v vr=%+v", vl, vr)
	}
	if al.DurationMs != 2300 || ar.StartMs != 2300 {
		t.Fatalf("expected audio clips untouched on Unlink:true roll, got al=%+v ar=%+v", al, ar)
	}

	// KeepLinked: false preserves LinkID when moving or trimming a still-linked pair without mutating its partner.
	keepFalseDoc := NewEmptyDocument(1920, 1080, 30)
	if _, err := ApplyOps(&keepFalseDoc, []EditOp{
		{Op: OpAddClip, TrackID: "v1", LinkedAudio: true, Clip: &Clip{
			ID: "kv", Kind: ClipVideo, MediaPath: "k.mp4",
			StartMs: 0, DurationMs: 2000, SourceDurMs: 4000,
		}},
	}, 0); err != nil {
		t.Fatalf("seed KeepLinked doc: %v", err)
	}
	if _, err := ApplyOps(&keepFalseDoc, []EditOp{
		{Op: OpTrimClip, ClipID: "kv", DurationMs: ptrInt64(1600), KeepLinked: ptrBool(false)},
	}, 0); err != nil {
		t.Fatalf("KeepLinked=false trim failed: %v", err)
	}
	kv := keepFalseDoc.Tracks[0].Clips[0]
	ka := keepFalseDoc.Tracks[1].Clips[0]
	if kv.DurationMs != 1600 || kv.LinkID == "" || ka.DurationMs != 2000 || ka.LinkID == "" {
		t.Fatalf("expected only primary trimmed while keeping LinkID, got kv=%+v ka=%+v", kv, ka)
	}
}
