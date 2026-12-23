# DezuxkStudio — Báo cáo rà soát đã đối chiếu

Bản hiệu đính cho commit `12294a06b5dc687906b315e0ca9d3aaea4d53f15` trên nhánh `feat/video-editor-editroom`. Các số dòng bên dưới trỏ tới [bản gốc](dezuxkstudio-comprehensive-audit-report.original.md). Không thay đổi mã ứng dụng.

## 1. Kết luận cho người sử dụng

**Ưu tiên đầu tiên là sửa luồng tạo video đồng bộ.** Trong thử nghiệm nội bộ, ứng dụng báo thành công dù tệp video rỗng. Kiểm tra kích thước và phát thử video trước khi sử dụng kết quả. Đây là thử nghiệm với dữ liệu giả lập, chưa có căn cứ khẳng định người dùng đã bị tính phí hoặc mất tiền.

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

### Kiến trúc và tính năng được mô tả trong bản gốc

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

Đã đọc hai tệp report.json của full và soak trên máy cùng các mốc v2 tương ứng. Mốc cũ ghi commit `c0a7d52` với `dirty=true`, do đó có thể đã chứa mã chưa commit của bản mới. Chỉ dùng để so sánh hai lần chạy, không quy chênh lệch cho riêng commit. Các số liệu CI, race, microbenchmark, SQLite, phân tích gói và kiểm kê mã thừa ở phụ lục là kết quả được bản gốc báo cáo. Lần đối chiếu này chưa chạy lại từng phép thử đó.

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
- **Private RAM ổn định:** đỉnh `584,01 MiB` (t = 5,14s), hạ về `454,7–488,0 MiB` trong 45 giây cuối; `1920.growthMiB = -12,38 MiB` (so với baseline `-3,72 MiB`), **không có dấu hiệu rò rỉ bộ nhớ** trong vòng lặp `webglCompositor.ts` cô lập.
- **Lỗi công cụ đo phát hiện trong [performance.py](../scripts/performance.py#L131-L135):** do tính `100*(value/old - 1)` cho chỉ số có dấu `growthMiB`, khi cải thiện từ `-3,72` xuống `-12,38 MiB`, báo cáo ghi `changes_percent: +232.8%` gây hiểu nhầm.

**Giới hạn** — CPU và RAM phần trăm thuộc toàn máy. Private RAM là tổng bộ nhớ riêng của các tiến trình WebView2 được chọn. VRAM là giá trị cao nhất quan sát được ở tiến trình GPU. Không cộng hai đại lượng để suy ra tổng RAM vật lý. [Cách đo](../scripts/benchmark-webview2.ps1) và [quy tắc cảnh báo](../scripts/performance.py) không bao phủ mọi chỉ số. Mức thay đổi của growthMiB so với mốc là −8,66 MiB. Chưa có kết quả chạy liên tục 4–8 giờ. Đề xuất giữ các bài đo mở rộng tại dòng 359–366 của bản gốc.

## 4. Những phần cần sửa trước khi dùng báo cáo để giao việc

| Dòng bản gốc | Nội dung cần hiệu chỉnh |
| --- | --- |
| 4, 22, 27–34, 372 | Gắn từng kết luận với phiên bản, thời điểm và loại bằng chứng. Không dùng trạng thái Git hoặc kết quả test trong quá khứ để khẳng định hiện tại không có lỗi. |
| 88–97 | Tách ngân sách RAM tính lúc khởi động khỏi [tải hệ thống lấy mẫu định kỳ](../internal/core/core.go#L174). Không suy diễn mọi tiến trình đều bị giới hạn. Cần phép đo riêng cho số RPC lúc khởi động. |
| 108–118 | Ghi đúng phạm vi của kiểm tra thư viện, lint, race và phiên bản công cụ. Nếu thiếu log thì đánh dấu kết quả do bản gốc ghi nhận. |
| 151–177 | Kèm log benchmark, lệnh và dữ liệu đầu vào. Số byte cấp phát mỗi thao tác khác bộ nhớ thường trú. Muốn quy dung lượng JS cho từng thư viện cần phân tích đầu ra của bundler. |
| 231–266 | Giữ 21 mã P1 làm danh sách rà soát. Tách các ý trong từng hàng thành ca kiểm thử độc lập. Những nhận định về phân quyền, mạng và tranh chấp dữ liệu chưa được xác minh độc lập trong lần đối chiếu này. |
| 270–317 | Đánh số P2/P3 và lưu bằng chứng từng mục. Chưa nên xóa mã hoặc khóa dịch chỉ vì không có kết quả tìm kiếm tên tĩnh. Kiểm tra tham chiếu động và các tệp sinh tự động. |
| 319–328 | Đổi “ngưỡng gãy” thành “kịch bản cần đo”. Chưa có bằng chứng hệ thống gặp lỗi đúng ở hai client, 50 shot hay hai lớp 4K. |
| 331–357 | Bỏ cam kết tiết kiệm 60–75% VRAM, giảm 55% JS, export nhanh 5–50 lần và ổn định 8 giờ. Đo đối chứng trên cùng dữ liệu trước khi đưa thành mục tiêu định lượng. |
| Liên kết | 119 liên kết dạng file cục bộ trỏ đến tệp có tồn tại trên máy. Nên dùng đường dẫn tương đối hoặc liên kết GitHub cố định theo commit. Có tệp đúng nhưng dòng đã lệch, ví dụ videoPool.ts đặt muted tại dòng 191. |

## 5. Thứ tự đề xuất

1. Viết kiểm thử buộc so sánh nội dung đầu ra, sửa lỗi video đồng bộ và kiểm tra tệp tạm sau mỗi job. Giữ riêng kiểm thử cho đường tải qua URL và dữ liệu trả trực tiếp.
2. Kiểm thử tính toàn vẹn khi xóa, đổi tên, nhập media và export đồng thời bằng dự án dùng một lần. Tái hiện mất tiếng trên các đường nhập khác nhau và kiểm tra hàng đợi watermark.
3. Rà soát riêng các nhận định về phân quyền trước khi mở máy chủ cho nhiều người dùng. Không coi các mục P1 chưa xác minh là an toàn hoặc đã có lỗi khai thác được.
4. Đo Editor thực với nhiều lớp, Inspector mở, video có âm thanh và phiên chạy dài. Đo cả chất lượng đầu ra trước khi hạ độ phân giải hay thay đổi cơ chế cache.

Bản này thay thế phần kết luận và ưu tiên của báo cáo gốc. Các phát hiện chi tiết chưa đối chiếu vẫn được giữ trong bản gốc để truy vết. Chưa áp dụng bản sửa nào vào ứng dụng.
