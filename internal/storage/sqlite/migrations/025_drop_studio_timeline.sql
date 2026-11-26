-- 025_drop_studio_timeline.sql
-- Drop legacy multi-track timeline persistence and revision history tables.

DROP INDEX IF EXISTS idx_studio_timeline_revisions_ep_rev;
DROP TABLE IF EXISTS studio_timeline_revisions;
DROP TABLE IF EXISTS studio_timelines;
ALTER TABLE studio_episodes DROP COLUMN timeline_json_path;
