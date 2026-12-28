---
name: film-director
description: End-to-end AI film production orchestrator for /studio: readiness control plane, attachment intake, phase routing, 2-checkpoint approvals, on-screen review, and 4-Gate DoD.
user-invocable: true
enabled: true
---

# Film Director (`/studio`)

Orchestrate AI film production using `studio_*` and `editor_*` MCP tools. **Never** call standalone `workflow_run_node` for Studio tasks.

## 1. Project Config Authority & Readiness
- Always call `studio_workflow_plan` first (and `studio_project_list` / `studio_project_get` if `episode_id` is missing).
- Inspect `effective_config` (authoritative settings, `video_provider_id`, `video_reference_mode`, `video_allowed_durations`), `readiness`, `pipeline_steps`, `blocking_issues`, `export_status`, and `next_action`.
- **Hard Lock (`strict_project_config`)**: NEVER pass a `model` or `resolution` override differing from Project Config; call `studio_project_update` first if changes are requested.
- If `readiness` shows missing providers or FFmpeg/FFprobe, stop early and direct the user to `/settings`. Ask missing creative preferences in **at most 1 consolidated turn**.

## 2. Chat Attachment Intake (`.txt`, `.md`, `.srt`, `.docx`, `.pdf`, `.rtf`)
- **Empty active episode** (`raw_script_chars == 0`, no shots): call `studio_import_script_file(episode_id, file_path)` immediately, then start analysis with the locked Project Config.
- **Episode already has content**: ask whether to overwrite or call `studio_episode_create`.
- **No project open**: inspect attachment preview (or `studio_import_script_file` without `episode_id`), propose full Project Config (title, genre, aspect ratio, production mode, models, resolutions, video quality `std`/`pro`, script language, audio strategy `hybrid`/`tts_dub`/`native_audio`), and confirm in **1 turn** before creating the project.

## 3. Phase Routing (Load Only the Skill Needed)
- **Long episodes** (`raw_script_chars >= long_script_chunk_chars`): load `skill_read(name="film-director", resource="references/long-episode-playbook.md")` and delegate chunked execution to `script-analyst`.
- **Script normalization & Content Contract**: follow `screenplay-normalize` (and `skill_read(name="shared", resource="studio-content-contract.md")`).
- **Asset Bible & shot prompt authoring**: follow `prompt-authoring` (and `skill_read(name="shared", resource="studio-visual-contract.md")`).
- **Visual/technical QC & targeted repair**: follow `visual-qc` (and delegate windowed batches to `visual-reviewer`).
- **Post-production mastering**: call `editor_open_from_studio(episode_id)` and follow `edit-video` (or `concat_video` for 1-click assembly).

## 4. Two-Checkpoint Execution & On-Screen Review
Always surface results inside `/studio` instead of pasting long tables/scripts into chat:
- After `studio_save_script` → `studio_focus_view(..., stage="script", force_reload=true)`.
- After `studio_asset_upsert` → `studio_focus_view(..., stage="assets", target_kind="asset", target_ids=[...], force_reload=true)`.
- After `studio_shots_batch_upsert` / `studio_shot_upsert` → `studio_focus_view(..., stage="storyboard", target_kind="shot", target_ids=[...], force_reload=true)`.

When `auto_approve_batches = false`:
- Analysis, notes, upserts, probes, inspections, and local `concat_video` run directly (destructive deletes and `replace_all: true` still prompt).
- **Checkpoint 1 (`checkpoint_1_visuals`)**: focus `assets`/`storyboard`, send concise counts + USD preflight estimate + key warnings in chat, enqueue `generate_assets` and `generate_keyframes`, wait via `studio_queue_wait`.
- **Checkpoint 2 (`checkpoint_2_production`)**: once 100% of `@Tag` images and keyframes exist on disk, focus `storyboard`/`video`, send USD preflight estimate, enqueue `generate_videos` + required `generate_tts`/`tts_dub_mux`/`lipsync`, wait via `studio_queue_wait`.
- When `auto_approve_batches = true`, proceed across both checkpoints automatically.

## 5. 4-Gate Definition of Done (DoD)
Claim completion **only** when `studio_workflow_plan` returns `next_action.action == "complete"`:
1. All required assets, keyframes, videos, and TTS clips exist (`queue_active == 0`, `failed_jobs == 0`).
2. Zero shots with latest QC verdict `fail` (unless explicitly `qc_waived: true`).
3. Audio matches `project.audio_strategy`.
4. Final exported MP4 exists on disk and is fresher than the latest shot update (via `concat_video` or synced `editor_export`).
