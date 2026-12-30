package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/StanHXY/MyZMX/sys"
)

// ---------------------------------------------------------------- zmx ls

func cmdLs(args []string) int {
	every := []*Machine{Local}
	if contains(args, "-a") || contains(args, "--all") {
		every = loadMachines()
	}
	if contains(args, "--json") {
		return lsJSON(every)
	}
	snaps := make([]snap, len(every))
	var wg sync.WaitGroup
	for i, m := range every {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ss, raw, err := m.sessions()
			snaps[i] = snap{ss, raw, err}
		}()
	}
	wg.Wait()
	var out strings.Builder
	if snaps[0].err == errFormat {
		fmt.Println(snaps[0].raw)
		return 0
	}
	withRunning(snaps[0].sessions)
	w := 100
	if z, err := sys.GetSize(os.Stdout); err == nil && z.Cols > 0 {
		w = int(z.Cols)
	}
	w = max(56, min(w, 120))
	var all []*Session
	for _, s := range snaps {
		all = append(all, s.sessions...)
	}
	count := tally(all)
	fmt.Fprintln(&out, "  "+joined(append(append(brand(), span{"", "     "}), count...)))
	fmt.Fprintln(&out, line.f+rep("─", w)+reset)
	nameW, whatW, upW := 4, 0, 0
	for _, s := range all {
		_, cmd, when, exit := s.status()
		nameW = max(nameW, min(24, width(s.Name)))
		whatW = max(whatW, min(w*2/5, width(cmd+exit+when)+4))
		upW = max(upW, width(s.uptime()))
	}
	here := os.Getenv("ZMX_SESSION")
	for i, m := range every {
		sn := snaps[i]
		if len(every) > 1 {
			say := ""
			if sn.err != nil {
				say = sn.err.Error()
			} else if len(sn.sessions) == 0 {
				say = "no sessions"
			}
			fmt.Fprintln(&out, "\n  "+dim.f+bold+m.title()+reset+"   "+faint.f+clip(say, w-20)+reset)
		} else if sn.err != nil {
			fmt.Fprintln(&out, "  "+dim.f+sn.err.Error()+reset)
		} else if len(sn.sessions) == 0 {
			fmt.Fprintln(&out, "  "+dim.f+"No sessions yet."+reset+faint.f+"   zmx a <name> starts one"+reset)
		}
		for _, s := range sn.sessions {
			k, cmd, when, exit := s.status()
			if cmd == "" {
				cmd = marks[k].word
			}
			tail := ""
			if exit != "" {
				tail += red.f + "  " + exit
			}
			if when != "" {
				tail += faint.f + "  " + when
			}
			cmd = clip(cmd, max(8, whatW-width(exit+when)-4))
			row := "    " + marks[k].c.f + marks[k].glyph + reset + "  " + bright.f + bold + pad(clip(s.Name, nameW), nameW) + reset + "   " +
				dim.f + cmd + tail + reset + rep(" ", whatW-width(cmd+exit+when)-2*btoi(exit != "")-2*btoi(when != "")) + "   " +
				faint.f + rep(" ", upW-width(s.uptime())) + s.uptime() + reset
			room := w - 4 - 3 - nameW - 3 - whatW - 3 - upW - 3
			at := faint.f + clipLeft(s.M.short(s.Cwd), max(0, room))
			if n := s.note(); n != "" {
				at = text.f + clip(n, max(0, room))
			}
			if s.Name == here && m.local() {
				at = blue.f + "you are here"
			}
			fmt.Fprintln(&out, row+"   "+at+reset)
		}
	}
	if sys.IsTerm(os.Stdout) {
		fmt.Print(out.String())
	} else {
		fmt.Println(plain(out.String()))
	}
	return 0
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------------------------------------------------------------- killing

