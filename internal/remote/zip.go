package remote

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"termipug/internal/i18n"
)

// ErrCutOff means that the archive ended too early. Why is for the command that
// made it to tell.
var ErrCutOff = i18n.Error("VPS gửi dữ liệu chưa đủ nên chưa tạo được file zip. Hãy thử lại.")

// Real returns the path without links in it.
func (f *FS) Real(p string) (string, error) {
	p, err := clean(p)
	if err != nil {
		return "", err
	}
	real, err := f.c.RealPath(p)
	if err != nil {
		return "", explain(err, p)
	}
	return clean(real)
}

// zipNames turns paths in the archive into names in the zip that Windows
// accepts, the same one each time.
type zipNames struct {
	names map[string]string          // by path on the server
	used  map[string]map[string]bool // by directory in the zip
}

func (z *zipNames) local(p string) string {
	if p == "." {
		return ""
	}
	if n, ok := z.names[p]; ok {
		return n
	}
	dir := z.local(path.Dir(p))
	if z.used[dir] == nil {
		z.used[dir] = map[string]bool{}
	}
	n := path.Join(dir, LocalName(path.Base(p), z.used[dir]))
	z.names[p] = n
	return n
}

// Zip makes the zip file dest out of r, a gzipped tar of files and directories in
// dir, which has no links in its path. roots has their names there, as "./name" in
// the tar, and those they get in the zip. The tar has only the targets of links; files they lead to are fetched one by one, links to directories are
// left out. dest gets its name once it is complete, so done has to say whether r
// came from a command that did its work.
func (f *FS) Zip(ctx context.Context, r io.Reader, dir string, roots map[string]string, dest string, done func() error, report func(Progress)) error {
	out, err := os.CreateTemp(filepath.Dir(dest), tempPrefix+"*")
	if err != nil {
		return here(err)
	}
	defer os.Remove(out.Name()) // nothing is there after the rename
	defer out.Close()
	local := &localWriter{w: out}
	zw := zip.NewWriter(local)

	names := &zipNames{names: maps.Clone(roots), used: map[string]map[string]bool{}}
	var p Progress
	add := func(from string, mod time.Time, r io.Reader) error {
		to := names.local(from)
		p.Name = show(path.Base(from))
		report(p)
		w, err := zw.CreateHeader(&zip.FileHeader{Name: to, Method: zip.Deflate, Modified: mod})
		if err != nil {
			return err
		}
		_, err = io.Copy(&zipCounter{ctx, w, func(n int) { p.Done += int64(n); report(p) }}, r)
		if err == nil {
			p.Files++
			p.FilesDone++
			report(p)
		}
		return err
	}

	var links []string
	err = untar(r, func(h *tar.Header, r io.Reader) error {
		from := path.Clean("/" + h.Name)[1:]
		if top, _, _ := strings.Cut(from, "/"); roots[top] == "" {
			return nil // not asked for
		}
		switch h.Typeflag {
		case tar.TypeDir:
			_, err := zw.CreateHeader(&zip.FileHeader{Name: names.local(from) + "/", Modified: h.ModTime})
			return err
		case tar.TypeReg:
			return add(from, h.ModTime, r)
		case tar.TypeSymlink, tar.TypeLink:
			links = append(links, from)
		default:
			p.Skipped++
		}
		return nil
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if local.err != nil {
		return here(local.err)
	}
	if bad := done(); bad != nil {
		return bad
	}
	if err != nil {
		return ErrCutOff
	}

	for _, from := range links {
		at := path.Join(dir, from)
		fi, err := f.c.Stat(at)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) {
			return explain(err, at)
		}
		if err != nil || !fi.Mode().IsRegular() {
			p.Skipped++
			continue
		}
		src, err := f.c.Open(at)
		if err != nil {
			p.Skipped++
			continue
		}
		err = add(from, fi.ModTime(), src)
		src.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if local.err != nil {
			return here(local.err)
		}
		if err != nil {
			return explain(err, at)
		}
	}
	report(p)
	if err := zw.Close(); err != nil {
		return here(err)
	}
	if err := out.Close(); err != nil {
		return here(err)
	}
	if err := os.Rename(out.Name(), dest); err != nil {
		return here(err)
	}
	return nil
}

func untar(r io.Reader, each func(*tar.Header, io.Reader) error) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, gz) // up to the checksum
			return err
		}
		if err != nil {
			return err
		}
		if err := each(h, tr); err != nil {
			return err
		}
	}
}

// localWriter remembers an error of this computer, to tell it from others.
type localWriter struct {
	w   io.Writer
	err error
}

func (l *localWriter) Write(p []byte) (int, error) {
	n, err := l.w.Write(p)
	if err != nil {
		l.err = err
	}
	return n, err
}

type zipCounter struct {
	ctx context.Context
	w   io.Writer
	add func(n int)
}

func (c *zipCounter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.w.Write(p)
	c.add(n)
	return n, err
}
