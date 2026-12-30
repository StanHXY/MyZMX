package app

import (
	"math"
	"strings"
)

// The top of a screen is a row that says where you are, over a thin line. In a session the
// line has the colour of its state; elsewhere it is always the same, blue into violet, and quiet.
//
// What matters more looks like more, in five steps: the logo (bold, in
// colour, once on a screen); the session that is selected or shown (bold, bright);
// the others (text); what they are about: groups, commands, counts (dim); times and hints
// (faint).
const topRows = 2

// brand is the logo: My, and ZMX in the accent colour, a little brighter to carry the weight
// that a terminal's bold can't.
func brand() []span {
	return []span{{dim.f + bold, "My"}, {mix(blue, bright, .18).f + bold, "ZMX"}}
}

// light draws the line, from one colour to another; bend above 1 keeps the first one longer.
// It is `dash`: "━" with air on both sides, or "▁" with what follows close under it.
func light(f *frame, from, to colour, bend float64, dash string) {
	b, last := strings.Builder{}, ""
	for x := 0; x < f.w; x++ {
		t := float64(x) / float64(f.w)
		if s := mix(from, to, math.Pow(t, bend)).f; s != last {
			b.WriteString(s)
			last = s
		}
		b.WriteString(dash)
	}
	f.put(1, 0, "", b.String())
}

func homeLight(f *frame) { light(f, mix(blue, line, .62), mix(violet, line, .62), 1, "▁") }

func stateLight(f *frame, k kind) {
	c := edge
	if k != idle && k != lost {
		c = marks[k].c
	}
	light(f, c, mix(c, line, .85), 2, "━")
}

// tally says how many sessions are doing what, in words. Only a failure has a colour.
func tally(ss []*Session) (out []span) {
	n := map[kind]int{}
	for _, s := range ss {
		k, _, _, _ := s.status()
		n[k]++
	}
	for _, k := range []kind{running, failed, done, idle} {
		if n[k] == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, span{"", rep(" ", gap)})
		}
		c := dim
		if k == failed {
			c = red
		}
		out = append(out, span{c.f, itoa(n[k]) + " " + marks[k].word})
	}
	return out
}
