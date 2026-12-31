// Package agent keeps shells running on a machine that has nothing for it: a plain Linux
// server reached over ssh. It is one static program, started by that user, no root, no
// install. It speaks zmx's command line (attach, ls, get, set, kill, history, detach), so
// the rest of MyZMX treats both the same.
//
// Each session is a process of its own: a shell in a pty, a model of its screen, and a
// Unix socket. Whoever attaches gets the scrollback and the screen as they are; when the
// connection goes (Ctrl+\, a closed laptop, a dead ssh), the session doesn't notice.
package agent

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/StanHXY/MyZMX/sys"
	"github.com/StanHXY/MyZMX/vt"
)

const scrollback = 2000 // lines a new view is given

var nameOK = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ---------------------------------------------------------------- frames on the socket

const (
	msgInput  = 'i' // to the shell, from a view
	msgType   = 't' // to the shell, from nobody who looks
	msgSize   = 'r' // rows, cols: this view's size; the first one makes it a view
	msgAsk    = 'q' // a request, JSON; answered by msgAnswer
	msgOutput = 'o'
	msgAnswer = 'a'
	msgEnd    = 'e' // the session ended
)

func send(w io.Writer, kind byte, p []byte) error {
	b := make([]byte, 5+len(p))
	b[0] = kind
	binary.BigEndian.PutUint32(b[1:], uint32(len(p)))
	copy(b[5:], p)
	_, err := w.Write(b)
	return err
}

func receive(r io.Reader) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[1:])
	if n > 64<<20 {
		return 0, nil, fmt.Errorf("frame of %d bytes", n)
	}
	p := make([]byte, n)
	_, err := io.ReadFull(r, p)
	return h[0], p, err
}

type request struct {
	Do     string            `json:"do"`
	Labels map[string]string `json:"labels,omitempty"`
	VT     bool              `json:"vt,omitempty"`
	Screen bool              `json:"screen,omitempty"`
}

type info struct {
	Name    string            `json:"name"`
	Pid     int               `json:"pid"`
	Clients int               `json:"clients"`
	Created int64             `json:"created"`
	Cwd     string            `json:"cwd"`
	Labels  map[string]string `json:"labels"`
}

// Dir is where the sockets are: this user's only.
func Dir() string {
	if d := os.Getenv("MYZMX_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname() // clusters share home folders between machines, but not sessions
	return filepath.Join(home, ".local", "share", "myzmx", "sessions", filepath.Base("/"+host))
}

func socket(name string) string { return filepath.Join(Dir(), name) }

// dial opens a session's socket by a short path: a Unix socket's may only be ~100 bytes.
func dial(name string) (net.Conn, error) {
	return viaDir(func() (net.Conn, error) { return net.Dial("unix", name) })
}

// gone says that nobody serves a socket any more, and not just that it was slow.
func gone(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist)
}

var dirLock sync.Mutex

func viaDir[T any](f func() (T, error)) (T, error) {
	dirLock.Lock()
	defer dirLock.Unlock()
	var zero T
	here, err := os.Getwd()
	if err != nil {
		here = "/"
	}
	if err := os.Chdir(Dir()); err != nil {
		return zero, err
	}
	defer os.Chdir(here)
	return f()
}

// ---------------------------------------------------------------- one session

type view struct {
	conn       net.Conn
	out        chan []byte
	rows, cols int
}

type session struct {
	sync.Mutex
	info
	pty   *os.File
	shell *exec.Cmd
	term  *vt.Terminal
	views map[*view]bool
	since time.Time // when what runs in front started
	front int
}

func serve(name string, rows, cols int, argv []string, ready func()) error {
	l, err := viaDir(func() (net.Listener, error) { return net.Listen("unix", name) })
	if err != nil {
		return err
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false) // its path is relative: removed below
	path := socket(name)
	os.Chmod(path, 0o600)
	defer os.Remove(path)

	s := &session{views: map[*view]bool{}, term: vt.New(rows, cols)}
	s.Name, s.Created, s.Labels = name, time.Now().Unix(), map[string]string{}
	s.Cwd, _ = os.Getwd()
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Args[0] = "-" + filepath.Base(shell) // a login shell
	if len(argv) > 0 {
		cmd = exec.Command(argv[0], argv[1:]...)
	}
	for _, kv := range os.Environ() { // the connection that made it isn't the session's
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "SSH_TTY", "SSH_CONNECTION", "SSH_CLIENT", "TERM", "ZMX_SESSION", "COLORTERM":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "TERM="+term(), "COLORTERM=truecolor", "ZMX_SESSION="+name)
	if s.pty, err = sys.Start(cmd, rows, cols); err != nil {
		return err
	}
	s.shell, s.Pid, s.front = cmd, cmd.Process.Pid, cmd.Process.Pid
	s.term.Reply = func(a string) { go s.pty.WriteString(a) }
	ready()
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM)
	go func() { <-quit; s.kill() }()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.client(c)
		}
	}()
	go s.watch()

	buf := make([]byte, 65536)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			p := append([]byte(nil), buf[:n]...)
			s.Lock()
			s.term.Feed(p)
			for v := range s.views {
				s.give(v, p)
			}
			s.Unlock()
		}
		if err != nil {
			break
		}
	}
	os.Remove(path) // a new session may take the name from here on
	l.Close()
	s.shell.Wait()
	s.Lock()
	for v := range s.views {
		send(v.conn, msgEnd, nil)
		v.conn.Close()
	}
	s.Unlock()
	return nil
}

