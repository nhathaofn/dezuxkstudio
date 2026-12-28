---
name: prompt-authoring
description: Author consistent Asset Bible reference sheets and storyboard shot image_prompt/video_prompt instructions with @Tag mappings and motion hygiene.
user-invocable: true
enabled: true
---

# Cinematic Prompt Authoring

Follow the canonical Visual & Prompt Contract via `skill_read(name="shared", resource="studio-visual-contract.md")` before calling `studio_asset_upsert`, `studio_shot_upsert`, or `studio_shots_batch_upsert`.

## Workflow Rules
1. **Asset Bible First**: Upsert every canonical `@Tag` with its `reference_profile` and hygiene-compliant English sheet prompt per `studio-visual-contract.md` (`character_sheet_1img`, `prop_3view`, `scene_establishing`).
2. **Preserve Content Contract**: NEVER rewrite, translate, or drop `dialogues` or `narration_text` established during `screenplay-normalize`.
3. **Shot Fields**: Populate `director_notes`, `ref_asset_tags`, `shot_mode` (`single | grid_2x2 | grid_3x3 | r2v`), clamped `duration_sec`, static English `image_prompt`, and motion-only `video_prompt` (zero forbidden edit-trigger verbs or non-visual audio/caption/watermark cues).
4. **Atomic Batching**: Write shots via `studio_shots_batch_upsert(replace_all: false)` keyed by `id` or `seq`.
5. **Deep Provider & Continuity Reference**: Load `skill_read(name="prompt-authoring", resource="references/cinematic-rules.md")` only when packaging provider-specific refs (Seedance/Veo/Kling/Vidu/Sora), choosing `grid_2x2`/`grid_3x3`, chaining final frames, or guarding 300+ shot continuity.
