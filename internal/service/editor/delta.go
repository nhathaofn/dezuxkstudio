package editor

import (
	"app/internal/contracts"
	domain "app/internal/domain/editor"
	"reflect"
)

// Send a splice only if everything outside the clip lists is unchanged.
func (n ProjectUpdatedNotice) Delta() (contracts.EditorDeltaEvent, bool) {
	var d contracts.EditorDeltaEvent
	if n.Previous == nil || n.Previous.Revision+1 != n.Revision {
		return d, false
	}
	a, b := *n.Previous, n.Document
	at, bt := a.Tracks, b.Tracks
	a.Tracks = nil
	b.Tracks = nil
	a.Revision = b.Revision
	a.UpdatedAt = b.UpdatedAt
	if len(at) != len(bt) || !reflect.DeepEqual(a, b) {
		return d, false
	}
	for i, t := range at {
		u := bt[i]
		x, y := t.Clips, u.Clips
		t.Clips = nil
		u.Clips = nil
		if !reflect.DeepEqual(t, u) {
			return d, false
		}
		l := 0
		for l < len(x) && l < len(y) && reflect.DeepEqual(x[l], y[l]) {
			l++
		}
		if l == len(x) && l == len(y) {
			continue
		}

		r := 0
		for r < len(x)-l && r < len(y)-l && reflect.DeepEqual(x[len(x)-1-r], y[len(y)-1-r]) {
			r++
		}
		if d.TrackID != "" {
			d.Additional = append(d.Additional, contracts.EditorClipSplice{TrackID: t.ID, Start: l, Remove: len(x) - l - r, Clips: append([]domain.Clip{}, y[l:len(y)-r]...)})
			continue
		}
		d.TrackID = t.ID
		d.Start = l
		d.Remove = len(x) - l - r
		d.Clips = append([]domain.Clip{}, y[l:len(y)-r]...)
	}
	if d.TrackID == "" {
		return d, false
	}
	d.BaseRevision = n.Previous.Revision
	d.UpdatedAt = b.UpdatedAt
	d.Revision = n.Revision
	d.Record = n.Record
	d.ProjectID = n.ProjectID
	d.Origin = n.Origin
	d.Label = n.Label
	d.AffectedClipIDs = n.AffectedClipIDs
	d.CanUndo = n.CanUndo
	d.CanRedo = n.CanRedo
	d.UndoLabel = n.UndoLabel
	d.RedoLabel = n.RedoLabel
	d.CacheURLs = CacheURLsMapToContract(n.CacheURLs)
	return d, true
}
