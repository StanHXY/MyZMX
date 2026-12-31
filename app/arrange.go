package app

import (
	"math"
	"strings"
)

// arranger is this Ghostty tab's splits as a picture changed with the mouse: layouts at the
// top, what a pane can show on the left, the tab itself in the middle, every pane where
// Ghostty has it. It is only about this window: a pane is a look at a session, and nothing
// here reaches the session, its machine, or anyone else looking at it.
type arranger struct {
	page
	here     *order // what this pane shows now
	tty      string
	tree     *node
	base     *node // the tab as it was read
	err      error
	loading  bool
	ops      []op // what was done to the tree, for applyLayout
	sel      string
	scale    float64
	sessions []*Session
	many     bool // more than one machine
	n        int  // for new uids
	cells    [2]int
	tiles    map[string]box
	gaps     []gapAt
	drag     *dragging
	drop     string
	result   *order
	note     string
	done     bool
}

type box struct{ x, y, w, h int }

type gapAt struct {
	g     *node
	i     int
	at    box
	group box
}

type dragging struct {
	gap   *gapAt
	what  *order
	moved bool
}

const side = 26 // the column of what a pane can show

func newArranger(sc *screen, here *order) *arranger {
	a := &arranger{page: page{screen: sc}, here: here, tty: myTTY(), loading: true}
	return a
}

// run returns what this pane should show now (nil: as before) and what went wrong.
func (a *arranger) run() (ok bool, what *order, note string) {
	later := func(f func() func()) {
		go func() {
			then := f()
			a.mu.Lock()
			then()
			a.mu.Unlock()
			poke(a.dirty)
		}()
	}
	later(func() func() {
		t, err := readTab(a.tty)
		return func() { a.took(t, err) }
	})
	later(func() func() { s := screenScale(); return func() { a.scale = s } })
	ms := loadMachines()
	a.many = len(ms) > 1
	for _, m := range ms {
		later(func() func() {
			ss, _, _ := m.sessions()
			return func() {
				for _, s := range ss {
					if !s.Lost {
						a.sessions = append(a.sessions, s)
					}
				}
			}
		})
	}
	if !a.loop(a) {
		return false, nil, ""
	}
	return true, a.result, a.note
}

func (a *arranger) took(t *node, err error) {
	a.loading = false
	if a.err = err; err != nil {
		return
	}
	a.tree, a.base = t, t.copy()
	a.sel = a.mine().uid
	w, h := extent(t)
	a.cells = [2]int{w, h}
}

// extent is the size of a tree in cells.
func extent(n *node) (w, h int) {
	if n.leaf() {
		if s := sizeOf(n.tty); s[0] > 0 {
			return s[0], s[1]
		}
		return 80, 24
	}
	for i, k := range n.kids {
		kw, kh := extent(k)
		if n.dir == 'h' {
			w, h = w+kw, max(h, kh)
			if i > 0 {
				w++
			}
		} else if w, h = max(w, kw), h+kh; i > 0 {
			h++
		}
	}
	return w, h
}

func (a *arranger) mine() *node {
	ls := a.tree.leaves()
	for _, l := range ls {
		if l.me {
			return l
		}
	}
	return ls[0]
}

func (a *arranger) leafAt(uid string) *node {
	if a.tree != nil {
		for _, l := range a.tree.leaves() {
			if l.uid == uid {
				return l
			}
		}
	}
	return nil
}

func (a *arranger) newUID() string { a.n++; return "n" + itoa(a.n) }

// ---------------------------------------------------------------- changes

func (a *arranger) split(way string) {
	t := a.leafAt(a.sel)
	if t == nil {
		return
	}
	fresh := &node{uid: a.newUID(), what: &order{Show: "dashboard"}}
	a.tree = splitNode(a.tree, t, way, fresh)
	a.ops = append(a.ops, op{"split", t.uid, way, fresh.uid})
	a.sel = fresh.uid
}

func (a *arranger) closePane() {
	t := a.leafAt(a.sel)
	switch {
	case t == nil || a.tree.leaf():
	case t.me:
		a.flash("this is the pane you're in; it stays")
	default:
		a.tree = closeNode(a.tree, t)
		a.ops = append(a.ops, op{do: "close", uid: t.uid})
		a.sel = a.mine().uid
	}
}

