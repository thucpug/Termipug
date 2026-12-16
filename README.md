# Termipug

App Windows quản lý SSH cho VPS cá nhân: một file exe, danh sách host được mã hóa, bấm vào host là mở terminal.

## Dùng

Chạy `build\bin\Termipug.exe`. Lần đầu app hỏi mật khẩu chính và đưa mã khôi phục, hãy cất mã này.

| Dữ liệu | Nơi lưu |
|---|---|
| Danh sách host, key, known hosts (mã hóa) | `%APPDATA%\Termipug\vault.tpv`, 5 bản cũ trong `backups\` |
| Logs (mã hóa), khóa đã nhớ (DPAPI), token Google | `%LOCALAPPDATA%\Termipug` |

Phím tắt trong terminal: `Ctrl+Shift+C` / `Ctrl+Shift+V` copy, dán; `Ctrl+F` tìm; `Ctrl` `+` `-` `0` cỡ chữ; `Ctrl+Tab`, `Ctrl+1..9` đổi tab.

## Build

Cần Go 1.27, Node 24 và Wails CLI (`go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.3`).

```
wails build -webview2 embed -trimpath
go test ./...
pwsh scripts/bench.ps1
```

Để bật đồng bộ và chia sẻ qua Google, làm theo `docs/google-setup.md`, đặt file JSON tải về thành `internal/gdrive/client/oauth_client.json` rồi build lại.

## Tài liệu

- `docs/architecture.md`: các phần của app và hàm giữa chúng
- `docs/design.md`, `docs/design/`: giao diện đã duyệt
- `docs/google-setup.md`: tạo OAuth client
