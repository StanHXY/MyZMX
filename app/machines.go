package app

import (
	"bufio"
	"crypto/sha256"
	hexa "encoding/hex"
	"errors"
	"fmt"
	"github.com/StanHXY/MyZMX/agent"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Machine is this one, or one that ssh reaches as this user would by hand. Sessions belong
// to the machine they run on: it keeps them when we go, shows them to whoever sits at it,
// and we only list them and look in.
type Machine struct {
	Name, Dest string // Dest is what ssh is given; "" for this machine
	mu         sync.Mutex
	ID         string        // which machine and user it really is, once it has answered
	home       string        // the user's home folder there
	ahead      time.Duration // its clock against ours
}

const localName = "this mac"

var Local = &Machine{Name: localName, home: home}

// whoami is sh for which machine this is and who we are on it. Host names repeat ("ubuntu",
// "localhost") and change with the network, so the hardware's own number counts.
const whoami = `i=$(ioreg -rd1 -c IOPlatformExpertDevice 2>/dev/null | sed -n 's/.*IOPlatformUUID" = "\(.*\)"/\1/p'); [ -n "$i" ] || i="$(hostname) $(cat /etc/machine-id 2>/dev/null)"; echo "$i $(id -u)"; `

func idOf(who string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(who)))
	return hexa.EncodeToString(sum[:6])
}

var localID = sync.OnceValue(func() string {
	out, _, _ := run(3*time.Second, "/bin/sh", "-c", whoami)
	return idOf(out)
})

