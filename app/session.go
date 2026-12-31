package app

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/StanHXY/MyZMX/sys"
	"github.com/StanHXY/MyZMX/vt"
)

// host shows a session: `zmx attach` in a pty a little shorter than the window, a model of
// its screen (vt), and that drawn under our own top. The scrollback and the selection are
// ours too, so the top stays put. When a remote session's connection drops, the screen
// stays and it connects again: the session itself never left.
type host struct {
	*screen
	m      *Machine
	name   string
	bin    string
	args   []string
	token  string
	orders chan order
	title  string // what people call it, once known

	term     *vt.Terminal
	pty      *os.File
	cmd      *exec.Cmd
	out      chan []byte // from the session
	write_   chan []byte // to it
	top      int         // rows of ours
	full     bool        // draw every row
	shown    []string
	sgr      map[[2]int32]string
	offset   int // lines scrolled back
	anchor   *[2]int
	head     [2]int
	moved    bool
	menu     *menu
	help     *helpPanel
	prompt   *prompt
	find     *search
	hits     []hit
	hover    action
	msg      string
	msgEnd   time.Time
	info     *Session
	peers    []*Session
	guest    string // the session inside this one, of a further machine
	asked    bool   // it has been asked to leave
	why      error  // why it can't connect
	seen     bool   // it was connected
	result   outcome
	left     bool
	cut      time.Time // when the connection was lost
	retry    int
	again    <-chan time.Time
	answer   <-chan found
	infos    chan []*Session
	stopInfo chan bool
	rest     []byte
}

type search struct {
	q    string
	hits [][3]int // line, first and last column
	i    int
}

func (h *host) run() outcome {
	h.token, h.sgr = newToken(), map[[2]int32]string{}
	h.infos, h.stopInfo = make(chan []*Session, 1), make(chan bool)
	defer close(h.stopInfo)
	h.sizeUp()
	h.fresh()
	if h.m.local() || h.bin != "" { // it is there, or it costs nothing to see
		if err := h.connect(); err != nil {
			return outcome{do: "ended", name: h.name, m: h.m, note: h.called() + ": " + err.Error()}
		}
	} else {
		h.cut = time.Now()
		h.reconnect()
	}
	h.screen.write("\x1b]2;" + h.called() + "\a\x1b[?7l\x1b[?1004l")
	go h.watch()
	defer h.restore()
	h.full = true
	h.render()
	last := time.Now()
	need := false
	var wait <-chan time.Time
	in := typist{all: true}
	for !h.left {
		wait = nil
		if need {
			d := 8*time.Millisecond - time.Since(last)
			if h.term.Sync {
				d = 60 * time.Millisecond
			}
			wait = time.After(max(0, d))
		} else if h.msg != "" {
			wait = time.After(time.Until(h.msgEnd))
		}
		out := h.out
		if need && time.Since(last) > 8*time.Millisecond && !h.term.Sync {
			out = nil // a frame is due: don't let a flood of output put it off
		}
		select {
		case p, ok := <-out:
			if !ok {
				h.ended()
			} else {
				h.feed(p)
			}
			need = true
		case p := <-h.typed:
			h.input(in.feed(p))
			need = true
		case <-in.timer:
			h.input(in.late())
			need = true
		case <-h.resized:
			h.screen.measure()
			h.sizeUp()
			h.term.Resize(h.rows-h.top, h.cols)
			sys.SetSize(h.pty, h.rows-h.top, h.cols)
			h.offset = min(h.offset, len(h.term.History))
			h.menu, h.shown, h.full = nil, nil, true
			need = true
		case ss := <-h.infos:
			h.learn(ss)
			need = true
		case o := <-h.orders:
			h.order(o)
		case <-h.again:
			h.again = nil
			h.reconnect()
		case a := <-h.answer:
			h.answered(a)
			need = true
		case <-wait:
			if h.msg != "" && time.Now().After(h.msgEnd) {
				h.msg = ""
			}
			h.render()
			last, need = time.Now(), false
		case <-h.gone:
			h.hangUp()
			return outcome{do: "gone"}
		}
	}
	h.hangUp()
	return h.result
}

func (h *host) sizeUp() {
	h.top = topRows
	if h.rows < 12 || nested != nil {
		h.top = 1
	}
	h.rows, h.cols = max(h.rows, 3), max(h.cols, 10)
}

func (h *host) fresh() {
	h.term = vt.New(h.rows-h.top, h.cols)
	h.term.Forward = h.forward
	h.term.Reply = func(s string) { h.send([]byte(s)) }
	h.term.App = h.request
	h.full = true
}

