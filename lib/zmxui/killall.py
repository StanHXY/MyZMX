"""`zmx ka`: kill every session, after asking."""
import sys

from .app import take_host
from .look import BOLD, BRIGHT, DIM, FAINT, MARGIN, RESET, fg


def main(args):
    machine, args = take_host(args)
    sess, raw, err = machine.snapshot()
    if err:
        print(" " * MARGIN + fg(DIM) + err + RESET)
        return 1
    if sess is None:
        print(raw)
        return 1
    names = [s["name"] for s in sess]
    m = " " * MARGIN
    if not names:
        print(m + fg(DIM) + "No sessions." + RESET)
        return 0
    if "-y" not in args and "--yes" not in args:
        listed = (fg(FAINT) + ", " + RESET).join(fg(BRIGHT) + BOLD + n + RESET for n in names)
        where = "" if machine.local else " on " + machine.name
        sys.stdout.write("%sKill %d session%s%s: %s ?  %s[y/N] %s" % (
            m, len(names), "" if len(names) == 1 else "s", where, listed, fg(FAINT), RESET))
        sys.stdout.flush()
        try:
            ans = sys.stdin.readline().strip().lower()
        except KeyboardInterrupt:
            print()
            return 130
        if ans not in ("y", "yes"):
            print(m + fg(DIM) + "Nothing killed." + RESET)
            return 1
    failed = machine.kill(names)
    done = len(names) - len(failed)
    print(m + fg(DIM) + "Killed %d session%s." % (done, "" if done == 1 else "s") + RESET)
    for n, err in failed:
        print(m + fg(FAINT) + "couldn't kill %s: %s" % (n, err) + RESET)
    return 1 if failed else 0
