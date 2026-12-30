"""Ghostty split layouts: read the tab's arrangement, change it, apply it.

Ghostty's AppleScript lists a tab's panes but not where they are, so the arrangement is
worked out: each pane's size comes from its tty (TIOCGWINSZ, as any program in it would
ask), and which pane is next to which from Ghostty itself, by asking each pane to focus
its neighbour on the left and above (goto_split) and seeing who got the focus. Sizes and
neighbours give every pane's place, and places give the tree. The focus is put back
where it was; the whole look takes one AppleScript run.

Sizes go the other way with resize_split, which moves "the nearest divider" by some
pixels. Which divider that is depends on how Ghostty nested its splits, which the
geometry doesn't say, so `settle` moves one, measures what actually moved, learns from
it and goes on until every divider is where the arranger put it.

The tree here is n-ary: {"k": "h"|"v", "kids": [...], "w": [weights]} ("h" = side by
side), and leaves {"k": "leaf", "uid", "pane" (Ghostty's id, None for a new pane),
"tty", "title", "cwd", "me" (the pane the arranger runs in), "what"}. "what" is what a
pane should show after applying: None (leave it), ("dashboard",), ("shell",) or
("session", machine name, session name).
"""
import fcntl
import os
import struct
import subprocess
import termios
import time

from . import ctl
from .data import run
from .ghostty import available, my_tty, why_not

US = "\x1f"
GAP = 1                 # cells between two panes' grids (divider and padding)

BRIDGE = r'''-- ZMXUI-BRIDGE: each argument is one step, fields split by ASCII 31
on splitText(s, d)
  set old to AppleScript's text item delimiters
  set AppleScript's text item delimiters to d
  set r to text items of s
  set AppleScript's text item delimiters to old
  return r
end splitText

on safe(v)
  try
    if v is missing value then return ""
    return v as text
  on error
    return ""
  end try
end safe

on termById(tid)
  tell application "Ghostty"
    repeat with t in terminals
      if (id of t) is tid then return contents of t
    end repeat
  end tell
  error "no pane " & tid
end termById

on lookup(u, uids, terms)
  repeat with i from 1 to count of uids
    if (item i of uids) is u then return item i of terms
  end repeat
  error "no pane " & u
end lookup

on config(input, quiet)
  tell application "Ghostty"
    set cfg to new surface configuration
    if input is not "" then set initial input of cfg to input & linefeed
    if quiet is "1" then set environment variables of cfg to {"ZMXUI_NO_AUTOSTART=1"}
  end tell
  return cfg
end config

on run argv
  set US to ASCII character 31
  set out to {}
  set uids to {}
  set terms to {}
  set theTab to missing value
  set wasFocused to missing value
  tell application "Ghostty"
    repeat with op in argv
      set f to my splitText(op as text, US)
      set k to item 1 of f
      if k is "tab" then
        repeat with w in windows
          repeat with tb in tabs of w
            repeat with t in terminals of tb
              if (tty of t) is (item 2 of f) then set theTab to contents of tb
            end repeat
          end repeat
        end repeat
        if theTab is missing value then error "couldn't find this pane in Ghostty"
        set wasFocused to focused terminal of theTab
        set end of out to "F" & US & (id of wasFocused)
        repeat with t in terminals of theTab
          set end of out to "T" & US & (id of t) & US & my safe(tty of t) & US & my safe(name of t) & US & my safe(working directory of t)
        end repeat
      else if k is "probe" then
        repeat with t in terminals of theTab
          repeat with d in {"left", "up"}
            focus t
            delay 0.03
            perform action ("goto_split:" & d) on t
            delay 0.03
            set end of out to "N" & US & (id of t) & US & d & US & (id of (focused terminal of theTab))
          end repeat
        end repeat
        if wasFocused is not missing value then focus wasFocused
      else if k is "bind" then
        set end of uids to item 2 of f
        set end of terms to my termById(item 3 of f)
      else if k is "split" then
        set src to my lookup(item 3 of f, uids, terms)
        set cfg to my config(item 5 of f, item 6 of f)
        set d to item 4 of f
        if d is "down" then
          set nt to split src direction down with configuration cfg
        else if d is "left" then
          set nt to split src direction left with configuration cfg
        else if d is "up" then
          set nt to split src direction up with configuration cfg
        else
          set nt to split src direction right with configuration cfg
        end if
        set end of uids to item 2 of f
        set end of terms to nt
      else if k is "newtab" then
        set cfg to my config(item 3 of f, item 4 of f)
        set nt to new tab in front window with configuration cfg
        try
          set t0 to focused terminal of nt
        on error
          set t0 to nt
        end try
        set end of uids to item 2 of f
        set end of terms to t0
      else if k is "close" then
        set t to my lookup(item 2 of f, uids, terms)
        repeat with i from 1 to count of uids
          if (item i of uids) is (item 2 of f) then set item i of uids to ""
        end repeat
        close t
      else if k is "act" then
        perform action (item 3 of f) on (my lookup(item 2 of f, uids, terms))
      else if k is "type" then
        set t to my lookup(item 2 of f, uids, terms)
        input text (item 3 of f) to t
        try
          send key "enter" to t
        on error
          input text return to t
        end try
      else if k is "focus" then
        focus (my lookup(item 2 of f, uids, terms))
      else if k is "report" then
        repeat with i from 1 to count of uids
          if (item i of uids) is not "" then
            set t to item i of terms
            set end of out to "R" & US & (item i of uids) & US & (id of t) & US & my safe(tty of t)
          end if
        end repeat
      end if
    end repeat
  end tell
  set AppleScript's text item delimiters to linefeed
  return out as text
end run
'''


