package app

import (
	_ "embed"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/StanHXY/MyZMX/sys"
)

// Ghostty split layouts: read the tab's arrangement, change it, apply it.
//
// Ghostty lists a tab's panes but not where they are, so that is worked out: each pane's
// size comes from its tty, and who is next to whom from asking Ghostty to focus each pane's
// neighbour on the left and above. Sizes and neighbours give places, places give the tree.
//
// The other way, Ghostty keeps its splits as a binary tree, and resize_split moves the
// nearest split above a pane by *points* (a tty reports *pixels*: twice as many on Retina).
// So changes are played on a copy of its tree, every move is worked out there, and the
// structure and all sizes go to Ghostty in one run: each divider moves once.

//go:embed bridge.applescript
var bridgeScript string

const us = "\x1f"

// node is a pane (no kids) or a row ('h') or column ('v') of nodes with their shares.
type node struct {
	dir  byte
	kids []*node
	w    []float64

	uid, pane, tty, title, cwd string
	me                         bool
	what                       *order // what it should show after applying; nil: as it is
}

func (n *node) leaf() bool { return len(n.kids) == 0 }

func (n *node) leaves() []*node {
	if n.leaf() {
		return []*node{n}
	}
	var out []*node
	for _, k := range n.kids {
		out = append(out, k.leaves()...)
	}
	return out
}

func (n *node) copy() *node {
	c := *n
	c.w = append([]float64(nil), n.w...)
	c.kids = nil
	for _, k := range n.kids {
		c.kids = append(c.kids, k.copy())
	}
	return &c
}

func (n *node) parentOf(t *node) (*node, int) {
	for i, k := range n.kids {
		if k == t {
			return n, i
		}
		if p, j := k.parentOf(t); p != nil {
			return p, j
		}
	}
	return nil, 0
}

// tidy: no group of one, and no group inside a group of the same direction.
func (n *node) tidy() *node {
	if n.leaf() {
		return n
	}
	var kids []*node
	var w []float64
	sum := 0.0
	for i, k := range n.kids {
		k = k.tidy()
		if !k.leaf() && k.dir == n.dir {
			for j := range k.kids {
				kids, w = append(kids, k.kids[j]), append(w, n.w[i]*k.w[j])
			}
		} else {
			kids, w = append(kids, k), append(w, n.w[i])
		}
		sum += n.w[i]
	}
	if len(kids) == 1 {
		return kids[0]
	}
	for i := range w {
		w[i] /= sum
	}
	n.kids, n.w = kids, w
	return n
}

func dirOf(way string) (d byte, after bool) {
	switch way {
	case "left":
		return 'h', false
	case "right":
		return 'h', true
	case "up":
		return 'v', false
	}
	return 'v', true
}

// splitNode puts `fresh` next to the pane t as Ghostty would. Returns the new root.
func splitNode(root, t *node, way string, fresh *node) *node {
	d, after := dirOf(way)
	g, i := root.parentOf(t)
	if g != nil && g.dir == d {
		g.w[i] /= 2
		j := i
		if after {
			j++
		}
		g.kids = append(g.kids[:j:j], append([]*node{fresh}, g.kids[j:]...)...)
		g.w = append(g.w[:j:j], append([]float64{g.w[i]}, g.w[j:]...)...)
		return root
	}
	n := &node{dir: d, kids: []*node{t, fresh}, w: []float64{.5, .5}}
	if !after {
		n.kids[0], n.kids[1] = fresh, t
	}
	if g == nil {
		return n
	}
	g.kids[i] = n
	return root
}

func closeNode(root, t *node) *node {
	g, i := root.parentOf(t)
	if g == nil {
		return root
	}
	w := g.w[i]
	g.kids = append(g.kids[:i:i], g.kids[i+1:]...)
	g.w = append(g.w[:i:i], g.w[i+1:]...)
	g.w[min(i, len(g.w)-1)] += w
	return root.tidy()
}

func (n *node) equalize() {
	for i, k := range n.kids {
		n.w[i] = 1 / float64(len(n.kids))
		k.equalize()
	}
}

// presets, as nested directions: a pane is 'x'.
var presets = []struct {
	name string
	make func() *node
}{
	{"one", func() *node { return px() }},
	{"side by side", func() *node { return pg('h', nil, px(), px()) }},
	{"stacked", func() *node { return pg('v', nil, px(), px()) }},
	{"three columns", func() *node { return pg('h', nil, px(), px(), px()) }},
	{"main + two", func() *node { return pg('h', []float64{.6, .4}, px(), pg('v', nil, px(), px())) }},
	{"two by two", func() *node { return pg('v', nil, pg('h', nil, px(), px()), pg('h', nil, px(), px())) }},
	{"main + bottom", func() *node { return pg('v', []float64{.7, .3}, px(), px()) }},
	{"main + three", func() *node { return pg('h', []float64{.6, .4}, px(), pg('v', nil, px(), px(), px())) }},
}

