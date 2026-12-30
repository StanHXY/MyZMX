"""`zmx note <name|.> [text...]`: show, set or (with "") clear a session's note.

The note is a zmx label (zmxui_n), so it lives and dies with the session and shows in the
dashboard, the session bar and `zmx ls`. "." is the session you are in.
"""
import os

from .app import take_host
from .data import list_sessions, note, set_note
from .look import BOLD, BRIGHT, DIM, FAINT, MARGIN, RESET, TEXT, fg

USAGE = "usage: zmx note [--host <mac>] <name|.> [text...]   (\"\" clears it)"


def main(args):
    machine, args = take_host(args)
    m = " " * MARGIN
    if not args:
        print(USAGE)
        return 2
    name, words = args[0], args[1:]
    if name == ".":
        name = os.environ.get("ZMX_SESSION", "")
        if not name:
            print(m + fg(DIM) + "\".\" means this session, and this shell isn't in one." + RESET)
            return 1
    if not words:
        sess, _, err = machine.snapshot()
        s = next((x for x in (sess or []) if x["name"] == name), None)
        if s is None:
            print(m + fg(DIM) + (err or "no session called %s" % name) + RESET)
            return 1
        text = note(s)
        print(m + fg(BRIGHT) + BOLD + name + RESET + "   " +
              (fg(TEXT) + text if text else fg(FAINT) + "no note") + RESET)
        return 0
    text = " ".join(words)
    err = set_note(name, text, machine)
    if err:
        print(m + fg(DIM) + "couldn't set the note: " + err + RESET)
        return 1
    print(m + fg(FAINT) + ("note saved for " if text.strip() else "note cleared for ") + RESET
          + fg(BRIGHT) + BOLD + name + RESET)
    return 0
