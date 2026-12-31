# AGENTS.md: notes for AI agents working on MyZMX

People see the name MyZMX; its settings are called `ZMXUI_*` and its files `zmx-ui` for
historical reasons, and stay so. Read this before changing anything, and `DESIGN.md` before
changing how anything looks or behaves: it records what the owner asked for and turned down.

## What this is

A layer over zmx (session persistence for terminals, https://zmx.sh): a dashboard, a view of
a session, a pane arranger for Ghostty, sessions on other computers, and commands for agents.
Go, standard library only, plus one zsh file. `README.md` says what the user sees.

| Folder | Holds |
|---|---|
| `cmd/myzmx`, `cmd/agent` | the program; the session keeper on its own, for Linux servers |
| `app/` | everything on the screen and what it knows: `app.go` (views taking turns, commands), `dashboard.go`, `session.go`, `arrange.go`, `perf.go`, `page.go` (what pages share), `machines.go` (this and other computers, ssh), `data.go` (sessions and their status), `names.go` (renaming, pins), `layout.go` + `ghostty.go` + `bridge.applescript` (Ghostty), `link.go` (one MyZMX inside another), `look.go`, `top.go`, `menu.go`, `help.go`, `commands.go` |
| `vt/` | the model of a terminal's screen |
| `sys/` | terminals and ptys, per system |
| `agent/` | our own session keeper |
| `shell/zmx.zsh` | calls MyZMX for `zmx …`, records status, opens the dashboard |
| `skills/zmx-sessions` | teaches agents to use sessions; also what `zmx guide` and `zmx help` print |
| `tests/` | stand-ins for zmx and for Ghostty |

## Installing for the user

`./install.sh`, then `./install.sh --check`. It can be run again any time. Tell the user to
open a new terminal window afterwards.

## Rules

- **Never modify zmx.** Use only its public command line and `$ZMX_SESSION`. The official binary is
  at `~/.local/share/myzmx/bin/zmx`; `zmx` on the PATH is a link to MyZMX (`app/zmx.go`), which hands
  what it doesn't know to it with exec. Its stdout must stay zmx's own: hints go to stderr.
- **Degrade, don't break.** Output of `zmx ls` we can't read is shown as it is. Without a
  terminal, or with `ZMXUI_BAR=0`, `attach` is plain `zmx attach`. Without `bin/myzmx` the
  shell layer falls through to zmx.
- **No dependencies**, and no work while nobody looks: the preview is read only while it shows,
  a dashboard in the background asks every 15 seconds.
- **One visual language**, in `look.go`. Check a change by looking at it at the user's line
  height, at widths 40, 60, 80 and 130.
- **A pane is only a view.** Nothing in the arranger may reach a session, its computer, or
  anyone else looking at it.
- **Nothing is put on another computer unasked**, and then only our agent, in the home folder.
- `myzmx update` (`update.go`) brings the folder to the latest release (git, or that release's source
  over it) and runs its `install.sh`; `install.sh` itself never looks for a newer version.
- The list's width, once dragged, is in `list-width` next to the `hosts` file (`~/.config/zmx-ui`).
- `install.sh` only downloads the release named in it (`MYZMX_VERSION`, the same as the tag). To try
  a change, build over it: `go build -o bin/myzmx ./cmd/myzmx`.
- `install.sh` must run in macOS's bash 3.2. English only in code and docs.
- Run `go vet ./... && GOOS=darwin go vet ./... && go test ./...` before handing over, and add
  a test for every bug fixed.

## How things connect

- **Status lives in zmx labels.** `shell/zmx.zsh` sets `zmxui_st=run zmxui_t=<epoch>
  zmxui_c=<b64 command>` before a command and `zmxui_st=done zmxui_x=<exit> zmxui_t
  zmxui_d=<seconds>` after it; notes are `zmxui_n`, a new name `zmxui_a`, a pin `zmxui_p`. Values may only use `[A-Za-z0-9._-]`, hence
  URL-safe base64. `cmd` and `status` are zmx's own fields. Our agent sets the same labels by
  watching which process group is in front, without exit codes. `Session.status` reads them,
  against that computer's clock.
- **Names** (`names.go`). `Session.Name` is zmx's id and what is passed around; `title()` is what is
  shown. What a user or an agent types goes through `called` or `idFor`: a shown name first, then an
  id. `nameFree` keeps every name leading to one session. `zmx <command> <name>` for zmx itself gets
  the id (`withIDs`).
- **Text from elsewhere is only text.** Notes, commands, names and folders go through
  `printable`; screens through `vt`. Neither can move the cursor or reach the terminal.
- **Machines.** `~/.config/zmx-ui/hosts` (`ZMXUI_HOSTS`), written by the dashboard. One ssh round
  trip (`snapshot`, plain sh) says who the machine is, its home, its clock, and lists every
  keeper there: zmx and our agent. ssh is the user's own, shared through ControlMaster
  (`~/.ssh/zmxui-%C`), with BatchMode everywhere except `signInTo`, which steps aside and lets
  ssh ask. A machine's id is its hardware's (`whoami`): host names repeat. Two entries that turn
  out to be the same computer are listed once (`twin`).
- **The agent** (`agent/`) speaks zmx's command line, so nothing else has to know which of the
  two serves a session. One process per session, a Unix socket each in
  `~/.local/share/myzmx/sessions/<host>` (clusters share home folders). A socket is removed only
  when nobody serves it (`gone`), never because an answer was slow. The size follows the view
  used last.
- **A session's view** (`host` in `session.go`) runs `zmx attach` in a pty two rows shorter than
  the window, models its screen (`vt`), and draws that under the bar. Scrollback, selection and
  search are ours. Input and output have goroutines of their own: a blocking write during a big
  paste, while the program was printing, froze both.
- **A lost connection** (ssh exits 255 or is killed) keeps the screen, then asks whether the
  session is still there before attaching: attaching makes a missing one anew.
- **One inside another** (`link.go`): a private OSC, 7777, that works through ssh. The inner one
  pings, and asks the terminal what it is (DA1) in the same breath, so "nobody" is known at
  once. Same computer: the outer one switches. Another: the inner shows its session without a bar
  and says so (`guest`), and Ctrl+\ is passed to it first; a second press always leaves the
  outer. Requests carry a token new for every view, so a log that contains one does nothing.
- **Ghostty panes.** AppleScript lists a tab's panes, not where they are: sizes come from each
  tty, neighbours from moving the focus. `applyLayout` plays the changes on a copy of Ghostty's
  own binary tree, works out every `resize_split` there, and sends all in one run, so each divider
  moves once. The amount is in points, a tty reports pixels (twice as many on Retina). `settle`
  measures and corrects, twice at most. Rules are those of Ghostty's `SplitTree.swift`. Other
  panes are told what to show through a FIFO per tty.
- **Not every terminal is Ghostty** (`inGhostty`): elsewhere tabs, splits and panes are greyed out
  and say why, never acting on whatever Ghostty window is in front.
- **Pages** (`page.go`): everything is handled and drawn under one lock; goroutines take it to
  report and then `poke(dirty)`. Drawing records what is clickable (`frame.hot`). Only rows that
  changed are sent. A question can't be answered by what was typed before it.
- **Input comes in pieces**: `typist` keeps a cut sequence for its rest, or 50 ms; a cut character
  until it is whole. Answers the terminal gives to a program's queries are not typing.
- **Helpers never touch the terminal** (`run`): no stdin, a session of their own.
- **The window can go at any time**; SIGHUP and a terminal that is always readable with nothing
  both end the program.
- **An inherited `$ZMX_SESSION` is not a session**: `shell/zmx.zsh` drops it unless zmx is really
  above the shell (VS Code opened with `code .` from a session passes it on).
- **Every key and command is in `help.go`**; `?` and `zmx help` show it.
- **Performance** (`perf.go`): two looks at `ps` two seconds apart; ours are zmx, myzmx, the
  agent and the shared ssh connections, the rest under a session is what runs in it.

## Testing

`app/terminal_test.go` builds the program and runs it in a pty, with `tests/fake_zmx` for zmx, a
fake ssh that is another home folder, and `vt` for reading the screen. `app/layout_test.go` runs
the arranger against `tests/fake_osascript`, a simulated tab with Ghostty's own rules. What they
can't show: the real Ghostty, the real zmx on macOS, and how it looks. Ask the user to try those.

## Known facts (December 2026)

- zmx 1.0.2. Its docs at zmx.sh describe newer subcommands (for example `create`) that
  1.0.2 doesn't have. Trust `zmx help` over the website.
- `zmx ls` prints one session per line, as `key=value` fields (name, pid, clients,
  created, cwd).
- Ghostty 1.4 on macOS; theme Abernathy, background `#111416`, opacity 0.85, font size 20.
  Cells with an explicit background are drawn opaque. OSC 52 clipboard writes are allowed
  by default.
- A session's ID is the name it was made with; zmx has no rename.
- zmx labels: `zmx set <name|.> k=v ...` (`k=` removes), `zmx get <name>`, `zmx clear`;
  in memory, gone with the session. Values `[A-Za-z0-9._-]` only.
- `zmx ls` also lists sessions it can't reach, as `name=<n> err=<why> status=unreachable`;
  `zmx kill <n> --force` removes them.
- Ghostty 1.4 also has `initial-command` (first surface only) and
  `notify-on-command-finish` (needs OSC 133); MyZMX doesn't use either.