// confirm asks in red before killing. Return does it; anything else, Ctrl+C, or nobody
// there to answer (a script, a closed pipe) doesn't.
func confirm(q string) bool {
	fmt.Print("  " + red.f + bold + q + reset + faint.f + "   ⏎ kill   ctrl+c cancel " + reset)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	line := make(chan string, 1)
	go func() { s, _ := bufio.NewReader(os.Stdin).ReadString('\n'); line <- s }()
	select {
	case s := <-line:
		t := strings.ToLower(strings.TrimSpace(s))
		if strings.HasSuffix(s, "\n") && (t == "" || t == "y" || t == "yes") {
			return true
		}
		if s == "" {
			fmt.Println()
		}
	case <-sig:
		fmt.Println()
	}
	fmt.Println("  " + dim.f + "Nothing killed." + reset)
	return false
}

func sure(args []string) bool { return contains(args, "-y") || contains(args, "--yes") }

func killed(m *Machine, ss []*Session) int {
	bad := m.kill(ss)
	fmt.Println("  " + dim.f + "Killed " + plural(len(ss)-len(bad), "session") + "." + reset)
	if len(bad) > 0 {
		return fail("couldn't kill " + strings.Join(bad, ", "))
	}
	return 0
}

func cmdKillAll(args []string) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	ss, raw, err := m.sessions()
	if err == errFormat {
		fmt.Println(raw)
		return 1
	} else if err != nil {
		return fail(err.Error())
	}
	if len(ss) == 0 {
		fmt.Println("  " + dim.f + "No sessions." + reset)
		return 0
	}
	where := ""
	if !m.local() {
		where = " on " + m.Name
	}
	if !sure(args) && !confirm("Kill "+plural(len(ss), "session")+where+"?  "+names(ss)) {
		return 1
	}
	return killed(m, ss)
}

func names(ss []*Session) string {
	var ns []string
	for _, s := range ss {
		ns = append(ns, s.Name)
	}
	return strings.Join(ns, ", ")
}

// ---------------------------------------------------------------- zmx note

func cmdNote(args []string) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	if len(args) == 0 {
		fmt.Println(`usage: zmx note [--host <pc>] <name|.> [text...]   ("" clears it)`)
		return 2
	}
	name := args[0]
	if name == "." {
		if name = os.Getenv("ZMX_SESSION"); name == "" {
			return fail(`"." is the session you're in, and this shell isn't in one`)
		}
	}
	ss, _, err := m.sessions()
	if err != nil {
		return fail(err.Error())
	}
	for _, s := range ss {
		if s.Name != name {
			continue
		}
		if len(args) == 1 {
			n := text.f + s.note()
			if s.note() == "" {
				n = faint.f + "no note"
			}
			fmt.Println("  " + bright.f + bold + name + reset + "   " + n + reset)
			return 0
		}
		t := strings.Join(args[1:], " ")
		if err := m.setNote(s, t); err != nil {
			return fail("couldn't set the note: " + err.Error())
		}
		did := "note saved for "
		if strings.TrimSpace(t) == "" {
			did = "note cleared for "
		}
		fmt.Println("  " + faint.f + did + reset + bright.f + bold + name + reset)
		return 0
	}
	return fail("no session called " + name)
}

// ---------------------------------------------------------------- zmx up, zmx down

// A .zmx file lists the sessions a project needs, one to a line: a name, then optionally
// the command to start in it. Blank lines and # comments are fine.
type wantedSession struct{ name, cmd string }

func readUp(args []string) (dir string, list []wantedSession, err error) {
	p := ".zmx"
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			p = a
			break
		}
	}
	if st, e := os.Stat(p); e == nil && st.IsDir() {
		p = filepath.Join(p, ".zmx")
	}
	p, _ = filepath.Abs(p)
	b, e := os.ReadFile(p)
	if e != nil {
		return "", nil, fmt.Errorf("no .zmx here (%s)", p)
	}
	for i, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		name, cmd := l, ""
		if j := strings.IndexAny(l, " \t"); j >= 0 {
			name, cmd = l[:j], strings.TrimSpace(l[j:])
		}
		if !nameOK.MatchString(name) {
			return "", nil, fmt.Errorf("line %d: %q isn't a session name (letters, digits, . _ -)", i+1, name)
		}
		list = append(list, wantedSession{name, cmd})
	}
	return filepath.Dir(p), list, nil
}