func px() *node { return &node{what: &order{Show: "dashboard"}} }
func pg(d byte, w []float64, kids ...*node) *node {
	if w == nil {
		for range kids {
			w = append(w, 1/float64(len(kids)))
		}
	}
	return &node{dir: d, kids: kids, w: w}
}

// ---------------------------------------------------------------- reading the tab

// bridge runs steps in Ghostty and returns its rows of fields.
func bridge(steps [][]string) ([][]string, error) {
	argv := []string{"osascript", "-e", bridgeScript}
	for _, s := range steps {
		argv = append(argv, strings.Join(s, us))
	}
	out, errs, err := run(20*time.Second, argv...)
	if err != nil {
		return nil, osaError(errs)
	}
	var rows [][]string
	for _, l := range strings.FieldsFunc(out, func(r rune) bool { return r == '\n' || r == '\r' }) {
		rows = append(rows, strings.Split(l, us))
	}
	return rows, nil
}

// paneSize is {cols, rows, x pixels, y pixels}; zero when the tty doesn't say.
type paneSize [4]int

func sizeOf(tty string) (s paneSize) {
	if d := os.Getenv("ZMXUI_FAKE_TTY"); d != "" { // tests: a folder of files with sizes
		b, _ := os.ReadFile(filepath.Join(d, filepath.Base(tty)))
		for i, f := range strings.Fields(string(b)) {
			if i < 4 {
				s[i], _ = strconv.Atoi(f)
			}
		}
		return s
	}
	f, err := sys.OpenTTY(tty)
	if err != nil {
		return s
	}
	defer f.Close()
	z, _ := sys.GetSize(f)
	return paneSize{int(z.Cols), int(z.Rows), int(z.X), int(z.Y)}
}

func measure(ps []*node, wait bool) map[string]paneSize {
	once := func() map[string]paneSize {
		m := map[string]paneSize{}
		for _, p := range ps {
			m[p.uid] = sizeOf(p.tty)
		}
		return m
	}
	now := once()
	same := 0
	for end := time.Now().Add(1200 * time.Millisecond); wait && same < 3 && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond) // a pane learns its size a moment after the move
		again := once()
		if same++; !equalSizes(again, now) {
			same = 0
		}
		now = again
	}
	return now
}

