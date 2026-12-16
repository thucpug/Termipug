package main

import (
	"context"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"termipug/internal/i18n"
	"termipug/internal/sshx"
)

// The footer of a terminal shows how busy its VPS is. The frontend asks every
// few seconds; each call runs one short read-only command on the open
// connection. CPU use is the difference between two calls, so the previous
// reading is kept for the connection, and a new connection starts afresh.

// VpsStats is what SessionStats returns. OK is false for a server that cannot
// give the numbers: the frontend stops asking for this connection.
type VpsStats struct {
	OK        bool      `json:"ok"`
	CPU       float64   `json:"cpu"` // percent, -1 until known
	Cores     int       `json:"cores"`
	Load1     float64   `json:"load1"`
	MemUsed   int64     `json:"memUsed"` // bytes
	MemTotal  int64     `json:"memTotal"`
	SwapUsed  int64     `json:"swapUsed"`
	SwapTotal int64     `json:"swapTotal"`
	Disks     []VpsDisk `json:"disks"` // "/" first, then the fullest
}

type VpsDisk struct {
	Mount string `json:"mount"`
	Used  int64  `json:"used"`  // bytes
	Total int64  `json:"total"` // used + available to users, as df counts its percentage
}

var statsTimeout = 5 * time.Second

const (
	statsMaxFails = 3                // in a row, then the connection is given up
	cpuMaxGap     = 30 * time.Second // an older reading would give a long average
	maxKB         = 1 << 43          // 8 PiB: bytes stay exact in JavaScript
	maxDisks      = 16
	statsMark     = "termipug-stats-1"
)

// statsCommand works with sh being dash, bash or busybox, whatever the login
// shell is: one line, no ! and no newline inside the quotes, for csh. df -l
// leaves network filesystems alone, so a dead NFS server cannot make it hang;
// busybox does not know -l and gets just /.
var statsCommand = `sh -c '` + strings.Join([]string{
	"LC_ALL=C", "export LC_ALL",
	"echo " + statsMark,
	`if [ ! -r /proc/stat ] || [ ! -r /proc/meminfo ]; then echo @none; exit 0; fi`,
	"echo @stat", "head -n 1 /proc/stat", `grep -c "^cpu[0-9]" /proc/stat`,
	"echo @mem", "cat /proc/meminfo",
	"echo @load", "cat /proc/loadavg 2>/dev/null",
	"echo @df",
	`d=$(df -P -k -l 2>/dev/null)`,
	`[ -n "$d" ] || d=$(df -P -k / 2>/dev/null)`,
	`[ -n "$d" ] || d=$(df -k / 2>/dev/null)`,
	`printf "%s\n" "$d"`,
	"echo @end",
}, "; ") + `'`

var errStatsGarbled = i18n.Error("VPS trả lời không đúng.")

// statsState belongs to one connection attempt.
type statsState struct {
	mu      sync.Mutex
	running bool
	dead    bool // the server cannot give the numbers
	fails   int  // in a row
	prev    cpuSample
	prevAt  time.Time
	last    VpsStats
}

// statsStates maps an *attempt to its *statsState until the attempt ends.
var statsStates sync.Map

func statsOf(at *attempt) *statsState {
	if v, ok := statsStates.Load(at); ok {
		return v.(*statsState)
	}
	v, loaded := statsStates.LoadOrStore(at, &statsState{})
	if !loaded {
		context.AfterFunc(at.ctx, func() { statsStates.Delete(at) })
	}
	return v.(*statsState)
}

// SessionStats reads CPU, memory and disk use of the VPS of a tab. A call while
// another one for the same connection runs returns the last numbers at once.
func (a *App) SessionStats(sid string) (VpsStats, error) {
	ls, at, err := a.session(sid)
	if err != nil {
		return VpsStats{}, err
	}
	if at == nil || at.ctx.Err() != nil {
		return VpsStats{}, nil
	}
	ls.mu.Lock()
	term, started := at.sess, at.started
	ls.mu.Unlock()
	if started == 0 { // not open yet: nothing to say
		return VpsStats{OK: true, CPU: -1, Disks: []VpsDisk{}}, nil
	}
	ex, ok := term.(execer)
	if !ok { // not SSH
		return VpsStats{}, nil
	}
	st := statsOf(at)
	st.mu.Lock()
	switch {
	case st.dead:
		st.mu.Unlock()
		return VpsStats{}, nil
	case st.running:
		last := st.last
		st.mu.Unlock()
		if !last.OK {
			last = VpsStats{OK: true, CPU: -1}
		}
		last.Disks = slices.Clone(last.Disks)
		if last.Disks == nil {
			last.Disks = []VpsDisk{}
		}
		return last, nil
	}
	st.running = true
	st.mu.Unlock()

	ctx, cancel := context.WithTimeout(at.ctx, statsTimeout)
	out, err := ex.Exec(ctx, statsCommand, nil)
	cancel()
	r, verdict := readStats(out, err)

	st.mu.Lock()
	defer st.mu.Unlock()
	st.running = false
	if at.ctx.Err() != nil {
		return VpsStats{}, nil
	}
	switch verdict {
	case statsUnsupported:
		st.dead = true
		return VpsStats{}, nil
	case statsFailed:
		st.fails++
		if st.fails >= statsMaxFails {
			st.dead = true
			return VpsStats{}, nil
		}
		if err == nil {
			err = errStatsGarbled
		}
		return VpsStats{}, err
	}
	st.fails = 0
	v := r.stats
	v.OK, v.CPU = true, -1
	if r.cpu.ok {
		now := time.Now()
		if !st.prevAt.IsZero() && now.Sub(st.prevAt) <= cpuMaxGap {
			v.CPU = cpuPercent(st.prev, r.cpu)
		}
		st.prev, st.prevAt = r.cpu, now
	}
	st.last = v
	v.Disks = slices.Clone(v.Disks)
	return v, nil
}

