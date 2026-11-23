---
name: prompt-authoring
description: Craft visually consistent English image_prompt keyframes, motion-rich video_prompt instructions, and @Tag reference mappings across every storyboard shot.
user-invocable: true
enabled: true
---

# Cinematic Prompt Authoring

When authoring Asset Bible prompts (`studio_asset_upsert`) and Storyboard Shots (`studio_shots_batch_upsert` / `studio_shot_upsert`):

1. **Asset Bible Visual Anchors**:
   - Write English visual descriptions in `asset.prompt` specifying lighting, color palette, silhouette, fabric/wardrobe details, key props, and neutral turnaround framing for character sheets.
2. **Use Exact Shot Schema Fields Only**:
   - Populate `ref_asset_tags` (`["@Minh", "@Cafe"]`), `shot_mode` (`single | grid_2x2 | grid_3x3 | r2v`), `duration_sec`, `image_prompt`, `video_prompt`, and either `dialogues` OR `narration_text` (never both on one shot).
   - Keep project `production_mode` (`storyboard_i2v` | `r2v`) distinct from per-shot `shot_mode`.
3. **Still vs Motion Split**:
   - `image_prompt` (English): frozen composition — framing/lens, subject pose, gaze, expression, wardrobe, environment, lighting, and `@Tags` (no temporal words like "then" or "walks across").
   - `video_prompt` (English): camera motion (`slow dolly in`, `pan left`, `tracking shot`), continuous micro-actions, facial/body performance, environmental motion, and spoken delivery cues.
4. **Two-Layer Fidelity Rule**:
   - NEVER rewrite, translate, truncate, or drop `dialogues` or `narration_text` when authoring visual prompts; keep spoken text identical to the Content Contract.
5. **Video Prompt Anti-Trigger Hygiene**:
   - FORBID edit-trigger verbs in `video_prompt`: `replace`, `change`, `remove`, `delete`, `modify`, `extend`, `continue` (describe target motion and state transitions narratively instead).
   - NEVER include BGM, music, sound-effect audio generation cues, burned-in subtitle text, or watermark/logo instructions in `image_prompt` or `video_prompt`.
6. **Atomic Batching & Companion Reference**:
   - Batch with `studio_shots_batch_upsert(replace_all: false)` by `id` or `seq` (`replace_all: true` wipes existing shots and requires approval). Use `studio_shot_upsert` for single-shot fixes and `studio_sync_workspace` after disk edits.
   - Load `skill_read(name="prompt-authoring", resource="references/cinematic-rules.md")` for `storyboard_i2v` vs `r2v` `@Tag` handling, `shot_mode` selection, 300+ shot anti-drift checks, and `studio_extract_last_frame` chaining.