func (h *host) connect() error {
	argv := h.m.attachArgv(h.bin, h.args)
	h.cmd = command(argv)
	if h.m.local() && len(zmx) > 1 {
		h.cmd.Env = append(os.Environ(), "MYZMX_VIA=agent")
	}
	pty, err := sys.Start(h.cmd, h.rows-h.top, h.cols)
	if err != nil {
		return err
	}
	h.pty = pty
	out, in := make(chan []byte, 16), make(chan []byte, 4096)
	h.out, h.write_ = out, in
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := pty.Read(buf)
			if n > 0 {
				out <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				close(out)
				return
			}
		}
	}()
	go func() { // apart from reading: a session busy printing must not hold up a paste, nor it us
		for p := range in {
			pty.Write(p)
		}
	}()
	return nil
}

// ended: the session is over, or was left, or the connection to it went.
func (h *host) ended() {
	h.out = nil
	err := h.cmd.Wait()
	close(h.write_)
	h.pty.Close()
	h.write_ = nil
	if e, ok := err.(*exec.ExitError); ok && !h.m.local() && (e.ExitCode() == 255 || e.ExitCode() < 0) { // ssh's own failure, or it was killed
		if h.cut.IsZero() {
			h.cut = time.Now()
		}
		wait := []int{1, 2, 4, 8, 15}[min(h.retry, 4)]
		h.retry++
		h.again = time.After(time.Duration(wait) * time.Second)
		h.shown = nil
		return
	}
	h.left = true
	do := "ended"
	if ss, _, err := h.m.sessions(); err != nil {
		do = "detached"
	} else {
		for _, s := range ss {
			if s.Name == h.name {
				do = "detached"
			}
		}
	}
	h.result = outcome{do: do, name: h.name, m: h.m, bin: h.bin}
}

// reconnect first asks whether the session is still there: attaching would quietly make a
// new, empty one in its place if it ended meanwhile, or that machine restarted.
func (h *host) reconnect() {
	answer := make(chan found, 1)
	h.answer = answer
	name, seen := h.name, h.seen
	go func() {
		ss, _, err := h.m.sessions()
		s := called(ss, name)
		if err == nil && seen && s == nil {
			err = errEnded
		}
		answer <- found{s, err}
	}()
}

type found struct {
	s   *Session
	err error
}

var errEnded = errors.New("ended while the connection was down")

func (h *host) answered(a found) {
	h.answer = nil
	err := a.err
	if a.s != nil && a.s.Name != h.name { // it was asked for by its new name
		h.args = renamed(h.args, h.name, a.s.Name)
		h.name = a.s.Name
	}
	if a.s != nil {
		h.title = a.s.title()
	}
	if h.why = err; err == errEnded {
		h.leave(outcome{do: "ended", name: h.name, m: h.m, note: h.called() + " " + err.Error()})
		return
	}
	if err == nil {
		h.term.Forward = func(string) {}
		if h.connect() == nil {
			return
		}
	}
	h.retry++
	if e, ok := err.(*linkError); !ok || !e.SignIn && !e.Setup { // those wait for the user
		h.again = time.After(time.Duration([]int{2, 4, 8, 15}[min(h.retry, 3)]) * time.Second)
	}
}

// tryNow is Enter without a connection: again at once, or the sign-in it needs.
func (h *host) tryNow() {
	if e, ok := h.why.(*linkError); ok && e.SignIn {
		h.aside(func() { signInTo(h.m) })
		h.shown = nil
	}
	if h.answer == nil && h.out == nil {
		h.again = time.After(0)
	}
}

func (h *host) feed(p []byte) {
	if !h.cut.IsZero() { // back: what comes is the whole screen anew
		if len(bytes.TrimSpace(p)) == 0 {
			return
		}
		h.cut, h.retry, h.why = time.Time{}, 0, nil
		h.fresh()
		h.shown, h.offset, h.anchor = nil, 0, nil
		if h.seen {
			h.say("connected again")
		}
	}
	h.seen = true
	before := h.base()
	h.term.Feed(p)
	if grown := h.base() - before; h.offset > 0 && grown > 0 {
		h.offset = min(len(h.term.History), h.offset+grown) // keep the view still
		h.full = true
	}
	if h.anchor != nil {
		h.full = true
	}
}

func (h *host) hangUp() { // the session keeps running; only our look at it ends
	if h.out == nil {
		return
	}
	h.cmd.Process.Signal(syscall.SIGHUP)
	end := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-h.out:
			if !ok {
				h.cmd.Wait()
				h.pty.Close()
				h.out = nil
				return
			}
		case <-end:
			h.cmd.Process.Kill()
			h.cmd.Wait()
			h.out = nil
			return
		}
	}
}

func (h *host) restore() {
	h.screen.write("\x1b[?2026l\x1b[0m\x1b[?1000l\x1b[?1002l\x1b[?2004l\x1b[?1l\x1b>\x1b[<99u\x1b[>4m\x1b[0m\x1b[0 q" +
		"\x1b[?7h\x1b[?25l" + mouseOn + "\x1b[?1004h")
	h.focused = true
}

