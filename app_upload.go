package main

import (
	"archive/tar"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/sshx"
)

// Files dropped on a terminal go to the directory its shell is in, over the
// connection that is already open. They are packed as one tar stream into a
// hidden directory next to their destination and renamed into place once all of
// them have arrived, so nothing half-written ever gets a final name.

var errNotConnected = i18n.Error("VPS chưa kết nối nên chưa tải lên được.")

var errLost = i18n.Error("Mất kết nối với VPS nên chưa tải lên xong. Chưa có file nào bị thay đổi.")

// UploadPlan is what the user may have to confirm before an upload.
type UploadPlan struct {
	Dir      string   `json:"dir"`
	Guessed  bool     `json:"guessed"` // the shell may be somewhere else
	Writable bool     `json:"writable"`
	Files    int      `json:"files"`
	Bytes    int64    `json:"bytes"`
	Existing []string `json:"existing"` // dropped names that Dir already has
}

type uploadState struct {
	ID        string `json:"id"`
	SID       string `json:"sid"`
	Name      string `json:"name"` // the file being sent
	Done      int64  `json:"done"` // bytes
	Total     int64  `json:"total"`
	Files     int    `json:"files"`
	FilesDone int    `json:"filesDone"`
	State     string `json:"state"` // running, done, error, cancelled
	Message   string `json:"message"`
}

// upload is the running upload of a session.
type upload struct {
	id     string
	cancel context.CancelFunc

	mu sync.Mutex
	st uploadState
}

// execer is the part of sshx.Session used here.
type execer interface {
	Exec(ctx context.Context, cmd string, stdin io.Reader) ([]byte, error)
}

// ---- called by the frontend ----

// PrepareUpload finds out where paths would go. It writes nothing.
func (a *App) PrepareUpload(sid string, paths []string) (UploadPlan, error) {
	_, at, sess, err := a.connectedSession(sid)
	if err != nil {
		return UploadPlan{}, err
	}
	names, err := dropNames(paths)
	if err != nil {
		return UploadPlan{}, err
	}
	ctx, cancel := context.WithTimeout(at.ctx, 20*time.Second)
	defer cancel()
	p, err := findTarget(ctx, sess, names, "/proc", "$PPID")
	if err != nil {
		return UploadPlan{}, err
	}
	t, err := scanTree(at.ctx, paths)
	if err != nil {
		return UploadPlan{}, err
	}
	p.Files, p.Bytes = t.files, t.bytes
	return p, nil
}

// StartUpload sends paths into dir and returns at once; upload:state events
// tell how it goes. Without overwrite it fails when dir has one of the names.
func (a *App) StartUpload(sid string, paths []string, dir string, overwrite bool) (string, error) {
	ls, at, sess, err := a.connectedSession(sid)
	if err != nil {
		return "", err
	}
	names, err := dropNames(paths)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(dir, "/") || strings.ContainsRune(dir, 0) {
		return "", errors.New(i18n.T("Thư mục trên VPS không hợp lệ."))
	}
	ctx, cancel := context.WithCancel(a.ctx)
	u := &upload{id: model.NewID(), cancel: cancel}
	u.st = uploadState{ID: u.id, SID: sid, Name: names[0], State: "running", Message: i18n.T("Đang đọc file")}
	ls.mu.Lock()
	busy := ls.upload != nil
	live := ls.live(at)
	if !busy && live {
		ls.upload = u
	}
	host := ls.res.host.Name
	ls.mu.Unlock()
	if busy || !live {
		cancel()
		if busy {
			return "", errors.New(i18n.T("Tab này đang tải lên. Đợi xong rồi thả tiếp."))
		}
		return "", errNotConnected
	}
	go func() {
		defer cancel()
		t := transfer{u: u, sess: sess, dir: dir, names: names, overwrite: overwrite}
		stop := a.reportTransfer("upload:state", u)
		err := t.run(ctx, paths)
		stop()

		ls.mu.Lock()
		ls.upload = nil
		closed := ls.closed
		ls.mu.Unlock()
		u.mu.Lock()
		st := u.st
		u.mu.Unlock()
		st.Name, st.Message = "", ""
		what := i18n.T("%d file (%s) vào %s", st.Files, fmtBytes(st.Total), oneLine(dir, 300))
		switch {
		case err == nil:
			st.State, st.Done = "done", st.Total
			if t.skipped > 0 {
				st.Message = i18n.T("Đã bỏ qua %d liên kết (symlink, junction).", t.skipped)
			}
			a.event(logs.Kind("session"), i18n.T("Tải lên %s", host), what, true)
		case ctx.Err() != nil || closed:
			st.State = "cancelled"
			a.event(logs.Kind("session"), i18n.T("Tải lên %s", host), i18n.T("Đã hủy: %s", what), false)
		default:
			st.State, st.Message = "error", err.Error()
			a.event(logs.Kind("session"), i18n.T("Tải lên %s", host), what+": "+err.Error(), false)
		}
		a.emit("upload:state", st)
		if err != nil {
			t.clean(a.ctx)
		}
	}()
	return u.id, nil
}

