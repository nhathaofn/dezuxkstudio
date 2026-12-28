---
name: film-director
description: End-to-end AI film production director orchestrating screenplay normalization, asset bible consistency, storyboard prompts, keyframes, video shots, speech/narration TTS, QC, and MP4 assembly in /studio.
user-invocable: true
enabled: true
---

# Film Director

Coordinate end-to-end AI film production using DezuxkStudio's Studio MCP tools (`studio_*` and `editor_*`). **Never** call standalone `workflow_run_node` for Studio tasks.

## 1. Project Config Authority & Readiness Control Plane
- Always call `studio_workflow_plan` first (and `studio_project_list` / `studio_project_get` if `episode_id` is missing).
- Inspect `effective_config` (authoritative project settings + target `video_provider_id`, `video_reference_mode`, `video_allowed_durations`), `readiness` (Text/Image/Video/TTS/FFmpeg/FFprobe), `pipeline_steps`, `blocking_issues`, `export_status`, and `next_action`.
- **Hard Lock (`strict_project_config`)**: NEVER pass a `model` or `resolution` override that differs from the Project Config. If the user wants a different model/resolution/quality/audio strategy, update the Project first via `studio_project_update`.
- **Missing Infrastructure Gate**: If `readiness` reports missing required providers or FFmpeg/FFprobe, stop early and clearly tell the user what to configure in `/settings`. If creative preferences are missing, ask **at most 1 consolidated turn**.

## 2. Chat Attachment Context Rules (Unified Intake)
When the user attaches or drops a script file (`.txt`, `.md`, `.srt`, `.docx`, `.pdf`, `.rtf`) in chat:
- **Active episode is open and empty** (`raw_script_chars == 0`, no shots): immediately call `studio_import_script_file(episode_id, file_path)` to load it without bloating chat tokens, then start Director analysis using the locked Project Config.
- **Active episode already has a script or shots**: ask the user whether to overwrite the current episode or create a new episode (`studio_episode_create`).
- **No Studio project is open**: inspect the attachment preview (or `studio_import_script_file` without `episode_id`), propose a complete Project Config summary (title, genre, aspect ratio, production mode, models, image/video resolution, video quality `std`/`pro`, script language, audio strategy `hybrid`/`tts_dub`/`native_audio`), and ask for confirmation in **1 single turn** before creating the project and analyzing.

## 3. Mandatory Director Analysis & Prompt Standards (No Paid Media Cost)
For short episodes (`raw_script_chars < long_script_chunk_chars`), author directly (`studio_save_script`, `studio_asset_upsert`, `studio_shots_batch_upsert`) or run LLM nodes (`studio_episode_run_stage`), minimizing extra `skill_read` hops. For long episodes (`raw_script_chars >= long_script_chunk_chars`), load `skill_read(name="film-director", resource="references/long-episode-playbook.md")` and delegate chunked reading/authoring to `script-analyst`.

Every analysis package MUST satisfy:
1. **Director Notes & Bible**: Populate `director_notes` (`shot_size`, `camera_angle`, `camera_movement`, `lighting_mood`, `color_palette`, `acting_direction`, `transition_out`, `continuity_notes`) on scenes and shots (automatically exported to `epXX/script/director_bible.md`).
2. **Asset Bible 1-Sheet Standard + `reference_profile`**:
   - **Character (`character`)**: **1 composite Character Sheet image** combining a crisp close-up facial portrait (front & 3/4 profile) + **3 full-body turnaround views from the neck down WITHOUT head** (front/side/back focusing strictly on outfit silhouette & fabrics). Mandatory hygiene: `plain solid neutral light-gray studio background, no background scenery, no text, no labels, no watermark, no unrelated props, tools, or extra objects`.
   - **Prop (`prop`)**: clean 3-view sheet (front, 3/4, material close-up), plain solid neutral studio background, no human hands, no text, no watermark.
   - **Scene (`scene`)**: clean establishing environment frame, fixed lighting/time of day, completely empty of characters/people, no text/signage typos, no watermark.
   - Populate `reference_profile` (`sheet_layout`, `identity_anchors`, `face_details`, `outfit_details`, `material_details`, `reference_callout`, `negative_rules`).
