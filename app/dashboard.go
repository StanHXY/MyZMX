package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/StanHXY/MyZMX/vt"
)

// dashboard: every machine's sessions on the left, the selected one's screen on the right.
type dashboard struct {
	page
	machines []*Machine
	snaps    map[*Machine]*snap
	kinds    map[string]kind // for noticing that a command ended on another machine
	shot     shot
	closed   chan bool
	wake     map[*Machine]chan bool
	look     chan bool // the preview should look again

	rows       []listRow
	view       []*Session
	sel        string // key of the selected session
	want       string // name to select when it shows up
	off        int
	filter     string
	inside     string
	orders     chan order
	result     outcome
	peek       bool      // the preview shows: a session is pointed at, or was picked with the keys
	away       time.Time // since when the mouse is elsewhere
	wasFocused bool
	at         *mouse // where the click being handled was
	width      int    // of the list, once the user chose one
	edge       bool   // the mouse is on the edge between the list and the preview
	resizing   bool   // and drags it
}

type snap struct {
	sessions []*Session
	raw      string
	err      error
}

type shot struct{ key, text string }

type listRow struct {
	s *Session // or a section's head:
	m *Machine // a computer, or nil for the pinned ones
}

// outcome is where to go from a page.
type outcome struct {
	do    string // quit, attach, panes, dashboard, shell
	m     *Machine
	name  string // its id
	bin   string
	note  string
	title string // what people call it
}

func newDashboard(sc *screen, want, note string, orders chan order) *dashboard {
	d := &dashboard{page: page{screen: sc}, machines: loadMachines(), snaps: map[*Machine]*snap{}, kinds: map[string]kind{},
		closed: make(chan bool), wake: map[*Machine]chan bool{}, look: make(chan bool, 1), want: want,
		inside: os.Getenv("ZMX_SESSION"), orders: orders, width: savedWidth()}
	if note != "" {
		d.flash(note)
	}
	return d
}

func (d *dashboard) run() outcome {
	d.mu.Lock()
	for _, m := range d.machines {
		d.watch(m)
	}
	d.mu.Unlock()
	go d.watchScreen()
	go func() {
		for {
			select {
			case o := <-d.orders:
				d.mu.Lock()
				d.order(o)
				d.mu.Unlock()
				poke(d.dirty)
			case <-d.closed:
				return
			}
		}
	}()
	ok := d.loop(d)
	close(d.closed)
	if !ok {
		return outcome{do: "gone"}
	}
	return d.result
}

// order comes from the pane arranger in another pane.
func (d *dashboard) order(o order) {
	switch o.Show {
	case "session":
		if m := findMachine(o.Machine); m != nil && o.Name != "" {
			d.leave(outcome{do: "attach", m: m, name: o.Name})
		}
	case "shell":
		d.leave(outcome{do: "quit"})
	}
}

func (d *dashboard) leave(o outcome) { d.result, d.over = o, true }

// ---------------------------------------------------------------- data

// every is how often a machine is asked. A window nobody looks at asks seldom: its sessions
// run on regardless, and it is brought up to date the moment it is looked at.
func (d *dashboard) every(m *Machine) time.Duration {
	switch {
	case !d.focused:
		return 15 * time.Second
	case m.local():
		return 2 * time.Second
	}
	return 3 * time.Second
}

func (d *dashboard) watch(m *Machine) {
	wake := make(chan bool, 1)
	d.wake[m] = wake
	go func() {
		for {
			ss, raw, err := m.sessions()
			if m.local() {
				withRunning(ss)
			}
			d.mu.Lock()
			if d.wake[m] == nil { // removed meanwhile
				d.mu.Unlock()
				return
			}
			if twin := d.twin(m); twin != nil && err == nil {
				ss, err = nil, &linkError{Text: "the same computer as " + twin.title()}
			}
			if !m.local() && err == nil {
				d.notice(ss)
			}
			if old := d.snaps[m]; err != nil && old != nil && !errors.Is(err, errFormat) {
				ss = old.sessions // still there, as far as anyone knows
			}
			d.snaps[m] = &snap{ss, raw, err}
			wait := d.every(m)
			d.mu.Unlock()
			poke(d.dirty)
			select {
			case <-wake:
			case <-time.After(wait):
			case <-d.closed:
				return
			}
		}
	}()
}

// twin is an earlier machine that turned out to be the same one: another alias, another
// address, or this computer itself. Its sessions are listed once.
func (d *dashboard) twin(m *Machine) *Machine {
	for _, o := range d.machines {
		if o == m {
			return nil
		}
		if o.id() != "" && o.id() == m.id() {
			return o
		}
	}
	return nil
}