class LayoutError(Exception):
    pass


def bridge(steps, timeout=20):
    """Run steps in Ghostty: [[field, ...]] -> output rows [[field, ...]]."""
    args = [US.join(str(x) for x in s) for s in steps]
    rc, out, err = run(["osascript", "-e", BRIDGE] + args, timeout=timeout)
    if rc != 0:
        e = err.strip().splitlines()[-1] if err.strip() else "osascript failed"
        if "-1743" in e or "not allowed" in e.lower():
            e = "Ghostty didn't allow it (System Settings › Privacy & Security › Automation)"
        raise LayoutError(e)
    return [line.split(US) for line in out.splitlines() if line]


def pane_size(tty):
    """(cols, rows, x pixels, y pixels) of the pane on `tty`, or None."""
    if not tty:
        return None
    fake = os.environ.get("ZMXUI_FAKE_TTY")          # tests: a folder of files holding sizes
    if fake:
        try:
            with open(os.path.join(fake, os.path.basename(tty))) as f:
                return tuple(int(v) for v in f.read().split()[:4])
        except (OSError, ValueError):
            return None
    try:
        fd = os.open(tty, os.O_RDONLY | os.O_NOCTTY | os.O_NONBLOCK)
    except OSError:
        return None
    try:
        r, c, xp, yp = struct.unpack("HHHH", fcntl.ioctl(fd, termios.TIOCGWINSZ, b"\0" * 8))
        return (c, r, xp, yp)
    except OSError:
        return None
    finally:
        os.close(fd)


# ----- the tree -----
def leaf(uid, **kw):
    d = {"k": "leaf", "uid": uid, "pane": None, "tty": "", "title": "", "cwd": "",
         "me": False, "what": None}
    d.update(kw)
    return d


def leaves(node):
    if node["k"] == "leaf":
        return [node]
    return [x for k in node["kids"] for x in leaves(k)]


def first_leaf(node):
    while node["k"] != "leaf":
        node = node["kids"][0]
    return node


def parent_of(root, target):
    if root["k"] == "leaf":
        return None
    for i, k in enumerate(root["kids"]):
        if k is target:
            return root, i
        hit = parent_of(k, target)
        if hit:
            return hit
    return None


def normalize(node):
    """No group of one, and no group inside a group of the same direction."""
    if node["k"] == "leaf":
        return node
    kids, w = [], []
    for k, wk in zip(node["kids"], node["w"]):
        k = normalize(k)
        if k["k"] == node["k"]:
            kids += k["kids"]
            w += [wk * x for x in k["w"]]
        else:
            kids.append(k)
            w.append(wk)
    if len(kids) == 1:
        return kids[0]
    total = sum(w) or 1.0
    node["kids"], node["w"] = kids, [x / total for x in w]
    return node


def split(root, target, direction, new):
    """Split leaf `target` towards direction (right, down, left, up) with leaf `new`,
    as Ghostty does. Returns the new root."""
    orient = "h" if direction in ("right", "left") else "v"
    after = direction in ("right", "down")
    hit = parent_of(root, target)
    if hit and hit[0]["k"] == orient:
        g, i = hit
        half = g["w"][i] / 2
        g["w"][i] = half
        j = i + 1 if after else i
        g["kids"].insert(j, new)
        g["w"].insert(j, half)
        return root
    group = {"k": orient, "kids": [target, new] if after else [new, target], "w": [0.5, 0.5]}
    if not hit:
        return group
    hit[0]["kids"][hit[1]] = group
    return root


