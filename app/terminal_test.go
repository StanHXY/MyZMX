package app

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/StanHXY/MyZMX/sys"
	"github.com/StanHXY/MyZMX/vt"
)

// MyZMX itself, built and run in terminals of its own: what is typed, what is drawn.

var program string

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "myzmx")
	program = filepath.Join(dir, "myzmx")
	if out, err := exec.Command("go", "build", "-o", program, "../cmd/myzmx").CombinedOutput(); err != nil {
		fmt.Println(string(out))
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type terminal struct {
	*testing.T
	dir    string
	cmd    *exec.Cmd
	pty    *os.File
	screen *vt.Terminal
	raw    []byte
	out    chan []byte
	ended  bool
}

type conf struct {
	rows, cols int
	env        map[string]string
	sessions   J
	files      map[string]string // under the home folder, before it starts
	own        bool              // no zmx there: MyZMX keeps the sessions itself
}

func session(minutes int, clients string, labels ...string) J {
	ls := J{}
	for i := 0; i < len(labels); i += 2 {
		ls["zmxui_"+labels[i]] = labels[i+1]
	}
	return J{"created": itoa(int(time.Now().Unix()) - 60*minutes), "clients": clients, "pid": "999999", "cwd": "/tmp", "labels": ls}
}

func three() J {
	return J{"build": session(12, "0", "c", b64("make"), "st", "run", "t", "1"), "web": session(90, "1"), "notes": session(3, "0")}
}

func put(p, s string, mode os.FileMode) {
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(s), mode)
}

// tempDir is t.TempDir for what may still be writing a moment after the test: a shell's
// history, a session's last words.
func tempDir(t *testing.T) string {
	d, err := os.MkdirTemp("", "mz")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; os.RemoveAll(d) != nil && i < 30; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	})
	return d
}

func open(t *testing.T, c conf, argv ...string) *terminal {
	t.Helper()
	d, here := tempDir(t), "../tests"
	here, _ = filepath.Abs(here)
	os.MkdirAll(d+"/bin", 0o755)
	if !c.own {
		os.Symlink(here+"/fake_zmx", d+"/bin/zmx")
	}
	for _, x := range []string{"pbcopy", "osascript"} {
		put(d+"/bin/"+x, "#!/bin/sh\ncat > '"+d+"/"+x+".out' 2>/dev/null\n", 0o755)
	}
	if c.sessions == nil {
		c.sessions = J{}
	}
	b, _ := json.Marshal(c.sessions)
	put(d+"/sessions.json", string(b), 0o644)
	for f, s := range c.files {
		put(d+"/"+f, strings.ReplaceAll(s, "$HERE", d), 0o755)
	}
	if c.rows == 0 {
		c.rows = 30
	}
	if c.cols == 0 {
		c.cols = 110
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	env := map[string]string{"TERM_PROGRAM": "vscode", "COLORTERM": "truecolor", "TERM": "xterm-256color", "ZMXUI_FAKE_ZMX": d, "HOME": d,
		"ZMXUI_HOSTS": d + "/hosts", "TMPDIR": d, "PATH": d + "/bin:" + os.Getenv("PATH"), "LANG": "C.UTF-8", "PS1": "READY%% ", "PROMPT": "READY%% "}
	for k, v := range c.env {
		env[k] = strings.ReplaceAll(v, "$HERE", d)
	}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); env[k] == "" && !strings.HasPrefix(k, "ZMX") && !strings.HasPrefix(k, "SSH_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	pty, err := sys.Start(cmd, c.rows, c.cols)
	if err != nil {
		t.Fatal(err)
	}
	x := &terminal{T: t, dir: d, cmd: cmd, pty: pty, out: make(chan []byte, 256), screen: vt.New(c.rows, c.cols)}
	x.screen.Forward = func(s string) {
		if s == "\x1b[c" { // what every terminal answers
			x.send("\x1b[?62c")
		}
	}
	x.screen.Reply = x.send
	go func() {
		for {
			b := make([]byte, 65536)
			n, err := pty.Read(b)
			if n > 0 {
				x.out <- b[:n]
			}
			if err != nil {
				close(x.out)
				return
			}
		}
	}()
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait(); pty.Close() })
	return x
}

func (t *terminal) send(s string) { t.pty.WriteString(s) }

func (t *terminal) text() string {
	var ls []string
	for _, r := range t.screen.G.Rows {
		var b strings.Builder
		for _, c := range r {
			b.WriteString(t.screen.Text(c))
		}
		ls = append(ls, strings.TrimRight(b.String(), " "))
	}
	return strings.Join(ls, "\n")
}

func (t *terminal) row(i int) string {
	ls := strings.Split(t.text(), "\n")
	return ls[(i+len(ls))%len(ls)]
}

// run takes output in for a time, or until want is on the screen.
func (t *terminal) run(d time.Duration, want string) bool {
	end := time.After(d)
	for want == "" || !strings.Contains(t.text(), want) {
		select {
		case b, ok := <-t.out:
			if !ok {
				t.out, t.ended = nil, true
				t.cmd.Wait()
				return want != "" && strings.Contains(t.text(), want)
			}
			t.raw = append(t.raw, b...)
			t.screen.Feed(b)
		case <-end:
			return false
		}
	}
	return true
}

