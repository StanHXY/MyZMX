# AGENTS.md: notes for AI agents working on zmx-ui

Read this before changing anything, and `DESIGN.md` (the project's working name is MyZMX)
before changing how anything looks or behaves: it records what the owner asked for and
what they turned down.

## What this is

A personal layer over zmx (session persistence for terminals, https://zmx.sh). It adds a
dashboard (`bin/zmx-ui`) and visual cues (`shell/zmx.zsh`) for zsh + Ghostty on macOS.
See `README.md` for what the user sees.

## Installing for the user

Run `./install.sh` from this folder, then `./install.sh --check`. It is idempotent. It needs
network access to zmx.sh, but only when the installed zmx version differs from
`ZMX_VERSION`. Tell the user to open a new terminal window afterwards.

## Rules

- **Never modify zmx itself.** Use only its public CLI: `ls`, `attach`, `kill`, `history`,
  `completions`, `version`, plus the `$ZMX_SESSION` variable it sets inside sessions. That
  is what keeps zmx updates safe.
- **Degrade, don't break.** If `zmx ls` output can't be parsed, show zmx's raw output
  (`list_sessions` in `lib/zmxui/data.py` returns `None`). Without a terminal (or with
  `ZMXUI_BAR=0`) `zmx-ui attach` runs plain `zmx attach`. If `bin/zmx-ui` is missing,
  `zmx` falls through to the real binary.
- **One visual language, defined once.** `lib/zmxui/look.py` holds the palette (one accent, green for attached and ended fine, red only for a failed command, a grey scale),
  glyphs, `GAP` and `MARGIN`. No per-session colours, no background tints. Labels are
  square solid blocks (`block`); the user rejected rounded pills as too timid. Rules
  (`─`, full width) separate sessions; columns are aligned by display width (`width`,
  `pad`, `clip`); numbers are right-aligned. Check alignment by rendering, not by eye
  (see Testing).
- **The session bar is drawn, not faked.** `zmx-ui attach` hosts `zmx attach` in a pty
  one row shorter than the window, models its screen (`vt.py`) and draws it from row 2;
  row 1 is the bar. Scrollback and selection are zmx-ui's, so the bar stays put. Don't
  replace this with tricks that live in the terminal's own scrollback (a PROMPT prefix,
  scroll regions, a Ghostty split): the user rejected each of them.
- **Every screen works at any width.** Layouts come from the current size on each frame
  (read from the tty, not `$COLUMNS`). Below about 80 columns the dashboard drops the
  preview and the list fills the window. Bars drop parts in a fixed order rather than
  overlapping. Check widths 40, 60, 80 and 130 after any layout change.
- **No new dependencies.** The dashboard uses only the Python standard library on macOS
  `/usr/bin/python3` (3.9). No fzf, gum, pip packages or Homebrew formulae.
- `install.sh` must run on macOS `/bin/bash` 3.2 (no associative arrays, `mapfile`,
  `${var,,}`). Check with `/bin/bash -n install.sh`.
- English only in code and docs.
- Ask the user before changing their `~/.zshrc` beyond the one source line that
  `install.sh` manages.

## How things connect

- **Status lives in zmx labels.** Inside a session, `shell/zmx.zsh` runs
  `zmx set . zmxui_st=run zmxui_t=<epoch> zmxui_c=<b64 command>` before each command and
  `zmx set . zmxui_st=done zmxui_x=<exit> zmxui_t=<epoch> zmxui_d=<seconds>` after it;
  notes are `zmxui_n=<b64 text>`; `zmx up` adds `zmxui_up=<b64 folder>`. Label values may
  only use `[A-Za-z0-9._-]`, hence URL-safe base64 without padding. `cmd` and `status` are
  zmx's own read-only fields: never use those names. `machines.SNAPSHOT` reads `zmx ls`
  and every session's `zmx get` in one shell round trip; `data.parse_snapshot` takes
  `zmxui_*` labels from either. `data.status` / `status_parts` turn them into what every
  screen shows.
- **Other Macs** (`machines.py`): `~/.config/zmx-ui/hosts` (`ZMXUI_HOSTS` overrides the
  path). The owner doesn't want to write it by hand, nor Bonjour discovery: the dashboard's
  `+ add a Mac` asks for an address, `machines.probe` checks it over ssh
  (`StrictHostKeyChecking=accept-new` on that first visit only), `machines.sign_in` runs
  `ssh-copy-id` in the terminal when the Mac wants a password (`ZMXUI_SSH_COPY_ID`
  overrides it in tests), then `add` / `rename` / `remove` rewrite the file and
  `Dashboard.reload_machines` starts or stops the pollers. A `Machine` runs zmx locally or through `ssh` with ControlMaster
  (`~/.ssh/zmxui-%C`, ten minutes). Remote zmx is `$HOME/.local/bin/zmx`. The session host
  runs `ssh -t <dest> zmx attach <name>` in its pty instead of `zmx attach`, so the bar,
  scrollback, menus and the link (OSC 7777 passes through ssh) all work unchanged. The
  dashboard polls each Mac in its own thread; a Mac that doesn't answer shows its ssh error
  in its group header and never blocks the keyboard.
- **Ghostty panes** (`ghostty.py`): AppleScript finds this pane by its tty (`terminals`
  have a `tty`), then `split ... direction right|down|left|up` with a surface configuration
  (`initial input` = `zmx a <name>; exit`, `environment variables` = `ZMXUI_NO_AUTOSTART=1`),
  or `perform action` with `goto_split:*`, `equalize_splits`, `toggle_split_zoom`. `me` is
  reserved in AppleScript: don't name a variable that. Check scripts compile with
  `osacompile -e` (it doesn't run them).
- **Arranging panes** (`layout.py`, `arrange.py`, `ctl.py`): Ghostty's AppleScript has no
  split geometry, so `layout.read` asks each pane's tty for its size (TIOCGWINSZ) and
  Ghostty who its neighbours are (`focus` it, `goto_split:left|up`, read the tab's
  `focused terminal`; then focus goes back), and rebuilds the tree from the rectangles.
  `layout.apply` replays the arranger's splits and closes in one AppleScript run (the
  BRIDGE script takes steps as arguments), then `settle` sets sizes with
  `resize_split:<dir>,<px>`: which divider that moves depends on Ghostty's nesting, so it
  measures what moved and learns. Other panes' zmx-ui are told what to show through a
  FIFO per tty (`ctl.py`; Unix sockets can't be tested in the agent sandbox); a pane at a
  shell prompt (checked with `ps`) gets the command typed in.
- **Not every terminal is Ghostty.** `ghostty.available()` (`TERM_PROGRAM == ghostty`)
  gates tabs, splits, panes and the arranger; elsewhere their keys leave the footer, their
  menu items are greyed out, and the functions return `why_not()` instead of acting on
  whatever Ghostty window is in front (`findMe` errors when the tty isn't a Ghostty pane;
  only inside a session does it fall back to the front window). Copies also go through
  `pbcopy` (`data.to_clipboard`), since VS Code's terminal ignores OSC 52.
- **Helpers never touch the terminal.** `data.run` gives every helper (zmx, ssh, ps,
  osascript) `stdin=DEVNULL` and a session of its own: with the tty as stdin, `ssh -T`
  forwarded keystrokes to the other Mac (keys "did nothing"), and a child could reset
  the terminal to line mode. As a second guard the dashboard and the session host check
  the tty's modes and put raw mode back (`keep_raw`, `TCSANOW` so typed keys survive).
- **Input arrives in pieces.** Terminals send mouse moves in bursts, and a read can stop
  in the middle of a sequence. `dashboard.tokens` splits input into whole sequences and
  `Screen.key` waits up to 50 ms for the rest of a cut one; the session host does the same
  in `from_user`. Before this, a cut-off ESC read as the Esc key and quit the dashboard as
  soon as the mouse moved over VS Code's terminal. Esc no longer quits the dashboard at
  all (only `q`); it closes menus and clears the filter.
- **Never `close()` a descriptor another thread is reading** (macOS waits for the read,
  so the process hangs). `ctl.Listener.close` writes a stop line to its own FIFO and the
  reading thread closes it.
- **An inherited `$ZMX_SESSION` is not a session.** Apps launched from inside a session
  pass it to their own terminals (VS Code after `code .`). `shell/zmx.zsh` unsets it
  unless a process called zmx, or the pid `zmx ls` gives for that session, is above the
  shell; if `ps` fails it trusts the variable. Everything in Python reads `ZMX_SESSION`,
  so this one check covers it.
- **Autostart**: outside a session, in Ghostty, `shell/zmx.zsh` runs `zmx` on the first
  prompt of every new shell (`always`, the default; the owner asked for every window and
  tab). `first` walks up from `$PPID` with `ps` to Ghostty's pid and keeps a
  marker in `$TMPDIR`, so only the first shell of each Ghostty launch does it.

- `~/.config/zmx/zmx.zsh` is a symlink to `shell/zmx.zsh`. It finds `bin/zmx-ui` through
  that symlink; `bin/zmx-ui` adds `lib/` to `sys.path`.
- `zmx` → dashboard, `zmx ls` → `listing.py`, `zmx a ...` → `app.attach`, `zmx ka` /
  `zmx k --all` → `killall.py` (zmx has no kill-all). Everything else goes to the real
  binary (`command zmx`).
- `app.run` owns the alternate screen for the whole visit and loops between
  `dashboard.run` and `session.Host.run`, so one window moves between them.
- **Never nest.** Inside a session (`$ZMX_SESSION` set), `zmx` and `zmx a <other>` ask the
  host that draws this session to switch instead (`link.ask_host`). The link is a private
  OSC written to `/dev/tty`: `ESC ] 7777 ; zmxui ; <request> BEL`, requests `ping`,
  `dashboard`, `attach:<name>`. The host answers `ping` by writing
  `ESC ] 7777 ; zmxui ; ok BEL` to the session's input, then leaves `zmx attach` (SIGHUP)
  and does what was asked. No answer in 0.3 s (plain `zmx attach`, SSH without zmx-ui)
  means fall back to the old behaviour.
- The bar has clickable buttons (`⧉ copy id`, `☰ sessions`); the dashboard is fully
  mouse-driven (hover selects, click opens, footer keys click). Both record hit areas
  while drawing (`bar_hits`, `hits`) and test clicks against them.
- Right-click menus (`menu.py`) are shared: the menu says what to draw where and maps
  pointer and keys to an action; the dashboard and the host draw it last in each frame
  and run the action. The host opens it only when the program hasn't asked for the
  mouse (or on the bar), and redraws the rows it covered when it closes. Paste uses
  `pbpaste` and wraps it in bracketed paste when the program turned 2004 on
  (`vt.Terminal.bracketed`). Menu padding is whole rows, not half-blocks: a half-block's
  other half would erase the background under the menu's edge.
- `session.Host`: real terminal (alternate screen, autowrap off, mouse 1002/1003 + SGR)
  ↔ Host ↔ pty (rows − 1) ↔ `zmx attach`. Output goes through `vt.Terminal.feed`; rows
  that changed are redrawn (synchronized output, `CSI ? 2026`). Input goes to the pty as
  is, except mouse reports: the wheel scrolls zmx-ui's scrollback (or sends arrows in a
  full-screen program, or is passed on if the program asked for the mouse); a drag
  selects and is copied with OSC 52 on release. A thread reads `zmx ls` + `ps` every 2 s
  for the bar; OSC 7 from the session's shell updates the directory at once.
- `vt.Terminal` emulates what is about the screen (cursor, erase, scroll regions,
  alternate screen, SGR, wide characters, DEC line drawing) and hands on what isn't:
  input-encoding modes (DECCKM, keypad, bracketed paste, kitty keyboard, focus), queries
  the real terminal can answer (DA, colours, XTGETTCAP), titles, clipboard, bells. It
  answers cursor-position and size queries itself, since only it knows them.
- On exit the Host resets every mode it may have passed on, leaves the alternate
  screen and prints one line: still running, or ended.
- Inside a session, `shell/zmx.zsh` sets `DISABLE_AUTO_TITLE=true` (oh-my-zsh), keeps the
  title at `<name> — <dir or command>` and sends OSC 7.
- The dashboard's `t` / `s` / `a` keys use Ghostty's AppleScript (`ghostty.py`;
  dictionary at `/Applications/Ghostty.app/Contents/Resources/Ghostty.sdef`).

## Testing

What the agent sandbox blocks: starting zmx sessions (`AccessDenied`, also in Pomme's
terminal panel), `ps`, AppleScript to Ghostty, and binding Unix sockets. So the fakes below stand in for zmx and
ssh, `osacompile` checks AppleScript, and anything needing the real thing is a step for
the user to try.

- A fake `zmx` that keeps labels in files (`set`/`get`, `.` = `$ZMX_SESSION`) and lists a
  session with `err=... status=unreachable`; a fake `ssh` that drops its options and runs
  the command with `HOME` pointing at a fake remote home whose `.local/bin/zmx` lists
  other sessions; a hosts file naming one reachable and one unreachable fake Mac. The
  fake `ssh` refuses destinations containing `locked` until a fake `ssh-copy-id` (password
  `secret`) has "installed" a key.
- A fake `osascript` that runs `layout.BRIDGE`'s steps against a simulated tab (a binary
  split tree with ratios, in a JSON file) and writes each pane's size to a file;
  `ZMXUI_FAKE_TTY=<folder>` makes `layout.pane_size` read those files. Setting it to
  flip `resize_split`'s direction for second children checks that `settle` learns.