func (h *host) send(p []byte) {
	if h.write_ != nil && len(p) > 0 {
		select {
		case h.write_ <- append([]byte(nil), p...):
		default: // thousands of writes behind: the session isn't reading at all
		}
	}
}

// called is what people call this session. h.name is its id.
func (h *host) called() string {
	if h.title != "" {
		return h.title
	}
	return h.name
}

// forward passes on what only the terminal can do. The shell there knows the session by its id,
// and puts that in the window's title.
func (h *host) forward(s string) {
	if t := h.called(); t != h.name {
		if rest, ok := strings.CutPrefix(s, "\x1b]2;"+h.name+" — "); ok {
			s = "\x1b]2;" + t + " — " + rest
		}
	}
	h.screen.write(s)
}

func (h *host) leave(o outcome) { h.result, h.left = o, true }

func (h *host) say(s string) { h.msg, h.msgEnd = s, time.Now().Add(2500*time.Millisecond) }

// ---------------------------------------------------------------- what others ask

// request is one from inside the session; see link.go.
func (h *host) request(r string) {
	if r == "ping" {
		h.send([]byte(osc("ok;" + h.token + ";" + h.m.id() + ";" + h.name)))
		return
	}
	token, r, _ := strings.Cut(r, ";")
	if token != h.token {
		return
	}
	do, arg, _ := strings.Cut(r, ":")
	switch do {
	case "dashboard", "panes":
		h.leave(outcome{do: do})
	case "attach":
		if nameOK.MatchString(arg) && arg != h.name {
			h.leave(outcome{do: "attach", m: h.m, name: arg})
		}
	case "guest":
		h.guest, h.asked = clip(plain(arg), 60), false
	}
}

func (h *host) order(o order) {
	switch o.Show {
	case "say":
		h.say(o.Name)
	case "session":
		if m := findMachine(o.Machine); m != nil && o.Name != "" && (m.Name != h.m.Name || o.Name != h.name) {
			h.leave(outcome{do: "attach", m: m, name: o.Name})
		}
	case "dashboard":
		h.leave(outcome{do: "dashboard"})
	case "shell":
		h.leave(outcome{do: "shell"})
	}
}

func (h *host) watch() {
	for {
		if ss, _, err := h.m.sessions(); err == nil {
			if h.m.local() {
				withRunning(ss)
			}
			select {
			case h.infos <- ss:
			case <-h.stopInfo:
				return
			}
		}
		select {
		case <-time.After(3 * time.Second):
		case <-h.stopInfo:
			return
		}
	}
}

func (h *host) learn(ss []*Session) {
	h.peers = nil
	for _, s := range ss {
		if s.Name == h.name {
			h.info, h.title = s, s.title()
		} else if !s.Lost {
			h.peers = append(h.peers, s)
		}
	}
	if h.guest != "" && h.info != nil {
		if k, _, _, _ := h.info.status(); k == done || k == failed {
			h.guest = "" // the ssh it was in has ended
		}
	}
}

// ---------------------------------------------------------------- input

var mouseAny = regexp.MustCompile(`\x1b\[<\d+;\d+;\d+[Mm]`)

func (h *host) input(p []byte) {
	for len(p) > 0 {
		at := mouseAny.FindIndex(p)
		if at == nil {
			h.keys(p)
			return
		}
		if at[0] > 0 {
			h.keys(p[:at[0]])
		}
		m, _ := parseMouse(p[at[0]:at[1]])
		h.mouse(m)
		p = p[at[1]:]
	}
}

func (h *host) keys(p []byte) {
	name := keyNames[string(p)]
	if name == "" {
		name = string(p)
	}
	quit := name == "quit" || string(p) == "\x1b[92;5u"
	switch {
	case !h.cut.IsZero(): // no connection: Enter tries now, the rest has nowhere to go
		if quit || name == "esc" || name == "q" {
			h.leave(outcome{do: "detached", name: h.name, m: h.m, bin: h.bin})
		} else if name == "enter" {
			h.tryNow()
		}
		return
	case quit && h.guest != "" && !h.asked: // the inner one first; again, if it is gone without a word
		h.asked = true
		h.send([]byte(osc("leave")))
		return
	case quit:
		h.menu, h.help, h.prompt = nil, nil, nil
		h.leave(outcome{do: "detached", name: h.name, m: h.m, bin: h.bin})
		return
	case h.help != nil:
		if !h.help.key(name) {
			h.help = nil
		}
		h.full = true
		return
	case h.menu != nil:
		act, shut := h.menu.key(name)
		if shut {
			h.menu, h.full = nil, true
		}
		if act != nil {
			h.act(*act)
		}
		return
	case h.prompt != nil:
		h.typing(name, p)
		return
	}
	if h.find != nil && h.offset > 0 {
		switch name {
		case "n", "down":
			h.step(1)
			return
		case "N", "up":
			h.step(-1)
			return
		}
	}
	if h.offset > 0 {
		page := h.term.Rows - 1
		by := map[string]int{"up": 1, "k": 1, "down": -1, "j": -1, "pgup": page, "\x02": page, "pgdn": -page, "\x06": -page,
			"g": 1 << 30, "G": -1 << 30, "q": -1 << 30, "esc": -1 << 30}
		if n, ok := by[name]; ok {
			h.scroll(h.offset + n)
			return
		}
		if name == "/" {
			h.startFind()
			return
		}
		h.scroll(0) // typing goes back to the live screen
	}
	if h.anchor != nil {
		h.anchor, h.full = nil, true
	}
	h.send(p)
}

