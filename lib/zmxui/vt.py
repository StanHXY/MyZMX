"""A small VT/xterm screen model, enough to host a shell, vim, less, top and TUIs.

zmx-ui draws a session itself (so it can keep a bar pinned at the top), which means
it must know what the session's screen looks like. Terminal output goes in through
`feed()`; the screen, the scrollback and the cursor come out.

What isn't about the screen is not emulated but handed on: sequences that change how
the real terminal encodes input (cursor-key mode, bracketed paste, kitty keyboard
flags, focus reports), queries the real terminal can answer (device attributes,
colours), titles, clipboard and notifications go to `forward`. Answers that depend on
this screen (cursor position, size) go back to the program through `reply`.
"""
import codecs
import re
import unicodedata

HISTORY = 10000            # scrollback lines kept for the primary screen

# DEC Special Graphics (ESC ( 0): line drawing used by older TUIs.
DEC_GRAPHICS = str.maketrans({
    "`": "◆", "a": "▒", "f": "°", "g": "±", "h": "␤", "i": "␋", "j": "┘", "k": "┐",
    "l": "┌", "m": "└", "n": "┼", "o": "⎺", "p": "⎻", "q": "─", "r": "⎼", "s": "⎽",
    "t": "├", "u": "┤", "v": "┴", "w": "┬", "x": "│", "y": "≤", "z": "≥", "{": "π",
    "|": "≠", "}": "£", "~": "·",
})

# style flags
BOLD, DIM, ITALIC, UNDERLINE, BLINK, REVERSE, HIDDEN, STRIKE, OVERLINE = (
    1, 2, 4, 8, 16, 32, 64, 128, 256)

TOKEN = re.compile(
    r"(?P<text>[^\x00-\x1f\x1b\x7f-\x9f]+)"
    r"|(?P<csi>\x1b\[(?P<cp>[0-?]*)(?P<ci>[ -/]*)(?P<cf>[@-~]))"
    r"|(?P<osc>\x1b\](?P<ob>[^\x07\x1b]*)(?:\x07|\x1b\\))"
    r"|(?P<str>\x1b[P_^X](?P<sb>[\s\S]*?)\x1b\\)"
    r"|(?P<esc>\x1b(?P<ei>[ -/]*)(?P<ef>[0-OQ-WYZ\\`a-~]))"
    r"|(?P<ctl>[\x00-\x1a\x1c-\x1f\x7f-\x9f])"
)


def incomplete(text, pos):
    """True if text[pos:] (starting with ESC) is the start of a sequence, not junk."""
    rest = text[pos:]
    if rest == "\x1b" or re.fullmatch(r"\x1b[ -/]*", rest):
        return True
    if rest.startswith("\x1b["):
        return re.fullmatch(r"\x1b\[[0-?]*[ -/]*", rest) is not None
    if rest[:2] in ("\x1b]", "\x1bP", "\x1b_", "\x1b^", "\x1bX"):
        # unterminated string: fine unless an ESC inside it isn't the start of ST
        body = rest[2:]
        i = body.find("\x1b")
        return i == -1 or i == len(body) - 1
    return False


def char_width(c):
    o = ord(c)
    if o < 0x300:
        return 1
    cat = unicodedata.category(c)
    if cat in ("Mn", "Me", "Cf") or o in (0x200B, 0x200D, 0xFE0F, 0xFE0E):
        return 0
    if unicodedata.east_asian_width(c) in ("W", "F"):
        return 2
    if 0x1F300 <= o <= 0x1FAFF or 0x1F000 <= o <= 0x1F02F:
        return 2
    return 1


class Styles:
    """Interns style tuples (fg, bg, flags, underline_style, underline_colour) as ints."""

    def __init__(self):
        self.ids = {(None, None, 0, 0, None): 0}
        self.list = [(None, None, 0, 0, None)]

    def id(self, st):
        i = self.ids.get(st)
        if i is None:
            i = self.ids[st] = len(self.list)
            self.list.append(st)
        return i

    def get(self, i):
        return self.list[i]


