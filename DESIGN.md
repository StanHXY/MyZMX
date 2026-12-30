# MyZMX: design, preferences and references

MyZMX is the working name of this project (the code is `zmx-ui`): a refined, consistent
interface over [zmx](https://zmx.sh) sessions in Ghostty on macOS. zmx keeps the
sessions alive; MyZMX is how you see them, move between them and arrange them.

This file is the design record: what MyZMX is for, the choices its owner made (and the
ones they turned down), the bigger design decisions with what they achieve and where they
stop, the visual language, and where the ideas come from. Read it
before changing how anything looks or behaves. `README.md` says how to use it;
`AGENTS.md` says how it is built.

## What it is for

- **Sessions that outlive the window.** Builds, test runs and coding agents keep running
  when the laptop lid closes or the window goes. The always-on machine is a Mac Studio at
  the office; the laptop is a window onto it.
- **Knowing without looking.** Which sessions are running something, which finished,
  which failed, and where, should be visible from one screen, and a long command
  finishing should tap you on the shoulder.
- **Working with agents.** A session's ID (its name) is easy to copy and paste to an
  agent ("the build is in `build`"), and so are its screen and its whole output.
- **A GUI in the terminal.** The owner prefers pointing and clicking to remembering
  commands. Every action has a mouse path (hover, click, right-click menu); keys are the
  fast path, not the only one.

## Preferences

Decisions the owner made while MyZMX was built. Each one came from looking at a real
screen, so treat them as requirements, not suggestions.

### Tools

- **zmx, unmodified.** The upstream release binary, used only through its public CLI, so
  updates are safe.
- **No tmux, no Zellij.** Zellij's look (boxed panes, pill tabs, busy status bar) was
  judged ugly; tmux was ruled out from the start.
- **No rex.** It isn't allowed at work.
- **Ghostty does the windows.** Tabs and splits are Ghostty's own, driven by MyZMX through
  Ghostty's AppleScript. MyZMX does not draw panes of its own.

### Look

- **Refined but consistent** ("高级但统一"): one visual language across the dashboard,
  `zmx ls` and the session bar.
- **No per-session colours or tints.** Entering a session must not change the window's
  colours.
- **No decorative icons.** The ◆ session icon was rejected. Glyphs carry meaning (status,
  copy, sessions) or they don't appear.
- **No rounded pills.** "Too timid." Labels are solid square blocks, flush left.
- **Long, full-width rules** separate sessions. No boxes around anything.
- **Exact alignment.** Columns line up by display width (CJK text included), numbers are
  right-aligned, and alignment is checked by rendering, never by eye.
- **The selected row fills its space.** The highlight runs from rule to rule (half-blocks
  carry it into the rule rows), the same height as the row looks.
- **Headers are quieter than content.** In the preview, the session name is dim and the
  screen under it is bright. Home (`~`) says nothing and is left out.
- **Every width works.** A narrow window drops the preview, then the least useful parts
  of each bar, in a fixed order. Nothing overlaps.

### Behaviour

- **The session bar is real UI.** It is pinned to the top row whatever you scroll, and it
  is gone when you leave. A bar faked with a Ghostty split, a prompt prefix or scroll
  regions was tried and turned down: "do it the UI way, no shortcuts."
- **Never nest.** `zmx` or `zmx a other` inside a session switches the window to the
  dashboard or the other session; MyZMX never runs inside itself.
- **Ctrl+\ goes back where you came from**: the shell if you came from the shell, the
  dashboard if you came from there.
- **Mouse first.** Hover highlights, click enters, right-click opens a menu wherever there
  is something to do, the footer's keys are buttons. Programs that want the mouse
  (vim, htop) still get it.
- **Kill all exists**, with a confirmation. zmx doesn't have one.
- **Every new Ghostty window and tab opens into the dashboard** (splits too). Quitting
  it leaves a normal prompt; tabs and splits MyZMX opens go straight to their session.
- **Visual over textual configuration** where it can be done. Other Macs are added from
  the dashboard (an address, a one-time sign-in, a name), not by writing the hosts file;
  not by Bonjour discovery either, which was proposed and turned down ("just let me
  configure the host in the GUI"). Ghostty's splits are arranged on a picture of the tab.
- **The arranger edits what is there.** It opens on the tab as it really is, panes made
  with Ghostty's own keys included, at their real sizes, and sizes are free (any ratio,
  not just equal splits). Both were asked for after a first design could only build new,
  equal layouts. It must stay light: no daemon, no saved state; it reads the tab each
  time.

## Visual language

### Palette

One accent, one green, one red, and a grey scale. Defined once, in `lib/zmxui/look.py`.

| Name | Hex | Used for |
|---|---|---|
| `TEXT` | `#d7dae0` | body text |
| `BRIGHT` | `#f4f5f7` | names, what is under the mouse |
| `DIM` | `#8b8f98` | secondary text, headers |
| `FAINT` | `#5c626d` | hints, idle, IDs |
| `LINE` | `#30353d` | rules and dividers |
| `ACCENT` | `#7aa2f7` | the `zmx` block, key letters, running, the current search match |
| `OK` | `#7ee0a0` | attached, ended fine |
| `ERR` | `#e5737d` | a failed command, and nothing else |
| `INK` | `#111416` | text on the accent (Ghostty's background) |
| `SEL` | `#1b2027` | the selected row |
| `BAR_BG` | `#191d22` | top and bottom bands |
| `HOVER` | `#2a3038` | a button under the mouse |
| `MENU` / `MENU_HOVER` / `MENU_LINE` | `#262b33` / `#353c47` / `#3a414c` | right-click menus |

Ghostty's theme is Abernathy (background `#111416`, 85% opacity, blur). Cells with a
background colour are drawn opaque, so bands and menus read as solid surfaces over the
translucent window.

### Glyphs

| Glyph | Meaning |
|---|---|
| `●` / `○` / `×` | attached / in the background / unreachable |
| `▸` / `✓` / `✗` | running / ended fine / failed |
| `⧉` | copy (the session ID) |
| `☰` | all sessions (the dashboard) |
| `─` `│` `┤` | rules and the list/preview divider |
| `▄` `▀` | half-blocks that carry the selected row's background into the rule rows |

### Spacing

- `MARGIN` = 2 cells at the left and right edges.
- `GAP` = 3 cells between columns and between bar items.
- `  •  ` between footer hints; `   ·   ` between items in the session bar.

### Components

- **Block**: the one strong element per screen. A solid accent rectangle with two cells
  of padding (`  zmx  `, `  ● build  `), flush with the left edge.
- **Band**: a full-width `BAR_BG` row: the dashboard's header and footer, the session bar.
- **Rule**: a full-width `─` line between sessions, never a box.
- **Row card**: a session in the list: dot, name, note, uptime on the first line; status
  and `⧉ id` on the second; a rule under it. Selected: `SEL` from rule to rule.
- **Group header**: a Mac's name (dim, bold) and its session count, when there is more
  than one Mac.
- **Status line**: the same everywhere: glyph, command, detail (`▸ make test   12m`).
- **Buttons**: text with a cell of padding; `HOVER` background under the mouse.
- **Menu**: a square `MENU` panel with a row of padding above and below, items with their
  key on the right in `FAINT`, thin dividers. Chained menus open where the last one was.
- **Prompt**: a line typed into the footer or the session bar: accent label, bright text,
  a thin cursor `▏`, the keys to finish on the right; a faint example when it is empty.
- **Quiet button**: `+  add a Mac` under the list, `FAINT` until the mouse is on it.
- **Tiles** (the arranger): each pane a flat `BAR_BG` rectangle, the selected one `MENU`
  with an accent `▎` down its left edge; the gaps between tiles are the dividers, drawn
  `┃`/`━` in accent with the split ratio (`40 : 60`) only while pointed at or dragged.
  Layout thumbnails are 8×3 half-block pictures in `FAINT`, accent under the mouse.

## Interaction model

| Where | Mouse | Keys |
|---|---|---|
| Dashboard | hover selects, click opens, wheel moves, right-click menu (a session, a Mac's name, elsewhere), footer keys are buttons, `⧉` copies the ID, `+ add a Mac` | `⏎` `/` `e` `t` `s` `p` `n` `m` `x` `X` `q` |
| Pane arranger | click a layout, drag a gap, drag a session onto a pane, right-click a pane | arrows, `r` `d` split, `x` close, `=` equal, `1`–`8` layouts, `⏎` apply, `t` new tab, `Esc` |
| Session | wheel scrolls MyZMX's own scrollback, drag selects and copies, bar buttons, right-click menu | everything goes to the program; `Ctrl+\` detaches |
| Scrolled back | wheel | `q`/`Esc` back, `/` find, `n`/`N` next match, `g`/`G` |
| Menus | hover, click, press-drag-release | arrows, `⏎`, the item's key, `Esc` |

## Decisions

The larger choices, each with what was asked, what was weighed, what was built, what it
achieves and where it stops. Newest first.

### Outside Ghostty (December 2026)

**Reported.** Opening MyZMX from VS Code's built-in terminal misbehaved.

**Why.** Two things assumed Ghostty. First, `$ZMX_SESSION` is inherited by anything
launched from inside a session, so VS Code started with `code .` there gives every one of
its terminals a `$ZMX_SESSION` that isn't theirs: MyZMX thought it was inside a session,
wrote that terminal's commands into the session's status, and `zmx a` refused to nest.
Second, tabs, splits and panes went to Ghostty by AppleScript; from another terminal the
pane wasn't found, and actions fell back to whichever Ghostty window was in front.

Then the real symptom came in: in VS Code's terminal the dashboard drew, but no key did
anything and Enter only made a new line, as if the terminal were back in line mode. Every
helper MyZMX starts (zmx, ssh, ps) had the terminal as its stdin: ssh reads its stdin
and sends it to the other Mac, so keystrokes went there, and any child could reset the
terminal's modes. That was a bug everywhere, only most visible there.

**What was done.** Helpers now run with no stdin and no controlling terminal, and the
dashboard and session bar put raw mode back if anything changes it (keeping what was
typed). The shell layer believes `$ZMX_SESSION` only when zmx is really above
the shell (a zmx process, or the session's pid from `zmx ls`), else it drops it. Ghostty
features check that this is Ghostty and are greyed out elsewhere, with the reason when
pressed. Copies go to the clipboard with `pbcopy` as well as OSC 52.

**What it achieves.** In VS Code's terminal (or Terminal, iTerm) everything that isn't
Ghostty's works the same: dashboard, sessions with their bar, notes, find, other Macs.

A screenshot then showed the rest: the dashboard had already ended before any key was
pressed. Moving the mouse over VS Code's terminal sends a burst of mouse reports; a read
that stopped halfway through one left a bare ESC, which the dashboard took for the Esc
key and quit, and quitting then hung on closing the arranger's pipe, with the terminal
already back in line mode, so the screen stayed and every key just echoed. Input is now
read in whole sequences (a cut one waits for its rest), Esc no longer quits the
dashboard (`q` does), and quitting can't hang. Both bugs were in Ghostty too.

A simpler "basic mode" for terminals other than Ghostty was considered; the owner chose
to try making the full UI compatible first.

**Where it stops.** VS Code names its tab and icon after the running program, which is
Python; `"terminal.integrated.tabs.title": "${sequence}"` makes it show `zmx` (the title
MyZMX sets). Notifications through the terminal (OSC 777) only show in Ghostty; in
another terminal, a session's long command only notifies when nobody is attached. If
`ps` is unavailable the inherited variable is still trusted.

### Arranging Ghostty's panes on a picture (December 2026)

**Asked for.** A visual way to set up Ghostty splits instead of a chain of menu items.
A first design (layout thumbnails, a canvas, sessions dropped into cells) was accepted,
but with two objections to its limits: it couldn't show the tab's existing splits, and it
could only make equal sizes. The fix had to stay light.

**The problem.** Ghostty's AppleScript can list a tab's panes, split, close, focus and
run actions, but it reports nothing about where a pane is or how big it is, and has no
command to set a split's ratio. Its only sizing command is `resize_split:<dir>,<px>`,
which moves "the nearest divider" in that direction, and which divider that is depends on
how Ghostty nested its splits internally.

**Considered and dropped.**
- Keeping our own record of every layout MyZMX builds. It goes stale the moment someone
  presses Cmd+D, so it can't show the real tab.
- Guessing a new split's place from which pane shrank. Needs a snapshot taken before
  every change, and guesses wrong for left and up splits.
- A daemon watching Ghostty. Too heavy for what it buys.
- Equal splits only. The owner asked for free sizes.

**What was built.**
- *Reading the tab* (`layout.read`). Sizes come from each pane's tty (TIOCGWINSZ, the
  same question any program in the pane asks). Who sits next to whom comes from Ghostty
  itself: each pane is focused and told `goto_split:left` and `goto_split:up`, and the
  tab's `focused terminal` says which pane got the focus. Sizes and neighbours give each
  pane's rectangle; rectangles that no pane straddles give the rows and columns, so the
  tree is rebuilt with real ratios. The focus goes back where it was. All of it is one
  AppleScript run.
- *Free sizes* (`layout.settle`). After the structure is in place, each divider that is
  off is moved with `resize_split`, then every pane is measured again to see which divider
  actually moved and which way. That is remembered for the pane, and it goes on until all
  dividers are within a cell of where the picture puts them. It does not need to know
  Ghostty's nesting, and does not depend on the direction convention of `resize_split`.
- *Applying* (`layout.apply`). The arranger records what was done to the picture (splits
  and closes) and replays exactly that in one AppleScript run, which a fixed script
  (`BRIDGE`) takes as a list of steps. Splitting a pane in the picture and in Ghostty give
  the same shape, so the replay is exact; sizes are then settled as above.
- *What each pane shows.* New panes start with what was dropped on them (a session, the
  dashboard, a plain shell). Existing panes that run MyZMX are told through a named pipe
  per tty (`ctl.py`) and switch by themselves; a pane at a shell prompt (checked with
  `ps`) gets the command typed in; a pane busy with something else is left alone and the
  arranger says so.
- *The screen* (`arrange.py`). Layout thumbnails along the top, what-to-show on the left,
  the tab as flat tiles in the middle. Drag a gap to resize (the ratio shows while you
  drag), right-click a pane to split, choose or close, drag from the left onto a pane.
  `⏎` applies here, `t` builds it in a new tab, `Esc` changes nothing.

**What it achieves.** The arranger opens on the tab as it really is, whoever made the
splits and however, at their real sizes. Any arrangement Ghostty can hold can be made,
with any ratios. Nothing runs in the background and nothing is saved: it reads the tab
fresh each time.

**Where it stops.**
- While the tab is read, the focus visibly hops across the panes for a moment.
- A divider that no pane can reach with `resize_split` stays where Ghostty put it, and
  the arranger says so ("drag it in Ghostty"). This needs an unusual nesting, such as a
  column whose two halves are both split side by side.
- A zoomed split is read as it shows; closing a pane that runs a program may bring up
  Ghostty's own confirmation.
- Tested against a simulated Ghostty (a fake `osascript` holding a split tree), including
  a `resize_split` with the opposite direction convention, but not yet in the real
  Ghostty; `t` (new tab) has not been run even in the simulation.

### Other Macs: added in the dashboard (December 2026)

**Asked for.** Using the office Mac Studio without writing `~/.config/zmx-ui/hosts` by
hand.

**Considered and dropped.** Automatic discovery: every Mac with MyZMX announcing itself
over Bonjour (`dns-sd`, a launchd job from `install.sh`, matched by a hash of the user
name), found and remembered by the dashboard. It was built as far as a working prototype
and then turned down by the owner: "not broadcast discovery; just let me configure the
host in the GUI." It is not in the code.

**What was built.** `+  add a Mac` under the dashboard's list (or `m`, or the right-click
menu):

1. Type an address (`mac-studio.local`, `user@10.0.1.5`, or an ssh alias; aliases from
   `~/.ssh/config` are offered as a list).
2. MyZMX connects to check it, accepting the Mac's host key on this first visit only, and
   asks the Mac its name and whether zmx is installed there.
3. If the Mac wants a password, it offers to sign in once: the dashboard steps aside,
   `ssh-copy-id` puts this Mac's key there (making one first if there is none) and asks for
   the password in the terminal like any ssh login. From then on no password is needed.
4. A short name is suggested from the Mac's own name ("Stan's Mac Studio" becomes
   `mac-studio`) and can be changed. The Mac appears with its sessions straight away.

A Mac's right-click menu signs in again, renames, copies the address or removes it. When
a Mac can't be reached, its header says why in words (wants a password, Remote Login is
off, asleep or not on this network, unknown address) and offers `sign in` where that is
the fix. The hosts file stays as the store and can still be edited by hand.

