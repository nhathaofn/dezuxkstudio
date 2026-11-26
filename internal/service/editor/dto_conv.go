package editor

import (
	"app/internal/contracts"
	editortools "app/internal/tools/editor"
)

// ToContract converts ProjectSnapshot to its transport DTO.
func (s ProjectSnapshot) ToContract() contracts.EditorProjectSnapshot {
	return contracts.EditorProjectSnapshot{
		Record:    s.Record,
		Document:  s.Document,
		CanUndo:   s.CanUndo,
		CanRedo:   s.CanRedo,
		UndoLabel: s.UndoLabel,
		RedoLabel: s.RedoLabel,
		CacheURLs: CacheURLsMapToContract(s.CacheURLs),
	}
}

// ToContract converts SignedCacheURLs to its transport DTO.
func (u SignedCacheURLs) ToContract() contracts.EditorCacheURLs {
	return contracts.EditorCacheURLs{
		WaveformURL:   u.WaveformURL,
		FilmstripURL:  u.FilmstripURL,
		ProxyURL:      u.ProxyURL,
		BeatsURL:      u.BeatsURL,
		TranscriptURL: u.TranscriptURL,
	}
}

// CacheURLsMapToContract converts media cache URL maps into contract DTO maps.
func CacheURLsMapToContract(src map[string]SignedCacheURLs) map[string]contracts.EditorCacheURLs {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]contracts.EditorCacheURLs, len(src))
	for k, v := range src {
		out[k] = v.ToContract()
	}
	return out
}

// ToContract converts ProjectUpdatedNotice into contracts.EditorProjectUpdatedEvent.
func (n ProjectUpdatedNotice) ToContract() contracts.EditorProjectUpdatedEvent {
	return contracts.EditorProjectUpdatedEvent{
		ProjectID:       n.ProjectID,
		Revision:        n.Revision,
		Origin:          n.Origin,
		Label:           n.Label,
		AffectedClipIDs: n.AffectedClipIDs,
		CanUndo:         n.CanUndo,
		CanRedo:         n.CanRedo,
		UndoLabel:       n.UndoLabel,
		RedoLabel:       n.RedoLabel,
		Document:        n.Document,
		Record:          n.Record,
		CacheURLs:       CacheURLsMapToContract(n.CacheURLs),
	}
}

// ToContract converts MediaCacheReadyNotice into contracts.EditorMediaCacheReadyEvent.
func (n MediaCacheReadyNotice) ToContract() contracts.EditorMediaCacheReadyEvent {
	return contracts.EditorMediaCacheReadyEvent{
		ProjectID: n.ProjectID,
		MediaID:   n.MediaID,
		Revision:  n.Revision,
		Item:      n.Item,
		CacheURLs: n.CacheURLs.ToContract(),
	}
}

// EncodersToContract converts EncoderInfo slices into contract DTO slices.
func EncodersToContract(infos []editortools.EncoderInfo) []contracts.EditorEncoderInfo {
	out := make([]contracts.EditorEncoderInfo, len(infos))
	for i, inf := range infos {
		out[i] = contracts.EditorEncoderInfo{
			ID:        inf.ID,
			Label:     inf.Label,
			Hardware:  inf.Hardware,
			Available: inf.Available,
		}
	}
	return out
}
