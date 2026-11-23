---
name: screenplay-normalize
description: Parse raw story ideas or messy screenplays into faithful, clean NormalizedScript scenes, beats, dialogue lines, narration segments, and consistent @Tag references.
user-invocable: true
enabled: true
---

# Screenplay Normalization

When normalizing a screenplay, prose, AV script, outline, or transcript for Film Studio:

1. **Run the 4-Axis Diagnostic first** (load `skill_read(name="screenplay-normalize", resource="references/format-adaptation.md")` for format mapping & speech-rate tables):
   - **Axis 1 — Input Format**: classify as Screenplay (`INT./EXT.`), Prose/Novel, AV 2-Column/TVC, Timestamped YouTube/Doc, Rough Outline/Treatment, or Raw SRT/Transcript.
   - **Axis 2 — Audio Architecture**: choose `drama` (`dialogues[]`), `narration` (`narrations[]`), or Hybrid. **Hybrid Split Rule**: NEVER set both `narration_text` and `dialogues` on the same beat/shot—Studio's `shotSpeechText` prioritizes `NarrationText` and drops `Dialogues`. Put voiceover and character speech on consecutive beats/shots.
   - **Axis 3 — Visual Grounding**: translate abstract metaphors and internal monologue into filmable physical action anchored with `@Character`, `@Scene`, and `@Prop` tags.
   - **Axis 4 — Pacing & Speech Budget**: split beats into `4-8s` continuous camera actions and size spoken words against language speech-rate limits so TTS avoids `narration_overrun`.
2. **Classify Entities Before Registering**:
   - `register`: recurring named character, location, or key prop -> `studio_asset_upsert` with ASCII `@Tag`.
   - `merge`: duplicate/alias tags -> `studio_asset_rename` or `studio_asset_merge` (`dry_run: true` first).
   - `variant`: distinct era/wardrobe/lighting state -> explicit variant tag (e.g. `@Minh_Young`, `@Cafe_Night`).
   - `skip`: 1-off nameless extras/background props -> describe inline in visual hints without creating Asset Bible clutter.
3. **Content Contract Discipline**:
   - Preserve original human language verbatim in `dialogues[].line` and `narrations[].text`; never translate or paraphrase spoken lines.
   - Strip `[SFX]`, `[BGM]`, `[V.O.]`, `[O.S.]`, `[CUT TO]`, and stage directions from spoken text (route visual cues to `visual_hint`/`camera_hint`, mood to `tone`).
   - Save via `studio_save_script` (pass `merge_scenes: true` when appending/updating blocks on long episodes).
4. **Mode Dispatch (`studio_workflow_plan`)**:
   - Short episode + `text_provider_ready: true`: `studio_episode_run_stage(stage: "script_normalize")`.
   - Long episode or `text_provider_ready: false` (`recommended_authoring_mode: "agent_direct"`): normalize directly (or via `script-analyst`) and persist via `studio_save_script` + `studio_asset_upsert`.