**What it achieves.** Adding the Studio is an address, maybe a password once, and a
name, all without leaving the dashboard. Everything else about other Macs (preview,
notes, tabs, splits, `zmx a --host`, `zmx ls -a`) works as before.

**Where it stops.** The other Mac needs Remote Login turned on and MyZMX installed
(`./install.sh`); MyZMX can't do either for you. Away from the office network the address
must still reach it (VPN). Tested with a fake ssh and ssh-copy-id, not yet against the
real Studio.

### Talking to another pane: a named pipe per tty

The arranger has to tell the MyZMX in another pane what to show. A Unix socket was the
first choice, but the agent sandbox this is built in can't bind one, so it couldn't be
tested. A FIFO per tty does the same job more simply: the receiver holds it open, the
sender's non-blocking open fails at once when nobody is there, so it knows whether to
fall back to typing into a shell. The pipes sit in a folder only the user can open and
are removed when MyZMX exits.

## How it is built, in one paragraph

MyZMX sits between Ghostty and `zmx attach` the way tmux sits between a terminal and a
shell: it runs `zmx attach` in a pty one row shorter than the window, keeps a model of
its screen (`vt.py`), and draws it under its own bar. Status is recorded by zsh hooks as
zmx labels, so it needs no files and works the same on another Mac over ssh. Ghostty's
windows, tabs and splits are driven through its AppleScript dictionary; the pane arranger
reads a tab's layout from tty sizes and focus moves, and sets sizes by measuring. Details are in
`AGENTS.md`.

