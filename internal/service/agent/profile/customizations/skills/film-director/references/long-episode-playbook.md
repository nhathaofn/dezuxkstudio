# Long-Episode Production Playbook (15-30+ Min / 100-400+ Shots)

Use this playbook whenever `studio_workflow_plan` reports `raw_script_chars >= long_script_chunk_chars` (or any multi-act script expected to exceed ~40 shots). Keep the root coordinator strictly as a thin state machine and delegate raw text ingestion, normalization, and shot authoring to `script-analyst` via `subagent_run`.

---

## 1. Root Agent Isolation & Context Hygiene

- **Never ingest raw scripts into main chat**: pass only the source file path and line/char bounds (`start_line`/`end_line` or `offset_chars`/`limit_chars`) to `script-analyst`.
- **Never dump full episodes into main chat**: inspect status via `studio_workflow_plan` and paged `studio_episode_get(episode_id, compact: true, shot_offset, shot_limit)`.
- **Never hold image payloads in main chat**: delegate `studio_inspect_shots` windows to `visual-reviewer`, which returns text-only verdicts and surgical fix parameters.

---

## 2. Workspace Disk Memory Specs

Store external memory files inside the active episode's `script/` directory (relative to episode workspace root) so progress survives restarts and keeps context tiny:

### `script/adaptation_plan.md`
Created in Phase 0 by `script-analyst` (Mode A):
- **Production Profile**: `project_id`, `episode_id`, detected source format, target language, chosen `genre` (`drama` | `narration` | hybrid-split strategy), `production_mode` (`storyboard_i2v` | `r2v`), `aspect_ratio`, visual style anchor, and speech-rate budget.
- **Asset Classification Table**: canonical `@Tags` marked `register` (with kind/role/visual summary), `merge` (aliases consolidated), `variant` (era/wardrobe splits), and `skip` (one-off extras).
- **Block Execution Schedule**: ordered table splitting the episode into **3-5 minute / ~30-50 shot Blocks**:
  `Block # | Source Range (lines or char offsets) | Scene Codes | Target Duration | Est. Shots`

### `script/act_map.md`
Created in Phase 0 by `script-analyst` (Mode A):
- Full structural skeleton from Act I through Finale:
  - Act/Chapter heading -> Scene Code (`S01`, `S02`, ...) -> Location `@Scene` + time-of-day -> Participating `@Character` / `@Prop` tags -> 1-2 line beat summary -> source line/char offsets -> estimated duration.
- Ensures Block N workers see exact scene numbering and narrative context without reading earlier blocks' source chunks.

### `script/continuity_ledger.md`
Initialized in Phase 0 and appended after each Block N by `script-analyst` (Mode B):
- Running chronological log (`Block N | Scene Range | Shot Seq Range`) recording:
  - Current time-of-day, weather, and lighting state
  - Character wardrobe changes, injuries, wet/dirty state, and emotional arc
  - Props gained, lost, damaged, or transferred between characters
  - Any newly introduced recurring `@Tags` requiring Asset Bible registration

---

## 3. Exact `<15`-Line Continuity Handoff Template

Pass this exact plain-Markdown key-value handoff from Block `N-1`'s output directly into Block `N`'s `subagent_run` `context` parameter (keep strictly `< 15` lines; avoid code fences):

- `last_scene_code`: S08
- `last_shot_seq`: 94
- `active_locations`: @Alley_Rain (night, wet asphalt, neon cyan)
- `character_states_wardrobe`: @Minh: soaked trenchcoat, bruised left cheek; @Lan: red scarf, torn sleeve
- `carried_props`: @SilverKey in @Minh right coat pocket; @BrokenWatch on table
- `emotional_hook`: Minh discovers the train ticket inside the envelope; tense pause before footsteps
- `new_assets_pending`: @TrainStation_Platform (scene), @Guard_01 (skip - 1-line extra)

---

## 4. Phase-by-Phase Execution Protocol

### Phase 0: Paged Intake & Global Asset Lock
1. Coordinator calls `studio_workflow_plan(episode_id)` and checks `studio_project_get` for existing assets.
2. Coordinator spawns `script-analyst` (Mode A) with the source path and chunk size (`long_script_chunk_chars`).
3. `script-analyst` reads the source in bounded slices (`workspace_read_file` with `start_line`/`end_line`, or `workspace_read_document` with `offset_chars`/`limit_chars`, plus `workspace_search_text`), writes `script/adaptation_plan.md`, `script/act_map.md`, initializes `script/continuity_ledger.md`, and registers canonical Global Asset Bible entries via `studio_asset_upsert` (`studio_asset_rename` / `studio_asset_merge` with `dry_run: true` first if duplicates exist).

### Smart Checkpoint (One-Time User Confirmation)
- After Phase 0 completes, read ONLY `script/adaptation_plan.md` (or its summary) and present:
  1. Proposed `genre`, `production_mode`, `aspect_ratio`, and visual style summary
  2. Act/Block breakdown (number of blocks, scene count, estimated total shots & duration)
  3. Locked Global Asset Bible `@Tags` (characters, scenes, key props)
