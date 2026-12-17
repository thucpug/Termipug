package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/pkg/sftp"
)

// server is an SFTP server in memory that can be told to fail.
type server struct {
	sftp.Handlers
	denyNew  atomic.Bool  // no new files: the directory is not writable
	room     atomic.Int64 // bytes left on the disk
	names    []string     // extra names in every listing
	openedRW atomic.Int32
	modes    sync.Map // path to the last permissions set
}

func (s *server) Filecmd(r *sftp.Request) error {
	if r.Method == "Setstat" && r.AttrFlags().Permissions {
		s.modes.Store(r.Filepath, r.Attributes().Mode)
		return nil
	}
	return s.Handlers.FileCmd.Filecmd(r)
}

func (s *server) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	if s.denyNew.Load() && strings.Contains(r.Filepath, tempPrefix) {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	s.openedRW.Add(1)
	w, err := s.Handlers.FilePut.Filewrite(r)
	if err != nil {
		return nil, err
	}
	return &limited{w, s}, nil
}

type limited struct {
	io.WriterAt
	s *server
}

func (l *limited) WriteAt(p []byte, off int64) (int, error) {
	if l.s.room.Add(int64(-len(p))) < 0 {
		return 0, sftp.ErrSSHFxFailure
	}
	return l.WriterAt.WriteAt(p, off)
}

type named struct {
	os.FileInfo
	name string
}

func (n named) Name() string { return n.name }

type extra struct {
	sftp.ListerAt
	names []string
}

func (e extra) ListAt(out []os.FileInfo, off int64) (int, error) {
	n, err := e.ListerAt.ListAt(out, off)
	if err != io.EOF || n == 0 {
		return n, err
	}
	for _, name := range e.names {
		if n < len(out) {
			out[n] = named{out[0], name}
			n++
		}
	}
	return n, err
}

func (s *server) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	l, err := s.Handlers.FileList.Filelist(r)
	if err == nil && r.Method == "List" && len(s.names) > 0 {
		return extra{l, s.names}, nil
	}
	return l, err
}

func (s *server) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	return s.Handlers.FileList.(sftp.LstatFileLister).Lstat(r)
}

func start(t *testing.T) (*FS, *sftp.Client, *server) {
	t.Helper()
	s := &server{Handlers: sftp.InMemHandler()}
	s.room.Store(1 << 40)
	dial := func() net.Conn {
		a, b := net.Pipe()
		srv := sftp.NewRequestServer(b, sftp.Handlers{FileGet: s.FileGet, FilePut: s, FileCmd: s, FileList: s})
		go func() { _ = srv.Serve() }()
		t.Cleanup(func() { a.Close(); b.Close() })
		return a
	}
	f, err := Open(dial())
	if err != nil {
		t.Fatal(err)
	}
	c := dial()
	raw, err := sftp.NewClientPipe(c, c)
	if err != nil {
		t.Fatal(err)
	}
	return f, raw, s
}