func (h *host) typing(name string, p []byte) {
	q := h.prompt
	if h.find != nil && (name == "up" || name == "down") {
		h.step(map[string]int{"up": -1, "down": 1}[name])
		return
	}
	for _, e := range events(p) {
		switch {
		case e.typed:
			q.text += e.key
		case e.key == "bs" && q.text != "":
			r := []rune(q.text)
			q.text = string(r[:len(r)-1])
		case e.key == "clear":
			q.text = ""
		case e.key == "enter":
			h.prompt = nil
			if q.enter != nil {
				q.enter(q.text)
			}
			return
		case e.key == "esc":
			h.prompt = nil
			if h.find != nil {
				h.find = nil
				h.scroll(0)
			}
			h.full = true
			return
		}
	}
	if q.change != nil {
		q.change(q.text)
	}
}

func (h *host) mouse(m *mouse) {
	t := h.term
	y := m.y - h.top
	theirs := len(t.Mouse) > 0 && h.offset == 0 && h.menu == nil && h.help == nil && h.prompt == nil && h.cut.IsZero()
	if h.help != nil {
		if m.wheel() != 0 {
			h.help.off += 3 * m.wheel()
		} else if m.press && !m.motion() {
			h.help = nil
		}
		h.full = true
		return
	}
	if h.menu != nil {
		act, shut := h.menu.pointer(m)
		if shut {
			h.menu, h.full = nil, true
		}
		if act != nil {
			h.act(*act)
			return
		}
		if !shut || m.button() != 2 {
			return
		}
	}
	if w := m.wheel(); m.b&64 != 0 {
		switch {
		case w == 0:
		case theirs && y >= 0:
			h.pass(m, y)
		case h.offset == 0 && t.InAlt():
			if t.AltScroll {
				seq := "\x1b["
				if t.CursorKeys {
					seq = "\x1bO"
				}
				h.send([]byte(strings.Repeat(seq+map[int]string{-1: "A", 1: "B"}[w], 3)))
			}
		default:
			h.scroll(h.offset - 3*w)
		}
		return
	}
	on := action{}
	for _, x := range h.hits {
		if x.y == m.y && x.x0 <= m.x && m.x < x.x1 {
			on = x.act
		}
	}
	h.hover = on
	switch {
	case m.press && !m.motion() && m.button() == 2 && (y < 0 || !theirs):
		h.openMenu(m.x, m.y)
	case y < 0 && h.anchor == nil:
		if m.press && !m.motion() && m.button() == 0 && on.do != "" {
			h.act(on)
		}
	case theirs && h.anchor == nil:
		h.pass(m, y)
	case m.motion() && m.button() == 3:
	default:
		h.drag(m, max(0, y))
	}
}

// pass hands the mouse to the program that asked for it, in the encoding it asked for.
func (h *host) pass(m *mouse, y int) {
	t := h.term
	if m.motion() && !t.Mouse[1003] && !(t.Mouse[1002] && m.button() != 3) || !m.press && len(t.Mouse) == 1 && t.Mouse[9] {
		return
	}
	if t.MouseSgr {
		end := "m"
		if m.press {
			end = "M"
		}
		h.send([]byte("\x1b[<" + itoa(m.b) + ";" + itoa(m.x+1) + ";" + itoa(y+1) + end))
		return
	}
	b := m.b
	if !m.press {
		b |= 3
	}
	h.send([]byte{0x1b, '[', 'M', byte(32 + b), byte(32 + min(m.x+1, 223)), byte(32 + min(y+1, 223))})
}

// ---------------------------------------------------------------- scrollback, selection, find

// base is the absolute number of the live screen's first line.
func (h *host) base() int { return h.term.Dropped + len(h.term.History) }

func (h *host) line(n int) []vt.Cell {
	i := n - h.term.Dropped
	if i >= 0 && i < len(h.term.History) {
		return h.term.History[i]
	}
	if i -= len(h.term.History); i >= 0 && i < len(h.term.G.Rows) {
		return h.term.G.Rows[i]
	}
	return nil
}

