package main

import (
	"bufio"
	"context"
	"errors"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/remote"
	"termipug/internal/sshx"
)

// The file panel next to a terminal works over SFTP on the connection that is
// already open. Uploads go the way of files dropped on the terminal.

var errFilesOffline = i18n.Error("VPS chưa kết nối. Đợi kết nối lại rồi thử lại.")

var filesTimeout = 30 * time.Second

// fileAccess is the SFTP channel of one connection attempt, opened when first
// needed.
type fileAccess struct {
	mu sync.Mutex
	fs *remote.FS
}

func (at *attempt) openFiles(sess *sshx.Session) (*remote.FS, error) {
	at.files.mu.Lock()
	defer at.files.mu.Unlock()
	if at.files.fs != nil {
		return at.files.fs, nil
	}
	ctx, cancel := context.WithTimeout(at.ctx, filesTimeout)
	defer cancel()
	ch, err := sess.Subsystem(ctx, "sftp")
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { ch.Close() })
	f, err := remote.Open(ch)
	if !stop() && err == nil {
		err = errFilesOffline
	}
	if err != nil {
		ch.Close()
		return nil, err
	}
	at.files.fs = f
	go func() { // the server may end it alone; the next call opens another one
		f.Wait()
		at.files.mu.Lock()
		at.files.fs = nil
		at.files.mu.Unlock()
	}()
	return f, nil
}

// withFiles runs fn with the files of a connected tab. It stops waiting when the
// connection ends or nothing comes back for long.
func withFiles[T any](a *App, sid string, limit time.Duration, fn func(ctx context.Context, ls *liveSession, sess *sshx.Session, f *remote.FS) (T, error)) (T, error) {
	var none T
	ls, at, sess, err := a.connectedSession(sid)
	if err != nil {
		if errors.Is(err, errNotConnected) {
			err = errFilesOffline
		}
		return none, err
	}
	ctx, cancel := context.WithTimeout(at.ctx, limit)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		f, err := at.openFiles(sess)
		if err != nil {
			done <- result{err: err}
			return
		}
		v, err := fn(ctx, ls, sess, f)
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		if r.err == nil || ctx.Err() == nil {
			return r.v, r.err
		}
	case <-ctx.Done():
	}
	if at.ctx.Err() != nil {
		return none, remote.ErrLost
	}
	return none, errors.New(i18n.T("VPS trả lời quá lâu. Hãy thử lại."))
}

func (ls *liveSession) hostName() string {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.res.host.Name
}

// ---- called by the frontend ----

// ListFiles lists a directory. An empty dir is where the shell of the tab is,
// or the home directory when that is not certain.
func (a *App) ListFiles(sid, dir string) (remote.Listing, error) {
	return withFiles(a, sid, filesTimeout, func(ctx context.Context, _ *liveSession, sess *sshx.Session, f *remote.FS) (remote.Listing, error) {
		if dir == "" {
			find, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if p, err := findTarget(find, sess, nil, "/proc", "$PPID"); err == nil && !p.Guessed {
				if l, err := f.List(ctx, p.Dir); err == nil {
					return l, nil
				}
			}
		}
		return f.List(ctx, dir)
	})
}

func (a *App) ReadFile(sid, path string) (remote.Text, error) {
	return withFiles(a, sid, filesTimeout, func(_ context.Context, _ *liveSession, _ *sshx.Session, f *remote.FS) (remote.Text, error) {
		return f.ReadText(path)
	})
}

type SavedFile struct {
	Stamp   string `json:"stamp"`
	Changed bool   `json:"changed"` // somebody else wrote it meanwhile: nothing was saved
}

// SaveFile writes a text file that ReadFile returned with the given stamp. An
// empty stamp overwrites whatever is there now.
func (a *App) SaveFile(sid, path, text string, crlf bool, stamp string) (SavedFile, error) {
	return withFiles(a, sid, 2*time.Minute, func(_ context.Context, ls *liveSession, _ *sshx.Session, f *remote.FS) (SavedFile, error) {
		now, err := f.WriteText(path, text, crlf, stamp)
		if errors.Is(err, remote.ErrChanged) {
			return SavedFile{Changed: true}, nil
		}
		a.fileEvent(i18n.T("Sửa file trên %s", ls.hostName()), path, err)
		return SavedFile{Stamp: now}, err
	})
}

func (a *App) MakeDir(sid, dir, name string) error {
	return a.changeFiles(sid, func(_ context.Context, _ *liveSession, f *remote.FS) error { return f.Mkdir(dir, name) })
}

func (a *App) RenameFile(sid, path, name string) error {
	return a.changeFiles(sid, func(_ context.Context, ls *liveSession, f *remote.FS) error {
		err := f.Rename(path, name)
		a.fileEvent(i18n.T("Đổi tên trên %s", ls.hostName()), path+" → "+name, err)
		return err
	})
}

// DeleteFile removes a file, or a directory with everything in it.
func (a *App) DeleteFile(sid, path string) error {
	return a.changeFiles(sid, func(ctx context.Context, ls *liveSession, f *remote.FS) error {
		err := f.Delete(ctx, path)
		a.fileEvent(i18n.T("Xóa trên %s", ls.hostName()), path, err)
		return err
	})
}

