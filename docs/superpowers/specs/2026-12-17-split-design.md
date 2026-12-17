# Chia màn hình và gõ chung

Trạng thái: đã duyệt 2026-12-17.

## Mục đích

Thấy nhiều VPS cùng lúc, và gõ một lệnh cho nhiều VPS.

## Phạm vi

- Một tab chứa tối đa 4 ô terminal. Nút "Chia đôi" ở chân terminal, rồi chọn VPS. Kéo được đường chia, đóng từng ô được. Tab ghi tên ô đầu và số ô còn lại.
- "Gõ chung": phím bấm, dán và lệnh lưu sẵn vào mọi ô được tích. Dùng được với vim, htop. Mặc định tắt; ô đang nhận có viền màu nổi và ô tích riêng.
- Ô mất kết nối hoặc đang hỏi mật khẩu, fingerprint thì không nhận. Lệnh đánh dấu "hỏi trước khi chạy" ghi rõ chạy trên mấy VPS.
- VPS Windows không ghép vào được: Remote Desktop là cửa sổ riêng.

Không có: chạy một lệnh trên danh sách 10, 20 VPS rồi liệt kê kết quả (cách 2, chưa chọn), nhớ cách chia sau khi đóng app.

## Các cách đã xem xét

1. **Gõ chung trực tiếp vào các ô, như MobaXterm (đã chọn).** Hợp với 2 tới 4 VPS.
2. Chạy một lệnh trên danh sách và liệt kê kết quả. Hợp với nhiều máy, nhưng không dùng được với lệnh cần trả lời.