// ---- reading the output ----

type statsVerdict int

const (
	statsGood statsVerdict = iota
	statsFailed
	statsUnsupported
)

type cpuSample struct {
	total, idle uint64 // jiffies; idle includes iowait
	ok          bool
}

type rawStats struct {
	stats VpsStats // without OK and CPU
	cpu   cpuSample
}

// readStats makes sense of what statsCommand printed. Everything in it is
// untrusted: numbers are bounded and nonsense is dropped.
func readStats(out []byte, err error) (rawStats, statsVerdict) {
	var r rawStats
	r.stats.Disks = []VpsDisk{}
	text := strings.ReplaceAll(string(out), "\r\n", "\n")
	_, body, marked := strings.Cut(text, statsMark+"\n")
	switch {
	case err != nil && (errors.Is(err, sshx.ErrUnreachable) || errors.Is(err, sshx.ErrTimeout) || errors.Is(err, context.Canceled)):
		return r, statsFailed
	case !marked:
		// exec refused, a restricted shell or a menu instead of a shell
		return r, statsUnsupported
	case err != nil:
		return r, statsFailed
	}
	sections := map[string][]string{}
	cur := ""
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(line, "@") && !strings.ContainsRune(line, ' ') {
			cur = line
			if _, seen := sections[cur]; !seen {
				sections[cur] = []string{}
			}
			continue
		}
		if cur != "" && len(sections[cur]) < 4096 {
			sections[cur] = append(sections[cur], line)
		}
	}
	if _, none := sections["@none"]; none {
		return r, statsUnsupported
	}
	r.cpu, r.stats.Cores = parseCPU(sections["@stat"])
	r.stats.MemUsed, r.stats.MemTotal, r.stats.SwapUsed, r.stats.SwapTotal = parseMeminfo(sections["@mem"])
	r.stats.Load1 = parseLoad(sections["@load"])
	r.stats.Disks = parseDF(sections["@df"])
	if !r.cpu.ok && r.stats.MemTotal == 0 && len(r.stats.Disks) == 0 {
		return r, statsFailed
	}
	return r, statsGood
}

// parseCPU reads the first line of /proc/stat and the count of cpuN lines.
func parseCPU(lines []string) (cpuSample, int) {
	var s cpuSample
	cores := 0
	if len(lines) == 0 {
		return s, 0
	}
	if f := strings.Fields(lines[0]); len(f) >= 5 && f[0] == "cpu" {
		// user nice system idle iowait irq softirq steal; guest is inside user
		var v [8]uint64
		n := 0
		ok := true
		for i, x := range f[1:min(len(f), 9)] {
			u, err := strconv.ParseUint(x, 10, 64)
			if err != nil || u > 1<<56 {
				ok = false
				break
			}
			v[i], n = u, i+1
		}
		if ok && n >= 4 {
			for _, x := range v[:n] {
				s.total += x
			}
			s.idle = v[3] + v[4] // v[4] is 0 on kernels without iowait
			s.ok = s.total > 0
		}
	}
	if len(lines) > 1 {
		if n, err := strconv.Atoi(strings.TrimSpace(lines[1])); err == nil && n > 0 && n <= 1<<16 {
			cores = n
		}
	}
	return s, cores
}

// cpuPercent is the busy share between two readings, -1 when it makes no sense
// (counters that went back, garbage).
func cpuPercent(prev, cur cpuSample) float64 {
	if !prev.ok || !cur.ok || cur.total <= prev.total || cur.idle < prev.idle {
		return -1
	}
	dt, di := cur.total-prev.total, cur.idle-prev.idle
	if di > dt {
		return -1
	}
	p := float64(dt-di) / float64(dt) * 100
	return math.Round(min(max(p, 0), 100)*10) / 10
}

