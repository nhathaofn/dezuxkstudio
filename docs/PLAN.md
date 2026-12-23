# PLAN — Sửa lỗi và kiểm thử DezuxkStudio

Áp dụng cho [báo cáo tại commit 12294a0](dezuxkstudio-comprehensive-audit-report.md) trên Windows. Có 67 đầu việc gồm 1 mục P0, 34 mục P1, 25 mục P2, 7 mục P3. Đã nghiệm thu 20/67. Nhật ký do Codex ghi trên Windows amd64, Go 1.27.5, HEAD 12294a0, bản sửa tại workspace, không commit.

- [Đợt 0 · Bảo toàn dữ liệu và kiểm tra đầu ra](#dot-0) — 8 việc
- [Đợt 1 · Quyền truy cập, tiến trình và đồng bộ](#dot-1) — 15 việc
- [Đợt 2 · Nghiệp vụ Studio, Editor và xuất video](#dot-2) — 12 việc
- [Đợt 3 · Hiệu năng, độ bền và giao diện](#dot-3) — 25 việc
- [Đợt 4 · Bảo trì và quy trình kiểm tra](#dot-4) — 7 việc

## Phạm vi cập nhật theo yêu cầu mới

Ngày 23/12, ưu tiên hoàn thiện cơ bản các luồng service. Đã rà và ghi kết quả cho 67 mã. Ô chưa chọn biểu thị còn ca nghiệm thu theo kế hoạch gốc. Tạm hoãn đo lặp ba lượt, Wails cỡ lớn và soak 4/8 giờ theo yêu cầu giảm benchmark. Không commit, push hoặc merge. Các phép đo ngắn chỉ để tham khảo, không dùng làm cam kết phát hành.

### Kết quả kiểm tra cuối ngày 23/12

- [task check](evidence/phase4-check-final.log) đạt 55 gói Go và 486 test frontend trong 71 file. Lint, định dạng, contractgen, govulncheck và npm audit đều đạt. [task test:race](evidence/phase4-race-final.log) đạt 55 gói sau khi sửa xung đột resume trong DZ-052. Không thay đổi điều kiện bỏ qua test. Số gói qua không cho biết tất cả ca riêng theo môi trường đã chạy.
- [Desktop và server](evidence/phase4-build.log) build thành công ở bản sao nguồn riêng. git diff --check qua, chỉ có cảnh báo kết thúc dòng. HEAD 12294a0, chưa commit. Migration 028 thêm chỉ mục, cần sao lưu trước khi thử trên dữ liệu thật và dùng đúng phiên bản ứng dụng khi phục hồi.
- Có thể tiếp tục kiểm thử nội bộ. Chưa đề xuất phát hành. Ưu tiên đối soát STT, LipSync và retry nhiều lần, khôi phục giữa lúc ghi kho bí mật, luồng kéo thả/preview với client cũ và giới hạn bộ nhớ lịch sử nhiều dự án. Không tự động xóa file cache có thể còn được tham chiếu từ undo hoặc dự án khác.

## Cách thực hiện

1. Bắt đầu với DZ-001. Thực hiện từng đợt theo thứ tự bên dưới. Trong mỗi đợt ưu tiên rủi ro mất dữ liệu, đầu ra sai, quyền truy cập và chi phí. Khi đụng đến server nhiều người dùng, kiểm tra quyền ở đợt 1 trước khi mở truy cập.
2. Chạy thử trên bản chưa sửa. Dùng thư mục và DB tạm, tài khoản giả, nhà cung cấp AI giả lập, file media do bộ thử tạo. Không gửi yêu cầu trả phí hay dừng tiến trình của người dùng. Ghi lại cấu hình và kết quả mong đợi.
3. Với mỗi mã, đối chiếu tất cả ý nhỏ trong dòng nguồn, lập một ca cho từng hành vi. Tách kết quả nếu chỉ tái hiện một phần. Không sửa theo giả định. Nếu hành vi đúng, ghi bằng chứng và đóng với lý do. Nếu chưa đủ thiết bị hoặc dữ liệu, để mở.
4. Với lỗi đã tái hiện, thêm test thất bại trước, sửa trong phạm vi nhỏ, chạy lại đúng test đó và các tính năng dùng chung. Với tối ưu hiệu năng, chỉ giữ thay đổi khi phép đo đối chứng cho thấy lợi ích và đầu ra vẫn đúng.
5. Mỗi thay đổi giữ một commit có thể hoàn tác, gắn mã DZ. Nếu sai dữ liệu, tăng lỗi hoặc giảm chất lượng, dừng đợt, hoàn tác thay đổi gây lỗi trên nhánh thử và chạy lại test mốc. Với DB dùng bản sao đã kiểm tra phục hồi, không sửa migration đã phát hành.

## Điều kiện đóng từng việc

Chỉ đánh dấu xong khi mọi ca liên quan có kết quả và đường dẫn bằng chứng. Bấm mã để xem mức tin cậy và nguồn. Cột hướng sửa là phương án cần kiểm chứng.

```text
Mã DZ / ca con / trạng thái / người thực hiện
Commit trước và sau / máy / bộ dữ liệu / lệnh chạy
Kỳ vọng / kết quả trước / kết quả sau / log, ảnh hoặc báo cáo
Kiểm tra hồi quy / cách hoàn tác / việc còn mở
```

<a id="dot-0"></a>

## Đợt 0 — Bảo toàn dữ liệu và kiểm tra đầu ra

<a id="dz-001"></a>

- [x] **[DZ-001](dezuxkstudio-comprehensive-audit-report.md#dz-001) · P0 · Video đồng bộ trả tệp rỗng và bỏ lại tệp tạm**
  - Dùng chung luồng lưu theo đường dẫn hoặc dữ liệu, từ chối đầu ra rỗng, dọn tệp khi lỗi.
  - **Nghiệm thu** — Chạy lại 11 ca TestVideoGenerationAllProtocols, so khớp từng byte, kiểm tra thư mục tạm sau thành công, lỗi ghi và hủy. Luồng poll vẫn hoạt động.

  - 23/12/2026 · [Trước](evidence/DZ-001-before.log) · go test ./internal/service/mediagen -count=1 -run 'TestVideo(GenerationAllProtocols|SaveFailure)' -v. HTTP giả trả 12 byte, 10/11 ca lưu 0 byte và sót tệp. Hai nguồn rỗng và context đã hủy vẫn ghi, đích bị chặn đã xử lý đúng.
  - [Sau](evidence/DZ-001-after.log) · go test -race -count=1 -v ./internal/service/mediagen đạt cả poll sau restart. 11/11 khớp byte, không sót download, bốn ca lỗi đạt. [MP4 thực](evidence/DZ-001-real.log) · FFmpeg color 64x64 + sine 1 giây H.264/AAC giải mã thành công, thay fakeMP4 bằng mẫu qua go test -overlay, 11/11 khớp. Hoàn tác riêng các thay đổi tại video.go, media_io.go và service_test.go trong mediagen sẽ đưa lỗi trở lại.

<a id="dz-002"></a>

- [ ] **[DZ-002](dezuxkstudio-comprehensive-audit-report.md#dz-002) · P1 · Clip không liên kết audio có thể mất tiếng**
  - Xác định quy tắc phát cho video độc lập, tránh trộn trùng.
  - **Nghiệm thu** — Kéo thả, thêm từ thư viện, mở dự án cũ và nhập API. Dùng âm chuẩn để so preview, MP4, WebM, MP3, WAV. Kiểm tra mute, solo, freeze, detach, video câm.

  - 23/12 · Đang kiểm chứng. [Go trước](evidence/DZ-002-go-before.log) / [sau](evidence/DZ-002-go-after.log) · go test -count=1 -v ./internal/tools/editor -run 'Phase23Matrix/EmbeddedTone'. JSON video đơn có has_audio, FFmpeg PCM mono 8 kHz, tín hiệu 330 Hz từ 0 lên 2891/2899/2809/2895 theo thứ tự MP4/WebM/MP3/WAV. Không ghi thay đổi vào tài liệu. Ưu tiên audio rời cùng nguồn chồng thời gian, kể cả đã mute. Không suy đoán khi thiếu metadata.
  - [Vitest trước](evidence/DZ-002-ui-before.log) / [sau](evidence/DZ-002-ui-after.log) · timelineMath.test.ts kiểm tra mute, solo, freeze, liên kết, tách và video câm. [npm test -- src/features/editor](evidence/DZ-002-editor.log) 84 đạt, [typecheck](evidence/DZ-002-types.log) đạt. [go test -race -count=1 -v ./internal/domain/editor ./internal/tools/editor ./internal/service/editor](evidence/DZ-002-race.log) đạt, hai test hiệu năng cần chạy riêng. Còn đo phát thật WebView2, kéo thả, thư viện và mở lại dự án cũ. Hoàn tác theo các tệp embedded_audio, export_node, timelineMath, PreviewViewer và videoPool.

<a id="dz-003"></a>

- [x] **[DZ-003](dezuxkstudio-comprehensive-audit-report.md#dz-003) · P1 · Xóa dự án khi còn worker và nhật ký chờ ghi**
  - Chặn việc mới, dừng worker, xử lý checkpoint và thiết kế xóa có thể phục hồi.
  - **Nghiệm thu** — Giữ file mở trên Windows, ép lỗi SQLite, tạo lại cùng slug và khởi động lại. Không xóa nhầm, không tái tạo thư mục, dữ liệu và chỉ mục nhất quán.

  - 23/12 · [Trước](evidence/DZ-003-before.log) SQLite từ chối xóa làm mất project.json. [Sau](evidence/DZ-003-after.log) go test ./internal/service/editor -run 'TestDelete|TestMediaCachePool' -count=1 -v đạt. Hủy và đợi worker, chặn job mới, hủy checkpoint sau khi xóa DB, thử khóa Windows, rollback so byte, dùng lại slug, phục hồi khi mở lại sau gián đoạn trước khi xóa DB. [Race lần đầu](evidence/DZ-003-race.log) phát hiện test thay repo khi worker đọc, chuyển sang trigger SQLite. [Chạy lại](evidence/DZ-003-fixed.log) go test -race -count=1 -v ./internal/service/editor đạt, hai test perf chạy riêng. Nếu tiến trình chết sau xóa DB, thư mục .deleting-ID có thể còn trên đĩa, không tự xóa dữ liệu ngoài chỉ mục. Hoàn tác phần DeleteProject, restoreInterruptedDelete, media_cache và test liên quan.

<a id="dz-004"></a>

- [x] **[DZ-004](dezuxkstudio-comprehensive-audit-report.md#dz-004) · P1 · Thông tin dự án có thể bị ghi bằng bản cũ**
  - Đọc lại bản ghi sau mỗi lần lấy khóa hoặc cập nhật đúng cột.
  - **Nghiệm thu** — Chèn điểm chờ giữa import, sửa, undo và redo với rename, export, delete. Tên, đường dẫn và phiên bản đúng sau mở lại, không hồi sinh dự án.

  - 23/12 · [Trước](evidence/DZ-004-before.log) go test ./internal/service/editor -run TestRecordInterleaving -count=1 -v. 4/4 ca xen rename và export giả lập mất cả tên và đường dẫn, 4 ca xóa đã đúng. [Sau](evidence/DZ-004-after.log) go test -race -count=1 -v ./internal/service/editor đạt 8/8 và hồi quy, hai bài perf chạy riêng. Đọc lại SQLite theo ID sau mỗi khóa, kể cả sau probe import. Kiểm tra tên, đường dẫn, revision khi mở lại qua GetProject. Hoàn tác lockRecord và các điểm gọi trong service.go, service_phase23.go cùng interleave_test.go.

<a id="dz-005"></a>

- [x] **[DZ-005](dezuxkstudio-comprehensive-audit-report.md#dz-005) · P1 · Trích xuất tài sản tập mới ảnh hưởng tập cũ hoặc chọn sai bản sạch**
  - Giới hạn ReplaceAssets theo phạm vi và xử lý TargetCleanVideo.
  - **Nghiệm thu** — Tạo hai tập có tài sản chung và riêng, trích lại tập hai, chọn phiên bản sạch, mở lại cả hai. Tài sản tập một còn nguyên.

  - 23/12 · [Trước](evidence/DZ-005-before.log) / [sau](evidence/DZ-005-after.log) go test ./internal/service/studio -run TestEpisodeAssetPreservation -count=1 -v. Hai tập SQLite, workflow giả, trích tập hai hai lần. Trước mất @First và chọn bản sạch không đổi cảnh. Sau giữ nguyên ID chung, tài sản riêng, đường dẫn và ID video sạch khi đọc lại. [Race](evidence/DZ-005-race.log) go test -race -count=1 -v ./internal/domain/studio ./internal/service/studio ./internal/storage/sqlite đạt. Hoàn tác MergeAssets trong repository, stages_text, versions_qc và test. Collation và thao tác thay toàn bộ khi đồng bộ thủ công giữ nguyên.

<a id="dz-006"></a>

- [x] **[DZ-006](dezuxkstudio-comprehensive-audit-report.md#dz-006) · P1 · Xóa dự án Studio có thể để lại dữ liệu lệch**
  - Phối hợp dừng queue, xóa đĩa và cập nhật DB có khả năng khôi phục.
  - **Nghiệm thu** — Thử xóa khi đang chạy job và khi đĩa bị khóa, kiểm tra file và bản ghi sau khởi động lại.

  - 23/12 · [Trước](evidence/DZ-006-before.log) go test ./internal/service/studio -run TestProjectDeleteConsistency -count=1 -v mất file khi SQLite từ chối, vẫn xóa khi worker chưa dừng. [Sau](evidence/DZ-006-after.log) go test -race -count=1 -v ./internal/service/studio đạt. Thử job chưa trả về sau 1 giây, khóa Windows, lỗi SQLite, tạo lại service trên cùng DB và phục hồi thư mục tạm. Sync bỏ qua .deleting-ID. Nếu đã xóa DB và dọn đĩa lỗi, vẫn có thể còn thư mục này. Hoàn tác phần xóa và phục hồi ở project, queue_recovery, queue_worker, service, sync và delete_test.

<a id="dz-007"></a>

- [ ] **[DZ-007](dezuxkstudio-comprehensive-audit-report.md#dz-007) · P1 · Cập nhật nhiều bí mật có nguy cơ mất giá trị cũ**
  - Ghi theo phiên bản, khôi phục nếu một bước lỗi.
  - **Nghiệm thu** — Dùng giá trị giả, ép lỗi lần ghi thứ hai. Đọc lại được bộ cũ nguyên vẹn, log không chứa giá trị.

  - 23/12 · [Trước](evidence/DZ-007-before.log) go test -count=1 -v ./internal/service/provider -run TestCredentialSecondWriteRollback làm mất access_key. [Sau](evidence/DZ-007-after.log) go test -race -count=1 -v ./internal/service/provider ./internal/secrets đạt. Ép lỗi lần ghi thứ hai bằng store giả Kling, đọc lại đủ hai giá trị cũ, lỗi không lộ dữ liệu. Giữ phiên bản cũ trong RAM dưới khóa để tương thích với tên khóa hiện tại. Chưa bảo đảm khôi phục nếu tiến trình dừng giữa các lần ghi, còn kiểm tra phiên bản bền vững. Hoàn tác service.go và service_test.go của provider.

<a id="dz-008"></a>

- [x] **[DZ-008](dezuxkstudio-comprehensive-audit-report.md#dz-008) · P2 · Chênh lệch bộ nhớ có dấu dễ gây hiểu nhầm**
  - Báo chênh lệch tuyệt đối cho growthMiB, phân biệt thiếu dữ liệu với 0, phiên bản hóa mốc đo.
  - **Nghiệm thu** — Thử mốc âm, bằng 0 và dương. Từ −3,72 đến −12,38 phải hiện −8,66 MiB. Từ chối so mốc không tương thích.

  - 23/12 · [Trước](evidence/DZ-008-before.log) thiếu chênh lệch MiB, [sau](evidence/DZ-008-after.log) python -m unittest discover -s scripts -p test_performance_compare.py đạt. Tách phép so sánh, kiểm tra mốc âm, 0, dương, thiếu chỉ số và khác phiên bản. −3,72 → −12,38 cho −8,66 MiB. Tạo mốc v3 riêng, giữ v2. Hoàn tác performance.py, performance_compare.py và test.

**Kết thúc đợt** — Đối chiếu từng byte video, thử mở file thực và xác nhận không còn tệp tải bỏ quên. Chứng minh dự án cũ mở lại được và tác vụ lỗi không phá dữ liệu trước đó.

<a id="dot-1"></a>

## Đợt 1 — Quyền truy cập, tiến trình và đồng bộ



<a id="dz-009"></a>

- [ ] **[DZ-009](dezuxkstudio-comprehensive-audit-report.md#dz-009) · P1 · Chính sách kết nối ra ngoài chưa nhất quán**
  - Rà soát cùng chính sách đích ở kết nối, đổi hướng và proxy, giữ cấu hình nhà cung cấp nội bộ hợp lệ.
  - **Nghiệm thu** — Dùng bộ phân giải và transport giả, kiểm tra ma trận cho phép và từ chối, không gửi yêu cầu ra mạng thật.

  - 23/12 · [Trước](evidence/DZ-009-before.log) go test ./internal/httpclient -run TestCrossOriginNumericHostPolicy -count=1 -v chấp nhận 4 địa chỉ số không chuẩn. [Sau](evidence/DZ-009-after.log) go test -race -count=1 -v ./internal/httpclient ./internal/service/mediagen ./internal/service/provider đạt. Kiểm tra bộ phân giải giả, proxy giả và kết nối nội bộ tường minh. Còn kiểm tra proxy nội bộ khi chuyển hướng và transport tùy chỉnh. Hoàn tác trong httpclient.

<a id="dz-010"></a>

- [x] **[DZ-010](dezuxkstudio-comprehensive-audit-report.md#dz-010) · P1 · Đường dẫn trống có thể trở thành thư mục làm việc**
  - Kiểm tra đầu vào trước chuẩn hóa ở cả hai helper.
  - **Nghiệm thu** — Bảng ca đường dẫn trống, khoảng trắng, gốc, con và ngoài phạm vi trên Windows. Từ chối đúng trước I/O.

  - 23/12 · [Trước](evidence/DZ-010-before.log) go test ./internal/fsutil -run TestEmptySubpaths -count=1 -v chấp nhận đường dẫn trống. [Sau](evidence/DZ-010-after.log) go test -race -count=1 -v ./internal/fsutil đạt cả gốc, con, ngoài phạm vi và khoảng trắng Windows. Hoàn tác path.go và path_test.go.

<a id="dz-011"></a>

- [x] **[DZ-011](dezuxkstudio-comprehensive-audit-report.md#dz-011) · P1 · Vòng đời và phạm vi vé tải, xem trước và cache**
  - Tách mục đích vé, giới hạn bộ nhớ nonce mà vẫn giữ hiệu lực chống dùng lại.
  - **Nghiệm thu** — Dùng đồng hồ giả, kiểm tra hết hạn, HEAD, GET, Range, sai mục đích và đầy kho nonce. Vé dùng một lần không được tiêu thụ bởi yêu cầu không hợp lệ.

  - 23/12 · [Trước](evidence/DZ-011-before.log) go test -count=1 -v ./internal/security ./internal/server/handlers -run TestNonceCapacity\|TestDownloadProbe. HEAD tiêu thụ vé và kho đầy quên nonce. [Sau](evidence/DZ-011-after.log) go test -race -count=1 -v ./internal/security ./internal/server/handlers ./internal/service/editor đạt, hai bài perf riêng. HEAD 200, Range sai 416, Range đúng 206 rồi replay 403. Kho đầy từ chối vé mới, đồng hồ giả xác nhận hết hạn, tách editor_cache khỏi preview. Vé cache cũ cần ký lại. Hoàn tác ticket, media handler, media_cache và test.

<a id="dz-012"></a>

- [ ] **[DZ-012](dezuxkstudio-comprehensive-audit-report.md#dz-012) · P1 · Quyền quản trị Agent và thông tin máy chủ**
  - Áp dụng LockHostAdmin cho ngắt kết nối, hủy đăng nhập và thông tin thư mục.
  - **Nghiệm thu** — Ma trận desktop, quản trị và client hạn quyền. Kiểm tra cả phản hồi và trạng thái Agent sau khi từ chối.

  - 23/12 · [Trước](evidence/DZ-012-before.log) go test -count=1 -v ./internal/realtime/modules -run TestAgentHostControlMatrix. Cả hai lệnh hủy đăng nhập và ngắt kết nối vẫn thành công khi khóa. [Sau](evidence/DZ-012-after.log) go test -race -count=1 -v ./internal/realtime/modules ./internal/contracts ./internal/core đạt. Chặn trước khi gọi service, lọc đường dẫn trong danh sách và sự kiện. Còn xác minh trạng thái phiên Agent đang kết nối và trường đường dẫn bằng fixture. Hoàn tác modules/agent, binaries, contracts/dto và core.

<a id="dz-013"></a>

- [ ] **[DZ-013](dezuxkstudio-comprehensive-audit-report.md#dz-013) · P1 · Thu hồi quyền thư mục, ký URL và I/O Editor, LipSync**
  - Đồng bộ danh sách gốc tin cậy, kiểm tra quyền trước thao tác.
  - **Nghiệm thu** — Thu hồi thư mục mẫu rồi thử ký URL, đọc ghi analysis, metadata, cache, project và LipSync. Không đọc ghi ngoài phạm vi, đường hợp lệ vẫn dùng được.

  - 23/12 · [Trước](evidence/DZ-013-before.log) ký URL vượt guard và LipSync đọc trước kiểm tra. [Race](evidence/DZ-013-after.log) go test -race -count=1 -v trên service/media, mediagen, editor và tools/editor đạt. Lỗi biên dịch trùng dirsMu được sửa, [chạy lại agent và core](evidence/DZ-013-agent.log) đạt. Bỏ qua 6 ca live tùy chọn, 2 perf riêng. Tách danh sách thư mục cấp quyền khỏi workspace, kiểm tra lại trước ký và tải, kiểm tra analysis, metadata, cache, checkpoint và Whisper. Còn bổ sung ca từ chối riêng cho từng đường Editor. Hoàn tác các thay đổi quyền ở agent/access, core, media, editor, analyze_node và lipsync.

<a id="dz-014"></a>

- [ ] **[DZ-014](dezuxkstudio-comprehensive-audit-report.md#dz-014) · P1 · Che dữ liệu nhạy cảm và quyền lưu trữ**
  - Bao phủ metadata, tên hội thoại, phê duyệt và kiểm tra ACL thực trên Windows.
  - **Nghiệm thu** — Gắn chuỗi giả vào từng trường rồi chạy dọn dữ liệu. Kiểm tra DB, log và quyền truy cập bằng tài khoản thử.

  - 23/12 · [SQLite trước](evidence/DZ-014-before.log), [ACL trước](evidence/DZ-014-acl-before.log), [sau](evidence/DZ-014-after.log). go test -race -count=1 -v ./internal/storage/sqlite ./internal/paths với TestRedactChatMessages, TestPrivateDirectoryACL và TestResolveSeparatesDirectoriesAndHonoursOverrides đạt. Dọn title, metadata và payload phê duyệt trong một giao dịch. Kiểm tra DACL thực trên 6 thư mục mới, không thay ACL thư mục cũ. Chưa thử tài khoản Windows thứ hai và log xuyên suốt. Hoàn tác agent_repo, paths, private_* và test.

<a id="dz-015"></a>

- [ ] **[DZ-015](dezuxkstudio-comprehensive-audit-report.md#dz-015) · P1 · Upload chậm, phát proxy và dọn staging đồng thời**
  - Tách giới hạn luồng truyền, giữ chỗ tệp đang dùng, giới hạn dung lượng tạm.
  - **Nghiệm thu** — Giả lập mạng chậm, hủy giữa chừng và chạy dọn song song. So checksum, kiểm tra giới hạn và dọn tệp sau kết thúc.

  - 23/12 · [Trước](evidence/DZ-015-before.log) go test ./internal/server/handlers -count=1 -v -run TestStreamingUpload. [Hồi quy lần đầu](evidence/DZ-015-after.log) nhận 415 thay 413, MultipartReader đặt form đánh dấu trống. [Sau](evidence/DZ-015-fixed.log) go test -race -count=1 -v ./internal/server/... đạt. Kiểm tra nội dung 9 MiB, không lưu form file, làm mới deadline đọc/ghi, chặn GC thư mục đang tải. Chưa mô phỏng đầy đủ mạng chậm, hủy và dọn song song khi chuyển sang pipeline. Hoàn tác media.go, media_test.go, editor_cache.go.

<a id="dz-016"></a>

- [x] **[DZ-016](dezuxkstudio-comprehensive-audit-report.md#dz-016) · P1 · Tiến trình ACP có thể sống sau ứng dụng**
  - Rà soát proc.Start, Release, Wait và tránh gọi taskkill sau khi Job Object đã dừng thành công với tiến trình con.
  - **Nghiệm thu** — CLI giả sinh tiến trình cháu, thử đóng bình thường, hủy và dừng cưỡng bức. Không còn PID thuộc phiên thử.

  - 23/12 · [Trước](evidence/DZ-016-before.log) go test -count=1 -run TestACPProcessTree -v ./internal/service/agent, tiến trình con vẫn chạy khi CLI tự thoát. [Sau](evidence/DZ-016-after.log) go test -race -count=1 -v ./internal/proc ./internal/service/agent -run "TestACPProcessTree|TestKillTree|TestCommand" đạt 3/3 chế độ thoát, hủy, đóng, xác minh bằng handle Windows của tiến trình thử. Dùng proc.Start/Release và tránh taskkill sau khi Job Object đã dừng. Hoàn tác acp_client, proc_windows và acp_process_windows_test.

<a id="dz-017"></a>

- [x] **[DZ-017](dezuxkstudio-comprehensive-audit-report.md#dz-017) · P1 · Đóng ACP và khởi tạo Codex đồng thời**
  - Đồng bộ trạng thái đóng, khởi tạo một lần, thu hồi pipe và tách lượt bị hủy.
  - **Nghiệm thu** — Chạy song song mở, đọc, hủy, đóng với -race. Không treo, không mất phản hồi lượt mới hoặc tạo máy chủ trùng.

  - 23/12 · [Trước](evidence/DZ-017-before.log) 6 lần khởi tạo cho 6 yêu cầu đồng thời, race khi đọc closed. [Sau](evidence/DZ-017-after.log) go test -race -count=3 -timeout 120s -v ./internal/service/agent -run "TestParallelCodexInitialization|TestParallelACPShutdown|TestACPClientProtocol|TestCodexAppServer" đạt. Đồng bộ một lần khởi tạo, chờ đọc pipe, đóng server khi hủy chưa hoàn tất. Hoàn tác acp_client, codex_appserver, service và test.

<a id="dz-018"></a>

- [ ] **[DZ-018](dezuxkstudio-comprehensive-audit-report.md#dz-018) · P1 · Đăng nhập tương tác và tự kiểm tra provider khi đóng**
  - Đồng bộ stdin, hủy phiên đăng nhập, chặn việc mới trước khi chờ.
  - **Nghiệm thu** — Tiêm lỗi bộ đọc và đóng trong khi login hoặc autocheck. Lặp với -race, không panic, không treo.

  - 23/12 · [Trước](evidence/DZ-018-before.log) race khi cấp stdin và nhận việc sau Close. [Sau](evidence/DZ-018-after.log) go test -race -count=3 -timeout 180s -v ./internal/service/agent ./internal/service/provider -run "TestSubmitCode|TestAutoCheckRejects|TestAutoCheckClose|TestCancelLogin|TestPasteCodeLogin|TestFailedLogin" đạt. Khóa truy cập stdin, đóng pipe khi reader dừng và đồng bộ Close với Add. Còn tiêm lỗi reader. Hoàn tác login_interactive, autocheck và test.

<a id="dz-019"></a>

- [ ] **[DZ-019](dezuxkstudio-comprehensive-audit-report.md#dz-019) · P1 · Hàng đợi chặn tác vụ đủ tài nguyên**
  - Đánh giá công bằng giữa GPU, CPU, cache, export, beat DSP, LipSync và Whisper. Đặt giới hạn chờ và đánh giá lại ngân sách RAM.
  - **Nghiệm thu** — Mô phỏng GPU bận và RAM biến động. Kiểm tra hủy, ưu tiên, tiến triển tác vụ nền và hoàn trả tài nguyên khi lỗi.

  - 23/12 · [Trước](evidence/DZ-019-before.log) go test ./internal/resources -run TestCPUProgressWithBusyGPU -count=1 -v hết 200 ms. [Sau](evidence/DZ-019-after.log) go test -race -count=1 -v ./internal/resources ./internal/tools/editor ./internal/runner đạt, CPU tiến triển khi GPU bận. Giới hạn số lần nhường bằng ngân sách CPU, đặt chỗ cho beat và Whisper. Chưa đo riêng LipSync, RAM và độ công bằng dưới tải dài. Hoàn tác resources/manager, beat_dsp, stt_whisper và test.

<a id="dz-020"></a>

- [ ] **[DZ-020](dezuxkstudio-comprehensive-audit-report.md#dz-020) · P1 · Phê duyệt không có hiệu lực hoặc còn treo**
  - Kiểm tra replay đã được cấp quyền, giới hạn pending và đồng bộ trạng thái SQLite.
  - **Nghiệm thu** — Thử approve, reject, retry, mask edit, QC, đổi hội thoại, logout và disconnect. Chỉ chạy một lần sau phê duyệt hợp lệ.

  - 23/12 · [Trước](evidence/DZ-020-before.log) TestApprovalReplayAndDisconnect ghi nhận 0/3 cờ phê duyệt, còn 2 pending sau disconnect. [Sau](evidence/DZ-020-after.log) go test -race -count=1 -v ./internal/service/agent -run "Approval|Disconnect|Logout|StudioMCP" đạt. Đặt cờ khi phát lại thao tác đã duyệt, kiểm tra giới hạn trước ghi DB, từ chối các yêu cầu phiên đang giữ khi ngắt. Còn xác minh bản ghi sau khởi động lại, đổi hội thoại và logout. Hoàn tác approvals, mcp_tools, connection, provider_status cùng test.

<a id="dz-021"></a>

- [x] **[DZ-021](dezuxkstudio-comprehensive-audit-report.md#dz-021) · P1 · Quy tắc kiểm tra đầu vào và thời gian chờ không đồng nhất**
  - Dùng chung validation cho graph và node đơn, xác định mốc Retry-After.
  - **Nghiệm thu** — So lỗi cùng input, dùng đồng hồ giả cho 429 và RequestGapMs. Không chạy node sai hoặc cộng chờ hai lần.

  - 23/12 · [Trước](evidence/DZ-021-before.log) graph chạy cả hai input sai và Retry-After dịch lastStart sai. [Sau](evidence/DZ-021-after.log) go test -race -count=1 -v ./internal/engine ./internal/service/workflow ./internal/service/mediagen đạt. Graph trả đúng mã và thông báo như node đơn, không gọi node. Dùng mốc lastStart cố định kiểm tra độc lập thời gian chờ và test 429 hiện có. Hoàn tác engine/graph, registry, mediagen/limiter và test.

<a id="dz-022"></a>

- [x] **[DZ-022](dezuxkstudio-comprehensive-audit-report.md#dz-022) · P1 · Kết nối lại có thể giữ timer và yêu cầu cũ**
  - Dọn pending khi send lỗi, giới hạn ping, hủy vòng chờ và thêm backoff.
  - **Nghiệm thu** — Socket giả qua closing, mất kết nối và kết nối lại 100 lần. Số timer và pending trở về mức ban đầu.

  - 23/12 · [Trước](evidence/DZ-022-before.log) WebSocket.send ném lỗi giữ hai timer thay vì một. [Sau](evidence/DZ-022-after.log) npm exec --offline -- vitest run src/lib/rtClient src/features/connection đạt 29 ca, npm run typecheck đạt. 100 lần kết nối, send lỗi, disconnect về 0 timer. Giới hạn ping đang chờ và hủy vòng chờ bridge với backoff. Hoàn tác rtClient và features/connection.

<a id="dz-023"></a>

- [ ] **[DZ-023](dezuxkstudio-comprehensive-audit-report.md#dz-023) · P1 · Lệch ID, has_audio và thao tác khi xung đột**
  - Đồng bộ ID và mặc định Go/TS, phục hồi từ bản đã xác nhận, bảo toàn ranh giới undo.
  - **Nghiệm thu** — Hai client cùng split, sửa tiếp, offline, thiếu revision, ERR_CONFLICT, undo và redo. So tài liệu cuối, mọi thao tác được xác nhận hoặc báo lỗi rõ.

  - 23/12 · [Trước](evidence/DZ-023-before.log) Vitest optimisticOps.test.ts thất bại khi xóa phần vừa split bằng ID chuẩn và khi has_audio bị lược. [Sau](evidence/DZ-023-after.log) npm test -- src/features/editor đạt 86 test, npm run typecheck đạt. Test ID cũ kiểm tra tiền tố tạm đã đổi sang so đúng c1-part của Go. Còn kiểm tra hai client offline và xung đột, lịch sử. Hoàn tác optimisticOps.ts và test.

**Kết thúc đợt** — Chạy kiểm thử với quyền thấp và quyền hợp lệ, kiểm tra song song bằng task test:race. Không còn thao tác trái quyền đã xác nhận, job mồ côi hoặc chỉnh sửa bị bỏ âm thầm.

<a id="dot-2"></a>

## Đợt 2 — Nghiệp vụ Studio, Editor và xuất video

<a id="dz-024"></a>

- [ ] **[DZ-024](dezuxkstudio-comprehensive-audit-report.md#dz-024) · P1 · Hàng đợi watermark gửi auto ngoài tập chế độ hợp lệ**
  - Thống nhất chế độ giữa Studio và node, kiểm tra vùng xóa.
  - **Nghiệm thu** — Chạy queue đến file đầu ra với delogo, crop, mặc định, vùng sai. FFprobe xác nhận hình tiếng, lỗi phải rõ và không báo thành công giả.

  - 23/12 · [Trước](evidence/DZ-024-before.log) queue bị từ chối auto, FFmpeg lỗi ở mép 0. [Sau](evidence/DZ-024-after.log) go test -race -count=2 theo nhóm Watermark, TestStudioQueuePollLimitsRetryApprovalAndAllJobKinds và TestListAfterRestoreShowsModels đạt cả ba gói. Queue dùng delogo, đọc được auto cũ, lỗi gắn kết quả làm job thất bại. Node chừa biên 1 px, FFprobe thấy video và audio ở mặc định, crop và delogo, vùng sai trả validation. Queue thử bằng workflow giả kiểm tra spec, còn thiếu kiểm thử xuyên suốt queue thật. [Race đợt 1](evidence/phase1-race.log) lỗi build khi đổi import và dọn profile, đã cô lập CLI giả cho Agent, cần chạy lại toàn bộ. Hoàn tác queue_enqueue_phase2.go, queue_worker.go, video_node.go và test liên quan.

<a id="dz-025"></a>

- [ ] **[DZ-025](dezuxkstudio-comprehensive-audit-report.md#dz-025) · P1 · Ghép TTS có thể chọn sai luồng âm thanh**
  - Phân biệt nhãn bộ lọc và chỉ số luồng FFmpeg.
  - **Nghiệm thu** — Video câm hoặc có tiếng, TTS ngắn và dài, freeze, trim, speed up. FFprobe xác nhận số luồng và thời lượng, nghe kiểm tra.

  - 23/12 · [Trước](evidence/DZ-025-before.log) lỗi nhãn 1:a ở hai ca freeze. [Sau](evidence/DZ-025-after.log) go test ./internal/tools/studio -run TestRealDubMapping -count=1 đạt 12 ca video có và không tiếng, thoại 0,6 hoặc 1,4 giây trên hình 1 giây, freeze, trim và speed_up. FFprobe xác nhận đúng hai luồng và thời lượng sai lệch tối đa cho phép 80 ms. Chưa nghe thủ công. Hoàn tác tts_dub_mux.go và real_mux_test.go.

<a id="dz-026"></a>

- [ ] **[DZ-026](dezuxkstudio-comprehensive-audit-report.md#dz-026) · P1 · WaitForQueue và chi phí TTS, dub, LipSync**
  - Trả danh sách job nhất quán, đối soát ID và đơn vị tính tiền.
  - **Nghiệm thu** — Đối chiếu sổ mẫu khi hoàn tất, timeout, nhiều thoại, retry và hủy. Không thiếu hoặc tính trùng.

  - 23/12 · [Trước](evidence/DZ-026-before.log) 0,125 + 0,25 chỉ còn 0,25 USD. QueueSnapshot đã trả jobs khi hết pending. [LipSync](evidence/DZ-026-lip-before.log) tự tính một giây. Đã cộng tiền cùng transaction, giữ tổng khi ghi trạng thái, dùng chung ID TTS và mux, đo thời lượng qua FFprobe trong core, chưa đo được thì ghi 0 và không tự tính phí. [Sau](evidence/DZ-026-after.log) go test -race nhóm WaitForQueue, LipSync, Cost, Billing, Dub, Retry, Cancel đạt ở Studio, mediagen và SQLite, core chỉ biên dịch. Còn đối soát trực tiếp sổ retry, hủy và dub nhiều thoại, chi phí chưa biết cần đối chiếu nhà cung cấp. Hoàn tác các thay đổi billing, stages_media, studio_phase2_repo, mediagen và core.

<a id="dz-027"></a>

- [x] **[DZ-027](dezuxkstudio-comprehensive-audit-report.md#dz-027) · P1 · Đường dẫn ASS, LUT và tỷ lệ nguồn**
  - Kiểm tra escape đúng lớp FFmpeg và chấp nhận mặc định source.
  - **Nghiệm thu** — Chạy ma trận FFmpeg thật với Unicode, dấu nháy, khoảng trắng và ổ đĩa Windows. So hình, phụ đề và tỷ lệ.

  - 23/12 · [Trước](evidence/DZ-027-before.log) source bị DTO từ chối. Giữ nguyên escape sau khi kiểm tra FFmpeg thật. [Sau](evidence/DZ-027-after.log) go test ./internal/tools/editor -run TestRealFilterPathsAndSource -count=1 đạt, source giữ 320×180, ASS và LUT trên ba kiểu đường dẫn cho cùng MD5 khung hình và khác nền trống. Hoàn tác editor_dto.go và test tương ứng.

<a id="dz-028"></a>

- [x] **[DZ-028](dezuxkstudio-comprehensive-audit-report.md#dz-028) · P1 · Chọn encoder, probe lỗi và hủy export**
  - Không lưu vĩnh viễn probe thất bại, không khởi chạy lại sau hủy.
  - **Nghiệm thu** — Mô phỏng NVENC, QSV, AMF, CPU, timeout và hủy. Kiểm tra thứ tự, số lần thử và đầu ra trên thiết bị hỗ trợ.

  - 23/12 · [Probe](evidence/DZ-028-before.log) và [thứ tự](evidence/DZ-028-order-before.log) tái hiện cache sai và bỏ QSV/AMF. [Sau](evidence/DZ-028-after.log) go test -race ./internal/tools/editor -run "Encoder|FakeFFmpeg" đạt, không lưu probe lỗi, auto thử NVENC → QSV → AMF → libx264 theo khả dụng, hủy chỉ gọi một lần. [Thiết bị](evidence/DZ-028-device.log) FFmpeg testsrc2 320×180 ba khung chạy được NVENC và libx264, QSV thiếu phiên MFX và AMF thiếu DLL, đã mô phỏng nhánh lỗi. Hoàn tác encoder_detect.go, export_node.go và test.

<a id="dz-029"></a>

- [ ] **[DZ-029](dezuxkstudio-comprehensive-audit-report.md#dz-029) · P1 · Chuyển cảnh, freeze và đoạn cắt rất ngắn**
  - Giữ transform khi xfade, giới hạn frame và số đoạn ramp theo thời lượng.
  - **Nghiệm thu** — So khung tham chiếu đầu, giữa, cuối chuyển cảnh, clip dưới 63 ms và freeze. Không lệch vị trí hay mất khung.

  - 23/12 · [Trước](evidence/DZ-029-before.log) mất fade đầu và vị trí clip sau, clip 40 ms bị che hoàn toàn, ramp chia 16 đoạn. [Sau](evidence/DZ-029-after.log) FFmpeg 25 fps kiểm tra RGB đầu, giữa, cuối và clip một khung. Dịch từng clip trước xfade, bỏ chuyển cảnh khi chỉ đủ một khung, giới hạn số đoạn theo FPS, freeze dùng trim=end_frame=1. [Lần race đầu](evidence/DZ-029-race.log) test thứ tự còn tìm select, đã cập nhật kiểm tra chính xác trim và thêm kiểm chứng 10 khung freeze giống nhau. [Hồi quy](evidence/DZ-029-regression.log) go test -race ./internal/tools/editor -count=1 đạt. Còn kiểm tra ramp tốc độ thấp và FPS lẻ. Hoàn tác export_phase2.go, export_node.go và test.

<a id="dz-030"></a>

- [ ] **[DZ-030](dezuxkstudio-comprehensive-audit-report.md#dz-030) · P1 · Split, trim, roll, overwrite và phụ đề ripple**
  - Bảo toàn đường cong tốc độ, zoom, fade và mốc phụ đề khi cắt.
  - **Nghiệm thu** — So frame và âm lượng hai phía điểm cắt, kiểm tra phụ đề và undo/redo trả tài liệu ban đầu.

  - 23/12 · [Trước](evidence/DZ-030-before.log) split và trim khởi động lại hiệu ứng, ripple xóa phụ đề. [Sau](evidence/DZ-030-after.log) go test -race ./internal/domain/editor -count=1 đạt, kiểm tra tốc độ tuyến tính, zoom và fade hai nửa cùng mốc từ sau ripple. Dùng chung sliceEffects cho trim, split, overwrite và roll. Còn kiểm chứng ramp smooth, cắt trong fade, âm lượng, khung hình và undo/redo. Hoàn tác cuts.go, cuts_test.go và operations.go.

<a id="dz-031"></a>

- [x] **[DZ-031](dezuxkstudio-comprehensive-audit-report.md#dz-031) · P1 · Kết quả phân tích có thể mất khi đang chỉnh sửa**
  - Hợp nhất kết quả theo media và phiên bản hoặc thông báo xung đột.
  - **Nghiệm thu** — Giả lập STT chậm, sửa clip khác rồi xóa media nguồn. Không ghi nhầm, không gọi lại tính phí âm thầm.

  - 23/12 · [Trước](evidence/DZ-031-before.log) ERR_CONFLICT khi revision đổi 2 → 3 và ghi cache khi media đã bị xóa. [Sau](evidence/DZ-031-after.log) go test -race ./internal/service/editor -run 'AnalysisDuringEdit|AnalyzeMedia' đạt. Giả lập sửa track hoặc xóa nguồn trong lúc STT chạy, mỗi ca gọi đúng một lần. Khóa lại dự án, đối chiếu ID, đường dẫn, asset và thời lượng rồi áp dụng trên revision mới. Không phát hiện nội dung bị thay ngoài ứng dụng với cùng metadata. Hoàn tác service.go và service_phase23.go cùng test.

<a id="dz-032"></a>

- [ ] **[DZ-032](dezuxkstudio-comprehensive-audit-report.md#dz-032) · P1 · Chuyển cảnh, đồng hồ phát và chất lượng tự động**
  - Rà prewarm, timestamp sau trim, chất lượng khi đổi tài liệu, đồng bộ hình tiếng và LUT.
  - **Nghiệm thu** — Preview clip đã cắt, sửa lúc phát, tạm ẩn rồi mở lại. So âm chuẩn và các khung chuyển cảnh với export.

  - 23/12 · [Trước](evidence/DZ-032-before.log) prewarm về đầu clip, rAF bị tạo lại khi sửa và nhảy 5 giây, [WebGL](evidence/DZ-032-gl-before.log) thiếu transform đi ra. Đã ánh xạ theo thời gian nguồn, giữ rAF khi sửa, kẹp bước 100 ms, giảm ngưỡng đồng bộ và tách lớp đi ra có grade/LUT. [Sau](evidence/DZ-032-editor.log) npm test -- src/features/editor đạt 89 test, [typecheck](evidence/DZ-032-ts.log) đạt sau khi sửa Array.at trong test. Còn đo A/V và so màu WebView2 thật, nhất là khi lớp trong suốt. Hoàn tác PreviewViewer, usePreviewPlayback, videoPool, webglCompositor và test liên quan.

<a id="dz-033"></a>

- [ ] **[DZ-033](dezuxkstudio-comprehensive-audit-report.md#dz-033) · P1 · Mất WebGL, URL hết hạn và bộ nhớ giải mã**
  - Khôi phục context, giải phóng texture và cache khi đóng, giới hạn PCM và gia hạn URL.
  - **Nghiệm thu** — Mô phỏng mất context, hết hạn, MP3 dài và đổi dự án nhiều lần. Màu và âm thanh phục hồi, không dùng tài sản phiên cũ.

  - 23/12 · [Trước](evidence/DZ-033-before.log) 4 test lỗi. [Sau](evidence/DZ-033-after.log) 35 test WebAudioEngine, useEditorStore, WebGL và SignedMediaURL đạt, [typecheck](evidence/DZ-033-ts.log) đạt. Chờ phục hồi WebGL 3 giây trước khi chuyển canvas, giải phóng canvas và cache theo dự án, dùng SignedMediaSession gia hạn vé, ước lượng PCM stereo trước khi tải. Còn kiểm tra GPU thật, cache texture nhiều lớp, âm thanh nhiều kênh và đổi dự án liên tục. Hoàn tác thay đổi PreviewViewer, store, WebAudioEngine và WebGL của mục này.

<a id="dz-034"></a>

- [ ] **[DZ-034](dezuxkstudio-comprehensive-audit-report.md#dz-034) · P1 · Danh sách ảo, ảnh ký URL và trạng thái Studio**
  - Dọn observer, giới hạn cache chiều cao, gom yêu cầu ảnh, hủy timer cũ và giữ vị trí phát.
  - **Nghiệm thu** — Chuyển rỗng sang có dữ liệu, cuộn log dài, đổi tập nhanh, xem 50 shot, gia hạn vé. Không trống danh sách, lẫn tập hay tua lại.

  - 23/12 · [Trước](evidence/DZ-034-before.log) lỗi observer và queue, [media](evidence/DZ-034-media-before.log) 50 ký ngoài màn hình và mất vị trí 7 giây. [Sau](evidence/DZ-034-media-after.log) 43 test đạt, [typecheck](evidence/DZ-034-media-types.log) đạt. Đo lại khi có dữ liệu, bỏ quan sát hàng rời DOM, lọc cache theo khóa, ký ảnh trong viewport, giữ vị trí phát, chặn kết quả queue và stage cũ, dọn timer. Còn chạy cuộn dài và kiểm tra những thao tác Studio khác khi chuyển tập. Hoàn tác VirtualList, SignedStudioMedia, projectSlice, queueSlice, stageSlice và test.

<a id="dz-035"></a>

- [ ] **[DZ-035](dezuxkstudio-comprehensive-audit-report.md#dz-035) · P1 · Chọn file, thông số video và trạng thái Agent**
  - Rà picker WebView2, resolution, duration, badge nguồn, streaming chat và tiến độ binary.
  - **Nghiệm thu** — Chọn và hủy tệp nhiều lần, đổi model, so payload với UI, stream dài và tải công cụ thành công hoặc lỗi. Hiển thị đúng trạng thái cuối.

  - 23/12 · [Trước](evidence/DZ-035-before.log) sai payload resolution/duration, nhãn OAuth và tiến độ binary không kết thúc. [Sau](evidence/DZ-035-after.log) 3 test đạt. [Bộ 145 test](evidence/DZ-035-suite.log) gồm 10.000 mảnh chat, thử chọn tệp và hủy 5 lần qua bridge giả. [Go race](evidence/DZ-035-go.log) đạt desktop, binaries, contracts. [Sinh hợp đồng](evidence/DZ-035-generate.log), [typecheck ban đầu](evidence/DZ-035-types.log) thiếu mock bridge, [chạy lại](evidence/DZ-035-types-after.log) đạt. Desktop dùng dialog native chỉ đọc tệp đã chọn, giới hạn script 4 MiB, ảnh theo cấu hình upload, truyền base64. Còn thử WebView2 thật và đo bộ nhớ ảnh lớn. Hoàn tác bridge, hợp đồng, downloader, bootstrap và các tính năng UI của mục này, chạy lại task generate.

**Kết thúc đợt** — Dựng và xuất dự án mẫu từ nhập media tới mở lại thành phẩm. So thời lượng, khung hình, mức âm, phụ đề, lựa chọn phiên bản và chi phí.

- 23/12 · [task test:race](evidence/phase2-race.log) đạt 55 gói có test. [task check lần đầu](evidence/phase2-check.log) lỗi hook và cache VirtualList, [lần hai](evidence/phase2-check-retry.log) cảnh báo ref. [Sau sửa](evidence/phase2-check-final.log) đạt build frontend, lint, định dạng, go test ./..., 481 test Vitest và hai audit phụ thuộc. jsdom báo thiếu mô phỏng play/pause/load, không dùng các test này làm bằng chứng phát thật.

- 23/12 · [task build và task build:server](evidence/phase2-build.log) đạt trên bản sao mã nguồn trong thư mục tạm, desktop 41.148.928 byte và server 23.797.760 byte. Không chạy -clean tại workspace có ứng dụng đang mở.

<a id="dot-3"></a>

## Đợt 3 — Hiệu năng, độ bền và giao diện

- 23/12 · Mốc v3 trên RTX 3060 trước đợt tối ưu. [Quick](evidence/phase2-quick.log), [full](evidence/phase2-full.log), [soak 60 giây](evidence/phase2-soak.log) đều đạt. 4K 99,99 FPS, p95 10,2 ms, VRAM 789,27 MiB, private 1.247,54 MiB. Soak 1080p tăng 3,01 MiB, không rớt khung. Chưa thay thế kết quả thử 4 và 8 giờ.

<a id="dz-036"></a>

- [ ] **[DZ-036](dezuxkstudio-comprehensive-audit-report.md#dz-036) · P1 · Dung lượng tải ban đầu, số RPC và thời gian kết nối**
  - Đo khởi động nguội đến khi thao tác được, phân tích store, i18n, Zod và Agent trước khi tách.
  - **Nghiệm thu** — So tải lần đầu, cache ấm, reconnect, hai ngôn ngữ và Agent đóng hoặc mở. Đếm RPC, byte preload và độ trễ, không chỉ kích thước gói lớn nhất.

  - 23/12 · [Trước 1](evidence/DZ-036-before-1.log), [2](evidence/DZ-036-before-2.log), [3](evidence/DZ-036-before-3.log) và [sau 1](evidence/DZ-036-after-1.log), [2](evidence/DZ-036-after-2.log), [3](evidence/DZ-036-after-3.log) bằng node frontend/scripts/benchmark-startup.mjs sau npm run build. Edge headless với WS giả, cache lạnh đến nút Agent trung vị 421,7 → 397 ms, tài nguyên 932.566 → 698.296 byte (−25,1%), RPC đầu 14 → 13, reconnect 16 → 13. Ba lượt tải ấm mỗi phiên EN/VI 62/63,5/48,8 → 58,1/55,7/60,2 ms, lượt cuối chậm hơn, chưa kết luận tăng tốc đồng đều. Zod mini, tải Markdown khi có nội dung, đăng ký store khi truy cập, chỉ tải thư mục khi mở Connections. [Build](evidence/DZ-036-build.log), [314 test](evidence/DZ-036-tests.log) đạt. Agent đóng/mở khi reconnect, còn đo WebView2 với backend thật. Hoàn tác bootstrap, projectStores và đăng ký, protocol, AgentDrawer, AgentMessageList.

<a id="dz-037"></a>

- [ ] **[DZ-037](dezuxkstudio-comprehensive-audit-report.md#dz-037) · P2 · Bộ nhớ khi xem trước 4K và nhiều lớp**
  - Đo riêng framebuffer, chữ, texture và cache frame trước khi thay đổi độ phân giải hoặc khử răng cưa.
  - **Nghiệm thu** — So 1080p và 4K, một và nhiều lớp, phát và dừng. Đo FPS, p95, VRAM, RAM, ảnh đối chiếu và chất lượng xuất.

  - 23/12 · WebView2 GPU 10s, 4K hai caption [trước](evidence/DZ-037-before-multi.log) → [sau](evidence/DZ-037-final-multi.log) 1177,54 → 696,56 MiB, 2976 → 316 uploads. Checksum 3985685573 giữ nguyên. Dùng chung canvas chữ và cache tối đa 4 texture. [Test](evidence/DZ-037-test-final.log). Còn đo nhiều video và pause.

<a id="dz-038"></a>

- [ ] **[DZ-038](dezuxkstudio-comprehensive-audit-report.md#dz-038) · P2 · Cập nhật Inspector và Gizmo khi phát**
  - Đo số lần React commit, thu hẹp đăng ký đồng hồ nếu cần.
  - **Nghiệm thu** — Profiler khi chọn và bỏ chọn, có và không có keyframe, gizmo ẩn và hiện. Chỉ báo vẫn đúng và thời gian render không tăng.

  - 23/12 · React Profiler 30 tick [trước](evidence/DZ-038-before.log) và [sau](evidence/DZ-038-after.log). Static Inspector và Gizmo 30 → 0, keyframe Inspector và Gizmo hiện khi pause giữ 30. Đọc thời gian trực tiếp khi thêm điểm. [91 test](evidence/DZ-038-editor.log) qua. Cần đo lại chi phí keyframe 38 → 47 ms.

<a id="dz-039"></a>

- [x] **[DZ-039](dezuxkstudio-comprehensive-audit-report.md#dz-039) · P2 · Chi phí giải mã các đoạn cuối video dài**
  - Đo input seek và tái sử dụng nguồn nếu giữ độ chính xác.
  - **Nghiệm thu** — Xuất 10 đoạn gần cuối video 5 phút, gồm đoạn ngoài keyframe. So frame đầu cuối, sync tiếng và thời gian.

  - 23/12 · BenchmarkLateCuts MP4 H264/AAC 300s, 10 đoạn 800ms lệch keyframe. [3,721s](evidence/DZ-039-before.log) → [0,773s](evidence/DZ-039-after.log). Cả 10 hash framemd5 gồm PTS, hình và tiếng trùng. Seek input theo bội 8s chừa ≥2s, giữ trim, loại reverse/ramp. Chưa gộp nguồn do mốc seek độc lập. [go test editor](evidence/DZ-039-test.log) qua.

<a id="dz-040"></a>

- [ ] **[DZ-040](dezuxkstudio-comprehensive-audit-report.md#dz-040) · P2 · Kéo clip và quét chọn gây tính lại bố cục**
  - Đo lượt đọc ghi DOM, gom cập nhật theo frame khi cần.
  - **Nghiệm thu** — Kéo, chọn vùng, cuộn và zoom dự án lớn. So tập clip chọn, độ trễ nhập và số lần layout.

  - 23/12 · Gom mousemove theo rAF, flush khi thả và hủy khi cleanup. 61 sự kiện kéo [61 lần đọc lane](evidence/DZ-040-before.log) → [≤2, giữ đích v2, 17 test qua](evidence/DZ-040-after.log). Còn đo marquee, scroll, zoom và latency dự án lớn.

<a id="dz-041"></a>

- [ ] **[DZ-041](dezuxkstudio-comprehensive-audit-report.md#dz-041) · P2 · Chi phí truy vấn sổ cái, phê duyệt, chat và tìm media**
  - Đo kế hoạch truy vấn, cân nhắc GROUP BY, chỉ mục, phân trang và giao dịch đọc nhất quán.
  - **Nghiệm thu** — So tổng chi phí và thứ tự trước sau trên 1.000 và 100.000 dòng. Thử tìm % và _, ghi đồng thời và hội thoại dài.

  - 23/12 · [Trước](evidence/DZ-041-before.log) 100k dòng 84,70ms, [GROUP BY đơn lẻ](evidence/DZ-041-after.log) 114,63ms, [migration 028 có index](evidence/DZ-041-final.log) 26,43ms. Tổng 1k và 100k khớp, escape LIKE và đọc count/page cùng transaction. Bổ sung index approvals. Còn thử ghi đồng thời, thứ tự và chat dài. Giữ lịch sử đầy đủ vì buildTurnPrompt dùng mọi tin user/assistant.

<a id="dz-042"></a>

- [x] **[DZ-042](dezuxkstudio-comprehensive-audit-report.md#dz-042) · P2 · WAL, khóa ghi, liên kết mồ côi và JSON hỏng**
  - Đánh giá checkpoint, kiểu giao dịch, khóa ngoại và xử lý lỗi giải mã.
  - **Nghiệm thu** — DB bộ nhớ và đĩa, nhiều reader và writer, xóa credential, mở lại sau dừng. Kiểm tra integrity_check, foreign_key_check và dung lượng WAL sau nghỉ.

  - 23/12 · [Trước](evidence/DZ-042-before.log) FK bộ nhớ 0, 1 link mồ côi, JSON lỗi bị bỏ qua. Bật FK, IMMEDIATE cho writer đĩa, journal_size_limit 16MiB sau checkpoint, giữ auto-checkpoint SQLite, xóa link trong transaction, trả Integrity. [Suite](evidence/DZ-042-after.log) và [race](evidence/DZ-042-race.log) qua, 6 reader, 4 writer ở test riêng, WAL 4.120.032 byte, mở lại integrity_check ok, foreign_key_check sạch.

<a id="dz-043"></a>

- [x] **[DZ-043](dezuxkstudio-comprehensive-audit-report.md#dz-043) · P2 · Timeout, HTTP/2 và HTTP client dự phòng**
  - Kiểm tra transport của các đường tải, giữ tương thích máy chủ chỉ hỗ trợ HTTP/1.1.
  - **Nghiệm thu** — Máy chủ thử HTTP/1.1 và HTTP/2, TLS chậm, hủy request. Kết thúc có giới hạn, không mất chính sách client.

  - 23/12 · [Tái hiện](evidence/DZ-043-before.log) TLS không giới hạn, chỉ HTTP/1.1. ForceAttemptHTTP2, TLS 10s, ExpectContinue 1s, fallback dùng chung chính sách. [3 package qua](evidence/DZ-043-after.log) gồm local TLS HTTP/1.1, HTTP/2, handshake treo và context timeout.

<a id="dz-044"></a>

- [ ] **[DZ-044](dezuxkstudio-comprehensive-audit-report.md#dz-044) · P2 · Ghi keyring nhiều phần và chuyển đổi kho bí mật**
  - Đồng bộ thao tác, tách khóa thử và xác nhận dữ liệu đích trước khi dọn.
  - **Nghiệm thu** — Kho thử có dữ liệu giả, mở hai phiên và dừng giữa chừng. Đọc đủ sau khởi động lại, không xóa dữ liệu chưa chuyển.

  - 23/12 · [Trước](evidence/DZ-044-before.log) mất nguồn khi đích trả sai và probe đè khóa cũ. [Race qua](evidence/DZ-044-after.log) hai instance mock ghi/đọc 5000 byte, xác minh đích trước xóa nguồn, mở lại sau lỗi, probe ngẫu nhiên. Đồng bộ trong tiến trình. Còn thử hai process và dừng đột ngột. Giữ file rỗng tránh xóa dữ liệu process khác vừa ghi.

<a id="dz-045"></a>

- [x] **[DZ-045](dezuxkstudio-comprehensive-audit-report.md#dz-045) · P2 · PDF nhiều font và bảng CMap lớn**
  - Giới hạn tổng dữ liệu, tái sử dụng regex và dừng ở giới hạn ký tự.
  - **Nghiệm thu** — Đối chiếu PDF thường và nhiều font, kiểm tra thời gian, bộ nhớ, kết quả cắt ngắn và hủy.

  - 23/12 · BenchmarkSharedFonts 200 font cùng CMap, 3 lượt [trước](evidence/DZ-045-before.log) 25,75 ms và 25.472.405 B → [sau](evidence/DZ-045-after.log) 2,83 ms và 220.333 B, giữ sam/truncated. Regex dùng chung, 262144 ánh xạ/tài liệu, chặn tràn uint32, dừng giữa trang và truyền context MCP. Suite docparse, go test ./internal/service/agent -run Document qua. Hủy ở ranh giới font/trang, chưa ngắt giữa stream.

<a id="dz-046"></a>

- [ ] **[DZ-046](dezuxkstudio-comprehensive-audit-report.md#dz-046) · P2 · Log, xoay tệp, giới hạn request và phát qua trình duyệt**
  - Giảm log Range thừa, xử lý file bị khóa, dọn crash dump theo chính sách và rà CORS.
  - **Nghiệm thu** — Thử HEAD, Range, preflight và ngưỡng IP với client nội bộ. Không mất log lỗi, không xóa trắng trạng thái do đầy bộ nhớ.

  - 23/12 · [Trước](evidence/DZ-046-before.log) CORS thiếu header và limiter mất trạng thái. [Sau](evidence/DZ-046-after.log) HEAD/OPTIONS, GET 206 debug, 416 info, bucket tràn dùng chung và rotation qua. Hoãn retry rotation 1s sau lỗi. Chưa kiểm tra khóa Windows, chưa dọn crash dump do thiếu chính sách lưu.

<a id="dz-047"></a>

- [x] **[DZ-047](dezuxkstudio-comprehensive-audit-report.md#dz-047) · P2 · Cấu hình thời gian gia hạn, origin và số không hữu hạn**
  - Kiểm tra bất biến khi nạp và cập nhật cấu hình.
  - **Nghiệm thu** — Thử TTL ngắn, skew sát biên, wildcard và NaN hoặc Inf. Lỗi rõ, cấu hình hợp lệ giữ nguyên.

  - 23/12 · [Tái hiện](evidence/DZ-047-before.log) wildcard host, skew ≥ TTL và NaN/Inf. [go test ./internal/config qua](evidence/DZ-047-after.log) mọi float Studio, TTL 1s/1m/2m, skew lỗi về min(mặc định,TTL/2), giữ wildcard cổng localhost và chính sách server có token.

<a id="dz-048"></a>

- [ ] **[DZ-048](dezuxkstudio-comprehensive-audit-report.md#dz-048) · P2 · Tệp tạm, bản sao proxy và PCM lớn**
  - Quản lý vòng đời frame, LUT, waveform, proxy và analysis, giới hạn đọc PCM.
  - **Nghiệm thu** — Nhập, trích frame, xóa, undo, đóng mở lại và hủy giữa chừng. Không xóa nguồn hay file còn tham chiếu, đo đĩa và RAM.

  - 23/12 · PCM 230,4MB [207,9ms, 230535360 B/op](evidence/DZ-048-before.log) → [110,3ms, 183952 B/op](evidence/DZ-048-after.log). Checksum khớp, đối chiếu thuật toán cũ và cancel. Proxy/strip dùng renameWithRetry cùng thư mục. Còn dọn frame, LUT và cache theo tham chiếu undo/reopen.

<a id="dz-049"></a>

- [ ] **[DZ-049](dezuxkstudio-comprehensive-audit-report.md#dz-049) · P2 · Tổng bộ nhớ lịch sử, khóa dự án và job cache lặp**
  - Đo tổng nhiều dự án, gộp việc trùng và thu hồi khóa khi hết người chờ.
  - **Nghiệm thu** — Mở sửa đóng 10 dự án, enqueue trùng và xóa. So số probe, worker, khóa và lịch sử còn dùng được.

  - 23/12 · 10 project [20 job, 10 khóa](evidence/DZ-049-before.log) → [race qua](evidence/DZ-049-after.log) 10 job và 0 khóa kể cả hủy chờ. Dùng metadata có đủ codec thay probe lặp. Còn đo worker, probe và tổng history thực tế trước khi đổi giới hạn.

<a id="dz-050"></a>

- [ ] **[DZ-050](dezuxkstudio-comprehensive-audit-report.md#dz-050) · P2 · Chi phí ApplyOperations, Undo, delta và mốc 8 MiB**
  - Đo clone, JSON, so sánh, đọc ghi và lượng dữ liệu truyền trước khi tối ưu.
  - **Nghiệm thu** — Đo 1k đến 50k clip và JSON ngay dưới, đúng, trên 8 MiB. Thử sửa đơn, nhiều track, phụ đề, undo, redo. So tài liệu và nhật ký sau mở lại.

  - 23/12 · BenchmarkDiffIDs 1k/10k/50k [trước](evidence/DZ-050-before.log) 2,58/22,40/126,53 ms → [sau](evidence/DZ-050-after.log) 0,60/6,22/34,21 ms. 50k 112,9 → 3,5 MB/op. So pointer DeepEqual, fallback JSON để giữ omitempty. Test ngưỡng 8MiB ±1 qua, chưa đổi trần. Còn đo đầy đủ Apply/Undo/delta.

<a id="dz-051"></a>

- [ ] **[DZ-051](dezuxkstudio-comprehensive-audit-report.md#dz-051) · P2 · Ghép cửa sổ export, phát hiện cảnh và lỗi ghi Windows**
  - Rà tiến độ, fade, AAC và Opus, lấy mẫu toàn video, thay file an toàn và xử lý mất project.json.
  - **Nghiệm thu** — So xuất một và nhiều cửa sổ bằng tín hiệu chuẩn. Tiến độ không lùi, không đứt âm, có cảnh cuối. Khi đích bị khóa giữ bản cũ và báo lỗi.

  - 23/12 · [Tái hiện](evidence/DZ-051-before.log) mất đích, overwrite đua và thiếu project.json. [Test qua](evidence/DZ-051-after.log) MoveFile nếu đích chưa tồn tại, rename retry khi overwrite, checkpoint mới khi thiếu. Phân progress theo cửa sổ và dùng fps=9/duration khi probe được. Còn kiểm chứng cảnh cuối, fade/priming AAC Opus và khóa file.

<a id="dz-052"></a>

- [ ] **[DZ-052](dezuxkstudio-comprehensive-audit-report.md#dz-052) · P2 · Đăng ký đầu ra tùy chỉnh và retry job**
  - Đồng bộ quyền thư mục, tuổi lần thử và khóa chống tạo trùng.
  - **Nghiệm thu** — Thử đầu ra trong và ngoài gốc được phép, job timeout rồi retry hai lần. Chỉ có một kết quả hợp lệ, không tính phí lặp.

  - 23/12 · [Trước](evidence/DZ-052-before.log) retry giữ mốc cũ, enqueue lần 2 tạo trùng. [Sau](evidence/DZ-052-after.log) làm mới StartedAt, giữ remote ID và khóa successor theo ID lần trước, đọc lại khi conflict. [Test root](evidence/DZ-052-media.log) qua, chưa xác minh mọi tool xuất thư mục riêng hoặc hóa đơn nhiều lần retry. Bổ sung [test pause cũ ghi đè job thành công](evidence/DZ-052-stale-before.log). Chỉ ghi trường điều khiển nếu thời gian, remote ID và trạng thái hợp lệ, trả conflict khi đã thay đổi. [Studio và SQLite qua](evidence/DZ-052-stale-after.log). [Hồi quy toàn dự án](evidence/phase4-check.log) phát hiện resume hợp lệ bị từ chối sau cập nhật worker. Đã tách resume khỏi retry, giữ tiến độ thực tế. [10 lần ép đổi timestamp](evidence/DZ-052-resume.log) qua.

<a id="dz-053"></a>

- [ ] **[DZ-053](dezuxkstudio-comprehensive-audit-report.md#dz-053) · P2 · Tác vụ nền Agent và tìm kiếm tệp lớn**
  - Truyền context, giới hạn đọc và chờ đóng.
  - **Nghiệm thu** — Hủy tìm kiếm hoặc tải model khi thoát. Không còn worker treo và không đọc toàn bộ tệp lớn.

  - 23/12 · [Trước](evidence/DZ-053-before.log) catalog khởi động sau closing. [Race](evidence/DZ-053-after.log) chặn khi đóng, refresh và cancel search qua. Context MCP, LimitReader 10MiB+1, kiểm tra hủy mỗi 32KiB và từng dòng, SplitSeq. File ≤10MiB vẫn đọc đủ để kiểm tra UTF8/NUL. Còn thử Close giữa tải.

<a id="dz-054"></a>

- [ ] **[DZ-054](dezuxkstudio-comprehensive-audit-report.md#dz-054) · P2 · Tải video hai lần, chi phí STT và cache Vertex**
  - Đo số byte ghi, đối soát STT, giới hạn cache và tránh lưu khóa riêng trong định danh.
  - **Nghiệm thu** — Dùng nhà cung cấp giả, đổi khóa, lặp tải và STT. Không lưu bí mật thô, số lần ghi và chi phí khớp dữ liệu thử.

  - 23/12 · [Trước](evidence/DZ-054-before.log) đổi 80 khóa cùng credential chỉ gọi fake 1 lần, file bị sao chép. [Sau](evidence/DZ-054-final.log) 80 lần, ≤64 token, định danh SHA256, os.SameFile đúng khi cùng ổ, fallback copy khác ổ. STT giả qua, còn đối soát chi phí. Race toàn bộ gặp lỗi SameFile, retry khi Windows khóa tệp, lấy file ID từ handle. [20 lần race riêng qua](evidence/DZ-054-repeat.log). Tái hiện khi Taskfile đặt GOTMPDIR ở D và TEMP ở C. Ưu tiên tệp tạm trên volume media được cấp quyền, [3 lượt race với GOTMPDIR D](evidence/DZ-054-volume.log) qua cả protocol, cleanup và lỗi ghi.

<a id="dz-055"></a>

- [ ] **[DZ-055](dezuxkstudio-comprehensive-audit-report.md#dz-055) · P2 · Watermark, tải tiếp binary và callback runner**
  - Giới hạn provenance và worker, xác thực Content-Range, tuần tự hóa trạng thái tiến độ.
  - **Nghiệm thu** — Vượt ngưỡng worker, phản hồi 206 lệch, stdout và stderr đồng thời. Đúng checksum, tiến độ, không race.

  - 23/12 · [Tái hiện](evidence/DZ-055-before.log) 121 callback chồng, 206 lệch vẫn nhận, 5000 provenance. [Race](evidence/DZ-055-after.log) qua sau mutex parser/callback, kiểm tra range trước append và FIFO 4096. Worker min theo config, còn test vượt trần trực tiếp.

<a id="dz-056"></a>

- [ ] **[DZ-056](dezuxkstudio-comprehensive-audit-report.md#dz-056) · P2 · Biến CSS và hàng nút Inspector**
  - Rà biến thời lượng, easing, độ đậm, bo góc và tên lớp, bổ sung kiểm tra style.
  - **Nghiệm thu** — Kiểm tra style tính toán và ảnh giao diện khi chọn nhiều clip. Bộ kiểm tra phát hiện biến hoặc lớp thiếu trong mẫu lỗi.

  - 23/12 · [Guard mới tái hiện](evidence/DZ-056-before.log) 4 biến thiếu và sai class. [Sau](evidence/DZ-056-after.log) 20 stylesheet 6926 khai báo qua, transition-fast/weight-semibold/radius-sm, editor-inspector__btn-row. Guard kiểm tra token EditorView và nhóm class tĩnh ContextInspector. Còn ảnh và computed style.

<a id="dz-057"></a>

- [ ] **[DZ-057](dezuxkstudio-comprehensive-audit-report.md#dz-057) · P2 · Lỗi bất đồng bộ không được báo cho người dùng**
  - Xử lý lỗi lưu cài đặt, token, đường dẫn, mở thư mục, tải xuống và clipboard.
  - **Nghiệm thu** — Giả lập từ chối từng Promise trong Settings, Agent, Connection, Export và Watermark. Không có unhandledrejection, có thông báo và thử lại được.

  - 23/12 · useActionFeedback bắt lỗi đồng bộ và Promise, hiển thị ErrorText, thử lại, chỉ báo copy sau thành công. [483 test frontend](evidence/DZ-057-tests.log) qua gồm lỗi và retry hook. npx tsc -b qua sau sửa narrowing Export. Còn mô phỏng từng component.

<a id="dz-058"></a>

- [ ] **[DZ-058](dezuxkstudio-comprehensive-audit-report.md#dz-058) · P2 · Tài nguyên UI và danh sách lớn**
  - Dọn object URL, tránh tải lặp, debounce tìm kiếm, tạm dừng drawer đóng, đo nhu cầu ảo hóa shot, caption và marker.
  - **Nghiệm thu** — Lặp đổi trang, tìm nhanh, mở đóng drawer, cuộn nhiều shot và theo dõi VU. Không tăng listener, không hiện kết quả cũ.

  - 23/12 · [Trước](evidence/DZ-058-before.log) yêu cầu cũ ghi đè, 4 lượt tải. [Sau](evidence/DZ-058-after.log) 2 lượt, giữ dữ liệu mới. Debounce 200ms, lazy ảnh so sánh, unmount drawer đóng, revoke và tái tạo URL theo File khi quay lại. tsc -b qua sau đổi Promise cho ES target. Còn đo VU, shot/caption lớn, audio và listener.

<a id="dz-059"></a>

- [ ] **[DZ-059](dezuxkstudio-comprehensive-audit-report.md#dz-059) · P2 · Hủy kéo, khôi phục nguồn, lệch chỉnh sửa và echo**
  - Xóa override slider, gizmo, đợi nguồn sẵn sàng, đối chiếu mặc định Go và TS, đo echo undo.
  - **Nghiệm thu** — Unmount lúc kéo, reconnect, đổi URL, undo và redo trên client cũ và mới. Vị trí phát đúng và tài liệu hội tụ.

  - 23/12 · [Tái hiện](evidence/DZ-059-before.log) slider không hủy và play trên URL cũ. [29 test](evidence/DZ-059-after.log) và tsc -b qua. Cleanup slider, text, gizmo, đợi loadedmetadata khớp currentSrc, renew khi reconnect sau lỗi. Còn parity optimistic và đo echo undo client cũ/mới.

<a id="dz-060"></a>

- [ ] **[DZ-060](dezuxkstudio-comprehensive-audit-report.md#dz-060) · P2 · Tải đồng thời trên server và giới hạn phiên**
  - Đo hàng đợi, goroutine, hủy và backpressure dưới tải thử có giới hạn.
  - **Nghiệm thu** — Chạy nhiều client cục bộ, gửi theo đợt rồi ngắt. Ghi độ trễ, lỗi, mức dùng sau nghỉ, không mất thao tác đã xác nhận.

  - 23/12 · [Race 3 lượt](evidence/DZ-060.log) 12 client WebSocket loopback × 20 đợt × 3 echo. 2160/2160 phản hồi đúng, p95 4,66–5,19ms, goroutine 3 → 29–30 → 3, client 0 sau nghỉ. Test limit và cancel qua. [Tái hiện 32 action/slot](evidence/DZ-060-before.log). Giới hạn mỗi phiên max(16, 2×slots), toàn hub max(64, 4×slots). [Race sau](evidence/DZ-060-after.log) đủ 2160 echo, p95 5,49–5,93ms, cancel qua. Hai lượt chạy khác tải nền, cần đo độc lập và thử ghi bền.

**Hồi quy đợt 3** — [check đầu](evidence/phase3-check.log) lỗi định dạng, [race đầu](evidence/phase3-race.log) và [check lần 2](evidence/phase3-repeat-check.log) phát hiện copy khác volume tại DZ-054. Sau sửa [check](evidence/phase3-final-check.log) 485 test frontend, Go và audit qua, [race](evidence/phase3-final-race.log) 55 gói, [build desktop/server](evidence/phase3-build.log) đạt. [Quick](evidence/phase3-quick.log), [full](evidence/phase3-full.log), [60s](evidence/phase3-soak.log) chạy xong. Full 4K VRAM 789,27 → 652,82 MiB, drop 0 → 0,22%, FPS 99,99. Cảnh báo ngắn khi có tải nền khác nhau, timeline 100 clip +29,7%, thời gian test 10k +160%, x265 +23,1%, lưu 1k +25,3%. Mốc v3 cả hai là workspace đang sửa, chưa đủ căn cứ quy nguyên nhân.

**Kết thúc đợt** — Chạy ma trận hiệu năng và độ bền ở cuối kế hoạch. Cần có kết quả trên Editor thật, tách riêng bài đo renderer.

<a id="dot-4"></a>

## Đợt 4 — Bảo trì và quy trình kiểm tra

<a id="dz-061"></a>

- [ ] **[DZ-061](dezuxkstudio-comprehensive-audit-report.md#dz-061) · P3 · Hằng, helper, repository, bảng và nhánh Go ít sử dụng**
  - Kiểm kê dirPerm, RedactTicket, config, app_metadata, repo, Editor, watermark, runner và Studio. Kiểm tra interface và đường dùng gián tiếp.
  - **Nghiệm thu** — Đối chiếu dòng 300–306, ghi quyết định từng tên. Build desktop và server, test DB cũ. Không sửa migration đã phát hành.

  - 23/12 · [Trước](evidence/DZ-061-before.log) 4+3 GetCustomPath → [sau](evidence/DZ-061-after.log) một GetAllCustomPaths mỗi service, fallback từng khóa khi lỗi. [6 package và migration qua](evidence/DZ-061-regression.log). Bỏ dirPerm, nhánh whisper_cpp không thể tới, smoothContour/denoiseInside bọc ROI, 3 alias regex runner, deduplicateOutputPath và 2 import giả video_signals. Giữ RedactTicket, MediaOrDefault/MediaGenOrDefault, MaxUndoHistory, ExtractFrameResult.Width/Height, WriteAtomic/CopyFileAtomic vì API, buildASSScript vì test. Giữ ClearChatMessages, GetAssetByPath, UpdateLastVerified, ResolveAssetFile, GetMediaVersion, UpdateMediaVersionQC và ListQCReports để bảo toàn interface. Không sửa app_metadata/migration cũ. Giữ tham số tương thích, chờ build cuối.

<a id="dz-062"></a>

- [ ] **[DZ-062](dezuxkstudio-comprehensive-audit-report.md#dz-062) · P3 · Khóa dịch, nhãn và state giao diện nghi thừa**
  - Kiểm tra khóa động, nhãn Video Shots và nút hủy, hook, export, refs và state trước khi xóa.
  - **Nghiệm thu** — Đối chiếu dòng 308–309, chạy hai ngôn ngữ và thao tác liên quan. Không hiện khóa thô hay mất hành động.

  - 23/12 · [Trước](evidence/DZ-062-before.log) nhãn video tiếng Anh trong vi, [45 test](evidence/DZ-062-after.log) qua sau dịch và đổi nút đóng drawer sang dialog.close, giữ Hủy trong xác nhận. Bỏ ephemeralUrlsRef không ghi. Giữ key động, API useSignedMediaURLs/registerMediaInput, deadKeyNames có test, refs MediaLibrary có ghi, LOUDNESS_TARGETS tạo kiểu, fromGrade/fromLut3D dùng cho chuyển cảnh. Giữ state Editor và callback SpeedRamp để tương thích.

<a id="dz-063"></a>

- [ ] **[DZ-063](dezuxkstudio-comprehensive-audit-report.md#dz-063) · P3 · Helper trùng và danh sách loại media lệch**
  - So hành vi URL, router, định dạng byte, đường dẫn, ID, clone clip và phần mở rộng trước khi gom.
  - **Nghiệm thu** — Test bảng dữ liệu chung và ngoại lệ từng công cụ, đảm bảo tương thích dự án cũ.

  - 23/12 · Dùng chung RouterNavigateBridge và safeRevokeObjectURL, giữ export cũ. [Test URL](evidence/DZ-063.log) net/url giữ %20, dấu cộng, slash, Unicode. tsc -b qua. Giữ format bytes, anchorPath, ID, clone và extension theo công cụ vì khác kiểu và mục đích, còn lập bảng ngoại lệ.

<a id="dz-064"></a>

- [ ] **[DZ-064](dezuxkstudio-comprehensive-audit-report.md#dz-064) · P3 · Giới hạn rải rác và mặc định timeout khác nhau**
  - Đối chiếu biến DZX_JOB, SQLite, Editor, GC và UI. Chỉ gom cấu hình có cùng ý nghĩa.
  - **Nghiệm thu** — So mặc định, giá trị ghi đè và giá trị lỗi ở desktop và server.

  - 23/12 · [Trước](evidence/DZ-064-before.log) fallback SQLite 30s thay vì 15s cả desktop và server. [Sau](evidence/DZ-064-after.log) khớp và override 3s. Dùng cấu hình mặc định cho list limit, chuyển đọc DZX_JOB sang config và bác giá trị overflow. [Suite config và proc](evidence/DZ-064-config.log) qua. Giữ giới hạn riêng UI/GC và editor.

<a id="dz-065"></a>

- [ ] **[DZ-065](dezuxkstudio-comprehensive-audit-report.md#dz-065) · P3 · Định dạng timestamp, phân lớp repository và mở ứng dụng ngoài**
  - Lập bản đồ đọc ghi thời gian và ranh giới sở hữu tiến trình trước khi đổi.
  - **Nghiệm thu** — Mở DB cũ, so thứ tự và múi giờ, kiểm tra liên kết provider và vòng đời ứng dụng ngoài.

  - 23/12 · [Trước](evidence/DZ-065-before.log) và [sau](evidence/DZ-065-after.log) reopen link UTC, thứ tự, migration và validation OpenDirectory qua. Tách agent_provider_links.go giữ receiver và interface. Media giây, Studio/provider mili giây, Agent có RFC3339Nano, giữ schema cũ. Giữ Explorer ngoài job xử lý để không đóng ứng dụng người dùng.

<a id="dz-066"></a>

- [ ] **[DZ-066](dezuxkstudio-comprehensive-audit-report.md#dz-066) · P3 · Tệp lớn khó sửa độc lập**
  - Tách theo trách nhiệm các tệp đã kiểm kê, từng thay đổi nhỏ có test hành vi trước.
  - **Nghiệm thu** — So API, DOM, phím tắt, dữ liệu lưu, hiệu ứng và thời gian phản hồi sau từng lần tách.

  - 23/12 · Ưu tiên service theo chỉ dẫn mới. Tách editor/service.go theo edits, history, import, frames, export giữ receiver và chữ ký. [Trước](evidence/DZ-066-before.log) và [sau](evidence/DZ-066-after.log) go test ./internal/service/editor -run TestService_|TestBlockHistory qua. Để lại tách sâu UI, core và tool khi ổn định chức năng.

<a id="dz-067"></a>

- [ ] **[DZ-067](dezuxkstudio-comprehensive-audit-report.md#dz-067) · P3 · Có thể build frontend lặp trong CI**
  - Đếm thực tế lượt build trong task check, chỉ gộp khi chứng minh trùng.
  - **Nghiệm thu** — Chạy riêng lint, audit và check từ cây sạch. Không thiếu tài sản nhúng hoặc bỏ qua bước kiểm tra.

  - 23/12 · [check trước](evidence/phase3-final-check.log) build 2 lần. Thêm run once cho task build:frontend. [Dry run](evidence/DZ-067-dry.log) còn một, [audit riêng](evidence/DZ-067-audit.log) qua. [Lint riêng](evidence/DZ-067-lint.log) phát hiện 2 tệp chưa format, đã sửa và [lint lại](evidence/DZ-067-lint-final.log) qua. [task check](evidence/phase4-check-final.log) chạy npm run build đúng một lần, 486 test frontend, Go, contractgen, govulncheck và npm audit qua. Lint và audit riêng trong bản sao, check tổng chạy tại workspace. [Hai bản build](evidence/phase4-build.log) thành công.

**Kết thúc đợt** — Chạy build desktop và server, mở dự án cũ, chuyển ngôn ngữ, kiểm tra lại chức năng đã tách và đối chiếu hợp đồng.

## Ma trận kiểm thử chung

| Phạm vi | Cách chạy và tiêu chí |
| --- | --- |
| Mốc trước sửa | Ghi commit, trạng thái Git, Windows, CPU, RAM, GPU, driver, WebView2, FFmpeg, Node và Go. Tạo mốc mới từ mã sạch cho từng chế độ. Không ghi đè mốc cũ hoặc dùng mốc dirty để quy nguyên nhân. |
| Kiểm thử tập trung | Chạy lệnh theo gói bên dưới và bổ sung test còn thiếu. Kiểm tra danh sách test thực sự chạy. Không ghi đạt khi test bị skip, không tìm thấy hoặc thiếu codec. |
| Phục hồi | Dừng tiến trình thử trước ghi, sau ghi nhật ký và sau đổi tên checkpoint. Kiểm tra mở lại, checksum, tệp hỏng, lệnh cuối đã xác nhận, undo và SQLite. Đây không phải thử mất điện vật lý. Thử mất nguồn chỉ trên máy thử riêng có dữ liệu bỏ được. |
| Liên thông | Client cũ, delta 1 và delta 2 cùng kết nối. Thử thêm, sửa, chuyển clip nhiều track, thay cấu trúc, mất một revision, kết nối lại và undo. So tài liệu cuối và số sự kiện, bảo đảm fallback bản đầy đủ hoạt động. |
| Hiệu năng | Mỗi cấu hình chạy nối tiếp ít nhất ba lượt trước và sau, cùng nguồn điện và dữ liệu. So trung vị, p95, đỉnh bộ nhớ, tỷ lệ rớt và số byte truyền. Ghi rõ trường hợp máy không có bộ đếm. |
| Editor thật | Dùng giao diện Wails. Thử dự án 1.000, 5.000, 10.000 và 50.000 clip, nguồn 1080p H.264 và 4K HEVC, ít nhất hai lớp video, chữ, phụ đề, audio và LUT. Kéo, scrub, chọn, phát, export đồng thời, đóng và mở lại. Đo độ trễ từ thao tác đến khung hiển thị, không dùng thời gian đọc JSON thay cho số này. |
| Độ bền | Chạy soak 4 giờ, sau đó 8 giờ trên máy thử. Bài tự động chỉ duy trì Preview 1080p và chuyển mã. Thử riêng trong ứng dụng với đổi dự án, nhập media, Agent giả, queue, export và mất kết nối. Lưu mẫu sau khởi động, trong tải và sau nghỉ, so RAM, VRAM, WAL, đĩa, handle, goroutine và tiến trình còn lại. |
| Cảnh báo | Điều tra khi FPS giảm trên 20%, thời gian hoặc VRAM tăng trên 20%, rớt video trên 1% hoặc tăng trên một điểm phần trăm, bộ nhớ riêng tăng trên 128 MiB giữa các cửa sổ đo. Xem cả số liệu thô. Một cảnh báo không tự chứng minh rò rỉ, và lệnh trả mã 0 không loại trừ cảnh báo. |

### Lệnh hiện có, chạy từ gốc dự án

```powershell
go test -count=1 -v ./internal/service/mediagen -run '^TestVideoGenerationAllProtocols$'
go test -count=1 ./internal/domain/editor ./internal/service/editor ./internal/tools/editor
go test -count=1 ./internal/service/studio ./internal/storage/sqlite ./internal/realtime ./test
task test:frontend
task check
task test:race
task perf:quick
task perf:full
task perf:soak
task perf:soak -- --seconds 28800
```

Chọn lệnh liên quan cho từng thay đổi. Chạy hai bài dài riêng, không chạy song song với build hoặc benchmark khác. Cài trình biên dịch C cho race. Nếu đổi hợp đồng chạy `task generate` trước khi kiểm tra. Cuối đợt chạy `task check`, chạy `task test:race` khi thay đổi Go và kiểm tra bản phát hành bằng `task build` cùng `task build:server`. Xem [hướng dẫn hiệu năng](performance.vi.md) để chọn mốc và lưu báo cáo. Nếu thay dữ liệu hoặc cách đo, tăng phiên bản và tạo mốc tương ứng.

## Điều kiện đề xuất phát hành

- [x] DZ-001 có test kiểm tra nội dung đầu ra và xử lý lỗi. Không còn P0 đang mở hoặc ca mất dữ liệu đã tái hiện.
- [ ] Mỗi P1 có bằng chứng đã sửa hoặc bị bác bỏ. Mọi rủi ro còn lại có người chịu trách nhiệm, phạm vi ảnh hưởng và quyết định chấp nhận cụ thể.
- [ ] Có báo cáo test, race, đối chiếu trước sau và danh sách test bỏ qua. Có kết quả phiên dài trước khi tuyên bố ổn định 4–8 giờ.
- [ ] Đã thử mở dự án cũ, khôi phục bản sao và hoàn tác trên dữ liệu mẫu. Chưa đánh dấu hoàn tất toàn bộ kế hoạch nếu còn mã chưa kiểm chứng.
