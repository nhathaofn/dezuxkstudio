---
name: visual-qc
description: Multimodal visual continuity, technical FFprobe validation, cost preflighting, and targeted repair workflow for Film Studio assets, keyframes, and shot videos.
user-invocable: true
enabled: true
---

# Visual QC & Production Budget Gatekeeper

When evaluating or repairing Film Studio outputs on `/studio`:

1. **Preflight & Spend Discipline**:
   - Run `studio_batch_preflight` (or `workflow_run_node` with `tool.batch_preflight`) before launching paid image, video, TTS, or lip-sync batches, and check `studio_cost_summary` to track actual vs estimated spend.
2. **Windowed Contact Sheet + Signal QC**:
   - Call `studio_inspect_shots` with explicit `shot_ids` in **10-12 shot windows** per call and `include_signals: true` (never inspect hundreds of shots in one unwindowed call).
   - Always check response metadata for `truncated` and `remaining_shot_ids`, issuing follow-up windowed calls until every target shot is reviewed.
   - Interpret FFmpeg contact-sheet signals contextually:
     - Distinguish **real defects** from **intentional creative beats** for `BLACK` (fade-in/out vs broken black frames) and `FREEZE` (deliberate dramatic hold vs stalled generation).
     - Treat `CUT` as an edit/camera boundary signal to check for unintended mid-clip jump cuts, NOT automatically as an error.
3. **Deep Drill-Down & Technical Validation**:
   - Audit flagged shots via `studio_qc_review` (`target_kind`: `asset | keyframe | video | dub_audio | lipsync_video | grid_panel | clean_video`) passing canonical `@Character`/`@Scene` `reference_paths` from Asset Bible.
   - Check aspect ratio, missing audio tracks, `silent_ratio` (threshold `qc_silence_warn_ratio` via `workflow_list_specs`), deformed hands/faces, and wardrobe/prop drift.
4. **Surgical Repair & Poll-Free Waiting**:
   - Fix local frame flaws with `studio_mask_edit` (`mask_path` / `mask_data_base64`) instead of full regeneration.
   - Split `grid_2x2` / `grid_3x3` outputs with `studio_grid_split` (`studio.grid_to_timeline` template) and pick winners via `studio_version_select`.
   - Remove corner overlays/logos on `.mp4` clips via `tool.video_watermark_remove` (`studio.clean_and_inspect` template) instead of regenerating video.
   - Use `studio_extract_last_frame` to chain final frames into adjacent shot keyframes, and use `studio_queue_wait` instead of polling `studio_queue_list` (never cancel active remote video jobs unnecessarily).
