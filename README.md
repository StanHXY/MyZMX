<p align="center"><img src="docs/banner.png" alt="MyZMX: terminal sessions that outlive the window, on one screen" width="100%"></p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#your-first-session">Your first session</a> ·
  <a href="#a-tour">Tour</a> ·
  <a href="#commands">Commands</a> ·
  <a href="#questions">Questions</a>
</p>

Close a terminal window and whatever ran in it dies: the build, the training run, the coding
agent halfway through a fix. **MyZMX keeps them running, and shows them all on one screen.**

- **Close the window, keep the work.** Open a new one and step back in where you left off.
- **See everything at once.** What is running, what finished, what failed, on this Mac and on
  every computer you can ssh to.
- **Use the mouse.** Click a session to open it, right-click for the rest. There is nothing to
  memorize.

It is built on [zmx](https://zmx.sh), which keeps the sessions alive. MyZMX is the screen on top:
one small program with no dependencies.

## Install

You need a Mac with zsh (the default shell). [Ghostty](https://ghostty.org) is recommended;
[other terminals](#which-terminals-work) work too.

**1.** Paste this into your terminal:

```bash
git clone https://github.com/StanHXY/MyZMX.git ~/MyZMX
~/MyZMX/install.sh
```

**2.** Open a new terminal window. In Ghostty the dashboard is already there. Anywhere else,
type `zmx`.

That's it. The installer brings zmx along, so there is nothing else to download.

| Later on | Run |
|---|---|
| Update | `myzmx update` (what is running keeps running) |
| Check what is installed | `~/MyZMX/install.sh --check` |
| Uninstall | `~/MyZMX/install.sh --uninstall` |

<details>
<summary>What the installer does to your Mac</summary>

<br>

1. Downloads the official zmx from zmx.sh, checks its SHA-256, and puts it at
   `~/.local/share/myzmx/bin/zmx`. If you had zmx at `~/.local/bin/zmx`, it moves there.
2. Downloads MyZMX, already built, from this repository's releases and checks its SHA-256. Nothing
   is compiled on your Mac, and you don't need Go.
3. Links it as `~/.local/bin/zmx` and `~/.local/bin/myzmx`. Any zmx command that isn't MyZMX's
   own is passed on to the real zmx unchanged.
4. Links `~/.config/zmx/zmx.zsh` and adds one `source` line to `~/.zshrc`.

It is safe to run again. Run it again if you move the folder. Uninstalling undoes all of it and
puts zmx itself back at `~/.local/bin/zmx`.

</details>

## Your first session

1. Type `zmx a build`. You are now in a session called `build`, with a bar on top.
2. Start something long, then **close the window**. It keeps running.
3. Open a new window. The dashboard lists `build`. Click it, and you are back in.
4. Press `Ctrl + \` to step out and leave it running.

Now you know enough to use it. The rest of this page shows what else is there.

## A tour

### Everything on one screen

<img src="docs/dashboard.png" alt="The dashboard: sessions on this Mac and on another one, with a live preview of the selected session" width="100%">

Your sessions are on the left, grouped by computer. Point at one and its screen shows on the
right, live. Click to open it. Drag the edge between the two to give either more room.

| | |
|---|---|
| `● 38m` | running, for 38 minutes |
| `✓ 52m ago` | finished fine |
| `✕ exit 1` | failed |
| `○ idle` | nothing has run in it yet |

When a command that took 30 seconds or longer ends, you get a notification, so you don't have to
keep looking.

### Right-click for everything else

<img src="docs/menu.png" alt="Right-clicking a session: open, open in a tab or split, rename, edit its note, pin, copy its id, screen or output, kill" width="100%">

Open it in a new tab or split, copy its screen or all its output, or end it. Give it a **note**
and the note stands in place of the command, so you see "frontend" and not `npm run dev`.

**Rename** it whenever you like. What runs in it isn't touched, and the old name goes on working, so
an agent that knows it by that one still finds it.

### Pin the ones you care about

<img src="docs/pin.png" alt="Pinned sessions from two computers in a group of their own on top of the list" width="100%">

Press `P`, or choose **pin** in the menu. Pinned sessions stay on top, whichever computer they are on.

### Find one among many

<img src="docs/find.png" alt="Typing after a slash leaves only the sessions that match" width="100%">

Press `/` and type part of a name, note, command, folder or computer. `Enter` keeps the filter,
`Esc` clears it.

### Inside a session

<img src="docs/session.png" alt="A session: on top the way back to the dashboard, its name and a copy button, with the terminal below" width="100%">

It is your normal shell with a slim bar on top. The bar's line takes the color of what happened:
here, red for the tests that failed.

| To | Do |
|---|---|
| Go back to the dashboard | click `‹ sessions` |
| Leave it running | `Ctrl + \`, or just close the window |
| Scroll back | wheel or trackpad; start typing to return |
| Copy | drag over the text; it is copied when you let go |
| See its command, folder and times | point at its name |
| Find, paste, rename, add a note, pin, split | right-click |

vim, htop and other programs that use the mouse still get it.

### Your other computers

<img src="docs/computer.png" alt="Adding a computer by typing its ssh address at the bottom of the dashboard" width="100%">

Click `+ add a computer` and type what you would give ssh, like `me@gpu-server` or an alias from
`~/.ssh/config`. Its sessions join your dashboard and open like any other.

Those sessions belong to that computer. **Your Mac can sleep, go offline or shut down, and they
keep running.** When you are back, an open session reconnects by itself.

| The other computer | Needs |
|---|---|
| A Mac | Remote Login on (System Settings › General › Sharing), and MyZMX |
| A Linux server | nothing. If it has no zmx, MyZMX offers to put one file in your home folder there; no root needed |

MyZMX uses your own ssh, with your keys and settings.

### Arrange Ghostty's panes

<img src="docs/panes.png" alt="The pane arranger: this tab's splits as a picture, with layouts on top and sessions to drag in from the left" width="100%">

Press `p` to see this tab's splits as a picture. Pick a layout, drag the gaps to resize, and drag
sessions onto panes. `Enter` makes the tab look like the picture; `Esc` changes nothing.

### Let your coding agent look

Tell your agent "the build runs in my zmx session `build`". When it looks for zmx on your Mac, it
finds out how to read that session, run things in it and wait for the result. You don't have to
install anything.

<details>
<summary>The commands, for agents and your own scripts</summary>

<br>

| Command | Does |
|---|---|
| `myzmx ls --json -a` | every session and what it is doing |
| `myzmx read build` | the end of what it printed |
| `myzmx run build make` | run `make` in it; exits as `make` does |
| `myzmx wait build` | wait until its command ends |
| `myzmx send build "text"` | type a line into it |

All take `--host <computer>`. `zmx guide` prints the full instructions. If you'd rather have Claude
Code know them beforehand, `~/MyZMX/install.sh --skill` adds them as a skill; for other agents they
are in [SKILL.md](skills/zmx-sessions/SKILL.md).

</details>

### Start a whole project at once

Put a file called `.zmx` in your project, with one session per line and the command to start in it:

```
web     npm run dev
tests   npm test -- --watch
agent   claude
```

`zmx up` starts them all and `zmx down` ends them. `zmx up --tabs` also opens each in a Ghostty tab.

### See what it costs you

<img src="docs/performance.png" alt="The performance sheet: processor and memory use of MyZMX and zmx, apart from the programs in the sessions" width="100%">

Press `f` to see what MyZMX and zmx use themselves, apart from your programs. With four sessions on
our Linux test machine, the dashboard took about 1% of one core in front and 0.2% in the background.

### Every key, any time

<img src="docs/help.png" alt="The help sheet: every key and command" width="100%">

Press `?` on any screen. The keys along the bottom are buttons too.

## Commands

| Command | Does |
|---|---|
| `zmx` | open the dashboard |
| `zmx a <name>` | start a session, or step back into it |
| `zmx a --host <computer> <name>` | the same, on another computer |
| `zmx ls` / `zmx ls -a` | list this Mac's sessions / every computer's |
| `zmx rename <name> <new name>` | rename it; the old name goes on working |
| `zmx pin <name>` / `zmx unpin <name>` | keep it on top of the dashboard, or not |
| `zmx note <name> <text>` | give it a note (`.` is the session you are in) |
| `zmx k <name>` / `zmx ka` | end a session / all of them |
| `zmx up` / `zmx down` | start / end the sessions in `.zmx` |
| `zmx panes` | arrange this Ghostty tab's panes |
| `myzmx update` | get the latest version |
| `zmx help` | every command and key |

Every other zmx command works as before.

## Settings

Put these in `~/.zshrc`, above the line the installer added.

| Setting | What it does |
|---|---|
| `ZMXUI_AUTOSTART=first` | the dashboard opens only in the first window after Ghostty starts. `always` (default): in every new window, tab and split. `off`: never |
| `ZMXUI_NOTIFY_AFTER=120` | notify only for commands that took this many seconds (30) |
| `ZMXUI_NOTIFY=0` | no notifications |
| `ZMXUI_BAR=0` | no bar on top of sessions |

## Questions

#### Which terminals work?

All the usual ones: Ghostty, VS Code, Terminal, iTerm. Tabs, splits, the pane arranger and the
dashboard opening by itself need Ghostty.

<details>
<summary>Two settings that make VS Code nicer</summary>

```jsonc
"terminal.integrated.rightClickBehavior": "nothing",   // only MyZMX's menu opens
"terminal.integrated.tabs.title": "${sequence}"        // the tab shows the session's name
```

</details>

#### Do sessions survive a restart?

No. They end when the computer they run on shuts down or restarts; sleep only pauses them. For
work that must go on, run it on a computer that stays awake and add that one to your dashboard.

#### Does a new name or a pin last?

As long as the session does, like its note. They belong to the session, so every computer that shows
it shows them too.

#### How is this different from plain `ssh server` in a session?

Plain ssh ends when the connection drops, and what ran in it may end too. The session then says
`disconnected`. With `zmx a --host server name` the session lives on the server and survives.

#### I use zmx inside zmx. Is that a problem?

No. MyZMX notices the one around it. `Ctrl + \` leaves the innermost session first.

#### My sessions on a Linux server vanish when I log out.

Some servers end everything at logout. Ask for `loginctl enable-linger <you>` there.

#### The text is too big or feels crowded.

The size is your terminal's: `Cmd + -` in Ghostty, or `font-size` in its settings.

#### `zmx: command not found`

Open a new window. If it stays, run `~/MyZMX/install.sh --check`.

#### macOS asks whether Ghostty may be controlled.

That is for tabs, splits and the pane arranger. You can change your answer under System Settings ›
Privacy & Security › Automation.

## Contributing

MyZMX is written in Go, with the standard library only. [AGENTS.md](AGENTS.md) explains how it
works and [DESIGN.md](DESIGN.md) why it looks and behaves the way it does. `go test ./...` needs zsh
and python3.

To release, put the version in [CHANGELOG.md](CHANGELOG.md) and in `install.sh` (`MYZMX_VERSION`),
then push a tag like `v1.0.1`; GitHub builds and publishes the rest, which takes a few minutes.

## License

[MIT](LICENSE). zmx is a separate project with its own license.
