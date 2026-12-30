package vt

import "unicode"

type span struct{ lo, hi rune }

// East Asian Wide and Fullwidth (Unicode), as one sorted table; see gen_width.py.
// Width is how many cells a character takes: 0, 1 or 2.
func Width(r rune) int {
	if r < 0x300 {
		return 1
	}
	if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
		return 0
	}
	lo, hi := 0, len(wide)
	for lo < hi {
		m := (lo + hi) / 2
		if r > wide[m].hi {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(wide) && r >= wide[lo].lo {
		return 2
	}
	return 1
}