def close(root, target):
    """Take leaf `target` out; its neighbours share its room. Returns the new root."""
    hit = parent_of(root, target)
    if not hit:
        return root
    g, i = hit
    w = g["w"].pop(i)
    g["kids"].pop(i)
    j = min(i, len(g["kids"]) - 1)
    g["w"][j] += w
    return normalize(root)


def equalize(node):
    if node["k"] != "leaf":
        node["w"] = [1.0 / len(node["kids"])] * len(node["kids"])
        for k in node["kids"]:
            equalize(k)


def shape(spec, counter):
    """A preset from a nested spec: "x" is a pane; ("h"|"v", [spec, ...], [weights])."""
    if spec == "x":
        counter[0] += 1
        return leaf("n%d" % counter[0], what=("dashboard",))
    kind, kids = spec[0], spec[1]
    w = spec[2] if len(spec) > 2 else [1.0 / len(kids)] * len(kids)
    return {"k": kind, "kids": [shape(k, counter) for k in kids], "w": list(w)}


PRESETS = [
    ("one", "x"),
    ("side by side", ("h", ["x", "x"])),
    ("stacked", ("v", ["x", "x"])),
    ("three columns", ("h", ["x", "x", "x"])),
    ("main + two", ("h", ["x", ("v", ["x", "x"])], [0.6, 0.4])),
    ("two by two", ("v", [("h", ["x", "x"]), ("h", ["x", "x"])])),
    ("main + bottom", ("v", ["x", "x"], [0.7, 0.3])),
    ("main + three", ("h", ["x", ("v", ["x", "x", "x"])], [0.6, 0.4])),
]


# ----- reading the tab -----
def read(me_tty=None):
    """The tab this pane is in: (tree, focused pane id)."""
    if not available():
        raise LayoutError(why_not())
    me_tty = me_tty or my_tty()
    rows = bridge([["tab", me_tty], ["probe"]])
    focused = next((r[1] for r in rows if r[0] == "F"), None)
    panes = {}
    for r in rows:
        if r[0] == "T" and len(r) >= 5:
            panes[r[1]] = leaf("p" + r[1], pane=r[1], tty=r[2], title=r[3], cwd=r[4],
                               me=(r[2] == me_tty))
    if not panes:
        raise LayoutError("Ghostty listed no panes")
    near = {"left": {}, "up": {}}
    for r in rows:
        if r[0] == "N" and len(r) >= 4 and r[3] != r[1] and r[3] in panes:
            near[r[2]][r[1]] = r[3]
    size = {}
    for pid, p in panes.items():
        s = pane_size(p["tty"])
        size[pid] = (s[0], s[1]) if s else (80, 24)
    pos = {}

    def place(pid, axis, depth=0):
        key = (pid, axis)
        if key in pos:
            return pos[key]
        other = near["left" if axis == 0 else "up"].get(pid)
        if other is None or depth > len(panes):
            v = 0
        else:
            v = place(other, axis, depth + 1) + size[other][axis] + GAP
        pos[key] = v
        return v

    rects = {pid: (place(pid, 0), place(pid, 1), size[pid][0], size[pid][1]) for pid in panes}
    tree = from_rects(list(panes), rects, panes)
    return normalize(tree), focused


def from_rects(ids, rects, panes):
    """Rectangles that tile a tab -> the tree of rows and columns that makes them."""
    if len(ids) == 1:
        return panes[ids[0]]
    for orient, axis in (("h", 0), ("v", 1)):
        slabs = cut(ids, rects, axis)
        if len(slabs) > 1:
            ext = [max(rects[i][axis] + rects[i][axis + 2] for i in s) - min(rects[i][axis] for i in s)
                   for s in slabs]
            total = float(sum(ext)) or 1.0
            return {"k": orient, "kids": [from_rects(s, rects, panes) for s in slabs],
                    "w": [e / total for e in ext]}
    # Nothing cuts cleanly (the neighbours didn't come through): show them in a row.
    return {"k": "h", "kids": [panes[i] for i in ids], "w": [1.0 / len(ids)] * len(ids)}