- zsh hooks: run `zsh -f -i` under a pty, source `shell/zmx.zsh` with `ZMX_SESSION` set,
  type a command, read what the fake zmx recorded. (In `zsh -f script.zsh` preexec runs for
  every line, so don't test hooks that way.)

You usually can't start real zmx sessions from an agent sandbox (the daemon fails with
`AccessDenied`). Test with a fake `zmx` earlier on `PATH` that prints sample output:

```
name=build<TAB>pid=123<TAB>clients=0<TAB>created=<epoch><TAB>cwd=/Users/me/x
```

- Shell layer: `PATH=$fake:$PATH zsh -fc 'source shell/zmx.zsh; zmx ls'`
- Rendering: run `bin/zmx-ui ls`, or the dashboard under a pty (Python `pty.fork`, set
  the window size with `TIOCSWINSZ`), keep the last frame, and turn it into HTML with a
  small VT reader (cursor moves, SGR colours). Look at it in a browser at the user's font
  size. `ps` is usually blocked in a sandbox, so patch `with_running` in a harness to
  show sample commands.
- The session host: make the fake `zmx attach <name>` exec `/bin/zsh -f -i` (or any
  command), run `bin/zmx-ui attach dev` under a pty, type into it (mouse reports are
  `ESC [ < b ; x ; y M/m`), and feed everything it wrote into a second `vt.Terminal`
  the size of the window to see the final screen. Check: the bar on row 1 after long
  output, wheel-up shows older lines with "↑ N lines", vim/less leave the screen as it
  was, a drag writes OSC 52, a resize reaches the program (`$LINES`), exit restores
  the terminal. For the link, run `bin/zmx-ui` inside the fake session: the dashboard
  must replace the session, not open inside it. Clicks: find a button's column in the
  plain-text render first; mouse columns are 1-based.
- Real behaviour (attach, bar, tabs) needs the user's own Ghostty: ask them to try
  `zmx a test`, scroll, detach with `Ctrl+\`, then run `zmx`.

## Known facts (December 2026)

- zmx 1.0.2. Its docs at zmx.sh describe newer subcommands (for example `create`) that
  1.0.2 doesn't have. Trust `zmx help` over the website.
- `zmx ls` prints one session per line, as `key=value` fields (name, pid, clients,
  created, cwd).
- Ghostty 1.4 on macOS; theme Abernathy, background `#111416`, opacity 0.85, font size 20.
  Cells with an explicit background are drawn opaque. OSC 52 clipboard writes are allowed
  by default.
- A session's ID is its name; there is no other identifier.
- zmx labels: `zmx set <name|.> k=v ...` (`k=` removes), `zmx get <name>`, `zmx clear`;
  in memory, gone with the session. Values `[A-Za-z0-9._-]` only.
- `zmx ls` also lists sessions it can't reach, as `name=<n> err=<why> status=unreachable`;
  `zmx kill <n> --force` removes them.
- Ghostty 1.4 also has `initial-command` (first surface only) and
  `notify-on-command-finish` (needs OSC 133); zmx-ui doesn't use either.
