package app

import (
	"bytes"
	"encoding/base64"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/StanHXY/MyZMX/sys"
)

func command(argv []string) *exec.Cmd { return exec.Command(argv[0], argv[1:]...) }

// screen is the terminal, held for a whole visit: raw mode, the alternate screen, one
// reader of what is typed, and what is on every row.
type screen struct {
	old        syscall.Termios
	rows, cols int
	drawn      []string
	typed      chan []byte
	resized    chan bool
	dirty      chan bool // something changed: draw
	gone       chan bool // the window closed
	paused     atomic.Bool
	idle       atomic.Bool // the reader has seen paused
	focused    bool
}

const mouseOn, mouseOff = "\x1b[?1003h\x1b[?1006h", "\x1b[?1003l\x1b[?1006l"

func openScreen() (*screen, error) {
	old, err := sys.GetTerm(os.Stdin)
	if err != nil {
		return nil, err
	}
	s := &screen{old: old, typed: make(chan []byte), resized: make(chan bool, 1),
		dirty: make(chan bool, 1), gone: make(chan bool), focused: true}
	s.raw()
	s.measure()
	s.write("\x1b[?1049h\x1b[?25l" + mouseOn + "\x1b[?1004h")
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGWINCH, syscall.SIGHUP, syscall.SIGTERM)
	var once atomic.Bool
	hangUp := func() {
		if once.CompareAndSwap(false, true) {
			close(s.gone)
		}
	}
	go func() {
		for g := range sig {
			if g != syscall.SIGWINCH {
				hangUp()
			} else {
				poke(s.resized)
			}
		}
	}()
	go s.read(hangUp)
	return s, nil
}

func poke(c chan bool) {
	select {
	case c <- true:
	default:
	}
}

func (s *screen) raw() { sys.SetTerm(os.Stdin, sys.Raw(s.old, 2)) }

// read hands on what is typed. Reads come back empty five times a second, which is when it
// notices a pause, and that something put the terminal back in line mode.
func (s *screen) read(hangUp func()) {
	buf, empty := make([]byte, 4096), 0
	for {
		if s.paused.Load() {
			s.idle.Store(true)
			time.Sleep(20 * time.Millisecond)
			continue
		}
		s.idle.Store(false)
		at := time.Now()
		n, err := syscall.Read(0, buf)
		switch {
		case n > 0:
			empty = 0
			s.typed <- append([]byte(nil), buf[:n]...)
		case err != nil && err != syscall.EINTR && err != syscall.EAGAIN:
			hangUp()
			return
		case err == nil:
			if t, e := sys.GetTerm(os.Stdin); e == nil && sys.Cooked(t) && !s.paused.Load() {
				s.raw() // a child did that: no key would ever reach us
				s.write(mouseOn)
			}
			if time.Since(at) > 50*time.Millisecond {
				empty = 0
			} else if empty++; empty > 20 { // a closed terminal is always ready, with nothing
				hangUp()
				return
			}
		}
	}
}

func (s *screen) measure() {
	s.rows, s.cols = 24, 80
	if z, err := sys.GetSize(os.Stdout); err == nil && z.Rows > 0 && z.Cols > 0 {
		s.rows, s.cols = int(z.Rows), int(z.Cols)
	}
}

func (s *screen) write(b string) { os.Stdout.WriteString(b) }

func (s *screen) close() {
	s.paused.Store(true)
	s.write(mouseOff + "\x1b[?1004l\x1b[0m\x1b[?25h\x1b[?1049l")
	sys.SetTerm(os.Stdin, s.old)
}

