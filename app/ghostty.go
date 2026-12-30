package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/StanHXY/MyZMX/sys"
)

// Ghostty's tabs and splits, through its AppleScript dictionary. None of it exists in other
// terminals; inGhostty says whether this is one of its panes, and nothing here reaches into
// whatever Ghostty window happens to be in front when it isn't.

// Terminals that don't set $TERM_PROGRAM: started from a Ghostty shell they pass Ghostty's
// on, and only these say what they are.
var others = map[string]string{"TERMINAL_EMULATOR": "JetBrains' terminal", "KITTY_WINDOW_ID": "kitty",
	"ALACRITTY_WINDOW_ID": "Alacritty", "VSCODE_INJECTION": "VS Code's terminal"}

func otherTerminal() string {
	for v, name := range others {
		if os.Getenv(v) != "" {
			return name
		}
	}
	return ""
}

var inGhostty = os.Getenv("TERM_PROGRAM") == "ghostty" && otherTerminal() == ""

func whyNoTabs() string {
	names := map[string]string{"vscode": "VS Code's terminal", "Apple_Terminal": "Terminal", "iTerm.app": "iTerm",
		"tmux": "tmux", "zed": "Zed's terminal", "WarpTerminal": "Warp", "": "another terminal"}
	t := otherTerminal()
	if p := os.Getenv("TERM_PROGRAM"); t == "" {
		if t = names[p]; t == "" {
			t = p
		}
	}
	return "tabs and splits need Ghostty; this is " + t
}

func myTTY() string {
	if t := os.Getenv("ZMXUI_TTY"); t != "" { // tests
		return t
	}
	for _, fd := range []string{"0", "1", "2"} {
		if out, err := ttyName(fd); err == nil {
			return out
		}
	}
	return ""
}

const findMe = `
on findMe(ttyPath)
  tell application "Ghostty"
    if ttyPath is not "" then
      repeat with t in terminals
        if (tty of t) is ttyPath then return t
      end repeat
      error "this terminal isn't a Ghostty pane"
    end if
    return focused terminal of selected tab of front window
  end tell
end findMe
`

func osa(script string, args ...string) error {
	if !inGhostty {
		return errors.New(whyNoTabs())
	}
	_, errs, err := run(10*time.Second, append([]string{"osascript", "-e", script}, args...)...)
	if err != nil {
		return osaError(errs)
	}
	return nil
}

func osaError(errs string) error {
	e := firstLine(errs, "Ghostty said no")
	if strings.Contains(e, "-1743") || strings.Contains(strings.ToLower(e), "not allowed") {
		return errors.New("Ghostty didn't allow it (System Settings › Privacy & Security › Automation)")
	}
	return errors.New(e)
}

// me is this pane's tty, or "" inside a session, whose tty is zmx's.
func me() string {
	if os.Getenv("ZMX_SESSION") != "" {
		return ""
	}
	return myTTY()
}

// openIn runs each command in a new tab, or in a split of this pane towards dir. An empty
// command is a plain shell. ZMXUI_NO_AUTOSTART keeps them from opening the dashboard.
func openIn(where, dir string, commands ...string) error {
	return osa(findMe+`
on run argv
  set act to item 1 of argv
  set dir to item 2 of argv
  set cur to my findMe(item 3 of argv)
  tell application "Ghostty"
    repeat with i from 4 to count of argv
      set cfg to new surface configuration
      if (item i of argv) is not "" then set initial input of cfg to (item i of argv) & "; exit" & linefeed
      set environment variables of cfg to {"ZMXUI_NO_AUTOSTART=1"}
      if act is "tab" then
        new tab in front window with configuration cfg
      else if dir is "down" then
        set cur to split cur direction down with configuration cfg
      else if dir is "left" then
        set cur to split cur direction left with configuration cfg
      else if dir is "up" then
        set cur to split cur direction up with configuration cfg
      else
        set cur to split cur direction right with configuration cfg
      end if
    end repeat
  end tell
end run`, append([]string{where, dir, me()}, commands...)...)
}

// paneDo performs a Ghostty action (ghostty +list-actions), or "close", on this pane.
func paneDo(what string) error {
	body := `perform action "` + what + `" on cur`
	if what == "close" {
		body = "close cur"
	}
	return osa(findMe+`
on run argv
  set cur to my findMe(item 1 of argv)
  tell application "Ghostty"
    `+body+`
  end tell
end run`, me())
}

// tabCommand is what a new tab types to show a session.
func (s *Session) tabCommand() string { return tabCommand(s.M, s.Name) }

func tabCommand(m *Machine, name string) string {
	if m.local() {
		return "zmx a " + quote(name)
	}
	return "zmx a --host " + quote(m.Name) + " " + quote(name)
}

// ---------------------------------------------------------------- a word to another pane

// Every MyZMX reads a named pipe called after its terminal, so the pane arranger can tell
// the one in another pane what to show. A pipe nobody reads can't be opened for writing,
// so tell knows at once whether anyone is there.
type order struct {
	Show    string `json:"show"` // session, dashboard, shell
	Machine string `json:"machine,omitempty"`
	Name    string `json:"name,omitempty"`
}

func pipePath(tty string) string {
	d := filepath.Join(os.TempDir(), "zmxui-ctl-"+itoa(os.Getuid()))
	os.MkdirAll(d, 0o700)
	return filepath.Join(d, filepath.Base(tty))
}

func listen(orders chan<- order) (stop func()) {
	tty := myTTY()
	if tty == "" {
		return func() {}
	}
	p := pipePath(tty)
	os.Remove(p)
	if syscall.Mkfifo(p, 0o600) != nil {
		return func() {}
	}
	fd, err := syscall.Open(p, syscall.O_RDWR|syscall.O_CLOEXEC, 0) // both ends: reads wait
	if err != nil {
		return func() {}
	}
	go func() {
		buf, got := make([]byte, 4096), ""
		for {
			n, err := syscall.Read(fd, buf)
			if err == syscall.EINTR {
				continue
			}
			if err != nil || n <= 0 {
				return
			}
			got += string(buf[:n])
			for i := strings.IndexByte(got, '\n'); i >= 0; i = strings.IndexByte(got, '\n') {
				var o order
				if json.Unmarshal([]byte(got[:i]), &o) == nil {
					orders <- o
				}
				got = got[i+1:]
			}
		}
	}()
	return func() { os.Remove(p) }
}

func tell(tty string, o order) bool {
	fd, err := syscall.Open(pipePath(tty), syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)
	b, _ := json.Marshal(o)
	_, err = syscall.Write(fd, append(b, '\n'))
	return err == nil
}

func ttyName(fd string) (string, error) {
	f := map[string]*os.File{"0": os.Stdin, "1": os.Stdout, "2": os.Stderr}[fd]
	if !sys.IsTerm(f) {
		return "", errors.New("not a terminal")
	}
	return sys.TTYName(f)
}
