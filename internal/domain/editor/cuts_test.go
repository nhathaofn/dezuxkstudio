package editor

import (
	"math"
	"testing"
)

func TestCutEffectsAndRippleWords(t *testing.T) {
	for _, op := range []OpKind{OpSplitClip, OpTrimClip} {
		d := NewEmptyDocument(1280, 720, 30)
		tr := &d.Tracks[0]
		tr.Clips = []Clip{{ID: "v", TrackID: tr.ID, Kind: ClipVideo, MediaPath: "fixture.mp4", DurationMs: 2000, SourceDurMs: 5000, FadeInMs: 200, FadeOutMs: 300, SpeedRamp: &SpeedRamp{Ease: "linear", Points: []SpeedRampPoint{{TimeRatio: 0, Speed: 1}, {TimeRatio: 1, Speed: 2}}}, Transform: &ClipTransform{Scale: 1, ZoomMove: &ZoomMove{Enabled: true, StartScale: 1, EndScale: 2}}}}
		d.Captions = &CaptionTrack{Enabled: true, Blocks: []CaptionBlock{{ID: "b", ClipID: "v", StartMs: 1200, EndMs: 1600, Text: "ok", Words: []CaptionWord{{Text: "ok", StartMs: 1250, EndMs: 1550}}}}}
		cut := int64(1000)
		edit := EditOp{Op: op, ClipID: "v", SplitTimeMs: &cut}
		if op == OpTrimClip {
			edit = EditOp{Op: op, ClipID: "v", StartMs: &cut, Ripple: true}
		}
		if _, err := ApplyOps(&d, []EditOp{edit}, 0); err != nil {
			t.Fatal(err)
		}
		clips := d.Tracks[0].Clips
		r := clips[len(clips)-1]
		if r.FadeInMs != 0 || r.FadeOutMs != 300 || math.Abs(EvaluateSpeedRamp(r.Speed, r.SpeedRamp, 0)-1.5) > 1e-6 || r.Transform.ZoomMove.StartScale != 1.5 {
			t.Errorf("%s right restarted effects", op)
		}
		if op == OpSplitClip {
			l := clips[0]
			if l.FadeOutMs != 0 || l.Transform.ZoomMove.EndScale != 1.5 || EvaluateSpeedRamp(l.Speed, l.SpeedRamp, 1) != 1.5 {
				t.Error("left effects")
			}
		} else if len(d.Captions.Blocks) != 1 || d.Captions.Blocks[0].StartMs != 200 || d.Captions.Blocks[0].Words[0].StartMs != 250 {
			t.Errorf("ripple %+v", d.Captions)
		}
	}
}
