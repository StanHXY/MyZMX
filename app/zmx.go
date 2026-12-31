package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/StanHXY/MyZMX/skills"
	"github.com/StanHXY/MyZMX/sys"
)

// The command `zmx` on the user's PATH is a link to MyZMX. In a terminal it is what the README
// says; everything it doesn't know goes to the real zmx, whose place this process takes. A
// program that calls it (an agent, a script) gets zmx as it is, and one thing more: `zmx help`
// starts with how to work with these sessions without a screen. So an agent that is only told
// "it runs in my zmx session build" finds out by itself, with nothing installed for it.

// realZmx is where install.sh puts the official zmx.
var realZmx = filepath.Join(home, ".local/share/myzmx/bin/zmx")

const guideHint = "# Reading, running or waiting in these sessions without a screen, here or on another computer: `zmx guide`"

func AsZmx(args []string, version string) int {
	sub, rest := "", args
	if len(args) > 0 {
		sub, rest = args[0], args[1:]
	}
	tty := sys.IsTerm(os.Stdout) && sys.IsTerm(os.Stdin)
	has := func(flags ...string) bool {
		for _, f := range flags {
			if contains(rest, f) {
				return true
			}
		}
		return false
	}
	if os.Getenv("MYZMX_PLAIN") != "" { // MyZMX on another computer looks in, with a bar of its own
		os.Unsetenv("MYZMX_PLAIN")
		sub = "plain"
	}
	switch sub {
	case "guide":
		fmt.Print(skills.Guide())
		return 0
	case "rename", "pin", "unpin", "note", "up", "down", "panes", "ka", "kill-all", "read":
		return Main(args, version)
	case "k", "kill":
		if len(rest) > 0 && (rest[0] == "-a" || rest[0] == "--all") {
			return cmdKillAll(rest[1:])
		}
		if has("--host", "-H") {
			return cmdKill(rest)
		}
	case "", "ui":
		return cmdDashboard() // or the list, without a terminal
	case "a", "attach":
		if tty || has("--host", "-H") {
			return cmdAttach(rest)
		}
	case "l", "ls", "list":
		if has("-a", "--all", "--json") || tty && len(rest) == 0 {
			return cmdLs(rest)
		}
		if !tty { // on stderr: what reads the list gets the list
			fmt.Fprintln(os.Stderr, guideHint)
			ss, _, _ := Local.sessions()
			for _, s := range ss {
				if s.title() != s.Name {
					fmt.Fprintln(os.Stderr, "# "+s.Name+" is called "+s.title()+" now")
				}
			}
		}
	case "h", "help", "-h", "--help":
		if tty && len(rest) == 0 {
			return cmdHelp()
		}
		if len(rest) == 0 {
			fmt.Print(skills.Guide())
			if len(zmx) > 1 {
				return 0
			}
			fmt.Print("\n# zmx's own commands\n\n")
		}
	}
	argv := append(append([]string{}, zmx...), withIDs(sub, args)...)
	if err := syscall.Exec(argv[0], argv, os.Environ()); err != nil {
		return fail("zmx: " + err.Error())
	}
	return 0
}

// withIDs is a command for zmx itself with the ids of the sessions it names: it knows no others.
func withIDs(sub string, args []string) []string {
	if len(args) < 2 || !takesName[sub] {
		return args
	}
	args = append([]string{}, args...)
	for i, a := range args[1:] {
		if !strings.HasPrefix(a, "-") && a != "." && nameOK.MatchString(a) {
			args[i+1] = Local.idFor(a)
		}
		if !strings.HasPrefix(a, "-") && sub != "k" && sub != "kill" { // the rest is the command
			break
		}
	}
	return args
}

var takesName = map[string]bool{"a": true, "attach": true, "r": true, "run": true, "s": true, "send": true, "k": true, "kill": true,
	"hi": true, "history": true, "w": true, "wait": true, "t": true, "tail": true, "get": true, "set": true, "clear": true}
