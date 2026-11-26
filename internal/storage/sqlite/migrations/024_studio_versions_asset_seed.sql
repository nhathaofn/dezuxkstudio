-- Phase 3.2: Persist linked media_asset_id on versions and deterministic generation seed on shots.
ALTER TABLE studio_media_versions ADD COLUMN media_asset_id TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_shots ADD COLUMN seed INTEGER;
