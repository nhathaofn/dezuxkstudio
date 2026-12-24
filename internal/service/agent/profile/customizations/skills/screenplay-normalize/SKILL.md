---
name: screenplay-normalize
description: Parse raw story ideas or screenplays into faithful NormalizedScript scenes with director_notes, beats, classified dialogue delivery, narration/commentary segments, and consistent @Tag references.
user-invocable: true
enabled: true
---

# Screenplay Normalization

When normalizing a screenplay, prose, AV script, outline, or transcript for Film Studio:

1. **4-Axis Diagnostic** (load `skill_read(name="screenplay-normalize", resource="references/format-adaptation.md")` when adapting unusual formats):
   - **Axis 1 — Input Format**: Screenplay (`INT./EXT.`), Prose/Novel, AV 2-Column/TVC, Timestamped YouTube/Doc, Outline/Treatment, or SRT/Transcript.
   - **Axis 2 — Audio Architecture & Speech Classification**:
     - Classify `dialogues[].delivery` explicitly: `spoken | whisper | shout | inner_thought | off_screen`.
     - Classify `narrations[].kind` explicitly: `narration` (storytelling voiceover) or `commentary` (editorial/analytical commentary), plus `tone`.
     - **Hybrid Split Rule**: NEVER set both `narrations` and `dialogues` on the same beat/shot. Split consecutive narration and dialogue onto sequential beats.
   - **Axis 3 — Visual & Director Grounding**: Populate `scene.director_notes` (`shot_size`, `camera_angle`, `camera_movement`, `lighting_mood`, `color_palette`, `acting_direction`, `transition_out`, `continuity_notes`) and ground metaphors/inner thoughts into filmable action anchored with `@Character`, `@Scene`, `@Prop`.
   - **Axis 4 — Pacing & Model Duration Budget**: Split beats to fit `effective_config.video_allowed_durations` (or `4-8s`) and natural speech-rate budgets.
2. **Entity Classification Before Registering**:
   - `register`: recurring named character, location, or key prop -> `studio_asset_upsert` with ASCII `@Tag`, 1-sheet/3-view hygiene prompt, and `reference_profile`.
   - `merge`: duplicate/alias tags -> `studio_asset_rename` or `studio_asset_merge` (`dry_run: true` first).
   - `variant`: distinct era/wardrobe/lighting state -> explicit variant tag (`@Minh_Young`, `@Cafe_Night`).
   - `skip`: 1-off nameless extras -> describe inline without Asset Bible clutter.
3. **Content Contract Discipline**:
   - Preserve original human language verbatim in `dialogues[].line` and `narrations[].text`.
   - Strip `[SFX]`, `[BGM]`, `[V.O.]`, `[O.S.]`, `[CUT TO]`, and stage tags from spoken text (route `[V.O.]`/`[O.S.]` into `delivery` or `narration_kind`).
   - Persist via `studio_save_script` (`merge_scenes: true` on long-episode blocks), which automatically updates `epXX/script/director_bible.md`.
