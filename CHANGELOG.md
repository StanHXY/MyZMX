# Changelog

## v1.3.0

- **`myzmx update`** gets the latest version, on any computer, whether MyZMX was cloned with git or
  downloaded as a ZIP. Running `install.sh` again only installs the version its folder came with, and
  now says so.

## v1.2.0

- **Drag the edge between the list and the preview** to make the list narrower or wider. The width is
  remembered.
- The preview shows more of programs that lay their screen out in the middle: the empty room on
  their left goes first, and if one is too high, it is shown from its top.
- The copy icon no longer touches the words after it in Ghostty.

## v1.1.1

- `install.sh` always downloads the finished program and never builds it, with or without Go. It
  gets the version that belongs to the folder, so a newer folder can't end up with an older program.
- Fixed: in a session on a Mac whose shell isn't zsh, `myzmx run` and `myzmx wait` didn't see that
  something was running, and `run` typed into it.

## v1.1.0

- **Rename a session**: `R`, its right-click menu, or `zmx rename build compile`. What runs in it
  isn't touched, and the old name goes on working.
- **Pin sessions** to the top of the dashboard, from any computer: `P`, the menu, or `zmx pin api`.
- `Cmd + Backspace` (`Ctrl + U`) empties what you are typing.

## v1.0.1

A calmer preview. Its title no longer has a background of its own: a rule parts it from the
session's screen, in line with the list beside it. The title is centred, and its text quieter.

## v1.0.0

The first release.

- **Dashboard**: every session on one screen, with what is running, done or failed, and a live
  preview of the one you point at.
- **Sessions** with a bar on top, scrollback, find, copy by dragging, and notes.
- **Other computers** over your own ssh: Macs, and Linux servers with nothing installed. Work
  goes on there when your computer sleeps or disconnects.
- **Pane arranger** for Ghostty's splits.
- **For coding agents and scripts**: `read`, `run`, `wait`, `send` and `ls --json`.
- **`.zmx` files** that start a project's sessions with `zmx up`.

To install, follow the [README](https://github.com/StanHXY/MyZMX#install). The files below are
what its installer downloads.
