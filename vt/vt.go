// Package vt is the screen model: a program's output goes in through Feed; the screen, the
// scrollback and the cursor come out. What isn't about the screen (queries, titles, input
// modes) is handed to Forward; answers that depend on this screen go back through Reply.
package vt

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

const historyMax = 10000

// Style flags.
const (
	Bold = 1 << iota
	Dim
	Italic
	Underline
	Blink
	Reverse
	Hidden
	Strike
	Overline
)

// Colour: 0 is the default, 1+n an indexed colour, rgbBit|0xRRGGBB a direct one.
type Colour uint32

const rgbBit Colour = 1 << 31

type Style struct {
	Fg, Bg, UlColour Colour
	Flags            uint16
	UlStyle          uint8
}

// Cell: R is the character, 0 the right half of a wide one, negative -1-i the i-th joined
// cluster (a letter with accents, a joined emoji).
type Cell struct {
	R  rune
	St int32
}

type row = []Cell

type savedCursor struct {
	y, x     int
	style    Style
	origin   bool
	charsets [2]byte
	gl       int
	pending  bool
}

type Grid struct {
	Rows     []row
	Cy, Cx   int
	top, bot int
	pending  bool
	saved    *savedCursor
}

type Terminal struct {
	Forward, Reply, App func(string)
	Rows, Cols          int
	Styles              []Style
	ids                 map[Style]int32
	clusters            []string
	clusterID           map[string]rune
	primary, alt, G     *Grid
	History             []row
	Dropped             int
	Dirty               []bool
	rest                []byte
	style               Style
	sid                 int32
	autowrap, origin    bool
	insert, newline     bool
	CursorVisible       bool
	charsets            [2]byte
	gl                  int
	tabs                []bool
	last                rune
	Mouse               map[int]bool
	CursorKeys          bool
	Bracketed, MouseSgr bool
	Focus, AltScroll    bool
	Sync                bool
	Cwd, Title          string
}

func newGrid(rows, cols int, blank int32) *Grid {
	g := &Grid{bot: rows - 1, Rows: make([]row, rows)}
	for i := range g.Rows {
		g.Rows[i] = blankRow(cols, blank)
	}
	return g
}

func blankRow(cols int, st int32) row {
	r := make(row, cols)
	for i := range r {
		r[i] = Cell{' ', st}
	}
	return r
}

func New(rows, cols int) *Terminal {
	nop := func(string) {}
	t := &Terminal{Forward: nop, Reply: nop, App: nop, Rows: rows, Cols: cols,
		Styles: []Style{{}}, ids: map[Style]int32{{}: 0}, clusterID: map[string]rune{},
		Mouse: map[int]bool{}, AltScroll: true, Dirty: make([]bool, rows)}
	t.primary, t.alt = newGrid(rows, cols, 0), newGrid(rows, cols, 0)
	t.G = t.primary
	t.resetModes()
	t.markAll()
	return t
}

func (t *Terminal) resetModes() {
	t.style, t.sid = Style{}, 0
	t.autowrap, t.origin, t.insert, t.newline = true, false, false, false
	t.CursorVisible = true
	t.charsets, t.gl = [2]byte{'B', 'B'}, 0
	t.tabs = make([]bool, t.Cols)
	for i := 0; i < t.Cols; i += 8 {
		t.tabs[i] = true
	}
	t.last = 0
}

func (t *Terminal) InAlt() bool { return t.G == t.alt }

func (t *Terminal) setStyle(s Style) {
	t.style = s
	id, ok := t.ids[s]
	if !ok {
		id = int32(len(t.Styles))
		t.ids[s] = id
		t.Styles = append(t.Styles, s)
	}
	t.sid = id
}

// blank is the style of an erased cell: the current background, nothing else.
func (t *Terminal) blank() int32 {
	if t.style.Bg == 0 {
		return 0
	}
	s, id := t.style, t.sid
	t.setStyle(Style{Bg: s.Bg})
	b := t.sid
	t.style, t.sid = s, id
	return b
}

func (t *Terminal) markAll() { t.mark(0, t.Rows-1) }
func (t *Terminal) mark(a, b int) {
	for y := max(0, a); y <= b && y < t.Rows; y++ {
		t.Dirty[y] = true
	}
}

// Text is what a cell shows.
func (t *Terminal) Text(c Cell) string {
	switch {
	case c.R > 0:
		return string(c.R)
	case c.R < 0:
		return t.clusters[-1-c.R]
	}
	return ""
}

