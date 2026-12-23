package editor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
	"app/internal/fsutil"
)

// One active project, never an unbounded cache of every project opened.
const maxCachedFileBytes = 8 << 20

type documentCache struct {
	mu      sync.Mutex
	root    string
	raw     []byte
	doc     domaineditor.ProjectDocument
	encoded bool
}

func (c *documentCache) lookup(root string, data []byte) (domaineditor.ProjectDocument, bool, bool) {
	c.mu.Lock()
	if root != c.root || !bytes.Equal(data, c.raw) || len(data) == 0 {
		c.mu.Unlock()
		return domaineditor.ProjectDocument{}, false, false
	}
	doc, encoded := c.doc, c.encoded
	c.mu.Unlock()
	return domaineditor.CloneDocument(doc), true, encoded
}

func (c *documentCache) remember(root string, data []byte, doc domaineditor.ProjectDocument, encoded bool) {
	if len(data) > maxCachedFileBytes {
		c.clear("")
		return
	}
	snapshot := domaineditor.CloneDocument(doc)
	c.mu.Lock()
	c.root, c.raw, c.doc, c.encoded = root, data, snapshot, encoded
	c.mu.Unlock()
}

func (c *documentCache) clear(root string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if root == "" || c.root == root {
		c.root = ""
		c.raw = nil
		c.doc = domaineditor.ProjectDocument{}
		c.encoded = false
	}
}

func (s *Service) readProjectJSON(ctx context.Context, projRoot string, rec domaineditor.ProjectRecord) (domaineditor.ProjectDocument, error) {
	return s.loadDocument(ctx, projRoot, rec, nil, nil)
}

// The file remains authoritative, including same-size edits by external tools.
// The cache is consulted only after checking access and reading the current bytes.
func (s *Service) loadDocument(ctx context.Context, projRoot string, rec domaineditor.ProjectRecord, prior *[]byte, repair *domaineditor.ProjectRecord) (domaineditor.ProjectDocument, error) {
	p := filepath.Join(filepath.Clean(projRoot), projectFileName)
	if s.hasFileGuard(ctx) {
		if err := s.checkFile(ctx, p, false); err != nil {
			return domaineditor.ProjectDocument{}, err
		}
	}
	journalPath := filepath.Join(projRoot, journalName)
	if _, statErr := os.Lstat(journalPath); statErr == nil {
		if err := s.checkFile(ctx, journalPath, false); err != nil {
			return domaineditor.ProjectDocument{}, err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return domaineditor.ProjectDocument{}, statErr
	}
	patch, err := readJournal(projRoot)
	if err != nil {
		return domaineditor.ProjectDocument{}, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) && patch == nil {
			doc := domaineditor.NewEmptyDocument(rec.Width, rec.Height, rec.FPS)
			return doc, nil
		}
		return domaineditor.ProjectDocument{}, apperr.Wrap(apperr.CodeInternal, "read project.json", err)
	}
	if patch != nil {
		data, err = replayJournal(data, patch)
		if err != nil {
			return domaineditor.ProjectDocument{}, err
		}
	}
	doc, hit, encoded := s.documents.lookup(projRoot, data)
	if !hit {
		if err := json.Unmarshal(data, &doc); err != nil {
			return domaineditor.ProjectDocument{}, apperr.Wrap(apperr.CodeIntegrity, "corrupt project.json", err)
		}
		if err := domaineditor.ValidateAndNormalize(&doc, s.maxDim()); err != nil {
			return domaineditor.ProjectDocument{}, err
		}
		s.documents.remember(projRoot, data, doc, false)
	}
	if patch != nil && !hit && s.checkFile(ctx, p, true) == nil && s.checkFile(ctx, journalPath, true) == nil {
		s.queueCheckpoint(rec.ID, projRoot)
	}
	if repair != nil {
		// Recover a crash between atomic replacement and the SQLite index update.
		// Never derive persistent metadata from a caller's filtered view.
		duration := domaineditor.TotalDurationMs(doc)
		if rec.Width != doc.Width || rec.Height != doc.Height || rec.FPS != doc.FPS || rec.DurationMs != duration {
			rec.Width, rec.Height, rec.FPS, rec.DurationMs = doc.Width, doc.Height, doc.FPS, duration
			updated, err := s.repo.UpsertProject(ctx, rec)
			if err != nil {
				return domaineditor.ProjectDocument{}, err
			}
			*repair = updated
		}
	}
	filtered := s.hasFileGuard(ctx) && s.sanitizeDocumentPaths(ctx, rec.ID, &doc, "")
	if prior != nil && encoded && !filtered {
		*prior = data
	}
	return doc, nil
}

func rollbackDocument(root string, doc domaineditor.ProjectDocument, cause error) error {
	if err := writeProjectJSON(root, doc); err != nil {
		return apperr.Wrap(apperr.CodeIntegrity, "editor index update and project rollback both failed", errors.Join(cause, err))
	}
	return cause
}

func writeProjectJSON(root string, doc domaineditor.ProjectDocument) error {
	data, err := json.Marshal(doc)
	if err != nil {
		return apperr.Wrap(apperr.CodeInternal, "encode project.json", err)
	}
	return writeCheckpointData(root, data)
}

func writeCheckpointData(root string, data []byte) error {
	// Resolve any pending save before replacing its base. A crash between
	// these writes always leaves a complete, readable version on disk.
	if err := checkpoint(root); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(root, projectFileName), data, 0644); err != nil {
		return apperr.Wrap(apperr.CodeInternal, "write project.json", err)
	}
	return nil
}
