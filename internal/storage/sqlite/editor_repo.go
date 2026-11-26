package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"app/internal/apperr"
	"app/internal/domain/editor"
)

// EditorRepository implements editor.Repository on SQLite.
type EditorRepository struct {
	db *DB
}

var _ editor.Repository = (*EditorRepository)(nil)

// NewEditorRepository constructs an EditorRepository.
func NewEditorRepository(db *DB) *EditorRepository {
	return &EditorRepository{db: db}
}

const editorProjectCols = `id, slug, title, root_dir, studio_project_id, studio_episode_id,
	width, height, fps, duration_ms, thumbnail_asset_id, last_export_path, last_export_asset_id,
	created_at, updated_at`

func scanEditorProject(s rowScanner) (editor.ProjectRecord, error) {
	var p editor.ProjectRecord
	if err := s.Scan(
		&p.ID, &p.Slug, &p.Title, &p.RootDir, &p.StudioProjectID, &p.StudioEpisodeID,
		&p.Width, &p.Height, &p.FPS, &p.DurationMs, &p.ThumbnailAssetID, &p.LastExportPath, &p.LastExportAssetID,
		&p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return editor.ProjectRecord{}, err
	}
	return p, nil
}

// ListProjects returns all standalone Video Editor projects ordered by most recently updated.
func (r *EditorRepository) ListProjects(ctx context.Context) ([]editor.ProjectRecord, error) {
	rows, err := r.db.read().QueryContext(ctx,
		`SELECT `+editorProjectCols+` FROM editor_projects ORDER BY updated_at DESC, created_at DESC, id ASC`)
	if err != nil {
		return nil, wrapStudioReadErr(err, "list editor projects")
	}
	defer rows.Close()

	out := []editor.ProjectRecord{}
	for rows.Next() {
		rec, err := scanEditorProject(rows)
		if err != nil {
			return nil, wrapStudioReadErr(err, "scan editor project")
		}
		out = append(out, rec)
	}
	return out, wrapStudioReadErr(rows.Err(), "iterate editor projects")
}

// GetProject retrieves an editor project by ID or slug.
func (r *EditorRepository) GetProject(ctx context.Context, idOrSlug string) (editor.ProjectRecord, error) {
	key := strings.TrimSpace(idOrSlug)
	rec, err := scanEditorProject(r.db.read().QueryRowContext(ctx,
		`SELECT `+editorProjectCols+` FROM editor_projects WHERE id = ? OR slug = ? LIMIT 1`, key, key))
	if errors.Is(err, sql.ErrNoRows) {
		return editor.ProjectRecord{}, editor.ErrProjectNotFound(idOrSlug)
	}
	if err != nil {
		return editor.ProjectRecord{}, wrapStudioReadErr(err, "get editor project")
	}
	return rec, nil
}

// GetProjectBySlug retrieves an editor project strictly by its unique slug.
func (r *EditorRepository) GetProjectBySlug(ctx context.Context, slug string) (editor.ProjectRecord, error) {
	key := strings.TrimSpace(slug)
	rec, err := scanEditorProject(r.db.read().QueryRowContext(ctx,
		`SELECT `+editorProjectCols+` FROM editor_projects WHERE slug = ? LIMIT 1`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return editor.ProjectRecord{}, editor.ErrProjectNotFound(slug)
	}
	if err != nil {
		return editor.ProjectRecord{}, wrapStudioReadErr(err, "get editor project by slug")
	}
	return rec, nil
}

// GetProjectByStudioEpisode returns the linked editor project for studio_episode_id if one exists.
func (r *EditorRepository) GetProjectByStudioEpisode(ctx context.Context, episodeID string) (editor.ProjectRecord, bool, error) {
	key := strings.TrimSpace(episodeID)
	if key == "" {
		return editor.ProjectRecord{}, false, nil
	}
	rec, err := scanEditorProject(r.db.read().QueryRowContext(ctx,
		`SELECT `+editorProjectCols+` FROM editor_projects WHERE studio_episode_id = ? ORDER BY updated_at DESC LIMIT 1`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return editor.ProjectRecord{}, false, nil
	}
	if err != nil {
		return editor.ProjectRecord{}, false, wrapStudioReadErr(err, "get editor project by studio episode")
	}
	return rec, true, nil
}

// UpsertProject validates and inserts or updates an editor project index row.
func (r *EditorRepository) UpsertProject(ctx context.Context, rec editor.ProjectRecord) (editor.ProjectRecord, error) {
	if err := rec.Validate(0); err != nil {
		return editor.ProjectRecord{}, err
	}
	if rec.ID == "" {
		rec.ID = uuid.NewString()
	}
	now := time.Now().UnixMilli()
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now

	_, err := r.db.sql.ExecContext(ctx, `
		INSERT INTO editor_projects (`+editorProjectCols+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			slug = excluded.slug,
			title = excluded.title,
			root_dir = excluded.root_dir,
			studio_project_id = excluded.studio_project_id,
			studio_episode_id = excluded.studio_episode_id,
			width = excluded.width,
			height = excluded.height,
			fps = excluded.fps,
			duration_ms = excluded.duration_ms,
			thumbnail_asset_id = excluded.thumbnail_asset_id,
			last_export_path = excluded.last_export_path,
			last_export_asset_id = excluded.last_export_asset_id,
			updated_at = excluded.updated_at`,
		rec.ID, rec.Slug, rec.Title, rec.RootDir, rec.StudioProjectID, rec.StudioEpisodeID,
		rec.Width, rec.Height, rec.FPS, rec.DurationMs, rec.ThumbnailAssetID, rec.LastExportPath, rec.LastExportAssetID,
		rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		return editor.ProjectRecord{}, wrapStudioWriteErr(err, "upsert editor project", func() error {
			return apperr.New(apperr.CodeConflict, "an editor project with that slug already exists").
				WithMsg("errors.editor.slug_conflict", nil)
		}, nil)
	}
	return r.GetProject(ctx, rec.ID)
}

// DeleteProject deletes an editor project index record by ID.
func (r *EditorRepository) DeleteProject(ctx context.Context, id string) error {
	res, err := r.db.sql.ExecContext(ctx, `DELETE FROM editor_projects WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return wrapStudioWriteErr(err, "delete editor project", nil, nil)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return editor.ErrProjectNotFound(id)
	}
	return nil
}
