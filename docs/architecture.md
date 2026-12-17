# Kiến trúc Termipug

App desktop Windows quản lý SSH VPS cá nhân. Go + Wails v2 + Svelte 5 + xterm.js, đóng gói một file exe.
Ưu tiên: khởi động nhanh, nhẹ, ít thư viện. Giao diện tiếng Việt; code, tên biến và comment tiếng Anh.

Mục tiêu: thấy danh sách host dưới 1 giây, exe dưới 20 MB, RAM dưới 150 MB khi chưa mở terminal.

Các chữ ký dưới đây là hợp đồng giữa các package. Muốn đổi phải sửa file này và mọi nơi dùng.

## Phân chia

| Package | Việc | Phụ thuộc |
|---|---|---|
| `internal/model` | kiểu dữ liệu chung | không |
| `internal/keystore` | DPAPI | `x/sys/windows` |
| `internal/vault` | mã hóa, đọc/ghi, gộp | model |
| `internal/sshx` | kết nối, phiên terminal, host key, distro | model |
| `internal/sshkey` | key của máy, fingerprint, cài key | model |
| `internal/logs` | lịch sử và nội dung phiên, mã hóa | không |
| `internal/gdrive` | OAuth, đồng bộ, chia sẻ | model, vault |
| `internal/conpty` | chạy chương trình trên máy trong pseudo console của Windows, dùng cho WSL | i18n |
| `internal/remote` | file trên VPS qua SFTP: liệt kê, sửa file chữ, tải về | i18n, `github.com/pkg/sftp` |
| `internal/rdp` | mở cửa sổ Remote Desktop của Windows (`mstsc.exe`) và cho nó mượn mật khẩu | `x/sys/windows` |
| `app.go` | nối các phần, hàm cho giao diện | tất cả |

Các package trong `internal` không import Wails và không import lẫn nhau ngoài bảng trên.
Thông báo lỗi trả về cho người dùng viết tiếng Việt, nói rõ chuyện gì và cách xử lý. Không bao giờ ghi mật khẩu, private key hay khóa vào lỗi hoặc log.

## internal/keystore

```go
func Protect(plain []byte, entropy string) ([]byte, error)    // DPAPI, current user
func Unprotect(blob []byte, entropy string) ([]byte, error)
```

## internal/vault

File `%APPDATA%\Termipug\vault.tpv`: JSON gồm `format:"termipug-vault"`, `version:1`, `vaultId`, tham số Argon2id, salt, khóa dữ liệu (DEK) được bọc bằng mật khẩu và bằng mã khôi phục, nonce, ciphertext base64.
XChaCha20-Poly1305, toàn bộ header là AAD. Argon2id 64 MiB, t=3, p=4. Ghi file tạm, fsync, rename; giữ 5 backup trong `backups\`.
Khi đọc file phải giới hạn tham số Argon2 để file lạ không làm cạn RAM.

```go
var ErrWrongSecret, ErrCorrupt, ErrLocked, ErrDifferentVault error

type Store struct{ /* an toàn khi gọi từ nhiều goroutine */ }

func New(dir string) *Store
func (s *Store) Exists() bool
func (s *Store) IsOpen() bool
func (s *Store) ID() string
func (s *Store) Create(password string) (recoveryCode string, err error)
func (s *Store) UnlockPassword(password string) error
func (s *Store) UnlockRecovery(code string) error   // bỏ qua hoa thường, dấu gạch, khoảng trắng
func (s *Store) UnlockKey(dek []byte) error         // đường nhanh khi máy đã nhớ, không chạy Argon2
func (s *Store) ExportKey() ([]byte, error)         // DEK, để keystore bọc bằng DPAPI
func (s *Store) SubKey(purpose string) ([]byte, error) // HKDF từ DEK, 32 byte
func (s *Store) Lock()                              // xóa khóa và dữ liệu khỏi bộ nhớ trong khả năng của Go
func (s *Store) View(fn func(d *model.Data) error) error   // không được sửa d
func (s *Store) Update(fn func(d *model.Data) error) error // sửa bản sao, ghi đĩa xong mới nhận; fn lỗi thì không đổi gì
func (s *Store) ChangePassword(newPassword string) error
func (s *Store) NewRecoveryCode() (string, error)
func (s *Store) VerifyPassword(password string) error
func (s *Store) OnChange(fn func())                 // gọi sau mỗi lần Update ghi thành công

// đồng bộ
func (s *Store) Raw() ([]byte, error)               // nội dung file đang mã hóa, để tải lên
func (s *Store) MergeRemote(raw []byte) (changedLocal, remoteStale bool, err error) // cùng vaultId; khác thì ErrDifferentVault
func (s *Store) AdoptForeign(raw []byte, password string) error // vault này trở thành vault trong raw (vaultId, DEK, mật khẩu, mã khôi phục của nó), dữ liệu đang có được gộp vào
func (s *Store) Install(raw []byte) error           // máy mới: đặt file tải từ Drive làm vault, chỉ khi chưa có vault
func Merge(a, b model.Data) model.Data              // thuần túy, giao hoán; bằng UpdatedAt thì chọn theo cách cố định

