# Thiết lập Google Cloud cho Termipug (làm một lần)

Mục tiêu: tạo một OAuth client để Termipug đồng bộ vault (đã mã hoá) qua Google Drive của bạn và chia sẻ group cho tài khoản Gmail khác.
Cách làm: bật Drive API và Picker API, cấu hình màn hình đồng ý, tạo client loại **Desktop app**, rồi đưa ứng dụng sang **In production**.

Giao diện Google Cloud Console thay đổi khá thường xuyên. Chỗ nào tài liệu chính thức của Google không xác nhận được nhãn, mình ghi *(tên nút có thể khác)*.

## Cần chuẩn bị

- Một tài khoản Google. Nên dùng chính tài khoản sẽ chứa vault trên Drive.
- Trình duyệt, mở <https://console.cloud.google.com> và đăng nhập.
- Tạo project không bắt buộc billing. Tài liệu Google không nói rõ Drive API và Picker API có đòi billing hay không; nếu Console hỏi thì dừng lại và báo.
- Khoảng 15 phút.

## Bước 1: Tạo project

1. Vào **Menu ☰ > IAM & Admin > Create a Project**.
2. **Project name**: ví dụ `termipug`. Project ID có thể sửa ngay lúc này nhưng **không đổi được sau khi tạo**.
3. **Location**: tài khoản Gmail thường để mặc định *No organization*.
4. Bấm **Create**, đợi vài giây rồi chọn đúng project này ở thanh chọn project trên cùng.

## Bước 2: Bật hai API

1. Vào **Menu ☰ > APIs & Services > Library**.
2. Tìm **Google Drive API**, mở ra rồi bấm **Enable**.
3. Quay lại Library, tìm **Google Picker API** và bấm **Enable**.

## Bước 3: Cấu hình Google Auth Platform

1. Vào **Menu ☰ > Google Auth Platform > Branding**.
2. Nếu thấy dòng "Google Auth platform not configured yet", bấm **Get started**.
3. **App Information**:
   - **App name**: `Termipug`.
   - **User support email**: chọn email của bạn.
   - Bấm **Next**.
4. **Audience**: chọn **External**, rồi bấm **Next**.
   - Đừng chọn **Personal mode**. Chế độ này chỉ cho đúng tài khoản đã tạo đăng nhập, nên không chia sẻ được cho Gmail khác, và **không đổi lại được** sau này.
   - **Internal** chỉ có khi tài khoản thuộc một tổ chức Google Workspace, nên cũng không dùng.
5. **Contact Information**: nhập email để Google gửi thông báo về project, bấm **Next**.
6. **Finish**: tích ô đồng ý **Google API Services: User Data Policy**, bấm **Continue**, rồi bấm **Create**. *(Tên ô có thể khác: có trang của Google ghi là "Accept the Terms of Service".)*
7. Không cần tải logo lên. Với app External đã ở production, tải logo lên sẽ kéo theo việc xác minh thương hiệu (brand verification). Không có logo thì app vẫn chạy bình thường.

## Bước 4: Khai báo scope `drive.file`

1. Vào **Google Auth Platform > Data Access**.
2. Bấm **Add or Remove Scopes**.
3. Tìm rồi tích đúng một scope: `https://www.googleapis.com/auth/drive.file`. Không chọn thêm scope Drive nào khác.
   - Scope này phải nằm ở nhóm **non-sensitive**. Google xếp `drive.file` vào loại non-sensitive: app chỉ thấy file do nó tạo ra hoặc file người dùng tự chọn qua Picker.
4. Xác nhận trong hộp thoại *(nút có thể là "Update")*, rồi bấm **Save**.

## Bước 5: Tạo OAuth client loại Desktop app

1. Vào **Google Auth Platform > Clients**, bấm **Create client**.
2. **Application type**: chọn **Desktop app**.
3. **Name**: ví dụ `Termipug Desktop`. Tên này chỉ hiện trong Console.
4. Nếu có ô **Use this client for an AI-powered agent** thì để trống, vì ô này không sửa được sau khi tạo.
5. Bấm **Create**. Client loại Desktop không cần khai redirect URI: app sẽ tự mở cổng loopback `127.0.0.1` và dùng PKCE.
6. Hộp thoại hiện ra sẽ có Client ID và Client secret. Bấm **Download JSON** ngay *(tên nút có thể khác)*.
   - **Full client secret chỉ hiện một lần.** Sau đó Console chỉ hiện 4 ký tự cuối.
   - Lỡ mất secret thì vào client đó, thêm secret mới (rotate). Không cần tạo client khác.

## Bước 6: Đưa app sang "In production"

Nút **Publish app** bị mờ cho đến khi trang Branding có đủ tên app, email hỗ trợ, link trang chủ và link chính sách quyền riêng tư.

Muốn dùng thử ngay thì chưa cần publish: ở **Audience > Test users**, bấm **Add users** và thêm Gmail của bạn cùng người nhận chia sẻ. Đổi lại, cứ 7 ngày phải đăng nhập lại.

