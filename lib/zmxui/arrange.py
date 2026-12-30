"""The pane arranger (`zmx panes`, the dashboard's p, a session's panes… › arrange):
this Ghostty tab's splits as a picture you change with the mouse.

    ┌ layouts: one click puts a whole arrangement in (the strip at the top)
    ├ show: what a pane shows, dragged onto it (the column on the left)
    └ the tab itself: drag a gap to resize, right click a pane to split or close it

It opens on the tab as it is (layout.read), every pane where Ghostty has it, at its
real size, whoever made it. ⏎ makes the tab look like the picture (layout.apply);
t builds it in a new tab instead; esc leaves everything as it was.
"""
import os
import threading
import time

from . import layout, machines
from .dashboard import Screen
from .data import lost, short_dir
from .ghostty import available
from .look import (ACCENT, BAR_BG, BOLD, BRIGHT, DIM, FAINT, HOVER, LINE, MARGIN, MENU,
                   MENU_HOVER, RESET, SEP, TEXT, bg, block, clip, fg, pad, width)
from .menu import Menu

SIDE = 26          # the "show" column
THUMB_W, THUMB_H = 8, 3      # a layout's picture: 8 columns, 3 rows (6 half-rows)


def distribute(total, weights):
    """Whole cells for each weight, adding up to total."""
    out, acc, prev = [], 0.0, 0
    for w in weights:
        acc += w
        nxt = int(round(total * acc))
        out.append(max(1, nxt - prev))
        prev = nxt
    out[-1] = max(1, total - sum(out[:-1]))
    return out


def place(node, x, y, w, h, tiles, gaps, gap_x=1, gap_y=1):
    """Tile rectangles for the tree: tiles[uid] = (x, y, w, h); gaps gets
    (group, index, (x, y, w, h) of the gap, (x, y, w, h) of the group)."""
    if node["k"] == "leaf":
        tiles[node["uid"]] = (x, y, w, h)
        return
    n = len(node["kids"])
    horizontal = node["k"] == "h"
    g = gap_x if horizontal else gap_y
    room = (w if horizontal else h) - g * (n - 1)
    sizes = distribute(max(n, room), node["w"])
    pos = x if horizontal else y
    for i, (kid, size) in enumerate(zip(node["kids"], sizes)):
        if horizontal:
            place(kid, pos, y, size, h, tiles, gaps, gap_x, gap_y)
        else:
            place(kid, x, pos, w, size, tiles, gaps, gap_x, gap_y)
        pos += size
        if i < n - 1:
            rect = (pos, y, g, h) if horizontal else (x, pos, w, g)
            gaps.append((node, i, rect, (x, y, w, h)))
            pos += g


def thumb(spec_tree, colour):
    """A layout's picture: THUMB_H lines of half-blocks."""
    px_h = THUMB_H * 2
    tiles = {}
    place(spec_tree, 0, 0, THUMB_W, px_h, tiles, [], 1, 1)
    on = [[False] * THUMB_W for _ in range(px_h)]
    for (x, y, w, h) in tiles.values():
        for yy in range(y, y + h):
            for xx in range(x, x + w):
                if 0 <= yy < px_h and 0 <= xx < THUMB_W:
                    on[yy][xx] = True
    lines = []
    for r in range(THUMB_H):
        top, bot = on[2 * r], on[2 * r + 1]
        lines.append(fg(colour) + "".join("█" if a and b else "▀" if a else "▄" if b else " "
                                          for a, b in zip(top, bot)) + RESET)
    return lines


def what_label(what, multi=False):
    if not what:
        return ""
    if what[0] == "session":
        return what[2] + (" on " + what[1] if multi and what[1] != machines.LOCAL.name else "")
    return what[0]


