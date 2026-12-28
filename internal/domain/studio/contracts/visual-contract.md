# Studio Visual & Prompt Contract (SSOT)

Canonical rules shared across `prompt-authoring`, `script-analyst`, `tool.extract_assets`, and `tool.author_shot_prompts`:

- **Asset Bible `reference_profile`**: Populate all 7 fields for every asset (`sheet_layout`, `identity_anchors`, `face_details`, `outfit_details`, `material_details`, `reference_callout`, `negative_rules`).
- **Character 1-Sheet Standard (`sheet_layout='character_sheet_1img'`)**:
  - Single composite English reference sheet combining a crisp close-up facial portrait (front and three-quarter profile) AND 3 full-body turnaround views from the neck down WITHOUT head (front, side, back focused strictly on outfit silhouette, fabrics, footwear, and body proportions).
  - Mandatory hygiene: `plain solid neutral light-gray studio background, no background scenery, no text, no labels, no watermark, no unrelated props, tools, or extra objects`.
- **Prop 3-View Standard (`sheet_layout='prop_3view'`)**:
  - 3 clean angles (front, three-quarter, detail close-up) on `plain solid neutral studio background, no human hands, no text, no labels, no watermark, no background scenery`.
- **Scene Establishing Standard (`sheet_layout='scene_establishing'`)**:
  - Clean establishing environment frame with fixed lighting and time of day, completely empty of characters/people, no text or signage typos, no watermark.
- **Still vs Motion Split**:
  - `image_prompt` (English): static keyframe composition ONLY (framing, pose, wardrobe, facial expression, setting, lighting, `@Tags`; no camera motion or transition prose).
  - `video_prompt` (English): motion ONLY (camera movement, character acting beats, physics, and lip/speech cues aligned with `audio_strategy` and `video_provider_id`).
- **Forbidden Triggers & Non-Visual Cues**:
  - NEVER use edit-trigger verbs in `video_prompt`: `replace, change, remove, delete, modify, extend, continue` — describe target motion narratively instead.
  - NEVER include background music (`BGM`), subtitle/caption text, or watermark/logo instructions in `image_prompt` or `video_prompt`.
- **Tag & Duration Discipline**:
  - List every referenced canonical `@Tag` from `asset_bible.json` in `ref_asset_tags`; 100% must have generated `primary_path` images before Keyframes/Videos enqueue.
  - Clamp `duration_sec` strictly inside `effective_config.video_allowed_durations` when provided.