// file chia sẻ
func SealShare(p model.SharePayload, key []byte) ([]byte, error)
func OpenShare(raw, key []byte) (model.SharePayload, error)
func EncodeShareCode(fileID string, key []byte) string            // "TPUG1-..." có checksum
func DecodeShareCode(code string) (fileID string, key []byte, err error)
```

`MergeRemote`: header (mật khẩu, mã khôi phục) đổi ở máy khác cũng phải được nhận, theo `headerUpdatedAt`.
Mã khôi phục: 120 bit ngẫu nhiên, 24 ký tự chia 6 nhóm 4, bảng chữ không có ký tự dễ nhầm.

## internal/sshx

```go
type Credentials struct {
	Password   string
	PrivateKey []byte // PEM
	Passphrase string
}
type Target struct {
	Addr   string; Port int; User string
	Creds  Credentials
	Legacy bool
	Known  []model.KnownHost // các key đã tin của Addr:Port
	DetectOS bool
}
type HostKeyPrompt struct {
	Addr string; Type string; Key string; Fingerprint string
	Changed bool; Old []model.KnownHost
}
type Handler interface {
	HostKey(ctx context.Context, p HostKeyPrompt) bool              // chặn đến khi người dùng trả lời; true = tin
	Password(ctx context.Context, reason string) (pw string, ok bool) // hỏi lại khi bị từ chối
	Opened()
	Output(p []byte)    // đã gom khoảng 10 ms; p không được giữ lại sau khi hàm trả về
	OS(id string)
	Closed(err error)   // gọi đúng một lần; nil = người dùng hoặc shell thoát bình thường
}
type Session struct{}
func Dial(ctx context.Context, t Target, cols, rows int, h Handler) *Session // trả về ngay, chạy nền
func (s *Session) Write(p []byte) error
func (s *Session) Resize(cols, rows int) error
func (s *Session) Ack(n int)            // giao diện đã vẽ n byte; quá 1 MiB chưa ack thì ngừng đọc
func (s *Session) Latency() time.Duration
func (s *Session) Exec(ctx context.Context, cmd string, stdin io.Reader) (stdout []byte, err error) // chạy lệnh trên kết nối đang mở, kênh riêng, không PTY, không đăng nhập lại; stdout tối đa 1 MiB
func (s *Session) DialTCP(ctx context.Context, addr string) (*Conn, error) // VPS nối tới addr giúp, cho tunnel; lỗi là ErrForwardDenied, ErrNoService hoặc ErrUnreachable
func (c *Conn) Send(ctx context.Context, r io.Reader) error // chép r sang đầu kia, giữ nhịp như Exec; Conn còn có Read, CloseWrite, Close
func (s *Session) Close()

