# Kế hoạch tối ưu DezuxkStudio trên Windows

## Trạng thái triển khai ngày 23/12/2026

Các mục bên dưới phần này ghi lại từng đợt tối ưu trước đây. Khi có khác biệt, dùng mô tả hiện tại sau đây.

### Lưu và phục hồi

Với tài liệu từ 64 KiB đến 8 MiB, Editor thử ghi phần thay đổi tích lũy so với `project.json` vào `project.json.delta`. Nếu bản chênh lệch chiếm từ một nửa kích thước tài liệu trở lên hoặc tài liệu ngoài khoảng trên, Editor ghi bản đầy đủ. Mỗi lần sửa vẫn cần mã hóa tài liệu và đọc bản gốc để tính chênh lệch.

Sau 3 giây ngừng chỉnh sửa hoặc khi đóng dịch vụ, Editor gộp nhật ký vào bản đầy đủ. Khi mở lại, Editor kiểm tra SHA-256 trước khi khôi phục. Nếu gặp lỗi toàn vẹn, giữ nguyên cả hai tệp để kiểm tra. Khi sao lưu, hãy đóng ứng dụng và sao chép cả thư mục dự án, bao gồm cả tệp delta nếu còn.

### Tài nguyên và đồng bộ

- Mỗi 2 giây bộ điều phối kết hợp ngân sách dự kiến với tải CPU, RAM và GPU toàn máy. Windows cung cấp tải GPU qua bộ đếm GPU Engine. Khi bộ đếm không khả dụng, hệ thống dùng CPU, RAM và số lượt GPU đã cấp. Các tác vụ đã tích hợp gồm FFmpeg, xử lý watermark và tạo ảnh.
- Khi CPU hoặc GPU đạt 90% hoặc RAM đạt 85%, hàng đợi đợi các tác vụ đang chạy hoàn tất rồi chỉ chạy một tác vụ nặng tại một thời điểm. Chế độ bình thường trở lại khi CPU và GPU đều dưới 75% và RAM dưới 80%.
- Với tiến trình do `proc.Start` khởi chạy, Windows Job Object giới hạn CPU mặc định 90% cho từng cây tiến trình khi hệ điều hành hỗ trợ. Biến môi trường `DZX_JOB_CPU_PERCENT` nhận giá trị từ 1 đến 100, trong đó 100 tắt giới hạn. Đặt `DZX_JOB_MEMORY_MIB` từ 512 trở lên nếu muốn giới hạn bộ nhớ commit cho từng cây. Mặc định bỏ giới hạn này vì từ chối cấp phát có thể khiến tác vụ thất bại. Các giới hạn có hiệu lực sau khi gắn job thành công. Không có hạn mức cứng chung cho tất cả job, WebView2, tiến trình Go hoặc VRAM.
- Preview chuyển giữa 100%, 75% và 50% khi phát dựa trên thời gian khung hình và tải hệ thống. Khi dừng, Preview trở lại độ phân giải đầy đủ. Thiết lập xuất video giữ nguyên.
- Client dùng `editor_delta=2` để nhận thay đổi clip trên nhiều track trong một sự kiện. Client phiên bản 1 vẫn nhận delta đơn track. Nếu thiếu phiên bản hoặc phạm vi chỉnh sửa sai, client tải lại tài liệu. Server gửi bản đầy đủ khi cấu trúc track hoặc thuộc tính ngoài danh sách clip thay đổi.
- Timeline tách điều khiển, thao tác chỉnh sửa và kéo thả. Inspector tách các trường nhập và phần chỉnh sửa một clip. Preview tách vòng lặp phát vào hook riêng.
- Media Library tách phần thông tin và phân tích media. Watermark tách trình so sánh trước và sau xử lý.

### Kiểm chứng đợt bổ sung

- TestKilledWriterRecovery dừng cưỡng bức tiến trình ghi sau khi lưu nhật ký, sau đó đọc lại thay đổi trong tiến trình cha. Mất nguồn vật lý và độ bền bộ nhớ đệm ổ đĩa vẫn cần máy thử riêng với dữ liệu dùng một lần.
- TestWindowsJobEnforced truy vấn trực tiếp Job Object với mức thử 80% CPU và 4096 MiB bộ nhớ commit. TestMultiTrackNegotiation kiểm tra ba phiên bản client qua WebSocket.
- So với bản build liền trước, gói JS lớn nhất giảm từ 663,77 xuống 402,73 kB. Tổng các gói khởi động khoảng 663,96 kB. Việc chia gói duy trì ngưỡng cảnh báo 500 kB. Chưa đo thời gian khởi động nguội. Bản production đã dựng được giao diện chính trong Edge headless.

