package sqlite

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/domain/editor"
)

func TestEditorRepository_CRUDAndEpisodeLookup(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(context.Background(), Options{
		Path:          filepath.Join(dir, "editor.db"),
		BackupDir:     filepath.Join(dir, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	repo := NewEditorRepository(db)
	ctx := context.Background()

	rec, err := repo.UpsertProject(ctx, editor.ProjectRecord{
		Slug:            "neon-cut",
		Title:           "Neon Cut",
		RootDir:         filepath.Join(dir, "workspace", "editor", "neon-cut"),
		StudioProjectID: "proj-1",
		StudioEpisodeID: "ep-1",
		Width:           1920,
		Height:          1080,
		FPS:             29.97,
		DurationMs:      12500,
	})
	if err != nil {
		t.Fatalf("UpsertProject(create): %v", err)
	}
	if rec.ID == "" || rec.Slug != "neon-cut" || rec.FPS != 29.97 {
		t.Fatalf("unexpected inserted record: %+v", rec)
	}

	gotBySlug, err := repo.GetProjectBySlug(ctx, "neon-cut")
	if err != nil || gotBySlug.ID != rec.ID {
		t.Fatalf("GetProjectBySlug failed: %+v err=%v", gotBySlug, err)
	}

	gotByEp, ok, err := repo.GetProjectByStudioEpisode(ctx, "ep-1")
	if err != nil || !ok || gotByEp.ID != rec.ID {
		t.Fatalf("GetProjectByStudioEpisode failed: ok=%v rec=%+v err=%v", ok, gotByEp, err)
	}

	if _, okMissing, err := repo.GetProjectByStudioEpisode(ctx, "ep-missing"); err != nil || okMissing {
		t.Fatalf("expected missing episode lookup to return ok=false, got ok=%v err=%v", okMissing, err)
	}

	// Duplicate slug with a different ID returns ERR_CONFLICT.
	if _, err := repo.UpsertProject(ctx, editor.ProjectRecord{
		Slug:    "neon-cut",
		Title:   "Duplicate",
		RootDir: filepath.Join(dir, "workspace", "editor", "dup"),
		Width:   1280,
		Height:  720,
		FPS:     30,
	}); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected ERR_CONFLICT on duplicate slug, got %v", err)
	}

	rec.Title = "Neon Cut v2"
	rec.LastExportPath = filepath.Join(rec.RootDir, "exports", "out.mp4")
	updated, err := repo.UpsertProject(ctx, rec)
	if err != nil || updated.Title != "Neon Cut v2" || updated.LastExportPath != rec.LastExportPath {
		t.Fatalf("UpsertProject(update) failed: %+v err=%v", updated, err)
	}

	list, err := repo.ListProjects(ctx)
	if err != nil || len(list) != 1 || list[0].ID != rec.ID {
		t.Fatalf("ListProjects failed: %+v err=%v", list, err)
	}

	if err := repo.DeleteProject(ctx, rec.ID); err != nil {
		t.Fatalf("DeleteProject failed: %v", err)
	}
	if _, err := repo.GetProject(ctx, rec.ID); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected ERR_NOT_FOUND after delete, got %v", err)
	}
}
