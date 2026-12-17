package remote

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"termipug/internal/i18n"
)

const (
	maxItems     = 200_000 // in one download
	filesAtOnce  = 4
	maxLocalName = 200 // characters; Windows allows 255
)

type item struct {
	remote string
	local  string // below the destination
	dir    bool
	size   int64
	mod    time.Time
}

// Plan is what a download will bring.
type Plan struct {
	Dir     bool
	Files   int
	Bytes   int64
	Skipped int // links to directories, devices and the like
	items   []item
}

// Add puts another plan into p, as name in the destination.
func (p *Plan) Add(q Plan, name string) {
	p.Dir = true
	p.Files += q.Files
	p.Bytes += q.Bytes
	p.Skipped += q.Skipped
	for _, it := range q.items {
		it.local = filepath.Join(name, it.local)
		p.items = append(p.items, it)
	}
}

type Progress struct {
	Name      string // the file started last
	Done      int64  // bytes
	Total     int64
	Files     int
	FilesDone int
	Skipped   int
}

// Scan lists p and everything in it. Links to files count as files; links to
// directories are left out, as they could go round in circles.
func (f *FS) Scan(ctx context.Context, p string) (Plan, error) {
	p, err := clean(p)
	if err != nil {
		return Plan{}, err
	}
	fi, err := f.c.Stat(p)
	if err != nil {
		return Plan{}, explain(err, p)
	}
	var plan Plan
	add := func(it item) error {
		if len(plan.items) >= maxItems {
			return errors.New(i18n.T("Thư mục này có quá nhiều file. Hãy nén lại trên VPS rồi tải file nén về."))
		}
		plan.items = append(plan.items, it)
		if !it.dir {
			plan.Files++
			plan.Bytes += it.size
		}
		return nil
	}
	if fi.Mode().IsRegular() {
		err := add(item{remote: p, local: ".", size: fi.Size(), mod: fi.ModTime()})
		return plan, err
	}
	if !fi.IsDir() {
		return Plan{}, errors.New(i18n.T("%s không phải file thường nên không tải về được.", show(p)))
	}
	plan.Dir = true
	var walk func(dir, local string) error
	walk = func(dir, local string) error {
		if err := add(item{remote: dir, local: local, dir: true}); err != nil {
			return err
		}
		list, err := f.readDir(ctx, dir)
		if err != nil {
			return err
		}
		used := map[string]bool{}
		for _, fi := range list {
			sub := path.Join(dir, fi.Name())
			link := fi.Mode()&fs.ModeSymlink != 0
			if link {
				if fi, err = f.c.Stat(sub); err != nil {
					plan.Skipped++
					continue
				}
			}
			switch to := filepath.Join(local, LocalName(path.Base(sub), used)); {
			case fi.IsDir() && !link:
				if err := walk(sub, to); err != nil {
					return err
				}
			case fi.Mode().IsRegular():
				if err := add(item{remote: sub, local: to, size: fi.Size(), mod: fi.ModTime()}); err != nil {
					return err
				}
			default:
				plan.Skipped++
			}
		}
		return nil
	}
	if err := walk(p, "."); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// Fetch brings a plan to dest, which names the file or folder itself. Files get
// their name once they are complete. report is called from several goroutines,
// after every piece.
func (f *FS) Fetch(ctx context.Context, p Plan, dest string, report func(Progress)) error {
	var done, filesDone atomic.Int64
	var name atomic.Value
	name.Store("")
	tell := func() {
		report(Progress{Name: name.Load().(string), Done: done.Load(), Total: p.Bytes, Files: p.Files, FilesDone: int(filesDone.Load()), Skipped: p.Skipped})
	}
	tell()
	var files []item
	for _, it := range p.items {
		if !it.dir {
			files = append(files, it)
		} else if err := os.MkdirAll(filepath.Join(dest, it.local), 0o755); err != nil {
			return here(err)
		}
	}
	err := eachOf(ctx, filesAtOnce, files, func(it item) error {
		name.Store(show(path.Base(it.remote)))
		err := f.fetch(ctx, it, filepath.Join(dest, it.local), func(n int) { done.Add(int64(n)); tell() })
		if err == nil {
			filesDone.Add(1)
			tell()
		}
		return err
	})
	return err
}

type counter struct {
	ctx context.Context
	w   *os.File
	add func(n int)
	err error // of this computer
}

func (c *counter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.w.Write(p)
	c.err = err
	c.add(n)
	return n, err
}

func (f *FS) fetch(ctx context.Context, it item, to string, add func(n int)) error {
	r, err := f.c.Open(it.remote)
	if err != nil {
		return explain(err, it.remote)
	}
	defer r.Close()
	w, err := os.CreateTemp(filepath.Dir(to), tempPrefix+"*")
	if err != nil {
		return here(err)
	}
	defer os.Remove(w.Name()) // nothing is there after the rename
	defer w.Close()
	c := &counter{ctx: ctx, w: w, add: add}
	if _, err := r.WriteTo(c); err != nil {
		if c.err != nil {
			return here(c.err)
		}
		return explain(err, it.remote)
	}
	if err := w.Close(); err != nil {
		return here(err)
	}
	_ = os.Chtimes(w.Name(), it.mod, it.mod)
	if err := os.Rename(w.Name(), to); err != nil {
		return here(err)
	}
	return nil
}

// here is a problem with the files of this computer.
func here(err error) error {
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		err = pe.Err
	case errors.As(err, &le):
		err = le.Err
	}
	return errors.New(i18n.T("Không ghi được file trên máy này: %v", err))
}

// ---- names ----

// odd is true for characters that are not shown or turn the text around, which
// could make a program look like a picture.
func odd(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }

var device = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin\$|conout\$|(com|lpt)[0-9¹²³])\s*(\.|$)`)

// LocalName turns a name of the server into one that Windows accepts and that
// used does not have yet, and adds it there.
func LocalName(name string, used map[string]bool) string {
	name = strings.Map(func(r rune) rune {
		if odd(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(name, "_"))
	name = strings.TrimRight(name, ". ")
	if name == "" || device.MatchString(name) {
		name = "_" + name
	}
	ext := filepath.Ext(name)
	if len(ext) > 20 || ext == name {
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	if r := []rune(base); len(r) > maxLocalName {
		base = string(r[:maxLocalName])
	}
	name = base + ext
	for i := 2; used[strings.ToLower(name)]; i++ {
		name = base + " (" + strconv.Itoa(i) + ")" + ext
	}
	used[strings.ToLower(name)] = true
	return name
}

// FreeName is LocalName for something new in dir, which exists.
func FreeName(dir, name string, used map[string]bool) string {
	for {
		name = LocalName(name, used)
		p := NewPath(dir, name)
		if free := filepath.Base(p); free == name || !used[strings.ToLower(free)] {
			used[strings.ToLower(free)] = true
			return free
		}
	}
}

// NewPath returns dir/name, or dir/name (2) and so on when that exists.
func NewPath(dir, name string) string {
	p := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); err != nil {
			return p
		}
		p = filepath.Join(dir, name+" ("+strconv.Itoa(i)+")")
	}
}

// Kind tells what p is, or what it points to: dir, file or other.
func (f *FS) Kind(p string) (string, error) {
	p, err := clean(p)
	if err != nil {
		return "", err
	}
	fi, err := f.c.Stat(p)
	if err != nil {
		return "", explain(err, p)
	}
	return kindOf(fi), nil
}
