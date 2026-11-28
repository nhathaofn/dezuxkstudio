---
name: edit-video
description: Edit timelines non-destructively in DezuxkStudio's standalone Video Editor (/editor) using atomic editor_* MCP tools, visual frame inspection, pro color/motion/audio mastering, AI beat/STT/scene analysis, and unified undo history.
---

# Video Editing Workflow (`/editor`)

Use the `editor_*` MCP tools whenever the user asks to assemble, cut, color-grade, animate, speed-ramp, mix, caption, analyze, visually inspect, or export a video project in `/editor` (or from a Studio episode).

## Core & Pro Tools (22 Tools)

1. **Discover or Open Project**
   - `editor_project_list` — list existing standalone projects.
   - `editor_project_create` — create a new blank timeline (`1920x1080`, `1080x1920`, etc.).
   - `editor_open_from_studio` — convert or reopen a Studio episode into `/editor` with linked video (`v1`), captions (`v2`), and dialogue/narration audio (`a1`) tracks.
   - `editor_get_project` — inspect tracks, clips, markers, `captions`, `in_point_ms`/`out_point_ms`, `media_folders`, and `media_bin`.

2. **Import, Organize, Smart Search & Annotate Media**
   - `editor_import_media` — import local files, a 1-level folder scan, or Media Library `asset_id`s.
   - `editor_manage_folders` — manage persistent Media Bin folders (`action`: `add`, `rename`, `delete` with `folder_name` and `new_folder_name`). Renaming updates assigned `media_bin` items; deleting unfiles them cleanly.
   - `editor_search_and_note_media` — search media filenames, `notes`, `scene_tags`, and cached speech transcripts, or save new `notes`, `scene_tags`, and `folder` metadata onto a `media_id` (pass `folder: ""` to unfile).
   - `editor_get_frame` — inspect rendered visuals (`time_ms` or `clip_id` + `contact_sheet: true`).

3. **AI & DSP Analysis + Audio Mastering**
   - `editor_analyze_media` — run:
     - `beats`: pure-Go spectral-flux BPM & beat/bar detection (optional `apply_markers: true`).
     - `transcript`: hybrid STT (`auto`, `provider`, or local `whisper_cpp`, optional `apply_captions: true`).
     - `scene_tags`: multimodal vision contact-sheet tagging & notes.
     - `auto_level`: EBU R128 integrated loudness measurement + gain normalization toward `target_lufs` (default `-14`).
     - `cut_to_beat`: slice a long clip on beats or align multiple B-roll clips onto detected beats.
   - `editor_manage_captions` — enable/disable auto captions, update global `CaptionStyle` (colors, highlight color, position), or update `CaptionBlock`s.

4. **Atomic Timeline, Color, Motion & Export Editing (Full `Ctrl+Z` Undo)**
   - Every mutating tool records a server-side Undo step with `origin: "agent"` and updates the live AI Agent cursor marker on the timeline:
     - `editor_add_clip`, `editor_edit_clip` (supports `ripple: true` sticky move/trim, `delta_ms`, batch `clip_ids`, `set_keyframes`, and `roll_edit`), `editor_split_clip`, `editor_delete_clips`, `editor_manage_track`, `editor_set_markers_range`
     - **Keyframe Animation** (`editor_edit_clip` with `action: "set_keyframes"`, `clip_id` or batch `clip_ids`):
       - Pass `keyframes: [{property, points: [{time_ms, value, easing}]}]` or `clear_keyframes: true` to remove all keyframes.
       - `time_ms` is clip-local (`0..duration_ms`); supported `easing` curves: `linear`, `ease_in`, `ease_out`, `ease_in_out`, `hold`.
       - Supported properties by clip kind: `video` (`pos_x`, `pos_y`, `scale`, `rotation`, `opacity`, `gain_db`), `image`/`solid` (`pos_x`, `pos_y`, `scale`, `rotation`, `opacity`), `text` (`pos_x`, `pos_y`, `opacity` in `0..1`), `audio` (`gain_db` in `-60..12`).
     - **Roll Edit** (`editor_edit_clip` with `action: "roll_edit"`):
       - Shifts the shared cut between two adjacent clips on the same track (`left_clip_id`, `right_clip_id`, `delta_ms`, optional `keep_linked` / `unlink`) without changing total timeline duration (`clip_id` is not required).
     - `editor_set_grade` — Look presets, `.cube` 3D LUT import/intensity, and 7-slider grading (`exposure`, `contrast`, `temperature`, `tint`, `saturation`, `highlights`, `shadows`) across single or batch `clip_ids`.
     - `editor_set_transform` — `scale`, `pos_x`/`pos_y`, `rotation`, edge crops, and animated Ken Burns `zoom_move`.
     - `editor_set_transition_fade` — incoming `transition_in` (`dissolve`, `dip_black`, `dip_white`, `wipe_left`, `wipe_right`) and Fade In/Out durations + curves.
     - `editor_set_speed` — constant `speed` (`0.25..4.0`) or keyframed `speed_ramp`.
   - `editor_history` — `action: "undo"` or `"redo"`.
   - `editor_export` — render to `mp4_h264`, `webm_vp9`, `mov_prores`, or audio-only (`audio_mp3`, `audio_wav`) with optional `upscale` (`none`, `1080p`, `4k`), auto-detected GPU encoder (`NVENC`/`QSV`/`AMF` or `libx264`), 2-pass `loudness_target` (`raw`, `youtube`, `podcast`, `broadcast`, `broadcast_us`), and dynamic `aspect_ratio` + `reframe_x`/`reframe_y` center crop.