class Arranger:
    def __init__(self, scr, here):
        self.scr = scr
        self.here = here                      # what this pane shows now, e.g. ("dashboard",)
        self.tree, self.error, self.original = None, None, []
        self.ops = []                         # what was done to the tree, for layout.apply
        self.sel = None                       # selected pane's uid
        self.hits = []
        self.hover = None
        self.menu = None
        self.drag = None                      # ("div", group, i, rect) | ("show", what, moved)
        self.drop = None                      # the pane a dragged "show" item is over
        self.msg, self.msg_at = "", 0.0
        self.count = [0]                      # for new uids
        self.sessions = []                    # [(what, label)], filled by a thread
        self.machines = machines.load()
        self.result = None
        self.cells = None                     # the tab's size in cells, from the read

    @property
    def multi(self):
        return len(self.machines) > 1

    # ----- data -----
    def load(self):
        try:
            tree, _ = layout.read()
            self.tree = tree
            self.original = [dict(lf) for lf in layout.leaves(tree)]
            me = next((lf for lf in layout.leaves(tree) if lf["me"]), None)
            self.sel = (me or layout.first_leaf(tree))["uid"]
            size = {lf["uid"]: (layout.pane_size(lf["tty"]) or (80, 24))[:2] for lf in layout.leaves(tree)}
            self.cells = (layout.extent(tree, 0, size), layout.extent(tree, 1, size))
        except layout.LayoutError as e:
            self.error = str(e)
        threading.Thread(target=self.load_sessions, daemon=True).start()

    def load_sessions(self):
        found = []
        for m in self.machines:
            sess, _, err = m.snapshot()
            for s in sess or []:
                if not lost(s):
                    found.append((("session", m.name, s["name"]), s["name"], m))
        self.sessions = found
        self.scr.dirty = True

    def new_leaf(self, what=("dashboard",)):
        self.count[0] += 1
        return layout.leaf("n%d" % self.count[0], what=what)

    def leaf(self, uid):
        return next((lf for lf in layout.leaves(self.tree) if lf["uid"] == uid), None) if self.tree else None

    def flash(self, text):
        self.msg, self.msg_at = text, time.time()
        self.scr.dirty = True

    # ----- changes -----
    def split(self, direction, uid=None):
        target = self.leaf(uid or self.sel)
        if not target:
            return
        new = self.new_leaf()
        self.tree = layout.split(self.tree, target, direction, new)
        self.ops.append(("split", target["uid"], direction, new["uid"]))
        self.sel = new["uid"]
        self.scr.dirty = True

    def close(self, uid=None):
        target = self.leaf(uid or self.sel)
        if not target:
            return
        if target["me"]:
            return self.flash("this is the pane you're in; it stays")
        if self.tree["k"] == "leaf":
            return
        self.tree = layout.close(self.tree, target)
        self.ops.append(("close", target["uid"]))
        me = next((lf for lf in layout.leaves(self.tree) if lf["me"]), None)
        self.sel = (me or layout.first_leaf(self.tree))["uid"]
        self.scr.dirty = True

    def preset(self, spec):
        tree = layout.shape(spec, [0])
        for lf in layout.leaves(tree):
            self.count[0] += 1
            lf["uid"] = "n%d" % self.count[0]
        # The layout grows out of this pane (or, failing that, the tab's first one); every
        # other pane the tab has now closes. The ops start again from the tab as it is.
        base = next((lf for lf in self.original if lf["me"]), self.original[0])
        first = layout.first_leaf(tree)
        first.clear()
        first.update(dict(base, what=None))
        self.tree = tree
        self.ops = [("close", lf["uid"]) for lf in self.original if lf is not base] + layout.build_ops(tree)
        self.sel = first["uid"]
        gone = len(self.original) - 1
        self.flash("⏎ puts this in" + (" and closes the %d other pane%s (sessions keep running)"
                                       % (gone, "" if gone == 1 else "s") if gone else ""))

    def assign(self, uid, what):
        lf = self.leaf(uid)
        if lf:
            lf["what"] = None if (lf["me"] and what == self.here) else what
            self.sel = uid
            self.scr.dirty = True

    # ----- applying -----
    def apply(self, new_tab=False):
        if not self.tree:
            return False
        by_name = {m.name: m for m in self.machines}
        tree = self.tree
        if new_tab:
            import copy
            tree = copy.deepcopy(self.tree)
            for i, lf in enumerate(layout.leaves(tree)):
                lf["what"] = lf["what"] or (self.here if lf["me"] else ("dashboard",))
                lf.update(uid="t%d" % i, pane=None, tty="", me=False)
        self.busy("arranging the panes…")
        try:
            problems = layout.apply(tree, self.ops, self.original, by_name, new_tab=new_tab,
                                    progress=self.busy)
        except layout.LayoutError as e:
            self.flash("Ghostty: " + str(e)[:70])
            return True
        me = next((lf for lf in layout.leaves(self.tree) if lf["me"]), None)
        self.result = ("done", None if new_tab or not me else me["what"], problems)
        return False

    def busy(self, text):
        self.flash(text)
        self.draw()

    # ----- drawing -----
    def draw(self):
        s = self.scr
        h, w = s.size()
        self.hits = []
        if h < 14 or w < 50:
            s.put(0, 0, "make the window a little bigger to arrange panes", fg(DIM))
            s.flush()
            return
        s.fill(0, 0, w, BAR_BG)
        blk, bw = block("zmx")
        s.put(0, 0, blk)
        s.put(0, bw + 2, "panes", bg(BAR_BG) + fg(DIM))
        if self.tree:
            n = len(layout.leaves(self.tree))
            right = "this tab  ·  %d pane%s" % (n, "" if n == 1 else "s")
            s.put(0, w - MARGIN - width(right), right, bg(BAR_BG) + fg(DIM))
        side = SIDE if w >= 84 else 0
        if self.error:
            mid = h // 2
            a = ("zmx-ui couldn't read this tab from Ghostty" if available()
                 else "Arranging panes works in Ghostty")
            s.put(mid - 1, (w - width(a)) // 2, a, fg(BRIGHT) + BOLD)
            s.put(mid + 1, max(0, (w - width(self.error)) // 2), clip(self.error, w - 4), fg(FAINT))
        else:
            self.draw_presets(2, side + 1 if side else MARGIN, w, side)
            top = 2 + THUMB_H + 2
            x0 = side + 1 if side else MARGIN
            if side:
                self.draw_side(top, h - 3, side)
                for y in range(top, h - 2):
                    s.put(y, side - 1, "│", fg(LINE))
            self.draw_canvas(top, x0, w - MARGIN - x0, h - 3 - top + 1)
        self.draw_footer(h - 1, w)
        if self.menu:
            for y, x, text in self.menu.lines():
                s.put(y, x, text)
        s.flush()

    def draw_presets(self, y, x, w, side):
        s = self.scr
        if side:
            s.put(y + 1, MARGIN, "layouts", fg(DIM) + BOLD)
        for i, (name, spec) in enumerate(layout.PRESETS):
            if x + THUMB_W > w - MARGIN:
                break
            hov = self.hover == ("preset", i)
            pic = thumb(layout.shape(spec, [0]), ACCENT if hov else FAINT)
            for r, line in enumerate(pic):
                s.put(y + r, x, line)
            for r in range(THUMB_H):
                self.hits.append((y + r, x, x + THUMB_W, ("preset", i)))
            if hov:
                s.put(y + THUMB_H, x, clip(name, THUMB_W + 6), fg(TEXT))
            x += THUMB_W + 3

    def draw_side(self, top, bottom, side):
        s = self.scr
        s.put(top, MARGIN, "show", fg(DIM) + BOLD)
        items = [(("dashboard",), "dashboard", None), (("shell",), "shell", None)]
        items += self.sessions
        y = top + 2
        for what, label, m in items:
            if y > bottom - 1:
                break
            hov = self.hover == ("show", what)
            dragging = self.drag and self.drag[0] == "show" and self.drag[1] == what
            back = bg(HOVER) if hov or dragging else ""
            if back:
                s.fill(y, 0, side - 1, HOVER)
            mark = "⌂ " if what[0] == "dashboard" else "$ " if what[0] == "shell" else "● "
            s.put(y, MARGIN, mark, back + fg(ACCENT if what[0] != "session" else FAINT))
            room = side - 1 - MARGIN - 2 - 1
            text = label
            if m is not None and self.multi:
                text = label
                host = m.name if not m.local else ""
                if host and room - width(label) > 4:
                    s.put(y, MARGIN + 2 + width(label) + 1, clip(host, room - width(label) - 1), back + fg(FAINT))
            s.put(y, MARGIN + 2, clip(text, room), back + fg(BRIGHT if hov else TEXT))
            self.hits.append((y, 0, side - 1, ("show", what)))
            y += 1
            if what == ("shell",):
                y += 1
        if not self.sessions:
            s.put(y, MARGIN, "looking for sessions…", fg(FAINT))
        s.put(bottom, MARGIN, clip("drag onto a pane", side - MARGIN - 2), fg(FAINT))

    def draw_canvas(self, top, x0, cw, ch):
        s = self.scr
        if not self.tree:
            return
        tiles, gaps = {}, []
        place(self.tree, x0, top, cw, ch, tiles, gaps)
        self.tiles, self.gaps = tiles, gaps
        total = self.cells
        for lf in layout.leaves(self.tree):
            x, y, w, h = tiles[lf["uid"]]
            sel = lf["uid"] == self.sel
            target = self.drop == lf["uid"]
            colour = MENU_HOVER if target else (MENU if sel else BAR_BG)
            for yy in range(y, y + h):
                s.fill(yy, x, w, colour)
                self.hits.append((yy, x, x + w, ("tile", lf["uid"])))
            if sel:
                for yy in range(y, y + h):
                    s.put(yy, x, "▎", bg(colour) + fg(ACCENT))
            if w < 6 or h < 2:
                continue
            band = bg(colour)
            if lf["what"]:
                title = what_label(lf["what"], self.multi)
            elif lf["me"]:
                title = what_label(self.here, self.multi) or "this pane"
            else:
                title = lf["title"] or "a pane"
            s.put(y + (1 if h > 2 else 0), x + 2, clip(title, w - 4), band + fg(ACCENT if sel else BRIGHT) + BOLD)
            if h > 3:
                if lf["me"]:
                    sub = "this pane" + ("  ·  was " + what_label(self.here) if lf["what"] else "")
                elif not lf["pane"]:
                    sub = "new"
                elif lf["what"]:
                    sub = "was " + (lf["title"] or "a pane")
                else:
                    sub = short_dir(lf["cwd"]) if lf["cwd"] else ""
                s.put(y + 2, x + 2, clip(sub, w - 4), band + fg(DIM))
            if h > 5 and total and w > 12:
                tw = max(1, int(round(total[0] * w / float(cw))))
                th = max(1, int(round(total[1] * h / float(ch))))
                size = "%d × %d" % (tw, th)
                s.put(y + h - 2, x + w - 2 - width(size), size, band + fg(FAINT))
        for g, i, (gx, gy, gw, gh), _ in gaps:
            hov = self.hover == ("gap", id(g), i) or (self.drag and self.drag[0] == "div"
                                                      and self.drag[1] is g and self.drag[2] == i)
            if g["k"] == "h":
                for yy in range(gy, gy + gh):
                    s.put(yy, gx, "┃" if hov else " ", fg(ACCENT))
                    self.hits.append((yy, gx, gx + gw, ("gap", id(g), i)))
            else:
                s.put(gy, gx, ("━" if hov else " ") * gw, fg(ACCENT))
                self.hits.append((gy, gx, gx + gw, ("gap", id(g), i)))
            if hov:                            # how the two sides share the room
                a = int(round(g["w"][i] / (g["w"][i] + g["w"][i + 1]) * 100))
                label = " %d : %d " % (a, 100 - a)
                lx = gx - width(label) // 2 if g["k"] == "h" else gx + gw // 2 - width(label) // 2
                ly = gy + gh // 2 if g["k"] == "h" else gy
                s.put(ly, max(0, lx), label, bg(ACCENT) + fg("#111416") + BOLD)

    KEYS = [("⏎", "apply", "enter"), ("t", "in a new tab", "t"), ("r", "split right", "r"),
            ("d", "split down", "d"), ("x", "close", "x"), ("=", "equal", "="), ("esc", "cancel", "esc")]
    DROP = ["=", "t", "x", "d", "r"]

    def draw_footer(self, y, w):
        s, m = self.scr, MARGIN
        s.fill(y, 0, w, BAR_BG)
        band = bg(BAR_BG)
        if self.msg and time.time() - self.msg_at < 5:
            s.put(y, m, clip(self.msg, w - 2 * m), band + fg(ACCENT))
            return
        keys = list(self.KEYS) if self.tree else [("esc", "back", "esc")]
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

    # ----- menus -----
    def tile_menu(self, uid, x, y):
        h, w = self.scr.size()
        lf = self.leaf(uid)
        self.sel = uid
        items = [("→  split right", "r", ("split", "right")),
                 ("↓  split down", "d", ("split", "down")),
                 ("←  split left", "l", ("split", "left")),
                 ("↑  split up", "u", ("split", "up")),
                 None,
                 ("show…", "s", ("showmenu",)),
                 None,
                 ("close", "x", None if lf["me"] or self.tree["k"] == "leaf" else ("close",))]
        self.menu = Menu(items, x, y, h, w)
        self.menu.origin = (x, y)
        self.scr.dirty = True

    def show_menu(self, x, y):
        h, w = self.scr.size()
        items = [("dashboard", "", ("show", ("dashboard",))), ("shell", "", ("show", ("shell",)))]
        if self.sessions:
            items.append(None)
            items += [(what_label(wh, self.multi), "", ("show", wh)) for wh, _, _ in self.sessions[:12]]
        self.menu = Menu(items, x, y, h, w)
        self.menu.origin = (x, y)
        self.scr.dirty = True

    def run_action(self, a):
        at = (self.menu.x, self.menu.y) if self.menu else (SIDE, 8)
        self.menu = None
        self.scr.dirty = True
        if a[0] == "split":
            self.split(a[1])
        elif a[0] == "close":
            self.close()
        elif a[0] == "showmenu":
            self.show_menu(*at)
        elif a[0] == "show":
            self.assign(self.sel, a[1])
        return True

    # ----- input -----
    def mouse(self, b, x, y, press):
        motion, button, wheel = b & 32, b & 3, b & 64
        if self.menu:
            m = self.menu
            if motion:
                if m.point(x, y):
                    self.scr.dirty = True
                return True
            i = m.at(x, y)
            if not press:
                if button == 2 and i is not None and i >= 0 and (x, y) != m.origin:
                    return self.run_action(m.items[i][2])
                return True
            if i is None:
                self.menu = None
                self.scr.dirty = True
                if button != 2:
                    return True
            elif i >= 0 and button == 0:
                return self.run_action(m.items[i][2])
            else:
                return True
        if wheel:
            return True
        hit = next((a for hy, x0, x1, a in self.hits if hy == y and x0 <= x < x1), None)
        if self.drag:                          # dragging a gap or a "show" item
            if self.drag[0] == "div":
                if motion and button == 0:
                    self.move_gap(x, y)
                elif not press or (motion and button == 3):
                    self.drag = None
                self.scr.dirty = True
                return True
            if self.drag[0] == "show":
                over = hit[1] if hit and hit[0] == "tile" else None
                if motion:
                    self.drop = over
                    self.drag = ("show", self.drag[1], True)
                    self.scr.dirty = True
                    return True
                if not press:
                    what, moved = self.drag[1], self.drag[2]
                    self.drag, self.drop = None, None
                    if over:
                        self.assign(over, what)
                    elif not moved and self.sel:
                        self.assign(self.sel, what)
                    self.scr.dirty = True
                return True
        hover = hit if hit and hit[0] in ("preset", "show", "gap", "key") else None
        if hover != self.hover:
            self.hover = hover
            self.scr.dirty = True
        if motion or not press:
            return True
        if button == 2:
            if hit and hit[0] == "tile":
                self.tile_menu(hit[1], x, y)
            return True
        if button != 0 or not hit:
            return True
        kind = hit[0]
        if kind == "tile":
            self.sel = hit[1]
        elif kind == "gap":
            g = next((gg for gg in self.gaps if id(gg[0]) == hit[1] and gg[1] == hit[2]), None)
            if g:
                self.drag = ("div", g[0], g[1], g[3])
        elif kind == "show":
            self.drag = ("show", hit[1], False)
        elif kind == "preset":
            self.preset(layout.PRESETS[hit[1]][1])
        elif kind == "key":
            return self.handle(hit[1])
        self.scr.dirty = True
        return True

    def move_gap(self, x, y):
        _, g, i, (gx, gy, gw, gh) = self.drag
        horizontal = g["k"] == "h"
        n = len(g["kids"])
        room = (gw if horizontal else gh) - (n - 1)
        if room <= 0:
            return
        p = (x - gx if horizontal else y - gy) - i      # cells before the gap, without gaps
        f = p / float(room)
        before = sum(g["w"][:i])
        after = before + g["w"][i] + g["w"][i + 1]
        least = max(0.04, 3.0 / room)
        f = max(before + least, min(after - least, f))
        g["w"][i], g["w"][i + 1] = f - before, after - f

    def move_sel(self, d):
        if not self.tree or self.sel not in getattr(self, "tiles", {}):
            return
        x, y, w, h = self.tiles[self.sel]
        cx, cy = x + w / 2.0, y + h / 2.0
        best = None
        for uid, (tx, ty, tw, th) in self.tiles.items():
            if uid == self.sel:
                continue
            ox, oy = tx + tw / 2.0, ty + th / 2.0
            dx, dy = ox - cx, oy - cy
            ok = {"left": tx + tw <= x, "right": tx >= x + w, "up": ty + th <= y, "down": ty >= y + h}[d]
            if ok:
                dist = abs(dx) + abs(dy) * 2 if d in ("left", "right") else abs(dy) * 2 + abs(dx)
                if best is None or dist < best[0]:
                    best = (dist, uid)
        if best:
            self.sel = best[1]
            self.scr.dirty = True

    def handle(self, k):
        if isinstance(k, tuple):
            return self.mouse(*k[1:])
        if self.menu:
            r = self.menu.key(k)
            if r and r[0] == "close":
                self.menu = None
            elif r:
                return self.run_action(r[1])
            self.scr.dirty = True
            return True
        if k in ("esc", "q"):
            self.result = ("cancel", None, [])
            return False
        if not self.tree:
            return True
        if k in ("left", "right", "up", "down"):
            self.move_sel(k)
        elif k in ("r", "|"):
            self.split("right")
        elif k in ("d", "-"):
            self.split("down")
        elif k == "x":
            self.close()
        elif k == "=":
            layout.equalize(self.tree)
        elif k == "s":
            x, y, w, h = self.tiles.get(self.sel, (SIDE, 8, 1, 1))
            self.show_menu(x + 2, y + 1)
        elif k.isdigit() and 1 <= int(k) <= len(layout.PRESETS):
            self.preset(layout.PRESETS[int(k) - 1][1])
        elif k == "enter":
            return self.apply()
        elif k == "t":
            return self.apply(new_tab=True)
        self.scr.dirty = True
        return True

    def loop(self):
        self.load()
        while True:
            if self.scr.dirty or (self.msg and time.time() - self.msg_at < 6):
                self.scr.dirty = False
                self.draw()
            k = self.scr.key(0.25)
            if k is not None and not self.handle(k):
                return self.result


def run(here=("dashboard",), owned_alt=False):
    """Show the arranger. Returns ("cancel", None, []) or ("done", what this pane should
    show now or None, [problems])."""
    with Screen(owned_alt) as scr:
        return Arranger(scr, here).loop()
