# Cinematic Prompting, Anti-Drift & Continuity Rules

Load this reference when authoring storyboard shot prompts or scaling visual consistency across multi-block episodes.

---

## 1. Still vs Motion Prompt Split

### `image_prompt` (Frozen Keyframe Composition)
Write in clear visual English describing **one static instant**:
- **Formula**: `[Shot scale & lens] + [Subject @Tag, exact wardrobe/hair/injury state, static pose & eyeline] + [Prop contact] + [Environment @Scene, lighting direction, color palette, atmosphere] + [Style anchor]`
- **Avoid temporal/motion prose**: no `"then"`, `"begins walking"`, `"suddenly turns"`, `"camera pans"`.

### `video_prompt` (Temporal Camera & Performance)
Write in continuous present-tense motion English describing **what moves over `duration_sec`**:
- **Formula**: `[Camera movement & speed] + [Subject physical micro-action & facial expression beat] + [Secondary motion: fabric, rain, mist, light] + [Spoken performance cue when drama]`
- **Anti-Trigger Hygiene**:
  - **Forbidden edit-trigger verbs** (can trigger model frame-editing/warping or continuation errors): `replace`, `change`, `remove`, `delete`, `modify`, `extend`, `continue`.
  - Rewrite narratively instead:
    - Bad: `"Change the room lighting to warm orange and remove the cup"`
    - Good: `"Warm amber lantern light washes across the wooden table as steam rises from the porcelain cup"`
    - Bad: `"Continue walking down the hallway"`
    - Good: `"Slow steadicam tracking shot following @Minh walking steadily down the dim corridor"`
  - **No non-visual generation instructions**: never mention BGM, background music, sound effects, burned-in subtitles, captions, or watermarks/logos.

---

## 2. `@Tag` Handling: `storyboard_i2v` vs `r2v`

| Project `production_mode` | How `@Tags` Bind | Prompt Writing Strategy |
|---------------------------|------------------|-------------------------|
| **`storyboard_i2v`** | `ref_asset_tags` + `image_prompt` attach Asset Bible reference sheets when generating the **start keyframe**. Video I2V animates from that rendered keyframe. | Pack `@Character` / `@Scene` / `@Prop` identity anchors into `image_prompt` and `ref_asset_tags`. Keep `video_prompt` focused on camera trajectory, performance, and motion relative to the already-grounded keyframe without inventing conflicting traits. |
| **`r2v` (or `shot_mode: "r2v"`)** | `ref_asset_tags` pass Asset Bible reference images **directly into the video generator** (skipping start-frame keyframe generation). | Explicitly name `@Character` / `@Scene` / `@Prop` inside `video_prompt` alongside concise wardrobe/spatial anchors so the R2V model locks identity across every clip. Populate `ref_asset_tags` accurately on every shot. |

---

## 3. `shot_mode` Selection (`single` | `grid_2x2` | `grid_3x3` | `r2v`)

- **`single`** (default): Hero shots, intimate close-ups, dialogue lip/acting beats, and key transitions needing dedicated keyframe composition.
- **`grid_2x2`**: 4-panel multi-angle coverage or 4 quick sequential beats inside one scene setup; split panels via `studio_grid_split` (`rows: 2, cols: 2`) and activate via `studio_version_select`.
- **`grid_3x3`**: 9-panel montage, action choreography study, or B-roll coverage batch; split via `studio_grid_split` (`rows: 3, cols: 3`).
- **`r2v`**: Reference-to-video shots using direct multi-reference video generation.

---

## 4. Anti-Drift Checklist Across 300+ Shots

Before persisting any Phase 1 Block via `studio_shots_batch_upsert(replace_all: false)`:
1. **Asset Bible Lock**: Every `@Tag` in `ref_asset_tags` and prompts exists verbatim in `asset_bible.json` (zero invented or typoed tags).
2. **Continuity Ledger Sync**: Wardrobe, hairstyle, injuries, carried props, weather, and time-of-day match the incoming Continuity Handoff (`N-1`) until explicitly changed on screen.
3. **Lighting & Lens Coherence**: Adjacent shots within the same scene (`Sxx`) share consistent color temperature, light motivation, and aspect-ratio composition.
4. **Two-Layer Speech Integrity**: `dialogues` and `narration_text` match the Content Contract verbatim, and NO shot sets both fields at once.
5. **Verb & Audio Cleanliness**: Zero banned edit-trigger verbs and zero music/BGM/subtitle/watermark cues in `image_prompt` or `video_prompt`.

---

## 5. Sequential Frame Chaining (`studio_extract_last_frame`)

For seamless match-on-action cuts where Shot `K+1` must begin from Shot `K`'s exact final pose, lighting, and camera angle:
1. Wait until Shot `K`'s video is ready (`studio_queue_wait`).
2. Call `studio_extract_last_frame(episode_id, source_shot_id: K, target_shot_id: K+1)` to extract Shot `K`'s final frame and bind it as Shot `K+1`'s `keyframe_path`.
3. Generate Shot `K+1` video directly from that bound keyframe (skipping fresh keyframe generation on `K+1`).
