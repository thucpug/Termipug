# Termipug

[English](README.md) | **Tiếng Việt**

App quản lý SSH cho Windows, nhỏ và nhanh. Một file exe, danh sách máy chủ được mã hóa, bấm vào là mở terminal. Đồng bộ và chia sẻ đi qua Google Drive của chính bạn, nên không có máy chủ Termipug và không phải tạo tài khoản nào.

![Danh sách host](docs/images/hosts-vi.png)

## Tính năng

**Host**
- Chia nhóm, đổi tên, chia sẻ, kéo để đổi thứ tự; một host thuộc nhiều nhóm được, tên nhóm hiện ngay trên thẻ
- Lưu được cả VPS Windows: bấm vào là mở cửa sổ Remote Desktop của Windows, tự đăng nhập bằng mật khẩu đã lưu
- Một nút kiểm tra VPS nào còn vào được SSH hoặc Remote Desktop: chấm xanh hoặc đỏ trên từng thẻ, không cần đăng nhập
- Gõ để tìm, hoặc gõ `user@ip:port` để kết nối ngay mà không cần lưu trước
- Logo đúng hệ điều hành của VPS, tự nhận diện mỗi lần kết nối (Ubuntu, Debian, AlmaLinux, Rocky, CentOS, Fedora, Alpine, Arch...)
- Ngày hết hạn cho từng VPS: thẻ host và một dòng nhắc sẽ báo trước khi hết hạn thuê

**Terminal**

![Terminal](docs/images/terminal-vi.png)

- Nhiều tab, kéo đổi chỗ được, mỗi tab một phiên riêng; chạy tốt vim, htop, tmux
- Gợi ý lệnh bằng chữ mờ từ những lệnh bạn đã gõ, giống PowerShell
- Lệnh lưu sẵn cho mọi VPS, một nhóm hoặc một VPS: bấm để điền, bấm ▶ để chạy. Lệnh của nhóm đang chia sẻ thì người nhận cũng dùng được
- Chia một tab thành tối đa bốn terminal, gõ một lần vào mọi ô được tích
- Thả file hoặc thư mục vào terminal để tải lên thư mục đang đứng
- Bảng file cạnh terminal: duyệt thư mục trên VPS, tải về file, cả thư mục hoặc nén thành một file .zip, tải lên, sửa nhanh file cấu hình, đổi tên, xóa
- SSH tunnel: nối HeidiSQL, DBeaver và phần mềm khác trên máy bạn vào database chỉ mở bên trong VPS, mẫu sẵn cho MySQL, PostgreSQL và Redis
- CPU, RAM, ổ đĩa của VPS ở chân terminal, đổi màu khi tải cao hoặc ổ sắp đầy
- Mở luôn các bản Linux trên máy bạn (WSL), không cần SSH
- Tự kết nối lại khi rớt mạng, nội dung trên màn hình vẫn còn
- Bảy tone màu: Termipug, Xanh lá tối, Dracula, One Dark, Nord, Tokyo Night, Catppuccin Mocha
- Tô nổi địa chỉ IP, lỗi và cảnh báo; tìm trong màn hình, đổi cỡ chữ, bôi đen là copy

**Key và bảo mật**
- Hiện SSH key của máy cùng fingerprint, chưa có thì tạo, và cài key lên VPS giúp bạn
- Hỏi trước khi tin một máy chủ mới; máy chủ quen mà đổi key thì chặn lại, trước khi gửi mật khẩu
- Ghi log mọi phiên, mã hóa và chỉ lưu trên máy này

**Đồng bộ và chia sẻ**
- Đăng nhập Google ở máy khác là có lại danh sách
- Chia sẻ một nhóm cho nhiều Gmail, mỗi người quyền Xem (kết nối, dùng lệnh lưu sẵn) hoặc Sửa (thêm host vào nhóm và sửa host trong nhóm cho cả nhóm). Bạn chọn VPS nào trong nhóm được chia sẻ, và ai cũng tự nhận các thay đổi

