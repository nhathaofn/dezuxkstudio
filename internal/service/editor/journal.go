package editor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"app/internal/apperr"
	domain "app/internal/domain/editor"
	"app/internal/fsutil"
)

// Each atomic journal describes the latest document relative to project.json.
// Never depend on a chain of previous journals, including after a crash.
const journalName = "project.json.delta"
const checkpointDelay = 3 * time.Second
const minJournalBytes = 64 << 10

type journalPart struct {
	Offset int    `json:"at,omitempty"`
	Size   int    `json:"size,omitempty"`
	Insert []byte `json:"insert,omitempty"`
}
type editJournal struct {
	Version      int
	Base, Target [32]byte
	Parts        []journalPart
}

func splitBlocks(data []byte, visit func(int, []byte)) {
	for offset := 0; offset < len(data); {
		tail := data[offset:]
		n := min(len(tail), blockSize)
		if i := bytes.Index(tail[n:min(len(tail), 2*blockSize)], []byte(`{"id":`)); i >= 0 {
			n += i
		}
		visit(offset, tail[:n])
		offset += n
	}
}

func makeJournal(base, next []byte) ([]byte, error) {
	index := make(map[string]int)
	splitBlocks(base, func(off int, b []byte) { index[string(b)] = off })
	j := editJournal{Version: 1, Base: sha256.Sum256(base), Target: sha256.Sum256(next)}
	splitBlocks(next, func(_ int, b []byte) {
		if at, ok := index[string(b)]; ok {
			if n := len(j.Parts); n > 0 {
				last := &j.Parts[n-1]
				if last.Size > 0 && last.Offset+last.Size == at {
					last.Size += len(b)
					return
				}
			}
			j.Parts = append(j.Parts, journalPart{Offset: at, Size: len(b)})
		} else {
			j.Parts = append(j.Parts, journalPart{Insert: b})
		}
	})
	return json.Marshal(j)
}

func replayJournal(base, raw []byte) ([]byte, error) {
	var j editJournal
	if err := json.Unmarshal(raw, &j); err != nil || j.Version != 1 {
		return nil, apperr.Integrity("invalid editor recovery journal")
	}
	digest := sha256.Sum256(base)
	if digest == j.Target {
		return base, nil
	} // crash after checkpoint rename, before cleanup
	if digest != j.Base {
		return nil, apperr.New(apperr.CodeConflict, "project.json changed outside the editor while edits were pending")
	}
	data := make([]byte, 0, min(len(base), maxCachedFileBytes))
	for _, part := range j.Parts {
		src := part.Insert
		if part.Size != 0 {
			if part.Size < 0 || part.Offset < 0 || part.Offset > len(base)-part.Size || len(src) != 0 {
				return nil, apperr.Integrity("invalid recovery block")
			}
			src = base[part.Offset : part.Offset+part.Size]
		}
		if len(src) > maxCachedFileBytes-len(data) {
			return nil, apperr.Integrity("recovery document exceeds size limit")
		}
		data = append(data, src...)
	}
	if sha256.Sum256(data) != j.Target || !json.Valid(data) {
		return nil, apperr.Integrity("editor recovery checksum mismatch")
	}
	return data, nil
}

func readJournal(root string) ([]byte, error) {
	path := filepath.Join(root, journalName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxCachedFileBytes || info.Size() == 0 {
		return nil, apperr.Integrity("invalid editor journal file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCachedFileBytes+1))
	if err == nil && (len(data) == 0 || len(data) > maxCachedFileBytes) {
		return nil, apperr.Integrity("invalid editor journal length")
	}
	return data, err
}

func checkpoint(root string) error {
	raw, err := readJournal(root)
	if err != nil || raw == nil {
		return err
	}
	path := filepath.Join(root, projectFileName)
	base, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	next, err := replayJournal(base, raw)
	if err != nil {
		return err
	}
	if !bytes.Equal(next, base) {
		if err := fsutil.WriteFileAtomic(path, next, 0644); err != nil {
			return err
		}
	}
	return os.Remove(filepath.Join(root, journalName))
}

type pendingCheckpoint struct {
	root  string
	timer *time.Timer
}
type checkpointQueue struct {
	mu      sync.Mutex
	pending map[string]*pendingCheckpoint
	closed  bool
	wg      sync.WaitGroup
}

func (s *Service) queueCheckpoint(id, root string) {
	q := &s.checkpoints
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || id == "" {
		return
	}
	if q.pending == nil {
		q.pending = make(map[string]*pendingCheckpoint)
	}
	if old := q.pending[id]; old != nil && old.timer.Stop() {
		q.wg.Done()
	}
	job := &pendingCheckpoint{root: root}
	q.pending[id] = job
	q.wg.Add(1)
	job.timer = time.AfterFunc(checkpointDelay, func() {
		defer q.wg.Done()
		s.flushCheckpoint(id, job)
	})
}

func (s *Service) flushCheckpoint(id string, job *pendingCheckpoint) {
	unlock, err := s.lockProject(context.Background(), id)
	if err != nil {
		return
	}
	defer unlock()
	q := &s.checkpoints
	q.mu.Lock()
	if q.pending[id] != job {
		q.mu.Unlock()
		return
	}
	delete(q.pending, id)
	q.mu.Unlock()
	for _, name := range []string{projectFileName, journalName} {
		if err = s.checkFile(context.Background(), filepath.Join(job.root, name), true); err != nil {
			break
		}
	}
	if err == nil {
		err = checkpoint(job.root)
	}
	if err != nil && s.log != nil {
		s.log.Warn("editor checkpoint deferred; journal retained", "project", id, "error", err)
	}
}

func (s *Service) drainCheckpoints() {
	q := &s.checkpoints
	q.mu.Lock()
	q.closed = true
	stopped := make(map[string]*pendingCheckpoint)
	for id, job := range q.pending {
		if job.timer.Stop() {
			stopped[id] = job
			q.wg.Done()
		}
	}
	q.mu.Unlock()
	for id, job := range stopped {
		s.flushCheckpoint(id, job)
	}
	q.wg.Wait()
}

func (s *Service) saveEdit(ctx context.Context, rec domain.ProjectRecord, doc domain.ProjectDocument) ([]byte, error) {
	root := rec.RootDir
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeInternal, "encode project edit", err)
	}
	path := filepath.Join(root, projectFileName)
	if err = s.checkFile(ctx, path, true); err != nil {
		return nil, err
	}
	if len(data) >= minJournalBytes && len(data) <= maxCachedFileBytes {
		jpath := filepath.Join(root, journalName)
		if err = s.checkFile(ctx, jpath, true); err != nil {
			return nil, err
		}
		base, e := os.ReadFile(path)
		if errors.Is(e, os.ErrNotExist) {
			if err = writeCheckpointData(root, data); err != nil {
				return nil, err
			}
			s.documents.remember(root, data, doc, true)
			return data, nil
		}
		if e != nil {
			return nil, fmt.Errorf("read editor checkpoint: %w", e)
		}
		patch, e := makeJournal(base, data)
		if e != nil {
			return nil, e
		}
		if len(patch) < len(data)/2 {
			if e = fsutil.WriteFileAtomic(jpath, patch, 0600); e != nil {
				return nil, apperr.Wrap(apperr.CodeInternal, "commit edit journal", e)
			}
			s.documents.remember(root, data, doc, true)
			s.queueCheckpoint(rec.ID, root)
			return data, nil
		}
	}
	if err = writeCheckpointData(root, data); err != nil {
		return nil, err
	}
	s.documents.remember(root, data, doc, true)
	return data, nil
}