func Run(ctx context.Context, t Target, h Handler, cmd string, stdin []byte) (out []byte, err error) // lệnh đơn, dùng để cài key
func ParseOSRelease(s string) string     // trả id distro
func ParseTarget(s string) (user, addr string, port int, err error) // "user@host:port", hỗ trợ IPv6
var ErrAuth, ErrHostKeyRejected, ErrTimeout, ErrRefused, ErrUnreachable error
```

- Host key được kiểm tra trước khi gửi bất kỳ mật khẩu nào. Đã có key lưu thì đặt `HostKeyAlgorithms` theo loại đó trước.
- Keepalive 30 giây, hỏng 3 lần thì coi là mất kết nối. Timeout kết nối 15 giây.
- Thử key trước, rồi password, rồi keyboard-interactive bằng cùng mật khẩu.
- PTY `xterm-256color`. Nhận diện distro chạy ở session riêng sau khi shell đã mở, lỗi thì bỏ qua.
- `Exec` giới hạn lượng dữ liệu đang trên đường theo độ trễ đo được, để phím gõ trong shell cùng kết nối không phải chờ sau file đang tải lên. Lệnh bị cắt giữa chừng chỉ thấy hết dữ liệu vào, nên phải tự nhận ra dữ liệu chưa đủ.

## internal/sshkey

```go
type Info struct {
	Exists bool; Path, Type, Comment, Public, SHA256, MD5 string
	Encrypted bool; CreatedAt int64
}
func Machine() (Info, error)                       // ~/.ssh: id_ed25519, id_ecdsa, id_rsa
func CreateMachine(comment, passphrase string) (Info, error) // ed25519; file đã có thì báo lỗi, không ghi đè
func LoadMachinePrivate() ([]byte, error)
func Inspect(privatePEM []byte, passphrase string) (model.Key, error) // dùng khi import
func InstallCommand(publicLine string) (cmd string, stdin []byte)     // thêm vào authorized_keys, chạy lại không bị trùng
```

## internal/logs

Thư mục `%LOCALAPPDATA%\Termipug\logs`. Nội dung được mã hóa theo từng khối, ghi nối tiếp được, app tắt đột ngột vẫn đọc được phần đã ghi.

```go
type Kind string // "session", "sync", "share", "vault"
type Entry struct {
	ID string; Kind Kind; Title string; HostID, Target string
	Start, End int64; OK bool; Result string; HasOutput bool
}
type Log struct{}
func Open(dir string, key []byte) (*Log, error)
func (l *Log) Begin(title, hostID, target string, withOutput bool) (*Recorder, error)
func (l *Log) Event(kind Kind, title, result string, ok bool) error
func (l *Log) List() ([]Entry, error)      // mới nhất trước
func (l *Log) Read(id string) (string, error) // chữ thuần, đã bỏ mã điều khiển ANSI
func (l *Log) Prune(keepDays int) error    // 0 = giữ mãi
func (l *Log) Close() error
func (r *Recorder) Write(p []byte) (int, error) // không chặn phiên SSH lâu
func (r *Recorder) End(ok bool, result string) error
```

## internal/rdp

```go
type Target struct{ Addr string; Port int; User, Password string }
func Open(t Target) (*Window, error)   // chạy mstsc /v:host:port, trả về ngay
func (w *Window) Wait()                // tới khi cửa sổ đóng và mật khẩu đã được lấy lại
func (w *Window) Focus()
func Forget()                          // lấy lại mọi mật khẩu đang cho mượn; gọi khi khóa và khi thoát app
```

- Host có `os == "windows"` mở bằng Remote Desktop, còn lại bằng SSH. Không dùng trường riêng vì bản 1.0.0 bỏ mất trường nó không biết khi ghi lại vault và file nhóm, còn `os` thì giữ.
- `mstsc` không nhận mật khẩu trên dòng lệnh mà tìm trong Windows Credential Manager mục `TERMSRV/<địa chỉ>` (không có cổng). App đặt mục đó khi mở, loại mất khi đăng xuất Windows, và xóa khi cửa sổ cuối cùng tới địa chỉ đó đóng. Mục người dùng tự lưu trước đó được trả lại.
- Không có mật khẩu thì không đặt gì, Windows tự hỏi. Cảnh báo chứng chỉ để `mstsc` hỏi.

## Giao diện gọi Go

Wails sinh binding vào `frontend/wailsjs`. Frontend chỉ gọi qua `frontend/src/lib/api.ts`; khi không có `window.go` (chạy trong trình duyệt) file này dùng dữ liệu giả.

```go
Status() Status                                   // {state:"new"|"locked"|"open", sync:SyncState, version, lang:"vi"|"en"|""}
SetLanguage(lang string) error
CreateVault(password string, remember bool) (string, error)   // trả mã khôi phục
Unlock(secret string, recovery, remember bool) error
Lock() error
SetRemember(on bool) error
ChangePassword(oldPassword, newPassword string) error
NewRecoveryCode(password string) (string, error)
SaveRecoveryFile(code string) error               // hộp thoại lưu file

List() HostList                                   // {groups:[GroupView], hosts:[HostView]}
SaveHost(in HostInput) (HostView, error)          // password null = giữ nguyên; expiresAt sai dạng thì báo lỗi
DeleteHost(id string) error
DuplicateHost(id string) (HostView, error)        // không chép expiresAt
RevealPassword(id string) (string, error)
SaveGroup(id, name string) (GroupView, error)     // id rỗng = tạo mới
ReorderGroups(ids []string) error                 // thứ tự nhóm, đồng bộ theo cài đặt
DeleteGroup(id string) error                      // host trong nhóm chuyển ra ngoài

MachineKey() (MachineKey, error)
CreateMachineKey(comment, passphrase string) (MachineKey, error)
Keys() []KeyView
SaveMachineKeyToVault(passphrase string) (KeyView, error)
ImportKey(name, passphrase string) (KeyView, error)  // mở hộp thoại chọn file; id rỗng = người dùng bấm hủy
DeleteKey(id string) error
InstallKey(hostID, keyID string) error            // keyID "machine" = key của máy

KnownHosts() []KnownHostView
DeleteKnownHost(id string) error

OpenRDP(hostID string) error                                 // host Windows: mở cửa sổ riêng, đang mở thì đưa lên trước
OpenSession(hostID string, cols, rows int) (string, error)   // trả session id
OpenQuick(target string, cols, rows int) (string, error)     // "user@host:port"
Reconnect(sid string, cols, rows int) error
AutoReconnect(sid string) error                              // app tự nối lại; chỉ ghi log khi vào được
SessionInput(sid, b64 string) error
SessionResize(sid string, cols, rows int) error
SessionAck(sid string, n int)
CloseSession(sid string) error
AnswerHostKey(sid string, trust bool) error
AnswerPassword(sid, password string, save, ok bool) error
SaveQuickHost(sid, name string) (HostView, error)
SessionStats(sid string) (VpsStats, error)           // CPU, RAM, ổ đĩa của VPS; ok false = VPS không cho biết, thôi hỏi