func (t *terminal) wait(ms int) { t.run(time.Duration(ms)*time.Millisecond, "") }

func (t *terminal) see(want string) {
	t.Helper()
	if !t.run(8*time.Second, want) {
		t.Fatalf("%q isn't on the screen:\n%s", want, t.text())
	}
}

func (t *terminal) not(what string) {
	t.Helper()
	if strings.Contains(t.text(), what) {
		t.Fatalf("%q is on the screen:\n%s", what, t.text())
	}
}

func (t *terminal) ends() {
	t.Helper()
	for i := 0; i < 50 && !t.ended; i++ {
		t.wait(100)
	}
	if !t.ended {
		t.Fatalf("still running:\n%s", t.text())
	}
}

func (t *terminal) sessions() string {
	b, _ := os.ReadFile(t.dir + "/sessions.json")
	m := J{}
	json.Unmarshal(b, &m)
	var ns []string
	for _, n := range []string{"build", "notes", "web"} {
		if m[n] != nil {
			ns = append(ns, n)
		}
	}
	return strings.Join(ns, " ")
}

func dash(t *testing.T, c conf) *terminal {
	t.Helper()
	if c.sessions == nil {
		c.sessions = three()
	}
	x := open(t, c, program)
	x.see("notes")
	x.wait(400)
	return x
}

// ---------------------------------------------------------------- closing

func TestWindowCloses(t *testing.T) {
	x := dash(t, conf{})
	x.send("\r")
	x.see("‹ sessions")
	x.wait(400)
	x.send("\x1c")
	x.see("keeps running")
	x.cmd.Process.Signal(syscall.SIGHUP)
	x.ends()

	x = dash(t, conf{})
	x.send("\r")
	x.see("‹ sessions")
	x.cmd.Process.Signal(syscall.SIGHUP)
	x.ends()
}

func TestQuit(t *testing.T) {
	x := dash(t, conf{})
	x.send("\x1b") // Esc only closes things
	x.wait(500)
	if x.ended {
		t.Fatal("Esc quit")
	}
	x.send("q")
	x.ends()
	if x.cmd.ProcessState.ExitCode() != 0 || !strings.HasSuffix(string(x.raw), "\x1b[?1049l") {
		t.Errorf("%v %q", x.cmd.ProcessState, x.raw[len(x.raw)-60:])
	}
}

// ---------------------------------------------------------------- typing

func TestCharacterCutByARead(t *testing.T) {
	x := dash(t, conf{})
	x.send("/")
	x.wait(200)
	x.send("中文"[:4])
	x.wait(200)
	x.send("中文"[4:])
	x.see("/ 中文▏")
}

func TestAnswersAreNotTyping(t *testing.T) {
	x := dash(t, conf{})
	x.send("/")
	x.wait(200)
	x.send("\x1b]11;rgb:1111/1414/1616\x1b\\")
	x.wait(400)
	x.see("/ ▏")
}

func TestEvents(t *testing.T) {
	for in, want := range map[string]string{"\x1b": "esc", "\x1b[A\x1b[B": "up down", "\x1b[<35;3;4Mq": "mouse q", "\x1b]52;c;eA==\x07q": "q",
		"\x1bP1+r\x1b\\": "", oscHead + "leave\a": "quit", "ab": "ab"} {
		var got []string
		for _, e := range events([]byte(in)) {
			if e.mouse != nil {
				e.key = "mouse"
			}
			got = append(got, e.key)
		}
		if g := strings.Join(got, " "); g != want {
			t.Errorf("%q: %q, not %q", in, g, want)
		}
	}
}

// A paste the program isn't reading must not freeze the screen.
func TestPasteWhilePrinting(t *testing.T) {
	x := open(t, conf{env: map[string]string{"ZMXUI_FAKE_SHELL": `sh -c 'stty raw -echo; i=0; while :; do i=$((i+1)); printf "line $i of a lot of output\r\n"; done'`},
		files: map[string]string{"bin/pbpaste": "#!/bin/sh\nhead -c 3000000 /dev/zero | tr '\\0' x\n"}}, program, "attach", "flood")
	x.see("output")
	x.send("\x1b[<2;20;1M")
	x.see("copy all output")
	x.send("v")
	x.wait(1500)
	n := len(x.raw)
	x.wait(1000)
	if len(x.raw)-n < 1000 {
		t.Error("frozen")
	}
}

// ---------------------------------------------------------------- killing

func TestKill(t *testing.T) {
	x := dash(t, conf{})
	x.send("x")
	x.see("kill build?")
	if !strings.Contains(string(x.raw), redBg.b) {
		t.Error("not on red")
	}
	x.send("\r")
	x.see("killed build")
	if s := x.sessions(); s != "notes web" {
		t.Error(s)
	}
}

