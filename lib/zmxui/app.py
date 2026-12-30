"""One zmx-ui per window: the dashboard and the sessions take turns in it.

    dashboard --open--> session --☰ sessions / `zmx` inside--> dashboard
                        session --`zmx a other` inside-------> other session
                        session --Ctrl+\\ ---------------------> back where you came from
    dashboard / session --p, panes… › arrange--> the pane arranger --> back, or what it
                                                 put in this pane

Each run listens on ctl.py's socket for this pane, so the arranger in another pane can
tell it what to show.

The alternate screen is held for the whole run, so going from one view to the next
doesn't flash the shell underneath.
"""
import os
import subprocess
import sys

from . import arrange, ctl, dashboard, link, listing, machines, session
from .ghostty import my_tty
from .data import ZMX
from .look import BOLD, FAINT, MARGIN, RESET, TEXT, fg


def interactive():
    return sys.stdin.isatty() and sys.stdout.isatty()


def farewell(name, reason, machine=None):
    host = "" if machine is None or machine.local else "--host %s " % machine.name
    if reason == "ended":
        msg = fg(FAINT) + "○ " + name + " ended" + RESET
    else:
        msg = (fg(FAINT) + "○ " + RESET + fg(TEXT) + BOLD + name + RESET + fg(FAINT)
               + " keeps running   ·   " + RESET + fg(TEXT) + "zmx a " + host + name + RESET
               + fg(FAINT) + " to come back" + RESET)
    sys.stdout.write(" " * MARGIN + msg + "\r\n")
    sys.stdout.flush()


def machine_named(name):
    if not name or name == machines.LOCAL.name:
        return machines.LOCAL
    return machines.find(name) or machines.LOCAL


def run(view, name=None, args=None, machine=None):
    machine = machine or machines.LOCAL
    sys.stdout.write("\x1b[?1049h")
    sys.stdout.flush()
    from_dashboard = view == "dashboard"
    last, note = None, None
    back = None                                 # where the arranger returns to
    listener = ctl.Listener(my_tty())
    try:
        while True:
            if view == "panes":
                here = {"session": ("session", machine.name, name),
                        "dashboard": ("dashboard",)}.get(back, ("shell",))
                _, what, problems = arrange.run(here, owned_alt=True)
                note = "; ".join(problems) if problems else None
                if what and what[0] == "session":
                    machine, name = machine_named(what[1]), what[2]
                    args, view, from_dashboard = [name], "session", True
                elif what and what[0] == "shell":
                    break
                elif what or back == "dashboard":
                    view = "dashboard"
                elif back == "session":
                    view = "session"
                else:
                    break
                continue
            if view == "dashboard":
                action, target = dashboard.run(owned_alt=True, select_name=name, flash=note,
                                               listener=listener)
                note = None
                if action == "panes":
                    view, back = "panes", "dashboard"
                    continue
                if action != "attach":
                    last = None
                    break
                machine, name = target
                args, view, from_dashboard = [name], "session", True
                continue
            reason, target = session.Host(name, args, owned_alt=True, machine=machine,
                                          listener=listener, flash=note).run()
            note = None
            if reason == "dashboard":
                view = "dashboard"
            elif reason == "panes":
                view, back = "panes", "session"
            elif reason == "switch":
                name, args = target, [target]
            elif reason == "open":
                machine, name = target
                args = [name]
            elif reason == "quit":
                last = (name, "detached", machine)
                break
            elif from_dashboard:
                view = "dashboard"
                note = ("%s ended" if reason == "ended" else "%s keeps running in the background") % name
            else:
                last = (name, reason, machine)
                break
    finally:
        listener.close()
        sys.stdout.write("\x1b[0m\x1b[?25h\x1b[?1049l")
        sys.stdout.flush()
    if last:
        farewell(*last)
    return 0


def open_dashboard():
    if not interactive():
        return listing.main()
    if os.environ.get("ZMX_SESSION") and link.ask_host("dashboard"):
        return 0                       # the zmx-ui drawing this session takes us there
    return run("dashboard")


def panes():
    if not interactive():
        print("zmx panes needs a Ghostty window", file=sys.stderr)
        return 1
    if os.environ.get("ZMX_SESSION") and link.ask_host("panes"):
        return 0
    return run("panes")


def take_host(args):
    """`--host <name>` / `-H <name>` anywhere before the session name: (machine, rest)."""
    rest, machine = [], machines.LOCAL
    i = 0
    while i < len(args):
        a = args[i]
        if a.startswith("--host="):
            a, args = "--host", args[:i] + ["--host", a[7:]] + args[i + 1:]
        if a in ("--host", "-H") and i + 1 < len(args):
            m = machines.find(args[i + 1])
            if m is None:
                raise SystemExit("zmx-ui: no Mac called %r (add it in the dashboard: + add a Mac)"
                                 % args[i + 1])
            machine = m
            i += 2
            continue
        rest.append(a)
        i += 1
    return machine, rest


def attach(args):
    machine, args = take_host(args)
    name = session.session_name(args)
    if not machine.local:
        if os.environ.get("ZMX_SESSION") and name and link.ask_host("attach:" + name):
            return 0
        if not name or not interactive() or os.environ.get("ZMXUI_BAR") == "0":
            return subprocess.call(machine.attach_argv(args))
        return run("session", name, args, machine)
    if os.environ.get("ZMX_SESSION"):
        if name and link.ask_host("attach:" + name):
            return 0                   # switch sessions instead of nesting one in another
        return subprocess.call([ZMX, "attach", *args])
    if not name or not interactive() or os.environ.get("ZMXUI_BAR") == "0":
        return subprocess.call([ZMX, "attach", *args])
    return run("session", name, args)