// preset puts a layout in: it grows out of this pane, and every other one closes. What was
// done before is dropped; it starts again from the tab as it is.
func (a *arranger) preset(i int) {
	was := a.base.leaves()
	keep := was[0]
	for _, l := range was {
		if l.me {
			keep = l
		}
	}
	t := presets[i].make()
	for _, l := range t.leaves() {
		l.uid = a.newUID()
	}
	*t.leaves()[0] = *keep
	a.tree, a.ops, a.sel = t, nil, keep.uid
	for _, l := range was {
		if l != keep {
			a.ops = append(a.ops, op{do: "close", uid: l.uid})
		}
	}
	a.ops = append(a.ops, growOps(t)...)
	say := "⏎ puts this in"
	if n := len(was) - 1; n > 0 {
		say += " and closes " + plural(n, "other pane") + "; sessions keep running"
	}
	a.flash(say)
}

func (a *arranger) assign(uid string, what *order) {
	if l := a.leafAt(uid); l != nil {
		if a.sel = uid; l.me && a.here != nil && *what == *a.here {
			what = nil
		}
		l.what = what
	}
}

func (a *arranger) apply(newTab bool) {
	t := a.tree
	if newTab {
		t = t.copy()
		for i, l := range t.leaves() {
			if l.what == nil {
				if l.what = (&order{Show: "dashboard"}); l.me && a.here != nil {
					l.what = a.here
				}
			}
			l.uid, l.pane, l.tty, l.me = "t"+itoa(i), "", "", false
		}
	}
	a.msg = ""
	a.flash("arranging the panes…")
	a.redraw(a)
	problems, err := applyLayout(t, a.ops, a.base, newTab, a.tty, a.scale)
	if err != nil {
		a.flash(err.Error())
		return
	}
	if !newTab {
		a.result = a.mine().what
	}
	a.note, a.over = strings.Join(problems, "; "), true
}

// ---------------------------------------------------------------- drawing

// shares are whole cells for each weight, adding up to total.
func shares(total int, w []float64) (out []int) {
	sum, prev := 0.0, 0
	for _, x := range w {
		sum += x
		next := int(math.Round(float64(total) * sum))
		out = append(out, max(1, next-prev))
		prev = next
	}
	last := len(out) - 1
	for _, x := range out[:last] {
		total -= x
	}
	out[last] = max(1, total)
	return out
}

// tile gives every pane its box, and every gap between two its own.
func tile(n *node, b box, tiles map[string]box, gaps *[]gapAt) {
	if n.leaf() {
		tiles[n.uid] = b
		return
	}
	k := len(n.kids)
	room := b.w
	if n.dir == 'v' {
		room = b.h
	}
	at := 0
	for i, s := range shares(max(k, room-k+1), n.w) {
		c, g := box{b.x + at, b.y, s, b.h}, box{b.x + at + s, b.y, 1, b.h}
		if n.dir == 'v' {
			c, g = box{b.x, b.y + at, b.w, s}, box{b.x, b.y + at + s, b.w, 1}
		}
		tile(n.kids[i], c, tiles, gaps)
		if i < k-1 && gaps != nil {
			*gaps = append(*gaps, gapAt{n, i, g, b})
		}
		at += s + 1
	}
}

const thumbW, thumbH = 8, 3

// thumb is a layout's picture, two dots to a cell.
func thumb(t *node) (out []string) {
	for i, l := range t.leaves() {
		l.uid = itoa(i)
	}
	tiles := map[string]box{}
	tile(t, box{0, 0, thumbW, 2 * thumbH}, tiles, nil)
	on := func(x, y int) bool {
		for _, b := range tiles {
			if b.x <= x && x < b.x+b.w && b.y <= y && y < b.y+b.h {
				return true
			}
		}
		return false
	}
	for r := 0; r < thumbH; r++ {
		s := ""
		for x := 0; x < thumbW; x++ {
			i := 0
			if on(x, 2*r) {
				i++
			}
			if on(x, 2*r+1) {
				i += 2
			}
			s += string([]rune(" ▀▄█")[i])
		}
		out = append(out, s)
	}
	return out
}

