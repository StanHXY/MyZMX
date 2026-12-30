// Package app is MyZMX itself: the dashboard, the view of a session, the pane arranger, and
// what they know about sessions, machines and Ghostty.
package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/StanHXY/MyZMX/vt"
)

// The interface is grey; colour means something: running, ended, failed. The greys and the
// three colours are macOS's own dark ones.
type colour struct {
	f, b string // as text, as background
	rgb  [3]int
}

var (
	text    = hex("#e8e8ed")
	bright  = hex("#ffffff")
	dim     = hex("#98989d")
	faint   = hex("#68686e")
	line    = hex("#2e2e32") // between things
	panel   = hex("#1c1c1f") // the selected session and its screen
	edge    = hex("#37373b") // a line on it
	under   = hex("#232327") // the rule under a title: ▁ is thicker than ─, so it is fainter
	underOn = hex("#2c2c30") // the same on the raised surface
	hover   = hex("#323236")
	menuBg  = hex("#29292c")
	menuOn  = hex("#3e3e43")
	blue    = hex("#4da3ff")
	violet  = hex("#9a7bff")
	green   = hex("#32d15b")
	red     = hex("#ff6961")
	redBg   = hex("#3a1d1f")
	ink     = hex("#101012")
)

const (
	bold   = "\x1b[1m"
	reset  = "\x1b[0m"
	margin = 2
	gap    = 3
)

// macOS's Terminal only draws 24-bit colour since macOS 26, and says so in $COLORTERM.
var truecolor = os.Getenv("TERM_PROGRAM") != "Apple_Terminal" || os.Getenv("COLORTERM") != ""

func init() {
	if !truecolor {
		vt.RGB = sgrRGB
	}
}

func hex(h string) colour {
	var r, g, b int
	fmt.Sscanf(h, "#%02x%02x%02x", &r, &g, &b)
	return rgb(r, g, b)
}

func rgb(r, g, b int) colour {
	return colour{"\x1b[" + sgrRGB(38, r, g, b)[1:] + "m", "\x1b[" + sgrRGB(48, r, g, b)[1:] + "m", [3]int{r, g, b}}
}

func sgrRGB(code, r, g, b int) string {
	if truecolor {
		return fmt.Sprintf(";%d;2;%d;%d;%d", code, r, g, b)
	}
	return fmt.Sprintf(";%d;5;%d", code, near256(r, g, b))
}

// near256 is the closest of the indexed colours: the 6x6x6 cube or the grey ramp.
func near256(r, g, b int) int {
	step := func(v int) int {
		if v < 48 {
			return 0
		} else if v < 115 {
			return 1
		}
		return (v - 35) / 40
	}
	cube := [6]int{0, 95, 135, 175, 215, 255}
	far := func(x, y, z int) int { return (x-r)*(x-r) + (y-g)*(y-g) + (z-b)*(z-b) }
	i, j, k := step(r), step(g), step(b)
	n := max(0, min(23, ((r+g+b)/3-3)/10))
	if grey := 8 + 10*n; far(grey, grey, grey) < far(cube[i], cube[j], cube[k]) {
		return 232 + n
	}
	return 16 + 36*i + 6*j + k
}

// mix is a colour part of the way (0..1) from a to b.
func mix(a, b colour, t float64) colour {
	at := func(i int) int { return a.rgb[i] + int(float64(b.rgb[i]-a.rgb[i])*t) }
	return rgb(at(0), at(1), at(2))
}

func width(s string) int {
	n := 0
	for _, r := range s {
		n += vt.Width(r)
	}
	return n
}

// clip cuts s to w cells, ending with … if it was cut.
func clip(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if width(s) <= w {
		return s
	}
	n := 0
	for i, r := range s {
		if n += vt.Width(r); n > w-1 {
			return s[:i] + "…"
		}
	}
	return s
}

// clipLeft cuts from the left, for paths.
func clipLeft(s string, w int) string {
	if w <= 0 || width(s) <= w {
		return clip(s, w)
	}
	rs, n := []rune(s), 0
	for i := len(rs) - 1; i >= 0; i-- {
		if n += vt.Width(rs[i]); n > w-1 {
			return "…" + string(rs[i+1:])
		}
	}
	return s
}

func pad(s string, w int) string {
	s = clip(s, w)
	return s + strings.Repeat(" ", max(0, w-width(s)))
}

func rep(s string, n int) string { return strings.Repeat(s, max(0, n)) }

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// span is a piece of styled text.
type span struct{ style, text string }

func spansWidth(ss []span) int {
	n := 0
	for _, s := range ss {
		n += width(s.text)
	}
	return n
}
