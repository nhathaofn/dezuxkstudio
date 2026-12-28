# Cinematic Prompting, Provider Packaging & Anti-Drift Reference

Base visual hygiene, `reference_profile`, still/motion split, and forbidden words live in `skill_read(name="shared", resource="studio-visual-contract.md")`. Load this reference for provider-specific reference packaging, `shot_mode` choice, multi-block anti-drift, and sequential frame chaining.

---

## 1. Prompt Formula & Rewrite Examples
- **`image_prompt` formula**: `[Shot scale & lens] + [Subject @Tag, exact wardrobe/hair/injury state, static pose & eyeline] + [Prop contact] + [Environment @Scene, lighting direction, color palette, atmosphere] + [Style anchor]`
- **`video_prompt` formula**: `[Camera movement & speed] + [Subject physical micro-action & facial expression beat] + [Secondary motion: fabric, rain, mist, light] + [Spoken performance cue when drama]`
- Narrative rewrites avoiding edit-trigger verbs:
  - Bad: `"Change the room lighting to warm orange and remove the cup"` → Good: `"Warm amber lantern light washes across the wooden table as steam rises from the porcelain cup"`
  - Bad: `"Continue walking down the hallway"` → Good: `"Slow steadicam tracking shot following @Minh walking steadily down the dim corridor"`

---

## 2. Provider-Aware Reference Packaging & `@Tag` Handling

| Target Video Provider | Reference Strategy | Automatic Packaging Behavior |
| :--- | :--- | :--- |
| **`ark` / `ark-agent-plan` (Seedance)** | `first_frame` + `reference_image` (up to 4) | Sends Storyboard Keyframe as `first_frame` AND `@Character`/`@Scene`/`@Prop` images as `reference_image` with `[Image 1: @Tag]` mapping. |
| **`gemini-aistudio` / `gemini-vertex` (Veo)** | Exclusive I2V (`image`) OR R2V (`referenceImages`, max 3) | R2V sends up to 3 prioritized `@Character` → `@Scene` → Storyboard/Prop refs; I2V sends Storyboard Keyframe. |
| **`kling`** | I2V (`image2video`) OR Multi-Image (`image_list`, max 4) + `std`/`pro` | R2V sends up to 4 refs with `[Subject 1: @Tag]` labels; applies Project `default_video_quality` (`std`/`pro`). |
| **`vidu`** | I2V (`/img2video`) OR R2V (`/reference2video`, `images[]`) | R2V automatically rewrites `@Tag` tokens in `video_prompt` to `@1`, `@2`, `@3` matching exact `images[]` order. |
| **`openai` (Sora), `minimax`, `dashscope` (Wan), `grok`, `agnes`** | Single `StartImage` (I2V) | Requires Storyboard Keyframe (generated from all `@Tag` assets) as `StartImage` and injects `reference_callout` anchors. |

---

## 3. `shot_mode` Selection (`single` | `grid_2x2` | `grid_3x3` | `r2v`)
- **`single`** *(default)*: Hero shots, close-ups, dialogue acting beats, and key transitions.
- **`grid_2x2`**: 4-panel multi-angle coverage or 4 quick sequential beats; split via `studio_grid_split(rows: 2, cols: 2)` and activate via `studio_version_select`.
- **`grid_3x3`**: 9-panel montage, action choreography study, or B-roll batch; split via `studio_grid_split(rows: 3, cols: 3)`.
- **`r2v`**: Direct multi-reference video generation without a fresh single keyframe.

---

## 4. Anti-Drift Checklist Across 300+ Shots
1. Every `@Tag` in `ref_asset_tags` and prompts exists verbatim in `asset_bible.json`.
2. Wardrobe, hairstyle, injuries, props, weather, and time-of-day match Continuity Handoff `N-1` until changed on screen.
3. Adjacent shots within the same scene (`Sxx`) keep consistent color temperature, light motivation, and aspect-ratio framing.
4. Speech fields match the Content Contract verbatim (`studio-content-contract.md`).
5. Prompts satisfy `studio-visual-contract.md` hygiene checks.

---

## 5. Sequential Frame Chaining (`studio_extract_last_frame`)
1. Wait until Shot `K`'s video is ready (`studio_queue_wait`).
2. Call `studio_extract_last_frame(episode_id, source_shot_id: K, target_shot_id: K+1)` to bind Shot `K`'s final frame as Shot `K+1`'s `keyframe_path`.
3. Generate Shot `K+1` video directly from that bound keyframe.