func TestKillNeedsAnAnswer(t *testing.T) {
	x := dash(t, conf{})
	for _, k := range []string{"x", "X"} {
		x.send(k)
		x.see("esc cancel")
		x.send("\x1b")
		x.wait(500)
	}
	x.send("x\r") // in one go, as a paste: not an answer
	x.wait(800)
	if s := x.sessions(); s != "build notes web" {
		t.Error(s)
	}
}

func TestKillAllByClick(t *testing.T) {
	x := dash(t, conf{})
	x.send("X")
	x.see("kill all 3 sessions?")
	at := width(strings.Split(x.row(-1), "⏎")[0]) + 1
	x.send(fmt.Sprintf("\x1b[<0;%d;30M", at))
	x.see("killed 3 sessions")
	if s := x.sessions(); s != "" {
		t.Error(s)
	}
}

func TestKillAllCommand(t *testing.T) {
	for answer, left := range map[string]string{"n\r": "build notes web", "\x04": "build notes web", "\x03": "build notes web", "\r": ""} {
		x := open(t, conf{sessions: three()}, program, "ka")
		x.see("ctrl+c cancel")
		x.wait(100)
		x.send(answer)
		x.ends()
		if s := x.sessions(); s != left {
			t.Errorf("%q left %q", answer, s)
		}
	}
}

// ---------------------------------------------------------------- help

func TestHelp(t *testing.T) {
	x := dash(t, conf{rows: 40, cols: 150})
	x.send("?")
	x.see("Inside a session")
	x.send("x") // does nothing while it is up
	x.wait(300)
	x.not("kill build?")
	x.send("\x1b")
	x.see("add a computer")

	x = dash(t, conf{rows: 16, cols: 50})
	x.send("?")
	x.see("select a session")
	x.send(strings.Repeat("\x1b[<65;10;5M", 80))
	x.see("zmx help")

	x = open(t, conf{rows: 90}, program, "help")
	x.ends()
	for _, s := range []string{"zmx ka", "select a session", "zmx's own commands", "fake zmx usage"} {
		if !strings.Contains(x.text(), s) {
			t.Error("no", s)
		}
	}
}

func TestHelpInASession(t *testing.T) {
	x := open(t, conf{}, program, "attach", "dev")
	x.see("READY")
	x.send("\x1b[<2;20;1M")
	x.see("all keys")
	x.send("?")
	x.see("leave it running")
	x.send("q")
	x.see("READY")
	x.not("leave it running")
}

// ---------------------------------------------------------------- drawing

func TestIdleIsQuiet(t *testing.T) {
	x := dash(t, conf{})
	x.wait(1000)
	n := len(x.raw)
	x.wait(4000)
	if len(x.raw)-n > 4000 || strings.Count(string(x.raw), "\x1b[2J") != 1 {
		t.Error(len(x.raw)-n, strings.Count(string(x.raw), "\x1b[2J"))
	}
}

func TestEveryWidth(t *testing.T) {
	for _, w := range []int{40, 60, 80, 130} {
		x := dash(t, conf{rows: 24, cols: w})
		if !strings.Contains(x.text(), "build") {
			t.Error(w)
		}
		x.screen.Resize(20, w+7)
		sys.SetSize(x.pty, 20, w+7)
		x.cmd.Process.Signal(syscall.SIGWINCH)
		x.see("all keys")
	}
}

func TestOldTerminalAppGets256Colours(t *testing.T) {
	x := dash(t, conf{env: map[string]string{"TERM_PROGRAM": "Apple_Terminal", "COLORTERM": ""}})
	if s := string(x.raw); strings.Contains(s, "8;2;") || !strings.Contains(s, "8;5;") {
		t.Error("24-bit colour")
	}
}

func TestGhosttyOnlyKeys(t *testing.T) {
	for _, env := range []map[string]string{{}, {"TERM_PROGRAM": "ghostty", "TERMINAL_EMULATOR": "JetBrains-JediTerm"}} {
		x := dash(t, conf{env: env})
		if strings.Contains(x.row(-1), "panes") {
			t.Error("offers panes")
		}
		x.send("p")
		x.see("need Ghostty")
	}
	x := dash(t, conf{env: map[string]string{"TERM_PROGRAM": "ghostty"}})
	if !strings.Contains(x.row(-1), "panes") {
		t.Error("no panes in Ghostty")
	}
}

// Text from elsewhere (a note, a command, a folder) can't move the cursor or worse.
func TestTextIsOnlyText(t *testing.T) {
	x := dash(t, conf{sessions: J{"notes": session(3, "0", "n", b64("a\x1b]52;c;eA==\x07b"))}})
	if strings.Contains(string(x.raw), "\x1b]52") {
		t.Error("a note was obeyed")
	}
}

// ---------------------------------------------------------------- another computer