## References

### What MyZMX is built on

- zmx: <https://zmx.sh>, and `zmx help` for what 1.0.2 really has.
- Ghostty: configuration and actions (`ghostty +show-config --default --docs`,
  `ghostty +list-actions`) and its AppleScript dictionary
  (`/Applications/Ghostty.app/Contents/Resources/Ghostty.sdef`).
- Terminal protocols: xterm control sequences (CSI, DECSET modes, SGR mouse 1003/1006,
  synchronized output 2026, bracketed paste 2004), OSC 7 (working directory), OSC 52
  (clipboard), OSC 777 (notifications), and the kitty keyboard protocol (passed through).

### Design references

What MyZMX takes from other tools, and what it leaves.

- **macOS context menus**: right-click anywhere, press-drag-release to choose, keys shown
  on the right, dividers between groups.
- **Command palettes in Raycast and Linear**: one quiet surface, type to filter, the match
  count beside what you type.
- **lazygit and k9s**: the keys you can press are always shown at the bottom, and they
  are buttons too.
- **btop**: dense information that still reads as calm, through a small palette and
  alignment rather than boxes.
- **Zellij and tmux**, as counter-examples: boxed panes, pill tabs and a busy status line
  are what MyZMX avoids. The tmux idea it does keep is the architecture: a host process
  that owns the screen.

## Open ideas

- **Saved layouts.** Keep an arrangement (with what each pane shows) in a project's
  `.zmx`, so `zmx up` brings the panes back too.
- **Command segments (OSC 133).** Copy only the last command's output, jump between
  prompts, mark failed commands in the scrollback.
- **A watcher for other Macs** that notifies even when the dashboard is closed.
