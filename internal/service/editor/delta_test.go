package editor

import "testing"

func TestCrossTrackDelta(t *testing.T) {
	a, b := historyFixture(3), historyFixture(3)
	b.Revision++
	clip := b.Tracks[0].Clips[2]
	clip.TrackID = b.Tracks[1].ID
	b.Tracks[1].Clips = append(b.Tracks[1].Clips, clip)
	b.Tracks[0].Clips = b.Tracks[0].Clips[:2]
	n := ProjectUpdatedNotice{Previous: &a, Document: b, Revision: b.Revision}
	d, ok := n.Delta()
	if !ok || d.Start != 2 || d.Remove != 1 || len(d.Additional) != 1 || d.Additional[0].Clips[0].ID != clip.ID {
		t.Fatalf("bad delta: %+v", d)
	}
	n.Document.Tracks[1].ID = "other"
	if _, ok = n.Delta(); ok {
		t.Fatal("track structure requires snapshot")
	}
}
