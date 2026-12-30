"""`zmx ls`: the session list. `zmx ls -a` adds the other Macs in the hosts file."""
import os
import shutil
import threading

from . import machines
from .data import attached, lost, note, short_dir, status_parts, uptime, with_running
from .look import (ACCENT, BAR_BG, BOLD, BRIGHT, DIM, DOT_LOST, DOT_OFF, DOT_ON, FAINT, GAP,
                   MARGIN, OK, RESET, TEXT, bg, block, clip, clip_left, fg, hints, pad, rule,
                   width)


def header(W, sess):
    """The band at the top: the zmx block, then the attached / background counts."""
    blk, bw = block("zmx")
    left = "sessions"
    n_on = sum(1 for s in sess if attached(s))
    parts = [(OK, DOT_ON + " "), (DIM, "%d attached" % n_on), (DIM, "   "),
             (FAINT, DOT_OFF + " "), (DIM, "%d background" % (len(sess) - n_on))] if sess else []
    right_w = sum(width(t) for _, t in parts)
    gap = max(1, W - bw - 2 - width(left) - right_w - MARGIN)
    b = bg(BAR_BG)
    return (blk + b + "  " + fg(DIM) + left + " " * gap
            + "".join(fg(c) + t for c, t in parts) + " " * MARGIN + RESET)


def snapshots(every):
    """{machine name: (sessions, raw, error)}, the Macs asked at the same time."""
    found = {}

    def get(m):
        found[m.name] = m.snapshot()
    threads = [threading.Thread(target=get, args=(m,)) for m in every]
    for t in threads:
        t.start()
    for t in threads:
        t.join(12)
    return found


def styled(parts, w):
    """[(colour, text)] cut to w cells, then padded to w."""
    out, used = [], 0
    for i, (c, t) in enumerate(parts):
        if i >= 2 and used + width(t) > w:      # the detail goes whole or not at all
            break
        t = clip(t, w - used)
        out.append(fg(c) + t)
        used += width(t)
        if used >= w:
            break
    return "".join(out) + RESET + " " * max(0, w - used)


def main(args=()):
    every = machines.load() if ("-a" in args or "--all" in args) else [machines.LOCAL]
    snap = snapshots(every)
    local = snap.get(machines.LOCAL.name, ([], "", None))
    if local[0] is None and len(every) == 1:   # unknown format: show zmx's own output
        print(local[1])
        return 0
    if local[0]:
        with_running(local[0])
    sess = [s for m in every for s in (snap.get(m.name, ([], "", None))[0] or [])]
    cols = shutil.get_terminal_size((100, 24)).columns
    W = max(56, min(cols, 120))            # the card's width
    inner = W - 2 * MARGIN
    here = os.environ.get("ZMX_SESSION", "")
    m = " " * MARGIN
    out = [header(W, sess)]

    if not sess and len(every) == 1:
        out.append("")
        out.append(m + fg(DIM) + "No sessions yet." + RESET)
        out.append(rule(W))
        text, _ = hints([("zmx a <name>", "start one")])
        out.append(m + text)
        print("\n".join(out))
        return 0

    for s in sess:
        s["_up"], s["_dir"] = uptime(s.get("created", "")), short_dir(s.get("cwd", ""))
        s["_st"] = status_parts(s)

    # columns: dot | ID | STATUS | UPTIME (right-aligned) | DIRECTORY | NOTE | ‹ here
    def w_of(parts):
        return sum(width(t) for _, t in parts)
    nw = max(width("ID"), min(20, max([width(s["name"]) for s in sess] or [0])))
    sw = max(width("STATUS"), min(34, max([w_of(s["_st"]) for s in sess] or [0])))
    uw = max(width("UPTIME"), max([width(s["_up"]) for s in sess] or [0]))
    mark = "‹ here"
    fixed = 1 + GAP + nw + GAP + sw + GAP + uw + GAP
    rest = max(8, inner - fixed - (GAP + width(mark) if here else 0))
    notes = any(note(s) for s in sess)
    dw = min(rest, max([width(s["_dir"]) for s in sess] or [8])) if notes else rest
    dw = max(dw, width("DIRECTORY"))
    nt_w = max(0, rest - dw - GAP) if notes else 0
    g = " " * GAP

    out.append(m + " " + g + fg(FAINT) + pad("ID", nw) + g + pad("STATUS", sw) + g
               + pad("UPTIME", uw, right=True) + g + pad("DIRECTORY", dw)
               + (g + "NOTE" if nt_w else "") + RESET)
    out.append(rule(W))
    for mach in every:
        mine, _, err = snap.get(mach.name, ([], "", None))
        if len(every) > 1:
            info = err or "%d session%s" % (len(mine or []), "" if len(mine or []) == 1 else "s")
            out.append(m + fg(DIM) + BOLD + mach.name + RESET + g + fg(FAINT)
                       + clip(info, inner - width(mach.name) - GAP) + RESET)
            out.append(rule(W))
        for s in mine or []:
            if lost(s):
                dot = fg(FAINT) + DOT_LOST + RESET
            else:
                dot = (fg(OK) + DOT_ON if attached(s) else fg(FAINT) + DOT_OFF) + RESET
            line = (m + dot + g + fg(BRIGHT) + BOLD + pad(s["name"], nw) + RESET
                    + g + styled(s["_st"], sw)
                    + g + fg(TEXT) + pad(s["_up"], uw, right=True) + RESET
                    + g + fg(DIM) + pad(clip_left(s["_dir"], dw), dw) + RESET)
            if nt_w:
                line += g + fg(TEXT) + pad(clip(note(s), nt_w), nt_w) + RESET
            if s["name"] == here and mach.local:
                line += g + fg(ACCENT) + mark + RESET
            out.append(line.rstrip())
            out.append(rule(W))

    items = [("zmx a <name>", "attach"), ("zmx", "dashboard"), ("zmx note <name> <text>", "note"),
             ("zmx k <name>", "kill"), ("zmx ka", "kill all")]
    if len(machines.load()) > 1 and len(every) == 1:
        items.insert(2, ("zmx ls -a", "every Mac"))
    while items:
        text, n = hints(items)
        if n <= inner:
            break
        items.pop()
    out.append(m + text)
    print("\n".join(out))
    return 0
