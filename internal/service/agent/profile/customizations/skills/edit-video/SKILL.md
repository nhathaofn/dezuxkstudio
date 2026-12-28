---
name: edit-video
description: Non-destructive timeline editing workflow and key NLE gotchas for DezuxkStudio's Video Editor (/editor) using editor_* MCP tools.
user-invocable: true
enabled: true
---

# Video Editing Workflow (`/editor`)

Use the `editor_*` MCP tools (exact schemas and arguments are exposed natively by MCP) whenever editing, grading, animating, captioning, analyzing, or exporting a timeline in `/editor`.

## Standard Workflow Order
1. **Open / Inspect**: Discover or create via `editor_project_list`, `editor_project_create`, or `editor_open_from_studio` (maps Studio shots to linked `v1` video, `v2` captions, `a1` dialogue/narration audio), then inspect IDs, bounds, and Media Bin via `editor_get_project`.
2. **Organize & Inspect Media**: Import via `editor_import_media`, organize persistent folders with `editor_manage_folders` (deleting a folder unfiles items safely; pass `folder: ""` in `editor_search_and_note_media` to unfile an item), and preview visuals with `editor_get_frame` (`time_ms` or `clip_id` + `contact_sheet: true`).
3. **Analyze & Master Audio/Captions**: Use `editor_analyze_media` (`beats`, `transcript` with `auto`/`provider`/`whisper_cpp`, `scene_tags`, `auto_level` toward `target_lufs` default `-14`, `cut_to_beat`) and sync styling/blocks with `editor_manage_captions`.
4. **Atomic Edits (Full `Ctrl+Z` Undo)**: Every mutating tool records an undo step (`origin: "agent"`) and updates the AI cursor marker; undo/redo via `editor_history`.
5. **Export**: Render via `editor_export` (auto-selects GPU encoder `NVENC`/`QSV`/`AMF` or `libx264`, 2-pass `loudness_target`, dynamic `aspect_ratio` + `reframe_x`/`reframe_y`).

## Non-Obvious Gotchas
- **Keyframes (`editor_edit_clip`, `action: "set_keyframes"`)**: `time_ms` is **clip-local** (`0..duration_ms`). Supported easings: `linear`, `ease_in`, `ease_out`, `ease_in_out`, `hold`. Use `clear_keyframes: true` to reset.
  - Allowed properties by clip kind: `video` (`pos_x`, `pos_y`, `scale`, `rotation`, `opacity`, `gain_db`), `image`/`solid` (`pos_x`, `pos_y`, `scale`, `rotation`, `opacity`), `text` (`pos_x`, `pos_y`, `opacity` in `0..1`), `audio` (`gain_db` in `-60..12`).
- **Roll Edit (`editor_edit_clip`, `action: "roll_edit"`)**: Shifts a shared cut between two adjacent clips on the same track (`left_clip_id`, `right_clip_id`, `delta_ms`) without changing total timeline duration; `clip_id` is **not** required.
- **Batch Edits**: `editor_edit_clip` and `editor_set_grade` accept `clip_ids` arrays for multi-clip changes (and `ripple: true` for sticky move/trim).