func (a *arranger) name(o *order) string {
	switch {
	case o == nil:
		return ""
	case o.Show != "session":
		return o.Show
	case a.many && o.Machine != localName:
		return a.called(o) + " on " + o.Machine
	}
	return a.called(o)
}

// called is what people call the session of an order, which has its id.
func (a *arranger) called(o *order) string {
	for _, s := range a.sessions {
		if s.M.Name == o.Machine && s.Name == o.Name {
			return s.title()
		}
	}
	return o.Name
}

func (a *arranger) draw(f *frame) {
	if f.h < 14 || f.w < 50 {
		f.put(0, 0, dim.f, clip("make the window a little bigger to arrange panes", f.w))
		return
	}
	x := f.spans(0, f.spans(0, margin, "", brand())+6, "", []span{{text.f, "Panes"}})
	homeLight(f)
	top := topRows + 1
	if a.tree != nil {
		f.put(0, x+gap, dim.f, "this tab, "+plural(len(a.tree.leaves()), "pane"))
	}
	if a.help != nil {
		a.help.draw(f, top, f.h-2)
		a.footer(f, []keyHint{{"esc", "back", "esc"}}, "")
		return
	}
	if a.err != nil || a.loading {
		head, why := "Looking at this tab…", ""
		if a.err != nil {
			head, why = "Ghostty didn't say how this tab is split", a.err.Error()
			if !inGhostty {
				head = "Arranging panes works in Ghostty"
			}
		}
		f.put(f.h/2-1, (f.w-width(head))/2, bright.f, head)
		why = clip(why, f.w-4)
		f.put(f.h/2+1, max(0, (f.w-width(why))/2), faint.f, why)
		a.footer(f, []keyHint{{"esc", "back", "esc"}}, "")
		return
	}
	s := 0
	if f.w >= 84 {
		s = side
	}
	x0 := max(margin, s+margin)
	if s > 0 {
		f.put(top, margin, dim.f, "Layouts")
	}
	for i, x := 0, x0; i < len(presets) && x+thumbW <= f.w-margin; i, x = i+1, x+thumbW+gap {
		act := action{"preset", itoa(i), ""}
		c := faint
		if a.hover == act {
			c = blue
			f.put(top+thumbH, x, text.f, clip(presets[i].name, f.w-x))
		}
		for r, l := range thumb(presets[i].make()) {
			f.put(top+r, x, c.f, l)
			f.hot(top+r, x, x+thumbW, act)
		}
	}
	top += thumbH + 2
	bottom := f.h - 2
	if s > 0 {
		a.column(f, top, bottom)
	}
	a.canvas(f, box{x0, top, f.w - margin - x0, bottom - top})
	a.footer(f, []keyHint{{"⏎", "apply", "enter"}, {"t", "in a new tab", "t"}, {"r", "split right", "r"}, {"d", "split down", "d"},
		{"s", "show…", "s"}, {"x", "close", "x"}, {"=", "equal", "="}, {"?", "all keys", "help"}, {"esc", "cancel", "esc"}}, "")
}

func (a *arranger) choices() (out []order) {
	out = []order{{Show: "dashboard"}, {Show: "shell"}}
	for _, m := range loadMachines() { // by machine, in the dashboard's order
		for _, s := range a.sessions {
			if s.M.Name == m.Name {
				out = append(out, order{"session", m.Name, s.Name})
			}
		}
	}
	return out
}

func (a *arranger) column(f *frame, top, bottom int) {
	f.put(top, margin, dim.f, "Show")
	y, was := top+1, ""
	for _, o := range a.choices() {
		if o.Show == "session" && o.Machine != was {
			was = o.Machine
			if y+3 > bottom {
				break
			}
			f.put(y+1, margin, dim.f, clip(findMachine(was).title(), side-margin-1))
			y += 2
		}
		if y >= bottom {
			break
		}
		act := action{"show", o.Machine, o.Name}
		if o.Show != "session" {
			act.b = o.Show
			act.a = "-"
		}
		back, c := "", text
		if a.hover == act || a.drag != nil && a.drag.what != nil && *a.drag.what == o {
			f.fill(y, 1, side-2, hover)
			back, c = hover.b, bright
		}
		f.put(y, margin+2, back+c.f, clip(a.short(o), side-margin-5))
		f.hot(y, 0, side-1, act)
		y++
	}
}

