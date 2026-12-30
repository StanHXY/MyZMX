"""The Macs zmx-ui shows sessions from: this one, and the ones listed in the hosts file.

    ~/.config/zmx-ui/hosts        one Mac per line: a short name, then how ssh reaches it
                                  (an alias from ~/.ssh/config, or user@host)
        # name    ssh destination
        studio    stan@mac-studio.local

Nobody needs to write that file: the dashboard's "+ add a Mac" asks for an address,
checks it (probe), signs in once if the Mac wants a password (sign_in: ssh-copy-id), and
writes the line (add). Rename and remove are on the Mac's right-click menu.

Everything about another Mac goes through one ssh connection that stays open for ten
minutes (ControlMaster), so a refresh costs a round trip, not a login. The other Mac
needs zmx at ~/.local/bin/zmx (install.sh puts it there) and, for the session status,
zmx-ui's shell/zmx.zsh.
"""
import glob
import os
import re
import shlex
import subprocess
import sys

from .data import ZMX, parse_snapshot, run

HOSTS_FILE = os.path.expanduser(os.environ.get("ZMXUI_HOSTS", "~/.config/zmx-ui/hosts"))
SSH = os.environ.get("ZMXUI_SSH", "ssh")

# One round trip for everything the dashboard needs: `zmx ls`, then each session's labels.
SNAPSHOT = r'''
Z="${1:-$HOME/.local/bin/zmx}"; [ -x "$Z" ] || Z=zmx
"$Z" ls 2>&1
for n in $("$Z" ls 2>/dev/null | tr '\t' '\n' | sed -n 's/^ *name=//p'); do
  printf '\036%s\n' "$n"; "$Z" get "$n" 2>/dev/null
done
'''
REMOTE_ZMX = 'Z="$HOME/.local/bin/zmx"; [ -x "$Z" ] || Z=zmx; '


class Machine:
    def __init__(self, name, dest=None):
        self.name = name          # what the dashboard shows and `--host` takes
        self.dest = dest          # ssh destination; None for this Mac
        self.local = dest is None

    def __repr__(self):
        return "Machine(%r)" % self.name

    def ssh(self, tty=False, timeout=4):
        ctl = os.path.expanduser("~/.ssh") if os.path.isdir(os.path.expanduser("~/.ssh")) else "/tmp"
        return [SSH, "-o", "BatchMode=yes", "-o", "ConnectTimeout=%d" % timeout,
                "-o", "ControlMaster=auto", "-o", "ControlPath=%s/zmxui-%%C" % ctl,
                "-o", "ControlPersist=600", "-t" if tty else "-T", self.dest]

    def argv(self, args):
        """argv that runs `zmx <args>` on this machine."""
        if self.local:
            return [ZMX] + list(args)
        return self.ssh() + [REMOTE_ZMX + 'exec "$Z" ' + " ".join(shlex.quote(a) for a in args)]

    def zmx(self, args, timeout=5):
        return run(self.argv(args), timeout=timeout)

    def attach_argv(self, args):
        """argv for `zmx attach <args>` in a terminal (the session host's pty)."""
        if self.local:
            return [ZMX, "attach"] + list(args)
        return self.ssh(tty=True, timeout=8) + [
            REMOTE_ZMX + 'exec "$Z" attach ' + " ".join(shlex.quote(a) for a in args)]

    def snapshot(self, timeout=None):
        """(sessions, raw, error). sessions is None for an output format zmx-ui doesn't
        know; error is set when the machine couldn't be reached."""
        if self.local:
            rc, out, err = run(["/bin/sh", "-c", SNAPSHOT, "sh", ZMX], timeout=timeout or 4)
        else:
            rc, out, err = run(self.ssh() + ["sh -c %s" % shlex.quote(SNAPSHOT)],
                               timeout=timeout or 8)
            if rc == 255 or (rc != 0 and not out.strip()):
                return [], "", (err.strip().splitlines() or ["can't reach " + self.dest])[-1]
        sess, raw = parse_snapshot(out)
        for s in sess or []:
            s["machine"] = self
        return sess, raw, None

    def kill(self, names):
        here = os.environ.get("ZMX_SESSION", "") if self.local else ""
        names = [n for n in names if n != here] + [n for n in names if n == here]
        failed = []
        for n in names:
            rc, _, err = self.zmx(["kill", n], timeout=8)
            if rc != 0:                           # unreachable sessions need --force
                rc, _, err = self.zmx(["kill", n, "--force"], timeout=8)
            if rc != 0:
                failed.append((n, err.strip() or "failed"))
        return failed

    def tab_command(self, name):
        """What a new Ghostty tab types to open this machine's session."""
        host = "" if self.local else "--host %s " % shlex.quote(self.name)
        return "zmx a %s%s" % (host, shlex.quote(name))


LOCAL = Machine("this mac")


def load():
    """[this Mac] + the hosts file, in its order."""
    found = [LOCAL]
    try:
        with open(HOSTS_FILE) as f:
            for line in f:
                line = line.split("#", 1)[0].strip()
                if not line:
                    continue
                parts = line.split()
                name, dest = parts[0], (parts[1] if len(parts) > 1 else parts[0])
                if re.fullmatch(r"[A-Za-z0-9._-]+", name) and name != LOCAL.name:
                    found.append(Machine(name, dest))
    except OSError:
        pass
    return found


def find(name):
    return next((m for m in load() if m.name == name), None)


# ----- managing the hosts file (the dashboard's "+ add a Mac" and a Mac's menu) -----
NAME_OK = re.compile(r"[A-Za-z0-9._-]+")


def _lines():
    try:
        with open(HOSTS_FILE) as f:
            return f.read().splitlines()
    except OSError:
        return []