Tunnels(sid string) ([]TunnelView, error)            // các tunnel của host trong tab; kết nối nhanh thì của riêng tab
SaveTunnel(sid string, in TunnelInput) (TunnelView, error) // id rỗng = thêm; đang chạy thì chạy tiếp theo cấu hình mới
DeleteTunnel(sid, id string) error                   // đang chạy thì tắt luôn
StartTunnel(sid, id string) error                    // mở cổng trên máy này; lỗi khi cổng bận hoặc tab chưa kết nối
StopTunnel(sid, id string) error

PrepareUpload(sid string, paths []string) (UploadPlan, error)  // tìm thư mục shell đang đứng; không ghi gì
StartUpload(sid string, paths []string, dir string, overwrite bool) (string, error) // trả upload id, chạy nền; mỗi phiên một lượt
CancelUpload(id string)

ListFiles(sid, dir string) (remote.Listing, error)     // dir rỗng = thư mục shell đang đứng, không chắc thì home; "~" cũng được
ReadFile(sid, path string) (remote.Text, error)        // {text, crlf, stamp}; tối đa 1 MiB, UTF-8, một kiểu xuống dòng
SaveFile(sid, path, text string, crlf bool, stamp string) (SavedFile, error) // {stamp, changed}; changed = file đã khác stamp nên chưa ghi; stamp rỗng = ghi đè
MakeDir(sid, dir, name string) error
RenameFile(sid, path, name string) error               // trong cùng thư mục, không ghi đè
DeleteFiles(sid string, paths []string) error          // thư mục thì xóa cả bên trong; dừng ở mục đầu tiên bị lỗi
ChangeMode(sid string, paths []string, perm uint32, deep bool) error // perm như 0644; deep = cả bên trong, thư mục được thêm x ở chỗ có r
Extract(sid, archive string, here bool) (string, error) // giải nén cạnh file đó: vào thư mục mới (trả tên), hoặc ngay tại chỗ và thay file trùng tên
PrepareUploadTo(sid string, paths []string, dir string) (UploadPlan, error) // như PrepareUpload nhưng biết trước thư mục; sau đó dùng StartUpload
Download(sid string, paths []string) (string, error)   // hỏi nơi lưu, trả download id, chạy nền; rỗng = người dùng bấm hủy; mỗi phiên một lượt
DownloadZip(sid string, paths []string) (string, error) // các mục phải cùng thư mục; như Download nhưng ra một file .zip; total luôn là 0 vì không biết trước
CancelDownload(id string)
PickUpload(folder bool) ([]string, error)              // hộp thoại chọn file hoặc một thư mục để tải lên