// Feed takes a program's output, cut anywhere.
func (t *Terminal) Feed(p []byte) {
	if len(t.rest) > 0 {
		p = append(t.rest, p...)
		t.rest = nil
	}
	for i := 0; i < len(p); {
		c := p[i]
		if c >= 0x20 && c < 0x7f { // the common case, a run of plain text
			j := i + 1
			for j < len(p) && p[j] >= 0x20 && p[j] < 0x7f {
				j++
			}
			t.printASCII(p[i:j])
			i = j
			continue
		}
		if c == 0x1b {
			n := t.escape(p[i:])
			if n == 0 {
				if len(p)-i < 65536 {
					t.rest = append([]byte(nil), p[i:]...)
					return
				}
				n = 1
			}
			i += n
			continue
		}
		if c < 0x20 || c == 0x7f {
			t.control(c)
			i++
			continue
		}
		if !utf8.FullRune(p[i:]) {
			t.rest = append([]byte(nil), p[i:]...)
			return
		}
		r, n := utf8.DecodeRune(p[i:])
		if r >= 0xa0 {
			t.print(r)
			t.last = r
		}
		i += n
	}
}

// ---------------------------------------------------------------- printing

func (t *Terminal) printASCII(s []byte) {
	g := t.G
	if t.insert || t.charsets[t.gl] == '0' {
		for _, b := range s {
			r := rune(b)
			if t.charsets[t.gl] == '0' {
				r = decGraphic(r)
			}
			t.print(r)
			t.last = r
		}
		return
	}
	t.last = rune(s[len(s)-1])
	for len(s) > 0 {
		if g.pending {
			t.wrap()
		}
		room := t.Cols - g.Cx
		if !t.autowrap && len(s) > room {
			s = append(append([]byte(nil), s[:room-1]...), s[len(s)-1])
		}
		n := min(room, len(s))
		r := g.Rows[g.Cy]
		t.halves(r, g.Cx, g.Cx+n-1)
		dst := r[g.Cx : g.Cx+n]
		for i, b := range s[:n] {
			dst[i] = Cell{rune(b), t.sid}
		}
		t.Dirty[g.Cy] = true
		s = s[n:]
		if g.Cx+n >= t.Cols {
			g.Cx, g.pending = t.Cols-1, t.autowrap
		} else {
			g.Cx += n
		}
	}
}

func (t *Terminal) print(r rune) {
	g, w := t.G, Width(r)
	if w == 0 {
		x := g.Cx - 1
		if g.pending {
			x = g.Cx
		}
		if x < 0 {
			return
		}
		cells := g.Rows[g.Cy]
		if cells[x].R == 0 && x > 0 {
			x--
		}
		s := t.Text(cells[x]) + string(r)
		id, ok := t.clusterID[s]
		if !ok {
			t.clusters = append(t.clusters, s)
			id = rune(-len(t.clusters))
			t.clusterID[s] = id
		}
		cells[x].R = id
		t.Dirty[g.Cy] = true
		return
	}
	if g.pending {
		t.wrap()
	}
	if w == 2 && g.Cx == t.Cols-1 {
		if t.Cols < 2 || !t.autowrap {
			return
		}
		g.Rows[g.Cy][g.Cx].R = ' '
		t.wrap()
	}
	if t.insert {
		t.insertChars(w)
	}
	cells, x := g.Rows[g.Cy], g.Cx
	t.halves(cells, x, x+w-1)
	cells[x] = Cell{r, t.sid}
	if w == 2 {
		cells[x+1] = Cell{0, t.sid}
	}
	t.Dirty[g.Cy] = true
	if x+w >= t.Cols {
		g.Cx, g.pending = t.Cols-1, t.autowrap
	} else {
		g.Cx = x + w
	}
}

// halves blanks what is left of wide characters that writing cells a..b cuts in two.
func (t *Terminal) halves(r row, a, b int) {
	if r[a].R == 0 && a > 0 {
		r[a-1].R = ' '
	}
	if b+1 < len(r) && r[b+1].R == 0 {
		r[b+1].R = ' '
	}
}

func (t *Terminal) wrap() {
	t.G.pending = false
	t.G.Cx = 0
	t.index()
}

// ---------------------------------------------------------------- movement

func (t *Terminal) index() {
	g := t.G
	g.pending = false
	if g.Cy == g.bot {
		t.scrollUp(1, g.top, g.bot, true)
	} else if g.Cy < t.Rows-1 {
		g.Cy++
	}
}

func (t *Terminal) reverseIndex() {
	g := t.G
	g.pending = false
	if g.Cy == g.top {
		t.scrollDown(1, g.top, g.bot)
	} else if g.Cy > 0 {
		g.Cy--
	}
}

