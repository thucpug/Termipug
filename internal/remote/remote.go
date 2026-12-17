// Package remote works with the files of a server over SFTP: listing, editing
// small text files, and downloading. The server is not trusted.
package remote

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/pkg/sftp"

	"termipug/internal/i18n"
)

const (
	MaxText    = 1 << 20 // largest file to edit, in bytes
	maxEntries = 2000    // shown of one directory
	atOnce     = 16      // requests for small things
	tempPrefix = ".termipug-"
)

var (
	// ErrChanged means the file is not the one that was read any more.
	ErrChanged = i18n.Error("File này đã đổi trên VPS từ lúc bạn mở.")
	// ErrLost means the connection is gone.
	ErrLost = i18n.Error("Mất kết nối với VPS. Đợi kết nối lại rồi thử lại.")
)

// FS is the files of one server. Its methods may be called from any goroutine.
type FS struct{ c *sftp.Client }

// Open starts SFTP on rwc, the channel of the sftp subsystem. Closing rwc ends
// it, also while Open waits.
func Open(rwc io.ReadWriteCloser) (*FS, error) {
	// Few requests under way: the terminal shares the connection.
	c, err := sftp.NewClientPipe(rwc, rwc, sftp.MaxConcurrentRequestsPerFile(32))
	if err != nil {
		return nil, errors.New(i18n.T("VPS này không bật SFTP nên không xem file được."))
	}
	return &FS{c}, nil
}

// Wait returns when the connection has ended.
func (f *FS) Wait() { _ = f.c.Wait() }

// explain turns an error of the server about name into one for the user.
func explain(err error, name string) error {
	var status *sftp.StatusError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return errors.New(i18n.T("Không có %s trên VPS.", show(name)))
	case errors.Is(err, fs.ErrPermission):
		return errors.New(i18n.T("User đang đăng nhập không có quyền với %s.", show(name)))
	case errors.As(err, &status):
		return errors.New(i18n.T("VPS không làm được việc này với %s.", show(name)))
	}
	return ErrLost
}

// show makes a name from the server safe to print in a message.
func show(name string) string {
	name = strings.Map(func(r rune) rune {
		if odd(r) {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(name, "?"))
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200]) + "…"
	}
	return name
}

// clean checks an absolute path.
func clean(p string) (string, error) {
	if !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return "", errors.New(i18n.T("Đường dẫn trên VPS không hợp lệ."))
	}
	return path.Clean(p), nil
}

func goodName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return errors.New(i18n.T("Tên không hợp lệ. Tên không được trống và không có dấu /."))
	}
	return nil
}

// ---- listing ----

type Entry struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // dir, file, other; of what a link points to
	Link bool   `json:"link"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`  // Unix ms
	Mode string `json:"mode"` // -rw-r--r--
	Perm uint32 `json:"perm"` // the same as a number, 0644, of what a link points to
	Odd  bool   `json:"odd"`  // the name is not UTF-8, so it cannot be asked for
}

type Listing struct {
	Dir     string  `json:"dir"`
	Entries []Entry `json:"entries"`
	More    int     `json:"more"` // left out
}

// List reads a directory. An empty dir is the home directory, "~" works too.
func (f *FS) List(ctx context.Context, dir string) (Listing, error) {
	if dir == "" || dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := f.c.RealPath(".")
		if err != nil {
			return Listing{}, explain(err, "~")
		}
		dir = path.Join(home, strings.TrimPrefix(dir, "~"))
	}
	dir, err := clean(dir)
	if err != nil {
		return Listing{}, err
	}
	if fi, err := f.c.Stat(dir); err != nil {
		return Listing{}, explain(err, dir)
	} else if !fi.IsDir() {
		return Listing{}, errors.New(i18n.T("%s không phải thư mục.", show(dir)))
	}
	list, err := f.readDir(ctx, dir)
	if err != nil {
		return Listing{}, err
	}
	out := Listing{Dir: dir, Entries: make([]Entry, len(list))}
	var links []int
	for i, fi := range list {
		out.Entries[i] = Entry{Name: fi.Name(), Kind: kindOf(fi), Size: fi.Size(), Mod: fi.ModTime().UnixMilli(), Mode: fi.Mode().String(), Perm: permOf(fi), Odd: !utf8.ValidString(fi.Name())}
		if fi.Mode()&fs.ModeSymlink != 0 {
			out.Entries[i].Link = true
			links = append(links, i)
		}
	}
	_ = each(ctx, links[:min(len(links), maxEntries)], func(i int) error {
		e := &out.Entries[i]
		if fi, err := f.c.Stat(path.Join(dir, e.Name)); err == nil {
			e.Kind, e.Size, e.Mod, e.Perm = kindOf(fi), fi.Size(), fi.ModTime().UnixMilli(), permOf(fi)
		}
		return nil
	})
	slices.SortFunc(out.Entries, func(x, y Entry) int {
		if (x.Kind == "dir") != (y.Kind == "dir") {
			if x.Kind == "dir" {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), strings.Compare(x.Name, y.Name))
	})
	if n := len(out.Entries); n > maxEntries {
		out.Entries, out.More = out.Entries[:maxEntries], n-maxEntries
	}
	return out, nil
}