// notice says that a command ended in another machine's session: its own notification would
// show there, not here.
func (d *dashboard) notice(ss []*Session) {
	for _, s := range ss {
		k, cmd, _, exit := s.status()
		was := d.kinds[s.key()]
		d.kinds[s.key()] = k
		if took := atoi(s.Labels["d"]); was == running && (k == done || k == failed) && took >= notifyAfter() && os.Getenv("ZMXUI_NOTIFY") != "0" {
			mark := "✓"
			if k == failed {
				mark = "✗ " + exit
			}
			notify("zmx · "+s.M.Name+" · "+s.title(), mark+"   "+clip(cmd, 80))
		}
	}
}

func notifyAfter() int {
	if n := atoi(os.Getenv("ZMXUI_NOTIFY_AFTER")); n > 0 {
		return n
	}
	return 30
}

func (d *dashboard) watchScreen() {
	for {
		d.mu.Lock()
		s := d.current()
		if !d.peek {
			s = nil // nobody looks: nothing is read
		}
		d.mu.Unlock()
		if s != nil && !s.Lost {
			t := s.M.history(s, true)
			d.mu.Lock()
			if n := (shot{s.key(), t}); n != d.shot {
				d.shot = n
				poke(d.dirty)
			}
			d.mu.Unlock()
		}
		var again <-chan time.Time
		if s != nil {
			again = time.After(time.Second)
		}
		select {
		case <-d.look:
		case <-again:
		case <-d.closed:
			return
		}
	}
}

func (d *dashboard) refresh() {
	for _, c := range d.wake {
		poke(c)
	}
	poke(d.look)
}

// lookAway is how long the mouse may be off a session before its preview goes: crossing a
// gap on the way to the next one doesn't count.
const lookAway = 600 * time.Millisecond

// lookAt brings the selected session's preview up.
func (d *dashboard) lookAt() {
	d.away = time.Time{}
	if !d.peek {
		d.peek = true
		poke(d.look)
	}
}

func (d *dashboard) tick() {
	if d.focused && !d.wasFocused { // it is looked at again
		d.refresh()
	}
	d.wasFocused = d.focused
	if !d.focused {
		d.peek, d.away, d.edge = false, time.Time{}, false
	}
}

func (d *dashboard) current() *Session {
	for _, s := range d.view {
		if s.key() == d.sel {
			return s
		}
	}
	return nil
}

func (d *dashboard) index() int {
	for i, s := range d.view {
		if s.key() == d.sel {
			return i
		}
	}
	return 0
}

func (d *dashboard) pick(i int) {
	if len(d.view) > 0 {
		if k := d.view[max(0, min(len(d.view)-1, i))].key(); k != d.sel {
			d.sel = k
			poke(d.look)
		}
	}
}