func (t *Terminal) scrollUp(n, top, bot int, keep bool) {
	g := t.G
	n = max(0, min(n, bot-top+1))
	st := t.blank()
	for ; n > 0; n-- {
		first := g.Rows[top]
		copy(g.Rows[top:bot], g.Rows[top+1:bot+1])
		if keep && g == t.primary && top == 0 {
			t.History = append(t.History, first)
			g.Rows[bot] = blankRow(t.Cols, st)
		} else { // reuse the row
			for i := range first {
				first[i] = Cell{' ', st}
			}
			g.Rows[bot] = first
		}
	}
	if over := len(t.History) - historyMax; over > historyMax/4 { // in batches: moving is O(n)
		t.History = append(t.History[:0:0], t.History[over:]...)
		t.Dropped += over
	}
	t.mark(top, bot)
}

func (t *Terminal) scrollDown(n, top, bot int) {
	g := t.G
	n = max(0, min(n, bot-top+1))
	st := t.blank()
	for ; n > 0; n-- {
		last := g.Rows[bot]
		copy(g.Rows[top+1:bot+1], g.Rows[top:bot])
		for i := range last {
			last[i] = Cell{' ', st}
		}
		g.Rows[top] = last
	}
	t.mark(top, bot)
}

func clamp(v, lo, hi int) int { return max(lo, min(hi, v)) }

func (t *Terminal) moveTo(y, x int) {
	g := t.G
	if t.origin {
		y = clamp(y+g.top, g.top, g.bot)
	}
	g.Cy, g.Cx, g.pending = clamp(y, 0, t.Rows-1), clamp(x, 0, t.Cols-1), false
}

func (t *Terminal) moveY(d int) {
	g := t.G
	y := g.Cy + d
	if d < 0 && g.Cy >= g.top {
		y = max(g.top, y)
	} else if d > 0 && g.Cy <= g.bot {
		y = min(g.bot, y)
	}
	g.Cy, g.pending = clamp(y, 0, t.Rows-1), false
}

// ---------------------------------------------------------------- editing

func (t *Terminal) erase(y, a, b int) {
	a, b = max(0, a), min(t.Cols, b)
	if a >= b {
		return
	}
	r, st := t.G.Rows[y], t.blank()
	t.halves(r, a, b-1)
	for i := a; i < b; i++ {
		r[i] = Cell{' ', st}
	}
	t.Dirty[y] = true
}

func (t *Terminal) insertChars(n int) {
	g := t.G
	r, x := g.Rows[g.Cy], g.Cx
	n = min(n, t.Cols-x)
	if r[x].R == 0 && x > 0 {
		r[x-1].R, r[x].R = ' ', ' '
	}
	copy(r[x+n:], r[x:t.Cols-n])
	st := t.blank()
	for i := x; i < x+n; i++ {
		r[i] = Cell{' ', st}
	}
	if l := &r[t.Cols-1]; l.R != 0 { // its right half fell off the edge
		if first, _ := utf8.DecodeRuneInString(t.Text(*l)); Width(first) == 2 {
			l.R = ' '
		}
	}
	t.Dirty[g.Cy] = true
}

func (t *Terminal) deleteChars(n int) {
	g := t.G
	r, x := g.Rows[g.Cy], g.Cx
	n = min(n, t.Cols-x)
	if r[x].R == 0 && x > 0 {
		r[x-1].R = ' '
	}
	copy(r[x:], r[x+n:])
	st := t.blank()
	for i := t.Cols - n; i < t.Cols; i++ {
		r[i] = Cell{' ', st}
	}
	if r[x].R == 0 {
		r[x].R = ' '
	}
	t.Dirty[g.Cy] = true
}

func (t *Terminal) eraseDisplay(mode int) {
	g := t.G
	switch mode {
	case 0:
		t.erase(g.Cy, g.Cx, t.Cols)
		for y := g.Cy + 1; y < t.Rows; y++ {
			t.erase(y, 0, t.Cols)
		}
	case 1:
		for y := 0; y < g.Cy; y++ {
			t.erase(y, 0, t.Cols)
		}
		t.erase(g.Cy, 0, g.Cx+1)
	case 2:
		for y := 0; y < t.Rows; y++ {
			t.erase(y, 0, t.Cols)
		}
	case 3:
		if g == t.primary {
			t.Dropped += len(t.History)
			t.History = nil
		}
	}
	g.pending = false
}

