"""What zmx-ui knows about sessions: only zmx's public CLI and ps.

Status comes from zmx labels that shell/zmx.zsh sets from inside each session
(`zmx set . zmxui_st=run ...`): what ran last, whether it is still running, how it
ended. Labels live in zmx's memory and go with the session, so they need no files and
work the same on another Mac. Values may only use [A-Za-z0-9._-], so free text (the
command, a note) is stored as URL-safe base64.
"""
import base64
import os
import re
import shutil
import subprocess
import time

ZMX = shutil.which("zmx") or os.path.expanduser("~/.local/bin/zmx")


def run(args, timeout=3):
    """Run a helper (zmx, ssh, ps, osascript) away from the terminal: no stdin, and a
    session of its own, so it has no controlling tty. Otherwise ssh forwards whatever is
    typed to the other Mac, and a child can change the terminal's modes under the UI."""
    try:
        p = subprocess.run(args, capture_output=True, text=True, timeout=timeout,
                           stdin=subprocess.DEVNULL, start_new_session=True)
        return p.returncode, p.stdout, p.stderr
    except Exception as e:  # noqa: BLE001 - any failure just means "no data"
        return 1, "", str(e)


FIELD = re.compile(r"(\w+)=(.*?)(?=\s+\w+=|\s*$)")


LABEL = re.compile(r"([A-Za-z0-9_.-]+)=([A-Za-z0-9_.-]*)")
SEP = "\x1e"                  # between `zmx ls` and each session's `zmx get` in a snapshot


def parse_ls(text):
    text = text.strip()
    if not text or text.startswith("no sessions"):
        return [], text
    found = []
    for line in text.splitlines():
        f = dict(FIELD.findall(line.strip()))
        if "name" not in f:
            return None, text
        found.append(f)
    return found, text


def parse_snapshot(out):
    """`zmx ls`, then for each session SEP name and its `zmx get` (see machines.SNAPSHOT).
    Labels are read from both, whichever way zmx prints them."""
    parts = out.split(SEP)
    sess, raw = parse_ls(parts[0])
    if not sess:
        return sess, raw
    got = {}
    for part in parts[1:]:
        name, _, rest = part.partition("\n")
        got[name.strip()] = rest
    for s in sess:
        labels = {}
        for k, v in list(s.items()) + LABEL.findall(got.get(s["name"], "")):
            if k.startswith("zmxui_"):
                labels[k[6:]] = v.strip()
        s["labels"] = labels
    return sess, raw


def list_sessions():
    """(sessions, raw) for this Mac. sessions is None when `zmx ls` has a format we don't
    know."""
    from .machines import LOCAL
    sess, raw, _ = LOCAL.snapshot()
    return sess, raw