func cmdUp(args []string) int {
	dir, list, err := readUp(args)
	if err != nil {
		return fail("zmx up: " + err.Error())
	}
	ss, _, _ := Local.sessions()
	have, w := map[string]bool{}, 4
	for _, s := range ss {
		have[s.Name] = true
	}
	for _, x := range list {
		w = max(w, width(x.name))
	}
	started, bad := 0, 0
	for _, x := range list {
		c, glyph, say, sc := faint, "●", "already running", dim
		if !have[x.name] {
			if err := startSession(x.name, x.cmd, dir); err != nil {
				bad++
				glyph, say = "×", err.Error()
			} else {
				started++
				if c, sc, say = green, text, x.cmd; say == "" {
					say = "a shell"
				}
			}
		}
		fmt.Println("  " + c.f + glyph + reset + "   " + bright.f + bold + pad(x.name, w) + reset + "   " + sc.f + say + reset)
	}
	if contains(args, "--tabs") {
		var cs []string
		for _, x := range list {
			cs = append(cs, tabCommand(Local, x.name))
		}
		if err := openIn("tab", "", cs...); err != nil {
			fail("couldn't open tabs: " + err.Error())
		}
	}
	fmt.Println("  " + faint.f + itoa(started) + " started   zmx to see them" + reset)
	return btoi(bad > 0)
}

func cmdDown(args []string) int {
	_, list, err := readUp(args)
	if err != nil {
		return fail("zmx down: " + err.Error())
	}
	ss, _, _ := Local.sessions()
	var mine []*Session
	for _, x := range list {
		for _, s := range ss {
			if s.Name == x.name {
				mine = append(mine, s)
			}
		}
	}
	if len(mine) == 0 {
		fmt.Println("  " + dim.f + "none of them is running" + reset)
		return 0
	}
	if !sure(args) && !confirm("Kill "+names(mine)+"?") {
		return 1
	}
	return killed(Local, mine)
}

// ---------------------------------------------------------------- for scripts and agents

// Everything a program needs without a screen: `ls --json`, read, send, run, wait, kill. They
// work the same on every computer and for either keeper; skills/zmx-sessions teaches them.

type sessionJSON struct {
	Computer string `json:"computer"`
	Name     string `json:"name"`
	State    string `json:"state"` // running, done, failed, idle, unreachable
	Command  string `json:"command,omitempty"`
	Exit     *int   `json:"exit,omitempty"`
	Seconds  int64  `json:"seconds,omitempty"` // running for, or ended ago
	Note     string `json:"note,omitempty"`
	Folder   string `json:"folder,omitempty"`
	Viewers  int    `json:"viewers"`
}

func (s *Session) json() sessionJSON {
	k, cmd, _, _ := s.status()
	j := sessionJSON{Computer: s.M.Name, Name: s.Name, State: marks[k].word, Command: cmd, Note: s.note(), Folder: s.Cwd, Viewers: atoi(s.Clients)}
	if t := atoi(s.Labels["t"]); t > 0 && k != idle {
		j.Seconds = max(0, s.M.now().Unix()-int64(t))
	}
	if x, err := strconv.Atoi(s.Labels["x"]); err == nil && (k == done || k == failed) {
		j.Exit = &x
	}
	return j
}

func lsJSON(every []*Machine) int {
	out, bad := []sessionJSON{}, 0
	for _, m := range every {
		ss, _, err := m.sessions()
		if err != nil {
			fmt.Fprintln(os.Stderr, m.Name+": "+err.Error())
			bad = 1
		}
		if m.local() {
			withRunning(ss)
		}
		for _, s := range ss {
			out = append(out, s.json())
		}
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
	return bad
}

func find(m *Machine, name string) (*Session, error) {
	ss, _, err := m.sessions()
	if err != nil {
		return nil, err
	}
	for _, s := range ss {
		if s.Name == name {
			return s, nil
		}
	}
	return nil, fmt.Errorf("no session called %s", name)
}

// takeFlag takes `flag value` out of the arguments before the session's name.
func takeFlag(args []string, flag, def string) (string, []string) {
	for i := 0; i+1 < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		if args[i] == flag {
			return args[i+1], append(append([]string{}, args[:i]...), args[i+2:]...)
		}
	}
	return def, args
}

