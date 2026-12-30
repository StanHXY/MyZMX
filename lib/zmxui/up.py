"""`zmx up [file] [--tabs]` and `zmx down [file] [-y]`: the sessions a project needs.

A .zmx file (in the current folder unless you name one) lists one session per line: its
name, then optionally the command to start in it. Blank lines and # comments are fine.

    # .zmx
    web     npm run dev
    tests   npm test -- --watch
    agent   claude

`zmx up` starts every session that isn't running yet, in the file's folder, without
attaching to any (--tabs then opens each in a Ghostty tab). `zmx down` kills them.
Sessions start the way `zmx a` starts them (your login shell), with the command typed in,
so the session is still there to come back to when the command ends.
"""
import os
import re
import select
import signal
import sys
import time

from . import machines
from .data import ZMX, b64
from .ghostty import ghostty_open
from .look import BOLD, BRIGHT, DIM, FAINT, MARGIN, OK, RESET, TEXT, fg, pad, width

NAME = re.compile(r"[A-Za-z0-9._-]+")


def read(path):
    """[(name, command)] from a .zmx file, or raise ValueError with what is wrong."""
    out = []
    with open(path) as f:
        for n, line in enumerate(f, 1):
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            name, _, cmd = line.partition(" ")
            name, cmd = name.strip(), cmd.strip()
            if "\t" in name:
                name, _, more = name.partition("\t")
                cmd = (more + " " + cmd).strip()
            if not NAME.fullmatch(name):
                raise ValueError("line %d: %r isn't a session name (letters, digits, . _ -)" % (n, name))
            out.append((name, cmd))
    return out


def find_file(args):
    paths = [a for a in args if not a.startswith("-")]
    path = paths[0] if paths else ".zmx"
    if os.path.isdir(path):
        path = os.path.join(path, ".zmx")
    return os.path.abspath(path)


def start(name, cmd, cwd):
    """Create a session without staying attached: zmx attach in a pty of our own, type the
    command, then detach (Ctrl+\\). Returns an error or None."""
    import pty
    import struct
    import fcntl
    import termios
    pid, fd = pty.fork()
    if pid == 0:
        try:
            os.chdir(cwd)
            env = dict(os.environ)
            env.pop("ZMX_SESSION", None)
            env["ZMXUI_NO_AUTOSTART"] = "1"
            os.execvpe(ZMX, [ZMX, "attach", "--labels", "zmxui_up=" + b64(cwd, 180), name], env)
        finally:
            os._exit(127)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))

    def drain(seconds):
        end, got = time.time() + seconds, b""
        while time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.05)
            if r:
                try:
                    chunk = os.read(fd, 65536)
                except OSError:
                    return got, False
                if not chunk:
                    return got, False
                got += chunk
            elif got:
                return got, True                 # it printed something, then went quiet
        return got, True

    _, alive = drain(3)
    if alive and cmd:
        os.write(fd, cmd.encode() + b"\r")
        drain(0.5)
    if alive:
        os.write(fd, b"\x1c")                    # detach; the session keeps running
    for _ in range(30):
        done, _ = os.waitpid(pid, os.WNOHANG)
        if done:
            break
        time.sleep(0.1)
    else:
        # Still attached: end the client (the session runs in zmx's daemon, not in it).
        for sig in (signal.SIGHUP, signal.SIGTERM, signal.SIGKILL):
            try:
                os.kill(pid, sig)
            except OSError:
                break
            for _ in range(10):
                if os.waitpid(pid, os.WNOHANG)[0]:
                    break
                time.sleep(0.1)
            else:
                continue
            break
    os.close(fd)
    return None if alive else "zmx attach ended right away"


def line(dot, colour, name, w, text, tcol=DIM):
    return " " * MARGIN + fg(colour) + dot + RESET + "   " + fg(BRIGHT) + BOLD + pad(name, w) \
        + RESET + "   " + fg(tcol) + text + RESET


def up(args):
    path = find_file(args)
    try:
        todo = read(path)
    except (OSError, ValueError) as e:
        print(" " * MARGIN + fg(DIM) + "zmx up: %s" % (e if isinstance(e, ValueError) else
              "no .zmx here (%s)" % path) + RESET)
        return 1
    sess, _, _ = machines.LOCAL.snapshot()
    have = {s["name"] for s in (sess or [])}
    cwd = os.path.dirname(path)
    w = max(width(n) for n, _ in todo) if todo else 4
    started, failed = [], 0
    for name, cmd in todo:
        if name in have:
            print(line("●", FAINT, name, w, "already running"))
            continue
        err = start(name, cmd, cwd)
        if err:
            failed += 1
            print(line("×", FAINT, name, w, err))
        else:
            started.append(name)
            print(line("▸", OK, name, w, cmd or "a shell", TEXT))
    if "--tabs" in args:
        names = [n for n, _ in todo]
        ok, err = ghostty_open("tab", [machines.LOCAL.tab_command(n) for n in names])
        if not ok:
            print(" " * MARGIN + fg(DIM) + "couldn't open tabs: " + err[:80] + RESET)
    print(" " * MARGIN + fg(FAINT) + "%d started   ·   zmx to see them" % len(started) + RESET)
    return 1 if failed else 0


def down(args):
    path = find_file(args)
    try:
        todo = read(path)
    except (OSError, ValueError) as e:
        print(" " * MARGIN + fg(DIM) + "zmx down: %s" % (e if isinstance(e, ValueError) else
              "no .zmx here (%s)" % path) + RESET)
        return 1
    sess, _, _ = machines.LOCAL.snapshot()
    have = {s["name"] for s in (sess or [])}
    names = [n for n, _ in todo if n in have]
    if not names:
        print(" " * MARGIN + fg(DIM) + "none of them is running" + RESET)
        return 0
    if "-y" not in args and "--yes" not in args:
        sys.stdout.write(" " * MARGIN + "Kill %s ?  %s[y/N] %s" % (", ".join(names), fg(FAINT), RESET))
        sys.stdout.flush()
        if sys.stdin.readline().strip().lower() not in ("y", "yes"):
            print(" " * MARGIN + fg(DIM) + "Nothing killed." + RESET)
            return 1
    failed = machines.LOCAL.kill(names)
    print(" " * MARGIN + fg(DIM) + "Killed %d." % (len(names) - len(failed)) + RESET)
    return 1 if failed else 0
