package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Session is what is known about one: zmx's own fields, and the labels shell/zmx.zsh (or
// the agent) keeps on it: st run|done, t since when, c the command, x its exit code, d how
// long it took, n the note, a its new name, p pinned. Values may only use [A-Za-z0-9._-], so free text is base64.
type Session struct {
	Name, Cwd, Pid, Clients string
	Created                 int64
	Labels                  map[string]string
	Running                 string // from ps, for sessions without labels
	Lost                    bool   // listed, but its process can't be reached
	M                       *Machine
	Bin                     string // what serves it there
}

func (s *Session) key() string    { return s.M.Name + "\x00" + s.Name + "\x00" + s.Bin }
func (s *Session) attached() bool { return s.Clients != "" && s.Clients != "0" }
func (s *Session) note() string   { return unb64(s.Labels["n"]) }

// run is a helper program (zmx, ssh, ps, osascript) away from the terminal: no stdin and a
// session of its own, or ssh would forward what is typed and children could change the
// terminal's modes.
func run(timeout time.Duration, argv ...string) (string, string, error) {
	return runIn(timeout, "", argv...)
}

func runIn(timeout time.Duration, stdin string, argv ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out, err strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &err
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = 300 * time.Millisecond // ssh's shared connection keeps the pipes open
	e := cmd.Run()
	if e == exec.ErrWaitDelay {
		e = nil
	}
	return out.String(), err.String(), e
}

func b64(s string) string {
	for len(s) > 240 || !utf8.ValidString(s) {
		if s == "" {
			return ""
		}
		s = s[:min(len(s)-1, 240)]
	}
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func unb64(s string) string {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return ""
	}
	return printable(strings.ToValidUTF8(string(b), "\uFFFD"))
}

// printable is text from elsewhere without what a terminal would obey.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r < 0xa0 {
			return ' '
		}
		return r
	}, s)
}

var field = regexp.MustCompile(`(\w+)=`)

// parseLs reads `zmx ls`. ok is false for output in a format we don't know.
func parseLs(out string) (found []*Session, ok bool) {
	out = strings.TrimSpace(out)
	if out == "" || strings.HasPrefix(out, "no sessions") {
		return nil, true
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "#") {
			continue
		}
		f := map[string]string{}
		at := field.FindAllStringSubmatchIndex(l, -1)
		for i, m := range at {
			end := len(l)
			if i+1 < len(at) {
				end = at[i+1][0]
			}
			if _, dup := f[l[m[2]:m[3]]]; !dup {
				f[l[m[2]:m[3]]] = strings.TrimSpace(l[m[1]:end])
			}
		}
		if f["name"] == "" {
			return nil, false
		}
		s := &Session{Name: printable(f["name"]), Cwd: printable(f["cwd"]), Pid: f["pid"], Clients: f["clients"], Labels: map[string]string{}}
		s.Created, _ = strconv.ParseInt(f["created"], 10, 64)
		if s.Created > 9999999999 {
			s.Created /= 1000
		}
		s.Lost = f["status"] == "unreachable" || f["err"] != ""
		found = append(found, s)
	}
	return found, true
}

type kind int

const (
	idle kind = iota
	running
	done
	failed
	lost
)

var marks = map[kind]struct {
	glyph string
	c     colour
	word  string
}{running: {"●", blue, "running"}, done: {"✓", green, "done"}, failed: {"✕", red, "failed"},
	idle: {"○", faint, "idle"}, lost: {"×", faint, "unreachable"}}

var remoteCmd = regexp.MustCompile(`^(command )?(ssh|mosh|autossh)\s`)

// status is what a session is doing: the command, since when or for how long, and a failed
// command's exit code.
func (s *Session) status() (k kind, cmd, when, exit string) {
	if s.Lost {
		return lost, "", "", ""
	}
	cmd = unb64(s.Labels["c"])
	t, _ := strconv.ParseInt(s.Labels["t"], 10, 64)
	ago := span_(s.M.now().Sub(time.Unix(t, 0)))
	switch {
	case s.Labels["st"] == "run" && t > 0:
		return running, cmd, ago, ""
	case s.Labels["st"] == "done" && t > 0:
		if x := s.Labels["x"]; x == "255" && remoteCmd.MatchString(cmd) {
			return failed, cmd, ago + " ago", "disconnected" // ssh's own way to say it
		} else if x != "" && x != "0" {
			return failed, cmd, ago + " ago", "exit " + x
		}
		return done, cmd, ago + " ago", ""
	case s.Running != "":
		return running, s.Running, "", ""
	}
	return idle, "", "", ""
}

func span_(d time.Duration) string {
	s := max(0, int(d.Seconds()))
	switch m, h, day := s/60, s/3600, s/86400; {
	case day > 0:
		return fmt.Sprintf("%dd %dh", day, h%24)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m%60)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}

func (s *Session) uptime() string {
	if s.Created == 0 {
		return ""
	}
	if d := s.M.now().Sub(time.Unix(s.Created, 0)); d >= time.Minute {
		return span_(d)
	}
	return "0m"
}

var home, _ = os.UserHomeDir()

func shortDir(d string) string { return shorten(d, home) }

func shorten(d, home string) string {
	if strings.HasPrefix(d, "file://") {
		if i := strings.IndexByte(d[7:], '/'); i >= 0 {
			d = strings.ReplaceAll(d[7+i:], "%20", " ")
		}
	}
	if home != "" && d == home || home != "" && strings.HasPrefix(d, home+"/") {
		return "~" + d[len(home):]
	}
	return d
}

var shells = map[string]bool{"zsh": true, "bash": true, "sh": true, "fish": true, "dash": true, "login": true}

// withRunning fills in what ps says runs in sessions that have no labels yet.
func withRunning(ss []*Session) {
	need := false
	for _, s := range ss {
		need = need || s.Labels["st"] == "" && !s.Lost
	}
	if !need {
		return
	}
	out, _, _ := run(3*time.Second, "ps", "-A", "-o", "pid=,ppid=,command=")
	kids, cmd := map[int][]int{}, map[int]string{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		kids[ppid] = append(kids[ppid], pid)
		f[2] = filepath.Base(f[2])
		cmd[pid] = strings.Join(f[2:], " ")
	}
	for _, s := range ss {
		root, _ := strconv.Atoi(s.Pid)
		best := 0
		for todo := []int{root}; root > 0 && len(todo) > 0; {
			p := todo[0]
			todo = append(todo[1:], kids[p]...)
			name, _, _ := strings.Cut(cmd[p], " ")
			if p != root && p > best && !shells[strings.TrimPrefix(name, "-")] && !strings.Contains(name, "zmx") {
				best = p
			}
		}
		if s.Labels["st"] == "" {
			s.Running = cmd[best]
		}
	}
}

// clipboard is the Mac's, directly: OSC 52 only works in terminals that allow it.
func clipboard(s string) { runIn(3*time.Second, s, "pbcopy") }

func notify(title, body string) {
	go run(5*time.Second, "osascript", "-e", "on run a", "-e",
		"display notification (item 2 of a) with title (item 1 of a)", "-e", "end run", title, body)
}
