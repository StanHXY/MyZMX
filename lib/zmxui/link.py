"""Talking to the zmx-ui that draws this session, from inside it.

`zmx` or `zmx a other` typed inside a session would otherwise start a second zmx-ui
inside the first. Instead, the inner command asks the outer one (the Host drawing the
session) to do it: leave this session for the dashboard, or for another session.

The message is a private OSC string, `ESC ] 7777 ; zmxui ; <request> BEL`. It travels
like any output: session -> zmx -> Host, which reads it in vt.Terminal. A `ping` is
answered on the session's input, so the inner command knows a Host is there; under a
plain `zmx attach` nobody answers, and the command does its usual thing.
"""
import os
import select
import termios
import time
import tty

OSC = "\x1b]7777;zmxui;%s\x07"
OK = b"zmxui;ok"


def ask_host(request, timeout=0.3):
    """Inside a session: ask the drawing zmx-ui for `request`. True if it is on it."""
    if not os.environ.get("ZMX_SESSION"):
        return False
    try:
        fd = os.open("/dev/tty", os.O_RDWR | os.O_NOCTTY)
    except OSError:
        return False
    try:
        old = termios.tcgetattr(fd)
    except termios.error:
        os.close(fd)
        return False
    try:
        tty.setraw(fd)
        os.write(fd, (OSC % "ping").encode())
        buf, end = b"", time.time() + timeout
        while OK not in buf and time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.02)
            if r:
                buf += os.read(fd, 256)
        if OK not in buf:
            return False
        os.write(fd, (OSC % request).encode())
        return True
    finally:
        termios.tcsetattr(fd, termios.TCSAFLUSH, old)
        os.close(fd)
