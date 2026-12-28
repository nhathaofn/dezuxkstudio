---
name: screenplay-normalize
description: Parse raw stories or screenplays into faithful NormalizedScript scenes with 4-Axis Diagnostic, entity classification, speech classification, and director_notes.
user-invocable: true
enabled: true
---

# Screenplay Normalization

Follow the canonical Content Contract via `skill_read(name="shared", resource="studio-content-contract.md")` before normalizing scripts. For unusual source formats or speech-rate budgets, also load `skill_read(name="screenplay-normalize", resource="references/format-adaptation.md")`.

## 1. 4-Axis Diagnostic
1. **Input Format**: Screenplay (`INT./EXT.`), Prose/Novel, AV 2-Column/TVC, Timestamped YouTube/Doc, Outline/Treatment, or SRT/Transcript.
2. **Audio Architecture & Speech Classification**: Apply `delivery`, `narration_kind`, `tone`, and the hard Hybrid Audio Split from `studio-content-contract.md`.
3. **Visual & Director Grounding**: Populate `scene.director_notes` and convert metaphors/inner thoughts into filmable action anchored with `@Character`, `@Scene`, `@Prop`.
4. **Pacing & Duration Budget**: Size beats to `effective_config.video_allowed_durations` (or `4-8s`) so speech finishes cleanly within shot duration.

## 2. Entity Classification (Before Asset Registration)
- `register`: recurring named character, location, or key prop → pass to `prompt-authoring` / `studio_asset_upsert` with ASCII `@Tag`.
- `merge`: duplicate/alias tags → `studio_asset_rename` or `studio_asset_merge` (`dry_run: true` first).
- `variant`: distinct era/wardrobe/lighting state → explicit variant tag (`@Minh_Young`, `@Cafe_Night`).
- `skip`: 1-off nameless extras → describe inline without cluttering `asset_bible.json`.

## 3. Persist Cleanly
- Keep original human language verbatim and strip stage tags per `studio-content-contract.md`.
- Persist via `studio_save_script` (`merge_scenes: true` on multi-block episodes), which updates `epXX/script/director_bible.md`.
