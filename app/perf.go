package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The performance sheet: what MyZMX and zmx themselves cost this machine, apart from the
// programs that run in the sessions.

type proc struct {
	pid, ppid int
	mem       int64   // bytes
	cpu       float64 // seconds used since it started
	args      string
}

func (p *proc) base() string {
	first, _, _ := strings.Cut(p.args, " ")
	return strings.TrimPrefix(filepath.Base(first), "-")
}

// use is a rate and an amount: the CPU as a share of one core, and memory.
type use struct {
	cpu float64
	mem int64
	n   int // processes
}

func (u *use) add(o use) { u.cpu, u.mem, u.n = u.cpu+o.cpu, u.mem+o.mem, u.n+o.n }

type sample struct {
	at    time.Time
	procs map[int]*proc
	own   float64 // CPU seconds of this process and the helpers it has run
}

func takeSample() *sample {
	out, _, err := run(3*time.Second, "ps", "-axo", "pid=,ppid=,rss=,time=,command=")
	s := &sample{at: time.Now(), procs: map[int]*proc{}}
	if err != nil {
		return s
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 5 {
			continue
		}
		p := &proc{pid: atoi(f[0]), ppid: atoi(f[1]), mem: int64(atoi(f[2])) * 1024, cpu: cpuTime(f[3]), args: strings.Join(f[4:], " ")}
		if b, err := os.ReadFile("/proc/" + f[0] + "/stat"); err == nil { // Linux's ps only has whole seconds
			if _, rest, ok := strings.Cut(string(b), ") "); ok {
				if v := strings.Fields(rest); len(v) > 12 {
					p.cpu = float64(atoi(v[11])+atoi(v[12])) / 100
				}
			}
		}
		s.procs[p.pid] = p
	}
	for _, who := range []int{syscall.RUSAGE_SELF, syscall.RUSAGE_CHILDREN} {
		var r syscall.Rusage
		if syscall.Getrusage(who, &r) == nil {
			s.own += float64(r.Utime.Nano()+r.Stime.Nano()) / 1e9
		}
	}
	return s
}

// cpuTime reads ps's [[days-]hours:]minutes:seconds[.hundredths].
func cpuTime(s string) (t float64) {
	days, rest, ok := strings.Cut(s, "-")
	if ok {
		s = rest
	}
	for _, p := range strings.Split(s, ":") {
		v, _ := strconv.ParseFloat(p, 64)
		t = t*60 + v
	}
	if ok {
		t += float64(atoi(days)) * 86400
	}
	return t
}

type costRow struct {
	name   string
	zmx    use
	inside *use // the programs of a session
}

// costs sorts what runs into rows; a and b are samples, a the older.
func costs(a, b *sample, ss []*Session) (rows []costRow, all use) {
	took := b.at.Sub(a.at).Seconds()
	kids := map[int][]int{}
	for _, p := range b.procs {
		kids[p.ppid] = append(kids[p.ppid], p.pid)
	}
	of := func(p *proc) use {
		u := use{mem: p.mem, n: 1}
		if o := a.procs[p.pid]; o != nil && took > 0 {
			u.cpu = max(0, p.cpu-o.cpu) / took
		}
		return u
	}
	isZmx := func(p *proc) bool {
		b := p.base()
		return b == "zmx" || b == "myzmx" || strings.Contains(p.args, "/myzmx/agent ")
	}
	seen := map[int]bool{}
	var under func(pid int, u *use)
	under = func(pid int, u *use) {
		p := b.procs[pid]
		if p == nil || seen[pid] || isZmx(p) { // a view opened in a session counts as a view
			return
		}
		seen[pid] = true
		u.add(of(p))
		for _, k := range kids[pid] {
			under(k, u)
		}
	}
	var sessions []costRow
	for _, s := range ss {
		p := b.procs[atoi(s.Pid)]
		if p == nil {
			continue
		}
		if q := b.procs[p.ppid]; !isZmx(p) && q != nil && isZmx(q) { // the pid is the shell's
			p = q
		}
		r := costRow{name: s.title(), inside: &use{}}
		if isZmx(p) && !seen[p.pid] {
			seen[p.pid] = true
			r.zmx = of(p)
			for _, k := range kids[p.pid] {
				under(k, r.inside)
			}
		} else {
			under(p.pid, r.inside)
		}
		sessions = append(sessions, r)
	}
	this, others, views, links := costRow{name: "this window"}, costRow{}, costRow{}, costRow{}
	for pid, p := range b.procs {
		switch {
		case seen[pid]:
		case pid == os.Getpid():
			this.zmx.add(of(p))
			if took > 0 {
				this.zmx.cpu = max(0, b.own-a.own) / took
			}
		case p.ppid == os.Getpid(): // its helpers, which come and go; counted above
		case p.base() == "ssh" || strings.HasPrefix(p.args, "ssh:"):
			if strings.Contains(p.args, "zmxui-") {
				links.zmx.add(of(p))
			}
		case !isZmx(p):
		case p.base() == "myzmx" && !strings.Contains(p.args, " agent "):
			others.zmx.add(of(p))
		default:
			views.zmx.add(of(p))
		}
	}
	rows = []costRow{this}
	for _, r := range []struct {
		c        *costRow
		one, any string
	}{{&others, "another MyZMX", "other MyZMX"}, {&views, "an open view", "open views"}, {&links, "ssh connection", "ssh connections"}} {
		if n := r.c.zmx.n; n > 0 {
			if r.c.name = itoa(n) + " " + r.any; n == 1 {
				r.c.name = r.one
			}
			rows = append(rows, *r.c)
		}
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].inside.mem > sessions[j].inside.mem })
	rows = append(rows, sessions...)
	for _, r := range rows {
		all.add(r.zmx)
	}
	return rows, all
}

