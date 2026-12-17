# SSH tunnel

Trạng thái: đã duyệt 2026-12-17.

## Mục đích

Nối phần mềm trên máy mình (HeidiSQL, DBeaver...) vào dịch vụ chỉ mở bên trong VPS, như MySQL ở 127.0.0.1:3306.

## Phạm vi

Nút "Tunnel" ở chân terminal mở một hộp nhỏ như hộp "Lệnh":

    Cổng máy này 13306  →  127.0.0.1:3306 trên VPS   [Đang chạy]

- Thêm, sửa, xóa, bật, tắt từng tunnel. Mẫu sẵn: MySQL 13306→3306, PostgreSQL 15432→5432, Redis 16379→6379. Đích là host và cổng nhìn từ VPS, mặc định 127.0.0.1.
- Có nút copy địa chỉ `127.0.0.1:13306`.
- Chạy khi tab còn mở. Rớt mạng thì cổng vẫn giữ và dùng lại được sau khi tab tự nối lại. Đóng tab, khóa hoặc thoát app thì cổng đóng.
- Không tự bật khi mở VPS.

Không có: tunnel ngược (-R), SOCKS (-D), jump host, chạy tunnel mà không mở tab. Tab WSL không có nút này.

## Các cách đã xem xét

1. **Chuyển tiếp trong app trên kết nối đang mở (đã chọn).** Không đăng nhập lại, đã qua bước xác nhận host key.
2. Gọi `ssh.exe -L` của Windows. Phải đưa mật khẩu cho chương trình khác, và không phải máy nào cũng có.

## Ràng buộc

- Chỉ nghe ở `127.0.0.1`, không bao giờ ở địa chỉ mạng LAN.
- Cấu hình lưu theo host trên máy này, trong `%LOCALAPPDATA%\Termipug`, mã hóa như lịch sử lệnh. Không đồng bộ, không chia sẻ: cổng trống mỗi máy một khác, và bản 1.0.0 bỏ mất trường nó không biết trong vault.
- Cổng đang bận thì nói rõ và gợi ý đổi cổng. VPS cấm chuyển tiếp (AllowTcpForwarding no) hoặc dịch vụ không chạy thì nói rõ là cái nào.