def to_clipboard(text):
    """The Mac's clipboard, directly: OSC 52 only works in terminals that allow it
    (Ghostty does; VS Code's terminal doesn't), pbcopy works in all of them."""
    try:
        subprocess.run(["pbcopy"], input=text.encode("utf-8"), timeout=3,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
    except (OSError, subprocess.SubprocessError):
        pass


def b64(text, limit=240):
    raw = text.encode("utf-8")[:limit]
    return base64.urlsafe_b64encode(raw).decode().rstrip("=")


def unb64(value):
    try:
        return base64.urlsafe_b64decode(value + "=" * (-len(value) % 4)).decode("utf-8", "replace")
    except (ValueError, TypeError):
        return ""


def note(s):
    return unb64(s.get("labels", {}).get("n", ""))


def lost(s):
    """zmx lists it, but can't reach it (its process died without cleaning up)."""
    return s.get("status") == "unreachable" or bool(s.get("err"))


def span(sec):
    sec = max(0, int(sec))
    if sec < 60:
        return "%ds" % sec
    m, h, d = sec // 60, sec // 3600, sec // 86400
    if d:
        return "%dd %dh" % (d, h % 24)
    if h:
        return "%dh %dm" % (h, m % 60)
    return "%dm" % m


def status(s, now=None):
    """What the session is doing, from its labels (or ps, for sessions started before the
    shell hooks): (kind, command, detail). kind is run, ok, fail, idle or lost."""
    if lost(s):
        return "lost", "", "unreachable"
    lb = s.get("labels", {})
    now = now or time.time()
    cmd = unb64(lb.get("c", ""))
    t = int(lb["t"]) if lb.get("t", "").isdigit() else 0
    if lb.get("st") == "run" and t:
        return "run", cmd, span(now - t)
    if lb.get("st") == "done" and t:
        code = lb.get("x", "0")
        ago = span(now - t) + " ago"
        if code not in ("0", ""):
            return "fail", cmd, "exit %s · %s" % (code, ago)
        return "ok", cmd, ago
    if s.get("running"):
        return "run", s["running"], ""
    return "idle", "", ""


def process_table():
    rc, out, _ = run(["ps", "-A", "-o", "pid=,ppid=,command="])
    kids, cmd = {}, {}
    for line in out.splitlines():
        parts = line.split(None, 2)
        if len(parts) < 3 or not parts[0].isdigit():
            continue
        pid, ppid = int(parts[0]), int(parts[1])
        kids.setdefault(ppid, []).append(pid)
        cmd[pid] = parts[2]
    return kids, cmd


SHELLS = {"zsh", "-zsh", "bash", "-bash", "sh", "-sh", "fish", "login"}


def running(pid, kids, cmd):
    """The newest non-shell process in the session, or ''."""
    best, stack = None, [pid]
    while stack:
        p = stack.pop()
        for c in kids.get(p, []):
            stack.append(c)
            line = cmd.get(c, "")
            name = os.path.basename(line.split()[0]) if line else ""
            if name and name not in SHELLS and "zmx" not in name:
                if best is None or c > best:
                    best = c
    if best is None:
        return ""
    words = cmd[best].split()
    words[0] = os.path.basename(words[0])
    return " ".join(words)


def with_running(sess):
    kids, cmd = process_table()
    for s in sess:
        pid = s.get("pid", "")
        s["running"] = running(int(pid), kids, cmd) if pid.isdigit() else ""
    return sess


def uptime(created):
    if not created or not created.isdigit():
        return ""
    t = int(created)
    if t > 9_999_999_999:
        t //= 1000
    s = max(0, int(time.time()) - t)
    d, h, m = s // 86400, s % 86400 // 3600, s % 3600 // 60
    return "%dd %dh" % (d, h) if d else "%dh %dm" % (h, m) if h else "%dm" % m


def short_dir(cwd):
    cwd = re.sub(r"^file://[^/]*", "", cwd or "")
    home = os.path.expanduser("~")
    if cwd == home or cwd.startswith(home + "/"):
        return "~" + cwd[len(home):]
    return cwd


def attached(s):
    return (s.get("clients") or "0") not in ("", "0")


ANSI = re.compile(r"\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-_]|[\x00-\x08\x0b-\x1f]")


def plain(out):
    lines = [ANSI.sub("", l.expandtabs()).rstrip() for l in out.splitlines()]
    while lines and not lines[-1]:
        lines.pop()
    return lines


def preview(name, machine=None):
    """The session's screen as plain lines."""
    from .machines import LOCAL
    m = machine or LOCAL
    rc, out, _ = m.zmx(["history", name, "--screen"], timeout=3)
    if rc != 0 or not out.strip():
        rc, out, _ = m.zmx(["history", name], timeout=3)
    return plain(out)


def preview_vt(name, machine=None):
    """The session's screen with its colours: the raw `--vt` output, or None."""
    from .machines import LOCAL
    m = machine or LOCAL
    rc, out, _ = m.zmx(["history", name, "--vt", "--screen"], timeout=3)
    return out if rc == 0 and out.strip() else None


def output(name, machine=None):
    """Everything the session has printed that zmx kept, as plain text."""
    from .machines import LOCAL
    rc, out, _ = (machine or LOCAL).zmx(["history", name], timeout=8)
    if rc != 0:
        return ""
    lines = [ANSI.sub("", l.expandtabs()).rstrip() for l in out.splitlines()]
    while lines and not lines[-1]:
        lines.pop()
    return "\n".join(lines)


def kill(names, machine=None):
    """Kill sessions; the one we are inside (if any) last, so the rest still happen."""
    from .machines import LOCAL
    return (machine or LOCAL).kill(names)


def set_note(name, text, machine=None):
    """Set (or with empty text, clear) a session's note. Returns an error or None."""
    from .machines import LOCAL
    value = b64(text.strip(), 300) if text.strip() else ""
    rc, _, err = (machine or LOCAL).zmx(["set", name, "zmxui_n=" + value])
    return None if rc == 0 else (err.strip() or "zmx set failed")


def status_parts(s, now=None):
    """The session's status as [(colour, text)], the same wherever it is shown."""
    from .look import ACCENT, DIM, DONE, ERR, FAILED, FAINT, OK, RUNNING, TEXT
    kind, cmd, detail = status(s, now)
    if kind == "lost":
        return [(FAINT, "unreachable · kill to clean up")]
    if kind == "idle":
        return [(FAINT, "idle")]
    glyph, colour, text = {"run": (RUNNING, ACCENT, TEXT), "ok": (DONE, OK, DIM),
                           "fail": (FAILED, ERR, DIM)}[kind]
    out = [(colour, glyph + " "), (text, cmd or "command")]
    if detail:
        out.append((FAINT, "   " + detail))
    return out