Để publish:

0. Sửa dòng email liên hệ trong `docs/site/privacy.html`, đưa hai file trong `docs/site/` lên một tên miền của bạn. Vào **Branding**, điền hai link đó, thêm tên miền vào **Authorized domains** nếu được hỏi, rồi **Save**.
1. Vào **Google Auth Platform > Audience**.
2. Ở mục **Publishing status**, bấm **Publish app** rồi xác nhận *(tài liệu Google không mô tả hộp thoại xác nhận, nhãn có thể khác)*.
3. Kiểm tra trạng thái đã là **In production**.

Vì sao phải làm bước này: ở trạng thái **Testing**, chỉ những test user được thêm tay mới đăng nhập được (tối đa 100). Mọi quyền truy cập và refresh token còn **hết hạn sau 7 ngày**, nên tuần nào cũng phải đăng nhập lại.

Về xác minh (verification):

- App chỉ dùng scope non-sensitive thì Google **không bắt buộc** xác minh. Màn hình "unverified app" chỉ gắn với scope sensitive hoặc restricted.
- Chưa xác minh thương hiệu thì màn hình đồng ý sẽ không hiện tên app và logo.
- Link trang chủ và chính sách quyền riêng tư là bắt buộc: thiếu thì nút Publish bị khóa.

## Cất file JSON

- Đổi tên file vừa tải về thành `oauth_client.json`, chép vào `internal/gdrive/client/` trong thư mục dự án rồi build lại Termipug. File này đã nằm trong `.gitignore`.
- Giữ thêm một bản ở chỗ an toàn, như trình quản lý mật khẩu.
- Google coi secret của client Desktop là **không bí mật thật sự**, vì nó nằm trong app phát hành. Dù vậy, **đừng đăng công khai và đừng commit** file này vào git.
- Client nào **không được dùng trong 6 tháng** sẽ bị Google tự xoá. Google gửi email báo trước 30 ngày, và vẫn khôi phục được trong ít nhất 30 ngày.

## Checklist

- [ ] Có project riêng cho Termipug.
- [ ] **Google Drive API** và **Google Picker API** đều ở trạng thái Enabled.
- [ ] Audience là **External** (không phải Personal mode).
- [ ] Data Access chỉ có `.../auth/drive.file`.
- [ ] Có một client loại **Desktop app**.
- [ ] Đã chép file JSON thành `internal/gdrive/client/oauth_client.json` và build lại.
- [ ] Publishing status là **In production**.

## Gặp lỗi

| Lỗi / hiện tượng | Nguyên nhân theo tài liệu Google | Cách xử lý |
| --- | --- | --- |
| Phải đăng nhập lại sau khoảng 7 ngày, hoặc gặp `invalid_grant` | Refresh token hết hạn hoặc bị thu hồi. Ở Testing, token hết hạn sau 7 ngày | Kiểm tra app đã **In production** chưa, rồi đăng nhập lại |
| Gmail khác không đăng nhập được khi app còn Testing | Testing chỉ cho test user | Làm Bước 6 |
| `org_internal` | Audience đang là Internal, chỉ cho người trong tổ chức | Đổi Audience sang External |
| `redirect_uri_mismatch` | redirect URI không khớp với client | Kiểm tra client là **Desktop app**, không phải Web application |
| `deleted_client` | Client đã bị xoá (tay hoặc do 6 tháng không dùng) | Khôi phục trong 30 ngày, hoặc tạo client mới |
| `admin_policy_enforced` | Admin Google Workspace của tài khoản đó chặn scope | Người dùng nhờ admin cho phép, hoặc dùng Gmail cá nhân |
| `access_denied` | Người dùng đã bấm từ chối trên trang đồng ý | Đăng nhập lại và bấm cho phép |
| Hiện màn hình "unverified app" | App xin scope khác với scope khai trong Data Access | Kiểm tra Data Access chỉ có `drive.file` |

## Nguồn chính thức

- <https://developers.google.com/workspace/guides/create-project>
- <https://developers.google.com/workspace/guides/enable-apis>
- <https://developers.google.com/workspace/guides/configure-oauth-consent>
- <https://support.google.com/cloud/answer/15544987> (Get started, Personal mode)
- <https://support.google.com/cloud/answer/15549945> (Audience, Testing/In production, 7 ngày)
- <https://support.google.com/cloud/answer/15549049> (Branding, logo, brand verification)
- <https://support.google.com/cloud/answer/15549257> (Clients, secret, tự xoá sau 6 tháng)
- <https://developers.google.com/workspace/drive/api/guides/api-specific-auth> (drive.file là non-sensitive)
- <https://developers.google.com/identity/protocols/oauth2/native-app> (Desktop, loopback, PKCE, mã lỗi)
- <https://support.google.com/cloud/answer/7454865> và <https://support.google.com/cloud/answer/13464323> (unverified app, khi nào không cần xác minh)