func (t *Terminal) eraseLine(mode int) {
	g := t.G
	switch mode {
	case 0:
		t.erase(g.Cy, g.Cx, t.Cols)
	case 1:
		t.erase(g.Cy, 0, g.Cx+1)
	case 2:
		t.erase(g.Cy, 0, t.Cols)
	}
	g.pending = false
}

// ---------------------------------------------------------------- controls

func (t *Terminal) control(c byte) {
	g := t.G
	switch c {
	case '\r':
		g.Cx, g.pending = 0, false
	case '\n', 0x0b, 0x0c:
		if t.newline {
			g.Cx = 0
		}
		t.index()
	case 0x08:
		g.pending = false
		g.Cx = max(0, g.Cx-1)
	case '\t':
		t.tab(1)
	case 0x07:
		t.Forward("\a")
	case 0x0e:
		t.gl = 1
	case 0x0f:
		t.gl = 0
	}
}

func (t *Terminal) tab(n int) { // at the last column it stays about to wrap
	for g := t.G; n > 0 && g.Cx < t.Cols-1; n-- {
		for g.Cx++; g.Cx < t.Cols-1 && !t.tabs[g.Cx]; g.Cx++ {
		}
	}
}

func (t *Terminal) backTab(n int) {
	g := t.G
	for ; n > 0 && g.Cx > 0; n-- {
		for g.Cx--; g.Cx > 0 && !t.tabs[g.Cx]; g.Cx-- {
		}
	}
	g.pending = false
}

// escape handles one sequence at the start of p and returns its length, or 0 when it is
// cut off.
func (t *Terminal) escape(p []byte) int {
	if len(p) < 2 {
		return 0
	}
	switch c := p[1]; {
	case c == '[':
		i := 2
		for i < len(p) && p[i] >= 0x30 && p[i] <= 0x3f {
			i++
		}
		j := i
		for j < len(p) && p[j] >= 0x20 && p[j] <= 0x2f {
			j++
		}
		if j == len(p) {
			return 0
		}
		if p[j] < 0x40 || p[j] > 0x7e {
			return 1
		}
		t.csi(string(p[2:i]), string(p[i:j]), p[j], p[:j+1])
		return j + 1
	case c == ']' || c == 'P' || c == '_' || c == '^' || c == 'X':
		for i := 2; i < len(p); i++ {
			if p[i] == 0x07 && c == ']' {
				t.osc(string(p[2:i]), string(p[:i+1]))
				return i + 1
			}
			if p[i] == 0x1b {
				if i+1 == len(p) {
					return 0
				}
				if p[i+1] == '\\' {
					if c == ']' {
						t.osc(string(p[2:i]), string(p[:i+2]))
					} else if strings.HasPrefix(string(p[:i]), "\x1bP+q") {
						t.Forward(string(p[:i+2]))
					}
					return i + 2
				}
				if c == ']' {
					return 1
				}
			}
		}
		return 0
	default:
		i := 1
		for i < len(p) && p[i] >= 0x20 && p[i] <= 0x2f {
			i++
		}
		if i == len(p) {
			return 0
		}
		if p[i] < 0x30 || p[i] > 0x7e {
			return 1
		}
		t.esc(string(p[1:i]), p[i])
		return i + 1
	}
}

func (t *Terminal) esc(inter string, f byte) {
	g := t.G
	if inter != "" {
		switch {
		case inter == "(" || inter == ")":
			set := byte('B')
			if f == '0' {
				set = '0'
			}
			t.charsets[int(inter[0]-'(')] = set
		case inter == "#" && f == '8':
			for _, r := range g.Rows {
				for x := range r {
					r[x] = Cell{'E', 0}
				}
			}
			t.markAll()
		}
		return
	}
	switch f {
	case '7':
		t.save()
	case '8':
		t.restore()
	case 'D':
		t.index()
	case 'E':
		g.Cx = 0
		t.index()
	case 'M':
		t.reverseIndex()
	case 'H':
		t.tabs[g.Cx] = true
	case 'c':
		t.reset()
	case '=', '>':
		t.Forward("\x1b" + string(rune(f)))
	}
}

func (t *Terminal) save() { // autowrap stays out of it, as in xterm and Ghostty
	g := t.G
	g.saved = &savedCursor{g.Cy, g.Cx, t.style, t.origin, t.charsets, t.gl, g.pending}
}

func (t *Terminal) restore() {
	g, s := t.G, t.G.saved
	if s == nil {
		g.Cy, g.Cx, t.origin, g.pending = 0, 0, false, false
		return
	}
	t.origin, t.charsets, t.gl = s.origin, s.charsets, s.gl
	t.setStyle(s.style)
	g.Cy, g.Cx, g.pending = min(s.y, t.Rows-1), min(s.x, t.Cols-1), s.pending
}