// term is the best description of our own screen model that this machine knows.
func term() string {
	for _, t := range []string{"xterm-256color", "xterm", "vt100"} {
		for _, d := range []string{"/usr/share/terminfo", "/lib/terminfo", "/etc/terminfo", "/usr/lib/terminfo", "/usr/share/lib/terminfo"} {
			for _, sub := range []string{t[:1], fmt.Sprintf("%x", t[0])} {
				if _, err := os.Stat(filepath.Join(d, sub, t)); err == nil {
					return t
				}
			}
		}
	}
	return "xterm-256color"
}

// give queues output for a view. One that can't keep up (a stalled network) is given the
// screen again later instead of everything it missed; it never slows the session.
func (s *session) give(v *view, p []byte) {
	select {
	case v.out <- p:
	default:
		for len(v.out) > 0 {
			<-v.out
		}
		v.out <- []byte("\x1bc" + s.term.Repaint(0))
	}
}

func (s *session) client(c net.Conn) {
	defer c.Close()
	var v *view
	defer func() {
		if v != nil {
			s.Lock()
			delete(s.views, v)
			close(v.out)
			s.fitTo(nil)
			s.Unlock()
		}
	}()
	for {
		kind, p, err := receive(c)
		if err != nil {
			return
		}
		switch kind {
		case msgAsk:
			var q request
			json.Unmarshal(p, &q)
			send(c, msgAnswer, s.answer(q))
		case msgSize:
			if len(p) < 4 {
				return
			}
			rows, cols := int(binary.BigEndian.Uint16(p)), int(binary.BigEndian.Uint16(p[2:]))
			if rows < 1 || cols < 1 {
				rows, cols = 24, 80
			}
			s.Lock()
			if v == nil {
				v = &view{conn: c, out: make(chan []byte, 256)}
				go func(v *view) {
					for p := range v.out {
						v.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
						if send(v.conn, msgOutput, p) != nil {
							v.conn.Close()
						}
					}
				}(v)
				v.rows, v.cols = rows, cols
				s.fitTo(v)
				s.views[v] = true
				v.out <- []byte(s.term.Repaint(scrollback))
			}
			v.rows, v.cols = rows, cols
			s.fitTo(v)
			s.Unlock()
		case msgType:
			s.pty.Write(p)
		case msgInput:
			if v != nil {
				s.Lock()
				s.fitTo(v)
				s.Unlock()
				s.pty.Write(p)
			}
		}
	}
}

// fitTo gives the session the size of the view that is being used (as tmux's "latest"),
// or of any that is left.
func (s *session) fitTo(v *view) {
	if v == nil {
		for o := range s.views {
			v = o
			break
		}
	}
	if v == nil || v.rows == s.term.Rows && v.cols == s.term.Cols {
		return
	}
	s.term.Resize(v.rows, v.cols)
	sys.SetSize(s.pty, v.rows, v.cols)
}

func (s *session) answer(q request) []byte {
	s.Lock()
	defer s.Unlock()
	switch q.Do {
	case "info":
		i := s.info
		i.Clients = len(s.views)
		if d, err := os.Readlink("/proc/" + strconv.Itoa(s.Pid) + "/cwd"); err == nil {
			i.Cwd = d
		}
		b, _ := json.Marshal(i)
		return b
	case "set":
		for k, v := range q.Labels {
			if v == "" {
				delete(s.Labels, k)
			} else {
				s.Labels[k] = v
			}
		}
	case "kill":
		go s.kill()
	case "history":
		var b strings.Builder
		t := s.term
		put := func(r []vt.Cell) {
			if q.VT {
				b.WriteString(t.Line(r))
			} else {
				var l strings.Builder
				for _, c := range r {
					l.WriteString(t.Text(c))
				}
				b.WriteString(strings.TrimRight(l.String(), " "))
			}
			b.WriteByte('\n')
		}
		if !q.Screen {
			for _, r := range t.History {
				put(r)
			}
		}
		for _, r := range t.G.Rows {
			put(r)
		}
		return []byte(b.String())
	}
	return nil
}

