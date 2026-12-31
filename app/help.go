package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/StanHXY/MyZMX/sys"
)

// Every key and command, in this one list: `?` shows it over any screen, `zmx help` prints it.
var helpSections = []struct {
	id, title string
	items     [][2]string
}{
	{"dashboard", "Dashboard", [][2]string{
		{"↑ ↓", "select a session"},
		{"⏎", "open it; inside a session, in a new tab"},
		{"/", "find by name, note, command, folder"},
		{"n", "new session"},
		{"R", "rename it"},
		{"e", "edit its note"},
		{"P", "pin it on top, or unpin it"},
		{"c", "copy its id"},
		{"t", "open it in a new tab"},
		{"s", "open it in a split"},
		{"a", "open all in tabs"},
		{"p", "arrange this tab's panes"},
		{"m", "add another computer"},
		{"x", "kill it"},
		{"X", "kill all on that computer"},
		{"f", "performance: what MyZMX and zmx use"},
		{"r", "refresh"},
		{"?", "this help"},
		{"q", "quit"},
		{"click", "open"},
		{"right-click", "everything you can do with it"},
	}},
	{"session", "Inside a session", [][2]string{
		{"ctrl+\\", "leave it running"},
		{"wheel", "scroll back"},
		{"drag", "select and copy"},
		{"shift+drag", "the terminal's own selection"},
		{"right-click", "copy, paste, find, rename, note, pin, panes, help"},
		{"‹ sessions", "go to the dashboard"},
	}},
	{"scrolled", "Scrolled back in a session", [][2]string{
		{"PgUp PgDn", "a page up, down"},
		{"↑ ↓  k j", "a line up, down"},
		{"g G", "top, back to live"},
		{"/", "find"},
		{"n N", "next, previous match"},
		{"q esc", "back to live"},
	}},
	{"panes", "Arranging panes", [][2]string{
		{"1 – 8", "a layout"},
		{"← ↑ ↓ →", "select a pane"},
		{"r d", "split right, down"},
		{"s", "choose what it shows"},
		{"x", "close it"},
		{"=", "equal sizes"},
		{"⏎", "apply"},
		{"t", "build it in a new tab"},
		{"esc", "leave all as it was"},
		{"drag", "a gap to resize, a session onto a pane"},
	}},
	{"commands", "Commands", [][2]string{
		{"zmx", "the dashboard"},
		{"zmx a <name>", "start or enter a session"},
		{"zmx a --host <pc> <name>", "one on another computer"},
		{"zmx ls [-a]", "list; -a for every computer"},
		{"zmx rename <name> <new>", "the old name goes on working"},
		{"zmx pin / unpin <name>", "keep it on top"},
		{"zmx note <name> [text]", "show or set a note"},
		{"myzmx update", "get the latest version"},
		{"zmx k <name>", "kill a session"},
		{"zmx ka [--host <pc>]", "kill all"},
		{"zmx up / down [file]", "start / end .zmx sessions"},
		{"zmx panes", "arrange this tab's panes"},
		{"zmx help", "everything, zmx's own too"},
	}},
}

// helpLines lays the sections out in as many columns as fit, those of `place` first.
func helpLines(place string, w int) []string {
	n := 1 + (w-28)/60
	n = max(1, min(3, n))
	cw := (w - 6*(n-1)) / n
	cols := make([][]string, n)
	add := func(mine bool) {
		for _, s := range helpSections {
			if (s.id == place || place == "session" && s.id == "scrolled") != mine {
				continue
			}
			c := 0
			for i := range cols {
				if len(cols[i]) < len(cols[c]) {
					c = i
				}
			}
			if len(cols[c]) > 0 {
				cols[c] = append(cols[c], rep(" ", cw))
			}
			kw := 0
			for _, it := range s.items {
				kw = max(kw, width(it[0]))
			}
			kw = min(kw, max(8, cw/2))
			cols[c] = append(cols[c], dim.f+pad(s.title, cw)+reset, line.f+rep("─", cw)+reset)
			for _, it := range s.items {
				cols[c] = append(cols[c], text.f+pad(it[0], kw)+reset+"   "+dim.f+pad(it[1], cw-kw-3)+reset)
			}
		}
	}
	add(true)
	add(false)
	var out []string
	for y := 0; ; y++ {
		row, any := make([]string, n), false
		for i := range cols {
			if row[i] = rep(" ", cw); y < len(cols[i]) {
				row[i], any = cols[i][y], true
			}
		}
		if !any {
			return out
		}
		out = append(out, strings.Join(row, "      "))
	}
}

// helpPanel is the list over a screen, scrolled when it doesn't fit.
type helpPanel struct {
	place     string
	off, most int
}

func (p *helpPanel) draw(f *frame, top, bottom int) {
	ls := helpLines(p.place, f.w-2*margin)
	p.most = max(0, len(ls)-(bottom-top))
	p.off = max(0, min(p.off, p.most))
	for i, l := range ls[p.off:min(len(ls), p.off+bottom-top)] {
		f.put(top+i, margin, "", l)
	}
}

func (p *helpPanel) scroll(n int) { p.off += n }

// key says whether the panel stays.
func (p *helpPanel) key(k string) bool {
	switch k {
	case "up", "k":
		p.off--
	case "down", "j":
		p.off++
	case "pgup":
		p.off -= 10
	case "pgdn", " ":
		p.off += 10
	default:
		return k != "esc" && k != "q" && k != "?" && k != "enter"
	}
	return true
}

func cmdHelp() int {
	w := 100
	if z, err := sys.GetSize(os.Stdout); err == nil && z.Cols > 0 {
		w = max(40, min(int(z.Cols), 170))
	}
	fmt.Println()
	fmt.Println("  " + joined(brand()) + reset + faint.f + "   every command and key" + reset + "\n")
	for _, l := range helpLines("commands", w-2*margin) {
		fmt.Println("  " + l)
	}
	out, errs, _ := run(4*time.Second, append(append([]string{}, zmx...), "help")...)
	if strings.TrimSpace(out) == "" {
		out = errs
	}
	if len(zmx) == 1 && strings.TrimSpace(out) != "" {
		fmt.Println("\n  " + dim.f + "zmx's own commands" + reset + faint.f + "   all of them work too" + reset)
		fmt.Println("  " + line.f + rep("─", w-2*margin) + reset)
		fmt.Println(strings.TrimRight(out, "\n"))
	}
	return 0
}

func joined(ss []span) string {
	var b strings.Builder
	for _, s := range ss {
		b.WriteString(s.style + s.text + reset)
	}
	return b.String()
}
