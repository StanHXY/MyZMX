"""The full-screen dashboard (bare `zmx`).

Sessions from this Mac and the ones in ~/.config/zmx-ui/hosts (machines.py), grouped by
Mac when there is more than one. Each row: attached dot, name, note, uptime; under it the
session's status (what runs or ran last, and how it ended) and its id. The right side is
a live preview of the selected session's screen, in its own colours.

Mouse: hovering a session selects it, a click opens it, ⧉ copies its id, the footer's
keys are buttons, the wheel moves through the list, a right click opens a menu (on a
session: what you can do with it; on a Mac's name: sign in, rename, remove; elsewhere:
new, open all, add a Mac, refresh, kill all).

Other Macs are added here, not in a file: "+ add a Mac" under the list asks for an
address, checks it, signs in once if that Mac wants a password, and asks for a name.

Data comes from background threads (one per Mac, one for the preview), so a slow or
unreachable Mac never holds up the keyboard.
"""
import base64
import os
import re
import select
import shutil
import signal
import subprocess
import sys
import termios
import threading
import time
import tty

from . import machines, vt
from .data import (attached, lost, note, output, plain, preview, preview_vt, set_note,
                   short_dir, status, status_parts, to_clipboard, uptime, with_running)
from .ghostty import DIRECTIONS, available, ghostty_open, why_not
from .look import (ACCENT, BAR_BG, BOLD, BRIGHT, COPY, DIM, DOT_LOST, DOT_OFF, DOT_ON, FAINT,
                   GAP, HOVER, LINE, MARGIN, OK, RESET, RUNNING, SEL, SEP, TEXT, bg, block,
                   clip, clip_left, fg, pad, rule, width)
from .menu import Menu

KEYS = {"\x1b[A": "up", "\x1bOA": "up", "\x1b[B": "down", "\x1bOB": "down",
        "\x1b[C": "right", "\x1bOC": "right", "\x1b[D": "left", "\x1bOD": "left",
        "\r": "enter", "\n": "enter", "\x7f": "bs", "\x08": "bs", "\x1b": "esc", "\x03": "esc"}
MOUSE = re.compile(r"\x1b\[<(\d+);(\d+);(\d+)([Mm])")
SEQ = re.compile(r"\x1b(\[[0-9;<=>?]*[ -/]*[@-~]|O.|[^\x1b])", re.S)   # one whole escape sequence
PARTIAL = re.compile(r"\x1b(\[[0-9;<=>?]*[ -/]*|O)?$")                  # one cut off at the end
NAME_OK = re.compile(r"[A-Za-z0-9._-]+")
NOTIFY_AFTER = int(os.environ.get("ZMXUI_NOTIFY_AFTER", "30") or 30)


class Screen:
    """Raw mode, mouse reports, absolute positioning, one write per frame."""

    def __init__(self, owned_alt=False):
        self.owned_alt = owned_alt
        self.fd = sys.stdin.fileno()
        self.old = termios.tcgetattr(self.fd)
        self.buf = []
        self.queue = []
        self.carry = ""
        self.dirty = True
        signal.signal(signal.SIGWINCH, lambda *_: setattr(self, "dirty", True))

    def __enter__(self):
        tty.setraw(self.fd)
        # The title too: terminals that name a tab after it (VS Code with ${sequence}) say zmx
        self.write(("" if self.owned_alt else "\x1b[?1049h") + "\x1b]2;zmx\x07\x1b[?25l\x1b[?1003h\x1b[?1006h")
        return self

    def __exit__(self, *exc):
        self.write("\x1b[?1003l\x1b[?1006l\x1b[0m\x1b[?25h" + ("" if self.owned_alt else "\x1b[?1049l"))
        termios.tcsetattr(self.fd, termios.TCSADRAIN, self.old)

    def write(self, s):
        sys.stdout.write(s)
        sys.stdout.flush()

    def size(self):
        try:                                     # the tty itself: $COLUMNS may be stale
            s = os.get_terminal_size(sys.stdout.fileno())
        except OSError:
            s = shutil.get_terminal_size((100, 30))
        return s.lines, s.columns

    def put(self, y, x, text, style=""):
        self.buf.append("\x1b[%d;%dH%s%s%s" % (y + 1, x + 1, style, text, RESET))

    def fill(self, y, x, w, colour):
        self.put(y, x, " " * max(0, w), bg(colour))

    def flush(self):
        self.write("\x1b[?2026h\x1b[H\x1b[2J" + "".join(self.buf) + "\x1b[?2026l")
        self.buf = []

    def keep_raw(self):
        """Something else put the terminal back in line mode (keys echoed, Enter only a
        new line): take it back, or no key would ever reach the UI."""
        try:
            lflag = termios.tcgetattr(self.fd)[3]
        except termios.error:
            return
        if lflag & (termios.ICANON | termios.ECHO):
            tty.setraw(self.fd, termios.TCSANOW)   # keep what was typed meanwhile
            self.write("\x1b[?1003h\x1b[?1006h")
            self.dirty = True

    def key(self, timeout):
        """A key name, a typed string, ("mouse", b, x, y, press), or None."""
        self.keep_raw()
        if not self.queue:
            r, _, _ = select.select([self.fd], [], [], timeout)
            if not r:
                return None
            data = os.read(self.fd, 4096).decode(errors="ignore")
            # A read can end in the middle of a sequence (terminals send mouse moves in
            # bursts): wait a moment for the rest rather than take its ESC for the Esc key.
            for _ in range(8):
                if not PARTIAL.search(data):
                    break
                r, _, _ = select.select([self.fd], [], [], 0.05)
                if not r:
                    break
                data += os.read(self.fd, 4096).decode(errors="ignore")
            self.queue += tokens(data)
            if not self.queue:
                return None
        k = self.queue.pop(0)
        return KEYS.get(k, k) if isinstance(k, str) else k