func (s *session) kill() {
	syscall.Kill(-s.Pid, syscall.SIGHUP)
	time.Sleep(300 * time.Millisecond)
	for _, pg := range []int{sys.Foreground(s.pty), s.Pid} {
		if pg > 0 {
			syscall.Kill(-pg, syscall.SIGKILL)
		}
	}
}

// watch notes what runs in front, so a shell without our zsh hooks (bash, sh) still shows
// its status: the same labels, minus the exit code, which only the shell knows.
func (s *session) watch() {
	for range time.Tick(700 * time.Millisecond) {
		pg := sys.Foreground(s.pty)
		s.Lock()
		if pg > 0 && pg != s.front {
			now := time.Now()
			if pg != s.Pid {
				if s.front == s.Pid {
					s.since = now
				}
				if c := command(pg); c != "" {
					s.Labels["zmxui_st"], s.Labels["zmxui_c"] = "run", b64(c)
					s.Labels["zmxui_t"] = strconv.FormatInt(s.since.Unix(), 10)
				}
			} else if s.Labels["zmxui_st"] == "run" {
				s.Labels["zmxui_st"], s.Labels["zmxui_t"] = "done", strconv.FormatInt(now.Unix(), 10)
				s.Labels["zmxui_d"] = strconv.Itoa(int(now.Sub(s.since).Seconds()))
			}
			s.front = pg
		}
		s.Unlock()
	}
}

func command(pg int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pg) + "/cmdline")
	if err != nil { // a Mac has no /proc
		b, _ = exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pg)).Output()
		b = bytes.Join(bytes.Fields(b), []byte{0})
	}
	if len(b) == 0 {
		return ""
	}
	f := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	f[0] = strings.TrimPrefix(filepath.Base(f[0]), "-")
	return strings.Join(f, " ")
}

// ---------------------------------------------------------------- the command line