func put(t *testing.T, c *sftp.Client, name, text string) {
	t.Helper()
	if err := c.MkdirAll(name[:strings.LastIndex(name, "/")+1]); err != nil {
		t.Fatal(err)
	}
	f, err := c.Create(name)
	if err != nil {
		t.Fatal(name, err)
	}
	if _, err := f.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func get(t *testing.T, c *sftp.Client, name string) string {
	t.Helper()
	f, err := c.Open(name)
	if err != nil {
		t.Fatal(name, err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(c *sftp.Client, name string) bool { _, err := c.Lstat(name); return err == nil }

func TestList(t *testing.T) {
	f, c, s := start(t)
	put(t, c, "/etc/b.conf", "12345")
	put(t, c, "/etc/it's $(x) é.txt", "")
	put(t, c, "/etc/Zdir/x", "")
	_ = c.Symlink("/etc/Zdir", "/etc/a-link")
	_ = c.Symlink("/khong-co", "/etc/broken")
	s.names = []string{"..", "a/b", ""} // the library makes "b" of the second
	l, err := f.List(t.Context(), "/etc/../etc/")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range l.Entries {
		got = append(got, e.Kind+" "+e.Name)
	}
	want := []string{"dir a-link", "dir b", "dir Zdir", "file b.conf", "other broken", "file it's $(x) é.txt"}
	if l.Dir != "/etc" || !slices.Equal(got, want) {
		t.Fatalf("%s %q", l.Dir, got)
	}
	if e := l.Entries[3]; e.Size != 5 || e.Link || !l.Entries[0].Link {
		t.Fatalf("%+v", l.Entries)
	}
	for _, dir := range []string{"/etc/b.conf", "/khong", "\x00"} {
		if _, err := f.List(t.Context(), dir); err == nil {
			t.Errorf("%q listed", dir)
		}
	}
	if l, err := f.List(t.Context(), ""); err != nil || l.Dir != "/" {
		t.Errorf("home: %+v %v", l, err)
	}
}

func TestEditText(t *testing.T) {
	f, c, _ := start(t)
	put(t, c, "/a/unix.conf", "một\nhai\n")
	put(t, c, "/a/dos.ini", "x=1\r\ny=2\r\n")
	for name, want := range map[string]string{"/a/unix.conf": "một\nba\n", "/a/dos.ini": "một\r\nba\r\n"} {
		x, err := f.ReadText(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(x.Text, "\r") {
			t.Errorf("%s: %q", name, x.Text)
		}
		stamp, err := f.WriteText(name, "một\nba\n", x.CRLF, x.Stamp)
		if err != nil || get(t, c, name) != want {
			t.Fatalf("%s: %q %v", name, get(t, c, name), err)
		}
		if _, err := f.WriteText(name, "", x.CRLF, stamp); err != nil || get(t, c, name) != "" { // shorter, again
			t.Fatal(name, err)
		}
	}
	if l, _ := f.List(t.Context(), "/a"); len(l.Entries) != 2 {
		t.Fatalf("left behind: %+v", l.Entries)
	}
}

func TestNotText(t *testing.T) {
	f, c, _ := start(t)
	for name, text := range map[string]string{
		"/nul": "a\x00b", "/latin": "caf\xe9", "/mixed": "a\r\nb\n", "/mac": "a\rb", "/big": strings.Repeat("x", MaxText+1),
	} {
		put(t, c, name, text)
		if _, err := f.ReadText(name); err == nil {
			t.Errorf("%s opened", name)
		}
	}
	put(t, c, "/full", strings.Repeat("x", MaxText))
	if x, err := f.ReadText("/full"); err != nil || len(x.Text) != MaxText {
		t.Error(err)
	}
	_ = c.Mkdir("/dir")
	if _, err := f.ReadText("/dir"); err == nil {
		t.Error("a directory opened")
	}
}

func TestChangedMeanwhile(t *testing.T) {
	f, c, _ := start(t)
	put(t, c, "/x", "cu")
	x, err := f.ReadText("/x")
	if err != nil {
		t.Fatal(err)
	}
	put(t, c, "/x", "nguoi khac")
	if _, err := f.WriteText("/x", "toi", false, x.Stamp); !errors.Is(err, ErrChanged) || get(t, c, "/x") != "nguoi khac" {
		t.Fatal(err, get(t, c, "/x"))
	}
	if _, err := f.WriteText("/x", "toi", false, ""); err != nil || get(t, c, "/x") != "toi" {
		t.Fatal(err)
	}
	x, _ = f.ReadText("/x")
	_ = c.Remove("/x")
	if _, err := f.WriteText("/x", "toi", false, x.Stamp); !errors.Is(err, ErrChanged) || exists(c, "/x") {
		t.Fatal(err)
	}
	if _, err := f.WriteText("/x", "toi", false, ""); err != nil || get(t, c, "/x") != "toi" {
		t.Fatal(err)
	}
}

func TestFullDiskKeepsTheFile(t *testing.T) {
	f, c, s := start(t)
	put(t, c, "/etc/nginx.conf", "quan trong")
	x, _ := f.ReadText("/etc/nginx.conf")
	s.room.Store(10)
	if _, err := f.WriteText("/etc/nginx.conf", strings.Repeat("y", 5000), false, x.Stamp); err == nil {
		t.Fatal("saved")
	}
	if got := get(t, c, "/etc/nginx.conf"); got != "quan trong" {
		t.Fatalf("%q", got)
	}
	if l, _ := f.List(t.Context(), "/etc"); len(l.Entries) != 1 {
		t.Fatalf("left behind: %+v", l.Entries)
	}
	// The second write fails: the whole text is still on the server.
	s.room.Store(5000 + 10)
	_, err := f.WriteText("/etc/nginx.conf", strings.Repeat("y", 5000), false, x.Stamp)
	l, _ := f.List(t.Context(), "/etc")
	if err == nil || len(l.Entries) != 2 {
		t.Fatalf("%v %+v", err, l.Entries)
	}
	i := slices.IndexFunc(l.Entries, func(e Entry) bool { return strings.HasPrefix(e.Name, tempPrefix) })
	if i < 0 || !strings.Contains(err.Error(), l.Entries[i].Name) || len(get(t, c, "/etc/"+l.Entries[i].Name)) != 5000 {
		t.Fatalf("%v %+v", err, l.Entries)
	}
}

// The file is writable, its directory is not.
func TestWriteWithoutTemp(t *testing.T) {
	f, c, s := start(t)
	put(t, c, "/x", "cu")
	x, _ := f.ReadText("/x")
	s.denyNew.Store(true)
	if _, err := f.WriteText("/x", "moi", false, x.Stamp); err != nil || get(t, c, "/x") != "moi" {
		t.Fatal(err)
	}
}

func TestMkdirRename(t *testing.T) {
	f, c, _ := start(t)
	put(t, c, "/d/a", "a")
	put(t, c, "/d/b", "b")
	if err := f.Mkdir("/d", "mới"); err != nil || !exists(c, "/d/mới") {
		t.Fatal(err)
	}
	if f.Mkdir("/d", "a") == nil || f.Rename("/d/a", "b") == nil || get(t, c, "/d/b") != "b" {
		t.Fatal("took the place of another one")
	}
	for _, n := range []string{"", ".", "..", "x/y", "a\x00"} {
		if f.Mkdir("/d", n) == nil || f.Rename("/d/a", n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
	if err := f.Rename("/d/a", "c d"); err != nil || get(t, c, "/d/c d") != "a" {
		t.Fatal(err)
	}
}

func TestDelete(t *testing.T) {
	f, c, _ := start(t)
	put(t, c, "/srv/keep/file", "giu")
	put(t, c, "/srv/app/sub/deep/x", "")
	put(t, c, "/srv/app/y", "")
	put(t, c, "/swap", "")
	_ = c.Symlink("/srv/keep", "/srv/app/link")
	_ = c.Symlink("/srv", "/bin")
	for _, p := range []string{"/", "/srv", "/srv/", "/srv/app/../../srv", "/bin", "", "srv/app"} {
		if f.Delete(t.Context(), p) == nil {
			t.Fatalf("deleted %q", p)
		}
	}
	for _, p := range []string{"/srv/app", "/swap"} {
		if err := f.Delete(t.Context(), p); err != nil || exists(c, p) {
			t.Fatal(p, err)
		}
	}
	if get(t, c, "/srv/keep/file") != "giu" {
		t.Fatal("followed a link")
	}
}

func fetch(t *testing.T, f *FS, remote, dest string) (Progress, error) {
	t.Helper()
	p, err := f.Scan(t.Context(), remote)
	if err != nil {
		t.Fatal(err)
	}
	var last atomic.Pointer[Progress]
	err = f.Fetch(t.Context(), p, dest, func(x Progress) { last.Store(&x) })
	return *last.Load(), err
}

func TestDownload(t *testing.T) {
	f, c, _ := start(t)
	big := strings.Repeat("0123456789abcdef", 200_000)
	files := map[string]string{"big.bin": big, "empty": "", "sub/deep/é.txt": "x", "CON": "1", "a:b?.txt": "2", "Readme": "3", "README": "4", "dot.": "5"}
	for n, s := range files {
		put(t, c, "/srv/"+n, s)
	}
	_ = c.Mkdir("/srv/trống")
	_ = c.Symlink("/srv/big.bin", "/srv/link")
	_ = c.Symlink("/srv", "/srv/loop")
	dir := t.TempDir()
	if p, err := fetch(t, f, "/srv/big.bin", filepath.Join(dir, "x.bin")); err != nil || p.Done != int64(len(big)) || p.Files != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "x.bin")); string(b) != big {
		t.Fatal("not the same")
	}
	dest := filepath.Join(dir, "srv")
	if p, err := fetch(t, f, "/srv", dest); err != nil || p.FilesDone != 9 || p.Skipped != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	got := map[string]string{}
	_ = filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		rel, _ := filepath.Rel(dest, p)
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			got[filepath.ToSlash(rel)] = string(b)
		} else {
			got[filepath.ToSlash(rel)+"/"] = ""
		}
		return nil
	})
	for n, s := range map[string]string{"big.bin": big, "link": big, "empty": "", "sub/deep/é.txt": "x", "_CON": "1", "a_b_.txt": "2", "dot": "5", "trống/": ""} {
		if v, ok := got[n]; !ok || v != s {
			t.Errorf("%s missing or wrong", n)
		}
	}
	if got["README"]+got["Readme"]+got["README (2)"]+got["Readme (2)"] != "43" && got["README"]+got["Readme (2)"] != "43" {
		t.Errorf("names that differ only in case: %q", got)
	}
	if len(got) != 13 { // 9 files, 4 folders
		t.Errorf("%d: %v", len(got), slices.Sorted(maps.Keys(got)))
	}
}

// A server cannot make a file land outside of the chosen folder.
func TestHostileNames(t *testing.T) {
	f, c, s := start(t)
	put(t, c, "/srv/ok", "1")
	s.names = []string{"..", "../evil", `..\evil`, `C:\evil`, "C:evil", "ok:stream", "NUL", "com1.txt", ".. ", "\u202egpj.exe"}
	p, err := f.Scan(t.Context(), "/srv")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range p.items {
		if it.local != "." && (!filepath.IsLocal(it.local) || strings.ContainsAny(it.local, "\\/:\u202e")) {
			t.Errorf("%q", it.local)
		}
	}
	if len(p.items) != 11 { // the folder, ok, and the odd ones without ".."
		t.Errorf("%d items", len(p.items))
	}
}

func TestDownloadStops(t *testing.T) {
	f, c, _ := start(t)
	put(t, c, "/srv/big", strings.Repeat("x", 4<<20))
	dest := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(dest, []byte("cu"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := f.Scan(t.Context(), "/srv/big")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	err = f.Fetch(ctx, p, dest, func(x Progress) {
		if x.Done > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "cu" {
		t.Fatal("the old file is gone")
	}
	if l, _ := os.ReadDir(filepath.Dir(dest)); len(l) != 1 {
		t.Fatalf("left behind: %v", l)
	}
}

func TestChmod(t *testing.T) {
	f, c, s := start(t)
	put(t, c, "/srv/app/run.sh", "")
	put(t, c, "/srv/app/sub/x", "")
	put(t, c, "/srv/other", "")
	_ = c.Symlink("/srv/other", "/srv/app/link")
	modes := func() string {
		var out []string
		s.modes.Range(func(k, v any) bool { out = append(out, fmt.Sprintf("%s=%o", k, v.(uint32)&0o7777)); return true })
		s.modes.Clear()
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	modes()
	if err := f.Chmod(t.Context(), "/srv/app/run.sh", 0o4755, false); err != nil || modes() != "/srv/app/run.sh=4755" {
		t.Fatal(err)
	}
	if err := f.Chmod(t.Context(), "/srv/app", 0o640, true); err != nil {
		t.Fatal(err)
	}
	if got := modes(); got != "/srv/app/run.sh=640 /srv/app/sub/x=640 /srv/app/sub=750 /srv/app=750" {
		t.Fatal(got)
	}
	for _, p := range []string{"/", "/srv", "srv/app"} {
		if f.Chmod(t.Context(), p, 0o777, true) == nil {
			t.Errorf("%s changed", p)
		}
	}
	if f.Chmod(t.Context(), "/srv/other", 0o10000, false) == nil || modes() != "" {
		t.Error("impossible mode")
	}
}
