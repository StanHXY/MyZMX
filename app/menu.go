package app

// menu is the right-click menu: a raised panel at the pointer. It says what to draw and
// maps the pointer and keys to an action; whoever shows it runs that.
type menu struct {
	items      []item
	x, y, w, h int
	hover      int
	fromX      int // where the click was: letting go there isn't a choice
	fromY      int
}

// item with no label is a divider; with no action it is shown but can't be chosen.
type item struct {
	label, key string
	act        action
}

func newMenu(items []item, x, y, rows, cols int) *menu {
	m := &menu{items: items, hover: -1, fromX: x, fromY: y, h: len(items) + 2}
	lw, kw := 0, 0
	for _, i := range items {
		lw, kw = max(lw, width(i.label)), max(kw, width(i.key))
	}
	m.w = min(cols, max(26, 2+lw+3+kw+2))
	if m.x = x + 1; m.x+m.w > cols { // flip when it would leave the window
		m.x = max(0, x-m.w)
	}
	if m.y = y; m.y+m.h > rows {
		m.y = max(0, y-m.h+1)
	}
	return m
}

func (m *menu) can(i int) bool { return i >= 0 && i < len(m.items) && m.items[i].act.do != "" }

func (m *menu) at(x, y int) (i int, inside bool) {
	if x < m.x || x >= m.x+m.w || y < m.y || y >= m.y+m.h {
		return -1, false
	}
	if i = y - m.y - 1; !m.can(i) {
		i = -1
	}
	return i, true
}

// key: act to run it, shut to close the menu.
func (m *menu) key(k string) (act *action, shut bool) {
	switch k {
	case "esc", "q", "quit":
		return nil, true
	case "up", "down":
		step := 1
		if k == "up" {
			step = -1
			if m.hover < 0 {
				m.hover = len(m.items)
			}
		}
		for n := 0; n < len(m.items); n++ {
			m.hover = (m.hover + step + len(m.items)) % len(m.items)
			if m.can(m.hover) {
				break
			}
		}
		return nil, false
	case "enter":
		if m.can(m.hover) {
			return &m.items[m.hover].act, true
		}
		return nil, false
	}
	for i, it := range m.items {
		if it.key == k && m.can(i) {
			return &m.items[i].act, true
		}
	}
	return nil, false
}

// pointer: a click, or a press-drag-release, on an item runs it; a click outside closes.
func (m *menu) pointer(e *mouse) (act *action, shut bool) {
	i, inside := m.at(e.x, e.y)
	switch {
	case e.b&64 != 0:
	case e.motion():
		m.hover = i
	case !e.press:
		if e.button() == 2 && i >= 0 && (e.x != m.fromX || e.y != m.fromY) {
			return &m.items[i].act, true
		}
	case !inside:
		return nil, true
	case i >= 0 && e.button() == 0:
		return &m.items[i].act, true
	}
	return nil, false
}

func (m *menu) draw(f *frame) {
	for r := 0; r < m.h; r++ {
		f.fill(m.y+r, m.x, m.w, menuBg)
	}
	for i, it := range m.items {
		y := m.y + 1 + i
		if it.label == "" {
			f.put(y, m.x+2, menuBg.b+edge.f, rep("─", m.w-4))
			continue
		}
		c, back := text, menuBg
		if i == m.hover {
			c, back = bright, menuOn
			f.fill(y, m.x, m.w, back)
		}
		if !m.can(i) {
			c = faint
		} else {
			f.put(y, m.x+m.w-2-width(it.key), back.b+faint.f, it.key)
		}
		f.put(y, m.x+2, back.b+c.f, clip(it.label, m.w-4-width(it.key)))
	}
}