Giao diện có tiếng Việt và tiếng Anh, đổi bằng nút **EN | VI** trên thanh tiêu đề.

## Cài đặt

Chép `Termipug.exe` vào đâu cũng được rồi chạy. App cần Windows 10 hoặc 11 có WebView2; Windows 11 có sẵn, máy nào thiếu thì app sẽ đề nghị cài.

File exe chưa ký số nên lần đầu Windows SmartScreen có thể cảnh báo. Chọn **More info** rồi **Run anyway**.

Lần chạy đầu, bạn đặt mật khẩu chính và nhận một mã khôi phục. Hãy cất mã ở nơi an toàn: mất cả mật khẩu lẫn mã thì không ai mở được danh sách, kể cả bạn.

## Phím tắt

| Phím | Việc |
|---|---|
| `→` hoặc `End` | Điền toàn bộ gợi ý |
| `Ctrl` `→` | Điền từng từ |
| `F2` | Hiện gợi ý dạng danh sách |
| `Ctrl` `Shift` `C` / `V` | Copy / dán |
| `Ctrl` `F` | Tìm trong terminal |
| `Ctrl` `+` / `-` / `0` | Cỡ chữ |
| `Ctrl` `Tab`, `Ctrl` `1`…`9` | Đổi tab |
| `Alt` `←` `→` `↑` `↓` | Đổi ô khi chia màn hình |

## Build

Cần có:
- [Go](https://go.dev/dl/) 1.27 trở lên
- [Node.js](https://nodejs.org/) 24 trở lên
- Wails CLI: `go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.3`

Không cần trình biên dịch C. Sau đó:

```powershell
git clone https://github.com/thucpug/Termipug.git
cd Termipug
wails build -webview2 embed -trimpath
```

Kết quả là `build\bin\Termipug.exe`.

### Đồng bộ và chia sẻ qua Google (không bắt buộc)

Bỏ qua bước này thì mọi thứ vẫn chạy, trừ đồng bộ và chia sẻ.

1. Tạo OAuth client của riêng bạn theo [docs/google-setup.md](docs/google-setup.md).
2. Lưu file JSON tải về thành `internal/gdrive/client/oauth_client.json`. Git bỏ qua file này.
3. Build lại.

### Khi phát triển

```powershell
wails dev                            # chạy và tự nạp lại khi sửa code
go run -C test .                     # test phần Go
cd frontend; npm run check           # kiểm tra kiểu
node scripts/check-i18n.mjs          # câu nào cũng đã có bản dịch
pwsh scripts/bench.ps1               # thời gian mở, dung lượng, RAM
```

## Dữ liệu nằm ở đâu

| Dữ liệu | Nơi lưu |
|---|---|
| Host, nhóm, key, máy chủ đã tin | `%APPDATA%\Termipug\vault.tpv`, 5 bản gần nhất trong `backups\` |
| Logs, lịch sử lệnh, tunnel, token Google | `%LOCALAPPDATA%\Termipug`, không bao giờ đồng bộ |

Danh sách được mã hóa bằng XChaCha20-Poly1305 với một khóa ngẫu nhiên; khóa này lại được khóa bằng mật khẩu chính (Argon2id) và bằng mã khôi phục. "Nhớ trên máy này" giữ khóa bằng Windows DPAPI, nên chỉ mở được dưới tài khoản Windows của bạn. Google Drive chỉ nhận file đã mã hóa. Phần mềm chạy dưới chính tài khoản Windows của bạn thì nằm ngoài phạm vi bảo vệ này.

## App được làm bằng gì

Go và [Wails](https://wails.io), giao diện Svelte 5 và [xterm.js](https://xtermjs.org). Các phần của app được mô tả trong [docs/architecture.md](docs/architecture.md). Logo hệ điều hành lấy từ [Simple Icons](https://simpleicons.org) và thuộc về chủ sở hữu của chúng.

## Giấy phép

[MIT](LICENSE): được dùng, sửa và chia sẻ lại thoải mái, chỉ cần giữ dòng ghi bản quyền.