def tokens(data):
    """Input as the UI takes it: mouse reports as tuples, each escape sequence (an arrow,
    a lone Esc) on its own, and the text between them as runs (a paste stays one run)."""
    out, pos, text = [], 0, []
    while pos < len(data):
        if data[pos] != "\x1b":
            text.append(data[pos])
            pos += 1
            continue
        if text:
            out.append("".join(text))
            text = []
        m = MOUSE.match(data, pos)
        if m:
            out.append(("mouse", int(m.group(1)), int(m.group(2)) - 1, int(m.group(3)) - 1,
                        m.group(4) == "M"))
            pos = m.end()
            continue
        if PARTIAL.fullmatch(data, pos):
            if data[pos:] == "\x1b":
                out.append("\x1b")              # Esc pressed on its own
            break                                # else a sequence cut off for good: drop it
        m = SEQ.match(data, pos)
        out.append(m.group(0))
        pos = m.end()
    if text:
        out.append("".join(text))
    return out


def notify(title, body):
    script = 'on run a\ndisplay notification (item 2 of a) with title (item 1 of a)\nend run'
    try:
        subprocess.Popen(["osascript", "-e", script, title, body], stdin=subprocess.DEVNULL,
                         start_new_session=True, stdout=subprocess.DEVNULL,
                         stderr=subprocess.DEVNULL)
    except OSError:
        pass


def render_vt(text, pw, room):
    """A session's screen from `zmx history --vt`, as up to `room` styled lines of `pw`
    cells. None when there's nothing to show."""
    from .session import style_sgr
    data = text.replace("\r\n", "\n").replace("\n", "\r\n").encode("utf-8", "replace")
    rows = min(1000, data.count(b"\n") + 2)
    t = vt.Terminal(rows, max(pw, 400))
    t.feed(data)
    g = t.g
    last = max((y for y in range(g.rows) if "".join(g.chars[y]).strip()), default=-1)
    if last < 0:
        return None
    out = []
    for y in range(max(0, last + 1 - room), last + 1):
        parts, cur, used = [], None, 0
        chars, styles = g.chars[y], g.styles[y]
        end = len(chars)
        while end and chars[end - 1] == " " and styles[end - 1] == 0:
            end -= 1
        for x in range(end):
            c = chars[x]
            if c == "":
                continue
            cw = 2 if x + 1 < len(chars) and chars[x + 1] == "" else 1
            if used + cw > pw:
                break
            if styles[x] != cur:
                cur = styles[x]
                parts.append(RESET + style_sgr(t.styles.get(cur)))
            parts.append(c)
            used += cw
        out.append("".join(parts) + RESET)
    return out


