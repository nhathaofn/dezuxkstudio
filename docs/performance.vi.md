# Đo hiệu năng DezuxkStudio trên Windows

Chạy từ thư mục gốc với Python 3.10+, Go, Task, Git, Node hỗ trợ TypeScript trực tiếp, các phụ thuộc frontend, WebView2, FFmpeg và FFprobe trên PATH. Cần bộ mã hóa libx264 và libx265, GPU thật và bộ đếm bộ nhớ GPU chuyên dụng của Windows. Giữ màn hình hoạt động, dùng cùng chế độ nguồn và tránh chạy đồng thời nhiều bộ đo.

| Lệnh | Nội dung |
| --- | --- |
| `task perf:quick` | Dự án 1.000 clip, tìm clip, watermark, phục hồi, WebSocket, export và Preview 1080p |
| `task perf:full` | Thêm 5.000, 10.000 và 50.000 clip, FFmpeg HEVC 4K, export có hiệu ứng và Preview 720p, 1080p, 4K |
| `task perf:soak` | Chạy các bài backend của full một lần rồi duy trì Preview 1080p và chuyển mã song song trong 4 giờ |
| `task perf:soak -- --seconds 28800` | Giữ tải 8 giờ |

Mỗi lần chạy tạo dữ liệu mẫu trong thư mục tạm. Xem đường dẫn in đầu lệnh dưới `%LOCALAPPDATA%\DezuxkStudio\performance`. Mỗi thư mục chứa log, kết quả tổng hợp `report.json` và chuỗi mẫu `preview.json` nếu hoàn tất. Lỗi hoặc test bị bỏ qua khiến lệnh thất bại. Cảnh báo hiệu năng nằm trong `warnings` và không làm thất bại lệnh.

Lần thành công đầu tiên tạo mốc cho từng chế độ và thời lượng. Các lần tiếp theo so sánh với mốc đó. Chọn mốc khác bằng `task perf:full -- --baseline C:\bench\report.json`. Chỉ so sánh cùng máy, GPU, phiên bản bài đo, chế độ và thời lượng. Ghi lại commit và cờ dirty vì thay đổi chưa commit có thể làm khác kết quả. Cần lặp lại ít nhất ba lần trước khi kết luận có suy giảm.

## Đọc kết quả

- Thời gian lưu và mở là trung vị ba lượt backend. Xóa cache tài liệu giữa các lượt vẫn giữ cache hệ điều hành. Timeline đo 500 truy vấn chỉ mục đã đối chiếu với quét tuần tự. Thời gian test chức năng có thể làm tròn về 0.
- WebView2 dùng compositor của Editor, mẫu H.264 1080p 30 fps dài hai giây phát lặp và phụ đề. 4K là độ phân giải đích. HEVC 4K được mã hóa và giải mã riêng bằng FFmpeg. Chế độ full và soak chạy thêm FFmpeg khi hiển thị 1080p. Bài export của Editor chạy riêng.
- FPS đo vòng vẽ sau hai giây khởi động. P95 dùng tối đa 60.000 khoảng khung hình cuối. Tỷ lệ rớt lấy từ bộ giải mã video. CPU và RAM là toàn máy. GPU lấy engine bận nhất thuộc các tiến trình WebView2 của phiên đo. Bộ nhớ riêng là tổng private bytes của các tiến trình này. VRAM là đỉnh quan sát được tại các lần lấy mẫu.
- Cảnh báo khi FPS giảm trên 20%, thời gian hoặc VRAM tăng trên 20%, tỷ lệ rớt vượt 1% hoặc tăng trên một điểm phần trăm. Với ít nhất 12 mẫu, so sánh trung vị bộ nhớ riêng ở phần tư cuối với phần tư thứ hai. Tăng trên 128 MiB cần điều tra thêm bằng profiler. Phép đo này chưa chứng minh rò rỉ bộ nhớ.
- Bộ đo chỉ dùng dữ liệu sinh tự động. Chưa đo dịch vụ AI trả phí, độ trễ thao tác giao diện toàn ứng dụng hay mất điện vật lý.

### So sánh từ phiên bản 3

Tệp mốc v3 tách riêng khỏi v2. Với growthMiB, changes_mib là giá trị mới trừ giá trị cũ, giữ dấu và không tính phần trăm. Ví dụ từ −3,72 xuống −12,38 tương ứng −8,66 MiB. missing_current và missing_baseline liệt kê chỉ số vắng mặt ở mỗi bên. Mốc bằng 0 vẫn là một phép đo hợp lệ, không dùng làm mẫu số.