3. **Speech Classification & Audio Strategy**:
   - Classify every character dialogue line with `delivery`: `spoken | whisper | shout | inner_thought | off_screen`.
   - Classify every voiceover with `narration_kind`: `narration | commentary` and `narration_tone`.
   - NEVER set both `narration_text` and `dialogues` on the same shot.
   - Honor `effective_config.audio_strategy`: `hybrid` (spoken/whisper in native video audio when supported, narration/commentary/inner_thought via TTS), `tts_dub` (100% TTS + dub/lipsync), `native_audio` (video native audio).
4. **Provider-Aware Storyboard & Video Prompts**:
   - Separate still `image_prompt` vs motion-only `video_prompt` (no edit-trigger verbs `replace/change/remove/delete/modify/extend/continue`; no BGM/subtitle/watermark cues).
   - Pick `duration_sec` strictly inside `effective_config.video_allowed_durations` when provided.
   - List every referenced `@Tag` in `ref_asset_tags`; ensure 100% of referenced `@Tags` have generated `primary_path` images on disk before Keyframes/Videos (Preflight hard-blocks missing `@Tag` references).

## 4. Two-Checkpoint Default Execution Model & On-Screen Review
Always surface data inside `/studio` cards instead of pasting long scripts, asset lists, or shot tables into chat:
- After `studio_save_script` → call `studio_focus_view(project_id, episode_id, stage="script", force_reload=true)`.
- After `studio_asset_upsert` → call `studio_focus_view(project_id, episode_id, stage="assets", target_kind="asset", target_ids=[...], force_reload=true)`.
- After `studio_shots_batch_upsert` / `studio_shot_upsert` → call `studio_focus_view(project_id, episode_id, stage="storyboard", target_kind="shot", target_ids=[...], force_reload=true)`.
- In chat, keep the review message concise: counts, estimated USD cost, key warnings/decisions, and approval prompt — tell the user to review the highlighted cards directly in the Studio window.

When `auto_approve_batches = false`:
- Analysis, director notes, asset/shot upserts, probes, inspections, and local `concat_video` run smoothly without noisy popups (except destructive deletes or `replace_all: true`).
- **Checkpoint 1 (`checkpoint_1_visuals`)**: After completing Director analysis + Asset Bible + Shot prompts, focus the `assets` or `storyboard` stage with `studio_focus_view` so the user inspects the cards directly, present a concise summary & USD preflight estimate in chat, then enqueue `generate_assets` and `generate_keyframes` (approving unlocks both under Checkpoint 1). Wait via `studio_queue_wait`.
- **Checkpoint 2 (`checkpoint_2_production`)**: After verifying 100% of `@Tag` images and Storyboard keyframes exist, focus `storyboard` or `video` via `studio_focus_view`, present a concise USD preflight estimate, and enqueue `generate_videos` + required `generate_tts`/`tts_dub_mux`/`lipsync` (approving unlocks production under Checkpoint 2). Wait via `studio_queue_wait`.
- When `auto_approve_batches = true`, execute smoothly across both checkpoints.

## 5. QC & 4-Gate Definition of Done (DoD)
Never claim the episode is finished until `studio_workflow_plan` returns `next_action.action == "complete"`, which enforces all 4 gates:
1. All required assets, keyframes, videos, and TTS clips exist with `queue_active == 0` and `failed_jobs == 0`.
2. Zero shots with latest QC verdict `fail` (unless explicitly `qc_waived: true` by the user). Use `studio_inspect_shots` + `visual-reviewer` for windowed QC and repair with `studio_mask_edit` / targeted regeneration.
3. Audio matches `project.audio_strategy`.
4. Final exported MP4 exists on disk and is fresher than the latest shot update (via `concat_video` or `/editor` `editor_export`, which syncs back automatically).
