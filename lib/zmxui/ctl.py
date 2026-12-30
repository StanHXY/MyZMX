"""A word from the pane arranger to the zmx-ui running in another pane.

Every zmx-ui keeps a named pipe (FIFO) named after its terminal (the tty Ghostty reports
for the pane), so `arrange` can tell the zmx-ui in a pane to show something else: a
session, the dashboard, or nothing (back to the shell). One JSON line per message:

    {"show": "session", "machine": "studio", "name": "dev"}
    {"show": "dashboard"}      {"show": "shell"}

A pipe nobody reads can't be opened for writing, so `send` knows at once whether a
zmx-ui is there. The pipes live in a folder only this user can open, and go away with
the process.
"""
import json
import os
import tempfile
import threading

STOP = b"\x00stop"
DIR = os.path.join(tempfile.gettempdir(), "zmxui-ctl-%d" % os.getuid())


def path_for(tty):
    return os.path.join(DIR, os.path.basename(tty or "none"))


class Listener:
    """Calls `self.target(msg)` for each message; the view on screen sets the target."""

    def __init__(self, tty):
        self.path = path_for(tty)
        self.target = None
        self.fd = None
        try:
            os.makedirs(DIR, mode=0o700, exist_ok=True)
            os.chmod(DIR, 0o700)
            if os.path.exists(self.path):
                os.unlink(self.path)
            os.mkfifo(self.path, 0o600)
            # Read and write ends both here: reads block instead of seeing end-of-file
            # whenever a sender closes.
            self.fd = os.open(self.path, os.O_RDWR)
        except OSError:
            self.fd = None
            return
        threading.Thread(target=self.serve, daemon=True).start()

    def serve(self):
        buf, fd = b"", self.fd
        while True:
            try:
                data = os.read(fd, 4096)
            except OSError:
                return
            if not data:
                return
            buf += data
            while b"\n" in buf:
                line, buf = buf.split(b"\n", 1)
                if line == STOP:
                    os.close(fd)
                    return
                try:
                    msg = json.loads(line.decode("utf-8", "replace"))
                except ValueError:
                    continue
                if self.target and isinstance(msg, dict):
                    try:
                        self.target(msg)
                    except Exception:            # a bad message must not kill the pane
                        pass

    def close(self):
        """Stop listening. The reading thread closes the pipe itself: on macOS, close()
        on a descriptor another thread is blocked reading waits for that read, forever
        (that hung zmx-ui on quit, with the terminal already back in line mode)."""
        fd, self.fd = self.fd, None
        self.target = None
        if fd is not None:
            try:
                os.unlink(self.path)
            except OSError:
                pass
            try:
                os.write(fd, STOP + b"\n")
            except OSError:
                pass


def send(tty, msg):
    """True if a zmx-ui in that pane got the message; None if none is there."""
    try:
        fd = os.open(path_for(tty), os.O_WRONLY | os.O_NONBLOCK)
    except OSError:
        return None
    try:
        os.write(fd, (json.dumps(msg) + "\n").encode())
        return True
    except OSError:
        return None
    finally:
        os.close(fd)