func cmdRead(args []string) int { // the end of what it printed, as text
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	n, args := takeFlag(args, "-n", "200")
	screen := len(args) > 0 && args[0] == "--screen"
	if screen {
		args = args[1:]
	}
	if len(args) != 1 {
		return fail("usage: myzmx read [--host <pc>] [-n <lines>] [--screen] <name>")
	}
	s, err := find(m, args[0])
	if err != nil {
		return fail(err.Error())
	}
	ls := strings.Split(plain(m.history(s, screen)), "\n")
	if k := atoi(n); k > 0 && len(ls) > k {
		ls = ls[len(ls)-k:]
	}
	fmt.Println(strings.Join(ls, "\n"))
	return 0
}

// typeInto types into a session as if at its keyboard.
func typeInto(s *Session, keys string) error {
	help, _, _ := s.M.zmx(s.Bin, 8*time.Second, "help")
	if strings.Contains(help, "[s]end") || s.Bin == "agent" || strings.HasSuffix(s.Bin, "/myzmx/agent") || s.M.local() && len(zmx) > 1 {
		if _, errs, err := s.M.zmx(s.Bin, 8*time.Second, "send", s.Name, keys); err != nil {
			return errors.New(firstLine(errs, "couldn't type into it"))
		}
		return nil
	}
	return visitSession(s.M, s.Bin, []string{s.Name}, "", keys) // a zmx without send
}

func cmdSend(args []string) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	keys := len(args) > 0 && args[0] == "--keys"
	if keys {
		args = args[1:]
	}
	if len(args) < 2 {
		return fail("usage: myzmx send [--host <pc>] [--keys] <name> <text...>   (Return is added, unless --keys)")
	}
	s, err := find(m, args[0])
	if err != nil {
		return fail(err.Error())
	}
	t := strings.Join(args[1:], " ")
	if keys {
		t = keysOf(t)
	} else {
		t += "\r"
	}
	if err := typeInto(s, t); err != nil {
		return fail(err.Error())
	}
	return 0
}

// keysOf reads ctrl-c, esc, enter, tab, up, down, left, right among the words of --keys.
func keysOf(t string) string {
	out := ""
	for _, w := range strings.Fields(t) {
		if c, ok := strings.CutPrefix(w, "ctrl-"); ok && len(c) == 1 {
			out += string(rune(c[0] & 0x1f))
		} else if k := map[string]string{"esc": "\x1b", "enter": "\r", "tab": "\t", "space": " ", "up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D"}[w]; k != "" {
			out += k
		} else {
			out += w
		}
	}
	return out
}

func cmdRun(args []string) int { // a command in a session, made if need be; then what it came to
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	limit, args := takeFlag(args, "--timeout", "0")
	detached := len(args) > 0 && args[0] == "-d"
	if detached {
		args = args[1:]
	}
	if len(args) < 2 {
		return fail("usage: myzmx run [--host <pc>] [--timeout <seconds>] [-d] <name> <command...>")
	}
	name, line := args[0], strings.Join(args[1:], " ")
	if !nameOK.MatchString(name) {
		return fail("a name: letters, digits and . _ - only")
	}
	s, err := find(m, name)
	before := ""
	switch {
	case err == nil:
		if k, cmd, _, _ := s.status(); k == running {
			return fail(name + " is busy with: " + cmd)
		}
		before = s.Labels["t"]
		err = typeInto(s, line+"\r")
	case m.id() != "" && strings.HasPrefix(err.Error(), "no session"):
		dir := ""
		if m.local() {
			dir, _ = os.Getwd()
		}
		err = visitSession(m, "", []string{name}, dir, line+"\r")
	}
	if err != nil {
		return fail(err.Error())
	}
	if detached {
		return 0
	}
	return await(m, name, before, atoi(limit))
}

