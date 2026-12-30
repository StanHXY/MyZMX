package app

import (
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The pane arranger's layouts, against a simulated Ghostty tab (tests/fake_osascript).

const meTTY = "/dev/ttys000"

type fakeTab struct {
	*testing.T
	dir string
}

type J = map[string]any

func tab(t *testing.T) fakeTab {
	dir := t.TempDir()
	fake, _ := filepath.Abs("../tests/fake_osascript")
	os.Symlink(fake, filepath.Join(dir, "osascript"))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("ZMXUI_FAKE_TTY", dir)
	inGhostty = true
	return fakeTab{t, dir}
}

func sp(d string, a, b J, r ...float64) J {
	if r == nil {
		r = []float64{.5}
	}
	return J{"dir": d, "r": r[0], "a": a, "b": b}
}
func pn(s string) J { return J{"id": s} }

func (t fakeTab) set(tree J, scale float64, more J) *node {
	t.Helper()
	ttys, first := J{}, ""
	var walk func(n J)
	walk = func(n J) {
		if id, ok := n["id"].(string); ok {
			if first == "" {
				first = id
			}
			s := "00" + itoa(len(ttys))
			ttys[id] = "ttys" + s[len(s)-3:]
			return
		}
		walk(n["a"].(J))
		walk(n["b"].(J))
	}
	walk(tree)
	st := J{"tree": tree, "ttys": ttys, "focus": first, "w": 1500, "h": 950, "scale": scale, "cell": []float64{12 * scale, 25 * scale}, "each_step": true}
	for k, v := range more {
		st[k] = v
	}
	b, _ := json.Marshal(st)
	os.WriteFile(t.dir+"/tab.json", b, 0o644)
	os.WriteFile(t.dir+"/log.jsonl", nil, 0o644)
	n, err := readTab(meTTY)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

type tabState struct {
	Tree   J
	W, H   float64
	Scale  float64
	Cell   []float64
	Bounds map[string][]float64
	Inputs map[string]string
}

func (t fakeTab) state() (s tabState) {
	b, _ := os.ReadFile(t.dir + "/tab.json")
	json.Unmarshal(b, &s)
	return s
}

func (t fakeTab) resizes() int {
	b, _ := os.ReadFile(t.dir + "/log.jsonl")
	return strings.Count(string(b), `"why": "resize"`)
}

// check: every pane is where the picture has it, to about a cell.
func (t fakeTab) check(root *node) {
	t.Helper()
	s := t.state()
	at := places(root, place{0, 0, 1, 1}, map[string]place{})
	for _, l := range root.leaves() {
		p, got := at[l.uid], s.Bounds[l.pane]
		if got == nil {
			t.Fatalf("%s has no pane", l.uid)
		}
		want := []float64{p.x0 * s.W, p.y0 * s.H, (p.x1 - p.x0) * s.W, (p.y1 - p.y0) * s.H}
		for i := range want {
			if math.Abs(got[i]-want[i]) >= s.Cell[i%2]/s.Scale*1.6 {
				t.Errorf("%s is at %v, not %v", l.uid, got, want)
				break
			}
		}
	}
}

func (t fakeTab) apply(base, root *node, ops []op, newTab bool) (problems []string, moves int) {
	t.Helper()
	n := t.resizes()
	problems, err := applyLayout(root, ops, base, newTab, meTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return problems, t.resizes() - n
}

func (t fakeTab) preset(i int, base *node) (*node, []op) {
	a := &arranger{page: page{screen: &screen{dirty: make(chan bool, 1)}}}
	a.took(base, nil)
	a.preset(i)
	return a.tree, a.ops
}

func TestPresetsDoNotShake(t *testing.T) {
	for _, scale := range []float64{1, 2} {
		for i := range presets[1:] {
			t.Run(presets[i+1].name, func(t *testing.T) {
				f := tab(t)
				base := f.set(pn("A"), scale, nil)
				root, ops := f.preset(i+1, base.copy())
				problems, moves := f.apply(base, root, ops, false)
				if problems != nil || moves >= len(root.leaves()) {
					t.Error(problems, moves)
				}
				f.check(root)
			})
		}
	}
}

func TestNothingChangedMovesNothing(t *testing.T) {
	f := tab(t)
	base := f.set(sp("h", pn("A"), sp("v", pn("B"), pn("C"), .3), .62), 2, nil)
	if p, n := f.apply(base, base.copy(), nil, false); p != nil || n != 0 {
		t.Error(p, n)
	}
}

func TestNewTab(t *testing.T) {
	f := tab(t)
	base := f.set(sp("h", pn("A"), pn("B")), 2, nil)
	root, _ := f.preset(7, base.copy())
	for i, l := range root.leaves() {
		*l = node{uid: "t" + itoa(i), what: &order{Show: "dashboard"}}
	}
	if p, _ := f.apply(base, root, nil, true); p != nil {
		t.Error(p)
	}
	f.check(root)
}

// The window is on another screen than the one macOS named.
func TestWrongScaleIsCorrected(t *testing.T) {
	for _, c := range [][2]float64{{2, 1}, {1, 2}} {
		f := tab(t)
		base := f.set(pn("A"), c[1], J{"scale_said": c[0]})
		root, ops := f.preset(7, base.copy())
		if p, _ := f.apply(base, root, ops, false); p != nil {
			t.Error(c, p)
		}
		f.check(root)
	}
}

// Two by two: rows of columns and columns of rows look the same.
func TestGridNestingIsFound(t *testing.T) {
	f := tab(t)
	rows := sp("v", sp("h", pn("A"), pn("B")), sp("h", pn("C"), pn("D")))
	cols := sp("h", sp("v", pn("A"), pn("C")), sp("v", pn("B"), pn("D")))
	if f.set(rows, 2, nil).dir != 'v' || f.set(cols, 2, nil).dir != 'h' {
		t.Error("wrong nesting")
	}
	a, _ := json.Marshal(f.state().Tree)
	if b, _ := json.Marshal(cols); string(a) != string(b) {
		t.Error("nudged but not put back:", string(a))
	}
}

func TestAnyNestingOfARow(t *testing.T) {
	a, b, c, d := pn("A"), pn("B"), pn("C"), pn("D")
	for i, n := range []J{sp("h", sp("h", sp("h", a, b), c), d), sp("h", a, sp("h", sp("h", b, c), d)), sp("h", sp("h", a, sp("h", b, c)), d)} {
		f := tab(t)
		base := f.set(n, 2, nil)
		root := base.copy()
		root.w = []float64{.4, .15, .25, .2}
		if p, _ := f.apply(base, root, nil, false); p != nil {
			t.Error(i, p)
		}
		f.check(root)
	}
}

// Between two pairs of the same direction no pane can move the middle divider.
func TestOutOfReachIsSaid(t *testing.T) {
	f := tab(t)
	base := f.set(sp("h", sp("h", pn("A"), pn("B")), sp("h", pn("C"), pn("D"))), 2, nil)
	root := base.copy()
	root.w = []float64{.4, .3, .15, .15}
	if p, n := f.apply(base, root, nil, false); p == nil || n >= 12 {
		t.Error(p, n)
	}
}

func TestRandomEdits(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for c := 0; c < 60; c++ {
		f := tab(t)
		base := f.set(pn("A"), float64(1+r.Intn(2)), nil)
		root := base.copy()
		var ops []op
		for i := 0; i < 1+r.Intn(5); i++ {
			ls := root.leaves()
			at := ls[r.Intn(len(ls))]
			if len(ls) > 2 && r.Float64() < .25 && !at.me {
				ops = append(ops, op{do: "close", uid: at.uid})
				root = closeNode(root, at)
				continue
			}
			way := []string{"right", "down", "left", "up"}[r.Intn(4)]
			n := &node{uid: "n" + itoa(i), what: &order{Show: "dashboard"}}
			ops = append(ops, op{"split", at.uid, way, n.uid})
			root = splitNode(root, at, way, n)
		}
		var weigh func(n *node)
		weigh = func(n *node) {
			sum := 0.0
			for i := range n.w {
				n.w[i] = 1 + r.Float64()
				sum += n.w[i]
			}
			for i := range n.w {
				n.w[i] /= sum
				weigh(n.kids[i])
			}
		}
		weigh(root)
		p, moves := f.apply(base, root, ops, false)
		if p == nil {
			f.check(root)
		}
		if moves > len(root.leaves()) {
			t.Errorf("case %d: %d moves for %d panes", c, moves, len(root.leaves()))
		}
		if t.Failed() {
			t.Fatal("case", c)
		}
	}
}