func (h *host) scroll(to int) {
	if h.term.InAlt() {
		to = 0
	}
	if to = max(0, min(len(h.term.History), to)); to != h.offset {
		h.offset, h.full = to, true
	}
	if to == 0 && h.prompt == nil {
		h.find = nil
	}
}

func (h *host) drag(m *mouse, y int) {
	at := [2]int{h.base() - h.offset + y, m.x}
	switch {
	case m.button() == 0 && m.press && !m.motion():
		h.anchor, h.head, h.moved = &at, at, false
	case h.anchor == nil:
		return
	case m.motion():
		h.head, h.moved = at, true
	case !m.press && h.moved:
		if t := h.selected(); strings.TrimSpace(t) != "" {
			h.copy(t)
			h.say("copied " + plural(len([]rune(t)), "character"))
		}
	case !m.press:
		h.anchor = nil
	}
	h.full = true
}

func (h *host) selRange() (a, b [2]int) {
	a, b = *h.anchor, h.head
	if b[0] < a[0] || b[0] == a[0] && b[1] < a[1] {
		a, b = b, a
	}
	return a, b
}

func (h *host) selected() string {
	a, b := h.selRange()
	var out []string
	for n := a[0]; n <= b[0]; n++ {
		r := h.line(n)
		lo, hi := 0, len(r)
		if n == a[0] {
			lo = min(a[1], hi)
		}
		if n == b[0] {
			hi = min(b[1]+1, hi)
		}
		var s strings.Builder
		for _, c := range r[min(lo, hi):hi] {
			s.WriteString(h.term.Text(c))
		}
		out = append(out, strings.TrimRight(s.String(), " "))
	}
	return strings.Join(out, "\n")
}

func (h *host) startFind() {
	h.find = &search{i: -1}
	h.prompt = &prompt{label: "find", change: func(q string) {
		h.find = &search{q: q, hits: h.search(q)}
		h.find.i = len(h.find.hits) - 1 // the newest match first
		h.showHit()
	}, enter: func(string) {
		if h.find != nil && len(h.find.hits) == 0 {
			h.find = nil
			h.scroll(0)
		}
		h.full = true
	}}
}

func (h *host) step(d int) {
	if n := len(h.find.hits); n > 0 {
		h.find.i = (h.find.i + d + n) % n
		h.showHit()
	}
}

func (h *host) showHit() {
	h.full = true
	if h.find.i < 0 {
		return
	}
	n, first := h.find.hits[h.find.i][0], h.base()-h.offset
	if n < first || n >= first+h.term.Rows {
		h.offset = max(1, min(len(h.term.History), h.base()-(n-h.term.Rows/2)))
	}
}

// search finds q in the scrollback and the screen; a lower-case q ignores case.
func (h *host) search(q string) (hits [][3]int) {
	if q == "" {
		return nil
	}
	fold := q == strings.ToLower(q)
	want := []rune(q)
	for n := h.term.Dropped; n < h.base()+h.term.Rows; n++ {
		var rs []rune
		var cols []int
		for x, c := range h.line(n) {
			if c.R != 0 {
				r := []rune(h.term.Text(c))[0]
				if fold {
					r = []rune(strings.ToLower(string(r)))[0]
				}
				rs, cols = append(rs, r), append(cols, x)
			}
		}
		for i := 0; i+len(want) <= len(rs); i++ {
			j := 0
			for j < len(want) && rs[i+j] == want[j] {
				j++
			}
			if j == len(want) {
				hits = append(hits, [3]int{n, cols[i], cols[i+j-1]})
				i += j - 1
			}
		}
	}
	return hits
}

// ---------------------------------------------------------------- the menu

func (h *host) show(items []item, x, y int) {
	h.menu = newMenu(items, x, max(h.top, y), h.rows, h.cols)
	h.menu.fromX, h.menu.fromY = x, y
}

func (h *host) openMenu(x, y int) {
	act := func(ok bool, do string) action {
		if !ok {
			return action{}
		}
		return action{do: do}
	}
	back := item{"scroll to top", "g", act(!h.term.InAlt(), "top")}
	if h.offset > 0 {
		back = item{"back to live", "G", action{do: "live"}}
	}
	pin := item{"pin", "P", action{do: "pin"}}
	if h.info != nil && h.info.pinned() {
		pin.label = "unpin"
	}
	items := []item{{"copy", "c", act(h.anchor != nil && h.moved, "copy")}, {"paste", "v", action{do: "paste"}}, {"find…", "f", act(!h.term.InAlt(), "find")}, {},
		{"copy id", "i", action{do: "id"}}, {"copy screen", "", action{do: "screen"}}, {"copy all output", "", action{do: "output"}}, {},
		{"rename…", "r", action{do: "rename"}}, {"edit note…", "e", action{do: "note"}}, pin, {},
		back, {"panes…", "p", act(inGhostty, "panes…")}, {"all keys", "?", action{do: "help"}}, {},
		{"all sessions", "", action{do: "sessions"}}, {"detach", "ctrl+\\", action{do: "detach"}}}
	h.show(items, x, y)
}