// aside gives the terminal to something else for a moment (ssh asking for a password).
func (s *screen) aside(f func()) {
	s.paused.Store(true)
	for i := 0; i < 50 && !s.idle.Load(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	s.write(mouseOff + "\x1b[?1004l\x1b[0m\x1b[?25h\x1b[?1049l")
	sys.SetTerm(os.Stdin, s.old)
	f()
	s.raw()
	s.write("\x1b[?1049h\x1b[?25l" + mouseOn + "\x1b[?1004h")
	s.drawn = nil
	s.paused.Store(false)
}

func (s *screen) copy(t string) {
	s.write("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(t)) + "\a")
	go clipboard(t)
}

// ---------------------------------------------------------------- drawing

// action is what a place on the screen, a key or a menu item does.
type action struct{ do, a, b string }

type hit struct {
	y, x0, x1 int
	act       action
}

type frame struct {
	rows []strings.Builder
	hits []hit
	h, w int
}

func newFrame(h, w int) *frame { return &frame{rows: make([]strings.Builder, h), h: h, w: w} }

func (f *frame) put(y, x int, style, text string) {
	if y >= 0 && y < f.h && x < f.w && text != "" {
		f.rows[y].WriteString("\x1b[" + strconv.Itoa(x+1) + "G" + style + text + reset)
	}
}

func (f *frame) fill(y, x, w int, c colour) { f.put(y, x, c.b, rep(" ", min(w, f.w-x))) }

func (f *frame) spans(y, x int, back string, ss []span) int {
	for _, s := range ss {
		f.put(y, x, back+s.style, s.text)
		x += width(s.text)
	}
	return x
}

func (f *frame) hot(y, x0, x1 int, a action) { f.hits = append(f.hits, hit{y, x0, x1, a}) }

// on is what is at a cell; the last thing drawn there wins.
func (f *frame) on(x, y int) (action, bool) {
	for i := len(f.hits) - 1; i >= 0; i-- {
		if h := f.hits[i]; h.y == y && h.x0 <= x && x < h.x1 {
			return h.act, true
		}
	}
	return action{}, false
}

// show sends the rows that differ from what is on the screen.
func (s *screen) show(f *frame) {
	var b strings.Builder
	if len(s.drawn) != f.h {
		b.WriteString("\x1b[0m\x1b[2J")
		s.drawn = make([]string, f.h)
	}
	for y := range f.rows {
		if r := f.rows[y].String(); r != s.drawn[y] {
			b.WriteString("\x1b[" + strconv.Itoa(y+1) + ";1H\x1b[0m\x1b[2K" + r)
			s.drawn[y] = r
		}
	}
	if b.Len() > 0 {
		s.write("\x1b[?2026h\x1b[?25l" + b.String() + "\x1b[?2026l")
	}
}

// ---------------------------------------------------------------- input

type mouse struct {
	b, x, y int
	press   bool
}

func (m mouse) motion() bool { return m.b&32 != 0 }
func (m mouse) wheel() int { // -1 up, 1 down, 0 no wheel
	if m.b&64 == 0 || m.b&2 != 0 {
		return 0
	}
	return m.b&1*2 - 1
}
func (m mouse) button() int { return m.b & 3 }

// event is a key by name ("up", "enter", "esc"), typed text, or the mouse.
type event struct {
	key   string
	typed bool
	mouse *mouse
}

var (
	mouseSeq = regexp.MustCompile(`^\x1b\[<(\d+);(\d+);(\d+)([Mm])`)
	oneSeq   = regexp.MustCompile(`(?s)^\x1b(\[[0-9;:<=>?]*[ -/]*[@-~]|O.|[\]P_^X][^\x07\x1b]*(\x07|\x1b\\)|[^\x1b\[O\]P_^X])`)
	cutSeq   = regexp.MustCompile(`\x1b(\[[0-9;:<=>?]*[ -/]*|O|[\]P_^X][^\x07\x1b]*\x1b?)?$`)
	keyNames = map[string]string{"\x1b[A": "up", "\x1bOA": "up", "\x1b[B": "down", "\x1bOB": "down",
		"\x1b[C": "right", "\x1bOC": "right", "\x1b[D": "left", "\x1bOD": "left", "\x1b[5~": "pgup",
		"\x1b[6~": "pgdn", "\x1b[I": "focus", "\x1b[O": "blur", "\r": "enter", "\n": "enter",
		"\x7f": "bs", "\x08": "bs", "\x15": "clear", // Ctrl+U, and Cmd+Backspace in Ghostty
		"\x1b": "esc", "\x03": "esc", "\x1c": "quit", osc("leave"): "quit"}
)

// uncut splits off a sequence, or a character, that the read stopped in the middle of.
func uncut(p []byte) (whole, rest []byte) {
	if i := cutSeq.FindIndex(p); i != nil {
		return p[:i[0]], p[i[0]:]
	}
	for n := 1; n <= 3 && n <= len(p); n++ {
		if c := p[len(p)-n]; c >= 0xc0 {
			if need := bits(c); need > n {
				return p[:len(p)-n], p[len(p)-n:]
			}
			break
		} else if c < 0x80 {
			break
		}
	}
	return p, nil
}

func bits(c byte) int {
	switch {
	case c >= 0xf0:
		return 4
	case c >= 0xe0:
		return 3
	}
	return 2
}

func parseMouse(p []byte) (*mouse, int) {
	m := mouseSeq.FindSubmatch(p)
	if m == nil {
		return nil, 0
	}
	n := func(i int) int { v, _ := strconv.Atoi(string(m[i])); return v }
	return &mouse{n(1), n(2) - 1, n(3) - 1, m[4][0] == 'M'}, len(m[0])
}

// events reads input as the pages take it. Answers the terminal gives to a program's
// queries (OSC, DCS) are dropped: nobody here typed them.
func events(p []byte) (out []event) {
	for len(p) > 0 {
		if p[0] == 0x1b {
			if m, n := parseMouse(p); m != nil {
				out, p = append(out, event{mouse: m}), p[n:]
				continue
			}
			seq := oneSeq.Find(p)
			if seq == nil {
				seq = p[:1]
				if len(p) == 1 {
					out = append(out, event{key: "esc"})
				}
			} else if name := keyNames[string(seq)]; name != "" {
				out = append(out, event{key: name})
			}
			p = p[len(seq):]
			continue
		}
		if name := keyNames[string(p[:1])]; name != "" {
			out, p = append(out, event{key: name}), p[1:]
			continue
		}
		n := bytes.IndexFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f })
		if n == 0 {
			p = p[1:]
			continue
		} else if n < 0 {
			n = len(p)
		}
		out, p = append(out, event{key: string(p[:n]), typed: true}), p[n:]
	}
	return out
}

// typist turns reads into whole events, waiting a moment for the end of a cut sequence.
type typist struct {
	rest  []byte
	timer <-chan time.Time
	all   bool // for a program: everything typed reaches it
}

func (t *typist) feed(p []byte) []byte {
	p, t.rest = uncut(append(t.rest, p...))
	t.rest = append([]byte(nil), t.rest...)
	t.timer = nil
	if len(t.rest) > 0 && t.rest[0] == 0x1b { // the rest of a character always comes
		t.timer = time.After(50 * time.Millisecond)
	}
	return p
}

// late is what never got its end: a lone Esc is the key; the rest of a sequence is nothing.
func (t *typist) late() []byte {
	p := t.rest
	t.rest, t.timer = nil, nil
	if t.all || string(p) == "\x1b" {
		return p
	}
	return nil
}
