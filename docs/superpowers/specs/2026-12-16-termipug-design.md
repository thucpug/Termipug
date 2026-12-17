# Termipug: app quản lý SSH cho cá nhân và team nhỏ

Trạng thái: đã duyệt 2026-12-16, cập nhật 2026-12-17 theo app hiện tại.

File này ghi lại vì sao app được làm như vậy. Chi tiết từng phần và chữ ký hàm nằm ở [docs/architecture.md](../../architecture.md), màu và kích thước ở [docs/design.md](../../design.md).

## Mục đích

Một app kiểu Termius nhưng gọn hơn, tự giữ dữ liệu: bấm vào VPS là vào terminal. Danh sách nằm trong một file mã hóa chỉ app đọc được. Đăng nhập Google ở máy khác thì có lại danh sách, và chia sẻ được từng nhóm VPS cho Gmail khác.

## Nguyên tắc

- **Khởi động nhanh và nhẹ.** Thấy danh sách host dưới 1 giây khi máy đã nhớ khóa, exe dưới 20 MB, RAM dưới 150 MB khi chưa mở terminal, tính cả WebView2. Đo bằng `scripts/bench.ps1`.
- **Đơn giản.** Chỉ thêm thứ dùng hằng ngày. Việc khó thì app tự lo, không bắt người dùng cấu hình.
- **Không có máy chủ riêng.** Không tài khoản Termipug, không chi phí vận hành, không có chỗ chung để bị lộ.
- **Ít thư viện.** Thư viện nào thêm vào cũng phải đáng với dung lượng và rủi ro của nó.

## Các cách đã xem xét

| Cách | Vì sao chọn hoặc không |
|---|---|
| **Go + Wails + Svelte + xterm.js (đã chọn)** | Code và build nhanh, thư viện SSH do nhóm Go duy trì, xterm.js chạy tốt vim, htop, tmux. Một file exe, dùng WebView2 có sẵn của Windows |
| Rust + Tauri | Cũng ra một exe nhẹ, nhưng viết và build chậm hơn |
| Rust + egui, giao diện native | Nhẹ RAM hơn hẳn, nhưng phải tự dựng phần hiển thị terminal |

Phần lớn RAM là của WebView2. Muốn nhẹ hơn nhiều thì phải bỏ giao diện web.

## Quyết định chính

### Khởi động

- Máy đã nhớ khóa thì mở vault bằng Windows DPAPI, không chạy Argon2 (vốn cố tình chậm).
- Đồng bộ Google chạy nền sau khi danh sách đã hiện. xterm.js chỉ nạp khi cần.
- Không nén exe bằng UPX: khởi động chậm hơn và dễ bị antivirus báo nhầm.

### Dữ liệu và mã hóa

- Một khóa dữ liệu ngẫu nhiên mã hóa vault bằng XChaCha20-Poly1305. Khóa đó được bọc hai lần: bằng mật khẩu chính (Argon2id) và bằng mã khôi phục. Nhờ vậy đổi mật khẩu không phải mã hóa lại dữ liệu.
- Không giấu khóa trong exe, vì có thể trích ra được. Mất cả mật khẩu lẫn mã khôi phục thì không ai mở được.
- Ghi ra file tạm rồi đổi tên, giữ 5 bản gần nhất.
- Mật khẩu VPS không gửi sang phần giao diện, trừ khi người dùng bấm hiện.
- Không bảo vệ được trước phần mềm chạy dưới chính tài khoản Windows của người dùng.

### SSH

- Server mới thì hỏi trước khi tin. Server quen mà đổi key thì chặn trước khi gửi mật khẩu.
- Thuật toán SSH cũ mặc định tắt, bật riêng từng host.
- Tạo key cho máy thì không bao giờ ghi đè file có sẵn trong `~/.ssh`.
- Log chỉ ghi phần hiện trên màn hình, không ghi phím gõ, nên mật khẩu gõ ẩn không lọt vào. Log mã hóa, chỉ ở trên máy, mặc định giữ 90 ngày.

### Đồng bộ

- Qua Google Drive của người dùng, chỉ xin quyền `drive.file`: app không thấy file nào khác trong Drive. Drive chỉ nhận file đã mã hóa.
- Mỗi bản ghi gộp riêng theo lần sửa mới nhất. Xóa thì để lại dấu để mục đó không sống lại từ máy khác.
- Máy và Drive có hai vault khác nhau thì hỏi trước, không tự ghi đè.
- Gọi thẳng REST của Drive, vì bộ SDK của Google lớn hơn nhiều so với phần cần dùng.

### Chia sẻ theo nhóm

- Mỗi nhóm là một file Drive riêng có khóa riêng. Người nhận cần cả hai: Gmail được cấp quyền và mã chia sẻ, gửi qua kênh khác.
- Quyền Xem và Sửa là quyền `reader` và `writer` của chính file Drive, nên Google cũng chặn chứ không chỉ app.
- Chủ nhóm tích chọn VPS nào được chia sẻ. VPS mới thêm vào nhóm thì chưa được chia sẻ cho tới khi được tích.
- Key cá nhân của máy không bao giờ được chia sẻ.
- Ngừng chia sẻ thì đổi khóa nhóm, người còn lại cần mã mới. Vẫn nên đổi mật khẩu VPS, vì người nhận có thể đã lưu lại.

Lúc đầu người nhận chỉ được xem. Sau khi dùng thử mới thêm quyền Sửa, vì team cần một người đổi mật khẩu là cả nhóm có ngay.

## Không làm

- Nhiều vault, kết nối Serial, bản cho macOS và Linux.
- Máy chủ đồng bộ riêng.
- Chạy ngầm sau khi đóng app.

## Còn phải thử tay

- Chia sẻ giữa hai tài khoản Google thật: chọn file bằng Google Picker, quyền Xem, quyền Sửa.
- Thả file lên một VPS thật.
- Gõ tiếng Việt bằng Unikey trong terminal.

## Làm tiếp thì bắt đầu từ đâu

1. Đọc [docs/architecture.md](../../architecture.md). Các chữ ký trong đó là hợp đồng giữa các phần; đổi thì sửa cả file đó.
2. Build theo [README](../../../README.vi.md). Muốn có đồng bộ và chia sẻ thì tạo mã Google riêng theo [docs/google-setup.md](../../google-setup.md).
3. Test nằm trong `test/`, chạy bằng `go run -C test .`. Lệnh `go test ./...` không tìm thấy bài nào.
4. Câu hiển thị viết bằng tiếng Việt qua `i18n.T` hoặc `t()`, kèm bản tiếng Anh. Thiếu bản dịch thì test báo lỗi.
5. Tính năng lớn thì viết một file thiết kế vào thư mục này trước khi code.