// far is a computer reached by a fake ssh: its own home, sessions and name.
func far(t *testing.T, more map[string]string) conf {
	c := conf{sessions: three(), env: map[string]string{"ZMXUI_SSH": "$HERE/ssh"}, files: map[string]string{
		"hosts":              "studio me@studio\n",
		"far/bin/hostname":   "#!/bin/sh\necho studio\n",
		"far/bin/ioreg":      "#!/bin/sh\n",
		"far/bin/id":         "#!/bin/sh\necho 777\n",
		"far/sessions.json":  `{"train": {"created": "1", "cwd": "$HERE/far/model", "labels": {}}}`,
		"far/.local/bin/zmx": "#!/bin/sh\nexec $HERE/bin/zmx \"$@\"\n",
		"ssh": "#!/bin/sh\n[ -e $HERE/down ] && { echo 'ssh: connect to host studio: Connection refused' >&2; exit 255; }\necho $$ >> $HERE/pids\nfor a; do last=$a; done\n" +
			"export HOME=$HERE/far ZMXUI_FAKE_ZMX=$HERE/far PATH=$HERE/far/bin:$PATH\necho a banner from .bashrc\nexec sh -c \"$last\"\n",
	}}
	for f, s := range more {
		c.files[f] = s
	}
	return c
}

func (t *terminal) cut() {
	put(t.dir+"/down", "", 0o644)
	b, _ := os.ReadFile(t.dir + "/pids")
	for _, p := range strings.Fields(string(b)) {
		syscall.Kill(atoi(p), syscall.SIGKILL)
	}
}

func TestOtherComputer(t *testing.T) {
	x := open(t, far(t, nil), program)
	x.see("train")
	x.send("/train")
	x.wait(300)
	x.send("\r")
	x.wait(200)
	x.send("\r")
	x.see("studio › train")
	x.see("READY")
	x.cut()
	x.see("connection lost")
	x.see("READY") // the last screen stays
	os.Remove(x.dir + "/down")
	x.send("\r")
	x.see("connected again")

	x.cut() // it ends while we can't see it: no new one may be made in its place
	x.see("connection lost")
	put(x.dir+"/far/sessions.json", "{}", 0o644)
	os.Remove(x.dir + "/down")
	x.send("\r")
	x.see("train ended while the connection was down")
	if b, _ := os.ReadFile(x.dir + "/far/sessions.json"); string(b) != "{}" {
		t.Error("made anew:", string(b))
	}
}

func TestSameComputerTwice(t *testing.T) {
	x := open(t, far(t, map[string]string{"hosts": "studio me@studio\nalso 10.0.0.5\n"}), program)
	x.see("the same computer as studio")
}

func TestNothingIsPutThereUnasked(t *testing.T) {
	x := open(t, far(t, map[string]string{"far/.local/bin/zmx": "", "far/bin/zmx": "", "far/bin/command": ""}), program)
	x.wait(1500)
	if _, err := os.Stat(x.dir + "/far/.local/share/myzmx"); err == nil {
		t.Error("something was put there")
	}
}

// ---------------------------------------------------------------- one inside another

func TestInnerLeavesItToTheOuter(t *testing.T) {
	x := open(t, conf{sessions: three(), env: map[string]string{"ZMXUI_FAKE_SHELL": "sh"}, files: map[string]string{"z": "#!/bin/sh\nexec " + program + " \"$@\"\n"}}, program, "attach", "web")
	x.see("web")
	x.wait(400)
	x.send("$HOME/z attach web\r")
	x.see("this is web already")
	x.send("$HOME/z attach notes\r")
	x.wait(1500)
	if !strings.Contains(x.row(0), " notes ") {
		t.Error(x.row(0))
	}
	x.send("$HOME/z\r")
	x.see("add a computer")
	x.send("q")
	x.ends()
}

func TestPrintedRequestsDoNothing(t *testing.T) {
	x := open(t, conf{sessions: three(), env: map[string]string{"ZMXUI_FAKE_SHELL": "sh"}}, program, "attach", "web")
	x.wait(600)
	x.send(`printf '\033]7777;zmxui;dashboard\007\033]7777;zmxui;0123;attach:notes\007'` + "\r")
	x.wait(800)
	if !strings.Contains(x.row(0), " web ") {
		t.Error(x.row(0))
	}
}

// ---------------------------------------------------------------- the shell layer

func shell(t *testing.T, env map[string]string) *terminal {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("needs zsh")
	}
	x := open(t, conf{sessions: three(), env: env}, "zsh", "-f", "-i")
	x.see("READY")
	root, _ := filepath.Abs("..")
	x.send("_ZMXUI=" + program + "; source '" + root + "/shell/zmx.zsh'\r")
	return x
}