func percent(v float64) string {
	if v*100 < 10 {
		return fmt.Sprintf("%.1f%%", v*100)
	}
	return fmt.Sprintf("%.0f%%", v*100)
}

func bytes_(n int64) string {
	switch {
	case n >= 10<<30:
		return fmt.Sprintf("%d GB", n>>30)
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", n>>10)
}

// perfSheet is the sheet; it looks every two seconds while it is up.
type perfSheet struct {
	rows  []costRow
	all   use
	ready bool
	off   int
}

const perfEvery = 2 * time.Second

func (d *dashboard) showPerf() {
	p := &perfSheet{}
	d.help = p
	go func() {
		a, wait := takeSample(), 700*time.Millisecond // the first figures soon
		for {
			select {
			case <-d.closed:
				return
			case <-time.After(wait):
			}
			wait = perfEvery
			b := takeSample()
			d.mu.Lock()
			if d.help != sheet(p) { // put away
				d.mu.Unlock()
				return
			}
			var ss []*Session
			if s := d.snaps[Local]; s != nil {
				ss = s.sessions
			}
			p.rows, p.all = costs(a, b, ss)
			p.ready = true
			d.mu.Unlock()
			poke(d.dirty)
			a = b
		}
	}()
}

func (p *perfSheet) scroll(n int) { p.off += n }

func (p *perfSheet) key(k string) bool {
	switch k {
	case "up", "k":
		p.off--
	case "down", "j":
		p.off++
	case "esc", "q", "f", "?", "enter":
		return false
	}
	return true
}

func (p *perfSheet) draw(f *frame, top, bottom int) {
	w := min(f.w-2*margin, 76)
	f.put(top, margin, dim.f, "Performance")
	f.put(top, margin+width("Performance")+gap, faint.f, clip("what MyZMX and zmx themselves use on this computer", w-width("Performance")-gap))
	f.put(top+1, margin, line.f, rep("─", w))
	if !p.ready {
		f.put(top+3, margin, faint.f, "measuring…")
		return
	}
	x := margin
	for _, c := range [][2]string{{percent(p.all.cpu), "of one core"}, {bytes_(p.all.mem), "memory"}, {itoa(p.all.n), "processes"}} {
		x = f.spans(top+3, x, "", []span{{bright.f + bold, c[0]}, {dim.f, " " + c[1]}}) + 2*gap
	}
	if s := fmt.Sprintf("%d cores", runtime.NumCPU()); x+width(s) < margin+w {
		f.put(top+3, margin+w-width(s), faint.f, s)
	}
	// the columns: name, zmx's own cpu and memory, then those of the programs inside
	cw := 9
	nameW := max(12, w-4*cw-gap)
	y := top + 5
	right := func(y, end int, c colour, s string) { f.put(y, end-width(s), c.f, s) }
	ends := []int{margin + nameW + cw, margin + nameW + 2*cw, margin + nameW + 3*cw + gap, margin + nameW + 4*cw + gap}
	right(y, ends[1], dim, "MyZMX and zmx")
	right(y, ends[3], dim, "programs in it")
	y++
	for _, e := range []int{0, 2} {
		right(y, ends[e], faint, "CPU")
		right(y, ends[e+1], faint, "memory")
	}
	y++
	f.put(y, margin, line.f, rep("─", w))
	y++
	p.off = max(0, min(p.off, len(p.rows)-(bottom-y)))
	for _, r := range p.rows[p.off:] {
		if y >= bottom {
			break
		}
		c := dim
		if r.inside != nil {
			c = bright
		}
		f.put(y, margin, c.f, clip(r.name, nameW-1))
		if r.zmx.n > 0 {
			right(y, ends[0], text, percent(r.zmx.cpu))
			right(y, ends[1], text, bytes_(r.zmx.mem))
		}
		if r.inside != nil && r.inside.n > 0 {
			right(y, ends[2], dim, percent(r.inside.cpu))
			right(y, ends[3], dim, bytes_(r.inside.mem))
		}
		y++
	}
}