const permBits = 0o7777 // with setuid, setgid and sticky

func permOf(fi fs.FileInfo) uint32 {
	if st, ok := fi.Sys().(*sftp.FileStat); ok {
		return st.Mode & permBits
	}
	return uint32(fi.Mode().Perm())
}

func kindOf(fi fs.FileInfo) string {
	switch {
	case fi.IsDir():
		return "dir"
	case fi.Mode().IsRegular():
		return "file"
	}
	return "other"
}

// readDir leaves out names that could not be real ones.
func (f *FS) readDir(ctx context.Context, dir string) ([]fs.FileInfo, error) {
	list, err := f.c.ReadDirContext(ctx, dir)
	if err != nil {
		return nil, explain(err, dir)
	}
	return slices.DeleteFunc(list, func(fi fs.FileInfo) bool { return goodName(fi.Name()) != nil }), nil
}

// each runs fn for all items, some at once, and stops at the first error.
func each[T any](ctx context.Context, items []T, fn func(T) error) error {
	return eachOf(ctx, atOnce, items, fn)
}

func eachOf[T any](ctx context.Context, workers int, items []T, fn func(T) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan T)
	var wg sync.WaitGroup
	for range min(workers, len(items)) {
		wg.Go(func() {
			for it := range next {
				if ctx.Err() != nil {
					return
				}
				if err := fn(it); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
feed:
	for _, it := range items {
		select {
		case next <- it:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	return context.Cause(ctx)
}

// ---- editing ----

// Text is a text file with \n line ends; CRLF tells that the file has \r\n.
type Text struct {
	Text  string `json:"text"`
	CRLF  bool   `json:"crlf"`
	Stamp string `json:"stamp"` // of the content
}

var errTooBig = i18n.Error("File lớn hơn 1 MB nên không sửa trong app được. Hãy tải về để xem.")

// capped collects at most MaxText bytes.
type capped struct{ b []byte }

func (c *capped) Write(p []byte) (int, error) {
	if len(c.b)+len(p) > MaxText {
		return 0, errTooBig
	}
	c.b = append(c.b, p...)
	return len(p), nil
}

func (f *FS) read(p string) ([]byte, error) {
	fi, err := f.c.Stat(p)
	switch {
	case err != nil:
		return nil, err
	case !fi.Mode().IsRegular(): // reading a pipe would wait for ever
		return nil, errors.New(i18n.T("%s không phải file thường nên không mở được.", show(p)))
	case fi.Size() > MaxText:
		return nil, errTooBig
	}
	r, err := f.c.Open(p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	c := capped{b: make([]byte, 0, fi.Size())}
	if _, err := r.WriteTo(&c); err != nil {
		return nil, err
	}
	return c.b, nil
}

func stampOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// remoteErr explains err unless it is already meant for the user.
func remoteErr(err error, name string) error {
	var status *sftp.StatusError
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.As(err, &status) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrClosedPipe) || errors.Is(err, sftp.ErrSSHFxConnectionLost) {
		return explain(err, name)
	}
	return err
}

func (f *FS) ReadText(p string) (Text, error) {
	p, err := clean(p)
	if err != nil {
		return Text{}, err
	}
	b, err := f.read(p)
	if err != nil {
		return Text{}, remoteErr(err, p)
	}
	s := string(b)
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return Text{}, errors.New(i18n.T("Đây không phải file chữ UTF-8 nên không sửa trong app được. Hãy tải về để xem."))
	}
	cr, lf, both := strings.Count(s, "\r"), strings.Count(s, "\n"), strings.Count(s, "\r\n")
	if cr != both || both > 0 && both != lf {
		return Text{}, errors.New(i18n.T("File này trộn nhiều kiểu xuống dòng. App không sửa để khỏi làm hỏng nó."))
	}
	return Text{Text: strings.ReplaceAll(s, "\r\n", "\n"), CRLF: both > 0, Stamp: stampOf(b)}, nil
}

// WriteText saves a file and returns its new stamp. It returns ErrChanged and
// writes nothing when the file no longer has the given stamp; an empty one
// skips that.
//
// It writes into the file itself, which keeps its owner, mode and links. As that
// could stop halfway, the text goes into a file next to it first: then there is
// room for it, and a whole copy if the connection breaks.
func (f *FS) WriteText(p, text string, crlf bool, stamp string) (string, error) {
	p, err := clean(p)
	if err != nil {
		return "", err
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if len(text) > MaxText {
		return "", errTooBig
	}
	flags := os.O_WRONLY | os.O_TRUNC
	if stamp == "" {
		flags |= os.O_CREATE
	} else {
		switch b, err := f.read(p); {
		case errors.Is(err, fs.ErrNotExist), err == errTooBig, err == nil && stampOf(b) != stamp:
			return "", ErrChanged
		case err != nil:
			return "", remoteErr(err, p)
		}
	}
	tmp := path.Join(path.Dir(p), tempPrefix+rand.Text()[:10])
	switch err := f.write(tmp, text, os.O_WRONLY|os.O_CREATE|os.O_EXCL, true); {
	case errors.Is(err, fs.ErrPermission):
		tmp = "" // the file may be writable when its directory is not
	case err != nil:
		_ = f.c.Remove(tmp)
		return "", unsaved(err, p)
	}
	w, err := f.c.OpenFile(p, flags)
	if err != nil {
		if tmp != "" {
			_ = f.c.Remove(tmp)
		}
		return "", unsaved(err, p)
	}
	if err := fill(w, text); err != nil {
		if tmp != "" {
			return "", errors.New(i18n.T("Chưa ghi xong %s. Bản đầy đủ đang ở %s cùng thư mục.", show(p), path.Base(tmp)))
		}
		return "", errors.New(i18n.T("Chưa ghi xong %s. Hãy lưu lại, hoặc copy nội dung ra chỗ khác trước khi đóng.", show(p)))
	}
	if tmp != "" {
		_ = f.c.Remove(tmp)
	}
	return stampOf([]byte(text)), nil
}

// unsaved explains an error that left the file as it was. A full disk has no
// error code of its own.
func unsaved(err error, p string) error {
	var status *sftp.StatusError
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) && errors.As(err, &status) {
		return errors.New(i18n.T("Chưa lưu được, file trên VPS vẫn như cũ. Có thể VPS đã hết dung lượng đĩa hoặc ổ chỉ cho đọc."))
	}
	return explain(err, p)
}

func (f *FS) write(p, text string, flags int, private bool) error {
	w, err := f.c.OpenFile(p, flags)
	if err != nil {
		return err
	}
	if private { // before anything is in it
		_ = f.c.Chmod(p, 0o600)
	}
	return fill(w, text)
}

func fill(w *sftp.File, text string) error {
	_, err := io.WriteString(w, text)
	return cmp.Or(err, w.Close())
}

// ---- changing ----

func (f *FS) Mkdir(dir, name string) error {
	p, err := f.free(dir, name)
	if err != nil {
		return err
	}
	return explain(f.c.Mkdir(p), p)
}

// Rename gives p another name in the same directory.
func (f *FS) Rename(p, name string) error {
	p, err := clean(p)
	if err != nil {
		return err
	}
	to, err := f.free(path.Dir(p), name)
	if err != nil {
		return err
	}
	return explain(f.c.Rename(p, to), p)
}

// free returns the path of a name that nothing has yet.
func (f *FS) free(dir, name string) (string, error) {
	dir, err := clean(dir)
	if err != nil {
		return "", err
	}
	if err := goodName(name); err != nil {
		return "", err
	}
	p := path.Join(dir, name)
	switch _, err := f.c.Lstat(p); {
	case err == nil:
		return "", errors.New(i18n.T("Ở đây đã có %s. Hãy chọn tên khác.", show(name)))
	case !errors.Is(err, fs.ErrNotExist):
		return "", explain(err, p)
	}
	return p, nil
}

// Existing returns those names that dir already has.
func (f *FS) Existing(ctx context.Context, dir string, names []string) ([]string, error) {
	dir, err := clean(dir)
	if err != nil {
		return nil, err
	}
	list, err := f.readDir(ctx, dir)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, n := range names {
		if slices.ContainsFunc(list, func(fi fs.FileInfo) bool { return fi.Name() == n }) {
			out = append(out, n)
		}
	}
	return out, nil
}

// Delete removes a file, a link, or a directory with all that is in it. It never
// follows links, and refuses what a system needs: everything right below / that
// is not an ordinary file.
func (f *FS) Delete(ctx context.Context, p string) error {
	p, err := clean(p)
	if err != nil {
		return err
	}
	fi, err := f.c.Lstat(p)
	if err != nil {
		return explain(err, p)
	}
	if isSystem(p, fi) {
		return errors.New(i18n.T("App không xóa thư mục gốc của hệ thống như %s. Nếu chắc chắn, hãy xóa bằng lệnh trong terminal.", show(p)))
	}
	return f.delete(ctx, p)
}

// isSystem is true for / and what is right below it, apart from ordinary files.
func isSystem(p string, fi fs.FileInfo) bool {
	return p == "/" || path.Dir(p) == "/" && !fi.Mode().IsRegular()
}

// Chmod sets the permissions of p, or of what it points to. With deep, also of
// everything in it, not following links; directories then can be entered by
// whoever may read them, as 644 for all would lock everybody out.
func (f *FS) Chmod(ctx context.Context, p string, perm uint32, deep bool) error {
	p, err := clean(p)
	if err != nil {
		return err
	}
	if perm > permBits {
		return errors.New(i18n.T("Quyền không hợp lệ. Hãy nhập số như 644 hoặc 755."))
	}
	if !deep {
		return explain(f.c.Chmod(p, fs.FileMode(perm)), p)
	}
	if p, err = f.Real(p); err != nil {
		return err
	}
	fi, err := f.c.Lstat(p)
	if err != nil {
		return explain(err, p)
	}
	if isSystem(p, fi) {
		return errors.New(i18n.T("App không đổi quyền mọi thứ trong thư mục gốc của hệ thống như %s. Nếu chắc chắn, hãy dùng lệnh trong terminal.", show(p)))
	}
	return f.chmodAll(ctx, p, perm)
}

func (f *FS) chmodAll(ctx context.Context, p string, perm uint32) error {
	fi, err := f.c.Lstat(p) // a listing may describe what a link points to
	switch {
	case err != nil:
		return explain(err, p)
	case fi.Mode().IsRegular():
		return explain(f.c.Chmod(p, fs.FileMode(perm)), p)
	case !fi.IsDir():
		return nil // a link would change something elsewhere
	}
	own := func() error { return explain(f.c.Chmod(p, fs.FileMode(perm|perm&0o444>>2)), p) }
	first := perm&0o400 != 0 // it may take the new mode to get in, or the old one
	if first {
		if err := own(); err != nil {
			return err
		}
	}
	list, err := f.readDir(ctx, p)
	if err != nil {
		return err
	}
	var files, dirs []string
	for _, fi := range list {
		if sub := path.Join(p, fi.Name()); fi.IsDir() {
			dirs = append(dirs, sub)
		} else {
			files = append(files, sub)
		}
	}
	if err := each(ctx, files, func(sub string) error { return f.chmodAll(ctx, sub, perm) }); err != nil {
		return err
	}
	for _, sub := range dirs {
		if err := f.chmodAll(ctx, sub, perm); err != nil {
			return err
		}
	}
	if !first {
		return own()
	}
	return nil
}

func (f *FS) delete(ctx context.Context, p string) error {
	fi, err := f.c.Lstat(p) // a listing may describe what a link points to
	if err != nil {
		return explain(err, p)
	}
	if !fi.IsDir() {
		return explain(f.c.Remove(p), p)
	}
	list, err := f.readDir(ctx, p)
	if err != nil {
		return err
	}
	var files, dirs []string
	for _, fi := range list {
		if sub := path.Join(p, fi.Name()); fi.IsDir() {
			dirs = append(dirs, sub)
		} else {
			files = append(files, sub)
		}
	}
	if err := each(ctx, files, func(sub string) error { return explain(f.c.Remove(sub), sub) }); err != nil {
		return err
	}
	for _, sub := range dirs {
		if err := f.delete(ctx, sub); err != nil {
			return err
		}
	}
	return explain(f.c.RemoveDirectory(p), p)
}
