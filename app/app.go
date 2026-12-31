package app

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	"github.com/StanHXY/MyZMX/sys"
)

// One MyZMX per window; the dashboard, a session and the pane arranger take turns in it.
// The alternate screen is held for the whole visit, so nothing flashes in between.

func interactive() bool { return sys.IsTerm(os.Stdin) && sys.IsTerm(os.Stdout) }

func visit(view string, m *Machine, name, title string, args []string) int {
	sc, err := openScreen()
	if err != nil {
		fmt.Fprintln(os.Stderr, "MyZMX:", err)
		return 1
	}
	orders := make(chan order, 8)
	stop := listen(orders)
	home, back := view == "dashboard", ""
	bin, note := "", ""
	var last *outcome
	defer tellNested("")
	for view != "" {
		tellNested(map[string]string{"dashboard": "MyZMX", "panes": "MyZMX", "session": cmp.Or(title, name)}[view])
		switch view {
		case "panes":
			here := &order{Show: "shell"}
			if back == "session" {
				here = &order{"session", m.Name, name}
			} else if back == "dashboard" {
				here = &order{Show: "dashboard"}
			}
			ok, what, problems := newArranger(sc, here).run()
			note = problems
			switch {
			case !ok:
				view = ""
			case what != nil && what.Show == "session":
				if m = findMachine(what.Machine); m == nil {
					m = Local
				}
				name, title, args, bin, view, home = what.Name, "", []string{what.Name}, "", "session", true
			case what != nil && what.Show == "dashboard":
				view = "dashboard"
			case what != nil:
				view = ""
			default:
				view = back
			}
		case "dashboard":
			o := newDashboard(sc, name, note, orders).run()
			note, view = "", ""
			switch o.do {
			case "panes":
				view, back = "panes", "dashboard"
			case "attach":
				m, name, title, args, bin, view, home = o.m, o.name, o.title, []string{o.name}, o.bin, "session", true
			}
		case "session":
			h := &host{screen: sc, m: m, name: name, title: title, bin: bin, args: args, orders: orders}
			if note != "" {
				h.say(note)
			}
			o := h.run()
			name, title, note = h.name, h.called(), ""
			switch o.do {
			case "dashboard":
				view = "dashboard"
			case "panes":
				view, back = "panes", "session"
			case "attach":
				m, name, title, args, bin = o.m, o.name, "", []string{o.name}, ""
			case "gone":
				view = ""
			case "shell":
				view, last = "", &outcome{do: "detached", m: m, name: name, title: title}
			default: // left, or over
				if home {
					view, note = "dashboard", title+" keeps running in the background"
					if o.do == "ended" {
						note = title + " ended"
					}
					if o.note != "" {
						note = o.note
					}
				} else {
					o.title = title
					view, last = "", &o
				}
			}
		}
	}
	stop()
	sc.close()
	if last != nil {
		farewell(last)
	}
	return 0
}

func farewell(o *outcome) {
	if o.do == "ended" {
		say := o.title + " ended"
		if o.note != "" {
			say = o.note
		}
		fmt.Println("  " + faint.f + say + reset)
		return
	}
	host := ""
	if !o.m.local() {
		host = "--host " + o.m.Name + " "
	}
	fmt.Println("  " + text.f + bold + o.title + reset + faint.f + " keeps running    " + reset + text.f + "zmx a " + host + o.title + reset + faint.f + " to come back" + reset)
}

// around is the MyZMX this one was started inside of, if there is one to leave things to.
func around() *outer {
	if !interactive() {
		return nil
	}
	if o := findOuter(); o != nil && os.Getenv("ZMXUI_BAR") != "0" {
		return o
	}
	return nil
}

func cmdDashboard() int {
	if !interactive() {
		return cmdLs(nil)
	}
	if o := around(); o != nil && o.machine == Local.id() {
		o.tell("dashboard")
		return 0
	} else {
		nested = o
	}
	return visit("dashboard", Local, "", "", nil)
}

func cmdPanes() int {
	if !interactive() {
		fmt.Fprintln(os.Stderr, "zmx panes needs a Ghostty window")
		return 1
	}
	if o := around(); o != nil { // the splits are the outermost window's, wherever we are
		o.tell("panes")
		return 0
	}
	return visit("panes", Local, "", "", nil)
}

// takeHost takes `--host <name>` out of the arguments.
func takeHost(args []string) (*Machine, []string, error) {
	m := Local
	var rest []string
	for i := 0; i < len(args); i++ {
		name, eq := strings.CutPrefix(args[i], "--host=")
		if !eq {
			if args[i] != "--host" && args[i] != "-H" {
				rest = append(rest, args[i])
				continue
			}
			if i++; i >= len(args) {
				return nil, nil, fmt.Errorf("--host needs a computer's name")
			}
			name = args[i]
		}
		if m = findMachine(name); m == nil {
			return nil, nil, fmt.Errorf("no computer called %s; add it in the dashboard with m", name)
		}
	}
	return m, rest, nil
}