func (t *Terminal) reset() {
	t.primary, t.alt = newGrid(t.Rows, t.Cols, 0), newGrid(t.Rows, t.Cols, 0)
	t.G = t.primary
	t.resetModes()
	t.Mouse = map[int]bool{}
	t.MouseSgr, t.CursorKeys, t.Bracketed, t.Sync = false, false, false, false
	t.markAll()
	t.Forward("\x1b[?1l\x1b>\x1b[?2004l\x1b[?1004l\x1b[<99u\x1b[>4m\x1b[0 q")
}

// ---------------------------------------------------------------- CSI

func (t *Terminal) csi(params, inter string, f byte, raw []byte) {
	var priv byte
	if params != "" && strings.IndexByte("?><=", params[0]) >= 0 {
		priv, params = params[0], params[1:]
	}
	if priv == '>' || priv == '<' || priv == '=' || priv == '?' && (f == 'u' || f == 'p') ||
		inter != "" && inter != " " && inter != "!" && f == 'p' || inter == " " && f == 'q' {
		t.Forward(string(raw))
		return
	}
	g := t.G
	if inter != "" {
		if inter == "!" && f == 'p' {
			t.resetModes()
			g.top, g.bot, g.saved = 0, t.Rows-1, nil
		}
		return
	}
	if f == 'm' && priv == 0 {
		t.sgr(params)
		return
	}
	var buf [16]int
	ps := buf[:0]
	if params != "" {
		v := 0
		for i := 0; i <= len(params); i++ {
			if i == len(params) || params[i] == ';' || params[i] == ':' {
				ps = append(ps, v)
				v = 0
			} else if params[i] >= '0' && params[i] <= '9' && v < 100000 {
				v = v*10 + int(params[i]-'0')
			}
		}
	}
	arg := func(i, def int) int {
		if i < len(ps) && ps[i] != 0 {
			return ps[i]
		}
		return def
	}
	n := arg(0, 1)
	if priv == '?' {
		switch f {
		case 'h', 'l':
			for _, m := range ps {
				t.mode(m, f == 'h')
			}
		case 'n':
			if len(ps) > 0 && ps[0] == 6 {
				t.position("?")
			}
		case 'J':
			t.eraseDisplay(arg(0, 0))
		case 'K':
			t.eraseLine(arg(0, 0))
		}
		return
	}
	switch f {
	case 'H', 'f':
		t.moveTo(n-1, arg(1, 1)-1)
	case 'A':
		t.moveY(-n)
	case 'B', 'e':
		t.moveY(n)
	case 'C', 'a':
		g.Cx, g.pending = min(t.Cols-1, g.Cx+n), false
	case 'D':
		g.Cx, g.pending = max(0, g.Cx-n), false
	case 'E':
		t.moveY(n)
		g.Cx = 0
	case 'F':
		t.moveY(-n)
		g.Cx = 0
	case 'G', '`':
		g.Cx, g.pending = clamp(n-1, 0, t.Cols-1), false
	case 'd':
		y := n - 1
		if t.origin {
			y += g.top
		}
		g.Cy, g.pending = clamp(y, 0, t.Rows-1), false
	case 'J':
		t.eraseDisplay(arg(0, 0))
	case 'K':
		t.eraseLine(arg(0, 0))
	case 'X':
		t.erase(g.Cy, g.Cx, g.Cx+n)
		g.pending = false
	case '@':
		t.insertChars(n)
		g.pending = false
	case 'P':
		t.deleteChars(n)
		g.pending = false
	case 'L':
		if g.top <= g.Cy && g.Cy <= g.bot {
			t.scrollDown(n, g.Cy, g.bot)
			g.Cx = 0
		}
	case 'M':
		if g.top <= g.Cy && g.Cy <= g.bot {
			t.scrollUp(n, g.Cy, g.bot, false)
			g.Cx = 0
		}
	case 'S':
		t.scrollUp(n, g.top, g.bot, true)
	case 'T':
		if len(ps) <= 1 {
			t.scrollDown(n, g.top, g.bot)
		}
	case 'r':
		top, bot := n-1, arg(1, t.Rows)-1
		if 0 <= top && top < bot && bot < t.Rows {
			g.top, g.bot = top, bot
		} else if len(ps) == 0 {
			g.top, g.bot = 0, t.Rows-1
		}
		t.moveTo(0, 0)
	case 's':
		if len(ps) == 0 {
			t.save()
		}
	case 'u':
		if len(ps) == 0 {
			t.restore()
		}
	case 'I':
		t.tab(n)
	case 'Z':
		t.backTab(n)
	case 'g':
		if arg(0, 0) == 0 {
			t.tabs[g.Cx] = false
		} else if ps[0] == 3 {
			clear(t.tabs)
		}
	case 'b':
		for i := min(n, 1000); i > 0 && t.last != 0; i-- {
			t.print(t.last)
		}
	case 'h', 'l':
		for _, m := range ps {
			switch m {
			case 4:
				t.insert = f == 'h'
			case 20:
				t.newline = f == 'h'
			}
		}
	case 'n':
		if arg(0, 0) == 5 {
			t.Reply("\x1b[0n")
		} else if arg(0, 0) == 6 {
			t.position("")
		}
	case 'c':
		t.Forward(string(raw))
	case 't':
		switch arg(0, 0) {
		case 18:
			t.Reply("\x1b[8;" + strconv.Itoa(t.Rows) + ";" + strconv.Itoa(t.Cols) + "t")
		case 14, 16, 22, 23:
			t.Forward(string(raw))
		}
	}
}