class Grid:
    def __init__(self, rows, cols, blank=0):
        self.rows, self.cols = rows, cols
        self.chars = [[" "] * cols for _ in range(rows)]
        self.styles = [[blank] * cols for _ in range(rows)]
        self.cx = self.cy = 0
        self.top, self.bot = 0, rows - 1
        self.pending_wrap = False
        self.saved = None

    def blank_row(self, blank=0):
        return [" "] * self.cols, [blank] * self.cols


class Terminal:
    def __init__(self, rows, cols, forward=None, reply=None, app=None):
        self.forward = forward or (lambda s: None)   # str for the real terminal
        self.reply = reply or (lambda s: None)       # str back to the program
        self.app = app or (lambda s: None)           # zmx-ui requests (see link.py)
        self.styles = Styles()
        self.rows, self.cols = rows, cols
        self.primary = Grid(rows, cols)
        self.alt = Grid(rows, cols)
        self.g = self.primary
        self.history = []          # [(chars, styles)] lines scrolled off the primary screen
        self.history_dropped = 0   # lines dropped from the front of history (for anchors)
        self.decoder = codecs.getincrementaldecoder("utf-8")(errors="replace")
        self.pending = ""
        self.dirty = set(range(rows))
        self.reset_modes()
        # what the program asked for, read by the host
        self.mouse = set()         # 9, 1000, 1002, 1003
        self._mouse_seen = frozenset()
        self.cursor_keys = False   # DECCKM: arrows as ESC O A
        self.bracketed = False     # 2004: pastes come wrapped in ESC [ 200~ ... 201~
        self.mouse_sgr = False
        self.focus_reports = False
        self.alt_scroll = True
        self.sync = False
        self.cwd = None
        self.title = None
        self.bell = False

    # ------------------------------------------------------------------ state
    def reset_modes(self):
        self.style = (None, None, 0, 0, None)
        self.sid = 0
        self.autowrap = True
        self.origin = False
        self.insert = False
        self.newline_mode = False
        self.cursor_visible = True
        self.charsets = ["B", "B"]
        self.gl = 0
        self.tabs = set(range(0, self.cols, 8))

    def mouse_mode_changed(self):
        now = frozenset(self.mouse)
        changed, self._mouse_seen = now != self._mouse_seen, now
        return changed

    @property
    def in_alt(self):
        return self.g is self.alt

    def set_style(self, st):
        self.style = st
        self.sid = self.styles.id(st)

    def erase_sid(self):
        """Background colour erase: blanks take the current background."""
        bg = self.style[1]
        return 0 if bg is None else self.styles.id((None, bg, 0, 0, None))

    def mark(self, a, b=None):
        if b is None:
            self.dirty.add(a)
        else:
            self.dirty.update(range(max(0, a), min(self.rows, b + 1)))

    def mark_all(self):
        self.dirty.update(range(self.rows))

    # ------------------------------------------------------------------ input
    def feed(self, data):
        text = self.pending + self.decoder.decode(data)
        self.pending = ""
        pos, n = 0, len(text)
        while pos < n:
            m = TOKEN.match(text, pos)
            if m is None:
                if incomplete(text, pos) and n - pos < 65536:
                    self.pending = text[pos:]     # cut off at the end of this read
                    return
                pos += 1                          # malformed: drop the ESC
                continue
            pos = m.end()
            kind = m.lastgroup
            if kind == "text":
                self.print_text(m.group("text"))
            elif kind == "csi":
                self.csi(m.group("cp"), m.group("ci"), m.group("cf"), m.group(0))
            elif kind == "ctl":
                self.control(m.group("ctl"))
            elif kind == "esc":
                self.esc(m.group("ei"), m.group("ef"))
            elif kind == "osc":
                self.osc(m.group("ob"), m.group(0))
            elif kind == "str":
                self.string(m.group(0))
            else:
                # the named sub-groups (cp, ob, ...) can be lastgroup too
                s = m.group(0)
                if s.startswith("\x1b["):
                    self.csi(m.group("cp"), m.group("ci"), m.group("cf"), s)
                elif s.startswith("\x1b]"):
                    self.osc(m.group("ob"), s)
                elif s[:2] in ("\x1bP", "\x1b_", "\x1b^", "\x1bX"):
                    self.string(s)
                elif s.startswith("\x1b"):
                    self.esc(m.group("ei"), m.group("ef"))
                elif s:
                    self.control(s)

    # ------------------------------------------------------------------ printing
    def print_text(self, s):
        if self.charsets[self.gl] == "0":
            s = s.translate(DEC_GRAPHICS)
        g = self.g
        if s.isascii() and not self.insert:
            while s:
                if g.pending_wrap:
                    self.wrap()
                room = g.cols - g.cx
                if not self.autowrap and len(s) > room:
                    s = s[:room - 1] + s[-1]
                part, s = s[:room], s[room:]
                y, x = g.cy, g.cx
                self.fix_wide(y, x)
                self.fix_wide(y, x + len(part) - 1, after=True)
                g.chars[y][x:x + len(part)] = part
                g.styles[y][x:x + len(part)] = [self.sid] * len(part)
                self.dirty.add(y)
                if x + len(part) >= g.cols:
                    g.cx = g.cols - 1
                    g.pending_wrap = self.autowrap
                else:
                    g.cx = x + len(part)
            return
        for c in s:
            self.print_char(c)

    def print_char(self, c):
        g = self.g
        w = char_width(c)
        if w == 0:
            x = g.cx if g.pending_wrap else g.cx - 1
            y = g.cy
            if x < 0:
                return
            if g.chars[y][x] == "" and x > 0:
                x -= 1
            g.chars[y][x] += c
            self.dirty.add(y)
            return
        if g.pending_wrap:
            self.wrap()
        if w == 2 and g.cx == g.cols - 1:
            if g.cols < 2:
                return
            if self.autowrap:
                g.chars[g.cy][g.cx] = " "
                self.wrap()
            else:
                g.cx -= 1
        y, x = g.cy, g.cx
        if self.insert:
            self.insert_chars(w)
        self.fix_wide(y, x)
        self.fix_wide(y, x + w - 1, after=True)
        g.chars[y][x] = c
        g.styles[y][x] = self.sid
        if w == 2:
            g.chars[y][x + 1] = ""
            g.styles[y][x + 1] = self.sid
        self.dirty.add(y)
        if x + w >= g.cols:
            g.cx = g.cols - 1
            g.pending_wrap = self.autowrap
        else:
            g.cx = x + w

    def fix_wide(self, y, x, after=False):
        """Overwriting half of a wide character blanks its other half."""
        g = self.g
        if x < 0 or x >= g.cols:
            return
        row = g.chars[y]
        if not after and row[x] == "" and x > 0:
            row[x - 1] = " "
        if after and x + 1 < g.cols and row[x + 1] == "":
            row[x + 1] = " "

    def wrap(self):
        g = self.g
        g.pending_wrap = False
        g.cx = 0
        self.index()

    # ------------------------------------------------------------------ movement
    def index(self):
        g = self.g
        if g.cy == g.bot:
            self.scroll_up(1)
        elif g.cy < g.rows - 1:
            g.cy += 1

    def reverse_index(self):
        g = self.g
        if g.cy == g.top:
            self.scroll_down(1)
        elif g.cy > 0:
            g.cy -= 1

    def scroll_up(self, n, top=None, bot=None):
        g = self.g
        top = g.top if top is None else top
        bot = g.bot if bot is None else bot
        n = max(0, min(n, bot - top + 1))
        if not n:
            return
        blank = self.erase_sid()
        for _ in range(n):
            chars = g.chars.pop(top)
            styles = g.styles.pop(top)
            if g is self.primary and top == 0:
                self.history.append((chars, styles))
            c, s = g.blank_row(blank)
            g.chars.insert(bot, c)
            g.styles.insert(bot, s)
        if len(self.history) > HISTORY:
            drop = len(self.history) - HISTORY
            del self.history[:drop]
            self.history_dropped += drop
        self.mark(top, bot)

    def scroll_down(self, n, top=None, bot=None):
        g = self.g
        top = g.top if top is None else top
        bot = g.bot if bot is None else bot
        n = max(0, min(n, bot - top + 1))
        blank = self.erase_sid()
        for _ in range(n):
            g.chars.pop(bot)
            g.styles.pop(bot)
            c, s = g.blank_row(blank)
            g.chars.insert(top, c)
            g.styles.insert(top, s)
        self.mark(top, bot)

    def move_to(self, y, x):
        g = self.g
        if self.origin:
            y = max(g.top, min(g.bot, y + g.top))
        else:
            y = max(0, min(g.rows - 1, y))
        g.cy, g.cx = y, max(0, min(g.cols - 1, x))
        g.pending_wrap = False

    def move_y(self, dy):
        """Relative vertical move that stops at the scroll margins, as terminals do."""
        g = self.g
        y = g.cy + dy
        if g.top <= g.cy <= g.bot:
            y = max(g.top, min(g.bot, y))
        g.cy = max(0, min(g.rows - 1, y))
        g.pending_wrap = False

    # ------------------------------------------------------------------ editing
    def erase(self, y, x0, x1):
        g = self.g
        x0, x1 = max(0, x0), min(g.cols, x1)
        if x0 >= x1:
            return
        if x0 > 0 and g.chars[y][x0] == "":
            g.chars[y][x0 - 1] = " "
        if x1 < g.cols and g.chars[y][x1] == "":
            g.chars[y][x1] = " "
        g.chars[y][x0:x1] = [" "] * (x1 - x0)
        g.styles[y][x0:x1] = [self.erase_sid()] * (x1 - x0)
        self.dirty.add(y)

    def insert_chars(self, n):
        g = self.g
        y, x = g.cy, g.cx
        n = min(n, g.cols - x)
        row, st = g.chars[y], g.styles[y]
        row[x:x] = [" "] * n
        st[x:x] = [self.erase_sid()] * n
        del row[g.cols:]
        del st[g.cols:]
        if row[-1] == "" or (len(row) > 1 and char_width(row[-1] or " ") == 2):
            row[-1] = " "
        self.dirty.add(y)

    def delete_chars(self, n):
        g = self.g
        y, x = g.cy, g.cx
        n = min(n, g.cols - x)
        row, st = g.chars[y], g.styles[y]
        if row[x] == "" and x > 0:
            row[x - 1] = " "
        del row[x:x + n]
        del st[x:x + n]
        row.extend([" "] * n)
        st.extend([self.erase_sid()] * n)
        if row[x] == "":
            row[x] = " "
        self.dirty.add(y)

    # ------------------------------------------------------------------ controls
    def control(self, c):
        g = self.g
        if c == "\r":
            g.cx = 0
            g.pending_wrap = False
        elif c in ("\n", "\x0b", "\x0c"):
            if self.newline_mode:
                g.cx = 0
            self.index()
            g.pending_wrap = False
        elif c == "\x08":
            if g.pending_wrap:
                g.pending_wrap = False
            elif g.cx > 0:
                g.cx -= 1
        elif c == "\t":
            self.tab(1)
        elif c == "\x07":
            self.bell = True
            self.forward("\x07")
        elif c == "\x0e":
            self.gl = 1
        elif c == "\x0f":
            self.gl = 0

    def tab(self, n):
        g = self.g
        for _ in range(n):
            nxt = [t for t in self.tabs if t > g.cx]
            g.cx = min(nxt) if nxt else g.cols - 1
        g.cx = min(g.cx, g.cols - 1)
        g.pending_wrap = False

    def back_tab(self, n):
        g = self.g
        for _ in range(n):
            prv = [t for t in self.tabs if t < g.cx]
            g.cx = max(prv) if prv else 0
        g.pending_wrap = False

    def esc(self, inter, final):
        g = self.g
        if inter in ("(", ")"):
            self.charsets[0 if inter == "(" else 1] = "0" if final == "0" else "B"
        elif inter == "#" and final == "8":
            for y in range(g.rows):
                g.chars[y] = ["E"] * g.cols
                g.styles[y] = [0] * g.cols
            self.mark_all()
        elif inter:
            return
        elif final == "7":
            self.save_cursor()
        elif final == "8":
            self.restore_cursor()
        elif final == "D":
            self.index()
        elif final == "E":
            g.cx = 0
            self.index()
        elif final == "M":
            self.reverse_index()
        elif final == "H":
            self.tabs.add(g.cx)
        elif final == "c":
            self.full_reset()
        elif final in ("=", ">"):
            self.forward("\x1b" + final)          # keypad mode changes key encoding

    def save_cursor(self):
        g = self.g
        g.saved = (g.cy, g.cx, self.style, self.origin, self.autowrap,
                   list(self.charsets), self.gl, g.pending_wrap)

    def restore_cursor(self):
        g = self.g
        if not g.saved:
            g.cy = g.cx = 0
            self.origin = False
            g.pending_wrap = False
            return
        y, x, st, self.origin, self.autowrap, cs, self.gl, pw = g.saved
        self.charsets = list(cs)
        self.set_style(st)
        g.cy, g.cx = min(y, g.rows - 1), min(x, g.cols - 1)
        g.pending_wrap = pw

    def full_reset(self):
        self.primary = Grid(self.rows, self.cols)
        self.alt = Grid(self.rows, self.cols)
        self.g = self.primary
        self.reset_modes()
        self.mouse.clear()
        self.mouse_sgr = False
        self.cursor_keys = False
        self.bracketed = False
        self.sync = False
        self.mark_all()
        self.forward("\x1b[?1l\x1b>\x1b[?2004l\x1b[?1004l\x1b[<99u\x1b[>4m\x1b[0 q")

    # ------------------------------------------------------------------ CSI
    def csi(self, params, inter, final, raw):
        priv = params[:1] if params[:1] in ("?", ">", "<", "=") else ""
        body = params[1:] if priv else params
        if priv in (">", "<", "=") or (priv == "?" and final in ("u", "p")) or (inter and inter != " " and final == "p" and inter != "!"):
            self.forward(raw)                     # kitty keyboard, DA2/3, XTVERSION, modifyOtherKeys, DECRQM
            return
        if inter == " " and final == "q":
            self.forward(raw)                     # cursor shape
            return
        if inter == "!" and final == "p":
            self.soft_reset()
            return
        if inter:
            return
        ps = [int(p) if p.isdigit() else 0 for p in re.split(r"[;:]", body)] if body else []

        def p(i, default=1):
            v = ps[i] if i < len(ps) else 0
            return v if v else default

        g = self.g
        if priv == "?":
            if final in ("h", "l"):
                for mode in ps:
                    self.dec_mode(mode, final == "h")
            elif final == "n" and ps[:1] == [6]:
                y = g.cy - (g.top if self.origin else 0)
                self.reply("\x1b[?%d;%dR" % (y + 1, g.cx + 1))
            elif final == "J":
                self.erase_display(p(0, 0))
            elif final == "K":
                self.erase_line(p(0, 0))
            return
        if final == "m":
            self.sgr(body)
        elif final in ("H", "f"):
            self.move_to(p(0) - 1, p(1) - 1)
        elif final == "A":
            self.move_y(-p(0))
        elif final in ("B", "e"):
            self.move_y(p(0))
        elif final in ("C", "a"):
            g.cx = min(g.cols - 1, g.cx + p(0))
            g.pending_wrap = False
        elif final == "D":
            g.cx = max(0, g.cx - p(0))
            g.pending_wrap = False
        elif final == "E":
            self.move_y(p(0))
            g.cx = 0
        elif final == "F":
            self.move_y(-p(0))
            g.cx = 0
        elif final in ("G", "`"):
            g.cx = max(0, min(g.cols - 1, p(0) - 1))
            g.pending_wrap = False
        elif final == "d":
            y = p(0) - 1
            if self.origin:
                y += g.top
            g.cy = max(0, min(g.rows - 1, y))
            g.pending_wrap = False
        elif final == "J":
            self.erase_display(p(0, 0))
        elif final == "K":
            self.erase_line(p(0, 0))
        elif final == "X":
            self.erase(g.cy, g.cx, g.cx + p(0))
        elif final == "@":
            self.insert_chars(p(0))
        elif final == "P":
            self.delete_chars(p(0))
        elif final == "L":
            if g.top <= g.cy <= g.bot:
                self.scroll_down(p(0), g.cy, g.bot)
                g.cx = 0
        elif final == "M":
            if g.top <= g.cy <= g.bot:
                self.scroll_up_no_history(p(0), g.cy, g.bot)
                g.cx = 0
        elif final == "S":
            self.scroll_up(p(0))
        elif final == "T" and len(ps) <= 1:
            self.scroll_down(p(0))
        elif final == "r":
            top = p(0) - 1
            bot = p(1, g.rows) - 1
            if 0 <= top < bot < g.rows:
                g.top, g.bot = top, bot
            elif not ps:
                g.top, g.bot = 0, g.rows - 1
            self.move_to(0, 0)
        elif final == "s" and not ps:
            self.save_cursor()
        elif final == "u" and not ps:
            self.restore_cursor()
        elif final == "I":
            self.tab(p(0))
        elif final == "Z":
            self.back_tab(p(0))
        elif final == "g":
            if p(0, 0) == 0:
                self.tabs.discard(g.cx)
            elif p(0, 0) == 3:
                self.tabs.clear()
        elif final == "b":
            last = g.chars[g.cy][g.cx - 1] if g.cx > 0 else " "
            self.print_text((last or " ") * min(p(0), 1000))
        elif final in ("h", "l"):
            for mode in ps:
                if mode == 4:
                    self.insert = final == "h"
                elif mode == 20:
                    self.newline_mode = final == "h"
        elif final == "n":
            if p(0, 0) == 5:
                self.reply("\x1b[0n")
            elif p(0, 0) == 6:
                y = g.cy - (g.top if self.origin else 0)
                self.reply("\x1b[%d;%dR" % (y + 1, g.cx + 1))
        elif final == "c":
            self.forward(raw)                     # primary device attributes
        elif final == "t":
            if p(0, 0) == 18:
                self.reply("\x1b[8;%d;%dt" % (self.rows, self.cols))
            elif p(0, 0) in (14, 16):
                self.forward(raw)
            elif p(0, 0) in (22, 23):
                self.forward(raw)

    def scroll_up_no_history(self, n, top, bot):
        g = self.g
        n = max(0, min(n, bot - top + 1))
        blank = self.erase_sid()
        for _ in range(n):
            g.chars.pop(top)
            g.styles.pop(top)
            c, s = g.blank_row(blank)
            g.chars.insert(bot, c)
            g.styles.insert(bot, s)
        self.mark(top, bot)

    def erase_display(self, mode):
        g = self.g
        if mode == 0:
            self.erase(g.cy, g.cx, g.cols)
            for y in range(g.cy + 1, g.rows):
                self.erase(y, 0, g.cols)
        elif mode == 1:
            for y in range(0, g.cy):
                self.erase(y, 0, g.cols)
            self.erase(g.cy, 0, g.cx + 1)
        elif mode == 2:
            for y in range(g.rows):
                self.erase(y, 0, g.cols)
        elif mode == 3:
            if g is self.primary:
                self.history_dropped += len(self.history)
                self.history.clear()
        g.pending_wrap = False

    def erase_line(self, mode):
        g = self.g
        if mode == 0:
            self.erase(g.cy, g.cx, g.cols)
        elif mode == 1:
            self.erase(g.cy, 0, g.cx + 1)
        elif mode == 2:
            self.erase(g.cy, 0, g.cols)
        g.pending_wrap = False

    def soft_reset(self):
        g = self.g
        self.reset_modes()
        g.top, g.bot = 0, g.rows - 1
        g.saved = None

    def dec_mode(self, mode, on):
        g = self.g
        if mode == 1:
            self.cursor_keys = on
            self.forward("\x1b[?1%s" % ("h" if on else "l"))
        elif mode == 6:
            self.origin = on
            self.move_to(0, 0)
        elif mode == 7:
            self.autowrap = on
            if not on:
                g.pending_wrap = False
        elif mode == 25:
            self.cursor_visible = on
        elif mode == 12:
            self.forward("\x1b[?12%s" % ("h" if on else "l"))
        elif mode in (47, 1047, 1049):
            if on and not self.in_alt:
                if mode == 1049:
                    self.save_cursor()
                cx, cy = self.g.cx, self.g.cy
                self.alt = Grid(self.rows, self.cols, self.erase_sid() if mode != 47 else 0)
                self.g = self.alt
                self.g.cx, self.g.cy = cx, cy
                self.mark_all()
            elif not on and self.in_alt:
                cx, cy = self.g.cx, self.g.cy
                self.g = self.primary
                if mode == 1049:
                    self.restore_cursor()
                else:
                    self.g.cx, self.g.cy = cx, cy
                self.mark_all()
        elif mode == 1048:
            if on:
                self.save_cursor()
            else:
                self.restore_cursor()
        elif mode in (9, 1000, 1002, 1003):
            if on:
                self.mouse.add(mode)
            else:
                self.mouse.discard(mode)
        elif mode == 1006:
            self.mouse_sgr = on
        elif mode == 1004:
            self.focus_reports = on
            self.forward("\x1b[?1004%s" % ("h" if on else "l"))
        elif mode == 1007:
            self.alt_scroll = on
        elif mode == 2004:
            self.bracketed = on
            self.forward("\x1b[?2004%s" % ("h" if on else "l"))
        elif mode == 2026:
            self.sync = on
        elif mode == 2031:
            self.forward("\x1b[?2031%s" % ("h" if on else "l"))

    # ------------------------------------------------------------------ SGR
    def sgr(self, body):
        fg, bg, flags, uls, ulc = self.style
        parts = body.split(";") if body else ["0"]
        i = 0

        def colour(seq):
            """seq: list of ints after 38/48/58. -> (colour, used)"""
            if not seq:
                return None, 0
            if seq[0] == 5 and len(seq) >= 2:
                return seq[1] & 255, 2
            if seq[0] == 2 and len(seq) >= 4:
                return (seq[1] & 255, seq[2] & 255, seq[3] & 255), 4
            return None, 1

        while i < len(parts):
            part = parts[i]
            if ":" in part:
                sub = [int(x) if x.isdigit() else -1 for x in part.split(":")]
                code = max(0, sub[0])
                rest = sub[1:]
                if code in (38, 48, 58):
                    if rest and rest[0] == 2 and len(rest) >= 5:      # 38:2:cs:r:g:b
                        rest = [2] + rest[-3:]
                    c, _ = colour([max(0, v) for v in rest])
                    if code == 38:
                        fg = c
                    elif code == 48:
                        bg = c
                    else:
                        ulc = c
                elif code == 4:
                    uls = max(0, rest[0]) if rest else 1
                    flags = flags | UNDERLINE if uls else flags & ~UNDERLINE
                i += 1
                continue
            code = int(part) if part.isdigit() else 0
            if code in (38, 48, 58):
                seq = [int(x) if x.isdigit() else 0 for x in parts[i + 1:i + 5]]
                c, used = colour(seq)
                if code == 38:
                    fg = c
                elif code == 48:
                    bg = c
                else:
                    ulc = c
                i += 1 + used
                continue
            if code == 0:
                fg, bg, flags, uls, ulc = None, None, 0, 0, None
            elif code == 1:
                flags |= BOLD
            elif code == 2:
                flags |= DIM
            elif code == 3:
                flags |= ITALIC
            elif code == 4:
                flags |= UNDERLINE
                uls = 1
            elif code in (5, 6):
                flags |= BLINK
            elif code == 7:
                flags |= REVERSE
            elif code == 8:
                flags |= HIDDEN
            elif code == 9:
                flags |= STRIKE
            elif code == 21:
                flags |= UNDERLINE
                uls = 2
            elif code == 22:
                flags &= ~(BOLD | DIM)
            elif code == 23:
                flags &= ~ITALIC
            elif code == 24:
                flags &= ~UNDERLINE
                uls = 0
            elif code == 25:
                flags &= ~BLINK
            elif code == 27:
                flags &= ~REVERSE
            elif code == 28:
                flags &= ~HIDDEN
            elif code == 29:
                flags &= ~STRIKE
            elif 30 <= code <= 37:
                fg = code - 30
            elif code == 39:
                fg = None
            elif 40 <= code <= 47:
                bg = code - 40
            elif code == 49:
                bg = None
            elif code == 53:
                flags |= OVERLINE
            elif code == 55:
                flags &= ~OVERLINE
            elif code == 59:
                ulc = None
            elif 90 <= code <= 97:
                fg = code - 90 + 8
            elif 100 <= code <= 107:
                bg = code - 100 + 8
            i += 1
        self.set_style((fg, bg, flags, uls, ulc))

    # ------------------------------------------------------------------ OSC / strings
    def osc(self, body, raw):
        num, _, arg = body.partition(";")
        if num in ("0", "2"):
            self.title = arg
            self.forward(raw)
        elif num == "1":
            self.forward(raw)
        elif num == "7":
            self.cwd = arg
        elif num == "7777" and arg.startswith("zmxui;"):
            self.app(arg[6:])
        elif num in ("4", "10", "11", "12", "52", "9", "777", "99", "104", "110", "111", "112"):
            self.forward(raw)                     # colours, clipboard, notifications

    def string(self, raw):
        if raw.startswith("\x1bP+q"):
            self.forward(raw)                     # XTGETTCAP query

    # ------------------------------------------------------------------ resize
    def resize(self, rows, cols):
        if rows < 1 or cols < 1:
            return
        for g in (self.primary, self.alt):
            for y in range(g.rows):
                if cols < g.cols:
                    del g.chars[y][cols:]
                    del g.styles[y][cols:]
                    if g.chars[y] and g.chars[y][-1] and char_width(g.chars[y][-1][0]) == 2:
                        g.chars[y][-1] = " "
                else:
                    g.chars[y].extend([" "] * (cols - g.cols))
                    g.styles[y].extend([0] * (cols - g.cols))
            g.cols = cols
            if rows < g.rows:
                excess = g.rows - rows
                # drop blank rows below the cursor first, then rows from the top
                while excess and len(g.chars) - 1 > g.cy and all(c == " " for c in g.chars[-1]):
                    g.chars.pop()
                    g.styles.pop()
                    excess -= 1
                for _ in range(excess):
                    c, s = g.chars.pop(0), g.styles.pop(0)
                    if g is self.primary:
                        self.history.append((c, s))
                    g.cy = max(0, g.cy - 1)
            while len(g.chars) < rows:
                g.chars.append([" "] * cols)
                g.styles.append([0] * cols)
            g.rows = rows
            g.top, g.bot = 0, rows - 1
            g.cy = min(g.cy, rows - 1)
            g.cx = min(g.cx, cols - 1)
            g.pending_wrap = False
            if g.saved:
                sv = list(g.saved)
                sv[0], sv[1] = min(sv[0], rows - 1), min(sv[1], cols - 1)
                g.saved = tuple(sv)
        self.rows, self.cols = rows, cols
        self.tabs = {t for t in self.tabs if t < cols} | set(range(0, cols, 8))
        self.dirty = set(range(rows))

    # ------------------------------------------------------------------ reading
    def line_text(self, chars, x0=0, x1=None):
        return "".join(chars[x0:x1]).rstrip()
