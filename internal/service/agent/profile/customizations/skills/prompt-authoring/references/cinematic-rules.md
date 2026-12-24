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

## 2. Provider-Aware Reference Packaging & `@Tag` Handling

| Target Video Provider | Reference Strategy | Automatic Packaging Behavior |
|-----------------------|--------------------|------------------------------|
| **`ark` / `ark-agent-plan` (Seedance)** | `first_frame` + `reference_image` (up to 4) | Sends Storyboard Keyframe as `first_frame` AND `@Character`/`@Scene`/`@Prop` images as `reference_image` with `[Image 1: @Tag]` mapping. |
| **`gemini-aistudio` / `gemini-vertex` (Veo)** | Exclusive I2V (`image`) OR R2V (`referenceImages`, max 3) | R2V sends up to 3 prioritized `@Character` -> `@Scene` -> Storyboard/Prop refs; I2V sends Storyboard Keyframe. |
| **`kling`** | I2V (`image2video`) OR Multi-Image (`image_list`, max 4) + `std`/`pro` | R2V sends up to 4 refs with `[Subject 1: @Tag]` labels; applies Project `default_video_quality` (`std`/`pro`). |
| **`vidu`** | I2V (`/img2video`) OR R2V (`/reference2video`, `images[]`) | R2V automatically rewrites `@Tag` tokens in `video_prompt` to `@1`, `@2`, `@3` matching exact `images[]` order. |
| **`openai` (Sora), `minimax`, `dashscope` (Wan), `grok`, `agnes`** | Single `StartImage` (I2V) | Requires Storyboard Keyframe (generated from all `@Tag` assets) as `StartImage` and injects `reference_callout` anchors. |

Every `@Tag` listed in `ref_asset_tags` MUST have a generated `primary_path` image on disk before Keyframe/Video enqueue (Preflight hard-blocks missing `@Tag` references).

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