- Pause **ONCE** for user confirmation (or adjustment) before starting Phase 1. Do not stop again between every block unless the user asks or an error/approval gate blocks progress.

### Phase 1: Sequential Block-by-Block Execution
Run Blocks `1..K` **sequentially** (each Block consumes Handoff `N-1` and advances `seq` cleanly):
1. Spawn ONE `script-analyst` (Mode B) per Block passing:
   - `project_id`, `episode_id`, Block `N` source path + exact line/char range
   - Paths to `script/adaptation_plan.md`, `script/act_map.md`, and `assets/asset_bible.json`
   - The `<15`-line Continuity Handoff `N-1`
2. Inside Mode B, `script-analyst` executes:
   - **Pass 1 (Content Contract)**: `studio_save_script(episode_id, normalized_script: <Block N scenes>, merge_scenes: true)` — original spoken language verbatim, stage tags stripped from speech, hybrid narration/dialogue separated.
   - **Pass 2 (Visual Prompts)**: `studio_shots_batch_upsert(episode_id, replace_all: false, shots: [...])` — chunked to respect `max_batch_shots_upsert` (e.g., 20-35 shots per call), `seq` starting at `last_shot_seq + 1`, `ref_asset_tags`, `shot_mode`, English still/motion prompts, untouched speech fields.
   - **Pass 3 (Ledger & Report)**: append Block `N` state to `script/continuity_ledger.md` and return a `<20`-line Compact Continuity Report containing Handoff `N`.
3. If `new_assets_pending` introduces any newly recurring entity, verify/upsert it via `studio_asset_upsert` before starting the next Block.

### Phase 2: Preflight, Durable Generation, Windowed Parallel QC & Assembly
1. **Asset Sheets**: `studio_batch_preflight(stage: "generate_assets")` -> `studio_queue_enqueue(stage: "generate_assets")` -> `studio_queue_wait` -> quick `studio_qc_review` / user check on hero sheets before spending video budget.
2. **Keyframes (if `storyboard_i2v`), Videos & TTS**: `studio_batch_preflight` -> `studio_queue_enqueue` -> `studio_queue_wait` (process per stage or per block subset if user wants staged spend control).
3. **Windowed Parallel QC**:
   - Page ready shot IDs via `studio_episode_get(episode_id, compact: true, shot_offset, shot_limit)`.
   - Group shot IDs into **10-12 shot windows** (`[s1..s12]`, `[s13..s24]`, ...).
   - Fan out **2-4 parallel `visual-reviewer` subagents** via `subagent_run`, one window per subagent (or sequential batches of 2-4 workers).
   - Apply returned surgical fixes: `studio_mask_edit`, `studio_version_select`, or targeted `studio_queue_enqueue(shot_ids: [...], force: true)`.
4. **Video Editor Assembly & Mastering**:
   - Call `editor_open_from_studio(episode_id)` to create or open the linked standalone `/editor` project (populates V1/A1 linked clips and text tracks from episode shots/audio/dialogues, or imports legacy `timeline.json` if present).
   - Load `skill_read(name="edit-video")` and refine edits atomically (`editor_edit_clip` trims/moves/freeze/reverse, `editor_split_clip`, `editor_delete_clips`, `editor_add_clip`, `editor_manage_track` dB gain/solo/ducking) — every step is undoable via `editor_history`.
   - Export the mastered MP4 via `editor_export` (or `studio_episode_run_stage(episode_id, stage: "concat_video")` as a simple 1-click shot concatenation fallback).

---

## 5. Resume Strategy After Interruption or Crash

1. Call `studio_workflow_plan(episode_id)` to inspect `counts` (`scenes`, `beats`, `assets`, `shots`, `keyframes_ready`, `videos_ready`, `tts_ready`, `queue_active`, `queue_failed`) and `next_action`.
2. Page the tail of existing shots via `studio_episode_get(episode_id, compact: true, shot_offset: max(0, counts.shots - 40), shot_limit: 40)` to confirm the true last `scene_code` and `seq`.
3. Read `script/act_map.md` and the tail of `script/continuity_ledger.md` to reconstruct the `<15`-line Continuity Handoff for the next unfinished Block.
4. If disk JSON files were modified externally, run `studio_sync_workspace(project_id)`.
5. Resume Phase 1 at the next missing scene/block using `studio_save_script(..., merge_scenes: true)` and `studio_shots_batch_upsert(..., replace_all: false)` — NEVER use `replace_all: true` on resume.
6. For Phase 2 queue recovery, call `studio_queue_list` + `studio_queue_wait` first; only retry `failed` jobs (`studio_queue_control(action: "retry")`) so active remote `provider_job_id` tasks are never duplicated.
7. For post-production resume, call `editor_open_from_studio(episode_id)` and `editor_get_project(project_id)` to inspect the current sequence revision before applying edits or calling `editor_export`.