func cmdWait(args []string) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	limit, args := takeFlag(args, "--timeout", "0")
	if len(args) != 1 {
		return fail("usage: myzmx wait [--host <pc>] [--timeout <seconds>] <name>")
	}
	return await(m, args[0], "", atoi(limit))
}

// await waits for a session's command to end and returns its exit code, or 124 when the time
// is up, as timeout(1) does. `before` is the time stamp of the command before it.
func await(m *Machine, name, before string, limit int) int {
	began := time.Now()
	for {
		s, err := find(m, name)
		if err != nil {
			return fail(err.Error())
		}
		k, cmd, _, _ := s.status()
		fresh := before == "" || s.Labels["t"] != before
		switch {
		case fresh && (k == done || k == failed):
			code := atoi(s.Labels["x"])
			fmt.Fprintf(os.Stderr, "%s: %s: exit %d\n", name, cmd, code)
			if s.Labels["x"] == "" { // bash and sh don't tell
				fmt.Fprintln(os.Stderr, name+"'s shell doesn't report exit codes; read its output")
			}
			return code
		case k != running && time.Since(began) > 3*time.Second: // over before it could be seen
			fmt.Fprintln(os.Stderr, name+" runs nothing now")
			return atoi(s.Labels["x"])
		case limit > 0 && time.Since(began) > time.Duration(limit)*time.Second:
			fmt.Fprintln(os.Stderr, name+" is still running "+cmd)
			return 124
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func cmdKill(args []string) int {
	m, args, err := takeHost(args)
	if err != nil {
		return fail(err.Error())
	}
	code := 0
	for _, name := range args {
		s, err := find(m, name)
		if err == nil {
			if bad := m.kill([]*Session{s}); len(bad) > 0 {
				err = errors.New(bad[0])
			}
		}
		if err != nil {
			code = fail(err.Error())
		}
	}
	return code
}

// startSession makes a session the way `zmx a` does (the login shell), types the command
// into it and leaves: when the command ends, the session is still there to come back to.
func startSession(name, cmd, dir string) error {
	if cmd != "" {
		cmd += "\r"
	}
	return visitSession(Local, "", []string{"--labels", "zmxui_up=" + b64(dir), name}, dir, cmd)
}

// visitSession attaches in a terminal nobody sees, types, and leaves.
func visitSession(m *Machine, bin string, args []string, dir, keys string) error {
	c := command(m.attachArgv(bin, args))
	c.Dir = dir
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "ZMX_SESSION=") {
			c.Env = append(c.Env, e)
		}
	}
	c.Env = append(c.Env, "ZMXUI_NO_AUTOSTART=1")
	pty, err := sys.Start(c, 40, 120)
	if err != nil {
		return err
	}
	defer pty.Close()
	out := make(chan []byte, 64)
	go func() {
		defer close(out)
		for {
			b := make([]byte, 65536)
			n, err := pty.Read(b)
			if n > 0 {
				out <- b[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	quiet := func(most time.Duration) bool { // it printed something, then went quiet
		end, still := time.After(most), (<-chan time.Time)(nil)
		for {
			select {
			case b, ok := <-out:
				if !ok {
					return false
				}
				if len(bytes.TrimSpace(b)) > 0 {
					still = time.After(150 * time.Millisecond)
				}
			case <-still:
				return true
			case <-end:
				return true
			}
		}
	}
	if !quiet(3 * time.Second) {
		c.Wait()
		return fmt.Errorf("zmx attach ended right away")
	}
	if keys != "" {
		pty.Write([]byte(keys))
		quiet(500 * time.Millisecond)
	}
	pty.Write([]byte{0x1c}) // the session keeps running
	done := make(chan bool)
	go func() { c.Wait(); close(done) }()
	go func() {
		for range out {
		}
	}()
	for _, sig := range []syscall.Signal{0, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGKILL} {
		c.Process.Signal(sig)
		select {
		case <-done:
			return nil
		case <-time.After(3 * time.Second):
		}
	}
	return nil
}