func (m *Machine) now() time.Time {
	if m == nil {
		return time.Now()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Now().Add(m.ahead)
}

func (m *Machine) id() string {
	if m.local() {
		return localID()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ID
}

// short is a folder of that machine as it is shown.
func (m *Machine) short(d string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return shorten(d, m.home)
}

func (m *Machine) local() bool { return m.Dest == "" }
func (m *Machine) title() string {
	if m.local() {
		return "This Mac"
	}
	return m.Name
}

// zmx is the local one, or, on a machine without it, our own agent.
var zmx = findZmx()

func findZmx() []string {
	if exists(realZmx) {
		return []string{realZmx}
	}
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	for _, d := range append(filepath.SplitList(os.Getenv("PATH")), filepath.Join(home, ".local/bin")) {
		p := filepath.Join(d, "zmx")
		if st, err := os.Stat(p); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			continue
		}
		if q, err := filepath.EvalSymlinks(p); err == nil && q != self { // `zmx` may be a link to us
			return []string{p}
		}
	}
	return ownAgent()
}

func ownAgent() []string {
	self, _ := os.Executable()
	return []string{self, "agent"}
}

// keeper is what serves a session of this machine: bin is "agent" for one of our agent's
// where there is a zmx too (it was installed later).
func keeper(bin string) []string {
	if bin == "agent" {
		return ownAgent()
	}
	return append([]string{}, zmx...)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

const agentPath = `$HOME/.local/share/myzmx/agent`

// finds is sh for "every zmx there is on that machine": zmx itself, and our agent.
const finds = `z=$HOME/.local/share/myzmx/bin/zmx; [ -x "$z" ] || z=$HOME/.local/bin/zmx; [ -x "$z" ] || z=$(command -v zmx 2>/dev/null); a=` + agentPath + `; [ -x "$a" ] || a=; `

// snapshot, in one round trip: who the machine is, then for each zmx on it `ls` and every
// session's labels. \035 starts a zmx, \036 a session's labels. Runs in any sh.
const snapshot = `printf '\034'; ` + whoami + `echo "$HOME"; date +%s
for Z in "$z" "$a"; do [ -n "$Z" ] || continue; l=$("$Z" ls 2>&1); printf '\035%s\n%s\n' "$Z" "$l"
for n in $(printf '%s\n' "$l" | tr '\t' '\n' | sed -n 's/^ *name=//p'); do printf '\036%s\n' "$n"; "$Z" get "$n" 2>/dev/null; done; done`

func quote(s string) string {
	if s != "" && !regexp.MustCompile(`[^A-Za-z0-9_./:=@%+,-]`).MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quoteAll(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = quote(s)
	}
	return strings.Join(q, " ")
}

// ssh is the user's own ssh: their config, keys and agent. One connection is shared and
// kept for ten minutes, so a refresh costs a round trip and not a login, and a dead one is
// noticed within fifteen seconds. ask lets it ask for a password in the terminal.
func (m *Machine) ssh(tty, ask bool) []string {
	bin := os.Getenv("ZMXUI_SSH")
	if bin == "" {
		bin = "ssh"
	}
	dir := filepath.Join(home, ".ssh")
	if !exists(dir) {
		dir = os.TempDir()
	}
	argv := append(strings.Fields(bin), "-o", "ConnectTimeout=6", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3",
		"-o", "ControlMaster=auto", "-o", "ControlPath="+dir+"/zmxui-%C", "-o", "ControlPersist=600")
	if !ask {
		argv = append(argv, "-o", "BatchMode=yes")
	}
	if tty {
		argv = append(argv, "-t")
	} else {
		argv = append(argv, "-T")
	}
	return append(argv, m.Dest)
}

func (m *Machine) sh(timeout time.Duration, stdin, script string) (string, string, error) {
	if m.local() {
		return runIn(timeout, stdin, "/bin/sh", "-c", script)
	}
	return runIn(timeout, stdin, append(m.ssh(false, false), "sh -c "+quote(script))...)
}

// zmx runs one of its commands on a session's machine, with whatever serves that session.
func (m *Machine) zmx(bin string, timeout time.Duration, args ...string) (string, string, error) {
	if m.local() {
		return run(timeout, append(keeper(bin), args...)...)
	}
	return m.sh(timeout, "", m.pick(bin)+` "$Z" `+quoteAll(args))
}

func (m *Machine) pick(bin string) string {
	if bin != "" {
		return "Z=" + quote(bin) + "; "
	}
	return finds + `Z=${z:-$a}; `
}

// attachArgv is what runs in a terminal to look into a session.
func (m *Machine) attachArgv(bin string, args []string) []string {
	if m.local() {
		return append(append(keeper(bin), "attach"), args...)
	}
	return append(m.ssh(true, false), "sh -c "+quote(m.pick(bin)+`MYZMX_PLAIN=1 exec "$Z" attach `+quoteAll(args)))
}

var errFormat = errors.New("zmx ls printed something MyZMX doesn't know")

// sessions asks the machine for its list. raw is what it printed, for errFormat.
func (m *Machine) sessions() (found []*Session, raw string, err error) {
	var out, errs string
	if m.local() {
		out, errs, err = m.localSnapshot()
	} else {
		if out, errs, err = m.sh(12*time.Second, "", finds+snapshot); err != nil {
			return nil, "", sshError(errs, err)
		}
	}
	any := false
	for i, part := range strings.Split(out, "\035") {
		if i == 0 {
			_, part, _ = strings.Cut(part, "\034") // after whatever their shell's startup files print
			if f := strings.Split(part, "\n"); len(f) > 3 && !m.local() {
				m.mu.Lock()
				m.ID, m.home = idOf(f[0]), f[1]
				if t, err := strconv.ParseInt(f[2], 10, 64); err == nil {
					if m.ahead = time.Until(time.Unix(t, 0)); m.ahead.Abs() < 5*time.Second {
						m.ahead = 0
					}
				}
				m.mu.Unlock()
			}
			continue
		}
		any = true
		blocks := strings.Split(part, "\036")
		bin, ls, _ := strings.Cut(blocks[0], "\n")
		ss, ok := parseLs(ls)
		if !ok {
			return nil, ls, errFormat
		}
		for _, s := range ss {
			s.M, s.Bin = m, bin
			for _, b := range blocks[1:] {
				if name, rest, _ := strings.Cut(b, "\n"); strings.TrimSpace(name) == s.Name {
					for _, l := range strings.Fields(rest) {
						if k, v, ok := strings.Cut(l, "="); ok && strings.HasPrefix(k, "zmxui_") {
							s.Labels[k[6:]] = v
						}
					}
				}
			}
			found = append(found, s)
		}
	}
	if !any && !m.local() {
		return nil, out, &linkError{Text: "nothing there keeps sessions yet", Setup: true}
	}
	return found, "", nil
}

func (m *Machine) localSnapshot() (string, string, error) {
	var b strings.Builder
	bins := []string{""}
	if old, _ := os.ReadDir(agent.Dir()); len(zmx) == 1 && len(old) > 0 {
		bins = append(bins, "agent")
	}
	for _, bin := range bins {
		m.keeperSnapshot(&b, bin)
	}
	return b.String(), "", nil
}

func (m *Machine) keeperSnapshot(b *strings.Builder, bin string) {
	ls, _, _ := m.zmx(bin, 4*time.Second, "ls")
	b.WriteString("\035" + bin + "\n" + ls)
	ss, _ := parseLs(ls)
	got := make([]string, len(ss))
	var wg sync.WaitGroup
	for i, s := range ss {
		if s.Lost {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _, _ = m.zmx(bin, 3*time.Second, "get", s.Name)
		}()
	}
	wg.Wait()
	for i, s := range ss {
		b.WriteString("\036" + s.Name + "\n" + got[i])
	}
}

// giveAgent copies our session keeper to a machine that has none, when the user agreed: one
// file in their own home there, over the connection there already is.
func (m *Machine) giveAgent() error {
	hello, errs, err := m.sh(10*time.Second, "", "uname -sm")
	if err != nil {
		return sshError(errs, err)
	}
	f := strings.Fields(hello)
	if len(f) < 2 {
		return errors.New("it didn't say what it is")
	}
	arch := map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[f[len(f)-1]]
	if arch == "" || f[len(f)-2] != "Linux" && f[len(f)-2] != "Darwin" {
		return fmt.Errorf("no session keeper for %s; plain ssh still works", strings.Join(f[max(0, len(f)-2):], " "))
	}
	if f[len(f)-2] == "Darwin" {
		return errors.New("MyZMX isn't installed there: run its install.sh on that Mac")
	}
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(self), "agent-linux-"+arch))
	if err != nil {
		return fmt.Errorf("agent-linux-%s is missing next to MyZMX: run install.sh again", arch)
	}
	_, errs, err = m.sh(60*time.Second, string(b), `umask 077; a=`+agentPath+`; mkdir -p "${a%/*}" && cat > "$a.new" && chmod 700 "$a.new" && mv "$a.new" "$a" && "$a" version >/dev/null`)
	if err != nil {
		return sshError(errs, err)
	}
	return nil
}