func (h *host) act(a action) {
	x, y := margin, h.top
	if h.menu != nil {
		x, y = h.menu.x, h.menu.y
	}
	h.menu, h.full = nil, true
	ghostty := func(f func() error) {
		go func() {
			if err := f(); err != nil {
				h.orders <- order{Show: "say", Name: err.Error()}
			}
		}()
	}
	switch a.do {
	case "copy":
		h.copy(h.selected())
		h.anchor = nil
	case "paste":
		out, _, _ := run(2*time.Second, "pbpaste")
		if out == "" {
			h.say("the clipboard is empty")
			return
		}
		out = strings.ReplaceAll(strings.ReplaceAll(out, "\r\n", "\r"), "\n", "\r")
		if h.term.Bracketed {
			out = "\x1b[200~" + strings.ReplaceAll(out, "\x1b[201~", "") + "\x1b[201~"
		}
		h.scroll(0)
		h.anchor = nil
		h.send([]byte(out))
	case "find":
		h.startFind()
	case "id":
		h.copy(h.name)
		h.say(copiedID(h.name, h.called()))
	case "screen":
		var ls []string
		for n := h.base() - h.offset; n < h.base()-h.offset+h.term.Rows; n++ {
			ls = append(ls, plain(h.term.Line(h.line(n))))
		}
		h.copy(strings.TrimRight(strings.Join(ls, "\n"), "\n"))
		h.say("copied the screen")
	case "output":
		if t := plain(h.m.history(&Session{Name: h.name, Bin: h.bin}, false)); t != "" {
			h.copy(t)
			h.say("copied " + plural(strings.Count(t, "\n")+1, "line"))
		}
	case "rename":
		h.prompt = &prompt{label: "rename to", text: h.called(), enter: func(t string) {
			go func() {
				s := &Session{Name: h.name, Bin: h.bin}
				say := "it is " + cmp.Or(strings.TrimSpace(t), s.Name) + " now"
				if err := h.m.rename(s, t); err != nil {
					say = err.Error()
				}
				h.orders <- order{Show: "say", Name: say}
				if ss, _, err := h.m.sessions(); err == nil {
					select {
					case h.infos <- ss:
					case <-h.stopInfo:
					}
				}
			}()
		}}
	case "pin":
		on := h.info == nil || !h.info.pinned()
		s := &Session{Name: h.name, Bin: h.bin}
		if h.info != nil {
			h.info.Labels["p"] = map[bool]string{true: "1"}[on]
		}
		h.say(map[bool]string{true: "pinned to the top of the dashboard", false: "unpinned"}[on])
		go func() {
			if err := h.m.pin(s, on); err != nil {
				h.orders <- order{Show: "say", Name: err.Error()}
			}
		}()
	case "note":
		was := ""
		if h.info != nil {
			was = h.info.note()
		}
		h.prompt = &prompt{label: "note", text: was, enter: func(t string) {
			go h.m.setNote(&Session{Name: h.name, Bin: h.bin}, t)
			if h.info != nil {
				h.info.Labels["n"] = b64(strings.TrimSpace(t))
			}
		}}
	case "top":
		h.scroll(1 << 30)
	case "live":
		h.scroll(0)
	case "help":
		h.help = &helpPanel{place: "session"}
	case "title":
		h.openMenu(x, y)
	case "sessions":
		h.leave(outcome{do: "dashboard"})
	case "detach":
		h.leave(outcome{do: "detached", name: h.name, m: h.m, bin: h.bin})
	case "panes…":
		h.show([]item{{"arrange panes…", "a", action{do: "arrange"}}, {},
			{"→  split right", "r", action{"split", "right", ""}}, {"↓  split down", "d", action{"split", "down", ""}},
			{"←  split left", "l", action{"split", "left", ""}}, {"↑  split up", "u", action{"split", "up", ""}}, {},
			{"go to the pane left", "", action{"pane", "goto_split:left", ""}}, {"go to the pane right", "", action{"pane", "goto_split:right", ""}},
			{"go to the pane above", "", action{"pane", "goto_split:up", ""}}, {"go to the pane below", "", action{"pane", "goto_split:down", ""}}, {},
			{"equal sizes", "=", action{"pane", "equalize_splits", ""}}, {"zoom this pane", "z", action{"pane", "toggle_split_zoom", ""}}, {},
			{"close this pane", "", action{"pane", "close", ""}}}, x, y)
	case "arrange":
		h.leave(outcome{do: "panes"})
	case "pane":
		ghostty(func() error { return paneDo(a.a) })
	case "split":
		items := []item{{"a plain shell", "s", action{"into", a.a, ""}}, {"a new session…", "n", action{"new", a.a, ""}}}
		if len(h.peers) > 0 {
			items = append(items, item{})
		}
		for _, p := range h.peers[:min(9, len(h.peers))] {
			items = append(items, item{p.title(), "", action{"into", a.a, tabCommand(h.m, p.Name)}})
		}
		h.show(items, x, y)
	case "new":
		h.prompt = &prompt{label: "new session", enter: func(t string) {
			if nameOK.MatchString(t) {
				ghostty(func() error { return openIn("split", a.a, tabCommand(h.m, t)) })
			}
		}}
	case "into":
		ghostty(func() error { return openIn("split", a.a, a.b) })
	}
}

