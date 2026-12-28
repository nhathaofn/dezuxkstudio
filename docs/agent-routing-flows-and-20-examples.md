# DezuxkStudio — Bản đồ Skill theo Chức năng, Xử lý File đính kèm & 20 Luồng Yêu cầu Mẫu

> Tài liệu mô tả **chính xác theo mã nguồn hiện tại** cách Runtime Agent của DezuxkStudio chọn và đọc Skill/Reference/Subagent/SSOT Contract khi nhận yêu cầu cho từng chức năng, chuyện gì xảy ra khi có file được thêm vào, cùng **20 yêu cầu mẫu** có sơ đồ luồng hoạt động chi tiết và kết quả đầu ra.

## Mục lục

1. [Bảng tra nhanh: Yêu cầu chức năng → Skill nào được đọc?](#1-bảng-tra-nhanh-yêu-cầu-chức-năng--skill-nào-được-đọc)
2. [Khi có file thêm vào thì hệ thống xử lý thế nào?](#2-khi-có-file-thêm-vào-thì-hệ-thống-xử-lý-thế-nào)
3. [Sơ đồ tổng thể vòng đời 1 Request](#3-sơ-đồ-tổng-thể-vòng-đời-1-request)
4. [20 Yêu cầu mẫu chi tiết theo từng chức năng & tình huống](#4-20-yêu-cầu-mẫu-chi-tiết-theo-từng-chức-năng--tình-huống)
   - [Nhóm A — Film Studio (`/studio`): Mẫu 1–8](#nhóm-a--film-studio-studio-mẫu-18)
   - [Nhóm B — Video Editor (`/editor`): Mẫu 9–12](#nhóm-b--video-editor-editor-mẫu-912)
   - [Nhóm C — Công cụ Media & DAG Templates: Mẫu 13–16](#nhóm-c--công-cụ-media--dag-templates-mẫu-16)
   - [Nhóm D — Provider, Workspace & Hệ thống: Mẫu 17–20](#nhóm-d--provider-workspace--hệ-thống-mẫu-1720)
5. [Ma trận Approval & Kiểm soát chi phí](#5-ma-trận-approval--kiểm-soát-chi-phí)

---

## 1. Bảng tra nhanh: Yêu cầu chức năng → Skill nào được đọc?

Ở **mọi lượt chat**, Agent luôn chỉ có sẵn Tầng 0 (`policy.md` hoặc `developer.md` + `<application>` + `<features>` + `<routing>` + danh mục 1 dòng `<skills>` & `<subagents>`). Khi đúng miền nghiệp vụ, Agent mới đọc thêm đúng file cần thiết qua `skill_read(...)`:

| Nhóm chức năng / Route | Skill chính (`skill_read`) | Shared SSOT Contract (`name="shared"`) | Reference chuyên sâu (chỉ đọc khi cần) | Subagent có thể gọi (`subagent_run`) |
| :--- | :--- | :--- | :--- | :--- |
| **Làm phim trọn gói (`/studio`)** | `film-director` | — *(nhờ skill con)* | `references/long-episode-playbook.md` *(tập dài ≥ `long_script_chunk_chars`)* | `script-analyst`, `visual-reviewer` |
| **Chuẩn hóa kịch bản (`/studio`)** | `screenplay-normalize` | `studio-content-contract.md` | `references/format-adaptation.md` *(format lạ / tốc độ đọc)* | `script-analyst` *(auto-inject skill)* |
| **Asset Bible & prompt storyboard (`/studio`)** | `prompt-authoring` | `studio-visual-contract.md` | `references/cinematic-rules.md` *(mapping provider / grid / anti-drift)* | `script-analyst` *(auto-inject skill)* |
| **QC hình ảnh/video & sửa lỗi (`/studio`)** | `visual-qc` | — | — | `visual-reviewer` *(auto-inject `visual-qc`, `review-checklist`)* |
| **Cắt dựng, màu, keyframe, caption, audio (`/editor`)** | `edit-video` | — | — | — |
| **Biên soạn brief / outline từ ghi chú thô** | `brief-structuring` | — | — | `content-drafter` *(auto-inject skill)* |
| **Rà soát read-only tài liệu, `.srt`, prompt pack** | `review-checklist` | — | — | `workspace-reviewer` *(auto-inject skill)* |
| **Tool đơn lẻ (`/watermark`, `/image`, `/video`, `/tts`)** | **Không cần skill** | — | — | — *(gọi `workflow_list_specs` rồi `workflow_run_node` hoặc `ui_set_fields` + `ui_trigger_run`)* |
| **Workflow DAG mẫu (`studio.clean_and_inspect`, `studio.dub_and_master`)** | `visual-qc` *(nếu trong luồng QC)* hoặc **không cần skill** | — | — | — *(gọi `workflow_list_templates` + `workflow_run_graph`)* |
| **API Provider, API Key, model mặc định, giới hạn worker** | **Không cần skill** | — | — | — *(gọi `tool.provider_*` qua `workflow_run_node`)* |
| **Binaries (`ffmpeg`), preferences, diagnostics, update** | **Không cần skill** | — | — | — *(gọi `binaries_*`, `preferences_update`, `diagnostics_export`, `system_check_update`)* |
| **Slash command trực tiếp (`/<slug> ...`)** | Auto-expand toàn văn `<invoked_skill name="<slug>">` ngay trong user prompt | Theo skill đó gọi | Theo skill đó gọi | Theo yêu cầu |

> **Lưu ý:** Khi gọi `subagent_run`, `subagent_runner.go` tự động nhúng toàn văn các skill trong frontmatter `skills:[]` của subagent đó vào system prompt riêng, nên subagent không tốn thêm 1 lượt gọi `skill_read` cho skill chính.

---

## 2. Khi có file thêm vào thì thế nào?

Có **3 loại "file thêm vào"** trong DezuxkStudio và mỗi loại có một cơ chế hoàn toàn riêng biệt:

### 2.1. File người dùng đính kèm / kéo-thả vào khung Chat (`StageAttachment`)
Theo [attachment.go](file:///d:/nhathao/project/dezuxkstudio/internal/service/agent/attachment.go):
- **Định dạng hỗ trợ** (tối đa **32 MiB**):
  - **Kịch bản / tài liệu** (`kind: "script"`): `.txt`, `.md`, `.markdown`, `.srt`, `.vtt`, `.fountain`, `.docx`, `.odt`, `.rtf`, `.pdf` *(với `.docx`/`.odt`/`.rtf`/`.pdf`, hệ thống trích văn bản qua `docparse.ExtractTextBoundedContext` và tạo preview tối đa **600 runes** để không làm phình token chat)*.
  - **Ảnh** (`kind: "image"`): `.png`, `.jpg`, `.jpeg`, `.webp`.
- **Lưu trữ an toàn**:
  - Nếu upload base64 → ghi nguyên tử vào `<workspace>/attachments/<timestamp>_<sanitized_name>`.
  - Nếu truyền đường dẫn local → kiểm tra quyền đọc qua `AccessPolicy.ValidateRead` (nằm trong trusted folders, không chạm file nhạy cảm/mã nguồn).
- **Cách Agent định tuyến khi có file đính kèm**:
  - **File kịch bản + đang mở tập Studio trống** (`raw_script_chars == 0`, không có shots): đọc `film-director` → gọi ngay `studio_import_script_file(episode_id, file_path)` (backend đọc thẳng vào `raw_screenplay.txt`, **không nhét toàn văn vào chat**).
  - **File kịch bản + tập Studio đang có dữ liệu**: hỏi người dùng **ghi đè** hay **tạo tập mới** (`studio_episode_create`).
  - **File kịch bản + chưa mở project Studio**: xem preview / parse bằng `studio_import_script_file` (không `episode_id`) → đề xuất cấu hình `Project Config` trọn gói và hỏi xác nhận **1 lượt duy nhất**.
  - **File ảnh** (`.png`/`.jpg`/`.webp`): Agent có thể xem qua `workspace_read_file` (trả `ImageContent` nếu ≤ 5 MiB), đưa vào `/watermark`, `/image` (`reference_images`), `/video` (`start_image`/`end_image`), hoặc import vào `/editor`.

### 2.2. File Skill / Subagent / Reference mới người dùng thêm vào `<data>/agent-customizations/`
Theo [customizations.go](file:///d:/nhathao/project/dezuxkstudio/internal/service/agent/customizations.go):
- **Tự nhận diện ngay** ở phiên/lượt kế tiếp (không cần biên dịch lại app):
  - Skill mới: `skills/<slug>/SKILL.md` (trạng thái manifest: `user_only`).
  - Reference mới cho skill: `skills/<slug>/references/*.md`.
  - Subagent mới: `subagents/<slug>.md` (trạng thái manifest: `user_only`).
  - Shared contract tùy biến: `shared/*.md` (đọc qua `skill_read(name="shared", resource="...")`).
- **Sửa file built-in**: manifest SHA-256 chuyển từ `managed` → `user_modified`, **được giữ nguyên khi app nâng cấp**.
- **Xóa file built-in**: manifest ghi `tombstone`, **không tự hồi sinh** khi khởi động lại (có nút Restore trong UI).
- **Catalog tự cập nhật**: chỉ tên + `description` 1 dòng xuất hiện trong `<skills>` / `<subagents>`; toàn văn chỉ nạp khi Agent gọi `skill_read` hoặc người dùng gõ `/<slug>`.

### 2.3. Tính năng mới (Engine Node) thêm vào mã nguồn `internal/tools/<name>/`
- Đăng ký `engine.Spec` vào `workflow.New(...)` → **tự động xuất hiện ngay** trong khối `<features>` và `workflow_list_specs` mà **không cần sửa 1 dòng code nào trong `internal/service/agent/`**.

---

## 3. Sơ đồ tổng thể vòng đời 1 Request

```mermaid
flowchart TD
    U["Người dùng gửi prompt<br/>(kèm file đính kèm hoặc /slug nếu có)"] --> ATT{"Có file đính kèm?"}
    ATT -->|Có| STG["StageAttachment<br/>(≤32 MiB → workspace/attachments/<br/>hoặc ValidateRead + preview 600 runes)"]
    ATT -->|Không| SL{"Bắt đầu bằng<br/>/&lt;skill-slug&gt;?"}
    STG --> SL

    SL -->|Có & user-invocable| EXP["ExpandSlashInvocation<br/>(chèn &lt;invoked_skill&gt; toàn văn)"]
    SL -->|Không| SYS["System Prompt Tầng 0<br/>policy.md + &lt;application&gt; + &lt;features&gt;<br/>+ &lt;routing&gt; + &lt;skills&gt; + &lt;subagents&gt;"]
    EXP --> SYS

    SYS --> LLM["Agent phân tích ý định & màn hình hiện tại (UIContext)"]
    LLM --> SK["Đọc Skill / Reference / SSOT cần thiết<br/>qua skill_read(...) (lazy-loading)"]
    SK --> DEC{"Tác vụ cần tách<br/>ngữ cảnh / chạy song song?"}
    DEC -->|Có| SUB["subagent_run (tối đa 4 song song)<br/>auto-inject skills:[] + scoped MCP"]
    DEC -->|Không| TOOL["Gọi MCP Tools / workflow_run_node<br/>/ studio_* / editor_* / workspace_*"]
    SUB --> TOOL

    TOOL --> GATE{"Hành động phá hủy<br/>hoặc tốn tiền AI?"}
    GATE -->|"Có & chưa auto-approve"| APP["needs_approval<br/>(Checkpoint 1 / Checkpoint 2 / Approval Card)<br/>Dừng & chờ người dùng Approve"]
    GATE -->|Không hoặc đã approve| EXEC["Thực thi trên Service + SQLite + Disk JSON<br/>(cập nhật UI live qua focus_view / ui_*)"]
    APP -->|Approved| EXEC
    EXEC --> OUT["Guard kiểm tra output (Assistant Mode cấm code)<br/>→ Trả kết quả tóm tắt + đường dẫn output"]
```

---

## 4. 20 Yêu cầu mẫu chi tiết theo từng chức năng & tình huống

---

### Nhóm A — Film Studio (`/studio`): Mẫu 1–8

#### Mẫu 1 — Làm phim ngắn trọn gói từ ý tưởng ngay trong `/studio`
- **Prompt mẫu:** *"Tạo cho tôi 1 tập phim ngắn 45 giây thể loại drama về cuộc gặp lại trong quán cà phê mưa đêm giữa Minh và Lan, tỷ lệ 16:9, thoại tiếng Việt."*
- **Ngữ cảnh:** Đang mở `/studio`, project đã có sẵn provider Text/Image/Video/TTS và FFmpeg.
- **File đọc:** `film-director` → `screenplay-normalize` + `studio-content-contract.md` → `prompt-authoring` + `studio-visual-contract.md` → `visual-qc`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["studio_workflow_plan"] --> B["skill_read: film-director"]
    B --> C["Soạn script + studio_save_script<br/>→ studio_focus_view(stage=script)"]
    C --> D["Tạo @Minh, @Lan, @Cafe_Rain<br/>studio_asset_upsert → focus(assets)"]
    D --> E["Soạn shots (image_prompt/video_prompt)<br/>studio_shots_batch_upsert → focus(storyboard)"]
    E --> F["Checkpoint 1: studio_batch_preflight<br/>→ Chờ duyệt generate_assets + generate_keyframes"]
    F --> G["studio_queue_wait"]
    G --> H["Checkpoint 2: studio_batch_preflight<br/>→ Chờ duyệt generate_videos + generate_tts"]
    H --> I["studio_queue_wait → studio_inspect_shots"]
    I --> J["concat_video → studio_workflow_plan == complete"]
```
- **Kết quả đầu ra:** `script/normalized_script.json`, `script/director_bible.md`, `assets/asset_bible.json` (kèm ảnh 1-sheet), `storyboard/shots.json` (kèm keyframes/videos/TTS), file MP4 hoàn chỉnh đã ghép & hiện trực tiếp trên `/studio`, báo cáo chi phí USD và 4-Gate DoD.

---

#### Mẫu 2 — Kéo-thả file kịch bản `.docx` khi chưa mở project Studio
- **Prompt mẫu:** *(Đính kèm `tap1_kichban.docx`)* *"Đọc file này giúp tôi và chuẩn bị dự án làm phim hoạt hình 3D."*
- **Ngữ cảnh:** Đang ở trang `/` hoặc chưa có project Studio nào đang mở.
- **File đọc:** `film-director` *(chưa đọc sâu `prompt-authoring` cho đến khi user chốt cấu hình)*.
- **Luồng hoạt động:**
```mermaid
flowchart TD
    A["StageAttachment(tap1_kichban.docx)<br/>→ docparse preview 600 runes"] --> B["skill_read: film-director"]
    B --> C["studio_project_list (trống/chưa mở)"]
    C --> D["studio_import_script_file(file_path)<br/>(không truyền episode_id, chỉ inspect)"]
    D --> E["Đề xuất trọn gói Project Config:<br/>title, genre, aspect_ratio, production_mode,<br/>models, resolution, std/pro, language, audio_strategy"]
    E --> F["Hỏi xác nhận người dùng 1 LƯỢT DUY NHẤT"]
```
- **Kết quả đầu ra:** Chưa tạo rác project hay tốn phí AI; trả về bản tóm tắt cấu hình đề xuất rõ ràng để người dùng nhấn xác nhận 1 lần là chạy tiếp `studio_project_create` → import → phân tích.

---

#### Mẫu 3 — Đính kèm kịch bản dài (20 phút, ~250 shots) vào tập Studio trống
- **Prompt mẫu:** *(Đính kèm `ep02_full_20min.pdf`)* *"Phân tích toàn bộ tập 2 này và dựng storyboard đầy đủ."*
- **Ngữ cảnh:** Đang mở `/studio` → Episode 2 trống (`raw_script_chars == 0`).
- **File đọc:** `film-director` → `film-director/references/long-episode-playbook.md` → spawn `script-analyst` *(auto-inject `screenplay-normalize` + `prompt-authoring`)* + `studio-content-contract.md` + `studio-visual-contract.md`.
- **Luồng hoạt động:**
```mermaid
flowchart TD
    A["StageAttachment → studio_import_script_file(ep02, path)"] --> B["studio_workflow_plan<br/>(raw_script_chars >= long_script_chunk_chars)"]
    B --> C["skill_read: film-director + long-episode-playbook.md"]
    C --> D["Phase 0: subagent_run(script-analyst, Mode A)<br/>đọc theo offset_chars, ghi 3 file nhớ ngoài đĩa"]
    D --> E["Smart Checkpoint: trình bày adaptation_plan<br/>& Global @Tags → hỏi user xác nhận 1 LẦN"]
    E --> F["Phase 1: lặp tuần tự Block 1..K<br/>subagent_run(script-analyst, Mode B)<br/>+ Handoff N-1 (<15 dòng)"]
    F --> G["Mỗi block: merge_scenes=true, replace_all=false,<br/>cập nhật continuity_ledger.md"]
```
- **Kết quả đầu ra:** 3 file bộ nhớ ngoài đĩa (`script/adaptation_plan.md`, `script/act_map.md`, `script/continuity_ledger.md`), Global `asset_bible.json` đã khóa `@Tag`, và toàn bộ shots Block 1..K lưu bền vững vào SQLite + `shots.json` mà không làm tràn context chat chính.

---

#### Mẫu 4 — Chuẩn hóa kịch bản YouTube có timestamp / AV 2 cột sang `NormalizedScript`
- **Prompt mẫu:** *"Chuyển bản kịch bản TVC 2 cột này thành các cảnh quay cho Studio, giữ nguyên lời bình tiếng Việt và loại bỏ hết ghi chú `[SFX]`/`[BGM]`."*
- **Ngữ cảnh:** Kịch bản có cột VISUAL / VO kèm tag `[SFX: rain]`, `[BGM: piano]`, xen kẽ host VO và câu thoại diễn viên.
- **File đọc:** `screenplay-normalize` + `shared/studio-content-contract.md` + `screenplay-normalize/references/format-adaptation.md`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["skill_read: screenplay-normalize<br/>+ format-adaptation.md + studio-content-contract.md"] --> B["4-Axis Diagnostic:<br/>Format=AV 2-Column, Audio=Hybrid"]
    B --> C["Áp dụng Hybrid Audio Split:<br/>tách Beat VO (narration_kind)<br/>và Beat thoại (delivery) riêng biệt"]
    C --> D["Cắt beat theo bảng tốc độ tiếng Việt<br/>(2.5–3.0 từ/s, <=85% thời lượng shot)"]
    D --> E["Lọc bỏ [SFX], [BGM], [CUT TO] khỏi spoken text;<br/>giữ nguyên tiếng Việt gốc"]
    E --> F["studio_save_script → studio_focus_view(stage=script)"]
```
- **Kết quả đầu ra:** `NormalizedScript` sạch, không có shot nào vừa có `narration_text` vừa có `dialogues`, không lọt tag âm thanh vào lời TTS, kèm `director_notes` đủ 8 trường và `director_bible.md` được cập nhật.

---

#### Mẫu 5 — Xây dựng Asset Bible 1-Sheet & gộp `@Tag` bị trùng
- **Prompt mẫu:** *"Kiểm tra danh sách nhân vật, bối cảnh trong tập 1; gộp `@AnhMinh` và `@Minh_Chinh` về `@Minh`, rồi viết chuẩn prompt character sheet cho từng người."*
- **Ngữ cảnh:** Episode 1 đã có script và một số asset bị trùng tên tag.
- **File đọc:** `prompt-authoring` + `shared/studio-visual-contract.md`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["studio_episode_get(compact=true)"] --> B["skill_read: prompt-authoring<br/>+ studio-visual-contract.md"]
    B --> C["studio_asset_merge(dry_run=true)<br/>báo cáo số script/shot bị ảnh hưởng"]
    C --> D["studio_asset_merge(dry_run=false)<br/>rewrite @Tag hàng loạt"]
    D --> E["studio_asset_upsert:<br/>Character=character_sheet_1img (mặt + 3 góc không đầu)<br/>Prop=prop_3view | Scene=scene_establishing"]
    E --> F["studio_focus_view(stage=assets, target_ids=[...])"]
```
- **Kết quả đầu ra:** `asset_bible.json` sạch trùng lặp, mọi asset đủ 7 trường `reference_profile` và prompt đúng chuẩn nền xám trung tính, không chữ/watermark; các card được highlight ngay trong tab Assets.

---

#### Mẫu 6 — Viết prompt storyboard cho Kling/Veo/Vidu & dùng `grid_2x2` tiết kiệm chi phí
- **Prompt mẫu:** *"Viết prompt cho cảnh hành động 8 shot này dùng provider Kling chất lượng `pro`, tách riêng `image_prompt`/`video_prompt`, và dùng `grid_2x2` cho 4 góc cận liên tiếp rồi tách ra."*
- **Ngữ cảnh:** Project config đã đặt Kling (`std`/`pro`).
- **File đọc:** `prompt-authoring` + `shared/studio-visual-contract.md` + `prompt-authoring/references/cinematic-rules.md`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["studio_workflow_plan<br/>(check video_provider_id & allowed_durations)"] --> B["skill_read: prompt-authoring<br/>+ cinematic-rules.md"]
    B --> C["Nếu quality != 'pro':<br/>studio_project_update trước"]
    C --> D["studio_shots_batch_upsert:<br/>không edit-trigger verbs, không BGM/subtitle,<br/>4 góc cận → shot_mode='grid_2x2'"]
    D --> E["Sau khi tạo ảnh grid:<br/>studio_grid_split(rows=2, cols=2)"]
    E --> F["studio_version_select chọn từng panel đẹp nhất"]
```
- **Kết quả đầu ra:** Bộ prompt tương thích tự động với packaging `[Subject 1: @Tag]` của Kling, `grid_2x2` được tách thành 4 file panel độc lập lưu đầy đủ lịch sử version (`v1`, `v2`).

---

#### Mẫu 7 — QC song song theo cửa sổ 10–12 shots & sửa lỗi tối ưu chi phí
- **Prompt mẫu:** *"Kiểm tra chất lượng toàn bộ 36 shot video đã render ở tập 1, phát hiện lỗi hình/mất tiếng/logo góc và sửa theo cách rẻ nhất."*
- **Ngữ cảnh:** Tập 1 có 36 video shots đã render xong.
- **File đọc:** `visual-qc` (root) + 3 subagent `visual-reviewer` chạy song song *(auto-inject `visual-qc`, `review-checklist`)*.
- **Luồng hoạt động:**
```mermaid
flowchart TD
    A["studio_episode_get(compact=true, shot_offset/limit)"] --> B["Chia 36 shots → 3 cửa sổ (12 shots/cửa sổ)"]
    B --> C1["visual-reviewer #1 (shots 1..12)<br/>studio_inspect_shots(include_signals=true)"]
    B --> C2["visual-reviewer #2 (shots 13..24)<br/>studio_inspect_shots(include_signals=true)"]
    B --> C3["visual-reviewer #3 (shots 25..36)<br/>studio_inspect_shots(include_signals=true)"]
    C1 & C2 & C3 --> D["Gộp báo cáo text-only (PASS/WARN/FAIL)<br/>(phân biệt BLACK/FREEZE cố ý vs lỗi thật)"]
    D --> E["Áp dụng Repair Ladder (rẻ → đắt):<br/>1. studio_version_select (đổi bản cũ)<br/>2. studio_mask_edit (vá vùng lỗi nhỏ)<br/>3. studio.clean_and_inspect (xóa logo góc)<br/>4. editor trim (hỏng đầu/đuôi)<br/>5. studio_queue_enqueue(shot_ids, force=true)"]
```
- **Kết quả đầu ra:** Bảng tổng hợp PASS/WARN/FAIL toàn bộ 36 shot kèm mốc thời gian anomaly và chi phí `studio_cost_summary`, chỉ tốn tiền render lại đúng những shot không thể vá.

---

#### Mẫu 8 — Khôi phục dự án bị gián đoạn giữa chừng (Crash / Resume)
- **Prompt mẫu:** *"Máy vừa bị tắt đột ngột lúc đang render tập 2. Kiểm tra xem tới đâu rồi và chạy tiếp phần còn thiếu, tuyệt đối đừng ghi đè hoặc render lại các video đang chạy."*
- **Ngữ cảnh:** Tập 2 đang dang dở ở cả storyboard lẫn background queue.
- **File đọc:** `film-director` + `film-director/references/long-episode-playbook.md` (§5 Resume Strategy).
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["studio_workflow_plan(ep02)<br/>xem counts & next_action"] --> B["studio_episode_get(compact=true,<br/>shot_offset=shots-40, shot_limit=40)"]
    B --> C["Đọc cuối act_map.md & continuity_ledger.md"]
    C --> D["studio_queue_list → studio_queue_wait<br/>(không hủy job remote đang chạy)"]
    D --> E["studio_queue_control(action='retry')<br/>chỉ cho các job status=failed"]
    E --> F["Nếu thiếu block: resume Mode B với<br/>merge_scenes=true, replace_all=false"]
```
- **Kết quả đầu ra:** Không mất shot nào, không nhân đôi request tính phí lên remote provider, tiếp tục đúng điểm dừng cuối cùng.

---

### Nhóm B — Video Editor (`/editor`): Mẫu 9–12

#### Mẫu 9 — Đưa tập Studio sang `/editor`, cắt mượt bằng Roll Edit & thêm Keyframe Zoom/Fade
- **Prompt mẫu:** *"Mở tập 1 trong trình dựng video, đẩy điểm cắt giữa shot 3 và shot 4 lùi lại 0.5 giây không đổi tổng thời lượng, rồi làm hiệu ứng zoom chậm và mờ dần vào shot đầu."*
- **Ngữ cảnh:** Tập 1 đã có đủ video/audio/caption.
- **File đọc:** `edit-video`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["skill_read: edit-video"] --> B["editor_open_from_studio(ep01)<br/>(tạo v1 video, v2 captions, a1 audio)"]
    B --> C["editor_get_project → lấy left/right clip_id"]
    C --> D["editor_edit_clip(action='roll_edit',<br/>left_clip_id, right_clip_id, delta_ms=-500)"]
    D --> E["editor_edit_clip(action='set_keyframes',<br/>clip-local time_ms, ease_in_out, scale & opacity)"]
    E --> F["editor_focus_view(playhead_ms=0, select_clip_ids=[...])"]
```
- **Kết quả đầu ra:** Timeline cập nhật trực tiếp trong `/editor` với AI cursor marker, mỗi bước đều ghi vào lịch sử **Undo (`Ctrl+Z`)** phía server.

---

#### Mẫu 10 — Phân tích nhịp nhạc (BPM Beat Detection), cắt B-roll theo beat & Auto-Level `-14 LUFS`
- **Prompt mẫu:** *"Phân tích nhịp bài nhạc nền `bgm.mp3` trên timeline, gắn marker theo từng beat, cắt dàn 6 clip B-roll khớp đúng nhịp nhạc và cân âm lượng giọng đọc về chuẩn YouTube -14 LUFS."*
- **Ngữ cảnh:** Đang mở 1 project standalone trên `/editor`.
- **File đọc:** `edit-video`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["skill_read: edit-video"] --> B["editor_get_project"]
    B --> C["editor_analyze_media(mode='beats',<br/>apply_markers=true)"]
    C --> D["editor_analyze_media(mode='cut_to_beat')"]
    D --> E["editor_analyze_media(mode='auto_level',<br/>target_lufs=-14)"]
    E --> F["editor_get_frame kiểm tra trực quan điểm cắt"]
```
- **Kết quả đầu ra:** Timeline có beat/bar markers, B-roll khớp nhịp nhạc, gain track giọng đọc đạt chuẩn `-14 LUFS` EBU R128.

---

#### Mẫu 11 — Tạo phụ đề tự động STT, chỉnh màu LUT `.cube` & xuất bản dọc 9:16 4K
- **Prompt mẫu:** *"Tạo phụ đề tự động tiếng Việt bằng Whisper local, chỉnh màu phong cách cinematic ấm cho toàn bộ clip V1 bằng LUT `warm_film.cube`, rồi xuất MP4 4K khung dọc 9:16."*
- **Ngữ cảnh:** Project `/editor` đã có track video V1 và thoại A1.
- **File đọc:** `edit-video`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["skill_read: edit-video"] --> B["editor_analyze_media(mode='transcript',<br/>engine='whisper_cpp', apply_captions=true)"]
    B --> C["editor_manage_captions(style colors/position)"]
    C --> D["editor_set_grade(clip_ids=[...],<br/>lut_path='warm_film.cube', exposure/temperature)"]
    D --> E["editor_export(format='mp4_h264', upscale='4k',<br/>aspect_ratio='9:16', loudness_target='youtube')"]
```
- **Kết quả đầu ra:** Phụ đề đồng bộ từng từ, màu áp đồng nhất toàn bộ batch clip (không phá file gốc), video 4K 9:16 render bằng GPU encoder (`NVENC`/`QSV`/`AMF`, fallback `libx264`).

---

#### Mẫu 12 — Tổ chức Media Bin, gắn thẻ cảnh bằng Vision & tìm clip thông minh
- **Prompt mẫu:** *"Import thư mục `D:\Footage\Dalat`, tạo folder `Cảnh đêm` và `Drone`, tự gắn tag cảnh cho các clip rồi tìm giúp tôi clip nào có ánh đèn vàng trong quán."*
- **Ngữ cảnh:** Đang mở `/editor`.
- **File đọc:** `edit-video`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["skill_read: edit-video"] --> B["editor_import_media(folder path)"]
    B --> C["editor_manage_folders(action='add', 'Cảnh đêm'/'Drone')"]
    C --> D["editor_analyze_media(mode='scene_tags')"]
    D --> E["editor_search_and_note_media(save tags/folder)"]
    E --> F["editor_search_and_note_media(query='đèn vàng quán')"]
```
- **Kết quả đầu ra:** Media Bin gọn gàng theo thư mục bền vững, có `notes` và `scene_tags`, trả về đúng danh sách clip khớp yêu cầu.

---

### Nhóm C — Công cụ Media & DAG Templates: Mẫu 13–16

#### Mẫu 13 — Xóa watermark ảnh hàng loạt (`/watermark`)
- **Prompt mẫu:** *"Xóa watermark Gemini cho toàn bộ ảnh trong `D:\Images\Flow`, lưu sang `D:\Images\Clean` và mở thẳng lên màn hình để tôi xem."*
- **Ngữ cảnh:** Thư mục nằm trong trusted folders.
- **File đọc:** **Không cần skill** — đọc `<features>` + `workflow_list_specs` (`tool.watermark_remover`).
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["workflow_list_specs<br/>(kiểm tra params & defaults của tool.watermark_remover)"] --> B["ui_set_fields(feature='tool.watermark_remover',<br/>files=[...], fields={output_dir:'D:\\Images\\Clean', inplace:false})"]
    B --> C{"inplace == true?"}
    C -->|Không| D["ui_trigger_run (chạy ngay, không phá file gốc)"]
    C -->|Có| E["needs_approval → chờ user Approve"]
    D --> F["Hiển thị tiến trình & kết quả live trên /watermark"]
```
- **Kết quả đầu ra:** Ảnh sạch lưu ở `D:\Images\Clean` (file gốc nguyên vẹn), báo cáo tổng số file xử lý / sửa / lỗi.

---

#### Mẫu 14 — Xóa logo góc video & xuất contact sheet kiểm tra (DAG template)
- **Prompt mẫu:** *"Xóa logo góc phải video `clip_05.mp4` rồi xuất contact sheet để tôi kiểm tra xem còn lỗi khung hình đen hay đứng hình không."*
- **Ngữ cảnh:** File `clip_05.mp4` nằm trong trusted workspace.
- **File đọc:** **Không cần skill** (hoặc `visual-qc` nếu đang trong bối cảnh Studio).
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["workflow_list_templates"] --> B["Chọn studio.clean_and_inspect<br/>(tool.video_watermark_remove → tool.video_contact_sheet)"]
    B --> C["workflow_run_graph(clean.video_path='clip_05.mp4',<br/>clean.mode='delogo', inspect.output_dir=...)"]
    C --> D["Trả đường dẫn video sạch + ảnh contact sheet +<br/>danh sách tín hiệu BLACK/FREEZE/CUT"]
```
- **Kết quả đầu ra:** 1 video `.mp4` giữ nguyên âm thanh gốc + bộ ảnh JPEG contact sheet kèm báo cáo tín hiệu máy.

---

#### Mẫu 15 — Lồng tiếng TTS, khớp độ dài video & Lip-Sync nhân vật
- **Prompt mẫu:** *"Lồng lời thoại tiếng Việt 'Chúng ta không còn thời gian nữa!' vào `shot_07.mp4`, nếu âm thanh dài hơn thì giữ nguyên frame cuối, sau đó làm lip-sync nhân vật."*
- **Ngữ cảnh:** Đã cấu hình provider TTS và LipSync.
- **File đọc:** **Không cần skill** — đọc `workflow_list_specs` (`tool.tts_dub_mux`, `tool.lipsync_generate`) và `workflow_list_templates` (`studio.dub_and_master`).
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["workflow_run_node('tool.tts_dub_mux',<br/>overflow_mode='freeze_last_frame')"] --> B{"Đã auto-approve?"}
    B -->|Chưa| C["needs_approval (paid TTS)"]
    B -->|Rồi| D["Audio TTS + MP4 đã mux & ducking"]
    C -->|Approved| D
    D --> E["workflow_run_node('tool.lipsync_generate',<br/>video_path, audio_path) (chờ duyệt paid)"]
    E --> F["media_register_input / trả kết quả"]
```
- **Kết quả đầu ra:** File audio TTS riêng, file MP4 lồng tiếng không cắt cụt thoại, và video đã đồng bộ khẩu hình.

---

#### Mẫu 16 — Tạo ảnh/video/giọng đọc đơn lẻ trực tiếp trên form UI (`/image`, `/video`, `/tts`)
- **Prompt mẫu:** *(Đính kèm `ref_hero.png`)* *"Điền giúp tôi prompt tạo ảnh bìa YouTube neon cyberpunk 16:9 dùng ảnh nhân vật này làm tham chiếu lên tab Tạo ảnh, rồi chạy luôn."*
- **Ngữ cảnh:** Đã cấu hình provider Image.
- **File đọc:** **Không cần skill** — `workflow_list_specs` (`tool.generate_image`).
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["StageAttachment(ref_hero.png) → đường dẫn trusted"] --> B["ui_set_fields(feature='tool.generate_image',<br/>files=[ref_hero.png], fields={prompt:..., aspect_ratio:'16:9'})"]
    B --> C["ui_trigger_run(feature='tool.generate_image')"]
    C --> D["needs_approval (paid AI generation)<br/>hoặc auto-approved nếu bật skipTrustedApproval"]
    D --> E["Render ảnh trực tiếp trên /image & lưu Media Library"]
```
- **Kết quả đầu ra:** Form `/image` hiển thị đầy đủ prompt + ảnh tham chiếu + preview kết quả mới nhất; tài sản tự đăng ký vào Media Library.

---

### Nhóm D — Provider, Workspace & Hệ thống: Mẫu 17–20

#### Mẫu 17 — Cài đặt API key mới, kiểm tra sống/chết & đặt model mặc định + giới hạn worker
- **Prompt mẫu:** *"Đây là API key Gemini của tôi `AIzaSy...`, hãy lưu lại, test giúp tôi, lấy danh sách model mới nhất và đặt làm model mặc định cho tạo ảnh, tối đa 3 worker."*
- **Ngữ cảnh:** Người dùng cung cấp API key trực tiếp trong chat.
- **File đọc:** **Không cần skill** — tuân thủ thẳng rule bảo mật key trong `policy.md` + `tool.provider_*`.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["workflow_run_node('tool.provider_setup',<br/>provider='auto', api_key=...)<br/>(tự scrub key khỏi lịch sử chat!)"] --> B["workflow_run_node('tool.provider_discover_models')"]
    B --> C["workflow_run_node('tool.provider_set_default',<br/>purpose='image', model='...')"]
    C --> D["workflow_run_node('tool.provider_settings',<br/>image_max_workers=3)"]
    D --> E["Báo cáo kết quả test & masked key hint<br/>(KHÔNG bao giờ lặp lại key gốc!)"]
```
- **Kết quả đầu ra:** Key lưu trong OS credential store, lịch sử chat bị che thành `[secret saved]`, model tạo ảnh mặc định & concurrency limit đã áp dụng.

---

#### Mẫu 18 — Tổng hợp ghi chú thô thành Brief Markdown có cấu trúc
- **Prompt mẫu:** *"Đọc toàn bộ file ghi chú trong thư mục `notes/` rồi viết thành 1 bản creative brief hoàn chỉnh lưu vào `briefs/video-ra-mat.md`."*
- **Ngữ cảnh:** Thư mục `notes/` chứa `.txt`, `.md`, `.docx`.
- **File đọc:** `brief-structuring` (hoặc ủy quyền `content-drafter` auto-inject `brief-structuring`).
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["skill_read: brief-structuring"] --> B["workspace_list_files('notes/')"]
    B --> C["workspace_read_file / workspace_read_document<br/>(đọc hết dữ liệu thật, không bịa)"]
    C --> D["Tổng hợp 4 mục chuẩn:<br/>Title & Objective / Key Inputs /<br/>Structured Outline / Open Questions"]
    D --> E["workspace_write_file('briefs/video-ra-mat.md')"]
```
- **Kết quả đầu ra:** File Markdown sạch (không chứa code fence lập trình), giữ nguyên số liệu/trích dẫn đã kiểm chứng, liệt kê rõ các điểm còn mơ hồ cần quyết định.

---

#### Mẫu 19 — Kiểm toán read-only tài liệu, file phụ đề `.srt` & bộ prompt
- **Prompt mẫu:** *"Rà soát giúp tôi toàn bộ file trong `deliverables/` (kịch bản, phụ đề `.srt`, danh sách prompt) xem có lỗi thiếu file tham chiếu, lệch timing hay placeholder `TODO` nào không — chỉ báo cáo, đừng sửa file."*
- **Ngữ cảnh:** Tác vụ kiểm tra không được phép thay đổi dữ liệu.
- **File đọc:** `review-checklist` qua `subagent_run(name="workspace-reviewer")` *(chỉ có quyền đọc)*.
- **Luồng hoạt động:**
```mermaid
flowchart LR
    A["subagent_run('workspace-reviewer')"] --> B["workspace_list_files +<br/>workspace_read_file / workspace_read_document"]
    B --> C["Kiểm tra Completeness / Consistency /<br/>Factuality & Traceability"]
    C --> D["Trả báo cáo 3 nhóm:<br/>Blockers | Improvements | Verified OK<br/>kèm đường dẫn file & dòng cụ thể"]
```
- **Kết quả đầu ra:** Đảm bảo 100% không sửa đổi file (subagent không có write tool); báo cáo chỉ rõ từng lỗi và vị trí chính xác.

---

#### Mẫu 20 — Quản trị hệ thống, kiểm tra FFmpeg, đổi ngôn ngữ & chạy Custom Skill của riêng bạn
- **Prompt mẫu A (Hệ thống):** *"Kiểm tra xem FFmpeg đã cài chưa, nếu thiếu thì tải giúp tôi, kiểm tra bản cập nhật DezuxkStudio mới, đổi giao diện sang dark mode và xuất gói diagnostics."*
- **Prompt mẫu B (Custom Skill):** *"/my-tiktok-hook Viết 5 hook 3 giây mở đầu cho video giới thiệu sản phẩm cà phê cold brew."* *(giả sử người dùng đã tự thêm `<data>/agent-customizations/skills/my-tiktok-hook/SKILL.md`)*.
- **Luồng hoạt động:**
```mermaid
flowchart TD
    subgraph A["Nhánh A: Quản trị hệ thống"]
        A1["binaries_list / binaries_probe('ffmpeg')"] --> A2{"Thiếu?"}
        A2 -->|Có| A3["binaries_download('ffmpeg') → needs_approval"]
        A2 -->|Đủ| A4["system_check_update"]
        A3 --> A4
        A4 --> A5["preferences_update(theme='dark')"]
        A5 --> A6["diagnostics_export"]
    end
    subgraph B["Nhánh B: Custom Skill (/my-tiktok-hook)"]
        B1["ExpandSlashInvocation đọc trực tiếp<br/>&lt;data&gt;/agent-customizations/skills/my-tiktok-hook/SKILL.md"] --> B2["Chèn &lt;invoked_skill name='my-tiktok-hook'&gt;"]
        B2 --> B3["Thực thi đúng quy tắc custom skill<br/>(không cần build lại app)"]
    end
```
- **Kết quả đầu ra:** Trạng thái FFmpeg/update thực tế (luôn kiểm tra lại từ tool theo rule freshness), giao diện đổi sang Dark Mode, file bundle diagnostics xuất thành công; hoặc 5 câu hook đúng chuẩn skill tùy biến riêng của bạn.

---

## 5. Ma trận Approval & Kiểm soát chi phí

| Loại hành động | Mặc định (`auto_approve_batches = false`) | Khi bật auto-approve trong trusted folders | Trong Subagent (`subagent_run`) |
| :--- | :---: | :---: | :---: |
| Đọc file, kiểm tra readiness, `studio_workflow_plan`, `studio_inspect_shots`, `skip_vision: true` | **Chạy ngay** | Chạy ngay | Chạy ngay |
| Ghi file text trong trusted folders, `studio_save_script`, `studio_asset_upsert`, `studio_shots_batch_upsert` *(không `replace_all`)* | **Chạy ngay** | Chạy ngay | Chạy ngay *(nếu subagent có tool)* |
| `generate_assets`, `generate_keyframes` | **Chờ duyệt (`checkpoint_1_visuals`)** | Chạy tự động | **Bị chặn** (`approval_blocked_in_subagent`) |
| `generate_videos`, `generate_tts`, `tts_dub_mux`, `lipsync` | **Chờ duyệt (`checkpoint_2_production`)** | Chạy tự động | **Bị chặn** (`approval_blocked_in_subagent`) |
| Node trả phí đơn lẻ (`tool.generate_*`, `tool.mask_edit`, `tool.qc_review` có Vision, `editor_analyze` `scene_tags`/cloud STT) | **Chờ duyệt** | Chạy tự động | **Bị chặn** |
| Xóa file/asset/project, `replace_all: true`, `inplace: true`, `tool.provider_delete`, `binaries_download`, `studio_pricing_upsert` | **Luôn chờ duyệt** | **Luôn chờ duyệt** *(với `provider_delete`, `media_delete`, `studio_project_delete`, `binaries_download`, `studio_pricing_upsert`, `inplace`)* | **Bị chặn** |