func (d *dashboard) matches(s *Session) bool {
	_, cmd, _, _ := s.status()
	hay := strings.ToLower(strings.Join([]string{s.title(), s.Name, s.note(), cmd, s.M.short(s.Cwd), s.M.title()}, " "))
	for _, w := range strings.Fields(strings.ToLower(d.filter)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func (d *dashboard) build() {
	d.rows, d.view = nil, nil
	for _, x := range d.all() { // the pinned ones first, from every computer
		if x.pinned() && d.matches(x) {
			if d.rows == nil {
				d.rows = append(d.rows, listRow{})
			}
			d.rows, d.view = append(d.rows, listRow{s: x}), append(d.view, x)
		}
	}
	for _, m := range d.machines {
		d.rows = append(d.rows, listRow{m: m})
		if s := d.snaps[m]; s != nil {
			for _, x := range s.sessions {
				if !x.pinned() && d.matches(x) {
					d.rows, d.view = append(d.rows, listRow{s: x}), append(d.view, x)
				}
			}
		}
	}
	if d.want != "" {
		for _, s := range d.view {
			if s.Name == d.want {
				d.sel, d.want = s.key(), ""
				break
			}
		}
	}
	if d.current() == nil {
		d.sel = ""
		d.pick(0)
	}
}

func (d *dashboard) all() (ss []*Session) {
	for _, m := range d.machines {
		if s := d.snaps[m]; s != nil {
			ss = append(ss, s.sessions...)
		}
	}
	return ss
}

// ---------------------------------------------------------------- drawing

func (d *dashboard) draw(f *frame) {
	d.build()
	if !d.away.IsZero() && time.Since(d.away) > lookAway && d.menu == nil && d.question == nil {
		d.peek, d.away = false, time.Time{}
	}
	if f.h < 8 || f.w < 36 {
		f.put(0, 0, dim.f, clip("make the window a little bigger", f.w))
		return
	}
	d.top(f)
	keys := []keyHint{{"⏎", "open", "open"}, {"n", "new", "n"}, {"/", "find", "/"},
		{"t", "tab", "t"}, {"s", "split", "s"}, {"p", "panes", "p"}, {"f", "performance", "f"}, {"x", "kill", "x"}, {"q", "quit", "q"}, {"?", "all keys", "help"}}
	if !inGhostty {
		keys = append(append([]keyHint{}, keys[:3]...), keys[6:]...)
	}
	if d.inside != "" {
		keys[0].label = "open in a tab"
	}
	bottom := f.h - 1 // the list and the panel end above this row
	if d.help != nil {
		d.help.draw(f, topRows+1, bottom-1)
		d.footer(f, []keyHint{{"esc", "back", "esc"}}, "")
		return
	}
	lw, split := d.columns(f.w)
	local := d.snaps[Local]
	switch {
	case local != nil && errors.Is(local.err, errFormat) && len(d.machines) == 1:
		f.put(topRows+1, margin, dim.f, "zmx ls printed something MyZMX doesn't know:")
		for i, l := range strings.Split(local.raw, "\n") {
			if topRows+3+i < bottom {
				f.put(topRows+3+i, margin, text.f, clip(l, f.w-2*margin))
			}
		}
	default:
		if split && (d.peek || len(d.view) == 0) {
			d.preview(f, lw+margin, f.w-lw-2*margin, bottom)
		}
		d.list(f, topRows+1, bottom, lw)
		if split && (d.edge || d.resizing) && d.menu == nil {
			back := ""
			if d.peek {
				back = panel.b
			}
			for y := topRows; y < bottom; y++ {
				f.put(y, lw, back+blue.f, "▏")
			}
		}
	}
	d.footer(f, keys, time.Now().Format("15:04"))
}

func (d *dashboard) top(f *frame) {
	count := tally(d.all())
	x := f.spans(0, margin, "", brand()) + 6
	homeLight(f)
	if d.filter != "" || d.prompt != nil && d.prompt.quiet {
		x = f.spans(0, x, "", []span{{blue.f, "/ "}, {bright.f, d.filter}})
		if d.prompt != nil {
			f.put(0, x, blue.f, "▏")
		}
		n := itoa(len(d.view)) + " of " + itoa(len(d.all()))
		f.put(0, f.w-margin-width(n), dim.f, n)
	} else {
		for len(count) > 1 && spansWidth(count) > f.w-x-margin {
			count = count[:len(count)-2]
		}
		if len(count) > 0 {
			f.spans(0, f.w-margin-spansWidth(count), "", count)
		}
	}
}

// The list is as wide as the user dragged it, or else a part of the window that suits it. Both
// it and the preview keep enough to be of use; in a window too narrow for that there is no
// preview.
const leastList, leastPreview = 24, 40

func (d *dashboard) columns(w int) (list int, split bool) {
	lw := max(38, min(58, w*2/5))
	if d.width > 0 {
		lw = max(leastList, min(d.width, w-leastPreview))
	}
	if w-lw < leastPreview {
		return w, false
	}
	return lw, true
}

// widthFile remembers the list's width, next to the list of computers.
func widthFile() string { return filepath.Join(filepath.Dir(hostsFile()), "list-width") }

func savedWidth() int {
	b, _ := os.ReadFile(widthFile())
	return atoi(strings.TrimSpace(string(b)))
}

func saveWidth(n int) error {
	os.MkdirAll(filepath.Dir(widthFile()), 0o755)
	return os.WriteFile(widthFile(), []byte(itoa(n)+"\n"), 0o644)
}

// resize drags the edge between the list and the preview. It says whether the mouse was at that.
func (d *dashboard) resize(m *mouse) bool {
	lw, split := d.columns(d.f.w)
	if d.resizing {
		if m.press && m.motion() && m.button() == 0 {
			d.width = max(leastList, min(m.x, d.f.w-leastPreview))
			return true
		}
		d.resizing = false // let go
		if d.width > 0 {   // it moved, now or before
			if err := saveWidth(d.width); err != nil {
				d.flash("this width won't be remembered: " + err.Error())
			}
		}
		return true
	}
	d.edge = split && (m.x == lw || m.x == lw-1) && m.y >= topRows && m.y < d.f.h-1
	if d.edge && m.press && !m.motion() && m.button() == 0 {
		d.resizing = true
		return true
	}
	return false
}

// list: a section per machine, its name and a rule over its sessions; one row each, and a rule
// from edge to edge under it.
func (d *dashboard) list(f *frame, top, bottom, lw int) {
	ys, y := make([]int, len(d.rows)), 0
	selRow, nameW := -1, 0
	for i, r := range d.rows {
		if r.s == nil && i > 0 {
			y++ // air between sections
		}
		ys[i] = y
		y += 2
		if r.s == nil {
			y++ // under the name's rule: the selected row reaches half a row up
		}
		if r.s != nil {
			nameW = max(nameW, width(r.s.title()))
			if r.s.key() == d.sel {
				selRow = i
			}
		} else if i+1 == len(d.rows) || d.rows[i+1].s == nil {
			y++ // nothing in it: a line that says so
		}
	}
	addY, room := y, bottom-top
	if selRow >= 0 {
		if y0 := ys[selRow] - 3; y0 < d.off {
			d.off = y0
		} else if ys[selRow]+2 > d.off+room {
			d.off = ys[selRow] + 2 - room
		}
	}
	d.off = max(0, min(d.off, max(0, addY+1-room)))
	x := margin + 3
	nameW = min(nameW, max(10, (lw-x)/2))
	right := lw - margin
	for i, r := range d.rows {
		y := top + ys[i] - d.off
		if y < top || y >= bottom {
			continue
		}
		sel := r.s != nil && r.s.key() == d.sel
		if y+1 < bottom {
			if r.s == nil {
				f.put(y+1, 0, under.f, rep("▁", lw))
			} else if sel {
				f.put(y+1, 0, panel.f, rep("▀", lw))
			} else if i+1 == len(d.rows) || d.rows[i+1].s == nil || d.rows[i+1].s.key() != d.sel {
				f.put(y+1, 0, line.f, rep("─", lw))
			}
		}
		if r.s == nil && r.m == nil {
			n := 0
			for _, v := range d.view {
				n += btoi(v.pinned())
			}
			f.put(y, margin, dim.f, "Pinned")
			f.put(y, right-width(itoa(n)), faint.f, itoa(n))
			continue
		}
		if r.s == nil {
			d.head(f, y, right, r.m, bottom)
			continue
		}
		s, back, nc := r.s, "", text.f
		k, cmd, when, exit := s.status()
		if sel { // it fills the space from rule to rule
			back, nc = panel.b, bright.f+bold
			f.put(y-1, 0, panel.f, rep("▄", lw))
			f.fill(y, 0, lw, panel)
		}
		f.put(y, margin, back+marks[k].c.f, marks[k].glyph)
		f.put(y, x, back+nc, clip(s.title(), nameW))
		end := right - width(when)
		f.put(y, end, back+faint.f, when)
		if exit != "" && end-gap-width(exit) > x+nameW+10 {
			end -= gap + width(exit)
			f.put(y, end, back+red.f, exit)
		}
		what, wc := cmd, dim
		if n := s.note(); n != "" {
			what = n
		} else if k == lost {
			what, wc = "can't be reached", faint
		} else if cmd == "" {
			what, wc = marks[k].word, faint
		}
		at := x + nameW + 2
		if s.pinned() && !s.M.local() && end-gap-at > width(s.M.Name)+10 { // not under its computer's name
			f.put(y, at, back+faint.f, s.M.Name)
			at += width(s.M.Name) + 2
		}
		if end-gap-at > 3 {
			f.put(y, at, back+wc.f, clip(what, end-gap-at))
		}
		from := y
		if i > 0 && d.rows[i-1].s == nil {
			from-- // the air under the section's name
		}
		for j := max(from, top); j < min(y+2, bottom); j++ { // the rule below is its too: no dead rows under the mouse
			f.hot(j, 0, lw, action{"session", s.key(), ""})
		}
	}
	if y := top + addY - d.off + 1; y < bottom && d.filter == "" {
		c := faint
		if d.hover.do == "m" {
			c = bright
		}
		f.put(y, margin, c.f, "+ add a computer")
		f.hot(y, margin, margin+16, action{do: "m"})
	}
}

func (d *dashboard) head(f *frame, y, right int, m *Machine, bottom int) {
	f.put(y, margin, dim.f, m.title())
	f.hot(y, 0, right, action{"machine", m.Name, ""})
	s := d.snaps[m]
	n, pins := 0, 0 // listed here, and above
	for _, v := range d.view {
		if v.M == m && v.pinned() {
			pins++
		} else if v.M == m {
			n++
		}
	}
	say, act := "", action{}
	switch {
	case s == nil:
		say = "connecting…"
		if m.local() {
			say = "looking…"
		}
	case s.err != nil:
		say = s.err.Error()
		if e, ok := s.err.(*linkError); ok && e.SignIn {
			act = action{"signin", m.Name, ""}
		} else if ok && e.Setup {
			act = action{"setup", m.Name, ""}
		}
	case len(s.sessions) == 0:
		say = "no sessions"
	case n == 0 && pins > 0:
		say = "all pinned"
	case n == 0:
		say = "nothing matches"
	}
	if n > 0 {
		f.put(y, right-width(itoa(n)), faint.f, itoa(n))
	}
	if say == "" {
		return
	}
	if n > 0 { // over a list that may be old
		f.put(y, right-width(say), faint.f, clip(say, right-margin-width(m.title())-gap))
		return
	}
	if y+3 >= bottom {
		return
	}
	c := faint
	if act.do != "" {
		c = blue
		if d.hover == act {
			c = bright
		}
		f.hot(y+3, 0, right, act)
	}
	f.put(y+3, margin, c.f, clip(say, right-margin))
}

// preview: a title, a rule and the session's screen, one surface with the selected row. The
// title and the rule are on the rows of the list's first group, and the screen starts beside
// its first session. The title has a row of air above and below, and is quieter than the
// screen, which is what one looks at.
func (d *dashboard) preview(f *frame, x, w, bottom int) {
	s, b, y := d.current(), panel.b, topRows+1
	left := x - margin
	if s == nil {
		if len(d.snaps) > 0 && len(d.all()) == 0 {
			f.put(y, x, text.f, "No sessions yet")
			f.put(y+2, x, faint.f, "n starts one")
		}
		return
	}
	for r := topRows; r < bottom; r++ {
		f.fill(r, left, f.w-left, panel)
	}
	f.put(y+1, left, b+underOn.f, rep("▁", f.w-left))
	first := y + 3
	k, cmd, _, _ := s.status()
	copyID, up := "⧉  copy id", "up "+s.uptime()
	c := faint
	if d.hover.do == "c" {
		c = bright
	}
	end := x + w - width(copyID)
	f.put(y, end, b+c.f, copyID)
	f.hot(y, end, x+w, action{do: "c"})
	if s.attached() {
		up = "open, " + up
	}
	if end -= gap + width(up); end-x > 40 {
		f.put(y, end, b+faint.f, up)
	} else {
		end += gap + width(up)
	}
	title := []span{{dim.f + bold, s.title()}}
	if !s.M.local() {
		title = append(title, span{faint.f, " on " + s.M.Name})
	}
	if cmd == "" {
		cmd = marks[k].word
	}
	if room := end - gap - x - spansWidth(title) - gap - 2; room > 6 {
		title = append(title, span{marks[k].c.f, "   " + marks[k].glyph + " "}, span{faint.f, clip(cmd, room)})
	}
	if dir := s.M.short(s.Cwd); dir != "~" && dir != "" && spansWidth(title)+gap+width(dir) <= end-gap-x {
		title = append(title, span{faint.f, "   " + dir})
	}
	f.spans(y, x, b, title)
	switch {
	case s.Lost:
		f.put(first, x, b+faint.f, "zmx can't reach this session; x removes it")
	case d.shot.key != s.key():
	case strings.TrimSpace(d.shot.text) == "":
		f.put(first, x, b+faint.f, "nothing on its screen yet")
	default:
		for i, l := range shotLines(d.shot.text, w, bottom-first) {
			f.put(first+i, x, "", l)
		}
	}
}

// shotLines is what fits of a session's screen, in its own colours: the last lines, which are
// the news. A program that lays its screen out in the middle leaves room on the left: that
// goes first when it is too wide, and when it is too high, it is shown from its top.
func shotLines(t string, w, h int) (out []string) {
	src := strings.Split(strings.TrimRight(strings.ReplaceAll(t, "\r\n", "\n"), "\n "), "\n")
	if len(src) > 400 {
		src = src[len(src)-400:]
	}
	m := vt.New(len(src)+1, max(w, 400))
	m.Feed([]byte(strings.Join(src, "\r\n")))
	last := len(src)
	blank := func(r []vt.Cell) bool {
		for _, c := range r {
			if c.R != ' ' {
				return false
			}
		}
		return true
	}
	for last > 0 && blank(m.G.Rows[last-1]) {
		last--
	}
	empty := vt.Cell{R: ' '}
	rows, left, right := m.G.Rows[:last], m.Cols, 0
	for _, r := range rows {
		for x, c := range r {
			if c != empty {
				left, right = min(left, x), max(right, x+1)
			}
		}
	}
	skip := min(left, max(0, right-w))
	if left >= 8 {
		for len(rows) > h && blank(rows[0]) {
			rows = rows[1:]
		}
		rows = rows[:min(h, len(rows))]
	}
	for _, r := range rows[max(0, len(rows)-h):] {
		var b strings.Builder
		st, used := int32(-1), 0
		end := len(r)
		for end > skip && r[end-1] == empty {
			end--
		}
		for _, c := range r[skip:end] {
			if c.R == 0 {
				continue
			}
			t := m.Text(c)
			if used += max(1, width(t)); used > w {
				break
			}
			if c.St != st {
				st = c.St
				b.WriteString(m.Styles[st].SGR())
				if m.Styles[st].Bg == 0 {
					b.WriteString(panel.b)
				}
			}
			b.WriteString(t)
		}
		out = append(out, b.String()+reset)
	}
	return out
}

// ---------------------------------------------------------------- doing things

func (d *dashboard) machine(name string) *Machine {
	for _, m := range d.machines {
		if m.Name == name {
			return m
		}
	}
	return Local
}

func (d *dashboard) open(s *Session) {
	switch {
	case s.Lost:
		d.flash("zmx can't reach " + s.title() + "; x removes it")
	case d.inside != "" && !inGhostty:
		d.flash("you are inside " + d.inside + "; leave it first with Ctrl+\\")
	case d.inside != "":
		d.ghostty("opened "+s.title()+" in a new tab", func() error { return openIn("tab", "", s.tabCommand()) })
	default:
		d.leave(outcome{do: "attach", m: s.M, name: s.Name, title: s.title(), bin: s.Bin})
	}
}

// ghostty does something with AppleScript, which takes a moment, and says how it went.
func (d *dashboard) ghostty(ok string, f func() error) {
	go func() {
		err := f()
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			ok = err.Error()
		}
		d.flash(ok)
	}()
}

func (d *dashboard) key(k string) {
	switch k {
	case "enter":
		k = "open"
	case "down", "j", "up", "k":
		switch {
		case !d.peek: // the first press shows the one that is selected
		case k == "down" || k == "j":
			d.pick(d.index() + 1)
		default:
			d.pick(d.index() - 1)
		}
		d.lookAt()
		return
	case "esc":
		d.filter = ""
		return
	}
	d.act(action{do: k})
}

func (d *dashboard) act(a action) {
	s := d.current()
	if a.a != "" && a.do != "signin" && a.do != "setup" && a.do != "machine" && a.do != "add" && a.do != "split" && a.do != "rename" && a.do != "forget" && a.do != "address" {
		for _, x := range d.view {
			if x.key() == a.a {
				d.sel, s = a.a, x
			}
		}
	}
	if strings.Contains("|t|s|a|p|split|", "|"+a.do+"|") && !inGhostty {
		d.flash(whyNoTabs())
		return
	}
	on := func(f func(*Session)) {
		if s != nil {
			f(s)
		}
	}
	switch a.do {
	case "help":
		d.help = &helpPanel{place: "dashboard"}
	case "esc":
		d.help = nil
	case "f":
		d.showPerf()
	case "q", "Q", "quit":
		d.leave(outcome{do: "quit"})
	case "open":
		on(d.open)
	case "/":
		d.prompt = &prompt{quiet: true, text: d.filter, change: func(t string) { d.filter = t }}
	case "n":
		m := Local
		if s != nil {
			m = s.M
		}
		label := "new session"
		if !m.local() {
			label += " on " + m.Name
		}
		d.ask(label, "", "a name: letters, digits and . _ -", func(t string) {
			if t = strings.TrimSpace(t); nameOK.MatchString(t) {
				var there []*Session
				if sn := d.snaps[m]; sn != nil {
					there = sn.sessions
				}
				if o := called(there, t); o == nil {
					d.open(&Session{Name: t, M: m})
				} else if o.title() == t {
					d.open(o)
				} else {
					d.flash(firstName(o).Error())
				}
			} else if t != "" {
				d.flash("letters, digits and . _ - only")
			}
		})
	case "e":
		on(func(s *Session) {
			d.ask("note for "+s.title(), s.note(), "", func(t string) {
				d.change(func() error { return s.M.setNote(s, t) })
			})
		})
	case "R":
		on(func(s *Session) {
			d.ask("rename "+s.title()+" to", s.title(), "", func(t string) {
				d.change(func() error { return s.M.rename(s, t) })
			})
		})
	case "P":
		on(func(s *Session) { d.change(func() error { return s.M.pin(s, !s.pinned()) }) })
	case "c":
		on(func(s *Session) { d.copy(s.Name); d.flash(copiedID(s.Name, s.title())) })
	case "screen", "output":
		on(func(s *Session) {
			go func() {
				t := plain(s.M.history(s, a.do == "screen"))
				d.mu.Lock()
				defer d.mu.Unlock()
				if t == "" {
					d.flash("nothing to copy")
					return
				}
				d.copy(t)
				d.flash("copied " + plural(strings.Count(t, "\n")+1, "line") + " from " + s.title())
			}()
		})
	case "t":
		on(func(s *Session) {
			d.ghostty("opened "+s.title()+" in a new tab", func() error { return openIn("tab", "", s.tabCommand()) })
		})
	case "s":
		on(func(s *Session) {
			x, y := 6, min(d.f.h-8, 4+d.index()*2)
			if d.at != nil {
				x, y = d.at.x, d.at.y
			}
			d.openMenu([]item{{"→  split right", "r", action{"split", "right", ""}}, {"↓  split down", "d", action{"split", "down", ""}},
				{"←  split left", "l", action{"split", "left", ""}}, {"↑  split up", "u", action{"split", "up", ""}}}, x, y)
		})
	case "split":
		on(func(s *Session) {
			d.ghostty("opened "+s.title()+" in a split", func() error { return openIn("split", a.a, s.tabCommand()) })
		})
	case "a":
		var cs []string
		for _, x := range d.view {
			if !x.attached() && !x.Lost {
				cs = append(cs, x.tabCommand())
			}
		}
		if len(cs) == 0 {
			d.flash("every session is open somewhere already")
			return
		}
		d.ghostty("opened "+itoa(len(cs))+" in tabs", func() error { return openIn("tab", "", cs...) })
	case "p":
		d.leave(outcome{do: "panes"})
	case "x":
		on(func(s *Session) {
			where := "?"
			if !s.M.local() {
				where = " on " + s.M.Name + "?  it ends there too"
			}
			d.kill("kill "+s.title()+where, []*Session{s})
		})
	case "X":
		on(func(s *Session) {
			var ss []*Session
			var names []string
			for _, x := range d.view {
				if x.M == s.M {
					ss, names = append(ss, x), append(names, x.title())
				}
			}
			where := ""
			if len(d.machines) > 1 {
				where = " on " + s.M.title()
			}
			d.kill("kill all "+plural(len(ss), "session")+where+"?  "+strings.Join(names, ", "), ss)
		})
	case "r":
		d.refresh()
	case "m":
		d.addComputer(true)
	case "add":
		if a.a == "" {
			d.addComputer(false)
		} else {
			d.addDest(a.a)
		}
	case "signin":
		d.signIn(d.machine(a.a))
	case "setup":
		d.offerAgent(d.machine(a.a))
	case "address":
		m := d.machine(a.a)
		d.copy(m.Dest)
		d.flash("copied " + m.Dest)
	case "rename":
		m := d.machine(a.a)
		d.ask("rename "+m.Name, m.Name, "", func(t string) {
			if t = strings.TrimSpace(t); t == "" || t == m.Name {
				return
			}
			if bad := checkName(t, d.machines); bad != "" {
				d.flash(bad)
				return
			}
			changeHost(m.Name, t)
			d.reload()
		})
	case "forget":
		m := d.machine(a.a)
		d.question = &question{"remove " + m.Name + " from this list?  its sessions keep running", "remove", func() {
			changeHost(m.Name, "")
			d.reload()
		}}
	}
}

// change alters something about a session, which takes a moment, and shows it.
func (d *dashboard) change(f func() error) {
	go func() {
		err := f()
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.flash(err.Error())
		}
		d.refresh()
	}()
}

