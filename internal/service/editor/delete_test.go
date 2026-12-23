package editor

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeleteRollback(t *testing.T) {
	tmp := t.TempDir()
	s := newTestEditorService(t, tmp, nil, nil, nil)
	defer s.Close()
	ctx := t.Context()
	p, err := s.CreateProject(ctx, CreateProjectParams{Title: "Rollback"})
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(p.Record.RootDir, projectFileName)
	before, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TRIGGER fail_delete BEFORE DELETE ON editor_projects BEGIN SELECT RAISE(ABORT,'forced'); END"); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteProject(ctx, p.Record.ID); err == nil {
		t.Fatal("expected delete failure")
	}
	after, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("project lost after failed delete: %v", err)
	}
	if _, err = db.Exec("DROP TRIGGER fail_delete"); err != nil {
		t.Fatal(err)
	}
	s.queueCheckpoint(p.Record.ID, p.Record.RootDir)
	if err = s.DeleteProject(ctx, p.Record.ID); err != nil {
		t.Fatal(err)
	}
	s.checkpoints.mu.Lock()
	pending := s.checkpoints.pending[p.Record.ID]
	s.checkpoints.mu.Unlock()
	if pending != nil {
		t.Fatal("stale checkpoint")
	}
	next, err := s.CreateProject(ctx, CreateProjectParams{Title: p.Record.Title})
	if err != nil || next.Record.ID == p.Record.ID || next.Record.RootDir != p.Record.RootDir {
		t.Fatalf("reuse: %v %+v", err, next.Record)
	}
}

func TestDeleteInterrupted(t *testing.T) {
	tmp := t.TempDir()
	s := newTestEditorService(t, tmp, nil, nil, nil)
	ctx := t.Context()
	p, err := s.CreateProject(ctx, CreateProjectParams{Title: "Interrupted"})
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(p.Record.RootDir, p.Record.RootDir+".deleting-"+p.Record.ID); err != nil {
		t.Fatal(err)
	}
	reopened := newTestEditorService(t, tmp, nil, nil, nil)
	defer reopened.Close()
	if _, err = reopened.GetProject(ctx, p.Record.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(p.Record.RootDir, projectFileName)); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteWorkerAndOpenFile(t *testing.T) {
	s := newTestEditorService(t, t.TempDir(), nil, nil, nil)
	defer s.Close()
	ctx := t.Context()
	p, err := s.CreateProject(ctx, CreateProjectParams{Title: "Busy"})
	if err != nil {
		t.Fatal(err)
	}
	id := p.Record.ID
	f, err := os.Open(filepath.Join(p.Record.RootDir, projectFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	worker, finish := s.cachePool.register(ctx, id)
	result := make(chan error, 1)
	go func() { result <- s.DeleteProject(ctx, id) }()
	select {
	case <-worker.Done():
	case <-time.After(3 * time.Second):
		finish()
		t.Fatal("worker not canceled")
	}
	if _, newJob := s.cachePool.register(ctx, id); newJob != nil {
		newJob()
		finish()
		t.Fatal("accepted new work")
	}
	finish()
	err = <-result
	t.Logf("open handle: %v", err)
	if err != nil {
		if _, err = s.GetProject(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		if err = s.DeleteProject(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(p.Record.RootDir); !os.IsNotExist(err) {
		t.Fatal("directory remains")
	}
}