func (t *Terminal) position(mark string) {
	y := t.G.Cy
	if t.origin {
		y -= t.G.top
	}
	t.Reply("\x1b[" + mark + strconv.Itoa(y+1) + ";" + strconv.Itoa(t.G.Cx+1) + "R")
}

func (t *Terminal) mode(m int, on bool) {
	g := t.G
	pass := func() {
		s := "l"
		if on {
			s = "h"
		}
		t.Forward("\x1b[?" + strconv.Itoa(m) + s)
	}
	switch m {
	case 1:
		t.CursorKeys = on
		pass()
	case 6:
		t.origin = on
		t.moveTo(0, 0)
	case 7:
		t.autowrap = on
		if !on {
			g.pending = false
		}
	case 25:
		t.CursorVisible = on
	case 12, 2031:
		pass()
	case 47, 1047, 1049:
		if on == t.InAlt() {
			return
		}
		cy, cx := g.Cy, g.Cx
		if on {
			if m == 1049 {
				t.save()
			}
			st := int32(0)
			if m != 47 {
				st = t.blank()
			}
			t.alt = newGrid(t.Rows, t.Cols, st)
			t.G = t.alt
			t.G.Cy, t.G.Cx = cy, cx
		} else {
			t.G = t.primary
			if m == 1049 {
				t.restore()
			} else {
				t.G.Cy, t.G.Cx = cy, cx
			}
		}
		t.markAll()
	case 1048:
		if on {
			t.save()
		} else {
			t.restore()
		}
	case 9, 1000, 1002, 1003:
		if on {
			t.Mouse[m] = true
		} else {
			delete(t.Mouse, m)
		}
	case 1006:
		t.MouseSgr = on
	case 1004:
		t.Focus = on
		pass()
	case 1007:
		t.AltScroll = on
	case 2004:
		t.Bracketed = on
		pass()
	case 2026:
		t.Sync = on
	}
}

// ---------------------------------------------------------------- SGR

func rgb(r, g, b int) Colour {
	return rgbBit | Colour(r&255)<<16 | Colour(g&255)<<8 | Colour(b&255)
}

