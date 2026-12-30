"""`zmx a <name>`: zmx attach, drawn by zmx-ui, with the session bar pinned to row 1.

zmx-ui sits between the real terminal and `zmx attach`, the way tmux sits between
the terminal and a shell:

    real terminal  <->  Host (this file)  <->  pty  <->  zmx attach  <->  session

The session gets a terminal one row shorter than the window. Its output is read into
a screen model (vt.Terminal) and drawn from row 2 down; row 1 is the bar. Because
zmx-ui draws every row, the bar can't scroll away: the scrollback is zmx-ui's too
(wheel or trackpad over the session), and so is selection (drag to select, it is
copied when you let go). Shift+drag still makes a normal Ghostty selection.

A right click (on the bar, or anywhere when the program doesn't use the mouse) opens
a menu: copy, paste, copy the id / screen / all output, scroll, sessions, detach.

When zmx attach ends (Ctrl+\\ detaches, or the session's shell exits), the bar goes
with it. The bar's buttons copy the session id or go to the dashboard; `zmx` and
`zmx a other` typed inside the session do the same through link.py, so zmx-ui never
runs inside itself. `Host.run` says why it ended; app.py decides what comes next.
"""
import base64
import fcntl
import os
import re
import select
import signal
import struct
import subprocess
import sys
import termios
import threading
import time
import tty

from .data import (lost, note, output, set_note, short_dir, status_parts, to_clipboard, uptime,
                   with_running)
from .ghostty import DIRECTIONS, available, ghostty_open, pane, split_shell
from .machines import LOCAL
from .menu import Menu
from .look import (ACCENT, BAR_BG, BRIGHT, COPY, DIM, DOT_ON, FAINT, GAP, HOVER, INK, MARGIN,
                   MENU_HOVER, RESET, SESSIONS, TEXT, bg, block, clip, fg, width)
from . import link, machines, vt

FRAME = 1 / 120            # at most this often
SCROLL_STEP = 3            # lines per wheel event
MOUSE = re.compile(rb"\x1b\[<(\d+);(\d+);(\d+)([Mm])")
MOUSE_PART = re.compile(rb"\x1b(\[(<[\d;]*)?)?$")


def session_name(args):
    """The <name> in: [--labels kv] <name> [command...]"""
    i = 0
    while i < len(args):
        a = args[i]
        if a == "--labels":
            i += 2
            continue
        if a.startswith("-"):
            i += 1
            continue
        return a
    return ""


def set_winsize(fd, rows, cols):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


def get_winsize(fd):
    try:
        rows, cols, _, _ = struct.unpack("HHHH", fcntl.ioctl(fd, termios.TIOCGWINSZ, b"\0" * 8))
        return max(2, rows), max(10, cols)
    except OSError:
        return 24, 80


# ---------------------------------------------------------------------- SGR for cells
def colour_sgr(c, base):
    if isinstance(c, tuple):
        return "%d;2;%d;%d;%d" % ((base + 8,) + c)
    if c < 8:
        return str(base + c)
    if c < 16:
        return str(base + 60 + c - 8)
    return "%d;5;%d" % (base + 8, c)


def style_sgr(st, selected=False):
    fgc, bgc, flags, uls, ulc = st
    if selected:
        flags ^= vt.REVERSE
    p = ["0"]
    if flags & vt.BOLD:
        p.append("1")
    if flags & vt.DIM:
        p.append("2")
    if flags & vt.ITALIC:
        p.append("3")
    if flags & vt.UNDERLINE:
        p.append("4" if uls <= 1 else "4:%d" % uls)
    if flags & vt.BLINK:
        p.append("5")
    if flags & vt.REVERSE:
        p.append("7")
    if flags & vt.HIDDEN:
        p.append("8")
    if flags & vt.STRIKE:
        p.append("9")
    if flags & vt.OVERLINE:
        p.append("53")
    if fgc is not None:
        p.append(colour_sgr(fgc, 30))
    if bgc is not None:
        p.append(colour_sgr(bgc, 40))
    if ulc is not None:
        p.append(colour_sgr(ulc, 50))
    return "\x1b[" + ";".join(p) + "m"


