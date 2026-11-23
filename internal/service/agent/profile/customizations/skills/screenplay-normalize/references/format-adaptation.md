# Format Adaptation & Speech-Budget Reference

Use this reference when adapting non-standard or multi-genre scripts into Studio `NormalizedScript` scenes, beats, and Content Contracts.

---

## 1. Six Source-Format Mapping Rules

| # | Format | Scene & Beat Extraction | Dialogue / Narration Mapping | Visual & Cleanup Rules |
|---|--------|-------------------------|------------------------------|------------------------|
| 1 | **Screenplay (`INT.` / `EXT.`)** | Sluglines (`INT. CAFE - NIGHT`) -> `scene.location`, `scene.time_of_day`, `@Scene_*`; action paragraphs -> `4-8s` beats. | Character blocks -> `dialogues[]` (`speaker`, `line`, `emotion`, `cue`). `(V.O.)` narrator blocks -> `narrations[]`. | Strip `(V.O.)`, `(O.S.)`, `(CONT'D)`, `[CUT TO]`, `[FADE IN]`, and parentheticals out of `line`; put parenthetical acting notes in `emotion`/`cue`. |
| 2 | **Prose / Novel** | Chapter/section breaks -> `S01..SNN`; split descriptive paragraphs into observable `4-8s` camera beats. | Direct quotes -> `dialogues[]` (resolve pronoun speakers to `@Character`); narrator prose -> `narrations[]`. | Convert internal thoughts or metaphors ("his heart turned to stone") into concrete visible acting (`visual_hint`) or a separate narrator beat. |
| 3 | **AV 2-Column / TVC** | Row/time-row boundaries -> sequential beats (`4-8s`, or `2-4s` fast commercial cuts if matched to short VO). | Right column `VO` / `COPY` -> `narrations[]`; spoken talent lines -> `dialogues[]` on separate shots. | Left column `VIDEO`/`VISUAL` -> `description`, `visual_hint`, `camera_hint`, `asset_tags`. Strip `[SFX:]`, `[MUSIC:]`, `[SUPER:]` from spoken audio. |
| 4 | **Timestamped YouTube / Documentary** | Timestamp segments (`01:15 - 01:30`) -> split into `4-8s` visual beats keeping total duration aligned. | Host VO -> `narrations[]`; interview/archival quotes -> separate `dialogues[]` beats (never same shot). | Turn `[B-ROLL]`, `[GRAPHIC]`, `[MAP]` notes into grounded `@Scene`/`@Prop` visual beats; keep on-screen title cards out of TTS text. |
| 5 | **Rough Outline / Treatment** | Bullet points or act summaries -> expand into concrete `S01..SNN` scene headers and playable `4-8s` visual beats. | Keep existing spoken lines verbatim; if only plot beats exist, draft spoken lines or keep silent visual beats matching chosen `genre`. | Never invent contradictory plot twists; lock recurring locations/characters early in `adaptation_plan.md`. |
| 6 | **Raw SRT / Transcript** | Group 1-2s subtitle fragments into `4-8s` coherent beats at natural sentence/clause boundaries. | Preserve exact transcript wording in `narrations[]` or `dialogues[]` (resolve `Speaker 1` only when grounded). | Strip `[Music]`, `[Applause]`, `[Laughter]`, `[00:01:12]` timecodes, and caption tags from spoken TTS strings. |

---

## 2. Language Speech-Rate Budget Table

Size each beat's `duration_sec` (`4-8s` target, bounded by `max_shot_duration_sec`) so spoken audio finishes at **`<= 85%`** of shot duration. This leaves natural breathing room and prevents `narration_overrun` at timeline assembly.

| Language | Comfortable Rate | Max Ceiling | Safe Target per 4s Shot | Safe Target per 6s Shot | Safe Target per 8s Shot |
|----------|------------------|-------------|-------------------------|-------------------------|-------------------------|
| **Vietnamese (`vi`)** | ~2.5 - 3.0 words/s | 3.2 words/s | 8 - 10 words | 12 - 15 words | 16 - 20 words |
| **English (`en`)** | ~2.2 - 2.6 words/s | 2.8 words/s | 7 - 9 words | 11 - 13 words | 15 - 18 words |
| **Chinese (`zh`)** | ~3.5 - 4.5 chars/s | 5.0 chars/s | 12 - 15 chars | 18 - 23 chars | 24 - 30 chars |
| **Japanese (`ja`)** | ~4.5 - 6.0 chars/s | 6.5 chars/s | 15 - 20 chars | 24 - 30 chars | 32 - 40 chars |
| **Korean (`ko`)** | ~3.5 - 4.5 syllables/s | 5.0 syllables/s | 12 - 15 syllables | 18 - 23 syllables | 24 - 30 syllables |

If a single spoken sentence exceeds the 8s ceiling:
1. Split across two consecutive visual beats (e.g., Cutaway / Reaction shot + Speaker shot) at a natural punctuation pause.
2. Keep every word of the original text intact across the split without paraphrasing.

---

## 3. Hybrid Audio Split & Stage-Tag Hygiene

### Why `narration_text` and `dialogues` MUST Never Coexist on One Shot
In DezuxkStudio's Studio service (`shotSpeechText`), TTS and timeline assembly read `NarrationText` first and **ignore `Dialogues`** whenever `NarrationText` is non-empty. Putting both on the same shot silently loses character dialogue!

**Correct Hybrid Pattern:**
- **Beat / Shot A (Narrator establishing or bridging beat)**:
  - `narrations: [{text: "Đêm đó, con hẻm chỉ còn ánh đèn neon.", tone: "low, reflective"}]` -> shot `narration_text` set, `dialogues: []`.
- **Beat / Shot B (Character speaking beat)**:
  - `dialogues: [{speaker: "@Minh", line: "Cô giữ chiếc chìa khóa này đi.", emotion: "urgent whisper"}]` -> shot `dialogues` set, `narration_text: ""`.

### Stage-Tag & Artifact Stripping Checklist
Before saving `NormalizedScript` or shots, ensure NO spoken string (`dialogues[].line`, `narrations[].text`, `narration_text`) contains:
- Audio/production markers: `[SFX: ...]`, `(SFX)`, `[BGM: ...]`, `[MUSIC]`, `[AMBIENCE]`, `[VO]`, `(V.O.)`, `(O.S.)`, `(CONT'D)`
- Editorial transitions: `CUT TO:`, `SMASH CUT:`, `FADE OUT.`, `DISSOLVE TO:`
- Acting/markdown stage markup: `*sighs*`, `[whispers]`, `(pause 2s)` -> move acting intent into `dialogue.emotion` / `dialogue.cue` or `narration.tone`, and visual action into `visual_hint` / `video_prompt`.