### Đo WebView2

Chạy `powershell.exe -NoProfile -File scripts/benchmark-webview2.ps1` từ thư mục gốc sau khi cài các phụ thuộc frontend và Go. Mỗi độ phân giải dùng một phiên WebView2 riêng. Xem [số đo trên RTX 3060](benchmark-webview2-rtx3060.json).

Bài đo dùng renderer WebGL của Editor với canvas 1080p chuyển động và phụ đề. FPS tính theo requestAnimationFrame sau 2 giây khởi động. VRAM là giá trị lớn nhất trong 8 mẫu bộ nhớ GPU chuyên dụng của tiến trình GPU mỗi phiên. Kết quả có thể bỏ sót đỉnh ngắn và chưa bao gồm giải mã video thực hoặc phát dự án nhiều lớp.

## Đợt tối ưu tiếp theo cho Editor

### Timeline và phát thử

Preview, bộ nạp trước video và Timeline dùng chung chỉ mục theo mảng clip. Mỗi track có danh sách sắp theo thời điểm bắt đầu và cây lưu thời điểm kết thúc lớn nhất trong từng đoạn. Khi thay đổi clip, cần thay mảng clip để chỉ mục cũ được giải phóng. Các truy vấn Preview trả lại thứ tự ban đầu của track, kể cả với clip chồng lấn. Timeline giữ chỉ số trong danh sách đầy đủ để xác định hai clip liền kề và vùng chọn bằng Shift.

Timeline chỉ tạo phần tử cho các clip, mốc thời gian và nhịp trong hoặc gần vùng hiển thị. Khi kéo, clip nguồn được giữ lại. Trong lúc phát, FPS là tần suất vòng lặp vẽ, JS p95 là phân vị 95 của thời gian JavaScript chạy renderAtTime trong khoảng một giây. Đây là số đo CPU phía giao diện. Đo thời gian GPU và số khung hình video thực sự giải mã cần công cụ riêng.

### Lịch sử và khôi phục

- Các bản lịch sử dùng chung khối JSON bất biến giống hệt nhau. Mỗi bản tự khôi phục được khi bản cũ bị loại. Mặc định tối đa 100 thao tác và ngân sách 64 MiB cho dữ liệu khối riêng biệt mỗi dự án. Luôn giữ thao tác gần nhất, kể cả khi nó vượt ngân sách. Bộ đếm này chưa bao gồm bảng tra cứu, con trỏ hay bộ nhớ tạm khi giải mã. Lịch sử vẫn nằm trong RAM.
- Cache giữ một tài liệu có file tối đa 8 MiB. Mỗi lần đọc vẫn kiểm tra quyền, đọc file và so sánh toàn bộ byte trước khi dùng bản đã giải mã. Thay đổi từ ngoài ứng dụng với kích thước và thời gian sửa trùng nhau vẫn được nhận biết. File hỏng trả lỗi.
- Khi mở dự án, nếu file hợp lệ và thông số chiều rộng, chiều cao, FPS hoặc thời lượng khác SQLite, ứng dụng cập nhật các trường này theo file. Nếu SQLite lỗi sau khi ghi file và việc ghi phục hồi cũng lỗi, ứng dụng báo lỗi toàn vẹn. Cơ chế này không phục hồi nội dung từ file bị hỏng.
- Giữ ghi nguyên tử toàn bộ project.json mỗi lần xác nhận thao tác. Chưa chuyển sang nhật ký ghi tăng dần hay checkpoint nền. Trước khi đổi cần kiểm thử mất điện giữa các bước, đồng bộ với công cụ ngoài và đường quay về phiên bản cũ.

### Đo lại từ thư mục gốc

```powershell
node frontend/scripts/benchmark-timeline.mjs
go test ./internal/service/editor -run '^$' -bench 'BenchmarkHistoryBlocks|BenchmarkEditorDocumentRead' -benchmem -benchtime=200ms
go test -race -count=1 ./internal/service/editor
```