func with(env map[string]string, kv ...string) map[string]string {
	m := map[string]string{}
	for k, v := range env {
		m[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

var ghosttyEnv = map[string]string{"TERM_PROGRAM": "ghostty"}

func TestGhosttyOpensTheDashboard(t *testing.T) {
	x := shell(t, ghosttyEnv)
	x.see("add a computer")
	x.wait(500)
	x.send("q") // and leaves a normal prompt behind
	x.wait(1000)
	x.send("echo $((40+2))\r")
	x.see("42")
	x.not("add a computer")
}

func TestOthersDoNot(t *testing.T) {
	for _, env := range []map[string]string{{}, with(ghosttyEnv, "ZMXUI_AUTOSTART", "off"), with(ghosttyEnv, "ZMXUI_NO_AUTOSTART", "1"),
		with(ghosttyEnv, "TERMINAL_EMULATOR", "JetBrains-JediTerm"), with(ghosttyEnv, "KITTY_WINDOW_ID", "1")} {
		x := shell(t, env)
		x.wait(1200)
		x.not("add a computer")
	}
}

// VS Code opened with `code .` from a session: its shells aren't in the session.
func TestInheritedSessionIsDropped(t *testing.T) {
	x := shell(t, map[string]string{"ZMX_SESSION": "build"})
	x.wait(1200)
	x.send("echo \"[$ZMX_SESSION]\"\r")
	x.see("\n[]")
	x.send("zmx\r")
	x.see("add a computer")
}

// ---------------------------------------------------------------- the screen model

func TestScreenModel(t *testing.T) {
	full := "abcdefgh"
	for _, c := range []struct {
		data string
		line int
		want string
	}{
		{full + "\x1b[2b", 1, "hh"},                   // REP repeats what was printed
		{full + "\x1bEx", 1, "x"},                     // NEL forgets the coming wrap
		{full + "\x08x", 0, "abcdefxh"},               // BS moves off the last column
		{full + "\tx", 1, "x"},                        // a tab there still wraps
		{"\x1b[3;4r\x1b[1;1H\x1b[9Bx", 3, "x"},        // CUD stops at the region
		{"\x1b[?7labcdefg中", 0, "abcdefg"},            // no room, no wrap: not printed
		{"\x1b[1;7H👩\u200d💻\x1b[1;1H\x1b[@x", 0, "x"}, // a joined emoji pushed off the edge
		{"\x1b[1;5H中\x1b[1;1H\x1b[2@x", 0, "x     中"}, // a wide one that just fits
		{"中中\x1b[1;2H\x1b[@", 0, "   中"},              // ICH between two halves
	} {
		m := vt.New(6, 8)
		m.Feed([]byte(c.data))
		x := &terminal{screen: m}
		if got := x.row(c.line); got != c.want {
			t.Errorf("%q: %q, not %q", c.data, got, c.want)
		}
	}
}

func TestWidths(t *testing.T) {
	if width("e\u0301") != 1 || width("中文 ok") != 7 || clip("中文 ok", 4) != "中…" || !regexp.MustCompile(`^…`).MatchString(clipLeft("abcdef", 3)) {
		t.Error(width("e\u0301"), width("中文 ok"), clip("中文 ok", 4), clipLeft("abcdef", 3))
	}
}

func TestPerformance(t *testing.T) {
	x := dash(t, conf{rows: 40})
	x.send("f")
	x.see("of one core")
	x.see("this window")
	x.send("\x1b")
	x.see("add a computer")

	ps := func(at int, cpu float64) *sample {
		s := &sample{at: time.Unix(int64(at), 0), own: cpu, procs: map[int]*proc{}}
		for _, p := range []proc{{10, 1, 3 << 20, 0, "/x/bin/zmx attach api"}, {11, 10, 9 << 20, 5 * cpu, "-zsh"}, {12, 11, 50 << 20, 20 * cpu, "node server.js"},
			{20, 1, 4 << 20, cpu, "/x/bin/zmx attach api"}, {21, 1, 6 << 20, 0, "ssh: /home/me/.ssh/zmxui-1234 [mux]"}, {30, 1, 99 << 20, cpu, "vim zmx"},
			{40, 12, 7 << 20, 0, "/y/bin/myzmx"}, {os.Getpid(), 1, 8 << 20, 0, "/y/bin/myzmx"}} {
			s.procs[p.pid] = &p
		}
		return s
	}
	rows, all := costs(ps(0, 0), ps(2, .1), []*Session{{Name: "api", Pid: "11"}})
	got := ""
	for _, r := range rows {
		got += fmt.Sprintf("%s %s %s", r.name, percent(r.zmx.cpu), bytes_(r.zmx.mem))
		if r.inside != nil {
			got += fmt.Sprintf(" (%s %s)", percent(r.inside.cpu), bytes_(r.inside.mem))
		}
		got += "\n"
	}
	if want := "this window 5.0% 8 MB\nanother MyZMX 0.0% 7 MB\nan open view 5.0% 4 MB\nssh connection 0.0% 6 MB\napi 0.0% 3 MB (125% 59 MB)\n"; got != want || all.mem != 28<<20 {
		t.Errorf("%s%v", got, all)
	}
	if cpuTime("1-02:03:04") != 93784 || cpuTime("12:34.50") != 754.5 {
		t.Error(cpuTime("1-02:03:04"), cpuTime("12:34.50"))
	}
}

// ---------------------------------------------------------------- the preview costs nothing unseen

func TestPreviewOnlyWhenLookedAt(t *testing.T) {
	x := open(t, conf{sessions: three(), env: map[string]string{"PATH": "$HERE/log:$HERE/bin:" + os.Getenv("PATH")},
		files: map[string]string{"build.vt": "BUILDING", "log/zmx": "#!/bin/sh\necho \"$*\" >> $HERE/log/calls\nexec $HERE/bin/zmx \"$@\"\n"}}, program)
	reads := func() int {
		b, _ := os.ReadFile(x.dir + "/log/calls")
		return strings.Count(string(b), "history")
	}
	x.see("notes")
	x.wait(2500)
	if x.not("BUILDING"); reads() > 0 {
		t.Error("read with nobody looking")
	}
	x.send("\x1b[<35;10;6M") // onto the first one
	x.see("BUILDING")
	x.send("\x1b[<35;80;12M") // into the preview: it stays
	x.wait(1000)
	x.see("BUILDING")
	x.send("\x1b[<35;10;20M") // off
	x.wait(1000)
	x.not("BUILDING")
	n := reads()
	x.wait(2500)
	if reads() != n {
		t.Error("still reading")
	}
	x.send("\x1b[B") // the keys show it too
	x.see("BUILDING")
	x.send("\x1b[O") // the window isn't in front any more
	x.wait(300)
	x.not("BUILDING")
}

// ---------------------------------------------------------------- without a screen

// An agent that only knows there is a zmx finds out how to use it.
func TestZmxInFrontOfZmx(t *testing.T) {
	d := tempDir(t)
	put(d+"/.local/share/myzmx/bin/zmx", "#!/bin/sh\n[ \"$1\" = ls ] && printf 'name=build\\tpid=1\\tclients=0\\tcreated=1\\tcwd=/x\\n' || echo \"zmx got: $*\"\n", 0o755)
	os.MkdirAll(d+"/bin", 0o755)
	os.Symlink(program, d+"/bin/zmx")
	do := func(line string) string {
		cmd := exec.Command("/bin/sh", "-c", line)
		cmd.Env = []string{"HOME=" + d, "PATH=" + d + "/bin:/usr/bin:/bin", "TERM=dumb"}
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	for line, want := range map[string]string{
		"zmx help":                  "myzmx read build",
		"zmx --help | tail -1":      "zmx got: --help",
		"zmx guide":                 "What is not yours",
		"zmx ls":                    "zmx guide",
		"zmx ls 2>/dev/null":        "name=build",
		"zmx history build --vt":    "zmx got: history build --vt",
		"zmx set . a=b":             "zmx got: set . a=b",
		"zmx ls --json":             `"name": "build"`,
		"zmx k build":               "zmx got: k build",
		"zmx ls | head -1; echo ok": "ok",
	} {
		if out := do(line); !strings.Contains(out, want) {
			t.Errorf("%s: no %q in\n%s", line, want, out)
		}
	}
	if out := do("zmx ls 2>/dev/null"); out != "name=build\tpid=1\tclients=0\tcreated=1\tcwd=/x\n" {
		t.Errorf("the list isn't zmx's own: %q", out)
	}
}

func TestBusyWithoutLabels(t *testing.T) { // zmx on a Mac with a shell that isn't zsh: only ps knows
	cmd := exec.Command("/bin/sh", "-c", "sleep 30; :")
	cmd.Start()
	defer cmd.Wait()
	defer cmd.Process.Kill()
	x := dash(t, conf{sessions: J{"job": J{"created": "1", "cwd": "/", "pid": strconv.Itoa(cmd.Process.Pid), "labels": J{}}, "notes": J{"created": "2", "cwd": "/"}}})
	do := exec.Command(program, "run", "job", "ls")
	do.Env = x.cmd.Env
	if out, _ := do.CombinedOutput(); !strings.Contains(string(out), "job is busy with: sleep 30") {
		t.Error(string(out))
	}
}

func TestForAgents(t *testing.T) {
	d := tempDir(t)
	do := func(args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(program, args...)
		cmd.Env = []string{"HOME=" + d, "PATH=/usr/bin:/bin", "SHELL=/bin/bash", "MYZMX_DIR=" + d + "/s", "ZMXUI_HOSTS=" + d + "/hosts", "TERM=dumb"}
		cmd.Dir = d
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	defer do("ka", "-y")
	want := func(what string, code int, args ...string) {
		t.Helper()
		if out, c := do(args...); !strings.Contains(out, what) || c != code {
			t.Fatalf("%v: exit %d\n%s", args, c, out)
		}
	}
	want("[]", 0, "ls", "--json")
	want("no session called job", 1, "read", "job")
	want("job", 0, "run", "job", "sleep 0.7; echo made $((40+2))")
	want("made 42", 0, "read", "job")
	want("job", 0, "run", "job", "echo quick") // over before it could be seen
	want("quick", 0, "read", "job")
	if out, _ := do("ls"); strings.Contains(out, "\x1b") || !strings.Contains(out, "job") {
		t.Errorf("%q", out)
	}
	want("", 0, "run", "-d", "job", "sleep 30")
	time.Sleep(700 * time.Millisecond)
	want(`"state": "running"`, 0, "ls", "--json")
	want("busy", 1, "run", "job", "ls")
	want("still running", 124, "wait", "--timeout", "1", "job")
	want("", 0, "send", "--keys", "job", "ctrl-c")
	want("", 0, "wait", "--timeout", "9", "job")
	want("", 0, "send", "job", "echo typed-it")
	time.Sleep(300 * time.Millisecond)
	want("typed-it", 0, "read", "-n", "3", "job")
	want("", 0, "note", "job", "for the test")
	want("for the test", 0, "ls", "--json")
	want("", 0, "kill", "job")
	want("[]", 0, "ls", "--json")
}

// ---------------------------------------------------------------- names and pins

func (t *terminal) label(where, session, label string) string {
	b, _ := os.ReadFile(t.dir + where + "/sessions.json")
	m := map[string]struct {
		Labels map[string]string `json:"labels"`
	}{}
	json.Unmarshal(b, &m)
	if _, ok := m[session]; !ok {
		return "no " + session
	}
	return m[session].Labels["zmxui_"+label]
}

const erase = "\x7f\x7f\x7f\x7f\x15"

func TestRename(t *testing.T) {
	x := dash(t, conf{sessions: three()})
	x.see("notes")
	x.send("R" + erase + "web\r") // taken
	x.see("there is a web already")
	x.send("R" + erase + "compile\r")
	x.see("compile")
	x.wait(300)
	if x.not("build"); x.label("", "build", "a") != "compile" {
		t.Error("the session itself was touched, or not named")
	}
	x.send("n")
	x.see("a name: letters")
	x.send("build\r") // its id is not free
	x.see("still leads to it")
	x.send("c")
	x.see("copied build, the id of compile")
	x.send("\r") // open: the bar has the new name
	x.see("‹ sessions")
	if !strings.Contains(x.row(0), "compile") || strings.Contains(x.row(0), "build") {
		t.Error(x.row(0))
	}
	x.send("\x1c")
	x.see("compile keeps running")
	x.see("notes")
	x.send("R" + erase + "\r") // nothing: its first name again
	x.see("build")
	x.wait(300)
	x.not("compile  ")
	if x.label("", "build", "a") != "" {
		t.Error("still renamed")
	}
}

func TestRenameInside(t *testing.T) {
	c := conf{sessions: three()}
	c.sessions["build"].(J)["labels"].(J)["zmxui_a"] = "compile"
	x := open(t, c, program, "attach", "compile") // by its new name: the same session, no other
	x.see("‹ sessions")
	x.see("READY")
	if x.label("", "compile", "a") != "no compile" {
		t.Fatal("a second session was made")
	}
	x.send("\x1b[<2;20;1M")
	x.see("rename…")
	x.see("pin")
	x.send("r")
	x.see("rename to compile▏")
	x.send(erase + "maker\r")
	x.see("it is maker now")
	x.wait(3200)
	if !strings.Contains(x.row(0), "maker") {
		t.Error(x.row(0))
	}
	x.send("\x1b[<2;20;1M")
	x.see("rename…")
	x.send("P")
	x.see("pinned to the top")
	x.wait(500)
	if x.label("", "build", "p") != "1" || x.label("", "build", "a") != "maker" {
		t.Error("labels: ", x.label("", "build", "p"), x.label("", "build", "a"))
	}
	x.send("\x1c")
	x.ends()
	if !strings.Contains(string(x.raw), "zmx a maker") {
		t.Error("it says how to come back by another name")
	}
}

func TestPin(t *testing.T) {
	x := open(t, far(t, nil), program)
	x.see("train")
	x.not("Pinned")
	order := func(want ...string) {
		t.Helper()
		x.wait(400)
		at := -1
		for _, w := range want {
			i := strings.Index(x.text(), w)
			if i <= at {
				t.Fatalf("%s isn't after what is before it:\n%s", w, x.text())
			}
			at = i
		}
	}
	x.send("/train\r")
	x.wait(200)
	x.send("P") // one on the other computer
	x.see("Pinned")
	x.send("\x1b")
	x.see("notes")
	order("Pinned", "train", "This", "build", "studio\n")
	x.see("all pinned")
	if x.label("/far", "train", "p") != "1" {
		t.Error("the pin isn't on the session")
	}
	x.send("P") // it is still the selected one
	x.wait(600)
	x.see("train")
	x.not("Pinned")
}

func TestRenamedElsewhere(t *testing.T) { // by its new name on another computer, through a cut
	x := open(t, far(t, map[string]string{"far/sessions.json": `{"train": {"created": "1", "cwd": "/", "labels": {"zmxui_a": "llm"}}}`}),
		program, "attach", "--host", "studio", "llm")
	x.see("READY")
	if x.label("/far", "llm", "a") != "no llm" {
		t.Fatal("a second session was made there")
	}
	if !strings.Contains(x.row(0), "llm") || strings.Contains(x.row(0), "train") {
		t.Error(x.row(0))
	}
	x.cut()
	x.see("connection lost")
	os.Remove(x.dir + "/down")
	x.send("\r")
	x.wait(4000)
	x.not("connection lost")
	if x.label("/far", "llm", "a") != "no llm" || !strings.Contains(x.row(0), "llm") {
		t.Error("after reconnecting: " + x.row(0))
	}
}

func TestNamesOnTheCommandLine(t *testing.T) {
	x := dash(t, conf{sessions: three()})
	do := func(args ...string) string {
		cmd := exec.Command(program, args...)
		cmd.Env = append(append([]string{}, x.cmd.Env...), "ZMX_SESSION=notes")
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	expect := func(want string, args ...string) {
		t.Helper()
		if out := do(args...); !strings.Contains(out, want) {
			t.Errorf("%v: %s", args, out)
		}
	}
	expect("build is now", "rename", "build", "compile")
	expect("there is a compile already", "rename", "web", "compile")
	expect("first name", "rename", "web", "build")
	expect("letters", "rename", "web", "a b")
	expect("notes is now", "rename", ".", "ideas")
	expect("pinned", "pin", "compile", "web")
	expect("unpinned", "unpin", "web")
	expect("no session called nobody", "pin", "nobody")
	expect("note saved", "note", "compile", "hello")
	expect("hello", "note", "build") // the first name, too
	expect("compile", "ls")
	expect("# build is called compile now", "zmx", "ls")
	expect("name=build", "zmx", "ls") // what zmx prints is as zmx prints it
	expect("zmxui_a=compile", "zmx", "get", "compile")
	out := do("ls", "--json")
	var js []sessionJSON
	json.Unmarshal([]byte(out), &js)
	if len(js) != 3 || js[0].Name != "compile" || js[0].ID != "build" || !js[0].Pinned || js[1].Pinned {
		t.Error(out)
	}
	do("zmx", "kill", "compile")
	if x.sessions() != "notes web" {
		t.Error(x.sessions())
	}
}

// ---------------------------------------------------------------- the list's width

func TestListWidth(t *testing.T) {
	c := conf{sessions: three(), rows: 30, cols: 120}
	x := dash(t, c)
	edge := func() int { // where the rule under the list ends
		for _, l := range strings.Split(x.text(), "\n") {
			if strings.HasPrefix(l, "──") {
				return strings.Count(l, "─")
			}
		}
		return 0
	}
	mouse := func(b, col int, end string) {
		x.send(fmt.Sprintf("\x1b[<%d;%d;12%s", b, col+1, end))
		x.wait(120)
	}
	if edge() != 48 {
		t.Fatal(edge())
	}
	saved := func() string {
		b, _ := os.ReadFile(x.dir + "/list-width")
		return strings.TrimSpace(string(b))
	}
	mouse(35, 48, "M") // on it: it lights up
	x.see("▏")
	mouse(0, 48, "M")
	mouse(0, 48, "m") // a click alone changes nothing
	if edge() != 48 || saved() != "" {
		t.Error(edge(), saved())
	}
	mouse(0, 48, "M")
	mouse(32, 40, "M")
	mouse(32, 30, "M")
	if edge() != 30 {
		t.Error("it doesn't follow: ", edge())
	}
	mouse(32, 3, "M") // no further than is of use
	if edge() != 24 {
		t.Error(edge())
	}
	mouse(32, 32, "M")
	mouse(0, 32, "m")
	mouse(35, 60, "M") // let go
	x.not("▏")
	if edge() != 32 || saved() != "32" {
		t.Error(edge(), saved())
	}
	mouse(0, 10, "M") // a click elsewhere is a click: the session under it opens
	x.see("‹ sessions")
	x.send("\x1c")
	x.see("notes")
	x.wait(300)
	if edge() != 32 { // remembered
		t.Error(edge())
	}
}

func TestShotFits(t *testing.T) {
	wide := strings.Repeat(" ", 20) + "TITLE" + strings.Repeat(".", 50) + "END"
	app := "\n\n" + wide + strings.Repeat("\n"+strings.Repeat(" ", 20)+"row", 9) + "\n" + strings.Repeat(" ", 20) + "keys"
	plain := func(ls []string) string {
		return regexp.MustCompile("\x1b[^m]*m").ReplaceAllString(strings.Join(ls, "\n"), "")
	}
	got := strings.Split(plain(shotLines(app, 60, 6)), "\n")
	if len(got) != 6 || !strings.HasPrefix(got[0], "  TITLE") || !strings.HasSuffix(got[0], "END") { // 78 wide: 18 of the margin goes
		t.Errorf("%q", got)
	}
	if got := plain(shotLines(app, 100, 40)); !strings.HasPrefix(got, "\n\n"+wide) || !strings.HasSuffix(got, "keys") {
		t.Errorf("it fits, and was changed: %q", got)
	}
	if got := plain(shotLines("a\nb\n"+strings.Repeat("x", 90)+"\nlast", 60, 2)); got != strings.Repeat("x", 60)+"\nlast" {
		t.Errorf("output: %q", got)
	}
}
