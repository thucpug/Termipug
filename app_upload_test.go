package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/sshx"
)

// shell is a POSIX shell that runs what the app sends, in a home directory.
type shell struct {
	t    *testing.T
	path string
	env  []string
	home string // as Go sees it
	dir  string // as the shell sees it
}

// eachShell runs fn with every shell found here: the sh of Git for Windows
// (bash) and dash, which is sh on Debian and Ubuntu.
func eachShell(t *testing.T, fn func(t *testing.T, sh *shell)) {
	bin := `C:\Program Files\Git\usr\bin`
	if p, err := exec.LookPath("tar"); err == nil && strings.Contains(strings.ToLower(p), `\usr\bin\`) {
		bin = filepath.Dir(p)
	}
	found := false
	for _, name := range []string{"sh", "dash"} {
		path := filepath.Join(bin, name+".exe")
		if _, err := os.Stat(path); err != nil {
			continue
		}
		found = true
		t.Run(name, func(t *testing.T) {
			sh := &shell{t: t, path: path, home: t.TempDir()}
			sh.dir = strings.TrimSpace(sh.run("pwd"))
			sh.env = append(os.Environ(), "PATH="+bin, "HOME="+sh.dir, "MSYS=winsymlinks:sys")
			fn(t, sh)
		})
	}
	if !found {
		t.Skip("no POSIX shell found")
	}
}

func (sh *shell) cmd(script string) *exec.Cmd {
	c := exec.Command(sh.path, "-c", script)
	c.Dir, c.Env = sh.home, sh.env
	return c
}

func (sh *shell) run(script string) string {
	sh.t.Helper()
	out, err := sh.cmd(script).CombinedOutput()
	if err != nil {
		sh.t.Fatalf("%s: %v %s", script, err, out)
	}
	return string(out)
}

// serve runs cmd like sshd does. The shell under test also takes the place of
// the "sh" in it.
func (sh *shell) serve(cmd string, in io.Reader, out io.Writer) uint32 {
	if rest, ok := strings.CutPrefix(cmd, "sh -c "); ok {
		cmd = `"` + filepath.ToSlash(sh.path) + `" -c ` + rest
	}
	c := sh.cmd("echo 'Chào từ .bashrc'; " + cmd)
	stdin, err := c.StdinPipe()
	if err != nil {
		return 255
	}
	c.Stdout, c.Stderr = out, io.Discard
	if err := c.Start(); err != nil {
		return 255
	}
	go func() { _, _ = io.Copy(stdin, in); stdin.Close() }()
	var exit *exec.ExitError
	if err := c.Wait(); errors.As(err, &exit) {
		return uint32(exit.ExitCode())
	}
	return 0
}

// Exec makes the shell an execer without any SSH.
func (sh *shell) Exec(_ context.Context, cmd string, stdin io.Reader) ([]byte, error) {
	var out bytes.Buffer
	if code := sh.serve(cmd, stdin, &out); code != 0 {
		return out.Bytes(), fmt.Errorf("mã %d", code)
	}
	return out.Bytes(), nil
}

func put(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// treeOf reads a whole tree; folders end with a slash.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			m[rel+"/"] = ""
			return nil
		}
		b, err := os.ReadFile(p)
		m[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func sameTree(t *testing.T, got, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if g, ok := got[k]; !ok {
			t.Errorf("missing %q", k)
		} else if g != v {
			t.Errorf("%q differs (%d bytes, want %d)", k, len(g), len(v))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected %q", k)
		}
	}
}

func (r *recorder) waitUpload(t *testing.T, id string) uploadState {
	t.Helper()
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		r.mu.Lock()
		for i, st := range r.ups {
			if st.ID == id && st.State != "running" {
				late := len(r.ups) > i+1 && r.ups[len(r.ups)-1].ID == id
				r.mu.Unlock()
				if late {
					t.Error("events after the last one")
				}
				return st
			}
		}
		r.mu.Unlock()
	}
	t.Fatal("upload never ended")
	return uploadState{}
}

// uploadApp is an app with an open tab on a server that runs sh.
func uploadApp(t *testing.T, sh *shell) (a *App, r *recorder, srv *sshServer, sid string) {
	a, r, srv = openVault(t)
	srv.exec = func(cmd string, ch ssh.Channel) uint32 { return sh.serve(cmd, ch, ch) }
	sid, _ = connected(t, a, r, addHost(t, a, srv, testPass))
	return a, r, srv, sid
}

func TestUpload(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		a, r, _, sid := uploadApp(t, sh)
		big := make([]byte, 3<<20+17)
		_, _ = rand.Read(big)
		src := t.TempDir()
		tree := map[string]string{
			"-rf":                                  "gạch đầu",
			"it's $(touch hacked) `x` ;&.txt":      "nháy",
			"tệp tiếng Việt.txt":                   "xin chào",
			"rỗng":                                 "",
			"!":                                    "than",
			"-n/":                                  "",
			"mu/":                                  "",
			"mu/big.bin":                           string(big),
			"mu/trống/":                            "",
			"mu/.ẩn":                               "\x00\xff\r\n",
			"mu/sâu/":                              "",
			"mu/sâu/a b  c":                        "1",
			"mu/" + strings.Repeat("dài", 40):      strings.Repeat("x", 513),
			"mu/" + strings.Repeat("d", 100) + "/": "",
			"mu/" + strings.Repeat("d", 100) + "/" + strings.Repeat("ê", 90): "long",
		}
		put(t, src, tree)
		var paths []string
		for _, n := range []string{"-rf", "it's $(touch hacked) `x` ;&.txt", "tệp tiếng Việt.txt", "rỗng", "!", "-n", "mu"} {
			paths = append(paths, filepath.Join(src, n))
		}

		p, err := a.PrepareUpload(sid, paths)
		if err != nil {
			t.Fatal(err)
		}
		// The processes here are not children of an sshd, so it has to guess.
		if p.Dir != sh.dir || !p.Guessed || !p.Writable || p.Files != 10 || len(p.Existing) != 0 || p.Existing == nil {
			t.Errorf("plan %+v, home %s", p, sh.dir)
		}
		id, err := a.StartUpload(sid, paths, p.Dir, false)
		if err != nil {
			t.Fatal(err)
		}
		st := r.waitUpload(t, id)
		if st.State != "done" || st.FilesDone != 10 || st.Files != 10 || st.Done != p.Bytes || st.Total != p.Bytes || st.SID != sid {
			t.Fatalf("%+v", st)
		}
		sameTree(t, treeOf(t, sh.home), tree)

		// Again: everything clashes, and nothing may change without overwrite.
		put(t, src, map[string]string{"-rf": "mới", "mu/.ẩn": "mới", "mu/thêm/x": "mới"})
		p, err = a.PrepareUpload(sid, paths)
		if err != nil || len(p.Existing) != len(paths) || p.Existing[0] != "-rf" {
			t.Fatalf("%+v %v", p, err)
		}
		id, _ = a.StartUpload(sid, paths[:1], p.Dir, false)
		if st := r.waitUpload(t, id); st.State != "error" || !strings.Contains(st.Message, "-rf") {
			t.Errorf("clash: %+v", st)
		}
		put(t, sh.home, map[string]string{"mu/chỉ có trên VPS": "giữ"})
		tree["mu/chỉ có trên VPS"] = "giữ"
		sameTree(t, treeOf(t, sh.home), tree)

		id, _ = a.StartUpload(sid, paths, p.Dir, true)
		if st := r.waitUpload(t, id); st.State != "done" {
			t.Fatalf("overwrite: %+v", st)
		}
		tree["-rf"], tree["mu/.ẩn"], tree["mu/thêm/"], tree["mu/thêm/x"] = "mới", "mới", "", "mới"
		sameTree(t, treeOf(t, sh.home), tree)

		// A folder never replaces a file, nor the other way round.
		if err := os.Remove(filepath.Join(sh.home, "mu", "thêm", "x")); err != nil {
			t.Fatal(err)
		}
		put(t, sh.home, map[string]string{"mu/thêm/x/y": "giữ"})
		delete(tree, "mu/thêm/x")
		tree["mu/thêm/x/"], tree["mu/thêm/x/y"] = "", "giữ"
		put(t, src, map[string]string{"-rf": "lần ba"})
		id, _ = a.StartUpload(sid, paths, p.Dir, true)
		if st := r.waitUpload(t, id); st.State != "error" || !strings.Contains(st.Message, "mu/thêm/x") {
			t.Errorf("kind: %+v", st)
		}
		waitClean(t, sh)
		sameTree(t, treeOf(t, sh.home), tree)

		if _, err := a.StartUpload(sid, paths, "relative", true); err == nil {
			t.Error("relative directory accepted")
		}
		id, _ = a.StartUpload(sid, paths, p.Dir+"/không có", true)
		if st := r.waitUpload(t, id); st.State != "error" || !strings.Contains(st.Message, "Không còn thư mục") {
			t.Errorf("no directory: %+v", st)
		}

		list, _ := a.Logs()
		if n := slices.IndexFunc(list, func(l LogView) bool { return l.OK && strings.Contains(l.Result, "10 file (3 MB) vào "+p.Dir) }); n < 0 {
			t.Errorf("not in the logs: %+v", list)
		}
	})
}

// waitClean waits until the hidden directory is gone: after a failure it is
// removed behind the back of the user.
func waitClean(t *testing.T, sh *shell) {
	t.Helper()
	var left []string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if left, _ = filepath.Glob(filepath.Join(sh.home, ".termipug-*")); len(left) == 0 {
			return
		}
	}
	t.Errorf("left behind: %v", left)
}

// A directory name on the server may hold anything.
func TestUploadIntoAwkwardDirectory(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		dir := "-thư mục 'lạ' $(x)"
		put(t, sh.home, map[string]string{dir + "/": ""})
		a, r, _, sid := uploadApp(t, sh)
		src := t.TempDir()
		put(t, src, map[string]string{"a": "1"})
		id, _ := a.StartUpload(sid, []string{filepath.Join(src, "a")}, sh.dir+"/"+dir, false)
		if st := r.waitUpload(t, id); st.State != "done" {
			t.Fatalf("%+v", st)
		}
		sameTree(t, treeOf(t, sh.home), map[string]string{dir + "/": "", dir + "/a": "1"})
	})
}

// slowly lets a command read only a little, then calls then and goes on.
type slowly struct {
	io.Reader
	left int
	then func()
}

func (s *slowly) Read(p []byte) (int, error) {
	if s.left <= 0 && s.then != nil {
		s.then()
		s.then = nil
	}
	n, err := s.Reader.Read(p)
	s.left -= n
	return n, err
}

func TestUploadInterrupted(t *testing.T) {
	src := t.TempDir()
	put(t, src, map[string]string{"mu/a": strings.Repeat("a", 1<<20), "mu/b": strings.Repeat("b", 30<<20), "mu/c": "c"})
	paths := []string{filepath.Join(src, "mu")}
	old := map[string]string{"mu/": "", "mu/a": "cũ"}
	for name, cut := range map[string]func(a *App, srv *sshServer, sid, id string){
		"cancel": func(a *App, _ *sshServer, _, id string) { a.CancelUpload("khác"); a.CancelUpload(id) },
		"lost":   func(_ *App, srv *sshServer, _, _ string) { srv.drop() },
		"close":  func(a *App, _ *sshServer, sid, _ string) { _ = a.CloseSession(sid) },
		"lock":   func(a *App, _ *sshServer, _, _ string) { _ = a.Lock() },
	} {
		t.Run(name, func(t *testing.T) {
			eachShell(t, func(t *testing.T, sh *shell) {
				put(t, sh.home, old)
				a, r, srv, sid := uploadApp(t, sh)
				halfway := make(chan struct{})
				resume := make(chan struct{})
				srv.exec = func(cmd string, ch ssh.Channel) uint32 {
					in := &slowly{Reader: ch, left: 2 << 20, then: func() { close(halfway); <-resume }}
					return sh.serve(cmd, in, ch)
				}
				id, err := a.StartUpload(sid, paths, sh.dir, true)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := a.StartUpload(sid, paths, sh.dir, true); err == nil {
					t.Error("two uploads at once")
				}
				<-halfway
				cut(a, srv, sid, id)
				close(resume)
				st := r.waitUpload(t, id)
				want := "cancelled"
				if name == "lost" {
					want = "error"
					if !strings.Contains(st.Message, "Mất kết nối") {
						t.Errorf("message %q", st.Message)
					}
				}
				if st.State != want || st.Done >= st.Total {
					t.Errorf("%+v", st)
				}
				waitClean(t, sh)
				sameTree(t, treeOf(t, sh.home), old)
				if name == "cancel" { // the tab works as before
					srv.exec = func(cmd string, ch ssh.Channel) uint32 { return sh.serve(cmd, ch, ch) }
					id, err := a.StartUpload(sid, paths, sh.dir, true)
					if err != nil {
						t.Fatal(err)
					}
					if st := r.waitUpload(t, id); st.State != "done" {
						t.Errorf("%+v", st)
					}
				}
				if name == "lost" {
					if _, err := a.PrepareUpload(sid, paths); err == nil {
						t.Error("prepared without a connection")
					}
				}
			})
		})
	}
}

// Cut exactly between two entries, tar sees nothing wrong.
func TestTruncatedStreamIsNotAccepted(t *testing.T) {
	src := t.TempDir()
	put(t, src, map[string]string{"x/a": strings.Repeat("a", 512), "x/b": "b"})
	tr, err := scanTree(context.Background(), []string{filepath.Join(src, "x")})
	if err != nil {
		t.Fatal(err)
	}
	eachShell(t, func(t *testing.T, sh *shell) {
		tf := &transfer{u: &upload{id: "0123456789abcdef"}, sess: sh, dir: sh.dir, names: []string{"x"}}
		var whole bytes.Buffer
		if err := tf.pack(&whole, tr, 0o777); err != nil {
			t.Fatal(err)
		}
		for blocks := range 5 { // x/, x/a header, x/a, x/b header
			if _, err := runScript(context.Background(), sh, tf.script(beginScript), nil); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(context.Background(), sh, tf.script(receiveScript), bytes.NewReader(whole.Bytes()[:blocks*512])); err == nil {
				t.Errorf("accepted after %d blocks", blocks)
			}
			sameTree(t, treeOf(t, sh.home), map[string]string{})
		}
	})
}

func TestUploadLocalProblems(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		a, r, _, sid := uploadApp(t, sh)
		src := t.TempDir()
		put(t, src, map[string]string{"mu/a": "a", "ngoài/secret": "s", "khác/mu": "x"})
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(src, "mu", "nối"), filepath.Join(src, "ngoài")).CombinedOutput(); err != nil {
			t.Fatalf("junction: %v %s", err, out)
		}
		mu := filepath.Join(src, "mu")
		id, _ := a.StartUpload(sid, []string{mu}, sh.dir, false)
		if st := r.waitUpload(t, id); st.State != "done" || !strings.Contains(st.Message, "1 liên kết") {
			t.Errorf("%+v", st)
		}
		sameTree(t, treeOf(t, sh.home), map[string]string{"mu/": "", "mu/a": "a"})

		for _, bad := range [][]string{nil, {`C:\`}, {"a.txt"}, {mu, filepath.Join(src, "khác", "mu")}, {filepath.Join(src, "không có")}, {mu + `\..`}} {
			if p, err := a.PrepareUpload(sid, bad); err == nil {
				t.Errorf("%q: %+v", bad, p)
			}
		}
		if _, err := a.PrepareUpload("không có", []string{mu}); err == nil {
			t.Error("unknown session")
		}

		// Gone since it was listed.
		tr, _ := scanTree(context.Background(), []string{mu})
		if err := os.Remove(filepath.Join(mu, "a")); err != nil {
			t.Fatal(err)
		}
		tf := &transfer{u: &upload{}}
		if err := tf.pack(io.Discard, tr, 0o777); err == nil || !strings.Contains(err.Error(), "Không còn thấy") {
			t.Errorf("gone: %v", err)
		}
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// Files that change while they are read: growing is fine, shrinking is not.
func TestPackChangingFile(t *testing.T) {
	src := t.TempDir()
	const size = 4 << 20
	for name, change := range map[string]func(p string) error{
		"grow": func(p string) error {
			f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			if err == nil {
				_, err = f.WriteString("thêm")
				f.Close()
			}
			return err
		},
		"shrink": func(p string) error { return os.Truncate(p, size/2) },
	} {
		p := filepath.Join(src, name)
		put(t, src, map[string]string{name: strings.Repeat("x", size)})
		tr, err := scanTree(context.Background(), []string{p})
		if err != nil {
			t.Fatal(err)
		}
		sent := 0
		changed := false
		err = (&transfer{u: &upload{}}).pack(writerFunc(func(b []byte) (int, error) {
			if sent += len(b); sent > size/4 && !changed {
				changed = true
				if err := change(p); err != nil {
					t.Error(err)
				}
			}
			return len(b), nil
		}), tr, 0o777)
		if (name == "shrink") != (err != nil) {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && !strings.Contains(err.Error(), "bị thay đổi") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// fakeProc writes a /proc. Each line: pid|comm|ppid|tty|tpgid|cwd.
func fakeProc(sh *shell, root string, procs ...string) {
	links := "cd " + shq(root)
	for _, p := range procs {
		f := strings.Split(p, "|")
		stat := fmt.Sprintf("%s (%s) S %s %s %s %s %s 4194304 1 2 3\n", f[0], f[1], f[2], f[0], f[0], f[3], f[4])
		put(sh.t, sh.home, map[string]string{root + "/" + f[0] + "/stat": stat})
		if f[5] != "" {
			links += " && ln -s " + shq(f[5]) + " " + f[0] + "/cwd"
		}
	}
	sh.run(links)
}

func TestFindTarget(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		awkward := "gam'e (1) mới \n"
		put(t, sh.home, map[string]string{"shell/": "", "other/": ""})
		sh.run("mkdir " + shq(awkward) + " && cd " + shq(awkward) + " && : >a && : >'-b c'")
		at := func(n string) string { return sh.dir + "/" + n }
		// 9000100 is sshd itself; 9000200 and 9000300 are connections, this one is 9000200.
		base := []string{
			"1|init|0|0|-1|",
			"9000100|sshd|1|0|-1|",
			"9000200|sshd-session|9000100|0|-1|",
			"9000300|sshd-session|9000100|0|-1|",
			"9000310|bash|9000300|34817|9000310|" + at("other"),
			"9000250|sh|9000200|0|-1|" + at("other"), // this script
		}
		for _, c := range []struct {
			name    string
			procs   []string
			ppid    string
			dir     string
			guessed bool
		}{
			{"shell", []string{"9000210|bash|9000200|34816|9000210|" + at("shell")}, "9000200", at("shell"), false},
			{"odd comm", []string{"9000210|a) S 1 (b|9000200|34816|9000210|" + at("shell")}, "9000200", at("shell"), false},
			{"newline in comm", []string{"9000210|x) S 9\n 9 9 (|9000200|34816|9000210|" + at("shell")}, "9000200", at("shell"), false},
			{"program in front", []string{"9000210|bash|9000200|34816|9000220|" + at("shell"), "9000220|su) -|9000210|34816|9000220|" + at(awkward)}, "9000200", at(awkward), false},
			{"program gone", []string{"9000210|bash|9000200|34816|9000999|" + at("shell")}, "9000200", at("shell"), false},
			{"program of another user", []string{"9000210|bash|9000200|34816|9000220|" + at("shell"), "9000220|bash|9000210|34816|9000220|"}, "9000200", at("shell"), true},
			{"tmux", []string{"9000210|bash|9000200|34816|9000220|" + at("shell"), "9000220|tmux: client|9000210|34816|9000220|" + at("other")}, "9000200", at("other"), true},
			{"login shell in between", []string{"9000210|bash|9000200|34816|9000210|" + at("shell"), "9000240|dash|9000200|0|-1|" + at("other")}, "9000240", at("shell"), false},
			{"directory deleted", []string{"9000210|bash|9000200|34816|9000210|" + at("mất") + " (deleted)"}, "9000200", sh.dir, true},
			{"no shell here", nil, "9000200", sh.dir, true},
			{"started by init", nil, "1", sh.dir, true},
		} {
			t.Run(c.name, func(t *testing.T) {
				root := strings.ReplaceAll(c.name, " ", "_") + ".proc"
				fakeProc(sh, root, append(slices.Clone(base), c.procs...)...)
				p, err := findTarget(context.Background(), sh, []string{"a", "x", "-b c"}, at(root), c.ppid)
				if err != nil {
					t.Fatal(err)
				}
				if p.Dir != c.dir || p.Guessed != c.guessed || !p.Writable {
					t.Errorf("%+v", p)
				}
				if c.dir == at(awkward) && !slices.Equal(p.Existing, []string{"a", "-b c"}) {
					t.Errorf("existing %q", p.Existing)
				}
			})
		}
		p, err := findTarget(context.Background(), sh, []string{"a"}, at("không có proc"), "$PPID")
		if err != nil || p.Dir != sh.dir || !p.Guessed {
			t.Errorf("without /proc: %+v %v", p, err)
		}
	})
}

// What servers say becomes something the user can act on.
func TestScriptErrors(t *testing.T) {
	for out, want := range map[string]string{
		outputMark + "tar: f/x: Cannot write: No space left on device\ntar: Exiting": "hết dung lượng",
		outputMark + "mv: cannot move 'a' to 'b': Permission denied":                 "không có quyền ghi",
		outputMark + "sh: 12: tar: not found":                                        "gói tar",
		outputMark + "x\x00!denied\x00/etc\x00":                                      "ghi vào /etc",
		outputMark + "lạ \x1b[31mhoắc":                                               "lạ [31mhoắc",
		"This account is currently not available.":                                   "mã 1",
	} {
		_, err := runScript(context.Background(), canned{out, errors.New("mã 1")}, "", nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", out, err)
		}
	}
	if _, err := runScript(context.Background(), canned{"menu", nil}, "", nil); err == nil || !strings.Contains(err.Error(), "không cho chạy lệnh") {
		t.Errorf("forced command: %v", err)
	}
	if _, err := runScript(context.Background(), canned{outputMark, sshx.ErrUnreachable}, "", nil); err != errLost {
		t.Errorf("lost: %v", err)
	}
	if free, ok := freeSpace("Filesystem 1024-blocks Used Available Capacity Mounted on\n//nas/my share 100 40 60 40% /mnt/a 5% b\n"); !ok || free != 60<<10 {
		t.Errorf("free %d %v", free, ok)
	}
	for n, want := range map[int64]string{0: "0 byte", 1023: "1023 byte", 1536: "1,5 KB", 3 << 20: "3 MB", 1023 << 20: "1 GB"} {
		if got := fmtBytes(n); got != want {
			t.Errorf("fmtBytes(%d) = %q", n, got)
		}
	}
}

type canned struct {
	out string
	err error
}

func (c canned) Exec(context.Context, string, io.Reader) ([]byte, error) { return []byte(c.out), c.err }
