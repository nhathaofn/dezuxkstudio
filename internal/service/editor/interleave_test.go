package editor

import (
	domain "app/internal/domain/editor"
	"context"
	"os"
	"path/filepath"
	"testing"
)

type interleaveRepo struct {
	domain.Repository
	afterRead func()
}

func (r *interleaveRepo) GetProject(ctx context.Context, id string) (domain.ProjectRecord, error) {
	rec, err := r.Repository.GetProject(ctx, id)
	if hook := r.afterRead; hook != nil && err == nil {
		r.afterRead = nil
		hook()
	}
	return rec, err
}

func TestRecordInterleaving(t *testing.T) {
	for _, op := range []string{"apply", "undo", "redo", "import"} {
		for _, change := range []string{"rename-export", "delete"} {
			t.Run(op+"/"+change, func(t *testing.T) {
				tmp := t.TempDir()
				s := newTestEditorService(t, tmp, nil, nil, nil)
				defer s.Close()
				ctx := t.Context()
				repo := &interleaveRepo{Repository: s.repo}
				s.repo = repo
				p, err := s.CreateProject(ctx, CreateProjectParams{Title: "Original"})
				if err != nil {
					t.Fatal(err)
				}
				id := p.Record.ID
				apply := func() error {
					_, err := s.ApplyOperations(ctx, ApplyOpsParams{ProjectID: id, Origin: domain.OriginUser, Ops: []domain.EditOp{{Op: domain.OpAddTrack, TrackKind: domain.TrackVideo}}})
					return err
				}
				if op == "undo" || op == "redo" {
					if err = apply(); err != nil {
						t.Fatal(err)
					}
				}
				if op == "redo" {
					if _, err = s.Undo(ctx, id, domain.OriginUser); err != nil {
						t.Fatal(err)
					}
				}
				var exported string
				repo.afterRead = func() {
					if change == "delete" {
						if err := s.DeleteProject(ctx, id); err != nil {
							t.Fatal(err)
						}
						return
					}
					if _, err := s.RenameProject(ctx, id, "New title"); err != nil {
						t.Fatal(err)
					}
					out, err := s.ExportProject(ctx, ExportProjectParams{ProjectID: id, OutputDir: tmp})
					if err != nil || out.OutputPath == "" {
						t.Fatalf("export: %v", err)
					}
					exported = out.OutputPath
				}
				switch op {
				case "apply":
					err = apply()
				case "undo":
					_, err = s.Undo(ctx, id, domain.OriginUser)
				case "redo":
					_, err = s.Redo(ctx, id, domain.OriginUser)
				case "import":
					path := filepath.Join(tmp, "sample.png")
					if err = os.WriteFile(path, []byte("fixture"), 0600); err != nil {
						t.Fatal(err)
					}
					_, _, err = s.ImportMedia(ctx, ImportMediaParams{ProjectID: id, Paths: []string{path}})
				}
				if change == "delete" {
					if err == nil {
						t.Error("stale operation succeeded")
					}
					if _, e := repo.GetProject(ctx, id); e == nil {
						t.Error("record resurrected")
					}
					if _, e := os.Stat(p.Record.RootDir); !os.IsNotExist(e) {
						t.Error("directory resurrected")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				got, err := s.GetProject(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if got.Record.Title != "New title" || got.Record.LastExportPath != exported || got.Record.RootDir != p.Record.RootDir || got.Document.Revision < 2 {
					t.Fatalf("stale title=%q export=%q rev=%d", got.Record.Title, got.Record.LastExportPath, got.Document.Revision)
				}
			})
		}
	}
}