func (t *Terminal) sgr(body string) {
	s := t.style
	parts := strings.Split(body, ";")
	num := func(i int) int {
		if i >= len(parts) {
			return 0
		}
		v, _ := strconv.Atoi(parts[i])
		return v
	}
	set := func(code int, c Colour) {
		switch code {
		case 38:
			s.Fg = c
		case 48:
			s.Bg = c
		default:
			s.UlColour = c
		}
	}
	for i := 0; i < len(parts); i++ {
		if strings.IndexByte(parts[i], ':') >= 0 {
			var sub []int
			for _, x := range strings.Split(parts[i], ":") {
				v, _ := strconv.Atoi(x)
				sub = append(sub, v)
			}
			switch code := sub[0]; {
			case code == 38 || code == 48 || code == 58:
				var c Colour
				if n := len(sub); sub[1] == 5 && n >= 3 {
					c = 1 + Colour(sub[2]&255)
				} else if sub[1] == 2 && n >= 5 {
					c = rgb(sub[n-3], sub[n-2], sub[n-1])
				}
				set(code, c)
			case code == 4:
				s.UlStyle = uint8(sub[1])
				s.Flags &^= Underline
				if sub[1] > 0 {
					s.Flags |= Underline
				}
			}
			continue
		}
		code := num(i)
		switch {
		case code == 0:
			s = Style{}
		case code == 38 || code == 48 || code == 58:
			switch {
			case num(i+1) == 5 && i+2 < len(parts):
				set(code, 1+Colour(num(i+2)&255))
				i += 2
			case num(i+1) == 2 && i+4 < len(parts):
				set(code, rgb(num(i+2), num(i+3), num(i+4)))
				i += 4
			default:
				set(code, 0)
				i++
			}
		case code == 1:
			s.Flags |= Bold
		case code == 2:
			s.Flags |= Dim
		case code == 3:
			s.Flags |= Italic
		case code == 4:
			s.Flags |= Underline
			s.UlStyle = 1
		case code == 5 || code == 6:
			s.Flags |= Blink
		case code == 7:
			s.Flags |= Reverse
		case code == 8:
			s.Flags |= Hidden
		case code == 9:
			s.Flags |= Strike
		case code == 21:
			s.Flags |= Underline
			s.UlStyle = 2
		case code == 22:
			s.Flags &^= Bold | Dim
		case code == 23:
			s.Flags &^= Italic
		case code == 24:
			s.Flags &^= Underline
			s.UlStyle = 0
		case code == 25:
			s.Flags &^= Blink
		case code == 27:
			s.Flags &^= Reverse
		case code == 28:
			s.Flags &^= Hidden
		case code == 29:
			s.Flags &^= Strike
		case code >= 30 && code <= 37:
			s.Fg = 1 + Colour(code-30)
		case code == 39:
			s.Fg = 0
		case code >= 40 && code <= 47:
			s.Bg = 1 + Colour(code-40)
		case code == 49:
			s.Bg = 0
		case code == 53:
			s.Flags |= Overline
		case code == 55:
			s.Flags &^= Overline
		case code == 59:
			s.UlColour = 0
		case code >= 90 && code <= 97:
			s.Fg = 1 + Colour(code-90+8)
		case code >= 100 && code <= 107:
			s.Bg = 1 + Colour(code-100+8)
		}
	}
	t.setStyle(s)
}

// ---------------------------------------------------------------- OSC

func (t *Terminal) osc(body, raw string) {
	num, arg, _ := strings.Cut(body, ";")
	switch num {
	case "0", "2":
		t.Title = arg
		t.Forward(raw)
	case "7":
		t.Cwd = arg
	case "7777":
		if req, ok := strings.CutPrefix(arg, "zmxui;"); ok {
			t.App(req)
		}
	case "1", "4", "8", "9", "10", "11", "12", "52", "99", "104", "110", "111", "112", "777":
		if num != "8" { // links need a place in Style; until then their text shows
			t.Forward(raw)
		}
	}
}

// ---------------------------------------------------------------- resize

func (t *Terminal) Resize(rows, cols int) {
	if rows < 1 || cols < 1 || rows == t.Rows && cols == t.Cols {
		return
	}
	for _, g := range []*Grid{t.primary, t.alt} {
		for y, r := range g.Rows {
			if cols < len(r) {
				if r[cols].R == 0 && cols > 0 {
					r[cols-1].R = ' '
				}
				g.Rows[y] = r[:cols:cols]
			} else {
				g.Rows[y] = append(r, blankRow(cols-len(r), 0)...)
			}
		}
		blank := func(r row) bool {
			for _, c := range r {
				if c.R != ' ' {
					return false
				}
			}
			return true
		}
		for len(g.Rows) > rows { // blank rows under the cursor go first, then the top ones
			if n := len(g.Rows) - 1; n > g.Cy && blank(g.Rows[n]) {
				g.Rows = g.Rows[:n]
				continue
			}
			if g == t.primary {
				t.History = append(t.History, g.Rows[0])
			}
			g.Rows = append(g.Rows[:0:0], g.Rows[1:]...)
			g.Cy = max(0, g.Cy-1)
		}
		for len(g.Rows) < rows {
			g.Rows = append(g.Rows, blankRow(cols, 0))
		}
		g.top, g.bot, g.pending = 0, rows-1, false
		g.Cy, g.Cx = min(g.Cy, rows-1), min(g.Cx, cols-1)
	}
	t.Rows, t.Cols = rows, cols
	t.Dirty = make([]bool, rows)
	old := t.tabs
	t.tabs = make([]bool, cols)
	for i := range t.tabs {
		t.tabs[i] = i < len(old) && old[i] || i >= len(old) && i%8 == 0
	}
	t.markAll()
}

// ---------------------------------------------------------------- the way back

