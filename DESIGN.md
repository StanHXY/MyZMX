# MyZMX: design, preferences and references

MyZMX is a refined, consistent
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

The owner's words, from looking at real screens, newest last where they changed:

- **Refined but consistent** ("高级但统一"), slightly Apple. One visual language everywhere.
- **What matters more looks like more**, in five steps: the logo; the session that is selected;
  the other names; groups, commands and counts; times and hints. Bold is for the first two only.
- **The top is one row over a thin line.** A tall band was "too thick and ugly"; a line in the colours
  of all states was "花里胡哨", and a bright one "too eye-catching". In the dashboard it is one quiet
  gradient, blue into violet; in a session it has the colour of its state.
- **Surfaces touch.** Line, preview title, preview and footer meet without gaps; air belongs inside
  a surface, not between two.
- **The logo is a grey `My` and a blue `ZMX`**, both bold. The banner sets ZMX on a solid block; in
  the terminal that crowded the y. Symbols, wide letters and a gradient in it were turned down.
- **What is running stands at the far right of the top, in plain words**; only a failure is red.
- **A session's top has three things**: back, the session's name with its state, copy. The rest
  (command, folder, times, note) shows while the name is pointed at. More than that at once was
  "挤成一坨".
- **Sections and items must not blur.** A computer's name, a rule, its sessions; air between
  sections.
- **Rules run from edge to edge.** Inset ones were turned down. One row per session: compact.
- **The selected row and the preview are one surface**, in one shade, joined. The preview's title
  is on that surface too, parted from the screen by a rule and nothing else. A strip of its own
  shade, a frame, and a preview without the shared shade were all turned down.
- **What stands side by side lines up.** The preview's title is on the row of the list's first
  group, one rule runs under both, and the screen starts beside the first session.
- **A title is centred between the lines around it**: a row of air on both sides.
- **The preview's title is quieter than the screen under it**; only the state keeps its colour.
- **Pinned sessions are a group of their own on top**, from every computer, and not listed twice. One
  from another computer has that computer's name in front, since it no longer stands under it.
- **Renaming never breaks anything**: the old name goes on working, and "copy id" copies the id, which
  outlives any name.
- **The preview is never scaled and never resizes the session**: others may be looking at it. What
  doesn't fit is cut, the empty left margin first. Output is shown from its end, a screen laid out
  in the middle from its top.
- **The edge between list and preview can be dragged**, and lights up under the mouse; nothing marks
  it otherwise.
- **The preview shows only while a session is pointed at** (or picked with the keys).
- **No decorative icons, no pills, no boxes.** Glyphs carry meaning or don't appear.
- **Exact alignment** by display width, checked by rendering at the terminal's real line height.
- **Every width works.** Parts go in a fixed order; nothing overlaps.

### Behaviour

- **The session bar is real UI.** It is pinned to the top whatever you scroll, and it
  is gone when you leave. A bar faked with a Ghostty split, a prompt prefix or scroll
  regions was tried and turned down: "do it the UI way, no shortcuts."
- **Never nest.** `zmx` or `zmx a other` inside a session switches the window to the
  dashboard or the other session; MyZMX never runs inside itself. Through ssh into another computer it
  can't switch, so the inner one gives up its own bar and the outer one names both.
- **Ctrl+\ goes back where you came from**: the shell if you came from the shell, the
  dashboard if you came from there.
- **Mouse first.** Hover highlights, click enters, right-click opens a menu wherever there
  is something to do, the footer's keys are buttons. Programs that want the mouse
  (vim, htop) still get it.
- **Kill all exists**, with a confirmation. zmx doesn't have one.
- **Killing asks in red, and Return is the answer.** No typing `y` or `yes`: Return kills,
  Esc doesn't, and both can be clicked. What was typed before the question can't answer it.
- **Sessions belong to the computer they run on.** Others only look: they see all of them,
  whoever made them, and nothing they do with panes and windows changes anything there. A plain
  `ssh` in a session is allowed to die with its connection; a session on that computer is not.
- **ssh stays simple**: the user's own, nothing copied, nothing configured. (An earlier version
  copied a key to the other Mac; no longer.)
- **An agent finds its way by itself.** Told only of "my zmx session build", it asks zmx, and zmx
  tells it: `zmx help`, `zmx ls`, `zmx guide`. A skill exists too, but isn't needed.
- **A question before anything is put on another computer.**
- **What it costs is visible**: `performance`, in the dashboard's footer.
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

