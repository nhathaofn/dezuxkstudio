package editor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
)

func historyFixture(n int) domaineditor.ProjectDocument {
	d := domaineditor.NewEmptyDocument(1920, 1080, 30)
	for i := 0; i < n; i++ {
		d.Tracks[0].Clips = append(d.Tracks[0].Clips, domaineditor.Clip{ID: fmt.Sprintf("c%d", i), TrackID: "v1", Kind: domaineditor.ClipSolid, StartMs: int64(i) * 1000, DurationMs: 1000, SolidColor: "#112233"})
	}
	return d
}

func TestBlockHistoryBranchAndEviction(t *testing.T) {
	s := &Service{history: map[string]*projectHistory{}}
	s.editorCfg.MaxUndoHistory = 3
	doc := historyFixture(5000)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for revision := 2; revision <= 6; revision++ {
		doc.Revision = revision
		doc.Tracks[0].Clips[2000].Name = fmt.Sprintf("version %d", revision)
		next, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		s.pushUndo("p", "rename", raw, next)
		raw = next
	}
	h := s.history["p"]
	if len(h.Undo) != 3 || h.retained >= 2*len(raw) {
		t.Fatalf("history %d entries, %d bytes vs %d", len(h.Undo), h.retained, len(raw))
	}
	for rev := 6; rev >= 4; rev-- {
		entry, ok := s.peekHistory("p", false)
		if !ok {
			t.Fatal("missing undo")
		}
		prev, err := entry.Before.decode()
		if err != nil || prev.Revision != rev-1 || prev.Tracks[0].Clips[2000].Name != fmt.Sprintf("version %d", rev-1) {
			t.Fatalf("revision %d: %v", prev.Revision, err)
		}
		s.commitHistoryStep("p", false)
	}
	s.commitHistoryStep("p", true)
	s.pushUndo("p", "branch", raw, raw)
	if len(h.Redo) != 0 || len(h.Undo) != 2 {
		t.Fatal("incorrect history after branch")
	}
	for _, entry := range h.Undo {
		h.release(entry)
	}
	if h.retained != 0 || len(h.blocks) != 0 {
		t.Fatalf("unreleased blocks: %d", h.retained)
	}
}

func TestDocumentCacheExternalEditAndIndexRecovery(t *testing.T) {
	ctx := context.Background()
	s := newTestEditorService(t, t.TempDir(), nil, nil, nil)
	defer s.Close()
	created, err := s.CreateProject(ctx, CreateProjectParams{Title: "Recovery", Width: 1920, Height: 1080, FPS: 30})
	if err != nil {
		t.Fatal(err)
	}
	root := created.Record.RootDir
	original := created.Document
	raw, err := s.saveEdit(ctx, created.Record, original)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := s.GetProject(ctx, created.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	loaded.Document.Tracks[0].Name = "caller mutation"
	reloaded, err := s.GetProject(ctx, created.Record.ID)
	if err != nil || reloaded.Document.Tracks[0].Name == "caller mutation" {
		t.Fatal("cache is shared with caller")
	}
	path := filepath.Join(root, projectFileName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate atomic file replacement followed by a crash before SQLite update.
	original.Width = 1280
	replacement, err := json.Marshal(original)
	if err != nil || len(replacement) != len(raw) {
		t.Fatal("fixture must have equal sizes")
	}
	if err := writeProjectJSON(root, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.GetProject(ctx, created.Record.ID)
	if err != nil || recovered.Document.Width != 1280 || recovered.Record.Width != 1280 {
		t.Fatalf("recovery failed: %v", err)
	}
	rec, err := s.repo.GetProject(ctx, created.Record.ID)
	if err != nil || rec.Width != 1280 {
		t.Fatal("index not repaired")
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetProject(ctx, rec.ID); !apperr.IsCode(err, apperr.CodeIntegrity) {
		t.Fatalf("cache masked corrupt file: %v", err)
	}
}

func BenchmarkHistoryBlocks(b *testing.B) {
	doc := historyFixture(5000)
	versions := make([][]byte, 101)
	for i := range versions {
		doc.Revision = i + 1
		doc.Tracks[0].Clips[2000].Name = fmt.Sprintf("version %03d", i)
		var err error
		versions[i], err = json.Marshal(doc)
		if err != nil {
			b.Fatal(err)
		}
	}
	var retained int
	for b.Loop() {
		s := &Service{history: map[string]*projectHistory{}}
		s.editorCfg.MaxUndoHistory = 100
		for i := 1; i < len(versions); i++ {
			s.pushUndo("p", "change", versions[i-1], versions[i])
		}
		retained = s.history["p"].retained
	}
	b.ReportMetric(float64(retained), "unique-bytes/100-edits")
	b.ReportMetric(float64(len(versions[0])*200), "unshared-bytes/100-edits")
}

func BenchmarkEditorDocumentRead(b *testing.B) {
	dir := b.TempDir()
	doc := historyFixture(5000)
	if err := writeProjectJSON(dir, doc); err != nil {
		b.Fatal(err)
	}
	for _, cached := range []bool{false, true} {
		b.Run(fmt.Sprintf("cached=%t", cached), func(b *testing.B) {
			s := &Service{}
			ctx := context.Background()
			b.ReportAllocs()
			for b.Loop() {
				if !cached {
					s.documents.clear("")
				}
				if _, err := s.readProjectJSON(ctx, dir, domaineditor.ProjectRecord{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