def _write(lines):
    os.makedirs(os.path.dirname(HOSTS_FILE), exist_ok=True)
    tmp = HOSTS_FILE + ".tmp"
    with open(tmp, "w") as f:
        f.write("\n".join(lines).rstrip("\n") + "\n")
    os.replace(tmp, HOSTS_FILE)


def _name_of(line):
    parts = line.split("#", 1)[0].split()
    return parts[0] if parts else None


def add(name, dest):
    lines = _lines()
    if not lines:
        lines = ["# Macs zmx-ui shows sessions from: a short name, then how ssh reaches it.",
                 "# The dashboard's \"+ add a Mac\" writes this file; editing it by hand is fine too."]
    _write(lines + ["%-12s %s" % (name, dest)])


def rename(old, new):
    out = []
    for line in _lines():
        if _name_of(line) == old:
            rest = line.split("#", 1)[0].split()[1:] or [old]
            line = "%-12s %s" % (new, " ".join(rest))
        out.append(line)
    _write(out)


def remove(name):
    _write([line for line in _lines() if _name_of(line) != name])


def check_name(name, taken):
    """None if `name` is a good new name for a Mac, else what's wrong with it."""
    if not name or not NAME_OK.fullmatch(name):
        return "use letters, digits and . _ - only"
    if name == LOCAL.name or name in taken:
        return "there's already a Mac called " + name
    return None


def suggestions():
    """Hosts named in ~/.ssh/config (and the files it includes), without wildcards."""
    found = []
    files = [os.path.expanduser("~/.ssh/config")] + sorted(glob.glob(os.path.expanduser("~/.ssh/config.d/*")))
    for path in files:
        try:
            with open(path, errors="ignore") as f:
                for line in f:
                    parts = line.split("#", 1)[0].split()
                    if len(parts) > 1 and parts[0].lower() == "host":
                        found += [h for h in parts[1:] if not re.search(r"[*?!]", h) and h not in found]
        except OSError:
            continue
    taken = {m.dest for m in load()}
    return [h for h in found if h not in taken]


def short_name(computer_name, dest):
    """A name for the dashboard: "Stan’s Mac Studio" -> "mac-studio"; else from the address."""
    n = re.sub(r"^.*?[’']s\s+", "", computer_name or "").strip()
    n = re.sub(r"[^A-Za-z0-9._-]+", "-", n).strip("-.").lower()
    if not n:
        host = dest.split("@")[-1].split(".")[0]
        n = re.sub(r"[^A-Za-z0-9._-]+", "-", host).strip("-").lower()
    return n[:24] or "mac"


PROBE = (REMOTE_ZMX + '[ -x "$Z" ] || command -v zmx >/dev/null 2>&1 && echo zmx=yes || echo zmx=no; '
         'scutil --get ComputerName 2>/dev/null || hostname -s')


def explain(err):
    """(what to say, what fixes it) for an ssh error line. The fix is "signin" or None."""
    e = (err or "").lower()
    if "permission denied" in e or "too many authentication" in e:
        return "wants a password", "signin"
    if "could not resolve" in e or "nodename nor servname" in e:
        return "can't find that address", None
    if "connection refused" in e:
        return "Remote Login is off there (System Settings › General › Sharing)", None
    if "timed out" in e or "no route" in e or "host is down" in e:
        return "no answer: asleep, or not on this network", None
    if "host key verification" in e or "remote host identification has changed" in e:
        return "its host key changed (see ~/.ssh/known_hosts)", None
    if "zmx" in e and "not found" in e:
        return "zmx isn't installed there", None
    return (err or "can't connect").strip()[:80], None


def probe(dest, timeout=6):
    """Try to reach a Mac: ("ok", computer name, zmx there?) or ("err", text, fix)."""
    m = Machine("probe", dest)
    argv = m.ssh(timeout=timeout)
    argv[1:1] = ["-o", "StrictHostKeyChecking=accept-new"]     # the first visit: trust it
    rc, out, err = run(argv + [PROBE], timeout=timeout + 4)
    if rc != 0:
        line = (err.strip().splitlines() or ["can't connect"])[-1]
        text, fix = explain(line)
        return ("err", text, fix)
    lines = out.strip().splitlines()
    has_zmx = bool(lines) and lines[0].strip() == "zmx=yes"
    return ("ok", lines[-1].strip() if len(lines) > 1 else "", has_zmx)


def public_key():
    for k in ("id_ed25519", "id_ecdsa", "id_rsa"):
        p = os.path.expanduser("~/.ssh/%s.pub" % k)
        if os.path.exists(p) and os.path.exists(p[:-4]):
            return p
    return None


def sign_in(dest):
    """Put this Mac's ssh key on `dest`, so zmx-ui can connect without a password from
    now on. Runs in the terminal (ssh-copy-id asks for that Mac's password). Makes a key
    first if this Mac has none. Returns True if it worked."""
    out = sys.stdout
    key = public_key()
    if key is None:
        out.write("  This Mac has no ssh key yet; making one (~/.ssh/id_ed25519).\r\n\r\n")
        out.flush()
        os.makedirs(os.path.expanduser("~/.ssh"), mode=0o700, exist_ok=True)
        if subprocess.call(["ssh-keygen", "-q", "-t", "ed25519", "-N", "",
                            "-f", os.path.expanduser("~/.ssh/id_ed25519")]) != 0:
            return False
        key = public_key()
    copy = os.environ.get("ZMXUI_SSH_COPY_ID", "ssh-copy-id")
    rc = subprocess.call([copy, "-i", key, "-o", "StrictHostKeyChecking=accept-new", dest])
    return rc == 0