func (a *App) changeFiles(sid string, fn func(ctx context.Context, ls *liveSession, f *remote.FS) error) error {
	_, err := withFiles(a, sid, 10*time.Minute, func(ctx context.Context, ls *liveSession, _ *sshx.Session, f *remote.FS) (struct{}, error) {
		return struct{}{}, fn(ctx, ls, f)
	})
	return err
}

func (a *App) fileEvent(title, what string, err error) {
	what = oneLine(what, 300)
	if err != nil {
		what += ": " + err.Error()
	}
	a.event(logs.Kind("session"), title, what, err == nil)
}

// PrepareUploadTo is PrepareUpload into a directory the user is looking at.
func (a *App) PrepareUploadTo(sid string, paths []string, dir string) (UploadPlan, error) {
	names, err := dropNames(paths)
	if err != nil {
		return UploadPlan{}, err
	}
	return withFiles(a, sid, filesTimeout, func(ctx context.Context, _ *liveSession, _ *sshx.Session, f *remote.FS) (UploadPlan, error) {
		have, err := f.Existing(ctx, dir, names)
		if err != nil {
			return UploadPlan{}, err
		}
		t, err := scanTree(ctx, paths)
		return UploadPlan{Dir: dir, Writable: true, Files: t.files, Bytes: t.bytes, Existing: have}, err
	})
}

// Download asks where to save a file or folder and fetches it in the
// background; download:state events tell how it goes. The id is empty when the
// user cancelled the dialog.
func (a *App) Download(sid, from string) (string, error) {
	kind, err := a.remoteKind(sid, from)
	if err != nil {
		return "", err
	}
	name := remote.LocalName(path.Base(from), map[string]bool{})
	var dest string
	if kind == "dir" {
		dest, err = a.ask.folder(i18n.T("Chọn nơi lưu thư mục %s", name))
		if dest != "" {
			dest = remote.NewPath(dest, name)
		}
	} else {
		dest, err = a.ask.save(i18n.T("Tải %s về máy này", name), name)
	}
	if err != nil || dest == "" {
		return "", err
	}
	return a.startDownload(sid, from, dest, i18n.T("Đang đếm file trên VPS"), func(ctx context.Context, _ *sshx.Session, f *remote.FS, report func(remote.Progress)) (string, error) {
		plan, err := f.Scan(ctx, from)
		if err == nil {
			err = f.Fetch(ctx, plan, dest, report)
		}
		return "", err
	})
}

func (a *App) remoteKind(sid, p string) (string, error) {
	return withFiles(a, sid, filesTimeout, func(_ context.Context, _ *liveSession, _ *sshx.Session, f *remote.FS) (string, error) {
		return f.Kind(p)
	})
}

// DownloadZip is Download into one zip file. The VPS packs with tar and sends
// that as one stream, which is much quicker than many small files; the zip is
// made on this computer, so the VPS needs no zip and no room for it.
func (a *App) DownloadZip(sid, from string) (string, error) {
	if _, err := a.remoteKind(sid, from); err != nil {
		return "", err
	}
	name := remote.LocalName(path.Base(from), map[string]bool{})
	dest, err := a.ask.save(i18n.T("Tải %s về dạng zip", name), name+".zip")
	if err != nil || dest == "" {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(dest), ".zip") {
		dest = remote.NewPath(filepath.Dir(dest), filepath.Base(dest)+".zip") // nobody was asked about this name
	}
	return a.startDownload(sid, from, dest, i18n.T("VPS đang nén"), func(ctx context.Context, sess *sshx.Session, f *remote.FS, report func(remote.Progress)) (string, error) {
		return zipFrom(ctx, sess, f, from, name, dest, report)
	})
}

// packScript sends what is in $D/$N. Names never are on the command line.
const packScript = `LC_ALL=C; export LC_ALL
D=@dir@ N=@name@
printf '\0termipug\0'
cd "$D" || exit 3
exec tar -czf - "./$N"
`

