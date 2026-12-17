package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type packed struct{ name, text, link string }

func tarGz(t *testing.T, file string, items ...packed) {
	t.Helper()
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	for _, it := range items {
		h := &tar.Header{Format: tar.FormatGNU, Name: it.name, Mode: 0o644, Size: int64(len(it.text)), Typeflag: tar.TypeReg}
		if it.link != "" {
			h.Typeflag, h.Linkname = tar.TypeSymlink, it.link
		}
		if strings.HasSuffix(it.name, "/") {
			h.Typeflag, h.Mode = tar.TypeDir, 0o755
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(it.text))
	}
}

func zipFile(t *testing.T, file string, items ...packed) {
	t.Helper()
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	defer w.Close()
	for _, it := range items {
		x, err := w.Create(it.name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = x.Write([]byte(it.text))
	}
}

func TestExtract(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		a, _, _, sid := realFiles(t, sh)
		at := func(p string) string { return filepath.Join(sh.home, filepath.FromSlash(p)) }
		read := func(p string) string { b, _ := os.ReadFile(at(p)); return string(b) }
		tidy := func() {
			t.Helper()
			l, _ := os.ReadDir(at("w"))
			for _, e := range l {
				if strings.HasPrefix(e.Name(), ".termipug") {
					t.Errorf("left behind: %s", e.Name())
				}
			}
		}
		put(t, sh.home, map[string]string{"w/": "", "etc/passwd": "quan trong", "w/conf/keep": "giu", "w/conf/a": "cu", "w/a1.zip": "khong phai zip"})

		// A folder of its own; the name has what unzip would take for a pattern.
		zipFile(t, at("w/it's [1] -x.zip"), packed{name: "a.txt", text: "1"}, packed{name: "b/c.txt", text: "2"})
		name, err := a.Extract(sid, sh.dir+"/w/it's [1] -x.zip", false)
		if err != nil || name != "it's [1] -x" || read("w/it's [1] -x/a.txt") != "1" || read("w/it's [1] -x/b/c.txt") != "2" {
			t.Fatal(name, err)
		}
		// Again: another folder, nothing is replaced.
		if name, err := a.Extract(sid, sh.dir+"/w/it's [1] -x.zip", false); err != nil || name != "it's [1] -x (2)" || read("w/"+name+"/a.txt") != "1" {
			t.Fatal(name, err)
		}
		zipFile(t, at("w/a[1].zip"), packed{name: "x", text: "dung"})
		if _, err := a.Extract(sid, sh.dir+"/w/a[1].zip", false); err != nil || read("w/a[1]/x") != "dung" {
			t.Fatal(err)
		}

		// A single folder inside does not give app/app.
		tarGz(t, at("w/app.tar.gz"), packed{name: "app-1.2/"}, packed{name: "app-1.2/run", text: "r"}, packed{name: "app-1.2/.env", text: "e"})
		if name, err := a.Extract(sid, sh.dir+"/w/app.tar.gz", false); err != nil || name != "app" || read("w/app/run") != "r" || read("w/app/.env") != "e" {
			t.Fatal(name, err)
		}

		// Right here: folders are merged, files replaced.
		tarGz(t, at("w/new.TGZ"), packed{name: "./"}, packed{name: "./conf/"}, packed{name: "./conf/a", text: "moi"}, packed{name: "./.hidden", text: "h"}, packed{name: "./-n", text: "n"})
		if name, err := a.Extract(sid, sh.dir+"/w/new.TGZ", true); err != nil || name != "" || read("w/conf/a") != "moi" || read("w/conf/keep") != "giu" || read("w/.hidden") != "h" || read("w/-n") != "n" {
			t.Fatal(name, err)
		}
		tidy()

		// A link in the archive with the name of a folder that is there: what it
		// points to must stay where it is.
		tarGz(t, at("w/evil.tar.gz"), packed{name: "conf", link: "../../../etc"})
		if _, err := a.Extract(sid, sh.dir+"/w/evil.tar.gz", true); err == nil {
			t.Error("took the place of a folder")
		}
		if read("etc/passwd") != "quan trong" || read("w/conf/keep") != "giu" {
			t.Fatal("followed a link out of the archive")
		}

		// Broken ones change nothing.
		zipFile(t, at("w/half.zip"), packed{name: "conf/a", text: strings.Repeat("x", 9000)})
		b, _ := os.ReadFile(at("w/half.zip"))
		put(t, sh.home, map[string]string{"w/half.zip": string(b[:len(b)/2]), "w/bad.tar.gz": "khong phai gzip"})
		for _, n := range []string{"half.zip", "bad.tar.gz", "khong-co.zip", "a1.txt"} {
			if _, err := a.Extract(sid, sh.dir+"/w/"+n, true); err == nil {
				t.Errorf("%s: no error", n)
			}
		}
		if read("w/conf/a") != "moi" {
			t.Error("a broken archive replaced a file")
		}
		tidy()
	})
}

func TestArchiveNames(t *testing.T) {
	for name, want := range map[string]string{"a.zip": "a", "A.TAR.GZ": "A", "x.y.tgz": "x.y", "b.tar": "b", ".zip": "", "a.gz": "", "zip": "", "a.zip.txt": ""} {
		if got, _ := archiveOf(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestSeveralAtOnce(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		a, r, _, sid := realFiles(t, sh)
		put(t, sh.home, map[string]string{"w/a": "1", "w/B/x": "2", "w/B/y": "3", "w/no": "4", "w/it's": "5"})
		dir := t.TempDir()
		put(t, dir, map[string]string{"a": "cua toi"})
		a.ask.folder = func(string) (string, error) { return dir, nil }
		a.ask.save = func(_, name string) (string, error) { return filepath.Join(dir, name), nil }
		w := sh.dir + "/w/"
		list := []string{w + "a", w + "B", w + "it's"}

		id, err := a.Download(sid, list)
		if err != nil {
			t.Fatal(err)
		}
		if st := r.waitDownload(t, id); st.State != "done" || st.Files != 4 {
			t.Fatalf("%+v", st)
		}
		for n, want := range map[string]string{"a": "cua toi", "a (2)": "1", "B/x": "2", "B/y": "3", "it's": "5"} {
			if b, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(n))); string(b) != want {
				t.Errorf("%s: %q", n, b)
			}
		}
		eventually(t, "the next one may start", func() bool { ls, _, _ := a.session(sid); ls.mu.Lock(); defer ls.mu.Unlock(); return ls.download == nil })

		if id, err = a.DownloadZip(sid, list); err != nil {
			t.Fatal(err)
		}
		if st := r.waitDownload(t, id); st.State != "done" || st.Name != "w.zip" {
			t.Fatalf("%+v", st)
		}
		got := unzipped(t, filepath.Join(dir, "w.zip"))
		if len(got) != 5 || got["a"] != "1" || got["B/x"] != "2" || got["it's"] != "5" {
			t.Errorf("%q", got)
		}

		if err := a.DeleteFiles(sid, list); err != nil {
			t.Fatal(err)
		}
		if l, _ := os.ReadDir(filepath.Join(sh.home, "w")); len(l) != 1 {
			t.Errorf("%v", l)
		}
		if _, err := a.Download(sid, nil); err == nil {
			t.Error("nothing was downloaded")
		}
		if _, err := a.DownloadZip(sid, nil); err == nil {
			t.Error("nothing was zipped")
		}
	})
}