Benchmark Node cần bản hỗ trợ chạy TypeScript trực tiếp. Với 10.000 clip giả lập, 500 truy vấn vùng nạp trước mất 10,51 ms khi quét tuyến tính và 0,32 ms khi dùng chỉ mục đã xây dựng. Chi phí dựng một lần là 2,58 ms. Với 5.000 clip, đọc và chuẩn hóa khi cache trống mất 11,72 ms so với 1,26 ms khi cache trúng. Sau 100 lần đổi tên cùng một clip, số byte khối lịch sử duy nhất là 2.236.914. Cùng dữ liệu nếu giữ 200 bản JSON riêng sẽ chiếm 117.604.000 byte. Đây là phép so sánh dung lượng JSON, chưa đo RAM toàn tiến trình hay FPS trên WebView2.

## Cập nhật sau triển khai P0–P2

Các phần từ “Phạm vi và độ tin cậy” trở xuống mô tả thời điểm khảo sát ban đầu. Những thay đổi sau đã được áp dụng trong workspace ngày 23/12/2026.

| Luồng | Thay đổi và giới hạn |
|---|---|
| Editor | Ghi JSON gọn qua cùng hàm ghi nguyên tử, đọc được file cũ. Giữ một bản độc lập cho redo. Tránh tạo event nếu chỉ có client yêu cầu bỏ qua sự kiện của chính mình. |
| Preview | Tra media theo ID. Dùng texture riêng cho chữ và phụ đề, tải lại khi nội dung hoặc kích thước thay đổi. Giữ tối đa 24 ảnh tua với ngân sách 32 MiB RGBA mỗi clip. Khung hình trực tiếp và khung hình cuối nằm ngoài ngân sách này. |
| Âm thanh | Chỉ giải mã clip đang hoạt động khi bật audio scrub. Tối đa hai lượt đồng thời, cache PCM tối đa 8 mục và 60 MiB. Clip quá lớn dùng phần tử audio. Giới hạn cache không giới hạn được bộ nhớ tạm của decoder trình duyệt. |
| Studio | Đếm toàn bộ job trong phạm vi, giới hạn riêng danh sách chi tiết. Migration 027 thêm hai chỉ mục cho truy vấn đếm. Đổi lại, SQLite duy trì thêm chỉ mục khi ghi trạng thái. |
| Agent và MediaGen | Đọc tuần tự để đếm dòng và kiểm tra UTF-8 toàn file. Chỉ giữ nội dung trang được chọn. Mã hóa ảnh theo yêu cầu của từng provider. |
| Workflow và watermark | Giới hạn số input được chuẩn bị theo số worker. Loại khỏi pool các buffer tạm lớn hơn 8 MiB khi trả lại. |
| Khởi động | Tải giao diện Agent và thư viện media khi mở, giữ đăng ký sự kiện toàn ứng dụng. Gói JS chính giảm từ 810,89 xuống 661,10 kB trên Vite 8.4.5. Vẫn trên ngưỡng cảnh báo 500 kB. |

### Cách đo lại

Chạy từ thư mục gốc trên Windows.

```powershell
task check
go test ./internal/service/editor -run '^$' -bench BenchmarkProjectEncoding -count=3 -benchtime=350ms
go test ./internal/service/agent -run '^$' -bench BenchmarkWorkspacePage -benchmem
go test ./internal/storage/sqlite -run TestStudioQueueCountPlans -v
```

Với 5.000 clip màu đơn sắc, trung vị ba lượt mã hóa JSON giảm từ 6,93 xuống 4,96 ms, dung lượng từ 1.098.140 xuống 588.009 byte. Benchmark chỉ đo mã hóa. Cần đo thêm độ trễ ghi đĩa, RAM đỉnh và FPS khi phát dự án thực tế trên WebView2. Kiểm tra WebGL2 trên Chromium với SwiftShader đã xác nhận phụ đề giữ nguyên khi màu nền đổi qua ba khung hình.

## Phạm vi và độ tin cậy

Mốc c0a7d52, ngày 23/12/2026. [Danh mục](code-inventory.csv) gồm 816 tệp Git theo dõi. Quét toàn văn 776 tệp, 237.685 dòng kể cả tài liệu, lockfile và mã sinh tự động. 40 ảnh và biểu tượng chỉ thống kê dung lượng. Tên khai báo, số test và dấu hiệu I/O trong CSV được trích bằng biểu thức chính quy nên có thể thiếu hoặc đếm cả chú thích. Đã đọc sâu các đoạn được dẫn dưới đây. Chưa rà thủ công từng hàm, chưa profile Wails trên dự án thực tế. Thứ tự ưu tiên hiệu năng là đề xuất để đo kiểm.

