# Quản lý file trên VPS

Trạng thái: đã duyệt 2026-12-17.

## Mục đích

Duyệt thư mục, tải về và sửa nhanh file cấu hình ngay cạnh terminal, để team không phải mở thêm WinSCP hay MobaXterm.

## Phạm vi

Nút "File" ở chân terminal mở bảng bên phải terminal, dùng kết nối đang mở.

- Duyệt: mở ở thư mục shell đang đứng, không chắc thì ở home. Đi lên, vào thư mục, gõ đường dẫn, tải lại.
- Tải về một file hoặc cả thư mục, chọn nơi lưu, có tiến độ và nút hủy.
- Sửa file chữ tới 1 MiB trong app. File đã đổi trên VPS từ lúc mở thì báo trước khi ghi đè.
- Thả file vào bảng để tải lên thư mục đang xem. Tạo thư mục, đổi tên, xóa (có hỏi lại).

Không có: sudo, đổi quyền và chủ, hai cột kiểu WinSCP, chọn nhiều mục, sửa file nhị phân. Tab WSL không có nút này vì Windows đã thấy file của nó.

## Các cách đã xem xét

1. **SFTP trên kết nối đang mở, bảng cạnh terminal (đã chọn).** Đúng với mọi tên file, không đăng nhập lại. Thêm thư viện `github.com/pkg/sftp`.
2. Chạy `ls`, `cat` qua shell. Không thêm thư viện, nhưng định dạng `ls` khác nhau giữa các máy và dễ sai với tên lạ.
3. Tab riêng kiểu WinSCP. Nhiều chỗ hơn, nhưng mất terminal bên cạnh.

Tải lên vẫn dùng đường tar có sẵn trong `app_upload.go`.

## Ràng buộc

- VPS không được tin: tên file từ VPS không bao giờ làm file rơi ra ngoài nơi người dùng chọn, và được đổi thành tên Windows chấp nhận.
- Lưu file không được làm hỏng nội dung cũ khi hết đĩa hay rớt mạng: ghi đủ vào file tạm cạnh nó trước, rồi mới ghi vào file thật. Ghi vào chính file đó để giữ chủ, quyền và liên kết.
- Giữ kiểu xuống dòng. File trộn hai kiểu, không phải UTF-8 hoặc có byte 0 thì không cho sửa.
- Xóa không đi theo liên kết, và từ chối `/` cùng các thư mục ngay dưới nó.
- Đổi tên không ghi đè mục đã có.
- File tải về chỉ có tên thật khi đã đủ.