// copiedID says what was copied: the id, which stays when the name changes.
func copiedID(id, title string) string {
	if id != title {
		return "copied " + id + ", the id of " + title
	}
	return "copied " + id
}

func (d *dashboard) kill(q string, ss []*Session) {
	d.question = &question{q, "kill", func() {
		d.flash("…")
		go func() {
			bad := ss[0].M.kill(ss)
			d.mu.Lock()
			defer d.mu.Unlock()
			d.flash("killed " + plural(len(ss)-len(bad), "session"))
			if len(ss) == 1 {
				d.flash("killed " + ss[0].title())
			}
			if len(bad) > 0 {
				d.flash("couldn't kill " + strings.Join(bad, ", "))
			}
			d.refresh()
		}()
	}}
}

func (d *dashboard) mouse(m *mouse, on action, hit bool) {
	if w := m.wheel(); w != 0 {
		d.pick(d.index() + w)
		d.lookAt()
		return
	}
	if d.resize(m) {
		d.away = time.Time{}
		return
	}
	lw, _ := d.columns(d.f.w)
	switch {
	case on.do == "session":
		d.lookAt()
	case m.x < lw && m.y < d.f.h-1 || m.y < topRows: // not the preview, nor the buttons for it
		if d.peek && d.away.IsZero() {
			d.away = time.Now()
			time.AfterFunc(lookAway+20*time.Millisecond, func() { poke(d.dirty) })
		}
	default:
		d.away = time.Time{}
	}
	if on.do == "session" && on.a != d.sel { // pointing at a session selects it
		d.sel = on.a
		poke(d.look)
	}
	if !m.press || m.motion() {
		return
	}
	d.at = m
	defer func() { d.at = nil }()
	switch {
	case m.button() == 2 && on.do == "session":
		s := d.current()
		if s == nil {
			return
		}
		g := func(a action) action {
			if !inGhostty {
				return action{}
			}
			return a
		}
		pin := item{"pin", "P", action{do: "P"}}
		if s.pinned() {
			pin.label = "unpin"
		}
		items := []item{{"open", "⏎", action{do: "open"}}, {"open in a new tab", "t", g(action{do: "t"})}, {"open in a split…", "s", g(action{do: "s"})}, {},
			{"rename…", "R", action{do: "R"}}, {"edit note…", "e", action{do: "e"}}, pin, {},
			{"copy id", "c", action{do: "c"}}, {"copy screen", "", action{do: "screen"}},
			{"copy all output", "", action{do: "output"}}, {}, {"kill", "x", action{do: "x"}}}
		d.openMenu(items, m.x, m.y)
	case m.button() == 2 && on.a != "" && (on.do == "machine" || on.do == "signin" || on.do == "setup") && on.a != localName:
		d.openMenu([]item{{"sign in…", "s", action{"signin", on.a, ""}}, {"rename…", "r", action{"rename", on.a, ""}},
			{"copy address", "c", action{"address", on.a, ""}}, {}, {"remove from this list", "", action{"forget", on.a, ""}}}, m.x, m.y)
	case m.button() == 2:
		items := []item{{"new session", "n", action{do: "n"}}, {"find…", "/", action{do: "/"}}, {"add a computer…", "m", action{do: "m"}}}
		if inGhostty {
			items = append(items, item{"open all in tabs", "a", action{do: "a"}}, item{"arrange panes…", "p", action{do: "p"}})
		}
		items = append(items, item{"performance", "f", action{do: "f"}}, item{"refresh", "r", action{do: "r"}}, item{"all keys", "?", action{do: "help"}}, item{}, item{"kill all…", "X", action{do: "X"}})
		d.openMenu(items, m.x, m.y)
	case m.button() == 0 && on.do == "session":
		if s := d.current(); s != nil {
			d.open(s)
		}
	case m.button() == 0 && hit && on.do != "machine":
		d.act(on)
	}
}