func (m *Machine) kill(ss []*Session) (failed []string) {
	here := os.Getenv("ZMX_SESSION")
	var last []*Session
	do := func(s *Session) {
		_, errs, err := m.zmx(s.Bin, 8*time.Second, "kill", s.Name)
		if err != nil { // one that can't be reached needs --force
			_, errs, err = m.zmx(s.Bin, 8*time.Second, "kill", s.Name, "--force")
		}
		if err != nil {
			failed = append(failed, s.Name+": "+firstLine(errs, "failed"))
		}
	}
	for _, s := range ss { // the one we are in goes last, so the others still go
		if m.local() && s.Name == here {
			last = append(last, s)
		} else {
			do(s)
		}
	}
	for _, s := range last {
		do(s)
	}
	return failed
}

func (m *Machine) setNote(s *Session, note string) error {
	_, errs, err := m.zmx(s.Bin, 5*time.Second, "set", s.Name, "zmxui_n="+b64(strings.TrimSpace(note)))
	if err != nil {
		return errors.New(firstLine(errs, "zmx set failed"))
	}
	return nil
}

// history is a session's screen in colour, or everything it printed as plain text.
func (m *Machine) history(s *Session, screen bool) string {
	if screen {
		if out, _, err := m.zmx(s.Bin, 4*time.Second, "history", s.Name, "--vt", "--screen"); err == nil && strings.TrimSpace(out) != "" {
			return out
		}
	}
	out, _, err := m.zmx(s.Bin, 8*time.Second, "history", s.Name)
	if err != nil {
		return ""
	}
	return out
}

func firstLine(s, def string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	l := strings.Split(s, "\n")
	return strings.TrimSpace(l[len(l)-1])
}

// linkError is why a machine can't be reached, in words. SignIn: ssh wants to ask something.
type linkError struct {
	Text   string
	SignIn bool
	Setup  bool // it works, but has no zmx and not our agent either
}

func (e *linkError) Error() string { return e.Text }

