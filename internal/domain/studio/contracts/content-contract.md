# Studio Content Contract (SSOT)

Canonical rules shared across `screenplay-normalize`, `script-analyst`, and `tool.script_normalize`:

- **Director Notes (`director_notes`)**: Populate all 8 fields on every scene and shot (`shot_size`, `camera_angle`, `camera_movement`, `lighting_mood`, `color_palette`, `acting_direction`, `transition_out`, `continuity_notes`).
- **Speech Classification**:
  - Character lines (`dialogues[].delivery`): `spoken | whisper | shout | inner_thought | off_screen`.
  - Voiceover (`narrations[].kind` / `narration_kind`): `narration` (storytelling voiceover) or `commentary` (analytical/editorial commentary), plus `tone` / `narration_tone`.
- **Hybrid Audio Split (Hard Rule)**:
  - NEVER set both narrations and dialogues on the same beat.
  - NEVER put both narration_text and dialogues on the same shot.
  - Split consecutive narration and dialogue into separate sequential beats/shots.
- **Language & Stage-Tag Hygiene**:
  - Preserve the original human language verbatim in dialogue lines and narration text.
  - Strip production/stage tags such as `[SFX]`, `[BGM]`, `[CUT TO]`, `[V.O.]`, `[O.S.]`, `(CONT'D)`, or markdown acting cues from spoken text (route `[V.O.]`/`[O.S.]` into `delivery` or `narration_kind`, and acting notes into `emotion`/`cue`/`tone`).
- **Pacing & Tags**:
  - Split beats to fit natural speech-duration pacing within `effective_config.video_allowed_durations` (or `4-8s`).
  - Write visual descriptions in clear English using consistent ASCII `@Tag` identifiers (e.g. `@Hero`, `@Cafe`).
