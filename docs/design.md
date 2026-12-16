# Design tokens

Rút từ các màn hình đã duyệt trong `docs/design/*.dc.html`. Trong code, các giá trị này nằm ở `frontend/src/styles/tokens.css` (CSS custom properties); màu terminal ở `frontend/src/lib/term.ts`, màu logo distro ở `frontend/src/lib/distro.ts`.

Giao diện chỉ có nền tối. Không dùng web font hay thư viện UI.

## Màu

| Token | Giá trị | Dùng cho |
|---|---|---|
| `--bg` | `#17181C` | nền app, nền ô nhập, nền terminal |
| `--bg-header` | `#121316` | thanh tiêu đề, nền khung log |
| `--bg-panel` | `#1E2025` | panel bên phải, footer terminal, hộp thoại |
| `--bg-card` | `#212329` | thẻ host, bảng, ô tìm kiếm |
| `--bg-card-hover` | `#282B32` | thẻ khi rê chuột |
| `--bg-hover` | `#25272D` | menu trái, tab khi rê chuột |
| `--bg-ghost-hover` | `#2E3138` | nút chìm khi rê chuột, dòng log đang chọn |
| `--bg-nav-on` | `#2B2E35` | mục menu đang mở |
| `--bg-chip-on` | `#343840` | chip nhóm đang chọn, số bước |
| `--bg-seg-on` | `#3A3E47` | nút đang chọn trong "Đăng nhập bằng" |
| `--line` | `#2D3037` | viền thẻ, đường kẻ |
| `--line-soft` | `#26282E` | viền phải của menu trái |
| `--line-mid` | `#3A3D46` | viền chip, ô tìm kiếm, hộp fingerprint |
| `--line-input` | `#4A4E58` | viền ô nhập, nút phụ |
| `--line-on` | `#6A6F7B` | viền chip đang chọn |
| `--text` | `#F0EFEC` | chữ chính |
| `--text-2` | `#C6C8CE` | nhãn, đoạn mô tả, menu |
| `--text-3` | `#B4B6BD` | chữ phụ, địa chỉ |
| `--text-4` | `#A3A6AE` | gợi ý dưới checkbox, "Chưa kết nối" |
| `--text-body` | `#D5D6DA` | đoạn giải thích trên màn kết nối |
| `--accent` | `#E8B97A` | nút chính, link, viền focus, con trỏ terminal |
| `--accent-hover` | `#F3CF9C` | nút chính khi rê chuột |
| `--on-accent` | `#1B1610` | chữ trên nút chính |
| `--accent-tile` | `#3A2F22` | ô icon key |
| `--info` | `#7CC4D8` | "Đã đồng bộ", chấm "Đang mở", đang chia sẻ |
| `--info-text` | `#9AD6E6` | chữ "Đang mở" |
| `--info-bg` / `--info-fg` | `#1D2A30` / `#D5E6EC` | thanh chia sẻ, ghi chú thông tin |
| `--info-line` / `--info-strong` | `#4C7483` / `#BFE3EE` | nút trên thanh chia sẻ |
| `--danger` | `#F2A184` | lỗi, nút xóa, mất kết nối |
| `--danger-line` | `#8A5544` | viền nút nguy hiểm |
| `--danger-line-strong` | `#B5654A` | viền key lạ, ô nhập lỗi |
| `--danger-bg` / `--danger-fg` | `#33231E` / `#F8CDBB` | thanh mất kết nối, cảnh báo |
| `--danger-tile` | `#4A2A20` | ô icon cảnh báo |

Terminal (xterm): nền `#17181C`, chữ `#E4E3DF`, con trỏ `#E8B97A`, vùng chọn `#4A4E58`. ANSI: đen `#2B2E35`, đỏ `#F2A184`, xanh lá `#A9CF8B`, vàng `#E8B97A`, xanh dương `#8FB4E8`, tím `#D6A6E0`, cyan `#7CC4D8`, trắng `#E4E3DF`; bản sáng: `#7A7F8B`, `#F7BBA5`, `#C2E2A8`, `#F3CF9C`, `#B1CDF2`, `#E6C2EC`, `#A3DCEA`, `#F0EFEC`. Xanh dương và tím không có trong thiết kế, chọn cho cùng độ sáng.

Logo distro: logo trắng trên ô màu riêng của distro (Ubuntu `#D9480F`, Debian `#B01E4B`, AlmaLinux `#14507A`, Rocky `#0B7F59`, CentOS `#5B3F8C`, Alpine `#0D597F`, chưa nhận diện `#4A4E58`...), trên tab dùng bản sáng hơn (Ubuntu `#F0764A`, Debian `#E0567A`...). Bảng đủ ở `distro.ts`.

## Chữ

- Giao diện: `'Segoe UI Variable Text', 'Segoe UI', system-ui, sans-serif`, 14px, line-height 1.4.
- Mã, địa chỉ, fingerprint: `'Cascadia Mono', Consolas, monospace`.
- Cỡ: 26px tiêu đề màn mở đầu và trang trống; 22px tiêu đề trang; 21px tiêu đề màn kết nối; 18px tiêu đề panel và hộp thoại; 17px thẻ key; 15px tên host, đoạn dẫn, ô tìm kiếm; 13px nhãn ô nhập, chữ phụ, footer; 12.5px địa chỉ trên thẻ; 12px dòng thời gian trên thẻ.
- Đậm 600 cho tiêu đề, nút, tên host, chip.

## Khoảng cách và kích thước

- Thanh tiêu đề cao 44px; tab cao 36px, bo `8px 8px 0 0`; nút cửa sổ rộng 44px.
- Menu trái rộng 212px, đệm `16px 12px`, mục cao 40px.
- Vùng chính đệm `18px 24px 28px` (trang thường `22px 24px 28px`), khoảng cách khối 18px.
- Panel phải rộng 410px, đệm `18px 22px 22px`, khoảng cách 15px. Cửa sổ hẹp hơn 1100px thì panel thay chỗ danh sách.
- Lưới host: cột tối thiểu 280px (260px khi mở panel), khe 12px; thẻ đệm 14px, ô logo 44px.
- Ô nhập và nút cao 42px, đệm ngang 12px / 16px; ô tìm kiếm và nút "Thêm host" cao 44px; chip cao 36px; nút chìm nhỏ 34–36px.
- Màn mở đầu rộng tối đa 440px, màn kết nối 560px, khoảng cách 18px.
- Footer terminal cao tối thiểu 45px.
- Cửa sổ nhỏ nhất 760×520.

## Bo góc

| Token | Giá trị | Dùng cho |
|---|---|---|
| `--r-ghost` | 7px | nút chìm, nút "Kết nối" trong ô tìm |
| `--r-ctl` | 9px | ô nhập, nút, chip, ghi chú |
| `--r-box` | 10px | ô tìm kiếm, khung mã, ô logo, menu |
| `--r-card` | 12px | thẻ host, bảng, hộp thoại |

## Trạng thái

- Focus: viền `2px solid #E8B97A`, lệch 2px; ô nhập đổi viền sang màu accent.
- Nút bị khóa khi đang chờ: mờ 55%.
- Chuyển động chỉ có thanh tiến trình khi kết nối, vòng quay nhỏ và con trỏ nhấp nháy; tắt hết khi `prefers-reduced-motion`.