// parseMeminfo gives bytes. Used memory is what cannot be had back: MemTotal -
// MemAvailable, or on old kernels (CentOS 6) without it, minus free, buffers
// and cache as free(1) used to count.
func parseMeminfo(lines []string) (used, total, swapUsed, swapTotal int64) {
	kb := map[string]int64{}
	for _, l := range lines {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 || len(f) > 2 || len(f) == 2 && f[1] != "kB" {
			continue
		}
		n, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil || n < 0 || n > maxKB {
			kb[k] = -1 // known to be wrong
			continue
		}
		if _, seen := kb[k]; !seen {
			kb[k] = n
		}
	}
	get := func(k string) (int64, bool) {
		n, ok := kb[k]
		return n, ok && n >= 0
	}
	if t, ok := get("MemTotal"); ok && t > 0 {
		var free int64 = -1
		if avail, ok := get("MemAvailable"); ok {
			free = avail
		} else if f, ok := get("MemFree"); ok {
			b, _ := get("Buffers")
			c, _ := get("Cached")
			sr, _ := get("SReclaimable")
			free = f + b + c + sr
		}
		if free >= 0 {
			total, used = t*1024, min(max(t-free, 0), t)*1024
		}
	}
	if t, ok := get("SwapTotal"); ok && t > 0 {
		if f, ok := get("SwapFree"); ok {
			swapTotal, swapUsed = t*1024, min(max(t-f, 0), t)*1024
		}
	}
	return used, total, swapUsed, swapTotal
}

func parseLoad(lines []string) float64 {
	if len(lines) == 0 {
		return 0
	}
	f := strings.Fields(lines[0])
	if len(f) == 0 {
		return 0
	}
	x, err := strconv.ParseFloat(f[0], 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
		return 0
	}
	return math.Round(min(x, 1e6)*100) / 100
}

// Filesystems that are not a disk of the VPS.
var virtualFS = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "udev": true, "overlay": true, "overlayfs": true, "aufs": true,
	"squashfs": true, "efivarfs": true, "none": true, "shm": true, "run": true, "rootfs": true,
	"proc": true, "sysfs": true, "devpts": true, "cgroup": true, "cgroup2": true, "mqueue": true,
	"ramfs": true, "lxcfs": true, "nsfs": true, "securityfs": true, "pstore": true, "bpf": true,
	"tracefs": true, "debugfs": true, "configfs": true, "hugetlbfs": true, "fusectl": true,
	"binfmt_misc": true, "autofs": true, "snapfuse": true, "gvfsd-fuse": true, "portal": true,
}

var virtualMounts = []string{"/snap/", "/var/lib/snapd/", "/var/lib/docker/", "/var/lib/containers/", "/run/", "/dev/", "/sys/", "/proc/"}

var dfCapacity = regexp.MustCompile(`^(\d{1,3}%|-)$`)

// parseDF reads df -P -k: device, 1024-blocks, used, available, capacity,
// mount. Device names may hold spaces, and old df without -P puts a long one on
// a line of its own.
func parseDF(lines []string) []VpsDisk {
	type disk struct {
		dev string
		VpsDisk
	}
	var found []disk
	carry := ""
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		if f[0] == "Filesystem" {
			carry = ""
			continue
		}
		if carry != "" {
			f = append([]string{carry}, f...)
			carry = ""
		}
		i := 4
		for ; i < len(f); i++ {
			if dfCapacity.MatchString(f[i]) && isUint(f[i-1]) && isUint(f[i-2]) && isUint(f[i-3]) {
				break
			}
		}
		if i >= len(f) {
			if len(f) <= 2 { // a device name wrapped onto its own line
				carry = strings.Join(f, " ")
			}
			continue
		}
		dev, mount := strings.Join(f[:i-3], " "), cleanMount(strings.Join(f[i+1:], " "))
		used, avail := kbytes(f[i-2]), kbytes(f[i-1])
		if used < 0 || avail < 0 || used+avail == 0 || used+avail > maxKB || mount == "" || !strings.HasPrefix(mount, "/") {
			continue
		}
		if virtualFS[dev] || strings.HasPrefix(dev, "cgroup") || mount == "/snap" || mount == "/dev" || mount == "/run" ||
			slices.ContainsFunc(virtualMounts, func(p string) bool { return strings.HasPrefix(mount, p) }) {
			continue
		}
		found = append(found, disk{dev, VpsDisk{Mount: mount, Used: used * 1024, Total: (used + avail) * 1024}})
	}
	// one entry per device: bind mounts and btrfs subvolumes share it
	best := map[string]int{}
	var out []VpsDisk
	for _, d := range found {
		j, seen := best[d.dev]
		if !seen {
			best[d.dev] = len(out)
			out = append(out, d.VpsDisk)
			continue
		}
		if o := out[j].Mount; o != "/" && (d.Mount == "/" || len(d.Mount) < len(o)) {
			out[j] = d.VpsDisk
		}
	}
	slices.SortStableFunc(out, func(a, b VpsDisk) int {
		switch {
		case a.Mount == "/" || b.Mount == "/":
			return boolOrder(a.Mount == "/", b.Mount == "/")
		case usedShare(a) != usedShare(b):
			if usedShare(a) > usedShare(b) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Mount, b.Mount)
	})
	if out == nil {
		out = []VpsDisk{}
	}
	return out[:min(len(out), maxDisks)]
}

func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func usedShare(d VpsDisk) float64 { return float64(d.Used) / float64(d.Total) }

func isUint(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

// kbytes is -1 for numbers no disk has.
func kbytes(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > maxKB {
		return -1
	}
	return n
}

func cleanMount(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}