macOS's own dark greys and system colours, in `app/look.go`. Grey is the interface; colour says
something.

| Name | Hex | Used for |
|---|---|---|
| `bright`, `text` | `#ffffff`, `#e8e8ed` | names and what is under the mouse, content |
| `dim`, `faint` | `#98989d`, `#68686e` | second to that, hints and times |
| `line`, `under` | `#2e2e32`, `#232327` | rules; the thicker one under a title |
| `panel` | `#1c1c1f` | the selected row and the preview |
| `menuBg`, `menuOn`, `hover` | `#29292c`, `#3e3e43`, `#323236` | menus and buttons |
| `blue`, `violet` | `#4da3ff`, `#9a7bff` | running, prompts; with violet, the line at the top |
| `green`, `red` | `#32d15b`, `#ff6961` | ended fine; failed, lost, the question before a kill |

### Glyphs

`●` running, `✓` done, `✕` failed, `○` idle, `×` can't be reached, `⧉` copy, `‹` back. `▄` `▀`
carry a surface half a row further, so text sits in its middle.

### Spacing

`margin` 2 cells at the edges, `gap` 3 between things; things that belong together are closer
than that, groups are further apart.

## Interaction model

| Where | Mouse | Keys |
|---|---|---|
| Dashboard | hover selects, click opens, dragging the edge resizes the list, wheel moves, right-click menu (a session, a Mac's name, elsewhere), footer keys are buttons, `⧉` copies the ID, `+ add a computer` | `⏎` `/` `e` `t` `s` `p` `f` `n` `m` `x` `X` `q` |
| Pane arranger | click a layout, drag a gap, drag a session onto a pane, right-click a pane | arrows, `r` `d` split, `x` close, `=` equal, `1`–`8` layouts, `⏎` apply, `t` new tab, `Esc` |
| Session | wheel scrolls MyZMX's own scrollback, drag selects and copies, the bar's buttons, right-click menu | everything goes to the program; `Ctrl+\` detaches |
| Scrolled back | wheel | `q`/`Esc` back, `/` find, `n`/`N` next match, `g`/`G` |
| Menus | hover, click, press-drag-release | arrows, `⏎`, the item's key, `Esc` |

## Decisions

The larger choices, each with what was asked, what was weighed, what was built, what it
achieves and where it stops. Newest first.

### Go instead of Python, and sessions on any computer (December 2026)

**Asked for.** Lighter, faster, more compatible, losing nothing; sessions on a plain Linux
server that survive this computer being switched off.

**Measured first.** The same screen model in Go took in output 15 to 20 times faster than in
Python, and the program started in 1 ms instead of 25. It is one file with nothing to install,
which also made the second part possible: a server without zmx gets our own small session keeper.

**What was built.** The whole program again in Go, checked against the Python one (6000 random
inputs to the screen model, no difference; the same tests). A keeper that speaks zmx's command
line. Reconnecting by itself. A protocol for one MyZMX inside another.

**Holes found on the way, and closed.** Reconnecting to a session that had ended made an empty new
one of the same name. Two servers with the same host name were taken for one computer. A cluster's
shared home folder mixed up its machines' sessions. A slow answer could make a live session
unreachable. ssh dying under an inner MyZMX left Ctrl+\ with nobody to answer. A note could carry
terminal commands. Another computer's clock made times wrong.

**Where it stops.** Sessions don't survive their own computer's restart. A server may end them at
logout (systemd's `KillUserProcesses`). A session has one size, so a small window on it makes it
small for everyone until someone else uses it. Inside plain zmx or tmux on a server without
MyZMX, Ctrl+\ goes to the nearest one that knows it.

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

**A second look, with tests this time** (`app/terminal_test.go`). The dashboard, the bar,
menus, vim, less and scrollback were compared with what xterm.js, the engine of VS Code's
terminal, shows for the same bytes. Found and fixed: a dashboard that had been in a session
survived its window; a big paste while the program was printing froze the pane; every frame
cleared the whole window (flicker, 2.5 KB a second at rest, now 0.1); typed Chinese could
lose a character; macOS's Terminal before macOS 26 got colours it can't read; JetBrains'
terminal, kitty and Alacritty started from Ghostty passed for Ghostty; and a handful of
cursor and wrapping rules in the screen model.

**Where it stops.** Notifications through the terminal (OSC 777) only show in Ghostty; in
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
which moves "the nearest divider" in that direction, by an amount in points, and which
divider that is depends on how Ghostty nested its splits internally.

**Considered and dropped.**
- Keeping our own record of every layout MyZMX builds. It goes stale the moment someone
  presses Cmd+D, so it can't show the real tab.
- Guessing a new split's place from which pane shrank. Needs a snapshot taken before
  every change, and guesses wrong for left and up splits.
- A daemon watching Ghostty. Too heavy for what it buys.
- Equal splits only. The owner asked for free sizes.

**What was built.**
- *Reading the tab* (`readTab`). Sizes come from each pane's tty (TIOCGWINSZ, the
  same question any program in the pane asks). Who sits next to whom comes from Ghostty
  itself: each pane is focused and told `goto_split:left` and `goto_split:up`, and the
  tab's `focused terminal` says which pane got the focus. Sizes and neighbours give each
  pane's rectangle; rectangles that no pane straddles give the rows and columns, so the
  tree is rebuilt with real ratios. The focus goes back where it was. All of it is one
  AppleScript run.
- *Free sizes* (`plan`, `settle`). MyZMX keeps a copy of Ghostty's own split
  tree for the length of the apply, works out there how far every divider has to go, and
  sends all moves together with the structure. Then it measures once; if something is off
  (the window is on another screen, a row was nested unusually) it corrects, twice at most.
- *Applying* (`applyLayout`). The arranger records what was done to the picture (splits
  and closes) and replays exactly that in one AppleScript run, which a fixed script
  (`bridge.applescript`) takes as a list of steps. Splitting a pane in the picture and in Ghostty give
  the same shape, so the replay is exact.
- *What each pane shows.* New panes start with what was dropped on them (a session, the
  dashboard, a plain shell). Existing panes that run MyZMX are told through a named pipe
  per tty (`ghostty.go`) and switch by themselves; a pane at a shell prompt (checked with
  `ps`) gets the command typed in; a pane busy with something else is left alone and the
  arranger says so.
- *The screen* (`arrange.go`). Layout thumbnails along the top, what-to-show on the left,
  the tab as flat tiles in the middle. Drag a gap to resize (the ratio shows while you
  drag), right-click a pane to split, choose or close, drag from the left onto a pane.
  `⏎` applies here, `t` builds it in a new tab, `Esc` changes nothing.

**Reported later: the panes shook up and down before they settled.** The first version moved
one divider, measured, and moved again until it was right, one AppleScript run per move. It
took `resize_split`'s amount for pixels; it is points, so on a Retina screen every move went
twice as far as needed, came back twice as far, and only stopped when the retries ran out
(16 moves in 3.6 s for "main + three" in the simulation). Now each divider moves once, in the
same run that makes the panes (2 moves, 0.4 s), and the screen changes twice: the new panes,
then their sizes.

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
- In a tidy grid, one divider moves by 4 points and back while the tab is read: that is the
  only way to tell rows of columns from columns of rows.
- Ghostty keeps each side of a split at a tenth or more, so the arranger does too.
- Tested against a simulation of Ghostty's split code (`tests/`), `t` included; how it looks
  in the real Ghostty is for the owner to judge.

### Other computers: added in the dashboard (December 2026)

**Asked for.** Using the office Mac without writing `~/.config/zmx-ui/hosts` by hand.
**Turned down:** discovery over Bonjour ("just let me configure the host in the GUI").
**Built:** `+ add a computer`, an address and a name; aliases from `~/.ssh/config` are offered. When
ssh wants a password or a new host's key confirmed, MyZMX steps aside and lets it ask. A computer
that can't be reached says why, in words.

### Talking to another pane: a named pipe per tty

The arranger has to tell the MyZMX in another pane what to show. A Unix socket was the
first choice, but the agent sandbox this is built in can't bind one, so it couldn't be
tested. A FIFO per tty does the same job more simply: the receiver holds it open, the
sender's non-blocking open fails at once when nobody is there, so it knows whether to
fall back to typing into a shell. The pipes sit in a folder only the user can open and
are removed when MyZMX exits.

## How it is built, in one paragraph

MyZMX sits between the terminal and `zmx attach`: it runs that in a pty a little shorter than the
window, keeps a model of its screen, and draws it under its own bar. Status is recorded by zsh
hooks as zmx labels, so it needs no files and works the same over ssh. Details are in `AGENTS.md`.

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
- **A watcher for other computers** that notifies even when the dashboard is closed.
