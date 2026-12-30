# zmx-ui

A small, quiet layer on top of [zmx](https://zmx.sh) for zsh + Ghostty on macOS.

zmx keeps terminal sessions running after you close the window: a build, a long test
run, an agent. You come back later and the screen is as you left it. zmx-ui adds a
dashboard and visual cues on top. It does **not** modify zmx: it only calls zmx's
public commands, so zmx can be updated freely.

## Install

```bash
cd ~/Documents/MyProjects/zmx-ui
./install.sh            # install or update; safe to re-run
./install.sh --check    # show what is installed
./install.sh --uninstall
```

`install.sh` does three things:

1. Downloads the official zmx release from zmx.sh, verifies its SHA-256, and puts it at `~/.local/bin/zmx`.
2. Links `~/.config/zmx/zmx.zsh` to `shell/zmx.zsh` in this folder.
3. Adds one `source` line to `~/.zshrc`.

Open a new terminal window afterwards.

## Use

| Do | How |
|---|---|
| Open the dashboard | `zmx` |
| Start or enter a session | `zmx a <name>` |
| Leave it running | close the window, or `Ctrl + \` |
| List sessions | `zmx ls` |
| End a session | `zmx k <name>` |
| End every session | `zmx ka` (or `zmx k --all`); asks first |
| Give a session a note | `zmx note <name> <text>` (`.` is the session you're in; `""` clears it) |
| Start a project's sessions | `zmx up` (reads `.zmx`, see below); `zmx down` ends them |
| Every Mac's sessions | `zmx ls -a` |

zmx has no kill-all of its own; `zmx ka` is zmx-ui's. A session's ID is its name: give it
to an agent and it can read the session with `zmx history <id>` or `zmx tail <id>`.

`zmx` and `zmx a <other>` never nest. Run inside a session, they switch the current
window to the dashboard or to the other session instead of opening zmx-ui inside zmx-ui.

All other zmx commands (`zmx help`) work as usual.

### Status and notifications

Inside a session, every command you run is recorded as zmx labels (no files, gone with
the session): what runs, since when, and how it ended. The dashboard, the session bar
and `zmx ls` show it the same way:

| Shows | Means |
|---|---|
| `▸ make test   12m` | running for 12 minutes |
| `✓ make test   3m ago` | ended fine |
| `✗ make test   exit 1 · 3m ago` | failed (the only red in zmx-ui) |
| `idle` | nothing run yet (or the session started before zmx-ui) |
| `×` … `unreachable` | zmx lists it but can't reach it; `x` cleans it up |

When a command that ran 30 seconds or more ends, you get a notification: through
Ghostty if the session is open somewhere, else from macOS. For sessions on another Mac,
the dashboard notifies you here while it is open. `ZMXUI_NOTIFY_AFTER=60` changes the
threshold, `ZMXUI_NOTIFY=0` turns it off.

### Other Macs

Click `+ add a Mac` under the dashboard's list (or press `m`) and type its address:
`mac-studio.local`, `stan@10.0.1.5`, or an alias from `~/.ssh/config` (those are offered
as a list). zmx-ui connects to check it; if that Mac wants a password, it offers to sign
in once: `ssh-copy-id` puts this Mac's key there (making a key first if there is none)
and asks for that Mac's password, the only time it does. Then you give it a short name.
The Mac needs Remote Login on (System Settings › General › Sharing).

Right-click a Mac's name in the list to rename it, sign in again, copy its address or
remove it. Behind this is `~/.config/zmx-ui/hosts` (a name and an ssh destination per
line), which you can also edit by hand.

The dashboard then groups sessions by Mac, and everything works the same for the other
Mac's sessions: open, preview, notes, kill, tabs, splits. From the shell:
`zmx a --host studio <name>`, `zmx ls -a`, `zmx ka --host studio`. One ssh connection is
reused for ten minutes, so refreshing costs a round trip, not a login. The other Mac needs
this repo installed too (`./install.sh`).

### Arranging panes

`p` in the dashboard (or right-click a session › panes… › arrange panes…, or `zmx panes`)
shows this Ghostty tab's splits as a picture: every pane where it is, at its real size,
including ones you made with Ghostty's own keys.

- Drag a gap between two panes to resize them (it shows how they share the room).
- Right-click a pane to split it right / down / left / up, choose what it shows, or close it.
- Drag a session (or the dashboard, or a plain shell) from the left column onto a pane.
- Click one of the layouts at the top to start from it (`1`–`8` too).
- `Enter` makes the tab look like the picture; `t` builds it in a new tab instead; `Esc` changes nothing.

Panes that run zmx-ui switch to what you gave them; a pane at a shell prompt gets the
command typed in; a pane busy with something else is left as it is.

### Opening Ghostty into the dashboard

Every new Ghostty window, tab and split opens the dashboard; quitting it (`q`) leaves you
at a normal prompt, and picking a session opens it right there. Set `ZMXUI_AUTOSTART` in
`~/.zshrc` before the zmx-ui line to change that: `first` (only the first window after
Ghostty starts) or `off`. Tabs and splits that zmx-ui opens itself go straight to their
session.

### A project's sessions: `.zmx`

```
# .zmx: one session per line, then the command to start in it (optional)
web     npm run dev
tests   npm test -- --watch
agent   claude
```

`zmx up` starts every one that isn't running yet, in the file's folder, without
attaching (`zmx up --tabs` then opens each in a Ghostty tab). Each starts as `zmx a`
would, with the command typed in, so the session stays when the command ends.
`zmx down` kills them (asks first).

### Dashboard keys

| Key | Action |
|---|---|
| `↑` `↓` | select a session |
| `Enter` | open it here (when you detach, you're back in the dashboard). Inside a session it opens a new tab instead |
| `/` | find: filter by name, note, command, directory or Mac as you type; `Enter` keeps the filter, `Esc` clears it |
| `e` | edit the selected session's note |
| `t` | open it in a new Ghostty tab |
| `s` | open it in a split: right, down, left or up |
| `p` | arrange this tab's panes (see Arranging panes) |
| `a` | open every background session, each in its own tab |
| `n` | new session |
| `m` | add another Mac |
| `x` | kill the selected session (asks first) |
| `X` | kill every session on the selected session's Mac (type `yes`) |
| `r` | refresh |
| `q` | quit |

The mouse works too: pointing at a session selects it, a click opens it, the wheel moves
through the list, and every key in the bottom bar can be clicked. `⧉ <id>` under each
session copies its ID.

Right-click a session for a menu: open (here, in a new tab, in a split), edit its note,
copy its ID, copy its screen, copy all its output (handy for pasting into an agent),
kill. Right-click a Mac's name to rename, sign in or remove it. Right-click anywhere else
for new session, open all in tabs, find, add a Mac, arrange panes, refresh and kill all.

The right side is a live preview of the selected session's screen, in its own colours. In a narrow window
the preview goes away and the list takes the whole width; the bars drop their least
useful parts first (the session bar keeps `☰ sessions` longest). Each row shows how
long the session has run and what is running in it now.

### Inside a session

`zmx a <name>` shows the session under a bar pinned to the top row: the session name,
its directory, what is running and how long it has been up. zmx-ui draws the session
itself (the way tmux does), so the bar never scrolls away and goes away when you leave.

| Do | How |
|---|---|
| Scroll back | wheel or trackpad. The bar shows how far up you are; `q`, `Esc` or any typing returns |
| Scroll by page | `PgUp` / `PgDn` while scrolled back (`g` top, `G` bottom) |
| Copy | drag to select; it is copied when you let go |
| Ghostty's own selection | hold `Shift` while dragging |
| Leave, keep it running | `Ctrl + \` or close the window |
| Copy the session ID | click `⧉ copy id` in the bar |
| Go to the dashboard | click `☰ sessions` in the bar, or run `zmx` |
| Find in the scrollback | right-click › find…, or `/` while scrolled back. Matches are highlighted; `↑` `↓` (or `n` `N`) move between them, `Enter` keeps them, `Esc` returns |
| Note | right-click › edit note… |
| Ghostty splits | right-click › panes…: arrange panes… (the picture above), split right / down / left / up (a plain shell, a new session or one of the others), move to the pane on any side, equal sizes, zoom, close this pane |
| More | right-click: copy, paste, copy ID / screen / all output, scroll to top, all sessions, detach |

Programs that use the mouse themselves (vim with `mouse=a`, htop) still get it, right
clicks included; right-click the bar for the menu there. In
full-screen programs that don't (less, man), the wheel scrolls them as usual.

This works the same over SSH. Set `ZMXUI_BAR=0` for plain `zmx attach`.

### Look

One accent colour (blue) for labels, selection and what is running, green for
"attached" and "ended fine", red only for a failed command, one grey scale for everything
else. Labels are solid square blocks; the top and bottom bars are full-width
bands. No boxes: sections are separated by thin full-width rules, columns are aligned, and
numbers are right-aligned.

## Files

| Path | What |
|---|---|
| `install.sh` | installer / updater / checker (bash 3.2, macOS default) |
| `shell/zmx.zsh` | zsh layer: routes `zmx`, `ls`, `a`, `ka`, `note`, `up`, `down` to `bin/zmx-ui`; inside a session records status and notifies; outside, opens Ghostty into the dashboard |
| `bin/zmx-ui` | entry point: dashboard, `ls`, `attach`, `kill-all`, `note`, `up`, `down` |
| `lib/zmxui/` | the code: `look.py` (palette, spacing), `data.py` (parsing, status, notes), `machines.py` (this Mac and the others, over ssh), `listing.py`, `dashboard.py`, `session.py` (attach host and bar), `vt.py` (screen model), `app.py` (switches between dashboard and sessions in one window), `menu.py` (right-click menu), `ghostty.py` (tabs, splits, panes), `layout.py` (reads and applies a tab's splits), `arrange.py` (the pane arranger), `ctl.py` (the arranger telling another pane's zmx-ui what to show), `link.py` (talks to the host from inside a session), `killall.py`, `note.py`, `up.py` |
| `DESIGN.md` | MyZMX's design record: purpose, the owner's preferences, visual language, references |
| `AGENTS.md` | notes for AI agents working on this project |

## Updating zmx

Change `ZMX_VERSION` at the top of `install.sh` (or run `ZMX_VERSION=1.1.0 ./install.sh`).
If a new zmx changes the format of `zmx ls`, zmx-ui shows zmx's raw output instead of
breaking. Then adjust `list_sessions` in `lib/zmxui/data.py`.

## Notes

- Other terminals (VS Code's, Terminal, iTerm) get the dashboard, sessions, the bar,
  notes, find and other Macs too. What belongs to Ghostty (tabs, splits, arranging
  panes) is greyed out there, and only Ghostty opens into the dashboard by itself.
  Copying goes straight to the Mac's clipboard as well, since not every terminal lets a
  program set it.
- A terminal started from inside a session isn't in it: an app you launched from a
  session (`code .`) inherits `$ZMX_SESSION`, and zmx-ui ignores it there, so `zmx a`
  works and that terminal's commands don't show up as the session's status.

- Sessions live until the Mac shuts down, restarts or logs out. Sleep pauses them; it
  doesn't end them. For an always-on setup, run sessions on a Mac that never sleeps and
  add it in the dashboard (see Other Macs).