def cut(ids, rects, axis, tol=1):
    """Split ids into slabs along axis: groups no pane straddles."""
    order = sorted(ids, key=lambda i: (rects[i][axis], rects[i][1 - axis]))
    slabs, edge = [], None
    for i in order:
        start, end = rects[i][axis], rects[i][axis] + rects[i][axis + 2]
        if edge is None or start >= edge - tol:
            slabs.append([i])
            edge = end
        else:
            slabs[-1].append(i)
            edge = max(edge, end)
    return slabs


# ----- applying -----
def command_for(what, machines_by_name):
    """(initial input, quiet) for a new pane that should show `what`."""
    if what and what[0] == "session":
        m = machines_by_name.get(what[1])
        cmd = m.tab_command(what[2]) if m else "zmx a " + what[2]
        return cmd + "; exit", "1"
    if what and what[0] == "shell":
        return "", "1"
    return "zmx", "1"                                   # the dashboard


def idle_shell(tty):
    """True when what runs in the front of that terminal is just a shell."""
    try:
        out = subprocess.run(["ps", "-o", "pgid=,tpgid=,comm=", "-t", os.path.basename(tty)],
                             capture_output=True, text=True, timeout=3, stdin=subprocess.DEVNULL,
                             start_new_session=True).stdout
    except (OSError, subprocess.SubprocessError):
        return False
    front = []
    for line in out.splitlines():
        parts = line.split(None, 2)
        if len(parts) == 3 and parts[0] == parts[1]:
            front.append(os.path.basename(parts[2]).lstrip("-"))
    return bool(front) and all(c in ("zsh", "bash", "fish", "sh") for c in front)


def apply(root, ops, original, machines_by_name, new_tab=False, me_tty=None, progress=None):
    """Make the tab look like `root`.

    ops: what was done to the tree, in order: ("split", uid, direction, new uid) and
    ("close", uid). original: the leaves as they were read (their uid -> Ghostty id).
    With new_tab, the whole tree is built in a new tab instead, from its first pane.
    Returns a list of things that didn't work (empty when everything did)."""
    me_tty = me_tty or my_tty()
    say = progress or (lambda text: None)
    problems = []
    by_uid = {lf["uid"]: lf for lf in leaves(root)}
    steps = [["tab", me_tty]]
    if new_tab:
        first = first_leaf(root)
        inp, quiet = command_for(first["what"], machines_by_name)
        steps.append(["newtab", first["uid"], inp, quiet])
        ops = build_ops(root)
    else:
        for lf in original:
            steps.append(["bind", lf["uid"], lf["pane"]])
    for op in ops:
        if op[0] == "split":
            new = by_uid.get(op[3])
            inp, quiet = command_for(new["what"] if new else None, machines_by_name)
            steps.append(["split", op[3], op[1], op[2], inp, quiet])
        elif op[0] == "close":
            steps.append(["close", op[1]])
    steps.append(["report"])
    say("arranging the panes…")
    rows = bridge(steps)
    for r in rows:
        if r[0] == "R" and r[1] in by_uid:
            by_uid[r[1]]["pane"], by_uid[r[1]]["tty"] = r[2], r[3]
    # What existing panes show, when that changed: tell their zmx-ui, or type into a shell.
    if not new_tab:
        made = {op[3] for op in ops if op[0] == "split"}
        for lf in leaves(root):
            if lf["me"] or lf["uid"] in made or not lf["what"]:
                continue
            problem = show_in(lf, machines_by_name)
            if problem:
                problems.append(problem)
    say("sizing the panes…")
    stuck = settle(root)
    if stuck:
        problems.append("%d divider%s couldn't be moved there; drag %s in Ghostty"
                        % (stuck, "" if stuck == 1 else "s", "it" if stuck == 1 else "them"))
    return problems


def show_in(lf, machines_by_name):
    what = lf["what"]
    if what[0] == "session":
        msg = {"show": "session", "machine": what[1], "name": what[2]}
    else:
        msg = {"show": what[0]}
    took = ctl.send(lf["tty"], msg)
    if took:
        return None
    if took is None and idle_shell(lf["tty"]):
        if what[0] == "shell":
            return None
        inp, _ = command_for(what, machines_by_name)
        bridge([["bind", lf["uid"], lf["pane"]], ["type", lf["uid"], inp.replace("; exit", "")]])
        return None
    return "%s is busy, so it was left as it is" % (lf["title"] or "a pane")


