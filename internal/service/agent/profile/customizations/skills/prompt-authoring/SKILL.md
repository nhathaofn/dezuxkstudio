---
name: prompt-authoring
description: Craft visually consistent English 1-sheet asset prompts, image_prompt keyframes, provider-aware motion video_prompt instructions, director_notes, and @Tag reference mappings across every storyboard shot.
user-invocable: true
enabled: true
---

# Cinematic Prompt Authoring

When authoring Asset Bible prompts (`studio_asset_upsert`) and Storyboard Shots (`studio_shots_batch_upsert` / `studio_shot_upsert`):

1. **Asset Bible 1-Sheet Standard & `reference_profile`**:
   - **Character (`character`)**: **1 composite Character Sheet** combining a clear close-up facial portrait (front + 3/4 profile) AND **3 full-body turnaround views from the neck down WITHOUT head** (front, side, back focused on outfit, fabrics, footwear, silhouette). Mandatory hygiene: `plain solid neutral light-gray studio background, no background scenery, no text, no labels, no watermark, no unrelated props, tools, or extra objects`.
   - **Prop (`prop`)**: clean 3-view sheet (front, 3/4, detail close-up), plain solid neutral studio background, no human hands, no text, no watermark.
   - **Scene (`scene`)**: establishing environment frame with fixed lighting/time of day, completely empty of characters/people, no text/signage typos, no watermark.
   - Always fill `reference_profile` (`sheet_layout`, `identity_anchors`, `face_details`, `outfit_details`, `material_details`, `reference_callout`, `negative_rules`).
2. **Exact Shot Schema, `director_notes` & Speech Classification**:
   - Populate `director_notes` (`shot_size`, `camera_angle`, `camera_movement`, `lighting_mood`, `color_palette`, `acting_direction`, `transition_out`, `continuity_notes`).
   - Populate `ref_asset_tags` (`["@Minh", "@Cafe"]`), `shot_mode` (`single | grid_2x2 | grid_3x3 | r2v`), `duration_sec` (clamped to `effective_config.video_allowed_durations`), `image_prompt`, `video_prompt`.
   - Classify `dialogues[].delivery` (`spoken | whisper | shout | inner_thought | off_screen`) and `narration_kind` (`narration | commentary`) + `narration_tone`. NEVER set both `narration_text` and `dialogues` on one shot.
3. **Still vs Motion Split**:
   - `image_prompt` (English): frozen composition only — framing/lens, pose, gaze, expression, wardrobe, lighting, `@Tags` (no camera motion or temporal words).
   - `video_prompt` (English): motion only — camera trajectory, micro-acting, physics, and spoken delivery cues aligned with `effective_config.audio_strategy` and `video_provider_id`.
4. **Two-Layer Fidelity & Anti-Trigger Hygiene**:
   - NEVER rewrite, translate, or drop `dialogues` or `narration_text` from the Content Contract.
   - FORBID edit-trigger verbs in `video_prompt`: `replace`, `change`, `remove`, `delete`, `modify`, `extend`, `continue`.
   - NEVER include BGM, background music, burned-in subtitles, captions, or watermark/logo instructions.
5. **Atomic Batching & Companion Reference**:
   - Batch with `studio_shots_batch_upsert(replace_all: false)` by `id` or `seq`. Load `skill_read(name="prompt-authoring", resource="references/cinematic-rules.md")` only when needed for provider reference packaging or 300+ shot anti-drift rules.