class Dashboard:
    BLOCK = 3                                    # rows per session: 2 text rows + 1 rule
    KEYS = [("⏎", "open", "enter"), ("/", "find", "/"), ("e", "note", "e"), ("t", "tab", "t"),
            ("s", "split", "s"), ("p", "panes", "p"), ("n", "new", "n"), ("x", "kill", "x"),
            ("X", "kill all", "X"), ("q", "quit", "q")]
    DROP = ["t", "e", "p", "X", "/", "s", "n", "x", "enter"]   # footer keys, least needed first

    def __init__(self, scr, select_name=None, flash=None, listener=None):
        self.scr = scr
        self.listener = listener                 # ctl.py: the arranger in another pane
        self.pending = None
        self.machines = machines.load()
        self.snap = {}                           # machine name -> (sessions, raw, error)
        self.sel_key = None                      # (machine name, session name)
        self.want = select_name
        self.view = []                           # the sessions shown, in order
        self.prev = (None, None, [], 0.0)        # key, vt lines or None, plain lines, when
        self.msg, self.msg_at = (flash or ""), (time.time() if flash else 0.0)
        self.inside = os.environ.get("ZMX_SESSION", "")
        self.input = None                        # (label, text) while asking
        self.filter, self.filtering = "", False
        self.hits = []                           # [(y, x0, x1, action)] from the last frame
        self.hover = None
        self.menu = None                         # the open right-click menu, if any
        self.result = ("quit", None)
        self.done = False
        self.poke = threading.Event()            # ask the pollers to refresh now
        self.lock = threading.Lock()
        self.last_kind = {}                      # (machine, name) -> status kind, for notices

    @property
    def multi(self):
        return len(self.machines) > 1

    # ----- data (background threads) -----
    def start(self):
        for m in self.machines:
            threading.Thread(target=self.poll_machine, args=(m,), daemon=True).start()
        threading.Thread(target=self.poll_preview, daemon=True).start()

    def reload_machines(self):
        """The hosts file changed (added, renamed, removed): keep what's the same, poll
        what's new; the poller of a Mac that's gone stops by itself."""
        old = {(m.name, m.dest): m for m in self.machines}
        fresh = []
        for m in machines.load():
            same = old.get((m.name, m.dest))
            fresh.append(same or m)
            if not same:
                threading.Thread(target=self.poll_machine, args=(m,), daemon=True).start()
        self.machines = fresh
        with self.lock:
            for name in list(self.snap):
                if not any(m.name == name for m in fresh):
                    del self.snap[name]
        self.scr.dirty = True

    def poll_machine(self, m):
        every = 2.0 if m.local else 3.0
        while not self.done and m in self.machines:
            sess, raw, err = m.snapshot()
            if m not in self.machines:
                return
            if m.local and sess:
                with_running(sess)
            if not m.local:
                self.watch(m, sess or [])
            with self.lock:
                self.snap[m.name] = (sess, raw, err)
            self.scr.dirty = True
            self.poke.wait(every)
            self.poke.clear()

    def watch(self, m, sess):
        """A command in another Mac's session finished: say so here (that Mac's own
        notification would show on its screen, not this one)."""
        for s in sess:
            key = (m.name, s["name"])
            kind, cmd, _ = status(s)
            was = self.last_kind.get(key)
            self.last_kind[key] = kind
            d = s.get("labels", {}).get("d", "0")
            if was == "run" and kind in ("ok", "fail") and d.isdigit() and int(d) >= NOTIFY_AFTER:
                mark = "✓" if kind == "ok" else "✗ exit " + s["labels"].get("x", "?")
                notify("zmx · %s · %s" % (m.name, s["name"]), "%s   %s" % (mark, cmd[:80]))

    def poll_preview(self):
        while not self.done:
            cur = self.current()
            if cur and not lost(cur):
                key = self.key_of(cur)
                m, name = cur["machine"], cur["name"]
                text = preview_vt(name, m)
                lines = plain(text) if text else preview(name, m)
                if (key, text, lines) != self.prev[:3]:
                    self.scr.dirty = True
                self.prev = (key, text, lines, time.time())
            for _ in range(10):
                if self.done or (self.current() and self.key_of(self.current()) != self.prev[0]):
                    break
                time.sleep(0.1)

    @staticmethod
    def key_of(s):
        return (s["machine"].name, s["name"])

    def matches(self, s):
        if not self.filter:
            return True
        kind, cmd, _ = status(s)
        hay = " ".join([s["name"], note(s), cmd, s.get("running", ""), short_dir(s.get("cwd", "")),
                        s["machine"].name if self.multi else ""]).lower()
        return all(w in hay for w in self.filter.lower().split())

    def rebuild(self):
        """The rows to show: [("head", machine, error, count) | ("sess", session)]."""
        rows, view = [], []
        with self.lock:
            snap = dict(self.snap)
        for m in self.machines:
            sess, raw, err = snap.get(m.name, ([], "", None))
            mine = [s for s in (sess or []) if self.matches(s)]
            if self.multi:
                rows.append(("head", m, err if m.name in snap else "connecting…",
                             len(sess or []) if sess is not None else 0))
            for s in mine:
                rows.append(("sess", s))
                view.append(s)
        if not self.filter:
            rows.append(("add",))
        self.view, self.rows = view, rows
        keys = [self.key_of(s) for s in view]
        if self.want and not self.sel_key:
            hit = next((k for k in keys if k[1] == self.want), None)
            if hit:
                self.sel_key, self.want = hit, None
        if self.sel_key not in keys:
            self.sel_key = keys[0] if keys else None

    @property
    def sel(self):
        keys = [self.key_of(s) for s in self.view]
        return keys.index(self.sel_key) if self.sel_key in keys else 0

    def select(self, i):
        if self.view:
            i = max(0, min(len(self.view) - 1, i))
            self.sel_key = self.key_of(self.view[i])
            self.scr.dirty = True

    def current(self):
        try:
            return next((s for s in self.view if self.key_of(s) == self.sel_key), None)
        except RuntimeError:                     # the view changed under the preview thread
            return None

    def refresh(self):
        self.poke.set()

    def flash(self, text):
        self.msg, self.msg_at = text, time.time()
        self.scr.dirty = True

    # ----- drawing -----
    def draw(self):
        self.rebuild()
        s = self.scr
        h, w = s.size()
        self.hits = []
        if h < 10 or w < 36:
            s.put(0, 0, "make the window a little bigger for zmx-ui", fg(DIM))
            s.flush()
            return
        m = MARGIN
        self.draw_header(w)
        top, bottom = 2, h - 3                   # body rows, inclusive (a blank row each side)
        local = self.snap.get(machines.LOCAL.name)
        everything = [r for r in self.rows if r[0] == "sess"]
        if local and local[0] is None and not self.multi:
            s.put(top + 1, m, "zmx ls printed a format zmx-ui doesn't know. Its output:", fg(DIM))
            for i, l in enumerate(local[1].splitlines()[: bottom - top - 3]):
                s.put(top + 3 + i, m, clip(l, w - 2 * m), fg(TEXT))
        elif not everything and not self.multi:
            mid = (top + bottom) // 2
            if self.filter:
                a, b = "Nothing matches “%s”" % self.filter, "esc clears the filter"
            elif local is None:
                a, b = "Looking for sessions…", ""
            else:
                a, b = "No sessions yet", "press n to start one"
            s.put(mid - 1, (w - width(a)) // 2, a, fg(BRIGHT) + BOLD)
            s.put(mid + 1, (w - width(b)) // 2, b, fg(FAINT))
            if local is not None and not self.filter:
                self.draw_add(mid + 3, (w - width(self.ADD)) // 2, w)
        else:
            lw, split = self.layout(w)
            if split:
                for y in range(1, h - 1):
                    s.put(y, lw, "│", fg(LINE))
            self.draw_list(top, bottom, lw, split)
            if split:
                self.draw_preview(top, bottom, lw + 1 + m, w - lw - 1 - 2 * m)
        self.draw_footer(h - 1, w)
        if self.menu:
            for y, x, text in self.menu.lines():
                s.put(y, x, text)
        s.flush()

    def draw_header(self, w):
        s, m = self.scr, MARGIN
        with self.lock:
            everything = [x for v in self.snap.values() for x in (v[0] or [])]
        s.fill(0, 0, w, BAR_BG)
        blk, bw = block("zmx")
        s.put(0, 0, blk)
        s.put(0, bw + 2, "sessions", bg(BAR_BG) + fg(DIM))
        left = bw + 2 + width("sessions")
        if self.filter and not self.filtering:
            chip = "/ " + self.filter
            s.put(0, left + GAP, clip(chip, max(0, w // 3)), bg(BAR_BG) + fg(ACCENT))
            left += GAP + min(width(chip), w // 3)
        on = sum(1 for x in everything if attached(x))
        runs = sum(1 for x in everything if status(x)[0] == "run")
        run_part = [(ACCENT, RUNNING + " "), (DIM, "%d running" % runs), (DIM, "   ")] if runs else []
        clock = [(DIM, " " * (GAP + 2)), (TEXT, time.strftime("%H:%M"))]
        counts = [(OK, DOT_ON + " "), (DIM, "%d attached" % on), (DIM, "   "),
                  (FAINT, DOT_OFF + " "), (DIM, "%d background" % (len(everything) - on))]
        short = [(OK, DOT_ON + " "), (DIM, str(on)), (DIM, "   "),
                 (FAINT, DOT_OFF + " "), (DIM, str(len(everything) - on))]
        room = w - m - left - GAP
        parts = []                               # the widest that fits, least useful dropped first
        for cand in (run_part + counts + clock, run_part + counts, counts, short):
            if sum(width(t) for _, t in cand) <= room:
                parts = cand
                break
        x = w - m - sum(width(t) for _, t in parts)
        for c, t in parts:
            s.put(0, x, t, bg(BAR_BG) + fg(c))
            x += width(t)

    PREVIEW_MIN = 34                             # narrower than this, the preview isn't worth it

    def layout(self, w):
        """(list width, whether the preview is shown). The list takes two fifths of the
        window; when what's left is too narrow for a useful preview, the list takes it all."""
        lw = max(36, min(62, w * 2 // 5))
        if w - lw - 1 - 2 * MARGIN >= self.PREVIEW_MIN:
            return lw, True
        return w, False

    def draw_list(self, top, bottom, lw, split=True):
        s, m = self.scr, MARGIN
        per = self.BLOCK
        # where each row starts, then scroll so the selected session is in view
        ys, y = [], 0
        for r in self.rows:
            ys.append(y)
            y += per if r[0] == "sess" else (2 if r[0] == "add" else 1)
        span_h = bottom - top + 2
        sel_row = next((i for i, r in enumerate(self.rows)
                        if r[0] == "sess" and self.key_of(r[1]) == self.sel_key), None)
        off = getattr(self, "off", 0)
        if sel_row is not None:
            y0 = ys[sel_row]
            head = 1 if sel_row and self.rows[sel_row - 1][0] == "head" else 0
            if y0 - head < off:
                off = y0 - head
            elif y0 + per > off + span_h:
                off = y0 + per - span_h
        self.off = max(0, off)
        tx = m + 1 + 2                            # text starts after "● "
        right = lw - m                            # right edge of the text
        sess = [r[1] for r in self.rows if r[0] == "sess"]
        uw = max([width(uptime(x.get("created", ""))) for x in sess] or [0])
        card = None                               # top row of the selected session
        for i, r in enumerate(self.rows):
            y = top + ys[i] - self.off
            if y < top or y > bottom:
                continue
            if r[0] == "add":
                self.draw_add(y + 1 if y + 1 <= bottom else y, m, lw)
                continue
            if r[0] == "head":
                _, mach, err, n = r
                s.put(y, m, mach.name, fg(DIM) + BOLD)
                self.hits.append((y, 0, lw, ("head", mach.name)))
                ix, room = m + width(mach.name) + GAP, right - m - width(mach.name) - GAP
                if err and err != "connecting…":
                    text, fix = machines.explain(err)
                    s.put(y, ix, clip(text, room), fg(FAINT))
                    if fix == "signin" and room - width(text) - GAP > 8:
                        bx = ix + width(text) + GAP
                        hov = self.hover == ("signin", mach.name)
                        s.put(y, bx, "sign in", (bg(HOVER) + fg(BRIGHT)) if hov else fg(ACCENT))
                        self.hits.insert(0, (y, bx, bx + width("sign in"), ("signin", mach.name)))
                    continue
                info = err or ("%d session%s" % (n, "" if n == 1 else "s"))
                s.put(y, ix, clip(info, room), fg(FAINT))
                continue
            x = r[1]
            sel = self.key_of(x) == self.sel_key
            back = bg(SEL) if sel else ""
            if sel:
                for dy in (0, 1):
                    if y + dy <= bottom:
                        s.fill(y + dy, 0, lw, SEL)
                card = y
            name = x["name"]
            if lost(x):
                dot, dc = DOT_LOST, FAINT
            else:
                dot, dc = (DOT_ON, OK) if attached(x) else (DOT_OFF, FAINT)
            s.put(y, m, dot, back + fg(dc))
            room = right - uw - GAP - tx
            s.put(y, tx, clip(name, room), back + fg(BRIGHT) + BOLD)
            nt = note(x)
            if nt and room - width(name) - GAP > 4:
                s.put(y, tx + width(name) + GAP, clip(nt, room - width(name) - GAP), back + fg(DIM))
            s.put(y, right - uw, pad(uptime(x.get("created", "")), uw, right=True), back + fg(TEXT))
            self.hits.append((y, 0, lw, ("row", self.key_of(x))))
            if y + 1 <= bottom:
                idx = max(tx, right - width(name) - 2)     # the id wins over the status for room
                xx, room2 = tx, idx - GAP - tx
                for j, (colour, text) in enumerate(status_parts(x)):
                    if j >= 2 and width(text) > room2:     # the detail whole or not at all
                        break
                    t = clip(text, room2)
                    s.put(y + 1, xx, t, back + fg(colour))
                    xx += width(t)
                    room2 -= width(t)
                    if room2 <= 0:
                        break
                hov = self.hover == ("copy", self.key_of(x))
                s.put(y + 1, idx, clip(COPY + " " + name, right - idx),
                      (bg(HOVER) + fg(BRIGHT)) if hov else back + fg(FAINT))
                self.hits.append((y + 1, idx, right, ("copy", self.key_of(x))))
                self.hits.append((y + 1, 0, lw, ("row", self.key_of(x))))
            if y + 2 <= bottom:
                s.put(y + 2, 0, rule(lw) + (fg(LINE) + "┤" + RESET if split else ""))
        if card is not None:
            # The rules sit in the middle of their rows, so half-blocks take the card's
            # background out to them: it fills the space between the rules exactly, the
            # way a row would if rows had no lines between them.
            if card - 1 >= top - 1:
                above = card - 1
                prev_head = any(top + ys[i] - self.off == above and r[0] == "head"
                                for i, r in enumerate(self.rows))
                if not prev_head:
                    s.put(above, 0, "▄" * lw, fg(SEL))
                    if split:
                        s.put(above, lw, "│", fg(LINE))
            if card + 2 <= bottom:
                s.put(card + 2, 0, "▀" * lw, fg(SEL))
                if split:
                    s.put(card + 2, lw, "│", fg(LINE))

    ADD = "+  add a Mac"

    def draw_add(self, y, x, right):
        """The quiet button under the list that adds another Mac."""
        hov = self.hover == ("add",)
        if hov:
            self.scr.fill(y, x - 1, width(self.ADD) + 2, HOVER)
        self.scr.put(y, x, self.ADD, (bg(HOVER) + fg(BRIGHT)) if hov else fg(FAINT))
        self.hits.append((y, x - 1, x + width(self.ADD) + 1, ("add",)))

    def draw_preview(self, top, bottom, x, pw):
        s = self.scr
        cur = self.current()
        if not cur:
            return
        name = cur["name"]
        # The header is quieter than the screen under it: the screen is the content.
        label = name if not self.multi else "%s · %s" % (cur["machine"].name, name)
        s.put(top, x, clip(label, pw), fg(DIM) + BOLD)
        left_w = width(label) + GAP
        where = short_dir(cur.get("cwd", ""))
        if where != "~" and pw - left_w > 6:     # home says nothing; leave it out
            s.put(top, x + left_w, clip_left(where, pw - left_w), fg(FAINT))
        s.put(top + 1, x, rule(pw))
        room = bottom - (top + 2) + 1
        if lost(cur):
            s.put(top + 2, x, "zmx can't reach this session. x removes it.", fg(FAINT))
            return
        key, text, lines = self.prev[:3]
        if key != self.key_of(cur):
            s.put(top + 2, x, "…", fg(FAINT))
            return
        shown = render_vt(text, pw, room) if text else None
        if shown is None:
            shown = [fg(TEXT) + clip(l, pw) for l in lines[-room:]]
        if not shown:
            s.put(top + 2, x, "nothing on screen yet", fg(FAINT))
        for i, l in enumerate(shown):
            s.put(top + 2 + i, x, l)

    def draw_footer(self, y, w):
        s, m = self.scr, MARGIN
        s.fill(y, 0, w, BAR_BG)
        band = bg(BAR_BG)
        if self.filtering:
            label = "/"
            s.put(y, m, label, band + fg(ACCENT) + BOLD)
            s.put(y, m + 2, self.filter + "▏", band + fg(BRIGHT))
            n_all = sum(len(v[0] or []) for v in self.snap.values())
            hint = "%d of %d   ⏎ keep   esc clear" % (len(self.view), n_all)
            s.put(y, w - m - width(hint), hint, band + fg(FAINT))
            return
        if self.input:
            label, text = self.input
            s.put(y, m, label, band + fg(ACCENT) + BOLD)
            s.put(y, m + width(label) + 1, text + "▏", band + fg(BRIGHT))
            hint = "⏎ ok   esc cancel"
            ph = getattr(self, "input_hint", "")
            room = w - 2 * m - width(label) - 2 - width(hint) - GAP
            if ph and not text and room > 8:
                s.put(y, m + width(label) + 2, clip(ph, room), band + fg(FAINT))
            s.put(y, w - m - width(hint), hint, band + fg(FAINT))
            return
        if self.msg and time.time() - self.msg_at < 4:
            s.put(y, m, clip(self.msg, w - 2 * m), band + fg(ACCENT))
            return
        keys = list(self.KEYS)
        if not available():                       # tabs, splits and panes are Ghostty's
            keys = [kk for kk in keys if kk[2] not in ("t", "s", "p")]
        if self.inside:
            keys[0] = ("⏎", "open in tab", "enter")
        drop = list(self.DROP)
        while drop and sum(width(k) + 1 + width(l) for k, l, _ in keys) + width(SEP) * (len(keys) - 1) > w - 2 * m:
            gone = drop.pop(0)
            keys = [kk for kk in keys if kk[2] != gone]
        x = m
        for i, (k, label, action) in enumerate(keys):
            if i:
                s.put(y, x, SEP, band + fg(LINE))
                x += width(SEP)
            hov = self.hover == ("key", action)
            kw = width(k) + 1 + width(label)
            if hov:
                s.fill(y, x - 1, kw + 2, HOVER)
            b2 = bg(HOVER) if hov else band
            s.put(y, x, k, b2 + fg(ACCENT if hov else TEXT) + BOLD)
            s.put(y, x + width(k) + 1, label, b2 + fg(TEXT if hov else FAINT))
            self.hits.append((y, x - 1, x + kw + 1, ("key", action)))
            x += kw

    # ----- input -----
    def ask(self, label, text="", hint=""):
        self.input = (label, text)
        self.input_hint = hint
        result = None
        while True:
            self.draw()
            k = self.scr.key(0.5)
            if isinstance(k, tuple) or k is None:
                continue
            chars = [k] if k in ("enter", "esc", "bs", "up", "down", "left", "right") else list(k)
            for c in chars:                       # a paste arrives as one chunk
                c = KEYS.get(c, c)
                if c == "enter":
                    result = self.input[1]
                    break
                if c == "esc":
                    break
                if c in ("left", "right", "up", "down"):
                    continue
                if c == "bs":
                    self.input = (label, self.input[1][:-1])
                elif len(c) == 1 and c.isprintable():
                    self.input = (label, self.input[1] + c)
            else:
                continue
            break
        self.input = None
        self.scr.dirty = True
        return result

    def find_key(self, k):
        """Typing into the filter: it applies as you type."""
        chars = [k] if k in ("enter", "esc", "bs", "up", "down", "left", "right") else list(k)
        for c in chars:
            c = KEYS.get(c, c)
            if c == "enter":
                self.filtering = False
            elif c == "esc":
                self.filtering, self.filter = False, ""
            elif c == "bs":
                self.filter = self.filter[:-1]
            elif c in ("up", "down"):
                self.select(self.sel + (1 if c == "down" else -1))
            elif len(c) == 1 and c.isprintable():
                self.filter += c
        self.scr.dirty = True
        return True

    def copy(self, text, note_text=None):
        self.scr.write("\x1b]52;c;%s\x07" % base64.b64encode(text.encode()).decode())
        to_clipboard(text)
        self.flash(note_text or "copied id  %s" % text)

    def open(self, s):
        """Enter a session. Inside a session (no zmx-ui around it), open a tab instead."""
        if lost(s):
            self.flash("zmx can't reach %s; x removes it" % s["name"])
            return True
        if self.inside and not available():
            self.flash("you're inside %s here: detach (Ctrl+\\) first, then open %s"
                       % (self.inside, s["name"]))
            return True
        if self.inside:
            ok, err = ghostty_open("tab", [s["machine"].tab_command(s["name"])])
            self.flash("opened %s in a new tab" % s["name"] if ok else "couldn't open a tab: " + err[:60])
            return True
        self.result = ("attach", (s["machine"], s["name"]))
        return False

    def split(self, s, direction):
        ok, err = ghostty_open("split", [s["machine"].tab_command(s["name"])], direction)
        self.flash("opened %s %s" % (s["name"], "in a split " + direction) if ok
                   else "couldn't split: " + err[:60])

    # ----- right-click menu -----
    def open_menu(self, x, y, s):
        h, w = self.scr.size()
        if s is not None:
            self.sel_key = self.key_of(s)
            g = available()
            if self.inside:                       # here "open" already means a new tab
                items = [("open in new tab", "⏎", ("open", s) if g else None)]
            else:
                items = [("open", "⏎", ("open", s)), ("open in new tab", "t", ("key", "t") if g else None)]
            items += [("open in split…", "s", ("splitmenu", s) if g else None),
                      None,
                      ("edit note…", "e", ("key", "e")),
                      ("copy id", "c", ("copy", s)),
                      ("copy screen", "", ("screen", s)),
                      ("copy all output", "", ("output", s)),
                      None,
                      ("kill", "x", ("key", "x"))]
        else:
            items = [("new session", "n", ("key", "n")),
                     ("open all in tabs", "a", ("key", "a") if self.view and available() else None),
                     ("find…", "/", ("key", "/")),
                     ("add a Mac…", "m", ("key", "m")),
                     ("arrange panes…", "p", ("key", "p") if available() else None),
                     ("refresh", "r", ("key", "r")),
                     None,
                     ("kill all", "X", ("key", "X") if self.view else None)]
        self.show_menu(items, x, y, h, w)

    def mac_menu(self, name, x, y):
        h, w = self.scr.size()
        m = next((mm for mm in self.machines if mm.name == name), None)
        if m is None:
            return
        if m.local:
            items = [("add a Mac…", "m", ("key", "m"))]
        else:
            err = (self.snap.get(m.name) or (None, None, None))[2]
            items = [("sign in…", "s", ("signin", m.name))] if machines.explain(err)[1] == "signin" else []
            items += [("rename…", "r", ("rename", m.name)),
                      ("copy address", "c", ("copyaddr", m.name)),
                      None,
                      ("remove from zmx-ui", "", ("forget", m.name))]
        self.show_menu(items, x, y, h, w)

    def split_menu(self, s, x, y):
        h, w = self.scr.size()
        items = [("→  split right", "r", ("split", s, "right")),
                 ("↓  split down", "d", ("split", s, "down")),
                 ("←  split left", "l", ("split", s, "left")),
                 ("↑  split up", "u", ("split", s, "up"))]
        self.show_menu(items, x, y, h, w)

    def show_menu(self, items, x, y, h, w):
        self.menu = Menu(items, x, y, h, w)
        self.menu.origin = (x, y)
        self.scr.dirty = True

    def close_menu(self):
        self.menu = None
        self.scr.dirty = True

    def run_action(self, action):
        at = (self.menu.x, self.menu.y) if self.menu else (MARGIN, 3)
        self.close_menu()
        kind = action[0]
        if kind == "open":
            return self.open(action[1])
        if kind == "key":
            return self.handle(action[1])
        if kind == "splitmenu":
            self.split_menu(action[1], at[0], at[1])
        elif kind == "split":
            self.split(action[1], action[2])
        elif kind == "addr":
            if action[1]:
                self.add_dest(action[1])
            else:
                self.typed_address = True
                self.add_mac()
        elif kind in ("signin", "rename", "copyaddr", "forget"):
            m = next((mm for mm in self.machines if mm.name == action[1]), None)
            if m:
                getattr(self, "mac_" + kind)(m)
        elif kind == "copy":
            self.copy(action[1]["name"])
        elif kind == "screen":
            text = "\n".join(self.prev[2]) if self.prev[0] == self.key_of(action[1]) else ""
            text = text or "\n".join(preview(action[1]["name"], action[1]["machine"]))
            self.copy(text, "copied the screen of %s" % action[1]["name"]) if text else self.flash("nothing on screen")
        elif kind == "output":
            s = action[1]
            text = output(s["name"], s["machine"])
            self.copy(text, "copied %d lines from %s" % (text.count("\n") + 1, s["name"])) if text \
                else self.flash("no output yet")
        return True

    def menu_mouse(self, b, x, y, press):
        m = self.menu
        if b & 64:
            return True
        motion, button = b & 32, b & 3
        if motion:
            if m.point(x, y):
                self.scr.dirty = True
            return True
        i = m.at(x, y)
        if not press:                             # right press, drag to an item, let go
            if button == 2 and i is not None and i >= 0 and (x, y) != m.origin:
                return self.run_action(m.items[i][2])
            return True
        if i is None:                             # outside: close; a right click reopens here
            self.close_menu()
            if button == 2:
                return self.mouse(b, x, y, press)
            return True
        if i >= 0 and button == 0:
            return self.run_action(m.items[i][2])
        return True

    def by_key(self, key):
        return next((s for s in self.view if self.key_of(s) == key), None)

    def mouse(self, b, x, y, press):
        if self.menu:
            return self.menu_mouse(b, x, y, press)
        hit = next((a for hy, x0, x1, a in self.hits if hy == y and x0 <= x < x1), None)
        if (b & 3) == 2 and press and not (b & 32) and not (b & 64) and not self.input:
            if hit and hit[0] in ("head", "signin"):
                self.mac_menu(hit[1], x, y)
                return True
            on = self.by_key(hit[1]) if hit and hit[0] in ("row", "copy") else None
            self.open_menu(x, y, on)
            return True
        if b & 64:                                # wheel moves through the list
            self.select(self.sel + (1 if b & 1 else -1))
            return True
        motion = b & 32
        hover = hit if hit and hit[0] in ("copy", "key", "add", "signin") else None
        if hover != self.hover:
            self.hover = hover
            self.scr.dirty = True
        if hit and hit[0] == "row" and hit[1] != self.sel_key and not self.input:
            self.sel_key = hit[1]                 # hovering a session selects it
            self.scr.dirty = True
        if not hit or motion or not press or (b & 3) != 0:
            return True
        if hit[0] == "add":
            return self.handle("m")
        if hit[0] == "signin":
            m = next((mm for mm in self.machines if mm.name == hit[1]), None)
            if m:
                self.mac_signin(m)
        elif hit[0] == "copy":
            self.copy(hit[1][1])
        elif hit[0] == "row":
            s = self.by_key(hit[1])
            return self.open(s) if s else True
        elif hit[0] == "key":
            return self.handle(hit[1])
        return True

    def machine_for_new(self):
        cur = self.current()
        return cur["machine"] if cur else machines.LOCAL

    def handle(self, k):
        if isinstance(k, tuple):
            return self.mouse(*k[1:])
        if self.menu:
            r = self.menu.key(k)
            if r and r[0] == "close":
                self.close_menu()
            elif r:
                return self.run_action(r[1])
            self.scr.dirty = True
            return True
        if self.filtering:
            return self.find_key(k)
        cur = self.current()
        if k in ("t", "s", "a", "p") and not available():
            self.flash(why_not())
            self.scr.dirty = True
            return True
        if k == "esc" and self.filter:
            self.filter = ""
        elif k in ("q", "Q"):                   # not Esc: it only ever closes or clears things
            return False
        elif k in ("down", "j"):
            self.select(self.sel + 1)
        elif k in ("up", "k"):
            self.select(self.sel - 1)
        elif k == "enter" and cur:
            return self.open(cur)
        elif k == "/":
            self.filtering = True
        elif k == "e" and cur and not lost(cur):
            text = self.ask("note for %s ›" % cur["name"], note(cur))
            if text is not None:
                err = set_note(cur["name"], text, cur["machine"])
                self.flash(err or ("note saved" if text.strip() else "note cleared"))
                self.refresh()
        elif k == "t" and cur:
            ok, err = ghostty_open("tab", [cur["machine"].tab_command(cur["name"])])
            self.flash("opened %s in a new tab" % cur["name"] if ok else "couldn't open a tab: " + err[:60])
        elif k == "s" and cur:
            h, w = self.scr.size()
            self.split_menu(cur, MARGIN + 4, min(h - 8, 3 + self.sel * self.BLOCK))
        elif k == "a" and self.view:
            todo = [s for s in self.view if not attached(s) and not lost(s) and s["name"] != self.inside]
            if todo:
                ok, err = ghostty_open("tab", [s["machine"].tab_command(s["name"]) for s in todo])
                self.flash("opened %d in tabs" % len(todo) if ok else "couldn't open tabs: " + err[:60])
            else:
                self.flash("every session is already open somewhere")
        elif k == "n":
            m = self.machine_for_new()
            where = "" if m.local or not self.multi else " on " + m.name
            name = self.ask("new session%s ›" % where)
            if name:
                if NAME_OK.fullmatch(name):
                    return self.open({"name": name, "machine": m})
                self.flash("use letters, digits and . _ - only")
        elif k == "x" and cur:
            ans = self.ask("kill %s? type y ›" % cur["name"])
            if ans and ans.lower().startswith("y"):
                failed = cur["machine"].kill([cur["name"]])
                self.flash("killed " + cur["name"] if not failed else "couldn't kill: " + failed[0][1][:60])
                self.refresh()
        elif k == "X" and self.view:
            m = self.machine_for_new()
            names = [s["name"] for s in self.view if s["machine"] is m]
            n = len(names)
            where = " on " + m.name if self.multi else ""
            ans = self.ask("kill all %d session%s%s? type yes ›" % (n, "" if n == 1 else "s", where))
            if ans and ans.lower() in ("y", "yes"):
                failed = m.kill(names)
                self.flash("killed %d session%s" % (n - len(failed), "" if n == 1 else "s")
                           if not failed else "couldn't kill " + ", ".join(f for f, _ in failed))
                self.refresh()
        elif k == "m":
            self.add_mac()
        elif k == "p":
            self.result = ("panes", None)
            return False
        elif k == "r":
            self.refresh()
        self.scr.dirty = True
        return True

    # ----- other Macs -----
    def busy(self, text):
        """Say what's happening, now: the next step blocks for a moment."""
        self.flash(text)
        self.draw()

    def add_mac(self):
        sugg = machines.suggestions()
        if sugg and not getattr(self, "typed_address", False):
            h, w = self.scr.size()
            items = [(x, "", ("addr", x)) for x in sugg[:8]] + [None, ("type an address…", "t", ("addr", None))]
            self.show_menu(items, MARGIN + 2, max(2, h - 4 - len(items)), h, w)
            return
        self.typed_address = False
        dest = self.ask("add a Mac ›", "", "its address: mac-studio.local, user@10.0.1.5, or an ssh alias")
        if dest and dest.strip():
            self.add_dest(dest.strip())

    def add_dest(self, dest):
        if any(m.dest == dest for m in self.machines):
            return self.flash("%s is already here" % dest)
        self.busy("connecting to %s…" % dest)
        res = machines.probe(dest)
        if res[0] == "err" and res[2] == "signin":
            ans = self.ask("%s wants a password: sign in once? y ›" % dest, "",
                           "zmx-ui puts this Mac's key there, so it never asks again")
            if not (ans and ans.lower().startswith("y")) or not self.sign_in(dest):
                return self.flash("not added")
            self.busy("connecting to %s…" % dest)
            res = machines.probe(dest)
        if res[0] == "err":
            ans = self.ask("%s: %s. add it anyway? y ›" % (dest, res[1]), "")
            if not (ans and ans.lower().startswith("y")):
                return self.flash("not added")
            computer, has_zmx = "", True
        else:
            _, computer, has_zmx = res
        taken = [m.name for m in self.machines]
        name = machines.short_name(computer, dest)
        base, i = name, 2
        while name in taken:
            name, i = "%s-%d" % (base, i), i + 1
        problem = None
        while True:
            label = "call it ›" if not problem else problem + "  ·  call it ›"
            name = self.ask(label, name, "a short name: studio, mini…")
            if name is None:
                return self.flash("not added")
            problem = machines.check_name(name.strip(), taken)
            if not problem:
                break
        machines.add(name.strip(), dest)
        self.reload_machines()
        self.flash("added %s" % name.strip() + ("" if has_zmx else
                   "   ·   zmx isn't installed there yet: run install.sh on it"))

    def sign_in(self, dest):
        """Leave the dashboard for a moment: ssh-copy-id asks for the password in the
        terminal itself, like any ssh login."""
        s = self.scr
        s.write("\x1b[?1003l\x1b[?1006l\x1b[0m\x1b[H\x1b[2J\x1b[?25h")
        termios.tcsetattr(s.fd, termios.TCSADRAIN, s.old)
        try:
            print("\n  " + fg(BRIGHT) + BOLD + "Signing in to " + dest + RESET)
            print("  " + fg(DIM) + "This puts this Mac's ssh key on it, so zmx-ui connects without a password"
                  " from now on.\n  It asks for that Mac's login password once.\n" + RESET)
            sys.stdout.flush()
            ok = machines.sign_in(dest)
            if not ok:
                print("\n  " + fg(DIM) + "That didn't work. Press Return to go back." + RESET)
                sys.stdout.flush()
                try:
                    sys.stdin.readline()
                except (OSError, KeyboardInterrupt):
                    pass
        except KeyboardInterrupt:
            ok = False
        finally:
            tty.setraw(s.fd)
            s.write("\x1b[?25l\x1b[?1003h\x1b[?1006h")
            s.dirty = True
        return ok

    def mac_signin(self, m):
        if self.sign_in(m.dest):
            self.flash("signed in to " + m.name)
        else:
            self.flash("not signed in")
        self.refresh()

    def mac_rename(self, m):
        name = self.ask("rename %s ›" % m.name, m.name)
        if name is None or name.strip() == m.name:
            return
        problem = machines.check_name(name.strip(), [x.name for x in self.machines])
        if problem:
            return self.flash(problem)
        machines.rename(m.name, name.strip())
        self.reload_machines()
        self.flash("renamed to " + name.strip())

    def mac_copyaddr(self, m):
        self.copy(m.dest, "copied %s" % m.dest)

    def mac_forget(self, m):
        ans = self.ask("remove %s from zmx-ui? its sessions keep running. y ›" % m.name, "")
        if ans and ans.lower().startswith("y"):
            machines.remove(m.name)
            self.reload_machines()
            self.flash("removed " + m.name)

    def on_ctl(self, msg):
        """The arranger in another pane says what this pane should show."""
        show = msg.get("show")
        if show == "session" and msg.get("name"):
            m = next((x for x in self.machines if x.name == msg.get("machine")), machines.LOCAL)
            self.pending = ("attach", (m, msg["name"]))
        elif show == "shell":
            self.pending = ("quit", None)
        elif show != "dashboard":
            return False
        return True

    def loop(self):
        self.start()
        if self.listener:
            self.listener.target = self.on_ctl
        last_clock = ""
        try:
            while True:
                if self.pending:
                    return self.pending
                clock = time.strftime("%H:%M")
                if self.scr.dirty or clock != last_clock or (self.msg and time.time() - self.msg_at < 5):
                    self.scr.dirty = False
                    last_clock = clock
                    self.draw()
                k = self.scr.key(0.25)
                if k is not None and not self.handle(k):
                    return self.result
        finally:
            self.done = True
            self.poke.set()
            if self.listener:
                self.listener.target = None


def run(owned_alt=False, select_name=None, flash=None, listener=None):
    """Show the dashboard until the user quits or picks a session.
    Returns ("quit", None), ("attach", (machine, name)) or ("panes", None)."""
    with Screen(owned_alt) as scr:
        return Dashboard(scr, select_name, flash, listener).loop()