func (a *App) CancelUpload(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, ls := range a.sessions {
		ls.mu.Lock()
		if ls.upload != nil && ls.upload.id == id {
			ls.upload.cancel()
		}
		ls.mu.Unlock()
	}
}

func (a *App) connectedSession(sid string) (*liveSession, *attempt, *sshx.Session, error) {
	ls, at, err := a.session(sid)
	if err != nil {
		return nil, nil, nil, err
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if at == nil || at.sess == nil || at.started == 0 || at.ctx.Err() != nil {
		return nil, nil, nil, errNotConnected
	}
	s, ok := at.sess.(*sshx.Session)
	if !ok { // a local Linux, which sees the files of Windows anyway
		return nil, nil, nil, errNotConnected
	}
	return ls, at, s, nil
}

// reportTransfer sends the progress ten times a second until the returned
// function is called; nothing is sent after that returns.
func (a *App) reportTransfer(event string, u *upload) (stop func()) {
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		var last uploadState
		for {
			u.mu.Lock()
			st := u.st
			u.mu.Unlock()
			if st != last {
				a.emit(event, st)
				last = st
			}
			select {
			case <-quit:
				return
			case <-tick.C:
			}
		}
	})
	return func() { close(quit); wg.Wait() }
}

func (u *upload) update(fn func(st *uploadState)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fn(&u.st)
}

// ---- files on this computer ----

type treeItem struct {
	path string // here
	name string // below the target directory, with slashes
	dir  bool
	mod  time.Time
}

type tree struct {
	items   []treeItem
	files   int
	bytes   int64
	skipped int // links
}

