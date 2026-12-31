package app

import (
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

func itoa(n int) string { return strconv.Itoa(n) }

// page is what the dashboard and the pane arranger share: a menu, the help, a line to type
// in, a question in red, a message, and the row of keys at the bottom, which are buttons.
type page struct {
	*screen
	mu       sync.Mutex // held while an event is handled and drawn; threads take it to report
	f        *frame
	hover    action
	menu     *menu
	help     sheet // over the page: the keys, the performance
	prompt   *prompt
	question *question
	msg      string
	msgEnd   time.Time
	over     bool // leave this page
}

type prompt struct {
	label, text, hint string
	enter             func(string) // nil after Esc
	change            func(string)
	quiet             bool // drawn by the page itself
}

type question struct {
	text, verb string
	yes        func()
}

type keyHint struct{ key, label, do string }

// sheet is something to read that covers a page until it is put away.
type sheet interface {
	draw(f *frame, top, bottom int)
	scroll(n int)
	key(k string) (stays bool)
}

// body is what a page adds: how it is drawn, and what keys, clicks and actions do.
type body interface {
	draw(f *frame)
	key(k string)
	mouse(m *mouse, on action, hit bool)
	act(a action)
	tick()
}

func (p *page) flash(s string) {
	p.msg, p.msgEnd = s, time.Now().Add(4*time.Second)
	poke(p.dirty)
}

func (p *page) ask(label, text, hint string, enter func(string)) {
	p.prompt = &prompt{label: label, text: text, hint: hint, enter: enter}
}

func (p *page) openMenu(items []item, x, y int) { p.menu = newMenu(items, x, y, p.rows, p.cols) }

func (p *page) redraw(b body) {
	p.f = newFrame(p.rows, p.cols)
	b.draw(p.f)
	if p.menu != nil {
		p.menu.draw(p.f)
	}
	p.show(p.f)
}

// loop runs the page until something sets over, or the window closes (false).
func (p *page) loop(b body) bool {
	var in typist
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	take := func(raw []byte) {
		asked := p.question
		for _, e := range events(raw) {
			if p.question != nil && p.question != asked && e.mouse == nil {
				continue // typed before it was asked (a paste): no answer to it
			}
			p.event(b, e)
			if p.over {
				return
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.drawn = nil
	p.redraw(b)
	for !p.over {
		p.mu.Unlock()
		var raw []byte
		late, news, second, gone := false, false, false, false
		select {
		case raw = <-p.typed:
		case <-in.timer:
			late = true
		case <-p.resized:
			news = true
		case <-p.dirty:
		case <-tick.C:
			second = true
		case <-p.gone:
			gone = true
		}
		p.mu.Lock()
		switch {
		case gone:
			return false
		case raw != nil:
			take(in.feed(raw))
		case late:
			take(in.late())
		case news:
			p.measure()
			p.menu = nil
		case second:
			b.tick()
		}
		if !p.over {
			p.redraw(b)
		}
	}
	return true
}

func (p *page) event(b body, e event) {
	if e.key == "focus" || e.key == "blur" {
		p.focused = e.key == "focus"
		b.tick()
		return
	}
	if e.mouse != nil {
		p.pointer(b, e.mouse)
		return
	}
	k := e.key
	switch {
	case p.help != nil:
		if !p.help.key(k) {
			p.help = nil
		}
	case p.question != nil:
		p.answer(k == "enter", k == "esc" || k == "n" || k == "q")
	case p.prompt != nil:
		p.type_(k, e.typed)
	case p.menu != nil:
		act, shut := p.menu.key(k)
		if shut {
			p.menu = nil
		}
		if act != nil {
			b.act(*act)
		}
	case k == "?":
		b.act(action{do: "help"})
	case e.typed && len(k) > 1 && strings.Trim(k, "jk") == "": // typed faster than read
		for _, c := range k {
			b.key(string(c))
		}
	case e.typed && len(k) > 1 && k[0] == '/':
		b.key("/")
		p.event(b, event{key: k[1:], typed: true})
	default:
		b.key(k)
	}
}

func (p *page) answer(yes, no bool) {
	if q := p.question; yes || no {
		p.question = nil
		p.hover = action{}
		if yes {
			q.yes()
		}
	}
}

func (p *page) type_(k string, typed bool) {
	q := p.prompt
	was := q.text
	switch {
	case typed:
		q.text += strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return -1
			}
			return r
		}, k)
	case k == "bs" && q.text != "":
		r := []rune(q.text)
		q.text = string(r[:len(r)-1])
	case k == "clear":
		q.text = ""
	case k == "enter":
		p.prompt = nil
		if q.enter != nil {
			q.enter(q.text)
		}
		return
	case k == "esc":
		p.prompt = nil
		if q.change != nil {
			q.change("")
		}
		return
	}
	if q.change != nil && q.text != was {
		q.change(q.text)
	}
}

func (p *page) pointer(b body, m *mouse) {
	if p.help != nil {
		if m.wheel() != 0 {
			p.help.scroll(3 * m.wheel())
		} else if m.press && !m.motion() {
			p.help = nil
		}
		return
	}
	if p.menu != nil {
		act, shut := p.menu.pointer(m)
		if shut {
			p.menu = nil
		}
		if act != nil {
			b.act(*act)
			return
		}
		if !shut || m.button() != 2 { // a right click elsewhere opens the menu there
			return
		}
	}
	on, hit := p.f.on(m.x, m.y)
	p.hover = on
	if p.question != nil {
		if m.press && !m.motion() && m.button() == 0 {
			p.answer(on.do == "yes", on.do == "no")
		}
		return
	}
	if p.prompt != nil && !p.prompt.quiet {
		return
	}
	b.mouse(m, on, hit)
}

// footer is the bottom row: the question, the prompt, a message, or the keys.
func (p *page) footer(f *frame, keys []keyHint, right string) {
	y, w := f.h-1, f.w
	button := func(x int, k keyHint, key, label colour, back string) int {
		n := width(k.key) + 1 + width(k.label)
		if p.hover.do == k.do && k.do != "" {
			f.fill(y, x-1, n+2, hover)
			back, label = hover.b, bright
		}
		f.put(y, x, back+key.f, k.key)
		f.put(y, x+width(k.key)+1, back+label.f, k.label)
		f.hot(y, x-1, x+n+1, action{do: k.do})
		return n
	}
	switch {
	case p.question != nil:
		q := p.question
		f.fill(y, 0, w, redBg)
		x := w - margin - 10
		button(x, keyHint{"esc", "cancel", "no"}, text, dim, redBg.b)
		x -= gap + 2 + width(q.verb)
		button(x, keyHint{"⏎", q.verb, "yes"}, red, red, redBg.b)
		f.put(y, margin, redBg.b+red.f+bold, clip(q.text, x-margin-2))
	case p.prompt != nil && p.prompt.quiet: // the text is on top
		f.put(y, margin, faint.f, "⏎ keep   esc clear")
	case p.prompt != nil:
		q, end := p.prompt, "⏎ ok   esc cancel"
		f.put(y, margin, blue.f, q.label)
		x := margin + width(q.label) + 1
		room := w - margin - width(end) - gap - x
		shown := q.text
		for width(shown) > max(0, room-1) {
			shown = shown[len(string([]rune(shown)[:1])):]
		}
		f.put(y, x, bright.f, shown+"▏")
		if q.text == "" {
			f.put(y, x+2, faint.f, clip(q.hint, room-3))
		}
		f.put(y, w-margin-width(end), faint.f, end)
	case p.msg != "" && time.Now().Before(p.msgEnd):
		f.put(y, margin, text.f, clip(p.msg, w-2*margin))
	default:
		x := margin
		for len(keys) > 0 { // those that fit, the last ones (help, back) always
			n := 0
			for _, k := range keys {
				n += width(k.key) + 1 + width(k.label) + gap
			}
			if n <= w-2*margin-width(right) || len(keys) == 1 {
				break
			}
			keys = append(append([]keyHint{}, keys[:max(0, len(keys)-2)]...), keys[len(keys)-1])
		}
		for _, k := range keys {
			x += button(x, k, dim, faint, "") + gap
		}
		if right != "" && x < w-margin-width(right) {
			f.put(y, w-margin-width(right), faint.f, right)
		}
	}
}
