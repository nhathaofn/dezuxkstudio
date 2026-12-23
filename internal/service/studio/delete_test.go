package studio

import (
	"app/internal/contracts"
	domain "app/internal/domain/studio"
	"app/internal/storage/sqlite"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProjectDeleteConsistency(t *testing.T) {
	for _, mode := range []string{"sqlite", "worker", "locked", "restart"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			tmp := t.TempDir()
			path := filepath.Join(tmp, "db.sqlite")
			db, err := sqlite.Open(ctx, sqlite.Options{Path: path, BackupDir: filepath.Join(tmp, "backups"), BusyTimeout: time.Second, BackupsToKeep: 1, Logger: slog.New(slog.DiscardHandler)})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			opts := Options{ProjectsDir: filepath.Join(tmp, "projects"), Repo: sqlite.NewStudioRepository(db)}
			s := New(opts)
			p, err := s.CreateProject(ctx, contracts.StudioProjectCreatePayload{Title: "Temp"})
			if err != nil {
				t.Fatal(err)
			}
			id := p.Project.ID
			name := filepath.Join(p.Project.RootDir, "project.json")
			switch mode {
			case "sqlite":
				raw, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer raw.Close()
				if _, err = raw.Exec("CREATE TRIGGER fail BEFORE DELETE ON studio_projects BEGIN SELECT RAISE(ABORT,'forced'); END"); err != nil {
					t.Fatal(err)
				}
			case "worker":
				worker, finish := s.trackActiveJob(ctx, domain.Job{ID: "worker", ProjectID: id})
				defer finish()
				defer func() {
					if worker.Err() == nil {
						t.Error("job not canceled")
					}
				}()
			case "locked":
				f, err := os.Open(name)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
			case "restart":
				if err = os.Rename(p.Project.RootDir, filepath.Join(opts.ProjectsDir, ".deleting-"+id)); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "restart" {
				if err = s.DeleteProject(ctx, contracts.StudioProjectDeletePayload{ID: id, DeleteFiles: true}); err == nil {
					t.Error("expected failure")
				}
			}
			reopened := New(opts)
			if _, err = reopened.GetProject(ctx, id); err != nil {
				t.Error(err)
			}
			if _, err = os.Stat(name); err != nil {
				t.Error(err)
			}
		})
	}
}