// ---------------------------------------------------------------- computers

func (d *dashboard) addComputer(suggest bool) {
	if found := suggestions(); suggest && len(found) > 0 {
		var items []item
		for _, h := range found[:min(8, len(found))] {
			items = append(items, item{h, "", action{"add", h, ""}})
		}
		d.openMenu(append(items, item{}, item{"another address…", "a", action{do: "add"}}), margin+2, d.rows_()-len(items)-5)
		return
	}
	d.ask("add a computer", "", "what you give ssh: me@10.0.1.5, mac-studio.local, an alias", func(t string) {
		if t = strings.TrimSpace(t); t != "" {
			d.addDest(t)
		}
	})
}

func (d *dashboard) rows_() int { return d.screen.rows }

func (d *dashboard) addDest(dest string) {
	for _, m := range d.machines {
		if m.Dest == dest {
			d.flash(dest + " is here already, as " + m.Name)
			return
		}
	}
	d.ask("call it", shortName(dest, d.machines), "a short name", func(t string) {
		if bad := checkName(strings.TrimSpace(t), d.machines); bad != "" {
			d.flash(bad)
			return
		}
		if err := addHost(strings.TrimSpace(t), dest); err != nil {
			d.flash(err.Error())
			return
		}
		d.reload()
	})
}