func zipFrom(ctx context.Context, sess *sshx.Session, f *remote.FS, from, name, dest string, report func(remote.Progress)) (string, error) {
	real, err := f.Real(from)
	if err != nil {
		return "", err
	}
	if real == "/" {
		return "", errors.New(i18n.T("Không nén cả ổ đĩa của VPS. Hãy chọn một thư mục bên trong."))
	}
	script := strings.NewReplacer("@dir@", shq(path.Dir(real)), "@name@", shq(path.Base(real))).Replace(packScript)
	running, stop := context.WithCancel(ctx)
	st, err := sess.Stream(running, scriptCommand(script), strings.NewReader(script))
	if err != nil {
		stop()
		return "", err
	}
	waited := false
	var status int
	var complaints string
	wait := func() error {
		if !waited {
			waited = true
			status, complaints, err = st.Wait()
		}
		return err
	}
	defer func() { stop(); _ = wait() }()

	r := bufio.NewReaderSize(st, 64<<10)
	if err := skipPast(r, outputMark); err != nil {
		if err := wait(); err != nil {
			return "", err
		}
		return "", errors.New(i18n.T("VPS này không cho chạy lệnh nên không nén được. Hãy tải về cả thư mục."))
	}
	files := 0
	err = f.Zip(ctx, r, real, name, dest, func() error {
		if err := wait(); err != nil {
			return err
		}
		switch {
		case status == 127:
			return errors.New(i18n.T("VPS chưa có lệnh tar. Hãy cài gói tar rồi thử lại."))
		case status == 3 || status > 2 || status != 0 && files == 0:
			return errors.New(i18n.T("VPS không nén được: %s", oneLine(complaints, 300)))
		}
		return nil
	}, func(p remote.Progress) { files = p.Files; report(p) })
	if err != nil || status != 2 && !unreadable.MatchString(complaints) {
		return "", err // a file that changed meanwhile is normal for logs
	}
	return i18n.T("Có file không đọc được nên không có trong file zip: %s", oneLine(complaints, 200)), nil
}

var unreadable = regexp.MustCompile(`(?i)permission denied|can(no|')t open`)

// skipPast reads up to and including mark, which a startup file of the login
// shell may have printed something before.
func skipPast(r *bufio.Reader, mark string) error {
	seen := ""
	for range 64 << 10 {
		b, err := r.ReadByte()
		if err != nil {
			return err
		}
		seen += string(rune(b))
		if seen = seen[max(0, len(seen)-len(mark)):]; seen == mark {
			return nil
		}
	}
	return errors.New("no mark")
}

// startDownload runs work in the background. What work returns besides the error
// is something the user should know about a download that succeeded.
func (a *App) startDownload(sid, from, dest, first string, work func(ctx context.Context, sess *sshx.Session, f *remote.FS, report func(remote.Progress)) (string, error)) (string, error) {
	_, at, sess, err := a.connectedSession(sid)
	if err != nil {
		return "", errFilesOffline
	}
	f, err := at.openFiles(sess)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(a.ctx)
	u := &upload{id: model.NewID(), cancel: cancel}
	u.st = uploadState{ID: u.id, SID: sid, Name: filepath.Base(dest), State: "running", Message: first}
	ls := at.ls
	ls.mu.Lock()
	busy, live := ls.download != nil, ls.live(at)
	if !busy && live {
		ls.download = u
	}
	host := ls.res.host.Name
	ls.mu.Unlock()
	if busy || !live {
		cancel()
		if busy {
			return "", errors.New(i18n.T("Tab này đang tải về. Đợi xong rồi tải tiếp."))
		}
		return "", errFilesOffline
	}
	go func() {
		defer cancel()
		stop := a.reportTransfer("download:state", u)
		skipped := 0
		note, err := work(ctx, sess, f, func(p remote.Progress) {
			u.update(func(st *uploadState) {
				st.Name, st.Total, st.Files, st.Message = p.Name, p.Total, p.Files, ""
				st.Done, st.FilesDone = max(st.Done, p.Done), max(st.FilesDone, p.FilesDone)
				skipped = p.Skipped
			})
		})
		stop()
		ls.mu.Lock()
		ls.download = nil
		closed := ls.closed
		ls.mu.Unlock()
		u.mu.Lock()
		st := u.st
		u.mu.Unlock()
		st.Name, st.Message = filepath.Base(dest), ""
		title := i18n.T("Tải về từ %s", host)
		what := i18n.T("%s, %d file (%s)", oneLine(from, 300), st.Files, fmtBytes(max(st.Total, st.Done)))
		switch {
		case err == nil:
			st.State = "done"
			if skipped > 0 {
				st.Message = i18n.T("Đã bỏ qua %d mục là liên kết hoặc không phải file thường.", skipped)
			}
			st.Message = strings.TrimSpace(note + " " + st.Message)
			a.event(logs.Kind("session"), title, what, true)
		case ctx.Err() != nil || closed:
			st.State = "cancelled"
			a.event(logs.Kind("session"), title, i18n.T("Đã hủy: %s", what), false)
		default:
			st.State, st.Message = "error", err.Error()
			a.event(logs.Kind("session"), title, what+": "+err.Error(), false)
		}
		a.emit("download:state", st)
	}()
	return u.id, nil
}

// PickUpload asks for files, or for a folder, to upload. Empty when the user
// cancelled the dialog.
func (a *App) PickUpload(folder bool) ([]string, error) {
	if !folder {
		list, err := a.ask.files(i18n.T("Chọn file để tải lên VPS"))
		if list == nil {
			list = []string{}
		}
		return list, err
	}
	dir, err := a.ask.folder(i18n.T("Chọn thư mục để tải lên VPS"))
	if err != nil || dir == "" {
		return []string{}, err
	}
	return []string{dir}, nil
}

func (a *App) CancelDownload(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, ls := range a.sessions {
		ls.mu.Lock()
		if ls.download != nil && ls.download.id == id {
			ls.download.cancel()
		}
		ls.mu.Unlock()
	}
}
