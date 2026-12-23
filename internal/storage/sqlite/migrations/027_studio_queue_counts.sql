-- Count queue states without reading job payloads or sorting a temporary table.
CREATE INDEX IF NOT EXISTS idx_studio_jobs_ep_status_project
    ON studio_jobs(episode_id, status, project_id);

CREATE INDEX IF NOT EXISTS idx_studio_jobs_project_status
    ON studio_jobs(project_id, status);