// nameIn is the session's name among attach's arguments: the first that is no option.
func nameIn(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--labels" || args[i] == "-l" {
			i++
		} else if !strings.HasPrefix(args[i], "-") {
			return args[i]
		}
	}
	return ""
}

// renamed is attach's arguments with another name for the session.
func renamed(args []string, name, id string) []string {
	args = append([]string{}, args...)
	for i, a := range args {
		if a == name && nameIn(args[:i+1]) == name {
			args[i] = id
			break
		}
	}
	return args
}

func cmdAttach(args []string) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	name := nameIn(args)
	if name == "" || !interactive() || os.Getenv("ZMXUI_BAR") == "0" {
		if name != "" {
			args = renamed(args, name, m.idFor(name))
		}
		return through(m.attachArgv("", args))
	}
	o, title := around(), name
	if m.local() || o != nil { // otherwise the view asks, once it is connected
		id := m.idFor(name)
		name, args = id, renamed(args, name, id)
	}
	switch {
	case o == nil && os.Getenv("ZMX_SESSION") != "" && m.local():
		return through(m.attachArgv("", args)) // zmx itself is around us, with no MyZMX: its rules
	case o == nil:
		return visit("session", m, name, title, args)
	case o.machine == m.id() && o.session == name:
		return fail("this is " + title + " already")
	case o.machine == m.id():
		o.tell("attach:" + name)
		return 0
	case !m.local() && m.id() == "": // not known yet who that is; ask
		if m.sessions(); o.machine == m.id() && o.session == name {
			return fail("this is " + title + " on " + m.Name + " already")
		} else if o.machine == m.id() {
			o.tell("attach:" + name)
			return 0
		}
	}
	if os.Getenv("ZMX_SESSION") == name && m.local() {
		return fail("this is " + title + " already")
	}
	return guest(o, m, title, m.attachArgv("", args))
}

// through gives the terminal to a command and returns its exit code.
func through(argv []string) int {
	cmd := command(argv)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil {
			return cmd.ProcessState.ExitCode()
		}
		return fail(err.Error())
	}
	return 0
}

func fail(why string) int {
	fmt.Fprintln(os.Stderr, "  "+dim.f+why+reset)
	return 1
}

const usage = `MyZMX: persistent terminal sessions, on this computer and others.

  myzmx                              the dashboard
  myzmx ls [-a]                      list sessions; -a on every computer
  myzmx attach [--host <pc>] <name>  start or enter one
  myzmx kill-all [--host <pc>] [-y]  kill every session
  myzmx note <name|.> [text]         show or set a session's note
  myzmx rename <name|.> <new name>   the old name goes on working
  myzmx pin <name|.>...              keep on top of the dashboard; unpin undoes it
  myzmx up [file] [--tabs]           start the sessions a .zmx file lists
  myzmx down [file] [-y]             kill them
  myzmx panes                        arrange this Ghostty tab's splits
  myzmx help                         every command and key
  myzmx update                       get the latest version
  myzmx version

For scripts and agents, all with --host <pc> too:

  myzmx ls --json [-a]               every session and what it is doing
  myzmx read [-n 200] <name>         the end of what it printed
  myzmx run [-d] <name> <command>    run it there; exits as the command does
  myzmx wait <name>                  until its command ends; exits as that does
  myzmx send <name> <text>           type a line into it (--keys ctrl-c, esc, up…)
  myzmx kill <name>...               end it
`

func Main(args []string, version string) int {
	sub := ""
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "", "ui":
		return cmdDashboard()
	case "ls", "l", "list":
		return cmdLs(args)
	case "a", "attach":
		return cmdAttach(args)
	case "ka", "kill-all":
		return cmdKillAll(args)
	case "read":
		return cmdRead(args)
	case "send":
		return cmdSend(args)
	case "run":
		return cmdRun(args)
	case "wait":
		return cmdWait(args)
	case "kill", "k":
		return cmdKill(args)
	case "note":
		return cmdNote(args)
	case "rename":
		return cmdRename(args)
	case "pin", "unpin":
		return cmdPin(args, sub == "pin")
	case "up":
		return cmdUp(args)
	case "down":
		return cmdDown(args)
	case "panes":
		return cmdPanes()
	case "help":
		return cmdHelp()
	case "update":
		return cmdUpdate(version)
	case "version", "--version":
		fmt.Println("MyZMX", version)
		return 0
	case "-h", "--help":
		fmt.Print(usage)
		return 0
	}
	fmt.Fprint(os.Stderr, usage)
	return 2
}
