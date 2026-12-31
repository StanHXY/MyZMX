---
name: zmx-sessions
description: Read, run and manage the user's persistent terminal sessions (zmx, MyZMX) from the command line, on this computer or another one. Use when the user names a session ("look at `build`", "why did tests fail in api"), pastes a session ID, asks what is running, or when work must outlive this conversation (dev servers, long builds, training runs, watchers).
---

# zmx sessions

A session is a terminal that keeps running with nobody attached. Its ID is the name it was made
with. The user can rename it; both names work in every command, and the ID never changes. The user
watches the same sessions in a dashboard, so a session is a place you share: what you type
there, they see, and what they left there is theirs.

You work with sessions through `myzmx`, one command at a time. It prints plain text and exits
like any program. The dashboard and `attach` are for people: they take over the terminal and
would hang you, so never start them. (`zmx` is there too, for what MyZMX doesn't know;
`zmx guide` prints this text.)

## Look, then act

Begin with what is there:

    myzmx ls --json -a

One entry per session on every computer the user added: `computer`, `name`, `id`, `state` (running,
done, failed, idle, unreachable), `command`, `exit`, `seconds` (running for, or since it
ended), `folder`, `note`, `pinned` (kept on top by the user), `viewers` (windows showing it now). Without `-a`, only this computer.

    myzmx read build            # the last 200 lines it printed; -n 50 for fewer
    myzmx read --screen vim     # only what is on its screen, for full-screen programs

This is the evidence. When the user asks about a session, read it before you explain it.

## Run

    myzmx run api npm test      # runs it there, returns when it ends, exits as it did
    myzmx run -d dev npm run dev   # returns at once; it goes on
    myzmx wait --timeout 60 build  # until it ends; 124 when the time is up

`run` makes the session if there is none, in your current folder, and refuses one that is
busy. It doesn't print the output: `read` it after. The session's shell stays, with its
folder and environment, so later commands continue where the last one stopped.

A session is worth it when the work should outlive you or the user should be able to look in.
For anything quick, run it yourself as usual.

    myzmx send dev rs              # types a line into what is running
    myzmx send --keys dev ctrl-c   # presses keys: ctrl-c esc enter tab up down left right

After typing, read again: you only know what happened from what it printed.

## Other computers

Every command takes `--host <computer>` first, with the name from `ls`:

    myzmx read --host studio train

Sessions belong to the computer they run on. They go on when this one sleeps or disconnects,
so a failed connection says nothing about the work: try again before concluding anything.

## What is not yours

Read freely. Before you type into, stop or kill a session you didn't start, be sure the user
meant that one; if it isn't plain from what they asked, ask. `viewers` above 0 means someone
may be typing there right now.

`myzmx kill <name>` ends a session and everything in it, for good. Kill what you started once
it has no more use, and nothing else unasked.

Name sessions for what they do (`api`, `tests`), and say so in the note, which the user sees
in the dashboard: `myzmx note api "waiting for your review"`. When you leave something
running, tell them its name.

## When it doesn't work

- `myzmx: command not found`: it is at `~/.local/bin/myzmx`, unless MyZMX isn't installed.
- The exit code is only known where the session's shell is zsh with MyZMX; elsewhere `run` and
  `wait` say so, and the output has to tell.
- `myzmx --help` lists everything.
