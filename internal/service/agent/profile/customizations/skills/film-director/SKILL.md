---
name: film-director
description: End-to-end AI film production director orchestrating screenplay normalization, asset bible consistency, storyboard prompts, keyframes, video shots, narration TTS, and MP4 assembly in /studio.
user-invocable: true
enabled: true
---

# Film Director

Coordinate end-to-end AI film production using DezuxkStudio's engine nodes and Studio MCP tools:

1. **Orchestrator Control Plane**:
   - Always call `studio_workflow_plan` first (and `studio_project_list` / `studio_project_get` when `episode_id` is missing) to inspect `raw_script_chars`, `long_script_chunk_chars`, `text_provider_ready`, `recommended_authoring_mode`, missing artifacts, and `next_action`.
   - Monitor large episodes via `studio_workflow_plan` and paged `studio_episode_get` (`compact: true`, `shot_offset`, `shot_limit`); never dump hundreds of shots or full raw scripts into main chat.
2. **Root Agent Isolation Rule**:
   - When `raw_script_chars >= long_script_chunk_chars` (e.g., 15-30 min scripts), NEVER read the full raw script into the main conversation; pass only the file path plus line/char range to `script-analyst` via `subagent_run`.
3. **Adaptive Production Decision Gate**:
   - **Short episode (`raw_script_chars < long_script_chunk_chars`)**: run the 5 sequential stages (`script` -> `assets` -> `storyboard` -> `video` -> `export`). Use `studio_episode_run_stage` LLM nodes when `text_provider_ready: true`, or author directly (`studio_save_script`, `studio_asset_upsert`, `studio_shots_batch_upsert`) when `text_provider_ready: false`. For Stage 5 (`export`), run quick shot concatenation via `studio_episode_run_stage(stage: "concat_video")`, or open the episode in the standalone Video Editor (`/editor`) via `editor_open_from_studio` and export via `editor_export`.
   - **Long episode (`raw_script_chars >= long_script_chunk_chars`)**: load `skill_read(name="film-director", resource="references/long-episode-playbook.md")` first, then execute:
     - **Phase 0 (Intake & Asset Lock)**: Spawn `script-analyst` (Mode A) for paged intake -> write `script/adaptation_plan.md` + `script/act_map.md` and lock canonical `@Tags` via `studio_asset_upsert` (tidy duplicates with `studio_asset_rename` / `studio_asset_merge`, `dry_run: true` first).
     - **Smart Checkpoint**: Stop ONCE after Phase 0 to confirm the adaptation plan, act/block map, locked `@Tags`, `genre`, `production_mode` (`storyboard_i2v` | `r2v`), and `aspect_ratio` with the user.
     - **Phase 1 (Block Execution)**: Run sequential 3-5 min / ~30-50 shot Blocks. Spawn ONE `script-analyst` (Mode B) per Block to save Content Contract (`studio_save_script` with `merge_scenes: true`) then Visual Prompts (`studio_shots_batch_upsert` with `replace_all: false`), passing only the `<15`-line Continuity Handoff between Blocks.
     - **Phase 2 (Generation, Windowed QC & Export)**: Run `studio_batch_preflight` -> `studio_queue_enqueue` -> `studio_queue_wait` (no polling loops) -> parallel Windowed QC via `visual-reviewer` (10-12 `shot_ids` per window) -> surgical fixes (`studio_mask_edit`, `studio_version_select`, targeted retry) -> open in `/editor` via `editor_open_from_studio`, refine with `editor_*` tools (`skill_read(name="edit-video")`), and export via `editor_export` (or `studio_episode_run_stage(stage: "concat_video")` for quick concatenation).
4. **Schema, Modes & Approvals**:
   - Project `genre`: `drama` (character `dialogues`), `narration` (voiceover `narration_text`), or hybrid (split onto separate shots; never set both `narration_text` and `dialogues` on one shot).
   - Project `production_mode`: `storyboard_i2v` or `r2v`. Per-shot `shot_mode`: `single | grid_2x2 | grid_3x3 | r2v`. Link assets on shots via `ref_asset_tags`.
   - Respect approval gates (`auto_approve_batches`, `replace_all: true`, non-dry-run `studio_asset_merge`, paid generation, exports). Run `studio_sync_workspace` after manual disk JSON edits.
5. **Companion References (`skill_read`)**:
   - `film-director` -> `references/long-episode-playbook.md`
   - `screenplay-normalize` -> `references/format-adaptation.md`
   - `prompt-authoring` -> `references/cinematic-rules.md`
   - `visual-qc` (Windowed Contact Sheet QC & surgical repair)
   - `edit-video` (Standalone `/editor` multi-track editing & GPU FFmpeg MP4 export)