def build_ops(node):
    """Splits that grow `node` out of its first pane, the outer rows and columns first."""
    ops = []

    def grow(n):
        if n["k"] == "leaf":
            return
        direction = "right" if n["k"] == "h" else "down"
        prev = first_leaf(n["kids"][0])
        for k in n["kids"][1:]:
            f = first_leaf(k)
            ops.append(("split", prev["uid"], direction, f["uid"]))
            prev = f
        for k in n["kids"]:
            grow(k)
    grow(node)
    return ops


# ----- sizes -----
def measure(root, wait=True):
    """uid -> (cols, rows, xpx, ypx), once the sizes stop changing."""
    def once():
        return {lf["uid"]: pane_size(lf["tty"]) or (0, 0, 0, 0) for lf in leaves(root)}
    now = once()
    end = time.time() + (0.8 if wait else 0)
    while wait and time.time() < end:
        time.sleep(0.07)
        again = once()
        if again == now:
            break
        now = again
    return now


def extent(node, axis, size):
    if node["k"] == "leaf":
        return size[node["uid"]][axis]
    ext = [extent(k, axis, size) for k in node["kids"]]
    if (node["k"] == "h") == (axis == 0):
        return sum(ext) + GAP * (len(ext) - 1)
    return max(ext)


def dividers(root, size):
    """[(key, orient, actual cells, target cells, group, index)] for every divider,
    outermost first. key = (id of the group, index)."""
    out, queue = [], [root]
    while queue:
        g = queue.pop(0)
        if g["k"] == "leaf":
            continue
        axis = 0 if g["k"] == "h" else 1
        ext = [extent(k, axis, size) for k in g["kids"]]
        free = sum(ext)
        cum_a, cum_t = 0, 0.0
        for i in range(len(g["kids"]) - 1):
            cum_a += ext[i]
            cum_t += g["w"][i]
            out.append(((id(g), i), g["k"], cum_a + GAP * i, free * cum_t + GAP * i, g, i))
        queue += g["kids"]
    return out


def direct(node, orient):
    """Leaves under node with no group of `orient` between them and node."""
    if node["k"] == "leaf":
        return [node]
    if node["k"] == orient:
        return []
    return [x for k in node["kids"] for x in direct(k, orient)]


def settle(root, budget=None):
    """Move Ghostty's dividers to where the tree says. Returns how many it couldn't."""
    size = measure(root)
    divs = dividers(root, size)
    budget = budget or 4 * len(divs) + 4
    learned, stuck = {}, set()               # uid -> (divider key, sign) or None
    while budget > 0:
        bad = [d for d in divs if abs(d[3] - d[2]) >= 1 and d[0] not in stuck]
        if not bad:
            break
        key, orient, actual, target, g, i = bad[0]
        cands = [u for u, v in learned.items() if v and v[0] == key]
        if not cands:
            pool = direct(g["kids"][i], orient) + direct(g["kids"][i + 1], orient)
            cands = [lf["uid"] for lf in pool if lf["uid"] not in learned]
        if not cands:
            stuck.add(key)
            continue
        u = cands[0]
        sign = learned[u][1] if learned.get(u) else 1
        err = target - actual
        s = size[u]
        ppc = (s[2] / s[0] if orient == "h" else s[3] / s[1]) if s[0] and s[1] and s[2] and s[3] else (
            8.0 if orient == "h" else 17.0)
        amount = max(1, int(round(abs(err) * ppc)))
        positive = (err > 0) == (sign > 0)
        direction = ("right" if positive else "left") if orient == "h" else ("down" if positive else "up")
        lf = next(x for x in leaves(root) if x["uid"] == u)
        try:
            bridge([["bind", u, lf["pane"]], ["act", u, "resize_split:%s,%d" % (direction, amount)]])
        except LayoutError:
            stuck.add(key)
            continue
        budget -= 1
        after = measure(root)
        new = dividers(root, after)
        moves = [(abs(b[2] - a[2]), b[2] - a[2], a[0]) for a, b in zip(divs, new) if a[1] == orient]
        best = max(moves, default=(0, 0, None))
        if best[0] < 0.5:
            learned[u] = None
        else:
            moved_pos = best[1] > 0
            asked_pos = direction in ("right", "down")
            learned[u] = (best[2], 1 if moved_pos == asked_pos else -1)
        size, divs = after, new
    return len(stuck)
