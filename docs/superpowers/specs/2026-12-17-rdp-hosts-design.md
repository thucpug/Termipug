# VPS Windows qua Remote Desktop

Trạng thái: đã duyệt 2026-12-17.

## Mục đích

Lưu VPS Windows chung danh sách với VPS SSH. Bấm vào là mở cửa sổ Remote Desktop của Windows và tự đăng nhập.

## Phạm vi

Có:

- Form host có lựa chọn "Kết nối bằng": SSH hoặc Remote Desktop (Windows). Chọn Remote Desktop thì port mặc định 3389, user mặc định Administrator, chỉ đăng nhập bằng mật khẩu; ẩn phần key, logo và thuật toán SSH cũ.
- Bấm vào host mở `mstsc.exe` trong cửa sổ riêng, không tạo tab.
- Nhóm, chia sẻ, ngày hết hạn, ghi chú, lần dùng gần nhất và nhật ký hoạt động như host SSH.
- Nút kiểm tra thử cổng RDP thay vì SSH.

Không có: RDP trong tab của app, kéo thả file qua app, CPU/RAM, lệnh lưu sẵn, cài SSH key.

## Các cách đã xem xét

1. **`mstsc /v:host:port` và Windows Credential Manager (đã chọn).** Không cần file tạm, không thêm thư viện, mật khẩu không nằm trên dòng lệnh. Đổi lại, mật khẩu nằm trong kho của Windows khi cửa sổ RDP còn mở.
2. File `.rdp` tạm có mật khẩu mã hóa DPAPI. Windows hay cảnh báo file không rõ người phát hành, và phải dọn file.
3. Nhúng RDP vào tab của app. Nặng và phức tạp hơn nhiều, không đúng yêu cầu mở cửa sổ RDP.

## Ràng buộc

- Host Windows được nhận ra bằng `os == "windows"`, không thêm trường mới. Bản 1.0.0 bỏ mất trường nó không biết khi ghi lại vault, nhưng giữ nguyên `os`. Trước nay không có host SSH nào mang giá trị này.
- Bản 1.0.0 vẫn thấy host này như host SSH và không vào được; người dùng cần cập nhật.
- Mật khẩu đưa vào Credential Manager dưới tên `TERMSRV/<địa chỉ>`, loại chỉ sống trong phiên đăng nhập Windows. Xóa khi `mstsc` thoát. Nếu người dùng đã tự lưu một mục cùng tên thì trả lại mục đó.
- Không lưu mật khẩu thì để Windows tự hỏi.
- Không tự bỏ qua cảnh báo chứng chỉ; để `mstsc` hỏi.

## Còn phải thử tay

Tự đăng nhập trên một VPS Windows thật.
