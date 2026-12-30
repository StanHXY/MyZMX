package app

import (
	"bytes"
	"crypto/rand"
	hexa "encoding/hex"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/StanHXY/MyZMX/sys"
)

// Only the outermost MyZMX draws. One started inside a session it shows (typed there, or on
// a server reached by ssh from there) finds the outer one and leaves the screen to it.
//
// They talk through the terminal, so it works across ssh, sudo and containers, where
// variables are lost: a private OSC, `ESC ] 7777 ; zmxui ; ... BEL`. The inner one asks
// (ping) and at the same time asks the terminal what it is (DA1), which every terminal
// answers: whichever answer comes first settles it at once.
//
//	ping                        -> ok;<token>;<machine>;<session>
//	<token>;dashboard           go to the dashboard
//	<token>;panes               arrange the panes
//	<token>;attach:<name>       show another session of the same machine
//	<token>;guest:<name>        a session of a further machine is now shown inside this one
//	<token>;guest:              and now it isn't
//	leave                       (outer to inner) Ctrl+\ was pressed: leave that session
//
// The token is new for every view, so text that merely contains such a sequence (a log, a
// file, a hostile server's banner) can't move the screen.
const oscHead = "\x1b]7777;zmxui;"

func osc(s string) string { return oscHead + s + "\a" }

func newToken() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hexa.EncodeToString(b)
}

type outer struct{ token, machine, session string }

func (o *outer) tell(what string) {
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		tty.WriteString(osc(o.token + ";" + what))
		tty.Close()
	}
}

// nested is the MyZMX of another machine that shows this one, when there is one: it is told
// what we show, and passes Ctrl+\ on to us first.
var nested *outer

func tellNested(what string) {
	if nested != nil {
		nested.tell("guest:" + what)
	}
}

// findOuter is the MyZMX around this terminal, or nil.
func findOuter() *outer {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	defer tty.Close()
	old, err := sys.GetTerm(tty)
	if err != nil {
		return nil
	}
	sys.SetTerm(tty, sys.Raw(old, 1))
	defer sys.SetTerm(tty, old)
	tty.WriteString(osc("ping") + "\x1b[c")
	wait := 400 * time.Millisecond
	if os.Getenv("SSH_CONNECTION") != "" {
		wait = 2 * time.Second
	}
	var got []byte
	var found *outer
	buf := make([]byte, 512)
	for end := time.Now().Add(wait); time.Now().Before(end); {
		n, err := syscall.Read(int(tty.Fd()), buf)
		if err != nil && err != syscall.EINTR {
			break
		}
		got = append(got, buf[:max(n, 0)]...)
		if i := bytes.Index(got, []byte(oscHead+"ok;")); i >= 0 && found == nil {
			if body, _, ok := bytes.Cut(got[i+len(oscHead):], []byte("\a")); ok {
				if f := strings.Split(string(body), ";"); len(f) >= 4 {
					found = &outer{f[1], f[2], f[3]}
				}
			}
		}
		if i := bytes.Index(got, []byte("\x1b[?")); i >= 0 && bytes.IndexByte(got[i:], 'c') > 0 {
			break // the terminal's own answer: anything around us has had its say
		}
	}
	return found
}

// guest shows a session inside another MyZMX: no bar, no menus, only its bytes, and the
// outer one told, so its bar says where we are and Ctrl+\ comes to us first.
func guest(o *outer, m *Machine, name string, argv []string) int {
	size, _ := sys.GetSize(os.Stdout)
	cmd := command(argv)
	pty, err := sys.Start(cmd, int(max(size.Rows, 2)), int(max(size.Cols, 10)))
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	old, _ := sys.GetTerm(os.Stdin)
	sys.SetTerm(os.Stdin, sys.Raw(old, 0))
	defer sys.SetTerm(os.Stdin, old)
	label := name
	if !m.local() {
		label = m.Name + " › " + name
	}
	o.tell("guest:" + label)
	defer o.tell("guest:")
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for range winch {
			if s, err := sys.GetSize(os.Stdout); err == nil {
				sys.SetSize(pty, int(s.Rows), int(s.Cols))
			}
		}
	}()
	go func() {
		buf, leave := make([]byte, 65536), []byte(osc("leave"))
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				pty.Write(bytes.ReplaceAll(buf[:n], leave, []byte{0x1c}))
			}
			if err != nil {
				pty.Write([]byte{0x1c})
				return
			}
		}
	}()
	buf := make([]byte, 65536)
	for {
		n, err := pty.Read(buf)
		os.Stdout.Write(buf[:n])
		if err != nil {
			break
		}
	}
	cmd.Wait()
	os.Stdout.WriteString("\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1004l\x1b[?1l\x1b[?1049l\x1b[?25h\x1b[0m\r\n")
	return 0
}