func (h *host) copy(t string) {
	h.screen.write("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(t)) + "\a")
	go clipboard(t)
}

// ---------------------------------------------------------------- drawing

// bar is our top, laid out as a navigation bar: the way back on the left, the session and
// what it is doing in the middle, what can be done on the right. While something else goes on
// (typing, looking back, no connection) that has the bar, with its keys on the right.
func (h *host) bar(f *frame) {
	w, k := f.w, idle
	if h.info != nil {
		k, _, _, _ = h.info.status()
	}
	var name []span
	if !h.m.local() {
		name = append(name, span{dim.f, h.m.Name}, span{faint.f, " › "})
	}
	name = append(name, span{bright.f + bold, h.called()})
	if h.guest != "" {
		name = append(name, span{faint.f, " › "}, span{bright.f + bold, h.guest})
	}
	if say, keys := h.busy(); say != nil {
		x := f.spans(0, margin, "", name) + 2*gap
		end := w - margin
		if n := width(keys); x+20+n < end {
			f.put(0, end-n, faint.f, keys)
			end -= n + gap
		}
		for _, s := range say {
			s.text = clip(s.text, end-x)
			f.put(0, x, s.style, s.text)
			x += width(s.text)
		}
	} else {
		button := func(x int, label string, act action) {
			c := dim
			if h.hover == act {
				c = bright
			}
			f.put(0, x, c.f, label)
			f.hot(0, x-margin, x+width(label)+margin, act)
		}
		back, id := "‹ sessions", "⧉  copy id"
		left, right := margin+width(back)+gap, w-margin-width(id)-gap
		if right-left < spansWidth(name)+4 { // the name before the buttons
			id, right = "", w-margin
		}
		if right-left < spansWidth(name)+4 {
			back, left = "‹", margin+1+gap
		}
		button(margin, back, action{do: "sessions"})
		if id != "" {
			button(w-margin-width(id), id, action{do: "id"})
		}
		if h.hover.do == "title" { // pointed at: all there is to know
			name = h.details(name, right-left)
		} else if k != idle {
			name = append([]span{{marks[k].c.f, marks[k].glyph + "  "}}, name...)
		}
		n := spansWidth(name)
		x := max(left, min(right-n, (w-n)/2))
		f.spans(0, x, "", name)
		f.hot(0, x-gap, x+n+gap, action{do: "title"})
	}
	if h.top > 1 {
		if !h.cut.IsZero() {
			k = failed
		}
		stateLight(f, k)
	}
}

// details is a session's name and what is known about it, as much as fits.
func (h *host) details(name []span, room int) []span {
	add := func(ss ...span) {
		if spansWidth(name)+spansWidth(ss) <= room {
			name = append(name, ss...)
		}
	}
	if h.info == nil {
		return name
	}
	apart := rep(" ", gap)
	k, cmd, when, exit := h.info.status()
	if cmd != "" {
		add(span{marks[k].c.f, apart + marks[k].glyph + " "}, span{dim.f, clip(cmd, max(8, room/3))})
	}
	if exit != "" {
		add(span{red.f, "  " + exit})
	}
	if when != "" {
		add(span{faint.f, "  " + when})
	}
	if n := h.info.note(); n != "" {
		add(span{text.f, apart + n})
	}
	dir := h.term.Cwd
	if dir == "" {
		dir = h.info.Cwd
	}
	add(span{faint.f, apart + h.m.short(dir)})
	add(span{faint.f, apart + "up " + h.info.uptime()})
	return name
}

// busy is what goes on instead of the usual, and its keys; nil when nothing does.
func (h *host) busy() (say []span, keys string) {
	switch {
	case !h.cut.IsZero():
		e, _ := h.why.(*linkError)
		switch {
		case e != nil && e.SignIn:
			return []span{{dim.f, "it wants you to sign in"}}, "⏎ sign in   esc leave"
		case h.why != nil:
			say = []span{{dim.f, "   " + h.why.Error()}}
		}
		if !h.seen {
			return append([]span{{dim.f, "connecting…"}}, say...), "esc leave"
		}
		return append([]span{{red.f, "connection lost " + span_(time.Since(h.cut)) + " ago"}, {dim.f, "   it keeps running there"}}, say...), "⏎ try now   esc leave"
	case h.prompt != nil:
		keys = "⏎ ok   esc cancel"
		if h.find != nil {
			keys = "no matches   esc"
			if n := len(h.find.hits); n > 0 {
				keys = itoa(h.find.i+1) + " of " + itoa(n) + "   ↑↓ next   ⏎ keep   esc"
			} else if h.prompt.text == "" {
				keys = "esc"
			}
		}
		return []span{{blue.f, h.prompt.label + " "}, {bright.f, h.prompt.text + "▏"}}, keys
	case h.help != nil:
		return []span{{dim.f, "all keys"}}, "esc back"
	case h.offset > 0 && h.find != nil && len(h.find.hits) > 0:
		return []span{{blue.f, "match " + itoa(h.find.i+1) + " of " + itoa(len(h.find.hits))}}, "n N next   q back"
	case h.offset > 0:
		return []span{{blue.f, "↑ " + plural(h.offset, "line")}}, "q or type to go back"
	case h.msg != "":
		return []span{{text.f, h.msg}}, ""
	}
	return nil, ""
}

func (h *host) render() {
	t := h.term
	f := newFrame(h.rows, h.cols)
	h.bar(f)
	h.hits = f.hits
	if h.shown == nil {
		h.shown = make([]string, h.rows)
		for i := range h.shown {
			h.shown[i] = "\x00"
		}
		h.full = true
	}
	first := h.base() - h.offset
	if h.help != nil {
		h.help.draw(f, h.top+1, h.rows-1)
	}
	over := map[int]bool{}
	if h.menu != nil {
		h.menu.draw(f)
		for y := h.menu.y; y < h.menu.y+h.menu.h; y++ {
			over[y] = true
		}
	}
	var b strings.Builder
	for y := 0; y < h.rows; y++ {
		i := y - h.top
		if i >= 0 && !h.full && h.offset == 0 && !t.Dirty[i] && !over[y] {
			continue
		}
		s := ""
		if i >= 0 && h.help == nil {
			s = h.rowText(first+i) + "\x1b[0m"
		}
		s += f.rows[y].String()
		if s != h.shown[y] {
			b.WriteString("\x1b[" + strconv.Itoa(y+1) + ";1H\x1b[0m\x1b[2K" + s)
			h.shown[y] = s
		}
	}
	clear(t.Dirty)
	h.full = h.menu != nil // rows a menu covered are looked at again when it goes
	cursor := "\x1b[?25l"
	if h.offset == 0 && t.CursorVisible && h.menu == nil && h.help == nil && h.prompt == nil && h.cut.IsZero() {
		cursor = "\x1b[" + strconv.Itoa(t.G.Cy+h.top+1) + ";" + strconv.Itoa(t.G.Cx+1) + "H\x1b[?25h"
	}
	h.screen.write("\x1b[?2026h\x1b[?25l" + b.String() + cursor + "\x1b[?2026l")
}

// rowText is a line of the session as it is drawn: its styles, the selection, the matches.
func (h *host) rowText(n int) string {
	t, r := h.term, h.line(n)
	end := min(len(r), h.cols)
	var lo, hi = 1, 0
	if h.anchor != nil && h.moved {
		if a, b := h.selRange(); a[0] <= n && n <= b[0] {
			lo, hi = 0, end-1
			if n == a[0] {
				lo = a[1]
			}
			if n == b[0] {
				hi = b[1]
			}
		}
	}
	if hi < lo {
		for end > 0 && r[end-1] == (vt.Cell{R: ' '}) {
			end--
		}
	}
	var b strings.Builder
	last := [2]int32{-1, 0}
	for x := 0; x < end; x++ {
		c := r[x]
		if c.R == 0 {
			continue
		}
		how := int32(0)
		if lo <= x && x <= hi {
			how = 1
		}
		if h.find != nil {
			for i, m := range h.find.hits {
				if m[0] == n && m[1] <= x && x <= m[2] {
					how = 2
					if i == h.find.i {
						how = 3
					}
				}
			}
		}
		if key := [2]int32{c.St, how}; key != last {
			last = key
			s, ok := h.sgr[key]
			if !ok {
				st := t.Styles[c.St]
				if how == 1 {
					st.Flags ^= vt.Reverse
				}
				s = st.SGR()
				if how == 2 {
					s += bright.f + menuOn.b
				} else if how == 3 {
					s += ink.f + blue.b
				}
				h.sgr[key] = s
			}
			b.WriteString(s)
		}
		s := t.Text(c)
		b.WriteString(s)
		if c.R < 0 && (strings.Contains(s, "\ufe0f") || strings.Contains(s, "\u200d")) {
			next := x + 2 // terminals disagree on how wide joined emoji are: say where the next cell is
			if x+1 < end && r[x+1].R == 0 {
				next++
			}
			b.WriteString("\x1b[" + strconv.Itoa(next) + "G")
		}
	}
	return b.String()
}