class Host:
    def __init__(self, name, args, owned_alt=False, machine=None, listener=None, flash=None):
        self.name, self.args = name, args
        self.listener = listener        # ctl.py: the arranger in another pane
        self.first_flash = flash
        self.machine = machine or LOCAL  # where the session lives (machines.py)
        self.owned_alt = owned_alt      # app.py keeps the alternate screen across views
        self.inp, self.out = sys.stdin.fileno(), sys.stdout.fileno()
        self.rows, self.cols = get_winsize(self.out)
        self.term = vt.Terminal(self.rows - 1, self.cols, forward=self.forward, reply=self.reply,
                                app=self.request)
        self.exit_reason = None         # ("dashboard", None) or ("switch", name), set by a request
        self.bar_hits = []              # [(x0, x1, action)] for the bar's buttons
        self.bar_hover = None
        self.menu = None                # the open right-click menu, if any
        self.sgr_cache = {}
        self.shown = {}                 # outer row -> what is drawn there
        self.full = True                # redraw every row next frame
        self.need = True
        self.last_frame = 0.0
        self.offset = 0                 # scroll view: how many lines above the live screen
        self.sel = None                 # [anchor, head], each (absolute line, column)
        self.sel_moved = False
        self.info = []                  # bar items, each [(colour, text)]
        self.session = {}               # the session as the last snapshot saw it
        self.prompt = None              # (label, text, on_enter, on_change) while typing in the bar
        self.find = None                # {"q", "hits": [(line, x0, x1)], "i"} while searching
        self.flash, self.flash_until = "", 0.0
        self.inbuf = b""
        self.master = None
        self.winch = False
        self.done = False
        self.wake_r, self.wake_w = os.pipe()

    # ------------------------------------------------------------------ plumbing
    def write(self, s):
        data = s.encode("utf-8", "replace")
        while data:
            try:
                n = os.write(self.out, data)
                data = data[n:]
            except InterruptedError:
                continue
            except BlockingIOError:
                select.select([], [self.out], [], 0.1)

    def forward(self, s):
        self.write(s)

    def reply(self, s):
        if self.master is not None:
            os.write(self.master, s.encode())

    def wake(self):
        try:
            os.write(self.wake_w, b"x")
        except OSError:
            pass

    def spawn(self):
        master, slave = os.openpty()
        set_winsize(slave, self.rows - 1, self.cols)
        pid = os.fork()
        if pid == 0:
            try:
                os.setsid()
                fcntl.ioctl(slave, termios.TIOCSCTTY, 0)
                for fd in (0, 1, 2):
                    os.dup2(slave, fd)
                os.close(master)
                if slave > 2:
                    os.close(slave)
                argv = self.machine.attach_argv(self.args)
                os.execvp(argv[0], argv)
            finally:
                os._exit(127)
        os.close(slave)
        self.master, self.pid = master, pid

    def make_info(self):
        """The bar's items, most useful first: [(colour, text)] each."""
        s = self.session
        if not s:
            return []
        items = []
        if not self.machine.local:
            items.append([(DIM, "on " + self.machine.name)])
        items.append(status_parts(s))
        if note(s):
            items.append([(TEXT, note(s))])
        cwd = self.term.cwd or s.get("cwd", "")
        items.append([(DIM, short_dir(re.sub(r"%20", " ", cwd)))])
        if s.get("created"):
            items.append([(DIM, "up " + uptime(s.get("created", "")))])
        return items

    def info_loop(self):
        while not self.done:
            sess, _, _ = self.machine.snapshot()
            s = next((x for x in (sess or []) if x.get("name") == self.name), None)
            if s:
                if self.machine.local:
                    with_running([s])
                self.session = s
                self.others = [x["name"] for x in sess if x["name"] != self.name and not lost(x)]
                info = self.make_info()
                if info != self.info:
                    self.info = info
                    self.wake()
            for _ in range(20):
                if self.done:
                    return
                time.sleep(0.1)

    # ------------------------------------------------------------------ run
    def run(self):
        """Returns (reason, target): ("detached"|"ended", None), ("dashboard", None),
        ("switch", name), ("open", (machine, name)), ("panes", None) or ("quit", None)."""
        old = termios.tcgetattr(self.inp)
        self.spawn()
        signal.signal(signal.SIGWINCH, lambda *_: (setattr(self, "winch", True), self.wake()))
        for sig in (signal.SIGHUP, signal.SIGTERM):
            signal.signal(sig, lambda *_: setattr(self, "done", True) or self.wake())
        tty.setraw(self.inp)
        self.write("\x1b]2;%s\x07%s\x1b[?7l\x1b[0m\x1b[H\x1b[2J"
                   "\x1b[?1003h\x1b[?1006h" % (self.name, "" if self.owned_alt else "\x1b[?1049h"))
        threading.Thread(target=self.info_loop, daemon=True).start()
        if self.listener:
            self.listener.target = self.on_ctl
        if self.first_flash:
            self.say(self.first_flash[:120], 5)
        try:
            self.loop()
        finally:
            if self.listener:
                self.listener.target = None
            self.done = True
            self.write("\x1b[?2026l\x1b[0m\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l"
                       "\x1b[?2004l\x1b[?1004l\x1b[?1l\x1b>\x1b[<99u\x1b[>4m\x1b[0 q"
                       "\x1b[?7h\x1b[?25h" + ("" if self.owned_alt else "\x1b[?1049l"))
            termios.tcsetattr(self.inp, termios.TCSADRAIN, old)
            try:
                os.close(self.master)
            except OSError:
                pass
            if not self.exit_reason:
                try:
                    os.kill(self.pid, signal.SIGHUP)    # window closed: leave the session running
                except OSError:
                    pass
        try:
            os.waitpid(self.pid, 0)
        except (ChildProcessError, OSError):
            pass
        if self.exit_reason:
            return self.exit_reason
        sess, _, err = self.machine.snapshot()
        alive = bool(err) or any(s.get("name") == self.name for s in (sess or []))
        return ("detached" if alive else "ended", None)

    def request(self, req):
        """A request from inside the session (link.py)."""
        if req == "ping":
            self.reply(link.OSC % "ok")
        elif req == "dashboard":
            self.leave(("dashboard", None))
        elif req.startswith("attach:") and req[7:] and req[7:] != self.name:
            self.leave(("switch", req[7:]))
        elif req == "panes":
            self.leave(("panes", None))

    def on_ctl(self, msg):
        """The arranger in another pane says what this pane should show."""
        show = msg.get("show")
        if show == "session" and msg.get("name"):
            m = machines.find(msg.get("machine", "")) if msg.get("machine") != LOCAL.name else LOCAL
            m = m or LOCAL
            if (m.name, msg["name"]) != (self.machine.name, self.name):
                self.leave(("open", (m, msg["name"])))
        elif show == "dashboard":
            self.leave(("dashboard", None))
        elif show == "shell":
            self.leave(("quit", None))
        else:
            return False
        self.wake()
        return True

    def leave(self, reason):
        """Detach from this session (it keeps running) and end run() with `reason`."""
        self.exit_reason = reason
        try:
            os.kill(self.pid, signal.SIGHUP)
        except OSError:
            pass

    def keep_raw(self):
        """The terminal went back to line mode under us (see dashboard.Screen.keep_raw)."""
        now = time.time()
        if now - getattr(self, "raw_checked", 0.0) < 0.5:
            return
        self.raw_checked = now
        try:
            lflag = termios.tcgetattr(self.inp)[3]
        except termios.error:
            return
        if lflag & (termios.ICANON | termios.ECHO):
            tty.setraw(self.inp, termios.TCSANOW)   # keep what was typed meanwhile
            self.write("\x1b[?1003h\x1b[?1006h")
            self.full = self.need = True

    def loop(self):
        while not self.done:
            self.keep_raw()
            timeout = None
            if self.need:
                timeout = max(0.0, self.last_frame + FRAME - time.time())
                if self.term.sync:
                    timeout = 0.05
            if self.flash and time.time() < self.flash_until:
                left = self.flash_until - time.time()
                timeout = left if timeout is None else min(timeout, left)
            try:
                r, _, _ = select.select([self.inp, self.master, self.wake_r], [], [], timeout)
            except InterruptedError:
                r = []
            if self.master in r:
                try:
                    data = os.read(self.master, 65536)
                except OSError:
                    data = b""
                if not data:
                    return
                self.from_session(data)
            if self.inp in r:
                try:
                    data = os.read(self.inp, 4096)
                except OSError:
                    data = b""
                if data:
                    self.from_user(data)
            if self.wake_r in r:
                os.read(self.wake_r, 1024)
                self.need = True
                self.shown.pop(0, None)          # the bar has news
            if self.winch:
                self.winch = False
                self.resize()
            if self.flash and time.time() >= self.flash_until:
                self.flash = ""
                self.shown.pop(0, None)
                self.need = True
            if self.need and time.time() - self.last_frame >= FRAME:
                if not self.term.sync or time.time() - self.last_frame > 0.5:
                    self.render()

    # ------------------------------------------------------------------ session -> screen
    def base(self):
        """Absolute line number of the live screen's first row."""
        return self.term.history_dropped + len(self.term.history)

    def from_session(self, data):
        before = self.base()
        self.term.feed(data)
        grown = self.base() - before
        if self.offset and grown:
            self.offset = min(len(self.term.history), self.offset + grown)   # keep the view still
        if self.offset or self.sel:
            self.full = True
        self.need = True
        if self.term.cwd and self.info and self.term.cwd != getattr(self, "_cwd", None):
            self._cwd = self.term.cwd                   # the shell said where it is (OSC 7)
            self.info = self.make_info()
            self.shown.pop(0, None)

    def resize(self):
        rows, cols = get_winsize(self.out)
        if (rows, cols) == (self.rows, self.cols):
            return
        self.rows, self.cols = rows, cols
        self.term.resize(rows - 1, cols)
        set_winsize(self.master, rows - 1, cols)
        self.offset = min(self.offset, len(self.term.history))
        self.menu = None
        self.write("\x1b[0m\x1b[2J")
        self.shown.clear()
        self.full = self.need = True

    # ------------------------------------------------------------------ user -> session
    def from_user(self, data):
        data = self.inbuf + data
        self.inbuf = b""
        pos = 0
        for m in MOUSE.finditer(data):
            if m.start() > pos:
                self.keys(data[pos:m.start()])
            self.mouse(int(m.group(1)), int(m.group(2)) - 1, int(m.group(3)) - 1, m.group(4) == b"M")
            pos = m.end()
        rest = data[pos:]
        tail = MOUSE_PART.search(rest)
        if tail and not getattr(self, "cut_wait", False):
            # A report cut in half by the read (or a lone Esc): wait a moment for the rest,
            # so the program never gets half a mouse report as typing.
            r, _, _ = select.select([self.inp], [], [], 0.05)
            more = os.read(self.inp, 4096) if r else b""
            if more:
                self.keys(rest[:tail.start()]) if tail.start() else None
                self.cut_wait = True
                try:
                    self.from_user(tail.group(0) + more)
                finally:
                    self.cut_wait = False
                return
        if tail and tail.group(0).startswith(b"\x1b[<"):
            self.inbuf = tail.group(0)                 # a mouse report cut in half
            rest = rest[:tail.start()]
        if rest:
            self.keys(rest)

    def keys(self, b):
        if self.menu:
            self.menu_keys(b)
            return
        if self.prompt:
            self.prompt_keys(b)
            return
        if self.find and self.offset:
            if b in (b"n", b"\x1b[B", b"\x1bOB"):
                self.find_step(1)
                return
            if b in (b"N", b"\x1b[A", b"\x1bOA"):
                self.find_step(-1)
                return
            if b == b"/":
                self.find_start(self.find["q"])
                return
        if self.find and (not self.offset or b in (b"q", b"\x1b")):
            self.find = None                            # typing ends the search
            self.full = self.need = True
            self.shown.pop(0, None)
        if self.offset:
            if b in (b"q", b"\x1b"):
                self.scroll_to(0)
                return
            if b == b"/":
                self.find_start()
                return
            nav = {b"\x1b[A": 1, b"\x1bOA": 1, b"\x1b[B": -1, b"\x1bOB": -1, b"k": 1, b"j": -1,
                   b"\x1b[5~": self.rows - 2, b"\x1b[6~": -(self.rows - 2), b"\x02": self.rows - 2,
                   b"\x06": -(self.rows - 2), b"g": 10 ** 9, b"G": -10 ** 9}
            if b in nav:
                self.scroll_to(self.offset + nav[b])
                return
            self.scroll_to(0)                           # typing goes back to the live screen
        if self.sel:
            self.sel = None
            self.full = self.need = True
        os.write(self.master, b)

    def mouse(self, b, x, y, press):
        t = self.term
        if b & 64:                                      # wheel
            if b & 2:
                return                                  # sideways
            up = not (b & 1)
            if not self.offset and t.mouse and y >= 1:
                self.send_mouse(b, x, y - 1, press)
            elif not self.offset and t.in_alt:
                if t.alt_scroll:
                    arrow = ("A" if up else "B")
                    os.write(self.master, (("\x1bO" if t.cursor_keys else "\x1b[") + arrow).encode())
            else:
                self.scroll_to(self.offset + (SCROLL_STEP if up else -SCROLL_STEP))
            return
        motion, button = b & 32, b & 3
        if self.menu:
            self.menu_mouse(b, x, y, press)
            return
        if button == 2 and press and not motion and (y < 1 or self.offset or not t.mouse):
            self.open_menu(x, y)                        # the program doesn't want the click
            return
        if y < 1 or self.bar_hover:
            self.bar_mouse(x, y, motion, button, press)
            if y < 1:
                return
        if motion and button == 3 and not (1003 in t.mouse and not self.offset):
            return                                      # plain hovering over the session
        if not self.offset and t.mouse and not self.sel:
            if motion and not (1003 in t.mouse or (1002 in t.mouse and button != 3)):
                return
            if not press and t.mouse == {9}:
                return
            self.send_mouse(b, x, y - 1, press)
            return
        line = self.base() - self.offset + (y - 1)
        if button == 0 and press and not motion:
            self.sel = [(line, x), (line, x)]
            self.sel_moved = False
        elif motion and button == 0 and self.sel:
            self.sel[1] = (line, x)
            self.sel_moved = True
        elif not press and button == 0 and self.sel:
            if self.sel_moved:
                self.copy()
            else:
                self.sel = None
        self.full = self.need = True

    def bar_mouse(self, x, y, motion, button, press):
        hit = None
        if y < 1:
            hit = next((a for x0, x1, a in self.bar_hits if x0 <= x < x1), None)
        if hit != self.bar_hover:
            self.bar_hover = hit
            self.shown.pop(0, None)
            self.need = True
        if hit and press and not motion and button == 0:
            if hit == "copy":
                self.clip(self.name, "copied id  %s" % self.name)
            elif hit == "sessions":
                self.leave(("dashboard", None))

    # ------------------------------------------------------------------ right-click menu
    def open_menu(self, x, y):
        live = not self.offset
        items = [("copy", "c", ("copy",) if self.sel else None),
                 ("paste", "v", ("paste",)),
                 ("find…", "f", ("find",)),
                 None,
                 ("copy id", "i", ("id",)),
                 ("copy screen", "", ("screen",)),
                 ("copy all output", "", ("output",)),
                 ("edit note…", "e", ("note",)),
                 None,
                 ("scroll to top", "g", ("top",)) if live else ("back to live", "G", ("live",)),
                 ("panes…", "p", ("panes",) if available() else None),
                 None,
                 ("all sessions", "", ("sessions",)),
                 ("detach", "ctrl+\\", ("detach",))]
        self.show_menu(items, x, y)

    def show_menu(self, items, x, y):
        self.close_menu()
        self.menu = Menu(items, x, max(1, y), self.rows, self.cols)
        self.menu.origin = (x, y)
        self.need = True

    def panes_menu(self, x, y):
        """Ghostty's splits, for this pane (ghostty.py)."""
        items = [("arrange panes…", "a", ("arrange",)),
                 None,
                 ("→  split right", "r", ("splitto", "right")),
                 ("↓  split down", "d", ("splitto", "down")),
                 ("←  split left", "l", ("splitto", "left")),
                 ("↑  split up", "u", ("splitto", "up")),
                 None,
                 ("focus the pane left", "", ("pane", "focus left")),
                 ("focus the pane right", "", ("pane", "focus right")),
                 ("focus the pane above", "", ("pane", "focus up")),
                 ("focus the pane below", "", ("pane", "focus down")),
                 None,
                 ("equal sizes", "=", ("pane", "equalize")),
                 ("zoom this pane", "z", ("pane", "zoom")),
                 None,
                 ("close this pane", "", ("pane", "close"))]
        self.show_menu(items, x, y)

    def split_menu(self, direction, x, y):
        """What goes into the new split."""
        items = [("a plain shell", "s", ("split", direction, None)),
                 ("a new session…", "n", ("split", direction, "?"))]
        others = getattr(self, "others", [])
        if others:
            items.append(None)
            items += [(n, "", ("split", direction, n)) for n in others[:9]]
        self.show_menu(items, x, y)

    def close_menu(self):
        if self.menu:
            for r in self.menu.rows:                    # what the menu covered is drawn again
                self.shown.pop(r, None)
            self.menu = None
            self.full = self.need = True

    def menu_mouse(self, b, x, y, press):
        m = self.menu
        motion, button = b & 32, b & 3
        if motion:
            if m.point(x, y):
                self.need = True
            return
        i = m.at(x, y)
        if not press:                                   # right press, drag to an item, let go
            if button == 2 and i is not None and i >= 0 and (x, y) != m.origin:
                self.menu_run(m.items[i][2])
            return
        if i is None:                                   # outside: close; a right click reopens
            self.close_menu()
            if button == 2:
                self.mouse(b, x, y, press)
        elif i >= 0 and button == 0:
            self.menu_run(m.items[i][2])

    def menu_keys(self, b):
        if b == b"\x1c":                                # Ctrl+\ still detaches
            self.close_menu()
            os.write(self.master, b)
            return
        k = {b"\x1b[A": "up", b"\x1bOA": "up", b"\x1b[B": "down", b"\x1bOB": "down",
             b"\r": "enter", b"\n": "enter", b"\x1b": "esc", b"\x03": "esc"}.get(b)
        if k is None:
            k = b.decode("utf-8", "ignore")[:1]
        r = self.menu.key(k)
        if r and r[0] == "close":
            self.close_menu()
        elif r:
            self.menu_run(r[1])
        self.need = True

    def menu_run(self, action):
        at = (self.menu.x, self.menu.y) if self.menu else (MARGIN, 1)
        self.close_menu()
        kind = action[0]
        if kind == "panes":
            self.panes_menu(*at)
            return
        if kind == "splitto":
            self.split_menu(action[1], *at)
            return
        if kind == "arrange":
            self.leave(("panes", None))
        elif kind == "split":
            self.do_split(action[1], action[2])
        elif kind == "pane":
            ok, err = pane(action[1])
            if not ok:
                self.say("Ghostty: " + (err[:60] or "didn't work"))
        elif kind == "find":
            self.find_start()
        elif kind == "note":
            self.ask("note ›", note(self.session), self.note_done)
        if kind == "copy" and self.sel:
            self.copy()
            self.sel = None
        elif kind == "paste":
            self.paste()
        elif kind == "id":
            self.clip(self.name, "copied id  %s" % self.name)
        elif kind == "screen":
            first = self.base() - self.offset
            rows = [self.line(first + r) for r in range(self.term.rows)]
            text = "\n".join("".join(ln[0]).rstrip() for ln in rows if ln).rstrip("\n")
            if text.strip():
                self.clip(text, "copied the screen")
        elif kind == "output":
            text = output(self.name, self.machine)
            if text:
                self.clip(text, "copied %d lines" % (text.count("\n") + 1))
        elif kind == "top":
            self.scroll_to(10 ** 9)
        elif kind == "live":
            self.scroll_to(0)
        elif kind == "sessions":
            self.leave(("dashboard", None))
        elif kind == "detach":
            os.write(self.master, b"\x1c")
        self.full = self.need = True

    def say(self, text, seconds=2.5):
        self.flash, self.flash_until = text, time.time() + seconds
        self.shown.pop(0, None)
        self.need = True

    def do_split(self, direction, name):
        if name == "?":
            def made(n):
                if n and re.fullmatch(r"[A-Za-z0-9._-]+", n):
                    self.do_split(direction, n)
                elif n:
                    self.say("use letters, digits and . _ - only")
            self.ask("new session ›", "", made)
            return
        if name is None:
            ok, err = split_shell(direction)
        else:
            ok, err = ghostty_open("split", [self.machine.tab_command(name)], direction)
        if not ok:
            self.say("couldn't split: " + (err[:60] or "Ghostty said no"))

    def note_done(self, text):
        err = set_note(self.name, text, self.machine)
        if err:
            self.say("couldn't save the note: " + err[:50])
        else:
            labels = self.session.setdefault("labels", {})
            from .data import b64
            labels["n"] = b64(text.strip(), 300) if text.strip() else ""
            self.info = self.make_info()
            self.say("note saved" if text.strip() else "note cleared")

    # ------------------------------------------------------------------ typing in the bar
    def ask(self, label, text, on_enter, on_change=None):
        """Read a line in the bar. on_enter(text) when Return is pressed; on_change(text)
        as it changes, and on_change(None) if it is cancelled."""
        self.prompt = [label, text, on_enter, on_change]
        self.shown.pop(0, None)
        self.need = True

    def prompt_keys(self, b):
        label, text, on_enter, on_change = self.prompt
        if self.find and b in (b"\x1b[A", b"\x1bOA", b"\x1b[B", b"\x1bOB"):
            self.find_step(-1 if b[-1:] == b"A" else 1)
            return
        if b in (b"\x1b", b"\x03"):
            self.prompt = None
            if on_change:
                on_change(None)
        else:
            done = False
            for c in b.decode("utf-8", "ignore"):
                if c in "\r\n":
                    done = True
                    break
                if c in "\x7f\x08":
                    text = text[:-1]
                elif c.isprintable():
                    text += c
            self.prompt[1] = text
            if done:
                self.prompt = None
                on_enter(text)
            elif on_change:
                on_change(text)
        self.shown.pop(0, None)
        self.need = True

    # ------------------------------------------------------------------ find in the scrollback
    def find_start(self, q=""):
        self.find = {"q": q, "hits": [], "i": -1, "lines": {}}
        self.ask("find ›", q, self.find_done, self.find_change)
        if q:
            self.find_change(q)

    def find_change(self, q):
        if q is None:                                   # cancelled
            self.find = None
            self.scroll_to(0)
            self.full = self.need = True
            return
        f = self.find
        f["q"] = q
        f["hits"] = self.search(q) if q else []
        f["lines"] = {}
        for i, (n, x0, x1) in enumerate(f["hits"]):
            f["lines"].setdefault(n, []).append((x0, x1, i))
        f["i"] = len(f["hits"]) - 1                     # the newest match first
        self.find_show()

    def find_done(self, q):
        if not self.find or not self.find["hits"]:
            self.find = None
            self.scroll_to(0)
        self.full = self.need = True

    def find_step(self, d):
        f = self.find
        if f and f["hits"]:
            f["i"] = (f["i"] + d) % len(f["hits"])
            self.find_show()

    def find_show(self):
        f = self.find
        if f["hits"]:
            line = f["hits"][f["i"]][0]
            view_top = self.base() - self.offset
            if not view_top <= line < view_top + self.term.rows:   # in view already: stay
                self.scroll_to(max(0, self.base() - (line - (self.term.rows - 1) // 2)))
        self.full = self.need = True
        self.shown.pop(0, None)

    def search(self, q):
        """Every match of q in the scrollback and the screen: [(line, x0, x1)], oldest
        first. Lower-case q ignores case."""
        fold = q == q.lower()
        needle = q.lower() if fold else q
        hits, t = [], self.term
        first, last = t.history_dropped, self.base() + t.rows
        for n in range(first, last):
            ln = self.line(n)
            if not ln:
                continue
            cols, text = [], []
            for x, c in enumerate(ln[0]):
                if c == "":
                    continue
                cols.append(x)
                text.append(c)
            hay = "".join(text)
            if fold:
                hay = hay.lower()
            i = hay.find(needle)
            while i >= 0:
                j = i + len(needle) - 1
                hits.append((n, cols[i], cols[j] if j < len(cols) else cols[-1]))
                i = hay.find(needle, i + len(needle))
        return hits

    def paste(self):
        """Paste the clipboard into the session, as the terminal would."""
        try:
            text = subprocess.run(["pbpaste"], capture_output=True, timeout=2,
                                  stdin=subprocess.DEVNULL, start_new_session=True).stdout
        except (OSError, subprocess.SubprocessError):
            text = b""
        if not text:
            self.flash, self.flash_until = "the clipboard is empty", time.time() + 2
            self.shown.pop(0, None)
            return
        text = text.replace(b"\r\n", b"\r").replace(b"\n", b"\r")
        if self.term.bracketed:
            text = b"\x1b[200~" + text.replace(b"\x1b[201~", b"") + b"\x1b[201~"
        self.scroll_to(0)
        self.sel = None
        os.write(self.master, text)

    def send_mouse(self, b, x, y, press):
        t = self.term
        if t.mouse_sgr:
            seq = "\x1b[<%d;%d;%d%s" % (b, x + 1, y + 1, "M" if press else "m")
            os.write(self.master, seq.encode())
        else:
            if not press:
                b = (b & ~3) | 3
            os.write(self.master, b"\x1b[M" + bytes([32 + b, 32 + min(x + 1, 223), 32 + min(y + 1, 223)]))

    # ------------------------------------------------------------------ scrollback and selection
    def scroll_to(self, offset):
        offset = max(0, min(len(self.term.history), offset))
        if offset != self.offset:
            self.offset = offset
            self.full = self.need = True
            self.shown.pop(0, None)

    def line(self, n):
        """(chars, styles) of absolute line n, from the scrollback or the live screen."""
        t = self.term
        i = n - t.history_dropped
        if 0 <= i < len(t.history):
            return t.history[i]
        j = i - len(t.history)
        g = t.g
        if 0 <= j < g.rows:
            return g.chars[j], g.styles[j]
        return None

    def sel_range(self):
        (l0, c0), (l1, c1) = self.sel
        if (l1, c1) < (l0, c0):
            (l0, c0), (l1, c1) = (l1, c1), (l0, c0)
        return l0, c0, l1, c1

    def copy(self):
        l0, c0, l1, c1 = self.sel_range()
        out = []
        for n in range(l0, l1 + 1):
            ln = self.line(n)
            if not ln:
                continue
            a = c0 if n == l0 else 0
            z = c1 + 1 if n == l1 else len(ln[0])
            out.append("".join(ln[0][a:z]).rstrip())
        text = "\n".join(out)
        if text.strip():
            self.clip(text, "copied %d character%s" % (len(text), "" if len(text) == 1 else "s"))

    def clip(self, text, note):
        """Put text on the clipboard (OSC 52: works over SSH too) and say so in the bar."""
        self.write("\x1b]52;c;%s\x07" % base64.b64encode(text.encode()).decode())
        to_clipboard(text)
        self.flash, self.flash_until = note, time.time() + 2
        self.shown.pop(0, None)
        self.need = True

    # ------------------------------------------------------------------ drawing
    def sgr(self, sid, flag=0):
        """flag: 0 as is, 1 selected, 2 a search match, 3 the current match."""
        key = (sid, flag)
        s = self.sgr_cache.get(key)
        if s is None:
            st = self.term.styles.get(sid)
            s = style_sgr(st, flag == 1)
            if flag == 2:
                s += fg(BRIGHT) + bg(MENU_HOVER)
            elif flag == 3:
                s += fg(INK) + bg(ACCENT)
            self.sgr_cache[key] = s
        return s

    def draw_row(self, chars, styles, sel, marks=None):
        cols = self.cols
        end = min(len(chars), cols)
        if not sel:
            while end and chars[end - 1] == " " and styles[end - 1] == 0:
                end -= 1
        cur_i = self.find["i"] if self.find else -1
        parts, cur = [], None
        for x in range(end):
            c = chars[x]
            if c == "":
                continue
            flag = 1 if sel and sel[0] <= x <= sel[1] else 0
            if marks:
                for x0, x1, i in marks:
                    if x0 <= x <= x1:
                        flag = 3 if i == cur_i else 2
                        break
            key = (styles[x], flag)
            if key != cur:
                parts.append(self.sgr(*key))
                cur = key
            parts.append(c)
        parts.append("\x1b[0m")
        if end < cols:
            parts.append("\x1b[K")
        return "".join(parts)

    def prompt_bar(self, blk, bw):
        cols, b = self.cols, bg(BAR_BG)
        label, text = self.prompt[0], self.prompt[1]
        if self.find:
            n = len(self.find["hits"])
            right = ("%d of %d   ↑↓ next   ⏎ keep   esc" % (self.find["i"] + 1, n) if n
                     else ("no matches   esc" if text else "esc"))
        else:
            right = "⏎ ok   esc cancel"
        room = cols - bw - GAP - width(label) - 1 - width(right) - GAP - MARGIN
        shown = text[-max(0, room - 1):] if room > 1 else ""
        out = [blk, b, " " * GAP, fg(ACCENT), label, " ", fg(BRIGHT), shown, "▏"]
        x = bw + GAP + width(label) + 1 + width(shown) + 1
        gap = max(1, cols - x - width(right) - MARGIN)
        out += [" " * gap, fg(FAINT), right]
        x += gap + width(right)
        out.append(" " * max(0, cols - x))
        self.bar_hits = []
        return "".join(out) + RESET

    def bar(self):
        """Row 1: [ ● name ]  status · note · dir · uptime     ⧉ copy id   ☰ sessions   ctrl+\\ detach"""
        cols, b = self.cols, bg(BAR_BG)
        blk, bw = block(DOT_ON + " " + self.name)
        if self.prompt:
            return self.prompt_bar(blk, bw)
        if self.offset and self.find and self.find["hits"]:
            buttons = []
            note = [(ACCENT, "match %d of %d" % (self.find["i"] + 1, len(self.find["hits"]))),
                    (FAINT, "   ·   n / N next   ·   q return")]
        elif self.offset:
            buttons = []
            note = [(ACCENT, "↑ %d line%s" % (self.offset, "" if self.offset == 1 else "s")),
                    (FAINT, "   ·   q or type to return")]
        else:
            buttons = [("copy", COPY + " copy id"), ("sessions", SESSIONS + " sessions")]
            note = [(ACCENT, self.flash)] if self.flash else [(FAINT, "ctrl+\\ detach")]
        # When the window narrows, things go in this order: the detach hint, the info,
        # the copy button's long label, the copy button. The name and ☰ stay longest.
        # Each try: (buttons, note, room the info needs left for this try to win).
        if buttons:
            tries = [(buttons, note, 16), (buttons, [], 0),
                     ([("copy", COPY + " id"), buttons[1]], [], 0), ([buttons[1]], [], 0), ([], [], 0)]
        else:                                       # scrolled back: "↑ N lines" goes last
            tries = [([], note, 16), ([], note[:1], 0), ([], [], 0)]
        for buttons, note, need in tries:
            right_w = (sum(width(t) + 2 for _, t in buttons) + GAP * len(buttons)
                       + sum(width(t) for _, t in note))
            room = cols - bw - GAP - GAP - right_w - MARGIN
            if room >= need:
                break
        note_w = sum(width(t) for _, t in note)
        dot = "   ·   "
        parts, used = [], 0
        for item in (x for x in self.info if x):        # whole items only, never cut mid-way
            w_item = sum(width(t) for _, t in item)
            extra = w_item + (width(dot) if parts else 0)
            if used + extra > room:
                break
            if parts:
                parts.append((FAINT, dot))
            parts.extend(item)
            used += extra
        if not parts and self.info and room >= 8:
            parts = [(c, clip(t, room)) for c, t in self.info[0][:1]]
            used = sum(width(t) for _, t in parts)
        x = bw + GAP + used
        gap = max(1, cols - x - right_w - MARGIN)
        out = [blk, b, " " * GAP] + [fg(c) + t for c, t in parts] + [" " * gap]
        x += gap
        self.bar_hits = []
        for action, label in buttons:
            hov = action == self.bar_hover
            out.append((bg(HOVER) + fg(BRIGHT)) if hov else fg(TEXT))
            out.append(" " + label + " " + RESET + b + " " * GAP)
            self.bar_hits.append((x, x + width(label) + 2, action))
            x += width(label) + 2 + GAP
        out.extend(fg(c) + t for c, t in note)
        x += note_w
        out.append(" " * max(0, cols - x))
        return "".join(out) + RESET

    def render(self):
        t = self.term
        frame = ["\x1b[?2026h\x1b[?25l"]
        bar = self.bar()
        if self.shown.get(0) != bar:
            frame.append("\x1b[1;1H" + bar)
            self.shown[0] = bar
        if self.full or self.offset:
            rows = range(t.rows)
        else:
            rows = sorted(r for r in t.dirty if r < t.rows)
        t.dirty.clear()
        sel = self.sel_range() if self.sel else None
        first = self.base() - self.offset
        for r in rows:
            n = first + r
            ln = self.line(n)
            if ln is None:
                s = "\x1b[0m\x1b[K"
            else:
                span = None
                if sel and sel[0] <= n <= sel[2]:
                    text_end = len("".join(ln[0]).rstrip()) if n != sel[2] else self.cols
                    span = (sel[1] if n == sel[0] else 0, sel[3] if n == sel[2] else max(0, text_end - 1))
                marks = self.find["lines"].get(n) if self.find else None
                s = self.draw_row(ln[0], ln[1], span, marks)
            if self.shown.get(r + 1) != s:
                frame.append("\x1b[%d;1H%s" % (r + 2, s))
                self.shown[r + 1] = s
        self.full = False
        if self.menu:                                   # on top of everything, every frame
            for y, x, text in self.menu.lines():
                frame.append("\x1b[%d;%dH%s" % (y + 1, x + 1, text))
        if not self.offset and t.cursor_visible and not self.menu:
            g = t.g
            frame.append("\x1b[%d;%dH\x1b[?25h" % (g.cy + 2, g.cx + 1))
        frame.append("\x1b[?2026l")
        self.write("".join(frame))
        self.need = False
        self.last_frame = time.time()