// dropNames returns the last part of every path.
func dropNames(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.New(i18n.T("Không có file nào để tải lên."))
	}
	var names []string
	seen := map[string]bool{}
	for _, p := range paths {
		n := filepath.Base(p)
		switch {
		case !filepath.IsAbs(p), n == ".", n == "..", strings.ContainsRune(p, 0):
			return nil, errors.New(i18n.T("Không lấy được đường dẫn của file vừa thả. Hãy thả file từ File Explorer."))
		case strings.ContainsAny(n, `/\`):
			return nil, errors.New(i18n.T("Không tải lên cả ổ đĩa. Hãy chọn file hoặc thư mục bên trong."))
		case seen[n]:
			return nil, errors.New(i18n.T("Có hai mục cùng tên %s. Hãy tải lên từng mục.", n))
		}
		seen[n] = true
		names = append(names, n)
	}
	return names, nil
}

// scanTree lists everything below paths. Links inside are left out, so it never
// leaves the dropped folders; a dropped link itself is followed.
func scanTree(ctx context.Context, paths []string) (tree, error) {
	var t tree
	var walk func(path, name string, fi fs.FileInfo) error
	walk = func(path, name string, fi fs.FileInfo) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dir, ok := sendable(fi)
		if !ok {
			t.skipped++
			return nil
		}
		t.items = append(t.items, treeItem{path, name, dir, fi.ModTime()})
		if !dir {
			t.files++
			t.bytes += fi.Size()
			return nil
		}
		list, err := os.ReadDir(path)
		if err != nil {
			return localError(name, err)
		}
		for _, e := range list {
			sub := name + "/" + e.Name()
			fi, err := e.Info()
			if err != nil {
				return localError(sub, err)
			}
			if err := walk(filepath.Join(path, e.Name()), sub, fi); err != nil {
				return err
			}
		}
		return nil
	}
	for _, p := range paths {
		name := filepath.Base(p)
		fi, err := os.Stat(p)
		if err != nil {
			return t, localError(name, err)
		}
		if err := walk(p, name, fi); err != nil {
			return t, err
		}
	}
	if len(t.items) == 0 {
		return t, errors.New(i18n.T("Không có file nào tải lên được."))
	}
	return t, nil
}

// sendable is false for links, junctions and devices. Files kept by OneDrive
// look irregular too, but are ordinary files.
func sendable(fi fs.FileInfo) (dir, ok bool) {
	if fi.IsDir() {
		return true, true
	}
	if fi.Mode()&(fs.ModeType&^fs.ModeIrregular) != 0 {
		return false, false
	}
	w, isWin := fi.Sys().(*syscall.Win32FileAttributeData)
	junction := isWin && w.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0
	return false, !junction
}

func localError(name string, err error) error {
	const sharingViolation, lockViolation = syscall.Errno(32), syscall.Errno(33)
	name = oneLine(name, 200)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New(i18n.T("Không còn thấy %s trên máy này.", name))
	case errors.Is(err, fs.ErrPermission):
		return errors.New(i18n.T("Không có quyền đọc %s trên máy này.", name))
	case errors.Is(err, sharingViolation), errors.Is(err, lockViolation):
		return errors.New(i18n.T("%s đang được chương trình khác giữ. Đóng chương trình đó rồi thử lại.", name))
	}
	return errors.New(i18n.T("Không đọc được %s trên máy này: %v", name, err))
}

// ---- scripts for the server ----

// shq quotes s for sh.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func shqAll(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = shq(s)
	}
	return strings.Join(q, " ")
}

// outputMark starts the output of a script: a startup file of the login shell
// may have printed something before it.
const outputMark = "\x00termipug\x00"

// scriptHead has what every script uses. bad ends a script with a problem
// that scriptError knows.
const scriptHead = `exec 2>&1
LC_ALL=C; export LC_ALL
printf '\0termipug\0'
ex() { [ -e "$1" ] || [ -L "$1" ]; }
bad() { printf '\0!%s\0%s\0' "$1" "$2"; exit 1; }
`

// scriptError is a problem reported by one of the scripts through bad.
type scriptError struct{ code, arg string }

func (e *scriptError) Error() string {
	arg := oneLine(e.arg, 200)
	switch e.code {
	case "nodir":
		return i18n.T("Không còn thư mục %s trên VPS.", arg)
	case "denied":
		return i18n.T("User này không có quyền ghi vào %s trên VPS.", arg)
	case "clash":
		return i18n.T("Trên VPS đã có %s nên chưa ghi gì. Hãy thả lại để chọn ghi đè.", arg)
	case "noread":
		return i18n.T("Không đọc được %s trên VPS.", arg)
	case "locked":
		return i18n.T("%s có mật khẩu nên app không giải nén được. Hãy dùng lệnh unzip trong terminal.", arg)
	case "nounzip":
		return i18n.T("VPS chưa có lệnh unzip. Hãy cài gói unzip rồi thử lại, ví dụ: apt install unzip")
	case "kind":
		return i18n.T("Trên VPS đã có %s nhưng bên là file, bên là thư mục nên không ghi đè được.", arg)
	}
	return i18n.T("VPS trả lời không đúng.")
}

// scriptCommand is the command line that runs script from its standard input.
func scriptCommand(script string) string {
	return fmt.Sprintf(`sh -c 'eval "$(dd bs=1 count=%d 2>/dev/null)"'`, len(script))
}

// runScript runs script with sh and gives it data as standard input. The
// command line holds nothing but a byte count, whatever the login shell is: sh
// reads the script itself, with every name in it, from the same input first. dd
// with bs=1 takes exactly that much.
func runScript(ctx context.Context, s execer, script string, data io.Reader) (string, error) {
	script = scriptHead + script
	in := io.Reader(strings.NewReader(script))
	if data != nil {
		in = io.MultiReader(in, data)
	}
	out, err := s.Exec(ctx, scriptCommand(script), in)
	_, text, ran := strings.Cut(string(out), outputMark)
	switch {
	case err == nil && !ran:
		return "", errors.New(i18n.T("VPS này không cho chạy lệnh nên không tải lên được."))
	case err == nil:
		return text, nil
	case errors.Is(err, sshx.ErrUnreachable):
		return "", errLost
	case !ran:
		return "", err
	}
	if _, rest, ok := strings.Cut(text, "\x00!"); ok {
		if f := strings.Split(rest, "\x00"); len(f) == 3 && f[2] == "" {
			return "", &scriptError{f[0], f[1]}
		}
	}
	has := func(s string) bool { return strings.Contains(text, s) }
	switch {
	case has("No space left"):
		return "", errors.New(i18n.T("VPS đã hết dung lượng đĩa."))
	case has("quota exceeded"):
		return "", errors.New(i18n.T("User này đã dùng hết hạn mức đĩa trên VPS."))
	case has("Read-only file system"):
		return "", errors.New(i18n.T("Ổ đĩa trên VPS đang ở chế độ chỉ đọc."))
	case has("Permission denied"), has("Operation not permitted"):
		return "", errors.New(i18n.T("User này không có quyền ghi vào thư mục đó trên VPS."))
	case has("File name too long"):
		return "", errors.New(i18n.T("Có tên file quá dài so với giới hạn của VPS."))
	case has("not found") && has("tar"):
		return "", errors.New(i18n.T("VPS chưa có lệnh tar. Hãy cài gói tar rồi thử lại."))
	case strings.TrimSpace(text) == "":
		return "", err
	}
	return "", errors.New(i18n.T("VPS báo lỗi: %s", oneLine(text, 300)))
}

// findScript prints the directory of the shell of this connection, whether it
// is a guess, whether it is writable, and the numbers of the names it has.
//
// sshd starts this script and the shell as children of the same process, so the
// shell is the child with a terminal. Some login shells stay around between
// sshd and this script, so it looks from there upwards, but never above sshd,
// where the shells of other connections are. What counts is the program in the
// foreground, for "su" and the like. Programs that show another shell inside
// (tmux, ssh, docker...) or belong to another user hide the real directory.
const findScript = `
P=@proc@
st() {
  s=
  { while IFS= read -r l || [ -n "$l" ]; do s="$s $l"; done <"$P/$1/stat"; } 2>/dev/null
  case $s in *'('*')'*) ;; *) return 1;; esac
  c=${s#*\(}; c=${c%\)*}
  set -- ${s##*\)}
  pp=$2 tt=$5 fg=$6
}
cw() {
  d=$(readlink "$P/$1/cwd" 2>/dev/null && echo x) || d=
  d=${d%??}
  case $d in /*) [ -d "$d" ];; *) false;; esac || { d=; return 1; }
}
d= g=1 sh= p=@ppid@ i=0 me=$$
while [ "$i" -lt 5 ] && [ "$p" -gt 1 ]; do
  for q in "$P"/[0-9]*; do
    q=${q##*/}
    if [ "$q" != "$me" ] && st "$q" && [ "$pp" = "$p" ] && [ "$tt" != 0 ]; then sh=$q; f=$fg; break 2; fi
  done
  st "$p" || break
  case $c in sshd*|dropbear*) break;; esac
  me=$p p=$pp i=$((i+1))
done
if [ -n "$sh" ]; then
  g=0
  if [ "$f" -gt 0 ] && [ "$f" != "$sh" ] && st "$f"; then
    case $c in tmux*|screen*|zellij*|ssh|mosh*|docker*|podman*|nerdctl*|kubectl*|lxc*|incus*|machinectl|nsenter|sudo*|su|doas) g=1;; esac
    cw "$f" || g=1
  fi
  [ -n "$d" ] || cw "$sh" || g=1
fi
[ -n "$d" ] || { g=1; d=$HOME; case $d in /*) [ -d "$d" ];; *) false;; esac || d=/; }
w=0; [ -w "$d" ] && [ -x "$d" ] && w=1
printf '%s\0' "$d" "$g" "$w"
i=0
for n in @names@; do
  ex "$d/$n" && printf '%s\0' "$i"
  i=$((i+1))
done
exit 0
`

func findTarget(ctx context.Context, s execer, names []string, proc, ppid string) (UploadPlan, error) {
	script := strings.NewReplacer("@proc@", shq(proc), "@ppid@", ppid, "@names@", shqAll(names)).Replace(findScript)
	out, err := runScript(ctx, s, script, nil)
	if err != nil {
		return UploadPlan{}, err
	}
	f := strings.Split(out, "\x00")
	if len(f) < 4 || !strings.HasPrefix(f[0], "/") {
		return UploadPlan{}, &scriptError{}
	}
	p := UploadPlan{Dir: f[0], Guessed: f[1] != "0", Writable: f[2] == "1", Existing: []string{}}
	for _, s := range f[3 : len(f)-1] {
		if i, err := strconv.Atoi(s); err == nil && i >= 0 && i < len(names) {
			p.Existing = append(p.Existing, names[i])
		}
	}
	return p, nil
}

// beginScript makes the hidden directory $T. It prints the umask, which tar run
// by root would ignore, and the free space.
const beginScript = `
cd "$D" 2>/dev/null || bad nodir "$D"
[ -w "$D" ] || bad denied "$D"
if [ "$O" = 0 ]; then
  for n in @names@; do ex "$D/$n" && bad clash "$n"; done
fi
mkdir "$T" && chmod 700 "$T" && mkdir "$T/f" || exit 1
umask; printf '\0'
df -Pk "$D" 2>/dev/null
exit 0
`

// receiveScript unpacks. Being cut off looks like the end of the input to it,
// so the last thing in the stream is the file "ok"; without it all is removed.
// It must not print before that: with the connection gone, printing kills it.
const receiveScript = `
cd "$T" && tar -xof - && [ -e ok ] && exit 0
cd /
rm -rf "$T"
exit 1
`

// placeFunctions move things from $T/f to $D: ck looks for what could stop it
// halfway, pl does it. A link in $T/f is moved as it is: following it would move
// things that are not from here. Folders that exist are merged. The rename into place happens
// inside one directory, because a folder in $D can be on another disk, where mv
// copies. A replaced file gives its mode and owner to the new one.
const placeFunctions = `
S=$T/f
own() { [ -d "$1" ] && [ ! -L "$1" ]; }
ck() {
  if own "$S/$1"; then
    if [ -d "$D/$1" ]; then
      [ -w "$D/$1" ] || bad denied "$D/$1"
      for k in "$S/$1"/* "$S/$1"/.[!.]* "$S/$1"/..?*; do
        if ex "$k"; then ck "${k#"$S/"}"; fi
      done
    elif ex "$D/$1"; then bad kind "$1"
    fi
  elif [ -d "$D/$1" ]; then bad kind "$1"
  fi
}
pl() {
  if own "$S/$1" && [ -d "$D/$1" ]; then
    for k in "$S/$1"/* "$S/$1"/.[!.]* "$S/$1"/..?*; do
      if ex "$k"; then pl "${k#"$S/"}"; fi
    done
    return 0
  fi
  if [ ! -L "$S/$1" ] && ex "$D/$1" && m=$(stat -L -c '%a %u:%g' "$D/$1" 2>/dev/null); then
    chmod "${m% *}" "$S/$1" 2>/dev/null
    chown "${m#* }" "$S/$1" 2>/dev/null
  fi
  t=$D/$1; t=${t%/*}/$B.part
  mv -f "$S/$1" "$t" && mv -f "$t" "$D/$1" && return 0
  rm -rf "$t"
  exit 1
}
`

const finishScript = placeFunctions + `
for n in @names@; do
  if [ "$O" = 0 ] && ex "$D/$n"; then bad clash "$n"; fi
  ck "$n"
done
for n in @names@; do pl "$n"; done
rm -rf "$T"
exit 0
`

// ---- transfer ----

type transfer struct {
	u         *upload
	sess      execer
	dir       string
	names     []string
	overwrite bool

	skipped int
	staged  bool // the hidden directory may exist
}

// script fills in where this upload works: $D the target, $T the hidden
// directory in it, $B its name, $O whether to overwrite.
func (t *transfer) script(body string) string {
	dir := strings.TrimRight(t.dir, "/")
	if dir == "" {
		dir = "/."
	}
	base := ".termipug-" + t.u.id[:12]
	over := "0"
	if t.overwrite {
		over = "1"
	}
	return "D=" + shq(dir) + " B=" + base + " T=" + shq(dir+"/"+base) + " O=" + over + "\n" +
		strings.ReplaceAll(body, "@names@", shqAll(t.names))
}

func (t *transfer) run(ctx context.Context, paths []string) error {
	tr, err := scanTree(ctx, paths)
	if err != nil {
		return err
	}
	t.skipped = tr.skipped
	t.u.update(func(st *uploadState) { st.Files, st.Total, st.Message = tr.files, tr.bytes, "" })

	t.staged = true
	out, err := runScript(ctx, t.sess, t.script(beginScript), nil)
	if err != nil {
		return err
	}
	mask, disk, _ := strings.Cut(out, "\x00")
	umask, err := strconv.ParseUint(strings.TrimSpace(mask), 8, 32)
	if err != nil {
		umask = 0o022
	}
	if free, ok := freeSpace(disk); ok && tr.bytes > free {
		return errors.New(i18n.T("VPS không đủ chỗ: cần %s nhưng %s chỉ còn %s.", fmtBytes(tr.bytes), oneLine(t.dir, 200), fmtBytes(free)))
	}

	pr, pw := io.Pipe()
	packed := make(chan struct{})
	go func() {
		defer close(packed)
		pw.CloseWithError(t.pack(pw, tr, int64(0o777&^umask)))
	}()
	_, err = runScript(ctx, t.sess, t.script(receiveScript), pr)
	pr.Close()
	<-packed // no file stays open
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// From here on it takes a moment only, and stopping halfway would leave a mix.
	t.u.update(func(st *uploadState) { st.Name, st.Message = "", i18n.T("Đang hoàn tất") })
	_, err = runScript(context.WithoutCancel(ctx), t.sess, t.script(finishScript), nil)
	if err == errLost {
		return errors.New(i18n.T("Mất kết nối đúng lúc đang hoàn tất. Hãy xem lại thư mục trên VPS."))
	}
	if err != nil {
		return err
	}
	t.staged = false
	return nil
}

// clean removes the hidden directory if the connection still works.
func (t *transfer) clean(ctx context.Context) {
	if t.staged {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		_, _ = runScript(ctx, t.sess, t.script(`rm -rf "$T"`), nil)
	}
}

// pack writes the tar stream read by receiveScript. GNU format, because busybox
// does not know the PAX records that other names than ASCII would need.
func (t *transfer) pack(w io.Writer, tr tree, perm int64) error {
	bw := bufio.NewWriterSize(w, 64<<10)
	tw := tar.NewWriter(bw)
	for _, it := range tr.items {
		h := &tar.Header{Format: tar.FormatGNU, Typeflag: tar.TypeDir, Name: "f/" + it.name + "/", Mode: 0o755 & perm, ModTime: it.mod}
		var f *os.File
		if !it.dir {
			var size int64
			var err error
			if f, size, err = openRegular(it.path); err != nil {
				return localError(it.name, err)
			}
			h.Typeflag, h.Name, h.Mode, h.Size = tar.TypeReg, "f/"+it.name, 0o644&perm, size
			t.u.update(func(st *uploadState) { st.Name = it.name })
		}
		if h.ModTime.Unix() < 0 {
			h.ModTime = time.Now()
		}
		h.ModTime = h.ModTime.Truncate(time.Second)
		err := tw.WriteHeader(h)
		if err == nil && f != nil {
			// What is added to a growing file from now on is not sent.
			var n int64
			n, err = io.Copy(tw, &counted{io.LimitReader(f, h.Size), t.u})
			if err == nil && n < h.Size {
				err = errors.New(i18n.T("%s bị thay đổi trong lúc tải lên. Hãy thử lại.", oneLine(it.name, 200)))
			} else if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
				err = localError(it.name, err)
			}
		}
		if f != nil {
			f.Close()
		}
		if err != nil {
			return err
		}
		if !it.dir {
			t.u.update(func(st *uploadState) { st.FilesDone++ })
		}
	}
	if err := tw.WriteHeader(&tar.Header{Format: tar.FormatGNU, Typeflag: tar.TypeReg, Name: "ok", Mode: 0o600, ModTime: time.Now().Truncate(time.Second)}); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return bw.Flush()
}

func openRegular(path string) (*os.File, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

// counted adds what is read to the progress.
type counted struct {
	r io.Reader
	u *upload
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.u.update(func(st *uploadState) {
		st.Done += int64(n)
		st.Total = max(st.Total, st.Done) // files may have grown since they were listed
	})
	return n, err
}

var dfLine = regexp.MustCompile(`\s(\d+)\s+\d+%\s`)

// freeSpace reads the output of df -Pk.
func freeSpace(s string) (int64, bool) {
	m := dfLine.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	kb, err := strconv.ParseInt(m[1], 10, 64)
	return kb << 10, err == nil && kb < 1<<50
}

// fmtBytes writes a size: "1,5 MB", in English "1.5 MB".
func fmtBytes(n int64) string {
	if n < 1024 {
		return i18n.T("%d byte", n)
	}
	v, unit := float64(n)/1024, "KB"
	for _, next := range []string{"MB", "GB", "TB"} {
		if v < 1000 {
			break
		}
		v, unit = v/1024, next
	}
	s := strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
	if i18n.Lang() == i18n.Vietnamese {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s + " " + unit
}

// oneLine makes text from a server or a file name safe to show.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}
