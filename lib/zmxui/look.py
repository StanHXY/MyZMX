"""The look of zmx-ui: one palette, one set of glyphs, one spacing rule.

Everything zmx-ui draws (dashboard, `zmx ls`, the session bar) takes its colours,
glyphs and spacing from here, and measures text with `width` (terminal cells).
"""
import re
import unicodedata

TEXT, BRIGHT, DIM, FAINT = "#d7dae0", "#f4f5f7", "#8b8f98", "#5c626d"
LINE, ACCENT, OK, INK, SEL = "#30353d", "#7aa2f7", "#7ee0a0", "#111416", "#1b2027"
ERR = "#e5737d"      # a command that failed; the only red, and only for that
BAR_BG = "#191d22"   # top and bottom bands (session bar, dashboard header and footer)
HOVER = "#2a3038"    # a button or menu item under the mouse
MENU = "#262b33"     # a right-click menu: lighter than anything under it
MENU_HOVER = "#353c47"   # the item under the mouse in a menu
MENU_LINE = "#3a414c"    # a divider in a menu
GAP = 3            # spaces between columns
MARGIN = 2         # left/right margin
DOT_ON, DOT_OFF, RULE = "●", "○", "─"
DOT_LOST = "×"
RUNNING, DONE, FAILED = "▸", "✓", "✗"
COPY, SESSIONS = "⧉", "☰"
SEP = "  •  "      # between footer hints


def _rgb(h):
    return int(h[1:3], 16), int(h[3:5], 16), int(h[5:7], 16)


def fg(h):
    return "\x1b[38;2;%d;%d;%dm" % _rgb(h)


def bg(h):
    return "\x1b[48;2;%d;%d;%dm" % _rgb(h)


BOLD, RESET = "\x1b[1m", "\x1b[0m"


def cell_width(ch):
    if unicodedata.combining(ch):
        return 0
    return 2 if unicodedata.east_asian_width(ch) in ("W", "F") else 1


def width(s):
    return sum(cell_width(c) for c in s)


def clip(s, w):
    """Cut s to w cells, ending with … if cut."""
    if w <= 0:
        return ""
    if width(s) <= w:
        return s
    out, n = "", 0
    for c in s:
        if n + cell_width(c) > w - 1:
            break
        out += c
        n += cell_width(c)
    return out + "…"


def clip_left(s, w):
    """Cut s to w cells from the left, starting with … if cut (for paths)."""
    if w <= 0:
        return ""
    if width(s) <= w:
        return s
    out, n = "", 0
    for c in reversed(s):
        if n + cell_width(c) > w - 1:
            break
        out = c + out
        n += cell_width(c)
    return "…" + out


def pad(s, w, right=False):
    s = clip(s, w)
    gap = " " * (w - width(s))
    return gap + s if right else s + gap


def block(text, colour=ACCENT):
    """The one strong element on a screen: a solid, square label flush with the left edge.
    Returns (styled, width)."""
    t = "  " + text + "  "
    return bg(colour) + fg(INK) + BOLD + t + RESET, width(t)


def rule(w, colour=LINE):
    return fg(colour) + RULE * max(0, w) + RESET


def hints(items):
    """[(key, label)] -> (styled text, width), keys bright, labels faint, • between."""
    out, n = [], 0
    for i, (k, label) in enumerate(items):
        if i:
            out.append(fg(LINE) + SEP + RESET)
            n += width(SEP)
        key = re.sub(r"(<[^>]*>)", lambda mt: RESET + fg(DIM) + mt.group(1) + fg(TEXT) + BOLD, k)
        out.append(fg(TEXT) + BOLD + key + RESET + " " + fg(FAINT) + label + RESET)
        n += width(k) + 1 + width(label)
    return "".join(out), n