Logs() []LogView
ReadLog(id string) (string, error)
ExportLog(id string) error
Commands(hostID string) ([]CommandView, error)     // lệnh lưu sẵn dùng được cho host: {id, name, text, confirm, scope:"host"|"group"|"all", groupId, group, shared, readOnly}
CheckHosts(ids []string) error                     // gõ cổng SSH hoặc Remote Desktop từng host, không đăng nhập; sự kiện host:check {id, ok, ms, message}
SaveCommand(in CommandInput) error                 // {id, name, text, confirm, scope, groupId, hostId}
DeleteCommand(id string) error
WSLDistros() []WSLDistro                         // {id:"wsl:<tên>", name, os}; mở bằng OpenSession như host thường, không lưu vào vault
CommandHistory() []HistoryEntry                  // {cmd, host}, cũ nhất trước; mã hóa, chỉ trên máy này
AddCommand(hostID, cmd string)
ClearHistory() error
GetSettings() Settings
SaveSettings(s Settings) error
OpenDataFolder() error
ExportBackup() error
```

Kiểu trả về (JSON camelCase):

```ts
type HostView = { id; name; addr; port; user; groupIds: string[]; auth; keyId; os; osManual; note; legacyAlgos; expiresAt; lastUsed; hasPassword; readOnly; sharedBy }
type HostInput = { id; name; addr; port; user; groupIds: string[]; auth; keyId; password: string|null; os; osManual; note; legacyAlgos; expiresAt }
type GroupView = { id; name; count; shared: boolean; recipients: string[]; readOnly; sharedBy }
type MachineKey = { exists; path; type; comment; public; sha256; md5; encrypted; createdAt }
type KeyView = { id; name; type; public; fingerprint; usedBy: number }
type KnownHostView = { id; addr; hostName; type; fingerprint; addedAt }
type LogView = { id; kind; title; target; start; end; ok; result; hasOutput }
type Settings = { fontFamily; fontSize; termTheme; noSuggest; noHighlight; noStats; copyOnSelect; logOutput; logKeepDays; remember; dataPath }
type UploadPlan = { dir; guessed; writable; files; bytes; existing: string[] }   // guessed: không chắc là thư mục của shell
type VpsStats = { ok; cpu; cores; load1; memUsed; memTotal; swapUsed; swapTotal; disks: {mount; used; total}[] } // byte; cpu là %, -1 khi chưa biết
type TunnelInput = { id; localPort; host; port }                                 // host: địa chỉ nhìn từ VPS, rỗng = 127.0.0.1
type TunnelView = { id; localPort; host; port; running: boolean; message }       // running: trong tab này; message: vì sao không nối tới được dịch vụ
type SyncState = { state: "off"|"idle"|"syncing"|"offline"|"error"; email; lastSync; message }
```

Sự kiện Go gửi sang giao diện:

| Tên | Dữ liệu |
|---|---|
| `session:data` | `{sid, b64}` |
| `session:state` | `{sid, state, message, hostKey?, startedAt?, canSave?, retry?}`; `state`: `connecting`, `hostkey`, `hostkey-changed`, `password`, `open`, `closed`, `lost` |
| `upload:state` | `{id, sid, name, done, total, files, filesDone, state, message}`; `state`: `running`, `done`, `error`, `cancelled`; tối đa 10 lần mỗi giây |
| `download:state` | như `upload:state`, cho `Download` |
| `tunnel:state` | `{sid}` và các trường của `TunnelView`, khi bật, tắt, sửa, hoặc `message` đổi |
| `session:latency` | `{sid, ms}` mỗi 30 giây |
| `hosts:changed` | không có; giao diện gọi lại `List()` |
| `sync:state` | `SyncState` |

`hostKey` là `{addr, type, fingerprint, oldFingerprint, oldAddedAt}`.

- Sự kiện của một `sid` có thể tới trước khi `OpenSession` trả về, nên giao diện giữ tạm rồi phát lại.
- `lost` không có `startedAt` nghĩa là chưa từng vào được: tiêu đề là "Không kết nối được", không phải "Mất kết nối".
- `password` cũng dùng để hỏi mật khẩu của key máy này; `message` nói rõ đang hỏi gì, và khi đó `canSave` là false.
- `expiresAt` là ngày hết hạn thuê VPS, dạng lịch `YYYY-MM-DD` không có giờ hay múi giờ, rỗng = không biết. Gửi lại nguyên host (`toInput`) thì giữ ngày; rỗng là xóa ngày. Không đi vào file chia sẻ, như ghi chú. Giao diện đếm ngày theo ngày của máy (`frontend/src/lib/expiry.ts`): còn ≤ 30 ngày thì thẻ host ghi "còn N ngày", ≤ 7 ngày hoặc quá hạn thì đổi màu cảnh báo và có dòng nhắc trên danh sách.
- Host nhận từ người khác có id dạng `inbox:<inboxId>:<hostId>`, nhóm có id `inbox:<inboxId>`.
- `Lock()` cũng quên máy này: lần sau phải nhập mật khẩu chính.

### CPU, RAM, ổ đĩa ở chân terminal

- `app_stats.go`: mỗi lần gọi chạy một lệnh `sh -c '...'` một dòng, chỉ đọc, qua `Session.Exec`, chờ tối đa 5 giây: dòng đầu `/proc/stat` và số dòng `cpuN`, `/proc/meminfo`, `/proc/loadavg`, `df -P -k -l` (busybox không biết `-l` thì chỉ `/`). `LC_ALL=C`. Không có `!` hay xuống dòng trong dấu nháy, để shell đăng nhập là csh hay fish vẫn chạy. `-l` bỏ qua ổ mạng nên NFS chết không làm `df` treo.
- CPU là chênh lệch với lần gọi trước của cùng kết nối (idle + iowait là rảnh). Số đo trước giữ theo `attempt` (map trong `app_stats.go`, xóa khi `attempt` kết thúc), nên kết nối lại thì bắt đầu từ đầu; số đo cũ hơn 30 giây thì bỏ, `cpu` là -1.
- RAM đã dùng = `MemTotal - MemAvailable`; kernel cũ không có `MemAvailable` (CentOS 6) thì trừ `MemFree + Buffers + Cached + SReclaimable`. Ổ đĩa: bỏ tmpfs, devtmpfs, overlay, squashfs, efivarfs và các mount dưới `/snap`, `/var/lib/docker`, `/run`, `/dev`, `/sys`, `/proc`; mỗi thiết bị một lần; `total = used + available` để phần trăm khớp với `df`; `/` trước, rồi theo phần trăm giảm dần, tối đa 16.
- Số từ VPS không được tin: có giới hạn (byte ≤ 2^53, load ≤ 10^6, phần trăm 0–100), không chia cho 0, bỏ NaN và số âm.
- `ok = false`, không lỗi: không có `/proc` (FreeBSD), không cho chạy lệnh, shell bị khóa hoặc menu thay cho shell, phiên không phải SSH (WSL). Lỗi lẻ (chậm, rớt, trả lời lạ) trả lỗi; ba lần liền thì `ok = false` cho kết nối đó. Gọi lần hai khi lần trước chưa xong thì trả ngay số gần nhất.
- `frontend/src/components/VpsStats.svelte`: chỉ hỏi cho tab đang xem, ở trạng thái `open`, khi `document.hidden` là false; lần đầu, thêm một lần sau 1 giây để có CPU, rồi 5 giây một lần; mỗi lúc một lượt. Chưa có số thì không hiện gì. Từ 80% màu `--accent`, từ 90% màu `--danger` đậm; CPU phải cao ba lần liền. Ổ hiện `/`, trừ khi ổ khác từ 90%. Chân trang hẹp thì ẩn bớt theo thứ hạng (bình thường trước cao, rồi ổ, RAM, CPU) bằng container query trên phần trái của chân trang (`foot`), nên thêm nút bên phải không phải đo lại. Tắt bằng `noStats` trong Cài đặt > Terminal.

### Kéo thả file vào terminal

- Trên Windows, Wails lấy đường dẫn từ sự kiện `drop` của trang (`postMessageWithAdditionalObjects`), nên chỉ bật `EnableFileDrop`. `DisableWebViewDrop` tắt luôn sự kiện đó, không có đường dẫn nào. Việc không để webview mở file vừa thả do `frontend/src/lib/drop.svelte.ts` lo, từ trước khi app vẽ. Chỉ phần tử có `data-drop` nhận file.
- `app_upload.go` gửi script cho `sh` qua stdin (dòng lệnh chỉ có số byte), nên tên file không bao giờ đi qua shell đăng nhập.
- Thư mục đích: trong `/proc`, tìm tiến trình con có terminal của tiến trình sshd chung, lấy cwd của nhóm đang ở foreground. Gặp tmux, sudo, docker, ssh, tiến trình của user khác hoặc không có `/proc` thì `guessed = true`.
- File đi thành một luồng tar vào `.termipug-<id>` ngay trong thư mục đích, đủ hết mới đổi tên vào chỗ. Hủy hoặc mất kết nối thì VPS tự xóa thư mục tạm đó. Ghi đè giữ quyền và chủ của file cũ; thư mục trùng tên được gộp.

### Bảng file

- `app_files.go` mở kênh `sftp` trên kết nối của terminal (`Session.Subsystem`) khi cần lần đầu và giữ theo `attempt`; kết nối lại thì mở kênh mới. Mỗi lời gọi có hạn chờ, hết hạn thì trả lỗi dù VPS chưa trả lời.
- Sửa file (`remote.WriteText`): đọc lại và so `stamp` (SHA-256 của nội dung), ghi đủ vào `.termipug-*` quyền 0600 cạnh nó, rồi mới ghi vào chính file đó để giữ chủ, quyền, liên kết, cuối cùng xóa file tạm. Đứt ở bước cuối thì file tạm được giữ lại và báo tên. Thư mục không ghi được thì bỏ qua file tạm.
- Xóa không đi theo liên kết, và từ chối mọi thứ ngay dưới `/` trừ file thường.
- Tải về (`remote.Scan`, `remote.Fetch`): tên từ VPS qua `LocalName` thành tên Windows chấp nhận, nên không file nào ra ngoài nơi đã chọn. Mỗi file ghi vào tên tạm, đủ mới đổi tên. Liên kết tới file thì tải, tới thư mục thì bỏ qua.
- Tải về dạng .zip: VPS chạy `tar -czf -` (`Session.Stream`), app đọc luồng đó và đóng thành zip trên máy này (`remote.Zip`), nên VPS không cần `zip` hay chỗ trống. Liên kết tới file và hard link được lấy thêm qua SFTP. Chỉ khi `tar` kết thúc đúng và đủ dữ liệu thì file mới có tên thật; file không đọc được thì báo tên sau khi xong.
- Tải lên từ bảng đi cùng đường tar với kéo thả vào terminal.
- `FileEditor.svelte` đặt `tab.unsaved` khi có thay đổi chưa lưu: phiên kết thúc thì tab ở lại với trạng thái `lost`, nối lại rồi lưu được.

- Giải nén (`Extract`): mọi thứ ra `.termipug-*` trước rồi mới xếp vào chỗ, nên file nén hỏng hay hết đĩa không đổi gì. `placeFunctions` dùng chung với tải lên và không đi theo liên kết trong file nén: đi theo thì sẽ chuyển mất file ở nơi nó trỏ tới. `.zip` cần `unzip`, `python3` hoặc busybox trên VPS.

### Xuất và nhập VPS bằng file

- `ExportHosts({ids, password, logins, notes}) (string, error)` hỏi nơi lưu, trả tên file. `PickImport() (string, error)` chọn và kiểm tra file, `ImportHosts(password) ({added, known, skipped}, error)` thêm vào danh sách.
- File `.tpvps` (`internal/vault/bundle.go`): JSON `format:"termipug-hosts"`, `version:1`, tham số Argon2id, payload XChaCha20-Poly1305 với khóa từ mật khẩu riêng của file. Không liên quan tới khóa của vault.
- Chỉ xuất host của chính người dùng. Key cá nhân của máy không đi theo; không chọn `logins` thì không có mật khẩu và key nào.
- Nội dung nhập vào không được tin: kiểm tra từng host, cấp id mới, tự tính lại fingerprint của key. Trùng địa chỉ, cổng và user thì giữ host đang có. Máy chủ đã tin ở đây không bị file thay.

### Chia màn hình và gõ chung

- Mỗi ô là một `Tab` bình thường với phiên riêng; `lib/split.svelte.ts` chỉ ghi những tab nào đứng chung và vị trí đường chia. `app.active` là ô đang có focus, `app.shown(key)` là đang thấy trên màn hình, `app.bar` là các tab trên thanh. Terminal không bao giờ bị chuyển chỗ trong trang, chỉ đổi `left/top/width/height`.
- Gõ chung nằm hết ở giao diện: `TerminalTab` gọi `typeIn` của các ô khác. Chỉ chép thứ người dùng gõ hoặc dán: `TermView` dùng sự kiện nội bộ `onUserInput` của xterm để bỏ câu trả lời của terminal (vị trí con trỏ, loại thiết bị, focus), và bỏ chuột. Nâng cấp xterm thì phải thử lại chỗ này.
- Phím mũi tên đổi theo chế độ của từng terminal, đoạn dán do từng terminal tự đánh dấu. Lệnh lưu sẵn chạy ở từng ô, ô đang mở chương trình toàn màn hình thì bỏ qua và báo tên.
- Ô mất kết nối thì tự bỏ tích, vì shell mới đứng ở thư mục khác. Ô thêm vào khi đang gõ chung cũng chưa được tích.

### SSH tunnel

- `app_tunnel.go`: cổng trên máy này dẫn tới một dịch vụ bên trong VPS, qua kết nối đang mở của tab (`direct-tcpip`, như `ssh -L`). Chỉ nghe ở `127.0.0.1`.
- Cổng thuộc về `liveSession` nên còn nguyên khi rớt mạng; lúc đó kết nối nào tới cũng bị đóng ngay, tab nối lại thì dùng tiếp. `liveSession.close` và `attempt.Closed` với `closed` gọi `endTunnels` để đóng hết.
- Mỗi chiều dữ liệu kết thúc riêng: một bên gửi xong vẫn nhận tiếp được. Dữ liệu gửi lên đi qua `Conn.Send` để phím gõ không phải chờ; mọi kết nối dùng chung một lượt ping (`pings`).
- Vừa bật là nối thử một lần để báo ngay VPS cấm chuyển tiếp hay dịch vụ không chạy. Sau đó `message` theo kết quả của kết nối gần nhất.
- Windows cho nghe ở `127.0.0.1` cả khi chương trình khác đang nghe cùng cổng ở mọi địa chỉ, như MySQL cài trên máy; phần mềm sẽ vào nhầm VPS. `listenLocal` coi cổng đó là bận.
- Một tunnel chỉ chạy ở một tab. Hai tab của cùng host thấy chung danh sách; sửa hoặc xóa ở tab nào cũng có tác dụng với tab đang chạy nó.
- Danh sách lưu theo host trong `%LOCALAPPDATA%\Termipug\tunnels.dat`, mã hóa bằng khóa suy ra từ khóa log như lịch sử lệnh, không đồng bộ. Host đã xóa được bỏ khỏi danh sách ở lần mở khóa sau. Kết nối nhanh chỉ giữ trong bộ nhớ, lưu host thì chuyển sang host đó.
- Không ghi log gì về dữ liệu đi qua.

### Google

```go
GoogleLogin() error                   // mở trình duyệt, chờ xong; sau đó đồng bộ
GoogleLogout() error
GoogleRestore() (Restore, error)      // máy mới: {found, email}; found thì Status().state chuyển sang "locked"
CancelGoogle()                        // hủy lượt đang chờ trình duyệt
SyncNow() error
LinkForeign(password string) error    // Drive đang có vault khác: chuyển sang dùng vault đó, gộp dữ liệu của máy này vào. password là mật khẩu chính của vault trên Drive
ShareInfo(groupID string) (ShareInfo, error)
ShareGroup(groupID, email string, hostIDs []string, canEdit bool) (ShareInfo, error) // hostIDs: các host được chia sẻ; nhóm đã chia sẻ rồi thì dùng danh sách đang có
SetRecipientRole(groupID, email string, canEdit bool) (ShareInfo, error) // đổi quyền Xem / Sửa
SetSharedHosts(groupID string, hostIDs []string) (ShareInfo, error)   // tích thêm hoặc bỏ bớt host
RestorePassword(hostID string) error                                  // dùng lại mật khẩu trước khi người khác đổi
Unshare(groupID, email string) (ShareInfo, error)   // email rỗng = ngừng với mọi người; đổi khóa, có mã mới
JoinShare(code string) error          // mở Google Picker, chờ xong
ImportShareFile(code string) error    // dự phòng: chọn file đã tải từ Drive; bấm hủy hộp thoại cũng trả lỗi
LeaveShare(groupID string) error
```

```ts
type Restore = { found: boolean; email: string }
type ShareHost = { id; name; addr; shared: boolean; blocked: boolean; addedBy: string }
type ShareInfo = { groupId; name; code: string; hosts: ShareHost[]; recipients: {email; addedAt; canEdit}[]; blockedHosts: {id; name}[] }
```

`SyncState.state` có thêm `"foreign"` khi Drive đang giữ một vault khác. `blockedHosts` là các host dùng key cá nhân của máy nên không được chia sẻ. Google không cho biết người nhận đã mở hay chưa, nên giao diện chỉ hiện ngày chia sẻ.

## internal/gdrive

```go
type Client struct{}
func New(dir string, protect, unprotect func([]byte) ([]byte, error)) (*Client, error) // token mã hóa trong dir
func NewFake(dir string, protect, unprotect func([]byte) ([]byte, error), rt http.RoundTripper) (*Client, error) // chỉ cho test của package main
func (c *Client) Configured() bool           // có OAuth client được nhúng không
func (c *Client) LoggedIn() bool
func (c *Client) Email() string
func (c *Client) Login(ctx context.Context, openURL func(string)) error
func (c *Client) Logout(ctx context.Context) error
func (c *Client) PickFile(ctx context.Context, openURL func(string), fileID string) (pickedID string, err error)

