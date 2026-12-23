package editor

import (
	"encoding/json"

	"app/internal/config"
	domaineditor "app/internal/domain/editor"
)

// Snapshots share immutable JSON blocks. Splitting at object boundaries limits
// churn when an edit changes the byte length of a clip. Every version can be
// restored independently, even after eviction or a new branch after undo.
const historyBudget = 64 << 20
const blockSize = 8 << 10

type historyBlock struct {
	data string
	refs int
}
type historyVersion []*historyBlock
type undoEntry struct {
	Label         string
	Before, After historyVersion
}
type projectHistory struct {
	Undo, Redo []undoEntry
	blocks     map[string]*historyBlock
	retained   int
}

func (h *projectHistory) capture(data []byte) historyVersion {
	var v historyVersion
	splitBlocks(data, func(_ int, key []byte) {
		block := h.blocks[string(key)]
		if block == nil {
			block = &historyBlock{data: string(key)}
			h.blocks[block.data] = block
			h.retained += len(block.data)
		}
		block.refs++
		v = append(v, block)
	})
	return v
}

func (v historyVersion) decode() (domaineditor.ProjectDocument, error) {
	var doc domaineditor.ProjectDocument
	size := 0
	for _, b := range v {
		size += len(b.data)
	}
	raw := make([]byte, 0, size)
	for _, b := range v {
		raw = append(raw, b.data...)
	}
	err := json.Unmarshal(raw, &doc)
	return doc, err
}

func (h *projectHistory) release(e undoEntry) {
	for _, v := range []historyVersion{e.Before, e.After} {
		for _, b := range v {
			b.refs--
			if b.refs == 0 {
				delete(h.blocks, b.data)
				h.retained -= len(b.data)
			}
		}
	}
}

func (s *Service) pushUndo(projectID, label string, before, after []byte) {
	limit := s.editorCfg.MaxUndoHistory
	if limit <= 0 {
		limit = config.Default(config.ModeDesktop).Editor.MaxUndoHistory
	}
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h := s.history[projectID]
	if h == nil {
		h = &projectHistory{blocks: make(map[string]*historyBlock)}
		s.history[projectID] = h
	}
	for _, e := range h.Redo {
		h.release(e)
	}
	h.Redo = nil
	h.Undo = append(h.Undo, undoEntry{Label: label, Before: h.capture(before), After: h.capture(after)})
	// Always keep the latest operation undoable even for a very large project.
	for len(h.Undo) > 1 && (len(h.Undo) > limit || h.retained > historyBudget) {
		h.release(h.Undo[0])
		h.Undo[0] = undoEntry{}
		h.Undo = h.Undo[1:]
	}
}

func (s *Service) peekHistory(projectID string, redo bool) (undoEntry, bool) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h := s.history[projectID]
	if h == nil {
		return undoEntry{}, false
	}
	if redo {
		if len(h.Redo) == 0 {
			return undoEntry{}, false
		}
		return h.Redo[len(h.Redo)-1], true
	}
	if len(h.Undo) == 0 {
		return undoEntry{}, false
	}
	return h.Undo[len(h.Undo)-1], true
}

func (s *Service) commitHistoryStep(projectID string, redo bool) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h := s.history[projectID]
	if h == nil {
		return
	}
	if redo {
		if len(h.Redo) == 0 {
			return
		}
		last := h.Redo[len(h.Redo)-1]
		h.Redo[len(h.Redo)-1] = undoEntry{}
		h.Redo = h.Redo[:len(h.Redo)-1]
		h.Undo = append(h.Undo, last)
		return
	}
	if len(h.Undo) == 0 {
		return
	}
	last := h.Undo[len(h.Undo)-1]
	h.Undo[len(h.Undo)-1] = undoEntry{}
	h.Undo = h.Undo[:len(h.Undo)-1]
	h.Redo = append(h.Redo, last)
}

func (s *Service) historyFlags(projectID string) (canUndo, canRedo bool, undoLabel, redoLabel string) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h := s.history[projectID]
	if h == nil {
		return false, false, "", ""
	}
	if n := len(h.Undo); n > 0 {
		canUndo = true
		undoLabel = h.Undo[n-1].Label
	}
	if n := len(h.Redo); n > 0 {
		canRedo = true
		redoLabel = h.Redo[n-1].Label
	}
	return canUndo, canRedo, undoLabel, redoLabel
}

func (s *Service) clearHistory(projectID string) {
	s.histMu.Lock()
	delete(s.history, projectID)
	s.histMu.Unlock()
}