func names() []string {
	var out []string
	es, _ := os.ReadDir(Dir())
	for _, e := range es {
		if nameOK.MatchString(e.Name()) && e.Type()&os.ModeSocket != 0 {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func ask(name string, q request) ([]byte, error) {
	c, err := dial(name)
	if err != nil {
		return nil, fmt.Errorf("no session called %s", name)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	b, _ := json.Marshal(q)
	if err := send(c, msgAsk, b); err != nil {
		return nil, err
	}
	_, p, err := receive(c)
	return p, err
}

func fail(err error) int { fmt.Fprintln(os.Stderr, err); return 1 }

// Main runs one command and returns its exit code.
func Main(args []string) int {
	if len(args) == 0 {
		args = []string{"ls"}
	}
	os.MkdirAll(Dir(), 0o700)
	cmd, args := args[0], args[1:]
	name := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if name = args[0]; name == "." {
			name = os.Getenv("ZMX_SESSION")
		}
		if !nameOK.MatchString(name) && cmd != "serve" {
			return fail(fmt.Errorf("%q isn't a session name: letters, digits and . _ - only", name))
		}
	}
	switch cmd {
	case "ls", "list", "l":
		n := 0
		for _, name := range names() {
			b, err := ask(name, request{Do: "info"})
			if gone(err) { // its process ended without a word (a reboot, a crash)
				os.Remove(socket(name))
				continue
			} else if err != nil { // it is there, and slow to answer
				fmt.Printf("name=%s\terr=%s\tstatus=unreachable\n", name, strings.ReplaceAll(err.Error(), " ", "_"))
				n++
				continue
			}
			var i info
			json.Unmarshal(b, &i)
			fmt.Printf("name=%s\tpid=%d\tclients=%d\tcreated=%d\tcwd=%s\n", i.Name, i.Pid, i.Clients, i.Created, i.Cwd)
			n++
		}
		if n == 0 {
			fmt.Println("no sessions found")
		}
	case "get":
		b, err := ask(name, request{Do: "info"})
		if err != nil {
			return fail(err)
		}
		var i info
		json.Unmarshal(b, &i)
		for k, v := range i.Labels {
			fmt.Printf("%s=%s\n", k, v)
		}
	case "set":
		q := request{Do: "set", Labels: map[string]string{}}
		for _, kv := range args[1:] {
			k, v, _ := strings.Cut(kv, "=")
			q.Labels[k] = v
		}
		if _, err := ask(name, q); err != nil {
			return fail(err)
		}
	case "send", "s": // typed into it, as it is
		c, err := dial(name)
		if err != nil {
			return fail(fmt.Errorf("no session called %s", name))
		}
		defer c.Close()
		if err := send(c, msgType, []byte(strings.Join(args[1:], " "))); err != nil {
			return fail(err)
		}
	case "kill", "k":
		if _, err := ask(name, request{Do: "kill"}); err != nil {
			return fail(err)
		}
		for i := 0; i < 30; i++ {
			if _, err := os.Stat(socket(name)); err != nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	case "history", "hi":
		q := request{Do: "history"}
		for _, a := range args {
			q.VT, q.Screen = q.VT || a == "--vt", q.Screen || a == "--screen"
		}
		b, err := ask(name, q)
		if err != nil {
			return fail(err)
		}
		os.Stdout.Write(b)
	case "attach", "a":
		return attach(name, args)
	case "serve":
		return serveMain(args)
	case "version":
		fmt.Println("myzmx agent 1")
	default:
		return fail(fmt.Errorf("unknown command %q", cmd))
	}
	return 0
}

// serveMain is the session's own process: `serve <name> <rows> <cols> [command]`, away
// from the terminal and the ssh connection that asked for it.
func serveMain(args []string) int {
	rows, _ := strconv.Atoi(args[1])
	cols, _ := strconv.Atoi(args[2])
	syscall.CloseOnExec(3) // not for the shell: whoever started us waits for its end
	done := os.NewFile(3, "ready")
	err := serve(args[0], max(rows, 2), max(cols, 2), args[3:], func() { done.WriteString("ok"); done.Close() })
	if err != nil {
		done.WriteString(err.Error())
		return 1
	}
	return 0
}

func create(name string, size sys.Size, command []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if c, err := dial(name); err == nil {
		c.Close()
		return nil
	} else if gone(err) {
		os.Remove(socket(name)) // what a crash or reboot left
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	args := append([]string{"serve", name, strconv.Itoa(int(size.Rows)), strconv.Itoa(int(size.Cols))}, command...)
	if first := os.Getenv("MYZMX_VIA"); first != "" { // our binary, serving as the agent
		args = append([]string{first}, args...)
	}
	cmd := exec.Command(exe, args...)
	cmd.ExtraFiles = []*os.File{w}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	w.Close()
	b, _ := io.ReadAll(r)
	if string(b) != "ok" {
		return fmt.Errorf("couldn't start %s: %s", name, b)
	}
	return cmd.Process.Release()
}

// attach shows a session in this terminal until it ends or Ctrl+\ comes.
func attach(name string, args []string) int {
	labels := map[string]string{}
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if args[0] == "--labels" && len(args) > 1 {
			for _, kv := range strings.Split(args[1], ",") {
				if k, v, ok := strings.Cut(kv, "="); ok {
					labels[k] = v
				}
			}
			args = args[1:]
		}
		args = args[1:]
	}
	if name == "" && len(args) > 0 {
		name = args[0]
	}
	if !nameOK.MatchString(name) {
		return fail(fmt.Errorf("usage: attach <name> [command...]"))
	}
	if os.Getenv("ZMX_SESSION") == name {
		return fail(fmt.Errorf("you are in %s already", name))
	}
	size, err := sys.GetSize(os.Stdin)
	if err != nil || size.Rows == 0 {
		size = sys.Size{Rows: 24, Cols: 80}
	}
	if err := create(name, size, args[1:]); err != nil {
		return fail(err)
	}
	if len(labels) > 0 {
		ask(name, request{Do: "set", Labels: labels})
	}
	c, err := dial(name)
	if err != nil {
		return fail(err)
	}
	defer c.Close()
	if old, err := sys.GetTerm(os.Stdin); err == nil {
		sys.SetTerm(os.Stdin, sys.Raw(old, 0))
		defer sys.SetTerm(os.Stdin, old)
	}
	var lock sync.Mutex
	put := func(kind byte, p []byte) {
		lock.Lock()
		defer lock.Unlock()
		send(c, kind, p)
	}
	resize := func() {
		if s, err := sys.GetSize(os.Stdin); err == nil && s.Rows > 0 {
			size = s
		}
		p := make([]byte, 4)
		binary.BigEndian.PutUint16(p, size.Rows)
		binary.BigEndian.PutUint16(p[2:], size.Cols)
		put(msgSize, p)
	}
	resize()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for range winch {
			resize()
		}
	}()
	end := make(chan bool, 2)
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				p := buf[:n]
				if i := detachKey(p); i >= 0 {
					put(msgInput, p[:i])
					break
				}
				put(msgInput, p)
			}
			if err != nil || n == 0 {
				break
			}
		}
		end <- false
	}()
	go func() {
		for {
			kind, p, err := receive(c)
			if kind == msgOutput {
				os.Stdout.Write(p)
			}
			if err != nil || kind == msgEnd {
				break
			}
		}
		end <- true
	}()
	<-end
	return 0
}

// detachKey finds Ctrl+\, as a plain terminal or the kitty keyboard protocol sends it.
func detachKey(p []byte) int {
	s := string(p)
	i := strings.IndexByte(s, 0x1c)
	if j := strings.Index(s, "\x1b[92;5u"); j >= 0 && (i < 0 || j < i) {
		i = j
	}
	return i
}
