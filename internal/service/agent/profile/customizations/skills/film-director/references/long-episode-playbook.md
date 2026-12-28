# Long-Episode Production Playbook (15-30+ Min / 100-400+ Shots)

Use when `studio_workflow_plan` reports `raw_script_chars >= long_script_chunk_chars` (or any multi-act script expected to exceed ~40 shots). Keep the root coordinator strictly as a thin state machine and delegate chunked ingestion/authoring to `script-analyst` via `subagent_run`.

---

## 1. Root Agent Isolation & Context Hygiene
- **Never ingest raw scripts into main chat**: pass only the source path and bounds (`start_line`/`end_line` or `offset_chars`/`limit_chars`) to `script-analyst`.
- **Never dump full episodes into main chat**: inspect status via `studio_workflow_plan` and paged `studio_episode_get(episode_id, compact: true, shot_offset, shot_limit)`.
- **Never hold image payloads in main chat**: delegate `studio_inspect_shots` windows to `visual-reviewer`, which returns text-only reports.

---

## 2. Workspace Disk Memory Specs (under active episode `script/`)

### `script/adaptation_plan.md` (Phase 0, `script-analyst` Mode A)
- **Production Profile**: `project_id`, `episode_id`, detected source format, target language, `genre` (`drama` | `narration` | hybrid-split), `production_mode` (`storyboard_i2v` | `r2v`), `aspect_ratio`, visual style anchor, speech-rate budget.
- **Asset Classification Table**: canonical `@Tags` marked `register` / `merge` / `variant` / `skip`.
- **Block Execution Schedule**: ordered **3-5 minute / ~30-50 shot Blocks**:
  `Block # | Source Range (lines or char offsets) | Scene Codes | Target Duration | Est. Shots`

### `script/act_map.md` (Phase 0, `script-analyst` Mode A)
- Full Act I → Finale skeleton:
  Act/Chapter → Scene Code (`S01`, `S02`, ...) → Location `@Scene` + time-of-day → Participating `@Character`/`@Prop` tags → 1-2 line beat summary → source line/char offsets → estimated duration.

### `script/continuity_ledger.md` (Initialized Phase 0, appended per Block N)
- Chronological log (`Block N | Scene Range | Shot Seq Range`): time-of-day/weather/lighting state, wardrobe/injuries/wet-dirty/emotional arc, props gained/lost/damaged/transferred, and pending recurring `@Tags`.

---

## 3. Exact `<15`-Line Continuity Handoff Template
Pass this plain-Markdown key-value handoff from Block `N-1` directly into Block `N`'s `subagent_run` `context` (strictly `< 15` lines, no code fences):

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
1. Coordinator runs `studio_workflow_plan(episode_id)` and `studio_project_get`.
2. Coordinator spawns `script-analyst` (Mode A) with source path and `long_script_chunk_chars`.
3. `script-analyst` reads bounded slices, writes `adaptation_plan.md`, `act_map.md`, initializes `continuity_ledger.md`, and registers Global Asset Bible entries per `prompt-authoring` (`studio_asset_rename` / `studio_asset_merge` with `dry_run: true` for duplicates).

### Smart Checkpoint (One-Time User Confirmation)
Read ONLY `script/adaptation_plan.md` summary and confirm ONCE with the user:
1. Proposed `genre`, `production_mode`, `aspect_ratio`, visual style summary.
2. Act/Block breakdown (blocks, scenes, estimated total shots & duration).
3. Locked Global Asset Bible `@Tags`.

### Phase 1: Sequential Block-by-Block Execution
Run Blocks `1..K` **sequentially** (each consumes Handoff `N-1` and advances `seq`):
1. Spawn ONE `script-analyst` (Mode B) with `project_id`, `episode_id`, Block N source range, paths to `adaptation_plan.md`, `act_map.md`, `assets/asset_bible.json`, and Handoff `N-1`.
2. Mode B runs Pass 1 (`studio_save_script(merge_scenes: true)` per `screenplay-normalize`), Pass 2 (`studio_shots_batch_upsert(replace_all: false)` chunked to `max_batch_shots_upsert` per `prompt-authoring`), and Pass 3 (append `continuity_ledger.md` + return `<20`-line report with Handoff `N`).
3. Register any newly recurring `@Tags` from `new_assets_pending` before starting Block `N+1`.

### Phase 2: Generation, Windowed Parallel QC & Assembly
1. **Assets**: `studio_batch_preflight` → `studio_queue_enqueue(stage: "generate_assets")` → `studio_queue_wait` → review hero sheets before video spend.
2. **Keyframes / Videos / TTS**: repeat preflight → enqueue → wait (per stage or block subset).
3. **Windowed Parallel QC**: page ready shot IDs via `studio_episode_get(compact: true, shot_offset, shot_limit)`, fan out 2–4 parallel `visual-reviewer` workers (each following `visual-qc`), and apply the returned surgical repairs.
4. **Post-Production**: call `editor_open_from_studio(episode_id)` and follow `edit-video` (or `concat_video` fallback).

---

## 5. Resume Strategy After Interruption or Crash
1. Call `studio_workflow_plan(episode_id)` to check `counts` and `next_action`.
2. Page the tail of shots via `studio_episode_get(compact: true, shot_offset: max(0, counts.shots - 40), shot_limit: 40)` to verify true last `scene_code` and `seq`.
3. Read `script/act_map.md` and tail of `script/continuity_ledger.md` to reconstruct Handoff `N-1`.
4. Run `studio_sync_workspace(project_id)` if disk JSON changed externally.
5. Resume Phase 1 with `merge_scenes: true` and `replace_all: false` — **NEVER** use `replace_all: true` on resume.
6. For queue recovery, call `studio_queue_list` + `studio_queue_wait` first; retry only `failed` jobs via `studio_queue_control(action: "retry")` so active remote `provider_job_id` tasks are never duplicated.
7. For `/editor` resume, call `editor_open_from_studio(episode_id)` and `editor_get_project(project_id)` before editing or exporting.