// reload follows a change of the hosts file: what's the same is kept.
func (d *dashboard) reload() {
	old := map[string]*Machine{}
	for _, m := range d.machines {
		old[m.Name+"\x00"+m.Dest] = m
	}
	d.machines = nil
	keep := map[*Machine]bool{}
	for _, m := range loadMachines() {
		if o := old[m.Name+"\x00"+m.Dest]; o != nil {
			m = o
		}
		d.machines, keep[m] = append(d.machines, m), true
		if d.wake[m] == nil {
			d.watch(m)
		}
	}
	for m := range d.wake {
		if !keep[m] {
			delete(d.wake, m)
			delete(d.snaps, m)
		}
	}
}

// signIn steps aside for the user's own ssh to ask what it asks: a password, a new host's
// key. The connection it makes is the one the dashboard then uses.
func (d *dashboard) signIn(m *Machine) {
	d.aside(func() { signInTo(m) })
	d.refresh()
}

func signInTo(m *Machine) {
	os.Stdout.WriteString("\r\n  " + dim.f + "ssh " + m.Dest + reset + "\r\n\r\n")
	cmd := command(append(m.ssh(false, true), "true"))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Stdout.WriteString("\r\n  " + dim.f + "That didn't work; Return goes back." + reset)
		os.Stdin.Read(make([]byte, 64))
	}
}

func (d *dashboard) offerAgent(m *Machine) {
	d.question = &question{"put MyZMX's session keeper on " + m.Name + "?  one file in your home there", "put it there", func() {
		d.flash("copying it to " + m.Name + "…")
		go func() {
			err := m.giveAgent()
			d.mu.Lock()
			defer d.mu.Unlock()
			if err != nil {
				d.flash(err.Error())
			} else {
				d.flash(m.Name + " is ready")
			}
			d.refresh()
		}()
	}}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// plain is a screen or an output as text: no sequences, no trailing blanks.
func plain(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r", ""), "\n")
	for i, l := range lines {
		m := vt.New(1, max(1, len(l)+8*strings.Count(l, "\t")))
		m.Feed([]byte(l))
		var b strings.Builder
		for _, c := range m.G.Rows[0] {
			b.WriteString(m.Text(c))
		}
		lines[i] = strings.TrimRight(b.String(), " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}