func (a *arranger) short(o order) string {
	if o.Show == "session" {
		return a.called(&o)
	}
	return o.Show
}

func (a *arranger) canvas(f *frame, b box) {
	a.tiles, a.gaps = map[string]box{}, nil
	tile(a.tree, b, a.tiles, &a.gaps)
	for _, l := range a.tree.leaves() {
		t := a.tiles[l.uid]
		c := panel
		switch {
		case a.drop == l.uid:
			c = mix(panel, blue, .35)
		case a.sel == l.uid:
			c = mix(panel, menuOn, .5)
		}
		for y := t.y; y < t.y+t.h; y++ {
			f.fill(y, t.x, t.w, c)
			f.hot(y, t.x, t.x+t.w, action{"tile", l.uid, ""})
		}
		if t.w < 6 || t.h < 2 {
			continue
		}
		was, sub := l.title, ""
		if l.me {
			if was = a.name(a.here); was == "" {
				was = "this pane"
			}
		} else if was == "" {
			was = "a pane"
		}
		title := was
		if l.what != nil {
			title = a.name(l.what)
		}
		switch {
		case l.pane == "":
			sub = "new"
		case l.what != nil:
			sub = "now " + was
		case l.me:
			sub = "this pane"
		default:
			sub = shortDir(l.cwd)
		}
		y := t.y
		if t.h > 2 {
			y++
		}
		f.put(y, t.x+2, c.b+bright.f+bold, clip(title, t.w-4))
		if t.h > 3 {
			f.put(y+1, t.x+2, c.b+dim.f, clip(sub, t.w-4))
		}
		if t.h > 5 && t.w > 14 && a.cells[0] > 0 {
			s := itoa(max(1, a.cells[0]*t.w/b.w)) + " × " + itoa(max(1, a.cells[1]*t.h/b.h))
			f.put(t.y+t.h-2, t.x+t.w-2-width(s), c.b+faint.f, s)
		}
	}
	for i := range a.gaps {
		g := &a.gaps[i]
		act := action{"gap", itoa(i), ""}
		held := a.drag != nil && a.drag.gap != nil && a.drag.gap.g == g.g && a.drag.gap.i == g.i
		on := held || a.drag == nil && a.hover == act
		for y := g.at.y; y < g.at.y+g.at.h; y++ {
			f.hot(y, g.at.x, g.at.x+g.at.w, act)
			if on && g.g.dir == 'h' {
				f.put(y, g.at.x, blue.f, "┃")
			} else if on {
				f.put(y, g.at.x, blue.f, rep("━", g.at.w))
			}
		}
		if on { // how the two sides share the room
			p := int(math.Round(100 * g.g.w[g.i] / (g.g.w[g.i] + g.g.w[g.i+1])))
			s := " " + itoa(p) + " : " + itoa(100-p) + " "
			f.put(g.at.y+g.at.h/2, max(0, g.at.x+g.at.w/2-width(s)/2), blue.b+ink.f+bold, s)
		}
	}
}

// ---------------------------------------------------------------- doing things

func (a *arranger) tick() {}

func (a *arranger) key(k string) {
	switch k {
	case "q":
		k = "esc"
	case "|":
		k = "r"
	case "-":
		k = "d"
	case "left", "right", "up", "down":
		a.move(k)
		return
	}
	if len(k) == 1 && k[0] >= '1' && int(k[0]-'1') < len(presets) {
		a.act(action{"preset", itoa(int(k[0] - '1')), ""})
		return
	}
	a.act(action{do: k})
}

