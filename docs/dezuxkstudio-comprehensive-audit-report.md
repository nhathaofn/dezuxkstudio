# DezuxkStudio — Báo cáo rà soát đã đối chiếu

Báo cáo đã hiệu đính cho commit `12294a06b5dc687906b315e0ca9d3aaea4d53f15` trên nhánh `feat/video-editor-editroom`. Các số dòng bên dưới trỏ tới [bản gốc](dezuxkstudio-comprehensive-audit-report.original.md). Không thay đổi mã ứng dụng.

[Kế hoạch sửa và kiểm thử](PLAN.md) · [Danh mục đối chiếu](#danh-muc)

## 1. Kết luận cho người sử dụng

**Ưu tiên đầu tiên là sửa luồng tạo video đồng bộ.** Trong thử nghiệm nội bộ, ứng dụng báo thành công dù tệp video rỗng. Trong lúc chờ sửa, hãy kiểm tra kích thước và phát thử video trước khi sử dụng kết quả. Đây là thử nghiệm với dữ liệu giả lập, chưa có căn cứ khẳng định người dùng đã bị tính phí hoặc mất tiền.

Báo cáo gốc xác định đúng phiên bản mã, số tệp Go (459), TypeScript/TSX (252) và các số đo chính. Hai báo cáo hiệu năng lưu trên máy ghi nhận commit `12294a0`, `dirty=false`. Khi đối chiếu, chính tệp báo cáo gốc chưa được Git theo dõi. Trạng thái sạch chỉ đúng ở thời điểm đo.

| Mục gốc | Kết luận hiệu đính | Ưu tiên đề xuất |
| --- | --- | --- |
| P0-1, dòng 187–191 | Tái hiện tệp rỗng và tồn dư tệp tạm trong 10 ca tải video qua URL | P0, chặn phát hành luồng này |
| P0-2, dòng 193–199 | Có rủi ro mất tiếng khi thiếu clip audio. Hai thao tác phổ biến đã yêu cầu tạo audio liên kết | P1, kiểm thử theo đường nhập |
| P0-3, dòng 201–205 | Có rủi ro khi xóa trong lúc tạo cache. Chưa tái hiện mất dữ liệu hoặc ghi đè dự án mới | P1, nâng P0 nếu tái hiện mất dữ liệu |
| P0-4, dòng 207–211 | Có thể ghi lại metadata cũ khi hai thao tác xen kẽ | P1, kiểm thử thứ tự ghi |
| P0-5, dòng 213–220 | Đo được đỉnh bộ nhớ của WebView2. Chưa xác định nguyên nhân theo từng vùng nhớ hoặc tình trạng quá tải | P2, đo trong Editor |
| P0-6, dòng 222–225 | Có đăng ký cập nhật theo đồng hồ. Chưa đếm số lần React cập nhật thực tế | P2, đo bằng React Profiler |
| P1-10, dòng 251 | Giá trị chế độ do hàng đợi tạo không nằm trong tập giá trị bộ xử lý chấp nhận | P1, thêm test xuyên suốt |

**Quy tắc đếm.** Bảng gốc ghi 30 nhóm P1 nhưng phần chi tiết chỉ đánh số P1-1 đến P1-21. Mỗi mục có thể gộp nhiều vấn đề. P2 và P3 chưa có mã riêng tương ứng với 22 và 12 phát hiện. Không cộng các con số này thành tổng lỗi. Ưu tiên trong bảng trên chỉ áp dụng cho các mục đã đối chiếu, không loại trừ rủi ro khác.

### Phạm vi chức năng

**DezuxkStudio** là ứng dụng desktop Windows (Go `1.27.5` + Wails v2 / WebView2 + React `18.3` / TypeScript / Zustand / Vite `8.4.5` / SQLite WAL) kiêm chế độ headless core server (`--mode server`), tích hợp 6 phân hệ nghiệp vụ lớn:
1. **Standalone Video Editor (`/editor`)**: chỉnh sửa phi tuyến đa track, WebGL2 compositor, Web Audio, undo/redo chia khối, journal delta, cache proxy/waveform/filmstrip, beat DSP, Whisper/Cloud STT, xuất FFmpeg đa định dạng.
2. **ArcReel Film Studio (`/studio`)**: quy trình làm phim AI 5 giai đoạn (Script → Assets → Storyboard → Video Shots → Export), hàng đợi bất đồng bộ, QC, version selector, sổ cái chi phí (`studio_cost_ledger`).
3. **AI Agent Subsystem (`AgentDrawer` + In-Process MCP Server)**: kết nối Codex app-server, Claude Code CLI, Antigravity ACP; hệ thống phê duyệt (Approvals), Skills/Subagents tùy biến và điều phối công cụ thống nhất qua `engine.Registry`.
4. **MediaGen & Media Library**: tạo Ảnh / Video / TTS / STT / LipSync qua 10+ giao thức nhà cung cấp AI, quản lý tài sản media, signed download/preview tickets và staging GC.
5. **Watermark Removal**: tách thủy vân ảnh (ROI pool 4K/8K, ghi nguyên tử `fsutil.WriteAtomic`) và video (`delogo`/`crop`).
6. **Core Infrastructure**: `realtime.Hub` WebSocket JSON-RPC (`dezuxk.v1`, `editor_delta=2`), `resources.App` điều phối tải CPU/RAM/GPU Windows, `proc` Windows Job Object, `secrets` DPAPI/keyring, `binaries` & `agentcli` tự quản lý công cụ ngoài.

## 2. Kiểm chứng những điểm có ảnh hưởng lớn

### 2.1. Tạo video đồng bộ

Đã chạy lại [TestVideoGenerationAllProtocols](../internal/service/mediagen/service_test.go#L358) bằng `go test -overlay` trong thư mục tạm, thêm phép đo kích thước tệp trên đĩa ngay sau `GenerateVideo`. Máy chủ HTTP giả lập trả dữ liệu 12 byte. Mười ca tải qua URL cho kết quả 0 byte và để lại 10 tệp tạm tổng cộng 120 byte. Ca Gemini Vertex trả dữ liệu trực tiếp giữ đủ 12 byte. Test gốc chỉ kiểm tra lỗi, thời lượng và đường dẫn ở bước này nên vẫn đạt. Đây là 11 ca kiểm thử, không phải thống kê tỷ lệ lỗi của người dùng.

[Luồng đồng bộ](../internal/service/mediagen/video.go#L246) chuyển riêng `doneOut.data` vào [hàm ghi](../internal/service/mediagen/media_io.go#L188), làm mất đường dẫn tệp tạm. [Luồng poll](../internal/service/mediagen/video.go#L155) chuyển cả đường dẫn và dữ liệu. [Worker Studio](../internal/service/studio/queue_worker.go#L412) có sử dụng luồng poll nên không thể quy lỗi cho mọi job Studio.

**Tiêu chí sửa** — Dùng chung cách lưu của luồng poll, từ chối đầu ra rỗng và kiểm tra nội dung tệp đúng từng byte cùng việc dọn tệp tạm trên cả đường thành công và thất bại.

### 2.2. Âm thanh

[Timeline](../frontend/src/features/editor/components/TimelinePanel.tsx#L648) và [Media Library](../frontend/src/features/editor/components/MediaLibraryPanel.tsx#L171) đặt `linked_audio` khi video có `has_audio`. [Backend](../internal/domain/editor/operations.go#L576) có nhánh tạo clip âm thanh liên kết. [Preview](../frontend/src/features/editor/core/timelineMath.ts#L134) và [Export](../internal/tools/editor/export_node.go#L1189) thu âm thanh từ track audio.

Cần thử video có tiếng khi kéo thả, thêm từ thư viện, nhập tài liệu cũ và tạo bằng API không kèm audio liên kết. Kiểm tra cả trường hợp cố ý mute, detach, xóa audio hoặc solo track khác. Tự phát thêm âm thanh nhúng có thể gây tiếng đôi hoặc khôi phục phần người dùng chủ động tắt.

### 2.3. Xóa và cập nhật dự án

[DeleteProject](../internal/service/editor/service.go#L531) khóa theo dự án, xóa thư mục trước khi xóa bản ghi SQLite. Chưa thấy bước chờ worker cache hoàn tất tại đây. Tuy nhiên [checkpoint](../internal/service/editor/journal.go#L127) đọc nhật ký tại đường dẫn khi timer chạy, dừng nếu thiếu nhật ký và kiểm tra khi phát lại. Timer không giữ sẵn nội dung tài liệu cũ để tự động ghi đè dự án mới. Cần kiểm thử khi file bị giữ, xóa thất bại, tạo lại cùng tên và mở lại sau sự cố. Không đảo thứ tự xóa SQLite nếu chưa có phương án khôi phục.

[ApplyOperations](../internal/service/editor/service.go#L969), [stepHistory](../internal/service/editor/service.go#L1158) và [ImportMedia](../internal/service/editor/service.go#L1273) có thể dùng bản ghi đọc trước khóa. [Upsert](../internal/storage/sqlite/editor_repo.go#L126) ghi cả tiêu đề và đường dẫn export. Cần thử đổi tên hoặc hoàn tất export giữa hai lần lấy khóa. Giới hạn kết luận ở trường có thể bị ghi cũ. Ví dụ ApplyOperations tính lại chiều rộng, chiều cao, FPS và thời lượng ngay trước khi ghi.

### 2.4. Preview và bảng thuộc tính

Bài đo dùng nguồn H.264 1080p phát lặp và một phụ đề. 4K là kích thước đích. [Bộ đo](../frontend/scripts/build-preview-benchmark.mjs) không chạy toàn bộ giao diện, video pool và thanh thuộc tính. [Vòng phát thật](../frontend/src/features/editor/components/usePreviewPlayback.ts#L67) có thể hạ độ phân giải. Không thể suy ra ứng dụng luôn vẽ 4K, mức MSAA thực, số byte GPU từng texture hoặc phần trăm bộ nhớ tiết kiệm được chỉ bằng số đo cả tiến trình.

[SingleClipInspector](../frontend/src/features/editor/components/SingleClipInspector.tsx#L76) và [PreviewCanvasGizmo](../frontend/src/features/editor/components/PreviewCanvasGizmo.tsx#L57) theo dõi thời gian. Số dòng mã không cho biết số phần tử giao diện cập nhật. Đo số lần commit React và thời gian mỗi lần ở cùng cảnh khi có và không chọn clip, có và không có keyframe.

### 2.5. Xóa watermark hàng loạt

[Hàng đợi](../internal/service/studio/queue_enqueue_phase2.go#L185) gán `auto`, [worker](../internal/service/studio/queue_worker.go#L222) chuyển đầu vào cho node. [Hàm dựng bộ lọc](../internal/tools/watermark/video_node.go#L368) chỉ mặc định sang `delogo` nếu chuỗi rỗng và chỉ chấp nhận `delogo` hoặc `crop`. Cần kiểm tra cả thông số vùng xóa. Chưa đo tỷ lệ thất bại trên toàn bộ job thực tế.

## 3. Hiệu năng và độ tin cậy

### 3.1. Phạm vi bằng chứng

Đã đọc hai tệp report.json của full và soak trên máy cùng các mốc v2 tương ứng. Mốc cũ ghi commit `c0a7d52` với `dirty=true`, do đó có thể đã chứa mã chưa commit của bản mới. Chỉ dùng để so sánh hai lần chạy, không quy chênh lệch cho riêng commit. Các số liệu CI, race, microbenchmark, SQLite, phân tích gói và kiểm kê mã thừa trong bản lưu là kết quả được bản gốc báo cáo. Lần đối chiếu này chưa chạy lại từng phép thử đó.

**Sửa dòng 131, 285 và 323.** Đo bằng overlay tạm dùng [mẫu dự án](../internal/service/editor/performance_test.go#L13), sửa tên clip cuối thành `0`, tăng revision, đo JSON và nhật ký sau lần lưu đầu tiên.

| Clip | JSON (byte) | Nhật ký (byte) |
| ---: | ---: | ---: |
| 1.000 | 116.010 | 12.173 |
| 5.000 | 588.010 | 13.765 |
| 10.000 | 1.178.010 | 18.479 |
| 50.000 | 5.978.010 | 15.235 |

Mẫu lớn nhất vẫn dưới [8.388.608 byte](../internal/service/editor/persistence.go#L18). Kích thước phụ thuộc nội dung clip. Bài đo chủ động xóa cache trước khi đọc nên thời gian đọc không chứng minh cache bị vô hiệu hóa do dung lượng. Nhật ký lưu đĩa và delta đồng bộ qua mạng là hai cơ chế khác nhau.

### 3.2 Đối chiếu `task perf:full` với Baseline (`v2-full-15.json`)

Báo cáo thô lưu tại `%LOCALAPPDATA%\DezuxkStudio\performance\20261223-105131-w9ul6v88\report.json` (thời lượng 1m 15s, **0 cảnh báo**):

| Chỉ số | Baseline (`v2-full-15`) | Thực đo (`12294a0`) | Chênh lệch | Đánh giá |
| :--- | ---: | ---: | ---: | :--- |
| `libx265.roundtrip_s` (4K HEVC 2s) | 2,131 s | 1,770 s | **-16,94%** | Thời gian thấp hơn, chưa xác định nguyên nhân |
| `libx264.roundtrip_s` (1080p H.264 2s) | 0,317 s | 0,281 s | **-11,44%** | Ổn định |
| `1000.open_ms` / `1000.save_ms` | 7,91 / 5,27 ms | 7,29 / 4,64 ms | -7,78% / -12,02% | Đạt tốt |
| `5000.open_ms` / `5000.save_ms` | 15,71 / 8,78 ms | 13,55 / 9,22 ms | -13,75% / +4,94% | Đạt tốt |
| `10000.open_ms` / `10000.save_ms` | 25,76 / 13,16 ms | 20,95 / 14,19 ms | -18,66% / +7,87% | `save_ms` bắt đầu chịu chi phí đọc lại `project.json` + delta |
| `50000.open_ms` / `50000.save_ms` | 94,16 / 55,57 ms | 88,04 / 55,16 ms | -6,50% / -0,74% | Vẫn dưới 8 MiB và có nhật ký |
| `watermark.detect_ms` | 137,98 ms | 132,33 ms | -4,10% | Ổn định |
| `effects.test_s` (Phase 2/3 Matrix) | 3,10 s | 2,89 s | -6,77% | Ổn định |
| `websocket.test_s` | 0,60 s | 0,55 s | -8,33% | Ổn định |
| `10000.timeline500_ms` (500 truy vấn) | 0,297 ms | 0,278 ms | -6,40% | Chỉ đo truy vấn chỉ mục |
| **WebView2 720p** FPS / p95 | 99,99 / 10,2 ms | 99,99 / 10,2 ms | 0,0% | Gần tần số quét 100 Hz; drop 0% |
| **WebView2 720p** VRAM / Private RAM | 217,27 / 458,06 MiB | 212,57 / 455,49 MiB | -2,16% / -0,56% | GPU peak 24,67% (+5,93%) |
| **WebView2 1080p** (+FFmpeg) FPS / p95 | 99,99 / 10,2 ms | 99,99 / 10,2 ms | 0,0% | Drop 0%; **CPU peak 55% (+25,0%)** |
| **WebView2 1080p** VRAM / Private RAM | 329,32 / 575,53 MiB | 312,45 / 568,21 MiB | -5,12% / -1,27% | GPU peak 29,07% |
| **WebView2 4K (3840×2160)** FPS / p95 | 99,99 / 10,2 ms | 99,99 / 10,2 ms | 0,0% | Drop 0%; **GPU peak 35,75% (+10,14%)** |
| **WebView2 4K** VRAM / Private RAM | **789,31 / 1.248,49 MiB** | **789,28 / 1.239,17 MiB** | 0,0% / -0,75% | Đỉnh lấy mẫu trên WebView2, xem mục 2.4 |

### 3.3 Đối chiếu `task perf:soak -- --seconds 60` với Baseline (`v2-soak-60.json`)

Báo cáo thô lưu tại `%LOCALAPPDATA%\DezuxkStudio\performance\20261223-105254-gc5uamvg\report.json` (1m 24s, **0 cảnh báo**):
- **FPS / p95 / Drop:** `99,99 fps` / `10,2 ms` / `0,0%` drop trên 1.796 khung hình video & 5.800 khung rAF.
- **VRAM ổn định:** đỉnh lúc khởi tạo `329,32 MiB` (t = 2,38s), sau đó duy trì ổn định `229,3–254,7 MiB` suốt 60 giây (21 mẫu).
- **Private RAM ổn định:** đỉnh `584,01 MiB` (t = 5,14s), hạ về `454,7–488,0 MiB` trong 45 giây cuối; `1920.growthMiB = -12,38 MiB` (so với baseline `-3,72 MiB`), không thấy xu hướng tăng trong phép đo ngắn trong vòng lặp `webglCompositor.ts` cô lập.
- **Lỗi công cụ đo phát hiện trong [performance.py](../scripts/performance.py#L131-L135):** do tính `100*(value/old - 1)` cho chỉ số có dấu `growthMiB`, khi thay đổi từ `-3,72` xuống `-12,38 MiB`, báo cáo ghi `changes_percent: +232.8%` gây hiểu nhầm.

**Giới hạn** — CPU và RAM phần trăm thuộc toàn máy. Private RAM là tổng bộ nhớ riêng của các tiến trình WebView2 được chọn. VRAM là giá trị cao nhất quan sát được ở tiến trình GPU. Không cộng hai đại lượng để suy ra tổng RAM vật lý. [Cách đo](../scripts/benchmark-webview2.ps1) và [quy tắc cảnh báo](../scripts/performance.py) không bao phủ mọi chỉ số. Mức thay đổi của growthMiB so với mốc là −8,66 MiB. Chưa có kết quả chạy liên tục 4–8 giờ. Các bài đo đề xuất ở dòng 359–366 đã được đưa vào PLAN.

<a id="danh-muc"></a>

## 4. Danh mục đối chiếu với kế hoạch

Có **67 đầu việc** gồm 1 mục P0, 34 mục P1, 25 mục P2, 7 mục P3. Đây là số việc kiểm tra và sửa dự kiến. Một việc có thể bao gồm nhiều tình huống hoặc kết thúc với kết luận hành vi hiện tại đã đúng. Không dùng tổng này làm số lỗi đã xác nhận.

Mã P0 và P1 trong cột nguồn dùng để tra cứu bản lưu. Cột ưu tiên phản ánh đánh giá hiện tại. L là số dòng trong bản lưu. Bấm vào mã việc để mở đúng ca kiểm thử trong PLAN.

- **Tái hiện** nghĩa là đã quan sát kết quả sai trong thử nghiệm có kiểm soát.
- **Có căn cứ** nghĩa là mã nguồn cho thấy đường xử lý liên quan. Phạm vi tác động thực tế cần thử thêm.
- **Đã đo** chỉ xác nhận đại lượng đo. Khi mới đo một phần, cần đo tiếp trên toàn ứng dụng trước khi kết luận nguyên nhân.
- **Cần xác minh** là nhận định từ bản lưu, chưa được kiểm tra độc lập đầy đủ.

### Đợt 0 — Bảo toàn dữ liệu và kiểm tra đầu ra

| Mã | Ưu tiên | Vấn đề cần xử lý | Bằng chứng | Nguồn |
|---|---|---|---|---|
| <a id="dz-001"></a>[DZ-001](PLAN.md#dz-001) | P0 | Video đồng bộ trả tệp rỗng và bỏ lại tệp tạm | Tái hiện | [P0-1 · L187](dezuxkstudio-comprehensive-audit-report.original.md#L187) |
| <a id="dz-002"></a>[DZ-002](PLAN.md#dz-002) | P1 | Clip không liên kết audio có thể mất tiếng | Có căn cứ | [P0-2 · L193](dezuxkstudio-comprehensive-audit-report.original.md#L193) |
| <a id="dz-003"></a>[DZ-003](PLAN.md#dz-003) | P1 | Xóa dự án khi còn worker và nhật ký chờ ghi | Có căn cứ | [P0-3 · L201](dezuxkstudio-comprehensive-audit-report.original.md#L201) |
| <a id="dz-004"></a>[DZ-004](PLAN.md#dz-004) | P1 | Thông tin dự án có thể bị ghi bằng bản cũ | Có căn cứ | [P0-4 · L207](dezuxkstudio-comprehensive-audit-report.original.md#L207) |
| <a id="dz-005"></a>[DZ-005](PLAN.md#dz-005) | P1 | Trích xuất tài sản tập mới ảnh hưởng tập cũ hoặc chọn sai bản sạch | Cần xác minh | [P1-13 · L254](dezuxkstudio-comprehensive-audit-report.original.md#L254) |
| <a id="dz-006"></a>[DZ-006](PLAN.md#dz-006) | P1 | Xóa dự án Studio có thể để lại dữ liệu lệch | Cần xác minh | [L287](dezuxkstudio-comprehensive-audit-report.original.md#L287) |
| <a id="dz-007"></a>[DZ-007](PLAN.md#dz-007) | P1 | Cập nhật nhiều bí mật có nguy cơ mất giá trị cũ | Cần xác minh | [L287](dezuxkstudio-comprehensive-audit-report.original.md#L287) |
| <a id="dz-008"></a>[DZ-008](PLAN.md#dz-008) | P2 | Chênh lệch bộ nhớ có dấu dễ gây hiểu nhầm | Đã đo | [L149](dezuxkstudio-comprehensive-audit-report.original.md#L149) |

### Đợt 1 — Quyền truy cập, tiến trình và đồng bộ

| Mã | Ưu tiên | Vấn đề cần xử lý | Bằng chứng | Nguồn |
|---|---|---|---|---|
| <a id="dz-009"></a>[DZ-009](PLAN.md#dz-009) | P1 | Chính sách kết nối ra ngoài chưa nhất quán | Cần xác minh | [P1-1 · L234](dezuxkstudio-comprehensive-audit-report.original.md#L234) |
| <a id="dz-010"></a>[DZ-010](PLAN.md#dz-010) | P1 | Đường dẫn trống có thể trở thành thư mục làm việc | Cần xác minh | [P1-2 · L235](dezuxkstudio-comprehensive-audit-report.original.md#L235) |
| <a id="dz-011"></a>[DZ-011](PLAN.md#dz-011) | P1 | Vòng đời và phạm vi vé tải, xem trước và cache | Cần xác minh | [P1-3 · L236](dezuxkstudio-comprehensive-audit-report.original.md#L236) |
| <a id="dz-012"></a>[DZ-012](PLAN.md#dz-012) | P1 | Quyền quản trị Agent và thông tin máy chủ | Cần xác minh | [P1-4 · L237](dezuxkstudio-comprehensive-audit-report.original.md#L237) |
| <a id="dz-013"></a>[DZ-013](PLAN.md#dz-013) | P1 | Thu hồi quyền thư mục, ký URL và I/O Editor, LipSync | Cần xác minh | [P1-4 · L237](dezuxkstudio-comprehensive-audit-report.original.md#L237) |
| <a id="dz-014"></a>[DZ-014](PLAN.md#dz-014) | P1 | Che dữ liệu nhạy cảm và quyền lưu trữ | Cần xác minh | [P1-5 · L238](dezuxkstudio-comprehensive-audit-report.original.md#L238) |
| <a id="dz-015"></a>[DZ-015](PLAN.md#dz-015) | P1 | Upload chậm, phát proxy và dọn staging đồng thời | Cần xác minh | [P1-6 · L239](dezuxkstudio-comprehensive-audit-report.original.md#L239) |
| <a id="dz-016"></a>[DZ-016](PLAN.md#dz-016) | P1 | Tiến trình ACP có thể sống sau ứng dụng | Cần xác minh | [P1-7 · L244](dezuxkstudio-comprehensive-audit-report.original.md#L244) |
| <a id="dz-017"></a>[DZ-017](PLAN.md#dz-017) | P1 | Đóng ACP và khởi tạo Codex đồng thời | Cần xác minh | [P1-8 · L245](dezuxkstudio-comprehensive-audit-report.original.md#L245) |
| <a id="dz-018"></a>[DZ-018](PLAN.md#dz-018) | P1 | Đăng nhập tương tác và tự kiểm tra provider khi đóng | Cần xác minh | [P1-8 · L245](dezuxkstudio-comprehensive-audit-report.original.md#L245) |
| <a id="dz-019"></a>[DZ-019](PLAN.md#dz-019) | P1 | Hàng đợi chặn tác vụ đủ tài nguyên | Cần xác minh | [P1-9 · L246](dezuxkstudio-comprehensive-audit-report.original.md#L246) |
| <a id="dz-020"></a>[DZ-020](PLAN.md#dz-020) | P1 | Phê duyệt không có hiệu lực hoặc còn treo | Cần xác minh | [P1-12 · L253](dezuxkstudio-comprehensive-audit-report.original.md#L253) |
| <a id="dz-021"></a>[DZ-021](PLAN.md#dz-021) | P1 | Quy tắc kiểm tra đầu vào và thời gian chờ không đồng nhất | Cần xác minh | [P1-14 · L255](dezuxkstudio-comprehensive-audit-report.original.md#L255) |
| <a id="dz-022"></a>[DZ-022](PLAN.md#dz-022) | P1 | Kết nối lại có thể giữ timer và yêu cầu cũ | Cần xác minh | [P1-18 · L263](dezuxkstudio-comprehensive-audit-report.original.md#L263) |
| <a id="dz-023"></a>[DZ-023](PLAN.md#dz-023) | P1 | Lệch ID, has_audio và thao tác khi xung đột | Cần xác minh | [P1-20 · L265](dezuxkstudio-comprehensive-audit-report.original.md#L265) |

### Đợt 2 — Nghiệp vụ Studio, Editor và xuất video

| Mã | Ưu tiên | Vấn đề cần xử lý | Bằng chứng | Nguồn |
|---|---|---|---|---|
| <a id="dz-024"></a>[DZ-024](PLAN.md#dz-024) | P1 | Hàng đợi watermark gửi auto ngoài tập chế độ hợp lệ | Có căn cứ | [P1-10 · L251](dezuxkstudio-comprehensive-audit-report.original.md#L251) |
| <a id="dz-025"></a>[DZ-025](PLAN.md#dz-025) | P1 | Ghép TTS có thể chọn sai luồng âm thanh | Cần xác minh | [P1-11 · L252](dezuxkstudio-comprehensive-audit-report.original.md#L252) |
| <a id="dz-026"></a>[DZ-026](PLAN.md#dz-026) | P1 | WaitForQueue và chi phí TTS, dub, LipSync | Cần xác minh | [P1-13 · L254](dezuxkstudio-comprehensive-audit-report.original.md#L254) |
| <a id="dz-027"></a>[DZ-027](PLAN.md#dz-027) | P1 | Đường dẫn ASS, LUT và tỷ lệ nguồn | Cần xác minh | [P1-15 · L256](dezuxkstudio-comprehensive-audit-report.original.md#L256) |
| <a id="dz-028"></a>[DZ-028](PLAN.md#dz-028) | P1 | Chọn encoder, probe lỗi và hủy export | Cần xác minh | [P1-15 · L256](dezuxkstudio-comprehensive-audit-report.original.md#L256) |
| <a id="dz-029"></a>[DZ-029](PLAN.md#dz-029) | P1 | Chuyển cảnh, freeze và đoạn cắt rất ngắn | Cần xác minh | [P1-15 · L256](dezuxkstudio-comprehensive-audit-report.original.md#L256) |
| <a id="dz-030"></a>[DZ-030](PLAN.md#dz-030) | P1 | Split, trim, roll, overwrite và phụ đề ripple | Cần xác minh | [P1-16 · L257](dezuxkstudio-comprehensive-audit-report.original.md#L257) |
| <a id="dz-031"></a>[DZ-031](PLAN.md#dz-031) | P1 | Kết quả phân tích có thể mất khi đang chỉnh sửa | Cần xác minh | [P1-16 · L257](dezuxkstudio-comprehensive-audit-report.original.md#L257) |
| <a id="dz-032"></a>[DZ-032](PLAN.md#dz-032) | P1 | Chuyển cảnh, đồng hồ phát và chất lượng tự động | Cần xác minh | [P1-19 · L264](dezuxkstudio-comprehensive-audit-report.original.md#L264) |
| <a id="dz-033"></a>[DZ-033](PLAN.md#dz-033) | P1 | Mất WebGL, URL hết hạn và bộ nhớ giải mã | Cần xác minh | [P1-19 · L264](dezuxkstudio-comprehensive-audit-report.original.md#L264) |
| <a id="dz-034"></a>[DZ-034](PLAN.md#dz-034) | P1 | Danh sách ảo, ảnh ký URL và trạng thái Studio | Cần xác minh | [P1-21 · L266](dezuxkstudio-comprehensive-audit-report.original.md#L266) |
| <a id="dz-035"></a>[DZ-035](PLAN.md#dz-035) | P1 | Chọn file, thông số video và trạng thái Agent | Cần xác minh | [P1-21 · L266](dezuxkstudio-comprehensive-audit-report.original.md#L266) |

### Đợt 3 — Hiệu năng, độ bền và giao diện

| Mã | Ưu tiên | Vấn đề cần xử lý | Bằng chứng | Nguồn |
|---|---|---|---|---|
| <a id="dz-036"></a>[DZ-036](PLAN.md#dz-036) | P1 | Dung lượng tải ban đầu, số RPC và thời gian kết nối | Cần xác minh | [P1-17 · L262](dezuxkstudio-comprehensive-audit-report.original.md#L262) |
| <a id="dz-037"></a>[DZ-037](PLAN.md#dz-037) | P2 | Bộ nhớ khi xem trước 4K và nhiều lớp | Đã đo một phần | [P0-5 · L213](dezuxkstudio-comprehensive-audit-report.original.md#L213) |
| <a id="dz-038"></a>[DZ-038](PLAN.md#dz-038) | P2 | Cập nhật Inspector và Gizmo khi phát | Có căn cứ | [P0-6 · L222](dezuxkstudio-comprehensive-audit-report.original.md#L222) |
| <a id="dz-039"></a>[DZ-039](PLAN.md#dz-039) | P2 | Chi phí giải mã các đoạn cuối video dài | Cần xác minh | [P1-15 · L256](dezuxkstudio-comprehensive-audit-report.original.md#L256) |
| <a id="dz-040"></a>[DZ-040](PLAN.md#dz-040) | P2 | Kéo clip và quét chọn gây tính lại bố cục | Cần xác minh | [P1-20 · L265](dezuxkstudio-comprehensive-audit-report.original.md#L265) |
| <a id="dz-041"></a>[DZ-041](PLAN.md#dz-041) | P2 | Chi phí truy vấn sổ cái, phê duyệt, chat và tìm media | Cần xác minh | [L273](dezuxkstudio-comprehensive-audit-report.original.md#L273) |
| <a id="dz-042"></a>[DZ-042](PLAN.md#dz-042) | P2 | WAL, khóa ghi, liên kết mồ côi và JSON hỏng | Cần xác minh | [L274](dezuxkstudio-comprehensive-audit-report.original.md#L274) |
| <a id="dz-043"></a>[DZ-043](PLAN.md#dz-043) | P2 | Timeout, HTTP/2 và HTTP client dự phòng | Cần xác minh | [L277](dezuxkstudio-comprehensive-audit-report.original.md#L277) |
| <a id="dz-044"></a>[DZ-044](PLAN.md#dz-044) | P2 | Ghi keyring nhiều phần và chuyển đổi kho bí mật | Cần xác minh | [L278](dezuxkstudio-comprehensive-audit-report.original.md#L278) |
| <a id="dz-045"></a>[DZ-045](PLAN.md#dz-045) | P2 | PDF nhiều font và bảng CMap lớn | Cần xác minh | [L278](dezuxkstudio-comprehensive-audit-report.original.md#L278) |
| <a id="dz-046"></a>[DZ-046](PLAN.md#dz-046) | P2 | Log, xoay tệp, giới hạn request và phát qua trình duyệt | Cần xác minh | [L279](dezuxkstudio-comprehensive-audit-report.original.md#L279) |
| <a id="dz-047"></a>[DZ-047](PLAN.md#dz-047) | P2 | Cấu hình thời gian gia hạn, origin và số không hữu hạn | Cần xác minh | [L280](dezuxkstudio-comprehensive-audit-report.original.md#L280) |
| <a id="dz-048"></a>[DZ-048](PLAN.md#dz-048) | P2 | Tệp tạm, bản sao proxy và PCM lớn | Cần xác minh | [L283](dezuxkstudio-comprehensive-audit-report.original.md#L283) |
| <a id="dz-049"></a>[DZ-049](PLAN.md#dz-049) | P2 | Tổng bộ nhớ lịch sử, khóa dự án và job cache lặp | Cần xác minh | [L284](dezuxkstudio-comprehensive-audit-report.original.md#L284) |
| <a id="dz-050"></a>[DZ-050](PLAN.md#dz-050) | P2 | Chi phí ApplyOperations, Undo, delta và mốc 8 MiB | Cần xác minh | [L285](dezuxkstudio-comprehensive-audit-report.original.md#L285) |
| <a id="dz-051"></a>[DZ-051](PLAN.md#dz-051) | P2 | Ghép cửa sổ export, phát hiện cảnh và lỗi ghi Windows | Cần xác minh | [L286](dezuxkstudio-comprehensive-audit-report.original.md#L286) |
| <a id="dz-052"></a>[DZ-052](PLAN.md#dz-052) | P2 | Đăng ký đầu ra tùy chỉnh và retry job | Cần xác minh | [L287](dezuxkstudio-comprehensive-audit-report.original.md#L287) |
| <a id="dz-053"></a>[DZ-053](PLAN.md#dz-053) | P2 | Tác vụ nền Agent và tìm kiếm tệp lớn | Cần xác minh | [L287](dezuxkstudio-comprehensive-audit-report.original.md#L287) |
| <a id="dz-054"></a>[DZ-054](PLAN.md#dz-054) | P2 | Tải video hai lần, chi phí STT và cache Vertex | Cần xác minh | [L287](dezuxkstudio-comprehensive-audit-report.original.md#L287) |
| <a id="dz-055"></a>[DZ-055](PLAN.md#dz-055) | P2 | Watermark, tải tiếp binary và callback runner | Cần xác minh | [L287](dezuxkstudio-comprehensive-audit-report.original.md#L287) |
| <a id="dz-056"></a>[DZ-056](PLAN.md#dz-056) | P2 | Biến CSS và hàng nút Inspector | Cần xác minh | [L290](dezuxkstudio-comprehensive-audit-report.original.md#L290) |
| <a id="dz-057"></a>[DZ-057](PLAN.md#dz-057) | P2 | Lỗi bất đồng bộ không được báo cho người dùng | Cần xác minh | [L291](dezuxkstudio-comprehensive-audit-report.original.md#L291) |
| <a id="dz-058"></a>[DZ-058](PLAN.md#dz-058) | P2 | Tài nguyên UI và danh sách lớn | Cần xác minh | [L292](dezuxkstudio-comprehensive-audit-report.original.md#L292) |
| <a id="dz-059"></a>[DZ-059](PLAN.md#dz-059) | P2 | Hủy kéo, khôi phục nguồn, lệch chỉnh sửa và echo | Cần xác minh | [L292](dezuxkstudio-comprehensive-audit-report.original.md#L292) |
| <a id="dz-060"></a>[DZ-060](PLAN.md#dz-060) | P2 | Tải đồng thời trên server và giới hạn phiên | Cần xác minh | [L327](dezuxkstudio-comprehensive-audit-report.original.md#L327) |

### Đợt 4 — Bảo trì và quy trình kiểm tra

| Mã | Ưu tiên | Vấn đề cần xử lý | Bằng chứng | Nguồn |
|---|---|---|---|---|
| <a id="dz-061"></a>[DZ-061](PLAN.md#dz-061) | P3 | Hằng, helper, repository, bảng và nhánh Go ít sử dụng | Cần xác minh | [L300](dezuxkstudio-comprehensive-audit-report.original.md#L300) |
| <a id="dz-062"></a>[DZ-062](PLAN.md#dz-062) | P3 | Khóa dịch, nhãn và state giao diện nghi thừa | Cần xác minh | [L308](dezuxkstudio-comprehensive-audit-report.original.md#L308) |
| <a id="dz-063"></a>[DZ-063](PLAN.md#dz-063) | P3 | Helper trùng và danh sách loại media lệch | Cần xác minh | [L312](dezuxkstudio-comprehensive-audit-report.original.md#L312) |
| <a id="dz-064"></a>[DZ-064](PLAN.md#dz-064) | P3 | Giới hạn rải rác và mặc định timeout khác nhau | Cần xác minh | [L313](dezuxkstudio-comprehensive-audit-report.original.md#L313) |
| <a id="dz-065"></a>[DZ-065](PLAN.md#dz-065) | P3 | Định dạng timestamp, phân lớp repository và mở ứng dụng ngoài | Cần xác minh | [L314](dezuxkstudio-comprehensive-audit-report.original.md#L314) |
| <a id="dz-066"></a>[DZ-066](PLAN.md#dz-066) | P3 | Tệp lớn khó sửa độc lập | Cần xác minh | [L315](dezuxkstudio-comprehensive-audit-report.original.md#L315) |
| <a id="dz-067"></a>[DZ-067](PLAN.md#dz-067) | P3 | Có thể build frontend lặp trong CI | Cần xác minh | [L118](dezuxkstudio-comprehensive-audit-report.original.md#L118) |

## 5. Các giới hạn cần nhớ khi quyết định sửa

- Công cụ quét thư viện chỉ kiểm tra được một phần rủi ro bảo mật. Với mỗi nhận định quyền truy cập hoặc xử lý song song, cần kiểm thử cả trường hợp được phép và bị từ chối.
- Ngân sách RAM ban đầu khác với [tải máy được lấy mẫu định kỳ](../internal/core/core.go#L174). Giới hạn từng cây tiến trình không phải giới hạn tổng cho toàn ứng dụng.
- Số liệu lịch sử từ bản lưu gồm 55 gói Go có test, 464 test frontend, 55 gói chạy race và gói JS lớn nhất 402,73 kB. Chưa chạy lại các bộ này trong lần hiệu đính. Muốn kết luận về thời gian mở ứng dụng cần đo từ lúc khởi động đến khi người dùng thao tác được.
- Các mức hai client, 50 shot, phiên 8 giờ hay hai lớp 4K là kịch bản thử tải. Chưa chứng minh ứng dụng hỏng ở các mức đó. Chưa có căn cứ cam kết phần trăm giảm bộ nhớ, dung lượng tải hoặc tốc độ export.
- Bản lưu giữ nguyên các nhận định cũ để tra cứu. Khi có khác biệt về mức độ, phạm vi hoặc kết luận, dùng báo cáo này và cập nhật bằng chứng theo mã DZ trong PLAN.