func sshError(out string, err error) error {
	e := strings.ToLower(out)
	has := func(ss ...string) bool {
		for _, s := range ss {
			if strings.Contains(e, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("remote host identification has changed"):
		return &linkError{Text: "its host key changed; see ~/.ssh/known_hosts"}
	case has("permission denied", "too many authentication", "host key verification"):
		return &linkError{Text: "sign in to connect", SignIn: true}
	case has("could not resolve", "nodename nor servname"):
		return &linkError{Text: "can't find that address"}
	case has("connection refused"):
		return &linkError{Text: "ssh is off there"}
	case has("timed out", "no route", "host is down", "unreachable") || strings.Contains(err.Error(), "killed"):
		return &linkError{Text: "no answer; asleep or not on this network"}
	}
	return &linkError{Text: clip(firstLine(out, "can't connect"), 80)}
}

// ---------------------------------------------------------------- the list of machines

func hostsFile() string {
	if f := os.Getenv("ZMXUI_HOSTS"); f != "" {
		return f
	}
	return filepath.Join(home, ".config/zmx-ui/hosts")
}

func hostLines() []string {
	b, _ := os.ReadFile(hostsFile())
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func hostOf(l string) (name, dest string) {
	l, _, _ = strings.Cut(l, "#")
	f := strings.Fields(l)
	if len(f) == 0 {
		return "", ""
	}
	return f[0], f[len(f)-1]
}

var nameOK = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func loadMachines() []*Machine {
	found := []*Machine{Local}
	for _, l := range hostLines() {
		if n, d := hostOf(l); nameOK.MatchString(n) && n != localName {
			found = append(found, &Machine{Name: n, Dest: d})
		}
	}
	return found
}

func findMachine(name string) *Machine {
	for _, m := range loadMachines() {
		if m.Name == name {
			return m
		}
	}
	return nil
}

func writeHosts(lines []string) error {
	f := hostsFile()
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f+".tmp", []byte(strings.TrimLeft(strings.Join(lines, "\n"), "\n")+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(f+".tmp", f)
}

func addHost(name, dest string) error {
	ls := hostLines()
	if len(ls) == 1 && ls[0] == "" {
		ls = []string{"# The computers MyZMX shows: a short name, then what ssh is given.",
			"# The dashboard writes this file; editing it by hand is fine too."}
	}
	return writeHosts(append(ls, fmt.Sprintf("%-12s %s", name, dest)))
}

// changeHost renames a machine, or forgets it when to is "".
func changeHost(name, to string) error {
	var out []string
	for _, l := range hostLines() {
		if n, d := hostOf(l); n == name {
			if to == "" {
				continue
			}
			l = fmt.Sprintf("%-12s %s", to, d)
		}
		out = append(out, l)
	}
	return writeHosts(out)
}

func checkName(name string, taken []*Machine) string {
	if !nameOK.MatchString(name) {
		return "letters, digits and . _ - only"
	}
	for _, m := range taken {
		if m.Name == name {
			return name + " is taken"
		}
	}
	return ""
}

// suggestions are the hosts ~/.ssh/config names, without patterns.
func suggestions() (found []string) {
	seen := map[string]bool{}
	for _, m := range loadMachines() {
		seen[m.Dest] = true
	}
	more, _ := filepath.Glob(filepath.Join(home, ".ssh/config.d/*"))
	for _, p := range append([]string{filepath.Join(home, ".ssh/config")}, more...) {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		for sc := bufio.NewScanner(f); sc.Scan(); {
			w := strings.Fields(strings.SplitN(sc.Text(), "#", 2)[0])
			if len(w) > 1 && strings.EqualFold(w[0], "host") {
				for _, h := range w[1:] {
					if !strings.ContainsAny(h, "*?!") && !seen[h] {
						seen[h] = true
						found = append(found, h)
					}
				}
			}
		}
		f.Close()
	}
	return found
}

// shortName suggests what to call a machine, from its address.
func shortName(dest string, taken []*Machine) string {
	h := dest[strings.LastIndexByte(dest, '@')+1:]
	if !regexp.MustCompile(`^[\d.:]+$`).MatchString(h) {
		h, _, _ = strings.Cut(h, ".")
	}
	h = strings.Trim(regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(strings.ToLower(h), "-"), "-.")
	if h == "" {
		h = "server"
	}
	base := h
	for i := 2; checkName(h, taken) != ""; i++ {
		h = fmt.Sprintf("%s-%d", base, i)
	}
	return h
}