func equalSizes(a, b map[string]paneSize) bool {
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

const cellGap = 1 // between two panes' grids

type rect struct{ x, y, w, h int }

func readTab(tty string) (*node, error) {
	if !inGhostty {
		return nil, errors.New(whyNoTabs())
	}
	rows, err := bridge([][]string{{"tab", tty}, {"probe"}})
	if err != nil {
		return nil, err
	}
	panes, near := map[string]*node{}, map[string]string{}
	var ids []string
	for _, r := range rows {
		if r[0] == "T" && len(r) >= 5 {
			panes[r[1]] = &node{uid: "p" + r[1], pane: r[1], tty: r[2], title: r[3], cwd: r[4], me: r[2] == tty}
			ids = append(ids, r[1])
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("Ghostty listed no panes")
	}
	for _, r := range rows {
		if r[0] == "N" && len(r) >= 4 && r[3] != r[1] && panes[r[3]] != nil {
			near[r[2]+r[1]] = r[3]
		}
	}
	at := map[string]rect{}
	size := func(id string) (int, int) {
		if s := sizeOf(panes[id].tty); s[0] > 0 {
			return s[0], s[1]
		}
		return 80, 24
	}
	var place func(id, way string, depth int) int
	place = func(id, way string, depth int) int {
		o := near[way+id]
		if o == "" || depth > len(ids) {
			return 0
		}
		w, h := size(o)
		if way == "up" {
			w = h
		}
		return place(o, way, depth+1) + w + cellGap
	}
	for _, id := range ids {
		w, h := size(id)
		at[id] = rect{place(id, "left", 0), place(id, "up", 0), w, h}
	}
	return fromRects(ids, at, panes).tidy(), nil
}

// fromRects turns rectangles that tile a tab into the rows and columns that make them.
func fromRects(ids []string, at map[string]rect, panes map[string]*node) *node {
	if len(ids) == 1 {
		return panes[ids[0]]
	}
	cols, rows := slabs(ids, at, 'h'), slabs(ids, at, 'v')
	d, cut := byte('h'), cols
	if len(cols) == 1 || len(rows) > 1 && outer_(cols, rows, panes) == 'v' {
		d, cut = 'v', rows
	}
	n := &node{dir: d}
	if len(cut) == 1 { // nothing cuts cleanly (the neighbours didn't come through): a row
		n.dir = 'h'
		for _, id := range ids {
			n.kids, n.w = append(n.kids, panes[id]), append(n.w, 1/float64(len(ids)))
		}
		return n
	}
	total := 0.0
	for _, s := range cut {
		lo, hi := math.MaxInt, 0
		for _, id := range s {
			a, b := along(at[id], d)
			lo, hi = min(lo, a), max(hi, b)
		}
		n.kids, n.w = append(n.kids, fromRects(s, at, panes)), append(n.w, float64(hi-lo))
		total += float64(hi - lo)
	}
	for i := range n.w {
		n.w[i] /= total
	}
	return n
}

func along(r rect, d byte) (int, int) {
	if d == 'h' {
		return r.x, r.x + r.w
	}
	return r.y, r.y + r.h
}

// slabs groups panes along a direction so that none straddles two groups.
func slabs(ids []string, at map[string]rect, d byte) [][]string {
	ids = append([]string(nil), ids...)
	sort.SliceStable(ids, func(i, j int) bool {
		a, _ := along(at[ids[i]], d)
		b, _ := along(at[ids[j]], d)
		if a != b {
			return a < b
		}
		p, q := at[ids[i]], at[ids[j]]
		return d == 'h' && p.y < q.y || d == 'v' && p.x < q.x
	})
	var out [][]string
	edge := 0
	for _, id := range ids {
		a, b := along(at[id], d)
		if len(out) == 0 || a >= edge-1 {
			out = append(out, []string{id})
			edge = b
		} else {
			out[len(out)-1] = append(out[len(out)-1], id)
			edge = max(edge, b)
		}
	}
	return out
}

// outer_ settles a tidy grid: rows of columns and columns of rows look the same, but only
// an outer divider moves everything beside it. One is moved a hair (4 points) and back.
func outer_(cols, rows [][]string, panes map[string]*node) byte {
	for _, row := range rows {
		var cell, rest []string
		for _, id := range cols[0] {
			if contains(row, id) {
				cell = append(cell, id)
			} else {
				rest = append(rest, id)
			}
		}
		if len(cell) != 1 || len(rest) == 0 {
			continue
		}
		ps := []*node{panes[cell[0]]}
		for _, id := range rest {
			ps = append(ps, panes[id])
		}
		nudge := func(way string) {
			bridge([][]string{{"bind", "a", cell[0]}, {"act", "a", "resize_split:" + way + ",4"}})
		}
		before := measure(ps, false)
		nudge("right")
		after := measure(ps, true)
		nudge("left")
		measure(ps, true)
		for _, p := range ps[1:] {
			if before[p.uid] != after[p.uid] {
				return 'h'
			}
		}
		return 'v'
	}
	return 'h'
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- Ghostty's own tree

// tree is binary, as SplitTree.swift has it: r is the first side's share. Splitting a pane
// puts the pane and the new one there, half and half; closing one leaves its place to its
// sibling.
type tree struct {
	uid  string
	dir  byte
	r    float64
	a, b *tree
}

const (
	shareMin, shareMax = 0.1, 0.9 // resize_split keeps every split within these
	maxNestings        = 64
	offBy              = 1.25 // cells a divider may be from its target
)

func (t *tree) copy() *tree {
	if t.a == nil {
		return &tree{uid: t.uid}
	}
	return &tree{dir: t.dir, r: t.r, a: t.a.copy(), b: t.b.copy()}
}

// nestings are the trees that look like n. A row of three or more doesn't show how it was
// split; the likeliest comes first (each new pane split off the last one).
func nestings(n *node) []*tree {
	if n.leaf() {
		return []*tree{{uid: n.uid}}
	}
	kids := make([][]*tree, len(n.kids))
	for i, k := range n.kids {
		kids[i] = nestings(k)
	}
	var group func(ks [][]*tree) []*tree
	group = func(ks [][]*tree) (out []*tree) {
		if len(ks) == 1 {
			return ks[0]
		}
		for i := 1; i < len(ks); i++ {
			for _, a := range group(ks[:i]) {
				for _, b := range group(ks[i:]) {
					if out = append(out, &tree{dir: n.dir, r: .5, a: a.copy(), b: b.copy()}); len(out) == maxNestings {
						return out
					}
				}
			}
		}
		return out
	}
	return group(kids)
}

type op struct{ do, uid, way, fresh string }

func (t *tree) replay(o op) *tree {
	if t.a == nil {
		if t.uid != o.uid {
			return t
		}
		if o.do == "close" {
			return nil
		}
		d, after := dirOf(o.way)
		n := &tree{dir: d, r: .5, a: t, b: &tree{uid: o.fresh}}
		if !after {
			n.a, n.b = n.b, n.a
		}
		return n
	}
	a, b := t.a.replay(o), t.b.replay(o)
	if a == nil {
		return b
	} else if b == nil {
		return a
	}
	t.a, t.b = a, b
	return t
}

func (t *tree) uids() []string {
	if t.a == nil {
		return []string{t.uid}
	}
	return append(t.a.uids(), t.b.uids()...)
}

type area [2]float64 // width, height

func (t *tree) axis() int {
	if t.dir == 'h' {
		return 0
	}
	return 1
}

func pixels(s paneSize) area {
	if s[0] == 0 {
		s[0], s[1] = 80, 24
	}
	if s[2] == 0 || s[3] == 0 {
		s[2], s[3] = s[0]*8, s[1]*17
	}
	return area{float64(s[2]), float64(s[3])}
}

// fit sets every share from the panes' real sizes and returns the whole's.
func (t *tree) fit(size map[string]paneSize) area {
	if t.a == nil {
		return pixels(size[t.uid])
	}
	a, b, i := t.a.fit(size), t.b.fit(size), t.axis()
	t.r = a[i] / (a[i] + b[i])
	out := area{max(a[0], b[0]), max(a[1], b[1])}
	out[i] = a[i] + b[i]
	return out
}

// splits visits every split with its length in pixels, outermost first; lengths follow
// shares changed on the way.
func (t *tree) splits(room area, f func(*tree, float64)) {
	if t.a == nil {
		return
	}
	i := t.axis()
	f(t, room[i])
	a, b := room, room
	a[i], b[i] = room[i]*t.r, room[i]*(1-t.r)
	t.a.splits(a, f)
	t.b.splits(b, f)
}

type place struct{ x0, y0, x1, y1 float64 }

// places is where the picture has every pane, 0..1.
func places(n *node, at place, out map[string]place) map[string]place {
	if n.leaf() {
		out[n.uid] = at
		return out
	}
	sum := 0.0
	for i, k := range n.kids {
		p := at
		if n.dir == 'h' {
			p.x0, p.x1 = at.x0+(at.x1-at.x0)*sum, at.x0+(at.x1-at.x0)*(sum+n.w[i])
		} else {
			p.y0, p.y1 = at.y0+(at.y1-at.y0)*sum, at.y0+(at.y1-at.y0)*(sum+n.w[i])
		}
		places(k, p, out)
		sum += n.w[i]
	}
	return out
}

// wanted is the share a split should have for its panes to be where goal puts them.
func (t *tree) wanted(goal map[string]place) float64 {
	reach := func(us []string) (lo, hi float64) {
		lo = 1
		for _, u := range us {
			g := goal[u]
			if t.dir == 'h' {
				lo, hi = min(lo, g.x0), max(hi, g.x1)
			} else {
				lo, hi = min(lo, g.y0), max(hi, g.y1)
			}
		}
		return lo, hi
	}
	lo, mid := reach(t.a.uids())
	_, hi := reach(t.b.uids())
	if hi <= lo {
		return .5
	}
	return max(shareMin, min(shareMax, (mid-lo)/(hi-lo)))
}

// handle is a pane with no split of direction d between it and t: resizing it moves the
// split just above t.
func (t *tree) handle(d byte) string {
	if t.a == nil {
		return t.uid
	}
	if t.dir == d {
		return ""
	}
	if u := t.a.handle(d); u != "" {
		return u
	}
	return t.b.handle(d)
}

type move struct {
	uid, way string
	points   int
}

func cellOf(size map[string]paneSize) area {
	for _, s := range size {
		if s[0] > 0 && s[1] > 0 && s[2] > 0 && s[3] > 0 {
			return area{float64(s[2]) / float64(s[0]), float64(s[3]) / float64(s[1])}
		}
	}
	return area{8, 17}
}

// plan is the moves that take every split to its place. A split in place to half a cell
// stays. Outer ones go first: moving one stretches what is inside. Changes t as Ghostty will.
func (t *tree) plan(goal map[string]place, room area, scale float64, cell area) (ms []move) {
	t.splits(room, func(n *tree, length float64) {
		delta := (n.wanted(goal) - n.r) * length
		pts := int(math.Round(math.Abs(delta) / scale))
		if pts < 1 || math.Abs(delta) < cell[n.axis()]*.6 {
			return
		}
		u := n.a.handle(n.dir)
		if u == "" {
			u = n.b.handle(n.dir)
		}
		if u == "" {
			return // no pane reaches it; counted by off
		}
		way, sign := "right", 1.0
		switch {
		case n.dir == 'h' && delta < 0:
			way = "left"
		case n.dir == 'v' && delta > 0:
			way = "down"
		case n.dir == 'v':
			way = "up"
		}
		if delta < 0 {
			sign = -1
		}
		ms = append(ms, move{u, way, pts})
		n.r += sign * float64(pts) * scale / length
	})
	return ms
}

func (m move) step() []string {
	return []string{"act", m.uid, "resize_split:" + m.way + "," + itoa(m.points)}
}

// play is t after moves, by Ghostty's rule: the nearest split of that direction moves.
func (t *tree) play(ms []move, room area, scale float64) *tree {
	for _, m := range ms {
		d, after := dirOf(m.way)
		var at *tree
		var length float64
		t.splits(room, func(n *tree, l float64) {
			if n.dir == d && contains(n.uids(), m.uid) {
				at, length = n, l // outermost first, so the last is the nearest
			}
		})
		if at != nil && length > 0 {
			by := float64(m.points) * scale / length
			if !after {
				by = -by
			}
			at.r = max(shareMin, min(shareMax, at.r+by))
		}
	}
	return t
}

// misfit is how far t is from the panes' real sizes, in pixels.
func (t *tree) misfit(size map[string]paneSize, room area) float64 {
	if t.a == nil {
		p := pixels(size[t.uid])
		return math.Abs(p[0]-room[0]) + math.Abs(p[1]-room[1])
	}
	i, a, b := t.axis(), room, room
	a[i], b[i] = room[i]*t.r, room[i]*(1-t.r)
	return t.a.misfit(size, a) + t.b.misfit(size, b)
}

func (t *tree) off(goal map[string]place, room, cell area) (n int) {
	t.splits(room, func(s *tree, length float64) {
		if math.Abs(s.wanted(goal)-s.r)*length > offBy*cell[s.axis()] {
			n++
		}
	})
	return n
}

// ---------------------------------------------------------------- applying

// screenScale is pixels per point on the screen in use: 2 on a Retina display.
func screenScale() float64 {
	out, _, _ := run(4*time.Second, "osascript", "-l", "JavaScript", "-e",
		"ObjC.import('AppKit'); $.NSScreen.mainScreen.backingScaleFactor")
	if v, err := strconv.ParseFloat(strings.TrimSpace(out), 64); err == nil && v >= 1 && v <= 4 {
		return v
	}
	return 2
}

func commandFor(w *order) string {
	switch {
	case w == nil || w.Show == "dashboard":
		return "zmx"
	case w.Show == "shell":
		return ""
	}
	m := findMachine(w.Machine)
	if m == nil {
		m = Local
	}
	return tabCommand(m, w.Name) + "; exit"
}

// growOps are the splits that grow n out of its first pane, the outer ones first.
func growOps(n *node) (ops []op) {
	if n.leaf() {
		return nil
	}
	way := "right"
	if n.dir == 'v' {
		way = "down"
	}
	prev := n.kids[0].leaves()[0]
	for _, k := range n.kids[1:] {
		f := k.leaves()[0]
		ops = append(ops, op{"split", prev.uid, way, f.uid})
		prev = f
	}
	for _, k := range n.kids {
		ops = append(ops, growOps(k)...)
	}
	return ops
}

// applyLayout makes the tab look like root. ops are what was done to the tree since it was
// read (`was`). With newTab the whole tree is built in a new tab instead. Returns what
// didn't work.
func applyLayout(root *node, ops []op, was *node, newTab bool, tty string, scale float64) (problems []string, err error) {
	if scale == 0 {
		scale = screenScale()
	}
	by := map[string]*node{}
	for _, l := range root.leaves() {
		by[l.uid] = l
	}
	before := measure(was.leaves(), false)
	trees := nestings(was)
	var room area
	for _, t := range trees {
		room = t.fit(before)
	}
	steps := [][]string{{"tab", tty}}
	if newTab {
		first := root.leaves()[0]
		steps = append(steps, []string{"newtab", first.uid, commandFor(first.what), "1"})
		ops = growOps(root)
		trees = []*tree{{uid: first.uid}}
	} else {
		for _, l := range was.leaves() {
			steps = append(steps, []string{"bind", l.uid, l.pane})
		}
	}
	fresh := map[string]bool{}
	for _, o := range ops {
		if o.do == "close" {
			steps = append(steps, []string{"close", o.uid})
		} else {
			var w *order
			if n := by[o.fresh]; n != nil {
				w = n.what
			}
			fresh[o.fresh] = true
			steps = append(steps, []string{"split", o.fresh, o.uid, o.way, commandFor(w), "1"})
		}
		for i := range trees {
			trees[i] = trees[i].replay(o)
		}
	}
	if len(ops) > 0 || newTab {
		steps = append(steps, []string{"wait", "120"}) // resize_split measures what is on screen
	}
	goal := places(root, place{0, 0, 1, 1}, map[string]place{})
	moves := trees[0].copy().plan(goal, room, scale, cellOf(before))
	for _, m := range moves {
		steps = append(steps, m.step())
	}
	rows, err := bridge(append(steps, []string{"report"}))
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if n := by[r[min(1, len(r)-1)]]; r[0] == "R" && len(r) >= 4 && n != nil {
			n.pane, n.tty = r[2], r[3]
		}
	}
	if !newTab {
		for _, l := range root.leaves() {
			if !l.me && !fresh[l.uid] && l.what != nil {
				if p := showIn(l); p != "" {
					problems = append(problems, p)
				}
			}
		}
	}
	if n := settle(root, trees, moves, goal, room, scale); n > 0 {
		problems = append(problems, plural(n, "divider")+" couldn't be moved there; drag in Ghostty")
	}
	return problems, nil
}

// showIn tells the MyZMX in an existing pane what to show, or types it into an idle shell.
func showIn(l *node) string {
	if tell(l.tty, *l.what) {
		return ""
	}
	if idleShell(l.tty) {
		if c := strings.TrimSuffix(commandFor(l.what), "; exit"); c != "" {
			bridge([][]string{{"bind", l.uid, l.pane}, {"type", l.uid, c}})
		}
		return ""
	}
	name := l.title
	if name == "" {
		name = "a pane"
	}
	return name + " is busy, so it was left as it is"
}

func idleShell(tty string) bool {
	out, _, err := run(3*time.Second, "ps", "-o", "pgid=,tpgid=,comm=", "-t", filepath.Base(tty))
	if err != nil {
		return false
	}
	n := 0
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || f[0] != f[1] {
			continue
		}
		if n++; !shells[strings.TrimPrefix(filepath.Base(f[2]), "-")] {
			return false
		}
	}
	return n > 0
}

// settle checks what Ghostty made of the moves and corrects it if need be, twice at most:
// with the nesting and the scale that best explain what they did. Returns how many dividers
// are still off.
func settle(root *node, trees []*tree, moves []move, goal map[string]place, room area, scale float64) int {
	panes := map[string]string{}
	for _, l := range root.leaves() {
		panes[l.uid] = l.pane
	}
	for left := 2; ; left-- {
		size := measure(root.leaves(), true)
		for _, s := range size {
			if s[0] == 0 {
				return 0 // a pane's tty isn't there yet: can't tell
			}
		}
		now := trees[0].copy()
		room = now.fit(size)
		bad := now.off(goal, room, cellOf(size))
		if bad == 0 || left == 0 {
			return bad
		}
		best, bestScale, least := 0, scale, math.Inf(1)
		for i, t := range trees {
			for _, k := range []float64{scale, 1, 2, 3} {
				if d := t.copy().play(moves, room, k).misfit(size, room); d < least-1e-6 {
					best, bestScale, least = i, k, d
				}
			}
		}
		scale = bestScale
		trees[0], trees[best] = trees[best], trees[0]
		for _, t := range trees {
			t.fit(size)
		}
		moves = trees[0].copy().plan(goal, room, scale, cellOf(size))
		if len(moves) == 0 {
			return bad
		}
		var steps [][]string
		for _, m := range moves {
			steps = append(steps, []string{"bind", m.uid, panes[m.uid]})
		}
		for _, m := range moves {
			steps = append(steps, m.step())
		}
		if _, err := bridge(steps); err != nil {
			return bad
		}
	}
}
