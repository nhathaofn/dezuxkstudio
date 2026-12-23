CREATE INDEX IF NOT EXISTS idx_cost_cover ON studio_cost_ledger(capability, provider_id, estimated_usd, actual_usd);
CREATE INDEX IF NOT EXISTS idx_cost_project_episode ON studio_cost_ledger(project_id, episode_id, created_at DESC, id ASC);
CREATE INDEX IF NOT EXISTS idx_approval_status_time ON agent_approvals(status, created_at, id);
