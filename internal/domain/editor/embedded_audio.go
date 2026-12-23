package editor

// EmbeddedAudioTracks builds transient mixer inputs without modifying the saved timeline.
func EmbeddedAudioTracks(doc *ProjectDocument) []Track {
	var tracks []Track
	for _, tr := range doc.Tracks {
		if tr.Kind != TrackVideo || tr.Hidden || tr.Muted {
			continue
		}
		mix := Track{ID: tr.ID, Kind: TrackAudio, GainDB: tr.GainDB}
		for _, cl := range tr.Clips {
			if cl.Kind != ClipVideo || cl.Muted || cl.Freeze || cl.LinkID != "" {
				continue
			}
			item, ok := findMediaItemForClip(doc, cl)
			if !ok || !item.HasAudio || hasExplicitAudio(doc, cl) {
				continue
			}
			cl.Kind = ClipAudio
			mix.Clips = append(mix.Clips, cl)
		}
		if len(mix.Clips) > 0 {
			tracks = append(tracks, mix)
		}
	}
	return tracks
}

// Even muted or detached audio takes precedence over the embedded stream.
func hasExplicitAudio(doc *ProjectDocument, video Clip) bool {
	for _, tr := range doc.Tracks {
		if tr.Kind != TrackAudio {
			continue
		}
		for _, a := range tr.Clips {
			if a.StartMs >= video.StartMs+video.DurationMs || video.StartMs >= a.StartMs+a.DurationMs {
				continue
			}
			if video.MediaID != "" && video.MediaID == a.MediaID ||
				video.AssetID != "" && video.AssetID == a.AssetID ||
				video.MediaPath != "" && video.MediaPath == a.MediaPath {
				return true
			}
		}
	}
	return false
}
