"""Ghostty tabs, splits and panes through its AppleScript dictionary
(/Applications/Ghostty.app/Contents/Resources/Ghostty.sdef).

None of this exists outside Ghostty (VS Code's terminal, Terminal, iTerm): `available()`
says whether this is a Ghostty pane, and everything here refuses politely when it isn't,
rather than reaching into whatever Ghostty window happens to be in front.

The pane zmx-ui runs in is found by its tty, so actions land on this pane even when
another window is in front. Inside a session (no tty to match) they go to Ghostty's
front window. New tabs and splits type `zmx a <name>; exit`, so closing the
session's view closes the pane; ZMXUI_NO_AUTOSTART keeps them from opening the dashboard.
"""
import os
import sys

from .data import run

DIRECTIONS = ("right", "down", "left", "up")
# Pane actions: what the menu says -> Ghostty action string (ghostty +list-actions)
PANE_ACTIONS = {
    "focus left": "goto_split:left", "focus right": "goto_split:right",
    "focus up": "goto_split:up", "focus down": "goto_split:down",
    "equalize": "equalize_splits", "zoom": "toggle_split_zoom",
    "grow right": "resize_split:right,40", "grow left": "resize_split:left,40",
    "grow up": "resize_split:up,40", "grow down": "resize_split:down,40",
}

FIND_ME = '''
on findMe(ttyPath)
  tell application "Ghostty"
    if ttyPath is not "" then
      repeat with t in terminals
        if (tty of t) is ttyPath then return t
      end repeat
      error "this terminal isn't a Ghostty pane"
    end if
    return focused terminal of selected tab of front window
  end tell
end findMe
'''

NAMES = {"vscode": "VS Code's terminal", "Apple_Terminal": "Terminal", "iTerm.app": "iTerm",
         "WezTerm": "WezTerm", "tmux": "tmux", "zed": "Zed's terminal", "WarpTerminal": "Warp"}


def available():
    """True in a Ghostty pane (or a session started from one), where tabs and splits work."""
    return os.environ.get("TERM_PROGRAM") == "ghostty"


def why_not():
    t = os.environ.get("TERM_PROGRAM", "")
    return "tabs and splits need Ghostty; this is %s" % NAMES.get(t, t or "another terminal")


def me_arg():
    """What findMe gets: this pane's tty, or "" inside a session (its tty is zmx's)."""
    return "" if os.environ.get("ZMX_SESSION") else my_tty()


def osa(script, *args, timeout=8):
    return run(["osascript", "-e", script, *args], timeout=timeout)


def my_tty():
    for fd in (0, 1, 2):
        try:
            return os.ttyname(fd)
        except OSError:
            continue
    return ""


def ghostty_open(action, commands, direction="right"):
    """Open each command (a line typed into the new shell) in a new tab ('tab') or a
    split of this pane ('split', towards direction). Returns (ok, error)."""
    if not available():
        return False, why_not()
    if direction not in DIRECTIONS:
        direction = "right"
    script = FIND_ME + '''
on run argv
  set act to item 1 of argv
  set dir to item 2 of argv
  set cur to my findMe(item 3 of argv)
  tell application "Ghostty"
    repeat with i from 4 to count of argv
      set cfg to new surface configuration
      set initial input of cfg to (item i of argv) & "; exit" & linefeed
      set environment variables of cfg to {"ZMXUI_NO_AUTOSTART=1"}
      if act is "split" then
        if dir is "down" then
          set cur to split cur direction down with configuration cfg
        else if dir is "left" then
          set cur to split cur direction left with configuration cfg
        else if dir is "up" then
          set cur to split cur direction up with configuration cfg
        else
          set cur to split cur direction right with configuration cfg
        end if
      else
        new tab in front window with configuration cfg
      end if
    end repeat
  end tell
end run'''
    rc, _, err = osa(script, action, direction, me_arg(), *commands, timeout=10)
    return rc == 0, err.strip()


def split_shell(direction):
    """A plain shell in a new split of this pane."""
    if not available():
        return False, why_not()
    if direction not in DIRECTIONS:
        direction = "right"
    script = FIND_ME + '''
on run argv
  set cur to my findMe(item 2 of argv)
  tell application "Ghostty"
    set cfg to new surface configuration
    set environment variables of cfg to {"ZMXUI_NO_AUTOSTART=1"}
    set d to item 1 of argv
    if d is "down" then
      split cur direction down with configuration cfg
    else if d is "left" then
      split cur direction left with configuration cfg
    else if d is "up" then
      split cur direction up with configuration cfg
    else
      split cur direction right with configuration cfg
    end if
  end tell
end run'''
    rc, _, err = osa(script, direction, me_arg())
    return rc == 0, err.strip()


def pane(action):
    """One of PANE_ACTIONS, or "close", on this pane."""
    if not available():
        return False, why_not()
    if action == "close":
        body = "close cur"
    elif action in PANE_ACTIONS:
        body = 'perform action "%s" on cur' % PANE_ACTIONS[action]
    else:
        return False, "unknown pane action"
    script = FIND_ME + '''
on run argv
  set cur to my findMe(item 1 of argv)
  tell application "Ghostty"
    %s
  end tell
end run''' % body
    rc, _, err = osa(script, me_arg())
    return rc == 0, err.strip()


if __name__ == "__main__":          # python3 -m zmxui.ghostty <action>: try one by hand
    print(pane(sys.argv[1]) if len(sys.argv) > 1 else "actions: close, " + ", ".join(PANE_ACTIONS))