## Mốc kiểm thử

- Chạy task test. Go có 51 gói đạt, 3 gói lỗi gồm internal/core, internal/tools/editor và test. Task dừng trước frontend. Chạy riêng task test:frontend đạt 456/456 trong 15,11 giây. jsdom báo chưa triển khai pause và load nên vẫn cần thử playback thật trên WebView2.
- Chưa chạy lint, audit hay race. Sau khi xử lý lỗi nền, chạy task check và task test:race trên máy có C compiler. Khi thay đổi hợp đồng, chạy task generate và kiểm tra cả hai phía.

## P0 — Khôi phục khả năng xuất file và độ tin cậy của test

1. **Export** — internal/tools/editor/export_node.go dòng 922 truyền -filter_complex_script. Năm lần chạy FFmpeg 9.1 ghi nhận Unrecognized option, bao gồm cả xuất MP3. TestEditorWebSocketRoundTrip cũng lỗi export nhưng log E2E không nêu nguyên nhân chi tiết. Đã thử -/filter_complex với tệp đồ thị null và một khung hình tổng hợp, mã thoát 0. Kiểm tra cả binary do ứng dụng quản lý và PATH. Chọn cú pháp theo khả năng binary, lưu kết quả theo đường dẫn và phiên bản. Giữ cách truyền bằng tệp để tránh giới hạn dòng lệnh Windows. Không tự chạy lại toàn bộ export khi gặp lỗi bất kỳ. Chạy lại ma trận visual, ASS, loudnorm, audio-only, keyframe và WebSocket. Dùng ffprobe đối chiếu stream và thời lượng.
2. **Workspace test** — internal/core/core_test.go dòng 329 chọn Documents nếu thư mục tồn tại. Bốn test lỗi mkdir tại đây. Chưa xác định nguyên nhân Windows từ chối tạo thư mục. Dùng thư mục thử riêng có thể ghi ngoài vùng temp bị ứng dụng từ chối, cho phép cấu hình qua biến môi trường test. Giữ ca kiểm tra từ chối temp. Đăng ký đóng Core ngay khi tạo thành công để tránh lỗi dọn app.db khi test dừng sớm. Chạy lặp trên Windows với Documents được chuyển hướng và cấu hình thông thường.

## P1 — Kiểm chứng tính đúng của hàng đợi Studio

internal/service/studio/queue_wait.go dòng 44–113 lọc JobIDs sau ListJobs. internal/storage/sqlite/studio_phase2_repo.go dòng 208 trở đi sắp mới nhất trước và giới hạn số hàng. Mặc định WorkflowPlanJobScanLimit là 2.000. Nếu một job cũ đang chạy bị loại, tập lọc rỗng có thể cho 100% và AllDone. Đây là suy luận từ mã, chưa tái hiện bằng test.

- Tạo test với limit 2, một job cũ pending và hai job mới đã xong. Chờ riêng job cũ, rồi chờ toàn episode. Thêm trường hợp ID không tồn tại, ID trùng, paused, hủy context và timeout.
- Khi có ID, lọc ngay trong SQL theo cả project, episode và ID, chia lô khi cần. Khi chờ toàn bộ, dùng COUNT theo trạng thái trên toàn phạm vi, giới hạn riêng danh sách chi tiết. Quy định rõ ID thiếu và paused trong hợp đồng. Giữ thông báo hoàn thành và ticker dự phòng hiện có. Đo số hàng đọc và thời gian mỗi lần thức dậy.

## P1 — Đo và giảm độ trễ Editor

Theo dõi một thao tác từ useEditorStore.ts qua realtime đến ApplyOperations, ApplyOps, ghi project.json, SQLite, event và lần vẽ tiếp theo. Tách thời gian phản hồi lạc quan trên UI khỏi thời gian commit thực.

