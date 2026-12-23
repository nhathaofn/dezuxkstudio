CREATE TABLE IF NOT EXISTS editor_projects (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    root_dir TEXT NOT NULL,
    studio_project_id TEXT NOT NULL DEFAULT '',
    studio_episode_id TEXT NOT NULL DEFAULT '',
    width INTEGER NOT NULL DEFAULT 1920,
    height INTEGER NOT NULL DEFAULT 1080,
    fps REAL NOT NULL DEFAULT 30,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    thumbnail_asset_id TEXT NOT NULL DEFAULT '',
    last_export_path TEXT NOT NULL DEFAULT '',
    last_export_asset_id TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_editor_projects_updated_at
    ON editor_projects(updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_editor_projects_studio_episode
    ON editor_projects(studio_episode_id)
    WHERE studio_episode_id != '';