type File struct { ID, Name, Revision string; Modified time.Time }
func (c *Client) FindVault(ctx context.Context) (*File, error)      // nil nếu chưa có
func (c *Client) Create(ctx context.Context, name string, kind string, data []byte) (*File, error)
func (c *Client) Download(ctx context.Context, id string) (data []byte, f *File, err error)
func (c *Client) Update(ctx context.Context, id string, data []byte) (*File, error)
func (c *Client) Stat(ctx context.Context, id string) (*File, error)
func (c *Client) Delete(ctx context.Context, id string) error
func (c *Client) ShareWith(ctx context.Context, id, email string) (permissionID string, err error)
func (c *Client) Revoke(ctx context.Context, id, permissionID string) error
var ErrNotConfigured, ErrNotLoggedIn, ErrOffline, ErrNotFound, ErrRevoked error

// Syncer giữ vault trên máy và trên Drive khớp nhau, chạy nền.
type VaultStore interface { /* phần của vault.Store mà Syncer cần */ }
type Syncer struct{}
func NewSyncer(c *Client, v VaultStore, onState func(State)) *Syncer
func (s *Syncer) Start()                     // đồng bộ ngay rồi mỗi 5 phút
func (s *Syncer) Kick()                      // sau khi vault đổi; gom 3 giây
func (s *Syncer) SyncNow(ctx context.Context) error
func (s *Syncer) Stop()
```

OAuth client đặt ở `internal/gdrive/client/oauth_client.json` (không commit), nhúng vào exe khi build; thiếu file thì app vẫn build được và báo chưa cấu hình.

## Nhóm chia sẻ: cùng sửa

Mỗi người nhận có quyền Xem hoặc Sửa, là quyền `reader` hoặc `writer` của file trên Google Drive, nên Google cũng chặn chứ không chỉ app. Người có quyền Sửa thêm host vào nhóm và sửa host trong nhóm được; ai trong nhóm cũng thấy. Với người chỉ Xem thì `canEdit`, `canDelete`, `canAdd` là false. Chỉ chủ nhóm đổi tên, xóa nhóm, mời, ngừng chia sẻ và chọn host nào được chia sẻ. Người nhận chỉ xóa được host do chính họ thêm.

- `HostView` có thêm `canEdit`, `canDelete`, `editedBy` (email người khác sửa lần cuối, rỗng nếu là mình), `editedAt` (ms), `hasPrevPassword`. `readOnly` nghĩa là host nhận từ người khác (không có nhóm riêng, ghi chú, ngày hết hạn).
- `GroupView` có thêm `canAdd` (thêm host vào được: nhóm của mình, hoặc nhóm nhận được) và `unshared` (số host trong nhóm đang chia sẻ mà người nhận chưa thấy). `readOnly` giữ nghĩa cũ: không đổi tên, xóa, chia sẻ được.
- `SaveHost` với `id` dạng `inbox:...` là sửa host của nhóm nhận được; `id` rỗng và `groupIds: ["inbox:<id>"]` là thêm host vào nhóm đó. Một host mới không thể vừa vào nhóm của mình vừa vào nhóm nhận được. Host thêm vào nhóm nhận được không dùng được "key máy này" hay key cá nhân.
- Host mà chủ nhóm mới đưa vào nhóm đang chia sẻ thì **chưa** được chia sẻ cho tới khi được tích trong bảng Chia sẻ. Host do người nhận thêm thì được chia sẻ ngay.

Nội dung file chia sẻ (`model.SharePayload`): mỗi host là một bản ghi có `updatedAt`, gộp theo lần sửa mới nhất, host bị gỡ để lại dấu xóa. Tên nhóm, chủ nhóm, known hosts và lệnh lưu sẵn chỉ chủ nhóm ghi (`ownerAt`). Mỗi máy giữ một bản sao và gộp lại trước khi ghi, nên hai người ghi cùng lúc không làm mất thay đổi của nhau.