// SGR is the sequence that turns a style on, from a clean slate.
func (s Style) SGR() string {
	if s == (Style{}) {
		return "\x1b[0m"
	}
	b := []byte("\x1b[0")
	for i, code := range [...]string{";1", ";2", ";3", ";4", ";5", ";7", ";8", ";9", ";53"} {
		if s.Flags&(1<<i) != 0 {
			b = append(b, code...)
			if i == 3 && s.UlStyle > 1 {
				b = append(append(b, ':'), strconv.Itoa(int(s.UlStyle))...)
			}
		}
	}
	col := func(c Colour, base int) {
		switch {
		case c == 0:
		case c&rgbBit != 0:
			b = append(b, RGB(base+8, int(c>>16&255), int(c>>8&255), int(c&255))...)
		case c <= 8 && base < 50:
			b = append(append(b, ';'), strconv.Itoa(base+int(c)-1)...)
		case c <= 16 && base < 50:
			b = append(append(b, ';'), strconv.Itoa(base+60+int(c)-9)...)
		default:
			b = append(append(b, ';'), strconv.Itoa(base+8)+";5;"+strconv.Itoa(int(c)-1)...)
		}
	}
	col(s.Fg, 30)
	col(s.Bg, 40)
	col(s.UlColour, 50)
	return string(append(b, 'm'))
}

// RGB is how a direct colour is written (";38;2;r;g;b"); the UI replaces it for terminals
// that only know 256.
var RGB = func(code, r, g, b int) string {
	return ";" + strconv.Itoa(code) + ";2;" + strconv.Itoa(r) + ";" + strconv.Itoa(g) + ";" + strconv.Itoa(b)
}

// Line is a row as text with its styles, without trailing blanks.
func (t *Terminal) Line(r []Cell) string {
	end := len(r)
	for end > 0 && r[end-1] == (Cell{' ', 0}) {
		end--
	}
	var b strings.Builder
	st := int32(0)
	for _, c := range r[:end] {
		if c.R == 0 {
			continue
		}
		if c.St != st {
			st = c.St
			b.WriteString(t.Styles[st].SGR())
		}
		b.WriteString(t.Text(c))
	}
	if st != 0 {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// Repaint is what a fresh terminal of the same size must be sent to look and behave like
// this one: up to `lines` of scrollback, the screen, the cursor, the modes.
func (t *Terminal) Repaint(lines int) string {
	var b strings.Builder
	p := t.primary
	from := max(0, len(t.History)-lines)
	for _, r := range t.History[from:] {
		b.WriteString(t.Line(r) + "\r\n")
	}
	screen := func(g *Grid) {
		b.WriteString("\x1b[H")
		for y, r := range g.Rows {
			b.WriteString("\x1b[" + strconv.Itoa(y+1) + ";1H\x1b[0m\x1b[2K" + t.Line(r))
		}
	}
	if from < len(t.History) {
		b.WriteString(strings.Repeat("\r\n", t.Rows-1)) // the scrollback off the screen
	}
	screen(p)
	if t.InAlt() {
		b.WriteString("\x1b[" + strconv.Itoa(p.Cy+1) + ";" + strconv.Itoa(p.Cx+1) + "H\x1b[?1049h")
		screen(t.alt)
	}
	on := func(set bool, seq string) {
		if set {
			b.WriteString(seq)
		}
	}
	g := t.G
	on(g.top != 0 || g.bot != t.Rows-1, "\x1b["+strconv.Itoa(g.top+1)+";"+strconv.Itoa(g.bot+1)+"r")
	b.WriteString("\x1b[" + strconv.Itoa(g.Cy+1) + ";" + strconv.Itoa(g.Cx+1) + "H" + t.style.SGR())
	on(!t.autowrap, "\x1b[?7l")
	on(!t.CursorVisible, "\x1b[?25l")
	on(t.CursorKeys, "\x1b[?1h")
	on(t.Bracketed, "\x1b[?2004h")
	on(t.Focus, "\x1b[?1004h")
	on(t.insert, "\x1b[4h")
	for _, m := range []int{9, 1000, 1002, 1003} {
		on(t.Mouse[m], "\x1b[?"+strconv.Itoa(m)+"h")
	}
	on(t.MouseSgr, "\x1b[?1006h")
	on(t.Title != "", "\x1b]2;"+t.Title+"\a")
	on(t.Cwd != "", "\x1b]7;"+t.Cwd+"\a")
	return b.String()
}

func decGraphic(r rune) rune {
	const from, to = "`afghijklmnopqrstuvwxyz{|}~", "◆▒°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·"
	if i := strings.IndexRune(from, r); i >= 0 {
		return []rune(to)[i]
	}
	return r
}
