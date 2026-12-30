"""The right-click menu, shared by the dashboard and the session host.

A square panel at the pointer, lighter than anything it can cover, with a row of
padding above and below. (Not half-blocks: their other half would erase whatever
background is under the menu's edge, such as a selected row.) Items are
`(label, hint, action)`; `None` is a divider; an item whose action is None is shown
but can't be chosen. Hints are the item's key, in the same grey as footer hints.

The menu only describes itself: `lines()` gives what to draw where, `at()` and `key()`
turn pointer and keys into an action. Whoever shows it does the drawing and the action.
"""
from .look import BRIGHT, FAINT, MENU, MENU_HOVER, MENU_LINE, RESET, RULE, TEXT, bg, fg, pad, width

PAD = 2          # spaces inside the panel, left and right
MIN_W = 26


class Menu:
    def __init__(self, items, x, y, rows, cols):
        self.items = items
        self.hover = None
        label_w = max(width(i[0]) for i in items if i)
        hint_w = max(width(i[1]) for i in items if i)
        self.w = min(cols, max(MIN_W, PAD + label_w + (3 + hint_w if hint_w else 0) + PAD))
        self.h = len(items) + 2                    # + the half-row pads
        # Open just right of and below the pointer; flip when that would leave the window.
        self.x = x + 1 if x + 1 + self.w <= cols else max(0, x - self.w)
        self.y = y if y + self.h <= rows else max(0, y - self.h + 1)
        self.rows = range(self.y, self.y + self.h)

    def choosable(self, i):
        return 0 <= i < len(self.items) and self.items[i] is not None and self.items[i][2] is not None

    def at(self, x, y):
        """The item index under (x, y); -1 inside the panel but not on an item; None outside."""
        if not (self.x <= x < self.x + self.w and self.y <= y < self.y + self.h):
            return None
        i = y - self.y - 1
        return i if self.choosable(i) else -1

    def point(self, x, y):
        """Pointer moved: returns True when the highlight changed."""
        i = self.at(x, y)
        i = i if i is not None and i >= 0 else None
        if i != self.hover:
            self.hover = i
            return True
        return False

    def key(self, k):
        """A key name ("up", "down", "enter", "esc") or a typed character.
        Returns ("run", action), ("close", None), or None (keep the menu open)."""
        if k in ("esc", "\x1b", "q"):
            return ("close", None)
        if k in ("up", "down"):
            step = -1 if k == "up" else 1
            i = self.hover if self.hover is not None else (-1 if step > 0 else len(self.items))
            for _ in range(len(self.items)):
                i = (i + step) % len(self.items)
                if self.choosable(i):
                    self.hover = i
                    break
            return None
        if k == "enter":
            return ("run", self.items[self.hover][2]) if self.hover is not None else None
        for item in self.items:
            if item and item[2] is not None and item[1] and item[1] == k:
                return ("run", item[2])
        return None

    def lines(self):
        """[(row, column, styled text)] covering the panel."""
        w, out = self.w, []
        out.append((self.y, self.x, bg(MENU) + " " * w + RESET))
        for n, item in enumerate(self.items):
            y = self.y + 1 + n
            if item is None:
                out.append((y, self.x, bg(MENU) + " " * PAD + fg(MENU_LINE) + RULE * (w - 2 * PAD)
                            + " " * PAD + RESET))
                continue
            label, hint, action = item
            hov = n == self.hover
            back = bg(MENU_HOVER) if hov else bg(MENU)
            colour = FAINT if action is None else (BRIGHT if hov else TEXT)
            inner = w - 2 * PAD
            hint = hint if action is not None else ""
            text = (back + " " * PAD + fg(colour) + pad(label, inner - width(hint))
                    + fg(FAINT) + hint + " " * PAD + RESET)
            out.append((y, self.x, text))
        out.append((self.y + self.h - 1, self.x, bg(MENU) + " " * w + RESET))
        return out