func (a *arranger) act(x action) {
	at := box{side, 8, 0, 0}
	if a.menu != nil {
		at.x, at.y = a.menu.x, a.menu.y
	} else if t, ok := a.tiles[a.sel]; ok {
		at.x, at.y = t.x+2, t.y+1
	}
	switch {
	case x.do == "help":
		a.help = &helpPanel{place: "panes"}
		return
	case x.do == "esc":
		a.over = true
		return
	case a.tree == nil:
		return
	}
	switch x.do {
	case "enter":
		a.apply(false)
	case "t":
		a.apply(true)
	case "r":
		a.split("right")
	case "d":
		a.split("down")
	case "split":
		a.split(x.a)
	case "x":
		a.closePane()
	case "=":
		a.tree.equalize()
	case "preset":
		a.preset(atoi(x.a))
	case "show":
		a.assign(a.sel, asOrder(x))
	case "s":
		var items []item
		was := ""
		for i, o := range a.choices() {
			if i > 13 {
				break
			}
			if o.Machine != was {
				items, was = append(items, item{}), o.Machine
			}
			act := action{"show", o.Machine, o.Name}
			if o.Show != "session" {
				act = action{"show", "-", o.Show}
			}
			items = append(items, item{a.name(&o), "", act})
		}
		a.openMenu(items, at.x, at.y)
	}
}

func asOrder(x action) *order {
	if x.a == "-" {
		return &order{Show: x.b}
	}
	return &order{"session", x.a, x.b}
}

func (a *arranger) mouse(m *mouse, on action, hit bool) {
	if d := a.drag; d != nil {
		switch {
		case d.gap != nil && m.motion() && m.button() == 0:
			a.pull(d.gap, m)
		case d.gap != nil:
			a.drag = nil
		case m.motion():
			d.moved, a.drop = true, ""
			if on.do == "tile" {
				a.drop = on.a
			}
		case !m.press:
			if a.drag, a.drop = nil, ""; on.do == "tile" {
				a.assign(on.a, d.what)
			} else if !d.moved {
				a.assign(a.sel, d.what)
			}
		}
		return
	}
	if !m.press || m.motion() || m.wheel() != 0 || a.tree == nil && on.do != "esc" && on.do != "help" {
		return
	}
	if m.button() == 2 {
		if on.do != "tile" {
			return
		}
		a.sel = on.a
		shut := action{do: "x"}
		if l := a.leafAt(on.a); l == nil || l.me || a.tree.leaf() {
			shut = action{}
		}
		a.openMenu([]item{{"→  split right", "r", action{"split", "right", ""}}, {"↓  split down", "d", action{"split", "down", ""}},
			{"←  split left", "l", action{"split", "left", ""}}, {"↑  split up", "u", action{"split", "up", ""}}, {},
			{"show…", "s", action{do: "s"}}, {}, {"close", "x", shut}}, m.x, m.y)
		return
	}
	switch {
	case m.button() != 0 || !hit:
	case on.do == "tile":
		a.sel = on.a
	case on.do == "gap":
		g := a.gaps[atoi(on.a)]
		a.drag = &dragging{gap: &g}
	case on.do == "show":
		a.drag = &dragging{what: asOrder(on)}
	default:
		a.act(on)
	}
}

// pull moves a gap to the mouse, within what Ghostty itself allows.
func (a *arranger) pull(g *gapAt, m *mouse) {
	room, p := g.group.w, m.x-g.group.x
	if g.g.dir == 'v' {
		room, p = g.group.h, m.y-g.group.y
	}
	if room -= len(g.g.kids) - 1; room <= 0 {
		return
	}
	before := 0.0
	for _, w := range g.g.w[:g.i] {
		before += w
	}
	both := g.g.w[g.i] + g.g.w[g.i+1]
	least := min(both/2, max(shareMin, 3/float64(room)))
	share := max(least, min(both-least, float64(p-g.i)/float64(room)-before))
	g.g.w[g.i], g.g.w[g.i+1] = share, both-share
}

// move selects the nearest pane in a direction.
func (a *arranger) move(way string) {
	s, ok := a.tiles[a.sel]
	if !ok {
		return
	}
	best, least := "", math.MaxInt
	for uid, t := range a.tiles {
		if !map[string]bool{"left": t.x+t.w <= s.x, "right": t.x >= s.x+s.w, "up": t.y+t.h <= s.y, "down": t.y >= s.y+s.h}[way] {
			continue
		}
		dx, dy := 2*t.x+t.w-2*s.x-s.w, 2*t.y+t.h-2*s.y-s.h
		if d := max(dx, -dx) + 2*max(dy, -dy); d < least || d == least && uid < best {
			best, least = uid, d
		}
	}
	if best != "" {
		a.sel = best
	}
}
