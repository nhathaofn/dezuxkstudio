-- 029_studio_director_pipeline.sql
-- Adds Project Config Authority fields, structured asset reference profiles,
-- director notes, speech/narration classification, QC waiver, and episode final export tracking.

ALTER TABLE studio_projects ADD COLUMN script_language TEXT NOT NULL DEFAULT 'vi';
ALTER TABLE studio_projects ADD COLUMN default_image_resolution TEXT NOT NULL DEFAULT '1K';
ALTER TABLE studio_projects ADD COLUMN default_video_resolution TEXT NOT NULL DEFAULT '720p';
ALTER TABLE studio_projects ADD COLUMN default_video_quality TEXT NOT NULL DEFAULT 'std';
ALTER TABLE studio_projects ADD COLUMN default_shot_mode TEXT NOT NULL DEFAULT 'single';
ALTER TABLE studio_projects ADD COLUMN audio_strategy TEXT NOT NULL DEFAULT 'hybrid';
ALTER TABLE studio_projects ADD COLUMN narrator_voice_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_projects ADD COLUMN narrator_voice_id TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_projects ADD COLUMN narrator_voice_style TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_projects ADD COLUMN strict_project_config INTEGER NOT NULL DEFAULT 1;

ALTER TABLE studio_assets ADD COLUMN reference_profile_json TEXT NOT NULL DEFAULT '{}';

ALTER TABLE studio_shots ADD COLUMN director_notes_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE studio_shots ADD COLUMN narration_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_shots ADD COLUMN narration_tone TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_shots ADD COLUMN qc_waived INTEGER NOT NULL DEFAULT 0;

ALTER TABLE studio_episodes ADD COLUMN final_video_path TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_episodes ADD COLUMN final_video_asset_id TEXT NOT NULL DEFAULT '';
ALTER TABLE studio_episodes ADD COLUMN final_video_exported_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE studio_episodes ADD COLUMN final_video_source TEXT NOT NULL DEFAULT '';
