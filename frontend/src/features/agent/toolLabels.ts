import type { MessageKey, Translate } from "../../lib/i18n";

/**
 * Human-readable names for DezuxkStudio's MCP tools. Unknown tools (new backend tools, provider
 * built-ins) fall back to a prettified version of their raw name, so nothing breaks when tools are added.
 */
export const toolKeys: Record<string, MessageKey> = {
  studio_list_capabilities: "agent.tool.studio_list_capabilities",
  studio_project_list: "agent.tool.studio_project_list",
  studio_project_get: "agent.tool.studio_project_get",
  studio_project_create: "agent.tool.studio_project_create",
  studio_project_update: "agent.tool.studio_project_update",
  studio_project_delete: "agent.tool.studio_project_delete",
  studio_episode_get: "agent.tool.studio_episode_get",
  studio_episode_create: "agent.tool.studio_episode_create",
  studio_save_script: "agent.tool.studio_save_script",
  studio_import_script_file: "agent.tool.studio_import_script_file",
  studio_asset_upsert: "agent.tool.studio_asset_upsert",
  studio_shot_upsert: "agent.tool.studio_shot_upsert",
  studio_shot_reorder: "agent.tool.studio_shot_reorder",
  studio_sync_workspace: "agent.tool.studio_sync_workspace",
  studio_episode_run_stage: "agent.tool.studio_episode_run_stage",
  studio_batch_preflight: "agent.tool.studio_batch_preflight",
  studio_queue_enqueue: "agent.tool.studio_queue_enqueue",
  studio_queue_list: "agent.tool.studio_queue_list",
  studio_queue_control: "agent.tool.studio_queue_control",
  studio_cost_summary: "agent.tool.studio_cost_summary",
  studio_pricing_upsert: "agent.tool.studio_pricing_upsert",
  studio_versions_list: "agent.tool.studio_versions_list",
  studio_version_select: "agent.tool.studio_version_select",
  studio_qc_review: "agent.tool.studio_qc_review",
  studio_grid_split: "agent.tool.studio_grid_split",
  studio_mask_edit: "agent.tool.studio_mask_edit",
  studio_extract_last_frame: "agent.tool.studio_extract_last_frame",
  editor_project_list: "agent.tool.editor_project_list",
  editor_project_create: "agent.tool.editor_project_create",
  editor_open_from_studio: "agent.tool.editor_open_from_studio",
  editor_get_project: "agent.tool.editor_get_project",
  editor_import_media: "agent.tool.editor_import_media",
  editor_get_frame: "agent.tool.editor_get_frame",
  editor_add_clip: "agent.tool.editor_add_clip",
  editor_edit_clip: "agent.tool.editor_edit_clip",
  editor_split_clip: "agent.tool.editor_split_clip",
  editor_delete_clips: "agent.tool.editor_delete_clips",
  editor_manage_track: "agent.tool.editor_manage_track",
  editor_set_markers_range: "agent.tool.editor_set_markers_range",
  editor_history: "agent.tool.editor_history",
  editor_export: "agent.tool.editor_export",
  editor_set_grade: "agent.tool.editor_set_grade",
  editor_set_transform: "agent.tool.editor_set_transform",
  editor_set_transition_fade: "agent.tool.editor_set_transition_fade",
  editor_set_speed: "agent.tool.editor_set_speed",
  editor_analyze_media: "agent.tool.editor_analyze_media",
  editor_manage_captions: "agent.tool.editor_manage_captions",
  editor_search_and_note_media: "agent.tool.editor_search_and_note_media",
  editor_manage_folders: "agent.tool.editor_manage_folders",
  studio_workflow_plan: "agent.tool.studio_workflow_plan",
  studio_shots_batch_upsert: "agent.tool.studio_shots_batch_upsert",
  studio_asset_rename: "agent.tool.studio_asset_rename",
  studio_asset_merge: "agent.tool.studio_asset_merge",
  studio_inspect_shots: "agent.tool.studio_inspect_shots",
  studio_queue_wait: "agent.tool.studio_queue_wait",
  studio_focus_view: "agent.tool.studio_focus_view",
  editor_focus_view: "agent.tool.editor_focus_view",
  ui_navigate: "agent.tool.ui_navigate",
  ui_set_fields: "agent.tool.ui_set_fields",
  ui_trigger_run: "agent.tool.ui_trigger_run",
  media_inspect_asset: "agent.tool.media_inspect_asset",
  media_list: "agent.tool.media_list",
  media_delete: "agent.tool.media_delete",
  media_register_input: "agent.tool.media_register_input",
  workflow_list_specs: "agent.tool.workflow_list_specs",
  workflow_list_templates: "agent.tool.workflow_list_templates",
  workflow_run_node: "agent.tool.workflow_run_node",
  workflow_run_graph: "agent.tool.workflow_run_graph",
  binaries_list: "agent.tool.binaries_list",
  binaries_probe: "agent.tool.binaries_probe",
  binaries_download: "agent.tool.binaries_download",
  preferences_get: "agent.tool.preferences_get",
  preferences_update: "agent.tool.preferences_update",
  system_info: "agent.tool.system_info",
  system_check_update: "agent.tool.system_check_update",
  diagnostics_export: "agent.tool.diagnostics_export",
  workspace_list_files: "agent.tool.workspace_list_files",
  workspace_read_file: "agent.tool.workspace_read_file",
  workspace_read_document: "agent.tool.workspace_read_document",
  workspace_search_text: "agent.tool.workspace_search_text",
  workspace_write_file: "agent.tool.workspace_write_file",
  workspace_edit_file: "agent.tool.workspace_edit_file",
  workspace_move_file: "agent.tool.workspace_move_file",
  workspace_delete_file: "agent.tool.workspace_delete_file",
  skill_read: "agent.tool.skill_read",
  subagent_run: "agent.tool.subagent_run",
};

/** Strips provider prefixes such as "mcp__dezuxk__" or "dezuxk/". */
export function bareToolName(name: string): string {
  return name.replace(/^mcp__[a-z0-9]+__/i, "").replace(/^[a-z0-9]+[/.:]/i, "");
}

export function toolLabel(t: Translate, name: string): string {
  const bare = bareToolName(name);
  const key = toolKeys[bare];
  if (key) return t(key);
  const pretty = bare.replace(/[_-]+/g, " ").trim();
  return pretty ? pretty.charAt(0).toUpperCase() + pretty.slice(1) : name;
}