| Điểm đo | Bằng chứng | Thử nghiệm đầu tiên |
|---|---|---|
| CPU và cấp phát Go | internal/service/editor/service.go dòng 1059, 1090 và internal/domain/editor/operations.go dòng 502 cùng gọi CloneDocument trong một batch thành công | Benchmark bản hiện tại bằng benchmem. Thử giữ bản gốc làm Before nếu chứng minh được không có ghi qua tham chiếu dùng chung. Test rollback, undo/redo, media metadata và batch lỗi giữa chừng. |
| Ghi đĩa | service.go dòng 1068 và 2078 ghi lại JSON có thụt dòng | So sánh kích thước và thời gian ghi JSON gọn. Giữ ghi nguyên tử và khả năng đọc dự án cũ. Kiểm tra mất đồng bộ khi SQLite lỗi và ghi phục hồi thất bại. |
| Truyền dữ liệu | service.go dòng 1093 trở đi đưa document vào event và trả snapshot. Hub đã marshal một lần cho các subscriber | Đo byte thực nhận theo client trước khi sửa giao thức. Nếu lớn, thử event theo revision và danh sách thay đổi. Tải lại snapshot khi mất revision, reconnect hoặc xung đột. |
| Timeline | TimelinePanel.tsx dòng 565–595 duyệt mọi clip cho mỗi media có dữ liệu nhịp khi memo mất hiệu lực | Lập Map theo media_id trong một lượt rồi tra cứu. Giữ logic media chưa dùng, source offset và bar. Đo React Profiler khi kéo clip, zoom và phát. |

Tạo fixture 100, 1.000 và 5.000 clip, có audio liên kết, caption, keyframe và beat. Cùng máy, build release, cùng dữ liệu, tách lượt lạnh và nóng. Chạy ít nhất 30 lượt mỗi kịch bản, ghi p50/p95, B/op, peak working set, byte WebSocket và số frame vượt ngân sách theo FPS. So sánh từng thay đổi riêng. Chỉ giữ thay đổi có lợi vượt nhiễu giữa các lần chạy và không làm sai kết quả.

## P2 — Các luồng còn lại

| Phạm vi | Việc cần làm và tiêu chí kiểm tra |
|---|---|
| Agent, MCP, CLI | workspace_tools.go dòng 169 đọc toàn bộ file rồi chuẩn hóa và Split dù chỉ yêu cầu một trang. Thử đọc tuần tự, vẫn đếm đủ dòng và kiểm tra UTF-8, NUL, CRLF, dòng dài. So sánh RAM khi đọc nhiều trang. Test hủy turn và tiến trình con. |
| MediaGen, provider, media | media_io.go dòng 66–84 giữ raw, Base64 và DataURI cùng lúc dù đã giới hạn kích thước. Đo nhiều ảnh đồng thời. Chỉ tạo dạng provider cần, kiểm tra byte request, retry, timeout và cleanup staging. |
| Workflow, engine, watermark | Dùng benchmark 4K/8K có sẵn ở pkg/watermark/pool_bench_test.go làm đối chứng. Đo thêm DAG nhiều node, số tiến trình FFmpeg, RAM đỉnh và thời gian hủy trước khi đổi giới hạn song song. |
| SQLite và realtime | db.go đã có WAL, một kết nối ghi và pool đọc. Đo DB.Stats, EXPLAIN QUERY PLAN với lịch sử lớn, client chậm và reconnect. Chỉ thêm index khi có truy vấn cụ thể. |
| Khởi động, cấu hình, binaries, cập nhật | Đặt mốc Core.New, modules, Start, WebSocket ready và màn hình tương tác được. Tách desktop với headless. routes.tsx đã lazy-load. Đo thêm lần mở Editor đầu tiên. Kiểm tra đổi workspace và đóng ứng dụng khi còn job. |
| Bảo trì | Tách dần TimelinePanel theo tương tác và hiển thị, tách wiring trong core.go theo dịch vụ. Dùng cùng fixture kiểm tra optimisticOps.ts và operations.go cho tập thao tác được hỗ trợ. Giữ Go quyết định revision cuối. |

## Trình tự triển khai

Tách PR sửa FFmpeg và PR ổn định workspace. Tiếp theo viết test tái hiện Studio trước khi đổi truy vấn. Sau đó thêm benchmark Editor và thử Map trên timeline. Dùng số đo để chọn giữa giảm clone, giảm I/O và đổi payload. Để thay đổi giao thức và định dạng lưu trữ thành PR độc lập có đường quay về hành vi cũ.
