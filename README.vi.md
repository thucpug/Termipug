# Termipug

[English](README.md) | **Tiếng Việt**

App quản lý SSH/VPS cho Windows, nhỏ và nhanh, cho cá nhân và team nhỏ. Một file exe, danh sách máy chủ được mã hóa, bấm vào là mở terminal hoặc Remote Desktop. Đồng bộ và chia sẻ đi qua Google Drive của chính bạn, nên không có máy chủ Termipug và không phải tạo tài khoản nào.

![Danh sách host](docs/images/hosts-vi.png)

**Mục lục:** [Tính năng](#tính-năng) · [Cài đặt](#cài-đặt) · [Cách sử dụng](#cách-sử-dụng) · [Phím tắt](#phím-tắt) · [Câu hỏi thường gặp](#câu-hỏi-thường-gặp) · [Build](#build) · [Dữ liệu nằm ở đâu](#dữ-liệu-nằm-ở-đâu)

## Tính năng

**Danh sách VPS**
- Lưu cả VPS Linux (SSH) và VPS Windows (Remote Desktop), bấm vào là mở và tự đăng nhập
- Chia nhóm, kéo để đổi thứ tự; một VPS thuộc nhiều nhóm được, tên nhóm hiện ngay trên thẻ
- Một nút kiểm tra VPS nào còn sống: chấm xanh hoặc đỏ trên từng thẻ, không cần đăng nhập
- Gõ để tìm, hoặc gõ `user@ip:port` để kết nối ngay mà không cần lưu trước
- Nhận diện hệ điều hành và hiện đúng logo (Ubuntu, Debian, AlmaLinux, Rocky, CentOS, Fedora, Alpine, Arch, Windows...)
- Ngày hết hạn và ghi chú cho từng VPS, có dòng nhắc trước khi hết hạn thuê
- Xuất các VPS được chọn ra một file có mật khẩu để nhập vào Termipug trên máy khác

**Terminal**
- Nhiều tab, kéo đổi chỗ được; chạy tốt vim, htop, tmux
- Chia một tab thành tối đa bốn terminal, gõ một lần vào mọi ô được tích
- Gợi ý lệnh bằng chữ mờ từ những lệnh bạn đã gõ, giống PowerShell
- Lệnh lưu sẵn cho mọi VPS, một nhóm hoặc một VPS
- CPU, RAM, ổ đĩa của VPS ở chân terminal, đổi màu khi tải cao hoặc ổ sắp đầy
- Tự kết nối lại khi rớt mạng, nội dung trên màn hình vẫn còn
- Mở luôn các bản Linux trên máy bạn (WSL), không cần SSH
- Bảy tone màu, tô nổi địa chỉ IP, lỗi và cảnh báo; tìm trong màn hình, đổi cỡ chữ, bôi đen là copy

**File trên VPS**
- Duyệt thư mục ngay cạnh terminal, không phải đăng nhập lại
- Tải lên bằng kéo thả hoặc chọn file; tải về file, cả thư mục, hoặc đóng thành một file .zip
- Sửa file cấu hình trong app; báo trước nếu ai đó vừa sửa file đó
- Giải nén .zip, .tar, .tar.gz, .tar.bz2, .tar.xz ngay trên VPS
- Chọn nhiều mục một lúc, tạo thư mục, đổi tên, đổi quyền (chmod), xóa

**SSH tunnel**
- Nối HeidiSQL, DBeaver và phần mềm khác trên máy bạn vào dịch vụ chỉ mở bên trong VPS, có mẫu sẵn cho MySQL, PostgreSQL, Redis

**Làm việc nhóm**
- Chia sẻ một nhóm VPS cho nhiều Gmail, mỗi người quyền Xem hoặc Sửa, chọn đúng VPS muốn chia sẻ
- Một người đổi mật khẩu thì cả nhóm tự nhận mật khẩu mới; biết ai sửa, sửa lúc nào, lấy lại được mật khẩu cũ
- Đăng nhập Google ở máy khác là có lại danh sách của mình

**Bảo mật**
- Danh sách và mật khẩu được mã hóa trên máy, chỉ mở được bằng mật khẩu chính của bạn
- Hỏi trước khi tin một máy chủ mới; máy chủ quen mà đổi key thì chặn lại trước khi gửi mật khẩu
- Hiện SSH key của máy cùng fingerprint, chưa có thì tạo, và cài key lên VPS giúp bạn
- Ghi log mọi phiên, mã hóa và chỉ lưu trên máy này

Giao diện có tiếng Việt và tiếng Anh, đổi bằng nút **EN | VI** trên thanh tiêu đề.

## Cài đặt

1. Chép `Termipug.exe` vào đâu cũng được rồi chạy, không cần cài. App cần Windows 10 hoặc 11 có WebView2; Windows 11 có sẵn, máy nào thiếu thì app sẽ đề nghị cài.
2. File exe chưa ký số nên lần đầu Windows SmartScreen có thể cảnh báo. Chọn **More info** rồi **Run anyway**.
3. Đặt mật khẩu chính và cất **mã khôi phục** ở nơi an toàn. Mất cả hai thì không ai mở được danh sách, kể cả bạn.

Cập nhật: thoát app rồi chép đè file exe mới. Danh sách vẫn còn.

## Cách sử dụng

### Thêm và mở VPS

1. Bấm **Thêm host**, chọn **Kết nối bằng**: **SSH** cho Linux, **Remote Desktop (Windows)** cho VPS Windows.
2. Nhập IP, user, mật khẩu. Với SSH, bạn chọn đăng nhập bằng mật khẩu, key của máy này hoặc key lưu trong app.
3. Bấm **Lưu và kết nối**. Lần sau chỉ cần bấm vào thẻ VPS.

![Terminal](docs/images/terminal-vi.png)

Lần đầu vào một VPS, app hiện fingerprint để bạn xác nhận. VPS Windows mở trong cửa sổ Remote Desktop riêng; lần đầu Windows có thể hỏi có tin máy này không.

Để vào VPS bằng key thay cho mật khẩu: mở **SSH Key** ở cột trái, tạo key nếu chưa có, rồi bấm **Cài lên VPS**.

### Quản lý file

![Bảng file](docs/images/files-vi.png)

Mở một VPS Linux rồi bấm **File** ở chân terminal.

| Muốn | Làm |
|---|---|
| Vào thư mục, sửa file | Bấm vào tên. File chữ tới 1 MB mở ngay trong app, `Ctrl` `S` để lưu |
| Tải lên | Kéo thả vào bảng, hoặc bấm biểu tượng mũi tên lên ở đầu bảng |
| Tải về | **⋯** → **Tải về**, hoặc **Tải về dạng .zip** |
| Giải nén | **⋯** cạnh file nén → **Giải nén…**, vào thư mục mới hoặc ngay tại chỗ |
| Đổi quyền, đổi tên, xóa | **⋯** → **Đổi quyền**, **Đổi tên**, **Xóa** |
| Chọn nhiều mục | Tích ô đầu dòng. `Ctrl` + bấm để thêm bớt, `Shift` + bấm để chọn một dãy. Các nút tải về, nén, đổi quyền, xóa hiện ở trên danh sách |

App chỉ làm được những gì user đang đăng nhập có quyền; chưa hỗ trợ sudo. Tải về dạng .zip không cần VPS cài `zip`. Giải nén file .zip thì VPS cần có `unzip` hoặc `python3`.

### Chia màn hình và gõ chung

![Chia màn hình](docs/images/split-vi.png)

1. Bấm biểu tượng hai ô (**Chia đôi**) ở chân terminal, chọn một tab đang mở hoặc một VPS. Tối đa bốn ô.
2. Bấm **Gõ chung**. Từ lúc đó phím bấm, dán và lệnh lưu sẵn vào mọi ô có viền vàng.
3. Bỏ tích **Nhận phím gõ chung** ở ô nào không muốn nhận.

Ô bị mất kết nối sẽ tự bỏ tích. Nối lại xong hãy xem nó đang ở thư mục nào rồi mới tích lại.

### SSH tunnel

Dùng khi database chỉ mở bên trong VPS.

1. Mở VPS, bấm **Tunnel** ở chân terminal → **Thêm tunnel** → chọn mẫu, ví dụ MySQL → **Lưu**.
2. Bấm **Bật**.
3. Trong HeidiSQL hoặc DBeaver, nhập host `127.0.0.1` và cổng của máy này, ví dụ `13306`.

Tunnel chạy khi tab còn mở và chỉ máy bạn dùng được.

### Lệnh lưu sẵn

Bấm **Lệnh** ở chân terminal → **Lưu lệnh**, chọn dùng cho mọi VPS, một nhóm hoặc chỉ VPS này. Bấm tên lệnh để điền vào dòng lệnh, bấm **▶** để chạy luôn. Lệnh nguy hiểm thì bật hỏi trước khi chạy.

### Chia sẻ cho team

Cần bản Termipug có sẵn Google client, xem [phần Build](#đồng-bộ-và-chia-sẻ-qua-google-không-bắt-buộc).

**Người chia sẻ**
1. Vào **Cài đặt** → **Đăng nhập Google**.
2. Bấm **⋮** cạnh tên nhóm → **Chia sẻ nhóm**.
3. Nhập Gmail người nhận, chọn **Xem** hoặc **Sửa**, tích các VPS muốn chia sẻ rồi bấm **Chia sẻ**.
4. Gửi mã chia sẻ cho họ qua Zalo hoặc Telegram.

**Người nhận**
1. Bấm **Nhập mã chia sẻ**, đăng nhập đúng Gmail được mời.
2. Dán mã và chọn file trong trang Google vừa mở.

Sau đó mọi thay đổi tự cập nhật. Cả người Xem và người Sửa đều đọc được mật khẩu của các VPS được chia sẻ.

### Chuyển VPS sang máy khác bằng file

Dùng khi không muốn qua Google.

1. Bấm biểu tượng hai mũi tên **⇅** cạnh nút **Kiểm tra** → **Xuất VPS ra file…**
2. Tích các VPS, đặt mật khẩu cho file (ít nhất 8 ký tự) rồi chọn nơi lưu.
3. Ở máy kia, bấm **⇅** → **Nhập VPS từ file…**, chọn file và nhập mật khẩu đó.

Đây là bản chép một lần, không tự cập nhật về sau. VPS đã có sẵn ở máy kia thì giữ nguyên. Key riêng của máy không đi theo file. Hãy gửi file và mật khẩu bằng hai đường khác nhau.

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
| `Ctrl` `S` | Lưu file đang sửa |

## Câu hỏi thường gặp

**Quên mật khẩu chính?** Dùng mã khôi phục ở màn hình mở khóa. Không có mã thì không lấy lại được.

**VPS báo đổi key và bị chặn?** Bình thường nếu bạn vừa cài lại VPS: bấm **Tôi vừa cài lại VPS, tin key mới**. Nếu không, hãy kiểm tra với nhà cung cấp trước.

**Không thấy nút File hoặc Tunnel?** Hai nút này chỉ có ở tab SSH đã kết nối, không có ở WSL và VPS Windows.

**Tunnel báo VPS không cho chuyển tiếp cổng?** Bật `AllowTcpForwarding yes` trong `/etc/ssh/sshd_config` của VPS rồi khởi động lại dịch vụ SSH.

**Cứ vài ngày lại phải đăng nhập Google?** Google client đang ở chế độ Testing. Xem Bước 6 trong [docs/google-setup.md](docs/google-setup.md).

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
