---
name: visual-qc
description: Windowed visual continuity review, FFprobe validation, cost preflighting, and surgical repair workflow for Film Studio assets, keyframes, and videos.
user-invocable: true
enabled: true
---

# Visual QC & Production Budget Gatekeeper

1. **Preflight & Spend Check**: Run `studio_batch_preflight` before paid image/video/TTS/lip-sync batches (use `studio_*` tools consistently, not standalone `workflow_run_node`). Check `studio_cost_summary` to track actual vs estimated spend.
2. **Windowed Contact-Sheet QC**:
   - Call `studio_inspect_shots` with **10-12 explicit `shot_ids`** per call and `include_signals: true` (never pass a `mode` parameter or inspect hundreds of shots unwindowed).
   - Check `truncated` and `remaining_shot_ids` in every response and issue follow-up calls until the full target range is reviewed.
   - Use `studio_episode_get(compact: true, shot_offset, shot_limit)` when checking shot metadata or canonical reference paths.
   - Interpret signals contextually: separate **real defects** from intentional creative `BLACK` (fade-in/out) or `FREEZE` (dramatic hold); treat `CUT` as a boundary check for unintended jump cuts, not an automatic failure.
3. **Deep Drill-Down**:
   - Call `studio_qc_review` (`target_kind`: `asset | keyframe | video | dub_audio | lipsync_video | grid_panel | clean_video`) with canonical `@Character`/`@Scene` `reference_paths`.
   - Validate aspect ratio, missing audio tracks, `silent_ratio` (threshold `qc_silence_warn_ratio` from `workflow_list_specs`), anatomy/faces, and wardrobe/prop continuity.
4. **Repair Ladder (Cheapest → Costliest)**:
   - Candidate swap: `studio_version_select` (check `studio_versions_list` first).
   - Local frame defect: `studio_mask_edit` (`mask_path` / `mask_data_base64`).
   - Multi-panel grid: `studio_grid_split` + `studio_version_select`.
   - Corner logo/overlay on `.mp4`: `studio.clean_and_inspect` workflow template (or `tool.video_watermark_remove`).
   - Head/tail trim only: `editor_open_from_studio` + `editor_edit_clip`.
   - Final-frame continuity chain: `studio_extract_last_frame`.
   - Last resort: targeted `studio_queue_enqueue(shot_ids: [...], force: true)`. Wait via `studio_queue_wait` instead of polling `studio_queue_list`.
